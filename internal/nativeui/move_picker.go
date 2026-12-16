package nativeui

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// "Move to…" picker (v) and archive (e)
// -------------------------------------
// The bridge only moves mails inside their own account (cross_account_move), so the picker lists
// the folders of that one account and refuses a selection that spans several accounts. Archive
// uses the account's archive folder; the engine decides the target folder.

type movePickerState struct {
	moveOpen    bool
	moveIDs     []string // mails to move; one mail = the open one (its neighbour opens after)
	moveBatch   bool     // the IDs come from the checked selection
	moveAccount string
	moveFilter  string
	moveCursor  int
	moveFocus   bool
	// moveRecent are the folders mails were last moved to, per account, newest first: the
	// picker offers them on top.
	moveRecent map[string][]string
	// moveReveal scrolls the highlighted row into view on the next render (after ↑/↓).
	moveReveal bool
}

// moveRecentMax is how many recent targets the picker offers.
const moveRecentMax = 3

// noteMoveTarget remembers folder f as a recent move target of its account.
func (a *App) noteMoveTarget(f backend.Folder) {
	if f.AccountID == "" || f.ID == "" {
		return
	}
	if a.moveRecent == nil {
		a.moveRecent = make(map[string][]string)
	}
	list := []string{f.ID}
	for _, id := range a.moveRecent[f.AccountID] {
		if id != f.ID && len(list) < moveRecentMax {
			list = append(list, id)
		}
	}
	a.moveRecent[f.AccountID] = list
}

// movePickRow is a row of the picker: a folder of the tree, or a recent target on top.
type movePickRow struct {
	folderRow
	recent bool
}

// movePickerRows are the picker's rows for filter: the recent targets of the account (while no
// filter is typed), then the folder tree or the matches.
func (a *App) movePickerRows(filter string) []movePickRow {
	tree := a.moveFolderRowsFor(filter)
	out := make([]movePickRow, 0, len(tree)+moveRecentMax)
	if strings.TrimSpace(filter) == "" {
		for _, id := range a.moveRecent[a.moveAccount] {
			for _, r := range tree {
				if r.Folder.ID == id {
					r.Depth = 0
					out = append(out, movePickRow{folderRow: r, recent: true})
					break
				}
			}
		}
	}
	for _, r := range tree {
		out = append(out, movePickRow{folderRow: r})
	}
	return out
}

// moveCursorFrom returns the first row from i on in direction dir (±1) that is not the folder
// the mails are in (-1 when none): the cursor never rests on the current folder.
func moveCursorFrom(rows []movePickRow, src string, i, dir int) int {
	for ; i >= 0 && i < len(rows); i += dir {
		if rows[i].Folder.ID != src {
			return i
		}
	}
	return -1
}

// resetMoveCursor puts the cursor on the first row that is not the current folder.
func (a *App) resetMoveCursor(filter string) {
	a.moveCursor = max(moveCursorFrom(a.movePickerRows(filter), a.moveSourceFolderID(), 0, 1), 0)
}

// stepMoveCursor moves the cursor by dir over the rows, skipping the current folder.
func (a *App) stepMoveCursor(dir int) {
	rows := a.movePickerRows(a.moveFilter)
	if next := moveCursorFrom(rows, a.moveSourceFolderID(), a.moveCursor+dir, dir); next >= 0 {
		a.moveCursor = next
		a.moveReveal = true
		a.intSig(&a.moveCursor).Set(next)
	}
}

// moveTargetsAccount returns the mails a move/archive acts on and their single account ("" and
// ok=false when they span several accounts or nothing is selected).
func (a *App) moveTargets() (ids []string, batch bool, account string, ok bool) {
	if checked := a.CheckedMessages(); len(checked) > 0 {
		for _, m := range checked {
			if account != "" && m.AccountID != account {
				return nil, true, "", false
			}
			account = m.AccountID
			ids = append(ids, m.ID)
		}
		return ids, true, account, true
	}
	if h := a.currentHeader(); h != nil {
		return []string{h.ID}, false, h.AccountID, true
	}
	return nil, false, "", false
}

// OpenMovePicker opens the folder picker for the checked mails or the open mail (UI thread).
func (a *App) OpenMovePicker() {
	if a.blockedReadOnly() {
		return
	}
	ids, batch, account, ok := a.moveTargets()
	a.openMovePickerFor(ids, batch, account, ok)
}

