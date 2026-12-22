package nativeui

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/smime"
	"github.com/diver80/mailcove/internal/triage"
)

// DirectController exposes the standalone Go mail/calendar/contacts engine to the native UI.
// Satisfied directly by *mailengine.Engine.
type DirectController interface {
	AccountsStatus(ctx context.Context) []mailengine.AccountSyncStatus
	TestAccount(ctx context.Context, acc config.DirectAccount, password string) mailengine.AccountTestResult
	SaveAccount(ctx context.Context, acc config.DirectAccount, password string) (config.DirectAccount, error)
	DeleteAccount(ctx context.Context, accountID string) error
	ReorderAccounts(ctx context.Context, orderedIDs []string) error
	SyncNow(ctx context.Context, accountID string) error
	ImportICSFile(ctx context.Context, calendarID, filePath string) (int, error)
	AddICSFeed(ctx context.Context, name, rawURL string) (int, error)
	DeleteICSFeed(ctx context.Context, feedID string) error
	GoogleCalStatus(ctx context.Context) mailengine.GoogleCalStatus
	StartGoogleCalAuth(ctx context.Context, clientID, clientSecret string) (string, error)
	DisconnectGoogleCal(ctx context.Context) error
	SyncCalendarsNow(ctx context.Context) error
	DeleteFilter(ctx context.Context, accountID, name string) error
	ToggleFilter(ctx context.Context, accountID, name string, enabled bool) error
	MoveFilter(ctx context.Context, accountID, name string, delta int) error
	SaveAttachmentToDownloads(ctx context.Context, msgID, partName, filename string) (string, error)
	SaveMessageEMLToDownloads(ctx context.Context, msgID string) (string, error)
	ReadMessageSource(ctx context.Context, msgID string) (mailengine.MessageSource, error)
	ReadAttachmentPreview(ctx context.Context, msgID, partName, filename string) (mailengine.AttachmentPreviewData, error)
	ReadInlineImage(ctx context.Context, msgID, cid string) (string, []byte, error)
	ReadAllInlineImages(ctx context.Context, msgID string) (map[string]mailengine.InlineImage, error)
	ImportMessageICS(ctx context.Context, msgID, calendarID string) (int, error)
	RespondMessageICS(ctx context.Context, msgID, calendarID, status string) (mailengine.ICSRespondResult, error)
	CreateFolder(ctx context.Context, accountID, name string) error
	RenameFolder(ctx context.Context, accountID, folderID, newName string) error
	DeleteFolder(ctx context.Context, accountID, folderID string) error
	EmptyTrash(ctx context.Context, accountID string) (int, error)
	EmptySpam(ctx context.Context, accountID string) (int, error)
	MarkSpam(ctx context.Context, msgID string) error
	ListContacts(ctx context.Context, query string) ([]backend.ContactRecord, error)
	AllContacts(ctx context.Context) ([]backend.ContactRecord, error)
	ListActivity(ctx context.Context, q mailengine.ActivityQuery) ([]mailengine.ActivityEntry, error)
	LocateActivityMessage(ctx context.Context, a mailengine.ActivityEntry) (mailengine.ActivityMessage, bool)
	SaveContact(ctx context.Context, c backend.ContactRecord) (backend.ContactRecord, error)
	DeleteContact(ctx context.Context, id string) error
	MailsFromSender(ctx context.Context, emails []string, limit int) ([]triage.MessageInput, error)
	SuggestRecipients(ctx context.Context, query string, limit int) []mailengine.RecipientSuggestion
	ImportVCFFile(ctx context.Context, filePath string) (int, error)
	ExportVCFFile(ctx context.Context, filePath string) (int, error)
	SyncGoogleContacts(ctx context.Context) (int, error)
	ApplyThunderbirdImport(ctx context.Context, profilePath string, opts mailengine.TBImportOptions) (mailengine.TBImportReport, error)
	ImportSMIMEP12File(path, password string) (smime.CertInfo, error)
	ImportSMIMECertFile(path string) (smime.CertInfo, error)
	ImportSMIMECertPaths(paths []string) (mailengine.SMIMEBulkImportResult, error)
	ListSMIMEIdentities() []smime.CertInfo
	ListSMIMEContacts() []smime.CertInfo
	DeleteSMIMEIdentity(email string) error
	DeleteSMIMEContact(email string) error
	ImportPGPKeyFile(path, passphrase string) ([]pgp.KeyInfo, error)
	ImportPGPArmor(armored, passphrase string) ([]pgp.KeyInfo, error)
	GeneratePGPKey(name, email, passphrase string) (pgp.KeyInfo, error)
	ExportPGPPublicKey(email string) (string, error)
	FetchPGPKeyOnline(ctx context.Context, email string) ([]pgp.KeyInfo, error)
	ListPGPIdentities() []pgp.KeyInfo
	ListPGPContacts() []pgp.KeyInfo
	DeletePGPIdentity(email string) error
	DeletePGPContact(email string) error
	AddCalDAVAccount(ctx context.Context, name, rawURL, username, password string) (int, error)
	AddCardDAVAccount(ctx context.Context, name, rawURL, username, password string) (int, error)
	DeleteCalDAVAccount(ctx context.Context, id string) error
	DeleteCardDAVAccount(ctx context.Context, id string) error
	UpdateCalendarSource(ctx context.Context, kind, id string, enabled bool, color string) error
	StartMailOAuth2(ctx context.Context, acc config.DirectAccount, clientSecret string) (string, error)
	AccountDiagLog() (string, string)
}

var _ DirectController = (*mailengine.Engine)(nil)

type directUI struct {
	open bool
	tab  int // 0 = Mail (IMAP/SMTP), 1 = Calendar (Google & iCal), 2 = Filter Rules, 3 = Thunderbird Import

	// Accounts list & form
	accounts             []mailengine.AccountSyncStatus
	editingID            string
	presetID             string
	presetLabel          string
	presetUserOverridden bool
	autodiscoverDomain   string
	autodiscoverSeq      uint64
	autodiscoverBusy     bool
	autodiscoverNote     string
	autodiscoverOpts     *config.AutodiscoverOptions // tests inject httptest endpoints
	autodiscoverDebounce time.Duration               // 0 = 700 ms, negative = none (tests)
	accName              string
	accSender            string // the name in From:
	accEmail             string
	accAliasRows         []aliasRow
	accSyncLimit         string // empty = config.DefaultSyncLimit
	accEnabled           bool   // "Dieses Konto synchronisieren"
	accUser              string
	accPassword          string
	accPasswordShow      bool
	accPasswordPaste     string
	accShowAdvanced      bool
	accSignature         string
	accSignatureHTML     string
	accSigPos            int // 0 = above reply quote, 1 = below quote
	imapHost             string
	imapPort             string
	imapTLS              string
	smtpHost             string
	smtpPort             string
	smtpTLS              string
	authType             string // "password" | "xoauth2"
	oauthProvider        string // "google" | "microsoft"
	oauthClientID        string
	oauthClientSecret    string
	oauthTenant          string
	accSeq                uint64
	accBusy               bool
	accTesting            bool
	accStatusMsg          string
	accStatusErr          bool
	accSaveAnywayReady    bool
	trustedCertFPs        []string
	pendingUntrustedCerts []mailengine.UntrustedCertInfo
	pendingCertFromSave   bool
	pendingCertTarget     string

	// Inline quick-connect for imported accounts that still need a password
	inlinePasswords    map[string]string
	inlinePasswordShow map[string]bool
	inlineBusyID       string
	inlineErr          map[string]string

	// Google Calendar & iCal
	gcalStatus   mailengine.GoogleCalStatus
	gcalClientID string
	gcalSecret   string
	gcalBusy     bool
	gcalMsg      string
	gcalErr      bool
	icsFilePath  string
	icsFeedName  string
	icsFeedURL   string
	icsFeeds     []config.ICalFeedConfig
	icsBusy      bool
	icsMsg       string
	icsErr       bool

	// CalDAV / CardDAV (Phase 2B)
	davKind      int // 0 = CalDAV, 1 = CardDAV
	davName      string
	davURL       string
	davUser      string
	davPass      string
	davPassShow  bool
	davPassPaste string
	davBusy      bool
	davMsg       string
	davErr       bool
	caldavList   []config.DAVAccountConfig
	carddavList  []config.DAVAccountConfig

	// Local filter rules & inline rule editor
	rules                []triage.NativeFilter
	rulesBusy            bool
	rulesErr             string
	ruleEditOpen         bool
	ruleEditOrigName     string
	ruleEditOrigAccID    string
	ruleEditAccountLbl   string
	ruleEditAccountMap   map[string]string
	ruleEditName         string
	ruleEditEnabled      bool
	ruleEditMatchMode    int // 0 = Match All (AND), 1 = Match Any (OR)
	ruleEditConds        []triage.NativeCondition
	ruleEditMarkRead     bool
	ruleEditAddStar      bool
	ruleEditMove         bool
	ruleEditMoveFolder   string
	ruleEditCopy         bool
	ruleEditCopyFolder   string
	ruleEditJunk         bool
	ruleEditDelete       bool
	ruleEditStop         bool
	ruleEditPreviewDone  bool
	ruleEditPreviewCount int
	ruleEditPreviewTotal int
	ruleEditPreviewHits  []string
	ruleEditPreviewNote  string

	// Read-only Thunderbird profile importer
	tbInitDone      bool
	tbProfiles      []mailengine.TBProfileInfo
	tbSelectedLabel string
	tbProfilePath   string
	tbPreview       *mailengine.TBImportPreview
	tbInspectErr    string
	tbOptAccounts   bool
	tbOptICal       bool
	tbOptLocalEv    bool
	tbOptContacts   bool
	tbOptFilters    bool
	tbBusy          bool
	tbResult        *mailengine.TBImportReport
	tbResultErr     string

	// S/MIME certificates & OpenPGP keys (Phase 2)
	secSubTab       int // 0 = S/MIME, 1 = OpenPGP
	smimeLoaded     bool
	smimeBusy       bool
	smimeIdentities []smime.CertInfo
	smimeContacts   []smime.CertInfo
	smimeP12Path    string
	smimeP12Pass    string
	smimeCertPath   string
	smimeCertFilter string
	smimeMsg        string
	smimeErr        bool

	pgpLoaded     bool
	pgpIdentities []pgp.KeyInfo
	pgpContacts   []pgp.KeyInfo
	pgpImpPath    string
	pgpImpPass    string
	pgpPasteArmor string
	pgpGenName    string
	pgpGenEmail   string
	pgpGenPass    string
	pgpFetchEmail string
	pgpBusy       bool
	pgpMsg        string
	pgpErr        bool

	// Sidebar folder creation & destructive action confirmations
	newFolderAccountID string
	newFolderName      string
	newFolderBusy      bool
	renameFolderID     string
	renameFolderAccID  string
	renameFolderName   string
	delAccArmID        string
	delAccArmAt        time.Time

	// Everyday-user dialogs, banners and checks (everyday_ux.go).
	ux uxState
}

func (a *App) isDirectMode() bool {
	return a.opts.Direct != nil
}

// initDirectTabState prepares presets, Thunderbird options, and reloads live accounts/calendars/rules/certs.
func (a *App) initDirectTabState(tab int) {
	if !a.isDirectMode() {
		return
	}
	d := &a.direct
	if tab >= 0 && tab <= 4 {
		d.tab = tab
	}
	if !d.tbInitDone {
		d.tbInitDone = true
		d.tbOptAccounts = true
		d.tbOptICal = true
		d.tbOptLocalEv = true
		d.tbOptContacts = true
		d.tbOptFilters = true
	}
	if d.presetID == "" && d.presetLabel == "" {
		a.applyDirectPreset(config.MailProviderPresets()[0])
	}
	if d.tab == 3 {
		a.discoverThunderbirdProfiles()
	}
	if d.tab == 4 {
		a.reloadSMIMECerts()
		a.reloadPGPKeys()
	}
	a.reloadDirectState(context.Background())
}

// OpenDirectModal opens the unified Settings dialog directly on the Accounts tab with the requested sub-tab
// (0 = IMAP/SMTP, 1 = Google & iCal, 2 = Filter Rules, 3 = Thunderbird Import, 4 = S/MIME & PGP). UI thread only.
func (a *App) OpenDirectModal(tab int) {
	if !a.isDirectMode() {
		return
	}
	if !a.settings.open {
		a.OpenSettings()
	}
	a.settings.tab = settingsTabAccounts
	a.direct.open = false
	a.initDirectTabState(tab)
}

func (d *directUI) certTargetKey() string {
	return strings.ToLower(strings.TrimSpace(d.imapHost)) + ":" + strings.TrimSpace(d.imapPort) + "|" +
		strings.ToLower(strings.TrimSpace(d.smtpHost)) + ":" + strings.TrimSpace(d.smtpPort)
}

func (d *directUI) clearPendingCerts() {
	d.pendingUntrustedCerts = nil
	d.pendingCertFromSave = false
	d.pendingCertTarget = ""
}

func (a *App) applyDirectPreset(p config.MailProviderPreset) {
	d := &a.direct
	d.accSeq++
	d.presetID = p.ID
	d.presetLabel = p.LocalizedLabel(a.uiLang())
	if p.ID == "auto" || p.ID == "custom" {
		d.imapHost = p.IMAPHost
		d.smtpHost = p.SMTPHost
	} else {
		if p.IMAPHost != "" {
			d.imapHost = p.IMAPHost
		}
		if p.SMTPHost != "" {
			d.smtpHost = p.SMTPHost
		}
	}
	if p.IMAPPort > 0 {
		d.imapPort = strconv.Itoa(p.IMAPPort)
	}
	if p.IMAPTLS != "" {
		d.imapTLS = p.IMAPTLS
	}
	if p.SMTPPort > 0 {
		d.smtpPort = strconv.Itoa(p.SMTPPort)
	}
	if p.SMTPTLS != "" {
		d.smtpTLS = p.SMTPTLS
	}
	if p.AuthType != "" {
		d.authType = p.AuthType
	} else {
		d.authType = "password"
	}
	d.oauthProvider = p.OAuthProvider
	if d.oauthProvider == "microsoft" && strings.TrimSpace(d.oauthTenant) == "" {
		d.oauthTenant = "common"
	}
	d.accShowAdvanced = (p.ID == "custom")
	d.accSaveAnywayReady = false
	d.clearPendingCerts()
}

func (a *App) resetDirectAccountForm() {
	d := &a.direct
	d.accSeq++
	d.accBusy = false
	d.accTesting = false
	d.editingID = ""
	d.presetUserOverridden = false
	d.autodiscoverDomain = ""
	d.autodiscoverSeq++
	d.autodiscoverBusy = false
	d.autodiscoverNote = ""
	d.accName = ""
	d.accSender = ""
	d.accEmail = ""
	d.accAliasRows = nil
	d.accSyncLimit = ""
	d.accEnabled = true
	d.accUser = ""
	d.accPassword = ""
	d.accPasswordShow = false
	d.accPasswordPaste = ""
	d.accShowAdvanced = false
	d.accSignature = ""
	d.accSignatureHTML = ""
	d.accSigPos = 0
	d.authType = "password"
	d.oauthProvider = ""
	d.oauthClientID = ""
	d.oauthClientSecret = ""
	d.oauthTenant = "common"
	d.accStatusMsg = ""
	d.accStatusErr = false
	d.accSaveAnywayReady = false
	d.trustedCertFPs = nil
	d.clearPendingCerts()
	a.applyDirectPreset(config.MailProviderPresets()[0])
}

