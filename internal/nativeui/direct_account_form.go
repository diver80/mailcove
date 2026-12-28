package nativeui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/triage"
)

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
	d.accColor = ""
	d.accQuiet = false
	d.accUser = ""
	d.accPassword = ""
	d.accPasswordShow = false
	d.accPasswordPaste = ""
	d.accShowAdvanced = false
	d.accSignature = ""
	d.accSignatureHTML = ""
	d.accSigPos = 0
	d.accAIInstructions, d.accAlwaysBCC = "", ""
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
			d.accColor = config.NormalizeHexColor(acc.Color)
			d.accQuiet = acc.Quiet
			d.accUser = acc.Username
			d.accPassword = ""
			d.accPasswordShow = false
			d.accPasswordPaste = ""
			d.accShowAdvanced = strings.EqualFold(acc.AuthType, "xoauth2")
			d.accSignature = acc.Signature
			d.accSignatureHTML = acc.SignatureHTML
			d.accAIInstructions, d.accAlwaysBCC = acc.AIInstructions, acc.AlwaysBCC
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
		mscal := dc.MicrosoftCalStatus(c)
		apim := dc.AndroidPIMStatus(c)
		var storage mailengine.StorageStatus
		if sc, ok := dc.(interface {
			StorageStatus(context.Context) mailengine.StorageStatus
		}); ok {
			storage = sc.StorageStatus(c)
		}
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
			a.direct.mscal.load(mscal, cfg)
			a.direct.androidPIM = apim
			a.direct.storage = storage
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
	if bad := mailengine.InvalidAddresses(splitEmailList(d.accAlwaysBCC)); len(bad) > 0 {
		return config.DirectAccount{}, "", fmt.Errorf("%s", a.trf("Immer BCC: keine gültige E-Mail-Adresse: %s", "Always BCC: not a valid email address: %s", strings.Join(bad, ", ")))
	}
	acc := config.DirectAccount{
		AIInstructions:          strings.TrimSpace(d.accAIInstructions),
		AlwaysBCC:               strings.Join(splitEmailList(d.accAlwaysBCC), ", "),
		ID:                      d.editingID,
		Name:                    name,
		DisplayName:             strings.TrimSpace(d.accSender),
		Email:                   email,
		Aliases:                 aliasesFromRows(d.accAliasRows),
		SyncLimit:               syncLimit,
		Username:                strings.TrimSpace(d.accUser),
		Signature:               strings.TrimRight(d.accSignature, " \t\r\n"),
		SignatureHTML:           strings.TrimSpace(d.accSignatureHTML),
		SignaturePosition:       sigPos,
		IMAPHost:                imapHost,
		IMAPPort:                imapPort,
		IMAPTLS:                 d.imapTLS,
		SMTPHost:                strings.TrimSpace(d.smtpHost),
		SMTPPort:                smtpPort,
		SMTPTLS:                 d.smtpTLS,
		TrustedCertFingerprints: config.NormalizeCertFingerprints(d.trustedCertFPs),
		AuthType:                authType,
		OAuthProvider:           strings.TrimSpace(d.oauthProvider),
		OAuthClientID:           strings.TrimSpace(d.oauthClientID),
		OAuthTenant:             strings.TrimSpace(d.oauthTenant),
		Color:                   config.NormalizeHexColor(d.accColor),
		Quiet:                   d.accQuiet,
		Enabled:                 d.accEnabled || d.editingID == "",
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
		syncErr := dc.SyncNow(syCtx, saved.ID)
		syCancel()
		a.emitUpdate(func() {
			a.direct.inlineBusyID = ""
			delete(a.direct.inlinePasswords, accountID)
			delete(a.direct.inlinePasswordShow, accountID)
			delete(a.direct.inlineErr, accountID)
			// Same three outcomes as the account form: timeout, sync error, or fully synced.
			switch {
			case errors.Is(syncErr, context.DeadlineExceeded):
				a.toast(a.trf("Konto „%s“ verbunden. Der erste Abgleich läuft im Hintergrund weiter.",
					"Account “%s” connected. The first sync continues in the background.", saved.Name), "success")
			case syncErr != nil:
				a.toast(a.trf("Konto „%s“ gespeichert, erster Sync mit Hinweis: ", "Account “%s” saved, initial sync note: ", saved.Name)+a.errText(syncErr), "error")
			default:
				a.toast(a.trf("Konto „%s“ verbunden & synchronisiert", "Account “%s” connected & synced", saved.Name), "success")
			}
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
