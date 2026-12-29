package nativeui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/pgp"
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
	MicrosoftCalStatus(ctx context.Context) mailengine.MicrosoftCalStatus
	StartMicrosoftCalAuth(ctx context.Context, clientID, tenant string) (string, error)
	DisconnectMicrosoftCal(ctx context.Context) error
	SyncCalendarsNow(ctx context.Context) error
	DeleteFilter(ctx context.Context, accountID, name string) error
	ToggleFilter(ctx context.Context, accountID, name string, enabled bool) error
	MoveFilter(ctx context.Context, accountID, name string, delta int) error
	ExportFilters(ctx context.Context) ([]backend.BackupFilter, error)
	ImportFilters(ctx context.Context, filters []backend.BackupFilter) (int, error)
	SaveAttachmentToDownloads(ctx context.Context, msgID, partName, filename string) (string, error)
	SaveMessageEMLToDownloads(ctx context.Context, msgID string) (string, error)
	ReadMessageSource(ctx context.Context, msgID string) (mailengine.MessageSource, error)
	InspectMessage(ctx context.Context, msgID string) (mailengine.MessageInspection, error)
	ReadMessagePart(ctx context.Context, msgID, path string) (mailengine.AttachmentPreviewData, error)
	SaveMessagePart(ctx context.Context, msgID, path string) (string, error)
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
	AndroidPIMStatus(ctx context.Context) mailengine.AndroidPIMStatus
	SetAndroidCalendarsEnabled(ctx context.Context, enabled bool) (int, error)
	SetAndroidContactsEnabled(ctx context.Context, enabled bool) (int, error)
	SyncAndroidCalendars(ctx context.Context) (int, error)
	SyncAndroidContacts(ctx context.Context) (int, error)
	ApplyThunderbirdImport(ctx context.Context, profilePath string, opts mailengine.TBImportOptions) (mailengine.TBImportReport, error)
	ImportSMIMEP12File(path, password string) (smime.CertInfo, error)
	ImportSMIMECertFile(path string) (smime.CertInfo, error)
	ImportSMIMECertPaths(paths []string) (mailengine.SMIMEBulkImportResult, error)
	ListSMIMEIdentities() []smime.CertInfo
	ListSMIMEContacts() []smime.CertInfo
	DeleteSMIMEIdentity(email, fingerprint string) error
	DeleteSMIMEContact(email string) error
	ImportPGPKeyFile(path, passphrase string) ([]pgp.KeyInfo, error)
	ImportPGPArmor(armored, passphrase string) ([]pgp.KeyInfo, error)
	GeneratePGPKey(name, email, passphrase string) (pgp.KeyInfo, error)
	ExportPGPPublicKey(email string) (string, error)
	FetchPGPKeyOnline(ctx context.Context, email string) ([]pgp.KeyInfo, error)
	ListPGPIdentities() []pgp.KeyInfo
	ListPGPContacts() []pgp.KeyInfo
	DeletePGPIdentity(email, fingerprint string) error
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
	accounts              []mailengine.AccountSyncStatus
	editingID             string
	presetID              string
	presetLabel           string
	presetUserOverridden  bool
	autodiscoverDomain    string
	autodiscoverSeq       uint64
	autodiscoverBusy      bool
	autodiscoverNote      string
	autodiscoverOpts      *config.AutodiscoverOptions // tests inject httptest endpoints
	autodiscoverDebounce  time.Duration               // 0 = 700 ms, negative = none (tests)
	accName               string
	accSender             string // the name in From:
	accEmail              string
	accAliasRows          []aliasRow
	accSyncLimit          string // empty = config.DefaultSyncLimit
	accEnabled            bool   // "Dieses Konto synchronisieren"
	accColor              string // "" = Auto, or normalized "#rrggbb"
	accQuiet              bool   // Quiet Inbox: suppress notifications & exclude from tray/dock badge
	accUser               string
	accPassword           string
	accPasswordShow       bool
	accPasswordPaste      string
	accShowAdvanced       bool
	accSignature          string
	accSignatureHTML      string
	accSigPos             int // 0 = above reply quote, 1 = below quote
	accAIInstructions     string
	accAlwaysBCC          string
	imapHost              string
	imapPort              string
	imapTLS               string
	smtpHost              string
	smtpPort              string
	smtpTLS               string
	authType              string // "password" | "xoauth2"
	oauthProvider         string // "google" | "microsoft"
	oauthClientID         string
	oauthClientSecret     string
	oauthTenant           string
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
	gcalStatus     mailengine.GoogleCalStatus
	androidPIM     mailengine.AndroidPIMStatus
	storage        mailengine.StorageStatus
	androidPIMBusy bool
	androidPIMMsg  string
	androidPIMErr  bool
	// Denied by Android when the user switched them on: finished once the permission is there.
	androidCalDenied bool
	androidCtDenied  bool
	gcalClientID     string
	gcalSecret       string
	gcalBusy         bool
	gcalMsg          string
	gcalErr          bool
	mscal            msCalUI
	icsFilePath      string
	icsFeedName      string
	icsFeedURL       string
	icsFeeds         []config.ICalFeedConfig
	icsBusy          bool
	icsMsg           string
	icsErr           bool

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
			if isMobileOS() {
				ui.Text(a.tr(
					"Am schnellsten: Auf dem Computer unter ☰ → Einstellungen → Geräte & MCP → Geräte-Übertragung einen QR-Code erzeugen und hier abfotografieren (gleiches WLAN).",
					"Quickest: on your computer, open ☰ → Settings → Devices & MCP → Device Transfer to create a QR code and scan it here (same Wi-Fi).",
				)).Style(style.FontSize(12.5), style.TextColor(style.Palette.TextMuted))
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
		labels[1] = a.tr("Kalender & Kontakte", "Calendar & Contacts") // the device's contacts are here too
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
	d := &a.direct
	a.trackDialog(&d.open)
	if !a.isDirectMode() {
		return
	}

	a.modal(&d.open, func() {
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
				ui.Button(a.tr("Schließen", "Close")).Key("dir-close").OnClick(func() {
					d.open = false
					a.notifyUI()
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
