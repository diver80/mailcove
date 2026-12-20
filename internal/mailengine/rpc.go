package mailengine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
	"github.com/diver80/mailcove/internal/triage"
)

// Call implements bridge.RPCClient so bridge.Server can serve every OmaThunder endpoint
// directly from the in-process IMAP/SMTP + SQLite + iCal + Google Calendar engine.
func (e *Engine) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	switch method {
	case "accounts.list":
		return e.rpcAccountsList(ctx)
	case "folders.list":
		return e.rpcFoldersList(ctx, params)
	case "folders.create":
		var p struct {
			AccountID string `json:"accountId"`
			Name      string `json:"name"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := e.CreateFolder(ctx, p.AccountID, p.Name); err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "folders.rename":
		var p struct {
			AccountID string `json:"accountId"`
			FolderID  string `json:"folderId"`
			NewName   string `json:"newName"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := e.RenameFolder(ctx, p.AccountID, p.FolderID, p.NewName); err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "folders.delete":
		var p struct {
			AccountID string `json:"accountId"`
			FolderID  string `json:"folderId"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := e.DeleteFolder(ctx, p.AccountID, p.FolderID); err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "outbox.list":
		items, err := e.ListOutbox(ctx)
		if err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"items": items})
	case "outbox.flush":
		sent, rem := e.FlushOutboxNow(ctx)
		return marshalJSON(map[string]any{"ok": true, "sent": sent, "remaining": rem})
	case "outbox.delete":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := e.DeleteOutbox(ctx, p.ID); err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "outbox.sendNow", "outbox.toDrafts":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		var err error
		if method == "outbox.sendNow" {
			err = e.SendOutboxNow(ctx, p.ID)
		} else {
			err = e.UnscheduleOutbox(ctx, p.ID)
		}
		if err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "compose.queueOutbox":
		var req backend.ComposeRequest
		if err := decodeParams(params, &req); err != nil {
			return nil, err
		}
		obID, err := e.QueueComposeOutbox(ctx, req)
		if err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true, "queued": true, "outboxId": obID})
	case "messages.list":
		return e.rpcMessagesList(ctx, params)
	case "messages.get":
		return e.rpcMessagesGet(ctx, params)
	case "messages.thread":
		return e.rpcMessagesThread(ctx, params)
	case "messages.conversation":
		return e.rpcMessagesConversation(ctx, params)
	case "messages.actions":
		return e.rpcMessagesActions(ctx, params)
	case "messages.batchActions":
		return e.rpcMessagesBatchActions(ctx, params)
	case "messages.markAllRead":
		return e.rpcMessagesMarkAllRead(ctx, params)
	case "messages.searchServer":
		return e.rpcMessagesSearchServer(ctx, params)
	case "messages.undoMove":
		return e.rpcMessagesUndoMove(ctx, params)
	case "messages.snooze":
		return e.rpcMessagesSnooze(ctx, params)
	case "messages.wakeSnoozed":
		return e.rpcMessagesWakeSnoozed(ctx)
	case "messages.snoozedCount":
		return e.rpcMessagesSnoozedCount(ctx, params)
	case "messages.waitingReply":
		return e.rpcMessagesWaitingReply(ctx, params)
	case "messages.subscriptions":
		return e.rpcMessagesSubscriptions(ctx, params)
	case "compose.draft":
		return e.rpcComposeDraft(ctx, params)
	case "compose.send":
		return e.rpcComposeSend(ctx, params)
	case "compose.discardDraft":
		return e.rpcComposeDiscardDraft(ctx, params)
	case "calendar.list":
		return e.rpcCalendarList(ctx)
	case "calendar.events":
		return e.rpcCalendarEvents(ctx, params)
	case "calendar.create":
		return e.rpcCalendarCreate(ctx, params)
	case "calendar.update":
		return e.rpcCalendarUpdate(ctx, params)
	case "calendar.delete":
		return e.rpcCalendarDelete(ctx, params)
	case "contacts.search":
		return e.rpcContactsSearch(ctx, params)
	case "contacts.upsert":
		return e.rpcContactsUpsert(ctx, params)
	case "filters.list":
		return e.rpcFiltersList(ctx, params)
	case "filters.upsert":
		return e.rpcFiltersUpsert(ctx, params)
	case "filters.run":
		return e.rpcFiltersRun(ctx, params)
	default:
		return nil, fmt.Errorf("unknown rpc method: %s", method)
	}
}

func decodeParams(params any, out any) error {
	if params == nil {
		return nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func marshalJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	return json.RawMessage(b), err
}

func (e *Engine) rpcAccountsList(_ context.Context) (json.RawMessage, error) {
	cfg := e.loadConfig()
	accounts := make([]backend.Account, 0, len(cfg.Direct.Accounts))
	// Paused accounts (Enabled=false) stay listed: syncing stops, their cached mails stay visible.
	for _, a := range cfg.Direct.Accounts {
		ids := []backend.AccountIdentity{{
			ID:    a.ID + "-id",
			Email: a.Email,
			Name:  a.DisplayName,
		}}
		for i, al := range a.Aliases {
			name := al.DisplayName
			if name == "" {
				name = a.DisplayName
			}
			ids = append(ids, backend.AccountIdentity{
				ID:    fmt.Sprintf("%s-alias-%d", a.ID, i),
				Email: al.Email,
				Name:  name,
			})
		}
		accounts = append(accounts, backend.Account{
			ID:         a.ID,
			Name:       a.Name,
			Type:       "imap",
			Identities: ids,
		})
	}
	return marshalJSON(map[string]any{"accounts": accounts})
}

func (e *Engine) rpcFoldersList(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	cfg := e.loadConfig()
	accNames := map[string]string{}
	for _, a := range cfg.Direct.Accounts {
		accNames[a.ID] = a.Name
	}
	stored, err := e.store.ListFolders(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Folder, 0, len(stored))
	for _, f := range stored {
		out = append(out, backend.Folder{
			ID:          f.ID,
			AccountID:   f.AccountID,
			AccountName: accNames[f.AccountID],
			Name:        f.Name,
			Path:        "/" + strings.TrimPrefix(f.Path, "/"),
			Type:        f.Type,
			SpecialUse:  f.SpecialUse,
			UnreadCount: f.UnreadCount,
		})
	}
	return marshalJSON(map[string]any{"folders": out})
}

func (e *Engine) rpcMessagesList(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID       string   `json:"accountId"`
		FolderID        string   `json:"folderId"`
		Query           string   `json:"q"`
		Unread          *bool    `json:"unread"`
		Flagged         *bool    `json:"flagged"`
		HasAttachments  bool     `json:"hasAttachments"`
		UnreadOrFlagged bool     `json:"unreadOrFlagged"`
		SnoozedOnly     bool     `json:"snoozedOnly"`
		ExcludeSnoozed  bool     `json:"excludeSnoozed"`
		Days            int      `json:"days"`
		Limit           int      `json:"limit"`
		Cursor          string   `json:"cursor"`
		ByIDs           bool     `json:"byIds"`
		IDs             []string `json:"ids"`
		OrFlagged       bool     `json:"orFlagged"`
	}
	_ = decodeParams(params, &p)
	offset := 0
	if p.Cursor != "" {
		if n, err := strconv.Atoi(p.Cursor); err == nil && n > 0 {
			offset = n
		}
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 80
	}
	list, total, err := e.store.ListMessages(ctx, MessageQuery{
		AccountID:       p.AccountID,
		FolderID:        p.FolderID,
		Query:           p.Query,
		Unread:          p.Unread,
		Flagged:         p.Flagged,
		HasAttachments:  p.HasAttachments,
		UnreadOrFlagged: p.UnreadOrFlagged,
		SnoozedOnly:     p.SnoozedOnly,
		ExcludeSnoozed:  p.ExcludeSnoozed,
		Days:            p.Days,
		ByIDs:           p.ByIDs,
		IDs:             p.IDs,
		OrFlagged:       p.OrFlagged,
		Limit:           limit,
		Offset:          offset,
		HeadersOnly:     true,
	})
	if err != nil {
		return nil, err
	}

	inboxIDs := map[string]bool{}
	if folders, ferr := e.store.ListFolders(ctx, p.AccountID); ferr == nil {
		for _, f := range folders {
			if f.Type == "inbox" || strings.EqualFold(f.Path, "INBOX") {
				inboxIDs[f.ID] = true
			}
		}
	}

	threadIDs := make([]string, 0, len(list))
	for _, m := range list {
		threadIDs = append(threadIDs, m.ThreadID)
	}
	sizes, _ := e.store.ThreadSizes(ctx, threadIDs)
	msgs := make([]backend.MessageHeader, 0, len(list))
	for _, m := range list {
		h := storedToHeader(m, inboxIDs[m.FolderID])
		h.ThreadCount = sizes[m.ThreadID]
		msgs = append(msgs, h)
	}
	nextCursor := ""
	if offset+len(msgs) < total {
		nextCursor = strconv.Itoa(offset + len(msgs))
	}
	return marshalJSON(backend.MessagesPage{
		Messages:   msgs,
		Total:      total,
		NextCursor: nextCursor,
	})
}

func storedToHeader(m StoredMessage, inInbox bool) backend.MessageHeader {
	if !inInbox && strings.EqualFold(m.FolderPath, "INBOX") {
		inInbox = true
	}
	return backend.MessageHeader{
		ID:             m.ID,
		MessageID:      m.MessageID,
		ThreadID:       m.ThreadID,
		AccountID:      m.AccountID,
		FolderID:       m.FolderID,
		Folder:         m.FolderPath,
		InInbox:        inInbox,
		Subject:        m.Subject,
		From:           m.From,
		To:             nonNilStrings(m.To),
		CC:             nonNilStrings(m.CC),
		Date:           m.DateISO,
		Read:           m.Read,
		Unread:         !m.Read,
		Flagged:        m.Flagged,
		Size:           m.Size,
		HasAttachments: len(m.Attachments) > 0,
		SnoozedUntil:   m.SnoozedUntil,
		Snippet:        m.Snippet,
	}
}

func (e *Engine) rpcMessagesGet(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID      string `json:"id"`
		Format  string `json:"format"`
		Decrypt bool   `json:"decrypt"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessage(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.ID)
	}
	if !m.BodyFetched {
		if acc, ok := e.findAccount(m.AccountID); ok {
			if fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m); ferr == nil {
				m = fetched
			}
		}
	}
	hdrs := make(map[string]string, len(m.Headers)+2)
	for k, v := range m.Headers {
		hdrs[k] = v
	}
	if m.InReplyTo != "" && hdrs["in-reply-to"] == "" {
		hdrs["in-reply-to"] = m.InReplyTo
	}
	if m.References != "" && hdrs["references"] == "" {
		hdrs["references"] = m.References
	}
	detail := backend.MessageDetail{
		MessageHeader: storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX")),
		BCC:           parseAddressList(m.Headers["bcc"]),
		Headers:       hdrs,
		BodyText:      m.BodyText,
		Attachments:   m.Attachments,
		Security:      backend.MessageSecurity{Decryption: "none"},
		HasICS:        m.HasICS && strings.TrimSpace(m.ICSBody) != "",
	}
	if p.Format == "html" || p.Format == "both" {
		detail.BodyHtml = m.BodyHTML
	}

	// OpenPGP & S/MIME decryption & signature verification on raw RFC 5322 bytes (plaintext never persisted to SQLite).
	if len(m.RawEML) > 0 && (e.smime != nil || e.pgp != nil) {
		e.applySMIMERead(ctx, m.RawEML, p.Decrypt, p.Format, &detail)
	}

	if detail.HasICS && detail.ICSInvite == nil && strings.TrimSpace(m.ICSBody) != "" {
		detail.ICSInvite = e.icsInviteOf(ctx, detail, m.ICSBody)
	}
	return marshalJSON(detail)
}

func (e *Engine) applyDecryptedPayload(ctx context.Context, dp ParsedMessage, format string, detail *backend.MessageDetail) {
	detail.BodyText = dp.BodyText
	if format == "html" || format == "both" {
		detail.BodyHtml = dp.BodyHTML
	}
	detail.Attachments = dp.Attachments
	if strings.TrimSpace(dp.ICSBody) != "" {
		detail.HasICS = true
		detail.ICSInvite = e.icsInviteOf(ctx, *detail, dp.ICSBody)
	}
}

