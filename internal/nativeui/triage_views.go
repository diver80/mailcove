package nativeui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	style "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// The AI triage views are virtual folders under Focus, one per suggested action ("triage:archive",
// …). Each lists the mails whose suggestion of that action still waits, as the review dialog's
// group does, so they can be read and decided one by one in the normal list and reader: the bar
// above the list applies or dismisses the listed (or checked) mails, the card above an open mail
// its own suggestion, and o / ⇧O do the same from the keyboard. Desktop and phone share all of it.

const triageNavPrefix = "triage:"

// triageNavAction is the suggested action of an AI triage view.
func triageNavAction(nav string) (string, bool) {
	if len(nav) <= len(triageNavPrefix) || nav[:len(triageNavPrefix)] != triageNavPrefix {
		return "", false
	}
	act := nav[len(triageNavPrefix):]
	if !slices.Contains(suggestionOrder, act) {
		return "", false
	}
	return act, true
}

// suggestionStillNeeded: a mail read, starred or snoozed meanwhile no longer needs that action.
func suggestionStillNeeded(action string, unread, flagged, snoozed bool) bool {
	switch action {
	case config.TriageActRead:
		return unread
	case config.TriageActStar:
		return !flagged
	case config.TriageActSnooze:
		return !snoozed
	}
	return true
}