// accountOfMails returns the one account the listed mails ids belong to (ok=false when they
// span several accounts or none is listed).
func (a *App) accountOfMails(ids []string) (account string, ok bool) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	for _, m := range a.messages {
		if !want[m.ID] {
			continue
		}
		if account != "" && m.AccountID != account {
			return "", false
		}
		account = m.AccountID
	}
	if account == "" && a.selectedMsg != nil && len(ids) == 1 && a.selectedMsg.ID == ids[0] {
		account = a.selectedMsg.AccountID
	}
	return account, account != ""
}

// openMovePickerFor opens the folder picker for ids (batch: they are the checked selection).
func (a *App) openMovePickerFor(ids []string, batch bool, account string, ok bool) {
	if a.blockedReadOnly() {
		return
	}
	if !ok {
		if batch {
			a.toast(a.tr("Verschieben geht nur innerhalb eines Kontos — markiere Mails aus einem Konto.", "Moving only works within one account — select emails from a single account."), "warning")
		}
		return
	}
	if len(a.moveFolderRows()) == 0 && account != "" {
		// Folder list not loaded for this account (e.g. account filter set to another one).
		has := false
		for _, f := range a.folders {
			if f.AccountID == account {
				has = true
				break
			}
		}
		if !has {
			a.toast(a.tr("Ordner dieses Kontos sind nicht geladen — Kontofilter prüfen.", "Folders of this account are not loaded — check the account filter."), "warning")
			return
		}
	}
	a.moveIDs, a.moveBatch, a.moveAccount = ids, batch, account
	a.moveFilter = ""
	a.resetMoveCursor("")
	a.moveOpen, a.moveFocus = true, true
}

// moveFolderRows lists the target folders of the picker: the account's tree, or a flat list of
// matches while a filter is typed.
func (a *App) moveFolderRows() []folderRow {
	return a.moveFolderRowsFor(a.moveFilter)
}

// moveFolderRowsFor is moveFolderRows for the filter text filter.
func (a *App) moveFolderRowsFor(filter string) []folderRow {
	var acc []backend.Folder
	for _, f := range a.folders {
		if f.AccountID == a.moveAccount {
			acc = append(acc, f)
		}
	}
	rows := buildFolderRows(acc, nil)
	q := strings.ToLower(strings.TrimSpace(filter))
	if q == "" {
		return rows
	}
	out := rows[:0:0]
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.Folder.Name), q) || strings.Contains(strings.ToLower(cleanFolderPath(r.Folder.Path)), q) {
			r.Depth = 0
			out = append(out, r)
		}
	}
	return out
}

// sourceFolderID is the folder the picked mails are in when they share one ("" otherwise).
func (a *App) moveSourceFolderID() string {
	src := ""
	for _, id := range a.moveIDs {
		fid := ""
		for _, m := range a.messages {
			if m.ID == id {
				fid = m.FolderID
				break
			}
		}
		if fid == "" || (src != "" && fid != src) {
			return ""
		}
		src = fid
	}
	return src
}

// MoveTo moves the picked mails into folder f and closes the picker (UI thread).
func (a *App) MoveTo(ctx context.Context, f backend.Folder) {
	ids, batch := a.moveIDs, a.moveBatch
	a.moveOpen = false
	a.moveMailsTo(ctx, ids, batch, f)
}

// moveMailsTo moves ids into folder f, with Undo: the picker's and drag and drop's path. A
// single open mail makes way for its neighbour.
func (a *App) moveMailsTo(ctx context.Context, ids []string, batch bool, f backend.Folder) {
	if len(ids) == 0 {
		return
	}
	name := f.Name
	if name == "" {
		name = cleanFolderPath(f.Path)
	}
	a.noteMoveTarget(f)
	patch := backend.MessageActionsRequest{MoveToFolderID: f.ID}
	msg := a.tr("Verschoben nach ", "Moved to ") + name
	if batch {
		a.PerformBatchAction(ctx, ids, patch, msg)
		return
	}
	a.performMessageAction(ctx, ids[0], patch, msg, a.neighborAfterRemoval(ids[0]))
}

// archiveKey archives the checked mails or the open mail (whose neighbour opens after).
func (a *App) archiveKey(ctx context.Context) {
	if a.blockedReadOnly() {
		return
	}
	archive := backend.MessageActionsRequest{Archive: true}
	if ids := a.CheckedMessageIDs(); len(ids) > 0 {
		a.PerformBatchAction(ctx, ids, archive, a.tr("Archiviert", "Archived"))
		return
	}
	if a.selectedID == "" {
		return
	}
	a.performMessageAction(ctx, a.selectedID, archive, a.tr("Archiviert", "Archived"), a.neighborAfterRemoval(a.selectedID))
}