func (e *Engine) applySMIMERead(ctx context.Context, rawEML []byte, allowDecrypt bool, format string, detail *backend.MessageDetail) {
	parsed, _ := ParseRawMessage(rawEML)
	fromAddr := ""
	if addrs := ExtractAddresses([]string{detail.From}); len(addrs) > 0 {
		fromAddr = strings.ToLower(strings.TrimSpace(addrs[0]))
	}
	hasInlinePGPEnc, hasInlinePGPSig := pgp.HasInlinePGP(rawEML)
	if parsed.IsPGP || hasInlinePGPEnc || hasInlinePGPSig {
		detail.Security.PGP = true
		if parsed.Encrypted || hasInlinePGPEnc {
			detail.Security.Encrypted = true
			if !allowDecrypt {
				detail.Security.Decryption = "skipped"
				detail.BodyText = ""
				detail.BodyHtml = ""
				detail.Attachments = nil
				return
			}
			if e.pgp == nil {
				detail.Security.Decryption = "fail"
				detail.Security.Error = "OpenPGP nicht initialisiert"
				return
			}
			decrypted, vr, isInline, isEnc, derr := pgp.DecryptMIME(rawEML, e.pgp.AllEntities(), fromAddr)
			if isEnc {
				if derr != nil {
					detail.Security.Decryption = "fail"
					detail.Security.Error = derr.Error()
					return
				}
				detail.Security.Decryption = "success"
				if isInline {
					detail.BodyText = string(decrypted)
					detail.BodyHtml = ""
					detail.Attachments = nil
				} else if dp, perr := ParseRawMessage(decrypted); perr == nil {
					e.applyDecryptedPayload(ctx, dp, format, detail)
				} else {
					detail.BodyText = string(decrypted)
					detail.BodyHtml = ""
					detail.Attachments = nil
				}
				if vr != nil {
					applyPGPVerifyToSecurity(vr, &detail.Security)
				}
				return
			}
		}
		if e.pgp != nil {
			if vr, plain, isSigned := pgp.VerifyMIME(rawEML, fromAddr, e.pgp.AllEntities()); isSigned {
				if vr != nil {
					applyPGPVerifyToSecurity(vr, &detail.Security)
				} else {
					detail.Security.Signed = true
				}
				if len(plain) > 0 {
					detail.BodyText = string(plain)
					detail.BodyHtml = ""
					detail.Attachments = nil
				}
				return
			}
		}
		if parsed.Signed {
			detail.Security.Signed = true
		}
		return
	}

	if e.smime == nil {
		return
	}
	if parsed.Encrypted {
		detail.Security.Encrypted = true
		if !allowDecrypt {
			detail.Security.Decryption = "skipped"
			detail.BodyText = ""
			detail.BodyHtml = ""
			detail.Attachments = nil
			return
		}
		ids, idErr := e.smime.AllIdentitiesWithErr()
		if len(ids) == 0 && idErr != nil {
			detail.Security.SMIME = true
			detail.Security.Decryption = "fail"
			detail.Security.Error = idErr.Error()
			return
		}
		decrypted, vr, derr := smime.DecryptMIME(rawEML, ids, nil)
		if derr != nil {
			detail.Security.SMIME = true
			detail.Security.Decryption = "fail"
			detail.Security.Error = derr.Error()
			return
		}
		if len(decrypted) > 0 {
			detail.Security.SMIME = true
			detail.Security.Decryption = "success"
			if dp, perr := ParseRawMessage(decrypted); perr == nil {
				e.applyDecryptedPayload(ctx, dp, format, detail)
			}
			if vr != nil {
				applySMIMEVerifyToSecurity(vr, fromAddr, &detail.Security)
				if vr.Valid && vr.Trusted && !detail.Security.SignerAddressMismatch && vr.SignerCert != nil {
					e.smime.CacheContactCertFor(vr.SignerCert, fromAddr)
				}
			}
			return
		}
		detail.Security.Decryption = "fail"
		return
	}

	if parsed.Signed || strings.Contains(strings.ToLower(string(rawEML[:min(len(rawEML), 2048)])), "pkcs7") {
		vr, signedInner, _ := smime.VerifyMIME(rawEML, nil)
		if vr != nil {
			applySMIMEVerifyToSecurity(vr, fromAddr, &detail.Security)
			if vr.Valid && vr.Trusted && !detail.Security.SignerAddressMismatch && vr.SignerCert != nil {
				e.smime.CacheContactCertFor(vr.SignerCert, fromAddr)
			}
			// Always render the cryptographically verified inner MIME entity when valid,
			// so unsigned or appended content outside the signed payload can never appear
			// under a valid signature badge.
			if len(signedInner) > 0 && (vr.Valid || strings.TrimSpace(detail.BodyText) == "") {
				if dp, perr := ParseRawMessage(signedInner); perr == nil {
					detail.BodyText = dp.BodyText
					if format == "html" || format == "both" {
						detail.BodyHtml = dp.BodyHTML
					} else {
						detail.BodyHtml = ""
					}
					detail.Attachments = dp.Attachments
				}
			}
		} else if parsed.Signed {
			detail.Security.Signed = true
		}
	}
}

func applyPGPVerifyToSecurity(vr *pgp.VerifyResult, sec *backend.MessageSecurity) {
	sec.Signed = true
	sec.PGP = true
	sec.SignatureValid = vr.Valid
	sec.SignatureTrusted = vr.Trusted
	sec.SignerEmail = vr.SignerEmail
	sec.SignerSubject = vr.SignerUserID
	if vr.SignerKeyID != "" {
		sec.SignerIssuer = "PGP " + vr.SignerKeyID
		if len(vr.SignerFingerprint) >= 16 {
			sec.SignerIssuer += " · " + vr.SignerFingerprint[len(vr.SignerFingerprint)-16:]
		}
	}
	sec.SignerAddressMismatch = vr.SignerAddressMismatch
	sec.SignatureError = vr.Error
}

func applySMIMEVerifyToSecurity(vr *smime.VerifyResult, fromAddr string, sec *backend.MessageSecurity) {
	sec.Signed = true
	sec.SMIME = true
	sec.SignatureValid = vr.Valid
	sec.SignatureTrusted = vr.Trusted
	sec.SignerEmail = vr.SignerEmail
	sec.SignerSubject = vr.SignerSubject
	sec.SignerIssuer = vr.Issuer
	sec.SignatureError = vr.Error
	if vr.Valid && fromAddr != "" {
		matched := strings.EqualFold(strings.TrimSpace(vr.SignerEmail), fromAddr)
		if !matched && vr.SignerCert != nil {
			for _, em := range vr.SignerCert.EmailAddresses {
				if strings.EqualFold(strings.TrimSpace(em), fromAddr) {
					matched = true
					break
				}
			}
		}
		// A signer certificate with no email address or a non-matching email cannot be trusted for From.
		if !matched {
			sec.SignerAddressMismatch = true
			sec.SignatureTrusted = false
		}
	}
}

func (e *Engine) rpcMessagesThread(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID    string `json:"id"`
		Limit int    `json:"limit"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessage(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.ID)
	}
	list, err := e.store.ListThreadMessages(ctx, m.ThreadID, p.Limit)
	if err != nil {
		return nil, err
	}
	out := make([]triage.MessageInput, 0, len(list))
	seen := map[string]bool{}
	for _, tm := range list {
		if key := tm.MessageID; key != "" {
			if seen[key] {
				continue // the same mail in another folder
			}
			seen[key] = true
		}
		enc := isMessageEncrypted(tm)
		bodyText := tm.BodyText
		if enc {
			bodyText = ""
		}
		out = append(out, triage.MessageInput{
			ID:        tm.ID,
			ThreadID:  tm.ThreadID,
			AccountID: tm.AccountID,
			Folder:    tm.FolderPath,
			Subject:   tm.Subject,
			From:      tm.From,
			To:        tm.To,
			Date:      tm.DateISO,
			BodyText:  bodyText,
			Encrypted: enc,
			Unread:    !tm.Read,
		})
	}
	return marshalJSON(map[string]any{"messages": out})
}

// rpcMessagesConversation returns a mail's conversation for the reading pane: newest first,
// each mail once, headers and the start of the text (no full bodies).
func (e *Engine) rpcMessagesConversation(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID    string `json:"id"`
		Limit int    `json:"limit"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessage(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.ID)
	}
	list, err := e.store.ConversationMessages(ctx, m.ThreadID, p.Limit)
	if err != nil {
		return nil, err
	}
	out := backend.Conversation{ThreadID: m.ThreadID, Messages: make([]backend.ConversationMessage, 0, len(list))}
	for _, cm := range list {
		out.Messages = append(out.Messages, backend.ConversationMessage{
			MessageHeader: storedToHeader(cm, false),
			Snippet:       conversationSnippet(cm.BodyText),
		})
	}
	return marshalJSON(out)
}

// conversationSnippet is the first words of a mail's own text: quoted lines and blank lines
// left out, whitespace collapsed.
func conversationSnippet(body string) string {
	var parts []string
	n := 0
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ">") {
			continue
		}
		parts = append(parts, line)
		n += len(line)
		if n > 220 {
			break
		}
	}
	s := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}

