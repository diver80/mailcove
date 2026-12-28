package nativeui

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

func (a *App) OpenComposeReply(msg *backend.MessageDetail, body string) {
	a.openComposeReplyGuarded(msg, body, nil)
}

func (a *App) openComposeReplyGuarded(msg *backend.MessageDetail, body string, onOpened func()) bool {
	if msg == nil {
		return false
	}
	msgCopy := *msg
	return a.guardComposeOpen(func() {
		a.openComposeReplyImpl(&msgCopy, body)
		if onOpened != nil {
			onOpened()
		}
		a.tellBCCLeft()
	})
}

// tellBCCLeft says which "always BCC" addresses an encrypted reply leaves out.
func (a *App) tellBCCLeft() {
	if a.composeBCCLeft != "" {
		a.toast(a.trf("Verschlüsselte Antwort: kein BCC an %s, denn dafür fehlt der Schlüssel.", "Encrypted reply: no BCC to %s, there is no key for it.", a.composeBCCLeft), "info")
	}
}

func (a *App) openComposeReplyImpl(msg *backend.MessageDetail, body string) {
	a.initComposeCommon(msg.AccountID)
	srcCopy := *msg
	a.composeSourceMsg = &srcCopy
	a.resetComposeAIState()
	own := a.accountAllEmails(msg.AccountID)
	if from := emailAddrKey(msg.From); own[from] {
		// Own sent mail: answer from the identity it was sent with.
		a.selectComposeIdentity(msg.AccountID, from)
	} else if alias := a.matchedRecipientAlias(msg.AccountID, msg.To, msg.CC); alias != "" {
		a.selectComposeIdentity(msg.AccountID, alias)
	}
	a.composeReplyTo = msg.ID
	a.composeReplyType = "reply"
	a.composeTo = replyRecipient(msg, own)
	a.composeCC = ""
	a.composeBCC = a.accountAlwaysBCC(a.composeAccountID)
	subj := msg.Subject
	if low := strings.ToLower(subj); !strings.HasPrefix(low, "re:") && !strings.HasPrefix(low, "aw:") {
		subj = "Re: " + subj
	}
	a.composeSubject = subj
	sig, sigHTML, sigBelow := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
	quote := a.replyQuote(msg)
	a.composeBody = appendAccountSignatureWithQuote(body, sig, quote, sigBelow)
	a.composeBodyHTML = buildComposeEditorInitialHTMLWithSig(body, composeSignatureBlockHTMLFromParts(sig, sigHTML), sigBelow, "", "", nil, quote)
	a.composeEditorGen++
	a.composeReplyEncrypted = msg.Security.Encrypted
	a.composeHasDecrypted = msg.Security.Encrypted && quote != ""
	a.refreshReplyAutoEncrypt(msg.Security.Encrypted, msg.Security.PGP)
	a.composeBaseline = a.composeSnapshot()
}

