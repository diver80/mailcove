package nativeui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	anyllm "github.com/mozilla-ai/any-llm-go"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/lansync"
	"github.com/diver80/mailcove/internal/uniqueid"
)

// The app's settings: reading behavior, embedded Web Preview auto-link rules, AI providers and keys,
// triage scans, and the archive folder.

// settingsProvider is one provider form in Settings → AI & Sync.
type settingsProvider struct {
	backend, model, endpoint string
	models                   []string
	modelsKey                string
	modelsLoading            bool
	modelsSeq                uint64
	modelsErr                string
	modelCustom              bool
}

func (p *settingsProvider) config() config.ProviderConfig {
	return config.ProviderConfig{Backend: p.backend, Model: strings.TrimSpace(p.model), Endpoint: strings.TrimSpace(p.endpoint)}
}

func providerForm(p config.ProviderConfig) settingsProvider {
	return settingsProvider{backend: ai.CanonicalBackend(p.Backend), model: p.Model, endpoint: p.Endpoint}
}

// settingsReady is whether a provider can run here (ai.BackendReady), for its status line.
type settingsReady struct {
	ok   bool
	code string
}

type keyRow struct {
	backend string
	envKey  string
	set     bool   // a key is stored (env file or environment)
	input   string // a new key; "" keeps the stored one
	remove  bool
}

type accountFolderPref struct {
	custom       bool
	expanded     map[string]bool // clean folder path (lowercase) -> start expanded
	customPinned bool
	pinned       map[string]bool // top-level folder path (lowercase) -> always visible outside "More folders"
}

const (
	settingsTabGeneral      = 0
	settingsTabCompose      = 1
	settingsTabFolders      = 2
	settingsTabPrivacy      = 3
	settingsTabAI           = 4
	settingsTabAccounts     = 5
	settingsTabIntegrations = 6
	settingsTabKeyboard     = 7
)

type settingsUI struct {
	open bool
	// keepOriginalsAsk is the shorter time for originals the user is asked to confirm.
	keepOriginalsAsk int
	tab              int // 0: General, 1: Compose, 2: Folders, 3: Web & Images, 4: AI, 5: Accounts, 6: Devices & MCP, 7: Keyboard
	providers        []string

	markRead int // 0: at once, 1: after 3 s, 2: never

	// Keyboard: the draft of config.Keyboard, the action a key is being recorded for, and what the
	// last key was refused for (with the action that has it).
	keyboard     config.Keyboard
	recording    string
	recordRender int
	keyRefused   string
	keyClash     ui.KeyShortcut
	keyClashFor  string

	undoSendOpt int // 0: off, 1: 5s, 2: 10s, 3: 20s
	autoSaveOpt int // 0: off, 1: 15s, 2: 25s, 3: 60s
	templates   []config.ComposeTemplate
	newTplName  string
	newTplSubj  string
	newTplBody  string

	// Per-mailbox sidebar folder visibility & startup expansion preferences
	compactFolders  bool
	folderAccLabels []string
	folderAccByLbl  map[string]string
	folderAccLabel  string
	folderPrefs     map[string]*accountFolderPref

	linkPreviewEnabled  bool
	linkPreviewAutoLoad bool
	linkPreviewLayout   int // 0: side, 1: bottom
	linkPreviewRules    []config.LinkPreviewRule
	newRuleName         string
	newRuleSender       string
	newRuleURL          string
	allowedImageSenders []string
	cleanLinks          bool
	newImageSender      string

	// std is the standard AI; asst and clf are the assistant's and sorting's own provider, used
	// only when asstCustom / clfCustom is on.
	std            settingsProvider
	asst           settingsProvider
	asstCustom     bool
	clf            settingsProvider
	clfCustom      bool
	savedEndpoints map[string]string
	readyCache     map[string]settingsReady

	classifyAI          bool
	maxCalls            string
	allowCLI            bool
	customInstructions  string
	mcpMode             int // 0: read-only, 1: +drafts, 2: +writes
	mcpTargets          []mcpClientTarget
	mcpCmd              string
	mcpInstalled        map[string]bool
	mcpProbing          bool
	mcpProbed           bool
	mcpBusyID           string
	mcpProbeSeq         uint64
	mcpRestrictAccounts bool
	mcpAccounts         []mcpAccountRow

	scanOnNewMail       bool
	scanLimit, scanDays string
	job                 triageJobSettings
	triageAccounts      []triageAccountRow
	archiveDir          string

	keys          []keyRow
	apiKeysOpen   bool
	aiAdvOpen     bool
	triageAdvOpen bool
	err           string

	// Switches that used to live only in config.json, and the cloud AI services the user allowed.
	assistantOn   bool
	triageOn      bool
	readOnlyOn    bool
	readOnlyWas   bool // written back only when changed: adding an account lifts read-only meanwhile
	cloudConsents []string
	// baseline is settingsFingerprint right after OpenSettings: closing asks when it differs.
	baseline string

	// Encrypted LAN QR-code device transfer (Phase 3)
	lanSession      *lansync.Session
	backup          backupUI
	lanRemain       int // seconds left on lanSession (drives the countdown label)
	lanQRImg        ui.ImageSource
	lanImportURI    string
	lanIncludeAI    bool
	lanLiveScanOpen bool
	lanBusy         bool // a transfer or scan is running
	lanMsg          string
	lanErr          bool
}

// OpenSettings fills the dialog from config.json and the key store (UI thread).
// triageAccountRow is one "In KI-Sortierung einbeziehen" checkbox in the triage section.
type triageAccountRow struct {
	id, label string
	include   bool
}

// mcpAccountRow is one allowed-account checkbox in Settings → Devices & MCP.
type mcpAccountRow struct {
	id, label string
	allowed   bool
}

func (a *App) OpenSettings() {
	a.mailHandlerHint = "" // of an earlier visit
	cfg := a.cfg
	if a.opts.ConfigLoader != nil {
		if loaded, err := a.opts.ConfigLoader(); err == nil {
			cfg = loaded
		}
	}
	lpRules := make([]config.LinkPreviewRule, len(cfg.App.LinkPreview.Rules))
	copy(lpRules, cfg.App.LinkPreview.Rules)
	lpLayout := 0
	if cfg.App.LinkPreview.Layout == "bottom" {
		lpLayout = 1
	}
	savedEndpoints := make(map[string]string, len(cfg.AI.Endpoints)+2)
	for k, v := range cfg.AI.Endpoints {
		if ck := ai.CanonicalBackend(k); ck != "" && strings.TrimSpace(v) != "" {
			savedEndpoints[ck] = strings.TrimSpace(v)
		}
	}
	for _, p := range []config.ProviderConfig{cfg.AI.Default, cfg.AI.Agent, cfg.AI.Classifier} {
		if ck := ai.CanonicalBackend(p.Backend); ck != "" && strings.TrimSpace(p.Endpoint) != "" {
			if _, exists := savedEndpoints[ck]; !exists {
				savedEndpoints[ck] = strings.TrimSpace(p.Endpoint)
			}
		}
	}
	std := cfg.AI.Default
	if strings.TrimSpace(std.Backend) == "" {
		std = cfg.AI.Agent
	}
	s := settingsUI{
		open:                true,
		keyboard:            cloneKeyboard(cfg.App.Keyboard),
		linkPreviewEnabled:  cfg.App.LinkPreview.Enabled,
		linkPreviewAutoLoad: cfg.App.LinkPreview.AutoLoad,
		linkPreviewLayout:   lpLayout,
		linkPreviewRules:    lpRules,
		allowedImageSenders: append([]string(nil), cfg.App.AllowedImageSenders...),
		cleanLinks:          cfg.App.EffectiveCleanLinks(),
		std:                 providerForm(std),
		asst:                providerForm(cfg.AI.Agent),
		asstCustom:          cfg.AI.Agent.Backend != "" && !config.FollowsProvider(cfg.AI.Agent, std),
		savedEndpoints:      savedEndpoints,
		classifyAI:          cfg.AI.ClassifyWithAI,
		clf:                 providerForm(cfg.AI.Classifier),
		clfCustom:           cfg.AI.Classifier.Backend != "" && !config.FollowsProvider(cfg.AI.Classifier, std),
		maxCalls:            strconv.Itoa(cfg.AI.MaxAICallsPerScan),
		allowCLI:            cfg.AI.AllowUnrestrictedCLI,
		customInstructions:  cfg.AI.CustomInstructions,
		scanOnNewMail:       cfg.Mailbox.ScanOnNewMail,
		scanLimit:           strconv.Itoa(cfg.Mailbox.ScanLimit),
		scanDays:            strconv.Itoa(cfg.Mailbox.ScanDays),
		archiveDir:          cfg.Mailbox.ArchiveDir,
		assistantOn:         cfg.Features.Assistant,
		triageOn:            cfg.Features.Triage,
		readOnlyOn:          cfg.Mailbox.ReadOnly,
		readOnlyWas:         cfg.Mailbox.ReadOnly,
		cloudConsents:       append([]string(nil), cfg.AI.CloudConsentProviders...),
		aiAdvOpen:           cfg.AI.AllowUnrestrictedCLI,
	}
	for _, acc := range cfg.Direct.Accounts {
		label := acc.Name
		if label == "" {
			label = acc.Email
		}
		s.triageAccounts = append(s.triageAccounts, triageAccountRow{id: acc.ID, label: label, include: cfg.Mailbox.TriageIncludes(acc.ID)})
	}
	s.mcpRestrictAccounts = cfg.MCP.RestrictAccounts
	seenMCPAcc := map[string]bool{}
	for _, acc := range cfg.Direct.Accounts {
		if acc.ID == "" || seenMCPAcc[acc.ID] {
			continue
		}
		seenMCPAcc[acc.ID] = true
		label := acc.Name
		if label == "" {
			label = acc.Email
		}
		if acc.Email != "" && !strings.EqualFold(label, acc.Email) {
			label += " (" + acc.Email + ")"
		}
		s.mcpAccounts = append(s.mcpAccounts, mcpAccountRow{id: acc.ID, label: label, allowed: cfg.MCP.AccountAllowed(acc.ID)})
	}
	for _, acc := range a.accounts {
		if acc.ID == "" || seenMCPAcc[acc.ID] {
			continue
		}
		seenMCPAcc[acc.ID] = true
		label := acc.Name
		if label == "" {
			label = acc.ID
		}
		s.mcpAccounts = append(s.mcpAccounts, mcpAccountRow{id: acc.ID, label: label, allowed: cfg.MCP.AccountAllowed(acc.ID)})
	}
	switch cfg.App.EffectiveUndoSendSeconds() {
	case 0:
		s.undoSendOpt = 0
	case 10:
		s.undoSendOpt = 2
	case 20:
		s.undoSendOpt = 3
	default:
		s.undoSendOpt = 1
	}
	switch cfg.App.EffectiveDraftAutoSaveSeconds() {
	case 0:
		s.autoSaveOpt = 0
	case 15:
		s.autoSaveOpt = 1
	case 60:
		s.autoSaveOpt = 3
	default:
		s.autoSaveOpt = 2
	}
	s.templates = append([]config.ComposeTemplate(nil), cfg.App.ComposeTemplates...)
	switch cfg.App.MarkRead {
	case config.MarkReadDelay:
		s.markRead = 1
	case config.MarkReadNever:
		s.markRead = 2
	}
	for _, p := range ai.SupportedProviders(std.Backend, cfg.AI.Agent.Backend, cfg.AI.Classifier.Backend) {
		s.providers = append(s.providers, p.ID)
	}
	s.job = a.loadTriageJobSettings(cfg)
	if isMobileOS() {
		for _, p := range []*settingsProvider{&s.std, &s.asst, &s.clf} {
			if ai.IsCLIBackend(p.backend) {
				p.backend = ai.PreferredMobileBackend(nil)
				p.model = ""
				p.endpoint = s.savedEndpoints[p.backend]
			}
		}
	}
	if !s.asstCustom {
		s.asst = s.std
	}
	if !s.clfCustom {
		s.clf = s.std
	}
	for _, k := range ai.APIKeyNames() {
		s.keys = append(s.keys, keyRow{backend: k.Backend, envKey: k.EnvKey, set: config.LookupAPIKey(k.EnvKey) != ""})
	}

	// Populate per-mailbox sidebar folder preferences from config.json + known folders.
	s.compactFolders = cfg.App.EffectiveCompactFolders()
	s.folderPrefs = make(map[string]*accountFolderPref)
	s.folderAccByLbl = make(map[string]string)
	seenAcc := make(map[string]bool)
	addAcc := func(accID, name string) {
		if accID == "" || seenAcc[accID] {
			return
		}
		seenAcc[accID] = true
		lbl := strings.TrimSpace(name)
		if lbl == "" {
			lbl = a.accountDisplayName(accID)
		}
		if lbl == "" {
			lbl = accID
		}
		if _, dup := s.folderAccByLbl[lbl]; dup {
			lbl = lbl + " (" + accID + ")"
		}
		s.folderAccLabels = append(s.folderAccLabels, lbl)
		s.folderAccByLbl[lbl] = accID

		pref := &accountFolderPref{
			expanded: make(map[string]bool),
			pinned:   make(map[string]bool),
		}
		if paths, ok := cfg.App.ExpandedFolders[accID]; ok {
			pref.custom = true
			for _, p := range paths {
				pref.expanded[strings.ToLower(cleanFolderPath(p))] = true
			}
		} else {
			// Seed checkboxes with current live expanded state so toggling custom mode starts sensible.
			for _, p := range a.currentExpandedFolderPaths(accID) {
				pref.expanded[strings.ToLower(cleanFolderPath(p))] = true
			}
		}
		if paths, ok := cfg.App.PinnedFolders[accID]; ok {
			pref.customPinned = true
			for _, p := range paths {
				pref.pinned[strings.ToLower(cleanFolderPath(p))] = true
			}
		} else {
			ruleTargets := a.activeRuleTargetFolders(accID)
			for _, f := range a.topLevelFoldersForAccount(accID) {
				low := strings.ToLower(cleanFolderPath(f.Path))
				if isInboxFolder(f) || ruleTargets[low] {
					pref.pinned[low] = true
				}
			}
		}
		s.folderPrefs[accID] = pref
	}
	for _, acc := range a.accounts {
		addAcc(acc.ID, acc.Name)
	}
	for _, f := range a.folders {
		addAcc(f.AccountID, f.AccountName)
	}
	if len(s.folderAccLabels) > 0 {
		s.folderAccLabel = s.folderAccLabels[0]
	}
	s.mcpInstalled = make(map[string]bool)

	a.settings = s
	a.refreshSettingsAIReadiness()
	a.settings.baseline = settingsFingerprint(&a.settings)
	a.direct.ux.settingsConfirmOpen = false
}