func (e *Engine) rpcMessagesActions(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID                string `json:"id"`
		ExpectedMessageID string `json:"expectedMessageId"`
		Read              *bool  `json:"read"`
		Flagged           *bool  `json:"flagged"`
		MoveToFolderID    string `json:"moveToFolderId"`
		MoveToPath        string `json:"moveToPath"`
		Trash             bool   `json:"trash"`
		Archive           bool   `json:"archive"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessageHeader(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.ID)
	}
	if p.ExpectedMessageID != "" && m.MessageID != "" && p.ExpectedMessageID != m.MessageID {
		return nil, fmt.Errorf("message_changed: message-id mismatch")
	}

	var moveTarget string
	permanentDelete := false
	switch {
	case p.Trash:
		if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "trash"); ok {
			if strings.EqualFold(f.Path, m.FolderPath) {
				permanentDelete = true
			} else {
				moveTarget = f.Path
				// Mark trashed emails as read so Trash doesn't accumulate unread badges.
				if p.Read == nil {
					readTrue := true
					p.Read = &readTrue
				}
			}
		} else {
			// Never delete for good just because no trash folder is known.
			return nil, fmt.Errorf("not_found: kein Papierkorb-Ordner gefunden – bitte in den Kontoeinstellungen prüfen")
		}
	case p.Archive:
		if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "archive"); ok {
			moveTarget = f.Path
		} else if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, "Archive"); ok {
			moveTarget = f.Path
		} else {
			// First archive on a server without an archive folder: create it (the next sync lists
			// it; a full sync here would wait for a running one).
			acc, ok := e.findAccount(m.AccountID)
			if !ok {
				return nil, fmt.Errorf("not_found: account %q", m.AccountID)
			}
			if err := e.createFolderIMAP(ctx, acc, "Archive"); err != nil {
				return nil, fmt.Errorf("Archiv-Ordner anlegen fehlgeschlagen: %w", err)
			}
			_ = e.store.UpsertFolder(ctx, StoredFolder{
				ID:         FolderID(acc.ID, "Archive"),
				AccountID:  acc.ID,
				Name:       "Archive",
				Path:       "Archive",
				Type:       "archive",
				SpecialUse: []string{"archive"},
			})
			moveTarget = "Archive"
		}
	case p.MoveToFolderID != "":
		if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, p.MoveToFolderID); ok {
			moveTarget = f.Path
		} else {
			return nil, fmt.Errorf("not_found: folder %q", p.MoveToFolderID)
		}
	case p.MoveToPath != "":
		moveTarget = e.resolveTargetFolderPath(ctx, m.AccountID, p.MoveToPath)
	}

	moved := moveTarget != "" && !strings.EqualFold(moveTarget, m.FolderPath)
	inPlaceFlags := !moved && !permanentDelete && (p.Read != nil || p.Flagged != nil)
	prevRead, prevFlagged := m.Read, m.Flagged
	if inPlaceFlags {
		// Persist flag/read updates to SQLite before the IMAP round-trip so concurrent
		// list/folder queries never overwrite the UI back to stale unread/unflagged state.
		_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
	}

	if acc, ok := e.findAccount(m.AccountID); ok {
		if p.Read != nil || p.Flagged != nil || moveTarget != "" || permanentDelete {
			if err := e.applyMessageActionIMAP(ctx, acc, m, p.Read, p.Flagged, moveTarget, permanentDelete); err != nil {
				if inPlaceFlags {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, &prevRead, &prevFlagged)
				}
				return nil, err
			}
		}
	}

	if moved || permanentDelete {
		_ = e.store.DeleteMessage(ctx, m.ID)
	} else if !inPlaceFlags {
		_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
	}
	e.logActivity(ctx, actionActivities(m, p.Read, p.Flagged, p.Trash, p.Archive, moved, permanentDelete, moveTarget, "")...)
	e.emitMailSync(m.AccountID)
	resp := map[string]any{"ok": true}
	if moved {
		resp["movedTargetPath"] = moveTarget
	}
	return marshalJSON(resp)
}

func (e *Engine) rpcMessagesBatchActions(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.BatchActionsRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	resp := backend.BatchActionsResponse{
		OK:              true,
		MovedTargetPath: map[string]string{},
	}
	if len(req.Items) == 0 {
		return marshalJSON(resp)
	}

	type batchKey struct {
		accountID  string
		folderPath string
		moveTarget string
		permDel    bool
		markRead   bool
	}
	type accGroup struct {
		acc    config.DirectAccount
		hasAcc bool
		ops    []folderBatchOp
		keys   map[batchKey]int
	}
	groups := map[string]*accGroup{}
	var accOrder []string

	recordErr := func(err error) {
		resp.Failed++
		if resp.FirstError == "" && err != nil {
			resp.FirstError = err.Error()
		}
	}

	p := req.Action
	archiveCreated := map[string]bool{}
	var acts []ActivityEntry
	batch := req.Batch
	if batch == "" && len(req.Items) > 1 {
		batch = randomHex(6)
	}
	defer func() { e.logActivity(ctx, acts...) }()

	for _, item := range req.Items {
		m, err := e.store.GetMessageHeader(ctx, item.ID)
		if err != nil {
			recordErr(fmt.Errorf("not_found: message %q", item.ID))
			continue
		}
		if item.ExpectedMessageID != "" && m.MessageID != "" && item.ExpectedMessageID != m.MessageID {
			recordErr(fmt.Errorf("message_changed: message-id mismatch"))
			continue
		}

		var moveTarget string
		permanentDelete := false
		opRead := p.Read
		switch {
		case p.Trash:
			if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "trash"); ok {
				if strings.EqualFold(f.Path, m.FolderPath) {
					permanentDelete = true
				} else {
					moveTarget = f.Path
					// Mark trashed emails as read so Trash doesn't accumulate unread badges.
					if opRead == nil {
						readTrue := true
						opRead = &readTrue
					}
				}
			} else {
				recordErr(fmt.Errorf("not_found: kein Papierkorb-Ordner gefunden – bitte in den Kontoeinstellungen prüfen"))
				continue
			}
		case p.Archive:
			if f, ok := e.store.FindFolderByType(ctx, m.AccountID, "archive"); ok {
				moveTarget = f.Path
			} else if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, "Archive"); ok {
				moveTarget = f.Path
			} else {
				if !archiveCreated[m.AccountID] {
					acc, ok := e.findAccount(m.AccountID)
					if !ok {
						recordErr(fmt.Errorf("not_found: account %q", m.AccountID))
						continue
					}
					if err := e.createFolderIMAP(ctx, acc, "Archive"); err != nil {
						recordErr(fmt.Errorf("Archiv-Ordner anlegen fehlgeschlagen: %w", err))
						continue
					}
					_ = e.store.UpsertFolder(ctx, StoredFolder{
						ID:         FolderID(acc.ID, "Archive"),
						AccountID:  acc.ID,
						Name:       "Archive",
						Path:       "Archive",
						Type:       "archive",
						SpecialUse: []string{"archive"},
					})
					archiveCreated[m.AccountID] = true
				}
				moveTarget = "Archive"
			}
		case p.MoveToFolderID != "":
			if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, p.MoveToFolderID); ok {
				moveTarget = f.Path
			} else {
				recordErr(fmt.Errorf("not_found: folder %q", p.MoveToFolderID))
				continue
			}
		case p.MoveToPath != "":
			moveTarget = e.resolveTargetFolderPath(ctx, m.AccountID, p.MoveToPath)
		}

		g, ok := groups[m.AccountID]
		if !ok {
			acc, hasAcc := e.findAccount(m.AccountID)
			g = &accGroup{acc: acc, hasAcc: hasAcc, keys: map[batchKey]int{}}
			groups[m.AccountID] = g
			accOrder = append(accOrder, m.AccountID)
		}
		k := batchKey{
			accountID:  m.AccountID,
			folderPath: m.FolderPath,
			moveTarget: moveTarget,
			permDel:    permanentDelete,
			markRead:   opRead != nil && *opRead,
		}
		idx, exists := g.keys[k]
		if !exists {
			idx = len(g.ops)
			g.keys[k] = idx
			g.ops = append(g.ops, folderBatchOp{
				FolderPath:      m.FolderPath,
				Read:            opRead,
				Flagged:         p.Flagged,
				MoveTargetPath:  moveTarget,
				PermanentDelete: permanentDelete,
			})
		}
		g.ops[idx].Messages = append(g.ops[idx].Messages, m)
	}

	for _, accID := range accOrder {
		g := groups[accID]
		// For in-place read/flag batches, update SQLite up front so concurrent UI refreshes
		// don't see stale flags during the IMAP round-trip, rolling back any failed items.
		for _, op := range g.ops {
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			if !moved && !op.PermanentDelete && (p.Read != nil || p.Flagged != nil) {
				for _, m := range op.Messages {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
				}
			}
		}
		var results []batchOpResult
		if g.hasAcc && (p.Read != nil || p.Flagged != nil || p.RemovesFromFolder()) {
			results = e.applyBatchActionsIMAP(ctx, g.acc, g.ops)
		} else {
			results = make([]batchOpResult, len(g.ops))
		}
		anyOK := false
		for i, op := range g.ops {
			res := results[i]
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			inPlaceFlags := !moved && !op.PermanentDelete && (p.Read != nil || p.Flagged != nil)
			for _, m := range op.Messages {
				if res.Err != nil && (m.UID == 0 || !res.SucceededUIDs[m.UID]) {
					if inPlaceFlags {
						prevRead, prevFlagged := m.Read, m.Flagged
						_ = e.store.UpdateMessageLocal(ctx, m.ID, &prevRead, &prevFlagged)
					}
					recordErr(res.Err)
					continue
				}
				if moved || op.PermanentDelete {
					_ = e.store.DeleteMessage(ctx, m.ID)
					if moved {
						resp.MovedTargetPath[m.ID] = op.MoveTargetPath
					}
				} else if !inPlaceFlags {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, p.Read, p.Flagged)
				}
				resp.OKIDs = append(resp.OKIDs, m.ID)
				acts = append(acts, actionActivities(m, p.Read, p.Flagged, p.Trash, p.Archive, moved, op.PermanentDelete, op.MoveTargetPath, batch)...)
				anyOK = true
			}
		}
		if anyOK {
			e.emitMailSync(accID)
		}
	}
	if len(resp.MovedTargetPath) == 0 {
		resp.MovedTargetPath = nil
	}
	return marshalJSON(resp)
}

func (e *Engine) rpcMessagesMarkAllRead(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		FolderID  string `json:"folderId"`
	}
	_ = decodeParams(params, &p)

	var folders []StoredFolder
	if p.FolderID != "" {
		all, err := e.store.ListFolders(ctx, p.AccountID)
		if err != nil {
			return nil, err
		}
		for _, f := range all {
			if f.ID == p.FolderID || strings.EqualFold(f.Path, strings.TrimPrefix(p.FolderID, "/")) {
				folders = append(folders, f)
				break
			}
		}
		if len(folders) == 0 {
			return nil, fmt.Errorf("not_found: folder %q", p.FolderID)
		}
	} else {
		var err error
		folders, err = e.store.UnreadFolders(ctx, p.AccountID)
		if err != nil {
			return nil, err
		}
	}

	byAcc := map[string][]StoredFolder{}
	var order []string
	for _, f := range folders {
		if _, ok := byAcc[f.AccountID]; !ok {
			order = append(order, f.AccountID)
		}
		byAcc[f.AccountID] = append(byAcc[f.AccountID], f)
	}

	updated := 0
	var firstErr error
	for _, accID := range order {
		flist := byAcc[accID]
		paths := make([]string, 0, len(flist))
		byPath := make(map[string]StoredFolder, len(flist))
		for _, f := range flist {
			paths = append(paths, f.Path)
			byPath[f.Path] = f
		}
		succeededPaths := paths
		if acc, ok := e.findAccount(accID); ok {
			var imapErr error
			succeededPaths, _, imapErr = e.markFoldersReadIMAP(ctx, acc, paths)
			if imapErr != nil && firstErr == nil {
				firstErr = imapErr
			}
		}
		anyLocal := false
		for _, fp := range succeededPaths {
			if f, ok := byPath[fp]; ok {
				n, _ := e.store.MarkFolderReadLocal(ctx, f.ID)
				updated += n
				anyLocal = true
			}
		}
		if anyLocal {
			e.emitMailSync(accID)
		}
	}
	if updated > 0 {
		a := ActivityEntry{Kind: ActivityReadAll, AccountID: p.AccountID, Count: updated}
		if len(folders) == 1 {
			a.AccountID, a.Folder = folders[0].AccountID, folders[0].Path
		}
		e.logActivity(ctx, a)
	}
	if firstErr != nil && updated == 0 {
		return nil, firstErr
	}
	return marshalJSON(map[string]any{"ok": firstErr == nil, "updated": updated})
}

func (e *Engine) rpcMessagesSearchServer(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		FolderID  string `json:"folderId"`
		Query     string `json:"q"`
		Limit     int    `json:"limit"`
	}
	_ = decodeParams(params, &p)
	q := strings.TrimSpace(p.Query)
	if q == "" {
		return marshalJSON(backend.MessagesPage{Messages: []backend.MessageHeader{}})
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}

	cfg := e.loadConfig()
	var accs []config.DirectAccount
	for _, a := range cfg.Direct.Accounts {
		if !a.Enabled {
			continue
		}
		if p.AccountID != "" && a.ID != p.AccountID {
			continue
		}
		accs = append(accs, a)
	}

	var matched []StoredMessage
	seen := map[string]bool{}
	seenMsgID := map[string]bool{}
	var firstErr error
	for _, acc := range accs {
		if ctx.Err() != nil || len(matched) >= limit {
			break
		}
		allFolders, err := e.store.ListFolders(ctx, acc.ID)
		if err != nil {
			continue
		}
		var targetFolders []StoredFolder
		if p.FolderID != "" {
			for _, f := range allFolders {
				if f.ID == p.FolderID || strings.EqualFold(f.Path, strings.TrimPrefix(p.FolderID, "/")) {
					targetFolders = append(targetFolders, f)
					break
				}
			}
		} else {
			for _, f := range allFolders {
				if f.Type == "trash" || f.Type == "junk" ||
					slices.Contains(f.SpecialUse, "trash") ||
					slices.Contains(f.SpecialUse, "junk") ||
					slices.Contains(f.SpecialUse, "all") {
					continue
				}
				targetFolders = append(targetFolders, f)
			}
			sort.SliceStable(targetFolders, func(i, j int) bool {
				return folderSyncPriority(targetFolders[i]) < folderSyncPriority(targetFolders[j])
			})
		}
		if len(targetFolders) == 0 {
			continue
		}
		found, err := e.searchServerIMAP(ctx, acc, targetFolders, q, limit-len(matched))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, sm := range found {
			if seen[sm.ID] {
				continue
			}
			if mid := strings.Trim(sm.MessageID, "<> "); mid != "" {
				key := sm.AccountID + "\x00" + strings.ToLower(mid)
				if seenMsgID[key] {
					continue
				}
				seenMsgID[key] = true
			}
			seen[sm.ID] = true
			matched = append(matched, sm)
		}
	}
	if len(matched) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].DateUnix > matched[j].DateUnix })

	threadIDs := make([]string, 0, len(matched))
	for _, m := range matched {
		threadIDs = append(threadIDs, m.ThreadID)
	}
	sizes, _ := e.store.ThreadSizes(ctx, threadIDs)
	out := make([]backend.MessageHeader, 0, len(matched))
	for _, m := range matched {
		h := storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX"))
		h.ThreadCount = sizes[m.ThreadID]
		out = append(out, h)
	}
	return marshalJSON(backend.MessagesPage{
		Messages: out,
		Total:    len(out),
	})
}

func (e *Engine) rpcMessagesUndoMove(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.UndoMoveRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	byAcc := map[string][]backend.UndoMoveItem{}
	var order []string
	for _, it := range req.Items {
		if it.AccountID == "" {
			continue
		}
		if _, ok := byAcc[it.AccountID]; !ok {
			order = append(order, it.AccountID)
		}
		byAcc[it.AccountID] = append(byAcc[it.AccountID], it)
	}
	var allRestoredIDs []string
	for _, accID := range order {
		acc, ok := e.findAccount(accID)
		if !ok {
			continue
		}
		restoredIDs, err := e.undoMoveIMAP(ctx, acc, byAcc[accID])
		if err != nil {
			return nil, err
		}
		allRestoredIDs = append(allRestoredIDs, restoredIDs...)
		if len(restoredIDs) > 0 {
			restoredSet := make(map[string]bool, len(restoredIDs))
			for _, mid := range restoredIDs {
				restoredSet[mid] = true
			}
			// Re-sync only the affected folders so restored messages reappear immediately without a slow full-account sync.
			var affected []string
			for _, it := range byAcc[accID] {
				if !restoredSet[cleanMsgID(it.MessageID)] {
					continue
				}
				if it.FromFolderPath != "" {
					affected = append(affected, it.FromFolderPath)
				}
				if it.ToFolderPath != "" {
					affected = append(affected, it.ToFolderPath)
				}
			}
			_ = e.syncSpecificFoldersIMAP(ctx, acc, affected)
			var acts []ActivityEntry
			for _, it := range byAcc[accID] {
				mid := cleanMsgID(it.MessageID)
				if !restoredSet[mid] {
					continue
				}
				a := ActivityEntry{Kind: ActivityRestore, AccountID: accID, MessageID: it.MessageID, Folder: it.ToFolderPath, Target: it.FromFolderPath}
				_ = e.store.db.QueryRowContext(ctx, `SELECT id, subject, from_addr FROM messages WHERE message_id IN (?, ?) AND account_id = ? ORDER BY date_unix DESC LIMIT 1`,
					mid, "<"+mid+">", accID).Scan(&a.LocalID, &a.Subject, &a.Peer)
				acts = append(acts, a)
			}
			e.logActivity(ctx, acts...)
		}
	}
	return marshalJSON(backend.UndoMoveResponse{OK: true, Restored: len(allRestoredIDs), RestoredIDs: allRestoredIDs})
}

func (e *Engine) rpcMessagesSnooze(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID        string `json:"id"`
		UntilUnix int64  `json:"untilUnix"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if err := e.SnoozeMessage(ctx, p.ID, p.UntilUnix); err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"ok": true})
}

func (e *Engine) rpcMessagesWakeSnoozed(ctx context.Context) (json.RawMessage, error) {
	msgs, err := e.WakeExpiredSnoozed(ctx)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"messages": msgs})
}

func (e *Engine) rpcMessagesSnoozedCount(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"count": e.CountSnoozed(ctx, p.AccountID)})
}

