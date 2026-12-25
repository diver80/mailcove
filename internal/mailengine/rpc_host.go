package mailengine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/triage"
)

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
				NoTotal:   true,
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
				NoTotal:   true,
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