// onDirectEmailChanged auto-selects a known provider preset or runs HTTPS autodiscovery off the
// UI thread whenever the email domain changes on a new account form (unless the user manually
// picked a provider preset).
func (a *App) onDirectEmailChanged(email string) {
	d := &a.direct
	d.accSaveAnywayReady = false
	if d.editingID != "" || d.presetUserOverridden {
		return
	}
	dom := config.EmailDomain(email)
	if dom == "" {
		if d.autodiscoverDomain != "" || d.autodiscoverBusy || d.autodiscoverNote != "" {
			d.autodiscoverDomain = ""
			d.autodiscoverSeq++
			d.autodiscoverBusy = false
			d.autodiscoverNote = ""
			if d.presetID != "auto" {
				a.applyDirectPreset(config.MailProviderPresets()[0])
			}
			a.notifyUI()
		}
		return
	}
	if dom == d.autodiscoverDomain {
		return
	}
	d.autodiscoverDomain = dom
	d.autodiscoverSeq++
	seq := d.autodiscoverSeq

	// 1. Instant local provider table match (zero network).
	if p, ok := config.PresetForEmail(email); ok {
		a.applyDirectPreset(p)
		d.autodiscoverBusy = false
		d.autodiscoverNote = a.trf("Anbieter erkannt: %s", "Provider detected: %s", p.LocalizedLabel(a.uiLang()))
		a.notifyUI()
		return
	}

	// 2. Remote HTTPS autodiscovery off the UI thread (domain autoconfig → Mozilla ISPDB).
	d.imapHost = ""
	d.smtpHost = ""
	d.presetID = "auto"
	d.presetLabel = config.MailProviderPresets()[0].LocalizedLabel(a.uiLang())
	d.authType = "password"
	d.oauthProvider = ""
	d.autodiscoverBusy = true
	d.autodiscoverNote = a.trf("Suche Server-Einstellungen für %s…", "Looking up server settings for %s…", dom)
	a.notifyUI()

	var opts config.AutodiscoverOptions
	if d.autodiscoverOpts != nil {
		opts = *d.autodiscoverOpts
	} else {
		opts = config.DefaultAutodiscoverOptions()
	}
	emailCopy := strings.TrimSpace(email)
	debounce := d.autodiscoverDebounce
	if debounce == 0 {
		debounce = 700 * time.Millisecond
	}
	go func() {
		defer safe.Recover("ui.autodiscover")
		// Wait until typing pauses: "gmail.co" must not ask autoconfig.gmail.co on the way
		// to "gmail.com".
		if debounce > 0 {
			time.Sleep(debounce)
			current := make(chan bool, 1)
			a.postUI(func() { current <- seq == a.direct.autodiscoverSeq })
			select {
			case ok := <-current:
				if !ok {
					return
				}
			case <-time.After(5 * time.Second):
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		res, ok, _ := config.Autodiscover(ctx, emailCopy, opts)
		a.emitUpdate(func() {
			if seq != a.direct.autodiscoverSeq || a.direct.editingID != "" || a.direct.presetUserOverridden {
				return
			}
			a.direct.autodiscoverBusy = false
			if ok && res.IMAPHost != "" {
				a.direct.imapHost = res.IMAPHost
				a.direct.imapPort = strconv.Itoa(res.IMAPPort)
				a.direct.imapTLS = res.IMAPTLS
				if res.SMTPHost != "" {
					a.direct.smtpHost = res.SMTPHost
					a.direct.smtpPort = strconv.Itoa(res.SMTPPort)
					a.direct.smtpTLS = res.SMTPTLS
				}
				if custom, okc := config.PresetByID("custom"); okc {
					a.direct.presetID = custom.ID
					a.direct.presetLabel = custom.LocalizedLabel(a.uiLang())
				}
				name := res.DisplayName
				if name == "" {
					name = dom
				}
				a.direct.autodiscoverNote = a.trf("Server automatisch erkannt (%s)", "Servers auto-detected (%s)", name)
				a.direct.accShowAdvanced = false
				return
			}
			a.direct.autodiscoverNote = a.tr(
				"Keine automatischen Server-Daten gefunden — bitte IMAP/SMTP-Server unten eintragen.",
				"No automatic server settings found — please enter IMAP/SMTP servers below.",
			)
			a.direct.accShowAdvanced = true
		})
	}()
}

func (a *App) editDirectAccount(accountID string) {
	cfg, err := a.opts.ConfigLoader()
	if err != nil {
		cfg = a.cfg
	}
	for _, acc := range cfg.Direct.Accounts {
		if acc.ID == accountID {
			d := &a.direct
			d.accSeq++
			d.accBusy = false
			d.accTesting = false
			d.editingID = acc.ID
			d.accName = acc.Name
			d.accSender = acc.DisplayName
			d.accEmail = acc.Email
			d.accAliasRows = aliasRowsFromConfig(acc.Aliases)
			d.accSyncLimit = ""
			if acc.SyncLimit > 0 && acc.SyncLimit != config.DefaultSyncLimit {
				d.accSyncLimit = strconv.Itoa(acc.SyncLimit)
			}
			d.accEnabled = acc.Enabled
			d.accUser = acc.Username
			d.accPassword = ""
			d.accPasswordShow = false
			d.accPasswordPaste = ""
			d.accShowAdvanced = strings.EqualFold(acc.AuthType, "xoauth2")
			d.accSignature = acc.Signature
			d.accSignatureHTML = acc.SignatureHTML
			d.accSigPos = 0
			if strings.EqualFold(acc.SignaturePosition, "below") {
				d.accSigPos = 1
			}
			d.imapHost = acc.IMAPHost
			d.imapPort = strconv.Itoa(acc.IMAPPort)
			d.imapTLS = acc.IMAPTLS
			d.smtpHost = acc.SMTPHost
			d.smtpPort = strconv.Itoa(acc.SMTPPort)
			d.smtpTLS = acc.SMTPTLS
			d.authType = acc.AuthType
			if d.authType == "" {
				d.authType = "password"
			}
			d.oauthProvider = acc.OAuthProvider
			d.oauthClientID = acc.OAuthClientID
			d.oauthClientSecret = ""
			d.oauthTenant = acc.OAuthTenant
			if d.oauthTenant == "" {
				d.oauthTenant = "common"
			}
			presets := config.MailProviderPresets()
			customPreset := presets[len(presets)-1]
			d.presetID = customPreset.ID
			d.presetLabel = customPreset.LocalizedLabel(a.uiLang())
			for _, p := range presets {
				if p.IMAPHost != "" && strings.EqualFold(p.IMAPHost, acc.IMAPHost) &&
					(p.IMAPHost != "127.0.0.1" || p.IMAPPort == acc.IMAPPort) &&
					(p.AuthType == acc.AuthType || (p.AuthType == "" && (acc.AuthType == "" || acc.AuthType == "password"))) {
					d.presetID = p.ID
					d.presetLabel = p.LocalizedLabel(a.uiLang())
					break
				}
			}
			d.presetUserOverridden = true
			d.autodiscoverDomain = config.EmailDomain(acc.Email)
			d.autodiscoverSeq++
			d.autodiscoverBusy = false
			d.autodiscoverNote = ""
			d.accStatusMsg = ""
			d.accStatusErr = false
			d.accSaveAnywayReady = false
			d.trustedCertFPs = config.NormalizeCertFingerprints(acc.TrustedCertFingerprints)
			d.clearPendingCerts()
			return
		}
	}
}

func (a *App) reloadDirectState(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	bc, _ := a.client()
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		accs := dc.AccountsStatus(c)
		gcal := dc.GoogleCalStatus(c)
		cfg, cfgErr := a.opts.ConfigLoader()
		var rules []triage.NativeFilter
		if bc != nil {
			if fl, err := bc.FiltersList(c, ""); err == nil {
				rules = fl.Filters
			}
		}
		a.emitUpdate(func() {
			a.direct.accounts = accs
			a.direct.gcalStatus = gcal
			if a.direct.gcalClientID == "" && gcal.ClientID != "" {
				a.direct.gcalClientID = gcal.ClientID
			}
			a.direct.rules = rules
			if cfgErr == nil {
				a.direct.icsFeeds = append([]config.ICalFeedConfig(nil), cfg.Direct.ICalFeeds...)
				a.direct.caldavList = append([]config.DAVAccountConfig(nil), cfg.Direct.CalDAVAccounts...)
				a.direct.carddavList = append([]config.DAVAccountConfig(nil), cfg.Direct.CardDAVAccounts...)
				a.applyConfig(cfg)
			}
		})
	}()
}

func (a *App) buildDirectAccountFromForm() (config.DirectAccount, string, error) {
	d := &a.direct
	email := strings.TrimSpace(d.accEmail)
	imapHost := strings.TrimSpace(d.imapHost)
	if email == "" {
		return config.DirectAccount{}, "", fmt.Errorf("%s", a.tr("Bitte gib deine E-Mail-Adresse ein.", "Please enter your email address."))
	}
	if imapHost == "" {
		d.accShowAdvanced = true
		return config.DirectAccount{}, "", fmt.Errorf("%s", a.tr("Bitte wähle einen Anbieter oder trage den IMAP-Server unter „Erweiterte Einstellungen“ ein.", "Please choose a provider or enter your IMAP server under Advanced settings."))
	}
	imapPort, err := strconv.Atoi(strings.TrimSpace(d.imapPort))
	if err != nil || imapPort <= 0 || imapPort > 65535 {
		imapPort = 993
	}
	smtpPort, err := strconv.Atoi(strings.TrimSpace(d.smtpPort))
	if err != nil || smtpPort <= 0 || smtpPort > 65535 {
		smtpPort = 465
	}
	name := strings.TrimSpace(d.accName)
	if name == "" {
		name = email
	}
	authType := strings.ToLower(strings.TrimSpace(d.authType))
	if authType != "xoauth2" {
		authType = ""
	}
	sigPos := "above"
	if d.accSigPos == 1 {
		sigPos = "below"
	}
	syncLimit := config.DefaultSyncLimit
	if raw := strings.TrimSpace(d.accSyncLimit); raw != "" {
		n, ok := parseBounded(raw, config.MinSyncLimit, config.MaxSyncLimit)
		if !ok {
			return config.DirectAccount{}, "", fmt.Errorf("%s", a.tr(
				fmt.Sprintf("Mails pro Ordner: bitte eine Zahl von %d bis %d (oder leer).", config.MinSyncLimit, config.MaxSyncLimit),
				fmt.Sprintf("Emails per folder: please enter a number from %d to %d (or leave empty).", config.MinSyncLimit, config.MaxSyncLimit)))
		}
		syncLimit = n
	}
	acc := config.DirectAccount{
		ID:                d.editingID,
		Name:              name,
		DisplayName:       strings.TrimSpace(d.accSender),
		Email:             email,
		Aliases:           aliasesFromRows(d.accAliasRows),
		SyncLimit:         syncLimit,
		Username:          strings.TrimSpace(d.accUser),
		Signature:         strings.TrimRight(d.accSignature, " \t\r\n"),
		SignatureHTML:     strings.TrimSpace(d.accSignatureHTML),
		SignaturePosition: sigPos,
		IMAPHost:                imapHost,
		IMAPPort:                imapPort,
		IMAPTLS:                 d.imapTLS,
		SMTPHost:                strings.TrimSpace(d.smtpHost),
		SMTPPort:                smtpPort,
		SMTPTLS:                 d.smtpTLS,
		TrustedCertFingerprints: config.NormalizeCertFingerprints(d.trustedCertFPs),
		AuthType:                authType,
		OAuthProvider:     strings.TrimSpace(d.oauthProvider),
		OAuthClientID:     strings.TrimSpace(d.oauthClientID),
		OAuthTenant:       strings.TrimSpace(d.oauthTenant),
		Enabled:           d.accEnabled || d.editingID == "",
	}
	return acc, stripPasswordLineBreaks(d.accPassword), nil
}

// stripPasswordLineBreaks removes accidental CR/LF characters (e.g. from copy-pasting
// a password from notes or a password manager) without altering spaces inside passphrases.
func stripPasswordLineBreaks(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

// renderPasswordInput renders a single-line password field with a show/hide eye toggle
// and strips accidental CR/LF line breaks on paste.
func (a *App) renderPasswordInput(key string, value *string, show *bool, pendingPaste *string, placeholder string, fillWidth bool) {
	row := ui.Row().Key(key+"-row").Style(style.Gap(6), style.Align(style.Center))
	if fillWidth {
		row.Style(style.Width(style.Fill))
	} else {
		row.Style(style.Grow(1))
	}
	row.Children(func() {
		sig := a.strSig(value)
		in := a.textInput(value).Placeholder(placeholder).Password(!*show)
		in.Key(key).Label(a.tr("Passwort", "Password")).Style(style.Grow(1))
		if pendingPaste != nil {
			in.OnPaste(func(s string) bool {
				cleaned := stripPasswordLineBreaks(s)
				if cleaned == s {
					return false
				}
				start, end := in.TextSelection()
				in.ReplaceText(start, end, cleaned)
				*value = sig.Peek()
				*pendingPaste = ""
				return true
			})
			if *pendingPaste != "" {
				start, end := in.TextSelection()
				in.ReplaceText(start, end, *pendingPaste)
				*value = sig.Peek()
				*pendingPaste = ""
			}
		}
		eyeIcon := iconEye
		eyeTip := a.tr("Passwort anzeigen", "Show password")
		eyeColor := style.Palette.TextMuted
		if *show {
			eyeIcon = iconEyeOff
			eyeTip = a.tr("Passwort verbergen", "Hide password")
			eyeColor = style.Palette.Accent
		}
		iconBtn(key+"-eye", eyeIcon, eyeTip, eyeColor, *show).OnClick(func() {
			*show = !*show
			a.notifyUI()
		})
	})
}

// formatAccountTestFailure turns a failed connection test into plain words with a next step;
// the same reason for receiving and sending is named once.
func (a *App) formatAccountTestFailure(res mailengine.AccountTestResult) string {
	in, out := "", ""
	if !res.IMAPOK {
		in = a.errString(res.IMAPError)
		if in == "" {
			in = a.tr("Verbindung fehlgeschlagen", "Connection failed")
		}
	}
	if !res.SMTPOK {
		out = a.errString(res.SMTPError)
		if out == "" {
			out = a.tr("Kein Postausgangsserver (SMTP) eingetragen", "No outgoing mail server (SMTP) set")
		}
	}
	switch {
	case in != "" && in == out:
		return in
	case in != "" && out != "":
		return a.tr("Empfangen: ", "Receiving: ") + in + " · " + a.tr("Senden: ", "Sending: ") + out
	case in != "":
		return a.tr("Empfangen: ", "Receiving: ") + in + " · " + a.tr("Senden: OK", "Sending: OK")
	case out != "":
		return a.trf("Empfangen: OK (%d Ordner)", "Receiving: OK (%d folders)", res.IMAPFolders) + " · " + a.tr("Senden: ", "Sending: ") + out
	}
	return ""
}

func collectUntrustedCerts(res mailengine.AccountTestResult) []mailengine.UntrustedCertInfo {
	var out []mailengine.UntrustedCertInfo
	if res.IMAPUntrusted != nil && res.IMAPUntrusted.Fingerprint != "" {
		out = append(out, *res.IMAPUntrusted)
	}
	if res.SMTPUntrusted != nil && res.SMTPUntrusted.Fingerprint != "" {
		sc := *res.SMTPUntrusted
		if len(out) == 1 && out[0].Fingerprint == sc.Fingerprint {
			out[0].Service = "IMAP & SMTP"
			if out[0].Host == sc.Host && out[0].Port != sc.Port {
				out[0].Host = fmt.Sprintf("%s:%d / %d", out[0].Host, out[0].Port, sc.Port)
				out[0].Port = 0
			} else if out[0].Host != sc.Host {
				out[0].Host = fmt.Sprintf("%s:%d / %s:%d", out[0].Host, out[0].Port, sc.Host, sc.Port)
				out[0].Port = 0
			}
		} else {
			out = append(out, sc)
		}
	}
	return out
}

func (a *App) trustPendingCerts(ctx context.Context) {
	d := &a.direct
	if len(d.pendingUntrustedCerts) == 0 || d.accBusy || d.accTesting {
		return
	}
	if d.pendingCertTarget != "" && d.pendingCertTarget != d.certTargetKey() {
		d.clearPendingCerts()
		return
	}
	merged := append([]string(nil), d.trustedCertFPs...)
	for _, c := range d.pendingUntrustedCerts {
		merged = append(merged, c.Fingerprint)
	}
	d.trustedCertFPs = config.NormalizeCertFingerprints(merged)
	retrySave := d.pendingCertFromSave
	d.clearPendingCerts()
	d.accSaveAnywayReady = false
	if retrySave {
		a.saveDirectAccountForm(ctx, false)
	} else {
		a.testDirectAccountForm(ctx)
	}
}

func (a *App) testDirectAccountForm(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.accTesting || a.direct.accBusy {
		return
	}
	acc, pw, err := a.buildDirectAccountFromForm()
	if err != nil {
		a.direct.accStatusMsg = a.errText(err)
		a.direct.accStatusErr = true
		return
	}
	a.direct.accSeq++
	seq := a.direct.accSeq
	targetKey := a.direct.certTargetKey()
	a.direct.accTesting = true
	a.direct.accStatusMsg = a.tr("Prüfe IMAP & SMTP…", "Testing IMAP & SMTP…")
	a.direct.accStatusErr = false
	a.direct.clearPendingCerts()

	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		res := dc.TestAccount(c, acc, pw)
		a.emitUpdate(func() {
			if seq != a.direct.accSeq {
				return
			}
			a.direct.accTesting = false
			if res.IMAPOK && res.SMTPOK {
				a.direct.accStatusMsg = a.trf(
					"Verbindung erfolgreich! IMAP OK (%d Ordner), SMTP OK.",
					"Connection succeeded! IMAP OK (%d folders), SMTP OK.",
					res.IMAPFolders,
				)
				a.direct.accStatusErr = false
				a.direct.accSaveAnywayReady = false
				a.direct.clearPendingCerts()
			} else {
				a.direct.accStatusMsg = a.formatAccountTestFailure(res)
				a.direct.accStatusErr = true
				certs := collectUntrustedCerts(res)
				a.direct.pendingUntrustedCerts = certs
				a.direct.pendingCertFromSave = false
				if len(certs) > 0 {
					a.direct.pendingCertTarget = targetKey
				}
			}
		})
	}()
}

func (a *App) saveDirectAccountForm(ctx context.Context, skipTest ...bool) {
	dc := a.opts.Direct
	if dc == nil || a.direct.accBusy {
		return
	}
	forceSave := len(skipTest) > 0 && skipTest[0]
	acc, pw, err := a.buildDirectAccountFromForm()
	if err != nil {
		a.direct.accStatusMsg = a.errText(err)
		a.direct.accStatusErr = true
		return
	}
	if acc.AuthType != "xoauth2" && acc.ID == "" && strings.TrimSpace(pw) == "" {
		a.direct.accStatusMsg = a.tr("Bitte Passwort eingeben (wird sicher im Schlüsselbund gespeichert).", "Please enter a password (stored securely in Keychain).")
		a.direct.accStatusErr = true
		return
	}
	a.direct.accSeq++
	seq := a.direct.accSeq
	targetKey := a.direct.certTargetKey()
	a.direct.accBusy = true
	a.direct.accStatusErr = false
	a.direct.clearPendingCerts()
	if !forceSave && acc.AuthType != "xoauth2" {
		a.direct.accStatusMsg = a.tr("Prüfe Anmeldung & Verbindung…", "Checking sign-in & connection…")
	} else {
		a.direct.accStatusMsg = a.tr("Speichere Konto & starte Synchronisierung…", "Saving account & starting sync…")
	}

	go func() {
		// Verify login & server settings BEFORE persisting so a failed login keeps the form
		// intact and does not leave a broken account behind.
		if !forceSave && acc.AuthType != "xoauth2" {
			tc, tcancel := context.WithTimeout(ctx, 20*time.Second)
			res := dc.TestAccount(tc, acc, pw)
			tcancel()
			if !res.IMAPOK || !res.SMTPOK {
				certs := collectUntrustedCerts(res)
				a.emitUpdate(func() {
					if seq != a.direct.accSeq {
						return
					}
					a.direct.accBusy = false
					a.direct.accStatusMsg = a.formatAccountTestFailure(res)
					a.direct.accStatusErr = true
					a.direct.pendingUntrustedCerts = certs
					a.direct.pendingCertFromSave = len(certs) > 0
					if len(certs) > 0 {
						a.direct.pendingCertTarget = targetKey
					}
					a.direct.accSaveAnywayReady = len(certs) == 0
				})
				return
			}
		}

		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		saved, err := dc.SaveAccount(c, acc, pw)
		if err != nil {
			a.emitUpdate(func() {
				if seq != a.direct.accSeq {
					return
				}
				a.direct.accBusy = false
				a.direct.accStatusMsg = a.errText(err)
				a.direct.accStatusErr = true
			})
			return
		}
		// Trigger an immediate initial sync so folders & inbox messages show up right away.
		sc, scancel := context.WithTimeout(ctx, 45*time.Second)
		syncErr := dc.SyncNow(sc, saved.ID)
		scancel()
		a.emitUpdate(func() {
			if seq == a.direct.accSeq {
				a.direct.accBusy = false
				a.direct.accSaveAnywayReady = false
				if errors.Is(syncErr, context.DeadlineExceeded) {
					a.resetDirectAccountForm()
					a.toast(a.trf("Konto „%s“ verbunden", "Account “%s” connected", saved.Name), "success")
					a.direct.accStatusMsg = a.trf("Konto „%s“ gespeichert. Der erste Abgleich läuft im Hintergrund weiter.",
						"Account “%s” saved. The first sync continues in the background.", saved.Name)
					a.direct.accStatusErr = false
				} else if syncErr != nil {
					if forceSave {
						a.resetDirectAccountForm()
					} else {
						a.direct.editingID = saved.ID
					}
					a.direct.accStatusMsg = a.tr("Konto gespeichert, erster Sync mit Hinweis: ", "Account saved, initial sync note: ") + a.errText(syncErr)
					a.direct.accStatusErr = true
				} else {
					a.resetDirectAccountForm()
					a.toast(a.trf("Konto „%s“ verbunden & synchronisiert", "Account “%s” connected & synced", saved.Name), "success")
					a.direct.accStatusMsg = a.trf("Konto „%s“ gespeichert & synchronisiert.", "Account “%s” saved & synced.", saved.Name)
					a.direct.accStatusErr = false
				}
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

// accountsNeedingPassword returns configured accounts (e.g. imported from Thunderbird) that still
// require the user to enter a password before syncing can begin.
func (a *App) accountsNeedingPassword() []mailengine.AccountSyncStatus {
	var out []mailengine.AccountSyncStatus
	seen := make(map[string]bool)
	for _, st := range a.direct.accounts {
		if st.NeedsPassword {
			seen[st.AccountID] = true
			out = append(out, st)
		}
	}
	for _, acc := range a.cfg.Direct.Accounts {
		if acc.NeedsPassword && !seen[acc.ID] {
			seen[acc.ID] = true
			name := acc.Name
			if name == "" {
				name = acc.Email
			}
			out = append(out, mailengine.AccountSyncStatus{
				AccountID:     acc.ID,
				Name:          name,
				Email:         acc.Email,
				Enabled:       acc.Enabled,
				NeedsPassword: true,
				State:         "stopped",
			})
		}
	}
	return out
}

// quickConnectAccount connects a password-pending (e.g. Thunderbird-imported) account directly
// from its card by testing the entered password, saving it to the keychain, enabling sync, and
// triggering an immediate sync.
func (a *App) quickConnectAccount(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" || a.direct.inlineBusyID != "" {
		return
	}
	d := &a.direct
	if d.inlineErr == nil {
		d.inlineErr = make(map[string]string)
	}
	pw := stripPasswordLineBreaks(d.inlinePasswords[accountID])
	if strings.TrimSpace(pw) == "" {
		d.inlineErr[accountID] = a.tr("Bitte Passwort eingeben.", "Please enter a password.")
		return
	}
	cfg := a.cfg
	if a.opts.ConfigLoader != nil {
		if loaded, err := a.opts.ConfigLoader(); err == nil {
			cfg = loaded
		}
	}
	var target config.DirectAccount
	found := false
	for _, acc := range cfg.Direct.Accounts {
		if acc.ID == accountID {
			target = acc
			found = true
			break
		}
	}
	if !found {
		d.inlineErr[accountID] = a.tr("Konto nicht gefunden.", "Account not found.")
		return
	}
	target.Enabled = true
	target.NeedsPassword = false
	d.inlineBusyID = accountID
	delete(d.inlineErr, accountID)

	go func() {
		tc, tcancel := context.WithTimeout(ctx, 20*time.Second)
		res := dc.TestAccount(tc, target, pw)
		tcancel()
		if !res.IMAPOK || !res.SMTPOK {
			a.emitUpdate(func() {
				a.direct.inlineBusyID = ""
				if a.direct.inlineErr == nil {
					a.direct.inlineErr = make(map[string]string)
				}
				a.direct.inlineErr[accountID] = a.formatAccountTestFailure(res)
			})
			return
		}
		sc, scancel := context.WithTimeout(ctx, 25*time.Second)
		saved, serr := dc.SaveAccount(sc, target, pw)
		scancel()
		if serr != nil {
			a.emitUpdate(func() {
				a.direct.inlineBusyID = ""
				if a.direct.inlineErr == nil {
					a.direct.inlineErr = make(map[string]string)
				}
				a.direct.inlineErr[accountID] = a.errText(serr)
			})
			return
		}
		syCtx, syCancel := context.WithTimeout(ctx, 45*time.Second)
		_ = dc.SyncNow(syCtx, saved.ID)
		syCancel()
		a.emitUpdate(func() {
			a.direct.inlineBusyID = ""
			delete(a.direct.inlinePasswords, accountID)
			delete(a.direct.inlinePasswordShow, accountID)
			delete(a.direct.inlineErr, accountID)
			a.toast(a.trf("Konto „%s“ verbunden & synchronisiert", "Account “%s” connected & synced", saved.Name), "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) deleteDirectAccount(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := dc.DeleteAccount(c, accountID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.errText(err), "error")
				return
			}
			if a.direct.editingID == accountID {
				a.resetDirectAccountForm()
			}
			a.toast(a.tr("Konto entfernt", "Account removed"), "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

type quickSyncController interface {
	SyncQuick(ctx context.Context, accountID, folderPath string) error
}

func (a *App) syncDirectAccountNow(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	folderPath := ""
	targetAcc := accountID
	if strings.HasPrefix(a.navID, "folder:") {
		fid := strings.TrimPrefix(a.navID, "folder:")
		for _, f := range a.folders {
			if f.ID == fid {
				folderPath = f.Path
				if targetAcc == "" {
					targetAcc = f.AccountID
				}
				break
			}
		}
	}
	if !a.phone.refresh.Refreshing {
		a.toast(a.tr("Synchronisiere Postfach…", "Syncing mailbox…"), "info")
	}
	go func() {
		timeout := 45 * time.Second
		var err error
		if qs, ok := dc.(quickSyncController); ok {
			timeout = 20 * time.Second
			c, cancel := context.WithTimeout(ctx, timeout)
			err = qs.SyncQuick(c, targetAcc, folderPath)
			cancel()
		} else {
			c, cancel := context.WithTimeout(ctx, timeout)
			err = dc.SyncNow(c, accountID)
			cancel()
		}
		a.emitUpdate(func() {
			a.phone.refresh.Refreshing = false
			if errors.Is(err, context.DeadlineExceeded) {
				a.toast(a.tr("Synchronisierung läuft im Hintergrund weiter", "Sync continues in the background"), "info")
			} else if err != nil {
				a.toast(a.tr("Sync-Fehler: ", "Sync error: ")+a.errText(err), "error")
			} else {
				a.toast(a.tr("Postfach synchronisiert", "Mailbox synced"), "success")
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) startGoogleCalendarConnect(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.gcalBusy {
		return
	}
	cid := strings.TrimSpace(a.direct.gcalClientID)
	sec := strings.TrimSpace(a.direct.gcalSecret)
	if cid == "" {
		a.direct.gcalMsg = a.tr("Bitte Google OAuth Client-ID eintragen.", "Please enter a Google OAuth Client ID.")
		a.direct.gcalErr = true
		return
	}
	a.direct.gcalBusy = true
	a.direct.gcalMsg = a.tr("Browser wird geöffnet — bitte Anmeldung bei Google bestätigen…", "Opening browser — please approve Google sign-in…")
	a.direct.gcalErr = false

	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := dc.StartGoogleCalAuth(c, cid, sec)
		cancel()
		if err != nil {
			a.emitUpdate(func() {
				a.direct.gcalBusy = false
				a.direct.gcalMsg = a.errText(err)
				a.direct.gcalErr = true
			})
			return
		}
		a.emitUpdate(func() {
			a.direct.gcalBusy = false
			a.direct.gcalSecret = ""
			a.direct.gcalMsg = a.tr(
				"Browser geöffnet — bitte Anmeldung bei Google bestätigen. MailCove verbindet sich danach automatisch.",
				"Browser opened — please complete Google sign-in. MailCove will connect automatically.",
			)
			a.direct.gcalErr = false
		})
		// Poll gently until the browser OAuth callback completes (or fails / times out).
		deadline := clockNow().Add(5 * time.Minute)
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for clockNow().Before(deadline) {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sCtx, sCancel := context.WithTimeout(context.Background(), 5*time.Second)
				st := dc.GoogleCalStatus(sCtx)
				sCancel()
				if st.Error != "" {
					a.emitUpdate(func() {
						a.direct.gcalStatus = st
						a.direct.gcalMsg = a.errString(st.Error)
						a.direct.gcalErr = true
					})
					return
				}
				if st.Connected && (st.CalendarNum > 0 || st.AccountEmail != "") {
					a.emitUpdate(func() {
						a.direct.gcalStatus = st
						who := st.AccountEmail
						if who == "" {
							who = "Google"
						}
						a.direct.gcalMsg = a.trf("Verbunden mit %s & synchronisiert!", "Connected to %s & synced!", who)
						a.direct.gcalErr = false
						a.toast(a.direct.gcalMsg, "success")
						a.reloadDirectState(context.Background())
						a.RefreshAll(context.Background())
					})
					return
				}
			}
		}
	}()
}

func (a *App) disconnectGoogleCalendar(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.gcalBusy {
		return
	}
	a.direct.gcalBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		err := dc.DisconnectGoogleCal(c)
		a.emitUpdate(func() {
			a.direct.gcalBusy = false
			if err != nil {
				a.direct.gcalMsg = a.errText(err)
				a.direct.gcalErr = true
				return
			}
			a.direct.gcalMsg = a.tr("Google Kalender getrennt.", "Google Calendar disconnected.")
			a.direct.gcalErr = false
			a.toast(a.direct.gcalMsg, "info")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) syncDirectCalendarsNow(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	a.direct.icsBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := dc.SyncCalendarsNow(c)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.toast(a.tr("Kalender-Sync-Fehler: ", "Calendar sync error: ")+a.errText(err), "error")
			} else {
				a.toast(a.tr("Kalender synchronisiert", "Calendars synced"), "success")
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) importICSFileFromForm(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.icsBusy {
		return
	}
	path := strings.TrimSpace(a.direct.icsFilePath)
	if path == "" {
		a.direct.icsMsg = a.tr("Bitte Pfad zu einer .ics-Datei angeben (z. B. ~/Downloads/termine.ics).", "Please enter path to an .ics file (e.g. ~/Downloads/events.ics).")
		a.direct.icsErr = true
		return
	}
	a.direct.icsBusy = true
	a.direct.icsMsg = ""
	a.direct.icsErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		n, err := dc.ImportICSFile(c, mailengine.LocalCalendarID, path)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.direct.icsMsg = a.errText(err)
				a.direct.icsErr = true
				return
			}
			a.direct.icsFilePath = ""
			a.direct.icsMsg = a.trf("%d Termin(e) in „Persönlich“ importiert.", "Imported %d event(s) into “Persönlich”.", n)
			a.direct.icsErr = false
			a.toast(a.direct.icsMsg, "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) addICSFeedFromForm(ctx context.Context) {
	dc := a.opts.Direct
	if dc == nil || a.direct.icsBusy {
		return
	}
	name := strings.TrimSpace(a.direct.icsFeedName)
	rawURL := strings.TrimSpace(a.direct.icsFeedURL)
	if name == "" || rawURL == "" {
		a.direct.icsMsg = a.tr("Name und .ics-/webcal-URL sind erforderlich.", "Name and .ics/webcal URL are required.")
		a.direct.icsErr = true
		return
	}
	a.direct.icsBusy = true
	a.direct.icsMsg = ""
	a.direct.icsErr = false
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.AddICSFeed(c, name, rawURL)
		a.emitUpdate(func() {
			a.direct.icsBusy = false
			if err != nil {
				a.direct.icsMsg = a.errText(err)
				a.direct.icsErr = true
				return
			}
			a.direct.icsFeedName = ""
			a.direct.icsFeedURL = ""
			a.direct.icsMsg = a.trf("Kalender-Abo „%s“ hinzugefügt (%d Termine).", "Subscribed to “%s” (%d events).", name, n)
			a.direct.icsErr = false
			a.toast(a.direct.icsMsg, "success")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) deleteICSFeed(ctx context.Context, feedID string) {
	dc := a.opts.Direct
	if dc == nil || feedID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.DeleteICSFeed(c, feedID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.errText(err), "error")
				return
			}
			a.toast(a.tr("Kalender-Abo entfernt", "Calendar feed removed"), "info")
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) toggleDirectRule(ctx context.Context, accountID, name string, enabled bool) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.ToggleFilter(c, accountID, name, enabled)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) deleteDirectRule(ctx context.Context, accountID, name string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.DeleteFilter(c, accountID, name)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.toast(a.trf("Regel „%s“ gelöscht", "Rule “%s” deleted", name), "info")
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) moveDirectRule(ctx context.Context, accountID, name string, delta int) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		err := dc.MoveFilter(c, accountID, name, delta)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) runAllDirectRulesNow(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	seenAcc := map[string]bool{}
	var accIDs []string
	for _, r := range a.direct.rules {
		if r.Enabled && r.AccountID != "" && !seenAcc[r.AccountID] {
			seenAcc[r.AccountID] = true
			accIDs = append(accIDs, r.AccountID)
		}
	}
	if len(accIDs) == 0 {
		return
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		total := 0
		var firstErr error
		for _, accID := range accIDs {
			c, cancel := context.WithTimeout(ctx, 45*time.Second)
			res, rerr := bc.FilterRun(c, accID, nil)
			cancel()
			if rerr != nil {
				if firstErr == nil {
					firstErr = rerr
				}
				continue
			}
			total += res.Executed
		}
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if firstErr != nil && total == 0 {
				a.direct.rulesErr = a.errText(firstErr)
				return
			}
			a.toast(a.trf("Alle Regeln ausgeführt: %d Mail(s) bearbeitet", "All rules executed: %d email(s) matched", total), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) presetAccountID() string {
	if a.selectedAccount != "" {
		return a.selectedAccount
	}
	if len(a.direct.accounts) > 0 {
		return a.direct.accounts[0].AccountID
	}
	if len(a.accounts) > 0 {
		return a.accounts[0].ID
	}
	return ""
}

func (a *App) resolvePresetTargetFolder(accountID, preferred string) string {
	for _, f := range a.folders {
		if (accountID == "" || f.AccountID == accountID) && strings.EqualFold(strings.TrimPrefix(f.Path, "/"), strings.TrimPrefix(preferred, "/")) {
			return strings.TrimPrefix(f.Path, "/")
		}
	}
	for _, f := range a.folders {
		if (accountID == "" || f.AccountID == accountID) && strings.EqualFold(f.Type, "archive") {
			return strings.TrimPrefix(f.Path, "/")
		}
	}
	return preferred
}

func (a *App) installFilterPreset(ctx context.Context, p triage.FilterRulePreset) {
	accID := a.presetAccountID()
	if accID == "" {
		a.direct.rulesErr = a.tr("Kein E-Mail-Konto konfiguriert.", "No email account configured.")
		return
	}
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	target := a.resolvePresetTargetFolder(accID, p.DefaultFolder)
	actions := make([]backend.FilterActionSpec, 0, len(p.Actions))
	for _, ac := range p.Actions {
		spec := backend.FilterActionSpec{
			Type:             ac.Type,
			TargetFolderPath: ac.TargetFolderPath,
		}
		if spec.Type == "moveToFolder" {
			spec.TargetFolderPath = target
		}
		actions = append(actions, spec)
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, uerr := bc.FilterUpsert(c, backend.FilterUpsertRequest{
			AccountID:  accID,
			Name:       p.Name,
			Enabled:    true,
			MatchAll:   p.MatchAll,
			Conditions: p.Conditions,
			Actions:    actions,
		})
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if uerr != nil {
				a.direct.rulesErr = a.errText(uerr)
				return
			}
			a.toast(a.trf("Vorlage „%s“ gespeichert (→ %s)", "Preset “%s” saved (→ %s)", p.Name, target), "success")
			a.reloadDirectState(context.Background())
		})
	}()
}

func (a *App) runDirectRuleNow(ctx context.Context, accountID, name string) {
	bc, err := a.client()
	if err != nil {
		a.direct.rulesErr = a.errText(err)
		return
	}
	a.direct.rulesBusy = true
	a.direct.rulesErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		res, err := bc.FilterRun(c, accountID, []string{name})
		a.emitUpdate(func() {
			a.direct.rulesBusy = false
			if err != nil {
				a.direct.rulesErr = a.errText(err)
				return
			}
			a.toast(a.trf("Regel „%s“ ausgeführt: %d Mail(s) bearbeitet", "Rule “%s” executed: %d email(s) matched", name, res.Executed), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// renderDirectOnboarding is shown when no IMAP/SMTP account is configured yet.
func (a *App) renderDirectOnboarding() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(16), style.Gap(14)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(460), style.Padding(16), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Icon(iconMail).Style(style.Width(22), style.Height(22), style.TextColor(style.Palette.Accent))
				ui.Text(a.tr("Willkommen bei MailCove", "Welcome to MailCove")).Style(style.FontSize(16), style.FontWeight(style.Bold))
			})
			ui.Text(a.tr(
				"Verbinde jetzt dein E-Mail-Postfach (z. B. Gmail, iCloud, GMX, WEB.DE, T-Online, IONOS), deinen Kalender oder übernimm Konten, Signaturen, Kontakte & Regeln direkt aus einem vorhandenen Thunderbird-Profil.",
				"Connect your email mailbox (e.g. Gmail, iCloud, Yahoo, Outlook, IONOS), your calendar, or import accounts, signatures, contacts & rules directly from an existing Thunderbird profile.",
			)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if isMobileOS() {
				ui.Text(a.tr(
					"Am schnellsten: Auf dem Computer unter ☰ → Einstellungen → Geräte & MCP → Geräte-Übertragung einen QR-Code erzeugen und hier abfotografieren (gleiches WLAN).",
					"Quickest: on your computer, open ☰ → Settings → Devices & MCP → Device Transfer to create a QR code and scan it here (same Wi-Fi).",
				)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
				// TODO(mygo 1.0): iconLabelBtn no longer takes a context: give the key to the element it makes with .Key
				iconLabelBtn("", iconCamera, a.tr("Vom Computer übernehmen (QR-Code)", "Transfer from computer (QR code)"), true, "").Disabled(a.settings.lanBusy).Style(style.Width(style.Fill)).OnClick(func() {
					defer a.notifyUI()
					a.ScanPairingQR(context.Background())
				})
				if a.settings.lanBusy {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Spinner()
						ui.Text(a.tr("Übertrage…", "Transferring…")).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
					})
				}
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				iconLabelBtn("ob-imap", iconMail, a.tr("E-Mail-Konto hinzufügen", "Add email account"), !isMobileOS(), "").Style(style.Width(style.Fill)).OnClick(func() {
					a.OpenDirectModal(0)
					a.notifyUI()
				})
				if !isMobileOS() {
					iconLabelBtn("ob-tb", iconDownload, a.tr("Aus Thunderbird importieren", "Import from Thunderbird"), false, a.tr("Konten, Signaturen, Kalender, Kontakte & Regeln nur lesend übernehmen", "Read-only import of accounts, signatures, calendars, contacts & rules")).Style(style.Width(style.Fill)).OnClick(func() {
						a.OpenDirectModal(3)
						a.notifyUI()
					})
				}
				iconLabelBtn("ob-cal", iconCal, a.tr("Google Kalender / .ics", "Google Calendar / .ics"), false, "").Style(style.Width(style.Fill)).OnClick(func() {
					a.OpenDirectModal(1)
					a.notifyUI()
				})
			})
		})
	})
}

// renderDirectContent renders the sub-tabs (Email, Calendar, Rules, TB Import, S/MIME & PGP)
// and active pane inside Settings → Accounts (or the standalone modal used by direct screenshot tests).
func (a *App) renderDirectContent() {
	if !a.isDirectMode() {
		return
	}
	d := &a.direct
	// d.tab is the view (3 the Thunderbird import); a phone has no Thunderbird to import from,
	// and without that tab the others fit its width.
	views := []int{0, 1, 2, 3, 4}
	labels := []string{a.tr("E-Mail", "Email"), a.tr("Kalender", "Calendar"), a.tr("Regeln", "Rules"), a.tr("Thunderbird-Import", "Thunderbird Import"), "S/MIME & PGP"}
	if isMobileOS() {
		views = []int{0, 1, 2, 4}
		labels = append(labels[:3:3], labels[4])
	}
	sel := 0
	for i, v := range views {
		if v == d.tab {
			sel = i
		}
	}
	switchDirectTab := func(idx int) {
		if idx < 0 || idx >= len(views) {
			return
		}
		d.tab = views[idx]
		if d.tab == 3 && len(d.tbProfiles) == 0 && d.tbProfilePath == "" {
			a.discoverThunderbirdProfiles()
		}
		if d.tab == 4 {
			a.reloadSMIMECerts()
			a.reloadPGPKeys()
		}
	}
	if a.isPhone() {
		// Four segments do not fit a phone's width: a drop-down.
		lbl := labels[sel]
		a.selectValue(lbl, labels, func(v string) {
			for i, l := range labels {
				if l == v {
					switchDirectTab(i)
					break
				}
			}
		}).Key("dir-tabs-sel").Style(style.Width(style.Fill))
	} else {
		a.pillTabs("dir-tabs", &sel, labels, true, false, switchDirectTab)
	}

	ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
		switch d.tab {
		case 0:
			a.renderDirectMailTab()
		case 1:
			a.renderDirectCalendarTab()
		case 2:
			a.renderDirectRulesTab()
		case 3:
			a.renderDirectTBImportTab()
		default:
			a.renderDirectSMIMETab()
		}
	})
}

// renderDirectModal renders the standalone modal wrapper when direct.open is set explicitly (e.g. legacy tests).
func (a *App) renderDirectModal() {
	if !a.isDirectMode() {
		return
	}

	d := &a.direct
	a.modal(&d.open, func() {
		// TODO(mygo 1.0): .Width(a.modalW(760)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(780)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(a.modalW(760)), style.MaxHeight(a.modalH(780)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(12)).Children(func() {
			a.modalHeader("dir-x", iconMail, a.tr("Konten, Kalender, Regeln & Import", "Accounts, Calendars, Rules & Import"), "", nil, func() {
				d.open = false
			})

			ui.ScrollView().Key("dir-scroll").TrackScroll(ensureScroll(&a.widgets.directScroll)).Style(style.Grow(1), style.MinHeight(0), style.MaxHeight(590), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(0, 6, 0, 0)).Children(func() {
					a.renderDirectContent()
				})
			})

			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Icon(iconLock).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
				ui.Text(a.tr("Passwörter & OAuth-Tokens werden sicher im System-Schlüsselbund gespeichert.", "Passwords & OAuth tokens are stored securely in your system keychain.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				ui.Button(a.tr("Diagnose-Log kopieren", "Copy Diag Log")).Key("dir-diag-copy").
					Tooltip(a.tr("Kopiert das Verbindungs- & Sync-Log (ohne Passwörter/Tokens) in die Zwischenablage", "Copy account connection & sync log (without passwords/tokens) to clipboard")).OnClick(func() {
					defer a.notifyUI()
					a.copyAccountDiagLog()
				})
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(a.tr("Schließen", "Close")).Key("dir-close").OnClick(func() {
					d.open = false
				})
			})
		})
	})
}

func (a *App) copyAccountDiagLog() {
	var logPath, content string
	if a.opts.Direct != nil {
		logPath, content = a.opts.Direct.AccountDiagLog()
	} else {
		logPath, content = mailengine.ReadAccountDiagLog()
	}
	mygo.Clipboard.WriteText(content)
	if logPath != "" {
		a.toast(a.trf("Diagnose-Log (ohne Passwörter) kopiert · %s", "Diagnostic log (no passwords) copied · %s", logPath), "success")
	} else {
		a.toast(a.tr("Diagnose-Log (ohne Passwörter) in Zwischenablage kopiert", "Diagnostic log (no passwords) copied to clipboard"), "success")
	}
}

func (a *App) renderDirectMailTab() {
	d := &a.direct

	// Existing configured accounts
	ui.Text(a.tr("Verbundene Konten", "Connected Accounts")).Style(style.FontSize(13), style.FontWeight(style.Bold))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.accounts) == 0 {
		ui.Text(a.tr("Noch kein E-Mail-Konto eingerichtet. Unten ein Konto hinzufügen:", "No email account configured yet. Add an account below:")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	} else {
		for _, acc := range d.accounts {
			accCopy := acc
			stateClr := style.Palette.Success
			stateLbl := a.tr("Aktuell", "Up to date")
			switch {
			case accCopy.NeedsPassword:
				stateClr = style.Palette.Warning
				stateLbl = a.tr("Passwort erforderlich", "Password needed")
			case accCopy.State == "syncing":
				stateClr = style.Palette.Accent
				stateLbl = a.tr("Synchronisiert…", "Syncing…")
			case accCopy.State == "error":
				stateClr = style.Palette.Danger
				stateLbl = a.tr("Fehler", "Error")
			case accCopy.State == "stopped":
				stateClr = style.Palette.TextMuted
				stateLbl = a.tr("Pausiert", "Paused")
			}
			dragging := ui.NewSignal(false)
			dragOver := ui.NewSignal(false)
			card := ui.Column().Key("dir-acc-"+accCopy.AccountID).Style(
				style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(6),
				style.Dynamic(func() style.Attr {
					if dragOver.Get() {
						return style.Of(
							style.BorderWidth(2, 1, 1, 1),
							style.BorderColor(style.Palette.Accent),
							style.Background(withAlpha(style.Palette.Accent, 0.08)),
						)
					}
					attrs := []style.Attr{
						style.Background(style.Palette.Background),
						style.BorderWidth(1),
						style.BorderColor(style.Palette.Border),
					}
					if dragging.Get() {
						attrs = append(attrs, style.Opacity(0.45))
					}
					return style.Of(attrs...)
				}),
			).Tooltip(a.tr("Ziehen zum Ändern der Konto-Reihenfolge", "Drag to reorder accounts")).
				Drag(draggedAccount(accCopy.AccountID)).
				OnDragging(func(v bool) { dragging.Set(v) }).
				OnDragOver(func(src draggedAccount, over bool) {
					dragOver.Set(over && string(src) != accCopy.AccountID)
				}).
				OnDrop(func(src draggedAccount, _ ui.Point) {
					dragOver.Set(false)
					if string(src) != accCopy.AccountID {
						a.ReorderAccounts(string(src), accCopy.AccountID)
						a.notifyUI()
					}
				})
			card.Children(func() {
				nameLines := func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(accCopy.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true))
						ui.Textf("%s · %d %s", accCopy.Email, accCopy.MessageCount, a.tr("Mails lokal", "emails cached")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
				}
				controls := func() {
					pillBadge(stateLbl, withAlpha(stateClr, 0.18), stateClr)
					if a.isPhone() {
						ui.Spacer()
					}
					iconBtn("dir-sync-"+accCopy.AccountID, iconRefresh, a.tr("Jetzt synchronisieren", "Sync now"), style.Color{}, false).OnClick(func() {
						defer a.notifyUI()
						a.syncDirectAccountNow(context.Background(), accCopy.AccountID)
					})
					ui.Button(a.tr("Bearbeiten", "Edit")).Key("dir-edit-" + accCopy.AccountID).OnClick(func() {
						a.editDirectAccount(accCopy.AccountID)
						a.notifyUI()
					})
					delArmed := d.delAccArmID == accCopy.AccountID && time.Since(d.delAccArmAt) < 15*time.Second
					if !delArmed {
						iconBtn("dir-del-"+accCopy.AccountID, iconTrash, a.tr("Konto entfernen", "Remove account"), style.Palette.Danger, false).OnClick(func() {
							d.delAccArmID = accCopy.AccountID
							d.delAccArmAt = clockNow()
							a.notifyUI()
						})
					}
				}
				if a.isPhone() {
					// Two lines on a phone: name and address get the full width, the state and the
					// buttons the line below.
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(nameLines)
					ui.Row().Key("dir-acc-ctl-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(controls)
				} else {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						if len(d.accounts) > 1 {
							ui.Text("⋮⋮").Style(style.FontSize(12), style.TextColor(withAlpha(style.Palette.TextMuted, 0.7)), style.NoShrink(true))
						}
						nameLines()
						controls()
					})
				}
				if d.delAccArmID == accCopy.AccountID && time.Since(d.delAccArmAt) < 15*time.Second {
					ui.Column().Key("dir-del-box-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(6),
						style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.45))).Children(func() {
						ui.Text(a.trf(
							"Konto „%s“ aus MailCove entfernen? Deine E-Mails auf dem Server bleiben unberührt. Von diesem Gerät gelöscht werden: die Kontoeinstellungen, das gespeicherte Passwort, die heruntergeladenen Kopien der Mails und eigene S/MIME-/PGP-Schlüssel dieser Adresse (vorher exportieren, falls du sie noch brauchst).",
							"Remove account “%s” from MailCove? Your emails on the server stay untouched. Removed from this device: the account settings, its saved password, the downloaded copies of its emails and your own S/MIME/PGP keys for this address (export them first if you still need them).",
							accCopy.Name,
						)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Justify(style.End)).Children(func() {
							ui.Button(a.tr("Abbrechen", "Cancel")).Key("dir-del-cancel-" + accCopy.AccountID).OnClick(func() {
								d.delAccArmID = ""
								a.notifyUI()
							})
							ui.Button(a.tr("Aus MailCove entfernen", "Remove from MailCove")).Key("dir-del-confirm-"+accCopy.AccountID).
								Style(style.Padding(4, 10), style.Background(withAlpha(style.Palette.Danger, 0.2)), style.TextColor(style.Palette.Danger), style.BorderWidth(1), style.BorderColor(style.Palette.Danger)).OnClick(func() {
								d.delAccArmID = ""
								a.deleteDirectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
						})
					})
				}
				if accCopy.NeedsPassword {
					if d.inlinePasswords == nil {
						d.inlinePasswords = make(map[string]string)
					}
					if d.inlinePasswordShow == nil {
						d.inlinePasswordShow = make(map[string]bool)
					}
					pwVal := d.inlinePasswords[accCopy.AccountID]
					pwShow := d.inlinePasswordShow[accCopy.AccountID]
					ui.Column().Key("dir-needpw-"+accCopy.AccountID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(6),
						style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45))).Children(func() {
						ui.Text(a.tr(
							"Importiertes Konto — Passwort einmalig eingeben, um E-Mails abzurufen:",
							"Imported account — enter your password once to start syncing emails:",
						)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(a.isPhone())).Children(func() {
							pwSig := ui.NewSignal(pwVal)
							inp := ui.TextInput(pwSig).Placeholder(a.tr("Passwort / App-Passwort", "Password / App password")).Password(!pwShow)
							inp.Key("dir-quick-pw-"+accCopy.AccountID).Style(style.Grow(1), style.MinWidth(160))
							inp.OnChange(func() {
								if d.inlinePasswords == nil {
									d.inlinePasswords = make(map[string]string)
								}
								d.inlinePasswords[accCopy.AccountID] = pwSig.Peek()
							})
							inp.OnSubmit(func() {
								a.quickConnectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
							eyeIcon, eyeTip := iconEye, a.tr("Passwort anzeigen", "Show password")
							if pwShow {
								eyeIcon, eyeTip = iconEyeOff, a.tr("Passwort verbergen", "Hide password")
							}
							iconBtn("dir-quick-eye-"+accCopy.AccountID, eyeIcon, eyeTip, style.Palette.TextMuted, pwShow).OnClick(func() {
								if d.inlinePasswordShow == nil {
									d.inlinePasswordShow = make(map[string]bool)
								}
								d.inlinePasswordShow[accCopy.AccountID] = !d.inlinePasswordShow[accCopy.AccountID]
								a.notifyUI()
							})
							connLbl := a.tr("Verbinden", "Connect")
							if d.inlineBusyID == accCopy.AccountID {
								connLbl = a.tr("Verbinde…", "Connecting…")
							}
							btn := ui.PrimaryButton(connLbl).Key("dir-quick-conn-" + accCopy.AccountID)
							if d.inlineBusyID != "" {
								btn.Disabled(true)
							}
							btn.OnClick(func() {
								a.quickConnectAccount(context.Background(), accCopy.AccountID)
								a.notifyUI()
							})
						})
						if errMsg := d.inlineErr[accCopy.AccountID]; errMsg != "" {
							ui.Text(errMsg).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
						}
					})
				}
				if accCopy.LastError != "" {
					ui.Text(a.errString(accCopy.LastError)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Danger))
				}
			})
		}
	}

	ui.Divider()

	// Add / Edit account form
	formTitle := a.tr("Neues E-Mail-Konto hinzufügen", "Add New Email Account")
	if d.editingID != "" {
		formTitle = a.tr("Konto bearbeiten", "Edit Account")
	}
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
		ui.Text(formTitle).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.editingID != "" {
			ui.Button(a.tr("Neu", "New")).Key("dir-new").OnClick(func() {
				a.resetDirectAccountForm()
				a.notifyUI()
			})
		}
	})

	formFieldRow := func(label string, body func()) {
		if a.isPhone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				if label != "" {
					ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
				body()
			})
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			body()
		})
	}
	fieldGrow := func(el ui.Element) {
		if a.isPhone() {
			el.Style(style.Width(style.Fill))
		} else {
			el.Style(style.Grow(1))
		}
	}

	formFieldRow(a.tr("E-Mail-Adresse", "Email Address"), func() {
		emailIn := a.textInput(&d.accEmail, func(v string) {
			a.onDirectEmailChanged(v)
		}).Placeholder(a.tr("name@beispiel.de", "name@example.com"))
		fieldGrow(emailIn.Key("dir-email"))
	})
	if d.autodiscoverBusy || d.autodiscoverNote != "" {
		formFieldRow("", func() {
			ui.Row().Key("dir-autodisc-note").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				if d.autodiscoverBusy {
					ui.Spinner()
				}
				clr := style.Palette.TextMuted
				if !d.autodiscoverBusy && d.imapHost != "" {
					clr = style.Palette.Success
				}
				ui.Text(d.autodiscoverNote).Style(style.FontSize(11.5), style.TextColor(clr), style.Grow(1))
			})
		})
	}

	presets := config.MailProviderPresets()
	lang := a.uiLang()
	presetLabels := make([]string, len(presets))
	curPresetLbl := presets[0].LocalizedLabel(lang)
	for i, p := range presets {
		lbl := p.LocalizedLabel(lang)
		presetLabels[i] = lbl
		if d.presetID != "" && p.ID == d.presetID {
			curPresetLbl = lbl
		}
	}
	d.presetLabel = curPresetLbl
	formFieldRow(a.tr("Anbieter", "Provider"), func() {
		sel := a.selectValue(curPresetLbl, presetLabels, func(v string) {
			for _, p := range presets {
				if p.LocalizedLabel(lang) == v {
					d.presetUserOverridden = (p.ID != "auto")
					d.autodiscoverSeq++
					d.autodiscoverBusy = false
					d.autodiscoverNote = ""
					a.applyDirectPreset(p)
					if p.ID == "auto" && strings.TrimSpace(d.accEmail) != "" {
						d.autodiscoverDomain = ""
						a.onDirectEmailChanged(d.accEmail)
					}
					break
				}
			}
		}).Key("dir-preset")
		fieldGrow(sel)
	})

	formFieldRow(a.tr("Dein Name", "Your Name"), func() {
		fieldGrow(a.textInput(&d.accSender).Placeholder(a.tr("optional, erscheint als Absender", "optional, shown as sender")).Key("dir-sender"))
	})
	pwHint := a.tr("Passwort / App-Passwort", "Password / App password")
	if d.editingID != "" {
		pwHint = a.tr("leer lassen, um gespeichertes Passwort zu behalten", "leave empty to keep stored password")
	}
	if d.authType == "" {
		d.authType = "password"
	}
	if d.authType == "xoauth2" {
		if d.oauthProvider == "microsoft" {
			formFieldRow("", func() {
				ui.Column().Key("dir-ms-tip").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(4),
					style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45))).Children(func() {
					ui.Text(a.tr(
						"Outlook.com, Hotmail und Microsoft 365 erlauben kein normales Passwort für E-Mail-Programme.",
						"Outlook.com, Hotmail and Microsoft 365 do not accept your regular password in other mail apps.",
					)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
					ui.Text(a.tr(
						"MailCove kann solche Konten nur über eine Browser-Anmeldung mit einer eigenen App-Registrierung (Client-ID) in Microsoft Entra ID verbinden — ohne diese ist Outlook-Mail derzeit leider nicht nutzbar. In Firmen richtet das meist die IT ein. Outlook-Kalender gehen auch ohne App-ID als Kalender-Abo (Tab „Kalender“).",
						"MailCove can only connect these accounts through a browser sign-in with your own app registration (Client ID) in Microsoft Entra ID — without one, Outlook mail is unfortunately not supported yet. In companies, IT usually sets this up. Outlook calendars also work without an app ID as a calendar subscription (“Calendar” tab).",
					)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			})
		} else {
			gmailAppLbl := "Gmail (App Password)"
			if p, ok := config.PresetByID("gmail"); ok {
				gmailAppLbl = p.LocalizedLabel(lang)
			}
			formFieldRow("", func() {
				ui.Text(a.trf(
					"Erfordert eine eigene Desktop-App Client-ID (Google Cloud Console). Schneller für Gmail: Anbieter „%s“ wählen.",
					"Requires your own Desktop app Client ID (Google Cloud Console). Faster for Gmail: choose provider “%s”.",
					gmailAppLbl,
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		}
		formFieldRow(a.tr("App-ID (Client-ID)", "App ID (Client ID)"), func() {
			fieldGrow(a.textInput(&d.oauthClientID).Placeholder("Client-ID (Google Cloud / Entra ID)").Key("dir-oauth-cid"))
		})
		if d.oauthProvider == "microsoft" {
			formFieldRow(a.tr("Organisation (Tenant)", "Organization (tenant)"), func() {
				fieldGrow(a.textInput(&d.oauthTenant).Placeholder("common").Key("dir-oauth-ten"))
			})
		} else {
			formFieldRow(a.tr("App-Geheimnis (optional)", "App secret (optional)"), func() {
				fieldGrow(a.textInput(&d.oauthClientSecret).Password(true).Placeholder(a.tr("optional (Google Desktop Client)", "optional (Google Desktop Client)")).Key("dir-oauth-sec"))
			})
		}
		formFieldRow("", func() {
			ui.Button(a.tr("Im Browser anmelden…", "Sign in via browser…")).Key("dir-oauth-go").OnClick(func() {
				if d.accBusy {
					return
				}
				acc, _, berr := a.buildDirectAccountFromForm()
				if berr != nil {
					d.accStatusMsg = a.errText(berr)
					d.accStatusErr = true
					a.notifyUI()
				} else if strings.TrimSpace(acc.OAuthClientID) == "" {
					d.accStatusMsg = a.tr("Bitte OAuth Client-ID angeben.", "Please enter OAuth Client ID.")
					d.accStatusErr = true
					a.notifyUI()
				} else {
					sec := strings.TrimSpace(d.oauthClientSecret)
					d.accBusy = true
					d.accStatusMsg = a.tr("Browser wird zur Anmeldung geöffnet…", "Opening browser to sign in…")
					d.accStatusErr = false
					a.notifyUI()
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						saved, serr := a.opts.Direct.SaveAccount(ctx, acc, "")
						if serr != nil {
							a.emitUpdate(func() {
								a.direct.accBusy = false
								a.direct.accStatusMsg = a.errText(serr)
								a.direct.accStatusErr = true
							})
							return
						}
						_, oerr := a.opts.Direct.StartMailOAuth2(ctx, saved, sec)
						a.emitUpdate(func() {
							a.direct.accBusy = false
							a.direct.editingID = saved.ID
							a.direct.oauthClientSecret = ""
							if oerr != nil {
								a.direct.accStatusMsg = a.errText(oerr)
								a.direct.accStatusErr = true
							} else {
								a.direct.accStatusMsg = a.tr("Browser geöffnet — Anmeldung dort abschließen, danach startet der Sync automatisch.", "Browser opened — complete sign-in there, sync will start automatically.")
								a.direct.accStatusErr = false
							}
							a.reloadDirectState(context.Background())
						})
					}()
				}
			})
		})
	} else {
		formFieldRow(a.tr("Passwort", "Password"), func() {
			a.renderPasswordInput("dir-pw", &d.accPassword, &d.accPasswordShow, &d.accPasswordPaste, pwHint, a.isPhone())
		})
		if d.accPassword != "" && strings.TrimSpace(d.accPassword) != d.accPassword {
			formFieldRow("", func() {
				ui.Text(a.tr("Hinweis: Das Passwort beginnt oder endet mit einem Leerzeichen.", "Note: Password starts or ends with a space.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
			})
		}
		a.renderDirectProviderTip(formFieldRow)
	}

	// Collapsible advanced settings (server/ports, username, aliases, auth method, signatures, sync limit).
	advOpen := d.accShowAdvanced || (d.presetID == "custom" && strings.TrimSpace(d.imapHost) == "")
	advLabel := a.tr("▸ Erweiterte Einstellungen (Server, Signatur, Aliase…)", "▸ Advanced settings (servers, signature, aliases…)")
	if advOpen {
		advLabel = a.tr("▾ Erweiterte Einstellungen ausblenden", "▾ Hide advanced settings")
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(4, 0, 2, 0)).Children(func() {
		ui.Button(advLabel).Key("dir-adv-toggle").Style(style.Padding(4, 10)).OnClick(func() {
			d.accShowAdvanced = !advOpen
			a.notifyUI()
		})
		if !advOpen && strings.TrimSpace(d.imapHost) != "" {
			summary := fmt.Sprintf("%s:%s · %s:%s", strings.TrimSpace(d.imapHost), strings.TrimSpace(d.imapPort), strings.TrimSpace(d.smtpHost), strings.TrimSpace(d.smtpPort))
			ui.Text(summary).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
		}
	})

	if advOpen {
		formFieldRow(a.tr("Kontoname", "Account Name"), func() {
			fieldGrow(a.textInput(&d.accName).Placeholder(a.tr("optional, z. B. Privat", "optional, e.g. Work")).Key("dir-name"))
		})
		formFieldRow(a.tr("Benutzername", "Username"), func() {
			fieldGrow(a.textInput(&d.accUser).Placeholder(a.tr("leer = E-Mail-Adresse", "empty = email address")).Key("dir-user"))
		})
		a.renderDirectAliasRows(formFieldRow)
		pwAuthLbl := a.tr("Passwort", "Password")
		oauthAuthLbl := a.tr("Browser-Anmeldung (OAuth2)", "Browser sign-in (OAuth2)")
		authLabels := []string{pwAuthLbl, oauthAuthLbl}
		curAuthLbl := pwAuthLbl
		if d.authType == "xoauth2" {
			curAuthLbl = oauthAuthLbl
		}
		formFieldRow(a.tr("Anmeldung", "Sign-in method"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.selectValue(curAuthLbl, authLabels, func(v string) {
					if v == oauthAuthLbl {
						d.authType = "xoauth2"
					} else {
						d.authType = "password"
					}
				}).Key("dir-auth").Style(style.Width(200))
				if d.authType == "xoauth2" {
					provLabels := []string{"Google", "Microsoft"}
					curProv := "Google"
					if strings.EqualFold(d.oauthProvider, "microsoft") {
						curProv = "Microsoft"
					} else if d.oauthProvider == "" {
						d.oauthProvider = "google"
					}
					a.selectValue(curProv, provLabels, func(v string) {
						d.oauthProvider = strings.ToLower(v)
					}).Key("dir-oauth-prov").Style(style.Width(130))
				}
			})
		})

		tlsLabels := []string{"SSL/TLS", "STARTTLS"}
		tlsDisplay := func(raw string) string {
			if strings.EqualFold(raw, "starttls") {
				return "STARTTLS"
			}
			return "SSL/TLS"
		}
		tlsFromDisplay := func(lbl string) string {
			if lbl == "STARTTLS" {
				return "starttls"
			}
			return "tls"
		}
		formFieldRow(a.tr("Posteingang (IMAP)", "Incoming (IMAP)"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.textInput(&d.imapHost).Placeholder("imap.example.com").Key("dir-imap-h").Style(style.Grow(1), style.MinWidth(140))
				a.textInput(&d.imapPort).Placeholder("993").Key("dir-imap-p").Style(style.Width(68))
				a.selectValue(tlsDisplay(d.imapTLS), tlsLabels, func(v string) {
					d.imapTLS = tlsFromDisplay(v)
				}).Key("dir-imap-t").Style(style.Width(110))
			})
		})
		formFieldRow(a.tr("Postausgang (SMTP)", "Outgoing (SMTP)"), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				a.textInput(&d.smtpHost).Placeholder("smtp.example.com").Key("dir-smtp-h").Style(style.Grow(1), style.MinWidth(140))
				a.textInput(&d.smtpPort).Placeholder("465").Key("dir-smtp-p").Style(style.Width(68))
				a.selectValue(tlsDisplay(d.smtpTLS), tlsLabels, func(v string) {
					d.smtpTLS = tlsFromDisplay(v)
				}).Key("dir-smtp-t").Style(style.Width(110))
			})
		})
		if a.isPhone() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Text(a.tr("Signatur (Text)", "Signature (plain text)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.textArea(&d.accSignature).Placeholder(a.tr("optional, wird automatisch an neue Mails angehängt…", "optional, automatically appended to new emails…")).Key("dir-sig").Style(style.Width(style.Fill), style.Height(64))
				ui.Text(a.tr("HTML-Signatur (optional)", "HTML signature (optional)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.textArea(&d.accSignatureHTML).Placeholder(a.tr("leer = automatisch aus Text-Signatur formatiert; sonst eigenes HTML…", "empty = auto-styled from plain signature; else custom HTML…")).Key("dir-sig-html").Style(style.Width(style.Fill), style.Height(64))
				ui.Text(a.tr("Signatur-Position bei Antworten", "Signature position in replies")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				a.segmented(&d.accSigPos, a.tr("Über Zitat", "Above quote"), a.tr("Unter Zitat", "Below quote")).Key("dir-sig-pos")
			})
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				ui.Text(a.tr("Signatur (Text)", "Signature (plain)")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted), style.Padding(6, 0, 0, 0))
				a.textArea(&d.accSignature).Placeholder(a.tr("optional, wird automatisch an neue Mails angehängt…", "optional, automatically appended to new emails…")).Key("dir-sig").Style(style.Grow(1), style.Height(64))
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Start)).Children(func() {
				ui.Column().Style(style.Width(135), style.Gap(4), style.Padding(4, 0, 0, 0)).Children(func() {
					ui.Text(a.tr("HTML-Signatur", "HTML signature")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					if strings.TrimSpace(d.accSignature) != "" {
						ui.Button(a.tr("Aus Text erzeugen", "Generate from text")).Key("dir-sig-gen").Style(style.Padding(2, 6)).OnClick(func() {
							d.accSignatureHTML = composeSignatureBlockHTML(stripSignatureDelim(d.accSignature))
							a.notifyUI()
						})
					}
				})
				a.textArea(&d.accSignatureHTML).Placeholder(a.tr("optional (leer = wird automatisch aus Text-Signatur hübsch formatiert; oder eigenes HTML z. B. <p><b>Name</b></p>)", "optional (empty = auto-styled from plain signature; or custom HTML e.g. <p><b>Name</b></p>)")).Key("dir-sig-html").Style(style.Grow(1), style.Height(64))
			})
			formFieldRow(a.tr("Signatur-Position", "Signature position"), func() {
				a.segmented(&d.accSigPos, a.tr("Über Zitat (Standard)", "Above quote (default)"), a.tr("Unter Zitat (ganz unten)", "Below quote (bottom)")).Key("dir-sig-pos")
			})
		}

		formFieldRow(a.tr("Mails pro Ordner synchronisieren", "Emails synced per folder"), func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				a.textInput(&d.accSyncLimit).Placeholder(strconv.Itoa(config.DefaultSyncLimit)).Key("dir-sync-limit").Style(style.Width(90))
				ui.Text(a.tr(
					fmt.Sprintf("Neueste Mails, die jeder Abgleich prüft (%d–%d, leer = %d). Gilt für den Posteingang; andere Ordner höchstens 200. Ältere Mails werden nach und nach nachgeladen.", config.MinSyncLimit, config.MaxSyncLimit, config.DefaultSyncLimit),
					fmt.Sprintf("Newest emails every sync checks (%d–%d, empty = %d). Applies to the inbox; other folders at most 200. Older emails are loaded gradually.", config.MinSyncLimit, config.MaxSyncLimit, config.DefaultSyncLimit))).
					Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			})
		})
		if len(d.trustedCertFPs) > 0 {
			formFieldRow(a.tr("Vertraute TLS-Zertifikate", "Trusted TLS certificates"), func() {
				ui.Column().Key("dir-trusted-certs").Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					for _, fp := range d.trustedCertFPs {
						fpCopy := fp
						formatted := config.FormatCertFingerprint(fpCopy)
						shortKey := fpCopy
						if len(shortKey) > 12 {
							shortKey = shortKey[:12]
						}
						ui.Row().Key("dir-cert-row-"+shortKey).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Padding(4, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
							ui.Text("SHA-256: "+formatted).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
							rmBtn := ui.Button(a.tr("Entfernen", "Remove")).Key("dir-cert-rm-" + shortKey)
							if a.isPhone() {
								rmBtn.Style(style.MinHeight(44), style.Padding(8, 12))
							} else {
								rmBtn.Style(style.Padding(2, 8))
							}
							rmBtn.OnClick(func() {
								next := make([]string, 0, len(d.trustedCertFPs))
								for _, existing := range d.trustedCertFPs {
									if existing != fpCopy {
										next = append(next, existing)
									}
								}
								d.trustedCertFPs = next
								a.notifyUI()
							})
						})
					}
				})
			})
		}
		if d.editingID != "" {
			formFieldRow("", func() {
				a.checkbox(&d.accEnabled, a.tr("Dieses Konto synchronisieren", "Sync this account")).Key("dir-acc-enabled")
			})
			if !d.accEnabled {
				formFieldRow("", func() {
					ui.Text(a.tr("Pausiert: keine Abrufe mehr, bereits geladene Mails bleiben sichtbar.", "Paused: no more fetching, emails already loaded stay visible.")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			}
		}
	}

	if d.accStatusMsg != "" {
		clr := style.Palette.Success
		if d.accStatusErr {
			clr = style.Palette.Danger
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(clr, 0.14)), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.4))).Children(func() {
			ui.Text(d.accStatusMsg).Style(style.FontSize(12), style.TextColor(clr))
		})
	}

	if len(d.pendingUntrustedCerts) > 0 && d.pendingCertTarget != "" && d.pendingCertTarget != d.certTargetKey() {
		d.clearPendingCerts()
	}
	if len(d.pendingUntrustedCerts) > 0 {
		ui.Column().Key("dir-cert-trust-card").Style(
			style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(6),
			style.Background(withAlpha(style.Palette.Warning, 0.12)),
			style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.5)),
		).Children(func() {
			ui.Text(a.tr(
				"Nicht vertrauenswürdiges TLS-Zertifikat erkannt",
				"Untrusted TLS certificate detected",
			)).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
			ui.Text(a.tr(
				"Der Server verwendet ein selbstsigniertes oder unbekanntes Zertifikat (z. B. Proton Mail Bridge oder ein eigener Mailserver). Prüfe den Fingerabdruck, bevor du diesem Zertifikat für dieses Konto dauerhaft vertraust:",
				"This server uses a self-signed or unrecognized certificate (e.g. Proton Mail Bridge or a self-hosted mail server). Verify the fingerprint before trusting this certificate for this account:",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			for idx, cert := range d.pendingUntrustedCerts {
				endpoint := cert.Host
				if cert.Port > 0 {
					endpoint = fmt.Sprintf("%s:%d", cert.Host, cert.Port)
				}
				header := fmt.Sprintf("%s · %s", cert.Service, endpoint)
				if cert.SelfSigned {
					header += a.tr(" (selbstsigniert)", " (self-signed)")
				}
				meta := ""
				if cert.Subject != "" {
					meta = a.tr("Inhaber: ", "Subject: ") + cert.Subject
				}
				if cert.Issuer != "" && cert.Issuer != cert.Subject {
					if meta != "" {
						meta += " · "
					}
					meta += a.tr("Aussteller: ", "Issuer: ") + cert.Issuer
				}
				if !cert.NotAfter.IsZero() {
					if meta != "" {
						meta += " · "
					}
					meta += a.trf("Gültig bis %s", "Valid until %s", cert.NotAfter.Local().Format("2006-01-02"))
					if time.Now().After(cert.NotAfter) {
						meta += a.tr(" (abgelaufen!)", " (expired!)")
					}
				}
				ui.Column().Key(fmt.Sprintf("dir-cert-info-%d", idx)).Style(
					style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Gap(2),
					style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
				).Children(func() {
					ui.Text(header).Style(style.FontSize(11.5), style.FontWeight(style.Bold))
					if meta != "" {
						ui.Text(meta).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}
					ui.Text("SHA-256: "+config.FormatCertFingerprint(cert.Fingerprint)).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
				})
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				var trustLbl string
				if d.pendingCertFromSave {
					if len(d.pendingUntrustedCerts) > 1 {
						trustLbl = a.tr("Zertifikate vertrauen & speichern", "Trust certificates & save")
					} else {
						trustLbl = a.tr("Zertifikat vertrauen & speichern", "Trust certificate & save")
					}
				} else {
					if len(d.pendingUntrustedCerts) > 1 {
						trustLbl = a.tr("Zertifikate vertrauen & erneut testen", "Trust certificates & re-test")
					} else {
						trustLbl = a.tr("Zertifikat vertrauen & erneut testen", "Trust certificate & re-test")
					}
				}
				trustBtn := ui.PrimaryButton(trustLbl).Key("dir-cert-trust-btn")
				if a.isPhone() {
					trustBtn.Style(style.MinHeight(44))
				}
				if d.accBusy || d.accTesting {
					trustBtn.Disabled(true)
				}
				trustBtn.OnClick(func() {
					defer a.notifyUI()
					a.trustPendingCerts(context.Background())
				})

				dismissBtn := ui.Button(a.tr("Abbrechen", "Dismiss")).Key("dir-cert-dismiss-btn")
				if a.isPhone() {
					dismissBtn.Style(style.MinHeight(44))
				}
				dismissBtn.OnClick(func() {
					d.pendingUntrustedCerts = nil
					d.pendingCertFromSave = false
					a.notifyUI()
				})
			})
		})
	}

	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Spacer()
		testLbl := a.tr("Verbindung testen", "Test Connection")
		if d.accTesting {
			testLbl = a.tr("Teste…", "Testing…")
		}
		testBtn := ui.Button(testLbl).Key("dir-test")
		if d.accTesting || d.accBusy {
			testBtn.Disabled(true)
		}
		testBtn.OnClick(func() {
			defer a.notifyUI()
			if !d.accTesting && !d.accBusy {
				a.testDirectAccountForm(context.Background())
			}
		})

		if d.accSaveAnywayReady && !d.accBusy && !d.accTesting {
			ui.Button(a.tr("Trotzdem speichern", "Save anyway")).Key("dir-save-anyway").OnClick(func() {
				defer a.notifyUI()
				a.saveDirectAccountForm(context.Background(), true)
			})
		}

		saveLbl := a.tr("Speichern & synchronisieren", "Save & Sync")
		if d.accBusy {
			saveLbl = a.tr("Speichere…", "Saving…")
		}
		saveBtn := ui.PrimaryButton(saveLbl).Key("dir-save")
		if d.accBusy || d.accTesting {
			saveBtn.Disabled(true)
		}
		saveBtn.OnClick(func() {
			defer a.notifyUI()
			if !d.accBusy && !d.accTesting {
				a.saveDirectAccountForm(context.Background(), false)
			}
		})
	})
}

