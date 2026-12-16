package nativeui

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

type quickReplyState struct {
	msgID       string
	body        string
	sending     bool
	aiLoading   bool
	aiSeq       uint64
	suggestions []string
	aiErr       string
}

type subsState struct {
	open            bool
	loading         bool
	seq             uint64
	items           []backend.SubscriptionSummary
	err             string
	archivingSender string
}

var avatarPalette = []s.Color{
	s.RGB(45, 118, 210), // Ocean Blue
	s.RGB(34, 139, 126), // Teal
	s.RGB(108, 92, 198), // Indigo
	s.RGB(184, 92, 56),  // Terracotta
	s.RGB(48, 138, 86),  // Forest
	s.RGB(158, 72, 138), // Plum
	s.RGB(178, 124, 34), // Ochre
	s.RGB(72, 110, 152), // Slate Steel
}

func senderInitials(from string) string {
	name := strings.TrimSpace(shortSender(from))
	if name == "" {
		name = strings.TrimSpace(extractSenderEmail(from))
	}
	if local, _, hasAt := strings.Cut(name, "@"); hasAt && strings.TrimSpace(local) != "" {
		name = strings.TrimSpace(local)
	}
	if name == "" {
		return "?"
	}
	words := strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || r == '.' || r == '_' || r == '-' || r == '@'
	})
	var parts []string
	for _, w := range words {
		var letters []rune
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				letters = append(letters, unicode.ToUpper(r))
				break
			}
		}
		if len(letters) > 0 {
			parts = append(parts, string(letters[0]))
		}
	}
	if len(parts) >= 2 {
		return parts[0] + parts[len(parts)-1]
	}
	if len(parts) == 1 {
		// Try first two letters from single token if available
		var runes []rune
		for _, r := range words[0] {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				runes = append(runes, unicode.ToUpper(r))
			}
		}
		if len(runes) >= 2 {
			return string(runes[:2])
		}
		return parts[0]
	}
	return "?"
}

func senderAvatarColor(seed string) s.Color {
	key := strings.ToLower(strings.TrimSpace(extractSenderEmail(seed)))
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(seed))
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return avatarPalette[int(h.Sum32())%len(avatarPalette)]
}

func (a *App) renderSenderAvatar(from string, size float32) {
	initials := senderInitials(from)
	seed := extractSenderEmail(from)
	if seed == "" {
		seed = from
	}
	bg := senderAvatarColor(seed)
	fontSize := size * 0.40
	if fontSize < 10 {
		fontSize = 10
	}
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Background(bg), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(initials).Style(s.FontSize(fontSize), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
	})
}

func (a *App) hasInspectorAIContent() bool {
	return a.inspectorLoading || a.inspectorResult != "" || a.inspectorError != "" ||
		len(a.inspectorContacts) > 0 || a.inspectorEvent != nil || a.inspectorDraft != "" || a.inspectorMove != nil
}

func (a *App) clearInspectorAI() {
	a.inspectorSeq++
	a.inspectorLoading = false
	a.inspectorResult = ""
	a.inspectorDraft = ""
	a.inspectorMove, a.inspectorMoveMsgID = nil, ""
	a.inspectorEvent = nil
	a.inspectorContacts = nil
	a.inspectorError = ""
	a.inspectorMode = ""
}

// --- Snooze ----------------------------------------------------------------------------------

type snoozePreset struct {
	ID    string
	Label string
	Until time.Time
}

func nextSnoozePresets(now time.Time, lang string) []snoozePreset {
	loc := now.Location()
	later := now.Add(3 * time.Hour)
	minRounded := ((later.Minute() + 29) / 30) * 30
	later = time.Date(later.Year(), later.Month(), later.Day(), later.Hour(), 0, 0, 0, loc).Add(time.Duration(minRounded) * time.Minute)

	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 8, 0, 0, 0, loc)

	daysUntilMon := (8 - int(now.Weekday())) % 7
	if daysUntilMon == 0 {
		daysUntilMon = 7
	}
	nextWeek := time.Date(now.Year(), now.Month(), now.Day()+daysUntilMon, 8, 0, 0, 0, loc)

	return []snoozePreset{
		{ID: "later", Label: trLang(lang, "Später heute (ca. "+later.Format("15:04")+")", "Later today (~"+later.Format("15:04")+")"), Until: later},
		{ID: "tomorrow", Label: trLang(lang, "Morgen früh (08:00)", "Tomorrow morning (8:00 AM)"), Until: tomorrow},
		{ID: "week", Label: trLang(lang, "Nächste Woche (Mo 08:00)", "Next week (Mon 8:00 AM)"), Until: nextWeek},
	}
}

