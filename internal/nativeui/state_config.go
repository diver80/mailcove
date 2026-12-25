package nativeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/theme"
)

// applyConfig installs a freshly loaded config (UI thread).
func (a *App) applyConfig(cfg config.Config) {
	keysChanged := !cfg.App.Keyboard.Equal(a.cfg.App.Keyboard)
	a.cfg = cfg
	a.keys = nil
	if keysChanged && a.onKeymapChanged != nil {
		a.onKeymapChanged()
	}
	a.readOnly = cfg.Mailbox.ReadOnly
	tc := cfg.Theme
	a.themeCfg.Store(&tc)
	norm := normalizeLangPref(cfg.Language)
	prevLang := a.lang
	a.langChoice = norm
	a.langLabel = langLabelForPref(norm)
	a.storeLang(resolveUILang(norm))
	if a.lang != prevLang {
		a.languageChanged()
	}
	if !a.hiddenCalsLoaded {
		a.hiddenCalsLoaded = true
		if len(cfg.App.HiddenCalendars) > 0 {
			a.hiddenCalendars = make(map[string]bool, len(cfg.App.HiddenCalendars))
			for _, id := range cfg.App.HiddenCalendars {
				if id != "" {
					a.hiddenCalendars[id] = true
				}
			}
		}
	}
	if !a.calViewLoaded {
		a.calViewLoaded = true
		a.calViewMode = calendarViewModeFromName(cfg.App.CalendarView)
	}
}

// syncCopilotFromConfig updates the Copilot sidebar's selected backend/model after settings save.
func (a *App) syncCopilotFromConfig(cfg config.Config) {
	want := ai.CanonicalBackend(cfg.AI.Agent.Backend)
	if want == "" {
		return
	}
	backendChanged := want != a.agentBackend
	a.agentBackend = want
	for lbl, id := range a.backendByLabel {
		if id == want {
			a.providerLabel = lbl
			break
		}
	}
	if m := strings.TrimSpace(cfg.AI.Agent.Model); m != "" {
		a.agentModel = m
	} else if backendChanged {
		a.agentModel = ""
	}
	a.agentSaved = config.ProviderConfig{Backend: want, Model: strings.TrimSpace(cfg.AI.Agent.Model)}
	a.LoadModelsAsync(context.Background())
}

// versionTag returns the formatted version label (e.g. "v0.7.13") or "" if unset.
func (a *App) versionTag() string {
	v := strings.TrimSpace(a.appVersion)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	return "v" + v
}

func (a *App) SetLanguage(pref string) {
	norm := normalizeLangPref(pref)
	resolved := resolveUILang(norm)
	a.langChoice = norm
	a.langLabel = langLabelForPref(norm)
	a.storeLang(resolved)

	a.cfg.Language = norm
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		c.Language = norm
		return nil
	}); err == nil {
		a.cfg = cfg
	}
	a.languageChanged()
}

// languageChanged re-localizes cached labels after a.lang changed (UI thread).
func (a *App) languageChanged() {
	resolved := a.uiLang()
	a.rebuildAccountLabels()
	a.quickRuleActionLabel = quickRuleActionLabelLang(a.quickRuleAction, resolved)
	for i := range a.inspectorContacts {
		if len(a.inspectorContacts[i].MissingFieldKeys) > 0 {
			lbls := make([]string, len(a.inspectorContacts[i].MissingFieldKeys))
			for j, k := range a.inspectorContacts[i].MissingFieldKeys {
				lbls[j] = contactFieldLabelLang(k, resolved)
			}
			a.inspectorContacts[i].MissingFields = lbls
		}
	}
	a.notifyTray()
	if a.onLangChanged != nil {
		a.onLangChanged()
	}
	a.notifyUI()
}

func (a *App) applyLanguageChoice(label string) {
	a.SetLanguage(langPrefForLabel(label))
}

func (a *App) rebuildAccountLabels() {
	allLbl := allAccountsLabelLang(a.uiLang())
	labels := []string{allLbl}
	idMap := map[string]string{allLbl: ""}
	for _, acc := range a.accounts {
		lbl := acc.Name
		if lbl == "" {
			lbl = acc.ID
		}
		labels = append(labels, lbl)
		idMap[lbl] = acc.ID
	}
	a.accountLabels = labels
	a.accountIDByLabel = idMap
}

func matchThemeLabel(tc config.ThemeConfig, choices []themeChoice) string {
	mode := strings.ToLower(strings.TrimSpace(tc.Mode))
	if mode == "auto" || mode == "" {
		return choices[0].Label
	}
	if mode == "omarchy" {
		return choices[1].Label
	}
	for _, c := range choices {
		if c.Mode == "preset" && c.Name == tc.Preset {
			return c.Label
		}
	}
	return choices[0].Label
}

