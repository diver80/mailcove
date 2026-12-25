package nativeui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
)

// The settings dialog writes only its own fields; keys go to the key file and apply at once.
func TestSettingsDialogSavesAIAndKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "")
	app, _, st := keymapApp(t)
	st.box.mu.Lock()
	st.box.cfg.Mailbox.ReadOnly = false
	st.box.cfg.Mailbox.TriageAccountIDs = []string{"acc1"}
	st.box.mu.Unlock()

	drawOnce(app, 1380, 1000)
	app.OpenSettings()
	if !app.modalOpen() || len(app.settings.providers) == 0 || len(app.settings.keys) == 0 {
		t.Fatalf("dialog not filled: %+v", app.settings)
	}
	tt := ui.NewTester(app.RenderMain, 1380, 1000)
	tt.Frame()
	if !tt.HasText("Darstellung & Sprache") || !tt.HasText("KI") || !tt.HasText("Geräte & MCP") {
		t.Fatalf("general tab / tab bar missing: %v", tt.Texts())
	}
	// Verify each settings tab renders its respective domain cleanly.
	tabChecks := []struct {
		tab  int
		want string
	}{
		{settingsTabCompose, "Textbausteine / Vorlagen"},
		{settingsTabFolders, "Ordner in der Seitenleiste (pro Postfach)"},
		{settingsTabPrivacy, "Browser-Vorschau (Split-Panel)"},
		{settingsTabAI, "API-Schlüssel"},
		{settingsTabIntegrations, "MCP-Config kopieren"},
	}
	for _, tc := range tabChecks {
		app.settings.tab = tc.tab
		app.NotifyUI()
		tt.Frame()
		if !tt.HasText(tc.want) {
			t.Fatalf("tab %d missing %q: %v", tc.tab, tc.want, tt.Texts())
		}
	}
	app.settings.tab = settingsTabAI
	app.NotifyUI()
	tt.Frame()
	if !tt.HasText("KI-Assistent") || !tt.HasText("KI-Triage") {
		t.Fatalf("sections missing on AI tab: %v", tt.Texts())
	}

	app.settings.std.backend = "claude-api"
	app.settings.std.model = "  claude-sonnet  "
	app.settings.customInstructions = "  Immer kurz und direkt antworten.  "
	app.settings.classifyAI = true
	app.settings.maxCalls = "12"
	app.settings.scanOnNewMail = false
	for i := range app.settings.keys {
		if app.settings.keys[i].envKey == "ANTHROPIC_API_KEY" {
			app.settings.keys[i].input = "sk-ant-test"
		}
	}
	// Out-of-range numbers are refused before anything is written.
	app.settings.scanDays = "999"
	if app.SaveSettings() || app.settings.err == "" {
		t.Fatal("invalid days must be refused")
	}
	if config.LookupAPIKey("ANTHROPIC_API_KEY") != "" {
		t.Fatal("nothing may be written when the form is invalid")
	}
	app.settings.scanDays = "14"
	if !app.SaveSettings() {
		t.Fatalf("save failed: %s", app.settings.err)
	}
	cfg, _ := st.box.load()
	if cfg.AI.Agent.Backend != "claude-api" || cfg.AI.Agent.Model != "claude-sonnet" || !cfg.AI.ClassifyWithAI ||
		cfg.AI.CustomInstructions != "Immer kurz und direkt antworten." ||
		cfg.AI.MaxAICallsPerScan != 12 || cfg.Mailbox.ScanOnNewMail || cfg.Mailbox.ScanDays != 14 {
		t.Fatalf("saved config = %+v / %+v", cfg.AI, cfg.Mailbox)
	}
	// Permissions belong to the add-on and stay as they were.
	if cfg.Mailbox.ReadOnly || len(cfg.Mailbox.TriageAccountIDs) != 1 {
		t.Fatalf("permissions changed: %+v", cfg.Mailbox)
	}
	if got := config.LookupAPIKey("ANTHROPIC_API_KEY"); got != "sk-ant-test" {
		t.Fatalf("key = %q", got)
	}

	// Removing a key.
	app.OpenSettings()
	for i := range app.settings.keys {
		if app.settings.keys[i].envKey == "ANTHROPIC_API_KEY" {
			if !app.settings.keys[i].set {
				t.Fatal("the stored key should show as set")
			}
			app.settings.keys[i].remove = true
		}
	}
	if !app.SaveSettings() || config.LookupAPIKey("ANTHROPIC_API_KEY") != "" {
		t.Fatal("key not removed")
	}
}