func formatSnoozeWake(untilUnix int64, lang string) string {
	if untilUnix <= 0 {
		return ""
	}
	t := time.Unix(untilUnix, 0).Local()
	if lang == "en" {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("02.01. 15:04")
}

func (a *App) snoozeMail(ctx context.Context, msgID string, until time.Time) {
	if strings.TrimSpace(msgID) == "" {
		return
	}
	a.snoozeMailsBatch(ctx, []string{msgID}, until)
}

func (a *App) snoozeMailsBatch(ctx context.Context, ids []string, until time.Time) {
	if len(ids) == 0 || a.blockedReadOnly() {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	accID := a.selectedAccount
	lang := a.uiLang()
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var toastText string
	if until.IsZero() {
		toastText = a.tr("Zurückstellung aufgehoben", "Snooze cleared")
	} else {
		toastText = a.trf("Zurückgestellt bis %s", "Snoozed until %s", formatSnoozeWake(until.Unix(), lang))
	}
	neighbor := ""
	if len(ids) == 1 {
		neighbor = a.neighborAfterRemoval(ids[0])
	}
	// Each mail's snooze before, for Undo.
	prevUntil := make(map[string]int64, len(ids))
	for _, m := range a.messages {
		if idSet[m.ID] {
			prevUntil[m.ID] = m.SnoozedUntil
		}
	}
	if a.selectedMsg != nil && idSet[a.selectedMsg.ID] {
		if _, ok := prevUntil[a.selectedMsg.ID]; !ok {
			prevUntil[a.selectedMsg.ID] = a.selectedMsg.SnoozedUntil
		}
	}
	marker := a.beginUndoable(toastText)
	a.snoozeSeq++
	seq := a.snoozeSeq
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		succeeded := make([]string, 0, len(ids))
		var firstErr error
		for _, id := range ids {
			if serr := bc.SnoozeMessage(c, id, until); serr != nil {
				if firstErr == nil {
					firstErr = serr
				}
				continue
			}
			succeeded = append(succeeded, id)
		}
		if len(succeeded) == 0 && firstErr != nil {
			a.emitUpdate(func() {
				a.finishUndoable(marker, nil)
				a.toast(a.errText(firstErr), "error")
			})
			return
		}
		cnt, cerr := bc.CountSnoozed(c, accID)
		okSet := make(map[string]bool, len(succeeded))
		for _, id := range succeeded {
			okSet[id] = true
		}
		a.emitUpdate(func() {
			undoItems := make([]undoSnoozeItem, 0, len(succeeded))
			for _, id := range succeeded {
				undoItems = append(undoItems, undoSnoozeItem{ID: id, PrevUntil: prevUntil[id]})
			}
			var done *undoAction
			if len(undoItems) > 0 {
				done = &undoAction{Kind: "snooze", Label: toastText, CreatedAt: time.Now(), SnoozeItems: undoItems}
			}
			a.finishUndoable(marker, done)
			if cerr == nil && a.selectedAccount == accID && seq == a.snoozeSeq {
				a.snoozedCount = cnt
			}
			if a.selectedMsg != nil && okSet[a.selectedMsg.ID] {
				if until.IsZero() {
					a.selectedMsg.SnoozedUntil = 0
				} else {
					a.selectedMsg.SnoozedUntil = until.Unix()
				}
			}
			for i := range a.messages {
				if okSet[a.messages[i].ID] {
					if until.IsZero() {
						a.messages[i].SnoozedUntil = 0
					} else {
						a.messages[i].SnoozedUntil = until.Unix()
					}
				}
			}
			if len(a.checkedIDs) > 0 {
				for id := range okSet {
					delete(a.checkedIDs, id)
				}
			}
			if (!until.IsZero() && a.navID == "focus") || (until.IsZero() && a.navID == "snoozed") {
				if a.selectedID != "" && okSet[a.selectedID] {
					a.selectedID, a.selectedMsg = "", nil
					a.afterOpenMailRemoved(context.Background(), neighbor)
				}
			}
			if firstErr != nil {
				a.toast(a.tr("Teilweise zurückgestellt: ", "Partially snoozed: ")+a.errText(firstErr), "warning")
			} else {
				a.toast(toastText, "success")
			}
			a.refreshAfterAction(context.Background())
		})
	}()
}

func (a *App) renderSnoozeMenuContent(msgID string, snoozedUntil int64, closeFn func()) {
	a.renderSnoozeMenuForIDs([]string{msgID}, snoozedUntil > time.Now().Unix(), closeFn)
}

func (a *App) renderSnoozeMenuForIDs(ids []string, anySnoozed bool, closeFn func()) {
	ui.Column().Style(s.MinWidth(220), s.Padding(8), s.Gap(4), s.Background(s.Palette.Surface), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Text(a.tr("Später erinnern", "Snooze until")).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(2, 6))
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, p := range nextSnoozePresets(time.Now(), a.uiLang()) {
			pr := p
			ui.Button(pr.Label).Key("snz-p-"+pr.ID).Style(s.Width(s.Fill), s.Padding(4, 8)).OnClick(func() {
				defer a.notifyUI()
				if closeFn != nil {
					closeFn()
				}
				a.snoozeMailsBatch(context.Background(), ids, pr.Until)
			})
		}
		if anySnoozed {
			ui.Divider()
			ui.Button(a.tr("Zurückstellung aufheben", "Unsnooze")).Key("snz-clear").Style(s.Width(s.Fill), s.Padding(4, 8), s.TextColor(s.Palette.Accent)).OnClick(func() {
				defer a.notifyUI()
				if closeFn != nil {
					closeFn()
				}
				a.snoozeMailsBatch(context.Background(), ids, time.Time{})
			})
		}
	})
}