// renderDirectProviderTip displays inline, provider-specific bilingual setup hints (e.g. App Passwords
// for Gmail/iCloud/Yahoo/Fastmail, IMAP activation in GMX/WEB.DE webmail, T-Online email password).
func (a *App) renderDirectProviderTip(formFieldRow func(string, func())) {
	d := &a.direct
	host := strings.ToLower(strings.TrimSpace(d.imapHost))
	id := d.presetID
	var tip, btnLabel, btnURL string
	switch {
	case id == "gmail" || strings.Contains(host, "gmail.com"):
		tip = a.tr(
			"Google verlangt ein 16-stelliges App-Passwort (Bestätigung in zwei Schritten nötig, nicht das normale Login-Passwort).",
			"Google requires a 16-character App Password (2-Step Verification needed, not your regular login password).",
		)
		btnLabel = a.tr("App-Passwort erstellen ↗", "Create App Password ↗")
		btnURL = "https://myaccount.google.com/apppasswords"
	case id == "icloud" || strings.Contains(host, "mail.me.com"):
		tip = a.tr(
			"iCloud verlangt ein anwendungsspezifisches Passwort aus deinem Apple Account (Anmeldung & Sicherheit → Anwendungsspezifische Passwörter).",
			"iCloud requires an app-specific password from your Apple Account (Sign-In and Security → App-Specific Passwords).",
		)
		btnLabel = a.tr("Apple Account öffnen ↗", "Open Apple Account ↗")
		btnURL = "https://account.apple.com/"
	case id == "gmx" || strings.Contains(host, "gmx.net"):
		tip = a.tr(
			"Tipp für GMX: Aktiviere im GMX-Webmail einmalig „Einstellungen → POP3/IMAP Abruf → Zugriff erlauben“, sonst lehnt der Server die Anmeldung ab.",
			"Tip for GMX: enable IMAP once in GMX webmail under “Settings → POP3/IMAP → Allow access”, otherwise sign-in is rejected.",
		)
	case id == "webde" || strings.Contains(host, "web.de"):
		tip = a.tr(
			"Tipp für WEB.DE: Aktiviere im WEB.DE-Webmail einmalig „Einstellungen → POP3/IMAP Abruf → Zugriff erlauben“, sonst lehnt der Server die Anmeldung ab.",
			"Tip for WEB.DE: enable IMAP once in WEB.DE webmail under “Settings → POP3/IMAP → Allow access”, otherwise sign-in is rejected.",
		)
	case id == "tonline" || strings.Contains(host, "t-online.de"):
		tip = a.tr(
			"Tipp für T-Online: Verwende das separate „Passwort für E-Mail-Programme“ aus dem Telekom-E-Mail-Center (nicht das Telekom-Login-Passwort).",
			"Tip for T-Online: use your dedicated email-app password from the Telekom Mail Center (different from your Telekom login password).",
		)
	case id == "yahoo" || strings.Contains(host, "mail.yahoo.com"):
		tip = a.tr(
			"Yahoo verlangt ein App-Passwort (Yahoo-Kontosicherheit → App-Passwort generieren).",
			"Yahoo requires an App Password (Yahoo Account Security → Generate app password).",
		)
	case id == "fastmail" || strings.Contains(host, "fastmail.com"):
		tip = a.tr(
			"Fastmail verlangt ein App-Passwort (Fastmail Einstellungen → Datenschutz & Sicherheit → Integrationen).",
			"Fastmail requires an App Password (Fastmail Settings → Privacy & Security → Integrations).",
		)
	case id == "proton-bridge" || (host == "127.0.0.1" && strings.TrimSpace(d.imapPort) == "1143"):
		tip = a.tr(
			"Proton Mail Bridge muss lokal laufen. Verwende das Bridge-Passwort aus der Proton Mail Bridge App (nicht dein Proton-Login-Passwort). Das selbstsignierte Bridge-Zertifikat kannst du beim Verbindungstest direkt hier vertrauen.",
			"Proton Mail Bridge must be running locally. Use the Bridge password from the Proton Mail Bridge app (not your Proton login password). You can trust the self-signed Bridge certificate directly when testing the connection.",
		)
		btnLabel = a.tr("Proton Bridge öffnen ↗", "Get Proton Bridge ↗")
		btnURL = "https://proton.me/mail/bridge"
	}
	if tip == "" {
		return
	}
	formFieldRow("", func() {
		ui.Row().Key("dir-provider-tip").Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			ui.Text(tip).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			if btnLabel != "" && btnURL != "" {
				ui.Button(btnLabel).Key("dir-provider-tip-btn").Style(style.Padding(3, 8)).OnClick(func() {
					_ = openExternalURL(btnURL)
				})
			}
		})
	})
}

