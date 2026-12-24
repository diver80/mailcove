package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Keys that older releases wrote and the current Config no longer has. Dropping them on re-save
// is intended; any other key that disappears means a setting is silently lost on update.
var removedConfigKeys = []*regexp.Regexp{
	regexp.MustCompile(`^direct\.accounts\.\d+\.syncDays$`),          // removed in 0.7.2x (SyncLimit only)
	regexp.MustCompile(`^direct\.googleCalendar\.calendarIds(\.|$)`), // removed in 0.7.2x (all calendars sync)
}

// Keys whose value Normalize may legitimately change on load (canonicalization, defaults).
var normalizedConfigKeys = []*regexp.Regexp{
	regexp.MustCompile(`^direct\.mode$`),
	regexp.MustCompile(`^direct\.accounts\.\d+\.trustedCertFingerprints\.\d+$`), // canonical hex
	regexp.MustCompile(`^ai\.(classifier|agent|default)\.`),                     // legacy AI -> standard AI
	regexp.MustCompile(`^mailbox\.triageJobs\.\d+\.provider\.`),                 // legacy jobs keep the classifier's provider
}

// TestConfigUpgradeFromOldReleases loads config.json files as older releases wrote them
// (testdata/upgrade, written by hand from the config structs of those tags) with the current code.
// Accounts and settings must survive, read-only must never be switched off silently, and
// re-saving must round-trip.
func TestConfigUpgradeFromOldReleases(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "upgrade", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no config fixtures in testdata/upgrade")
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var old map[string]any
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatalf("fixture is not JSON: %v", err)
			}
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir) // never fall back to a real or legacy config dir
			path := filepath.Join(dir, "config.json")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := LoadAt(path)
			if err != nil {
				t.Fatalf("LoadAt: %v", err)
			}

			// Read-only semantics: an explicit choice is kept; without one the safe default holds.
			wantRO := true
			if mb, ok := old["mailbox"].(map[string]any); ok {
				if ro, ok := mb["readOnly"].(bool); ok {
					wantRO = ro
				}
			}
			if cfg.Mailbox.ReadOnly != wantRO {
				t.Errorf("Mailbox.ReadOnly = %v after upgrade, want %v", cfg.Mailbox.ReadOnly, wantRO)
			}
			if wantRO && cfg.Mailbox.CanWrite("acc-work") {
				t.Error("read-only config allows writes after upgrade")
			}

			// Accounts: same IDs in the same order, with their servers and identity.
			oldAccts, _ := digPath(old, "direct.accounts").([]any)
			if len(cfg.Direct.Accounts) != len(oldAccts) {
				t.Fatalf("%d accounts after upgrade, want %d", len(cfg.Direct.Accounts), len(oldAccts))
			}
			for i, a := range oldAccts {
				am := a.(map[string]any)
				got := cfg.Direct.Accounts[i]
				for key, val := range map[string]string{"id": got.ID, "email": got.Email, "imapHost": got.IMAPHost, "smtpHost": got.SMTPHost} {
					if am[key] != val {
						t.Errorf("account %d %s = %q, want %v", i, key, val, am[key])
					}
				}
				if en, _ := am["enabled"].(bool); en != got.Enabled {
					t.Errorf("account %s enabled = %v, want %v", got.ID, got.Enabled, en)
				}
			}
			if ids, ok := digPath(old, "mailbox.triageAccountIds").([]any); ok {
				if len(ids) != len(cfg.Mailbox.TriageAccountIDs) {
					t.Errorf("triageAccountIds = %v, want %v", cfg.Mailbox.TriageAccountIDs, ids)
				}
			}
			if lang, ok := old["language"].(string); ok && cfg.Language != lang {
				t.Errorf("language = %q, want %q", cfg.Language, lang)
			}
			if agent, ok := digPath(old, "ai.agent.backend").(string); ok && digPath(old, "ai.default") == nil {
				// Before the standard AI existed, the assistant's provider becomes it.
				if cfg.AI.Default.Backend != CanonicalBackend(agent) {
					t.Errorf("AI.Default = %+v, want the old agent backend %q", cfg.AI.Default, agent)
				}
				// Jobs without a provider of their own ran on the classifier's and must keep it.
				oldJobs, _ := digPath(old, "mailbox.triageJobs").([]any)
				for i, j := range oldJobs {
					if b, _ := digPath(j.(map[string]any), "provider.backend").(string); b == "" && i < len(cfg.Mailbox.TriageJobs) {
						if got := jobBackend(t, cfg.Mailbox.TriageJobs[i].Provider, cfg.AI); got != cfg.AI.Classifier.Backend {
							t.Errorf("triage job %d runs on %q after upgrade, want the classifier's %q", i, got, cfg.AI.Classifier.Backend)
						}
					}
				}
			}
			if _, ok := old["features"]; !ok && cfg.Features.Triage {
				t.Error("triage switched on for a config that never enabled it")
			}

			// Re-save: every old setting is still there (or deliberately removed / normalized).
			if err := SaveAt(path, cfg); err != nil {
				t.Fatalf("SaveAt: %v", err)
			}
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var savedMap map[string]any
			if err := json.Unmarshal(saved, &savedMap); err != nil {
				t.Fatalf("re-saved config is not JSON: %v", err)
			}
			oldFlat, newFlat := map[string]string{}, map[string]string{}
			flattenJSON("", old, oldFlat)
			flattenJSON("", savedMap, newFlat)
			var keys []string
			for k := range oldFlat {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				nv, ok := newFlat[k]
				switch {
				case !ok && !matchesAny(removedConfigKeys, k):
					t.Errorf("setting %s (%s) lost on re-save", k, oldFlat[k])
				case ok && nv != oldFlat[k] && !matchesAny(normalizedConfigKeys, k):
					t.Errorf("setting %s changed on upgrade: %s -> %s", k, oldFlat[k], nv)
				}
			}

			// Round trip: loading the re-saved file gives the same config and the same bytes.
			again, err := LoadAt(path)
			if err != nil {
				t.Fatalf("LoadAt after save: %v", err)
			}
			if !reflect.DeepEqual(again, cfg) {
				t.Errorf("config changed across save/load:\n got  %+v\n want %+v", again, cfg)
			}
			if err := SaveAt(path, again); err != nil {
				t.Fatal(err)
			}
			saved2, _ := os.ReadFile(path)
			if !bytes.Equal(saved, saved2) {
				t.Error("second save wrote different bytes (config not stable)")
			}
		})
	}
}

// jobBackend returns the backend a triage job runs on (mirrors ai.SuggestProvider: the job's own
// provider, else the standard AI, else the classifier's).
func jobBackend(t *testing.T, job ProviderConfig, a AIConfig) string {
	t.Helper()
	switch {
	case strings.TrimSpace(job.Backend) != "":
		return job.Backend
	case strings.TrimSpace(a.Default.Backend) != "":
		return a.Default.Backend
	}
	return a.Classifier.Backend
}

func digPath(m map[string]any, path string) any {
	var cur any = m
	for _, p := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func flattenJSON(prefix string, v any, out map[string]string) {
	join := func(k string) string {
		if prefix == "" {
			return k
		}
		return prefix + "." + k
	}
	switch x := v.(type) {
	case map[string]any:
		for k, vv := range x {
			flattenJSON(join(k), vv, out)
		}
	case []any:
		for i, vv := range x {
			flattenJSON(join(fmt.Sprint(i)), vv, out)
		}
	default:
		b, _ := json.Marshal(x)
		out[prefix] = string(b)
	}
}

func matchesAny(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}
