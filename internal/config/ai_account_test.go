package config

import "testing"

func TestAIForAccountFallsBackToTheGlobalInstructions(t *testing.T) {
	cfg := Default()
	cfg.AI.CustomInstructions = "global"
	cfg.Direct.Accounts = []DirectAccount{{ID: "a", AIInstructions: " own "}, {ID: "b", AIInstructions: "  "}}
	for id, want := range map[string]string{"a": "own", "b": "global", "": "global", "gone": "global"} {
		if got := cfg.AIForAccount(id).CustomInstructions; got != want {
			t.Errorf("%q: %q, want %q", id, got, want)
		}
	}
	if cfg.AI.CustomInstructions != "global" {
		t.Error("the config itself changed")
	}
}
