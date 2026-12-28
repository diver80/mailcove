package nativeui

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
)

// SaveDraft saves a draft in the Drafts folder (UI thread). When replacing an existing draft
// (req.DraftMessageID != ""), the previous draft copy is deleted after the new one succeeds.
func (a *App) SaveDraft(ctx context.Context, req backend.ComposeRequest, successMsg string) {
	if a.composeBusy {
		return
	}
	bc, err := a.client()
	if err != nil || (a.readOnly && !req.OpenWindow) {
		a.toast(a.tr("Read-Only oder Offline: Entwurf nicht gespeichert", "Read-only or offline: draft not saved"), "error")
		return
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = backend.NewIdempotencyKey()
	}
	fwdMsgID := a.composeForwardMsgID
	fwdHTML := a.composeForwardHTML
	keepHTML := a.composeKeepHTML
	fwdTitle := a.tr("Weitergeleitete Nachricht", "Forwarded message")
	fwdFrom, fwdDate, fwdSubj, fwdSep := a.composeForwardFrom, a.composeForwardDate, a.composeForwardSubj, a.composeForwardSep
	dc := a.opts.Direct
	ed := a.composeEditor
	usingWYSIWYG := a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil
	// The editor, or in Markdown mode the HTML kept beside the text, lacks the forwarded pictures.
	picsMissing := a.composePicturesPending() && (usingWYSIWYG || req.BodyHTML != "")
	sessSeq := a.composeSessionSeq
	a.composeBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second+forwardedImagesTimeout)
		defer cancel()
		var imgErr error
		if usingWYSIWYG {
			if htmlOut, textOut, ok := ed.ReadContent(c); ok {
				req.BodyHTML = htmlOut
				req.Body = textOut
				req.IsHTML = true
			}
		}
		if picsMissing && req.BodyHTML != "" {
			imgErr = errPicturesMissing
		}
		if keepHTML && fwdHTML != "" && req.BodyHTML == "" {
			var inlineImgs map[string]mailengine.InlineImage
			inlineImgs, imgErr = a.forwardedImages(c, dc, fwdMsgID, fwdHTML)
			req.BodyHTML = BuildForwardHTML(extractUserTopText(req.Body, fwdSep), fwdTitle, fwdFrom, fwdDate, fwdSubj, fwdHTML, inlineImgs)
		}
		raw, err := json.RawMessage(nil), imgErr
		if err == nil {
			raw, err = bc.ComposeDraft(c, req)
		}
		a.emitUpdate(func() {
			a.composeBusy = false
			if err != nil {
				a.toast(a.tr("Fehler: ", "Error: ")+a.errText(err), "error")
				return
			}
			res := backend.ParseComposeResult(raw)
			if req.DraftMessageID != "" && a.selectedID == req.DraftMessageID && res.DraftID != "" && res.DraftID != req.DraftMessageID {
				a.selectedID = ""
				a.selectedMsg = nil
				a.syncPreviewForMessage(nil)
			}
			if a.composeOpen && a.composeSessionSeq == sessSeq {
				a.closeCompose()
			}
			a.toast(successMsg, "success")
			a.startMessageLoad(ctx)
			a.refreshFoldersBackground(ctx)
		})
	}()
}

func extractUserTopText(body, sep string) string {
	if sep != "" {
		if idx := strings.Index(body, sep); idx >= 0 {
			return strings.TrimSpace(body[:idx])
		}
	}
	return strings.TrimSpace(body)
}

// SendCompose sends the compose modal content directly via SMTP (UI thread). The idempotency key is
// derived from the compose session and the content: a retry of the same content can never
// send twice, while edited content gets a new key.
func (a *App) SendCompose(ctx context.Context, req backend.ComposeRequest) {
	if a.composeNonce == "" {
		a.composeNonce = backend.NewIdempotencyKey()
	}
	a.cancelComposeAutoSave()
	a.markComposeSessionSent(a.composeSessionSeq)
	a.sendPreparedCompose(ctx, req, a.composeNonce, a.composeForwardMsgID, a.composeForwardHTML, a.composeKeepHTML,
		a.composeForwardFrom, a.composeForwardDate, a.composeForwardSubj, a.composeForwardSep, a.composeSessionSeq, nil, nil)
}