func (e *Engine) rpcMessagesWaitingReply(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	msgs, err := e.ListWaitingReplyMessages(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"messages": msgs})
}

func (e *Engine) rpcMessagesSubscriptions(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	subs, err := e.ListSubscriptions(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	return marshalJSON(map[string]any{"subscriptions": subs})
}

func (e *Engine) ownEmailAddresses(accountID string) []string {
	cfg := e.loadConfig()
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		addr := strings.ToLower(strings.TrimSpace(raw))
		if addr != "" && !seen[addr] {
			seen[addr] = true
			out = append(out, addr)
		}
	}
	for _, acc := range cfg.Direct.Accounts {
		if accountID != "" && acc.ID != accountID {
			continue
		}
		add(acc.Email)
		for _, al := range acc.Aliases {
			add(al.Email)
		}
	}
	return out
}

// SnoozeMessage sets or clears (untilUnix <= 0) a snooze timestamp on msgID and notifies listeners.
func (e *Engine) SnoozeMessage(ctx context.Context, msgID string, untilUnix int64) error {
	m, err := e.store.GetMessage(ctx, msgID)
	if err != nil {
		return fmt.Errorf("not_found: message %q", msgID)
	}
	if untilUnix < 0 {
		untilUnix = 0
	}
	if err := e.store.SetMessageSnooze(ctx, m.ID, untilUnix); err != nil {
		return err
	}
	e.emitMailSync(m.AccountID)
	return nil
}

// CountSnoozed returns the number of actively snoozed messages for accountID (or all accounts).
func (e *Engine) CountSnoozed(ctx context.Context, accountID string) int {
	return e.store.CountSnoozed(ctx, accountID, time.Now().Unix())
}

// WakeExpiredSnoozed resets expired snooze timers, marks those mails unread so they return to Focus,
// clears \Seen on writable IMAP folders in the background, and emits sync events.
func (e *Engine) WakeExpiredSnoozed(ctx context.Context) ([]backend.MessageHeader, error) {
	woke, wasRead, err := e.store.wakeExpiredSnoozed(ctx, time.Now().Unix())
	if err != nil || len(woke) == 0 {
		return nil, err
	}
	e.clearSeenAfterWakeAsync(woke, wasRead)
	accounts := map[string]bool{}
	out := make([]backend.MessageHeader, 0, len(woke))
	for _, m := range woke {
		accounts[m.AccountID] = true
		out = append(out, storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX")))
	}
	for accID := range accounts {
		e.emitMailSync(accID)
	}
	return out, nil
}

func (e *Engine) clearSeenAfterWakeAsync(woke []StoredMessage, wasRead map[string]bool) {
	if len(wasRead) == 0 {
		return
	}
	cfg := e.loadConfig()
	if cfg.Mailbox.ReadOnly {
		return
	}
	unreadFalse := false
	byAccFolder := map[string]map[string][]StoredMessage{}
	var accOrder []string
	for _, m := range woke {
		if !wasRead[m.ID] || m.UID == 0 || m.FolderPath == "" || !cfg.Mailbox.CanWrite(m.AccountID) {
			continue
		}
		acc, ok := e.findAccount(m.AccountID)
		if !ok || strings.TrimSpace(acc.IMAPHost) == "" {
			continue
		}
		folders, exists := byAccFolder[m.AccountID]
		if !exists {
			folders = map[string][]StoredMessage{}
			byAccFolder[m.AccountID] = folders
			accOrder = append(accOrder, m.AccountID)
		}
		folders[m.FolderPath] = append(folders[m.FolderPath], m)
	}
	if len(accOrder) == 0 {
		return
	}
	e.mu.RLock()
	closed := e.closed
	if !closed {
		e.wg.Add(1)
	}
	e.mu.RUnlock()
	if closed {
		return
	}
	go func() {
		defer e.wg.Done()
		for _, accID := range accOrder {
			acc, ok := e.findAccount(accID)
			if !ok {
				continue
			}
			var ops []folderBatchOp
			for folderPath, msgs := range byAccFolder[accID] {
				ops = append(ops, folderBatchOp{
					FolderPath: folderPath,
					Read:       &unreadFalse,
					Messages:   msgs,
				})
			}
			c, cancel := context.WithTimeout(e.rootCtx, 15*time.Second)
			_ = e.applyBatchActionsIMAP(c, acc, ops)
			cancel()
		}
	}()
}

// ListWaitingReplyMessages returns recent outgoing messages (2–30 days old) with no reply yet.
func (e *Engine) ListWaitingReplyMessages(ctx context.Context, accountID string) ([]backend.MessageHeader, error) {
	own := e.ownEmailAddresses(accountID)
	list, err := e.store.ListWaitingReplyMessages(ctx, accountID, own, 48*time.Hour, 30*24*time.Hour)
	if err != nil {
		return nil, err
	}
	out := make([]backend.MessageHeader, 0, len(list))
	for _, m := range list {
		out = append(out, storedToHeader(m, false))
	}
	return out, nil
}

// ListSubscriptions aggregates recurring non-archived/non-trash newsletters with List-Unsubscribe metadata.
func (e *Engine) ListSubscriptions(ctx context.Context, accountID string) ([]SubscriptionSummary, error) {
	return e.store.ListSubscriptions(ctx, accountID)
}

func (e *Engine) pickOutgoingAccount(accountID string) (config.DirectAccount, error) {
	cfg := e.loadConfig()
	if accountID != "" {
		for _, a := range cfg.Direct.Accounts {
			// Pausing only stops syncing; replying from a paused account still works.
			if a.ID == accountID {
				return a, nil
			}
		}
	}
	for _, a := range cfg.Direct.Accounts {
		if a.Enabled {
			return a, nil
		}
	}
	return config.DirectAccount{}, fmt.Errorf("kein aktives E-Mail-Konto konfiguriert")
}

const (
	maxOutgoingAttachmentBytes      = 25 * 1024 * 1024
	maxOutgoingTotalAttachmentBytes = 35 * 1024 * 1024
	maxOutgoingHTMLBytes            = 2 * 1024 * 1024
)

func isPathWithinDir(dir, target string) bool {
	if dir == "" {
		return false
	}
	if resolvedDir, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolvedDir
	}
	rel, err := filepath.Rel(dir, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isBlockedSensitiveAttachmentPath(p string) bool {
	absPath, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err == nil {
		absPath = resolved
	}
	base := strings.ToLower(filepath.Base(absPath))
	var cfgDirs []string
	if d, err := config.ConfigDir(); err == nil && d != "" {
		cfgDirs = append(cfgDirs, d)
	}
	cfgDirs = append(cfgDirs, config.LegacyConfigDirs()...)
	for _, cfgDir := range cfgDirs {
		if isPathWithinDir(cfgDir, absPath) {
			if base == "secrets.json" || base == "secrets.seal" || base == "env" || base == "bridge.json" {
				return true
			}
		}
	}
	if dataDir, err := config.DataDir(); err == nil && isPathWithinDir(dataDir, absPath) {
		if base == "mailcove.db" || base == "mailcove.db-wal" || base == "mailcove.db-shm" ||
			base == "maildiver.db" || base == "maildiver.db-wal" || base == "maildiver.db-shm" {
			return true
		}
	}
	return false
}

// resolveOutgoingIdentity picks the sender email and display name from acc and its configured aliases.
// Only configured addresses on acc are accepted so callers cannot spoof arbitrary From addresses.
func resolveOutgoingIdentity(acc config.DirectAccount, req backend.ComposeRequest) (fromEmail, fromName string) {
	fromEmail = strings.TrimSpace(acc.Email)
	fromName = strings.TrimSpace(acc.DisplayName)
	if id := strings.TrimSpace(req.IdentityID); id != "" {
		if id == acc.ID+"-id" {
			return fromEmail, fromName
		}
		for i, al := range acc.Aliases {
			if id == fmt.Sprintf("%s-alias-%d", acc.ID, i) {
				name := strings.TrimSpace(al.DisplayName)
				if name == "" {
					name = fromName
				}
				return strings.TrimSpace(al.Email), name
			}
		}
	}
	if want := strings.TrimSpace(req.FromEmail); want != "" {
		if strings.EqualFold(want, acc.Email) {
			return fromEmail, fromName
		}
		for _, al := range acc.Aliases {
			if strings.EqualFold(want, al.Email) {
				name := strings.TrimSpace(al.DisplayName)
				if name == "" {
					name = fromName
				}
				return strings.TrimSpace(al.Email), name
			}
		}
	}
	return fromEmail, fromName
}

func (e *Engine) buildComposeRaw(ctx context.Context, acc config.DirectAccount, req backend.ComposeRequest, includeBcc bool) (fromEmail, msgID string, raw []byte, compSec *backend.ComposeSecurity, err error) {
	if len(req.BodyHTML) > maxOutgoingHTMLBytes {
		return "", "", nil, nil, fmt.Errorf("HTML-Inhalt überschreitet das Limit von 2 MB")
	}
	fromEmail, fromName := resolveOutgoingIdentity(acc, req)
	inReplyTo := cleanMsgID(req.InReplyTo)
	refs := strings.TrimSpace(req.References)
	if req.ReplyToMessageID != "" {
		if orig, err := e.store.GetMessage(ctx, req.ReplyToMessageID); err == nil && orig.MessageID != "" {
			inReplyTo = orig.MessageID
			if orig.References != "" {
				refs = orig.References + " <" + orig.MessageID + ">"
			} else {
				refs = "<" + orig.MessageID + ">"
			}
		}
	}
	var atts []OutgoingAttachment
	var totalBytes int64
	// Carried-over attachments from a reopened draft or forwarded email.
	rawCache := map[string][]byte{}
	msgCache := map[string]StoredMessage{}
	for _, sa := range req.SourceAttachments {
		if sa.MessageID == "" {
			continue
		}
		srcRaw, ok := rawCache[sa.MessageID]
		srcMsg := msgCache[sa.MessageID]
		if !ok {
			m, gerr := e.store.GetMessage(ctx, sa.MessageID)
			if gerr != nil {
				return "", "", nil, nil, fmt.Errorf("Quell-Nachricht für Anhang %q nicht gefunden", sa.Name)
			}
			if len(m.RawEML) == 0 {
				if srcAcc, aok := e.findAccount(m.AccountID); aok {
					if fetched, ferr := e.fetchMessageBodyIMAP(ctx, srcAcc, m); ferr == nil {
						m = fetched
					}
				}
			}
			srcRaw = e.decryptedMessageRaw(m)
			rawCache[sa.MessageID] = srcRaw
			msgCache[sa.MessageID] = m
			srcMsg = m
		}
		var name, ct string
		var data []byte
		var eerr error
		if strings.EqualFold(sa.PartName, "ics") {
			if len(srcRaw) > 0 {
				name, ct, data, eerr = ExtractAttachment(srcRaw, sa.PartName, sa.Name)
			}
			if len(data) == 0 {
				_, icsBody := e.resolveMessageICSBody(ctx, srcMsg)
				if strings.TrimSpace(icsBody) != "" {
					name = strings.TrimSpace(sa.Name)
					if name == "" {
						name = "invite.ics"
					}
					ct = "text/calendar"
					data = []byte(icsBody)
					eerr = nil
				}
			}
		} else {
			name, ct, data, eerr = ExtractAttachment(srcRaw, sa.PartName, sa.Name)
		}
		if eerr != nil {
			return "", "", nil, nil, fmt.Errorf("Anhang %q konnte nicht übernommen werden: %w", sa.Name, eerr)
		}
		if int64(len(data)) > maxOutgoingAttachmentBytes {
			return "", "", nil, nil, fmt.Errorf("Anhang %q überschreitet 25 MB", name)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxOutgoingTotalAttachmentBytes {
			return "", "", nil, nil, fmt.Errorf("Gesamtgröße aller Anhänge überschreitet 35 MB")
		}
		atts = append(atts, OutgoingAttachment{
			Filename:    name,
			ContentType: ct,
			Data:        data,
		})
	}
	for _, rawPath := range req.Attachments {
		p := expandHomePath(rawPath)
		if p == "" {
			continue
		}
		if isBlockedSensitiveAttachmentPath(p) {
			return "", "", nil, nil, fmt.Errorf("Anhang %q ist eine geschützte MailCove-Geheimdatei und kann nicht versendet werden", filepath.Base(p))
		}
		data, err := readBoundedRegularFile(p, maxOutgoingAttachmentBytes)
		if err != nil {
			return "", "", nil, nil, fmt.Errorf("Anhang %q nicht lesbar: %w", filepath.Base(p), err)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxOutgoingTotalAttachmentBytes {
			return "", "", nil, nil, fmt.Errorf("Gesamtgröße aller Anhänge überschreitet 35 MB")
		}
		atts = append(atts, OutgoingAttachment{
			Filename: filepath.Base(p),
			Data:     data,
		})
	}
	bodyHTML := req.BodyHTML
	if strings.TrimSpace(bodyHTML) == "" && !req.IsHTML && strings.TrimSpace(req.Body) != "" {
		bodyHTML = BuildStyledEmailHTML(req.Body)
	}
	var inlineImgs []OutgoingInlineImage
	if strings.TrimSpace(bodyHTML) != "" {
		bodyHTML, inlineImgs = ExtractInlineDataURLImages(bodyHTML)
	}
	msgID, raw = BuildRawMessage(OutgoingMessage{
		FromName:         fromName,
		FromEmail:        fromEmail,
		To:               req.To,
		CC:               req.CC,
		BCC:              req.BCC,
		IncludeBccHeader: includeBcc,
		Subject:          req.Subject,
		Body:             req.Body,
		BodyHTML:         bodyHTML,
		IsHTML:           req.IsHTML,
		InlineImages:     inlineImgs,
		Attachments:      atts,
		InReplyTo:        inReplyTo,
		References:       refs,
	})

	// Apply OpenPGP or S/MIME signing & encryption on outgoing sends (drafts stay editable until sent).
	if !includeBcc {
		secured, sec, serr := e.applyOutgoingSecurity(fromEmail, req, raw)
		if serr != nil {
			return "", "", nil, nil, serr
		}
		raw = secured
		compSec = sec
	}
	return fromEmail, msgID, raw, compSec, nil
}

func (e *Engine) resolveOutgoingCryptoTech(fromEmail string, req backend.ComposeRequest) string {
	tech := strings.ToLower(strings.TrimSpace(req.CryptoTech))
	if tech == "pgp" || tech == "openpgp" {
		return "pgp"
	}
	if tech == "smime" {
		return "smime"
	}
	hasPGP := e.pgp != nil && e.pgp.HasIdentity(fromEmail)
	hasSMIME := e.smime != nil && e.smime.HasIdentity(fromEmail)
	if req.Encrypt {
		rcptAddrs := ExtractAddresses(req.To, req.CC, req.BCC)
		if len(rcptAddrs) > 0 {
			smimeReady := false
			if e.smime != nil {
				if _, missing := e.smime.LookupRecipientCerts(rcptAddrs); len(missing) == 0 {
					smimeReady = true
				}
			}
			pgpReady := false
			if e.pgp != nil {
				if _, missing := e.pgp.LookupRecipientKeys(rcptAddrs); len(missing) == 0 {
					pgpReady = true
				}
			}
			if smimeReady && pgpReady {
				if hasSMIME {
					return "smime"
				}
				if hasPGP {
					return "pgp"
				}
				return "smime"
			}
			if smimeReady {
				return "smime"
			}
			if pgpReady {
				return "pgp"
			}
		}
	}
	if hasSMIME {
		return "smime"
	}
	if hasPGP {
		return "pgp"
	}
	return "smime"
}

func (e *Engine) applyOutgoingSecurity(fromEmail string, req backend.ComposeRequest, raw []byte) ([]byte, *backend.ComposeSecurity, error) {
	tech := e.resolveOutgoingCryptoTech(fromEmail, req)
	explicitTech := strings.TrimSpace(req.CryptoTech) != ""
	if tech == "pgp" {
		if e.pgp == nil {
			if req.Encrypt || req.Sign == "on" || explicitTech {
				return nil, nil, fmt.Errorf("OpenPGP ist nicht initialisiert")
			}
			return raw, nil, nil
		}
		wantSign := req.Sign == "on" || (req.Sign == "" && e.pgp.HasIdentity(fromEmail))
		var signer *openpgp.Entity
		if wantSign {
			var lerr error
			signer, lerr = e.pgp.LoadIdentity(fromEmail)
			if lerr != nil {
				return nil, nil, lerr
			}
		}
		if req.Encrypt {
			rcptAddrs := ExtractAddresses(req.To, req.CC, req.BCC)
			keys, missing := e.pgp.LookupRecipientKeys(rcptAddrs)
			if len(missing) > 0 {
				return nil, nil, fmt.Errorf("OpenPGP-Verschlüsselung nicht möglich — fehlender oder ungültiger Public Key für: %s", strings.Join(missing, ", "))
			}
			if selfKeys, _ := e.pgp.LookupRecipientKeys([]string{fromEmail}); len(selfKeys) > 0 {
				keys = append(keys, selfKeys...)
			}
			optSigner := signer
			if !wantSign {
				optSigner = nil
			}
			encRaw, err := pgp.EncryptMIME(raw, keys, optSigner)
			if err != nil {
				return nil, nil, err
			}
			return encRaw, &backend.ComposeSecurity{Technology: "OpenPGP", Signed: optSigner != nil, Encrypted: true}, nil
		}
		if wantSign && signer != nil {
			signedRaw, err := pgp.SignMIME(raw, signer)
			if err != nil {
				return nil, nil, err
			}
			return signedRaw, &backend.ComposeSecurity{Technology: "OpenPGP", Signed: true, Encrypted: false}, nil
		}
		return raw, nil, nil
	}

	if e.smime == nil {
		if req.Encrypt || req.Sign == "on" || explicitTech {
			return nil, nil, fmt.Errorf("S/MIME ist nicht initialisiert")
		}
		return raw, nil, nil
	}
	wantSign := req.Sign == "on" || (req.Sign == "" && e.smime.HasIdentity(fromEmail))
	signed := false
	if wantSign {
		id, lerr := e.smime.LoadIdentity(fromEmail)
		if lerr != nil {
			return nil, nil, lerr
		}
		signedRaw, serr := smime.SignMIME(raw, id)
		if serr != nil {
			return nil, nil, serr
		}
		raw = signedRaw
		signed = true
	}
	if req.Encrypt {
		rcptAddrs := ExtractAddresses(req.To, req.CC, req.BCC)
		certs, missing := e.smime.LookupRecipientCerts(rcptAddrs)
		if len(missing) > 0 {
			return nil, nil, fmt.Errorf("S/MIME-Verschlüsselung nicht möglich — fehlendes Zertifikat für: %s", strings.Join(missing, ", "))
		}
		if selfCerts, _ := e.smime.LookupRecipientCerts([]string{fromEmail}); len(selfCerts) > 0 {
			certs = append(certs, selfCerts...)
		}
		encRaw, eerr := smime.EncryptMIME(raw, certs)
		if eerr != nil {
			return nil, nil, eerr
		}
		raw = encRaw
	}
	if signed || req.Encrypt {
		return raw, &backend.ComposeSecurity{Technology: "S/MIME", Signed: signed, Encrypted: req.Encrypt}, nil
	}
	return raw, nil, nil
}

// deleteDraftIfExists removes a superseded or sent draft from IMAP and local SQLite (best-effort).
// Refuses to delete messages outside the account's Drafts folder.
func (e *Engine) deleteDraftIfExists(ctx context.Context, accountID, draftID string) {
	draftID = strings.TrimSpace(draftID)
	if draftID == "" {
		return
	}
	m, err := e.store.GetMessage(ctx, draftID)
	if err != nil {
		return
	}
	if accountID != "" && m.AccountID != accountID {
		return
	}
	// Safety check: only ever permanently delete messages that reside in a Drafts folder.
	isDraftFolder := false
	if f, ok := e.store.FindFolderByIDOrPath(ctx, m.AccountID, m.FolderPath); ok {
		if strings.EqualFold(f.Type, "drafts") || slices.Contains(f.SpecialUse, "drafts") {
			isDraftFolder = true
		}
	}
	if !isDraftFolder {
		base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(m.FolderPath, "\\", "/"))))
		if base == "drafts" || base == "entwürfe" || base == "entwuerfe" {
			isDraftFolder = true
		}
	}
	if !isDraftFolder {
		return
	}
	if acc, ok := e.findAccount(m.AccountID); ok && m.UID > 0 {
		if err := e.applyMessageActionIMAP(ctx, acc, m, nil, nil, "", true); err != nil {
			// Keep local copy so UI doesn't hide an un-deleted draft on IMAP.
			return
		}
	}
	_ = e.store.DeleteMessage(ctx, m.ID)
}

func (e *Engine) rpcComposeDraft(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.ComposeRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	idemKey := ""
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		idemKey = "draft:" + strings.TrimSpace(req.IdempotencyKey)
		if prev, ok := e.store.GetIdempotency(ctx, idemKey); ok {
			return prev, nil
		}
	}
	acc, err := e.pickOutgoingAccount(req.AccountID)
	if err != nil {
		return nil, err
	}
	_, msgID, raw, _, err := e.buildComposeRaw(ctx, acc, req, true)
	if err != nil {
		return nil, err
	}
	draftsPath := "Drafts"
	draftsFolderID := FolderID(acc.ID, draftsPath)
	if f, ok := e.store.FindFolderByType(ctx, acc.ID, "drafts"); ok {
		draftsPath = f.Path
		draftsFolderID = f.ID
	}
	uid, err := e.appendMessageIMAP(ctx, acc, draftsPath, raw, []imap.Flag{imap.FlagDraft, imap.FlagSeen}, msgID)
	if err != nil {
		return nil, err
	}
	newDraftID := ""
	if uid > 0 {
		now := time.Now().UTC()
		sm := StoredMessage{
			ID:         MessageStoreID(acc.ID, draftsPath, uid),
			AccountID:  acc.ID,
			FolderID:   draftsFolderID,
			FolderPath: draftsPath,
			UID:        uid,
			MessageID:  msgID,
			DateISO:    now.Format(time.RFC3339),
			DateUnix:   now.Unix(),
			Read:       true,
			Size:       int64(len(raw)),
		}
		mergeParsedIntoStored(&sm, raw)
		if uerr := e.store.UpsertMessage(ctx, sm); uerr == nil {
			newDraftID = sm.ID
		}
	}
	// Only remove the previous draft AFTER the new draft is safely stored on IMAP.
	if req.DraftMessageID != "" && req.DraftMessageID != newDraftID {
		e.deleteDraftIfExists(ctx, acc.ID, req.DraftMessageID)
	}
	e.emitMailSync(acc.ID)

	res, _ := marshalJSON(map[string]any{"ok": true, "messageId": msgID, "draftId": newDraftID, "folder": draftsPath, "windowOpened": false})
	if idemKey != "" {
		e.store.PutIdempotency(ctx, idemKey, res)
	}
	return res, nil
}

