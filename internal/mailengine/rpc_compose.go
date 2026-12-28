package mailengine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/mail"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/emersion/go-imap/v2"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/pgp"
	"github.com/diver80/mailcove/internal/smime"
)

func (e *Engine) pickOutgoingAccount(accountID string) (config.DirectAccount, error) {
	cfg := e.loadConfig()
	accountID = strings.TrimSpace(accountID)
	if accountID != "" {
		for _, a := range cfg.Direct.Accounts {
			// Pausing only stops syncing; replying from a paused account still works.
			if a.ID == accountID {
				return a, nil
			}
		}
		return config.DirectAccount{}, fmt.Errorf("not_found: E-Mail-Konto %q nicht gefunden", accountID)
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
	decCache := map[string]bool{}
	for _, sa := range req.SourceAttachments {
		if sa.MessageID == "" {
			continue
		}
		srcRaw, ok := rawCache[sa.MessageID]
		srcMsg := msgCache[sa.MessageID]
		srcDecrypted := decCache[sa.MessageID]
		if !ok {
			m, gerr := e.store.GetMessage(ctx, sa.MessageID)
			if gerr != nil {
				return "", "", nil, nil, fmt.Errorf("Quell-Nachricht für Anhang %q nicht gefunden", sa.Name)
			}
			if len(m.RawEML) == 0 {
				// Not sent without the attachments the user sees in the window.
				fetched, ferr := e.getOrFetchStoredMessage(ctx, sa.MessageID)
				if ferr != nil {
					return "", "", nil, nil, ferr
				}
				m = fetched
			}
			srcRaw, srcDecrypted = e.decryptedMessageRawFlag(m)
			rawCache[sa.MessageID] = srcRaw
			msgCache[sa.MessageID] = m
			decCache[sa.MessageID] = srcDecrypted
			srcMsg = m
		}
		// Fail closed (AGENTS.md §2): an attachment of a decrypted mail only leaves the engine
		// inside an encrypted outgoing mail. Drafts are never encrypted (includeBcc), so they never
		// carry one.
		if srcDecrypted && !decryptedSourceAllowed(req, includeBcc) {
			return "", "", nil, nil, errDecryptedSourceInPlaintext(sa.Name)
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
				if strings.TrimSpace(icsBody) != "" && isMessageEncrypted(srcMsg) && !decryptedSourceAllowed(req, includeBcc) {
					return "", "", nil, nil, errDecryptedSourceInPlaintext(sa.Name)
				}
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

// decryptedSourceAllowed reports whether an attachment taken from a decrypted (S/MIME/OpenPGP)
// mail may go into the mail being built: only for a send that will be encrypted. Drafts
// (includeBcc) are stored unencrypted and never qualify.
func decryptedSourceAllowed(req backend.ComposeRequest, draft bool) bool {
	return req.Encrypt && !draft
}

func errDecryptedSourceInPlaintext(name string) error {
	return fmt.Errorf("encryption_required: Anhang %q stammt aus einer verschlüsselten Mail und wird nur verschlüsselt versendet / "+
		"attachment %q comes from an encrypted mail and is only sent encrypted", name, name)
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
	if req.AlwaysBCC {
		req.BCC = append(req.BCC, missingAddresses(acc.AlwaysBCC, req.To, req.CC, req.BCC)...)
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
	undo := req.UndoSeconds > 0
	draftID := ""
	if undo {
		draftID = req.DraftMessageID // stays until the mail is sent: undo goes back to it
	}
	if err := e.store.EnqueueOutbox(ctx, OutboxItem{
		ID:             obID,
		AccountID:      accountID,
		FromEmail:      fromEmail,
		Recipients:     recipients,
		Subject:        req.Subject,
		Status:         "queued",
		RawEML:         raw,
		NextRetryAt:    req.SendAt,
		ScheduledAt:    req.SendAt,
		DraftMessageID: draftID,
		Undo:           undo,
		IdemKey:        idemKey,
		ArchiveID:      req.ArchiveMessageID,
	}); err != nil {
		return nil, err
	}
	postCtx, postCancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer postCancel()
	if !undo {
		if req.DraftMessageID != "" {
			e.deleteDraftIfExists(postCtx, accountID, req.DraftMessageID)
		}
		e.emitMailSync(accountID)
	}
	e.emitOutboxChanged()
	payload := map[string]any{"ok": true, "scheduled": true, "undo": undo, "scheduledAt": req.SendAt, "outboxId": obID, "messageId": msgID}
	if compSec != nil {
		payload["security"] = compSec
	}
	res, _ := marshalJSON(payload)
	if idemKey != "" {
		e.store.PutIdempotency(postCtx, idemKey, res)
	}
	if undo {
		e.wakeOutbox()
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
	release, err := e.holdForSend(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	sendAct := ActivityEntry{Kind: ActivitySend, AccountID: acc.ID, MessageID: msgID, Subject: req.Subject, Peer: strings.Join(req.To, ", ")}
	if now := time.Now(); req.SendAt > now.Unix() {
		req.UndoSeconds = 0 // the outbox is its undo
	} else if req.UndoSeconds > 0 {
		req.SendAt = now.Add(time.Duration(min(req.UndoSeconds, 60))*time.Second + time.Second - 1).Unix() // rounded up
	}
	if req.SendAt > time.Now().Unix() {
		res, err := e.scheduleComposeSend(ctx, acc.ID, fromEmail, msgID, recipients, raw, req, compSec, idemKey)
		if err == nil && req.UndoSeconds == 0 { // logged once it is sent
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
				ArchiveID:      req.ArchiveMessageID,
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
	e.archiveAnswered(req.ArchiveMessageID, raw)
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

// missingAddresses returns the addresses of the comma-separated list that none of have contains.
func missingAddresses(list string, have ...[]string) []string {
	known := map[string]bool{}
	for _, a := range ExtractAddresses(have...) {
		known[strings.ToLower(a)] = true
	}
	var out []string
	for _, a := range ExtractAddresses([]string{list}) {
		if k := strings.ToLower(a); !known[k] {
			known[k] = true
			out = append(out, a)
		}
	}
	return out
}

// archiveAnswered archives the mail that the mail raw, sent just now, answers ("Send & archive").
// It must still be that mail and in the inbox. This runs in the background, so a slow server holds
// up neither the send nor the outbox; failing leaves the mail in the inbox.
func (e *Engine) archiveAnswered(id string, raw []byte) {
	if id == "" {
		return
	}
	e.spawn(func(ctx context.Context) {
		// Quitting right after the send still waits for this, as nothing would try it again.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		m, err := e.store.GetMessageHeader(ctx, id)
		if err != nil || !e.inInbox(ctx, m) || m.MessageID == "" || !answersMessage(raw, m.MessageID) {
			return
		}
		if _, err := e.rpcMessagesActions(ctx, map[string]any{
			"id": m.ID, "expectedMessageId": m.MessageID, "archive": true,
		}); err != nil {
			log.Printf("mailengine: send & archive: %v", err)
			return
		}
		e.emitMailSync(m.AccountID)
	})
}

// answersMessage reports whether raw's In-Reply-To names messageID.
func answersMessage(raw []byte, messageID string) bool {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	return err == nil && cleanMsgID(msg.Header.Get("In-Reply-To")) == cleanMsgID(messageID)
}
