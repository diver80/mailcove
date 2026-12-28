package config

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	AppID       = "mailcove"
	LegacyAppID = "omathunder"
)

// LegacyAppIDs lists previous application IDs in preference order for transparent migration.
var LegacyAppIDs = []string{"postdive", "maildiver", LegacyAppID}

// LinkPreviewRule defines when an email should auto-load a matching link in the embedded browser preview panel.
type LinkPreviewRule struct {
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	SenderPattern string `json:"senderPattern,omitempty"` // case-insensitive substring on From
	URLPattern    string `json:"urlPattern"`              // case-insensitive substring on link URL
}

// LinkPreviewConfig configures the embedded native WebView split-panel in the mail reader.
type LinkPreviewConfig struct {
	Enabled  bool              `json:"enabled"`          // auto-open preview split when a rule matches
	Layout   string            `json:"layout,omitempty"` // "side" (default) or "bottom"
	AutoLoad bool              `json:"autoLoad"`         // automatically load the matched link when selecting an email
	Rules    []LinkPreviewRule `json:"rules"`
}

// DefaultLinkPreviewRules returns curated starter rules (Atlassian Jira/Confluence active by default).
func DefaultLinkPreviewRules() []LinkPreviewRule {
	return []LinkPreviewRule{
		{Name: "Atlassian Jira", Enabled: true, SenderPattern: "atlassian", URLPattern: "atlassian.net/browse/"},
		{Name: "Atlassian Confluence", Enabled: true, SenderPattern: "atlassian", URLPattern: "atlassian.net/wiki/"},
		{Name: "Atlassian (Alle Links)", Enabled: true, SenderPattern: "atlassian", URLPattern: "atlassian.net/"},
		{Name: "GitHub Issues / PRs", Enabled: false, SenderPattern: "github.com", URLPattern: "github.com/"},
		{Name: "GitLab Issues / MRs", Enabled: false, SenderPattern: "gitlab", URLPattern: "/-/"},
		{Name: "Linear Issues", Enabled: false, SenderPattern: "linear.app", URLPattern: "linear.app/"},
	}
}

// ComposeTemplate stores a reusable text/HTML snippet for quick insertion while composing.
type ComposeTemplate struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
}

// Keyboard chooses the keyboard shortcuts.
type Keyboard struct {
	// Preset is "" (MailCove), "gmail", "superhuman" or "thunderbird".
	Preset string `json:"preset,omitempty"`
	// Custom gives actions other keys than the preset ("CmdOrCtrl+Shift+F", "J"); an empty list
	// leaves an action without a key.
	Custom map[string][]string `json:"custom,omitempty"`
}

// UnmarshalJSON also takes a single key instead of a list, and skips what is neither: a slip in the
// key list must not make the whole config.json unreadable.
func (k *Keyboard) UnmarshalJSON(b []byte) error {
	var raw struct {
		Preset json.RawMessage `json:"preset"`
		Custom json.RawMessage `json:"custom"`
	}
	*k = Keyboard{}
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	_ = json.Unmarshal(raw.Preset, &k.Preset)
	var custom map[string]json.RawMessage
	_ = json.Unmarshal(raw.Custom, &custom)
	for id, v := range custom {
		var keys []string
		if json.Unmarshal(v, &keys) != nil {
			var one string
			if json.Unmarshal(v, &one) != nil {
				continue
			}
			keys = []string{one}
		}
		if keys == nil {
			continue // null
		}
		if k.Custom == nil {
			k.Custom = map[string][]string{}
		}
		k.Custom[id] = keys
	}
	return nil
}

// Equal reports whether both choose the same keys.
func (k Keyboard) Equal(o Keyboard) bool {
	return k.Preset == o.Preset && maps.EqualFunc(k.Custom, o.Custom, slices.Equal)
}

