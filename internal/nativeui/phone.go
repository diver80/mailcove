package nativeui

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"github.com/diver80/mailcove/internal/backend"
)

// The phone layout: one screen at a time, as mail apps on phones show it – the mails of a view,
// starting with Focus, then one mail – with the system's back gesture going up again. The other
// views, folders and tools are in a drawer behind the ☰ button. It is used on
// Android and in any window narrower than phoneMaxWidth (a desktop window dragged narrow, the
// render tests). Compose fills the screen; the dialogs (settings, accounts, …) shrink to it.

const phoneMaxWidth = 640

// Routes of the phone layout.
const (
	phoneRouteList      = "/list" // the bottom of the history
	phoneRouteMail      = "/list/mail"
	phoneRouteAssistant = "/assistant"
)

// Queries on the list's route. The same path with a query is the same page to the router,
// keeping its state, but an entry of its own in the history, which back takes away.
const (
	// phoneViewQuery marks that another view than Focus is shown: back leads to Focus.
	phoneViewQuery = "view"
	// phoneDetailQuery marks a state inside the list screen that back must leave before the view:
	// "contact" (a contact open), "select" (mails checked) or "search" (the search field open).
	phoneDetailQuery = "detail"
)

// phoneListLocation is the list's route for another view than Focus and a detail ("" for none).
func phoneListLocation(view bool, detail string) string {
	loc, sep := phoneRouteList, "?"
	if view {
		loc, sep = loc+sep+phoneViewQuery+"=1", "&"
	}
	if detail != "" {
		loc += sep + phoneDetailQuery + "=" + detail
	}
	return loc
}

type phoneRefreshState struct {
	Refreshing bool
}

type phoneListHolder struct {
	Selected []int
	scrollTo func(int)
}

func (h *phoneListHolder) ScrollIntoView(idx int) {
	if h.scrollTo != nil {
		h.scrollTo(idx)
	}
}

type phoneUI struct {
	router  *ui.Router
	list    phoneListHolder // the mail list, without the desktop's highlighted row
	refresh phoneRefreshState
	swipes  phoneSwipes // mail rows slid aside
	more    bool        // the open mail's sheet of further actions
	search  bool        // the search field above the list
	drawer  bool        // the drawer with the views, folders and tools

	// stepAfter is the mail whose next one opens once the list's next page arrived (the next
	// button at the end of what is loaded).
	stepAfter string
	// view and detail are the list states (phoneViewQuery, phoneDetailQuery) the router's history
	// was last given.
	view   bool
	detail string

	// A folder long-pressed: its sheet of actions, the rename dialog and the delete confirmation.
	folder        backend.Folder
	folderSheet   bool
	bulkMore      bool // the selection bar's "More" sheet
	folderRename  bool
	folderNewName string
}

// isPhone reports whether the window shows the phone layout.
func (a *App) isPhone() bool {
	phone := runtime.GOOS == "android" || (a.winW > 0 && a.winW < phoneMaxWidth)
	if phoneLayoutShown.Load() != phone {
		phoneLayoutShown.Store(phone) // for iconBtn's touch targets
	}
	return phone
}

// modalW is a dialog's width: w on desktops, the screen's safe width on phones, whose dialogs
// (App.modal) have no margins of their own – the panel's padding keeps the content off the edges.
func (a *App) modalW(w float32) float32 {
	if a.isPhone() && a.winW > 0 {
		var sa ui.Insets
		if c := ui.Current(); c != nil {
			sa = c.SafeArea().Peek()
		}
		return max(a.winW-sa.Left-sa.Right, 200)
	}
	if a.winW > 0 && a.winW-80 < w {
		return max(a.winW-80, 200)
	}
	return w
}

// modalH is a dialog's greatest height: h on desktops, at most the screen within the system
// bars and keyboard on phones.
func (a *App) modalH(h float32) float32 {
	c := ui.Current()
	if !a.isPhone() || a.winH <= 0 {
		return h
	}
	sa := c.SafeArea().Peek()
	return max(min(h, a.winH-sa.Top-sa.Bottom), 120)
}

// modal shows a dialog centered over a dimmed backdrop. Every caller renders its own styled
// Surface card (Radius 12 + Border), so we use DialogBase directly instead of ui.Modal's outer
// 20pt padded Background slab + heavy shadow, avoiding a clunky double frame around dialogs.
//
// The dialog is tracked from the first call on (trackDialog), so call it whether it is open or not.
func (a *App) modal(open *bool, fn func(), onClose ...func()) {
	a.trackDialog(open)
	if open == nil || !*open {
		return
	}
	c := ui.Current()
	openSig := a.boolSig(open)
	watchChange(openSig, func(v bool) {
		if !v && *open {
			*open = false
			for _, cb := range onClose {
				if cb != nil {
					cb()
				}
			}
			a.notifyUI()
		}
	})
	if !a.isPhone() {
		ui.DialogBase(openSig, func(back, panel ui.Element) {
			sz := c.Size().Peek()
			back.Style(s.Background(s.RGBA(0, 0, 0, 0.36)))
			panel.Style(
				s.Radius(12),
				s.MaxWidth(max(sz.Width-48, 320)),
				s.MaxHeight(max(sz.Height-48, 240)),
				s.Shadow(s.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: s.RGBA(0, 0, 0, 0.22)}),
			)
			fn()
		})
		return
	}
	ui.DialogBase(openSig, func(back, panel ui.Element) {
		safe := c.SafeArea()
		size := c.Size()
		// SafeArea reactively includes Android/iOS system bars, display cutouts (left/right in
		// landscape) and the soft keyboard (IME) bottom inset. Keeping backdrop padding and panel
		// bounds reactive with Overflow(Scroll) lets mygo's setInsets revealFocus scroll focused
		// inputs into view above the keyboard even in modals without an inner ScrollView.
		back.Style(s.Dynamic(func() s.Attr {
			sa := safe.Get()
			return s.Of(
				s.Background(s.RGBA(0, 0, 0, 0.4)),
				s.Padding(sa.Top, sa.Right, sa.Bottom, sa.Left),
			)
		}))
		panel.Style(s.Dynamic(func() s.Attr {
			sa := safe.Get()
			sz := size.Get()
			maxW := max(sz.Width-sa.Left-sa.Right, 200)
			maxH := max(sz.Height-sa.Top-sa.Bottom, 120)
			return s.Of(s.MaxWidth(maxW), s.MaxHeight(maxH), s.Overflow(s.Scroll))
		}))
		fn()
	})
}

func (a *App) phoneRouter() *ui.Router {
	if a.phone.router == nil {
		a.phone.router = ui.NewRouter(phoneRouteList)
	}
	return a.phone.router
}

// renderPhone builds the phone layout (UI thread).
func (a *App) renderPhone() {
	rev := func() uint64 { return a.revSignal().Get() }
	// Compose fills the screen. Only switching between compose and the mail screens remakes the
	// Router; ordinary revisions leave it (and a gesture or slide in progress) alone.
	ui.DynamicOn(func() bool {
		rev()
		a.guardComposeClose()
		return a.composeOpen && !a.detachedAuxWindows
	}, func(compose bool) {
		if compose {
			ui.DynamicOn(rev, func(uint64) {
				a.syncSignals()
				a.renderPhoneCompose()
			})
			return
		}
		a.renderPhoneStack()
	})
}

// renderPhoneCompose is the full-screen compose on phones; back (Escape) closes it, asking
// first when it was changed.
func (a *App) renderPhoneCompose() {
	ui.Shortcut(0, ui.KeyEscape, func() {
		a.composeOpen = false
		a.notifyUI()
	})
	ui.ScrollView().Key("ph-compose").TrackScroll(a.scrollState("ph-compose")).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(10)).Children(func() {
			a.renderComposeContent(false)
		})
	})
}

// renderPhoneStack is the Router with the mail screens.
func (a *App) renderPhoneStack() {
	r := a.phoneRouter()
	// Keep the route in step with the state (open mail, selection) on every revision.
	ui.Watch(func() uint64 { return a.revSignal().Get() }, func(uint64, uint64) {
		a.phoneSyncDetailRoute()
	})
	ui.Watch(func() string {
		return r.Location()
	}, func(cur, prev string) {
		if prev != "" && cur != prev {
			a.phoneSyncDetailRoute()
			a.notifyUI()
		}
	})
	ui.Column().Key("ph-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
			a.renderConfigErrorBanner()
			a.renderPhoneLiveMeetingBar()
		})
		r.View(func(rt *ui.Route) {
			switch {
			case rt.Match(phoneRouteAssistant):
				rt.Title(a.tr("KI-Assistent", "AI Assistant"))
				ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(_ uint64) {
					a.syncSignals()
					a.renderPhoneAssistant()
				})
			case rt.Match(phoneRouteMail):
				rt.Title(a.tr("Mail", "Email"))
				ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(_ uint64) {
					a.syncSignals()
					a.renderPhoneMail()
				})
			default:
				rt.Title(func() string { // the page stays while the view changes
					a.revSignal().Get()
					return a.currentViewTitle()
				})
				ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(_ uint64) {
					a.syncSignals()
					a.renderPhoneList()
				})
			}
		}).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		// Below every screen: a mail sent from the open mail or archived from it must stay
		// undoable after the screen changed.
		ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
			a.renderPhoneUndoBars()
		})
	})
	a.renderPhoneDrawer()
	ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
		a.renderPhoneFolderSheets()
	})
}

