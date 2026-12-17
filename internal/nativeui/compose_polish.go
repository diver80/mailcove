package nativeui

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
)

type outboxQueuer interface {
	QueueComposeOutbox(ctx context.Context, req backend.ComposeRequest) (string, error)
}

func (a *App) markComposeSessionSent(seq uint64) {
	if seq == 0 {
		return
	}
	if a.composeSentSeqs == nil {
		a.composeSentSeqs = make(map[uint64]bool)
	}
	if len(a.composeSentSeqs) > 32 {
		// Keep the map bounded to recent compose sessions.
		a.composeSentSeqs = make(map[uint64]bool)
	}
	a.composeSentSeqs[seq] = true
}

func (a *App) unmarkComposeSessionSent(seq uint64) {
	if a.composeSentSeqs != nil {
		delete(a.composeSentSeqs, seq)
	}
}

func (a *App) cancelComposeAutoSave() {
	if a.composeAutoSaveCancel != nil {
		a.composeAutoSaveCancel()
		a.composeAutoSaveCancel = nil
	}
}

var missingAttachmentKeywordRE = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])(anhang|anhänge|anhängen|angehängt|angehangen|anbei|beigefügt|beigefuegt|beiliegend|dateianhang|attached|attachment|attachments|enclosed|enclosing)([^\p{L}\p{N}_]|$)`)

type pendingComposeSend struct {
	Req       backend.ComposeRequest
	Nonce     string
	Restore   composeDraftBackup
	CreatedAt time.Time
	Deadline  time.Time
	Busy      bool
	stop      chan struct{}
	stopOnce  sync.Once
}

func (ps *pendingComposeSend) stopTicker() {
	if ps == nil {
		return
	}
	ps.stopOnce.Do(func() {
		if ps.stop != nil {
			close(ps.stop)
		}
	})
}

type composeDraftBackup struct {
	AccountID         string
	AccountLabel      string
	IdentityID        string
	FromEmail         string
	FromName          string
	DraftID           string
	ReplyTo           string
	ReplyType         string
	InReplyTo         string
	References        string
	To                string
	CC                string
	BCC               string
	Subject           string
	Body              string
	BodyHTML          string
	ForwardHTML       string
	ForwardMsgID      string
	ForwardFrom       string
	ForwardDate       string
	ForwardSubj       string
	ForwardSep        string
	KeepHTML          bool
	Attachments       []string
	SourceAttachments []backend.SourceAttachment
	Sign              int
	Encrypt           bool
	CryptoTech        int
	ReplyEncrypted    bool
	HasDecrypted      bool
	Markdown          bool // Body is the Markdown of the user's text, BodyHTML the editor's
}

// composeSignatureParts returns the effective plain signature, optional custom HTML signature,
// and whether the user prefers the signature placed below the reply quote.
func (a *App) composeSignatureParts(accountID, email string) (plain, customHTML string, belowQuote bool) {
	em := strings.ToLower(strings.TrimSpace(email))
	for _, acc := range a.cfg.Direct.Accounts {
		if accountID != "" && acc.ID != accountID {
			continue
		}
		belowQuote = strings.EqualFold(strings.TrimSpace(acc.SignaturePosition), "below")
		plain = strings.TrimSpace(acc.Signature)
		customHTML = strings.TrimSpace(acc.SignatureHTML)
		if em != "" {
			for _, al := range acc.Aliases {
				if strings.EqualFold(strings.TrimSpace(al.Email), em) {
					if sig := strings.TrimSpace(al.Signature); sig != "" {
						plain = sig
					}
					if sh := strings.TrimSpace(al.SignatureHTML); sh != "" {
						customHTML = sh
					}
					break
				}
			}
		}
		if accountID != "" {
			return plain, customHTML, belowQuote
		}
	}
	if plain == "" {
		plain = a.composeAccountSignature(accountID)
	}
	return plain, customHTML, belowQuote
}

// composeSignatureBlockHTMLFromParts produces the editor's [data-mdv-sig="1"] HTML block
// using sanitized custom HTML when present, otherwise styled plain text.
func composeSignatureBlockHTMLFromParts(plain, customHTML string) string {
	if strings.TrimSpace(customHTML) != "" {
		safe := SanitizeEmailHTML(customHTML, nil, false)
		if strings.TrimSpace(safe) != "" {
			if strings.Contains(safe, `data-mdv-sig="1"`) {
				return safe
			}
			return `<div data-mdv-sig="1" style="margin-top:20px;font-size:12.5px;color:#57606a;" class="signature">` + safe + `</div>`
		}
	}
	return composeSignatureBlockHTML(stripSignatureDelim(plain))
}

func appendAccountSignatureWithQuote(body, sig, quote string, belowQuote bool) string {
	if !belowQuote {
		return appendAccountSignature(body, sig) + quote
	}
	trimmed := strings.TrimRight(body, "\r\n")
	if strings.TrimSpace(quote) != "" {
		trimmed += quote
	}
	return appendAccountSignature(trimmed, sig)
}

// extractComposeUserTextOnly strips trailing quoted replies, forwarded blocks, and RFC 3676
// signatures so attachment-reminder detection never triggers on quoted messages.
func extractComposeUserTextOnly(body string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	var out []string
	for _, ln := range strings.Split(norm, "\n") {
		tr := strings.TrimSpace(ln)
		if tr == "--" ||
			strings.HasPrefix(tr, ">") ||
			strings.HasPrefix(tr, "---------- ") ||
			(strings.HasPrefix(tr, "Am ") && strings.Contains(tr, " schrieb ")) ||
			(strings.HasPrefix(tr, "On ") && strings.Contains(tr, " wrote:")) {
			break
		}
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// detectMissingAttachmentKeyword scans newly composed text for attachment hints when no file is attached.
func detectMissingAttachmentKeyword(userText string) string {
	m := missingAttachmentKeywordRE.FindStringSubmatch(userText)
	if len(m) >= 3 {
		return m[2]
	}
	return ""
}

func (a *App) captureComposeBackup() composeDraftBackup {
	return composeDraftBackup{
		AccountID:         a.composeAccountID,
		AccountLabel:      a.composeAccountLabel,
		IdentityID:        a.composeIdentityID,
		FromEmail:         a.composeFromEmail,
		FromName:          a.composeFromName,
		DraftID:           a.composeDraftID,
		ReplyTo:           a.composeReplyTo,
		ReplyType:         a.composeReplyType,
		InReplyTo:         a.composeInReplyTo,
		References:        a.composeReferences,
		To:                a.composeTo,
		CC:                a.composeCC,
		BCC:               a.composeBCC,
		Subject:           a.composeSubject,
		Body:              a.composeBody,
		BodyHTML:          a.composeBodyHTML,
		ForwardHTML:       a.composeForwardHTML,
		ForwardMsgID:      a.composeForwardMsgID,
		ForwardFrom:       a.composeForwardFrom,
		ForwardDate:       a.composeForwardDate,
		ForwardSubj:       a.composeForwardSubj,
		ForwardSep:        a.composeForwardSep,
		KeepHTML:          a.composeKeepHTML,
		Attachments:       append([]string(nil), a.composeAttachments...),
		SourceAttachments: append([]backend.SourceAttachment(nil), a.composeSourceAttachments...),
		Sign:              a.composeSign,
		Encrypt:           a.composeEncrypt,
		CryptoTech:        a.composeCryptoTech,
		ReplyEncrypted:    a.composeReplyEncrypted,
		HasDecrypted:      a.composeHasDecrypted,
		Markdown:          a.composeMD,
	}
}

var (
	htmlBodyOpenRE  = regexp.MustCompile(`(?is)^.*<body\b[^>]*>`)
	htmlBodyCloseRE = regexp.MustCompile(`(?is)</body\s*>.*$`)
)

// extractHTMLBodyInner strips full-document <html><head><body> wrappers so restored HTML
// can be safely injected into the WYSIWYG editor's innerHTML without nesting documents.
func extractHTMLBodyInner(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if htmlBodyOpenRE.MatchString(s) {
		s = htmlBodyOpenRE.ReplaceAllString(s, "")
		s = htmlBodyCloseRE.ReplaceAllString(s, "")
		return strings.TrimSpace(s)
	}
	return s
}

func (a *App) restoreComposeFromBackup(b composeDraftBackup) {
	a.initComposeCommon(b.AccountID)
	a.composeAccountID = b.AccountID
	a.composeAccountLabel = b.AccountLabel
	a.composeIdentityID = b.IdentityID
	a.composeFromEmail = b.FromEmail
	a.composeFromName = b.FromName
	a.composeDraftID = b.DraftID
	a.composeReplyTo = b.ReplyTo
	a.composeReplyType = b.ReplyType
	a.composeInReplyTo = b.InReplyTo
	a.composeReferences = b.References
	a.composeTo = b.To
	a.composeCC = b.CC
	a.composeBCC = b.BCC
	a.composeSubject = b.Subject
	a.composeBody = b.Body
	a.composeBodyHTML = extractHTMLBodyInner(b.BodyHTML)
	a.composeForwardHTML = b.ForwardHTML
	a.composeForwardMsgID = b.ForwardMsgID
	a.composeForwardFrom = b.ForwardFrom
	a.composeForwardDate = b.ForwardDate
	a.composeForwardSubj = b.ForwardSubj
	a.composeForwardSep = b.ForwardSep
	a.composeKeepHTML = b.KeepHTML
	a.composeAttachments = append([]string(nil), b.Attachments...)
	a.composeSourceAttachments = append([]backend.SourceAttachment(nil), b.SourceAttachments...)
	a.composeSign = b.Sign
	a.composeEncrypt = b.Encrypt
	a.composeCryptoTech = b.CryptoTech
	a.composeReplyEncrypted = b.ReplyEncrypted
	a.composeHasDecrypted = b.HasDecrypted
	a.composeMD = b.Markdown // also without the editor: an HTML draft edited as Markdown (OpenComposeFromDraft)
	a.composeEditorDirty = true
	a.composeDirtyAt = clockNow()
	// Mark baseline distinct from current snapshot so closing asks before discarding unsent mail.
	a.composeBaseline = "__restored__"
	a.composeEditorGen++
	a.markComposeMarkdownSynced() // the backup's body is already Markdown
}

// checkComposeMissingAttachment arms the "attachment missing?" warning when the text mentions
// an attachment but none is attached (and the user has not confirmed sending anyway).
func (a *App) checkComposeMissingAttachment(req backend.ComposeRequest) bool {
	if a.composeMissingAttAck || len(req.Attachments) > 0 || len(req.SourceAttachments) > 0 {
		return false
	}
	userText := extractComposeUserTextOnly(req.Body)
	if kw := detectMissingAttachmentKeyword(userText); kw != "" {
		a.composeMissingAttWarn = kw
		return true
	}
	return false
}

// composeDraftSavedMsg is the toast after saving the compose draft; it says when the draft holds
// the decrypted text of an encrypted mail (drafts are stored unencrypted on the server).
func (a *App) composeDraftSavedMsg() string {
	if a.composeHasDecrypted {
		return a.tr("Entwurf gespeichert – Achtung: er enthält den Text der verschlüsselten Mail unverschlüsselt im Entwürfe-Ordner.",
			"Draft saved – note: it holds the encrypted mail's text unencrypted in the Drafts folder.")
	}
	return a.tr("Entwurf im Entwürfe-Ordner gespeichert", "Draft saved to Drafts folder")
}

// checkComposePlainDecrypted holds back a mail that carries the decrypted text of an encrypted
// mail but would go out unencrypted, until the user confirms it.
func (a *App) checkComposePlainDecrypted(req backend.ComposeRequest) bool {
	if !a.composeHasDecrypted || req.Encrypt || a.composePlainAck {
		return false
	}
	a.composePlainWarn = true
	return true
}

// requestComposeSend runs missing-attachment guard and either starts the Undo-Send countdown
// or sends immediately when UndoSendSeconds == 0. Never blocks the UI thread on WebView JS eval.
func (a *App) requestComposeSend(ctx context.Context, req backend.ComposeRequest) {
	if a.composeBusy {
		return
	}
	_, err := a.client()
	if err != nil || a.readOnly {
		a.toast(a.tr("Senden nicht erlaubt (Read-Only oder Offline)", "Sending not allowed (read-only or offline)"), "error")
		return
	}

	sessSeq := a.composeSessionSeq
	dc := a.opts.Direct
	ed := a.composeEditor
	usingWYSIWYG := a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil
	needFwdImgs := a.composeKeepHTML && a.composeForwardHTML != "" && req.BodyHTML == "" && dc != nil && a.composeForwardMsgID != ""
	fwdMsgID := a.composeForwardMsgID
	fwdHTML := a.composeForwardHTML
	fwdFrom, fwdDate, fwdSubj, fwdSep := a.composeForwardFrom, a.composeForwardDate, a.composeForwardSubj, a.composeForwardSep
	fwdTitle := a.tr("Weitergeleitete Nachricht", "Forwarded message")

	if usingWYSIWYG || needFwdImgs {
		a.composeBusy = true
		go func() {
			defer safe.Recover("ui.composeSendPrep")
			if usingWYSIWYG {
				rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				if htmlOut, textOut, ok := ed.ReadContent(rctx); ok {
					req.BodyHTML = htmlOut
					req.Body = textOut
					req.IsHTML = true
				}
				cancel()
			}
			if needFwdImgs && req.BodyHTML == "" {
				fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				inlineImgs, _ := dc.ReadAllInlineImages(fctx, fwdMsgID)
				cancel()
				req.BodyHTML = BuildForwardHTML(
					extractUserTopText(req.Body, fwdSep),
					fwdTitle, fwdFrom, fwdDate, fwdSubj, fwdHTML, inlineImgs,
				)
			}
			a.emitUpdate(func() {
				a.composeBusy = false
				if !a.composeOpen || a.composeSessionSeq != sessSeq {
					return
				}
				a.finalizeComposeSend(ctx, sessSeq, req)
			})
		}()
		return
	}
	a.finalizeComposeSend(ctx, sessSeq, req)
}

func (a *App) finalizeComposeSend(ctx context.Context, sessSeq uint64, req backend.ComposeRequest) {
	// A typo in an address must show here, while the window is still open – not after the
	// undo countdown, when the mail already left the compose window.
	if msg := a.composeRecipientProblem(req); msg != "" {
		a.composeConfirm = false
		a.direct.ux.composeRecipientErr, a.direct.ux.composeRecipientSeq = msg, sessSeq
		return
	}
	a.direct.ux.composeRecipientErr = ""
	if a.checkComposeMissingAttachment(req) || a.checkComposePlainDecrypted(req) {
		a.composeWarnSendAt = req.SendAt // "Send anyway" keeps a chosen later time
		return
	}
	if req.SendAt > 0 {
		// Scheduled: the outbox is the undo (cancel or back to drafts there), no countdown.
		a.composeConfirm = false
		a.SendCompose(ctx, req)
		return
	}

	delaySec := a.cfg.App.EffectiveUndoSendSeconds()
	if delaySec <= 0 {
		a.SendCompose(ctx, req)
		return
	}

	a.cancelComposeAutoSave()
	a.markComposeSessionSent(sessSeq)
	if a.composeNonce == "" {
		a.composeNonce = backend.NewIdempotencyKey()
	}
	backup := a.captureComposeBackup()
	if !backup.Markdown { // Markdown mode keeps its own text, not the rendered mail
		backup.Body = req.Body
		if req.BodyHTML != "" {
			backup.BodyHTML = req.BodyHTML
		}
	}
	a.composeConfirm = false
	a.composeMissingAttWarn = ""
	a.composeMissingAttAck = false
	a.composePlainWarn, a.composePlainAck = false, false
	nonce := a.composeNonce
	a.closeCompose()
	a.enqueuePendingSend(req, nonce, backup, delaySec)
}

func (a *App) enqueuePendingSend(req backend.ComposeRequest, nonce string, backup composeDraftBackup, delaySec int) {
	if nonce == "" {
		nonce = backend.NewIdempotencyKey()
	}
	now := clockNow()
	stopCh := make(chan struct{})
	ps := &pendingComposeSend{
		Req:       req,
		Nonce:     nonce,
		Restore:   backup,
		CreatedAt: now,
		Deadline:  now.Add(time.Duration(delaySec) * time.Second),
		stop:      stopCh,
	}
	a.pendingSends = append(a.pendingSends, ps)

	go func(ps *pendingComposeSend, nonce string, deadline time.Time, stopCh <-chan struct{}) {
		defer safe.Recover("ui.undoSendTicker")
		var done atomic.Bool
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			if done.Load() {
				return
			}
			select {
			case <-stopCh:
				return
			case <-ticker.C:
			}
			if done.Load() || clockNow().After(deadline.Add(10*time.Second)) {
				return
			}
			// Countdown ticks only redraw the Undo-Send label (signal); the whole view is
			// rebuilt once, when the mail is actually handed to the outbox.
			a.postUI(func() {
				cur := a.findPendingSend(nonce)
				if cur == nil {
					done.Store(true)
					return
				}
				if !clockNow().Before(deadline) {
					done.Store(true)
					a.commitPendingSend(context.Background(), nonce)
					a.notifyUI()
					return
				}
				a.undoSendTick++
				a.intSig(&a.undoSendTick).Set(a.undoSendTick)
			})
		}
	}(ps, ps.Nonce, ps.Deadline, stopCh)
}

func (a *App) findPendingSend(nonce string) *pendingComposeSend {
	if len(a.pendingSends) == 0 {
		return nil
	}
	if nonce == "" {
		return a.pendingSends[0]
	}
	for _, ps := range a.pendingSends {
		if ps != nil && ps.Nonce == nonce {
			return ps
		}
	}
	return nil
}

func (a *App) popPendingSend(nonce string) *pendingComposeSend {
	for i, ps := range a.pendingSends {
		if ps != nil && (nonce == "" || ps.Nonce == nonce) {
			a.pendingSends = append(a.pendingSends[:i], a.pendingSends[i+1:]...)
			ps.stopTicker()
			return ps
		}
	}
	return nil
}

func (a *App) cancelPendingSend(nonces ...string) {
	nonce := ""
	if len(nonces) > 0 {
		nonce = nonces[0]
	}
	ps := a.findPendingSend(nonce)
	if ps == nil || ps.Busy {
		return
	}
	a.popPendingSend(ps.Nonce)
	restore := ps.Restore
	// A compose with unsaved edits is never wiped: it asks first, and the undone mail waits.
	a.guardComposeOpenSticky(func() { a.restoreComposeFromBackup(restore) })
	a.toast(a.tr("Senden abgebrochen — E-Mail wieder im Editor", "Send cancelled — email restored in compose"), "info")
}

// undoNewestPendingSend cancels the most recently queued send that is not on its way yet (⌘Z
// takes it before any mail action) and reports whether there was one.
func (a *App) undoNewestPendingSend() bool {
	for i := len(a.pendingSends) - 1; i >= 0; i-- {
		if ps := a.pendingSends[i]; ps != nil && !ps.Busy {
			a.cancelPendingSend(ps.Nonce)
			return true
		}
	}
	return false
}

func (a *App) commitPendingSend(ctx context.Context, nonces ...string) {
	nonce := ""
	if len(nonces) > 0 {
		nonce = nonces[0]
	}
	ps := a.findPendingSend(nonce)
	if ps == nil || ps.Busy {
		return
	}
	ps.Busy = true
	a.popPendingSend(ps.Nonce)
	restoreCopy := ps.Restore
	a.sendPreparedCompose(ctx, ps.Req, ps.Nonce, ps.Restore.ForwardMsgID, ps.Restore.ForwardHTML, ps.Restore.KeepHTML,
		ps.Restore.ForwardFrom, ps.Restore.ForwardDate, ps.Restore.ForwardSubj, ps.Restore.ForwardSep, 0, &restoreCopy)
}

// FlushPendingSendsOnQuit synchronously moves any queued Undo-Send emails into the local
// SQLite outbox (already-encrypted MIME for encrypted sessions, never an unencrypted IMAP draft)
// using a detached context before the app exits, instead of rushing SMTP under a short deadline.
func (a *App) FlushPendingSendsOnQuit() {
	oq, bc, queue := a.takePendingSends()
	for _, ps := range queue {
		flushPendingSend(oq, bc, ps)
	}
}

// FlushPendingSendsOnSuspend moves the Undo-Send queue into the local SQLite outbox at once
// when a phone app goes to the background (UI thread): the queue lives in memory only, and
// Android may kill a background app without a quit. Runs off the UI thread so pause is not blocked.
func (a *App) FlushPendingSendsOnSuspend() {
	oq, bc, queue := a.takePendingSends()
	if len(queue) == 0 {
		return
	}
	a.goSafe("suspendPendingSends", func() {
		failed := 0
		for _, ps := range queue {
			if !flushPendingSend(oq, bc, ps) {
				failed++
			}
		}
		if failed > 0 {
			a.emitUpdate(func() {
				a.toast(a.trf("%d E-Mail(s) konnten beim Wechsel in den Hintergrund nicht in den Postausgang gelegt werden", "%d email(s) could not be queued in Outbox on backgrounding", failed), "warning")
			})
		}
	})
}

// takePendingSends empties the Undo-Send queue for a flush (UI thread).
func (a *App) takePendingSends() (outboxQueuer, *backend.Client, []*pendingComposeSend) {
	if len(a.pendingSends) == 0 || a.readOnly {
		return nil, nil, nil
	}
	oq, _ := a.opts.Direct.(outboxQueuer)
	bc, err := a.client()
	if oq == nil && err != nil {
		return nil, nil, nil
	}
	var queue []*pendingComposeSend
	for _, ps := range a.pendingSends {
		if ps != nil && !ps.Busy {
			ps.Busy = true
			ps.stopTicker()
			queue = append(queue, ps)
		}
	}
	a.pendingSends = nil
	return oq, bc, queue
}

// flushPendingSend persists one pending Undo-Send mail into the local SQLite outbox when the
// direct engine is available (safe for encrypted mail and resilient to shutdown cancellation),
// falling back to bc.ComposeSend only for non-direct/mock RPC clients.
func flushPendingSend(oq outboxQueuer, bc *backend.Client, ps *pendingComposeSend) bool {
	req := ps.Req
	var srcAttKeys []string
	for _, sa := range req.SourceAttachments {
		srcAttKeys = append(srcAttKeys, sa.MessageID+":"+sa.PartName+":"+sa.Name)
	}
	req.IdempotencyKey = backend.ContentIdempotencyKey(ps.Nonce, "send",
		req.AccountID, req.IdentityID, req.FromEmail, req.DraftMessageID,
		strings.Join(req.To, ","), strings.Join(req.CC, ","), strings.Join(req.BCC, ","),
		req.Subject, req.Body, req.BodyHTML, req.ReplyToMessageID, req.ReplyType, req.Sign,
		strings.Join(req.Attachments, ","), strings.Join(srcAttKeys, ","))
	if oq != nil {
		_, err := oq.QueueComposeOutbox(context.Background(), req)
		return err == nil
	}
	if bc == nil {
		return false
	}
	c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	_, err := bc.ComposeSend(c, req)
	cancel()
	if err != nil {
		// Never silently upload an encrypted mail or decrypted reply as an unencrypted IMAP draft.
		if req.Encrypt || ps.Restore.HasDecrypted {
			return false
		}
		dc, dcancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer dcancel()
		req.IdempotencyKey = backend.NewIdempotencyKey()
		_, _ = bc.ComposeDraft(dc, req)
		return false
	}
	return true
}

func (a *App) composeIsSensitive() bool {
	return a.composeEncrypt || a.composeHasDecrypted || a.composeReplyEncrypted
}

func (a *App) composeIsDirty() bool {
	if !a.composeOpen || a.readOnly {
		return false
	}
	hasContent := strings.TrimSpace(a.composeTo) != "" ||
		strings.TrimSpace(a.composeSubject) != "" ||
		len(a.composeAttachments) > 0 ||
		len(a.composeSourceAttachments) > 0 ||
		extractComposeUserTextOnly(a.composeBody) != "" ||
		(a.composeUsingWYSIWYG() && a.composeEditorDirty)
	if !hasContent {
		return false
	}
	snap := a.composeSnapshot()
	if snap == a.composeBaseline || snap == a.composeAutoSaveSnap {
		return false
	}
	return true
}

// FlushComposeDraftOnQuit synchronously saves an open, non-encrypted dirty compose session
// with a bounded timeout before desktop exit. Encrypted/decrypted sessions are never silently
// saved unencrypted (desktop OnBeforeQuit prompts the user instead).
func (a *App) FlushComposeDraftOnQuit() bool {
	if !a.composeOpen || a.readOnly || a.composeBusy || !a.composeIsDirty() || a.composeIsSensitive() {
		return false
	}
	bc, err := a.client()
	if err != nil {
		return false
	}
	a.stopComposeAutoSaveTicker()
	a.cancelComposeAutoSave()
	snap := a.composeSnapshot()
	req := a.buildComposeReq(false)
	req.IdempotencyKey = backend.NewIdempotencyKey()
	fwdMsgID := a.composeForwardMsgID
	fwdHTML := a.composeForwardHTML
	keepHTML := a.composeKeepHTML
	fwdTitle := a.tr("Weitergeleitete Nachricht", "Forwarded message")
	fwdFrom, fwdDate, fwdSubj, fwdSep := a.composeForwardFrom, a.composeForwardDate, a.composeForwardSubj, a.composeForwardSep
	dc := a.opts.Direct

	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if keepHTML && fwdHTML != "" && req.BodyHTML == "" {
		var inlineImgs map[string]mailengine.InlineImage
		if dc != nil && fwdMsgID != "" {
			inlineImgs, _ = dc.ReadAllInlineImages(c, fwdMsgID)
		}
		req.BodyHTML = BuildForwardHTML(extractUserTopText(req.Body, fwdSep), fwdTitle, fwdFrom, fwdDate, fwdSubj, fwdHTML, inlineImgs)
	}
	raw, err := bc.ComposeDraft(c, req)
	if err != nil {
		return false
	}
	res := backend.ParseComposeResult(raw)
	if res.DraftID != "" {
		a.composeDraftID = res.DraftID
	}
	a.composeAutoSaveSnap = snap
	a.composeBaseline = snap
	a.composeAutoSaveLast = clockNow()
	return true
}

// FlushComposeDraftOnSuspend forces an immediate draft auto-save (off the UI thread) when the
// app is suspended on mobile. Encrypted/decrypted compose sessions are kept in memory only and
// never uploaded unencrypted.
func (a *App) FlushComposeDraftOnSuspend() {
	if !a.composeOpen || a.readOnly || a.composeBusy || a.composeAutoSaveBusy || !a.composeIsDirty() {
		return
	}
	if a.composeIsSensitive() {
		log.Printf("mailcove: skipping draft auto-save on suspend for encrypted/decrypted compose session")
		return
	}
	a.autoSaveDraft(context.Background(), a.composeSnapshot())
}

func (a *App) stopComposeAutoSaveTicker() {
	if a.composeAutoSaveStop != nil {
		close(a.composeAutoSaveStop)
		a.composeAutoSaveStop = nil
	}
}

func (a *App) startComposeAutoSaveTicker(sessSeq uint64) {
	a.stopComposeAutoSaveTicker()
	if a.updateUI == nil || a.cfg.App.EffectiveDraftAutoSaveSeconds() <= 0 {
		return
	}
	stopCh := make(chan struct{})
	a.composeAutoSaveStop = stopCh
	go func() {
		defer safe.Recover("ui.composeAutoSaveTicker")
		var stop atomic.Bool
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			if stop.Load() {
				return
			}
			select {
			case <-stopCh:
				return
			case <-ticker.C:
			}
			if stop.Load() {
				return
			}
			// Idle tick: bookkeeping only. A full rebuild every few seconds would
			// interrupt typing (focus/caret) in the compose window.
			a.postUI(func() {
				if !a.composeOpen || a.composeSessionSeq != sessSeq {
					stop.Store(true)
					return
				}
				a.maybeAutoSaveComposeDraft()
			})
		}
	}()
}

// maybeAutoSaveComposeDraft runs from desktop/phone compose rendering and the idle ticker to silently save dirty drafts.
func (a *App) maybeAutoSaveComposeDraft() {
	// Never silently upload an encrypted mail or decrypted reply to remote IMAP Drafts unencrypted;
	// explicit user "Save Draft" still applies user-confirmed choices elsewhere.
	if !a.composeOpen || a.readOnly || a.composeBusy || a.composeAutoSaveBusy || a.composeHasDecrypted || a.composeEncrypt || a.composeReplyEncrypted {
		return
	}
	intervalSec := a.cfg.App.EffectiveDraftAutoSaveSeconds()
	if intervalSec <= 0 {
		return
	}
	if strings.TrimSpace(a.composeTo) == "" &&
		strings.TrimSpace(a.composeSubject) == "" &&
		len(a.composeAttachments) == 0 &&
		len(a.composeSourceAttachments) == 0 &&
		extractComposeUserTextOnly(a.composeBody) == "" {
		return
	}
	snap := a.composeSnapshot()
	if snap == a.composeBaseline || snap == a.composeAutoSaveSnap {
		return
	}
	now := clockNow()
	if !a.composeDirtyAt.IsZero() && now.Sub(a.composeDirtyAt) < 4*time.Second {
		return
	}
	if !a.composeAutoSaveLast.IsZero() && now.Sub(a.composeAutoSaveLast) < time.Duration(intervalSec)*time.Second {
		return
	}
	a.autoSaveDraft(context.Background(), snap)
}

func (a *App) autoSaveDraft(ctx context.Context, snapAtStart string) {
	bc, err := a.client()
	if err != nil {
		return
	}
	sessSeq := a.composeSessionSeq
	resumedDraft := a.composeReplyType == "draft"
	req := a.buildComposeReq(false)
	req.IdempotencyKey = backend.NewIdempotencyKey()
	a.setComposeAutoSaveStatus(true, a.composeAutoSaveSavedAt)
	a.composeAutoSaveLast = clockNow()
	ed := a.composeEditor
	usingWYSIWYG := a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil
	fwdMsgID := a.composeForwardMsgID
	fwdHTML := a.composeForwardHTML
	keepHTML := a.composeKeepHTML
	fwdTitle := a.tr("Weitergeleitete Nachricht", "Forwarded message")
	fwdFrom, fwdDate, fwdSubj, fwdSep := a.composeForwardFrom, a.composeForwardDate, a.composeForwardSubj, a.composeForwardSep
	dc := a.opts.Direct

	a.cancelComposeAutoSave()
	c, cancel := context.WithTimeout(ctx, 18*time.Second)
	a.composeAutoSaveCancel = cancel

	go func() {
		defer safe.Recover("ui.composeAutoSave")
		defer cancel()
		if usingWYSIWYG {
			if htmlOut, textOut, ok := ed.ReadContent(c); ok {
				req.BodyHTML = htmlOut
				req.Body = textOut
				req.IsHTML = true
			}
		}
		if keepHTML && fwdHTML != "" && req.BodyHTML == "" {
			var inlineImgs map[string]mailengine.InlineImage
			if dc != nil && fwdMsgID != "" {
				inlineImgs, _ = dc.ReadAllInlineImages(c, fwdMsgID)
			}
			req.BodyHTML = BuildForwardHTML(extractUserTopText(req.Body, fwdSep), fwdTitle, fwdFrom, fwdDate, fwdSubj, fwdHTML, inlineImgs)
		}
		raw, err := bc.ComposeDraft(c, req)
		// Only the status line changes; it is signal-driven, so no full rebuild.
		a.postUI(func() {
			a.setComposeAutoSaveStatus(false, a.composeAutoSaveSavedAt)
			if err != nil {
				return
			}
			res := backend.ParseComposeResult(raw)
			// Guard against stale in-flight auto-saves from a previous/closed compose session.
			if !a.composeOpen || a.composeSessionSeq != sessSeq {
				// Discarded or sent while this save ran: delete the orphan draft so it does not stay behind.
				sentWhileSaving := a.composeSentSeqs != nil && a.composeSentSeqs[sessSeq]
				discardedWhileSaving := sessSeq == a.composeDiscardedSeq && !resumedDraft
				if (sentWhileSaving || discardedWhileSaving) && res.DraftID != "" {
					a.deleteDiscardedDraft(req.AccountID, res.DraftID)
				}
				a.notifyUI()
				return
			}
			if res.DraftID != "" {
				a.composeDraftID = res.DraftID
			}
			a.composeAutoSaveSnap = snapAtStart
			a.setComposeAutoSaveStatus(false, clockNow())
			if a.composeSnapshot() == snapAtStart {
				a.composeBaseline = snapAtStart
			}
		})
	}()
}

// setComposeAutoSaveStatus updates the auto-save state and its fine-grained signals.
func (a *App) setComposeAutoSaveStatus(busy bool, savedAt time.Time) {
	a.composeAutoSaveBusy = busy
	a.composeAutoSaveSavedAt = savedAt
	a.boolSig(&a.composeAutoSaveBusy).Set(busy)
	a.timeSig(&a.composeAutoSaveSavedAt).Set(savedAt)
}

type composeAutoSaveView struct {
	busy    bool
	savedAt time.Time
}

// renderComposeAutoSaveStatus shows "Saving draft…" / "Draft auto-saved (15:04)" and redraws on
// its own when auto-save progresses, without rebuilding the compose form.
func (a *App) renderComposeAutoSaveStatus() {
	busySig := a.boolSig(&a.composeAutoSaveBusy)
	atSig := a.timeSig(&a.composeAutoSaveSavedAt)
	ui.DynamicOn(func() composeAutoSaveView {
		return composeAutoSaveView{busy: busySig.Get(), savedAt: atSig.Get()}
	}, func(v composeAutoSaveView) {
		switch {
		case v.busy:
			ui.Text(a.tr("Speichere Entwurf…", "Saving draft…")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		case !v.savedAt.IsZero():
			ui.Text(a.trf("Entwurf auto-gespeichert (%s)", "Draft auto-saved (%s)", v.savedAt.Format("15:04"))).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// renderUndoSendBar displays timed Undo-Send banners for all queued outgoing emails.
func (a *App) renderUndoSendBar() {
	if len(a.pendingSends) == 0 {
		return
	}

	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for i, ps := range a.pendingSends {
		if ps == nil {
			continue
		}
		psCopy := ps
		subj := strings.TrimSpace(psCopy.Req.Subject)
		if subj == "" {
			subj = a.tr("(Kein Betreff)", "(No Subject)")
		}
		tickSig := a.intSig(&a.undoSendTick)
		ui.Row().Key(fmt.Sprintf("undo-send-bar-%d-%s", i, psCopy.Nonce)).Style(style.Width(style.Fill), style.Padding(7, 12), style.Gap(8), style.Align(style.Center), style.Background(withAlpha(style.Palette.
			Accent, 0.14)), style.BorderColor(withAlpha(style.Palette.
			Accent, 0.55)), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Icon(iconSend).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.Accent), style.NoShrink(true))
			ui.Row().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				ui.DynamicOn(tickSig.Get, func(int) {
					rem := int(time.Until(psCopy.Deadline).Seconds()) + 1
					if rem < 0 {
						rem = 0
					}
					msg := a.trf("Sende „%s“ in %d s…", "Sending “%s” in %d s…", subj, rem)
					ui.Text(msg).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				})
			})
			ui.Button(a.tr("Jetzt senden", "Send now")).Key("undo-send-now-" + psCopy.Nonce).Style(style.Padding(3, 9)).OnClick(func() {
				if !psCopy.Busy {
					a.commitPendingSend(context.Background(), psCopy.Nonce)
					a.notifyUI()
				}
			})
			ui.PrimaryButton(a.tr("Senden abbrechen", "Undo send")).Key("undo-send-cancel-" + psCopy.Nonce).OnClick(func() {
				if !psCopy.Busy {
					a.cancelPendingSend(psCopy.Nonce)
					a.notifyUI()
				}
			})
		})
	}
}

func (a *App) insertComposeTemplate(tpl config.ComposeTemplate) {
	if strings.TrimSpace(a.composeSubject) == "" && strings.TrimSpace(tpl.Subject) != "" {
		a.composeSubject = tpl.Subject
	}
	if a.composeUsingWYSIWYG() && a.composeEditor != nil && a.composeEditor.Widget() != nil {
		a.composeEditor.InsertHTML(plainBlockToEditableHTML(tpl.Body))
		a.NotifyComposeDirty()
	} else {
		a.insertComposeText(tpl.Body)
	}
	a.composeTplOpen = false
}

func (a *App) saveNewComposeTemplate(name, subject, body string) bool {
	name = strings.TrimSpace(name)
	body = strings.TrimSpace(body)
	if name == "" || body == "" {
		a.toast(a.tr("Bitte Namen und Vorlagentext angeben.", "Please provide template name and text."), "warning")
		return false
	}
	tpl := config.ComposeTemplate{
		ID:      fmt.Sprintf("tpl-%d", clockNow().UnixNano()),
		Name:    name,
		Subject: strings.TrimSpace(subject),
		Body:    body,
	}
	cfg, err := a.updateConfig(func(c *config.Config) error {
		c.App.ComposeTemplates = append(c.App.ComposeTemplates, tpl)
		return nil
	})
	if err != nil {
		a.toast(a.tr("Vorlage nicht gespeichert: ", "Template not saved: ")+err.Error(), "error")
		return false
	}
	a.applyConfig(cfg)
	a.toast(a.trf("Vorlage „%s“ gespeichert", "Template “%s” saved", name), "success")
	return true
}

func (a *App) deleteComposeTemplate(id string) {
	cfg, err := a.updateConfig(func(c *config.Config) error {
		c.App.ComposeTemplates = slices.DeleteFunc(append([]config.ComposeTemplate(nil), c.App.ComposeTemplates...), func(t config.ComposeTemplate) bool {
			return t.ID == id
		})
		return nil
	})
	if err != nil {
		return
	}
	a.applyConfig(cfg)
}

func isPreviewableAttachmentName(name string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp",
		".eml", ".txt", ".md", ".csv", ".tsv", ".json", ".log", ".xml", ".yaml", ".yml", ".ics", ".vcf", ".pdf":
		return true
	}
	return false
}
