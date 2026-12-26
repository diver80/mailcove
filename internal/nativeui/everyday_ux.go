package nativeui

import (
	"context"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/safe"
)

// uxState holds the dialogs and banners that guide everyday (non-technical) users: AI consent
// and setup, destructive confirmations with counts, unsaved-settings prompts and the compose
// recipient check. All fields are owned by the UI thread.
type uxState struct {
	// One-time consent before mail content first goes to a cloud AI service.
	consentOpen    bool
	consentBackend string
	consentRetry   func()
	// consentPersist: only a lasting OK helps (background use such as triage jobs), so the dialog
	// offers no "just this once".
	consentPersist bool
	// sessionConsents are the backends allowed "just this once" until the app quits.
	sessionConsents map[string]bool
	// Setup hint when the AI is off or its backend cannot run (CLI missing, no API key …).
	aiSetupOpen    bool
	aiSetupCode    string
	aiSetupBackend string
	// aiReadyFn replaces ai.BackendReady (tests).
	aiReadyFn func(cfg config.AIConfig, backend string) (bool, string)

	// Delete-folder dialog (desktop and phone).
	delFolderOpen  bool
	delFolderAccID string
	delFolderID    string
	delFolderName  string
	delFolderCount int // -1 while counting
	delFolderSeq   uint64

	// Empty Trash / Spam dialog.
	emptyOpen     bool
	emptyAccID    string
	emptyFolderID string
	emptyKind     string // "trash" | "spam"
	emptyCount    int    // -1 while counting
	emptySeq      uint64

	// "Save changes?" when Settings closes with unsaved edits.
	settingsConfirmOpen bool

	// Recipient check of the compose session composeRecipientSeq.
	composeRecipientErr string
	composeRecipientSeq uint64

	// Text size the main window was last zoomed to (0 = never).
	textScaleApplied float32
}

// folderMessageCounter is implemented by the mail engine (optional for test doubles).
type folderMessageCounter interface {
	FolderMessageCount(ctx context.Context, accountID, folderID string) (int, error)
}

// ---------------------------------------------------------------------------------------------
// AI: consent and setup
// ---------------------------------------------------------------------------------------------

func (a *App) aiBackendReady(backendName string) (bool, string) {
	if fn := a.direct.ux.aiReadyFn; fn != nil {
		return fn(a.cfg.AI, backendName)
	}
	return ai.BackendReady(a.cfg.AI, backendName)
}

// aiConsentGiven reports whether mail content may go to backendName: local backends need no
// consent, cloud ones need the user's one-time OK (config ai.cloudConsentProviders).
func aiConsentGiven(aiCfg config.AIConfig, backendName string) bool {
	return ai.ConsentGiven(aiCfg, backendName)
}

// aiGate runs before an AI action the user triggered. It returns true when the action may run
// now. Otherwise it explains why not (assistant off, backend not set up) or asks for consent
// first; retry runs the action again once the user allows it.
func (a *App) aiGate(backendName string, retry func()) bool {
	return a.aiGateWithPersist(backendName, false, retry)
}

// aiGatePersist is like aiGate, but requires lasting consent stored in config.json (no "just this
// once" option) because background runners such as triage jobs cannot read session-only consent.
func (a *App) aiGatePersist(backendName string, retry func()) bool {
	return a.aiGateWithPersist(backendName, true, retry)
}

func (a *App) aiGateWithPersist(backendName string, persist bool, retry func()) bool {
	ux := &a.direct.ux
	if strings.TrimSpace(backendName) == "" {
		backendName = a.cfg.AI.Agent.Backend
	}
	if !a.cfg.Features.Assistant {
		ux.aiSetupOpen, ux.aiSetupCode, ux.aiSetupBackend = true, "disabled", backendName
		return false
	}
	if ok, code := a.aiBackendReady(backendName); !ok {
		ux.aiSetupOpen, ux.aiSetupCode, ux.aiSetupBackend = true, code, backendName
		return false
	}
	if aiConsentGiven(a.cfg.AI, backendName) || (!persist && ux.sessionConsents[ai.CanonicalBackend(backendName)]) {
		return true
	}
	ux.consentOpen = true
	ux.consentBackend = ai.CanonicalBackend(backendName)
	ux.consentRetry = retry
	ux.consentPersist = persist
	return false
}