func (a *App) appendSnoozeMenuItems(menu *ui.Menu, ids []string, anySnoozed bool) {
	ctx := context.Background()
	for _, p := range nextSnoozePresets(time.Now(), a.uiLang()) {
		pr := p
		menu.Item(pr.Label).ID("snooze-" + pr.ID).OnClick(func() {
			defer a.notifyUI()
			a.snoozeMailsBatch(ctx, ids, pr.Until)
		})
	}
	if anySnoozed {
		menu.Separator()
		menu.Item(a.tr("Zurückstellung aufheben", "Unsnooze")).ID("snooze-clear").OnClick(func() {
			defer a.notifyUI()
			a.snoozeMailsBatch(ctx, ids, time.Time{})
		})
	}
}

// --- Inline Quick-Reply & Reader Privacy Pill & Waiting Banner -------------------------------

// handOffQuickReply opens the full reply editor with the quick reply's text. The quick reply is
// only emptied once the editor took it: a dirty compose asks first, and "Keep writing" there keeps
// the typed quick reply.
func (a *App) handOffQuickReply(msg *backend.MessageDetail) {
	if msg == nil {
		return
	}
	id := msg.ID
	a.openComposeReplyGuarded(msg, a.quickReply.body, func() {
		if a.quickReply.msgID == id {
			a.quickReply.body = ""
		}
	})
}

func (a *App) resetQuickReply(msgID string) {
	if a.quickReply.msgID == msgID {
		return
	}
	a.quickReply.aiSeq++
	a.quickReply.msgID = msgID
	a.quickReply.body = ""
	a.quickReply.sending = false
	a.quickReply.aiLoading = false
	a.quickReply.suggestions = nil
	a.quickReply.aiErr = ""
}