// AppConfig holds preferences of the MailCove app.
type AppConfig struct {

	// MarkRead: when the app marks an opened unread mail as read – "" (at once),
	// "delay" (after a few seconds) or "never".
	MarkRead    string            `json:"markRead,omitempty"`
	LinkPreview LinkPreviewConfig `json:"linkPreview,omitempty"`
	// ExpandedFolders optionally maps accountID -> folder paths that start expanded in the
	// sidebar (all other expandable folders in that account start collapsed).
	// Absent accountID uses the built-in default (INBOX expanded to level 2; level 2+ & Archives collapsed).
	ExpandedFolders map[string][]string `json:"expandedFolders,omitempty"`
	// CompactFolders groups less-used folders (Archives, Drafts, Sent, Trash, Spam, etc.) per
	// account into a collapsible "More folders" block, keeping INBOX and active filter-rule target
	// folders immediately visible (nil defaults to true).
	CompactFolders *bool `json:"compactFolders,omitempty"`
	// ListSnippets shows a preview line (the start of the text) under each mail in the list
	// (nil defaults to true). Not the reading pane's link preview.
	ListSnippets *bool `json:"listSnippets,omitempty"`
	// PinnedFolders optionally maps accountID -> top-level folder paths that stay visible outside
	// the collapsed "More folders" block when CompactFolders is enabled.
	PinnedFolders map[string][]string `json:"pinnedFolders,omitempty"`
	// CollapsedAccounts stores accountIDs whose top-level sidebar folder section is collapsed.
	CollapsedAccounts []string `json:"collapsedAccounts,omitempty"`
	// HiddenCalendars stores calendar IDs unchecked in the multi-select calendar filter.
	HiddenCalendars []string `json:"hiddenCalendars,omitempty"`
	// CalendarView remembers the last selected calendar mode ("month", "week", "day", "agenda"); empty defaults to "day".
	CalendarView string `json:"calendarView,omitempty"`
	// AllowedImageSenders stores lowercase sender emails whose remote images load automatically.
	AllowedImageSenders []string `json:"allowedImageSenders,omitempty"`
	// UndoSendSeconds sets the cancellation grace window before SMTP send (nil defaults to 5s; 0 sends immediately).
	UndoSendSeconds *int `json:"undoSendSeconds,omitempty"`
	// EventReminderMinutes is the reminder before events that set none of their own (nil: 15
	// minutes, 0: no reminder).
	EventReminderMinutes *int `json:"eventReminderMinutes,omitempty"`
	// DraftAutoSaveSeconds sets the compose auto-save interval (nil defaults to 25s; 0 disables auto-save).
	DraftAutoSaveSeconds *int              `json:"draftAutoSaveSeconds,omitempty"`
	ComposeTemplates     []ComposeTemplate `json:"composeTemplates,omitempty"`
	// ComposeMarkdown starts new mails in Markdown instead of the HTML editor (desktop; nil: HTML).
	ComposeMarkdown *bool `json:"composeMarkdown,omitempty"`
	// ComposeFormatBar shows the compose format bar without clicking Aa (nil: hidden).
	ComposeFormatBar *bool `json:"composeFormatBar,omitempty"`
	// Keyboard is the chosen shortcut preset and the user's own keys.
	Keyboard Keyboard `json:"keyboard,omitzero"`
	// Persisted desktop panel/window layout preferences.
	HideSidebar   *bool `json:"hideSidebar,omitempty"`
	ShowCopilot   *bool `json:"showCopilot,omitempty"`
	NotifyEnabled *bool `json:"notifyEnabled,omitempty"`
	// ArchiveCopiedCodes archives a sign-in code mail some minutes after its code was copied.
	ArchiveCopiedCodes bool `json:"archiveCopiedCodes,omitempty"`
	// QuietHours are times without new-mail notifications.
	QuietHours   QuietHours `json:"quietHours,omitzero"`
	SidebarSplit float32    `json:"sidebarSplit,omitempty"`
	MailSplit    float32    `json:"mailSplit,omitempty"`
	CopilotSplit float32    `json:"copilotSplit,omitempty"`
	// ComposeMarkdownSplit is the Markdown text's share (percent) above the kept quote.
	ComposeMarkdownSplit float32 `json:"composeMarkdownSplit,omitempty"`
	// TextScale adjusts the UI zoom factor (default 1.0, range 0.85..1.35).
	TextScale float32 `json:"textScale,omitempty"`
	// CleanLinks leaves tracking parameters (utm_…, fbclid) out of links opened or copied from
	// mails (nil: on).
	CleanLinks *bool `json:"cleanLinks,omitempty"`
	// UpdateCheck asks GitHub at most once a day whether a newer release exists (nil: on).
	// It only shows a hint; nothing is downloaded or installed.
	UpdateCheck *bool `json:"updateCheck,omitempty"`
	// UpdateLastCheck is the Unix time (seconds) of the last automatic update check.
	UpdateLastCheck int64 `json:"updateLastCheck,omitempty"`
	// UpdateSkipVersion is the release the user chose to skip ("Skip this version").
	UpdateSkipVersion string `json:"updateSkipVersion,omitempty"`
	// CrashHintSeen is the file name of the newest crash log the start-up hint was shown for,
	// so an unexpected exit is pointed out only once.
	CrashHintSeen string `json:"crashHintSeen,omitempty"`
}

