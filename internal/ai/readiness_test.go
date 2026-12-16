package ai

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

func TestIsLocalBackend(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.AIConfig
		want bool
	}{
		{"ollama default", config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama"}}, true},
		{"ollama loopback", config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama", Endpoint: "http://127.0.0.1:11434"}}, true},
		{"ollama remote", config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama", Endpoint: "https://llm.example.com"}}, false},
		{"compat loopback", config.AIConfig{Agent: config.ProviderConfig{Backend: "openaicompat", Endpoint: "http://localhost:8080/v1"}}, true},
		{"compat remote", config.AIConfig{Agent: config.ProviderConfig{Backend: "openaicompat", Endpoint: "https://api.example.com/v1"}}, false},
		{"openai", config.AIConfig{Agent: config.ProviderConfig{Backend: "openai"}}, false},
		{"claude cli", config.AIConfig{Agent: config.ProviderConfig{Backend: "claude-cli"}}, false},
	}
	for _, tc := range cases {
		if got := IsLocalBackend(tc.cfg, ""); got != tc.want {
			t.Errorf("%s: IsLocalBackend = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBackendReady(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	if ok, code := BackendReady(config.AIConfig{}, ""); ok || code != ReadyNoBackend {
		t.Fatalf("no backend: got %v %q", ok, code)
	}
	if ok, code := BackendReady(config.AIConfig{Agent: config.ProviderConfig{Backend: "nope"}}, ""); ok || code != ReadyUnknownBackend {
		t.Fatalf("unknown backend: got %v %q", ok, code)
	}
	if ok, code := BackendReady(config.AIConfig{Agent: config.ProviderConfig{Backend: "openai"}}, ""); ok || code != ReadyKeyMissing {
		t.Fatalf("openai without key: got %v %q", ok, code)
	}
	t.Setenv("OPENAI_API_KEY", "sk-test")
	if ok, code := BackendReady(config.AIConfig{Agent: config.ProviderConfig{Backend: "openai"}}, ""); !ok || code != ReadyOK {
		t.Fatalf("openai with key: got %v %q", ok, code)
	}
	if ok, code := BackendReady(config.AIConfig{Agent: config.ProviderConfig{Backend: "agy"}}, ""); ok || code != ReadyCLINotAllowed {
		t.Fatalf("agy without allowUnrestrictedCLI: got %v %q", ok, code)
	}
	if ok, code := BackendReady(config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama"}}, ""); !ok || code != ReadyOK {
		t.Fatalf("ollama: got %v %q", ok, code)
	}
	if got := CLIBinary("claude-cli"); got != "claude" {
		t.Fatalf("CLIBinary(claude-cli) = %q", got)
	}
	if got := CloudServiceName("openai"); got == "" || got == "openai" {
		t.Fatalf("CloudServiceName(openai) = %q", got)
	}
}