// renderPhoneDrawer is the sheet from the left edge with the views, folders and tools. It is made
// once, outside the views that run again on every revision, so that it slides in only as it opens.
func (a *App) renderPhoneDrawer() {
	open := &a.phone.drawer
	a.trackDialog(open)
	ui.OnCleanup(func() {
		if !a.isPhone() || a.composeOpen {
			*open = false // or it would count as an open dialog there
		}
	})
	c := ui.Current()
	sig := a.boolSig(open)
	sig.Set(*open)
	watchChange(sig, func(v bool) {
		if !v && *open { // back, or a tap beside it
			*open = false
			a.notifyUI()
		}
	})
	ui.DialogBase(sig, func(back, panel ui.Element) {
		slide := ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: ui.Animation{Duration: 180 * time.Millisecond}})
		back.Style(s.Background(s.RGBA(0, 0, 0, 0.4)), s.Align(s.Start), s.Justify(s.Start),
			slide, s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))
		safe, size := c.SafeArea(), c.Size()
		panel.Key("ph-drawer").Label(a.tr("Ansichten und Ordner", "Views and folders")).Style(s.Dynamic(func() s.Attr {
			sa, sz := safe.Get(), size.Get()
			// A strip of the list stays visible and closes the drawer when tapped.
			return s.Of(
				s.Width(min(sz.Width-56, 340+sa.Left)), s.Height(sz.Height),
				s.Padding(sa.Top, 0, sa.Bottom, sa.Left), s.Background(s.Palette.Surface),
			)
		}), slide, s.Enter(s.TranslatePercent(-100, 0)), s.Exit(s.TranslatePercent(-100, 0)))
		ui.DynamicOn(func() uint64 { return a.revSignal().Get() }, func(uint64) {
			a.syncSignals()
			a.renderPhoneMailboxes()
		})
	})
}

// phoneFromDrawer closes the drawer and runs what was chosen in it.
func (a *App) phoneFromDrawer(run func()) {
	a.phone.drawer = false
	run()
	a.notifyUI()
}

// renderPhoneUndoBars shows the undo-send countdowns and the undo of the last move/archive.
func (a *App) renderPhoneUndoBars() {
	a.renderUndoSendBar()
	if u := a.visibleUndo(); u != nil {
		ui.Row().Key("ph-undo").Style(s.Width(s.Fill), s.Padding(6, 14), s.Gap(8), s.Align(s.Center), s.Background(withAlpha(s.Palette.Accent, 0.10)), s.NoShrink(true)).Children(func() {
			ui.Text(u.Label).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Button(a.tr("Rückgängig", "Undo")).Key("ph-undo-do").OnClick(func() {
				defer a.notifyUI()
				if !a.undoBusy {
					a.PerformUndo(context.Background())
				}
			})
			phoneIconButton(iconX, a.tr("Schließen", "Close"), s.Palette.TextMuted).Key("ph-undo-x").OnClick(func() {
				a.undo = nil
				a.notifyUI()
			})
		})
	}
}

// What a phone screen's bar starts with.
type phoneBarLead int

const (
	phoneBarNone phoneBarLead = iota
	phoneBarBack
	phoneBarMenu // ☰, which opens the drawer
)

// phoneBar is the bar on top of a phone screen: back or the drawer's button, the title and actions.
func (a *App) phoneBar(title string, lead phoneBarLead, trailing func()) {
	mobile.TopBar(mobile.TopBarOptions{
		Title:      title,
		Background: s.Palette.Surface,
		Leading: func() {
			switch lead {
			case phoneBarMenu:
				phoneIconButton(iconMenu, a.tr("Menü", "Menu"), s.Color{}).Key("ph-menu").OnClick(func() {
					a.phone.drawer = true
					a.notifyUI()
				})
			case phoneBarBack:
				b := ui.ButtonBase().Key("ph-back").Style(s.MinWidth(44), s.MinHeight(44), s.Padding(10), s.Radius(22), s.Align(s.Center), s.Justify(s.Center)).Label(a.tr("Zurück", "Back"))
				b.Children(func() { ui.Icon(iconChevronLt).Style(s.Width(22), s.Height(22)) })
				b.OnClick(func() {
					a.phoneRouter().Back()
					a.notifyUI()
				})
			}
		},
		Trailing: trailing,
	})
	ui.Divider()
}

// phoneIconButton is an icon a finger can tap (at least 44×44 points).
func phoneIconButton(svg *ui.SVG, label string, fg s.Color) ui.Element {
	b := ui.ButtonBase().Style(s.MinWidth(44), s.MinHeight(44), s.Padding(11), s.Radius(22), s.Align(s.Center), s.Justify(s.Center)).Label(label)
	b.Children(func() {
		ic := ui.Icon(svg).Style(s.Width(21), s.Height(21))
		if fg.IsSet() {
			ic.Style(s.TextColor(fg))
		}
	})
	return b
}

// phoneOpenView shows a view or folder; back leads from it to Focus.
func (a *App) phoneOpenView(nav string) {
	a.phoneShowView(nav)
	a.phoneShowRoutes()
}

// phoneShowView makes nav the view of the list screen and loads it, leaving the history alone.
func (a *App) phoneShowView(nav string) {
	a.clearSearch()
	a.phone.search = false
	a.selectedID, a.selectedMsg = "", nil
	a.ClearMailSelection()
	a.phone.swipes.closeAll()
	a.setNav(nav)
	switch nav {
	case "calendar", "contacts", "activity":
		if nav == "contacts" {
			a.LoadContacts(context.Background())
		}
		if nav == "activity" {
			a.LoadActivity(context.Background(), false)
		}
	default:
		a.LoadMessages(context.Background())
	}
}

// phoneCloseSearch hides the search field and shows the view's mails again.
func (a *App) phoneCloseSearch() {
	a.phone.search = false
	searched := a.lastSearchQuery != ""
	a.clearSearch()
	if searched {
		a.LoadMessages(context.Background())
	}
}

// phoneListDetail is the state of the list screen back has to leave first ("" for none).
func (a *App) phoneListDetail() string {
	switch a.navID {
	case "contacts":
		if a.contacts.editingNew || a.contacts.selectedID != "" {
			return "contact"
		}
	case "calendar":
	default:
		if len(a.CheckedMessageIDs()) > 0 {
			return "select"
		}
		if a.phone.search || strings.TrimSpace(a.searchQuery) != "" {
			return "search"
		}
	}
	return ""
}

// phoneSyncDetailRoute keeps the list's history in step with the view shown and phoneListDetail,
// so the system's back (key, gesture or button) first closes an open contact or the search or
// clears the checked mails, then goes to Focus, and only from there leaves the app: an entry is
// pushed as such a state starts, the state is left when back took its entry away, and the entry is
// dropped when the screen's own buttons ended the state.
func (a *App) phoneSyncDetailRoute() {
	r := a.phoneRouter()
	if r.Path() != phoneRouteList {
		return
	}
	hasView, cur := r.Query(phoneViewQuery) != "", r.Query(phoneDetailQuery)
	if a.phone.detail != "" && cur == "" {
		// Back left the state's entry: leave the state too.
		switch a.phone.detail {
		case "contact":
			// A changed contact form stays open (its entry is pushed again below) and asks
			// Save / Discard / Keep editing; leaving waits for the answer.
			a.closeContactDetail()
		case "select":
			a.ClearMailSelection()
		case "search":
			a.phoneCloseSearch()
		}
		a.phone.detail = ""
	}
	if a.phone.view && !hasView && a.navID != "focus" && a.phoneListDetail() == "" {
		a.phoneShowView("focus") // back left the view
	}
	view, want := a.navID != "focus", a.phoneListDetail()
	a.phone.view, a.phone.detail = view, want
	if view != hasView {
		// Another view was shown without the router: build its history anew.
		r.Reset(phoneRouteList)
		r.Push(phoneListLocation(view, ""))
		r.Push(phoneListLocation(view, want))
		return
	}
	switch {
	case want != "" && cur == "":
		r.Push(phoneListLocation(view, want))
	case want != "" && cur != want:
		r.Replace(phoneListLocation(view, want))
	case want == "" && cur != "":
		r.Back()
	}
}

// phoneShowRoutes rebuilds the phone's history as Focus → the view shown → routes…, so a
// notification opens its mail (or list) whatever screen was shown, and back still leads up to Focus.
func (a *App) phoneShowRoutes(routes ...string) {
	if !a.isPhone() {
		return
	}
	a.phone.more, a.phone.search, a.phone.drawer = false, false, false
	a.phone.swipes.closeAll()
	r := a.phoneRouter()
	a.phone.view, a.phone.detail = false, ""
	r.Reset(phoneRouteList)
	a.phoneSyncDetailRoute()
	for _, p := range routes {
		if p != phoneRouteList { // the bottom already
			r.Push(p)
		}
	}
}

// --- mailboxes -----------------------------------------------------------------------------

// phonePopMailIfOpen leaves the phone mail reader route when the open email was removed
// (e.g. unstarred in Focus, permanently deleted from Trash, or marked Not Spam).
func (a *App) phonePopMailIfOpen() {
	if !a.isPhone() {
		return
	}
	r := a.phoneRouter()
	if r.Path() == phoneRouteMail {
		r.Back()
	}
}