// pendingSuggestionIDs are the mails whose suggestion of action waits (UI thread).
func (a *App) pendingSuggestionIDs(action string) []string {
	ids := []string{}
	for id, c := range a.triageState.Classifications {
		if c.Suggestion.Open() && c.Suggestion.Action == action {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// triageViewCounts is how many mails each AI triage view lists (the review dialog's groups).
func (a *App) triageViewCounts() map[string]int {
	out := map[string]int{}
	if !a.cfg.Features.Triage {
		return out
	}
	for act, list := range a.reviewGroups() {
		out[act] = len(list)
	}
	return out
}

// triageViewTitle names the view of action in the sidebar and above the list.
func (a *App) triageViewTitle(action string) string {
	return a.tr("KI: ", "AI: ") + a.suggestionLabel(action)
}

// renderTriageSidebarItems groups the AI triage views under Focus (desktop sidebar) behind a
// collapsible "✦ AI suggestions" header so they are clearly distinct from real mailbox folders.
func (a *App) renderTriageSidebarItems() {
	counts := a.triageViewCounts()
	total := 0
	var actions []string
	for _, act := range suggestionOrder {
		n := counts[act]
		total += n
		if n > 0 || a.navID == triageNavPrefix+act {
			actions = append(actions, act)
		}
	}
	if len(actions) == 0 {
		return
	}
	t := currentTheme(ui.Current())
	open := a.secTriageOpen
	hdrLabel := a.tr("KI-Vorschläge", "AI suggestions")
	hdr := ui.ButtonBase().Key("sb-triage-group").Style(
		style.Width(style.Fill), style.Padding(t.Space(1), t.Space(2), t.Space(1), t.Space(2)+10),
		style.Gap(5), style.Align(style.Center), style.Justify(style.Start), style.Radius(6),
		style.Hover(style.Background(style.Palette.SurfaceHover)),
	).Label(hdrLabel)
	hdr.Children(func() {
		chev := iconChevronRt
		if open {
			chev = iconChevronDn
		}
		ui.Icon(chev).Style(style.Width(11), style.Height(11), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		ui.Icon(iconSparkles).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		ui.Text(hdrLabel).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if !open && total > 0 {
			ui.Badge(fmt.Sprintf("%d", total))
		}
	})
	hdr.OnClick(func() {
		a.secTriageOpen = !a.secTriageOpen
		a.notifyUI()
	})
	if !open {
		return
	}
	for _, act := range actions {
		nav := triageNavPrefix + act
		n := counts[act]
		item := ui.SidebarItem(nav, suggestionIcon(act), a.suggestionLabel(act))
		item.Style(style.Padding(t.Space(1.5), t.Space(2), t.Space(1.5), t.Space(2)+22))
		item.Tooltip(a.tr("Mails mit diesem Vorschlag der KI-Triage", "Emails with this AI triage suggestion"))
		item.Children(func() {
			if n > 0 {
				ui.Badge(fmt.Sprintf("%d", n))
			}
		})
	}
}

// renderPhoneTriageRows groups the AI triage views indented under Focus on the phone behind a
// collapsible "✦ AI suggestions" row with a ≥44pt touch target.
func (a *App) renderPhoneTriageRows() {
	counts := a.triageViewCounts()
	total := 0
	var actions []string
	for _, act := range suggestionOrder {
		n := counts[act]
		total += n
		if n > 0 || a.navID == triageNavPrefix+act {
			actions = append(actions, act)
		}
	}
	if len(actions) == 0 {
		return
	}
	open := a.secTriageOpen
	hdrLabel := a.tr("KI-Vorschläge", "AI suggestions")
	hdr := ui.ButtonBase().Key("ph-triage-group").Style(
		style.Width(style.Fill), style.MinHeight(44), style.Padding(8, 14, 8, 22),
		style.Gap(8), style.Align(style.Center), style.Justify(style.Start),
		style.Hover(style.Background(style.Palette.SurfaceHover)),
	).Label(hdrLabel)
	hdr.Children(func() {
		chev := iconChevronRt
		if open {
			chev = iconChevronDn
		}
		ui.Icon(chev).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
		ui.Icon(iconSparkles).Style(style.Width(15), style.Height(15), style.TextColor(style.Palette.Accent), style.NoShrink(true))
		ui.Text(hdrLabel).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		if !open && total > 0 {
			ui.Badge(fmt.Sprintf("%d", total))
		}
	})
	hdr.OnClick(func() {
		a.secTriageOpen = !a.secTriageOpen
		a.notifyUI()
	})
	if !open {
		return
	}
	for _, act := range actions {
		a.phoneBoxRow(triageNavPrefix+act, suggestionIcon(act), a.suggestionLabel(act), counts[act], 2)
	}
}

// listedMailIDs are the mails of the list on screen, in its order (UI thread).
func (a *App) listedMailIDs() []string {
	vis := a.visibleMessageIndices()
	out := make([]string, 0, len(vis))
	for _, i := range vis {
		out = append(out, a.messages[i].ID)
	}
	return out
}

// renderTriageViewBar replaces the triage banner in an AI triage view: what the AI suggests, and
// apply / dismiss for the checked mails, or else all listed ones.
func (a *App) renderTriageViewBar(phone bool, action string) {
	clr := suggestionColor(action)
	ids := a.CheckedMessageIDs()
	scope := a.tr("alle", "all")
	if len(ids) > 0 {
		scope = a.trf("%d ausgewählte", "%d selected", len(ids))
	} else {
		ids = a.listedMailIDs()
		if a.mailListFilter != 0 {
			scope = a.trf("%d gefilterte", "%d filtered", len(ids))
		}
	}
	fs := float32(12.5)
	if phone {
		fs = 14
	}
	ui.Row().Key("triage-view-bar").Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(8), style.Align(style.Center), style.Wrap(true),
		style.Background(withAlpha(clr, 0.08)), style.BorderWidth(0, 0, 1, 0), style.BorderColor(withAlpha(clr, 0.30))).Children(func() {
		ui.Icon(iconSparkles).Style(style.Width(14), style.Height(14), style.TextColor(clr), style.NoShrink(true))
		msg := a.tr("Die KI schlägt vor: ", "The AI suggests: ") + a.suggestionLabel(action)
		if a.triageRev.running {
			msg = a.triageProgressText()
		}
		ui.Text(msg).Style(style.FontSize(fs), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(120))
		if len(ids) > 0 {
			if !a.readOnly {
				ok := iconLabelBtn("tv-apply", suggestionIcon(action), a.trf("Übernehmen (%s)", "Apply (%s)", scope), true,
					a.withKey(a.tr("Vorschlag für diese Mails ausführen", "Carry out the suggestion for these emails"), "mail.suggestion-apply"))
				if phone {
					ok.Style(style.MinHeight(44), style.Padding(8, 12))
				}
				if a.triageRev.busy {
					ok.Disabled(true)
				}
				ok.OnClick(func() {
					if !a.confirmBulkTriageApply(action, ids) {
						a.notifyUI()
						return
					}
					a.decideSuggestions(context.Background(), ids, true)
					a.notifyUI()
				})
			}
			no := iconLabelBtn("tv-dismiss", iconX, a.trf("Verwerfen (%s)", "Dismiss (%s)", scope), false,
				a.withKey(a.tr("Vorschlag verwerfen, die Mails bleiben, wie sie sind", "Dismiss the suggestion, the emails stay as they are"), "mail.suggestion-dismiss"))
			if phone {
				no.Style(style.MinHeight(44), style.Padding(8, 12))
			}
			no.OnClick(func() {
				a.decideSuggestions(context.Background(), ids, false)
				a.notifyUI()
			})
		}
		ov := ghostIconBtn("tv-overview", iconSparkles, a.tr("Übersicht & Verlauf der KI-Triage", "AI triage overview & history"), ghostNeutral, false, false)
		if phone {
			ov.Style(style.MinWidth(44), style.MinHeight(44))
		}
		ov.OnClick(func() {
			a.OpenTriageReview(context.Background())
			a.notifyUI()
		})
	})
}

// renderSuggestionCard is the card above an open mail whose AI triage suggestion waits: the
// suggestion with its reason, and apply / dismiss (desktop and phone).
func (a *App) renderSuggestionCard(msg *backend.MessageDetail) {
	if msg == nil || !a.cfg.Features.Triage {
		return
	}
	sg := a.openSuggestion(msg.ID)
	if sg == nil {
		return
	}
	phone := a.isPhone()
	clr := suggestionColor(sg.Action)
	ui.Column().Key("triage-sugg-card").Style(style.Width(style.Fill), style.Padding(8, 12), style.Radius(8), style.Gap(6),
		style.Background(withAlpha(clr, 0.08)), style.BorderWidth(1), style.BorderColor(withAlpha(clr, 0.35))).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Icon(suggestionIcon(sg.Action)).Style(style.Width(14), style.Height(14), style.TextColor(clr), style.NoShrink(true))
			ui.Text(a.tr("KI-Vorschlag: ", "AI suggestion: ")+a.suggestionLabel(sg.Action)).
				Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(120))
			if sg.Protected != "" {
				miniTag(a.protectedLabel(sg.Protected), style.Palette.Warning, withAlpha(style.Palette.Warning, 0.14))
			}
			if sg.Confidence > 0 {
				ui.Text(fmt.Sprintf("%d %%", int(sg.Confidence*100+0.5))).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			}
		})
		if sg.Reason != "" {
			ui.Text(sg.Reason).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		if sg.SnoozeUntil != "" {
			if until, err := time.Parse(time.RFC3339, sg.SnoozeUntil); err == nil {
				ui.Text(a.tr("Bis ", "Until ")+formatSnoozeWake(until.Unix(), a.uiLang())).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			id := msg.ID
			if !a.readOnly {
				ok := iconLabelBtn("sugg-apply", suggestionIcon(sg.Action), a.tr("Übernehmen", "Apply"), true, a.withKey(a.tr("Vorschlag ausführen", "Carry out the suggestion"), "mail.suggestion-apply"))
				if phone {
					ok.Style(style.MinHeight(44), style.Padding(8, 12))
				}
				if a.triageRev.busy {
					ok.Disabled(true)
				}
				ok.OnClick(func() {
					a.decideSuggestions(context.Background(), []string{id}, true)
					a.notifyUI()
				})
			}
			no := iconLabelBtn("sugg-dismiss", iconX, a.tr("Verwerfen", "Dismiss"), false, a.withKey(a.tr("Vorschlag verwerfen", "Dismiss the suggestion"), "mail.suggestion-dismiss"))
			if phone {
				no.Style(style.MinHeight(44), style.Padding(8, 12))
			}
			no.OnClick(func() {
				a.decideSuggestions(context.Background(), []string{id}, false)
				a.notifyUI()
			})
		})
	})
}

