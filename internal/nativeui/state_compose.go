package nativeui

import (
	"context"
	"net/mail"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// composeSendArmed reports whether the two-step ⌘↩ / Send confirmation is armed. It expires after
// batchKeyConfirmWindow, so a stray ⌘↩ minutes later never sends at once.
func (a *App) composeSendArmed() bool {
	if !a.composeConfirm {
		return false
	}
	if !a.composeConfirmAt.IsZero() && time.Since(a.composeConfirmAt) > batchKeyConfirmWindow {
		a.disarmComposeSend()
		return false
	}
	return true
}

// armComposeSend arms the two-step send confirmation and disarms it again once
// batchKeyConfirmWindow passed (the button label goes back to "Send").
func (a *App) armComposeSend() {
	a.composeConfirm = true
	a.composeConfirmAt = clockNow()
	seq := a.composeSessionSeq
	armedAt := a.composeConfirmAt
	if a.updateUI == nil {
		return
	}
	time.AfterFunc(batchKeyConfirmWindow+50*time.Millisecond, func() {
		a.postUI(func() {
			if a.composeSessionSeq == seq && a.composeConfirm && a.composeConfirmAt.Equal(armedAt) {
				a.disarmComposeSend()
				a.notifyUI()
			}
		})
	})
}

// composeSendKey is the two-step send of ⌘↩ and the Send button: the first press arms (toast when
// hint is set), a second one within batchKeyConfirmWindow sends.
func (a *App) composeSendKey(hint bool) {
	if a.composeArchive {
		a.disarmComposeSend() // it was "Send & archive" that waits for its second press
		a.composeArchive = false
	}
	a.composeSendStep(hint)
}

func (a *App) composeSendStep(hint bool) {
	if a.readOnly || a.composeBusy {
		return
	}
	if !a.composeSendArmed() {
		a.armComposeSend()
		if hint {
			a.toast(a.tr("Nochmal ⌘↩ drücken zum Senden", "Press ⌘↩ again to send"), "info")
		}
		return
	}
	a.requestComposeSend(context.Background(), a.buildComposeReq(false))
}

// composeSendArchive is the button and key of "Send & archive": the two steps of composeSendKey,
// then the answered mail moves to the archive once this one is sent.
func (a *App) composeSendArchive(hint bool) {
	if !a.composeCanArchive() {
		return
	}
	armed := a.composeSendArmed()
	if armed && !a.composeArchive {
		a.disarmComposeSend() // it was "Send" that waits for its second press
	}
	a.composeArchive = true
	if hint && !a.composeSendArmed() && !a.readOnly && !a.composeBusy {
		a.armComposeSend()
		a.toast(a.tr("Nochmal ⌘⇧↩ drücken zum Senden & Archivieren", "Press ⌘⇧↩ again to send & archive"), "info")
		return
	}
	a.composeSendStep(false)
}

// composeCanArchive reports whether the open compose window answers a mail in the inbox.
func (a *App) composeCanArchive() bool {
	m := a.composeSourceMsg
	return a.isDirectMode() && !a.readOnly && m != nil && m.InInbox && m.MessageID != "" && m.ID == a.composeReplyTo &&
		(a.composeReplyType == "reply" || a.composeReplyType == "replyAll")
}

func (a *App) disarmComposeSend() {
	a.composeConfirm = false
	a.composeConfirmAt = time.Time{}
}

type composeSnapshotCache struct {
	valid       bool
	to          string
	cc          string
	bcc         string
	subject     string
	body        string
	bodyHTML    string
	editorDirty bool
	md          bool
	editorGen   int
	atts        []string
	srcs        []string
	snap        string
}

// composeSourceKeys names the forwarded source attachments for the snapshot.
func (a *App) composeSourceKeys() []string {
	keys := make([]string, len(a.composeSourceAttachments))
	for i, sa := range a.composeSourceAttachments {
		keys[i] = sa.MessageID + ":" + sa.PartName + ":" + sa.Name
	}
	return keys
}

// composeSnapshot is the compose content that would be lost on closing.
// Cached across rebuilds when none of the backing fields changed.
func (a *App) composeSnapshot() string {
	a.syncComposeMarkdownSession()
	srcs := a.composeSourceKeys()
	c := &a.composeSnapCache
	if c.valid &&
		c.to == a.composeTo &&
		c.cc == a.composeCC &&
		c.bcc == a.composeBCC &&
		c.subject == a.composeSubject &&
		c.body == a.composeBody &&
		c.bodyHTML == a.composeBodyHTML &&
		c.editorDirty == a.composeEditorDirty &&
		c.md == a.composeMD &&
		c.editorGen == a.composeEditorGen &&
		slices.Equal(c.atts, a.composeAttachments) &&
		slices.Equal(c.srcs, srcs) {
		return c.snap
	}
	dirtyFlag := ""
	if a.composeEditorDirty {
		dirtyFlag = "dirty"
	}
	snap := strings.Join([]string{a.composeTo, a.composeCC, a.composeBCC, a.composeSubject, a.composeBody, a.composeBodyHTML, dirtyFlag,
		strings.Join(a.composeAttachments, "\x00"), strings.Join(srcs, "\x00")}, "\x01")
	*c = composeSnapshotCache{
		valid:       true,
		to:          a.composeTo,
		cc:          a.composeCC,
		bcc:         a.composeBCC,
		subject:     a.composeSubject,
		body:        a.composeBody,
		bodyHTML:    a.composeBodyHTML,
		editorDirty: a.composeEditorDirty,
		md:          a.composeMD,
		editorGen:   a.composeEditorGen,
		atts:        slices.Clone(a.composeAttachments),
		srcs:        srcs,
		snap:        snap,
	}
	return snap
}

// composeHasUnsavedEdits reports whether an open compose session has changes relative to its baseline.
func (a *App) composeHasUnsavedEdits() bool {
	if !a.composeOpen {
		return false
	}
	if a.composeBaseline == "" {
		return false
	}
	return a.composeSnapshot() != a.composeBaseline
}

// guardComposeOpen prevents silently wiping a dirty compose window (including encrypted sessions,
// which are never auto-saved) when another compose opener is invoked. With unsaved edits it brings
// Compose to front and asks Save as draft / Discard / Keep writing; openFn runs once the window
// closes (Save or Discard), and "Keep writing" drops it. An untouched compose is replaced at once.
// It reports whether openFn ran.
func (a *App) guardComposeOpen(openFn func()) bool {
	return a.guardComposeOpenOpt(openFn, false)
}

// guardComposeOpenSticky is guardComposeOpen for content that must not get lost either (a mail
// whose send was undone): "Keep writing" keeps openFn waiting until the open compose closes.
func (a *App) guardComposeOpenSticky(openFn func()) bool {
	return a.guardComposeOpenOpt(openFn, true)
}

func (a *App) guardComposeOpenOpt(openFn func(), sticky bool) bool {
	if a.composeHasUnsavedEdits() {
		if prev := a.composePendingOpen; prev != nil && a.composePendingSticky && !sticky {
			// A sticky restore is already waiting: keep it and open the new request after it.
			a.composePendingOpen = func() {
				prev()
				a.guardComposeOpen(openFn)
			}
		} else {
			a.composePendingOpen = openFn
			a.composePendingSticky = sticky
		}
		a.composeCloseAsk = true
		a.composeWindowSeq++
		a.syncAuxWindows()
		return false
	}
	if !a.composePendingSticky {
		a.composePendingOpen = nil
	}
	openFn()
	return true
}

// keepWritingCompose answers the close/replace prompt with "Keep writing": the compose stays and
// a replacing opener is dropped (a sticky one waits for the window to close).
func (a *App) keepWritingCompose() {
	a.composeCloseAsk = false
	if !a.composePendingSticky {
		a.composePendingOpen = nil
	}
}

// closeCompose closes the compose window on purpose (sent, saved, discarded).
func (a *App) closeCompose() {
	// An opener that waited for this compose (guardComposeOpen) runs once it is closed.
	pending := a.composePendingOpen
	a.composePendingOpen, a.composePendingSticky = nil, false
	defer func() {
		if pending != nil {
			pending()
		}
	}()
	a.stopComposeAutoSaveTicker()
	a.composeSessionSeq++
	a.composeOpen, a.composeCloseAsk, a.composeBaseline = false, false, ""
	if a.when.ids == nil {
		a.when = whenUI{} // the time to send this mail
	}
	a.composeSnapCache = composeSnapshotCache{}
	a.disarmComposeSend()
	a.forgetDraftQuitQuestion()
	a.composeDraftID = ""
	a.composeInReplyTo = ""
	a.composeReferences = ""
	a.composeForwardHTML = ""
	a.composeForwardMsgID = ""
	a.composeKeepHTML = false
	a.composeBodyHTML = ""
	a.composeEditorLoadedGen = 0
	a.composeEditorDirty = false
	a.composeDirtyAt = time.Time{}
	a.composePrevSnap = ""
	a.composeAutoSaveLast = time.Time{}
	a.composeAutoSaveSavedAt = time.Time{}
	a.composeAutoSaveBusy = false
	a.composeAutoSaveSnap = ""
	a.composeMissingAttWarn = ""
	a.composeMissingAttAck = false
	a.composeHasDecrypted, a.composePlainWarn, a.composePlainAck = false, false, false
	a.composeWarnSendAt = 0
	a.composeTplOpen = false
	a.composeTplName = ""
	a.composeSourceMsg = nil
	a.resetComposeAIState()
	a.composeContactPickerOpen = false
	a.composeContactFilter = ""
	a.syncAuxWindows()
}

// discardCompose closes compose on "Verwerfen": a draft this compose session auto-saved goes
// too. A draft the user reopened from Drafts stays, since the discard drops only the edits.
func (a *App) discardCompose() {
	a.cancelComposeAutoSave()
	if a.composeOwnsDraft() {
		a.deleteDiscardedDraft(a.composeAccountID, a.composeDraftID)
	}
	a.composeDiscardedSeq = a.composeSessionSeq
	a.closeCompose()
}

// composeOwnsDraft reports whether composeDraftID was auto-saved by this compose session (not
// a draft the user opened from Drafts).
func (a *App) composeOwnsDraft() bool {
	return a.composeDraftID != "" && a.composeReplyType != "draft"
}

// deleteDiscardedDraft removes an auto-saved draft in the background (UI thread).
func (a *App) deleteDiscardedDraft(accountID, draftID string) {
	bc, err := a.client()
	if err != nil || draftID == "" || a.readOnly {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := bc.DiscardDraft(c, accountID, draftID); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Automatisch gespeicherter Entwurf nicht gelöscht: ", "Auto-saved draft not deleted: ")+a.errText(err), "warning")
			})
		}
	}()
}