// allowAIOnce lets the pending action use the backend until the app quits, without storing consent.
func (a *App) allowAIOnce() {
	ux := &a.direct.ux
	name, retry := ux.consentBackend, ux.consentRetry
	ux.consentOpen, ux.consentBackend, ux.consentRetry = false, "", nil
	if name == "" {
		return
	}
	if ux.sessionConsents == nil {
		ux.sessionConsents = map[string]bool{}
	}
	ux.sessionConsents[name] = true
	if retry != nil {
		retry()
	}
}

// grantAIConsent stores the consent for backendName and runs the pending action.
func (a *App) grantAIConsent() {
	ux := &a.direct.ux
	name := ux.consentBackend
	retry := ux.consentRetry
	ux.consentOpen, ux.consentBackend, ux.consentRetry = false, "", nil
	if name == "" {
		return
	}
	cfg, err := a.updateConfig(func(c *config.Config) error {
		if !slices.Contains(c.AI.CloudConsentProviders, name) {
			c.AI.CloudConsentProviders = append(c.AI.CloudConsentProviders, name)
		}
		return nil
	})
	if err != nil {
		a.toast(a.tr("Zustimmung nicht gespeichert: ", "Consent not saved: ")+a.errText(err), "error")
		return
	}
	a.applyConfig(cfg)
	if a.settings.open && !slices.Contains(a.settings.cloudConsents, name) {
		a.settings.cloudConsents = append(a.settings.cloudConsents, name)
	}
	if retry != nil {
		retry()
	}
}

func (a *App) openAISettings() {
	a.OpenSettings()
	a.settings.tab = settingsTabAI
}

// aiActionsVisible reports whether AI buttons are shown at all (the assistant switch).
func (a *App) aiActionsVisible() bool {
	return a.cfg.Features.Assistant
}

// aiSetupHint explains in plain words what is missing for backendName.
func (a *App) aiSetupHint(code, backendName string) string {
	service := ai.CloudServiceName(backendName)
	switch code {
	case "disabled":
		return a.tr("Der KI-Assistent ist ausgeschaltet. Du kannst ihn unter Einstellungen → KI einschalten.",
			"The AI assistant is switched off. You can turn it on under Settings → AI.")
	case ai.ReadyCLIMissing:
		bin := ai.CLIBinary(backendName)
		return a.trf("Das Programm „%s“ ist auf diesem Gerät nicht installiert. Installiere es (siehe Anleitung des Anbieters) oder wähle unter Einstellungen → KI einen anderen Anbieter – z. B. einen mit API-Schlüssel oder ein lokales Modell (Ollama).",
			"The “%s” program is not installed on this device. Install it (see the provider's guide) or choose another provider under Settings → AI – e.g. one with an API key or a local model (Ollama).", bin)
	case ai.ReadyCLINotAllowed:
		return a.trf("%s braucht die Option „Unbeschränkte CLIs erlauben“ unter Einstellungen → KI → CLI-Optionen – oder wähle dort einen anderen Anbieter.",
			"%s needs “Allow unrestricted CLIs” under Settings → AI → CLI options – or choose another provider there.", service)
	case ai.ReadyKeyMissing:
		return a.trf("Für %s fehlt noch der API-Schlüssel. Trage ihn unter Einstellungen → KI → API-Schlüssel ein.",
			"%s still needs its API key. Enter it under Settings → AI → API keys.", service)
	case ai.ReadyEndpointMissing:
		return a.trf("Für %s fehlt die Server-Adresse (Endpoint) unter Einstellungen → KI.",
			"%s needs its server address (Endpoint) under Settings → AI.", service)
	}
	return a.tr("Es ist noch kein KI-Anbieter eingerichtet. Wähle einen unter Einstellungen → KI.",
		"No AI provider is set up yet. Choose one under Settings → AI.")
}