// rpcComposeDiscardDraft deletes the draft a discarded compose window auto-saved. Like every
// draft cleanup it only ever deletes mails in a Drafts folder.
func (e *Engine) rpcComposeDiscardDraft(ctx context.Context, params any) (json.RawMessage, error) {
	var req struct {
		AccountID string `json:"accountId"`
		DraftID   string `json:"draftId"`
	}
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.DraftID) == "" {
		return nil, fmt.Errorf("invalid_argument: draftId fehlt")
	}
	e.deleteDraftIfExists(ctx, req.AccountID, req.DraftID)
	if m, err := e.store.GetMessage(ctx, req.DraftID); err == nil {
		e.emitMailSync(m.AccountID)
		return marshalJSON(map[string]any{"ok": true, "deleted": false})
	}
	if req.AccountID != "" {
		e.emitMailSync(req.AccountID)
	}
	return marshalJSON(map[string]any{"ok": true, "deleted": true})
}

// scheduleComposeSend queues a "send later" mail in the outbox, where the outbox flush sends it
// once req.SendAt has come (it survives restarts there). The draft it was written in goes, as
// on sending; taking it back out of the outbox makes a draft again.
func (e *Engine) scheduleComposeSend(ctx context.Context, accountID, fromEmail, msgID string, recipients []string, raw []byte, req backend.ComposeRequest, compSec *backend.ComposeSecurity, idemKey string) (json.RawMessage, error) {
	obID := "ob-" + randomHex(8)
	if err := e.store.EnqueueOutbox(ctx, OutboxItem{
		ID:          obID,
		AccountID:   accountID,
		FromEmail:   fromEmail,
		Recipients:  recipients,
		Subject:     req.Subject,
		Status:      "queued",
		RawEML:      raw,
		NextRetryAt: req.SendAt,
		ScheduledAt: req.SendAt,
	}); err != nil {
		return nil, err
	}
	postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer postCancel()
	if req.DraftMessageID != "" {
		e.deleteDraftIfExists(postCtx, accountID, req.DraftMessageID)
	}
	e.emitOutboxChanged()
	e.emitMailSync(accountID)
	payload := map[string]any{"ok": true, "scheduled": true, "scheduledAt": req.SendAt, "outboxId": obID, "messageId": msgID}
	if compSec != nil {
		payload["security"] = compSec
	}
	res, _ := marshalJSON(payload)
	if idemKey != "" {
		e.store.PutIdempotency(postCtx, idemKey, res)
	}
	return res, nil
}