// refreshSettingsAIReadiness drops the cached readiness of the providers in Settings → AI & Sync
// (after the CLI switch or a key changed).
func (a *App) refreshSettingsAIReadiness() {
	a.settings.readyCache = nil
}

// settingsProviderReady checks (locally, no network) whether a provider of the form can run here,
// for its status line. Results are cached per backend and endpoint.
func (a *App) settingsProviderReady(p *settingsProvider) (bool, string) {
	s := &a.settings
	key := p.backend + "|" + strings.TrimSpace(p.endpoint)
	if r, ok := s.readyCache[key]; ok {
		return r.ok, r.code
	}
	aiCfg := a.cfg.AI
	aiCfg.Agent = p.config()
	aiCfg.AllowUnrestrictedCLI = s.allowCLI
	var r settingsReady
	if fn := a.direct.ux.aiReadyFn; fn != nil {
		r.ok, r.code = fn(aiCfg, p.backend)
	} else {
		r.ok, r.code = ai.BackendReady(aiCfg, p.backend)
	}
	if s.readyCache == nil {
		s.readyCache = map[string]settingsReady{}
	}
	s.readyCache[key] = r
	return r.ok, r.code
}

// settingsAIConfig is the AI config as the form stands, for consent checks.
func (a *App) settingsAIConfig() config.AIConfig {
	s := &a.settings
	aiCfg := a.cfg.AI
	aiCfg.Default = s.std.config()
	aiCfg.Agent = s.settingsAssistant().config()
	aiCfg.Classifier = s.settingsClassifier().config()
	aiCfg.CloudConsentProviders = s.cloudConsents
	return aiCfg
}

// settingsAssistant / settingsClassifier are the providers the form gives each purpose.
func (s *settingsUI) settingsAssistant() *settingsProvider {
	if s.asstCustom {
		return &s.asst
	}
	return &s.std
}

func (s *settingsUI) settingsClassifier() *settingsProvider {
	if s.clfCustom {
		return &s.clf
	}
	return &s.std
}

func (a *App) probeMCPClientsBackground() {
	if a.settings.mcpProbing || a.updateUI == nil {
		return
	}
	a.settings.mcpProbing = true
	a.settings.mcpProbeSeq++
	seq := a.settings.mcpProbeSeq
	go func() {
		targets := mcpCurrentClientTargets()
		cmd := mailcoveMCPCommand()
		inst := make(map[string]bool, len(targets))
		for _, tg := range targets {
			inst[tg.ID] = isMCPServerInstalled(tg.ConfigPath)
		}
		a.emitUpdate(func() {
			a.settings.mcpProbing = false
			if seq != a.settings.mcpProbeSeq {
				return
			}
			a.settings.mcpTargets = targets
			a.settings.mcpCmd = cmd
			a.settings.mcpInstalled = inst
			a.settings.mcpProbed = true
		})
	}()
}

func (a *App) installMCPClientAsync(tg mcpClientTarget, cmd string, args []string) {
	if a.settings.mcpBusyID != "" {
		return
	}
	a.settings.mcpBusyID = tg.ID
	a.settings.mcpProbeSeq++
	go func() {
		err := installMCPServerConfig(tg.ConfigPath, cmd, args)
		installed := isMCPServerInstalled(tg.ConfigPath)
		a.emitUpdate(func() {
			a.settings.mcpBusyID = ""
			if a.settings.mcpInstalled == nil {
				a.settings.mcpInstalled = make(map[string]bool)
			}
			a.settings.mcpInstalled[tg.ID] = installed
			if err != nil {
				a.toast(a.tr("MCP-Einrichtung fehlgeschlagen: ", "MCP setup failed: ")+err.Error(), "error")
			} else {
				a.toast(a.trf("%s konfiguriert (Client ggf. neu starten)", "%s configured (restart client if open)", tg.Name), "success")
			}
		})
	}()
}

func parseBounded(raw string, lo, hi int) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