// EffectiveCleanLinks reports whether links lose their tracking parameters (default true).
func (a AppConfig) EffectiveCleanLinks() bool { return a.CleanLinks == nil || *a.CleanLinks }

// EffectiveUpdateCheck reports whether the daily update check is on (default true).
func (a AppConfig) EffectiveUpdateCheck() bool {
	return a.UpdateCheck == nil || *a.UpdateCheck
}

// EffectiveTextScale returns the UI zoom factor (default 1.0, clamped to 0.85..1.35).
func (a AppConfig) EffectiveTextScale() float32 {
	if a.TextScale <= 0 {
		return 1.0
	}
	if a.TextScale < 0.85 {
		return 0.85
	}
	if a.TextScale > 1.35 {
		return 1.35
	}
	return a.TextScale
}

// EffectiveCompactFolders reports whether less-used folders are grouped into a collapsible
// "More folders" block per mailbox (defaults to true when unset).
func (a AppConfig) EffectiveCompactFolders() bool {
	if a.CompactFolders == nil {
		return true
	}
	return *a.CompactFolders
}

// EffectiveListSnippets reports whether the mail list shows a preview line (default true).
func (a AppConfig) EffectiveListSnippets() bool {
	return a.ListSnippets == nil || *a.ListSnippets
}

// DefaultEventReminderMinutes is the reminder before events when the settings choose none.
const DefaultEventReminderMinutes = 15

// EffectiveEventReminderMinutes is the default reminder in minutes before an event (0: none,
// at most a day).
func (a AppConfig) EffectiveEventReminderMinutes() int {
	if a.EventReminderMinutes == nil {
		return DefaultEventReminderMinutes
	}
	return min(max(*a.EventReminderMinutes, 0), 24*60)
}

// EffectiveUndoSendSeconds returns the configured undo-send grace period in seconds (default 5, 0..30).
func (a AppConfig) EffectiveUndoSendSeconds() int {
	if a.UndoSendSeconds == nil {
		return 5
	}
	v := *a.UndoSendSeconds
	if v < 0 {
		return 0
	}
	if v > 30 {
		return 30
	}
	return v
}

// EffectiveDraftAutoSaveSeconds returns the compose draft auto-save interval in seconds (default 25, 0..300).
func (a AppConfig) EffectiveDraftAutoSaveSeconds() int {
	if a.DraftAutoSaveSeconds == nil {
		return 25
	}
	v := *a.DraftAutoSaveSeconds
	if v < 0 {
		return 0
	}
	if v > 300 {
		return 300
	}
	return v
}

// Values of AppConfig.MarkRead.
const (
	MarkReadOnOpen = ""
	MarkReadDelay  = "delay"
	MarkReadNever  = "never"
)

type ThemeConfig struct {
	Mode          string `json:"mode"`   // "auto", "omarchy", "preset"
	Preset        string `json:"preset"` // e.g. "tokyo-night", "catppuccin", "flexoki-light"
	LightFallback string `json:"lightFallback"`
	DarkFallback  string `json:"darkFallback"`
	StyleBody     bool   `json:"styleBody"` // also recolor message bodies and the compose editor
}

type ProviderConfig struct {
	// Backend is a canonical backend name (see BackendNames); Normalize resolves aliases such as
	// "anthropic" -> "claude-api" and "gemini" -> "gemini-api".
	Backend string `json:"backend"`
	Model   string `json:"model"`
	// Endpoint overrides the backend's official base URL. It is only ever read from config.json:
	// the backend's API key is sent to it.
	Endpoint string `json:"endpoint,omitempty"`
}

