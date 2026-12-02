package ai

import "testing"

func TestSupportedProvidersHidesCLIOnMobile(t *testing.T) {
	orig := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = orig })

	runtimeGOOS = "android"
	provs := SupportedProviders("claude-cli", "agy", "opencode-cli")
	if len(provs) == 0 {
		t.Fatal("expected non-empty provider list on android")
	}
	for _, p := range provs {
		if p.Kind == kindCLI {
			t.Fatalf("CLI backend %q must not be listed on android", p.ID)
		}
	}
	foundGemini := false
	for _, p := range provs {
		if p.ID == "gemini-api" {
			foundGemini = true
		}
	}
	if !foundGemini {
		t.Fatal("expected gemini-api to be available on android")
	}

	if got := PreferredMobileBackend(map[string]string{"ANTHROPIC_API_KEY": "sk-test"}); got != "claude-api" {
		t.Fatalf("PreferredMobileBackend(ANTHROPIC_API_KEY) = %q, want claude-api", got)
	}
	if got := PreferredMobileBackend(map[string]string{"OPENAI_API_KEY": "sk-test"}); got != "openai" {
		t.Fatalf("PreferredMobileBackend(OPENAI_API_KEY) = %q, want openai", got)
	}
}