// SaveSettings writes config.json (only the fields of this dialog) and the key store (UI thread).
func (a *App) SaveSettings() bool {
	s := &a.settings
	s.err = ""
	maxCalls, ok1 := parseBounded(s.maxCalls, 1, 1000)
	limit, ok2 := parseBounded(s.scanLimit, 1, 200)
	days, ok3 := parseBounded(s.scanDays, 1, 365)
	if !ok1 || !ok2 || !ok3 {
		s.tab = settingsTabAI
		s.err = a.tr("Zahlen prüfen: KI-Aufrufe 1–1000, Mails pro Ordner 1–200, Tage 1–365.",
			"Check the numbers: AI calls 1–1000, emails per folder 1–200, days 1–365.")
		return false
	}
	job, jobErr := a.triageJobFromSettings(&s.job)
	if jobErr != nil && s.job.on {
		s.tab = settingsTabAI
		s.err = jobErr.Error()
		return false
	}
	if s.job.on && s.triageOn {
		// The job sends mails to its provider in the background: only a lasting OK helps.
		jobBackend := s.job.backend
		if jobBackend == "" {
			jobBackend = s.std.backend
		}
		aiCfg := a.settingsAIConfig()
		if jobBackend != "" && !aiConsentGiven(aiCfg, jobBackend) {
			ux := &a.direct.ux
			ux.consentOpen, ux.consentBackend = true, ai.CanonicalBackend(jobBackend)
			ux.consentRetry = func() { a.SaveSettings() }
			ux.consentPersist = true
			return false
		}
	}
	if s.classifyAI && s.triageOn {
		// Triage then sends mails to the classifier on its own: ask once before that starts.
		aiCfg := a.settingsAIConfig()
		if clf := s.settingsClassifier().backend; !aiConsentGiven(aiCfg, clf) {
			ux := &a.direct.ux
			ux.consentOpen, ux.consentBackend = true, ai.CanonicalBackend(clf)
			ux.consentRetry = func() { a.SaveSettings() }
			ux.consentPersist = true
			return false
		}
	}
	updates := map[string]string{}
	for _, k := range s.keys {
		switch {
		case strings.TrimSpace(k.input) != "":
			updates[k.envKey] = strings.TrimSpace(k.input)
		case k.remove:
			updates[k.envKey] = ""
		}
	}
	if len(updates) > 0 {
		if err := config.SetEnvFileKeys(updates); err != nil {
			s.err = a.tr("API-Schlüssel nicht gespeichert: ", "API keys not saved: ") + err.Error()
			return false
		}
	}
	cfg, err := a.updateConfig(func(cfg *config.Config) error {
		// Purposes without a provider of their own get the standard AI's.
		cfg.AI.Default = s.std.config()
		cfg.AI.Agent = s.settingsAssistant().config()
		cfg.AI.Classifier = s.settingsClassifier().config()
		if s.savedEndpoints == nil {
			s.savedEndpoints = make(map[string]string)
		}
		forms := []*settingsProvider{&s.std}
		if s.asstCustom {
			forms = append(forms, &s.asst)
		}
		if s.clfCustom && s.classifyAI {
			forms = append(forms, &s.clf)
		}
		set := map[string]bool{}
		for _, p := range forms {
			if p.backend == "" {
				continue
			}
			if ep := strings.TrimSpace(p.endpoint); ep != "" {
				s.savedEndpoints[p.backend] = ep
				set[p.backend] = true
			} else if !set[p.backend] {
				delete(s.savedEndpoints, p.backend)
			}
		}
		if len(s.savedEndpoints) > 0 {
			epCopy := make(map[string]string, len(s.savedEndpoints))
			for k, v := range s.savedEndpoints {
				if strings.TrimSpace(v) != "" {
					epCopy[k] = strings.TrimSpace(v)
				}
			}
			cfg.AI.Endpoints = epCopy
		} else {
			cfg.AI.Endpoints = nil
		}
		cfg.AI.ClassifyWithAI = s.classifyAI
		cfg.Features.Assistant = s.assistantOn
		cfg.Features.Triage = s.triageOn
		if s.readOnlyOn != s.readOnlyWas {
			cfg.Mailbox.ReadOnly = s.readOnlyOn
		}
		cfg.AI.CloudConsentProviders = append([]string(nil), s.cloudConsents...)
		cfg.AI.MaxAICallsPerScan = maxCalls
		cfg.AI.AllowUnrestrictedCLI = s.allowCLI
		cfg.AI.CustomInstructions = strings.TrimSpace(s.customInstructions)
		cfg.Mailbox.ScanOnNewMail = s.scanOnNewMail
		cfg.Mailbox.TriageExcludedAccountIDs = nil
		for _, row := range s.triageAccounts {
			if row.include {
				if !cfg.Mailbox.AccountEnabled(row.id) {
					cfg.Mailbox.TriageAccountIDs = append(cfg.Mailbox.TriageAccountIDs, row.id)
				}
			} else {
				cfg.Mailbox.TriageExcludedAccountIDs = append(cfg.Mailbox.TriageExcludedAccountIDs, row.id)
			}
		}
		cfg.Mailbox.ScanLimit = limit
		cfg.Mailbox.ScanDays = days
		if jobErr == nil {
			if len(cfg.Mailbox.TriageJobs) == 0 {
				if job.Enabled {
					cfg.Mailbox.TriageJobs = []config.TriageJob{job}
				}
			} else {
				cfg.Mailbox.TriageJobs[0] = job
			}
		} else if len(cfg.Mailbox.TriageJobs) > 0 {
			cfg.Mailbox.TriageJobs[0].Enabled = false
		}
		cfg.Mailbox.ArchiveDir = strings.TrimSpace(s.archiveDir)
		cfg.MCP.RestrictAccounts = s.mcpRestrictAccounts
		if s.mcpRestrictAccounts {
			allowed := make([]string, 0, len(s.mcpAccounts))
			for _, row := range s.mcpAccounts {
				if row.allowed {
					allowed = append(allowed, row.id)
				}
			}
			cfg.MCP.AllowedAccounts = allowed
		} else {
			cfg.MCP.AllowedAccounts = nil
		}
		cfg.App.MarkRead = [...]string{config.MarkReadOnOpen, config.MarkReadDelay, config.MarkReadNever}[min(max(s.markRead, 0), 2)]
		undoSec := [...]int{0, 5, 10, 20}[min(max(s.undoSendOpt, 0), 3)]
		autoSec := [...]int{0, 15, 25, 60}[min(max(s.autoSaveOpt, 0), 3)]
		cfg.App.UndoSendSeconds = &undoSec
		cfg.App.DraftAutoSaveSeconds = &autoSec
		tpls := make([]config.ComposeTemplate, 0, len(s.templates))
		for _, tpl := range s.templates {
			tpl.Name = strings.TrimSpace(tpl.Name)
			tpl.Subject = strings.TrimSpace(tpl.Subject)
			tpl.Body = strings.TrimSpace(tpl.Body)
			if tpl.Name != "" && tpl.Body != "" {
				tpls = append(tpls, tpl)
			}
		}
		cfg.App.ComposeTemplates = tpls
		layout := "side"
		if s.linkPreviewLayout == 1 {
			layout = "bottom"
		}
		rules := make([]config.LinkPreviewRule, 0, len(s.linkPreviewRules))
		for _, r := range s.linkPreviewRules {
			r.Name = strings.TrimSpace(r.Name)
			r.SenderPattern = strings.TrimSpace(r.SenderPattern)
			r.URLPattern = strings.TrimSpace(r.URLPattern)
			if r.URLPattern == "" {
				continue
			}
			if r.Name == "" {
				r.Name = r.URLPattern
			}
			rules = append(rules, r)
		}
		cfg.App.LinkPreview = config.LinkPreviewConfig{
			Enabled:  s.linkPreviewEnabled,
			AutoLoad: s.linkPreviewAutoLoad,
			Layout:   layout,
			Rules:    rules,
		}
		compactVal := s.compactFolders
		cfg.App.CompactFolders = &compactVal
		if len(s.folderPrefs) > 0 {
			expMap := make(map[string][]string)
			pinMap := make(map[string][]string)
			// Preserve any configured accounts not currently loaded in memory.
			for accID, paths := range cfg.App.ExpandedFolders {
				if _, managed := s.folderPrefs[accID]; !managed {
					expMap[accID] = append([]string(nil), paths...)
				}
			}
			for accID, paths := range cfg.App.PinnedFolders {
				if _, managed := s.folderPrefs[accID]; !managed {
					pinMap[accID] = append([]string(nil), paths...)
				}
			}
			for accID, pref := range s.folderPrefs {
				if pref.custom {
					// Preserve original folder path casing from known folders where available.
					canonByLow := make(map[string]string)
					for _, row := range a.expandableFoldersForAccount(accID) {
						cp := cleanFolderPath(row.Folder.Path)
						canonByLow[strings.ToLower(cp)] = cp
					}
					out := make([]string, 0, len(pref.expanded))
					for low, on := range pref.expanded {
						if !on {
							continue
						}
						if orig, ok := canonByLow[low]; ok {
							out = append(out, orig)
						} else {
							out = append(out, low)
						}
					}
					expMap[accID] = out
				}
				if pref.customPinned {
					canonByLow := make(map[string]string)
					for _, f := range a.topLevelFoldersForAccount(accID) {
						cp := cleanFolderPath(f.Path)
						canonByLow[strings.ToLower(cp)] = cp
					}
					out := make([]string, 0, len(pref.pinned))
					for low, on := range pref.pinned {
						if !on {
							continue
						}
						if orig, ok := canonByLow[low]; ok {
							out = append(out, orig)
						} else {
							out = append(out, low)
						}
					}
					pinMap[accID] = out
				}
			}
			if len(expMap) > 0 {
				cfg.App.ExpandedFolders = expMap
			} else {
				cfg.App.ExpandedFolders = nil
			}
			if len(pinMap) > 0 {
				cfg.App.PinnedFolders = pinMap
			} else {
				cfg.App.PinnedFolders = nil
			}
		}
		cfg.App.AllowedImageSenders = append([]string(nil), s.allowedImageSenders...)
		cleanLinks := s.cleanLinks
		cfg.App.CleanLinks = &cleanLinks
		cfg.App.Keyboard = cloneKeyboard(s.keyboard)
		// The switch saves itself in the background; this save must not bring back the old value.
		notify := a.notifyEnabled
		cfg.App.NotifyEnabled = &notify
		return nil
	})
	if err != nil {
		s.err = a.tr("Nicht gespeichert: ", "Not saved: ") + err.Error()
		return false
	}
	a.applyConfig(cfg)
	if !cfg.Features.Assistant {
		a.showCopilot = false
	}
	a.syncCopilotFromConfig(cfg)
	a.applyConfiguredFolderCollapse()
	a.preview.layout = cfg.App.LinkPreview.Layout
	if a.selectedMsg != nil {
		a.preview.msgID = "" // re-evaluate auto-preview rules for the currently open mail
		a.syncPreviewForMessage(a.selectedMsg)
	}
	a.stopLANQRSession()
	s.open = false
	a.toast(a.tr("Einstellungen gespeichert", "Settings saved"), "success")
	return true
}

func (a *App) settingsSection(title string) {
	ui.Column().Style(style.Width(style.Fill), style.Margin(10, 0, 2, 0), style.Gap(4)).Children(func() {
		ui.Text(title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent))
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(withAlpha(style.Palette.Border, 0.7)))
	})
}

func (a *App) settingsLabel(label string) {
	ui.Text(label).Style(style.FontSize(12), style.Width(150), style.TextColor(style.Palette.TextMuted))
}