// googleCloudSetupLinks are the Google Cloud Console pages needed to create the
// Desktop-App OAuth client for Google Calendar (+ contacts) sync.
func googleCloudSetupLinks(a *App) []ExtractedLink {
	return []ExtractedLink{
		{URL: "https://console.cloud.google.com/", Label: a.tr("Google Cloud Console ↗", "Google Cloud Console ↗")},
		{URL: "https://console.cloud.google.com/apis/library/calendar-json.googleapis.com", Label: a.tr("1. Calendar API aktivieren ↗", "1. Enable Calendar API ↗")},
		{URL: "https://console.cloud.google.com/apis/library/people.googleapis.com", Label: a.tr("2. People API (Kontakte) ↗", "2. People API (contacts) ↗")},
		{URL: "https://console.cloud.google.com/auth/clients", Label: a.tr("3. OAuth-Client (Desktop-App) ↗", "3. OAuth client (Desktop app) ↗")},
	}
}

func (a *App) renderDirectCalendarTab() {
	d := &a.direct

	// Section 1: Google Calendar bidirectional OAuth2 PKCE
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Google Kalender (Bidirektional)", "Google Calendar (Bidirectional)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			if d.gcalStatus.Connected {
				pillBadge(a.tr("Verbunden", "Connected"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
			} else {
				pillBadge(a.tr("Nicht verbunden", "Not Connected"), style.Palette.Surface, style.Palette.TextMuted)
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.gcalStatus.Connected {
			info := d.gcalStatus.AccountEmail
			if d.gcalStatus.CalendarNum > 0 {
				info += fmt.Sprintf(" · %d %s", d.gcalStatus.CalendarNum, a.tr("Kalender", "calendars"))
			}
			if d.gcalStatus.LastSync != "" {
				info += " · Sync " + formatDateTimeLang(d.gcalStatus.LastSync, a.uiLang())
			}
			ui.Text(info).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		} else {
			ui.Text(a.tr(
				"Erstelle in der Google Cloud Console unter „OAuth-Client-IDs“ eine Desktop-App (Calendar API aktivieren). Die Anmeldung öffnet sich sicher in deinem Browser.",
				"Create a Desktop App OAuth Client ID in Google Cloud Console (enable Calendar API). Sign-in opens securely in your browser.",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			ui.Row().Key("dir-gc-links").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for i, lk := range googleCloudSetupLinks(a) {
					ui.Button(lk.Label).Key(fmt.Sprintf("dir-gc-link-%d", i)).Style(style.Padding(3, 8)).OnClick(func() {
						_ = openExternalURL(lk.URL)
					})
				}
			})
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("App-ID (Client-ID)", "App ID (Client ID)")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			a.textInput(&d.gcalClientID).Placeholder("123456-abc.apps.googleusercontent.com").Key("dir-gc-id").Style(style.Grow(1))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("Client-Secret").Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			a.textInput(&d.gcalSecret).Password(true).Placeholder(a.tr("optional / bei Desktop-Clients empfohlen", "optional / recommended for Desktop clients")).Key("dir-gc-sec").Style(style.Grow(1))
		})

		if d.gcalMsg != "" || d.gcalStatus.Error != "" {
			msg := d.gcalMsg
			isErr := d.gcalErr
			if msg == "" {
				msg = a.errString(d.gcalStatus.Error)
				isErr = true
			}
			clr := style.Palette.Success
			if isErr {
				clr = style.Palette.Danger
			}
			ui.Text(msg).Style(style.FontSize(11.5), style.TextColor(clr))
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Spacer()
			if d.gcalStatus.Connected {
				ui.Button(a.tr("Trennen", "Disconnect")).Key("dir-gc-disc").OnClick(func() {
					defer a.notifyUI()
					if !d.gcalBusy {
						a.disconnectGoogleCalendar(context.Background())
					}
				})
				ui.Button(a.tr("Jetzt synchronisieren", "Sync Now")).Key("dir-gc-sync").OnClick(func() {
					defer a.notifyUI()
					if !d.icsBusy {
						a.syncDirectCalendarsNow(context.Background())
					}
				})
			}
			connLbl := a.tr("Mit Google verbinden", "Connect Google Calendar")
			if d.gcalBusy {
				connLbl = a.tr("Warte auf Browser…", "Waiting for browser…")
			}
			btn := ui.PrimaryButton(connLbl).Key("dir-gc-conn")
			if d.gcalBusy {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				defer a.notifyUI()
				if !d.gcalBusy {
					a.startGoogleCalendarConnect(context.Background())
				}
			})
		})
	})

	// Section 2: iCal (.ics) File Import & URL Subscriptions
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("iCal (.ics) Import & Kalender-Abos", "iCal (.ics) Import & Subscriptions")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			ui.Button(a.tr("Alle aktualisieren", "Refresh All")).Key("dir-ics-sync").OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.syncDirectCalendarsNow(context.Background())
				}
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr(".ics-Datei", ".ics File")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			ui.Button(a.tr("Öffnen…", "Browse…")).Key("dir-ics-browse").OnClick(func() {
				defer a.notifyUI()
				if d.icsBusy {
					return
				}
				a.pickFile(FilePickRequest{
					Mode:       "open",
					Title:      a.tr("iCal-Datei (.ics) auswählen", "Select iCal (.ics) File"),
					FilterName: "iCalendar (.ics)",
					Extensions: []string{"ics"},
				}, func(paths []string) {
					if len(paths) > 0 {
						d.icsFilePath = paths[0]
						a.importICSFileFromForm(context.Background())
					}
				})
			})
			a.textInput(&d.icsFilePath).Placeholder("~/Downloads/termine.ics").Key("dir-ics-file").Style(style.Grow(1))
			impBtn := ui.Button(a.tr("Importieren", "Import")).Key("dir-ics-imp")
			if d.icsBusy {
				impBtn.Disabled(true)
			}
			impBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.importICSFileFromForm(context.Background())
				}
			})
		})

		ui.Divider()
		ui.Text(a.tr("Kalender-Abo hinzufügen (https:// oder webcal://)", "Add Calendar Subscription (https:// or webcal://)")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			a.textInput(&d.icsFeedName).Placeholder(a.tr("Name (z. B. Feiertage)", "Name (e.g. Holidays)")).Key("dir-feed-name").Style(style.Width(170))
			a.textInput(&d.icsFeedURL).Placeholder("https://…/calendar.ics").Key("dir-feed-url").Style(style.Grow(1))
			addBtn := ui.PrimaryButton(a.tr("Abonnieren", "Subscribe")).Key("dir-feed-add")
			if d.icsBusy {
				addBtn.Disabled(true)
			}
			addBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.icsBusy {
					a.addICSFeedFromForm(context.Background())
				}
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.icsMsg != "" {
			clr := style.Palette.Success
			if d.icsErr {
				clr = style.Palette.Danger
			}
			ui.Text(d.icsMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(d.icsFeeds) > 0 {
			for _, f := range d.icsFeeds {
				fCopy := f
				ui.Column().Key("dir-feed-"+fCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							ui.Text(fCopy.Name).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.SingleLine(true))
							ui.Text(fCopy.URL).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
						// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
						iconBtn("", iconTrash, a.tr("Abo entfernen", "Remove feed"), style.Palette.Danger, false).OnClick(func() {
							a.deleteICSFeed(context.Background(), fCopy.ID)
						})
					})
					a.renderCalendarSourceControls("ical", fCopy.ID, fCopy.Enabled, fCopy.Color, true)
				})
			}
		}
	})

	// Section 3: CalDAV (Calendars) & CardDAV (Contacts) — Nextcloud, iCloud, Fastmail, Radicale, Baïkal
	ui.Column().Key("dir-dav-sec").Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("CalDAV & CardDAV (Nextcloud, Fastmail, Radicale…)", "CalDAV & CardDAV (Nextcloud, Fastmail, Radicale…)")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			a.segmented(&d.davKind, "CalDAV", "CardDAV").Key("dir-dav-kind")
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			a.textInput(&d.davName).Placeholder(a.tr("Name (z. B. Nextcloud)", "Name (e.g. Nextcloud)")).Key("dir-dav-name").Style(style.Width(160))
			a.textInput(&d.davURL).Placeholder("https://cloud.example.org/remote.php/dav/…").Key("dir-dav-url").Style(style.Grow(1))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			a.textInput(&d.davUser).Placeholder(a.tr("Benutzername", "Username")).Key("dir-dav-user").Style(style.Grow(1))
			a.renderPasswordInput("dir-dav-pass", &d.davPass, &d.davPassShow, &d.davPassPaste, a.tr("Passwort / App-Passwort", "Password / App password"), false)
			davBtn := ui.PrimaryButton(a.tr("Verbinden", "Connect")).Key("dir-dav-add")
			if d.davBusy {
				davBtn.Disabled(true)
			}
			davBtn.OnClick(func() {
				if d.davBusy || strings.TrimSpace(d.davURL) == "" {
					return
				}
				kind, name, rawURL, user, pass := d.davKind, strings.TrimSpace(d.davName), strings.TrimSpace(d.davURL), strings.TrimSpace(d.davUser), stripPasswordLineBreaks(d.davPass)
				d.davBusy = true
				d.davMsg = ""
				a.notifyUI()
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
					defer cancel()
					var n int
					var err error
					if kind == 0 {
						n, err = a.opts.Direct.AddCalDAVAccount(ctx, name, rawURL, user, pass)
					} else {
						n, err = a.opts.Direct.AddCardDAVAccount(ctx, name, rawURL, user, pass)
					}
					a.emitUpdate(func() {
						a.direct.davBusy = false
						if err != nil {
							a.direct.davMsg = a.errText(err)
							a.direct.davErr = true
							return
						}
						a.direct.davName, a.direct.davURL, a.direct.davUser, a.direct.davPass = "", "", "", ""
						a.direct.davPassShow = false
						a.direct.davPassPaste = ""
						a.direct.davErr = false
						if kind == 0 {
							a.direct.davMsg = a.trf("CalDAV verbunden (%d Termine geladen)", "CalDAV connected (%d events synced)", n)
						} else {
							a.direct.davMsg = a.trf("CardDAV verbunden (%d Kontakte importiert)", "CardDAV connected (%d contacts imported)", n)
						}
						a.RefreshAll(context.Background())
					})
				}()
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.davMsg != "" {
			clr := style.Palette.Success
			if d.davErr {
				clr = style.Palette.Danger
			}
			ui.Text(d.davMsg).Style(style.FontSize(11.5), style.TextColor(clr))
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, dv := range d.caldavList {
			dvCopy := dv
			ui.Column().Key("dir-caldav-"+dvCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					pillBadge("CalDAV", withAlpha(style.Palette.Accent, 0.16), style.Palette.Accent)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(dvCopy.Name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
						ui.Text(dvCopy.URL).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconTrash, a.tr("CalDAV entfernen", "Remove CalDAV"), style.Palette.Danger, false).OnClick(func() {
						go func(id string) {
							_ = a.opts.Direct.DeleteCalDAVAccount(context.Background(), id)
							a.emitUpdate(func() {
								a.reloadDirectState(context.Background())
								a.RefreshAll(context.Background())
							})
						}(dvCopy.ID)
					})
				})
				a.renderCalendarSourceControls("caldav", dvCopy.ID, dvCopy.Enabled, dvCopy.Color, true)
			})
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, dv := range d.carddavList {
			dvCopy := dv
			ui.Column().Key("dir-carddav-"+dvCopy.ID).Style(style.Width(style.Fill), style.Padding(6, 8), style.Radius(6), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					pillBadge("CardDAV", withAlpha(style.Palette.Success, 0.16), style.Palette.Success)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(dvCopy.Name).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
						ui.Text(dvCopy.URL).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
					// TODO(mygo 1.0): iconBtn no longer takes a context: give the key to the element it makes with .Key
					iconBtn("", iconTrash, a.tr("CardDAV entfernen", "Remove CardDAV"), style.Palette.Danger, false).OnClick(func() {
						go func(id string) {
							_ = a.opts.Direct.DeleteCardDAVAccount(context.Background(), id)
							a.emitUpdate(func() {
								a.reloadDirectState(context.Background())
							})
						}(dvCopy.ID)
					})
				})
				a.renderCalendarSourceControls("carddav", dvCopy.ID, dvCopy.Enabled, dvCopy.Color, false)
			})
		}
	})
}