func (a *App) RunQuickReplySuggestions(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil || a.quickReply.aiLoading {
		return
	}
	a.resetQuickReply(msg.ID)
	if !a.cfg.Features.Assistant {
		a.quickReply.aiErr = a.tr("KI-Assistent ist in den Einstellungen deaktiviert.", "AI assistant is disabled in Settings.")
		return
	}
	if detailIsEncrypted(*msg) {
		a.quickReply.aiErr = a.tr(
			"Verschlüsselte Mails werden aus Datenschutzgründen nicht an die KI gesendet.",
			"Encrypted emails are not sent to AI for privacy.",
		)
		return
	}
	if !a.aiGate(a.agentBackend, func() { a.RunQuickReplySuggestions(ctx, msg) }) {
		return
	}
	a.quickReply.aiSeq++
	seq := a.quickReply.aiSeq
	a.quickReply.aiLoading = true
	a.quickReply.aiErr = ""
	a.quickReply.suggestions = nil

	aiBackend, model := a.agentBackend, a.agentModel
	lang := a.uiLang()
	req := ai.AnalyzeRequest{
		Backend:  aiBackend,
		Model:    model,
		Mode:     "quick_replies",
		Language: lang,
		PrimaryMessage: triage.MessageInput{
			ID:       msg.ID,
			Subject:  msg.Subject,
			From:     msg.From,
			To:       msg.To,
			Date:     msg.Date,
			BodyText: msg.BodyText,
		},
	}
	convSize := a.conversationSize(msg.ID)
	bc, _ := a.client()

	go func() {
		req.ThreadMessages = threadForAI(ctx, bc, msg.ID, convSize)
		c, cancel := context.WithTimeout(ctx, backend.AIRequestTimeout)
		defer cancel()
		var res ai.AnalyzeResponse
		var err error
		if bc != nil {
			res, err = bc.AIAnalyze(c, req)
		} else {
			cfg := config.Default()
			if a.opts.ConfigLoader != nil {
				if loaded, cerr := a.opts.ConfigLoader(); cerr == nil {
					cfg = loaded
				}
			}
			prov := ai.ProviderForBackend(cfg.AI, aiBackend)
			if model != "" {
				prov.Model = model
			}
			cfg.AI.Agent = prov
			res, err = ai.Analyze(c, cfg.AI, req)
		}
		a.emitUpdate(func() {
			if seq != a.quickReply.aiSeq || a.quickReply.msgID != msg.ID {
				return
			}
			a.quickReply.aiLoading = false
			if err != nil {
				a.quickReply.aiErr = a.errText(err)
				return
			}
			a.quickReply.suggestions = res.QuickReplies
			if len(res.QuickReplies) == 0 && strings.TrimSpace(res.Answer) != "" {
				a.quickReply.suggestions = []string{strings.TrimSpace(res.Answer)}
			}
		})
	}()
}

func (a *App) quickReplyComposeRequest(msg *backend.MessageDetail, bodyText string) backend.ComposeRequest {
	accID := a.defaultComposeAccountID(msg.AccountID)
	own := a.accountAllEmails(msg.AccountID)
	preferEmail := ""
	if from := emailAddrKey(msg.From); own[from] {
		preferEmail = from
	} else if alias := a.matchedRecipientAlias(msg.AccountID, msg.To, msg.CC); alias != "" {
		preferEmail = alias
	}
	choices := a.composeIdentityChoices()
	var identityID, fromEmail, fromName string
	for _, ch := range choices {
		if preferEmail != "" && (accID == "" || ch.AccountID == accID) && strings.EqualFold(ch.Email, preferEmail) {
			accID, identityID, fromEmail, fromName = ch.AccountID, ch.IdentityID, ch.Email, ch.Name
			break
		}
	}
	if fromEmail == "" {
		for _, ch := range choices {
			if accID == "" || ch.AccountID == accID {
				accID, identityID, fromEmail, fromName = ch.AccountID, ch.IdentityID, ch.Email, ch.Name
				break
			}
		}
	}
	subj := msg.Subject
	if low := strings.ToLower(subj); !strings.HasPrefix(low, "re:") && !strings.HasPrefix(low, "aw:") {
		subj = "Re: " + subj
	}
	sig, sigHTML, sigBelow := a.composeSignatureParts(accID, fromEmail)
	quote := a.replyQuote(msg)
	fullBody := appendAccountSignatureWithQuote(bodyText, sig, quote, sigBelow)
	fullHTML := buildComposeEditorInitialHTMLWithSig(bodyText, composeSignatureBlockHTMLFromParts(sig, sigHTML), sigBelow, "", "", nil, quote)
	return backend.ComposeRequest{
		AccountID:        accID,
		IdentityID:       identityID,
		FromEmail:        fromEmail,
		FromName:         fromName,
		ReplyToMessageID: msg.ID,
		ReplyType:        "reply",
		To:               splitEmailList(replyRecipient(msg, own)),
		Subject:          subj,
		Body:             fullBody,
		BodyHTML:         fullHTML,
		IsHTML:           true,
	}
}