func (a *App) renderSettingsModal() {
	s := &a.settings
	wasOpen := s.open
	maxScrollH := float32(560)
	if a.winH > 0 {
		maxScrollH = min(560, max(220, a.winH-220))
	}
	a.modal(&s.open, func() {
		ui.Column().Style(style.Width(a.modalW(760)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10)).Children(func() {
			a.modalHeader("set-x", iconSettings, a.tr("Einstellungen", "Settings"), "", func() {
				if v := a.versionTag(); v != "" {
					ui.Text(v).Style(style.FontSize(10.5), style.TextColor(withAlpha(style.Palette.TextMuted, 0.72)), style.SingleLine(true))
				}
			}, func() {
				a.requestCloseSettings()
			})
			type tabSpec struct {
				id    int
				label string
			}
			tabs := []tabSpec{
				{settingsTabGeneral, a.tr("Allgemein", "General")},
			}
			if a.isDirectMode() {
				tabs = append(tabs, tabSpec{settingsTabAccounts, a.tr("Konten", "Accounts")})
			}
			tabs = append(tabs,
				tabSpec{settingsTabCompose, a.tr("Verfassen", "Compose")},
				tabSpec{settingsTabFolders, a.tr("Ordner", "Folders")},
				tabSpec{settingsTabPrivacy, a.tr("Web & Bilder", "Web & Images")},
				tabSpec{settingsTabAI, a.tr("KI", "AI")},
				tabSpec{settingsTabIntegrations, a.tr("Geräte & MCP", "Devices & MCP")},
			)
			if !a.isPhone() {
				tabs = append(tabs, tabSpec{settingsTabKeyboard, a.tr("Tastatur", "Keyboard")})
			}
			tabLabels := make([]string, len(tabs))
			selIdx := 0
			for i, tb := range tabs {
				tabLabels[i] = tb.label
				if tb.id == s.tab {
					selIdx = i
				}
			}
			a.pillTabs("set-tabs", &selIdx, tabLabels, true, a.isPhone(), func(i int) {
				if i >= 0 && i < len(tabs) {
					prevTab := s.tab
					s.tab = tabs[i].id
					s.stopRecordingKey()
					if s.tab == settingsTabAccounts && prevTab != settingsTabAccounts {
						a.initDirectTabState(a.direct.tab)
					}
				}
			})
			ui.Divider()
			sc := ui.ScrollView().Key(fmt.Sprintf("set-scroll-%d", s.tab)).TrackScroll(ensureScroll(&a.widgets.settingsScroll)).Style(style.Width(style.Fill), style.MaxHeight(maxScrollH))
			if s.tab == settingsTabAccounts {
				sc = sc.TrackScroll(ensureScroll(&a.widgets.directScroll))
			}
			sc.Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(0, 6, 0, 0)).Children(func() {
					a.renderSettingsBody()
				})
			})
			if s.err != "" && s.tab != settingsTabAccounts {
				ui.Text(s.err).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			}
			ui.Divider()
			if s.tab == settingsTabAccounts {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Icon(iconLock).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
					ui.Text(a.tr("Passwörter & OAuth-Tokens werden sicher im System-Schlüsselbund gespeichert.", "Passwords & OAuth tokens are stored securely in your system keychain.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
					ui.Button(a.tr("Diagnose-Log kopieren", "Copy Diag Log")).Key("set-diag-copy").
						Tooltip(a.tr("Kopiert das Verbindungs- & Sync-Log (ohne Passwörter/Tokens) in die Zwischenablage", "Copy account connection & sync log (without passwords/tokens) to clipboard")).OnClick(func() {
						defer a.notifyUI()
						a.copyAccountDiagLog()
					})
					ui.Button(a.tr("Schließen", "Close")).Key("set-close").OnClick(func() {
						a.requestCloseSettings()
						a.notifyUI()
					})
				})
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Spacer()
					ui.Button(a.tr("Abbrechen", "Cancel")).Key("set-cancel").OnClick(func() {
						a.stopLANQRSession()
						s.open = false
						a.notifyUI()
					})
					ui.PrimaryButton(a.tr("Speichern", "Save")).Key("set-save").OnClick(func() {
						a.SaveSettings()
						a.notifyUI()
					})
				})
			}
		})
	}, func() {
		// Esc or a click outside: same question as the ✕ when something is unsaved.
		a.requestCloseSettings()
	})
	if wasOpen && !s.open && s.lanSession != nil {
		a.stopLANQRSession()
	}
}

// syncSettingsReadOnly keeps the open Settings dialog's read-only checkbox in step with the real
// mailbox state (UI thread). The flag can change underneath an open dialog (first account added
// in the accounts tab, LAN import, another process): an untouched checkbox follows it, a toggled
// one keeps the user's choice but compares against the new state when saving.
func (a *App) syncSettingsReadOnly() {
	s := &a.settings
	if s.readOnlyWas == a.readOnly {
		return
	}
	wasClean := !a.settingsDirty()
	if s.readOnlyOn == s.readOnlyWas {
		s.readOnlyOn = a.readOnly
	}
	s.readOnlyWas = a.readOnly
	if wasClean && s.baseline != "" {
		// Following the real state is not an unsaved edit.
		s.baseline = settingsFingerprint(s)
	}
}