// refreshReplyAutoEncrypt checks whether all current To/CC recipients have a known encryption key
// and sets composeEncrypt accordingly when replying to an encrypted email.
func (a *App) refreshReplyAutoEncrypt(encrypted, isPGP bool) {
	a.composeEncrypt = false
	a.composeBCC, a.composeBCCLeft = a.accountAlwaysBCC(a.composeAccountID), ""
	if !encrypted || a.opts.Direct == nil {
		return
	}
	rcpts := append(splitEmailList(a.composeTo), splitEmailList(a.composeCC)...)
	if len(rcpts) == 0 {
		return
	}
	known := map[string]bool{}
	if isPGP {
		a.composeCryptoTech = 2
		for _, pk := range a.opts.Direct.ListPGPContacts() {
			if em := strings.ToLower(strings.TrimSpace(pk.Email)); em != "" {
				known[em] = true
			}
			for _, em := range pk.Emails {
				known[strings.ToLower(strings.TrimSpace(em))] = true
			}
		}
		for _, pk := range a.opts.Direct.ListPGPIdentities() {
			if em := strings.ToLower(strings.TrimSpace(pk.Email)); em != "" {
				known[em] = true
			}
		}
	} else {
		for _, ci := range a.opts.Direct.ListSMIMEContacts() {
			if em := strings.ToLower(strings.TrimSpace(ci.Email)); em != "" {
				known[em] = true
			}
			for _, em := range ci.Emails {
				known[strings.ToLower(strings.TrimSpace(em))] = true
			}
		}
		for _, ci := range a.opts.Direct.ListSMIMEIdentities() {
			if ci.Previous {
				continue // only reads older mail
			}
			if em := strings.ToLower(strings.TrimSpace(ci.Email)); em != "" {
				known[em] = true
			}
		}
	}
	for _, r := range rcpts {
		if !known[emailAddrKey(r)] {
			return
		}
	}
	a.composeEncrypt = true
	// An "always BCC" address without a key would stop the encrypted answer from being sent.
	var kept, left []string
	for _, r := range splitEmailList(a.composeBCC) {
		if known[emailAddrKey(r)] {
			kept = append(kept, r)
		} else {
			left = append(left, r)
		}
	}
	a.composeBCC, a.composeBCCLeft = strings.Join(kept, ", "), strings.Join(left, ", ")
}

// maxQuoteRunes bounds the quoted original in a reply.
const maxQuoteRunes = 20000

// replyQuote is the original mail quoted below a reply ("Am … schrieb …:" and "> " lines).
// An encrypted mail is quoted once it is decrypted (replying is the user's own action); sending
// that reply unencrypted asks first (checkComposePlainDecrypted).
func (a *App) replyQuote(msg *backend.MessageDetail) string {
	if msg.Security.Encrypted && msg.Security.Decryption != "success" {
		return ""
	}
	text := msg.BodyText
	if strings.TrimSpace(text) == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		text, _ = htmlMailMarkdown(msg.BodyHtml)
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	if r := []rune(text); len(r) > maxQuoteRunes {
		text = string(r[:maxQuoteRunes]) + "\n[…]"
	}
	var b strings.Builder
	b.WriteString("\n\n")
	b.WriteString(a.trf("Am %s schrieb %s:", "On %s, %s wrote:", formatDateTimeLang(msg.Date, a.uiLang()), msg.From))
	b.WriteString("\n")
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, ">") {
			b.WriteString(">" + line + "\n")
		} else if line == "" {
			b.WriteString(">\n")
		} else {
			b.WriteString("> " + line + "\n")
		}
	}
	return b.String()
}

// replyRecipient is where a reply goes: the Reply-To address when the mail names one (mailing
// lists, shops, helpdesks), else its sender. A mail the user sent himself (From is one of own,
// e.g. in Sent) is answered to its recipients, as other mail clients do, not to the user.
func replyRecipient(msg *backend.MessageDetail, own map[string]bool) string {
	if rt := strings.TrimSpace(msg.Headers["reply-to"]); rt != "" {
		if list := splitEmailList(rt); len(list) > 0 && len(withoutOwnAddresses(list, own)) > 0 {
			return strings.Join(list, ", ")
		}
	}
	if own[emailAddrKey(msg.From)] {
		if to := withoutOwnAddresses(msg.To, own); len(to) > 0 {
			return strings.Join(to, ", ")
		}
	}
	return msg.From
}