// renderPhoneMailboxes is the drawer's content: the views, the accounts' folders and the tools.
func (a *App) renderPhoneMailboxes() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		barH := float32(44)
		titleSz := float32(17)
		if mobile.Current() == mobile.Material {
			barH = 56
			titleSz = 20
		}
		ui.Row().Key("ph-home-bar").Style(s.Width(s.Fill), s.Height(barH), s.Background(s.Palette.Surface), s.Padding(0, 6, 0, 16), s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Role(ui.RoleGroup).Children(func() {
			// The version is in Settings, as on the desktop (☰ menu, Help).
			ui.Text("MailCove").Style(s.FontSize(titleSz), s.FontWeight(600), s.SingleLine(true)).Role(ui.RoleHeading).Level(1)
			ui.Spacer()
			phoneIconButton(iconSettings, a.tr("Einstellungen", "Settings"), s.Color{}).OnClick(func() {
				a.phoneFromDrawer(a.OpenSettings)
			})
		})
		ui.Divider()
		box := ui.ScrollView().Key("ph-boxes").TrackScroll(ensureScroll(&a.widgets.phoneBoxesScroll)).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		box.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 0, 16, 0), s.Gap(4)).Children(func() {
				mobile.Section(a.tr("Arbeitsbereich", "Workspace"), func() {
					a.phoneBoxRow("focus", iconFocus, a.tr("Fokus (Ungelesen & ★)", "Focus (Unread & ★)"), a.focusCount(), 0)
					a.renderPhoneTriageRows()
					a.phoneBoxRow("recent", iconMails, a.tr("Aktuelle Mails", "Recent Mail"), 0, 0)
					a.phoneBoxRow("action", iconBolt, a.tr("Action / Warten", "Action / Waiting"), a.actionWaitingCount(), 0)
					a.phoneBoxRow("snoozed", iconClock, a.tr("Zurückgestellt", "Snoozed"), a.snoozedCount, 0)
					a.phoneBoxRow("calendar", iconCal, a.tr("Kalender & Termine", "Calendar & Events"), len(a.todayEvents()), 0)
					if a.isDirectMode() {
						a.phoneBoxRow("contacts", iconUsers, a.tr("Kontakte", "Contacts"), 0, 0)
						a.phoneBoxRow("activity", iconActivity, a.tr("Aktivität", "Activity"), 0, 0)
					}
				})
				groups := a.groupFoldersByAccount()
				for _, g := range groups {
					gCopy := g
					accOpen := a.accountSectionOpen(gCopy.AccountID)
					renderPhoneNewFolder := func() {
						if !a.isDirectMode() || a.readOnly {
							return
						}
						if a.direct.newFolderAccountID == gCopy.AccountID {
							ui.Row().Key("ph-nf-row-"+gCopy.AccountID).Style(s.Width(s.Fill), s.Padding(6, 14), s.Gap(6), s.Align(s.Center)).Children(func() {
								submitNewFolder := func() {
									if !a.direct.newFolderBusy && strings.TrimSpace(a.direct.newFolderName) != "" {
										a.CreateIMAPFolder(context.Background(), gCopy.AccountID, a.direct.newFolderName)
									}
								}
								inp := a.textInput(&a.direct.newFolderName).Placeholder(a.tr("Ordnername…", "Folder name…"))
								inp.OnSubmit(submitNewFolder)
								inp.Key("ph-nf-in-" + gCopy.AccountID).Style(s.Grow(1))
								ui.Button("✓").Key("ph-nf-ok-" + gCopy.AccountID).Style(s.Padding(6, 12)).OnClick(submitNewFolder)
								ui.Button("✕").Key("ph-nf-x-" + gCopy.AccountID).Style(s.Padding(6, 10)).OnClick(func() {
									a.direct.newFolderAccountID = ""
									a.direct.newFolderName = ""
									a.notifyUI()
								})
							})
						} else {
							b := ui.ButtonBase().Key("ph-nf-add-"+gCopy.AccountID).Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(6, 16)).Label(a.tr("Neuer Ordner", "New Folder"))
							b.Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
									ui.Icon(iconFolderPlus).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
									ui.Text(a.tr("Neuer Ordner…", "New Folder…")).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
								})
							})
							b.OnClick(func() {
								a.direct.newFolderAccountID = gCopy.AccountID
								a.direct.newFolderName = ""
								a.notifyUI()
							})
						}
					}
					ui.Column().Key("ph-acc-"+gCopy.AccountID).Style(s.Width(s.Fill), s.Gap(2), s.Padding(8, 0, 2, 0)).Children(func() {
						if len(groups) > 1 {
							hdr := ui.ButtonBase().Key("ph-acc-hdr-"+gCopy.AccountID).Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(8, 16)).Label(gCopy.Name)
							hdr.Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
									chev := iconChevronDn
									if !*accOpen {
										chev = iconChevronRt
									}
									ui.Icon(chev).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent), s.NoShrink(true))
									statusDot(a.accountColor(gCopy.AccountID), 10)
									ui.Text(gCopy.Name).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									if a.isQuietAccount(gCopy.AccountID) {
										ui.Row().Key("ph-acc-quiet-"+gCopy.AccountID).Style(
											s.Padding(2, 7), s.Radius(999),
											s.Background(withAlpha(s.Palette.TextMuted, 0.14)),
											s.Gap(4), s.Align(s.Center), s.NoShrink(true),
										).Children(func() {
											ui.Icon(iconBellOff).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
											ui.Text(a.tr("Leise", "Quiet")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
										})
									}
								})
							})
							hdr.OnClick(func() {
								defer a.notifyUI()
								*accOpen = !*accOpen
								a.persistCollapsedAccounts()
							})
						} else {
							ui.Row().Style(s.Width(s.Fill), s.Padding(6, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text(gCopy.Name).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
								if a.isQuietAccount(gCopy.AccountID) {
									ui.Row().Key("ph-acc-quiet-"+gCopy.AccountID).Style(
										s.Padding(2, 7), s.Radius(999),
										s.Background(withAlpha(s.Palette.TextMuted, 0.14)),
										s.Gap(4), s.Align(s.Center), s.NoShrink(true),
									).Children(func() {
										ui.Icon(iconBellOff).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
										ui.Text(a.tr("Leise", "Quiet")).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
									})
								}
							})
						}
						if len(groups) == 1 || *accOpen {
							for _, row := range gCopy.PrimaryRows {
								a.phoneFolderRow(row)
							}
							if len(gCopy.OtherRows) > 0 {
								moreOpen := a.moreFoldersOpen(gCopy.AccountID)
								chev := iconChevronRt
								if moreOpen {
									chev = iconChevronDn
								}
								lbl := a.trf("Weitere Ordner (%d)", "More folders (%d)", gCopy.OtherTopCount)
								moreRow := ui.Row().Key("ph-more-"+gCopy.AccountID).Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(6, 16), s.Gap(12), s.Align(s.Center)).Role(ui.RoleButton).Label(lbl)
								moreRow.Children(func() {
									ui.Icon(chev).Style(s.Width(17), s.Height(17), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
									ui.Text(lbl).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									if !moreOpen && gCopy.OtherUnreadCount > 0 {
										ui.Badge(fmt.Sprintf("%d", gCopy.OtherUnreadCount))
									}
								})
								moreRow.OnClick(func() {
									a.toggleMoreFolders(gCopy.AccountID)
								})
								if moreOpen {
									for _, row := range gCopy.OtherRows {
										a.phoneFolderRow(row)
									}
									renderPhoneNewFolder()
								}
							} else {
								renderPhoneNewFolder()
							}
						}
					})
				}
				if len(groups) == 0 && !a.foldersLoaded {
					a.renderPhoneFolderPlaceholders()
				}
				if a.aiActionsVisible() {
					mobile.Section(a.tr("KI", "AI"), func() {
						a.phoneToolRow("ph-ai-chat", iconSparkles, s.Palette.Accent, a.tr("KI-Assistent", "AI Assistant"), func() {
							a.phoneRouter().Push(phoneRouteAssistant)
						})
						a.phoneToolRow("ph-ai-brief", iconBookOpen, s.Palette.Accent, a.tr("Tagesbriefing", "Daily briefing"), func() {
							a.OpenDayBriefing(context.Background())
							a.phoneRouter().Push(phoneRouteAssistant)
						})
					})
				}
				mobile.Section(a.tr("Werkzeuge", "Tools"), func() {
					if a.cfg.Features.Triage {
						runLbl := a.tr("KI-Triage jetzt prüfen", "Run AI triage now")
						if a.triageRev.running {
							runLbl = a.tr("KI-Triage läuft…", "AI triage running…")
						}
						a.phoneToolRow("ph-tool-scan", iconRefresh, s.Palette.Accent, runLbl, func() {
							if a.engineReady && !a.triageRev.running {
								ctx := context.Background()
								a.OpenTriageReview(ctx)
								a.StartTriageJobNow(ctx)
							}
						})
					}
					a.phoneToolRow("ph-tool-triage-rev", iconSparkles, s.Palette.Accent, a.tr("KI-Triage: Vorschläge…", "AI triage: suggestions…"), func() {
						if a.engineReady {
							a.OpenTriageReview(context.Background())
						}
					})
					a.phoneToolRow("ph-tool-arch", iconArchive, s.Palette.TextMuted, a.tr("Archiv & Aufräumen…", "Archive & cleanup…"), func() {
						if a.engineReady {
							a.OpenArchiveDialog(context.Background())
						}
					})
					a.phoneToolRow("ph-tool-rules", iconFilter, s.Palette.TextMuted, a.tr("Filterregeln verwalten…", "Manage filter rules…"), func() {
						if a.engineReady {
							a.OpenFilterRules(context.Background())
						}
					})
					a.phoneToolRow("ph-tool-subs", iconMailOpen, s.Palette.TextMuted, a.tr("Abos aufräumen…", "Subscriptions…"), func() {
						if a.engineReady {
							a.OpenSubscriptionsModal(context.Background())
						}
					})
				})
			})
		})
	})
}

// renderPhoneNotReady fills the start screen while there are no mails to show yet: MailCove is
// starting or could not start, or no account is set up. It reports whether it did.
func (a *App) renderPhoneNotReady() bool {
	switch {
	case !a.phoneNotReady():
		return false
	case !a.engineReady:
		a.renderOfflineBanner()
	case !a.accountsLoaded:
		a.renderStartupLoading()
	default:
		ui.ScrollView().Key("ph-onboarding").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() { a.renderDirectOnboarding() })
	}
	return true
}

func (a *App) phoneNotReady() bool {
	if !isMailNav(a.navID) || len(a.messages) > 0 {
		return false
	}
	return !a.engineReady || a.isDirectMode() && len(a.accounts) == 0
}

// renderPhoneStatus shows what needs attention above the mails, as phones have no status bar:
// hints, no network, a failing account and mails waiting to be sent.
func (a *App) renderPhoneStatus() {
	if !a.engineReady && a.lastError != "" {
		// The mails loaded before stay readable (renderPhoneNotReady shows it without any).
		ui.Row().Key("ph-engine-err").Style(s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center), s.NoShrink(true), s.Background(withAlpha(s.Palette.Danger, 0.14))).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(a.tr("MailCove ist gerade nicht bereit", "MailCove is not ready right now")).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger))
				ui.Text(a.lastError).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(3))
			})
			ui.Button(a.tr("Erneut versuchen", "Try again")).Key("ph-engine-retry").Style(s.MinHeight(44), s.Padding(8, 12), s.NoShrink(true)).OnClick(func() {
				a.RefreshAll(context.Background())
				a.notifyUI()
			})
		})
	}
	a.renderAccountBanners(true)
	if a.networkOffline {
		ui.Row().Key("ph-offline-bar").Style(s.Width(s.Fill), s.Padding(9, 16), s.Gap(8), s.Align(s.Center), s.Background(withAlpha(s.Palette.Warning, 0.14))).Children(func() {
			statusDot(s.Palette.Warning, 8)
			ui.Text(a.tr("Offline — warte auf Netzwerkverbindung", "Offline — waiting for network")).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Warning), s.Grow(1))
		})
	} else if acc, msg := a.firstSyncError(); acc != "" {
		// Phones have no status bar: a failing account shows here.
		b := ui.ButtonBase().Key("ph-sync-err").Style(s.Width(s.Fill), s.Padding(10, 16), s.Gap(4), s.Background(withAlpha(s.Palette.Danger, 0.14))).Label(msg)
		b.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Text(a.tr("Sync-Fehler: ", "Sync error: ")+a.accountDisplayName(acc)).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Palette.Danger))
				ui.Text(msg).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(3))
			})
		})
		b.OnClick(func() {
			if a.isDirectMode() {
				a.OpenDirectModal(0)
				a.notifyUI()
			}
		})
	}
	if len(a.outboxItems) > 0 {
		obLbl, onlyLater := a.outboxLabel()
		obClr := s.Palette.Warning
		if onlyLater {
			obClr = s.Palette.Accent
		}
		obRow := ui.ButtonBase().Key("ph-outbox-btn").Style(s.Width(s.Fill), s.Padding(10, 16), s.Gap(8), s.Background(withAlpha(obClr, 0.14))).Label(obLbl)
		obRow.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconSend).Style(s.Width(18), s.Height(18), s.TextColor(obClr))
				ui.Text(obLbl).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(obClr), s.Grow(1))
				ui.Icon(iconChevronRt).Style(s.Width(16), s.Height(16), s.TextColor(obClr))
			})
		})
		obRow.OnClick(func() {
			defer a.notifyUI()
			a.outboxOpen = true
			a.LoadOutbox(context.Background())
		})
	}
}

