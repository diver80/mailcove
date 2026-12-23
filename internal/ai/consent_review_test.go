package ai

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

// Consent for a background caller is decided by the endpoint that caller's provider will really
// call, not by the agent's settings for the same backend name: a remote Ollama or
// OpenAI-compatible host is cloud, only loopback hosts are local.
func TestConsentGivenForUsesTheProvidersOwnEndpoint(t *testing.T) {
	cases := []struct {
		name  string
		cfg   config.AIConfig
		p     config.ProviderConfig
		local bool
	}{
		{"remote ollama classifier next to a local agent",
			config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama"}},
			config.ProviderConfig{Backend: "ollama", Endpoint: "http://gpu-box.example.net:11434"}, false},
		{"remote openaicompat classifier next to a loopback agent",
			config.AIConfig{Agent: config.ProviderConfig{Backend: "openaicompat", Endpoint: "http://127.0.0.1:8080/v1"}},
			config.ProviderConfig{Backend: "openaicompat", Endpoint: "https://llm.example.com/v1"}, false},
		{"ollama default endpoint", config.AIConfig{}, config.ProviderConfig{Backend: "ollama"}, true},
		{"ollama on loopback", config.AIConfig{}, config.ProviderConfig{Backend: "ollama", Endpoint: "http://[::1]:11434"}, true},
		{"ollama endpoint from ai.endpoints (LAN)",
			config.AIConfig{Endpoints: map[string]string{"ollama": "http://192.168.1.20:11434"}},
			config.ProviderConfig{Backend: "ollama"}, false},
		{"openaicompat on localhost", config.AIConfig{}, config.ProviderConfig{Backend: "openaicompat", Endpoint: "http://localhost:1234/v1"}, true},
		{"cloud api", config.AIConfig{}, config.ProviderConfig{Backend: "claude-api"}, false},
	}
	for _, c := range cases {
		if got := IsLocalProvider(c.cfg, c.p); got != c.local {
			t.Errorf("%s: IsLocalProvider = %v, want %v", c.name, got, c.local)
		}
		if got := ConsentGivenFor(c.cfg, c.p); got != c.local {
			t.Errorf("%s: ConsentGivenFor without stored consent = %v, want %v", c.name, got, c.local)
		}
		withConsent := c.cfg
		withConsent.CloudConsentProviders = []string{CanonicalBackend(c.p.Backend)}
		if !ConsentGivenFor(withConsent, c.p) {
			t.Errorf("%s: stored consent for %s not honoured", c.name, c.p.Backend)
		}
	}
	// An empty provider means the configured agent.
	if !ConsentGivenFor(config.AIConfig{Agent: config.ProviderConfig{Backend: "ollama"}}, config.ProviderConfig{}) {
		t.Error("empty provider should fall back to the local agent")
	}
}