// guardComposeClose runs every frame (UI thread): the window was closed by Escape, a click beside
// it or ✕ while it holds unsaved changes – it stays open and asks what to do with them.
func (a *App) guardComposeClose() {
	switch {
	case a.composeOpen && a.composeBaseline == "":
		a.composeBaseline = a.composeSnapshot()
	case !a.composeOpen && a.composeBaseline != "":
		if a.composeSnapshot() != a.composeBaseline {
			a.composeOpen, a.composeCloseAsk = true, true
			return
		}
		a.composeBaseline = ""
	}
}

func (a *App) OpenComposeNew() {
	a.guardComposeOpen(func() {
		a.openComposeNewImpl()
	})
}

func (a *App) openComposeNewImpl() {
	a.initComposeCommon("")
	a.composeSourceMsg = nil
	a.resetComposeAIState()
	a.composeReplyTo = ""
	a.composeReplyType = ""
	a.composeTo = ""
	a.composeCC = ""
	a.composeBCC = a.accountAlwaysBCC(a.composeAccountID)
	a.composeSubject = ""
	sig, sigHTML, sigBelow := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
	a.composeBody = appendAccountSignature("", sig)
	a.composeBodyHTML = buildComposeEditorInitialHTMLWithSig("", composeSignatureBlockHTMLFromParts(sig, sigHTML), sigBelow, "", "", nil, "")
	a.composeEditorGen++
	a.composeBaseline = a.composeSnapshot()
}

