package ai

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

// A job without a provider of its own uses the standard AI with its model; one with its own
// backend gets the cheap default model.
func TestSuggestProviderFollowsStandardAI(t *testing.T) {
	aiCfg := config.AIConfig{
		Default:    config.ProviderConfig{Backend: "ollama", Model: "qwen3"},
		Classifier: config.ProviderConfig{Backend: "gemini-api"},
	}
	if got := SuggestProvider(aiCfg, config.ProviderConfig{}); got.Backend != "ollama" || got.Model != "qwen3" {
		t.Fatalf("standard AI: %+v", got)
	}
	if got := SuggestProvider(aiCfg, config.ProviderConfig{Backend: "gemini-api"}); got.Backend != "gemini-api" || got.Model != classifierModel(config.ProviderConfig{Backend: "gemini-api"}) {
		t.Fatalf("own provider: %+v", got)
	}
	aiCfg.Default = config.ProviderConfig{}
	if got := SuggestProvider(aiCfg, config.ProviderConfig{}); got.Backend != "gemini-api" {
		t.Fatalf("without a standard AI the classifier's: %+v", got)
	}
}
