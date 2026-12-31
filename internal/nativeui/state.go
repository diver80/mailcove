package nativeui

// Threading model
// ---------------
// mygo builds the UI on a single UI (main) thread. Every App field is owned by that thread: it
// is read and written only from render callbacks, mygo event callbacks and closures passed to
// emitUpdate (which mygo runs on the UI thread). Background goroutines never touch App fields:
// they work on snapshots taken on the UI thread before they start, obtain the bridge client via
// a.client() (mutex-guarded, returns backend.ErrOffline instead of nil) and publish results
// with emitUpdate. Methods documented "safe from any goroutine" post themselves to the UI thread;
// all other exported methods must be called on the UI thread.

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
	anyllm "github.com/mozilla-ai/any-llm-go"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/copilot"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/theme"
	"github.com/diver80/mailcove/internal/triage"
)

const (
	alertMailPrefix      = "mailcove-mail-"
	alertMailBatchPrefix = "mailcove-mail-batch-"
	alertCalPrefix       = "mailcove-cal-"
)

type Options struct {
	StartHidden  bool
	DisableTray  bool
	ConfigLoader func() (config.Config, error)
	ConfigSaver  func(config.Config) error
	Store        *triage.Store
	AnyLLMOpts   []anyllm.Option
	// Backend is the in-process access to the mail engine, the AI layer and the jobs.
	Backend       *backend.Client
	Direct        DirectController // account setup, Google/iCal, contacts, Thunderbird import
	Version       string           // build version string (e.g. "0.7.13")
	InitialMailto string           // optional mailto: URL passed on launch
	OnReady       func()           // optional callback invoked once mygo.App.WhenReady fires
	// CrashDir holds the per-run crash logs (<StateDir>/crashes); CrashLogPath is this run's own
	// log, which is never reported as a previous crash.
	CrashDir     string
	CrashLogPath string
	// UpdateCheckDisabled is the build-time switch (main.updateCheck) for package-manager
	// builds: no update check runs and the setting is hidden.
	UpdateCheckDisabled bool
}

type ChatEntry struct {
	ID        string
	Role      string // "user", "assistant"
	Content   string
	Tools     []ToolTrace
	Status    string
	Streaming bool
	Error     string
	ActionIDs []string // pending copilot actions proposed in this turn
}

type ToolTrace struct {
	ID      string
	Name    string
	Summary string
	Done    bool
}

type AlertItem struct {
	ID        string
	Kind      string // "mail", "calendar", "system"
	Title     string
	Subtitle  string
	Body      string
	MessageID string
	CreatedAt time.Time
}

type ExtractedEvent struct {
	HasEvent    bool   `json:"hasEvent"`
	Title       string `json:"title"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"allDay"`
	Location    string `json:"location"`
	Description string `json:"description"`
}

type ContactProposal struct {
	Extracted        ai.ExtractedContact
	Existing         *backend.ContactRecord
	Status           string   // "new", "enrich", "complete"
	MissingFieldKeys []string // canonical field keys ("firstName", "lastName", ...)
	MissingFields    []string // localized missing field labels for current UI language
	Applied          bool
	AppliedAction    string // "imported" | "enriched"
	Ignored          bool
}

type toastItem struct {
	msg  string
	kind string
}

// inspectorState is the message inspector (AI results, contact discovery).
type inspectorState struct {
	inspectorMode    string
	inspectorLoading bool
	inspectorResult  string
	inspectorDraft   string
	// inspectorMove is a folder the AI proposed to move the inspected mail to (nil: none).
	inspectorMove       *backend.Folder
	inspectorMoveMsgID  string
	inspectorEvent      *ExtractedEvent
	inspectorContacts   []ContactProposal
	inspectorError      string
	inspectorSeq        uint64
	addressBooks        []backend.AddressBook
	contactsBookLabels  []string
	contactsBookByLabel map[string]string
	selectedContactBook string
	contactsSupported   bool
	contactsBusy        bool
}

// FilePickRequest describes a native OS open/save file dialog request.
type FilePickRequest struct {
	Mode        string // "open", "open-multi", "dir", "save"
	Title       string
	DefaultPath string
	FilterName  string
	Extensions  []string
	ShowHidden  bool
}