// phoneToolRow is a row of the drawer that runs an action.
func (a *App) phoneToolRow(key string, icon *ui.SVG, iconClr s.Color, label string, run func()) {
	// Laid out as phoneBoxRow; a ButtonBase centers what does not fill it.
	b := ui.ButtonBase().Key(key).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 16)).Label(label)
	b.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
			ui.Icon(icon).Style(s.Width(20), s.Height(20), s.TextColor(iconClr), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(15.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		})
	})
	b.OnClick(func() { a.phoneFromDrawer(run) })
}

// renderPhoneFolderSheets shows what a long press on a user folder offers: rename (in a dialog
// with its name) and delete (after a confirmation), with the desktop folder menu's calls.
func (a *App) renderPhoneFolderSheets() {
	f := a.phone.folder
	name := f.Name
	if name == "" {
		name = cleanFolderPath(f.Path)
	}
	a.phoneActionSheet(&a.phone.folderSheet, mobile.ActionSheetOptions{Title: name, Cancel: a.tr("Abbrechen", "Cancel")},
		mobile.Action{Label: a.tr("Umbenennen…", "Rename…"), OnTap: func() {
			a.phone.folderNewName, a.phone.folderRename = name, true
			a.notifyUI()
		}},
		mobile.Action{Label: a.tr("Löschen…", "Delete…"), Destructive: true, OnTap: func() {
			// The same dialog as on the desktop: it names the number of mails that go with it.
			a.phone.folderSheet = false
			a.OpenDeleteFolderDialog(f)
			a.notifyUI()
		}},
	)
	a.modal(&a.phone.folderRename, func() {
		ui.Column().Key("ph-fold-rename").Style(s.Width(a.modalW(360)), s.Padding(18), s.Radius(12), s.Background(s.Palette.Surface), s.Gap(12)).Children(func() {
			ui.Text(a.tr("Ordner umbenennen", "Rename folder")).Style(s.FontSize(16), s.FontWeight(s.Bold))
			renameSig := a.strSig(&a.phone.folderNewName)
			submitRename := func() {
				newName := strings.TrimSpace(a.phone.folderNewName)
				if newName != "" && newName != name && !a.direct.newFolderBusy {
					a.RenameIMAPFolder(context.Background(), f.AccountID, f.ID, newName)
					a.phone.folderRename = false
					a.notifyUI()
				}
			}
			in := a.textInput(&a.phone.folderNewName).Placeholder(a.tr("Neuer Name…", "New name…"))
			in.OnSubmit(submitRename)
			in.Key("ph-fold-rename-in").Style(s.Width(s.Fill))
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(a.tr("Abbrechen", "Cancel")).Key("ph-fold-rename-x").OnClick(func() {
					a.phone.folderRename = false
					a.notifyUI()
				})
				ok := ui.PrimaryButton(a.tr("Umbenennen", "Rename")).Key("ph-fold-rename-ok")
				ok.Disabled(func() bool {
					newName := strings.TrimSpace(renameSig.Get())
					return newName == "" || newName == name || a.direct.newFolderBusy
				})
				ok.OnClick(submitRename)
			})
		})
	})
}

// renderPhoneFolderPlaceholders keeps the place of the accounts' folders until they are loaded, so
// that what follows does not jump down as they arrive: a name and rows as high as phoneFolderRow's.
func (a *App) renderPhoneFolderPlaceholders() {
	bar := func(w, h float32) {
		ui.Box().Style(s.Width(w), s.Height(h), s.Radius(h/2), s.Background(withAlpha(s.Palette.TextMuted, 0.16)))
	}
	ui.Column().Key("ph-folders-loading").Style(s.Width(s.Fill), s.Gap(2), s.Padding(8, 0, 2, 0)).Role(ui.RoleGroup).Label(a.tr("Ordner werden geladen…", "Loading folders…")).Children(func() {
		for i := range max(len(a.accounts), 1) {
			ui.Row().Key(fmt.Sprintf("ph-fl-acc-%d", i)).Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(8, 16), s.Align(s.Center)).Children(func() { bar(120, 11) })
			for j, w := range []float32{96, 72, 110, 84} {
				ui.Row().Key(fmt.Sprintf("ph-fl-%d-%d", i, j)).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 16), s.Gap(14), s.Align(s.Center)).Children(func() {
					bar(20, 20)
					bar(w, 12)
				})
			}
		}
	})
}

// phoneCurrentRow marks the drawer's row of the view on screen.
func (a *App) phoneCurrentRow(row ui.Element, nav string) {
	if a.navID == nav {
		row.Style(s.Background(withAlpha(s.Palette.Accent, 0.14)))
	}
}

func (a *App) phoneBoxRow(nav string, icon *ui.SVG, label string, badge, depth int) {
	row := ui.Row().Key("ph-box-"+nav).Style(s.Width(s.Fill), s.MinHeight(48), s.Padding(8, 16, 8, 16+float32(depth)*18), s.Gap(14), s.Align(s.Center)).Role(ui.RoleButton).Label(label)
	row.Children(func() {
		ui.Icon(icon).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Text(label).Style(s.FontSize(15.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if badge > 0 {
			ui.Badge(fmt.Sprintf("%d", badge))
		}
	})
	a.phoneCurrentRow(row, nav)
	row.OnClick(func() {
		a.phoneOpenView(nav)
	})
}

func (a *App) phoneFolderRow(row folderRow) {
	f := row.Folder
	label := f.Name
	if label == "" {
		label = cleanFolderPath(f.Path)
	}
	ui.Row().Key("ph-fold-"+row.Key).Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		el := ui.Row().Key("ph-fold-open-"+row.Key).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(48), s.Padding(8, 8, 8, 16+float32(row.Depth)*18), s.Gap(14), s.Align(s.Center)).Role(ui.RoleButton).Label(label)
		el.Children(func() {
			ui.Icon(folderIcon(f)).Style(s.Width(20), s.Height(20), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(15.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			if f.UnreadCount > 0 && !isTrashOrJunkFolder(f) {
				ui.Badge(fmt.Sprintf("%d", f.UnreadCount))
			}
		})
		a.phoneCurrentRow(el, "folder:"+f.ID)
		el.OnLongPress(func() {
			// As the desktop's folder menu: user folders can be renamed and deleted.
			if a.isDirectMode() && !a.readOnly && isUserManageableFolder(f) {
				a.phone.folder, a.phone.folderSheet = f, true
				a.notifyUI()
			}
		})
		el.OnClick(func() {
			a.phoneOpenView("folder:" + f.ID)
			a.notifyUI()
		})
		if row.HasKids {
			icon, tip := iconChevronDn, a.tr("Unterordner einklappen", "Collapse subfolders")
			if row.Collapsed {
				icon, tip = iconChevronRt, a.tr("Unterordner ausklappen", "Expand subfolders")
			}
			phoneIconButton(icon, tip, s.Palette.TextMuted).OnClick(func() {
				defer a.notifyUI()
				a.toggleFolderCollapsed(row.Key)
			})
		}
	})
}

// phoneSync pulls new mail for all accounts (pull to refresh).
func (a *App) phoneSync() {
	a.phone.refresh.Refreshing = true
	a.clearTransientSyncErrors()
	if a.isDirectMode() {
		a.syncDirectAccountNow(context.Background(), "")
	} else {
		a.RefreshAll(context.Background())
	}
}

// phoneComposeButton is the round button for a new mail in the lower corner.
func (a *App) phoneComposeButton() {
	if a.readOnly {
		return
	}
	b := ui.ButtonBase().Key("ph-compose-fab").Style(s.Position(s.Absolute), s.Right(18), s.Bottom(22), s.Width(58), s.Height(58), s.Radius(29), s.Background(s.Palette.
		Accent), s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 16, Spread: 0, Color: s.RGBA(0, 0, 0, 0.28)}), s.Align(s.Center), s.Justify(s.Center)).
		Label(a.tr("Neue E-Mail", "New email"))
	b.Children(func() { ui.Icon(iconCompose).Style(s.Width(24), s.Height(24), s.TextColor(s.Palette.AccentText)) })
	b.OnClick(func() {
		a.OpenComposeNew()
		a.notifyUI()
	})
}

// --- mail list -------------------------------------------------------------------------------