func (a *App) applyThemeChoice(label string) {
	var picked *themeChoice
	for i := range a.themeChoices {
		if a.themeChoices[i].Label == label {
			picked = &a.themeChoices[i]
			break
		}
	}
	if picked == nil {
		return
	}
	a.themeLabel = picked.Label
	if picked.Mode == "preset" {
		a.cfg.Theme.Mode = "preset"
		a.cfg.Theme.Preset = picked.Name
	} else {
		a.cfg.Theme.Mode = picked.Mode
	}
	mode := picked.Mode
	name := picked.Name
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		if mode == "preset" {
			c.Theme.Mode = "preset"
			c.Theme.Preset = name
		} else {
			c.Theme.Mode = mode
		}
		return nil
	}); err == nil {
		a.cfg = cfg
	}
	tc := a.cfg.Theme
	a.themeCfg.Store(&tc)
	pal, src := theme.ResolveActive(a.cfg.Theme)
	a.applyPalette(pal, src)
	a.notifyUI()
}

// applyPalette installs pal if it differs from the active one (UI thread).
func (a *App) applyPalette(pal theme.Palette, src string) bool {
	if pal.Name == a.activePalette.Name && pal.Background == a.activePalette.Background && pal.Accent == a.activePalette.Accent {
		a.themeSource = src
		return false
	}
	a.activePalette = pal
	a.themeSource = src
	a.uiTheme.setPalette(pal)
	if a.composeOpen && a.composeUsingWYSIWYG() && a.composeEditor.Widget() != nil {
		a.composeEditor.UpdateTheme(a.composeThemePalette())
	}
	return true
}

func (a *App) layoutStateKey() string {
	return fmt.Sprintf("%v|%v|%v|%.0f|%.0f|%.0f|%.0f", a.hideSidebar, a.showCopilot, a.notifyEnabled, a.sidebarSplit, a.mailSplit, a.copilotSplit, a.composeMDSplit)
}

func (a *App) persistLayoutPrefs() {
	if a.opts.ConfigLoader == nil || a.opts.ConfigSaver == nil {
		return
	}
	a.lastLayoutKey = a.layoutStateKey()
	a.lastLayoutSaveAt = clockNow()
	hs := a.hideSidebar
	sc := a.showCopilot
	ne := a.notifyEnabled
	ss := a.sidebarSplit
	ms := a.mailSplit
	cs := a.copilotSplit
	mds := a.composeMDSplit

	a.cfg.App.HideSidebar = &hs
	a.cfg.App.ShowCopilot = &sc
	a.cfg.App.NotifyEnabled = &ne
	if ss > 0 {
		a.cfg.App.SidebarSplit = ss
	}
	if ms > 0 {
		a.cfg.App.MailSplit = ms
	}
	if cs > 0 {
		a.cfg.App.CopilotSplit = cs
	}
	if mds > 0 {
		a.cfg.App.ComposeMarkdownSplit = mds
	}
	a.updateConfigAsync(func(cfg *config.Config) error {
		hsCopy, scCopy, neCopy := hs, sc, ne
		cfg.App.HideSidebar = &hsCopy
		cfg.App.ShowCopilot = &scCopy
		cfg.App.NotifyEnabled = &neCopy
		if ss > 0 {
			cfg.App.SidebarSplit = ss
		}
		if ms > 0 {
			cfg.App.MailSplit = ms
		}
		if cs > 0 {
			cfg.App.CopilotSplit = cs
		}
		if mds > 0 {
			cfg.App.ComposeMarkdownSplit = mds
		}
		return nil
	})
}

func (a *App) maybePersistLayoutSplits() {
	k := a.layoutStateKey()
	if a.lastLayoutKey == "" {
		a.lastLayoutKey = k
		return
	}
	if k != a.lastLayoutKey && time.Since(a.lastLayoutSaveAt) >= 800*time.Millisecond {
		a.persistLayoutPrefs()
	}
}

// runThemeWatcher resolves the live (Omarchy/system) theme OFF the UI thread (it may shell out
// to `defaults read`) and only posts an update when the palette actually changed.
func (a *App) runThemeWatcher(ctx context.Context, every time.Duration) {
	defer safe.Recover("ui.themeWatcher")
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	lastKey := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		tc := a.themeCfg.Load()
		if tc == nil || tc.Mode == "preset" {
			lastKey = ""
			continue
		}
		var pal theme.Palette
		var src string
		if err := safe.Run("ui.themeWatcher.resolve", func() {
			pal, src = theme.ResolveActive(*tc)
		}); err != nil {
			continue
		}
		key := pal.Name + "|" + pal.Background + "|" + pal.Accent
		if key == lastKey {
			continue
		}
		lastKey = key
		a.emitUpdate(func() {
			if cur := a.themeCfg.Load(); cur != nil && cur.Mode != "preset" {
				a.applyPalette(pal, src)
			}
		})
	}
}