// composeState is the compose modal.
type composeState struct {
	composeOpen bool
	// composeBaseline is the compose content as opened; closing with other content asks first
	// (composeCloseAsk) instead of losing it.
	composeBaseline    string
	composeCloseAsk    bool
	composePendingOpen func() // opener waiting for a dirty compose to close (guardComposeOpen)
	// composePendingSticky: composePendingOpen survives "Keep writing" (an undone send's mail).
	composePendingSticky bool
	composeSnapCache     composeSnapshotCache
	composeAccountID     string
	composeAccountLabel  string
	composeIdentityID    string
	composeFromEmail     string
	composeFromName      string
	composeDraftID       string
	// composeDiscardedSeq is the compose session closed by "Verwerfen": an auto-save of it that
	// lands later is deleted again.
	composeDiscardedSeq uint64
	// composeSentSeqs tracks compose sessions that were sent (immediately or via Undo-Send) so
	// any late in-flight autosave callback deletes the orphan draft instead of leaving it behind.
	composeSentSeqs       map[uint64]bool
	composeAutoSaveCancel context.CancelFunc
	composeQuitAsk        bool
	composeQuitConfirmed  bool
	// composeCaret is the caret (runes) the user left in the plain-text body while it read
	// composeCaretBody; composeCaretApply moves the field's caret there in the next frame.
	composeCaret             int
	composeCaretBody         string
	composeCaretOK           bool
	composeCaretApply        bool
	composeBCCLeft           string // "always BCC" addresses an encrypted reply leaves out
	composeSelA, composeSelB int    // the last selection in the text field (runes) …
	composeSelBody           string // … while it read this
	composeReplyTo           string
	composeReplyType         string
	composeInReplyTo         string
	composeReferences        string
	composeTo                string
	composeCC                string
	composeBCC               string
	composeSubject           string
	composeBody              string
	composeBodyHTML          string
	composeEditor            ComposeEditorHost
	composeEditorGen         int
	composeEditorLoadedGen   int
	composeEditorDirty       bool
	picturesSeq              int // the latest withPictures
	forwardPics              atomic.Pointer[forwardPictures]
	// composePicsMissing is the mail whose embedded pictures the editor shows the forward or draft
	// without, "" for none (UI thread).
	composePicsMissing       string
	composeSyncSeq           uint64
	composeSessionSeq        uint64
	composeForwardHTML       string
	composeForwardMsgID      string
	composeForwardFrom       string
	composeForwardDate       string
	composeForwardSubj       string
	composeForwardSep        string
	composeKeepHTML          bool
	composeAttachments       []string
	composeSourceAttachments []backend.SourceAttachment
	composeAttachInput       string
	composeAttachPathOpen    bool
	composeSuggestTo         []mailengine.RecipientSuggestion
	composeSuggestCC         []mailengine.RecipientSuggestion
	composeSuggestBCC        []mailengine.RecipientSuggestion
	composeLastToQuery       string
	composeLastCCQuery       string
	composeLastBCCQuery      string
	composeSuggest           composeSuggestState
	composeContactPickerOpen bool
	composeContactFilter     string
	composeBusy              bool
	composeConfirm           bool
	composeConfirmAt         time.Time
	composeNonce             string // per compose session; send idempotency key = nonce + content hash
	composeSign              int    // 0: default, 1: sign, 2: don't sign
	composeDirtyAt           time.Time
	composePrevSnap          string
	composeAutoSaveLast      time.Time
	composeAutoSaveSavedAt   time.Time
	composeAutoSaveBusy      bool
	composeAutoSaveSnap      string
	composeMissingAttWarn    string
	composeMissingAttAck     bool
	composeArchive           bool  // send with "Send & archive": archive the answered mail
	composeWarnSendAt        int64 // "send later" time of the send the attachment warning holds
	when                     whenUI
	composeTplOpen           bool
	composeTplName           string
	composeSourceMsg         *backend.MessageDetail
	composeAIOpen            bool
	composeAIPrompt          string
	composeAILoading         bool
	composeAISeq             uint64
	composeAIMode            string
	composeAIResult          string
	composeAISubject         string
	composeAIReview          []string
	composeAIError           string
	composeAIBeforeUndo      string
	composeAIUndoReady       bool
	composeAIHandledEnter    bool
	focusComposeAI           bool
	composeAutoSaveStop      chan struct{}
	// scanRunning: a triage scan runs in the host; arch: the "Archive & cleanup" dialog.
	scanRunning bool
	arch        archiveUI
	settings    settingsUI
	// markReadSeq identifies the latest opening of a mail, so a delayed "mark read" from an
	// earlier one is dropped.
	markReadSeq  int
	pendingRead  map[string]pendingReadOp
	readOpSeq    uint64
	focusReadIDs map[string]bool
	// conversation is the open mail's conversation in the reading pane.
	conversation conversationUI
	find         mailFind
	// composeEncrypt: S/MIME or OpenPGP encrypt outgoing mail.
	composeEncrypt bool
	// composeCryptoTech: 0 = Auto, 1 = S/MIME, 2 = OpenPGP
	composeCryptoTech int
	// composeReplyEncrypted: the mail being answered is encrypted, so the reply is sent encrypted.
	composeReplyEncrypted bool
	// composeHasDecrypted: the body quotes or forwards the decrypted text of an encrypted mail;
	// sending it unencrypted asks first (composePlainWarn, composePlainAck).
	composeHasDecrypted bool
	composePlainWarn    bool
	composePlainAck     bool
}