func (e *Engine) rpcComposeSend(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.ComposeRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	idemKey := ""
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		idemKey = "send:" + strings.TrimSpace(req.IdempotencyKey)
		if prev, ok := e.store.GetIdempotency(ctx, idemKey); ok {
			return prev, nil
		}
	}
	acc, err := e.pickOutgoingAccount(req.AccountID)
	if err != nil {
		return nil, err
	}
	pass, err := e.accountPassword(acc.ID)
	if err != nil {
		return nil, fmt.Errorf("kein Passwort für %s gespeichert", acc.Email)
	}
	if bad := InvalidAddresses(req.To, req.CC, req.BCC); len(bad) > 0 {
		return nil, fmt.Errorf("invalid_argument: keine gültige E-Mail-Adresse: %s", strings.Join(bad, ", "))
	}
	recipients := ExtractAddresses(req.To, req.CC, req.BCC)
	if len(recipients) == 0 {
		return nil, fmt.Errorf("invalid_argument: bitte mindestens einen Empfänger angeben")
	}
	fromEmail, msgID, raw, compSec, err := e.buildComposeRaw(ctx, acc, req, false)
	if err != nil {
		return nil, err
	}
	sendAct := ActivityEntry{Kind: ActivitySend, AccountID: acc.ID, MessageID: msgID, Subject: req.Subject, Peer: strings.Join(req.To, ", ")}
	if req.SendAt > time.Now().Unix() {
		res, err := e.scheduleComposeSend(ctx, acc.ID, fromEmail, msgID, recipients, raw, req, compSec, idemKey)
		if err == nil {
			a := sendAct
			a.Kind, a.Target = ActivitySchedule, time.Unix(req.SendAt, 0).Format(time.RFC3339)
			e.logActivity(ctx, a)
		}
		return res, err
	}
	if err := SendSMTP(ctx, acc, pass, fromEmail, recipients, raw); err != nil {
		if isTransientNetworkError(err) {
			obID := "ob-" + randomHex(8)
			qCtx, qCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer qCancel()
			if qerr := e.store.EnqueueOutbox(qCtx, OutboxItem{
				ID:             obID,
				AccountID:      acc.ID,
				FromEmail:      fromEmail,
				Recipients:     recipients,
				Subject:        req.Subject,
				DraftMessageID: req.DraftMessageID,
				Status:         OutboxStatusQueued,
				RawEML:         raw,
				LastError:      err.Error(),
			}); qerr == nil {
				a := sendAct
				a.Target = "outbox"
				e.logActivity(qCtx, a)
				e.emitOutboxChanged()
				resPayload := map[string]any{"ok": true, "queued": true, "outboxId": obID, "messageId": msgID}
				if compSec != nil {
					resPayload["security"] = compSec
				}
				res, _ := marshalJSON(resPayload)
				if idemKey != "" {
					e.store.PutIdempotency(qCtx, idemKey, res)
				}
				return res, nil
			}
		}
		return nil, err
	}
	// Post-SMTP housekeeping uses a detached short timeout so client cancellation right after
	// SMTP acceptance cannot skip idempotency persistence or leave stale drafts behind.
	postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer postCancel()

	// Best-effort APPEND to the account's Sent folder + immediate local SQLite upsert.
	sentErr := e.appendToSentFolder(postCtx, acc, raw, msgID)
	// Clean up the draft that was just sent.
	if req.DraftMessageID != "" {
		e.deleteDraftIfExists(postCtx, acc.ID, req.DraftMessageID)
	}
	e.logActivity(postCtx, sendAct)
	e.emitMailSync(acc.ID)

	resPayload := map[string]any{"ok": true, "messageId": msgID, "sent": true, "sentCopyFailed": sentErr != nil}
	if compSec != nil {
		resPayload["security"] = compSec
	}
	res, _ := marshalJSON(resPayload)
	if idemKey != "" {
		e.store.PutIdempotency(postCtx, idemKey, res)
	}
	return res, nil
}

// appendToSentFolder appends a sent RFC 5322 message to the account's Sent folder via IMAP
// and immediately caches it in local SQLite so it appears in Sent and conversation threads right away.
func (e *Engine) appendToSentFolder(ctx context.Context, acc config.DirectAccount, raw []byte, msgID string) error {
	if strings.TrimSpace(msgID) == "" {
		if parsed, err := ParseRawMessage(raw); err == nil {
			msgID = parsed.MessageID
		}
	}
	sentPath := "Sent"
	sentFolderID := FolderID(acc.ID, sentPath)
	if f, ok := e.store.FindFolderByType(ctx, acc.ID, "sent"); ok {
		sentPath = f.Path
		sentFolderID = f.ID
	}
	uid, err := e.appendMessageIMAP(ctx, acc, sentPath, raw, []imap.Flag{imap.FlagSeen}, msgID)
	if err != nil {
		return err
	}
	if uid > 0 {
		now := time.Now().UTC()
		sm := StoredMessage{
			ID:         MessageStoreID(acc.ID, sentPath, uid),
			AccountID:  acc.ID,
			FolderID:   sentFolderID,
			FolderPath: sentPath,
			UID:        uid,
			MessageID:  msgID,
			DateISO:    now.Format(time.RFC3339),
			DateUnix:   now.Unix(),
			Read:       true,
			Size:       int64(len(raw)),
		}
		mergeParsedIntoStored(&sm, raw)
		_ = e.store.UpsertMessage(ctx, sm)
	}
	return nil
}

// --- Calendar RPCs ---

func (e *Engine) rpcCalendarList(ctx context.Context) (json.RawMessage, error) {
	stored, err := e.store.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]backend.Calendar, 0, len(stored))
	for _, c := range stored {
		out = append(out, backend.Calendar{
			ID:       c.ID,
			Name:     c.Name,
			Type:     c.Source,
			ReadOnly: c.ReadOnly,
			Color:    c.Color,
		})
	}
	return marshalJSON(map[string]any{"supported": true, "calendars": out})
}

func (e *Engine) rpcCalendarEvents(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		Start       string   `json:"start"`
		End         string   `json:"end"`
		CalendarIDs []string `json:"calendarIds"`
		Limit       int      `json:"limit"`
	}
	_ = decodeParams(params, &p)
	rawEvents, err := e.store.ListRawEvents(ctx, p.CalendarIDs)
	if err != nil {
		return nil, err
	}
	var startT, endT time.Time
	if p.Start != "" {
		startT = parseFlexibleEventTime(p.Start, 0)
	}
	if p.End != "" {
		endT = parseFlexibleEventTime(p.End, 0)
	}
	expanded := ExpandEventsInWindow(rawEvents, startT, endT, p.Limit)
	if expanded == nil {
		expanded = []backend.CalendarEvent{}
	}
	e.markNotifiable(expanded)
	e.fillOwnResponseStatus(expanded)
	return marshalJSON(backend.CalendarEventsResponse{
		Supported: true,
		Events:    expanded,
	})
}

func (e *Engine) rpcCalendarCreate(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.CreateCalendarEventRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Start) == "" {
		return nil, fmt.Errorf("invalid_argument: Titel und Startzeit sind erforderlich")
	}
	calID := req.CalendarID
	if calID == "" {
		calID = LocalCalendarID
	}
	cal, err := e.store.GetCalendar(ctx, calID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", calID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: Kalender %q ist schreibgeschützt", cal.Name)
	}

	var se StoredEvent
	inviteErr := ""
	if cal.Source == "google" {
		req.Attendees = cleanAttendees(req.Attendees, "")
		se, err = e.createGoogleEvent(ctx, cal, req)
		if err != nil {
			return nil, err
		}
	} else {
		st := parseFlexibleEventTime(req.Start, time.Now().Unix())
		en := parseFlexibleEventTime(req.End, st.Add(time.Hour).Unix())
		if !en.After(st) {
			if req.AllDay {
				en = st.AddDate(0, 0, 1)
			} else {
				en = st.Add(time.Hour)
			}
		}
		startISO, endISO := st.Format(time.RFC3339), en.Format(time.RFC3339)
		if req.AllDay {
			startISO, endISO = st.Format("2006-01-02"), en.Format("2006-01-02")
		}
		rruleStr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.RecurrenceRule), "RRULE:"))
		uid := fmt.Sprintf("evt-%d@mailcove.local", time.Now().UnixNano())
		se = StoredEvent{
			ID:           cal.ID + "::" + uid,
			CalendarID:   cal.ID,
			CalendarName: cal.Name,
			ExternalID:   uid,
			UID:          uid,
			Title:        strings.TrimSpace(req.Title),
			StartISO:     startISO,
			EndISO:       endISO,
			StartUnix:    st.Unix(),
			EndUnix:      en.Unix(),
			AllDay:       req.AllDay,
			Location:     strings.TrimSpace(req.Location),
			Description:  strings.TrimSpace(req.Description),
			RRule:        rruleStr,
			IsRecurring:  rruleStr != "",
			Status:       "confirmed",
			ReminderMin:  cleanReminderMinutes(req.ReminderMinutes),
		}
		if len(req.Attendees) > 0 {
			// Without an account to send from, the attendees are only noted (no invitation).
			org, oerr := e.organizerFor(req.AccountID)
			if oerr != nil && req.SendInvites {
				return nil, oerr
			}
			se.Organizer = org
			se.Attendees = cleanAttendees(req.Attendees, parseAttendeeAddress(org).Email)
			for i := range se.Attendees {
				se.Attendees[i].Status = "needsAction"
			}
		}
		if cal.Source == "caldav" {
			se, err = e.pushCalDAVEvent(ctx, cal, se)
			if err != nil {
				return nil, err
			}
		} else if err := e.store.UpsertEvent(ctx, se); err != nil {
			return nil, err
		}
		if req.SendInvites {
			if err := e.mailEventToAttendees(ctx, se, "REQUEST", se.Attendees, false); err != nil {
				inviteErr = err.Error()
			}
		}
	}
	e.emitCalendarChanged()
	out := storedEventToBridge(se)
	evs := []backend.CalendarEvent{out}
	e.markNotifiable(evs)
	evs[0].InviteError = inviteErr
	return marshalJSON(map[string]any{"event": evs[0]})
}

// cleanReminderMinutes keeps a reminder to none, the default or up to a week before the start.
func cleanReminderMinutes(m int) int {
	switch {
	case m < 0:
		return ReminderNone
	case m > 7*24*60:
		return 7 * 24 * 60
	}
	return m
}

func (e *Engine) rpcCalendarUpdate(ctx context.Context, params any) (json.RawMessage, error) {
	var p map[string]any
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	calID, _ := p["calendarId"].(string)
	eventID, _ := p["eventId"].(string)
	if eventID == "" {
		eventID, _ = p["id"].(string)
	}
	cal, err := e.store.GetCalendar(ctx, calID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", calID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: calendar %q", cal.Name)
	}
	ev, err := e.store.GetEvent(ctx, calID, eventID)
	if err != nil {
		return nil, fmt.Errorf("not_found: event %q", eventID)
	}
	if v, ok := p["title"].(string); ok {
		ev.Title = strings.TrimSpace(v)
	}
	if v, ok := p["location"].(string); ok {
		ev.Location = strings.TrimSpace(v)
	}
	if v, ok := p["description"].(string); ok {
		ev.Description = strings.TrimSpace(v)
	}
	if v, ok := p["allDay"].(bool); ok {
		ev.AllDay = v
	}
	if v, ok := p["rrule"].(string); ok {
		rr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "RRULE:"))
		ev.RRule = rr
		ev.IsRecurring = rr != ""
	} else if v, ok := p["recurrenceRule"].(string); ok {
		rr := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "RRULE:"))
		ev.RRule = rr
		ev.IsRecurring = rr != ""
	}
	if v, ok := p["reminderMinutes"].(float64); ok {
		ev.ReminderMin = cleanReminderMinutes(int(v))
	}
	notify, _ := p["notify"].(bool)
	accountID, _ := p["accountId"].(string)
	oldAttendees := ev.Attendees
	newAttendees, attendeesSet := attendeesFromParam(p["attendees"])
	canNotify := e.isOwnOrganizer(ev.Organizer, e.ownEmailSet())
	if v, ok := p["start"].(string); ok && v != "" {
		st := parseFlexibleEventTime(v, ev.StartUnix)
		ev.StartUnix = st.Unix()
		if ev.AllDay {
			ev.StartISO = st.Format("2006-01-02")
		} else {
			ev.StartISO = st.Format(time.RFC3339)
		}
	}
	if v, ok := p["end"].(string); ok && v != "" {
		en := parseFlexibleEventTime(v, ev.EndUnix)
		ev.EndUnix = en.Unix()
		if ev.AllDay {
			ev.EndISO = en.Format("2006-01-02")
		} else {
			ev.EndISO = en.Format(time.RFC3339)
		}
	}

	var removed []backend.EventAttendee
	if cal.Source != "google" {
		if attendeesSet && canNotify {
			if ev.Organizer == "" && len(newAttendees) > 0 {
				org, oerr := e.organizerFor(accountID)
				if oerr != nil && notify {
					return nil, oerr
				}
				ev.Organizer = org
			}
			ev.Attendees = keepAttendeeAnswers(oldAttendees, cleanAttendees(newAttendees, parseAttendeeAddress(ev.Organizer).Email))
			removed = removedAttendees(oldAttendees, ev.Attendees)
			if len(ev.Attendees) == 0 && len(removed) == 0 {
				ev.Organizer = ""
			}
		}
		notify = notify && canNotify && (len(ev.Attendees) > 0 || len(removed) > 0)
		if notify {
			ev.Sequence++
		}
	}

	inviteErr := ""
	switch cal.Source {
	case "google":
		var atts *[]backend.EventAttendee
		if attendeesSet {
			clean := keepAttendeeAnswers(oldAttendees, cleanAttendees(newAttendees, ""))
			atts = &clean
		}
		ev, err = e.updateGoogleEvent(ctx, cal, ev, atts, notify)
		if err != nil {
			return nil, err
		}
	case "caldav":
		ev, err = e.pushCalDAVEvent(ctx, cal, ev)
		if err != nil {
			return nil, err
		}
	default:
		if err := e.store.UpsertEvent(ctx, ev); err != nil {
			return nil, err
		}
	}
	if notify && cal.Source != "google" {
		// Everybody still invited gets the new version; whoever was taken off a cancellation.
		var errs []string
		if len(ev.Attendees) > 0 {
			if err := e.mailEventToAttendees(ctx, ev, "REQUEST", ev.Attendees, true); err != nil {
				errs = append(errs, err.Error())
			}
		}
		if len(removed) > 0 {
			if err := e.mailEventToAttendees(ctx, ev, "CANCEL", removed, false); err != nil {
				errs = append(errs, err.Error())
			}
		}
		inviteErr = strings.Join(errs, "; ")
	}
	e.emitCalendarChanged()
	evs := []backend.CalendarEvent{storedEventToBridge(ev)}
	e.markNotifiable(evs)
	evs[0].InviteError = inviteErr
	return marshalJSON(map[string]any{"event": evs[0]})
}