func (a *App) renderDirectRulesTab() {
	d := &a.direct

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(a.tr(
			"Lokale MailCove-Filterregeln laufen automatisch auf neu eintreffenden Posteingangs- und Unterordner-Mails (z. B. INBOX, INBOX/Projekte).",
			"Local MailCove filter rules automatically run on newly arriving inbox and subfolder emails (e.g. INBOX, INBOX/Projects).",
		)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1))
		ui.Button(a.tr("+ Neue Regel", "+ New Rule")).Key("dir-new-rule").OnClick(func() {
			a.openRuleEditor(nil)
		})
		if len(d.rules) > 0 {
			runAllBtn := ui.PrimaryButton(a.tr("Alle jetzt ausführen", "Run All Now")).Key("dir-run-all-rules")
			if d.rulesBusy {
				runAllBtn.Disabled(true)
			}
			runAllBtn.OnClick(func() {
				defer a.notifyUI()
				if !d.rulesBusy {
					a.runAllDirectRulesNow(context.Background())
				}
			})
		}
	})

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.rulesErr != "" {
		ui.Text(d.rulesErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if issues := triage.FindFilterIssues(d.rules, ""); len(issues) > 0 {
		errCnt := 0
		for _, is := range issues {
			if is.Severity == "error" {
				errCnt++
			}
		}
		if errCnt > 0 {
			ui.Column().Key("dir-rule-issues").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(withAlpha(style.Palette.Warning, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Warning, 0.45)), style.Gap(3)).Children(func() {
				ui.Text(a.trf("Erkannte Regel-Hinweise (%d):", "Detected rule issues (%d):", errCnt)).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Warning))
				shown := 0
				for _, is := range issues {
					if is.Severity != "error" {
						continue
					}
					ui.Text("• "+is.FilterName+": "+is.Detail).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
					shown++
					if shown >= 4 {
						break
					}
				}
			})
		}
	}

	if d.ruleEditOpen {
		a.renderRuleEditorPanel()
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(d.rules) == 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(18), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
			ui.Text(a.tr("Noch keine Filterregeln gespeichert.", "No filter rules saved yet.")).Style(style.FontSize(13), style.FontWeight(style.Bold))
			ui.Text(a.tr("Aktiviere unten eine 1-Klick-Vorlage oder markiere Mails in der Liste → „Quick-Regel“.", "Enable a 1-click preset below or select emails in the list → “Quick Rule”.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	} else {
		accFirst := map[string]int{}
		accLast := map[string]int{}
		for idx, r := range d.rules {
			if _, ok := accFirst[r.AccountID]; !ok {
				accFirst[r.AccountID] = idx
			}
			accLast[r.AccountID] = idx
		}
		for i, flt := range d.rules {
			fCopy := flt
			isFirstForAcc := i == accFirst[fCopy.AccountID]
			isLastForAcc := i == accLast[fCopy.AccountID]
			condSummary := triage.FormatConditionChain(fCopy.Conditions, fCopy.MatchAll, a.uiLang())
			var acts []string
			for _, ac := range fCopy.Actions {
				if ac.TargetFolderPath != "" {
					acts = append(acts, ac.Type+" → "+ac.TargetFolderPath)
				} else {
					acts = append(acts, ac.Type)
				}
			}
			ui.Column().Key(fmt.Sprintf("dir-rule-%d-%s", i, fCopy.Name)).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Text(fCopy.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.SingleLine(true))
					if fCopy.AccountID != "" {
						pillBadge(a.accountDisplayName(fCopy.AccountID), style.Palette.Surface, style.Palette.TextMuted)
					}
					if fCopy.Enabled {
						pillBadge(a.tr("Aktiv", "Active"), withAlpha(style.Palette.Success, 0.18), style.Palette.Success)
					} else {
						pillBadge(a.tr("Pausiert", "Paused"), style.Palette.Surface, style.Palette.TextMuted)
					}
					ui.Button("↑").Key(fmt.Sprintf("dir-rup-%d", i)).Tooltip(a.tr("Nach oben", "Move up")).Style(style.Padding(2, 6)).Disabled(isFirstForAcc).OnClick(func() {
						a.moveDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, -1)
					})
					ui.Button("↓").Key(fmt.Sprintf("dir-rdn-%d", i)).Tooltip(a.tr("Nach unten", "Move down")).Style(style.Padding(2, 6)).Disabled(isLastForAcc).OnClick(func() {
						a.moveDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, 1)
					})
					toggleLbl := a.tr("Pausieren", "Pause")
					if !fCopy.Enabled {
						toggleLbl = a.tr("Aktivieren", "Enable")
					}
					ui.Button(toggleLbl).Key(fmt.Sprintf("dir-rtog-%d", i)).OnClick(func() {
						a.toggleDirectRule(context.Background(), fCopy.AccountID, fCopy.Name, !fCopy.Enabled)
					})
					runBtn := ui.Button(a.tr("Ausführen", "Run")).Key(fmt.Sprintf("dir-rrun-%d", i))
					if d.rulesBusy {
						runBtn.Disabled(true)
					}
					runBtn.OnClick(func() {
						defer a.notifyUI()
						if !d.rulesBusy {
							a.runDirectRuleNow(context.Background(), fCopy.AccountID, fCopy.Name)
						}
					})
					iconBtn(fmt.Sprintf("dir-redit-%d", i), iconPen, a.tr("Regel bearbeiten", "Edit rule"), style.Color{}, false).OnClick(func() {
						a.openRuleEditor(&fCopy)
						a.notifyUI()
					})
					iconBtn(fmt.Sprintf("dir-rdel-%d", i), iconTrash, a.tr("Regel löschen", "Delete rule"), style.Palette.Danger, false).OnClick(func() {
						a.deleteDirectRule(context.Background(), fCopy.AccountID, fCopy.Name)
					})
				})
				if condSummary != "" {
					ui.Text(condSummary).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				}
				if len(acts) > 0 {
					ui.Text("→ "+strings.Join(acts, ", ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent))
				}
			})
		}
	}

	// Curated 1-click preset rules (Atlassian Access/App requests, Backups/Sandbox, Server updates).
	ui.Divider()
	ui.Text(a.tr("Regel-Vorlagen (1-Klick)", "Rule Presets (1-Click)")).Style(style.FontSize(13), style.FontWeight(style.Bold))
	accID := a.presetAccountID()
	existingNames := make(map[string]bool, len(d.rules))
	for _, r := range d.rules {
		existingNames[strings.ToLower(strings.TrimSpace(r.Name))] = true
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, preset := range triage.BuiltinFilterPresets(a.uiLang(), "") {
		pCopy := preset
		target := a.resolvePresetTargetFolder(accID, pCopy.DefaultFolder)
		installed := existingNames[strings.ToLower(strings.TrimSpace(pCopy.Name))]
		ui.Row().Key("dir-preset-"+pCopy.ID).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(pCopy.Name).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.SingleLine(true))
					pillBadge("→ "+target, style.Palette.Surface, style.Palette.TextMuted)
				})
				ui.Text(pCopy.Description).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			})
			lbl := a.tr("Hinzufügen", "Add")
			if installed {
				lbl = a.tr("Aktualisieren", "Update")
			}
			btn := ui.Button(lbl).Key("dir-preset-add-" + pCopy.ID)
			if d.rulesBusy || accID == "" {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				defer a.notifyUI()
				if !d.rulesBusy && accID != "" {
					a.installFilterPreset(context.Background(), pCopy)
				}
			})
		})
	}
}