type AIConfig struct {
	// Default is the standard AI. The assistant (Agent), sorting (Classifier) and the scheduled
	// triage jobs use it unless they have a provider of their own. Agent and Classifier always
	// hold the provider that purpose actually uses: equal to Default when it has none of its own
	// (Settings keeps them in step).
	Default         ProviderConfig `json:"default"`
	Classifier      ProviderConfig `json:"classifier"`
	Agent           ProviderConfig `json:"agent"`
	SkipNewsletters bool           `json:"skipNewsletters"`
	MaxSnippetChars int            `json:"maxSnippetChars"`
	// Language is the UI language for generated texts ("de" or "en"); set per request, never stored.
	Language string `json:"-"`
	// ClassifyWithAI sends mails that pass Stage 0 to the classifier model. Off = local estimate only, 0 tokens.
	ClassifyWithAI bool `json:"classifyWithAi"`
	// MaxAICallsPerScan caps classifier calls per scan; mails beyond it get the local estimate
	// and are picked up by a later scan.
	MaxAICallsPerScan int `json:"maxAiCallsPerScan"`
	// AllowUnrestrictedCLI permits the agy and opencode-cli backends. They cannot be started
	// with tools disabled, so a prompt injection in a mail could trigger tool use. Off by default.
	AllowUnrestrictedCLI bool `json:"allowUnrestrictedCli"`
	// Endpoints optionally sets a base URL per backend (canonical name -> URL) for backends picked
	// ad hoc (e.g. in the native app) that are neither the agent nor the classifier. Empty = official URL.
	Endpoints map[string]string `json:"endpoints,omitempty"`
	// CustomInstructions stores optional personal style/context instructions (e.g. name, company,
	// tone, informal vs. formal addressing rules) injected into AI drafts, summaries, and Copilot chat.
	CustomInstructions string `json:"customInstructions,omitempty"`
	// CloudConsentProviders lists canonical cloud AI backend IDs the user has consented to send
	// non-encrypted mail content to (local backends like ollama require no consent).
	CloudConsentProviders []string `json:"cloudConsentProviders,omitempty"`
}

// FeatureFlags switches the three independent MailCove building blocks on or off.
type FeatureFlags struct {
	Theme     bool `json:"theme"`     // Omarchy theme sync (chrome, message body, compose)
	Assistant bool `json:"assistant"` // AI writing assistant (summarize, draft reply, review draft)
	Triage    bool `json:"triage"`    // Triage scans: classification of the triage inboxes (app: action view)
}

// MailboxPolicy limits what MailCove may read and change in connected mailboxes.
type MailboxPolicy struct {
	// ReadOnly blocks every change to mails, folders and tags. Scans only report planned moves.
	ReadOnly bool `json:"readOnly"`
	// TriageAccountIDs lists the accounts MailCove may change (mail actions, filters)
	// and whose inboxes it scans and archives. Empty = none.
	TriageAccountIDs []string `json:"triageAccountIds"`
	// TriageExcludedAccountIDs lists accounts the user took out of triage scans and archive jobs.
	// Kept apart from TriageAccountIDs because that list also gates ordinary mail actions
	// (mark read) and is re-filled automatically for every account.
	TriageExcludedAccountIDs []string `json:"triageExcludedAccountIds,omitempty"`
	// ScanOnNewMail runs a triage scan automatically when new mail arrives (same limits as a manual scan).
	ScanOnNewMail bool `json:"scanOnNewMail"`
	// ScanLimit is the number of newest mails scanned per folder.
	ScanLimit int `json:"scanLimit"`
	// ScanDays limits scans to mails received within the last N days.
	ScanDays int `json:"scanDays"`
	// ArchiveDir is the local filesystem root for verified .eml backups.
	ArchiveDir string `json:"archiveDir,omitempty"`
	// KeepOriginalsDays is for how many days the original of a mail (with its attachments) stays on
	// this device; text and HTML always do. 0 = DefaultKeepOriginalsDays, negative = forever.
	KeepOriginalsDays int `json:"keepOriginalsDays,omitempty"`
	// TriageJobs are scheduled triage runs that suggest (and, as allowed, apply) inbox actions.
	TriageJobs []TriageJob `json:"triageJobs,omitempty"`
}