func (e *Engine) rpcCalendarDelete(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		CalendarID   string `json:"calendarId"`
		EventID      string `json:"eventId"`
		ID           string `json:"id"`
		RecurrenceID string `json:"recurrenceId"`
		Scope        string `json:"scope"`
		Notify       bool   `json:"notify"`
	}
	_ = decodeParams(params, &p)
	if p.EventID == "" {
		p.EventID = p.ID
	}
	cal, err := e.store.GetCalendar(ctx, p.CalendarID)
	if err != nil {
		return nil, fmt.Errorf("not_found: calendar %q", p.CalendarID)
	}
	if cal.ReadOnly {
		return nil, fmt.Errorf("read_only: calendar %q", cal.Name)
	}
	ev, err := e.store.GetEvent(ctx, p.CalendarID, p.EventID)
	if err != nil {
		return nil, fmt.Errorf("not_found: event %q", p.EventID)
	}

	ownOrganizer := e.isOwnOrganizer(ev.Organizer, e.ownEmailSet())
	notify := p.Notify && len(ev.Attendees) > 0 && ownOrganizer
	// An invitation from someone else: notify declines it towards the organizer first, so a
	// failed answer leaves the event in place.
	decline := p.Notify && !ownOrganizer && ev.Organizer != ""
	if decline {
		what := ev
		if ev.RRule != "" && p.RecurrenceID != "" && p.Scope != backend.ScopeSeries {
			what = occurrenceOf(ev, p.RecurrenceID)
		}
		if err := e.declineEvent(ctx, cal, what); err != nil {
			return nil, fmt.Errorf("Absage an den Organisator fehlgeschlagen: %w", err)
		}
	}
	// cancel mails the attendees of a local or CalDAV event that it is off (Google does it).
	cancel := func(what StoredEvent) map[string]any {
		res := map[string]any{"ok": true}
		if !notify || cal.Source == "google" {
			return res
		}
		what.Sequence++
		if err := e.mailEventToAttendees(ctx, what, "CANCEL", what.Attendees, false); err != nil {
			res["inviteError"] = err.Error()
		}
		return res
	}

	// Deleting a single occurrence of a recurring event never deletes the whole series.
	if ev.RRule != "" && p.RecurrenceID != "" && p.Scope != backend.ScopeSeries {
		if cal.Source == "google" {
			if err := e.deleteGoogleEventOccurrence(ctx, cal, ev, p.RecurrenceID, notify); err != nil {
				return nil, err
			}
			e.emitCalendarChanged()
			return marshalJSON(map[string]any{"ok": true})
		}
		if !slices.Contains(ev.ExDates, p.RecurrenceID) {
			ev.ExDates = append(ev.ExDates, p.RecurrenceID)
		}
		if cal.Source == "caldav" {
			if _, err := e.pushCalDAVEvent(ctx, cal, ev); err != nil {
				return nil, err
			}
		} else if err := e.store.UpsertEvent(ctx, ev); err != nil {
			return nil, err
		}
		e.emitCalendarChanged()
		return marshalJSON(cancel(occurrenceOf(ev, p.RecurrenceID)))
	}

	switch cal.Source {
	case "google":
		if err := e.deleteGoogleEvent(ctx, cal, ev, notify); err != nil {
			return nil, err
		}
	case "caldav":
		if err := e.deleteCalDAVEvent(ctx, cal, ev); err != nil {
			return nil, err
		}
	default:
		if err := e.store.DeleteEvent(ctx, p.CalendarID, ev.ID); err != nil {
			return nil, err
		}
	}
	e.emitCalendarChanged()
	return marshalJSON(cancel(ev))
}

// --- Contacts RPCs ---

func (e *Engine) rpcContactsSearch(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		Query string `json:"q"`
	}
	_ = decodeParams(params, &p)
	contacts, err := e.store.SearchContacts(ctx, p.Query)
	if err != nil {
		return nil, err
	}
	if contacts == nil {
		contacts = []backend.ContactRecord{}
	}
	books := []backend.AddressBook{{
		ID:       LocalAddressBookID,
		Name:     LocalAddressBookName,
		ReadOnly: false,
		Type:     "local",
	}}
	cfg := e.loadConfig()
	for _, cd := range cfg.Direct.CardDAVAccounts {
		if !cd.Enabled {
			continue
		}
		books = append(books, backend.AddressBook{
			ID:       "carddav:" + cd.ID,
			Name:     cd.Name,
			ReadOnly: false,
			Type:     "carddav",
		})
	}
	return marshalJSON(backend.ContactsSearchResponse{
		Supported:    true,
		AddressBooks: books,
		Contacts:     contacts,
	})
}

func (e *Engine) rpcContactsUpsert(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.ContactUpsertRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	rec, action, err := e.store.UpsertContact(ctx, req)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(rec.AddressBookID, "carddav:") {
		if derr := e.pushCardDAVContact(ctx, rec); derr != nil {
			return nil, derr
		}
	}
	return marshalJSON(backend.ContactUpsertResponse{
		OK:      true,
		Action:  action,
		Contact: rec,
	})
}

// --- Filter RPCs ---

func (e *Engine) rpcFiltersList(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeParams(params, &p)
	stored, err := e.store.ListFilters(ctx, p.AccountID)
	if err != nil {
		return nil, err
	}
	out := make([]triage.NativeFilter, 0, len(stored))
	for _, f := range stored {
		out = append(out, storedFilterToNative(f))
	}
	return marshalJSON(backend.FilterListResponse{
		Supported: true,
		Filters:   out,
	})
}

func (e *Engine) rpcFiltersUpsert(ctx context.Context, params any) (json.RawMessage, error) {
	var req backend.FilterUpsertRequest
	if err := decodeParams(params, &req); err != nil {
		return nil, err
	}
	saved, err := e.store.UpsertFilter(ctx, req)
	if err != nil {
		return nil, err
	}
	return marshalJSON(backend.FilterUpsertResponse{
		OK:     true,
		Filter: storedFilterToNative(saved),
	})
}