func (a *App) renderPhoneList() {
	checked := a.CheckedMessages()
	selecting := len(checked) > 0 && isMailNav(a.navID)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		if selecting {
			mobile.TopBar(mobile.TopBarOptions{
				Title:      fmt.Sprintf(a.tr("%d ausgewählt", "%d selected"), len(checked)),
				Background: s.Palette.Surface,
				Leading: func() {
					phoneIconButton(iconX, a.tr("Auswahl aufheben", "Clear selection"), s.Color{}).OnClick(func() {
						a.ClearMailSelection()
						a.notifyUI()
					})
				},
				Trailing: func() {
					lbl := a.tr("Alle", "All")
					if a.AllVisibleMailsChecked() {
						lbl = a.tr("Keine", "None")
					}
					ui.Button(lbl).Key("ph-sel-all").Style(s.Padding(6, 10)).OnClick(func() {
						a.ToggleSelectAllVisibleMails()
						a.notifyUI()
					})
				},
			})
			ui.Divider()
		} else {
			title := a.currentViewTitle()
			if a.navID == "focus" {
				title = a.tr("Fokus", "Focus") // what is in it does not fit beside the buttons
			}
			lead := phoneBarMenu
			if a.phoneListDetail() != "" {
				lead = phoneBarBack // closes the search or the contact
			} else if a.phoneNotReady() {
				title, lead = "MailCove", phoneBarNone
			}
			a.phoneBar(title, lead, func() {
				if a.phoneNotReady() {
					phoneIconButton(iconSettings, a.tr("Einstellungen", "Settings"), s.Color{}).Key("ph-bar-settings").OnClick(func() {
						defer a.notifyUI()
						a.OpenSettings()
					})
					return
				}
				if isMailNav(a.navID) {
					if !a.readOnly && !a.searchActive() && a.engineReady && (a.navID == "focus" || strings.HasPrefix(a.navID, "folder:")) && a.currentViewUnreadCount() > 0 {
						phoneIconButton(iconMailOpen, a.tr("Alle gelesen", "Mark all read"), s.Color{}).Key("ph-mark-all-read").OnClick(func() {
							defer a.notifyUI()
							a.MarkCurrentViewAllRead(context.Background())
						})
					}
					if trashAcc := a.currentTrashAccountID(); trashAcc != "" && !a.searchActive() && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
						phoneIconButton(iconTrash, a.tr("Papierkorb leeren", "Empty Trash"), s.Palette.Danger).Key("ph-empty-trash").OnClick(func() {
							defer a.notifyUI()
							a.OpenEmptyFolderDialog(trashAcc, "trash")
						})
					}
					if spamAcc := a.currentSpamAccountID(); spamAcc != "" && !a.searchActive() && a.isDirectMode() && len(a.messages) > 0 && !a.readOnly {
						phoneIconButton(iconTrash, a.tr("Spam leeren", "Empty Spam"), s.Palette.Danger).Key("ph-empty-spam").OnClick(func() {
							defer a.notifyUI()
							a.OpenEmptyFolderDialog(spamAcc, "spam")
						})
					}
					phoneIconButton(iconSearch, a.tr("Suchen", "Search"), s.Color{}).Key("ph-search-toggle").OnClick(func() {
						if a.phone.search {
							a.phoneCloseSearch()
						} else {
							a.phone.search, a.focusSearch = true, true
						}
						a.notifyUI()
					})
				}
			})
		}
		switch a.navID {
		case "calendar":
			a.renderCalendarWorkspace()
			return
		case "contacts":
			a.renderContactsWorkspace()
			return
		case "activity":
			a.renderActivityWorkspace()
			return
		}
		if a.renderPhoneNotReady() {
			return
		}
		a.renderPhoneStatus()
		if a.phone.search || strings.TrimSpace(a.searchQuery) != "" {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill)).Children(func() {
					sf := a.searchField(&a.searchQuery, func(q string) {
						if strings.TrimSpace(q) == "" && a.lastSearchQuery != "" {
							a.clearSearch()
							a.LoadMessages(context.Background())
							a.notifyUI()
						}
					}).Placeholder(a.searchPlaceholder(false))
					sf.OnSubmit(func() {
						a.lastSearchQuery = strings.TrimSpace(a.searchQuery)
						a.LoadMessages(context.Background())
						a.notifyUI()
					})
					sf.Key("ph-search-field").Style(s.CaretWidth(2), s.Grow(1))
					if a.focusSearch {
						sf.AutoFocus()
						a.focusSearch = false
					}
				})
				a.renderSearchScopeBar("ph-search-scope")
				// Follows the submitted search, as on the desktop (see renderMailWorkspace).
				if q := strings.TrimSpace(a.lastSearchQuery); q != "" && a.engineReady {
					ui.Row().Key("ph-srv-search-bar").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						if a.serverSearchBusy {
							ui.Spinner()
							ui.Text(a.tr("Suche auf Server…", "Searching server…")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
						} else if a.serverSearchDoneKey == a.serverSearchScopeKey(q) {
							ui.Text(a.trf("Server-Suche: %d Treffer", "Server search: %d matches", a.serverSearchCount)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
						} else {
							ui.Text(a.tr("Nur geladene Mails durchsucht.", "Downloaded mail only.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
							ui.Button(a.tr("Auch auf Server", "Search server too")).Key("ph-srv-search-go").Style(s.Padding(4, 10)).OnClick(func() {
								defer a.notifyUI()
								a.SearchMessagesOnServer(context.Background())
							})
						}
					})
				}
			})
		}
		if len(a.messages) > 0 || a.mailListFilter != 0 {
			ui.Row().Key("ph-list-filters").Style(s.Width(s.Fill), s.Padding(6, 12), s.Gap(6), s.Wrap(true), s.Align(s.Center), s.NoShrink(true), s.BorderColor(s.Palette.
				Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				phFilterPill := func(key, label string, mode int) {
					active := a.mailListFilter == mode
					attrs := []s.Attr{s.MinHeight(44), s.Padding(8, 14), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.TextColor(s.Palette.TextMuted),
						s.Pressed(s.Background(s.Palette.SurfaceHover))}
					if active {
						attrs = append(attrs, s.Background(withAlpha(s.Palette.Accent, 0.16)), s.TextColor(s.Palette.Accent))
					}
					b := ui.ButtonBase().Key(key).Style(attrs...).Label(label)
					b.Children(func() {
						txt := []s.Attr{s.FontSize(14), s.SingleLine(true)}
						if active {
							txt = append(txt, s.FontWeight(s.Bold))
						}
						ui.Text(label).Style(txt...)
					})
					b.OnClick(func() {
						a.setMailListFilter(mode)
						a.notifyUI()
					})
				}
				phFilterPill("ph-lf-all", a.tr("Alle", "All"), 0)
				phFilterPill("ph-lf-unread", a.tr("Ungelesen", "Unread"), 1)
				phFilterPill("ph-lf-star", "★", 2)
				phFilterPill("ph-lf-att", a.tr("Anhang", "Attachments"), 3)
			})
		}
		visibleIdx := a.visibleMessageIndices()
		if len(visibleIdx) == 0 && a.firstLoadPending() {
			a.renderStartupLoading()
			return
		}
		if len(visibleIdx) == 0 {
			// Scrolls, though short, so that it can be pulled down.
			empty := ui.ScrollView().Key("ph-list-empty").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
			empty.PullToRefresh(a.watchedBoolSig(&a.phone.refresh.Refreshing, true), func() {
				a.phoneSync()
			})
			empty.Children(func() { a.renderPhoneListEmpty() })
			if !selecting {
				a.phoneComposeButton()
			}
			return
		}
		crossFolder := !strings.HasPrefix(a.navID, "folder:") || (a.searchActive() && a.effectiveSearchScope() != searchFolder)
		crossAccount := a.isUnifiedMultiAccountView()
		outbound := a.isCurrentViewOutbound()
		list := ui.List(visibleIdx, func(origIdx int) string {
			if origIdx >= 0 && origIdx < len(a.messages) {
				return a.messages[origIdx].ID
			}
			return fmt.Sprintf("#%d", origIdx)
		}, func(origIdx int, lr ui.ListRow) {
			if origIdx < 0 || origIdx >= len(a.messages) {
				return
			}
			a.renderPhoneMailRow(origIdx, a.messages[origIdx], crossFolder, crossAccount, outbound, selecting)
		}).NearEnd(15).EndReached(func(int) {
			a.loadMoreMessages(context.Background())
		}).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		visibleIDs := make([]string, len(visibleIdx))
		for i, origIdx := range visibleIdx {
			if origIdx >= 0 && origIdx < len(a.messages) {
				visibleIDs[i] = a.messages[origIdx].ID
			}
		}
		list.Key("ph-mail-list")
		a.widgets.phoneListAnchor.bind(&a.widgets.phoneListScroll, list.Element, list.Valid, list.Visible, list.ScrollTo, visibleIDs)
		a.phone.list.scrollTo = func(i int) {
			if i >= 0 && i < len(visibleIdx) {
				a.widgets.phoneListAnchor.requestScrollTo(i, s.Center)
				list.ScrollTo(i, s.Center)
			}
		}
		list.PullToRefresh(a.watchedBoolSig(&a.phone.refresh.Refreshing, true), func() {
			a.phoneSync()
		})
		if selecting {
			a.renderPhoneBulkBar(checked)
		} else {
			a.phoneComposeButton()
		}
	})
}

// renderPhoneListEmpty says why the list has no mails and what to do about it.
func (a *App) renderPhoneListEmpty() {
	button := func(key, label string, run func()) func() {
		return func() {
			ui.Button(label).Key(key).Style(s.MinHeight(44), s.Padding(10, 16)).OnClick(func() {
				run()
				a.notifyUI()
			})
		}
	}
	pull := a.tr("Zum Aktualisieren nach unten ziehen.", "Pull down to refresh.")
	switch {
	case a.mailListFilter != 0:
		emptyStateView(iconFocus, a.tr("Keine Nachrichten in dieser Ansicht", "No messages in this view"),
			a.tr("Für den aktiven Filter liegen aktuell keine passenden Mails vor.", "No emails match the active filter right now."),
			button("ph-lf-reset", a.tr("Filter zurücksetzen", "Reset filter"), func() { a.setMailListFilter(0) }))
	case a.navID == "focus" && !a.searchActive():
		emptyStateView(iconFocus, a.tr("Nichts Ungelesenes", "Nothing unread"), pull,
			button("ph-empty-recent", a.tr("Aktuelle Mails anzeigen", "Show recent mail"), func() { a.phoneOpenView("recent") }))
	default:
		emptyStateView(iconFocus, a.tr("Keine Nachrichten in dieser Ansicht", "No messages in this view"), pull, nil)
	}
}

