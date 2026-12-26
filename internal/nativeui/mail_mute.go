package nativeui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

// muteKey mutes the conversations of the checked mails or the open one, or unmutes them when all
// of them are muted.
func (a *App) muteKey(ctx context.Context) {
	ids := a.CheckedMessageIDs()
	if len(ids) == 0 && a.selectedID != "" {
		ids = []string{a.selectedID}
	}
	a.setMailsMuted(ctx, ids, !a.mailsMuted(ids))
}

// mailsMuted reports whether the conversations of all the mails ids are muted.
func (a *App) mailsMuted(ids []string) bool {
	hdrs := a.headersFor(ids)
	if len(hdrs) == 0 && a.selectedMsg != nil && slices.Contains(ids, a.selectedMsg.ID) {
		return a.selectedMsg.Muted
	}
	return len(hdrs) > 0 && !slices.ContainsFunc(hdrs, func(m backend.MessageHeader) bool { return !m.Muted })
}

func (a *App) muteLabel(muted bool) string {
	if muted {
		return a.tr("Unterhaltung nicht mehr stummschalten", "Unmute conversation")
	}
	return a.tr("Unterhaltung stummschalten", "Mute conversation")
}

// setMailsMuted mutes or unmutes the conversations of the mails ids (UI thread). In Focus the open
// mail makes way for its neighbour, as Focus no longer lists it.
func (a *App) setMailsMuted(ctx context.Context, ids []string, muted bool) {
	if len(ids) == 0 || a.blockedReadOnly() {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	label := a.tr("Unterhaltung stummgeschaltet: neue Antworten ohne Fokus und Mitteilung", "Conversation muted: new replies skip Focus and notifications")
	if !muted {
		label = a.tr("Unterhaltung nicht mehr stumm", "Conversation unmuted")
	}
	neighbor := ""
	if len(ids) == 1 {
		neighbor = a.neighborAfterRemoval(ids[0])
	}
	// show sets it in what is on the screen, also when the open mail is another one of the conversation.
	show := func(ids []string, on bool) {
		for i := range a.messages {
			if slices.Contains(ids, a.messages[i].ID) {
				a.messages[i].Muted = on
			}
		}
		if m := a.selectedMsg; m != nil && (slices.Contains(ids, m.ID) || a.inOpenConversation(ids)) {
			m.Muted = on
		}
	}
	marker := a.beginUndoable(label)
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		changed, err := bc.MuteConversations(c, ids, muted)
		a.emitUpdate(func() {
			if err != nil {
				a.finishUndoable(marker, nil)
				a.toast(a.errText(err), "error")
				return
			}
			var done *undoAction
			if len(changed) > 0 {
				done = &undoAction{Kind: "call", Label: label, CreatedAt: clockNow(), revert: func(c context.Context, bc *backend.Client) (int, error) {
					back, err := bc.MuteConversations(c, changed, !muted)
					if err == nil {
						a.emitUpdate(func() { show(changed, !muted) })
					}
					return len(back), err
				}}
			}
			a.finishUndoable(marker, done)
			show(ids, muted)
			for _, id := range ids {
				delete(a.checkedIDs, id)
			}
			if m := a.selectedMsg; m != nil && slices.Contains(ids, m.ID) {
				if muted && a.focusListed() && !m.Flagged {
					a.selectedID, a.selectedMsg = "", nil
					a.afterOpenMailRemoved(context.Background(), neighbor)
				}
			}
			a.toast(label, "success")
			a.refreshAfterAction(context.Background())
		})
	}()
}

// inOpenConversation reports whether one of the mails ids is in the open mail's conversation.
func (a *App) inOpenConversation(ids []string) bool {
	conv := a.conversation.conv
	return conv != nil && a.conversation.forID == a.selectedID && slices.ContainsFunc(conv.Messages, func(m backend.ConversationMessage) bool { return slices.Contains(ids, m.ID) })
}

// canBlockSender reports whether msg's sender is somebody the user can block.
func (a *App) canBlockSender(msg *backend.MessageDetail) bool {
	if msg == nil || a.readOnly {
		return false
	}
	addr := triage.SenderAddress(msg.From)
	if addr == "" {
		return false
	}
	return !slices.ContainsFunc(a.accounts, func(acc backend.Account) bool {
		return slices.ContainsFunc(acc.Identities, func(id backend.AccountIdentity) bool { return strings.EqualFold(strings.TrimSpace(id.Email), addr) })
	})
}

func (a *App) blockLabel(msg *backend.MessageDetail) string {
	if msg.SenderBlocked {
		return a.tr("Absender nicht mehr blockieren", "Unblock sender")
	}
	return a.tr("Absender blockieren", "Block sender")
}

// setSenderBlocked blocks or unblocks msg's sender with a filter rule (UI thread).
func (a *App) setSenderBlocked(ctx context.Context, msg *backend.MessageDetail, blocked bool) {
	if msg == nil || a.blockedReadOnly() {
		return
	}
	bc, err := a.client()
	if err != nil {
		a.toast(a.errText(err), "error")
		return
	}
	account, from, addr := msg.AccountID, msg.From, triage.SenderAddress(msg.From)
	rule := a.tr("Blockierte Absender", "Blocked senders")
	label := a.trf("%s blockiert: neue Mails landen im Papierkorb", "%s blocked: new emails go to the trash", addr)
	if !blocked {
		label = a.trf("%s nicht mehr blockiert", "%s unblocked", addr)
	}
	show := func(on bool) {
		if m := a.selectedMsg; m != nil && m.AccountID == account && triage.SenderAddress(m.From) == addr {
			m.SenderBlocked = on
		}
	}
	marker := a.beginUndoable(label)
	go func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		changed, err := bc.BlockSender(c, account, from, rule, blocked)
		a.emitUpdate(func() {
			if err != nil {
				a.finishUndoable(marker, nil)
				a.toast(a.errText(err), "error")
				return
			}
			var done *undoAction
			if changed {
				done = &undoAction{Kind: "call", Label: label, CreatedAt: clockNow(), revert: func(c context.Context, bc *backend.Client) (int, error) {
					back, err := bc.BlockSender(c, account, from, rule, !blocked)
					if err != nil || !back {
						return 0, err
					}
					a.emitUpdate(func() { show(!blocked) })
					return 1, nil
				}}
			}
			a.finishUndoable(marker, done)
			show(blocked)
			a.toast(label, "success")
			a.refreshAfterAction(context.Background())
		})
	}()
}