// OpenComposeFromMailto opens the compose dialog prefilled from a mailto: URI (UI thread).
func (a *App) OpenComposeFromMailto(rawURL string) {
	f, ok := ParseMailtoURL(rawURL)
	if !ok {
		return
	}
	a.guardComposeOpen(func() {
		a.openComposeNewImpl()
		a.composeTo = f.To
		a.composeCC = f.CC
		a.composeBCC = joinAddressLists(f.BCC, a.accountAlwaysBCC(a.composeAccountID))
		a.composeSubject = f.Subject
		if f.Body != "" {
			sig, sigHTML, sigBelow := a.composeSignatureParts(a.composeAccountID, a.composeFromEmail)
			a.composeBody = appendAccountSignature(f.Body, sig)
			a.composeBodyHTML = buildComposeEditorInitialHTMLWithSig(f.Body, composeSignatureBlockHTMLFromParts(sig, sigHTML), sigBelow, "", "", nil, "")
			a.composeEditorGen++
		}
		a.composeBaseline = a.composeSnapshot()
	})
}

// OpenComposeFromDraft opens a saved draft message in the compose modal for editing & sending,
// restoring BCC, threading headers, attachments, and tracking the original draft ID so saving replaces it and sending deletes it.
func (a *App) OpenComposeFromDraft(msg *backend.MessageDetail) {
	if msg == nil {
		return
	}
	if a.opts.Direct != nil && a.waitsForPictures(msg) {
		draft := *msg
		a.withPictures(&draft, func() { a.OpenComposeFromDraft(&draft) })
		return
	}
	if a.composeHasUnsavedEdits() {
		draft := *msg
		a.guardComposeOpen(func() { a.OpenComposeFromDraft(&draft) })
		return
	}
	// The draft as opened is the baseline: a frame drawn while it is filled in must not count as
	// unsaved edits.
	defer func() {
		if a.composeOpen && a.composeDraftID == msg.ID {
			a.composeBaseline = a.composeSnapshot()
		}
	}()
	a.initComposeCommon(msg.AccountID)
	if parsed, err := mail.ParseAddress(msg.From); err == nil && parsed.Address != "" {
		a.selectComposeIdentity(msg.AccountID, parsed.Address)
	}
	a.composeDraftID = msg.ID
	a.composeReplyTo = ""
	a.composeReplyType = "draft"
	if msg.Security.Encrypted && msg.Security.Decryption == "success" {
		a.composeHasDecrypted = true
		a.composeReplyEncrypted = true
		a.composeEncrypt = true
		if msg.Security.PGP {
			a.composeCryptoTech = 2
		} else if msg.Security.SMIME {
			a.composeCryptoTech = 1
		}
	}
	if msg.Headers != nil {
		a.composeInReplyTo = strings.TrimSpace(msg.Headers["in-reply-to"])
		a.composeReferences = strings.TrimSpace(msg.Headers["references"])
	}
	a.composeTo = strings.Join(msg.To, ", ")
	a.composeCC = strings.Join(msg.CC, ", ")
	a.composeBCC = strings.Join(msg.BCC, ", ")
	a.composeSubject = msg.Subject
	for _, att := range msg.Attachments {
		a.composeSourceAttachments = append(a.composeSourceAttachments, backend.SourceAttachment{
			MessageID: msg.ID,
			PartName:  att.PartName,
			Name:      att.Name,
		})
	}
	body := msg.BodyText
	if strings.TrimSpace(body) == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		body, _ = htmlMailMarkdown(msg.BodyHtml)
	}
	a.composeBody = body
	blockRemote := !a.readerRemoteImagesAllowedForMsg(msg)
	// Those withPictures fetched are in the editor before anyone can type.
	draftPics, picsLoaded := a.loadedPictures(msg.ID)
	if strings.TrimSpace(msg.BodyHtml) != "" {
		a.composeBodyHTML = SanitizeEmailHTML(msg.BodyHtml, draftPics, blockRemote)
		if !a.composeWYSIWYGAvailable() {
			// Without the HTML editor (phone, Linux without WebKitGTK 6.0) the text area would
			// save and send BodyText alone, losing formatting and images: an HTML draft opens in
			// Markdown mode, whose text keeps the formatting and references the images, and
			// whose signature, quote and forwarded mail stay HTML.
			a.composeMD = true
		}
	} else {
		a.composeBodyHTML = buildComposeEditorInitialHTML(body, "", "", "", nil, "")
	}
	a.composeEditorGen++
	if a.composeMD {
		a.syncComposeMarkdownSession()
	}
	if hasEmbeddedPictures(msg.BodyHtml) && !picsLoaded {
		a.composePicsMissing = msg.ID // not saved or sent until they are in the editor
		a.loadInlineImagesForCompose(msg.ID, msg.BodyHtml, "", "", false, blockRemote, a.composeEditorGen)
	}
}

// isDraftsMessage reports whether msg resides in a Drafts folder.
func (a *App) isDraftsMessage(msg *backend.MessageDetail) bool {
	if msg == nil {
		return false
	}
	for _, f := range a.folders {
		if f.ID == msg.FolderID {
			if strings.EqualFold(f.Type, "drafts") || slices.Contains(f.SpecialUse, "drafts") {
				return true
			}
			base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(f.Path, "\\", "/"))))
			if base == "drafts" || base == "entwürfe" || base == "entwuerfe" {
				return true
			}
			return false
		}
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(strings.ReplaceAll(msg.Folder, "\\", "/"))))
	return base == "drafts" || base == "entwürfe" || base == "entwuerfe"
}

func (a *App) OpenComposeTo(to string) {
	trimmed := strings.TrimSpace(to)
	a.guardComposeOpen(func() {
		a.openComposeNewImpl()
		a.composeTo = trimmed
		a.composeBaseline = a.composeSnapshot()
	})
}