func (e *Engine) rpcFiltersRun(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID   string   `json:"accountId"`
		FilterNames []string `json:"filterNames"`
	}
	_ = decodeParams(params, &p)
	acc, ok := e.findAccount(p.AccountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", p.AccountID)
	}
	allFolders, err := e.store.listFoldersMeta(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	var sourceFolders []StoredFolder
	for _, f := range allFolders {
		if isFilterSourceFolder(f) {
			sourceFolders = append(sourceFolders, f)
		}
	}
	if len(sourceFolders) == 0 {
		return marshalJSON(backend.FilterRunResponse{OK: true, Executed: 0})
	}
	filters, err := e.store.ListFilters(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	nameSet := map[string]bool{}
	for _, n := range p.FilterNames {
		nameSet[strings.ToLower(strings.TrimSpace(n))] = true
	}
	type fltKey struct {
		folderPath  string
		read        bool
		flagged     bool
		copyTargets string
		moveTarget  string
		permDel     bool
	}
	var ops []folderBatchOp
	opIdx := map[fltKey]int{}
	ruleOf := map[string]string{} // the first rule that matched each mail, for the activity log
	junkFolderPath := ""
	if jf, ok := e.store.FindFolderByType(ctx, acc.ID, "junk"); ok {
		junkFolderPath = jf.Path
	} else {
		junkFolderPath = e.resolveTargetFolderPath(ctx, acc.ID, "Junk")
	}

	const filterRunPageSize = 500
	const filterRunMaxPerFolder = 10000
	for _, sf := range sourceFolders {
		for offset := 0; offset < filterRunMaxPerFolder; offset += filterRunPageSize {
			msgs, _, merr := e.store.ListMessages(ctx, MessageQuery{
				AccountID: acc.ID,
				FolderID:  sf.ID,
				Limit:     filterRunPageSize,
				Offset:    offset,
			})
			if merr != nil {
				return nil, merr
			}
			if len(msgs) == 0 {
				break
			}
			for _, m := range msgs {
				var readSet, flagSet bool
				var copyTargets []string
				copySeen := map[string]bool{}
				var moveTarget string
				var permDel bool
				matchedAny := false
				for _, flt := range filters {
					if !flt.Enabled {
						continue
					}
					if len(nameSet) > 0 && !nameSet[strings.ToLower(flt.Name)] {
						continue
					}
					if !matchFilterAgainstMessage(flt, m) {
						continue
					}
					if ruleOf[m.ID] == "" {
						ruleOf[m.ID] = flt.Name
					}
					stop := false
					for _, act := range flt.Actions {
						switch act.Type {
						case "markRead":
							readSet = true
							matchedAny = true
						case "addStar":
							flagSet = true
							matchedAny = true
						case "copyToFolder":
							ct := e.resolveTargetFolderPath(ctx, acc.ID, act.TargetFolderPath)
							if ct != "" && !strings.EqualFold(ct, m.FolderPath) {
								low := strings.ToLower(ct)
								if !copySeen[low] {
									copySeen[low] = true
									copyTargets = append(copyTargets, ct)
								}
								matchedAny = true
							}
						case "junk":
							if junkFolderPath != "" {
								moveTarget = junkFolderPath
								readSet = true
								matchedAny = true
								stop = true
							}
						case "moveToFolder":
							moveTarget = e.resolveTargetFolderPath(ctx, acc.ID, act.TargetFolderPath)
							if tf, ok := e.store.FindFolderByType(ctx, acc.ID, "trash"); ok && strings.EqualFold(moveTarget, tf.Path) {
								readSet = true
							}
							matchedAny = true
							stop = true
						case "delete":
							permDel = true
							matchedAny = true
							stop = true
						case "stopExecution":
							stop = true
						}
						if stop {
							break
						}
					}
					if stop {
						break
					}
				}
				copied := len(copyTargets) > 0
				moved := moveTarget != "" && !strings.EqualFold(moveTarget, m.FolderPath)
				if !matchedAny || (!readSet && !flagSet && !copied && !moved && !permDel) {
					continue
				}
				// Skip no-op read/flag updates when message is not moving/copying/deleting and already has those flags.
				if !copied && !moved && !permDel && (!readSet || m.Read) && (!flagSet || m.Flagged) {
					continue
				}
				k := fltKey{
					folderPath:  m.FolderPath,
					read:        readSet,
					flagged:     flagSet,
					copyTargets: strings.Join(copyTargets, "\x00"),
					moveTarget:  moveTarget,
					permDel:     permDel,
				}
				idx, ok := opIdx[k]
				if !ok {
					idx = len(ops)
					opIdx[k] = idx
					var rPtr, fPtr *bool
					if readSet {
						t := true
						rPtr = &t
					}
					if flagSet {
						t := true
						fPtr = &t
					}
					ops = append(ops, folderBatchOp{
						FolderPath:      m.FolderPath,
						Read:            rPtr,
						Flagged:         fPtr,
						CopyTargetPaths: copyTargets,
						MoveTargetPath:  moveTarget,
						PermanentDelete: permDel,
					})
				}
				ops[idx].Messages = append(ops[idx].Messages, m)
			}
			if len(msgs) < filterRunPageSize {
				break
			}
		}
	}

	executed := 0
	var firstErr error
	var ruleActs []ActivityEntry
	defer func() { e.logActivity(ctx, ruleActs...) }()
	if len(ops) > 0 {
		results := e.applyBatchActionsIMAP(ctx, acc, ops)
		for i, op := range ops {
			res := results[i]
			if res.Err != nil && firstErr == nil {
				firstErr = res.Err
			}
			moved := op.MoveTargetPath != "" && !strings.EqualFold(op.MoveTargetPath, op.FolderPath)
			for _, m := range op.Messages {
				if res.Err != nil && (m.UID == 0 || !res.SucceededUIDs[m.UID]) {
					continue
				}
				if moved || op.PermanentDelete {
					_ = e.store.DeleteMessage(ctx, m.ID)
				} else {
					_ = e.store.UpdateMessageLocal(ctx, m.ID, op.Read, op.Flagged)
				}
				for _, a := range actionActivities(m, op.Read, op.Flagged, false, false, moved, op.PermanentDelete, op.MoveTargetPath, "") {
					if moved && strings.EqualFold(op.MoveTargetPath, junkFolderPath) {
						a.Kind = ActivitySpam
					}
					a.Source, a.SourceName = ActivityByRule, ruleOf[m.ID]
					ruleActs = append(ruleActs, a)
				}
				executed++
			}
		}
	}
	if executed > 0 {
		e.emitMailSync(acc.ID)
	}
	if executed == 0 && firstErr != nil {
		return nil, firstErr
	}
	return marshalJSON(backend.FilterRunResponse{OK: true, Executed: executed})
}

func storedFilterToNative(f StoredFilter) triage.NativeFilter {
	nf := triage.NativeFilter{
		Name:       f.Name,
		AccountID:  f.AccountID,
		Index:      f.Position,
		Enabled:    f.Enabled,
		MatchAll:   f.MatchAll,
		Conditions: f.Conditions,
		Actions:    make([]triage.NativeAction, 0, len(f.Actions)),
	}
	for _, a := range f.Actions {
		nf.Actions = append(nf.Actions, triage.NativeAction{
			Type:             a.Type,
			TargetFolderPath: a.TargetFolderPath,
			TargetFolderURI:  a.TargetFolderURI,
		})
	}
	return nf
}

// DeleteFilter removes a local OmaThunder rule by account and name.
func (e *Engine) DeleteFilter(ctx context.Context, accountID, name string) error {
	return e.store.DeleteFilter(ctx, accountID, name)
}

// ToggleFilter enables or disables a local MailCove rule.
func (e *Engine) ToggleFilter(ctx context.Context, accountID, name string, enabled bool) error {
	_, err := e.store.UpsertFilter(ctx, backend.FilterUpsertRequest{
		Mode:         "toggle",
		AccountID:    accountID,
		Name:         name,
		ExistingName: name,
		Enabled:      enabled,
	})
	return err
}

// MoveFilter shifts a rule's evaluation priority earlier (delta < 0) or later (delta > 0).
func (e *Engine) MoveFilter(ctx context.Context, accountID, name string, delta int) error {
	return e.store.ReorderFilter(ctx, accountID, name, delta)
}

// CallHost implements jobs.Caller so triage scans and archive runs work directly in-process.
func (e *Engine) CallHost(ctx context.Context, method string, params any) (json.RawMessage, error) {
	switch method {
	case "host.triage.collect":
		return e.rpcHostTriageCollect(ctx, params)
	case "host.triage.present":
		return e.rpcHostTriagePresent(ctx, params)
	case "host.triage.apply":
		return e.rpcHostTriageApply(ctx, params)
	case "host.triage.undo":
		return e.rpcHostTriageUndo(ctx, params)
	case "host.archive.candidates":
		return e.rpcHostArchiveCandidates(ctx, params)
	case "host.archive.raw":
		return e.rpcHostArchiveRaw(ctx, params)
	case "host.archive.finish":
		return e.rpcHostArchiveFinish(ctx, params)
	default:
		return nil, fmt.Errorf("not_supported: %s", method)
	}
}

func (e *Engine) rpcHostArchiveCandidates(ctx context.Context, params any) (json.RawMessage, error) {
	var req struct {
		AccountID         string `json:"accountId"`
		Scope             string `json:"scope"`
		FolderPath        string `json:"folderPath"`
		IncludeSubfolders *bool  `json:"includeSubfolders"`
		OlderThanDays     *int   `json:"olderThanDays"`
		OnlyRead          *bool  `json:"onlyRead"`
		ExcludeStarred    *bool  `json:"excludeStarred"`
		MaxMessages       int    `json:"maxMessages"`
	}
	_ = decodeParams(params, &req)
	acc, ok := e.findAccount(req.AccountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", req.AccountID)
	}
	olderDays := 365
	if req.OlderThanDays != nil && *req.OlderThanDays >= 0 {
		olderDays = *req.OlderThanDays
	}
	onlyRead := true
	if req.OnlyRead != nil {
		onlyRead = *req.OnlyRead
	}
	excludeStarred := true
	if req.ExcludeStarred != nil {
		excludeStarred = *req.ExcludeStarred
	}
	maxMsgs := req.MaxMessages
	if maxMsgs <= 0 || maxMsgs > 1000 {
		maxMsgs = 200
	}
	cutoff := time.Now().AddDate(0, 0, -olderDays).Unix()
	folders, err := e.store.ListFolders(ctx, acc.ID)
	if err != nil {
		return nil, err
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "inbox"
	}
	targetPath := strings.Trim(strings.TrimSpace(req.FolderPath), "/")
	incSub := req.IncludeSubfolders == nil || *req.IncludeSubfolders

	var selected []StoredFolder
	for _, f := range folders {
		if f.Type == "trash" || f.Type == "junk" || f.Type == "drafts" {
			continue
		}
		switch scope {
		case "inbox":
			if f.Type == "inbox" || strings.EqualFold(f.Path, "INBOX") {
				selected = append(selected, f)
			}
		case "folder":
			fp := strings.Trim(f.Path, "/")
			if strings.EqualFold(fp, targetPath) || (incSub && targetPath != "" && strings.HasPrefix(strings.ToLower(fp), strings.ToLower(targetPath)+"/")) {
				selected = append(selected, f)
			}
		default: // "all"
			selected = append(selected, f)
		}
	}

	type cand struct {
		MessageID       string `json:"messageId"`
		HeaderMessageID string `json:"headerMessageId"`
		AccountID       string `json:"accountId"`
		AccountName     string `json:"accountName"`
		FolderID        string `json:"folderId"`
		FolderPath      string `json:"folderPath"`
		Subject         string `json:"subject"`
		From            string `json:"from"`
		Date            string `json:"date"`
		Size            int64  `json:"size"`
		Read            bool   `json:"read"`
		Flagged         bool   `json:"flagged"`
	}
	var cands []cand
	totalMatched := 0
	var totalBytes int64
	for _, f := range selected {
		// Query oldest-first directly in SQL with cutoff & read/flagged filters so large folders
		// (>1000 mails) never miss old archive candidates behind newer emails.
		offset := 0
		for {
			msgs, folderTotal, err := e.store.ListMessages(ctx, MessageQuery{
				AccountID:      acc.ID,
				FolderID:       f.ID,
				BeforeUnix:     cutoff,
				OnlyRead:       onlyRead,
				ExcludeFlagged: excludeStarred,
				OldestFirst:    true,
				Limit:          1000,
				Offset:         offset,
				HeadersOnly:    true,
			})
			if err != nil {
				break
			}
			if offset == 0 {
				totalMatched += folderTotal
			}
			for _, m := range msgs {
				totalBytes += m.Size
				if len(cands) < maxMsgs {
					cands = append(cands, cand{
						MessageID:       m.ID,
						HeaderMessageID: m.MessageID,
						AccountID:       acc.ID,
						AccountName:     acc.Name,
						FolderID:        f.ID,
						FolderPath:      f.Path,
						Subject:         m.Subject,
						From:            m.From,
						Date:            m.DateISO,
						Size:            m.Size,
						Read:            m.Read,
						Flagged:         m.Flagged,
					})
				}
			}
			offset += len(msgs)
			if len(msgs) < 1000 || offset >= folderTotal {
				break
			}
		}
	}
	if cands == nil {
		cands = []cand{}
	}
	return marshalJSON(map[string]any{
		"candidates":     cands,
		"totalMatched":   totalMatched,
		"totalBytesAll":  totalBytes,
		"scannedFolders": len(selected),
		"truncated":      totalMatched > len(cands),
	})
}

func (e *Engine) rpcHostArchiveRaw(ctx context.Context, params any) (json.RawMessage, error) {
	var c struct {
		MessageID string `json:"messageId"`
	}
	_ = decodeParams(params, &c)
	m, err := e.store.GetMessage(ctx, c.MessageID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", c.MessageID)
	}
	if len(m.RawEML) == 0 {
		acc, ok := e.findAccount(m.AccountID)
		if !ok {
			return nil, fmt.Errorf("not_found: account %q", m.AccountID)
		}
		fetched, ferr := e.fetchMessageBodyIMAP(ctx, acc, m)
		if ferr != nil {
			return nil, ferr
		}
		m = fetched
	}
	return marshalJSON(map[string]any{
		"messageId": m.ID,
		"base64":    base64.StdEncoding.EncodeToString(m.RawEML),
	})
}

func (e *Engine) rpcHostArchiveFinish(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		MessageID string `json:"messageId"`
		Action    string `json:"action"`
		SkipTrash bool   `json:"skipTrash"`
	}
	_ = decodeParams(params, &p)
	m, err := e.store.GetMessage(ctx, p.MessageID)
	if err != nil {
		return nil, fmt.Errorf("not_found: message %q", p.MessageID)
	}
	acc, ok := e.findAccount(m.AccountID)
	if !ok {
		return nil, fmt.Errorf("not_found: account %q", m.AccountID)
	}
	if p.Action == "delete" {
		var trash string
		if p.SkipTrash {
			if err := e.applyMessageActionIMAP(ctx, acc, m, nil, nil, "", true); err != nil {
				return nil, err
			}
		} else {
			trash = e.resolveTargetFolderPath(ctx, acc.ID, "trash")
			readTrue := true
			if err := e.applyMessageActionIMAP(ctx, acc, m, &readTrue, nil, trash, false); err != nil {
				return nil, err
			}
		}
		_ = e.store.DeleteMessage(ctx, m.ID)
		a := activityFor(ActivityTrash, m)
		if p.SkipTrash {
			a.Kind = ActivityDelete
		} else {
			a.Target = trash
		}
		a.Source = ActivityByAuto
		e.logActivity(ctx, a)
		e.emitMailSync(acc.ID)
	}
	return marshalJSON(map[string]any{"ok": true})
}

// isMessageEncrypted reports whether a cached message carries S/MIME or OpenPGP ciphertext
// whose body and attachment names must never be forwarded to AI triage.
func isMessageEncrypted(m StoredMessage) bool {
	ct := strings.ToLower(strings.TrimSpace(m.Headers["content-type"]))
	if strings.Contains(ct, "multipart/encrypted") ||
		strings.Contains(ct, "application/pkcs7-mime") ||
		strings.Contains(ct, "application/x-pkcs7-mime") {
		return true
	}
	if strings.Contains(m.BodyText, "-----BEGIN PGP MESSAGE-----") {
		return true
	}
	for _, att := range m.Attachments {
		lowName := strings.ToLower(strings.TrimSpace(att.Name))
		lowCT := strings.ToLower(strings.TrimSpace(att.ContentType))
		if lowName == "smime.p7m" || lowName == "encrypted.asc" ||
			strings.Contains(lowCT, "pkcs7-mime") || strings.Contains(lowCT, "pgp-encrypted") {
			return true
		}
	}
	return false
}

func (e *Engine) rpcHostTriageCollect(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		AccountID string `json:"accountId"`
		Limit     int    `json:"limit"`
		Days      int    `json:"days"`
		Max       int    `json:"max"`
		// Protections fills the fields scheduled jobs need (known sender, own thread).
		Protections bool `json:"protections"`
	}
	_ = decodeParams(params, &p)
	if p.Limit <= 0 {
		p.Limit = 50
	}
	if p.Max <= 0 {
		p.Max = 200
	}
	cfg := e.loadConfig()
	var msgs []triage.MessageInput
	seen := map[string]bool{}
	scannedFolders := 0

	appendMsg := func(m StoredMessage) {
		if len(msgs) >= p.Max || seen[m.ID] {
			return
		}
		seen[m.ID] = true
		encrypted := isMessageEncrypted(m)
		var attNames []string
		bodyText := m.BodyText
		if encrypted {
			// Never send encrypted mail body or attachment names to AI triage.
			bodyText = ""
		} else {
			for _, att := range m.Attachments {
				attNames = append(attNames, att.Name)
			}
		}
		msgs = append(msgs, triage.MessageInput{
			ID:          m.ID,
			ThreadID:    m.ThreadID,
			AccountID:   m.AccountID,
			Folder:      m.FolderPath,
			FolderID:    m.FolderID,
			InInbox:     true,
			Subject:     m.Subject,
			From:        m.From,
			To:          m.To,
			Date:        m.DateISO,
			Headers:     m.Headers,
			BodyText:    bodyText,
			Unread:      !m.Read,
			Attachments: attNames,
			Encrypted:   encrypted,
			Flagged:     m.Flagged,
			Invite:      m.HasICS,

			HeaderMessageID: m.MessageID,
		})
	}

	unreadTrue := true
	unreadFalse := false
	for _, acc := range cfg.Direct.Accounts {
		if !acc.Enabled {
			continue
		}
		if p.AccountID != "" && acc.ID != p.AccountID {
			continue
		}
		if !cfg.Mailbox.TriageIncludes(acc.ID) {
			continue
		}
		inbox, ok := e.store.FindFolderByType(ctx, acc.ID, "inbox")
		if !ok {
			continue
		}
		scannedFolders++
		// 1) Collect unread inbox mails first (up to remaining max budget).
		if rem := p.Max - len(msgs); rem > 0 {
			if unreadList, _, err := e.store.ListMessages(ctx, MessageQuery{
				AccountID: acc.ID,
				FolderID:  inbox.ID,
				Unread:    &unreadTrue,
				Limit:     rem,
			}); err == nil {
				for _, m := range unreadList {
					appendMsg(m)
				}
			}
		}
		// 2) Then collect up to p.Limit recent read mails within p.Days.
		if rem := p.Max - len(msgs); rem > 0 {
			readLim := p.Limit
			if readLim > rem {
				readLim = rem
			}
			if readList, _, err := e.store.ListMessages(ctx, MessageQuery{
				AccountID: acc.ID,
				FolderID:  inbox.ID,
				Unread:    &unreadFalse,
				Days:      p.Days,
				Limit:     readLim,
			}); err == nil {
				for _, m := range readList {
					appendMsg(m)
				}
			}
		}
	}
	if msgs == nil {
		msgs = []triage.MessageInput{}
	}
	if p.Protections {
		e.markTriageProtections(ctx, msgs)
	}
	return marshalJSON(map[string]any{
		"messages":       msgs,
		"scannedFolders": scannedFolders,
	})
}