func (a *App) renderSettingsBody() {
	s := &a.settings
	a.syncSettingsReadOnly()
	field := func(key, label string, body func()) {
		if a.isPhone() {
			// Too narrow for label and control side by side: the control goes below.
			ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(body)
			})
			return
		}
		ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			a.settingsLabel(label)
			body()
		})
	}
	note := func(text string, color style.Color) {
		ui.Text(text).Style(style.FontSize(11.5), style.TextColor(color))
	}

	switch s.tab {
	case settingsTabAccounts:
		a.renderDirectContent()
	case settingsTabGeneral:
		a.settingsSection(a.tr("Darstellung & Sprache", "Appearance & Language"))
		field("set-lang", a.tr("Sprache", "Language"), func() {
			a.selectValue(a.langLabel, langChoiceLabels(), func(v string) {
				a.langLabel = v
				a.applyLanguageChoice(v)
			}).Key("set-lang-s").Style(style.Grow(1))
		})
		field("set-theme", a.tr("Design", "Theme"), func() {
			a.selectValue(a.themeLabel, a.themeLabelList(), func(v string) {
				a.applyThemeChoice(v)
			}).Key("set-theme-s").Style(style.Grow(1))
		})
		field("set-style-body", a.tr("Mail-Inhalt einfärben", "Recolor mail bodies"), func() {
			sbSig := ui.NewSignal(a.cfg.Theme.StyleBody)
			ui.Checkbox(sbSig, a.tr("HTML-Mails an App-Theme anpassen", "Adapt HTML emails to app theme")).Key("set-style-body-c").OnChange(func() {
				v := sbSig.Peek()
				a.cfg.Theme.StyleBody = v
				if cfg, err := a.updateConfig(func(c *config.Config) error {
					c.Theme.StyleBody = v
					return nil
				}); err == nil {
					a.applyConfig(cfg)
				}
				a.readerBody = readerBody{}
				a.notifyUI()
			})
		})

		field("set-text-size", a.tr("Textgröße", "Text size"), func() {
			// Applies and saves at once, like the theme: zooms the whole window.
			labels, values := a.textScaleChoices()
			cur := a.cfg.App.EffectiveTextScale()
			sel := labels[0]
			for i, v := range values {
				if v == cur {
					sel = labels[i]
				}
			}
			a.selectValue(sel, labels, func(picked string) {
				for i, l := range labels {
					if l != picked {
						continue
					}
					v := values[i]
					if cfg, err := a.updateConfig(func(c *config.Config) error {
						c.App.TextScale = v
						return nil
					}); err == nil {
						a.applyConfig(cfg)
					} else {
						a.cfg.App.TextScale = v
					}
				}
			}).Key("set-text-size-s").Style(style.Grow(1), style.MinWidth(0))
		})

		field("set-list-snippet", a.tr("Mail-Liste", "Mail list"), func() {
			// Saved at once, like "Recolor mail bodies".
			onSig := ui.NewSignal(a.cfg.App.EffectiveListSnippets())
			ui.Checkbox(onSig, a.tr("Vorschauzeile in der Liste", "Preview line in the list")).Key("set-list-snippet-c").OnChange(func() {
				v := onSig.Peek()
				a.cfg.App.ListSnippets = &v
				if cfg, err := a.updateConfig(func(c *config.Config) error {
					vc := v
					c.App.ListSnippets = &vc
					return nil
				}); err == nil {
					a.applyConfig(cfg)
				}
				a.notifyUI()
			})
		})

		a.renderMailHandlerSettings(field, note)

		a.settingsSection(a.tr("Benachrichtigungen", "Notifications"))
		field("set-notify", a.tr("Neue Mails & Termine", "New mail & events"), func() {
			// Applies at once and is saved like the toolbar/tray toggle (also on phones).
			a.checkbox(&a.notifyEnabled, a.tr("Systembenachrichtigungen anzeigen", "Show system notifications"), func(bool) {
				a.persistLayoutPrefs()
			}).Key("set-notify-c")
		})
		a.renderSystemNotifyHint()
		a.renderQuietHoursSettings(field, note)
		field("set-remind", a.tr("Termin-Erinnerung", "Event reminder"), func() {
			// Applies at once: events without a reminder of their own (Google, subscriptions) and
			// new events use it.
			labels := []string{a.tr("Keine", "None"), "5 Min.", "10 Min.", "15 Min.", "30 Min.", a.tr("1 Std.", "1 hr")}
			values := []int{0, 5, 10, 15, 30, 60}
			cur := a.cfg.App.EffectiveEventReminderMinutes()
			sel := labels[3]
			for i, v := range values {
				if v == cur {
					sel = labels[i]
				}
			}
			a.selectValue(sel, labels, func(picked string) {
				for i, l := range labels {
					if l != picked {
						continue
					}
					v := values[i]
					a.cfg.App.EventReminderMinutes = &v
					if cfg, err := a.updateConfig(func(c *config.Config) error {
						vc := v
						c.App.EventReminderMinutes = &vc
						return nil
					}); err == nil {
						a.applyConfig(cfg)
					}
				}
			}).Key("set-remind-s").Style(style.Grow(1), style.MinWidth(0))
		})
		note(a.tr("Gilt für Termine ohne eigene Erinnerung (z. B. Google und Kalender-Abos) und als Vorgabe für neue Termine. Abgesagte Termine erinnern nicht.", "Applies to events without a reminder of their own (e.g. Google and subscriptions) and as the preset for new events. Declined events do not remind."), style.Palette.TextMuted)
		a.renderBackgroundRunStatus(field)

		a.settingsSection(a.tr("Lesen", "Reading"))
		field("set-read", a.tr("Als gelesen markieren", "Mark as read"), func() {
			a.segmented(&s.markRead, a.tr("Beim Öffnen", "On open"), a.tr("Nach 3 Sekunden", "After 3 seconds"), a.tr("Nie", "Never")).Key("set-read-s")
		})
		field("set-codes", a.tr("Anmeldecodes", "Sign-in codes"), func() {
			// Applies at once, like the notification settings.
			configCheckbox(a.cfg.App.ArchiveCopiedCodes, a.tr("Code-Mails nach dem Kopieren archivieren", "Archive code mails after copying"), func(v bool) {
				if cfg, err := a.updateConfig(func(c *config.Config) error {
					c.App.ArchiveCopiedCodes = v
					return nil
				}); err == nil {
					a.applyConfig(cfg)
				}
				a.notifyUI()
			}).Key("set-codes-c")
		})
		if a.cfg.App.ArchiveCopiedCodes {
			note(a.tr("10 Minuten nach dem Kopieren. Mails mit Stern oder Antwort und zurückgestellte bleiben im Posteingang. Rückgängig geht unter Aktivität.", "10 minutes after copying. Starred and snoozed mails and those you replied to stay in the inbox. Undo is in Activity."), style.Palette.TextMuted)
		}
		a.checkbox(&s.readOnlyOn, a.tr("Nur-lesen-Modus: MailCove ändert nichts in deinen Postfächern", "Read-only mode: MailCove changes nothing in your mailboxes")).Key("set-readonly")
		if s.readOnlyOn {
			note(a.tr("Mails bleiben ungelesen; Verschieben, Löschen und Senden sind gesperrt.", "Emails stay unread; moving, deleting and sending are blocked."), style.Palette.Warning)
		}

		a.settingsSection(a.tr("Speicherplatz", "Storage"))
		a.renderKeepOriginals(field, note)

		a.settingsSection(a.tr("Archiv", "Archive"))
		field("set-arch", a.tr("Archiv-Ordner", "Archive folder"), func() {
			a.textInput(&s.archiveDir).Key("set-arch-i").Style(style.Grow(1))
		})

		a.settingsSection(a.tr("Über MailCove", "About MailCove"))
		if v := a.versionTag(); v != "" {
			field("set-about-ver", a.tr("Version", "Version"), func() {
				ui.Text("MailCove "+v).Key("set-about-ver-t").Style(style.FontSize(12.5), style.TextColor(style.Palette.Text)).Selectable()
			})
		}
		a.renderSettingsUpdates(field, note)
		a.renderSettingsDiagnostics(field, note)

	case settingsTabCompose:
		a.settingsSection(a.tr("Verfassen, Undo-Send & Auto-Save", "Compose, Undo Send & Auto-Save"))
		field("set-undo-send", a.tr("Senden rückgängig (Verzögerung)", "Undo Send delay"), func() {
			a.segmented(&s.undoSendOpt, a.tr("Sofort", "Off (0s)"), "5 s", "10 s", "20 s").Key("set-undo-sends")
		})
		field("set-auto-save", a.tr("Entwurf Auto-Save", "Draft auto-save"), func() {
			a.segmented(&s.autoSaveOpt, a.tr("Aus", "Off"), "15 s", "25 s", "60 s").Key("set-auto-saves")
		})

		a.settingsSection(a.tr("Textbausteine / Vorlagen", "Snippets / Templates"))
		ui.Column().Key("set-tpl-box").Style(style.Width(style.Fill), style.Gap(6), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
			ui.Text(a.tr("Vorlagen lassen sich im Verfassen-Fenster direkt am Cursor einfügen.", "Templates can be inserted directly at the cursor while composing.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			if len(s.templates) == 0 {
				ui.Text(a.tr("Noch keine Vorlagen angelegt.", "No templates added yet.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			} else {
				for i, tpl := range s.templates {
					idx := i
					ui.Row().Key(fmt.Sprintf("set-tpl-%d", idx)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text(tpl.Name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Width(140), style.SingleLine(true))
						ui.Text(strings.ReplaceAll(tpl.Body, "\n", " ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
						ui.Button("✕").Key(fmt.Sprintf("set-tpl-del-%d", idx)).Style(style.Padding(1, 6)).OnClick(func() {
							if idx < len(s.templates) {
								s.templates = append(s.templates[:idx], s.templates[idx+1:]...)
								a.notifyUI()
							}
						})
					})
				}
			}
			ui.Divider()
			ui.Row().Key("set-tpl-add-hdr").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
				a.textInput(&s.newTplName).Placeholder(a.tr("Vorlagenname…", "Template name…")).Key("set-tpl-nn").Style(style.Width(160))
				a.textInput(&s.newTplSubj).Placeholder(a.tr("Betreff (optional)…", "Subject (optional)…")).Key("set-tpl-ns").Style(style.Grow(1))
			})
			ui.Row().Key("set-tpl-add-b").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.End)).Children(func() {
				a.textArea(&s.newTplBody).Placeholder(a.tr("Vorlagentext…", "Template text…")).Key("set-tpl-nb").Style(style.Grow(1), style.Height(54))
				ui.Button(a.tr("+ Vorlage", "+ Template")).Key("set-tpl-add").Style(style.Padding(4, 9)).OnClick(func() {
					name := strings.TrimSpace(s.newTplName)
					body := strings.TrimSpace(s.newTplBody)
					if name != "" && body != "" {
						s.templates = append(s.templates, config.ComposeTemplate{
							ID:      uniqueid.New("tpl-"),
							Name:    name,
							Subject: strings.TrimSpace(s.newTplSubj),
							Body:    body,
						})
						s.newTplName = ""
						s.newTplSubj = ""
						s.newTplBody = ""
						a.notifyUI()
					}
				})
			})
		})

	case settingsTabFolders:
		a.settingsSection(a.tr("Ordner in der Seitenleiste (pro Postfach)", "Sidebar folders (per mailbox)"))
		a.checkbox(&s.compactFolders, a.tr(
			"Kompakte Ordneransicht (weniger genutzte Ordner unter „Weitere Ordner“ einklappen)",
			"Compact folder view (collapse less-used folders into “More folders”)",
		)).Key("set-fld-compact")

		note(a.tr(
			"Zeigt pro Postfach nur Posteingang (INBOX) und aktive Filterregel-Zielordner direkt an. Archiv, Entwürfe, Gesendet, Papierkorb & Co. bleiben eingeklappt unter „Weitere Ordner“ — ideal auf Handy & Desktop bei mehreren Konten.",
			"Shows only INBOX and active filter-rule target folders directly per mailbox. Archives, Drafts, Sent, Trash, etc. stay collapsed inside “More folders” — keeping all accounts visible on phone & desktop.",
		), style.Palette.TextMuted)
		if len(s.folderAccLabels) == 0 {
			note(a.tr("Noch keine Postfächer geladen. Verbinde zuerst ein E-Mail-Konto.", "No mailboxes loaded yet. Connect an email account first."), style.Palette.TextMuted)
			return
		}
		if len(s.folderAccLabels) > 1 {
			field("set-fld-acc", a.tr("Postfach", "Mailbox"), func() {
				a.selectBox(&s.folderAccLabel, s.folderAccLabels).Key("set-fld-accs").Style(style.Grow(1))
			})
		}
		accID := s.folderAccByLbl[s.folderAccLabel]
		if pref, ok := s.folderPrefs[accID]; ok {
			if s.compactFolders {
				ui.Column().Key("set-pin-box-"+accID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
						a.checkbox(&pref.customPinned, a.tr("Immer sichtbare Ordner manuell wählen", "Customize always-visible folders")).Key("set-pin-cust-" + accID)
						ui.Spacer()
						if pref.customPinned {
							ui.Button(a.tr("Auto (INBOX + Regeln)", "Auto (INBOX + rules)")).Key("set-pin-rst-" + accID).Style(style.Padding(2, 8)).OnClick(func() {
								pref.customPinned = false
								a.notifyUI()
							})
						}
					})
					if pref.customPinned {
						roots := a.topLevelFoldersForAccount(accID)
						ruleTargets := a.activeRuleTargetFolders(accID)
						ui.Divider()
						ui.ScrollView().Key("set-pin-scroll-"+accID).TrackScroll(a.scrollState("set-pin-scroll-"+accID)).Style(style.MaxHeight(180), style.Width(style.Fill)).Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
								for _, f := range roots {
									cp := cleanFolderPath(f.Path)
									low := strings.ToLower(cp)
									lbl := f.Name
									if lbl == "" {
										lbl = cp
									}
									if isInboxFolder(f) {
										ui.Checkbox(ui.NewSignal(true), lbl+a.tr(" (immer sichtbar)", " (always visible)")).Key("set-pin-c-" + accID + "-" + low).Disabled(true)
										continue
									}
									if ruleTargets[low] {
										lbl += a.tr(" (Regelziel)", " (rule target)")
									}
									lowKey := low
									chkSig := ui.NewSignal(pref.pinned[lowKey])
									ui.Checkbox(chkSig, lbl).Key("set-pin-c-" + accID + "-" + lowKey).OnChange(func() {
										if chkSig.Peek() {
											pref.pinned[lowKey] = true
										} else {
											delete(pref.pinned, lowKey)
										}
										a.notifyUI()
									})
								}
							})
						})
					}
				})
			}

			ui.Column().Key("set-fld-box-"+accID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					a.checkbox(&pref.custom, a.tr("Aufgeklappte Unterordner beim Start festlegen", "Custom expanded subfolders on startup")).Key("set-fld-cust-" + accID)
					ui.Spacer()
					ui.Button(a.tr("Aktuelle Sidebar übernehmen", "Use current sidebar")).Key("set-fld-cap-" + accID).Style(style.Padding(2, 8)).OnClick(func() {
						pref.custom = true
						pref.expanded = make(map[string]bool)
						for _, p := range a.currentExpandedFolderPaths(accID) {
							pref.expanded[strings.ToLower(cleanFolderPath(p))] = true
						}
						a.notifyUI()
					})
					if pref.custom {
						ui.Button(a.tr("Standard", "Reset")).Key("set-fld-rst-" + accID).Style(style.Padding(2, 8)).OnClick(func() {
							pref.custom = false
							a.notifyUI()
						})
					}
				})
				if pref.custom {
					rows := a.expandableFoldersForAccount(accID)
					if len(rows) == 0 {
						note(a.tr("Dieses Postfach hat keine Ordner mit Unterordnern.", "This mailbox has no folders with subfolders."), style.Palette.TextMuted)
					} else {
						ui.Divider()
						ui.ScrollView().Key("set-fld-scroll-"+accID).TrackScroll(a.scrollState("set-fld-scroll-"+accID)).Style(style.MaxHeight(180), style.Width(style.Fill)).Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
								for _, row := range rows {
									cp := cleanFolderPath(row.Folder.Path)
									lowKey := strings.ToLower(cp)
									chkSig := ui.NewSignal(pref.expanded[lowKey])
									lbl := row.Folder.Name
									if lbl == "" {
										lbl = cp
									}
									if row.Depth > 0 {
										lbl = strings.Repeat("   ", row.Depth) + "↳ " + lbl
									}
									ui.Row().Key("set-fld-r-"+accID+"-"+lowKey).Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
										ui.Checkbox(chkSig, lbl).Key("set-fld-c-" + accID + "-" + lowKey).OnChange(func() {
											if chkSig.Peek() {
												pref.expanded[lowKey] = true
											} else {
												delete(pref.expanded, lowKey)
											}
											a.notifyUI()
										})
									})
								}
							})
						})
					}
				}
			})
		}

	case settingsTabPrivacy:
		a.settingsSection(a.tr("Links", "Links"))
		a.checkbox(&s.cleanLinks, a.tr("Tracking-Parameter aus Links entfernen (utm_…, fbclid)", "Remove tracking parameters from links (utm_…, fbclid)")).Key("set-clean-links")
		note(a.tr(
			"Gilt beim Öffnen und Kopieren von Links aus Mails. Anmelde-, Abmelde- und signierte Links bleiben unverändert.",
			"Applies when links from mails are opened or copied. Sign-in, unsubscribe and signed links stay unchanged.",
		), style.Palette.TextMuted)
		a.settingsSection(a.tr("Externe Bilder — Erlaubte Absender", "Remote Images — Allowed Senders"))
		note(a.tr(
			"Externe Bilder sind aus Datenschutzgründen standardmäßig blockiert. Für diese Absender werden Bilder automatisch geladen.",
			"Remote images are blocked by default for privacy. Images from these senders load automatically.",
		), style.Palette.TextMuted)
		ui.Column().Key("set-img-allow").Style(style.Width(style.Fill), style.Gap(4), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
			if len(s.allowedImageSenders) == 0 {
				ui.Text(a.tr("Noch keine Absender freigegeben.", "No senders allowed yet.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			} else {
				for i, em := range s.allowedImageSenders {
					idx := i
					ui.Row().Key(fmt.Sprintf("set-imgr-%d", idx)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Text(em).Style(style.FontSize(12), style.Grow(1), style.SingleLine(true))
						ui.Button("✕").Key(fmt.Sprintf("set-imgd-%d", idx)).Style(style.Padding(1, 6)).OnClick(func() {
							if idx < len(s.allowedImageSenders) {
								s.allowedImageSenders = append(s.allowedImageSenders[:idx], s.allowedImageSenders[idx+1:]...)
								a.notifyUI()
							}
						})
					})
				}
			}
			ui.Divider()
			ui.Row().Key("set-img-add").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				addSender := func() {
					if strings.TrimSpace(s.newImageSender) == "" {
						return
					}
					em := extractSenderEmail(s.newImageSender)
					dup := false
					for _, existing := range s.allowedImageSenders {
						if strings.EqualFold(existing, em) {
							dup = true
							break
						}
					}
					if em != "" && !dup {
						s.allowedImageSenders = append(s.allowedImageSenders, em)
					}
					s.newImageSender = ""
					a.notifyUI()
				}
				in := a.textInput(&s.newImageSender).Placeholder(a.tr("absender@domain.de", "sender@domain.com"))
				in.OnSubmit(addSender)
				in.Key("set-img-in").Style(style.Grow(1))
				ui.Button(a.tr("+ Hinzufügen", "+ Add")).Key("set-img-addb").Style(style.Padding(3, 8)).OnClick(addSender)
			})
		})

		a.settingsSection(a.tr("Browser-Vorschau (Split-Panel)", "Browser Preview (Split Panel)"))
		note(a.tr(
			"Öffnet passende Links (z. B. Jira-/Confluence-Issues) direkt neben oder unter der Mail im eingebetteten Browser mit persistenter Login-Session.",
			"Opens matching links (e.g. Jira/Confluence issues) directly beside or below the email in an embedded browser with persistent login session.",
		), style.Palette.TextMuted)
		a.checkbox(&s.linkPreviewEnabled, a.tr("Browser-Vorschau aktivieren", "Enable Browser Preview")).Key("set-lp-en")
		a.checkbox(&s.linkPreviewAutoLoad, a.tr("Bei Treffer einer Regel automatisch öffnen (nur aktive Regeln)", "Auto-open when a rule matches (enabled rules only)")).Key("set-lp-auto")
		field("set-lp-lay", a.tr("Standard-Layout", "Default layout"), func() {
			a.segmented(&s.linkPreviewLayout, a.tr("Nebeneinander (Rechts)", "Side by side"), a.tr("Übereinander (Unten)", "Top & bottom")).Key("set-lp-lays")
		})
		ui.Column().Key("set-lp-rules").Style(style.Width(style.Fill), style.Gap(4), style.Padding(8), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
			ui.Text(a.tr("Auto-Link-Regeln (Absender & URL-Muster)", "Auto-Link Rules (Sender & URL pattern)")).Style(style.FontSize(11.5), style.FontWeight(style.Bold))
			for i := range s.linkPreviewRules {
				idx := i
				r := &s.linkPreviewRules[idx]
				ui.Row().Key(fmt.Sprintf("set-lpr-%d", idx)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					a.checkbox(&r.Enabled, r.Name).Key(fmt.Sprintf("set-lpr-en-%d", idx))
					ui.Spacer()
					meta := r.URLPattern
					if r.SenderPattern != "" {
						meta = r.SenderPattern + " → " + r.URLPattern
					}
					ui.Text(meta).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					ui.Button("✕").Key(fmt.Sprintf("set-lpr-del-%d", idx)).Style(style.Padding(1, 6)).OnClick(func() {
						if idx < len(s.linkPreviewRules) {
							s.linkPreviewRules = append(s.linkPreviewRules[:idx], s.linkPreviewRules[idx+1:]...)
							a.notifyUI()
						}
					})
				})
			}
			ui.Divider()
			ui.Row().Key("set-lp-add").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.textInput(&s.newRuleName).Placeholder(a.tr("Name (z. B. Firmen-Jira)", "Name (e.g. Corp Jira)")).Key("set-lpr-nn").Style(style.Width(140))
				a.textInput(&s.newRuleSender).Placeholder(a.tr("Absender (optional)", "Sender (optional)")).Key("set-lpr-ns").Style(style.Width(150))
				a.textInput(&s.newRuleURL).Placeholder(a.tr("URL-Muster (z. B. jira.firma.de/)", "URL pattern (e.g. jira.corp.com/)")).Key("set-lpr-nu").Style(style.Grow(1))
				ui.Button(a.tr("+ Regel", "+ Rule")).Key("set-lpr-addb").Style(style.Padding(3, 8)).OnClick(func() {
					urlPat := strings.TrimSpace(s.newRuleURL)
					if urlPat != "" {
						name := strings.TrimSpace(s.newRuleName)
						if name == "" {
							name = urlPat
						}
						s.linkPreviewRules = append(s.linkPreviewRules, config.LinkPreviewRule{
							Name:          name,
							Enabled:       true,
							SenderPattern: strings.TrimSpace(s.newRuleSender),
							URLPattern:    urlPat,
						})
						s.newRuleName = ""
						s.newRuleSender = ""
						s.newRuleURL = ""
						a.notifyUI()
					}
				})
			})
		})

	case settingsTabAI:
		a.settingsSection(a.tr("Standard-KI", "Standard AI"))
		note(a.tr("Gilt für Assistent, Schreiben und KI-Triage – außer du wählst unten eine eigene.",
			"Used by the assistant, writing and AI triage – unless you pick a different one below."), style.Palette.TextMuted)
		a.renderSettingsProvider(field, note, "set-ag", &s.std, a.tr("leer = Standard des Anbieters", "empty = provider default"))
		if len(s.cloudConsents) > 0 {
			field("set-ai-consent", a.tr("Erlaubte Cloud-KI", "Allowed cloud AI"), func() {
				names := make([]string, 0, len(s.cloudConsents))
				for _, id := range s.cloudConsents {
					names = append(names, ai.CloudServiceName(id))
				}
				ui.Text(strings.Join(names, ", ")).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0))
				ui.Button(a.tr("Zustimmung zurückziehen", "Withdraw consent")).Key("set-ai-consent-rm").OnClick(func() {
					s.cloudConsents = nil
					a.notifyUI()
				})
			})
			note(a.tr("Vor der ersten Nutzung eines Cloud-Dienstes fragt MailCove einmal nach. Zurückziehen gilt nach „Speichern“.", "MailCove asks once before a cloud service is first used. Withdrawing applies after “Save”."), style.Palette.TextMuted)
		}

		setKeyCount := 0
		for _, k := range s.keys {
			if k.set && !k.remove {
				setKeyCount++
			}
		}
		keyToggleLbl := a.tr("▸ API-Schlüssel", "▸ API keys")
		if s.apiKeysOpen {
			keyToggleLbl = a.tr("▾ API-Schlüssel", "▾ API keys")
		} else if setKeyCount > 0 {
			keyToggleLbl = a.trf("▸ API-Schlüssel (%d gesetzt)", "▸ API keys (%d set)", setKeyCount)
		}
		ui.Row().Key("set-keys-toggle-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			b := ui.Button(keyToggleLbl).Key("set-keys-toggle").Style(style.Padding(4, 10))
			if a.isPhone() {
				b.Style(style.MinHeight(44))
			}
			b.OnClick(func() {
				s.apiKeysOpen = !s.apiKeysOpen
				a.notifyUI()
			})
			if !isMobileOS() {
				advLbl := a.tr("▸ CLI-Optionen", "▸ CLI options")
				if s.aiAdvOpen {
					advLbl = a.tr("▾ CLI-Optionen", "▾ CLI options")
				}
				ab := ui.Button(advLbl).Key("set-ai-adv-toggle").Style(style.Padding(4, 10))
				ab.OnClick(func() {
					s.aiAdvOpen = !s.aiAdvOpen
					a.notifyUI()
				})
			}
		})
		if s.apiKeysOpen {
			note(a.tr("Gespeichert in ", "Stored in ")+config.EnvFilePath()+a.tr(" (nur für dich lesbar). Neue Schlüssel gelten sofort.", " (readable only by you). New keys apply at once."), style.Palette.TextMuted)
			for i := range s.keys {
				k := &s.keys[i]
				ph := a.tr("nicht gesetzt", "not set")
				if k.set && !k.remove {
					ph = a.tr("gesetzt – leer lassen zum Behalten", "set – leave empty to keep")
				}
				if k.remove {
					ph = a.tr("wird entfernt", "will be removed")
				}
				if a.isPhone() {
					ui.Column().Key(fmt.Sprintf("set-key-%d", i)).Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						ui.Text(k.backend).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
							a.textInput(&k.input).Password(true).Placeholder(ph).Key(fmt.Sprintf("set-key-i-%d", i)).Style(style.Grow(1))
							if k.set {
								a.checkbox(&k.remove, a.tr("Entfernen", "Remove")).Key(fmt.Sprintf("set-key-rm-%d", i))
							}
						})
					})
				} else {
					ui.Row().Key(fmt.Sprintf("set-key-%d", i)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(k.backend).Style(style.FontSize(12), style.Width(150))
						a.textInput(&k.input).Password(true).Placeholder(ph).Key(fmt.Sprintf("set-key-i-%d", i)).Style(style.Grow(1))
						if k.set {
							a.checkbox(&k.remove, a.tr("Entfernen", "Remove")).Key(fmt.Sprintf("set-key-rm-%d", i))
						}
					})
				}
			}
		}
		if !isMobileOS() && s.aiAdvOpen {
			a.checkbox(&s.allowCLI, a.tr("Unbeschränkte CLIs erlauben (agy, opencode-cli)", "Allow unrestricted CLIs (agy, opencode-cli)"), func(bool) { a.refreshSettingsAIReadiness() }).Key("set-cli")
			if s.allowCLI {
				note(a.tr("Diese CLIs lassen sich nicht vollständig ohne Werkzeuge starten (agy sperrt MailCove Werkzeug für Werkzeug): Ein präparierter Mailtext könnte sie Werkzeuge benutzen lassen.", "These CLIs cannot be started fully without tools (MailCove locks agy's tools one by one): a crafted email could make them use tools."), style.Palette.Warning)
			}
		}

		a.settingsSection(a.tr("KI-Assistent & Schreiben", "AI assistant & writing"))
		a.checkbox(&s.assistantOn, a.tr("KI-Funktionen anzeigen (Zusammenfassen, Antwort-Entwürfe, KI-Chat)", "Show AI features (summaries, reply drafts, AI chat)")).Key("set-ai-on")
		if !s.assistantOn {
			note(a.tr("Aus: Alle KI-Schaltflächen sind ausgeblendet, es geht nichts an einen KI-Dienst.", "Off: all AI buttons are hidden and nothing is sent to an AI service."), style.Palette.TextMuted)
		} else {
			a.renderPurposeProvider(field, note, "set-as", &s.asstCustom, &s.asst, a.tr("Eigene KI für Assistent & Schreiben", "Own AI for assistant & writing"), a.tr("leer = Standard des Anbieters", "empty = provider default"))
			field("set-ai-inst", a.tr("Persönliche KI-Hinweise", "Custom AI instructions"), func() {
				a.textArea(&s.customInstructions).
					Placeholder(a.tr("z. B. Ich heiße Alex (Acme GmbH). Kollegen (@acme.example) duzen, Kunden siezen, kurz & direkt ohne Floskeln…",
						"e.g. My name is Alex (Acme Corp). Informal tone for teammates, formal for customers, concise without fluff…")).Key("set-ai-inst-ta").
					Style(style.Grow(1), style.Height(68))
			})
			note(a.tr("Wird bei Entwürfen, Zusammenfassungen, Compose-KI-Hilfe und im KI-Assistenten automatisch berücksichtigt.",
				"Automatically applied to reply drafts, summaries, Compose AI Assist, and the AI Assistant chat."), style.Palette.TextMuted)
		}

		a.renderTriageJobSettings(field, note)

	case settingsTabKeyboard:
		a.renderSettingsKeyboard(field, note)

	case settingsTabIntegrations:
		a.renderSettingsLANQRSection()
		a.renderSettingsBackupSection()
		if !isMobileOS() {
			a.renderSettingsMCPSection()
		}
	}
}