// DefaultKeepOriginalsDays is how long originals are kept unless the user chose otherwise.
const DefaultKeepOriginalsDays = 90

// EffectiveKeepOriginalsDays returns the days originals are kept, or -1 for forever.
func (p MailboxPolicy) EffectiveKeepOriginalsDays() int {
	switch {
	case p.KeepOriginalsDays < 0:
		return -1
	case p.KeepOriginalsDays == 0:
		return DefaultKeepOriginalsDays
	}
	return p.KeepOriginalsDays
}

// DefaultArchiveDir returns the default local folder for verified .eml backups.
func DefaultArchiveDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "MailCove-Archiv"
	}
	return filepath.Join(home, "MailCove-Archiv")
}

// AccountEnabled reports whether triage/spaces/cleanup may access the given account.
func (p MailboxPolicy) AccountEnabled(accountID string) bool {
	if accountID == "" {
		return false
	}
	for _, id := range p.TriageAccountIDs {
		if id == accountID {
			return true
		}
	}
	return false
}

// TriageIncludes reports whether triage scans and archive jobs may touch the given account.
func (p MailboxPolicy) TriageIncludes(accountID string) bool {
	if !p.AccountEnabled(accountID) {
		return false
	}
	for _, id := range p.TriageExcludedAccountIDs {
		if id == accountID {
			return false
		}
	}
	return true
}

// HasTriageAccounts reports whether at least one account is included in triage.
func (p MailboxPolicy) HasTriageAccounts() bool {
	for _, id := range p.TriageAccountIDs {
		if p.TriageIncludes(id) {
			return true
		}
	}
	return false
}

// CanWrite reports whether MailCove may change mails, folders or tags in the given account.
func (p MailboxPolicy) CanWrite(accountID string) bool {
	return !p.ReadOnly && p.AccountEnabled(accountID)
}

const (
	defaultMaxAICalls = 50
	maxMaxAICalls     = 1000
	defaultScanLimit  = 20
	maxScanLimit      = 200
	defaultScanDays   = 30
	maxScanDays       = 365
)

// MCPConfig restricts which email accounts the local MCP server (mailcove --mcp) may access.
type MCPConfig struct {
	// RestrictAccounts limits MCP tools to AllowedAccounts when true.
	// False by default for backward compatibility (all accounts visible to MCP).
	RestrictAccounts bool `json:"restrictAccounts,omitempty"`
	// AllowedAccounts lists account IDs accessible to MCP when RestrictAccounts is true.
	// An empty list with RestrictAccounts == true exposes 0 accounts.
	AllowedAccounts []string `json:"allowedAccounts,omitempty"`
}

// AccountAllowed reports whether accountID is accessible to MCP under this config.
func (m MCPConfig) AccountAllowed(accountID string) bool {
	if !m.RestrictAccounts {
		return true
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return false
	}
	for _, id := range m.AllowedAccounts {
		if id == accountID {
			return true
		}
	}
	return false
}

type Config struct {
	Language string        `json:"language,omitempty"` // "auto", "de", "en"
	Features FeatureFlags  `json:"features"`
	Mailbox  MailboxPolicy `json:"mailbox"`
	MCP      MCPConfig     `json:"mcp,omitempty"`
	Direct   DirectConfig  `json:"direct,omitempty"`
	Theme    ThemeConfig   `json:"theme"`
	AI       AIConfig      `json:"ai"`
	App      AppConfig     `json:"app"`
}