func (a *App) renderAIConsentDialog() {
	ux := &a.direct.ux
	service := ai.CloudServiceName(ux.consentBackend)
	a.modal(&ux.consentOpen, func() {
		ui.Column().Key("ai-consent").Style(style.Width(a.modalW(480)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.modalHeader("ai-consent-x", iconSparkles, a.trf("KI mit %s verwenden?", "Use AI with %s?", service), "", nil, func() {
				ux.consentOpen, ux.consentRetry = false, nil
			})
			ui.Text(a.trf(
				"Für diese Funktion schickt MailCove den Inhalt der ausgewählten Mail(s) – Absender, Betreff und Text – an %s. Dort gelten die Datenschutzbedingungen des Anbieters.",
				"For this feature MailCove sends the content of the selected email(s) – sender, subject and text – to %s. The provider's privacy terms apply there.", service)).
				Style(style.FontSize(13), style.TextColor(style.Palette.Text))
			ui.Text(a.tr(
				"Inhalte und Anhänge verschlüsselter Mails werden nie gesendet; die KI-Triage sieht nur Absender und Betreff. Lokale KI (z. B. Ollama) braucht keine Zustimmung.",
				"Encrypted email bodies and attachments are never sent; AI triage sees sender and subject only. Local AI (e.g. Ollama) needs no consent.")).
				Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			hint := a.tr("„Immer erlauben“ gilt einmal pro Anbieter und lässt sich unter Einstellungen → KI widerrufen.",
				"“Always allow” is asked once per provider and can be withdrawn under Settings → AI.")
			if ux.consentPersist {
				hint = a.tr("KI-Triage läuft ohne dich im Hintergrund, deshalb braucht sie eine dauerhafte Zustimmung. Widerrufbar unter Einstellungen → KI.",
					"AI triage runs in the background without you, so it needs lasting consent. You can withdraw it under Settings → AI.")
			}
			ui.Text(hint).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Button(a.tr("Anderen Anbieter wählen…", "Choose another provider…")).Key("ai-consent-other").OnClick(func() {
					ux.consentOpen, ux.consentRetry = false, nil
					a.openAISettings()
					a.notifyUI()
				})
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("ai-consent-no").OnClick(func() {
					ux.consentOpen, ux.consentRetry = false, nil
					a.notifyUI()
				})
				if !ux.consentPersist {
					ui.Button(a.tr("Nur dieses Mal", "Just this once")).Key("ai-consent-once").OnClick(func() {
						a.allowAIOnce()
						a.notifyUI()
					})
				}
				ui.PrimaryButton(a.tr("Immer erlauben", "Always allow")).Key("ai-consent-yes").OnClick(func() {
					a.grantAIConsent()
					a.notifyUI()
				})
			})
		})
	}, func() { ux.consentRetry = nil })
}

func (a *App) renderAISetupDialog() {
	ux := &a.direct.ux
	a.modal(&ux.aiSetupOpen, func() {
		ui.Column().Key("ai-setup").Style(style.Width(a.modalW(460)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.modalHeader("ai-setup-x", iconSparkles, a.tr("KI ist noch nicht bereit", "AI is not ready yet"), "", nil, func() {
				ux.aiSetupOpen = false
			})
			ui.Text(a.aiSetupHint(ux.aiSetupCode, ux.aiSetupBackend)).Style(style.FontSize(13), style.TextColor(style.Palette.Text))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Schließen", "Close")).Key("ai-setup-close").OnClick(func() {
					ux.aiSetupOpen = false
					a.notifyUI()
				})
				ui.PrimaryButton(a.tr("KI-Einstellungen öffnen", "Open AI settings")).Key("ai-setup-open").OnClick(func() {
					ux.aiSetupOpen = false
					a.openAISettings()
					a.notifyUI()
				})
			})
		})
	})
}

// ---------------------------------------------------------------------------------------------
// Destructive confirmations with counts
// ---------------------------------------------------------------------------------------------

// countFolderMessagesAsync counts the cached mails of a folder off the UI thread and hands the
// result to apply (UI thread) unless seq is stale.
func (a *App) countFolderMessagesAsync(accountID, folderID string, seqPtr *uint64, apply func(n int)) {
	*seqPtr++
	seq := *seqPtr
	counter, ok := a.opts.Direct.(folderMessageCounter)
	if !ok || a.opts.Direct == nil {
		apply(-2) // unknown
		return
	}
	go func() {
		defer safe.Recover("ui.folderCount")
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		n, err := counter.FolderMessageCount(c, accountID, folderID)
		cancel()
		if err != nil {
			n = -2
		}
		a.emitUpdate(func() {
			if seq != *seqPtr {
				return
			}
			apply(n)
		})
	}()
}