// --- Everyday Mail Actions (Attachments, .ics Invites, Spam, Folders, Empty Trash) ---

// DownloadAndOpenAttachment extracts an attachment into ~/Downloads and opens allowlisted safe
// file types with the OS default handler. All other types are saved to ~/Downloads and revealed in
// the file manager without auto-launching them.
// On phones the engine's copy lies in the app's private cache: safe types open from there, non-allowlisted
// ones (and those no app opens) go where the user picks in the system's save dialog.
func (a *App) DownloadAndOpenAttachment(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	a.toast(a.trf("Lade Anhang „%s“…", "Downloading attachment “%s”…", filename), "info")
	saveCopy := a.onSaveCopy
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		savedPath, err := dc.SaveAttachmentToDownloads(c, msgID, partName, filename)
		risky := false
		var openErr error
		var revealErr error
		if err == nil {
			// Decide risk strictly on the final sanitized filename written to disk.
			risky = isRiskyAttachmentExt(savedPath)
			if !risky {
				openErr = openLocalFileFn(savedPath)
			} else if saveCopy == nil && !isMobileOS() {
				revealErr = revealLocalFileFn(savedPath)
			}
		}
		if err == nil && saveCopy != nil && (risky || openErr != nil) {
			dest, serr := saveCopy(savedPath, savedName(filename, savedPath))
			a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, risky) })
			return
		}
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Anhang-Fehler: ", "Attachment error: ")+err.Error(), "error")
				return
			}
			if risky {
				if revealErr == nil {
					a.toast(a.trf("In Downloads gespeichert & angezeigt (nicht automatisch geöffnet): %s", "Saved & revealed in Downloads (not auto-opened for safety): %s", filepath.Base(savedPath)), "warning")
				} else {
					a.toast(a.trf("Nur in Downloads gespeichert (nicht automatisch geöffnet): %s", "Saved to Downloads only (not auto-opened for safety): %s", filepath.Base(savedPath)), "warning")
				}
				return
			}
			if openErr != nil {
				a.toast(a.trf("In Downloads gespeichert (Öffnen fehlgeschlagen): %s", "Saved to Downloads (could not open): %s", filepath.Base(savedPath)), "warning")
				return
			}
			if saveCopy != nil {
				a.toast(a.trf("Geöffnet: %s", "Opened: %s", filepath.Base(savedPath)), "success")
				return
			}
			a.toast(a.trf("Gespeichert & geöffnet: %s", "Saved & opened: %s", filepath.Base(savedPath)), "success")
		})
	}()
}