// emailAddrKey is the lower-case address of "Name <addr>" or a bare address.
func emailAddrKey(raw string) string {
	if addr, err := mail.ParseAddress(raw); err == nil {
		return strings.ToLower(strings.TrimSpace(addr.Address))
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// withoutOwnAddresses drops the user's own addresses (and empty entries) from list.
func withoutOwnAddresses(list []string, own map[string]bool) []string {
	var out []string
	for _, raw := range list {
		if raw = strings.TrimSpace(raw); raw != "" && !own[emailAddrKey(raw)] {
			out = append(out, raw)
		}
	}
	return out
}

func (a *App) OpenComposeReplyAll(msg *backend.MessageDetail, body string) {
	if msg == nil {
		return
	}
	msgCopy := *msg
	a.guardComposeOpen(func() {
		a.openComposeReplyImpl(&msgCopy, body)
		a.composeReplyType = "replyAll"

		seen := a.accountAllEmails(msgCopy.AccountID)
		for em := range a.accountAllEmails(a.composeAccountID) {
			seen[em] = true
		}
		extractAddr := emailAddrKey
		if fromAddr := extractAddr(msgCopy.From); fromAddr != "" {
			seen[fromAddr] = true
		}
		// Who the reply already goes to (sender, Reply-To or – for own mail – the original To).
		for _, raw := range splitEmailList(a.composeTo) {
			if k := extractAddr(raw); k != "" {
				seen[k] = true
			}
		}
		var cc []string
		addCC := func(list []string) {
			for _, raw := range list {
				raw = strings.TrimSpace(raw)
				if raw == "" {
					continue
				}
				key := extractAddr(raw)
				if key == "" || seen[key] {
					continue
				}
				seen[key] = true
				cc = append(cc, raw)
			}
		}
		addCC(msgCopy.To)
		addCC(msgCopy.CC)
		a.composeCC = strings.Join(cc, ", ")
		if msgCopy.Security.Encrypted {
			a.refreshReplyAutoEncrypt(true, msgCopy.Security.PGP)
		}
		a.tellBCCLeft()
		a.composeBaseline = a.composeSnapshot()
	})
}

func (a *App) OpenComposeForward(msg *backend.MessageDetail) {
	if msg == nil {
		return
	}
	msgCopy := *msg
	a.withPictures(&msgCopy, func() {
		a.guardComposeOpen(func() {
			a.openComposeForwardImpl(&msgCopy)
		})
	})
	a.notifyUI()
}

func (a *App) openComposeForwardImpl(msg *backend.MessageDetail) {
	a.initComposeCommon(msg.AccountID)
	srcCopy := *msg
	a.composeSourceMsg = &srcCopy
	a.resetComposeAIState()
	if alias := a.matchedRecipientAlias(msg.AccountID, msg.To, msg.CC); alias != "" {
		a.selectComposeIdentity(msg.AccountID, alias)
	}
	a.composeReplyTo = msg.ID
	a.composeReplyType = "forward"
	a.composeTo = ""
	a.composeCC = ""
	a.composeBCC = a.accountAlwaysBCC(a.composeAccountID)
	subj := msg.Subject
	low := strings.ToLower(subj)
	if !strings.HasPrefix(low, "fwd:") && !strings.HasPrefix(low, "wg:") {
		subj = "Fwd: " + subj
	}
	a.composeSubject = subj
	dateStr := formatDateTimeLang(msg.Date, a.uiLang())
	sep := fmt.Sprintf("---------- %s ----------", a.tr("Weitergeleitete Nachricht", "Forwarded message"))
	toLine := ""
	if len(msg.To) > 0 {
		toLine = fmt.Sprintf("\n%s %s", a.tr("An:", "To:"), strings.Join(msg.To, ", "))
	}
	fwdBodyText := strings.TrimSpace(msg.BodyText)
	if fwdBodyText == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		md, _ := htmlMailMarkdown(msg.BodyHtml)
		fwdBodyText = strings.TrimSpace(md)
	}
	decryptedOK := !msg.Security.Encrypted || msg.Security.Decryption == "success"
	if !decryptedOK {
		fwdBodyText = ""
	}
	a.composeHasDecrypted = msg.Security.Encrypted && decryptedOK && (fwdBodyText != "" || len(msg.Attachments) > 0 || msg.HasICS)
	inviteMeta := ""
	if decryptedOK && msg.HasICS && msg.ICSInvite != nil {
		if when := formatInviteWhenLang(msg.ICSInvite.AllDay, msg.ICSInvite.Start, msg.ICSInvite.End, a.uiLang()); when != "" {
			inviteMeta += fmt.Sprintf("\n%s %s", a.tr("Termin:", "When:"), when)
		}
		if inv := msg.ICSInvite; inv.RecurrenceRule != "" && inv.RecurrenceID == "" {
			st, _ := parseEventTime(inv.Start)
			if rec := recurrenceSummary(inv.RecurrenceRule, st.Local(), a.uiLang()); rec != "" {
				inviteMeta += fmt.Sprintf("\n%s %s", a.tr("Wiederholung:", "Repeats:"), rec)
			}
		}
		if loc := strings.TrimSpace(msg.ICSInvite.Location); loc != "" {
			inviteMeta += fmt.Sprintf("\n%s %s", a.tr("Ort:", "Location:"), loc)
		}
	}
	header := fmt.Sprintf("\n\n%s\n%s %s%s\n%s %s\n%s %s%s\n\n%s",
		sep,
		a.tr("Von:", "From:"), msg.From,
		toLine,
		a.tr("Datum:", "Date:"), dateStr,
		a.tr("Betreff:", "Subject:"), msg.Subject,
		inviteMeta,
		fwdBodyText,
	)
	sigPlain, sigCustomHTML, sigBelow := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
	sig := stripSignatureDelim(sigPlain)
	if sig != "" {
		a.composeBody = "\n\n-- \n" + sig + header
	} else {
		a.composeBody = header
	}
	sigBlock := composeSignatureBlockHTMLFromParts(sigPlain, sigCustomHTML)
	// Preserve original attachments (including inline text/calendar invitations) when forwarding.
	if decryptedOK {
		hasICSAtt := false
		for _, att := range msg.Attachments {
			if strings.EqualFold(att.ContentType, "text/calendar") || strings.HasSuffix(strings.ToLower(att.Name), ".ics") {
				hasICSAtt = true
			}
			a.composeSourceAttachments = append(a.composeSourceAttachments, backend.SourceAttachment{
				MessageID: msg.ID,
				PartName:  att.PartName,
				Name:      att.Name,
			})
		}
		if msg.HasICS && !hasICSAtt {
			a.composeSourceAttachments = append(a.composeSourceAttachments, backend.SourceAttachment{
				MessageID: msg.ID,
				PartName:  "ics",
				Name:      "invite.ics",
			})
		}
	}
	// Preserve original HTML formatting as multipart/alternative unless the source mail was encrypted.
	if strings.TrimSpace(msg.BodyHtml) != "" && !msg.Security.Encrypted {
		a.composeForwardHTML = msg.BodyHtml
		a.composeForwardMsgID = msg.ID
		a.composeForwardFrom = msg.From
		a.composeForwardDate = dateStr
		a.composeForwardSubj = msg.Subject
		a.composeForwardSep = sep
		a.composeKeepHTML = true
		blockRemote := !a.readerRemoteImagesAllowedForMsg(msg)
		fwdMeta := fmt.Sprintf("%s\n%s %s%s\n%s %s\n%s %s%s", sep, a.tr("Von:", "From:"), msg.From, toLine, a.tr("Datum:", "Date:"), dateStr, a.tr("Betreff:", "Subject:"), msg.Subject, inviteMeta)
		// Those withPictures fetched are in the editor before anyone can type.
		imgs, loaded := a.loadedPictures(msg.ID)
		a.composeBodyHTML = buildComposeEditorInitialHTMLWithSigOpts("", sigBlock, sigBelow, fwdMeta, msg.BodyHtml, imgs, "", blockRemote)
		a.composeEditorGen++
		a.composeBaseline = a.composeSnapshot()
		a.composePicsMissing = ""
		if hasEmbeddedPictures(msg.BodyHtml) && !loaded {
			a.composePicsMissing = msg.ID
			a.loadInlineImagesForCompose(msg.ID, msg.BodyHtml, fwdMeta, sigBlock, sigBelow, blockRemote, a.composeEditorGen)
		}
		return
	} else {
		a.composeBodyHTML = buildComposeEditorInitialHTMLWithSig("", sigBlock, sigBelow, "", "", nil, header)
	}
	a.composeEditorGen++
	a.composeBaseline = a.composeSnapshot()
}

func (a *App) loadInlineImagesForCompose(msgID, rawHTML, fwdMeta, sigBlock string, sigBelow, blockRemote bool, gen int) {
	dc := a.opts.Direct
	if dc == nil || msgID == "" || strings.TrimSpace(rawHTML) == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		imgs, err := a.composePictures(c, dc, msgID)
		if err != nil {
			a.emitUpdate(func() {
				if a.composeOpen && a.composeEditorGen == gen && a.composePicsMissing == msgID {
					a.toast(a.tr("Die Bilder der Mail lassen sich gerade nicht laden: ", "The pictures of the mail cannot be loaded just now: ")+a.errText(err), "error")
				}
			})
			return
		}
		if len(imgs) == 0 {
			a.emitUpdate(func() {
				if a.composePicsMissing == msgID {
					a.composePicsMissing = "" // the mail has none after all
				}
			})
			return
		}
		var updatedHTML string
		if fwdMeta != "" {
			updatedHTML = buildComposeEditorInitialHTMLWithSigOpts("", sigBlock, sigBelow, fwdMeta, rawHTML, imgs, "", blockRemote)
		} else {
			updatedHTML = SanitizeEmailHTML(rawHTML, imgs, blockRemote)
		}
		a.emitUpdate(func() {
			if !a.composeOpen || a.composeEditorGen != gen || a.composeEditorDirty {
				return
			}
			if a.composePicsMissing == msgID {
				a.composePicsMissing = ""
			}
			a.syncComposeMarkdownSession() // the opener's text first, then keep it
			// A draft in Markdown mode whose text is still the draft's own: made again from the
			// HTML with its images, so they become ![…](inline:N) references and go out.
			userHTML, _ := splitComposeEditorHTML(a.composeBodyHTML)
			redo := a.composeMD && fwdMeta == "" && a.composeBody == editorHTMLToComposeMarkdown(userHTML)
			a.composeBodyHTML = updatedHTML
			a.composeEditorGen++
			if a.composeMD && !redo {
				// Only the forwarded tail gained its images: keep the Markdown typed meanwhile.
				a.markComposeMarkdownSynced()
			}
		})
	}()
}