// sendPreparedCompose builds and sends a mail off the UI thread. ps is its bar when it is sent with
// an undo countdown.
func (a *App) sendPreparedCompose(ctx context.Context, req backend.ComposeRequest, composeNonce, fwdMsgID, fwdHTML string, keepHTML bool, fwdFrom, fwdDate, fwdSubj, fwdSep string, fromSessionSeq uint64, restoreOnErr *composeDraftBackup, ps *pendingComposeSend) {
	if fromSessionSeq != 0 && a.composeBusy {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		if ps != nil {
			a.popPendingSend(ps.Nonce)
		}
		a.toast(a.tr("Senden nicht erlaubt (Read-Only oder Offline)", "Sending not allowed (read-only or offline)"), "error")
		if restoreOnErr != nil && !a.composeOpen {
			a.restoreComposeFromBackup(*restoreOnErr)
		}
		return
	}
	if composeNonce == "" {
		composeNonce = backend.NewIdempotencyKey()
	}
	var srcAttKeys []string
	for _, sa := range req.SourceAttachments {
		srcAttKeys = append(srcAttKeys, sa.MessageID+":"+sa.PartName+":"+sa.Name)
	}
	fwdTitle := a.tr("Weitergeleitete Nachricht", "Forwarded message")
	dc := a.opts.Direct
	ed := a.composeEditor
	usingWYSIWYG := fromSessionSeq != 0 && !req.IsHTML && a.composeUsingWYSIWYG() && ed != nil && ed.Widget() != nil
	// The editor, or in Markdown mode the HTML kept beside the text, lacks the forwarded pictures.
	picsMissing := fromSessionSeq != 0 && a.composePicturesPending() && (usingWYSIWYG || req.BodyHTML != "")
	if fromSessionSeq != 0 {
		a.composeBusy = true
	}
	a.sendHandovers.Add(1)
	go func() {
		defer a.sendHandovers.Done()
		defer safe.Recover("ui.composeSend")
		c, cancel := context.WithTimeout(ctx, backend.ComposeSendTimeout)
		defer cancel()
		var imgErr error
		if usingWYSIWYG {
			if htmlOut, textOut, ok := ed.ReadContent(c); ok {
				req.BodyHTML = htmlOut
				req.Body = textOut
				req.IsHTML = true
			}
		}
		if picsMissing && req.BodyHTML != "" {
			imgErr = errPicturesMissing
		}
		if keepHTML && fwdHTML != "" && req.BodyHTML == "" {
			var inlineImgs map[string]mailengine.InlineImage
			inlineImgs, imgErr = a.forwardedImages(c, dc, fwdMsgID, fwdHTML)
			req.BodyHTML = BuildForwardHTML(extractUserTopText(req.Body, fwdSep), fwdTitle, fwdFrom, fwdDate, fwdSubj, fwdHTML, inlineImgs)
		}
		req.IdempotencyKey = backend.ContentIdempotencyKey(composeNonce, "send",
			req.AccountID, req.IdentityID, req.FromEmail, req.DraftMessageID,
			strings.Join(req.To, ","), strings.Join(req.CC, ","), strings.Join(req.BCC, ","),
			req.Subject, req.Body, req.BodyHTML, req.ReplyToMessageID, req.ReplyType, req.Sign,
			strings.Join(req.Attachments, ","), strings.Join(srcAttKeys, ","), strconv.FormatInt(req.SendAt, 10))
		raw, err := json.RawMessage(nil), imgErr
		if err == nil {
			raw, err = bc.ComposeSend(c, req)
		}
		a.emitUpdate(func() {
			if fromSessionSeq != 0 {
				a.composeBusy = false
			}
			res := backend.ParseComposeResult(raw)
			if ps != nil {
				if err == nil && res.Undo {
					a.pendingSendQueued(ps, res)
					return
				}
				a.popPendingSend(ps.Nonce)
				a.finishQuitAfterSends(err == nil)
			}
			if err != nil {
				if fromSessionSeq != 0 {
					a.unmarkComposeSessionSent(fromSessionSeq)
				}
				if fromSessionSeq != 0 && !backend.IsOutcomeUnknown(err) {
					a.composeNonce = backend.NewIdempotencyKey()
				}
				if restoreOnErr != nil {
					if !a.composeOpen {
						a.restoreComposeFromBackup(*restoreOnErr)
						a.toast(a.tr("Senden fehlgeschlagen — E-Mail wieder im Editor: ", "Send failed — email restored in compose: ")+a.errText(err), "error")
					} else if req.Encrypt || restoreOnErr.HasDecrypted {
						// Never upload an encrypted mail or decrypted reply as an unencrypted IMAP draft.
						a.toast(a.tr("Verschlüsseltes Senden fehlgeschlagen (nicht unverschlüsselt als Entwurf gespeichert): ", "Encrypted send failed (not saved unencrypted as draft): ")+a.errText(err), "error")
					} else if imgErr != nil {
						// Not as a draft either: it would lack the pictures of the forwarded mail.
						a.toast(a.tr("Nicht gesendet und nicht als Entwurf gesichert: ", "Not sent and not saved as a draft: ")+a.errText(err), "error")
					} else {
						// Another compose window is currently open; save failed email as Draft so nothing is lost.
						draftReq := req
						draftReq.IdempotencyKey = backend.NewIdempotencyKey()
						a.goSafe("composeSendFallbackDraft", func() {
							dctx, dcancel := context.WithTimeout(context.Background(), 15*time.Second)
							defer dcancel()
							_, _ = bc.ComposeDraft(dctx, draftReq)
						})
						a.toast(a.tr("Senden fehlgeschlagen — als Entwurf gesichert: ", "Send failed — saved as draft: ")+a.errText(err), "error")
					}
					return
				}
				a.toast(a.tr("Senden fehlgeschlagen: ", "Send failed: ")+a.errText(err), "error")
				return
			}
			if req.DraftMessageID != "" && a.selectedID == req.DraftMessageID {
				a.selectedID = ""
				a.selectedMsg = nil
				a.syncPreviewForMessage(nil)
			}
			if fromSessionSeq != 0 && a.composeOpen && a.composeSessionSeq == fromSessionSeq {
				if a.composeDraftID != "" && a.composeDraftID != req.DraftMessageID {
					// A racing autosave completed while this send was in flight: clean up the orphan draft.
					a.deleteDiscardedDraft(req.AccountID, a.composeDraftID)
				}
				a.closeCompose()
			}
			if fromSessionSeq != 0 {
				a.disarmComposeSend()
			}
			if req.DraftMessageID != "" {
				a.startMessageLoad(ctx)
				a.refreshFoldersBackground(ctx)
			}
			if res.Queued {
				a.LoadOutbox(ctx)
				a.toast(a.tr("Offline – in Postausgang eingereiht", "Offline – queued in Outbox")+a.composeSecuritySuffix(res.Security), "warning")
				return
			}
			if res.Scheduled {
				a.LoadOutbox(ctx)
				a.toast(a.tr("Geplant für ", "Scheduled for ")+a.formatSendAt(time.Unix(res.ScheduledAt, 0))+a.tr(" – im Postausgang", " – in the Outbox")+a.composeSecuritySuffix(res.Security), "success")
				return
			}
			if res.SentCopyFailed {
				a.toast(a.tr("E-Mail gesendet – aber nicht in „Gesendet“ abgelegt", "Email sent – but not stored in Sent"), "warning")
				return
			}
			a.toast(a.tr("E-Mail gesendet", "Email sent")+a.composeSecuritySuffix(res.Security), "success")
		})
	}()
}