func (a *App) renderPhoneBulkBar(checked []backend.MessageHeader) {
	if a.readOnly || len(checked) == 0 {
		return
	}

	ids := make([]string, len(checked))
	anyUnread := false
	anyUnflagged := false
	for i, m := range checked {
		ids[i] = m.ID
		if m.Unread {
			anyUnread = true
		}
		if !m.Flagged {
			anyUnflagged = true
		}
	}
	readLbl, readTarget := a.tr("Gelesen", "Read"), true
	readIcon := iconMailOpen
	if !anyUnread {
		readLbl, readTarget = a.tr("Ungelesen", "Unread"), false
		readIcon = iconMailUnread
	}
	starIcon := iconStar
	if !anyUnflagged {
		starIcon = iconStarFilled
	}
	bulkBtn := func(key string, svg *ui.SVG, label string, danger bool) ui.Element {
		fg := s.Palette.Text
		bg := s.Color{}
		if danger {
			fg = s.Palette.Danger
			if a.confirmArmed("trash", ids) {
				bg = withAlpha(s.Palette.Danger, 0.14)
			}
		}
		b := ui.ButtonBase().Key(key).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(46), s.Padding(6, 2), s.Radius(8), s.Background(bg), s.Align(s.Center), s.Justify(s.Center)).Role(ui.RoleButton).Label(label)
		b.Children(func() {
			ui.Column().Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(3)).Children(func() {
				ui.Icon(svg).Style(s.Width(19), s.Height(19), s.TextColor(fg))
				ui.Text(label).Style(s.FontSize(12), s.TextColor(fg), s.SingleLine(true))
			})
		})
		return b
	}
	ui.Divider()
	ui.Row().Key("ph-bulk-bar").Style(s.Width(s.Fill), s.Padding(4, 8), s.Gap(4), s.Background(s.Palette.Surface), s.Justify(s.SpaceAround), s.Align(s.Center)).Children(func() {
		bulkBtn("ph-bulk-star", starIcon, a.tr("Stern", "Star"), false).OnClick(func() {
			target := anyUnflagged
			a.PerformBatchAction(context.Background(), ids, backend.MessageActionsRequest{Flagged: &target}, a.tr("Markierung aktualisiert", "Star updated"))
			a.ClearMailSelection()
			a.notifyUI()
		})
		bulkBtn("ph-bulk-read", readIcon, readLbl, false).OnClick(func() {
			target := readTarget
			msg := a.tr("Als gelesen markiert", "Marked as read")
			if !target {
				msg = a.tr("Als ungelesen markiert", "Marked as unread")
			}
			a.PerformBatchAction(context.Background(), ids, backend.MessageActionsRequest{Read: &target}, msg)
			a.ClearMailSelection()
			a.notifyUI()
		})
		bulkBtn("ph-bulk-archive", iconArchive, a.tr("Archiv", "Archive"), false).OnClick(func() {
			a.PerformBatchAction(context.Background(), ids, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"))
			a.ClearMailSelection()
			a.notifyUI()
		})
		bulkBtn("ph-bulk-move", iconFolderInput, a.tr("Ordner", "Move"), false).OnClick(func() {
			a.OpenMovePicker()
			a.notifyUI()
		})
		bulkBtn("ph-bulk-delete", iconTrash, a.tr("Löschen", "Delete"), true).OnClick(func() {
			a.trashMails(context.Background(), ids, "")
			a.notifyUI()
		})
		bulkBtn("ph-bulk-more", iconDots, a.tr("Mehr", "More"), false).OnClick(func() {
			a.phone.bulkMore = true
			a.notifyUI()
		})
	})
	// Less frequent actions in a sheet, so the bar keeps fitting a phone's width.
	var more []mobile.Action
	nowUnix := clockNow().Unix()
	anySnoozed := false
	for _, m := range checked {
		if m.SnoozedUntil > nowUnix {
			anySnoozed = true
			break
		}
	}
	if anySnoozed {
		more = append(more, mobile.Action{
			Label: a.tr("Zurückstellen aufheben", "Unsnooze"),
			OnTap: func() {
				a.snoozeMailsBatch(context.Background(), ids, time.Time{})
				a.ClearMailSelection()
			},
		})
	}
	for _, p := range nextSnoozePresets(clockNow(), a.uiLang()) {
		pr := p
		more = append(more, mobile.Action{
			Label: a.tr("Zurückstellen: ", "Snooze: ") + pr.Label,
			OnTap: func() {
				a.snoozeMailsBatch(context.Background(), ids, pr.Until)
				a.ClearMailSelection()
			},
		})
	}
	more = append(more, mobile.Action{
		Label: a.tr("Zurückstellen: anderer Zeitpunkt…", "Snooze: another time…"),
		OnTap: func() { a.openSnoozeDialog(ids, a.ClearMailSelection) },
	})
	if a.isDirectMode() {
		more = append(more, mobile.Action{Label: a.tr("Als Spam markieren", "Mark as spam"), OnTap: func() {
			a.MarkMailsSpam(context.Background(), ids)
		}})
	}
	more = append(more,
		mobile.Action{Label: a.tr("KI: Auswahl zusammenfassen", "AI: Summarize selection"), OnTap: func() {
			a.RunSelectionSummary(context.Background())
		}},
		mobile.Action{Label: a.tr("Filterregel erstellen…", "Create filter rule…"), OnTap: func() {
			a.OpenQuickRuleWizard()
		}},
	)
	a.phoneActionSheet(&a.phone.bulkMore, mobile.ActionSheetOptions{
		Title:  a.trf("%d ausgewählt", "%d selected", len(ids)),
		Cancel: a.tr("Abbrechen", "Cancel"),
	}, more...)
}

func (a *App) renderPhoneMailRow(idx int, m backend.MessageHeader, crossFolder, crossAccount, outbound, selecting bool) {
	isChecked := selecting && a.IsMailChecked(m.ID)
	var leading *phoneSwipeAction
	var trailing []phoneSwipeAction
	if !a.readOnly && !selecting {
		id := m.ID
		// Right: star (reading marks read already). Left: delete and archive; pulled all the way,
		// delete at once (⌘Z / the undo button bring it back).
		starLbl, star := a.tr("Stern", "Star"), true
		if m.Flagged {
			starLbl, star = a.tr("Stern aus", "Unstar"), false
		}
		leading = &phoneSwipeAction{label: starLbl, star: true, run: func() {
			a.PerformMessageAction(context.Background(), id, backend.MessageActionsRequest{Flagged: &star}, "")
		}}
		trailing = []phoneSwipeAction{
			{label: a.tr("Löschen", "Delete"), destructive: true, full: true, run: func() { a.trashMails(context.Background(), nil, id) }},
			{label: a.tr("Archiv", "Archive"), run: func() {
				a.performMessageAction(context.Background(), id, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"), "")
			}},
		}
	}
	rowBg := s.Palette.Background
	if isChecked {
		rowBg = withAlpha(s.Palette.Accent, 0.14)
	}
	a.phoneSwipeRow(m.ID, leading, trailing, func() {
		showAccBar := crossAccount && m.AccountID != ""
		rowPad := s.Padding(10, 16)
		if showAccBar {
			rowPad = s.Padding(10, 16, 10, 8)
		}
		row := ui.Row().Key("ph-mail-body-"+m.ID).Style(s.Width(s.Fill), s.Background(rowBg), rowPad, s.Gap(10), s.Align(s.Center), s.BorderColor(s.Palette.
			Border), s.BorderWidth(0, 0, 1, 0)).Role(ui.RoleButton).Label(m.Subject)
		row.Children(func() {
			if showAccBar {
				ui.Box().Key("ph-acc-bar-"+m.ID).Style(s.Width(3), s.Height(42), s.Radius(2), s.Background(withAlpha(a.accountColor(m.AccountID), 0.85)), s.NoShrink(true))
			}
			if selecting {
				ring := ui.Box().Key("ph-mail-chk-"+m.ID).Style(s.Width(22), s.Height(22), s.Radius(11), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
				if isChecked {
					ring.Style(s.Background(s.Palette.Accent)).Children(func() {
						ui.Text("✓").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(s.RGB(255, 255, 255)))
					})
				} else {
					ring.Style(s.BorderWidth(1.5), s.BorderColor(s.Palette.TextMuted))
				}
			} else {
				peerForAvatar := m.From
				if outbound && len(m.To) > 0 {
					peerForAvatar = m.To[0]
				}
				a.renderSenderAvatar(peerForAvatar, 32)
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					if m.Unread {
						statusDot(s.Palette.Accent, 8)
					}
					peer := shortSender(m.From)
					if outbound {
						peer = a.tr("An: ", "To: ") + shortSender(strings.Join(m.To, ", "))
					}
					st := ui.Text(peer).Style(s.FontSize(15), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					if m.Unread {
						st.Style(s.FontWeight(s.Bold))
					}
					if m.Flagged {
						ui.Icon(iconStarFilled).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Warning), s.NoShrink(true))
					}
					if m.HasAttachments {
						ui.Icon(iconPaperclip).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
					}
					if m.ThreadCount > 1 {
						threadBadge(m.ThreadCount)
					}
					ui.Text(formatRelTimeLang(m.Date, a.uiLang())).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				})
				subj := m.Subject
				if subj == "" {
					subj = a.tr("(Kein Betreff)", "(No Subject)")
				}
				subTxt := ui.Text(subj).Style(s.FontSize(14), s.Width(s.Fill), s.MinWidth(0), s.SingleLine(true))
				if !m.Unread {
					subTxt.Style(s.TextColor(s.Palette.TextMuted))
				}
				hasSnooze := m.SnoozedUntil > clockNow().Unix()
				hasWaiting := a.waitingReplyIDs[m.ID]
				hasFolder := crossFolder && m.Folder != ""
				showSnippet := m.Snippet != "" && a.cfg.App.EffectiveListSnippets()
				hasSuggestion := a.openSuggestion(m.ID) != nil
				if showSnippet || m.Muted || hasSnooze || hasWaiting || hasFolder || hasSuggestion {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
						if showSnippet {
							ui.Text(m.Snippet).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						} else {
							ui.Spacer()
						}
						if hasSnooze {
							miniTag(formatSnoozeWake(m.SnoozedUntil, a.uiLang()), s.Palette.Accent, withAlpha(s.Palette.Accent, 0.14))
						}
						if m.Muted {
							miniTag(a.tr("Stumm", "Muted"), s.Palette.TextMuted, withAlpha(s.Palette.TextMuted, 0.14))
						}
						if hasWaiting {
							miniTag(a.tr("Wartet", "Waiting"), s.Palette.Warning, withAlpha(s.Palette.Warning, 0.16))
						}
						if hasFolder {
							acc := ""
							if crossAccount && m.AccountID != "" {
								acc = a.accountShortLabel(m.AccountID)
							}
							miniTag(compactLocationTag(m.Folder, acc), s.Palette.TextMuted, withAlpha(s.Palette.TextMuted, 0.12))
						}
						if hasSuggestion {
							a.renderSuggestionTag(m.ID)
						}
					})
				}
			})
		})
		if !a.readOnly {
			row.OnLongPress(func() {
				a.phone.swipes.closeAll()
				if !selecting {
					a.SetMailChecked(idx, true, false)
				} else {
					a.ToggleMailChecked(idx, false)
				}
				a.notifyUI()
			})
		}
		row.OnClick(func() {
			if selecting {
				a.ToggleMailChecked(idx, false)
				a.notifyUI()
				return
			}
			a.SelectMessage(context.Background(), m.ID)
			a.phone.more = false
			a.phoneRouter().Push(phoneRouteMail)
			a.notifyUI()
		})
	})
}