// confirmBulkTriageApply guards bulk-apply clicks with the same
// double-action confirmation used by keyboard 'o' when acting on >1 email.
func (a *App) confirmBulkTriageApply(action string, ids []string) bool {
	if len(ids) == 0 {
		return false
	}
	if len(ids) <= 1 {
		return true
	}
	if a.confirmKey("triage-apply-"+action, ids) {
		return true
	}
	if action == config.TriageActTrash {
		a.toast(a.trf("Nochmal klicken, um %d Mails in den Papierkorb zu verschieben",
			"Click again to move %d emails to trash", len(ids)), "warning")
	} else {
		a.toast(a.trf("Nochmal klicken, um %d Vorschläge zu übernehmen",
			"Click again to apply %d suggestions", len(ids)), "warning")
	}
	return false
}

// suggestionKey is o (accept) / ⇧O (dismiss): the checked mails' suggestions, else the open mail's.
func (a *App) suggestionKey(ctx context.Context, accept bool) {
	if !a.cfg.Features.Triage {
		return
	}
	ids := a.CheckedMessageIDs()
	if len(ids) == 0 && a.selectedID != "" {
		ids = []string{a.selectedID}
	}
	if accept {
		var open []string
		for _, id := range ids {
			if a.openSuggestion(id) != nil {
				open = append(open, id)
			}
		}
		if len(open) > 1 && !a.confirmKey("triage-accept", open) {
			a.toast(a.trf("Nochmal drücken, um %d Vorschläge zu übernehmen", "Press again to apply %d suggestions", len(open)), "warning")
			return
		}
	}
	a.decideSuggestions(ctx, ids, accept)
}