func (a *App) SendQuickReply(ctx context.Context, msg *backend.MessageDetail) {
	if msg == nil || a.quickReply.sending || a.blockedReadOnly() {
		return
	}
	bodyText := strings.TrimSpace(a.quickReply.body)
	if bodyText == "" {
		return
	}
	// Never send a plaintext quick reply to an encrypted email: hand off to Compose with crypto controls.
	if detailIsEncrypted(*msg) {
		a.handOffQuickReply(msg)
		return
	}
	// If the user mentions an attachment, hand off to Compose so they can attach files before sending.
	if m := missingAttachmentKeywordRE.FindString(bodyText); m != "" {
		a.toast(a.trf("Anhang erwähnt („%s“) — im Antworten-Fenster kannst du Dateien anhängen.", "Attachment mentioned (“%s”) — attach files in the reply editor.", strings.TrimSpace(m)), "warning")
		a.handOffQuickReply(msg)
		return
	}
	req := a.quickReplyComposeRequest(msg, bodyText)
	if len(req.To) == 0 {
		a.toast(a.tr("Kein Empfänger ermittelt — bitte Antworten-Dialog nutzen.", "No recipient found — please open full Reply."), "warning")
		return
	}
	backup := composeDraftBackup{
		AccountID: req.AccountID,
		To:        strings.Join(req.To, ", "),
		Subject:   req.Subject,
		Body:      req.Body,
		BodyHTML:  req.BodyHTML,
		ReplyTo:   msg.ID,
		ReplyType: "reply",
	}
	a.quickReply.body = ""
	a.quickReply.suggestions = nil
	a.quickReply.aiErr = ""
	if delaySec := a.cfg.App.EffectiveUndoSendSeconds(); delaySec > 0 {
		a.enqueuePendingSend(req, backend.NewIdempotencyKey(), backup, delaySec)
		return
	}
	a.sendPreparedCompose(ctx, req, backend.NewIdempotencyKey(), "", "", false, "", "", "", "", 0, &backup)
}

func (a *App) renderInlineQuickReplyCard(msg *backend.MessageDetail) {
	if msg == nil || a.readOnly || a.isDraftsMessage(msg) {
		return
	}
	if a.quickReply.msgID != msg.ID {
		a.resetQuickReply(msg.ID)
	}
	c := ui.Current()

	phone := a.isPhone()
	own := a.accountAllEmails(msg.AccountID)
	target := shortSender(replyRecipient(msg, own))
	ui.Column().Key("qr-card").Style(s.Width(s.Fill), s.Padding(12), s.Radius(10), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(iconReply).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			ui.Text(a.tr("Schnellantwort an ", "Quick reply to ")+target).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			if a.cfg.Features.Assistant && !detailIsEncrypted(*msg) {
				aiLbl := a.tr("Vorschläge", "Suggestions")
				if a.quickReply.aiLoading {
					aiLbl = a.tr("Läuft…", "Thinking…")
				}
				aiBtn := softBtn("qr-ai-btn", iconSparkles, aiLbl, a.tr("3 kurze Antwortvorschläge per KI erzeugen", "Generate 3 quick reply suggestions with AI"))
				if phone {
					aiBtn.Style(s.MinHeight(40), s.Padding(8, 12))
				} else {
					aiBtn.Style(s.Padding(3, 9))
				}
				aiBtn.OnClick(func() {
					if !a.quickReply.aiLoading {
						a.RunQuickReplySuggestions(context.Background(), msg)
						a.notifyUI()
					}
				})
			}
			popBtn := ghostIconBtn("qr-pop-btn", iconExternal, a.tr("Im großen Antwort-Fenster öffnen", "Open full reply editor"), ghostNeutral, false, false)
			if phone {
				popBtn.Style(s.MinHeight(40), s.Padding(8, 12))
			}
			popBtn.OnClick(func() {
				a.handOffQuickReply(msg)
				a.notifyUI()
			})
		})

		if a.quickReply.aiErr != "" {
			ui.Text(a.quickReply.aiErr).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
		}
		if len(a.quickReply.suggestions) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
				for i, sug := range a.quickReply.suggestions {
					idx := i
					sText := sug
					chip := softBtn(fmt.Sprintf("qr-chip-%d", idx), nil, truncateText(sText, 64), sText)
					if phone {
						chip.Style(s.MinHeight(40), s.Padding(8, 12))
					} else {
						chip.Style(s.Padding(3, 9))
					}
					chip.OnClick(func() {
						a.quickReply.body = sText
						a.notifyUI()
					})
				}
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.End)).Children(func() {
			ph := a.tr("Kurze Antwort… (⌘↩)", "Quick reply… (⌘↩)")
			sendTip := a.tr("Schnellantwort senden (⌘↩)", "Send quick reply (⌘↩)")
			if phone {
				ph = a.tr("Kurze Antwort…", "Quick reply…")
				sendTip = a.tr("Schnellantwort senden", "Send quick reply")
			}
			qrSig := a.strSig(&a.quickReply.body)
			inp := a.textArea(&a.quickReply.body).
				Placeholder(ph).
				Lines(1, 5).Key("qr-input").
				Style(s.CaretWidth(2), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
			if !phone {
				inp.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
					if !a.quickReply.sending && strings.TrimSpace(a.quickReply.body) != "" {
						a.blurTextFocus(c)
						a.SendQuickReply(context.Background(), msg)
						a.notifyUI()
					}
				})
			}
			sendBtn := iconLabelBtn("qr-send-btn", iconSend, a.tr("Senden", "Send"), true, sendTip)
			if phone {
				sendBtn.Style(s.MinHeight(40), s.Padding(8, 14))
			}
			sendBtn.Disabled(func() bool {
				return a.quickReply.sending || strings.TrimSpace(qrSig.Get()) == ""
			})
			sendBtn.OnClick(func() {
				if !a.quickReply.sending && strings.TrimSpace(a.quickReply.body) != "" {
					a.blurTextFocus(c)
					a.SendQuickReply(context.Background(), msg)
					a.notifyUI()
				}
			})
		})
	})
}

