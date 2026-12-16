package nativeui

// Signal-driven sections: filter fields re-render the list they filter, not the whole window,
// and the list and folder reloads that follow mail actions are coalesced.

import (
	"context"
	"time"
)

// quickRuleFields are the quick-rule condition fields the preview follows.
type quickRuleFields struct {
	from, subject, header string
}

// quickRuleFieldsSig reads the condition fields' signals (a tracked read for ui.DynamicOn).
func (a *App) quickRuleFieldsSig() func() quickRuleFields {
	from, subj, hdr := a.strSig(&a.quickRuleFromText), a.strSig(&a.quickRuleSubjectText), a.strSig(&a.quickRuleHeaderText)
	return func() quickRuleFields {
		return quickRuleFields{from: from.Get(), subject: subj.Get(), header: hdr.Get()}
	}
}

// applyQuickRuleFields copies the fields' current values into the App (a section re-rendering
// on a keystroke may run before the field's OnChange did).
func (a *App) applyQuickRuleFields(k quickRuleFields) {
	a.quickRuleFromText, a.quickRuleSubjectText, a.quickRuleHeaderText = k.from, k.subject, k.header
}

// moveListKey is what the move picker's folder list shows: the filter and the highlighted row.
type moveListKey struct {
	filter string
	cursor int
}

// listRefreshDelay coalesces the list and folder reloads after a burst of mail actions (e e e).
const listRefreshDelay = 250 * time.Millisecond

// refreshAfterAction reloads the list on screen and the folder counts once a burst of mail
// actions settled, instead of once per action (UI thread). Without a UI loop it reloads at once.
func (a *App) refreshAfterAction(ctx context.Context) {
	if a.updateUI == nil {
		a.startMessageLoad(ctx)
		a.refreshFoldersBackground(ctx)
		return
	}
	a.listRefreshSeq++
	seq := a.listRefreshSeq
	time.AfterFunc(listRefreshDelay, func() {
		a.postUI(func() {
			if seq != a.listRefreshSeq {
				return // a later action asked again
			}
			a.startMessageLoad(ctx)
			a.refreshFoldersBackground(ctx)
		})
	})
}