// SaveAttachmentCopy lets the user pick where an attachment goes (phones; UI thread). Desktops
// save into ~/Downloads and open safe types (or reveal others), as DownloadAndOpenAttachment does.
func (a *App) SaveAttachmentCopy(ctx context.Context, msgID, partName, filename string) {
	dc := a.opts.Direct
	saveCopy := a.onSaveCopy
	if saveCopy == nil {
		a.DownloadAndOpenAttachment(ctx, msgID, partName, filename)
		return
	}
	if dc == nil || msgID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		savedPath, err := dc.SaveAttachmentToDownloads(c, msgID, partName, filename)
		if err != nil {
			a.emitUpdate(func() { a.toast(a.tr("Anhang-Fehler: ", "Attachment error: ")+err.Error(), "error") })
			return
		}
		dest, serr := saveCopy(savedPath, savedName(filename, savedPath))
		a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, isRiskyAttachmentExt(savedPath)) })
	}()
}

// savedName is the sanitized file name the save dialog suggests.
func savedName(filename, savedPath string) string {
	if n := filepath.Base(strings.TrimSpace(savedPath)); n != "" && n != "." && n != string(filepath.Separator) {
		return n
	}
	if n := filepath.Base(strings.TrimSpace(filename)); n != "" && n != "." && n != string(filepath.Separator) {
		return n
	}
	return "attachment.bin"
}

// toastSavedCopy reports the result of the system's save dialog (UI thread).
func (a *App) toastSavedCopy(name, dest string, err error, risky bool) {
	switch {
	case err != nil:
		a.toast(a.tr("Speichern fehlgeschlagen: ", "Saving failed: ")+err.Error(), "error")
	case dest == "":
		a.toast(a.trf("Nicht gespeichert: %s", "Not saved: %s", name), "info")
	case risky:
		a.toast(a.trf("Gespeichert (aus Sicherheitsgründen nicht geöffnet): %s", "Saved (not opened for safety): %s", name), "warning")
	default:
		a.toast(a.trf("Gespeichert: %s", "Saved: %s", name), "success")
	}
}

// SaveSelectedMessageEML exports the currently selected message as an .eml file to ~/Downloads
// (phones: where the user picks in the system's save dialog).
func (a *App) SaveSelectedMessageEML(ctx context.Context) {
	dc := a.opts.Direct
	msg := a.selectedMsg
	if dc == nil || msg == nil || msg.ID == "" {
		return
	}
	msgID := msg.ID
	saveCopy := a.onSaveCopy
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		savedPath, err := dc.SaveMessageEMLToDownloads(c, msgID)
		if err == nil && saveCopy != nil {
			dest, serr := saveCopy(savedPath, filepath.Base(savedPath))
			a.emitUpdate(func() { a.toastSavedCopy(filepath.Base(savedPath), dest, serr, false) })
			return
		}
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("EML-Export fehlgeschlagen: ", "EML export failed: ")+err.Error(), "error")
				return
			}
			a.toast(a.trf("Als .eml gespeichert: %s", "Saved as .eml: %s", filepath.Base(savedPath)), "success")
		})
	}()
}

// safeAutoOpenAttachmentExts is the strict allowlist of passive document, image, text, and
// media extensions that may be auto-opened with the OS default handler upon download.
// Every other file type (executables, scripts, installers, disk images, archives, shortcuts,
// macro-enabled office files, active HTML/SVG, etc.) is saved and revealed in the file manager only.
var safeAutoOpenAttachmentExts = map[string]bool{
	// Documents & plain text
	".pdf": true,
	".txt": true, ".csv": true, ".md": true, ".rtf": true,
	// Calendar, contacts, email
	".ics": true, ".vcf": true, ".eml": true,
	// Macro-free office formats
	".docx": true, ".xlsx": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true,
	// Common raster images (SVG intentionally excluded)
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".tif": true, ".tiff": true,
	".heic": true, ".avif": true,
	// Common audio & video
	".mp3": true, ".m4a": true, ".wav": true, ".ogg": true,
	".mp4": true, ".mov": true, ".webm": true,
}

// isRiskyAttachmentExt returns true for any attachment not on the strict safe-to-auto-open allowlist.
func isRiskyAttachmentExt(path string) bool {
	if path == "" {
		return true
	}
	// Reject trailing dots or spaces (Windows silently strips them on open/execute).
	if strings.HasSuffix(path, ".") || strings.HasSuffix(path, " ") {
		return true
	}
	base := filepath.Base(strings.ReplaceAll(path, "\\", "/"))
	if base == "" || base == "." || base == ".." || strings.HasSuffix(base, ".") || strings.HasSuffix(base, " ") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	return !safeAutoOpenAttachmentExts[ext]
}

// ImportMailICS imports an .ics calendar invitation embedded in a message into calendarID
// (defaults to LocalCalendarID if empty).
func (a *App) ImportMailICS(ctx context.Context, msgID, calendarID string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	if strings.TrimSpace(calendarID) == "" {
		calendarID = mailengine.LocalCalendarID
	}
	calName := ""
	for _, cal := range a.calendars {
		if cal.ID == calendarID {
			calName = cal.Name
			break
		}
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		n, err := dc.ImportMessageICS(c, msgID, calendarID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Einladung-Fehler: ", "Invite error: ")+err.Error(), "error")
				return
			}
			if calName != "" {
				a.toast(a.trf("%d Termin(e) in %s übernommen", "Added %d event(s) to %s", n, calName), "success")
			} else {
				a.toast(a.trf("%d Termin(e) in den Kalender übernommen", "Added %d event(s) to calendar", n), "success")
			}
			if a.selectedMsg != nil && a.selectedMsg.ID == msgID {
				a.reloadMessage(context.Background(), msgID)
			}
			a.RefreshAll(context.Background())
		})
	}()
}

// MarkMailSpam moves a message to the account's Spam/Junk folder and selects the next message.
func (a *App) MarkMailSpam(ctx context.Context, msgID string) {
	if msgID == "" {
		return
	}
	a.MarkMailsSpam(ctx, []string{msgID})
}

// spamUndoItem snapshots where a mail is before it goes to its account's junk folder, for Undo
// (AccountID "" when the mail is unknown).
func (a *App) spamUndoItem(msgID string) backend.UndoMoveItem {
	var it backend.UndoMoveItem
	for _, m := range a.messages {
		if m.ID == msgID {
			it = backend.UndoMoveItem{AccountID: m.AccountID, MessageID: m.MessageID, FromFolderPath: m.Folder, RestoreUnread: m.Unread}
			break
		}
	}
	if it.AccountID == "" && a.selectedMsg != nil && a.selectedMsg.ID == msgID {
		it = backend.UndoMoveItem{
			AccountID:      a.selectedMsg.AccountID,
			MessageID:      a.selectedMsg.MessageID,
			FromFolderPath: a.selectedMsg.Folder,
			RestoreUnread:  a.selectedMsg.Unread,
		}
	}
	if it.AccountID != "" {
		for _, f := range a.folders {
			if f.AccountID == it.AccountID && strings.EqualFold(f.Type, "junk") {
				it.ToFolderPath = f.Path
				break
			}
		}
		if it.ToFolderPath == "" {
			it.ToFolderPath = "Junk"
		}
	}
	return it
}

// MarkMailsSpam moves mails to their accounts' Spam/Junk folders – one mail per engine call, as
// the single "Spam" does – with one Undo for all of them. An open mail among them makes way for
// its neighbour.
func (a *App) MarkMailsSpam(ctx context.Context, ids []string) {
	dc := a.opts.Direct
	if dc == nil || len(ids) == 0 {
		return
	}
	if a.readOnly {
		a.toast(a.tr("Read-Only-Modus aktiv — Änderung blockiert", "Read-only mode active — change blocked"), "error")
		return
	}
	undoMeta := make(map[string]backend.UndoMoveItem, len(ids))
	for _, id := range ids {
		undoMeta[id] = a.spamUndoItem(id)
	}
	nextID := ""
	if slices.Contains(ids, a.selectedID) {
		nextID = a.neighborOutside(a.selectedID, ids)
	}
	go func() {
		var okIDs []string
		var firstErr error
		for _, id := range ids {
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := dc.MarkSpam(c, id)
			cancel()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			okIDs = append(okIDs, id)
		}
		a.emitUpdate(func() {
			if len(okIDs) == 0 {
				a.toast(a.tr("Spam-Fehler: ", "Spam error: ")+a.errText(firstErr), "error")
				return
			}
			var undoItems []backend.UndoMoveItem
			for _, id := range okIDs {
				delete(a.checkedIDs, id)
				if u := undoMeta[id]; u.AccountID != "" && u.MessageID != "" && u.FromFolderPath != "" && u.ToFolderPath != "" {
					undoItems = append(undoItems, u)
				}
			}
			if slices.Contains(okIDs, a.selectedID) {
				a.selectedID = ""
				a.selectedMsg = nil
				a.afterOpenMailRemoved(context.Background(), nextID)
			}
			label := a.tr("Als Spam markiert", "Marked as Spam")
			if len(ids) > 1 {
				label = fmt.Sprintf("%s (%d)", label, len(okIDs))
			}
			if len(undoItems) > 0 {
				a.undo = &undoAction{Kind: "move", Label: label, CreatedAt: clockNow(), MoveItems: undoItems}
			}
			if firstErr != nil {
				a.toast(a.trf("%d von %d als Spam markiert, Fehler: %s", "%d of %d marked as spam, error: %s", len(okIDs), len(ids), a.errText(firstErr)), "warning")
			} else {
				a.toast(label, "success")
			}
			a.startMessageLoad(context.Background())
			a.refreshFoldersBackground(context.Background())
		})
	}()
}

// MarkMailNotSpam moves a message from Junk/Spam back to the account's INBOX.
func (a *App) MarkMailNotSpam(ctx context.Context, msgID string) {
	if msgID == "" {
		return
	}
	nextID := a.neighborAfterRemoval(msgID)
	a.performMessageAction(ctx, msgID, backend.MessageActionsRequest{MoveToPath: "INBOX"}, a.tr("Kein Spam — in Posteingang verschoben", "Not Spam — moved to Inbox"), nextID)
}

