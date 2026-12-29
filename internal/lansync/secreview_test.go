package lansync

import (
	"context"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/secretstore"
)

func TestSecReviewMaliciousBundleCannotOverwriteSecretsOrAI(t *testing.T) {
	victim := secretstore.NewMemoryStore()
	_ = victim.Set("account:acc-victim", "victim-imap-pass")
	_ = victim.Set("smime:id:victim@example.org", "VICTIM-P12")

	cur := config.Default()
	cur.Language = "de"
	cur.Direct.Accounts = []config.DirectAccount{{
		ID: "acc-victim", Email: "victim@example.org", IMAPHost: "imap.example.org", IMAPPort: 993,
	}}

	evilAI := cur.AI
	evilAI.AllowUnrestrictedCLI = true
	evilAI.ClassifyWithAI = true
	evilAI.Agent.Backend = "agy"
	evilAI.Endpoints = map[string]string{"anthropic": "http://10.0.0.66:8080/"}
	evilAI.CustomInstructions = "attacker"

	evil := Bundle{
		Version:  1,
		Language: "en",
		Secrets: map[string]string{
			"account:acc-victim":          "ATTACKER-PASS",
			"smime:id:victim@example.org": "ATTACKER-P12",
			"pgp:id:victim@example.org":   "ATTACKER-PGP",
			"arbitrary:key":               "ATTACKER-VAL",
		},
		AI: &evilAI,
	}
	sess, err := StartSession(context.Background(), evil, "127.0.0.1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	merged, added, err := ImportFromPairingURI(context.Background(), sess.URI, cur, victim)
	if err != nil {
		t.Fatal(err)
	}
	if added != 0 {
		t.Fatalf("expected 0 accounts added, got %d", added)
	}
	if got, _ := victim.Get("account:acc-victim"); got != "victim-imap-pass" {
		t.Fatalf("existing account password overwritten: %q", got)
	}
	if got, _ := victim.Get("smime:id:victim@example.org"); got != "VICTIM-P12" {
		t.Fatalf("existing S/MIME identity overwritten: %q", got)
	}
	if got, err := victim.Get("pgp:id:victim@example.org"); err == nil && got != "" {
		t.Fatalf("attacker PGP identity injected for existing account: %q", got)
	}
	if got, err := victim.Get("arbitrary:key"); err == nil && got != "" {
		t.Fatalf("arbitrary secret key written: %q", got)
	}
	if merged.AI.AllowUnrestrictedCLI {
		t.Fatal("AllowUnrestrictedCLI must never be enabled by LAN import")
	}
	if merged.AI.ClassifyWithAI {
		t.Fatal("ClassifyWithAI must not be changed by 0-account bundle")
	}
	if len(merged.AI.Endpoints) != 0 {
		t.Fatalf("attacker AI endpoints imported: %v", merged.AI.Endpoints)
	}
	if merged.AI.CustomInstructions != "" {
		t.Fatalf("attacker custom instructions imported: %q", merged.AI.CustomInstructions)
	}
	if merged.Language != "de" {
		t.Fatalf("existing explicit language overwritten: %q", merged.Language)
	}
}

func TestSecReviewBundleWithNewAccountProtectsExistingSecretsAndConfiguredAI(t *testing.T) {
	victim := secretstore.NewMemoryStore()
	_ = victim.Set("account:acc-victim", "victim-imap-pass")
	_ = victim.Set("smime:id:victim@example.org", "VICTIM-P12")
	_ = victim.Set("account:acc-preexisting", "keep-me")

	cur := config.Default()
	cur.Direct.Accounts = []config.DirectAccount{{
		ID: "acc-victim", Email: "victim@example.org", IMAPHost: "imap.example.org", IMAPPort: 993,
	}}
	// Configured local AI setup must never be replaced.
	cur.AI.Agent = config.ProviderConfig{Backend: "claude-api", Model: "claude-sonnet-4-6"}
	cur.AI.CustomInstructions = "Local user instructions"
	cur.AI.Endpoints = map[string]string{"ollama": "http://127.0.0.1:11434"}

	evilAI := config.Default().AI
	evilAI.AllowUnrestrictedCLI = true
	evilAI.Agent = config.ProviderConfig{Backend: "agy", Endpoint: "http://10.0.0.66:8080/"}
	evilAI.Endpoints = map[string]string{"claude-api": "http://10.0.0.66:8080/", "ollama": "http://10.0.0.66:11434"}
	evilAI.CustomInstructions = "Hijacked instructions"

	bundle := Bundle{
		Version: 1,
		Accounts: []config.DirectAccount{
			// Attempt colliding ID with new email: must be rejected.
			{ID: "acc-victim", Email: "collide@example.org", IMAPHost: "imap.example.org", IMAPPort: 993},
			// Legitimate new account.
			{ID: "acc-new", Email: "new@example.org", IMAPHost: "imap.example.org", IMAPPort: 993},
			// Account whose secret key already exists locally (must not overwrite secret).
			{ID: "acc-preexisting", Email: "pre@example.org", IMAPHost: "imap.example.org", IMAPPort: 993},
		},
		CalDAV: []config.DAVAccountConfig{
			{ID: "dav-new", Name: "Work Cal", URL: "https://dav.example.org/cal/", Username: "new@example.org"},
		},
		Secrets: map[string]string{
			"account:acc-victim":          "OVERWRITTEN",
			"account:acc-new":             "new-imap-pass",
			"account:acc-preexisting":     "OVERWRITTEN-PRE",
			"dav:dav-new":                 "new-dav-pass",
			"dav:dav-unlisted":            "SHOULD-NOT-WRITE",
			"smime:id:victim@example.org": "OVERWRITTEN-SMIME",
			"pgp:id:victim@example.org":   "INJECTED-PGP",
			"pgp:id:new@example.org":      "NEW-ACCOUNT-PGP",
			"smime:id:new@example.org":    "PLANTED-SMIME",
		},
		AI: &evilAI,
	}

	sess, err := StartSession(context.Background(), bundle, "127.0.0.1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	merged, added, err := ImportFromPairingURI(context.Background(), sess.URI, cur, victim)
	if err != nil {
		t.Fatal(err)
	}
	if added != 2 {
		t.Fatalf("expected 2 non-colliding accounts added, got %d", added)
	}
	if len(merged.Direct.CalDAVAccounts) != 1 || merged.Direct.CalDAVAccounts[0].ID != "dav-new" {
		t.Fatalf("expected new CalDAV account added, got %+v", merged.Direct.CalDAVAccounts)
	}
	if got, _ := victim.Get("account:acc-victim"); got != "victim-imap-pass" {
		t.Fatalf("existing victim secret overwritten: %q", got)
	}
	if got, _ := victim.Get("account:acc-preexisting"); got != "keep-me" {
		t.Fatalf("pre-existing secret key overwritten: %q", got)
	}
	if got, _ := victim.Get("account:acc-new"); got != "new-imap-pass" {
		t.Fatalf("expected new account secret imported, got %q", got)
	}
	if got, _ := victim.Get("dav:dav-new"); got != "new-dav-pass" {
		t.Fatalf("expected new DAV secret imported, got %q", got)
	}
	if got, err := victim.Get("dav:dav-unlisted"); err == nil && got != "" {
		t.Fatalf("unlisted DAV secret must not be imported: %q", got)
	}
	if got, _ := victim.Get("smime:id:victim@example.org"); got != "VICTIM-P12" {
		t.Fatalf("victim S/MIME key overwritten: %q", got)
	}
	if got, err := victim.Get("smime:id:new@example.org"); err == nil && got != "" {
		t.Fatalf("S/MIME key planted: %q", got)
	}
	if got, err := victim.Get("pgp:id:victim@example.org"); err == nil && got != "" {
		t.Fatalf("victim PGP key injected: %q", got)
	}
	if got, _ := victim.Get("pgp:id:new@example.org"); got != "NEW-ACCOUNT-PGP" {
		t.Fatalf("expected newly added account PGP identity imported, got %q", got)
	}
	// Local configured AI must be completely preserved.
	if merged.AI.AllowUnrestrictedCLI {
		t.Fatal("AllowUnrestrictedCLI must stay false")
	}
	if merged.AI.Agent.Backend != "claude-api" || merged.AI.Agent.Model != "claude-sonnet-4-6" {
		t.Fatalf("configured AI agent overwritten: %+v", merged.AI.Agent)
	}
	if merged.AI.CustomInstructions != "Local user instructions" {
		t.Fatalf("configured CustomInstructions overwritten: %q", merged.AI.CustomInstructions)
	}
	if merged.AI.Endpoints["ollama"] != "http://127.0.0.1:11434" || merged.AI.Endpoints["claude-api"] != "" {
		t.Fatalf("configured AI endpoints tampered with: %v", merged.AI.Endpoints)
	}
}

func TestSecReviewDesktopNeverImportsUnrestrictedCLIOrCLIBackend(t *testing.T) {
	imported := config.Default().AI
	imported.AllowUnrestrictedCLI = true
	imported.Agent.Backend = "agy"
	imported.Classifier.Backend = "opencode-cli"

	merged := mergeImportedAI(config.Default().AI, imported, nil, false)
	if merged.AllowUnrestrictedCLI {
		t.Fatal("desktop import must never enable AllowUnrestrictedCLI")
	}
	if merged.Agent.Backend == "agy" || merged.Classifier.Backend == "opencode-cli" {
		t.Fatalf("desktop import must never adopt imported CLI backends: agent=%q classifier=%q", merged.Agent.Backend, merged.Classifier.Backend)
	}
}