// eventState is the create/edit event modal and the calendar picker data.
type eventState struct {
	// evDetailOpen/evDetail: read-only event details modal (from month/week chips).
	evDetailOpen bool
	evDetail     backend.CalendarEvent
	// calExpanded: agenda rows expanded inline, keyed by calEventKey.
	calExpanded      map[string]bool
	eventOpen        bool
	eventBaseline    string
	eventCloseAsk    bool
	eventPendingOpen func()
	eventEditingID   string // non-empty when editing an existing event
	eventEditCalID   string // calendar ID of the event being edited
	eventEditingEv   backend.CalendarEvent
	eventCalendar    string
	eventCalLabels   []string
	eventCalByLabel  map[string]string
	icsTargetCal     string // selected writable calendar label in the open mail's .ics banner
	icsTargetMsgID   string // message ID for which icsTargetCal was initialized
	icsLastCalLabel  string // last calendar label manually chosen by the user for .ics invites
	eventTitle       string
	eventStart       string
	eventEnd         string
	eventAllDay      bool
	eventLocation    string
	eventDesc        string
	eventRecurrence  int    // 0: none, 1: daily, 2: weekly, 3: monthly, 4: yearly
	eventRecCount    string // optional COUNT (e.g. "10")
	eventRecUntil    string // optional UNTIL (YYYY-MM-DD)
	eventReminder    int    // minutes before the start, backend.ReminderNone for none
	eventBusy        bool
	// Attendees as typed ("Name <a@b>, c@d"), their autocomplete, and what to do with them.
	eventAttendees     string
	eventAttSuggest    []mailengine.RecipientSuggestion
	eventAttLastQuery  string
	eventSendInvites   bool   // mail the invitation / the change
	eventAddMeet       bool   // Google and Microsoft calendars: ask for a Meet or Teams link
	eventInviteAccount string // account ID the invitation goes out from (local, CalDAV)
	eventTeamsSelf     bool   // "Plan in Teams" also invites the own address
	// attExpanded: attendee lists shown in full, keyed by where they are shown.
	attExpanded map[string]bool
}

// calDeleteState is the delete-confirmation dialog for calendar events.
type calDeleteState struct {
	calDelOpen   bool
	calDelNotify bool // send the attendees a cancellation
	calDelEvent  backend.CalendarEvent
	calDelBusy   bool
	calDelError  string
}

