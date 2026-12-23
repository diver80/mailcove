package ai

import (
	"slices"
	"strings"

	"github.com/diver80/mailcove/internal/config"
)

// Readiness codes returned by BackendReady.
const (
	ReadyOK              = ""
	ReadyNoBackend       = "no_backend"
	ReadyUnknownBackend  = "unknown_backend"
	ReadyCLIMissing      = "cli_missing"
	ReadyCLINotAllowed   = "cli_not_allowed"
	ReadyKeyMissing      = "key_missing"
	ReadyEndpointMissing = "endpoint_missing"
)

// cliBinaries maps CLI backends to the program they run.
var cliBinaries = map[string]string{
	"claude-cli":   "claude",
	"agy":          "agy",
	"opencode-cli": "opencode",
}

// CLIBinary returns the program name a CLI backend runs ("" for other backends).
func CLIBinary(backend string) string {
	return cliBinaries[CanonicalBackend(backend)]
}

// BackendKind returns "api", "local" or "cli" for a known backend, "" otherwise.
func BackendKind(backend string) string {
	if spec, ok := backendByID[CanonicalBackend(backend)]; ok {
		return spec.Kind
	}
	return ""
}

// IsLocalBackend reports whether the backend (with the endpoint config.json gives it) runs on
// this machine, so mail content never leaves it: Ollama, llama.cpp and llamafile on their
// default or a loopback endpoint, or an OpenAI-compatible server on a loopback endpoint.
// An empty backend means the configured agent.
func IsLocalBackend(aiCfg config.AIConfig, backend string) bool {
	return isLocalResolved(ProviderForBackend(aiCfg, backend))
}

// IsLocalProvider is IsLocalBackend for an exact provider config, e.g. cfg.Classifier or a triage
// job's provider, which may carry its own endpoint: only the endpoint that CompleterFor will
// actually call decides, never the agent's settings for the same backend name. A remote Ollama or
// OpenAI-compatible host is not local.
func IsLocalProvider(aiCfg config.AIConfig, p config.ProviderConfig) bool {
	return isLocalResolved(withConfiguredEndpoint(aiCfg, p))
}

func isLocalResolved(p config.ProviderConfig) bool {
	spec, ok := backendByID[p.Backend]
	if !ok {
		return false
	}
	switch {
	case spec.Kind == kindLocal:
		return p.Endpoint == "" || isLoopbackURL(p.Endpoint)
	case spec.ID == "openaicompat":
		return p.Endpoint != "" && isLoopbackURL(p.Endpoint)
	}
	return false
}

// CloudServiceName names the company/service a backend sends mail content to, for the consent
// sheet ("" for unknown backends).
func CloudServiceName(backend string) string {
	switch CanonicalBackend(backend) {
	case "claude-api":
		return "Anthropic (Claude API)"
	case "claude-cli":
		return "Anthropic (Claude Code CLI)"
	case "gemini-api":
		return "Google (Gemini API)"
	case "agy":
		return "Google (Antigravity CLI)"
	case "openai":
		return "OpenAI (ChatGPT API)"
	case "opencode-cli":
		return "OpenCode CLI"
	case "openaicompat":
		return "OpenAI-compatible server"
	case "deepseek":
		return "DeepSeek"
	case "groq":
		return "Groq"
	case "mistral":
		return "Mistral AI"
	case "zai":
		return "Z.ai"
	case "ollama":
		return "Ollama"
	case "llamacpp":
		return "llama.cpp"
	case "llamafile":
		return "llamafile"
	}
	return strings.TrimSpace(backend)
}

// BackendReady reports whether backend can run right now without a setup step, and if not, a
// Ready* code naming what is missing. It only looks at local state (CLI on disk, API key in the
// key file or environment, configured endpoint), never the network. An empty backend means the
// configured agent.
func BackendReady(aiCfg config.AIConfig, backend string) (bool, string) {
	p := ProviderForBackend(aiCfg, backend)
	if strings.TrimSpace(p.Backend) == "" {
		return false, ReadyNoBackend
	}
	spec, ok := backendByID[p.Backend]
	if !ok {
		return false, ReadyUnknownBackend
	}
	switch spec.Kind {
	case kindCLI:
		if (spec.ID == "agy" || spec.ID == "opencode-cli") && !aiCfg.AllowUnrestrictedCLI {
			return false, ReadyCLINotAllowed
		}
		if bin := cliBinaries[spec.ID]; bin != "" {
			if _, err := findCLI(bin); err != nil {
				return false, ReadyCLIMissing
			}
		}
		return true, ReadyOK
	case kindLocal:
		return true, ReadyOK
	}
	if spec.OfficialURL == "" && p.Endpoint == "" {
		return false, ReadyEndpointMissing
	}
	if len(spec.EnvKeys) > 0 && spec.PlaceholderKey == "" && spec.envKey() == "" {
		return false, ReadyKeyMissing
	}
	return true, ReadyOK
}

// ConsentGiven reports whether mail content may go to backend: local backends need no consent,
// cloud ones the user's stored OK (config ai.cloudConsentProviders).
func ConsentGiven(aiCfg config.AIConfig, backend string) bool {
	if strings.TrimSpace(backend) == "" {
		backend = aiCfg.Agent.Backend
	}
	if IsLocalBackend(aiCfg, backend) {
		return true
	}
	return slices.Contains(aiCfg.CloudConsentProviders, CanonicalBackend(backend))
}

// ConsentGivenFor is ConsentGiven for the exact provider config a background caller passes to
// CompleterFor (the classifier, a triage job's provider): a backend counts as local only when
// that provider's own endpoint is on this machine. An empty backend means the configured agent.
func ConsentGivenFor(aiCfg config.AIConfig, p config.ProviderConfig) bool {
	if strings.TrimSpace(p.Backend) == "" {
		p = ProviderForBackend(aiCfg, "")
	}
	if IsLocalProvider(aiCfg, p) {
		return true
	}
	return slices.Contains(aiCfg.CloudConsentProviders, CanonicalBackend(p.Backend))
}