func (a *App) renderReaderPrivacyPill(msg *backend.MessageDetail) {
	if msg == nil || a.readerBody.MsgID != msg.ID {
		return
	}
	px := a.readerBody.TrackingPixels
	blk := a.readerBody.BlockedImages
	if px <= 0 && blk <= 0 {
		return
	}

	var parts []string
	if px > 0 {
		if px == 1 {
			parts = append(parts, a.tr("1 Tracker blockiert", "1 tracker blocked"))
		} else {
			parts = append(parts, a.trf("%d Tracker blockiert", "%d trackers blocked", px))
		}
	}
	if blk > 0 {
		if blk == 1 {
			parts = append(parts, a.tr("1 externes Bild geschützt", "1 remote image blocked"))
		} else {
			parts = append(parts, a.trf("%d externe Bilder geschützt", "%d remote images blocked", blk))
		}
	}
	fg := s.Palette.Success
	bg := withAlpha(s.Palette.Success, 0.13)
	if px == 0 {
		fg = s.Palette.TextMuted
		bg = s.Palette.Surface
	}
	ui.Row().Key("rdr-privacy-pill").Style(s.Padding(2, 8), s.Radius(999), s.Background(bg), s.Gap(4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Icon(iconShieldChk).Style(s.Width(11), s.Height(11), s.TextColor(fg))
		ui.Text(strings.Join(parts, " · ")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(fg), s.SingleLine(true))
	})
}

func (a *App) renderWaitingFollowUpBanner(msg *backend.MessageDetail) {
	if msg == nil || !a.waitingReplyIDs[msg.ID] || a.readOnly {
		return
	}

	phone := a.isPhone()
	banner := ui.Row().Key("wait-followup-banner").Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(8), s.Background(withAlpha(s.Palette.Warning, 0.12)), s.BorderWidth(1), s.BorderColor(withAlpha(s.Palette.
		Warning, 0.40)), s.Gap(8), s.Align(s.Center), s.Wrap(phone))
	banner.Children(func() {
		ui.Icon(iconClock).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning), s.NoShrink(true))
		ui.Text(a.trf(
			"Wartet auf Antwort (gesendet %s) — noch keine Rückmeldung im Thread.",
			"Waiting for reply (sent %s) — no response in this thread yet.",
			formatRelTimeLang(msg.Date, a.uiLang()),
		)).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0))
		followBtn := iconLabelBtn("wait-followup-btn", iconReply, a.tr("Nachfassen", "Follow up"), false, a.tr("Freundliche Erinnerung im Antwort-Fenster öffnen", "Open gentle follow-up in reply editor"))
		if phone {
			followBtn.Style(s.MinHeight(40), s.Padding(8, 12))
		}
		followBtn.OnClick(func() {
			own := a.accountAllEmails(msg.AccountID)
			peer := shortSender(replyRecipient(msg, own))
			template := a.trf(
				"Hallo %s,\n\nkurze Rückfrage zu meiner Nachricht unten — konntest du schon einen Blick darauf werfen?\n\nViele Grüße",
				"Hi %s,\n\nJust following up on my note below — did you get a chance to take a look?\n\nBest regards",
				peer,
			)
			a.OpenComposeReply(msg, template)
		})
	})
}

// --- Subscriptions Manager Modal ---------------------------------------------------------------