func mcpConfigSnippet(mode int) string {
	args := `["--mcp"]`
	switch mode {
	case 1:
		args = `["--mcp", "--allow-drafts"]`
	case 2:
		args = `["--mcp", "--allow-writes"]`
	}
	return "{\n  \"mcpServers\": {\n    \"mailcove\": {\n      \"command\": \"mailcove\",\n      \"args\": " + args + "\n    }\n  }\n}"
}

func (a *App) renderSettingsMCPSection() {
	s := &a.settings
	if !s.mcpProbed && !s.mcpProbing && a.updateUI != nil {
		a.probeMCPClientsBackground()
	}
	a.settingsSection(a.tr("Lokaler MCP-Server (Claude Code, Cursor, Antigravity, Claude Desktop)", "Local MCP Server (Claude Code, Cursor, Antigravity, Claude Desktop)"))
	ui.Column().Key("set-mcp-box").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Text(a.tr(
			"Externe KI-Agenten können lokal per stdio (mailcove --mcp) auf Postfach, Kalender & Kontakte zugreifen — ohne offene Ports, ohne direktes Senden/Löschen und ohne S/MIME-/PGP-Entschlüsselung.",
			"External AI agents can query your local mailbox, calendar & contacts over stdio (mailcove --mcp) — zero open ports, never sends or permanently deletes, and never decrypts S/MIME/PGP.",
		)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		a.segmented(&s.mcpMode,
			a.tr("Nur Lesen", "Read-only"),
			a.tr("+ Entwürfe", "+ Drafts"),
			a.tr("+ Kalender & Sortieren", "+ Calendar & Triage"),
		).Key("set-mcp-mode")

		snippet := mcpConfigSnippet(s.mcpMode)
		ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
			ui.Text(snippet).Style(style.FontSize(11)).Selectable()
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Button(a.tr("MCP-Config kopieren", "Copy MCP Config")).Key("set-mcp-copy").Style(tapStyle(style.Padding(3, 10))...).OnClick(func() {
				defer a.notifyUI()
				mygo.Clipboard.WriteText(snippet)
				a.toast(a.tr("MCP-Konfiguration in Zwischenablage kopiert", "MCP config copied to clipboard"), "success")
			})
			cliCmd := "claude mcp add mailcove -- mailcove --mcp"
			if s.mcpMode == 1 {
				cliCmd += " --allow-drafts"
			} else if s.mcpMode == 2 {
				cliCmd += " --allow-writes"
			}
			ui.Button(a.tr("Claude-CLI-Befehl kopieren", "Copy Claude CLI command")).Key("set-mcp-copy-cli").Style(tapStyle(style.Padding(3, 10))...).OnClick(func() {
				defer a.notifyUI()
				mygo.Clipboard.WriteText(cliCmd)
				a.toast(a.tr("Claude-CLI-Befehl kopiert", "Claude CLI command copied"), "success")
			})
			ui.Button(a.tr("MCP-Aktivität anzeigen →", "View MCP activity →")).Key("set-mcp-activity").Style(tapStyle(style.Padding(3, 10))...).OnClick(func() {
				a.OpenMCPActivity(context.Background())
			})
		})
		ui.Divider()
		ui.Column().Key("set-mcp-accounts").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Text(a.tr("Erlaubte Konten", "Allowed accounts")).Style(style.FontSize(12), style.FontWeight(style.Bold))
			restrictRow := ui.Row().Key("set-mcp-restrict-row").Style(style.Width(style.Fill), style.Align(style.Center))
			if a.isPhone() {
				restrictRow.Style(style.MinHeight(44))
			}
			restrictRow.Children(func() {
				a.checkbox(&s.mcpRestrictAccounts, a.tr(
					"Zugriff auf ausgewählte E-Mail-Konten einschränken",
					"Restrict access to selected email accounts",
				)).Key("set-mcp-restrict")
			})
			if !s.mcpRestrictAccounts {
				ui.Text(a.tr(
					"Alle konfigurierten Konten sind für MCP-Agenten sichtbar.",
					"All configured accounts are visible to MCP agents.",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			} else if len(s.mcpAccounts) == 0 {
				ui.Text(a.tr(
					"Noch keine E-Mail-Konten eingerichtet.",
					"No email accounts configured yet.",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			} else {
				allowedCount := 0
				for i := range s.mcpAccounts {
					row := &s.mcpAccounts[i]
					if row.allowed {
						allowedCount++
					}
					r := ui.Row().Key("set-mcp-acc-row-"+row.id).Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 0, 0, 12))
					if a.isPhone() {
						r.Style(style.MinHeight(44))
					}
					r.Children(func() {
						a.checkbox(&row.allowed, row.label).Key("set-mcp-acc-" + row.id)
					})
				}
				if allowedCount == 0 {
					ui.Text(a.tr(
						"Kein Konto ausgewählt — MCP-Agenten sehen 0 Konten.",
						"No account selected — MCP agents see 0 accounts.",
					)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
				}
				ui.Text(a.tr(
					"Gilt nach „Speichern“ sofort für laufende MCP-Verbindungen.",
					"Takes effect immediately for active MCP connections after saving.",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			}
		})
		targets := s.mcpTargets
		if len(targets) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(4, 0, 0, 0)).Children(func() {
				ui.Text(a.tr("1-Klick einrichten:", "One-click setup:")).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
					cmd := s.mcpCmd
					if cmd == "" {
						cmd = "mailcove"
					}
					args := mcpArgsForMode(s.mcpMode)
					for _, tgt := range targets {
						tg := tgt
						installed := s.mcpInstalled[tg.ID]
						lbl := tg.Name
						if installed {
							lbl += " ✓"
						}
						btn := ui.Button(lbl).Key("set-mcp-inst-" + tg.ID).Style(tapStyle(style.Padding(3, 10))...).Tooltip(tg.ConfigPath)
						if installed {
							btn.Style(style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Success, 0.55)), style.TextColor(style.Palette.Success))
						}
						if s.mcpBusyID != "" {
							btn.Disabled(true)
						}
						btn.OnClick(func() {
							if s.mcpBusyID == "" {
								a.installMCPClientAsync(tg, cmd, args)
								a.notifyUI()
							}
						})
					}
				})
			})
		}
	})
}