type App struct {
	opts          Options
	cfg           config.Config
	store         *triage.Store
	copilotRunner *copilot.Runner

	// Hooks supplied by the desktop shell (nil in headless tests). All are called on the UI thread.
	updateUI      func(func())
	onTray        func()
	onShowMain    func()
	onHideFly     func()
	onNotify      func(item AlertItem)
	onLangChanged func()
	// keys is the resolved keymap (nil: resolve it from cfg); onKeymapChanged updates the app menu.
	keys               *keymap
	onKeymapChanged    func()
	onPickFile         func(req FilePickRequest, onDone func(paths []string))
	onSaveCopy         func(path, name string) (string, error)
	onPrint            func(title, htmlDoc string)
	detachedAuxWindows bool
	onSyncAuxWindows   func()
	composeWindowSeq   uint64
	eventWindowSeq     uint64

	// Connection & live status
	appVersion  string
	engineReady bool
	// accountsLoaded is set once the engine has answered the account list at least once. Until
	// then an empty a.accounts means "not loaded yet", not "no account configured", so the
	// welcome/onboarding card must not show (it looked like a lost setup on slow starts).
	accountsLoaded bool
	// foldersLoaded is the same for a.folders: until then the phone's home shows placeholders
	// where the accounts' folders will be.
	foldersLoaded  bool
	networkOffline bool

	netOfflineGen int // noteNetworkOffline: a newer report cancels a pending "offline"
	// The last background wake-up, for the settings on phones (background_status.go).
	bgRunsShown bool
	bgRun       mailengine.BackgroundRun
	bgRunFound  bool
	bgRunAt     time.Time
	bgRunBusy   bool

	readOnly        bool
	lastSync        time.Time
	lastError       string
	phone           phoneUI           // the phone layout (phone.go)
	winW, winH      float32           // the main window's size, as last built
	syncErrors      map[string]string // account ID → last sync error, until it syncs again
	lastLoadWarning string
	loading         bool
	refreshing      bool
	refreshPending  bool

	// Theme & Language (DE/EN)
	activePalette theme.Palette
	themeSource   string
	uiTheme       *uiThemeState
	themeChoices  []themeChoice
	themeLabel    string
	langChoice    string // "auto", "de", "en"
	langLabel     string // "Auto", "Deutsch", "English"
	lang          string // resolved: "de" or "en"
	langAtomic    atomic.Pointer[string]
	themeCfg      atomic.Pointer[config.ThemeConfig]

	// Navigation & filters
	navID              string // "focus", "recent", "action", "calendar", "contacts", or "folder:<id>"
	lastMailNavID      string // remembered mail view when switching between Mail / Calendar / Contacts
	secViewsOpen       bool
	secTriageOpen      bool
	secFoldersOpen     bool
	secAccountOpen     map[string]*bool // per-account folder sections (folders.go)
	secMoreFoldersOpen map[string]bool  // per-account "More folders" collapsible block (folders.go)
	collapsedFolders   map[string]bool  // folder tree: collapsed folders by account+path
	folderCollapseSeen map[string]bool  // folder keys whose startup collapse default was applied
	searchQuery        string
	lastSearchQuery    string
	searchScope        int    // searchEverywhere (default), searchAccount, searchFolder
	selectedAccount    string // "" = All Accounts
	accountLabels      []string
	accountIDByLabel   map[string]string
	calDays            int             // 7, 14, 30 (Agenda mode)
	calViewMode        int             // 0 = Month Grid, 1 = Week Grid, 2 = Day Timeline, 3 = Agenda
	calViewLoaded      bool            // whether calViewMode was restored from config.json
	calCursor          time.Time       // reference date for Month/Week/Day navigation
	calMiniCursor      time.Time       // displayed month in the calendar sidebar's mini-month
	calLoadedStart     time.Time       // start of loaded calendar window (zero in test stubs)
	calLoadedEnd       time.Time       // end of loaded calendar window
	calDayScrolledKey  string          // last day key auto-scrolled in Day view
	calSearchQuery     string          // top-bar search query when viewing Calendar
	lastCalSearch      string          // tracks empty <-> non-empty widened fetch transitions
	hiddenCalendars    map[string]bool // calendar IDs toggled off in multi-select filter
	hiddenCalsLoaded   bool            // whether hiddenCalendars was initialized from config.json
	calFilterOpen      bool            // multi-select calendar popover state
	showCopilot        bool
	copilotModelOpen   bool // the AI panel's provider/model settings are unfolded
	hideSidebar        bool
	sidebarPeek        bool // the user showed the sidebar although the AI panel collapses it (this session)
	notifyEnabled      bool

	// How macOS shows MailCove's notifications, for the settings (notify_settings.go).
	sysNotify      sysNotifyStatus
	sysNotifyAt    time.Time
	sysNotifyBusy  bool
	sysNotifyProbe func() sysNotifyStatus
	sysNotifyOpen  func(focus bool)

	// Which app opens email links, for the settings (mail_handler.go).
	mailHandler        mailHandler
	mailHandlerState   mailHandlerState
	mailHandlerAt      time.Time
	mailHandlerBusy    bool
	mailHandlerSetting bool
	mailHandlerSeq     int // changes with every click: older answers of the system do not count
	mailHandlerHint    string
	mailHandlerErr     bool

	// sysNotifyAsking: the system's permission prompt is up (Android POST_NOTIFICATIONS).
	sysNotifyAsking bool

	sidebarSplit     float32
	mailSplit        float32
	copilotSplit     float32
	lastLayoutKey    string
	lastLayoutSaveAt time.Time

	// Mailbox & Calendar data
	accounts        []backend.Account
	folders         []backend.Folder
	messages        []backend.MessageHeader
	outboxItems     []backend.OutboxEntry
	outboxOpen      bool
	outboxBusy      bool
	msgLoadSeq      uint64 // incremented per message-list load; stale responses are dropped
	listRefreshSeq  uint64 // refreshAfterAction: only the last of a burst of actions reloads
	totalMessages   int
	mailListFilter  int // 0=All, 1=Unread, 2=Starred, 3=Attachments
	snoozedCount    int
	snoozeSeq       uint64
	waitingReplies  []backend.MessageHeader
	waitingReplyIDs map[string]bool
	actSnoozeOpen   bool
	bulkSnoozeOpen  bool
	// Paging: nextCursor continues the list (empty at its end); listKey names the view the list
	// shows, so a reload of the same view keeps the pages already loaded.
	nextCursor          string
	loadingMore         bool
	listKey             string
	listSearched        bool // the list shows a search's results
	focusUnread         int
	focusTotal          int
	selectedID          string
	selectedMsg         *backend.MessageDetail
	readerBody          readerBody      // selectedMsg's body as Markdown (mailbody.go)
	readerPlain         bool            // show the text version of HTML mails
	readerHistOpen      map[string]bool // body view key -> quoted reply history unfolded
	readerSource        bool            // show raw RFC 5322 plaintext + all headers ("Quelltext")
	inspector           messageInspector
	readerSourceOnlyHdr bool   // true = show decoded headers only; false = full raw plaintext + headers
	readerSourceFilter  string // live case-insensitive filter for headers/source lines
	readerSourceMsgID   string // message ID currently loaded into readerSourceData
	readerSourceBusy    bool   // async fetch of raw source in progress
	readerSourceErr     string // error loading raw source (if any)
	readerSourceData    mailengine.MessageSource
	readerHTML          bool           // opt-in original HTML view in sandboxed WebView
	readerHTMLHost      ReaderHTMLHost // embedded sandboxed WebView host (nil if unavailable)
	readerHTMLSeq       uint64         // guards async inline-image fetch against stale message loads
	readerHTMLMsgID     string         // message shown or loading in readerHTMLHost
	readerHTMLBusy      bool           // document being built (images fetched, HTML sanitized)
	readerHTMLHeight    float32        // measured height of the document, 0 until known

	// Reader image state (mutex-guarded because markdown.Options.LoadImage runs on worker goroutines)
	readerImgMu         sync.RWMutex
	readerImgMsgID      string
	readerImgAllowed    map[string]bool
	readerImgCache      map[string]ui.ImageSource
	readerImgBytes      map[string][]byte
	readerImgBytesTotal int
	readerImgPending    map[string]bool
	readerImgFailed     map[string]bool

	// Server-side IMAP search state
	serverSearchBusy      bool
	serverSearchSeq       uint64
	serverSearchDoneQuery string
	serverSearchDoneKey   string
	serverSearchCount     int

	// Reversible action Undo state (⌘Z) and timed Undo Send queue
	undo         *undoAction
	undoBusy     bool
	pendingSends []*pendingComposeSend
	// Quitting while a countdown runs: the question, its answers, and the countdowns it stopped.
	sendQuitAsk       bool
	sendQuitWait      bool // send now, then quit
	sendQuitConfirmed bool // quit, the mails go out at the next start
	sendsHeld         bool
	sendsHoldSeq      int
	sendsHoldMu       sync.Mutex
	sendsHoldDone     int            // guarded by sendsHoldMu
	sendHandovers     sync.WaitGroup // mails on their way to the engine
	// readerSelectText backs the phone's read-only, selectable text view of the open mail.
	readerSelectText string
	// undoSendTick advances once per countdown second; only the Undo-Send label reads it.
	undoSendTick int
	attPreview   attachmentPreviewState
	cmdPalette   command.State
	liveQRHost   LiveQRScannerHost

	// Pending mailto: URI received before UI finished startup
	pendingMailto string
	calendars     []backend.Calendar
	events        []backend.CalendarEvent
	triageState   triage.State
	barSummary    triage.BarSummary

	// Markdown compose mode (compose_markdown.go) and the compose window's toggles.
	composeMD          bool    // this session writes Markdown instead of the HTML editor
	composeMDPref      bool    // new sessions start in Markdown (cfg.App.ComposeMarkdown)
	composeMDSession   uint64  // the composeSessionSeq whose body is already Markdown
	composeMDGen       int     // the composeEditorGen whose body is already Markdown
	composeMDSwitching bool    // reading the HTML editor before switching to Markdown
	composeMDPreview   bool    // the text area shows its rendered preview
	composeFmtBar      bool    // the format bar shows (Aa; cfg.App.ComposeFormatBar)
	composeCcOpen      bool    // CC and BCC show although empty
	composeMDSplit     float32 // Markdown mode: the text's share (%) above the kept quote
	composeMDTailCache *composeMDTail

	// A mailcove-pair:// link opened from outside the app, waiting for the user to confirm
	// the transfer (pairLinkOpen shows the dialog).
	pairLinkURI  string
	pairLinkOpen bool
	linkWarn     linkWarnState

	// Widget states
	sigs        uiSignalsState
	mailList    listStateHolder
	widgets     uiWidgetsState
	focusSearch bool
	focusChat   bool
	toasts      []toastItem

	inspectorState
	copilotState
	quickRuleState
	composeState
	eventState
	calDeleteState
	movePickerState
	direct     directUI
	contacts   contactsUI
	activity   activityUI
	triageRev  triageReviewUI
	preview    webPreviewState
	quickReply quickReplyState
	subs       subsState

	// Keyboard: "press again to confirm" for key actions on several mails (keymap.go).
	keyArmSig string
	keyArmAt  time.Time
	// rowCompose: a reply/forward from a list row's menu waiting for its mail to load.
	rowCompose rowComposeReq
	// selSum: the AI summary of the checked mails (ai_selection.go).
	selSum selectionSummary

	// Update check (update_check.go) and diagnostics report / crash hint (diagnostics_ui.go).
	upd  updateUI
	diag diagUI

	// Help Modal
	helpOpen  bool
	helpTopic string // "all", "overview", "local", "ai", "rules", "contacts", "shortcuts"

	// Compact keyboard shortcuts dialog (h, "? Shortcuts" in the footer).
	shortcutsOpen bool

	// AI Assistant: the open mail is the chat's context unless the user detached that mail
	// (global mailbox & calendar mode) with the × on its context chip; opening another mail
	// attaches it again.
	copilotDetachedID string

	// Notifications & SSE deduplication (UI thread)
	seenMails      map[string]bool
	heldMails      []backend.MessageHeader // arrived in quiet hours, see releaseHeldMails
	dialogs        []*bool                 // open flags, see trackDialog
	notifiedEvents map[string]bool
	recentAlerts   []AlertItem
	readerSignIn   readerSignIn
	signIn         *signInOffer // banner with the newest sign-in code or link

	// Config persistence guard & load-error state.
	cfgMu                sync.Mutex
	configLoadErr        string
	configQuarantinePath string
	onConfirmQuit        func()

	// Debounced reloads triggered by SSE events (safe from any goroutine).
	msgReload *debouncer
	calReload *debouncer
}