// LoadOutbox fetches all pending or failed outgoing emails from the offline outbox.
func (a *App) LoadOutbox(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		items, lerr := bc.OutboxList(c)
		if lerr != nil {
			return
		}
		a.emitUpdate(func() {
			a.setOutboxItems(items)
		})
	}()
}

// FlushOutbox immediately retries all messages currently in the offline outbox.
func (a *App) FlushOutbox(ctx context.Context) {
	if a.outboxBusy {
		return
	}
	bc, err := a.client()
	if err != nil || a.readOnly {
		return
	}
	a.outboxBusy = true
	go func() {
		c, cancel := context.WithTimeout(ctx, backend.ComposeSendTimeout)
		defer cancel()
		sent, rem, ferr := bc.OutboxFlush(c)
		items, _ := bc.OutboxList(c)
		a.emitUpdate(func() {
			a.outboxBusy = false
			if items != nil || ferr == nil {
				a.setOutboxItems(items)
			}
			if ferr != nil {
				a.toast(a.tr("Postausgang-Versand fehlgeschlagen: ", "Outbox send failed: ")+a.errText(ferr), "error")
				return
			}
			if sent > 0 && rem == 0 {
				a.toast(a.trf("%d E-Mail(s) aus Postausgang gesendet", "Sent %d email(s) from Outbox", sent), "success")
				a.outboxOpen = false
			} else if sent > 0 {
				a.toast(a.trf("%d gesendet, %d verbleiben im Postausgang", "%d sent, %d remaining in Outbox", sent, rem), "warning")
			} else if rem > 0 {
				a.toast(a.trf("Noch %d E-Mail(s) im Postausgang (Details prüfen)", "%d email(s) still in Outbox (check errors)", rem), "warning")
			}
		})
	}()
}

// DeleteOutboxItem removes a single queued or failed email from the offline outbox.
func (a *App) DeleteOutboxItem(ctx context.Context, id string) {
	bc, err := a.client()
	if err != nil || a.readOnly || id == "" {
		return
	}
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if derr := bc.OutboxDelete(c, id); derr != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Löschen fehlgeschlagen: ", "Delete failed: ")+a.errText(derr), "error")
			})
			return
		}
		items, _ := bc.OutboxList(c)
		a.emitUpdate(func() {
			a.setOutboxItems(items)
			if len(items) == 0 {
				a.outboxOpen = false
			}
			a.toast(a.tr("Ungesendete E-Mail verworfen", "Unsent email discarded"), "info")
		})
	}()
}