// OpenDeleteFolderDialog asks before a folder and its mails are deleted on the server.
func (a *App) OpenDeleteFolderDialog(f backend.Folder) {
	ux := &a.direct.ux
	name := f.Name
	if name == "" {
		name = cleanFolderPath(f.Path)
	}
	ux.delFolderOpen = true
	ux.delFolderAccID, ux.delFolderID, ux.delFolderName = f.AccountID, f.ID, name
	ux.delFolderCount = -1
	a.countFolderMessagesAsync(f.AccountID, f.ID, &ux.delFolderSeq, func(n int) { ux.delFolderCount = n })
}

// OpenEmptyFolderDialog asks before the Trash ("trash") or Spam ("spam") folder is emptied.
func (a *App) OpenEmptyFolderDialog(accountID, kind string) {
	ux := &a.direct.ux
	ux.emptyOpen = true
	ux.emptyAccID, ux.emptyKind = accountID, kind
	ux.emptyFolderID = strings.TrimPrefix(a.navID, "folder:")
	ux.emptyCount = -1
	if ux.emptyFolderID == "" || ux.emptyFolderID == a.navID {
		ux.emptyCount = len(a.messages)
		return
	}
	fallback := len(a.messages)
	a.countFolderMessagesAsync(accountID, ux.emptyFolderID, &ux.emptySeq, func(n int) {
		if n < 0 {
			n = fallback
		}
		ux.emptyCount = n
	})
}

func (a *App) mailCountText(n int) string {
	switch {
	case n == -1:
		return a.tr("Mails werden gezählt…", "Counting emails…")
	case n < 0:
		return a.tr("Alle Mails darin", "All emails in it")
	case n == 1:
		return a.tr("1 Mail", "1 email")
	}
	return a.trf("%d Mails", "%d emails", n)
}

func (a *App) renderDeleteFolderDialog() {
	ux := &a.direct.ux
	a.modal(&ux.delFolderOpen, func() {
		ui.Column().Key("del-folder-dlg").Style(style.Width(a.modalW(460)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			a.modalHeader("del-folder-x", iconTrash, a.trf("Ordner „%s“ löschen?", "Delete folder “%s”?", ux.delFolderName), "", nil, func() {
				ux.delFolderOpen = false
			})
			var body string
			switch n := ux.delFolderCount; {
			case n == 0:
				body = a.tr("Der Ordner ist leer. Er wird auf dem Server gelöscht.", "The folder is empty. It will be deleted on the server.")
			case n > 0:
				body = a.trf("Der Ordner enthält %s. Ordner und Mails werden auf dem Server endgültig gelöscht – sie landen nicht im Papierkorb und lassen sich nicht wiederherstellen.",
					"The folder contains %s. The folder and its emails are permanently deleted on the server – they do not go to Trash and cannot be restored.", a.mailCountText(n))
			default:
				body = a.tr("Ordner und alle Mails darin werden auf dem Server endgültig gelöscht – sie landen nicht im Papierkorb und lassen sich nicht wiederherstellen.",
					"The folder and all emails in it are permanently deleted on the server – they do not go to Trash and cannot be restored.")
			}
			ui.Text(body).Style(style.FontSize(13), style.TextColor(style.Palette.Text))
			if ux.delFolderCount > 0 {
				ui.Text(a.tr("Tipp: Verschiebe wichtige Mails vorher in einen anderen Ordner.", "Tip: move important emails to another folder first.")).
					Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("del-folder-cancel").OnClick(func() {
					ux.delFolderOpen = false
					a.notifyUI()
				})
				lbl := a.tr("Ordner löschen", "Delete folder")
				if ux.delFolderCount > 0 {
					lbl = a.trf("Ordner und %s endgültig löschen", "Permanently delete folder and %s", a.mailCountText(ux.delFolderCount))
				}
				btn := ui.Button(lbl).Key("del-folder-ok").Style(style.Background(withAlpha(style.Palette.Danger, 0.18)), style.TextColor(style.Palette.Danger), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
				if ux.delFolderCount == -1 {
					btn.Disabled(true)
				}
				btn.OnClick(func() {
					if ux.delFolderCount == -1 {
						return
					}
					ux.delFolderOpen = false
					a.DeleteIMAPFolder(context.Background(), ux.delFolderAccID, ux.delFolderID)
					a.notifyUI()
				})
			})
		})
	})
}