func (a *App) OpenSubscriptionsModal(ctx context.Context) {
	if !a.engineReady {
		return
	}
	a.subs.open = true
	a.subs.loading = true
	a.subs.err = ""
	a.subs.archivingSender = ""
	a.subs.seq++
	seq := a.subs.seq
	accID := a.selectedAccount
	bc, err := a.client()
	if err != nil {
		a.subs.loading = false
		a.subs.err = a.errText(err)
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		items, lerr := bc.ListSubscriptions(c, accID)
		a.emitUpdate(func() {
			if seq != a.subs.seq {
				return
			}
			a.subs.loading = false
			if lerr != nil {
				a.subs.err = a.errText(lerr)
				return
			}
			a.subs.items = items
		})
	}()
}

func (a *App) renderSubscriptionsModal() {
	phone := a.isPhone()
	a.modal(&a.subs.open, func() {
		// TODO(mygo 1.0): .Width(a.modalW(660)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(560)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Key("subs-modal").Style(s.Width(a.modalW(660)), s.MaxHeight(a.modalH(560)), s.Padding(18), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(10)).Children(func() {
			a.modalHeader("subs-close", iconMailOpen,
				a.tr("Abos & Newsletter aufräumen", "Subscriptions & Newsletter Cleanup"),
				a.tr("Absender in deinem Postfach mit aktivem List-Unsubscribe-Header.", "Senders in your mailbox with a List-Unsubscribe header."),
				func() {
					refBtn := iconBtn("subs-refresh", iconRefresh, a.tr("Aktualisieren", "Refresh"), s.Color{}, false)
					if phone {
						refBtn.Style(s.MinHeight(40), s.Padding(8, 10))
					}
					refBtn.OnClick(func() {
						if !a.subs.loading {
							a.OpenSubscriptionsModal(context.Background())
							a.notifyUI()
						}
					})
				}, func() {
					a.subs.open = false
					a.notifyUI()
				})
			ui.Divider()

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.subs.loading {
				ui.Row().Style(s.Width(s.Fill), s.Padding(24), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
					ui.Spinner()
					ui.Text(a.tr("Durchsuche Newsletter-Header…", "Scanning newsletter headers…")).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
				})
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.subs.err != "" {
				ui.Text(a.subs.err).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(a.subs.items) == 0 {
				ui.Column().Style(s.Width(s.Fill), s.Padding(24), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
					ui.Text(a.tr("Keine offenen Newsletter-Abos gefunden", "No active newsletter subscriptions found")).Style(s.FontSize(13), s.FontWeight(s.Bold))
					ui.Text(a.tr("Nur geladene Mails außerhalb von Archiv & Papierkorb werden berücksichtigt.", "Only downloaded messages outside Archive & Trash are counted.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
				return
			}

			ui.ScrollView().Key("subs-scroll").TrackScroll(a.scrollState("subs-scroll")).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(120)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, sub := range a.subs.items {
						item := sub
						name := strings.TrimSpace(item.SenderName)
						if name == "" {
							name = item.SenderEmail
						}
						rowKey := item.AccountID + "-" + item.SenderEmail
						meta := fmt.Sprintf("%s · %s", item.SenderEmail, a.trf("%d Mails (%d ungelesen)", "%d emails (%d unread)", item.Count, item.UnreadCount))
						renderHeader := func() {
							a.renderSenderAvatar(name+" <"+item.SenderEmail+">", 30)
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									ui.Text(name).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.SingleLine(true), s.MinWidth(0))
									if item.OneClick {
										miniTag("One-Click", s.Palette.Success, withAlpha(s.Palette.Success, 0.14))
									}
								})
								ui.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0))
							})
						}
						renderActions := func() {
							unsubBtn := ui.Button(a.tr("Abmelden", "Unsubscribe")).Key("sub-unsub-" + rowKey)
							if phone {
								unsubBtn.Style(s.MinHeight(40), s.Padding(8, 12))
							} else {
								unsubBtn.Style(s.Padding(4, 10))
							}
							unsubBtn.OnClick(func() {
								accID := item.AccountID
								if accID == "" {
									accID = a.selectedAccount
								}
								a.executeUnsubscribeTarget(context.Background(), accID, item.UnsubscribeHTTPS, item.UnsubscribeMailto, item.OneClick)
							})
							if !a.readOnly && len(item.MessageIDs) > 0 {
								archBtn := ui.Button(a.trf("Archiv (%d)", "Archive (%d)", len(item.MessageIDs))).Key("sub-arch-" + rowKey)
								if phone {
									archBtn.Style(s.MinHeight(40), s.Padding(8, 12))
								} else {
									archBtn.Style(s.Padding(4, 10))
								}
								if a.subs.archivingSender != "" {
									archBtn.Disabled(true)
								}
								archBtn.OnClick(func() {
									if a.subs.archivingSender == "" {
										a.archiveSubscription(context.Background(), item)
										a.notifyUI()
									}
								})
							}
						}
						if phone {
							ui.Column().Key("sub-row-"+rowKey).Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8)).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(renderHeader)
								ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(renderActions)
							})
						} else {
							ui.Row().Key("sub-row-"+rowKey).Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(10), s.Align(s.Center)).Children(func() {
								renderHeader()
								renderActions()
							})
						}
					}
				})
			})
		})
	})
}

