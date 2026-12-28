package mailengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
	"github.com/diver80/mailcove/internal/triage"
)

// usesTheMailbox reports whether a call shows that someone is reading or changing things just now,
// which is no moment to make every write wait (Engine.lastUse). Lists and counts are also asked
// for by the app itself.
func usesTheMailbox(method string) bool {
	switch method {
	case "messages.get", "messages.attachment", "messages.actions", "messages.batchActions", "messages.markAllRead", "messages.undoMove",
		"messages.snooze", "messages.mute", "senders.block", "calendar.create", "calendar.update", "calendar.delete", "contacts.upsert",
		"filters.upsert", "filters.run", "folders.create", "folders.rename", "folders.delete":
		return true
	}
	return strings.HasPrefix(method, "compose.") || strings.HasPrefix(method, "outbox.") && method != "outbox.list"
}

// Call implements bridge.RPCClient so bridge.Server can serve every OmaThunder endpoint
// directly from the in-process IMAP/SMTP + SQLite + iCal + Google Calendar engine.
func (e *Engine) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if usesTheMailbox(method) {
		e.lastUse.Store(time.Now().Unix())
	}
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
			ID       string `json:"id"`
			FirstTry bool   `json:"firstTry"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		var err error
		if method == "outbox.sendNow" {
			err = e.SendOutboxNow(ctx, p.ID, p.FirstTry)
		} else {
			err = e.UnscheduleOutbox(ctx, p.ID)
		}
		if err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "outbox.reclaim":
		var p struct {
			ID string `json:"id"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		ok, err := e.ReclaimOutbox(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true, "reclaimed": ok})
	case "outbox.hold":
		var p struct {
			Hold bool `json:"hold"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		if err := e.HoldOutbox(ctx, p.Hold); err != nil {
			return nil, err
		}
		return marshalJSON(map[string]any{"ok": true})
	case "messages.list":
		return e.rpcMessagesList(ctx, params)
	case "messages.get":
		return e.rpcMessagesGet(ctx, params)
	case "messages.attachment":
		return e.rpcMessagesAttachment(ctx, params)
	case "activity.log":
		return e.rpcActivityLog(ctx, params)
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
	case "messages.mute":
		return e.rpcMessagesMute(ctx, params)
	case "senders.block":
		return e.rpcSendersBlock(ctx, params)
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
			Color:      a.Color,
			Quiet:      a.Quiet,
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
		AccountIDs      []string `json:"accountIds"`
		FolderID        string   `json:"folderId"`
		Query           string   `json:"q"`
		Unread          *bool    `json:"unread"`
		Flagged         *bool    `json:"flagged"`
		HasAttachments  bool     `json:"hasAttachments"`
		UnreadOrFlagged bool     `json:"unreadOrFlagged"`
		SnoozedOnly     bool     `json:"snoozedOnly"`
		ExcludeSnoozed  bool     `json:"excludeSnoozed"`
		ExcludeMuted    bool     `json:"excludeMuted"`
		Days            int      `json:"days"`
		Limit           int      `json:"limit"`
		Cursor          string   `json:"cursor"`
		ByIDs           bool     `json:"byIds"`
		IDs             []string `json:"ids"`
		OrFlagged       bool     `json:"orFlagged"`
		NoTotal         bool     `json:"noTotal"`
		// ForAgents: the list goes to an AI or MCP client, which must not learn sign-in codes.
		ForAgents bool `json:"forAgents"`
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
	q := MessageQuery{
		AccountID:       p.AccountID,
		AccountIDs:      p.AccountIDs,
		FolderID:        p.FolderID,
		Query:           p.Query,
		Unread:          p.Unread,
		Flagged:         p.Flagged,
		HasAttachments:  p.HasAttachments,
		UnreadOrFlagged: p.UnreadOrFlagged,
		SnoozedOnly:     p.SnoozedOnly,
		ExcludeSnoozed:  p.ExcludeSnoozed,
		ExcludeMuted:    p.ExcludeMuted,
		Days:            p.Days,
		ByIDs:           p.ByIDs,
		IDs:             p.IDs,
		OrFlagged:       p.OrFlagged,
		NoTotal:         p.NoTotal && !p.ForAgents,
		Limit:           limit,
		Offset:          offset,
		HeadersOnly:     true,
	}
	listMessages := e.store.ListMessages
	if p.ForAgents {
		listMessages = e.store.listMessagesForAgents
	}
	list, total, err := listMessages(ctx, q)
	if err != nil {
		return nil, err
	}

	// Only the inbox folder IDs are needed here; use the metadata-only folder
	// listing so a page fetch does not re-run the per-folder unread-count
	// aggregation over all messages of the account (03-engine M3).
	inboxIDs := map[string]bool{}
	if folders, ferr := e.store.listFoldersMeta(ctx, p.AccountID); ferr == nil {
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
	muted := e.mutedMessages(ctx, list)
	msgs := make([]backend.MessageHeader, 0, len(list))
	for _, m := range list {
		h := storedToHeader(m, inboxIDs[m.FolderID])
		h.Muted = muted[m.ID]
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
	delete(hdrs, "authentication-results")
	if v := e.trustedAuthResults(m); v != "" {
		hdrs["authentication-results"] = v
	}
	detail := backend.MessageDetail{
		MessageHeader: storedToHeader(m, strings.EqualFold(m.FolderPath, "INBOX")),
		BCC:           parseAddressList(m.Headers["bcc"]),
		Headers:       hdrs,
		BodyText:      m.BodyText,
		Attachments:   m.Attachments,
		Security:      backend.MessageSecurity{Decryption: "none"},
		HasICS:        m.HasICS && strings.TrimSpace(m.ICSBody) != "",

		OriginalMissing: len(m.RawEML) == 0,
	}
	detail.Muted = e.mutedMessages(ctx, []StoredMessage{m})[m.ID]
	detail.SenderBlocked = e.store.SenderBlocked(ctx, m.AccountID, triage.SenderAddress(m.From))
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

func (e *Engine) rpcMessagesAttachment(ctx context.Context, params any) (json.RawMessage, error) {
	var p struct {
		ID       string `json:"id"`
		PartName string `json:"partName"`
		Filename string `json:"filename"`
	}
	_ = decodeParams(params, &p)
	att, err := e.ReadAttachmentNoDecrypt(ctx, strings.TrimSpace(p.ID), strings.TrimSpace(p.PartName), strings.TrimSpace(p.Filename))
	if err != nil {
		return nil, err
	}
	return marshalJSON(att)
}

func (e *Engine) rpcActivityLog(ctx context.Context, params any) (json.RawMessage, error) {
	var p backend.ActivityLogRequest
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Kind) == "" {
		return marshalJSON(map[string]any{"ok": true})
	}
	e.logActivity(ctx, ActivityEntry{
		Kind:       strings.TrimSpace(p.Kind),
		Source:     strings.TrimSpace(p.Source),
		SourceName: strings.TrimSpace(p.SourceName),
		AccountID:  strings.TrimSpace(p.AccountID),
		MessageID:  strings.TrimSpace(p.MessageID),
		LocalID:    strings.TrimSpace(p.LocalID),
		Subject:    strings.TrimSpace(p.Subject),
		Peer:       strings.TrimSpace(p.Peer),
		Folder:     strings.TrimSpace(p.Folder),
		Target:     strings.TrimSpace(p.Target),
		Count:      p.Count,
	})
	return marshalJSON(map[string]any{"ok": true})
}

func (e *Engine) applyDecryptedPayload(ctx context.Context, dp ParsedMessage, format string, detail *backend.MessageDetail) {
	detail.BodyText = dp.BodyText
	if format == "html" || format == "both" {
		detail.BodyHtml = dp.BodyHTML
	}
	detail.Attachments = dp.Attachments
	// The invite card must come from the same (decrypted or signature-covered) bytes as the body,
	// never from the stored parse of the whole raw mail.
	detail.HasICS = false
	detail.ICSInvite = nil
	if strings.TrimSpace(dp.ICSBody) != "" {
		detail.HasICS = true
		detail.ICSInvite = e.icsInviteOf(ctx, *detail, dp.ICSBody)
	}
}

// applyPGPSignedEntity renders only the MIME entity an OpenPGP multipart/signed signature covers.
// Attachments are later fetched from the raw mail, where that entity is body part "1", so their
// part names are re-based onto it.
func (e *Engine) applyPGPSignedEntity(ctx context.Context, entity []byte, format string, detail *backend.MessageDetail) {
	dp, err := ParseRawMessage(entity)
	if err != nil {
		detail.BodyText = string(entity)
		detail.BodyHtml = ""
		detail.Attachments = nil
		detail.HasICS = false
		detail.ICSInvite = nil
		return
	}
	e.applyDecryptedPayload(ctx, dp, format, detail)
	for i := range detail.Attachments {
		if pn := detail.Attachments[i].PartName; pn == "" {
			detail.Attachments[i].PartName = "1"
		} else {
			detail.Attachments[i].PartName = "1." + pn
		}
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
				switch {
				case vr != nil && vr.Valid && len(vr.SignedEntity) > 0:
					// Show exactly the bytes the signature was verified over (RFC 3156 part 1).
					e.applyPGPSignedEntity(ctx, vr.SignedEntity, format, detail)
				case len(plain) > 0:
					// Clearsigned: only the signed text; no unsigned attachments or invite card.
					detail.BodyText = string(plain)
					detail.BodyHtml = ""
					detail.Attachments = nil
					detail.HasICS = false
					detail.ICSInvite = nil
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
					e.applyDecryptedPayload(ctx, dp, format, detail)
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
	if vr.Valid {
		// An empty or unparseable From (display name only, "Name <>") can never be bound to the
		// signer: fail closed as a mismatch instead of skipping the check.
		matched := fromAddr != "" && strings.EqualFold(strings.TrimSpace(vr.SignerEmail), fromAddr)
		if !matched && fromAddr != "" && vr.SignerCert != nil {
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