// renderSettingsProvider draws one provider form: provider, readiness, model and endpoint.
func (a *App) renderSettingsProvider(field func(string, string, func()), note func(string, style.Color), key string, p *settingsProvider, modelPH string) {
	s := &a.settings
	prev := p.backend
	field(key+"-b", a.tr("Anbieter", "Provider"), func() {
		a.selectBox(&p.backend, s.providers, func(next string) {
			if next == prev {
				return
			}
			if s.savedEndpoints == nil {
				s.savedEndpoints = make(map[string]string)
			}
			if ep := strings.TrimSpace(p.endpoint); ep != "" {
				s.savedEndpoints[prev] = ep
			} else {
				delete(s.savedEndpoints, prev)
			}
			*p = settingsProvider{backend: next, endpoint: s.savedEndpoints[next], modelsSeq: p.modelsSeq + 1}
		}).Key(key + "-bs").Style(style.Grow(1))
	})
	if p.backend != "" {
		if ok, code := a.settingsProviderReady(p); ok {
			where := a.tr("Cloud-Dienst: ", "Cloud service: ") + ai.CloudServiceName(p.backend)
			aiCfg := a.cfg.AI
			aiCfg.Agent = p.config()
			if ai.IsLocalBackend(aiCfg, p.backend) {
				where = a.tr("läuft lokal auf diesem Gerät", "runs locally on this device")
			}
			note("✓ "+a.tr("Bereit", "Ready")+" · "+where, style.Palette.Success)
		} else {
			note("⚠ "+a.aiSetupHint(code, p.backend), style.Palette.Warning)
		}
	}
	a.renderSettingsModelField(field, key, p.backend, &p.model, p.endpoint, &p.models, &p.modelsKey, &p.modelsLoading, &p.modelsSeq, &p.modelsErr, &p.modelCustom, modelPH)
	field(key+"-e", "Endpoint", func() {
		epIn := a.textInput(&p.endpoint).Placeholder(a.tr("leer = offizielle Adresse", "empty = official URL"))
		epIn.OnSubmit(func() {
			if !p.modelsLoading {
				wantKey := p.backend + "|" + strings.TrimSpace(p.endpoint)
				p.modelsKey = wantKey
				a.loadSettingsModels(p.backend, p.endpoint, &p.models, &p.modelsKey, &p.modelsLoading, &p.modelsSeq, &p.modelsErr, wantKey, true)
				a.notifyUI()
			}
		})
		epIn.Key(key + "-ei").Style(style.Grow(1))
	})
}