// CreateIMAPFolder creates a new IMAP folder for accountID.
func (a *App) CreateIMAPFolder(ctx context.Context, accountID, name string) {
	dc := a.opts.Direct
	name = strings.TrimSpace(name)
	if dc == nil || name == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.CreateFolder(c, accountID, name)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner-Fehler: ", "Folder error: ")+a.errText(err), "error")
				return
			}
			a.direct.newFolderAccountID = ""
			a.direct.newFolderName = ""
			a.toast(a.trf("Ordner „%s“ erstellt", "Created folder “%s”", name), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// RenameIMAPFolder renames an IMAP folder and refreshes the folder list.
func (a *App) RenameIMAPFolder(ctx context.Context, accountID, folderID, newName string) {
	dc := a.opts.Direct
	newName = strings.TrimSpace(newName)
	if dc == nil || folderID == "" || newName == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.RenameFolder(c, accountID, folderID, newName)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner umbenennen fehlgeschlagen: ", "Rename folder failed: ")+a.errText(err), "error")
				return
			}
			a.direct.renameFolderID = ""
			a.direct.renameFolderAccID = ""
			a.direct.renameFolderName = ""
			a.toast(a.trf("Ordner umbenannt in „%s“", "Folder renamed to “%s”", newName), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// DeleteIMAPFolder deletes a user IMAP folder and refreshes the folder list.
func (a *App) DeleteIMAPFolder(ctx context.Context, accountID, folderID string) {
	dc := a.opts.Direct
	if dc == nil || folderID == "" || a.direct.newFolderBusy {
		return
	}
	a.direct.newFolderBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		err := dc.DeleteFolder(c, accountID, folderID)
		a.emitUpdate(func() {
			a.direct.newFolderBusy = false
			if err != nil {
				a.toast(a.tr("Ordner löschen fehlgeschlagen: ", "Delete folder failed: ")+a.errText(err), "error")
				return
			}
			if a.navID == "folder:"+folderID {
				a.setNav("recent")
			}
			a.toast(a.tr("Ordner gelöscht", "Folder deleted"), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// EmptyAccountTrash permanently empties the Trash folder of accountID.
func (a *App) EmptyAccountTrash(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		n, err := dc.EmptyTrash(c, accountID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Papierkorb-Fehler: ", "Empty trash error: ")+a.errText(err), "error")
				return
			}
			a.selectedID = ""
			a.selectedMsg = nil
			a.syncPreviewForMessage(nil)
			a.ClearMailSelection()
			a.toast(a.trf("Papierkorb geleert (%d Mails entfernt)", "Trash emptied (%d emails deleted)", n), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// EmptyAccountSpam permanently empties the Spam/Junk folder of accountID.
func (a *App) EmptyAccountSpam(ctx context.Context, accountID string) {
	dc := a.opts.Direct
	if dc == nil || accountID == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		n, err := dc.EmptySpam(c, accountID)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Spam-Fehler: ", "Empty spam error: ")+a.errText(err), "error")
				return
			}
			a.selectedID = ""
			a.selectedMsg = nil
			a.syncPreviewForMessage(nil)
			a.ClearMailSelection()
			a.toast(a.trf("Spam geleert (%d Mails entfernt)", "Spam emptied (%d emails deleted)", n), "success")
			a.RefreshAll(context.Background())
		})
	}()
}

// openLocalFileFn and revealLocalFileFn are replaceable in tests to assert OS file actions
// without spawning Finder/Explorer/xdg-open.
var (
	openLocalFileFn   = openLocalFile
	revealLocalFileFn = revealLocalFile
)

func openLocalFile(path string) error {
	if isMobileOS() {
		return mygo.Shell.OpenPath(path)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("rundll32", "shell32.dll,ShellExec_RunDLL", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// revealLocalFile shows path in the system file manager without executing or opening it.
func revealLocalFile(path string) error {
	if isMobileOS() {
		return nil
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer.exe", "/select,"+path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// RespondMailICS accepts, tentatively accepts, or declines an .ics invitation email,
// importing the event into calendarID on Accept/Tentative and sending an RFC 5546 iTIP REPLY via SMTP.
func (a *App) RespondMailICS(ctx context.Context, msgID, calendarID, status string) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" {
		return
	}
	if strings.TrimSpace(calendarID) == "" {
		calendarID = mailengine.LocalCalendarID
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		res, err := dc.RespondMessageICS(c, msgID, calendarID, status)
		a.emitUpdate(func() {
			if err != nil {
				a.toast(a.tr("Einladung-Fehler: ", "Invite error: ")+err.Error(), "error")
				return
			}
			var verb string
			switch res.Status {
			case "accepted":
				verb = a.tr("Zugesagt", "Accepted")
			case "tentative":
				verb = a.tr("Vorläufig zugesagt", "Marked tentative")
			default:
				verb = a.tr("Abgesagt", "Declined")
			}
			var detail string
			if res.ReplySent && res.OrganizerEmail != "" {
				detail = a.trf(" · Antwort an %s gesendet", " · RSVP sent to %s", res.OrganizerEmail)
			} else if res.ReplyError != "" {
				detail = a.trf(" · Antwort nicht gesendet: %s", " · Reply not sent: %s", res.ReplyError)
			}
			if res.ImportedCount > 0 {
				if res.CalendarName != "" {
					detail = a.trf(" · in %s gespeichert", " · saved to %s", res.CalendarName) + detail
				} else {
					detail = a.tr(" · im Kalender gespeichert", " · saved to calendar") + detail
				}
			} else if res.AlreadyInCalendar != "" {
				detail = a.trf(" · bereits in %s", " · already in %s", res.AlreadyInCalendar) + detail
			}
			kind := "success"
			if res.CalendarError != "" {
				kind = "warning"
				detail += a.trf(" · Zielkalender nicht beschreibbar: %s", " · Target calendar not writable: %s", res.CalendarError)
			}
			if a.selectedMsg != nil && a.selectedMsg.ID == msgID {
				if a.selectedMsg.ICSInvite != nil {
					a.selectedMsg.ICSInvite.ResponseStatus = res.Status
					if res.CalendarName != "" {
						a.selectedMsg.ICSInvite.InCalendarName = res.CalendarName
					} else if res.AlreadyInCalendar != "" && a.selectedMsg.ICSInvite.InCalendarName == "" {
						a.selectedMsg.ICSInvite.InCalendarName = res.AlreadyInCalendar
					}
				}
				a.reloadMessage(context.Background(), msgID)
			}
			a.toast(verb+detail, kind)
			a.RefreshAll(context.Background())
		})
	}()
}

// --- Read-Only Thunderbird Profile Importer ---

func (a *App) discoverThunderbirdProfiles() {
	d := &a.direct
	d.tbProfiles = mailengine.DiscoverThunderbirdProfiles()
	if len(d.tbProfiles) > 0 && strings.TrimSpace(d.tbProfilePath) == "" {
		chosen := d.tbProfiles[0]
		for _, p := range d.tbProfiles {
			if p.IsDefault {
				chosen = p
				break
			}
		}
		d.tbProfilePath = chosen.Path
		d.tbSelectedLabel = tbProfileLabel(chosen, a.uiLang())
		a.inspectThunderbirdProfile(chosen.Path)
	}
}

func tbProfileLabel(p mailengine.TBProfileInfo, lang string) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = filepath.Base(p.Path)
	}
	if p.IsDefault {
		return name + " " + trLang(lang, "(Standard)", "(default)")
	}
	return name
}

func (a *App) inspectThunderbirdProfile(path string) {
	d := &a.direct
	path = strings.TrimSpace(path)
	d.tbProfilePath = path
	d.tbInspectErr = ""
	d.tbResult = nil
	d.tbResultErr = ""
	if path == "" {
		d.tbPreview = nil
		return
	}
	prev, err := mailengine.InspectThunderbirdProfile(path)
	if err != nil {
		d.tbPreview = nil
		d.tbInspectErr = a.errText(err)
		return
	}
	d.tbPreview = &prev
}

func (a *App) applyThunderbirdImport(ctx context.Context) {
	dc := a.opts.Direct
	d := &a.direct
	if dc == nil || d.tbBusy || strings.TrimSpace(d.tbProfilePath) == "" {
		return
	}
	path := strings.TrimSpace(d.tbProfilePath)
	opts := mailengine.TBImportOptions{
		ImportAccounts:    d.tbOptAccounts,
		ImportICalFeeds:   d.tbOptICal,
		ImportLocalEvents: d.tbOptLocalEv,
		ImportContacts:    d.tbOptContacts,
		ImportFilters:     d.tbOptFilters,
	}
	d.tbBusy = true
	d.tbResult = nil
	d.tbResultErr = ""
	go func() {
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res, err := dc.ApplyThunderbirdImport(c, path, opts)
		a.emitUpdate(func() {
			a.direct.tbBusy = false
			if err != nil {
				a.direct.tbResultErr = a.errText(err)
				a.toast(a.tr("Thunderbird-Import fehlgeschlagen: ", "Thunderbird import failed: ")+a.errText(err), "error")
				return
			}
			a.direct.tbResult = &res
			a.toast(a.trf(
				"Thunderbird-Import abgeschlossen: %d Konto/en, %d Kontakte, %d Termine, %d Regeln",
				"Thunderbird import finished: %d account(s), %d contacts, %d events, %d rules",
				res.AccountsAdded, res.ContactsAdded, res.EventsAdded, res.FiltersAdded,
			), "success")
			a.reloadDirectState(context.Background())
			a.LoadContacts(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}

func (a *App) renderDirectTBImportTab() {
	d := &a.direct

	// Read-only safety notice
	ui.Row().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(withAlpha(style.Palette.Accent, 0.10)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Accent, 0.35)), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Icon(iconLock).Style(style.Width(16), style.Height(16), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		ui.Text(a.tr(
			"Nur-Lese-Import ohne Thunderbird-Add-on: Dein bestehendes Thunderbird-Profil wird niemals verändert. Passwörter werden aus Sicherheitsgründen nicht entschlüsselt und nach dem Import einmalig im E-Mail-Tab eingetragen.",
			"Read-only import without any Thunderbird add-on: your existing Thunderbird profile is never modified. Passwords are not decrypted for security and can be entered once in the Email tab afterwards.",
		)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text), style.Grow(1))
	})

	// Profile discovery & folder selection
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Thunderbird-Profil auswählen", "Select Thunderbird Profile")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1))
			// TODO(mygo 1.0): this handler changes d.tbProfilePath, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(a.tr("Neu suchen", "Rescan")).Key("tb-rescan").OnClick(func() {
				d.tbProfilePath = ""
				a.discoverThunderbirdProfiles()
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(d.tbProfiles) > 0 {
			labels := make([]string, 0, len(d.tbProfiles))
			byLabel := make(map[string]string, len(d.tbProfiles))
			for _, p := range d.tbProfiles {
				lbl := tbProfileLabel(p, a.uiLang())
				labels = append(labels, lbl)
				byLabel[lbl] = p.Path
			}
			if d.tbSelectedLabel == "" && len(labels) > 0 {
				d.tbSelectedLabel = labels[0]
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(a.tr("Gefundene Profile", "Detected Profiles")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
				a.selectBox(&d.tbSelectedLabel, labels, func(v string) {
					if path := byLabel[v]; path != "" {
						a.inspectThunderbirdProfile(path)
					}
				}).Key("tb-prof-sel").Style(style.Grow(1))
			})
		} else {
			ui.Text(a.tr(
				"Kein Standard-Thunderbird-Profil automatisch gefunden — wähle unten den Profilordner manuell aus.",
				"No default Thunderbird profile auto-detected — select your profile folder manually below.",
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(a.tr("Profilordner", "Profile Folder")).Style(style.FontSize(12), style.Width(135), style.TextColor(style.Palette.TextMuted))
			ui.Button(a.tr("Ordner wählen…", "Browse…")).Key("tb-browse").OnClick(func() {
				defer a.notifyUI()
				a.pickFile(FilePickRequest{
					Mode:       "dir",
					Title:      a.tr("Thunderbird-Profilordner auswählen", "Select Thunderbird Profile Folder"),
					ShowHidden: true,
				}, func(paths []string) {
					if len(paths) > 0 {
						a.inspectThunderbirdProfile(paths[0])
						a.notifyUI()
					}
				})
			})
			inspectPath := func() {
				a.inspectThunderbirdProfile(d.tbProfilePath)
				a.notifyUI()
			}
			pathIn := a.textInput(&d.tbProfilePath).Placeholder("~/Library/Thunderbird/Profiles/xxxx.default-release")
			pathIn.OnSubmit(inspectPath)
			pathIn.Key("tb-path").Style(style.Grow(1))
			ui.Button(a.tr("Prüfen", "Inspect")).Key("tb-inspect").OnClick(inspectPath)
		})

		if d.tbInspectErr != "" {
			ui.Text(d.tbInspectErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
		}
	})

	// Live preview & selective import options
	if d.tbPreview != nil {
		prev := d.tbPreview
		ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
			ui.Text(a.tr("Gefundene Daten (Vorschau)", "Detected Data (Preview)")).Style(style.FontSize(13), style.FontWeight(style.Bold))

			a.checkbox(&d.tbOptAccounts, a.trf(
				"E-Mail-Konten inkl. Signaturen (%d Konten, davon %d mit Signatur)",
				"Email accounts incl. signatures (%d accounts, %d with signature)",
				len(prev.Accounts), prev.SignatureCnt,
			)).Key("tb-opt-acc")

			if len(prev.Accounts) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 22), style.Gap(3)).Children(func() {
					for i, acc := range prev.Accounts {
						ui.Row().Key(fmt.Sprintf("tb-acc-%d", i)).Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Textf("%s <%s> (%s / %s)", acc.Name, acc.Email, acc.IMAPHost, acc.SMTPHost).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
							if strings.TrimSpace(acc.Signature) != "" {
								pillBadge(a.tr("✓ Signatur", "✓ Signature"), withAlpha(style.Palette.Success, 0.16), style.Palette.Success)
							}
						})
					}
				})
			}

			a.checkbox(&d.tbOptICal, a.trf("iCal-Kalender-Abos (%d)", "iCal calendar feeds (%d)", len(prev.ICalFeeds))).Key("tb-opt-ical")
			a.checkbox(&d.tbOptLocalEv, a.trf("Lokale Kalendertermine (%d Termine)", "Local calendar events (%d events)", len(prev.LocalEvents))).Key("tb-opt-lev")
			a.checkbox(&d.tbOptContacts, a.trf("Adressbuch-Kontakte (%d Kontakte)", "Address book contacts (%d contacts)", len(prev.Contacts))).Key("tb-opt-ct")
			a.checkbox(&d.tbOptFilters, a.trf("Filterregeln (%d Regeln)", "Filter rules (%d rules)", len(prev.Filters))).Key("tb-opt-flt")

			// Inform user about Google / CalDAV calendars that need OAuth sign-in
			var cloudCals []string
			for _, dc := range prev.OtherCals {
				if dc.Type == "gdata" || dc.Type == "caldav" || dc.IsGoogle {
					cloudCals = append(cloudCals, fmt.Sprintf("%s (%s)", dc.Name, dc.Type))
				}
			}
			if len(cloudCals) > 0 {
				ui.Text(a.trf(
					"Hinweis: %d Cloud-Kalender erkannt (%s). Bitte verbinde Google Kalender zusätzlich im Tab „Kalender“.",
					"Note: %d cloud calendar(s) detected (%s). Please connect Google Calendar in the “Calendar” tab.",
					len(cloudCals), strings.Join(cloudCals, ", "),
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Warning))
			}

			if len(prev.Warnings) > 0 {
				for _, w := range prev.Warnings {
					ui.Text("• "+w).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				}
			}

			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Spacer()
				lbl := a.tr("Ausgewählte Daten importieren", "Import Selected Data")
				if d.tbBusy {
					lbl = a.tr("Importiere…", "Importing…")
				}
				btn := ui.PrimaryButton(lbl).Key("tb-run")
				if d.tbBusy {
					btn.Disabled(true)
				}
				btn.OnClick(func() {
					if !d.tbBusy {
						a.applyThunderbirdImport(context.Background())
					}
				})
			})
		})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.tbResultErr != "" {
		ui.Text(d.tbResultErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.tbResult != nil {
		r := d.tbResult
		ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Radius(8), style.Background(withAlpha(style.Palette.Success, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Success, 0.4)), style.Gap(4)).Children(func() {
			ui.Text(a.tr("Import abgeschlossen", "Import Complete")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(style.Palette.Success))
			ui.Text(a.trf(
				"Konten: %d neu (%d übersprungen, %d Signaturen) · iCal-Abos: %d neu · Lokale Termine: %d · Kontakte: %d neu (%d übersprungen) · Filterregeln: %d neu (%d übersprungen)",
				"Accounts: %d new (%d skipped, %d signatures) · iCal feeds: %d new · Local events: %d · Contacts: %d new (%d skipped) · Filter rules: %d new (%d skipped)",
				r.AccountsAdded, r.AccountsSkipped, r.SignaturesLoaded, r.FeedsAdded, r.EventsAdded, r.ContactsAdded, r.ContactsSkipped, r.FiltersAdded, r.FiltersSkipped,
			)).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
			if r.AccountsAdded > 0 {
				ui.Text(a.tr(
					"Nächster Schritt: Wechsle in den Tab „E-Mail“ und gib bei jedem Konto mit „Passwort erforderlich“ einmalig das Passwort ein — danach startet der Abruf (Signatur & Serverdaten sind schon ausgefüllt).",
					"Next step: switch to the “Email” tab and enter the password once on each account marked “Password needed” — syncing starts right after (signature & server settings are already filled in).",
				)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			}
		})
	}
}

// renderDirectAliasRows edits the sender aliases of the account form: name, address and an
// optional per-alias signature (compose uses it instead of the account signature).
func (a *App) renderDirectAliasRows(formFieldRow func(string, func())) {
	d := &a.direct
	formFieldRow(a.tr("Aliase", "Aliases"), func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
			for i := range d.accAliasRows {
				idx := i
				row := &d.accAliasRows[idx]
				key := fmt.Sprintf("dir-alias-%d", idx)
				ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(8, 8), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						name := a.textInput(&row.name).Placeholder(a.tr("Name (optional)", "Name (optional)"))
						name.Key(key + "-name")
						email := a.textInput(&row.email).Placeholder(a.tr("alias@beispiel.de", "alias@example.com"))
						email.Key(key + "-email")
						if a.isPhone() {
							name.Style(style.Width(style.Fill))
							email.Style(style.Grow(1), style.MinWidth(0))
						} else {
							name.Style(style.Width(150))
							email.Style(style.Grow(1), style.MinWidth(140))
						}
						iconBtn(key+"-rm", iconTrash, a.tr("Alias entfernen", "Remove alias"), style.Palette.Danger, false).OnClick(func() {
							if idx < len(d.accAliasRows) {
								d.accAliasRows = append(d.accAliasRows[:idx], d.accAliasRows[idx+1:]...)
								a.notifyUI()
							}
						})
					})
					a.textArea(&row.signature).
						Placeholder(a.tr("Signatur für diesen Alias (leer = Konto-Signatur)", "Signature for this alias (empty = account signature)")).Key(key+"-sig").
						Style(style.Width(style.Fill), style.Height(48))
				})
			}
			ui.Button(a.tr("+ Alias hinzufügen", "+ Add alias")).Key("dir-alias-add").Style(style.Padding(3, 8)).OnClick(func() {
				d.accAliasRows = append(d.accAliasRows, aliasRow{})
				a.notifyUI()
			})
		})
	})
}

// calendarPalette is the small color choice for iCal feeds and CalDAV calendars.
var calendarPalette = []string{"#7aa2f7", "#73daca", "#9ece6a", "#e0af68", "#ff9e64", "#f7768e", "#bb9af7", "#9d1140"}

// renderCalendarSourceControls shows the sync switch and (for calendars) the color palette of an
// iCal feed or CalDAV/CardDAV source. Address books have no color, so withColor is false there.
func (a *App) renderCalendarSourceControls(kind, id string, enabled bool, color string, withColor bool) {
	key := "dir-src-" + kind + "-" + id
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true), style.Align(style.Center)).Children(func() {
		onSig := ui.NewSignal(enabled)
		ui.Checkbox(onSig, a.tr("Synchronisieren", "Sync")).Key(key + "-en").OnChange(func() {
			a.updateCalendarSource(kind, id, onSig.Peek(), "")
		})
		if !withColor {
			return
		}
		ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
			for _, hex := range calendarPalette {
				clr, _ := parseHexColorUI(hex)
				sw := ui.Box().Key(key+"-c-"+hex).Style(style.Width(18), style.Height(18), style.Radius(9), style.Background(clr), style.NoShrink(true)).Tooltip(hex)
				if strings.EqualFold(hex, color) {
					sw.Style(style.BorderWidth(2), style.BorderColor(style.Palette.Text))
				}
				pick := hex
				sw.OnClick(func() { a.updateCalendarSource(kind, id, enabled, pick) })
			}
		})
	})
}

// updateCalendarSource saves a feed/DAV switch or color in the background and reloads the lists.
func (a *App) updateCalendarSource(kind, id string, enabled bool, color string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := dc.UpdateCalendarSource(ctx, kind, id, enabled, color)
		a.emitUpdate(func() {
			if err != nil {
				a.direct.icsMsg, a.direct.icsErr = a.errText(err), true
			}
			a.reloadDirectState(context.Background())
			a.RefreshAll(context.Background())
		})
	}()
}