func NewApp(opts Options) *App {
	if opts.ConfigLoader == nil {
		opts.ConfigLoader = config.Load
	}
	if opts.ConfigSaver == nil {
		opts.ConfigSaver = config.Save
	}
	if opts.Store == nil {
		if st, err := triage.OpenStore(); err == nil {
			opts.Store = st
		}
	}

	cfg, cfgLoadErr := opts.ConfigLoader()
	if cfgLoadErr != nil {
		cfg = config.Default()
	}

	pal, src := theme.ResolveActive(cfg.Theme)
	choices := buildThemeChoices()
	langChoice := normalizeLangPref(cfg.Language)
	resolvedLang := resolveUILang(langChoice)
	allAcc := allAccountsLabelLang(resolvedLang)

	a := &App{
		opts:             opts,
		cfg:              cfg,
		store:            opts.Store,
		appVersion:       strings.TrimSpace(opts.Version),
		engineReady:      opts.Backend != nil,
		readOnly:         cfg.Mailbox.ReadOnly,
		activePalette:    pal,
		themeSource:      src,
		uiTheme:          newUIThemeState(pal),
		themeChoices:     choices,
		themeLabel:       matchThemeLabel(cfg.Theme, choices),
		langChoice:       langChoice,
		langLabel:        langLabelForPref(langChoice),
		lang:             resolvedLang,
		navID:            "focus",
		lastMailNavID:    "focus",
		secViewsOpen:     true,
		secTriageOpen:    true,
		secFoldersOpen:   true,
		selectedAccount:  "",
		accountLabels:    []string{allAcc},
		accountIDByLabel: map[string]string{allAcc: ""},
		calDays:          14,
		calViewMode:      calendarViewModeFromName(cfg.App.CalendarView),
		calCursor:        clockNow(),
		showCopilot:      cfg.App.ShowCopilot != nil && *cfg.App.ShowCopilot,
		hideSidebar:      cfg.App.HideSidebar != nil && *cfg.App.HideSidebar,
		notifyEnabled:    cfg.App.NotifyEnabled == nil || *cfg.App.NotifyEnabled,
		sidebarSplit:     max(float32(180), cfg.App.SidebarSplit),
		mailSplit:        defaultMailSplit(cfg.App.MailSplit),
		copilotSplit:     cfg.App.CopilotSplit,
		composeMDSplit:   defaultComposeMDSplit(cfg.App.ComposeMarkdownSplit),
		helpTopic:        "all",
		seenMails:        make(map[string]bool),
		syncErrors:       make(map[string]string),
		notifiedEvents:   make(map[string]bool),
		msgReload:        &debouncer{delay: reloadDebounce, maxDelay: reloadMaxDelay},
		calReload:        &debouncer{delay: reloadDebounce, maxDelay: reloadMaxDelay},
		mailList:         listStateHolder{selected: -1},
	}
	a.checkedIDs = make(map[string]bool)
	a.lastCheckedIndex = -1
	a.composeMDPref = cfg.App.ComposeMarkdown != nil && *cfg.App.ComposeMarkdown
	if cfgLoadErr != nil {
		a.setConfigLoadError(cfgLoadErr)
	}
	a.composeFmtBar = cfg.App.ComposeFormatBar != nil && *cfg.App.ComposeFormatBar
	a.quickRuleAction = "trash"
	a.agentBackend = cfg.AI.Agent.Backend
	a.agentModel = cfg.AI.Agent.Model
	a.pendingActions = make(map[string]*pendingAction)
	tc := cfg.Theme
	a.themeCfg.Store(&tc)
	a.storeLang(resolvedLang)
	a.quickRuleActionLabel = quickRuleActionLabelLang(a.quickRuleAction, resolvedLang)
	a.initProvidersFromStatic()
	a.markCopilotProviderSaved()
	if strings.TrimSpace(opts.InitialMailto) != "" {
		a.pendingMailto = strings.TrimSpace(opts.InitialMailto)
	}
	a.copilotRunner = &copilot.Runner{
		ConfigLoader: opts.ConfigLoader,
		ClientFunc:   a.liveClient,
		Store:        a.store,
		AnyLLMOpts:   opts.AnyLLMOpts,
	}
	return a
}