func (a *App) renderEmptyFolderDialog() {
	ux := &a.direct.ux
	a.modal(&ux.emptyOpen, func() {
		ui.Column().Key("empty-folder-dlg").Style(style.Width(a.modalW(460)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			title := a.tr("Papierkorb leeren?", "Empty Trash?")
			if ux.emptyKind == "spam" {
				title = a.tr("Spam-Ordner leeren?", "Empty Spam?")
			}
			a.modalHeader("empty-folder-x", iconTrash, title, a.accountDisplayName(ux.emptyAccID), nil, func() {
				ux.emptyOpen = false
			})
			ui.Text(a.trf("%s werden auf dem Server endgültig gelöscht und lassen sich nicht wiederherstellen.",
				"%s will be permanently deleted on the server and cannot be restored.", a.mailCountText(ux.emptyCount))).
				Style(style.FontSize(13), style.TextColor(style.Palette.Text))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("empty-folder-cancel").OnClick(func() {
					ux.emptyOpen = false
					a.notifyUI()
				})
				lbl := a.tr("Endgültig löschen", "Delete permanently")
				if ux.emptyCount > 0 {
					lbl = a.trf("%s endgültig löschen", "Permanently delete %s", a.mailCountText(ux.emptyCount))
				}
				btn := ui.Button(lbl).Key("empty-folder-ok").Style(style.Background(withAlpha(style.Palette.Danger, 0.18)), style.TextColor(style.Palette.Danger), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
				if ux.emptyCount == -1 {
					btn.Disabled(true)
				}
				btn.OnClick(func() {
					if ux.emptyCount == -1 {
						return
					}
					ux.emptyOpen = false
					if ux.emptyKind == "spam" {
						a.EmptyAccountSpam(context.Background(), ux.emptyAccID)
					} else {
						a.EmptyAccountTrash(context.Background(), ux.emptyAccID)
					}
					a.notifyUI()
				})
			})
		})
	})
}

// ---------------------------------------------------------------------------------------------
// Settings: ask before unsaved changes are lost
// ---------------------------------------------------------------------------------------------