// renderPurposeProvider is a purpose's choice: the standard AI, or (switch on) a provider of its own.
func (a *App) renderPurposeProvider(field func(string, string, func()), note func(string, style.Color), key string, custom *bool, p *settingsProvider, label, modelPH string) {
	s := &a.settings
	a.checkbox(custom, label, func(on bool) {
		if on {
			*p = settingsProvider{backend: s.std.backend, model: s.std.model, endpoint: s.std.endpoint, modelsSeq: p.modelsSeq + 1}
		}
	}).Key(key + "-own")
	if *custom {
		a.renderSettingsProvider(field, note, key, p, modelPH)
		return
	}
	note(a.tr("Nutzt die Standard-KI: ", "Uses the standard AI: ")+a.providerSummary(s.std.config()), style.Palette.TextMuted)
}

// providerSummary is "backend · model" for a provider ("backend" with the provider's default model).
func (a *App) providerSummary(p config.ProviderConfig) string {
	if p.Backend == "" {
		return "–"
	}
	if m := strings.TrimSpace(p.Model); m != "" {
		return p.Backend + " · " + m
	}
	return p.Backend
}

func (a *App) renderSettingsModelField(

	field func(string, string, func()),
	keyPrefix string,
	backendName string,
	modelVal *string,
	endpointVal string,
	models *[]string,
	loadedKey *string,
	loading *bool,
	seqPtr *uint64,
	modelsErr *string,
	customMode *bool,
	fallbackPH string,
) {
	wantKey := backendName + "|" + strings.TrimSpace(endpointVal)
	hint, isCLI := ai.CLIModelHints(backendName)
	// Auto-load only on initial display or after switching provider (loadedKey == ""),
	// never on every keystroke while the user types an endpoint URL.
	if !isCLI && *loadedKey == "" && !*loading {
		*loadedKey = wantKey
		a.loadSettingsModels(backendName, endpointVal, models, loadedKey, loading, seqPtr, modelsErr, wantKey, false)
	}
	field(keyPrefix+"-m", a.tr("Modell", "Model"), func() {
		if !isCLI && len(*models) > 0 && !*customMode {
			defLbl := a.tr("Standard (Anbieter)", "Default (Provider)")
			customLbl := a.tr("Eigene Modell-ID…", "Custom model ID…")
			choices := make([]string, 0, len(*models)+3)
			choices = append(choices, defLbl)
			cur := strings.TrimSpace(*modelVal)
			if cur != "" && !slices.Contains(*models, cur) {
				choices = append(choices, cur)
			}
			choices = append(choices, *models...)
			choices = append(choices, customLbl)
			sel := cur
			if sel == "" {
				sel = defLbl
			}
			a.selectValue(sel, choices, func(v string) {
				switch v {
				case defLbl:
					*modelVal = ""
				case customLbl:
					*customMode = true
				default:
					*modelVal = v
				}
			}).Key(keyPrefix + "-ms").Style(style.Grow(1))
		} else {
			ph := fallbackPH
			if isCLI {
				ph = a.tr(hint.PlaceholderDE, hint.PlaceholderEN)
			}
			a.textInput(modelVal).Placeholder(ph).Key(keyPrefix + "-mi").Style(style.Grow(1))
		}
		if !isCLI {
			if len(*models) > 0 {
				toggleTip := a.tr("Modell-ID frei eingeben", "Enter custom model ID")
				if *customMode {
					toggleTip = a.tr("Aus Modell-Liste wählen", "Choose from model list")
				}
				iconBtn(keyPrefix+"-mtog", iconPen, toggleTip, style.Color{}, *customMode).OnClick(func() {
					*customMode = !*customMode
					a.notifyUI()
				})
			}
			refBtn := iconBtn(keyPrefix+"-mref", iconRefresh, a.tr("Modelle neu laden", "Reload models"), style.Color{}, false)
			if *loading {
				refBtn.Disabled(true)
			}
			refBtn.OnClick(func() {
				if !*loading {
					*loadedKey = wantKey
					a.loadSettingsModels(backendName, endpointVal, models, loadedKey, loading, seqPtr, modelsErr, wantKey, true)
					a.notifyUI()
				}
			})
		}
	})
	if isCLI {
		// The model ID is typed into a text input (no rev bump): follow it so the matching
		// chip lights up while typing.
		ui.DynamicOn(a.strSig(modelVal).Get, func(string) {
			a.renderCLIModelHintChips(keyPrefix+"-cli", modelVal, hint)
		})
	} else if strings.TrimSpace(*modelsErr) != "" {
		ui.Text(a.tr("Modelle nicht ladbar: ", "Could not load models: ")+*modelsErr).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
	}
}

// settingsTypedKeyForBackend returns a newly typed (not yet saved) API key from the Settings
// dialog for backendName so reloading models works smoothly before clicking Save.
func (a *App) settingsTypedKeyForBackend(backendName string) string {
	want := ai.CanonicalBackend(backendName)
	for _, k := range a.settings.keys {
		if ai.CanonicalBackend(k.backend) == want && !k.remove {
			if v := strings.TrimSpace(k.input); v != "" {
				return v
			}
		}
	}
	return ""
}

func (a *App) loadSettingsModels(backendName, endpoint string, dst *[]string, loadedKey *string, loading *bool, seqPtr *uint64, dstErr *string, wantKey string, userTriggered bool) {
	*loading = true
	*dstErr = ""
	*seqPtr++
	seq := *seqPtr
	baseCfg := a.cfg
	configLoader := a.opts.ConfigLoader
	anyLLMOpts := append([]anyllm.Option(nil), a.opts.AnyLLMOpts...)
	typedKey := a.settingsTypedKeyForBackend(backendName)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		cfg := baseCfg
		if configLoader != nil {
			if loaded, err := configLoader(); err == nil {
				cfg = loaded
			}
		}
		ep := strings.TrimSpace(endpoint)
		savedProv := ai.ProviderForBackend(cfg.AI, backendName)
		var list []anyllm.Model
		var err error
		if ep == "" || ep == strings.TrimSpace(savedProv.Endpoint) {
			list, err = ai.ListModelsWithKey(ctx, cfg.AI, backendName, typedKey, anyLLMOpts...)
		} else if userTriggered || typedKey != "" {
			// User explicitly probed a custom endpoint or typed a key in Settings: probe using
			// an in-memory copy of cfg.AI so saved or newly typed credentials can authenticate.
			probeAI := cfg.AI
			probeEPs := make(map[string]string, len(cfg.AI.Endpoints)+1)
			for k, v := range cfg.AI.Endpoints {
				probeEPs[k] = v
			}
			canon := ai.CanonicalBackend(backendName)
			probeEPs[canon] = ep
			probeAI.Endpoints = probeEPs
			if ai.CanonicalBackend(probeAI.Agent.Backend) == canon {
				probeAI.Agent.Endpoint = ep
			}
			if ai.CanonicalBackend(probeAI.Classifier.Backend) == canon {
				probeAI.Classifier.Endpoint = ep
			}
			list, err = ai.ListModelsWithKey(ctx, probeAI, backendName, typedKey, anyLLMOpts...)
		} else {
			prov := savedProv
			prov.Endpoint = ep
			list, err = ai.ListModels(ctx, prov, anyLLMOpts...)
		}
		names := make([]string, 0, len(list))
		for _, m := range list {
			if m.ID != "" {
				names = append(names, m.ID)
			}
		}
		a.emitUpdate(func() {
			if seq != *seqPtr {
				return
			}
			*loading = false
			if *loadedKey == wantKey {
				*dst = names
				if err != nil {
					*dstErr = a.errText(err)
				} else {
					*dstErr = ""
				}
			}
		})
	}()
}
