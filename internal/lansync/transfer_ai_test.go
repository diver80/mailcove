package lansync

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

func TestBuildBundleWithOptionsAIAndMobileRemap(t *testing.T) {
	cfg := config.Default()
	cfg.AI.Agent.Backend = "claude-cli"
	cfg.AI.CustomInstructions = "Be concise"
	cfg.AI.Endpoints = map[string]string{"openaicompat": "https://llm.internal/v1"}
	cfg.AI.AllowUnrestrictedCLI = true

	// Default BuildBundle does not include AI config or env keys.
	plain := BuildBundle(cfg, nil)
	if plain.AI != nil || len(plain.EnvKeys) != 0 {
		t.Fatalf("default BuildBundle must omit AI and EnvKeys, got AI=%v EnvKeys=%v", plain.AI, plain.EnvKeys)
	}

	// Opt-in IncludeAI captures AI config and configured API keys.
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-lan-test")
	withAI := BuildBundleWithOptions(cfg, nil, BundleOptions{IncludeAI: true})
	if withAI.AI == nil || withAI.AI.CustomInstructions != "Be concise" {
		t.Fatalf("expected AI config in opt-in bundle, got %+v", withAI.AI)
	}
	if withAI.EnvKeys["ANTHROPIC_API_KEY"] != "sk-ant-lan-test" {
		t.Fatalf("expected ANTHROPIC_API_KEY in opt-in bundle, got %v", withAI.EnvKeys)
	}

	// Importing desktop claude-cli onto mobile remaps to a usable API backend (claude-api) and clears AllowUnrestrictedCLI.
	mergedMobile := mergeImportedAI(config.Default().AI, *withAI.AI, withAI.EnvKeys, true)
	if mergedMobile.Agent.Backend != "claude-api" {
		t.Fatalf("expected mobile import to remap claude-cli -> claude-api, got %q", mergedMobile.Agent.Backend)
	}
	if mergedMobile.AllowUnrestrictedCLI {
		t.Fatal("expected AllowUnrestrictedCLI=false on mobile")
	}
	if mergedMobile.CustomInstructions != "Be concise" {
		t.Fatalf("expected custom instructions preserved, got %q", mergedMobile.CustomInstructions)
	}
	if mergedMobile.Endpoints["openaicompat"] != "https://llm.internal/v1" {
		t.Fatalf("expected custom endpoint preserved, got %v", mergedMobile.Endpoints)
	}

	// Importing onto desktop preserves claude-cli.
	mergedDesktop := mergeImportedAI(config.Default().AI, *withAI.AI, withAI.EnvKeys, false)
	if mergedDesktop.Agent.Backend != "claude-cli" {
		t.Fatalf("expected desktop import to keep claude-cli, got %q", mergedDesktop.Agent.Backend)
	}
}