// settingsFingerprint captures every field SaveSettings writes, so closing can tell whether
// something changed since OpenSettings.
func settingsFingerprint(s *settingsUI) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%d|%v|%v|", s.markRead, s.undoSendOpt, s.autoSaveOpt, s.templates, s.compactFolders)
	fmt.Fprintf(&b, "%v|", s.keyboard)
	for _, id := range sortedKeys(s.folderPrefs) {
		if p := s.folderPrefs[id]; p != nil {
			fmt.Fprintf(&b, "%s:%v:%v:%v:%v|", id, p.custom, p.expanded, p.customPinned, p.pinned)
		}
	}
	fmt.Fprintf(&b, "%v|%v|%d|%v|%v|%v|", s.linkPreviewEnabled, s.linkPreviewAutoLoad, s.linkPreviewLayout, s.linkPreviewRules, s.allowedImageSenders, s.cleanLinks)
	fmt.Fprintf(&b, "%v|%v|%v|%v|%s|%v|%s|", s.std.config(), s.settingsAssistant().config(), s.classifyAI, s.settingsClassifier().config(), strings.TrimSpace(s.maxCalls), s.allowCLI, strings.TrimSpace(s.customInstructions))
	fmt.Fprintf(&b, "%s|", s.job.fingerprint())
	fmt.Fprintf(&b, "%v|%s|%s|%v|%s|", s.scanOnNewMail, strings.TrimSpace(s.scanLimit), strings.TrimSpace(s.scanDays), s.triageAccounts, strings.TrimSpace(s.archiveDir))
	fmt.Fprintf(&b, "%v|%v|", s.mcpRestrictAccounts, s.mcpAccounts)
	fmt.Fprintf(&b, "%v|%v|%v|%v|", s.assistantOn, s.triageOn, s.readOnlyOn, s.cloudConsents)
	for _, k := range s.keys {
		fmt.Fprintf(&b, "%s:%v:%v|", k.envKey, strings.TrimSpace(k.input) != "", k.remove)
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// settingsDirty reports unsaved edits in the Settings dialog.
func (a *App) settingsDirty() bool {
	s := &a.settings
	return s.baseline != "" && settingsFingerprint(s) != s.baseline
}

// requestCloseSettings closes Settings, asking first when there are unsaved changes.
func (a *App) requestCloseSettings() {
	if a.settingsDirty() {
		a.settings.open = true
		a.direct.ux.settingsConfirmOpen = true
		return
	}
	a.stopLANQRSession()
	a.settings.open = false
}

// discardSettings closes Settings without saving.
func (a *App) discardSettings() {
	a.direct.ux.settingsConfirmOpen = false
	a.stopLANQRSession()
	a.settings.open = false
}

func (a *App) renderSettingsCloseConfirm() {
	ux := &a.direct.ux
	a.trackDialog(&ux.settingsConfirmOpen)
	if !a.settings.open {
		ux.settingsConfirmOpen = false
		return
	}
	a.modal(&ux.settingsConfirmOpen, func() {
		ui.Column().Key("set-confirm").Style(style.Width(a.modalW(420)), style.Padding(18), style.Radius(12), style.Background(style.Palette.Surface), style.Gap(10)).Children(func() {
			ui.Text(a.tr("Änderungen speichern?", "Save changes?")).Style(style.FontSize(15.5), style.FontWeight(style.Bold))
			ui.Text(a.tr("Du hast Einstellungen geändert, die noch nicht gespeichert sind.", "You changed settings that are not saved yet.")).
				Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Button(a.tr("Weiter bearbeiten", "Keep editing")).Key("set-confirm-back").OnClick(func() {
					ux.settingsConfirmOpen = false
					a.notifyUI()
				})
				ui.Spacer()
				ui.Button(a.tr("Verwerfen", "Discard")).Key("set-confirm-discard").OnClick(func() {
					a.discardSettings()
					a.notifyUI()
				})
				ui.PrimaryButton(a.tr("Speichern", "Save")).Key("set-confirm-save").OnClick(func() {
					ux.settingsConfirmOpen = false
					a.SaveSettings()
					a.notifyUI()
				})
			})
		})
	})
}

// ---------------------------------------------------------------------------------------------
// Compose: recipients are checked before the window closes
// ---------------------------------------------------------------------------------------------

// invalidRecipients returns the entries of To/Cc/Bcc that are not usable addresses (also
// "name@domain" without a dot in the domain, a common typo) and whether To is empty.
func invalidRecipients(req backend.ComposeRequest) (bad []string, noTo bool) {
	check := func(list []string) int {
		valid := 0
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			addrs, err := mail.ParseAddressList(item)
			if err != nil || len(addrs) == 0 {
				bad = append(bad, item)
				continue
			}
			for _, ad := range addrs {
				at := strings.LastIndexByte(ad.Address, '@')
				dom := ad.Address[at+1:]
				if at <= 0 || !strings.Contains(dom, ".") || strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") || strings.Contains(dom, "..") {
					bad = append(bad, ad.Address)
					continue
				}
				valid++
			}
		}
		return valid
	}
	to := check(req.To)
	check(req.CC)
	check(req.BCC)
	return bad, to == 0
}

// composeRecipientProblem returns a bilingual message when the mail cannot be sent as addressed.
func (a *App) composeRecipientProblem(req backend.ComposeRequest) string {
	bad, noTo := invalidRecipients(req)
	switch {
	case len(bad) == 1:
		return a.trf("„%s“ ist keine gültige E-Mail-Adresse – bitte Schreibweise prüfen.", "“%s” is not a valid email address – please check the spelling.", bad[0])
	case len(bad) > 1:
		return a.trf("Keine gültigen E-Mail-Adressen: %s – bitte Schreibweise prüfen.", "Not valid email addresses: %s – please check the spelling.", strings.Join(bad, ", "))
	case noTo:
		return a.tr("Bitte im Feld „An“ mindestens einen Empfänger eintragen.", "Please enter at least one recipient in the “To” field.")
	}
	return ""
}