func (a *App) renderMovePicker() {
	a.modal(&a.moveOpen, func() {
		src := a.moveSourceFolderID()
		filterSig := a.strSig(&a.moveFilter)
		cursorSig := a.intSig(&a.moveCursor)
		// TODO(mygo 1.0): .Width(a.modalW(440)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .MaxHeight(a.modalH(560)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(a.modalW(440)), s.MaxHeight(a.modalH(560)), s.Padding(16), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconFolderInput).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
				title := a.tr("Verschieben nach…", "Move to…")
				if len(a.moveIDs) > 1 {
					title = a.trf("%d Mails verschieben nach…", "Move %d emails to…", len(a.moveIDs))
				}
				ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.Grow(1))
				ui.Text(a.accountDisplayName(a.moveAccount)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			// Typing and ↑/↓ re-render the folder list only (its signals), not the window.
			ti := a.textInput(&a.moveFilter, func(v string) {
				a.resetMoveCursor(v)
				cursorSig.Set(a.moveCursor)
			}).Placeholder(a.tr("Ordner filtern…", "Filter folders…"))
			ti.Key("move-filter").Style(s.Width(s.Fill))
			if a.moveFocus {
				ti.AutoFocus()
				a.moveFocus = false
			}
			ti.OnShortcut(0, ui.KeyDown, func() { a.stepMoveCursor(1) })
			ti.OnShortcut(0, ui.KeyUp, func() { a.stepMoveCursor(-1) })
			ti.OnSubmit(func() {
				rows := a.movePickerRows(a.moveFilter)
				if a.moveCursor >= 0 && a.moveCursor < len(rows) && rows[a.moveCursor].Folder.ID != src {
					a.MoveTo(context.Background(), rows[a.moveCursor].Folder)
					a.notifyUI()
				}
			})

			ui.ScrollView().Key("move-scroll").TrackScroll(a.scrollState("move-scroll")).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MaxHeight(380)).Children(func() {
				ui.DynamicOn(func() moveListKey {
					return moveListKey{filter: filterSig.Get(), cursor: cursorSig.Get()}
				}, func(k moveListKey) {
					a.renderMovePickerRows(k, src)
				})
			})
			ui.Text(a.tr("Nur Ordner desselben Kontos — die Bridge verschiebt nie kontoübergreifend.", "Only folders of the same account — the bridge never moves across accounts.")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// renderMovePickerRows draws the picker's folder rows for the filter and cursor of k.
func (a *App) renderMovePickerRows(k moveListKey, src string) {
	rows := a.movePickerRows(k.filter)
	reveal := a.moveReveal
	a.moveReveal = false
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		if len(rows) == 0 {
			ui.Text(a.tr("Kein passender Ordner", "No matching folder")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Padding(8))
		}
		recentHead, treeHead := false, false
		for i, r := range rows {
			if r.recent && !recentHead {
				recentHead = true
				ui.Text(a.tr("Zuletzt verwendet", "Recent")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(4, 8, 2, 8))
			}
			if !r.recent && recentHead && !treeHead {
				treeHead = true
				ui.Text(a.tr("Alle Ordner", "All folders")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(6, 8, 2, 8))
			}
			f := r.Folder
			current := f.ID == src
			btnAttrs := []s.Attr{s.Width(s.Fill), s.Padding(6, 8, 6, 8+float32(r.Depth)*14), s.Radius(6), s.Gap(8), s.Align(s.Center)}
			if i == k.cursor {
				btnAttrs = append(btnAttrs, s.Background(withAlpha(s.Palette.Accent, 0.16)))
			}
			key := "move-" + f.ID
			if r.recent {
				key = "move-recent-" + f.ID
			}
			btn := ui.ButtonBase().Key(key).Style(btnAttrs...).Label(f.Name)
			btn.Children(func() {
				ui.Icon(folderIcon(f)).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Accent))
				label := f.Name
				if k.filter != "" || r.recent {
					label = cleanFolderPath(f.Path)
				}
				txtAttrs := []s.Attr{s.FontSize(12.5), s.SingleLine(true), s.Grow(1), s.MinWidth(0)}
				if current {
					txtAttrs = append(txtAttrs, s.TextColor(s.Palette.TextMuted))
				}
				ui.Text(label).Style(txtAttrs...)
				if current {
					ui.Text(a.tr("aktueller Ordner", "current folder")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
				}
			})
			if current {
				btn.Disabled(true)
			}
			btn.OnClick(func() {
				if !current {
					a.MoveTo(context.Background(), f)
					a.notifyUI()
				}
			})
			if reveal && i == k.cursor {
				btn.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
			}
		}
	})
}