func lastRecipientToken(raw string) string {
	inQuotes := false
	lastComma := -1
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '"':
			inQuotes = !inQuotes
		case '\\':
			i++
		case ',':
			if !inQuotes {
				lastComma = i
			}
		}
	}
	if lastComma >= 0 {
		return strings.TrimSpace(raw[lastComma+1:])
	}
	return strings.TrimSpace(raw)
}

func (a *App) addComposeAttachment(rawPath string) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return
	}
	for _, existing := range a.composeAttachments {
		if existing == p {
			a.composeAttachInput = ""
			return
		}
	}
	a.composeAttachments = append(a.composeAttachments, p)
	a.composeAttachInput = ""
}

func (a *App) removeComposeAttachment(idx int) {
	if idx < 0 || idx >= len(a.composeAttachments) {
		return
	}
	a.composeAttachments = append(a.composeAttachments[:idx], a.composeAttachments[idx+1:]...)
}

func (a *App) removeComposeSourceAttachment(idx int) {
	if idx < 0 || idx >= len(a.composeSourceAttachments) {
		return
	}
	a.composeSourceAttachments = append(a.composeSourceAttachments[:idx], a.composeSourceAttachments[idx+1:]...)
}

// composeSecuritySuffix names security flags on a sent mail: " (signiert, verschlüsselt)".
func (a *App) composeSecuritySuffix(sec *backend.ComposeSecurity) string {
	if sec == nil {
		return ""
	}
	var parts []string
	if sec.Signed {
		parts = append(parts, a.tr("signiert", "signed"))
	}
	if sec.Encrypted {
		parts = append(parts, a.tr("verschlüsselt", "encrypted"))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
