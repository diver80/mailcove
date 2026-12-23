package ai

import (
	"path/filepath"
	"strings"
	"testing"
)

// CLI backends get an allow-listed environment: no provider API key (claude-cli runs on the
// user's subscription, so not even ANTHROPIC_API_KEY), but PATH, HOME, locale and the CLI's own
// settings still pass.
func TestCLIEnvDropsProviderKeys(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "DEEPSEEK_API_KEY",
		"MISTRAL_API_KEY", "GROQ_API_KEY", "ZAI_API_KEY", "OPENAICOMPAT_API_KEY", "ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "MAILCOVE_SECRET"} {
		t.Setenv(k, "secret-"+k)
	}
	t.Setenv("HOME", "/home/test")
	t.Setenv("LANG", "de_DE.UTF-8")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("CLAUDE_CONFIG_DIR", "/cfg/claude")
	t.Setenv("OPENCODE_CONFIG", "/cfg/opencode")
	t.Setenv("AGY_HOME", "/cfg/agy")

	cases := map[string]struct {
		env      []string
		own, not string
	}{
		"claude-cli":   {sanitizedCLIEnvFor(filepath.Join(t.TempDir(), "claude")), "CLAUDE_CONFIG_DIR", "OPENCODE_CONFIG"},
		"opencode-cli": {sanitizedCLIEnvFor(filepath.Join(t.TempDir(), "opencode")), "OPENCODE_CONFIG", "CLAUDE_CONFIG_DIR"},
		"agy":          {cliEnvFor("", "agy"), "AGY_HOME", "CLAUDE_CONFIG_DIR"},
	}
	for name, c := range cases {
		got := map[string]string{}
		for _, kv := range c.env {
			k, v, _ := strings.Cut(kv, "=")
			got[k] = v
		}
		for k, v := range got {
			if strings.HasPrefix(v, "secret-") {
				t.Errorf("%s: %s reached the CLI", name, k)
			}
		}
		for _, k := range []string{"PATH", "HOME", "LANG", "LC_ALL", c.own} {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: %s missing from the CLI environment", name, k)
			}
		}
		if _, ok := got[c.not]; ok {
			t.Errorf("%s: another CLI's setting %s passed", name, c.not)
		}
	}
}