func (a *App) renderComposeRecipientError() {
	ux := &a.direct.ux
	if ux.composeRecipientErr == "" || ux.composeRecipientSeq != a.composeSessionSeq {
		return
	}
	ui.Row().Key("cmp-rcpt-err").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.5))).Children(func() {
		ui.Text(ux.composeRecipientErr).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Danger), style.Grow(1), style.MinWidth(0))
		ui.Button("✕").Key("cmp-rcpt-err-x").Style(style.Padding(2, 6)).OnClick(func() {
			ux.composeRecipientErr = ""
			a.notifyUI()
		})
	})
}

// ---------------------------------------------------------------------------------------------
// Banners above the mail list
// ---------------------------------------------------------------------------------------------

// accountsNeedingPasswordCount counts accounts that cannot sync until a password is entered.
func (a *App) accountsNeedingPasswordCount() int {
	return len(a.accountsNeedingPassword())
}

// renderAccountBanners shows, above the mail list, imported accounts still waiting for their
// password and (desktop) the first failing account with a plain-language reason. Phones show the
// sync error in their own bar (phone.go).
func (a *App) renderAccountBanners(phone bool) {
	a.renderSignInBanner(phone)
	a.renderCrashHintBanner(phone)
	a.renderUpdateBanner(phone)
	a.renderTriageBanner(phone)
	if !a.isDirectMode() {
		return
	}
	fs := func(desk, ph float32) float32 {
		if phone {
			return ph
		}
		return desk
	}
	if n := a.accountsNeedingPasswordCount(); n > 0 {
		msg := a.tr("1 importiertes Konto braucht noch sein Passwort", "1 imported account needs its password")
		if n > 1 {
			msg = a.trf("%d importierte Konten brauchen noch ihr Passwort", "%d imported accounts need their password", n)
		}
		b := ui.ButtonBase().Key("banner-needpw").Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(8), style.Align(style.Center),
			style.Background(withAlpha(style.Palette.Warning, 0.14))).Label(msg)
		b.Children(func() {
			statusDot(style.Palette.Warning, 8)
			ui.Text(msg).Style(style.FontSize(fs(12.5, 14)), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
			ui.Text(a.tr("Passwort eingeben →", "Enter password →")).Style(style.FontSize(fs(12, 13.5)), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		})
		b.OnClick(func() {
			a.OpenDirectModal(0)
			a.notifyUI()
		})
	}
	if phone {
		return
	}
	acc, msg := a.firstSyncError()
	if acc == "" || a.networkOffline {
		return
	}
	b := ui.ButtonBase().Key("banner-sync-err").Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Danger, 0.12))).Label(msg)
	b.Children(func() {
		statusDot(style.Palette.Danger, 8)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(a.tr("Problem mit ", "Problem with ")+a.accountDisplayName(acc)).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Danger))
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(style.Palette.Text), style.MaxLines(2))
		})
		ui.Text(a.tr("Konto öffnen →", "Open account →")).Style(style.FontSize(12), style.TextColor(style.Palette.Accent), style.NoShrink(true))
	})
	b.OnClick(func() {
		a.OpenDirectModal(0)
		a.notifyUI()
	})
}

// ---------------------------------------------------------------------------------------------
// Text size
// ---------------------------------------------------------------------------------------------

// textScaleChoices are the offered text sizes (labels follow the UI language).
func (a *App) textScaleChoices() ([]string, []float32) {
	return []string{a.tr("Normal", "Normal"), a.tr("Groß", "Large"), a.tr("Sehr groß", "Larger")}, []float32{1, 1.15, 1.3}
}

// applyTextScale zooms the window's content to the configured text size (UI thread).
func (a *App) applyTextScale(c *ui.Context) {
	want := a.cfg.App.EffectiveTextScale()
	ux := &a.direct.ux
	if ux.textScaleApplied == want || (ux.textScaleApplied == 0 && want == 1) {
		return
	}
	ux.textScaleApplied = want
	c.SetZoom(want)
}

// renderEverydayDialogs draws the dialogs of this file over the main window (desktop + phone).
func (a *App) renderEverydayDialogs() {
	a.renderDeleteFolderDialog()
	a.renderEmptyFolderDialog()
	a.renderSettingsCloseConfirm()
	a.renderAISetupDialog()
	a.renderAIConsentDialog()
	a.renderTriageReviewDialog()
	a.renderReleaseNotesDialog()
	a.renderDiagnosticsDialog()
}