// decideSuggestions accepts or dismisses the waiting suggestions of ids (UI thread). An AI triage
// view drops them from its list at once and opens the next mail if the open one was among them.
func (a *App) decideSuggestions(ctx context.Context, ids []string, accept bool) {
	var open []string
	for _, id := range ids {
		if a.openSuggestion(id) != nil {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return
	}
	if accept && a.blockedReadOnly() {
		return
	}
	if _, ok := triageNavAction(a.navID); ok {
		wasOpen := slices.Contains(open, a.selectedID)
		next := ""
		if wasOpen {
			next = a.neighborOutside(a.selectedID, open)
		}
		a.removeListedMessages(open...)
		if wasOpen {
			a.selectedID, a.selectedMsg = "", nil
			a.afterOpenMailRemoved(ctx, next)
		}
	}
	for _, id := range open {
		delete(a.checkedIDs, id)
	}
	if accept {
		a.acceptSuggestions(ctx, open)
	} else {
		a.dismissSuggestions(ctx, open)
	}
}

// onTriageStateChanged reloads an AI triage view on screen after the suggestions changed, so
// decided mails leave it and new ones join (UI thread).
func (a *App) onTriageStateChanged(ctx context.Context) {
	if _, ok := triageNavAction(a.navID); ok && !a.searchActive() {
		a.startMessageLoad(ctx)
	}
}

// refreshTriagePresence reloads which suggested mails are still in an inbox, for the counts of the
// AI triage views (UI thread). The review dialog loads the same with its runs.
func (a *App) refreshTriagePresence(ctx context.Context) {
	if !a.cfg.Features.Triage || a.triageRev.open {
		return
	}
	var ids []string
	for id, c := range a.triageState.Classifications {
		if c.Suggestion.Open() && c.Suggestion.Action != config.TriageActKeep {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		a.triageRev.present = nil
		return
	}
	bc, err := a.client()
	if err != nil {
		return
	}
	tr := &a.triageRev
	tr.presenceSeq++
	seq := tr.presenceSeq
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		present, err := bc.SuggestionPresence(c, ids)
		cancel()
		if err != nil {
			return
		}
		a.emitUpdate(func() {
			if seq == tr.presenceSeq {
				tr.present = present
			}
		})
	}()
}