func Default() Config {
	return Config{
		Language: "auto",
		// Safe defaults: theme + writing assistant on, triage off until explicitly enabled.
		Features: FeatureFlags{Theme: true, Assistant: true, Triage: false},
		Mailbox: MailboxPolicy{
			ReadOnly:         true,
			TriageAccountIDs: []string{},
			ScanOnNewMail:    true,
			ScanLimit:        defaultScanLimit,
			ScanDays:         defaultScanDays,
			ArchiveDir:       DefaultArchiveDir(),
		},
		Direct: DirectConfig{
			Mode: EngineDirect,
		},
		Theme: ThemeConfig{
			Mode:          "auto",
			Preset:        "diver",
			LightFallback: "diver-light",
			DarkFallback:  "diver",
			// Recoloring mail bodies can make HTML mails with fixed text colors hard to read: opt-in.
			StyleBody: false,
		},
		AI: AIConfig{
			// One standard AI for every purpose; Agent and Classifier follow it until a purpose
			// gets its own provider in Settings.
			Default:    ProviderConfig{Backend: defaultAgentBackendForOS(runtime.GOOS)},
			Classifier: ProviderConfig{Backend: defaultAgentBackendForOS(runtime.GOOS)},
			Agent:      ProviderConfig{Backend: defaultAgentBackendForOS(runtime.GOOS)},
			// Scans cost no tokens until the user switches AI classification on.
			ClassifyWithAI:    false,
			MaxAICallsPerScan: defaultMaxAICalls,
			SkipNewsletters:   true,
			MaxSnippetChars:   1600,
		},
		App: AppConfig{
			// Auto web preview is opt-in: it adds a whole extra column to the reader,
			// so it stays off until the user flips the toolbar/menu switch.
			LinkPreview: LinkPreviewConfig{
				Enabled:  false,
				Layout:   "side",
				AutoLoad: true,
				Rules:    DefaultLinkPreviewRules(),
			},
		},
	}
}

// defaultAgentBackendForOS picks an API backend on mobile OSes where desktop CLIs cannot run.
func defaultAgentBackendForOS(goos string) string {
	if goos == "android" || goos == "ios" {
		return "gemini-api"
	}
	return "claude-cli"
}

var (
	testSandboxOnce sync.Once
	testSandboxRoot string
)

// testSandboxDir isolates default ConfigDir/DataDir/StateDir during `go test` runs so unit
// tests can never read or overwrite the developer's real MailCove config, DB, or diagnostic log.
func testSandboxDir(sub, appID string) string {
	testSandboxOnce.Do(func() {
		if dir, err := os.MkdirTemp("", "mailcove-test-*"); err == nil {
			testSandboxRoot = dir
		}
	})
	if testSandboxRoot == "" {
		return ""
	}
	return filepath.Join(testSandboxRoot, sub, appID)
}

func configDirFor(appID string) (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, appID), nil
	}
	if testing.Testing() {
		if dir := testSandboxDir("config", appID); dir != "" {
			return dir, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", appID), nil
	}
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, appID), nil
		}
	}
	return filepath.Join(home, ".config", appID), nil
}

func stateDirFor(appID string) (string, error) {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return filepath.Join(xdg, appID), nil
	}
	if testing.Testing() {
		if dir := testSandboxDir("state", appID); dir != "" {
			return dir, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Caches", appID), nil
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, appID), nil
		}
	}
	return filepath.Join(home, ".local", "state", appID), nil
}

func dataDirFor(appID string) (string, error) {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, appID), nil
	}
	if testing.Testing() {
		if dir := testSandboxDir("data", appID); dir != "" {
			return dir, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", appID), nil
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, appID), nil
		}
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, appID), nil
		}
	}
	return filepath.Join(home, ".local", "share", appID), nil
}

func ConfigDir() (string, error)       { return configDirFor(AppID) }
func LegacyConfigDir() (string, error) { return configDirFor(LegacyAppID) }
func LegacyConfigDirs() []string {
	var out []string
	for _, id := range LegacyAppIDs {
		if d, err := configDirFor(id); err == nil && d != "" {
			out = append(out, d)
		}
	}
	return out
}
func DataDir() (string, error)        { return dataDirFor(AppID) }
func StateDir() (string, error)       { return stateDirFor(AppID) }
func LegacyStateDir() (string, error) { return stateDirFor(LegacyAppID) }

func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func Load() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Default(), err
	}
	return loadAtUnlocked(path, true)
}