// --- one mail --------------------------------------------------------------------------------

func (a *App) renderPhoneMail() {
	msg := a.selectedMsg
	a.phoneStepAfterLoad()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		a.phoneBar("", phoneBarBack, func() {
			if msg == nil {
				return
			}
			// Up and down through the list's order, as the desktop's j/k (‹ › would read as
			// the back button's chevron).
			if idx := a.currentIndex(); idx >= 0 {
				prev := phoneIconButton(iconChevronUp, a.tr("Vorherige Mail", "Previous email"), s.Color{})
				if idx == 0 {
					prev.Disabled(true)
				}
				prev.OnClick(func() {
					if idx > 0 {
						a.phoneStepMail(-1)
					}
				})
				next := phoneIconButton(iconChevronDn, a.tr("Nächste Mail", "Next email"), s.Color{})
				vis := a.visibleMessageIndices()
				if idx+1 >= len(vis) && a.nextCursor == "" {
					next.Disabled(true)
				}
				next.OnClick(func() {
					a.phoneStepMail(1)
				})
			}
			// ✦ asks the AI Assistant about this mail (its context chip shows it), as the
			// desktop's ✦ AI toggle.
			if a.aiActionsVisible() {
				phoneIconButton(iconSparkles, a.tr("KI-Assistent zu dieser Mail", "AI Assistant about this email"), s.Palette.Accent).OnClick(func() {
					a.copilotDetachedID = ""
					a.phoneRouter().Push(phoneRouteAssistant)
					a.notifyUI()
				})
			}
			if a.canShowOriginal(msg) {
				clr := s.Color{}
				if a.readerMode() == 3 {
					clr = s.Palette.Accent
				}
				phoneIconButton(iconLayout, a.originalViewLabel(), clr).Key("ph-m-original").OnClick(func() {
					a.toggleOriginalView(context.Background())
					a.notifyUI()
				})
			}
			phoneIconButton(iconDots, a.tr("Weitere Aktionen", "More actions"), s.Color{}).OnClick(func() {
				a.phone.more = true
				a.notifyUI()
			})
		})
		if msg == nil {
			if a.selectedID == "" {
				a.phonePopMailIfOpen()
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(28), s.Gap(8)).Children(func() {
				if a.inspectorError != "" {
					ui.Text(a.inspectorError).Style(s.FontSize(14), s.TextColor(s.Palette.Danger))
					return
				}
				ui.Spinner()
			})
			return
		}
		mailScroll := a.scrollState("ph-mail-scroll")
		a.renderFindBar(msg, mailScroll)
		ui.ScrollView().Key("ph-mail-scroll-"+msg.ID).TrackScroll(mailScroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16, 24, 16), s.Gap(12)).Children(func() {
				subj := msg.Subject
				if subj == "" {
					subj = a.tr("(Kein Betreff)", "(No Subject)")
				}
				a.markFound(ui.Text(subj).Style(s.FontSize(20), s.FontWeight(s.Bold)).Selectable(), "subject", subj)
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					a.renderSenderAvatar(msg.From, 34)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						senderName := strings.TrimSpace(shortSender(msg.From))
						senderEmail := strings.TrimSpace(extractSenderEmail(msg.From))
						if senderName != "" && senderEmail != "" && !strings.EqualFold(senderName, senderEmail) {
							ui.Text(senderName).Style(s.FontSize(14), s.FontWeight(s.Bold)).Selectable()
							ui.Text("<"+senderEmail+">").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable()
						} else {
							ui.Text(msg.From).Style(s.FontSize(14), s.FontWeight(s.Bold)).Selectable()
						}
						ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
							ui.Text(formatDateTimeLang(msg.Date, a.uiLang())).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
							if msg.Muted {
								pillBadge(a.tr("Stumm", "Muted"), s.Palette.Surface, s.Palette.TextMuted)
							}
							if msg.SnoozedUntil > clockNow().Unix() {
								pillBadge(a.tr("Bis ", "Until ")+formatSnoozeWake(msg.SnoozedUntil, a.uiLang()), withAlpha(s.Palette.Accent, 0.14), s.Palette.Accent)
							}
							a.renderReaderPrivacyPill(msg)
						})
						if len(msg.To) > 0 {
							ui.Text(a.tr("An: ", "To: ")+strings.Join(msg.To, ", ")).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(3)).Selectable()
						}
						if len(msg.CC) > 0 {
							ui.Text("CC: "+strings.Join(msg.CC, ", ")).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(3)).Selectable()
						}
					})
				})
				a.renderSignInCard(msg)
				a.renderWaitingFollowUpBanner(msg)
				a.renderSuggestionCard(msg)
				if a.isDraftsMessage(msg) {
					iconLabelBtn("ph-edit-draft", iconPen, a.tr("Entwurf weiterbearbeiten", "Edit Draft"), true, "").OnClick(func() {
						a.OpenComposeFromDraft(msg)
					})
				}
				a.renderICSBanner(msg)
				a.renderInspectorAIResult(msg)
				newer, older := a.conversationSplit(msg)
				a.renderConversationGroup("newer", a.trf("Neuere Mails (%d)", "Newer emails (%d)", len(newer)), newer)
				ui.Divider()
				a.renderAttachments(msg)
				a.renderMailBody(msg)
				a.renderInlineQuickReplyCard(msg)
				a.renderConversationGroup("older", a.trf("Frühere Mails (%d)", "Earlier emails (%d)", len(older)), older)
			})
			a.foundAll()
		})
		a.renderPhoneMailActions(msg)
	})
	a.renderPhoneMoreSheet(msg)
}

// afterOpenMailRemoved shows what follows once the open mail left its list (archived, moved,
// deleted, spam): its neighbour openNext, as on the desktop, else the list. On a phone the
// neighbour opens only while the mail screen shows, so a mail swiped away in the list never
// opens one (marking it read) behind the list.
func (a *App) afterOpenMailRemoved(ctx context.Context, openNext string) {
	if openNext != "" && (!a.isPhone() || a.phoneRouter().Path() == phoneRouteMail) {
		a.SelectMessage(ctx, openNext)
		if a.isPhone() {
			a.phone.more = false
			if idx := a.currentIndex(); idx >= 0 {
				a.phone.list.ScrollIntoView(idx)
			}
		}
		return
	}
	a.syncPreviewForMessage(nil)
	a.phonePopMailIfOpen()
}

// phoneStepMail opens the mail delta rows away in the visible list's order. At the end of what
// is loaded the next page is loaded first, and the step taken as it arrives (phoneStepAfterLoad).
func (a *App) phoneStepMail(delta int) {
	vis := a.visibleMessageIndices()
	idx := a.currentIndex()
	if idx < 0 {
		return
	}
	to := idx + delta
	if to < 0 {
		return
	}
	if to >= len(vis) {
		if delta > 0 && a.nextCursor != "" {
			a.phone.stepAfter = a.selectedID
			a.loadMoreMessages(context.Background())
		}
		return
	}
	a.phone.more = false
	a.SelectMessage(context.Background(), a.messages[vis[to]].ID)
	a.phone.list.ScrollIntoView(to)
	if to >= len(vis)-3 {
		a.loadMoreMessages(context.Background()) // the next page before the end is reached
	}
}

// phoneStepAfterLoad takes the step phoneStepMail waits for once the next page arrived, or
// drops it when none came (UI thread, every frame of the mail screen).
func (a *App) phoneStepAfterLoad() {
	if a.phone.stepAfter == "" || a.loadingMore {
		return
	}
	waited := a.phone.stepAfter
	a.phone.stepAfter = ""
	if waited != a.selectedID {
		return // another mail was opened meanwhile
	}
	vis := a.visibleMessageIndices()
	if idx := a.currentIndex(); idx >= 0 && idx+1 < len(vis) {
		a.phoneStepMail(1)
	}
}

// renderPhoneAssistant is the AI assistant's screen: the desktop's assistant pane at a phone's
// width, with its stop and clear buttons in the bar.
func (a *App) renderPhoneAssistant() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		a.phoneBar(a.tr("KI-Assistent", "AI Assistant"), phoneBarBack, func() {
			if a.chatStreaming {
				ui.Spinner()
				phoneIconButton(iconStop, a.tr("Generierung stoppen", "Stop generating"), s.Palette.Danger).OnClick(func() {
					if a.chatCancel != nil {
						a.chatCancel()
					}
				})
			} else if len(a.chatEntries) > 0 {
				phoneIconButton(iconTrash, a.tr("Chat leeren", "Clear chat"), s.Palette.TextMuted).OnClick(func() {
					a.ClearChat()
					a.notifyUI()
				})
			}
		})
		ui.Column().Key("ph-cp-controls").Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			a.renderCopilotControls(true)
		})
		a.renderCopilotChat(true)
	})
}