func defaultMailSplit(saved float32) float32 {
	if saved <= 0 {
		return 340
	}
	return max(float32(280), saved)
}

func (a *App) SetHooks(update func(func()), onTray func(), onShowMain func(), onHideFly func(), onNotify func(AlertItem)) {
	a.updateUI = update
	a.onTray = onTray
	a.onShowMain = onShowMain
	a.onHideFly = onHideFly
	a.onNotify = onNotify
}

// SetLiveQRScannerHost registers the mobile camera live-QR scanner host (Android/iOS).
func (a *App) SetLiveQRScannerHost(h LiveQRScannerHost) {
	a.liveQRHost = h
}

// FlyoutBackgroundHex returns the active theme's opaque surface color as "#rrggbb" for
// mygo.FlyoutOptions.BackgroundColor (v0.11.1+).
func (a *App) FlyoutBackgroundHex() string {
	if a.uiTheme != nil && a.uiTheme.theme != nil {
		c := a.uiTheme.theme.Surface
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return "#1e1e2e"
}

// SetLanguageHook registers a callback (UI thread) run after the UI language changed, e.g. to
// update the window title and the application menu.
func (a *App) SetLanguageHook(fn func()) { a.onLangChanged = fn }

// SetKeymapHook registers a callback (UI thread) run after the keyboard shortcuts changed.
func (a *App) SetKeymapHook(fn func()) { a.onKeymapChanged = fn }

// SetFilePickerHook registers the native OS file/folder dialog callback supplied by desktopShell.
func (a *App) SetFilePickerHook(fn func(req FilePickRequest, onDone func(paths []string))) {
	a.onPickFile = fn
}

// SetSaveCopyHook registers the system's "save a copy" picker (phones: the storage access
// framework), which takes a file the engine wrote into the app's private cache. It blocks.
func (a *App) SetSaveCopyHook(fn func(path, name string) (string, error)) { a.onSaveCopy = fn }

// SetPrintHook registers the native print callback supplied by desktopShell.
func (a *App) SetPrintHook(fn func(title, htmlDoc string)) {
	a.onPrint = fn
}

// SetAuxWindowHook enables detached native desktop windows for Compose and Calendar Event
// dialogs so users can keep reading mails and browsing the calendar alongside them.
func (a *App) SetAuxWindowHook(fn func()) {
	a.detachedAuxWindows = fn != nil
	a.onSyncAuxWindows = fn
	if a.detachedAuxWindows { // drawn in the main window before, they counted as its dialogs
		a.untrackDialog(&a.composeOpen)
		a.untrackDialog(&a.eventOpen)
	}
}

func (a *App) syncAuxWindows() {
	if a.onSyncAuxWindows != nil {
		a.onSyncAuxWindows()
	}
	a.notifyUI()
}

// ComposeWindowTitle returns the localized title for the Compose dialog / window.
func (a *App) ComposeWindowTitle() string {
	switch a.composeReplyType {
	case "reply":
		return a.tr("Antwort verfassen", "Compose Reply")
	case "replyAll":
		return a.tr("Allen antworten", "Reply All")
	case "forward":
		return a.tr("Weiterleiten", "Forward Email")
	case "draft":
		return a.tr("Entwurf weiterbearbeiten", "Edit Draft")
	default:
		if a.composeReplyTo != "" {
			return a.tr("Antwort verfassen", "Compose Reply")
		}
		return a.tr("Neue E-Mail", "New Email")
	}
}

// EventWindowTitle returns the localized title for the Calendar Event create/edit window.
func (a *App) EventWindowTitle() string {
	if a.eventEditingID != "" {
		return a.tr("Termin bearbeiten", "Edit Calendar Event")
	}
	return a.tr("Neuer Kalendereintrag", "New Calendar Event")
}

// TryCloseComposeWindow attempts to close Compose; if unsaved edits exist, it keeps Compose
// open with the confirmation banner and returns false.
func (a *App) TryCloseComposeWindow() bool {
	if !a.composeOpen {
		return true
	}
	if a.composeBaseline != "" && a.composeSnapshot() != a.composeBaseline {
		a.composeCloseAsk = true
		return false
	}
	a.closeCompose()
	return true
}

// CloseEventDialog closes the Calendar Event create/edit modal or detached window.
func (a *App) CloseEventDialog() {
	a.eventOpen = false
	a.eventCloseAsk = false
	a.eventBaseline = ""
	a.eventPendingOpen = nil
	a.syncAuxWindows()
	a.notifyUI()
}

// pickFile opens a native OS file dialog when a desktop shell is attached.
func (a *App) pickFile(req FilePickRequest, onDone func(paths []string)) {
	if a.onPickFile == nil {
		a.toast(a.tr("Dateidialog im aktuellen Modus nicht verfügbar — bitte Pfad direkt eingeben.", "File dialog unavailable in current mode — please type path directly."), "info")
		return
	}
	a.onPickFile(req, onDone)
}

// emitUpdate runs fn on the UI thread (asynchronously when a shell is attached). Safe from any
// goroutine; this is the only way background work may change App state.
func (a *App) emitUpdate(fn func()) {
	wrapped := func() {
		defer safe.Recover("ui.emitUpdate")
		a.batchUI(func() {
			if fn != nil {
				fn()
			}
			a.notifyUI()
		})
	}
	if a.updateUI != nil {
		a.updateUI(wrapped)
		return
	}
	wrapped()
}

// postUI runs fn on the UI thread like emitUpdate, but without a view revision bump. Use it
// for background results that only touch non-rendered bookkeeping or fine-grained signals, so
// typing in an input or the HTML editor is not interrupted by a full Dynamic rebuild.
func (a *App) postUI(fn func()) {
	if fn == nil {
		return
	}
	if a.updateUI != nil {
		a.updateUI(fn)
		return
	}
	fn()
}

// notifyTray refreshes the menu bar title/tooltip (UI thread).
func (a *App) notifyTray() {
	if a.onTray != nil {
		a.onTray()
	}
}

// toast queues an in-window toast (UI thread). All queued toasts are shown on the next frame.
func (a *App) toast(msg, kind string) {
	if strings.TrimSpace(msg) == "" {
		return
	}
	a.toasts = append(a.toasts, toastItem{msg: msg, kind: kind})
	if len(a.toasts) > 6 {
		a.toasts = a.toasts[len(a.toasts)-6:]
	}
}

// HandleNotificationClick navigates to what a notification is about (UI thread).
func (a *App) HandleNotificationClick(id string) {
	ctx := context.Background()
	if a.onShowMain != nil {
		a.onShowMain()
	}
	switch {
	case strings.HasPrefix(id, alertMailBatchPrefix):
		// A batch alert stands for several mails: show the focus list, select nothing.
		a.selectedID, a.selectedMsg = "", nil
		a.setNav("focus")
		a.startMessageLoad(ctx)
		a.phoneShowRoutes(phoneRouteList)
	case strings.HasPrefix(id, alertMailPrefix), strings.HasPrefix(id, alertCodePrefix):
		msgID, isCode := strings.CutPrefix(id, alertCodePrefix)
		if isCode {
			a.copySignInCodeOf(ctx, msgID)
		} else {
			msgID = strings.TrimPrefix(id, alertMailPrefix)
		}
		a.setNav("recent")
		a.startMessageLoad(ctx)
		a.SelectMessage(ctx, msgID)
		a.phoneShowRoutes(phoneRouteList, phoneRouteMail)
	case strings.HasPrefix(id, alertCalPrefix):
		a.setNav("calendar")
		a.phoneShowRoutes(phoneRouteList)
	}
}

// findAccountFolder finds a folder of accountID by its path or name (case-insensitive).
func (a *App) findAccountFolder(accountID, path string) (backend.Folder, bool) {
	want := strings.ToLower(cleanFolderPath(path))
	if want == "" {
		return backend.Folder{}, false
	}
	for _, f := range a.folders {
		if f.AccountID == accountID && strings.ToLower(cleanFolderPath(f.Path)) == want {
			return f, true
		}
	}
	for _, f := range a.folders {
		if f.AccountID == accountID && strings.EqualFold(strings.TrimSpace(f.Name), want) {
			return f, true
		}
	}
	return backend.Folder{}, false
}

func (a *App) triageColumnFor(id string) string {
	if a.triageState.Classifications == nil {
		return ""
	}
	if rec, ok := a.triageState.Classifications[id]; ok {
		return rec.KanbanColumn
	}
	return ""
}

func (a *App) isTrashOrJunkPath(accountID, folderPath string) bool {
	p := strings.TrimSpace(folderPath)
	if p == "" {
		return false
	}
	for _, f := range a.folders {
		if (accountID == "" || f.AccountID == accountID) && strings.EqualFold(cleanFolderPath(f.Path), cleanFolderPath(p)) {
			return isTrashOrJunkFolder(f)
		}
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(p, "\\", "/"))))
	switch base {
	case "trash", "deleted", "deleted items", "deleted messages", "papierkorb", "gelöscht", "geloescht",
		"junk", "spam", "junk-e-mail", "junk e-mail", "bulk mail", "werbung":
		return true
	}
	return false
}

func parseEventTime(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", raw, time.Local); err == nil {
		return t, nil
	}
	return time.ParseInLocation("2006-01-02", raw, time.Local)
}

func isLoopbackEndpointURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	h := strings.ToLower(strings.TrimSpace(u.Hostname()))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func shortSender(from string) string {
	s := strings.TrimSpace(from)
	if idx := strings.Index(s, "<"); idx > 0 {
		name := strings.Trim(strings.TrimSpace(s[:idx]), `"`)
		if name != "" {
			return name
		}
	}
	return strings.Trim(s, "<>")
}