// Normalize fills empty or out-of-range values with safe defaults.
func Normalize(cfg Config) Config {
	switch cfg.App.MarkRead {
	case MarkReadOnOpen, MarkReadDelay, MarkReadNever:
	default:
		cfg.App.MarkRead = MarkReadOnOpen
	}
	if cfg.App.LinkPreview.Layout != "bottom" {
		cfg.App.LinkPreview.Layout = "side"
	}
	if len(cfg.App.ExpandedFolders) > 0 {
		clean := make(map[string][]string, len(cfg.App.ExpandedFolders))
		for accID, paths := range cfg.App.ExpandedFolders {
			accID = strings.TrimSpace(accID)
			if accID == "" {
				continue
			}
			seen := make(map[string]bool, len(paths))
			out := make([]string, 0, len(paths))
			for _, p := range paths {
				p = strings.Trim(strings.TrimSpace(p), "/")
				if p == "" {
					continue
				}
				low := strings.ToLower(p)
				if !seen[low] {
					seen[low] = true
					out = append(out, p)
				}
			}
			clean[accID] = out
		}
		cfg.App.ExpandedFolders = clean
	}
	if len(cfg.App.PinnedFolders) > 0 {
		clean := make(map[string][]string, len(cfg.App.PinnedFolders))
		for accID, paths := range cfg.App.PinnedFolders {
			accID = strings.TrimSpace(accID)
			if accID == "" {
				continue
			}
			seen := make(map[string]bool, len(paths))
			out := make([]string, 0, len(paths))
			for _, p := range paths {
				p = strings.Trim(strings.TrimSpace(p), "/")
				if p == "" {
					continue
				}
				low := strings.ToLower(p)
				if !seen[low] {
					seen[low] = true
					out = append(out, p)
				}
			}
			clean[accID] = out
		}
		cfg.App.PinnedFolders = clean
	}
	if len(cfg.App.HiddenCalendars) > 0 {
		seen := make(map[string]bool, len(cfg.App.HiddenCalendars))
		out := make([]string, 0, len(cfg.App.HiddenCalendars))
		for _, id := range cfg.App.HiddenCalendars {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		cfg.App.HiddenCalendars = out
	}
	if len(cfg.App.AllowedImageSenders) > 0 {
		seen := make(map[string]bool, len(cfg.App.AllowedImageSenders))
		out := make([]string, 0, len(cfg.App.AllowedImageSenders))
		for _, s := range cfg.App.AllowedImageSenders {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		sort.Strings(out)
		cfg.App.AllowedImageSenders = out
	}
	cfg.App.QuietHours = normalizeQuietHours(cfg.App.QuietHours)
	if cfg.App.TextScale != 0 {
		cfg.App.TextScale = cfg.App.EffectiveTextScale()
	}
	if cfg.App.LinkPreview.Rules == nil {
		cfg.App.LinkPreview.Rules = DefaultLinkPreviewRules()
	}
	if len(cfg.AI.CloudConsentProviders) > 0 {
		seen := make(map[string]bool, len(cfg.AI.CloudConsentProviders))
		out := make([]string, 0, len(cfg.AI.CloudConsentProviders))
		for _, p := range cfg.AI.CloudConsentProviders {
			p = strings.ToLower(strings.TrimSpace(p))
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
		sort.Strings(out)
		cfg.AI.CloudConsentProviders = out
	}
	if cfg.AI.MaxSnippetChars <= 0 {
		cfg.AI.MaxSnippetChars = 1600
	}
	if cfg.AI.MaxAICallsPerScan <= 0 {
		cfg.AI.MaxAICallsPerScan = defaultMaxAICalls
	}
	if cfg.AI.MaxAICallsPerScan > maxMaxAICalls {
		cfg.AI.MaxAICallsPerScan = maxMaxAICalls
	}
	legacyAI := strings.TrimSpace(cfg.AI.Default.Backend) == ""
	cfg.AI = normalizeAI(cfg.AI)
	if legacyAI && cfg.AI.Classifier != cfg.AI.Default {
		// Jobs without a provider used the classifier's; they now follow the standard AI.
		cfg.Mailbox.TriageJobs = slices.Clone(cfg.Mailbox.TriageJobs) // the caller keeps its own
		for i := range cfg.Mailbox.TriageJobs {
			if strings.TrimSpace(cfg.Mailbox.TriageJobs[i].Provider.Backend) == "" {
				cfg.Mailbox.TriageJobs[i].Provider = cfg.AI.Classifier
			}
		}
	}
	if cfg.Mailbox.TriageAccountIDs == nil {
		cfg.Mailbox.TriageAccountIDs = []string{}
	}
	if cfg.Mailbox.ScanLimit <= 0 {
		cfg.Mailbox.ScanLimit = defaultScanLimit
	}
	if cfg.Mailbox.ScanLimit > maxScanLimit {
		cfg.Mailbox.ScanLimit = maxScanLimit
	}
	if cfg.Mailbox.ScanDays <= 0 {
		cfg.Mailbox.ScanDays = defaultScanDays
	}
	if cfg.Mailbox.ScanDays > maxScanDays {
		cfg.Mailbox.ScanDays = maxScanDays
	}
	if cfg.Mailbox.ArchiveDir == "" {
		cfg.Mailbox.ArchiveDir = DefaultArchiveDir()
	}
	cfg.Mailbox.TriageJobs = normalizeTriageJobs(cfg.Mailbox.TriageJobs)
	if len(cfg.MCP.AllowedAccounts) > 0 {
		seen := make(map[string]bool, len(cfg.MCP.AllowedAccounts))
		out := make([]string, 0, len(cfg.MCP.AllowedAccounts))
		for _, id := range cfg.MCP.AllowedAccounts {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		if len(out) > 0 {
			cfg.MCP.AllowedAccounts = out
		} else {
			cfg.MCP.AllowedAccounts = nil
		}
	} else {
		cfg.MCP.AllowedAccounts = nil
	}
	cfg.Direct = normalizeDirect(cfg.Direct)
	return cfg
}

// ApplyPatch merges a partial JSON config onto base. Top-level and nested fields that are
// absent from the patch keep their current values; arrays present in the patch replace the old ones.
func ApplyPatch(base Config, patch []byte) (Config, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(patch, &keys); err != nil {
		return base, err
	}
	// encoding/json decodes into existing slice elements, so stale entries could survive.
	// Reset slices the patch replaces before decoding.
	if raw, ok := keys["app"]; ok {
		var ak map[string]json.RawMessage
		if err := json.Unmarshal(raw, &ak); err == nil {
			if lpRaw, ok := ak["linkPreview"]; ok {
				var lp map[string]json.RawMessage
				if err := json.Unmarshal(lpRaw, &lp); err == nil {
					if _, ok := lp["rules"]; ok {
						base.App.LinkPreview.Rules = nil
					}
				}
			}
		}
	}
	if raw, ok := keys["mailbox"]; ok {
		var mb map[string]json.RawMessage
		if err := json.Unmarshal(raw, &mb); err == nil {
			if _, ok := mb["triageAccountIds"]; ok {
				base.Mailbox.TriageAccountIDs = nil
			}
			if _, ok := mb["triageExcludedAccountIds"]; ok {
				base.Mailbox.TriageExcludedAccountIDs = nil
			}
		}
	}
	if raw, ok := keys["mcp"]; ok {
		var mk map[string]json.RawMessage
		if err := json.Unmarshal(raw, &mk); err == nil {
			if _, ok := mk["allowedAccounts"]; ok {
				base.MCP.AllowedAccounts = nil
			}
		}
	}
	if raw, ok := keys["direct"]; ok {
		var dk map[string]json.RawMessage
		if err := json.Unmarshal(raw, &dk); err == nil {
			if _, ok := dk["accounts"]; ok {
				base.Direct.Accounts = nil
			}
			if _, ok := dk["icalFeeds"]; ok {
				base.Direct.ICalFeeds = nil
			}
		}
	}
	if raw, ok := keys["ai"]; ok {
		var aiKeys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &aiKeys); err == nil {
			// A patched endpoints map replaces the old one (and never mutates the caller's map).
			if _, ok := aiKeys["endpoints"]; ok {
				base.AI.Endpoints = nil
			}
			if _, ok := aiKeys["cloudConsentProviders"]; ok {
				base.AI.CloudConsentProviders = nil
			}
		}
	}
	if err := json.Unmarshal(patch, &base); err != nil {
		return base, err
	}
	return Normalize(base), nil
}

func Save(cfg Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return SaveAt(path, cfg)
}