// renderPhoneMailActions is the bar of the open mail's main actions at the bottom.
func (a *App) renderPhoneMailActions(msg *backend.MessageDetail) {
	ui.Divider()
	ui.Row().Key("ph-m-actions").Style(s.Width(s.Fill), s.Padding(4, 8), s.Background(s.Palette.Surface), s.Justify(s.SpaceAround), s.Align(s.Center)).Children(func() {
		phoneIconButton(iconReply, a.tr("Antworten", "Reply"), s.Color{}).Key("ph-m-reply").OnClick(func() {
			a.OpenComposeReply(msg, a.inspectorDraft)
		})
		phoneIconButton(iconReplyAll, a.tr("Allen antworten", "Reply all"), s.Color{}).Key("ph-m-replyall").OnClick(func() {
			a.OpenComposeReplyAll(msg, a.inspectorDraft)
		})
		phoneIconButton(iconForward, a.tr("Weiterleiten", "Forward"), s.Color{}).Key("ph-m-forward").OnClick(func() {
			a.OpenComposeForward(msg)
		})
		if a.readOnly {
			return
		}
		// Archive and delete open the next mail once done (afterOpenMailRemoved), the list
		// when there is none.
		phoneIconButton(iconArchive, a.tr("Archivieren", "Archive"), s.Color{}).Key("ph-m-archive").OnClick(func() {
			defer a.notifyUI()
			a.performMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Archive: true}, a.tr("Archiviert", "Archived"), a.neighborAfterRemoval(msg.ID))
		})
		// ★ stars the mail and opens the next one, as delete does: one thumb tap per decision
		// while going through Focus. A starred mail's ★ takes the star off and stays.
		starIcon, starClr, starLbl := iconStar, s.Color{}, a.tr("Stern setzen, nächste Mail", "Star and open next email")
		if msg.Flagged {
			starIcon, starClr, starLbl = iconStarFilled, s.Palette.Warning, a.tr("Stern entfernen", "Remove star")
		}
		phoneIconButton(starIcon, starLbl, starClr).Key("ph-m-star").OnClick(func() {
			defer a.notifyUI()
			a.phoneStarAndNext(msg)
		})
		phoneIconButton(iconTrash, a.tr("Löschen", "Delete"), s.Palette.Danger).Key("ph-m-trash").OnClick(func() {
			defer a.notifyUI()
			a.trashMails(context.Background(), nil, msg.ID) // in the trash: asks for a second tap
		})
	})
}

// phoneStarAndNext stars the open mail and opens the next one; on a starred mail it takes the
// star off and stays (UI thread).
func (a *App) phoneStarAndNext(msg *backend.MessageDetail) {
	if msg == nil || a.blockedReadOnly() {
		return
	}
	star := !msg.Flagged
	a.PerformMessageAction(context.Background(), msg.ID, backend.MessageActionsRequest{Flagged: &star}, "")
	if star {
		a.phoneStepMail(1)
	}
}

// renderPhoneMoreSheet lists the open mail's other actions in a sheet from the bottom.
func (a *App) renderPhoneMoreSheet(msg *backend.MessageDetail) {
	if msg == nil || !a.phone.more {
		return
	}
	read, readLbl := true, a.tr("Als gelesen markieren", "Mark as read")
	if !msg.Unread {
		read, readLbl = false, a.tr("Als ungelesen markieren", "Mark as unread")
	}
	id := msg.ID
	// The view mode, as in the desktop's ⋯ menu; a chip above the body leads back.
	fromHTML := a.readerBody.MsgID != msg.ID || a.readerBody.FromHTML
	var views []mobile.Action
	if mode := a.readerMode(); mode != 0 {
		back := a.tr("Ansicht: Formatiert", "View: Formatted")
		if !fromHTML {
			back = a.tr("Ansicht: Text", "View: Text")
		}
		views = append(views, mobile.Action{Label: back, OnTap: func() { a.setReaderMode(context.Background(), msg, 0); a.notifyUI() }})
	}
	if fromHTML && msg.Security.Readable() && a.readerHTMLAvailable() && a.readerMode() != 3 {
		views = append(views, mobile.Action{Label: a.tr("Ansicht: HTML (Original)", "View: HTML (Original)"), OnTap: func() {
			a.setReaderMode(context.Background(), msg, 3)
			a.notifyUI()
		}})
	}
	if fromHTML && a.readerMode() != 1 {
		views = append(views, mobile.Action{Label: a.tr("Ansicht: Nur Text (Wörter markieren)", "View: Plain text (select words)"), OnTap: func() {
			a.setReaderMode(context.Background(), msg, 1)
			a.notifyUI()
		}})
	}
	if a.readerMode() != 2 {
		views = append(views, mobile.Action{Label: a.tr("Ansicht: Quelltext", "View: Source"), OnTap: func() {
			a.setReaderMode(context.Background(), msg, 2)
			a.notifyUI()
		}})
	}
	actions := []mobile.Action{
		{Label: a.tr("In dieser Mail suchen", "Find in this email"), OnTap: a.findInMail},
		{Label: readLbl, OnTap: func() {
			a.PerformMessageAction(context.Background(), id, backend.MessageActionsRequest{Read: &read}, "")
		}},
		{Label: func() string {
			if msg.Flagged {
				return a.tr("Stern entfernen", "Remove star")
			}
			return a.tr("Mit Stern markieren", "Add star")
		}(), OnTap: func() {
			flag := !msg.Flagged
			a.PerformMessageAction(context.Background(), id, backend.MessageActionsRequest{Flagged: &flag}, "")
		}},
	}
	if unsubHTTPS, unsubMailto, _ := parseUnsubscribeTargets(msg); unsubHTTPS != "" || unsubMailto != "" {
		actions = append(actions, mobile.Action{
			Label: a.tr("Von Newsletter abmelden", "Unsubscribe"),
			OnTap: func() { a.PerformUnsubscribe(context.Background(), msg) },
		})
	}
	if !a.readOnly {
		muted := msg.Muted
		actions = append(actions, mobile.Action{Label: a.muteLabel(muted), OnTap: func() { a.setMailsMuted(context.Background(), []string{id}, !muted) }})
		if a.canBlockSender(msg) {
			blocked := msg.SenderBlocked
			actions = append(actions, mobile.Action{Label: a.blockLabel(msg), OnTap: func() { a.setSenderBlocked(context.Background(), msg, !blocked) }})
		}
		actions = append(actions, mobile.Action{Label: a.tr("Verschieben nach…", "Move to…"), OnTap: func() { a.OpenMovePicker() }})
		if a.isDirectMode() {
			if a.isJunkMessage(msg) {
				actions = append(actions, mobile.Action{Label: a.tr("Kein Spam", "Not spam"), OnTap: func() { a.MarkMailNotSpam(context.Background(), id) }})
			} else {
				actions = append(actions, mobile.Action{Label: a.tr("Als Spam markieren", "Mark as spam"), OnTap: func() {
					a.MarkMailSpam(context.Background(), id)
				}})
			}
		}
	}
	if a.isDirectMode() {
		// The .eml export reads the engine's raw mail, as on the desktop.
		actions = append(actions, mobile.Action{Label: a.tr("Als .eml speichern…", "Save as .eml…"), OnTap: func() {
			a.SaveSelectedMessageEML(context.Background())
		}})
	}
	if !a.readOnly {
		for _, p := range nextSnoozePresets(clockNow(), a.uiLang()) {
			pr := p
			actions = append(actions, mobile.Action{
				Label: a.tr("Zurückstellen: ", "Snooze: ") + pr.Label,
				OnTap: func() { a.snoozeMail(context.Background(), id, pr.Until) },
			})
		}
		actions = append(actions, mobile.Action{
			Label: a.tr("Zurückstellen: anderer Zeitpunkt…", "Snooze: another time…"),
			OnTap: func() { a.openSnoozeDialog([]string{id}, nil) },
		})
		if msg.SnoozedUntil > clockNow().Unix() {
			actions = append(actions, mobile.Action{
				Label: a.tr("Zurückstellung aufheben", "Unsnooze"),
				OnTap: func() { a.snoozeMail(context.Background(), id, time.Time{}) },
			})
		}
	}
	actions = append(actions,
		mobile.Action{Label: a.tr("Mail inkl. Bildern kopieren", "Copy email with images"), OnTap: func() {
			a.CopyMessageWithImages(context.Background(), msg)
		}},
		mobile.Action{Label: a.tr("Filterregel erstellen…", "Create filter rule…"), OnTap: func() {
			a.OpenQuickRuleWizard()
		}},
		mobile.Action{Label: a.tr("Unterhaltung teilen… (Claude, …)", "Share conversation… (Claude, …)"), OnTap: func() {
			a.OpenConversationIn(context.Background(), msg, handoffShare)
		}},
	)
	if a.aiActionsVisible() {
		actions = append(actions,
			mobile.Action{Label: a.tr("KI: Zusammenfassen", "AI: Summarize"), OnTap: func() { a.RunInspectorAI(context.Background(), "summarize") }},
			mobile.Action{Label: a.tr("KI: Übersetzen", "AI: Translate"), OnTap: func() { a.RunInspectorAI(context.Background(), "translate") }},
			mobile.Action{Label: a.tr("KI: Antwort entwerfen", "AI: Draft reply"), OnTap: func() { a.RunInspectorAI(context.Background(), "draft_reply") }},
			mobile.Action{Label: a.tr("KI: Termin erkennen", "AI: Find event"), OnTap: func() { a.RunInspectorAI(context.Background(), "extract_events") }},
			mobile.Action{Label: a.tr("KI: Kontakte extrahieren", "AI: Extract contacts"), OnTap: func() { a.RunInspectorAI(context.Background(), "extract_contacts") }},
		)
	}
	actions = append(actions, views...)
	a.phoneActionSheet(&a.phone.more, mobile.ActionSheetOptions{Title: msg.Subject, Cancel: a.tr("Abbrechen", "Cancel")}, actions...)
}

// phoneActionSheet shows a mobile.ActionSheet while *open. Choosing an action clears *open
// before its OnTap runs: an OnTap that calls notifyUI rebuilds the view and drops the watcher of
// watchedBoolSig before it could write the closed state back, which left the sheet open.
func (a *App) phoneActionSheet(open *bool, o mobile.ActionSheetOptions, actions ...mobile.Action) {
	for i := range actions {
		tap := actions[i].OnTap
		actions[i].OnTap = func() {
			*open = false
			if tap != nil {
				tap()
			}
			a.notifyUI()
		}
	}
	mobile.ActionSheet(a.watchedBoolSig(open, true), o, actions...)
}