// One standard AI: the assistant, sorting and the scheduled triage follow it unless they get a
// provider of their own.
func TestSettingsStandardAIAndOwnProviders(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.Language = "en"
		cfg.AI.Default = config.ProviderConfig{Backend: "ollama", Model: "qwen3"}
		cfg.AI.Agent, cfg.AI.Classifier = cfg.AI.Default, cfg.AI.Default
	})
	app.direct.ux.aiReadyFn = func(config.AIConfig, string) (bool, string) { return true, "" }
	app.OpenSettings()
	s := &app.settings
	if s.asstCustom || s.clfCustom || s.std.backend != "ollama" {
		t.Fatalf("form: std=%+v asst=%v clf=%v", s.std, s.asstCustom, s.clfCustom)
	}
	s.tab = settingsTabAI
	s.triageOn = true
	s.job.on = true
	tt := ui.NewTester(func() {
		app.winW, app.winH = 1280, 900
		app.renderSettingsModal()
	}, 900, 2400)
	tt.Frame()
	for _, want := range []string{"Standard AI", "Own AI for assistant & writing", "Own AI for AI triage", "Uses the standard AI: ollama · qwen3"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q: %v", want, tt.Texts())
		}
	}

	// A new standard AI reaches every purpose without one of its own.
	s.std = settingsProvider{backend: "llamacpp", model: "gemma"}
	if !app.SaveSettings() {
		t.Fatalf("save: %s", s.err)
	}
	cfg, _ := app.box.load()
	want := config.ProviderConfig{Backend: "llamacpp", Model: "gemma"}
	if cfg.AI.Default != want || cfg.AI.Agent != want || cfg.AI.Classifier != want {
		t.Fatalf("standard AI not passed on: %+v", cfg.AI)
	}

	// The assistant gets its own; sorting keeps following the standard AI.
	app.OpenSettings()
	s.classifyAI = true
	s.asstCustom = true
	s.asst = settingsProvider{backend: "ollama", model: "llama3"}
	s.std = settingsProvider{backend: "llamacpp", model: "phi"}
	if !app.SaveSettings() {
		t.Fatalf("save: %s", s.err)
	}
	cfg, _ = app.box.load()
	if cfg.AI.Agent != (config.ProviderConfig{Backend: "ollama", Model: "llama3"}) || cfg.AI.Classifier != (config.ProviderConfig{Backend: "llamacpp", Model: "phi"}) {
		t.Fatalf("own assistant: %+v", cfg.AI)
	}
	app.OpenSettings()
	if !s.asstCustom || s.clfCustom || s.asst.backend != "ollama" {
		t.Fatalf("reopened: asst=%v %+v clf=%v", s.asstCustom, s.asst, s.clfCustom)
	}
}

// The panel's provider switch holds for the session, says so and can be saved as the standard AI.
func TestCopilotSessionProviderSave(t *testing.T) {
	app := newParityApp(t, nil, func(cfg *config.Config) {
		cfg.AI.Default = config.ProviderConfig{Backend: "ollama", Model: "qwen3"}
		cfg.AI.Agent, cfg.AI.Classifier = cfg.AI.Default, cfg.AI.Default
	})
	if app.copilotSessionOverride() {
		t.Fatalf("fresh app: %q %q vs %+v", app.agentBackend, app.agentModel, app.agentSaved)
	}
	app.agentModel = "llama3"
	if !app.copilotSessionOverride() || app.copilotSaveLabel() != "Als Standard speichern" {
		t.Fatal("session pick not flagged")
	}
	app.saveCopilotProvider()
	cfg, _ := app.box.load()
	want := config.ProviderConfig{Backend: "ollama", Model: "llama3"}
	if cfg.AI.Default != want || cfg.AI.Agent != want || cfg.AI.Classifier != want {
		t.Fatalf("saved: %+v", cfg.AI)
	}
	if app.copilotSessionOverride() {
		t.Fatal("still flagged after saving")
	}
	// Reset brings back the saved model.
	app.agentModel = "mistral"
	app.resetCopilotProvider(context.Background())
	if app.agentModel != "llama3" || app.copilotSessionOverride() {
		t.Fatalf("reset: %q", app.agentModel)
	}
}