func (a *App) archiveSubscription(ctx context.Context, item backend.SubscriptionSummary) {
	if a.subs.archivingSender != "" || len(item.MessageIDs) == 0 || a.blockedReadOnly() {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	items := make([]backend.BatchActionItem, 0, len(item.MessageIDs))
	for _, id := range item.MessageIDs {
		if strings.TrimSpace(id) != "" {
			items = append(items, backend.BatchActionItem{ID: id})
		}
	}
	if len(items) == 0 {
		return
	}
	archKey := item.AccountID + "\x00" + item.SenderEmail
	a.subs.archivingSender = archKey
	accID := item.AccountID
	senderEmail := item.SenderEmail
	seq := a.subs.seq
	go func() {
		c, cancel := context.WithTimeout(ctx, max(20*time.Second, time.Duration(len(items))*2*time.Second))
		defer cancel()
		res, err := bc.BatchMessageActions(c, backend.BatchActionsRequest{
			Items:  items,
			Action: backend.MessageActionsRequest{Archive: true},
		})
		a.emitUpdate(func() {
			if a.subs.seq == seq {
				a.subs.archivingSender = ""
			}
			if err != nil {
				a.toast(a.errText(err), "error")
				return
			}
			if !res.OK || res.Failed > 0 {
				msg := res.FirstError
				if msg == "" {
					msg = a.tr("Einige Nachrichten konnten nicht archiviert werden", "Some messages could not be archived")
				}
				a.toast(msg, "error")
				if a.subs.open {
					a.OpenSubscriptionsModal(context.Background())
				}
				return
			}
			if a.subs.seq == seq {
				var next []backend.SubscriptionSummary
				for _, cur := range a.subs.items {
					if cur.AccountID == accID && cur.SenderEmail == senderEmail {
						continue
					}
					next = append(next, cur)
				}
				a.subs.items = next
			}
			a.toast(a.tr("Newsletter archiviert", "Newsletter archived"), "success")
			a.startMessageLoad(context.Background())
			a.refreshFoldersBackground(context.Background())
		})
	}()
}

func (a *App) setMailListFilter(mode int) {
	if a.mailListFilter == mode {
		return
	}
	a.mailListFilter = mode
	a.lastCheckedIndex = -1
	a.mailList.anchor.reset(&a.mailList.scroll)
	a.widgets.phoneListAnchor.reset(&a.widgets.phoneListScroll)
	if len(a.checkedIDs) > 0 {
		visibleSet := make(map[string]bool)
		for _, origIdx := range a.visibleMessageIndices() {
			visibleSet[a.messages[origIdx].ID] = true
		}
		for id := range a.checkedIDs {
			if !visibleSet[id] {
				delete(a.checkedIDs, id)
			}
		}
	}
	a.mailList.selected = -1
	if a.selectedID != "" {
		for vi, origIdx := range a.visibleMessageIndices() {
			if a.messages[origIdx].ID == a.selectedID {
				a.mailList.selected = vi
				break
			}
		}
	}
	a.phone.list.Selected = nil
	// The engine filters the whole view; until it answers, the rows on screen are filtered here.
	a.startMessageLoad(context.Background())
}

func (a *App) visibleMessageIndices() []int {
	if len(a.messages) == 0 {
		return nil
	}
	if a.mailListFilter == 0 {
		out := make([]int, len(a.messages))
		for i := range a.messages {
			out[i] = i
		}
		return out
	}
	out := make([]int, 0, len(a.messages))
	for i, m := range a.messages {
		switch a.mailListFilter {
		case 1: // Unread
			if m.Unread || (a.selectedID != "" && m.ID == a.selectedID) {
				out = append(out, i)
			}
		case 2: // Starred
			if m.Flagged {
				out = append(out, i)
			}
		case 3: // Attachments
			if m.HasAttachments {
				out = append(out, i)
			}
		default:
			out = append(out, i)
		}
	}
	return out
}
