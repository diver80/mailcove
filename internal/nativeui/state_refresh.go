package nativeui

import (
	"context"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/safe"
	"github.com/diver80/mailcove/internal/triage"
)

// refreshSnapshot is the UI state a refresh needs, captured on the UI thread.
type refreshSnapshot struct {
	account  string
	readOnly bool
	calStart time.Time
	calEnd   time.Time
	msgLoad  messageLoad
}

// calendarFetchWindow returns the time range to load from the calendar engine.
// It always covers both the currently visible Month/Week/Agenda window and today..today+calDays
// so the tray widget and upcoming meeting reminders stay up to date even when browsing another month.
func (a *App) calendarFetchWindow() (time.Time, time.Time) {
	now := clockNow()
	loc := now.Location()
	calDays := a.calDays
	if calDays <= 0 {
		calDays = 14
	}
	baseStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	baseEnd := time.Date(now.Year(), now.Month(), now.Day()+calDays, 23, 59, 59, 0, loc)

	cur := a.calCursor
	if cur.IsZero() {
		cur = now
	}
	var viewStart, viewEnd time.Time
	switch a.calViewMode {
	case 0: // Month grid (include leading Monday & trailing Sunday)
		first := time.Date(cur.Year(), cur.Month(), 1, 0, 0, 0, 0, loc)
		offset := (int(first.Weekday()) + 6) % 7 // Monday = 0
		viewStart = first.AddDate(0, 0, -offset)
		viewEnd = viewStart.AddDate(0, 0, 42).Add(-time.Second)
	case 1: // Week grid (Monday..Sunday)
		day := time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, loc)
		offset := (int(day.Weekday()) + 6) % 7
		viewStart = day.AddDate(0, 0, -offset)
		viewEnd = viewStart.AddDate(0, 0, 7).Add(-time.Second)
	case 2: // Day timeline
		viewStart = time.Date(cur.Year(), cur.Month(), cur.Day(), 0, 0, 0, 0, loc)
		viewEnd = viewStart.AddDate(0, 0, 1).Add(-time.Second)
	default: // Agenda
		viewStart = baseStart
		viewEnd = baseEnd
	}
	start := baseStart
	if viewStart.Before(start) {
		start = viewStart
	}
	end := baseEnd
	if viewEnd.After(end) {
		end = viewEnd
	}
	// Cover mini-month grid so event dots stay visible when browsing other months.
	if !a.calMiniCursor.IsZero() {
		mFirst := time.Date(a.calMiniCursor.Year(), a.calMiniCursor.Month(), 1, 0, 0, 0, 0, loc)
		mOffset := (int(mFirst.Weekday()) + 6) % 7
		mStart := mFirst.AddDate(0, 0, -mOffset)
		mEnd := mStart.AddDate(0, 0, 42).Add(-time.Second)
		if mStart.Before(start) {
			start = mStart
		}
		if mEnd.After(end) {
			end = mEnd
		}
	}
	// When searching calendar events, widen the fetch range so past and upcoming matches are included.
	if strings.TrimSpace(a.calSearchQuery) != "" {
		searchStart := time.Date(now.Year(), now.Month(), now.Day()-60, 0, 0, 0, 0, loc)
		searchEnd := time.Date(now.Year(), now.Month(), now.Day()+180, 23, 59, 59, 0, loc)
		if searchStart.Before(start) {
			start = searchStart
		}
		if searchEnd.After(end) {
			end = searchEnd
		}
	}
	return start, end
}

// RefreshAll reloads config, triage state, bridge health, accounts, folders, calendars,
// messages and models. Safe from any goroutine; overlapping calls are coalesced.
func (a *App) RefreshAll(ctx context.Context) {
	a.emitUpdate(func() { a.startRefresh(ctx) })
}

// startRefresh begins a refresh (UI thread).
func (a *App) startRefresh(ctx context.Context) {
	if a.refreshing {
		a.refreshPending = true
		return
	}
	a.refreshing = true
	a.loading = true
	calStart, calEnd := a.calendarFetchWindow()
	snap := refreshSnapshot{account: a.selectedAccount, readOnly: a.readOnly, calStart: calStart, calEnd: calEnd, msgLoad: a.newMessageLoad()}
	go a.refreshBackground(ctx, snap)
}

// applyLoadedAccounts takes a successful account-list answer from the engine (UI thread).
func (a *App) applyLoadedAccounts(accs []backend.Account) {
	a.accountsLoaded = true
	a.accounts = accs
	a.rebuildAccountLabels()
	a.notifyUI()
}

// finishRefresh ends a refresh and runs a coalesced follow-up (UI thread).
func (a *App) finishRefresh(ctx context.Context) {
	a.refreshing = false
	if !a.isDirectMode() {
		a.phone.refresh.Refreshing = false
	} else {
		a.LoadOutbox(ctx)
	}
	a.loading = false
	a.notifyTray()
	a.refreshTriagePresence(ctx)
	if a.refreshPending {
		a.refreshPending = false
		a.startRefresh(ctx)
	}
}

func (a *App) refreshBackground(ctx context.Context, snap refreshSnapshot) {
	defer safe.Recover("ui.refreshBackground")
	cfg, cfgErr := a.opts.ConfigLoader()
	var st triage.State
	stOK := false
	if a.store != nil {
		if s, err := a.store.Load(); err == nil {
			st, stOK = s, true
		}
	}

	bc, connErr := a.client()
	var health backend.HealthStatus
	if connErr == nil {
		health, connErr = bc.Health(ctx)
	}
	a.emitUpdate(func() {
		if cfgErr == nil {
			a.clearConfigLoadError()
			a.applyConfig(cfg)
		} else {
			a.setConfigLoadError(cfgErr)
		}
		if stOK {
			a.triageState = st
			a.barSummary = triage.ComputeBarSummary(st)
			a.onTriageStateChanged(ctx)
		}
		if connErr != nil {
			a.engineReady = false
			a.lastError = a.errText(connErr)
			return
		}
		if v := strings.TrimSpace(health.Version); v != "" {
			a.appVersion = v
		}
		a.engineReady = health.Connected
		a.readOnly = health.ReadOnly
		a.lastError = ""
	})
	if connErr != nil {
		a.emitUpdate(func() { a.finishRefresh(ctx) })
		return
	}
	if !health.Connected {
		a.emitUpdate(func() {
			a.lastSync = clockNow()
			a.finishRefresh(ctx)
		})
		return
	}

	type result struct {
		accounts       []backend.Account
		folders        []backend.Folder
		calendars      []backend.Calendar
		events         []backend.CalendarEvent
		rules          []triage.NativeFilter
		focusMessages  []backend.MessageHeader
		focusTotal     int
		hasFocusCounts bool
		snoozedCount   int
		hasSnoozedCnt  bool
		waitingReplies []backend.MessageHeader
		hasWaiting     bool
		wokenCount     int
		errs           [7]error
	}
	var res result
	done := make(chan struct{}, 7)
	load := func(i int, fn func(c context.Context) error) {
		go func() {
			defer func() {
				safe.Recover("ui.refresh.load")
				done <- struct{}{}
			}()
			c, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			res.errs[i] = fn(c)
		}()
	}
	msgDone := make(chan struct{}, 1)
	go func() {
		defer func() {
			safe.Recover("ui.refresh.messages")
			msgDone <- struct{}{}
		}()
		a.loadMessagesBackground(ctx, bc, snap.msgLoad)
	}()

	load(0, func(c context.Context) (err error) {
		res.accounts, err = bc.Accounts(c)
		if err == nil {
			// Publish the accounts right away: the other loads (events, snooze, waiting
			// replies, …) can take seconds, and until the accounts are known the main view
			// can only show a loading state.
			accs := res.accounts
			a.emitUpdate(func() { a.applyLoadedAccounts(accs) })
		}
		return
	})
	load(1, func(c context.Context) (err error) {
		res.folders, err = bc.Folders(c, snap.account)
		folders, ferr := res.folders, err
		// Right away as well: on the phone the folders are most of the home screen.
		a.emitUpdate(func() {
			if ferr == nil && folders != nil && a.selectedAccount == snap.account {
				a.folders = folders
			}
			a.foldersLoaded = true // failed too: the warning tells, placeholders would not
		})
		return
	})
	load(2, func(c context.Context) (err error) { res.calendars, err = bc.Calendars(c); return })
	load(3, func(c context.Context) error {
		start := snap.calStart.Format(time.RFC3339)
		end := snap.calEnd.Format(time.RFC3339)
		r, err := bc.CalendarEvents(c, start, end, nil, 500)
		if err == nil {
			res.events = r.Events
			if res.events == nil {
				res.events = []backend.CalendarEvent{}
			}
		}
		return err
	})
	load(4, func(c context.Context) error {
		fl, err := bc.FiltersList(c, "")
		if err == nil {
			res.rules = fl.Filters
		}
		return err
	})
	load(5, func(c context.Context) error {
		if snap.msgLoad.navID == "focus" && snap.msgLoad.filter.Query == "" {
			return nil
		}
		page, err := bc.Messages(c, backend.MessagesFilter{
			AccountID:       snap.account,
			UnreadOrFlagged: true,
			ExcludeSnoozed:  true,
			ExcludeMuted:    true,
			Days:            14,
			Limit:           100,
		})
		if err == nil {
			res.focusMessages = page.Messages
			res.focusTotal = max(page.Total, len(page.Messages))
			res.hasFocusCounts = true
		}
		return err
	})
	load(6, func(c context.Context) error {
		if !health.ReadOnly {
			if woken, werr := bc.WakeExpiredSnoozed(c); werr == nil {
				res.wokenCount = len(woken)
			}
		}
		if cnt, cerr := bc.CountSnoozed(c, snap.account); cerr == nil {
			res.snoozedCount = cnt
			res.hasSnoozedCnt = true
		}
		if wList, werr := bc.ListWaitingReplyMessages(c, snap.account); werr == nil {
			res.waitingReplies = wList
			res.hasWaiting = true
		}
		return nil
	})
	for i := 0; i < 7; i++ {
		<-done
	}

	a.emitUpdate(func() {
		if a.selectedAccount == snap.account {
			if res.hasSnoozedCnt {
				a.snoozedCount = res.snoozedCount
			}
			if res.hasWaiting {
				a.waitingReplies = res.waitingReplies
				wm := make(map[string]bool, len(res.waitingReplies))
				for _, w := range res.waitingReplies {
					wm[w.ID] = true
				}
				a.waitingReplyIDs = wm
			}
		}
		if res.wokenCount > 0 {
			a.toast(a.trf("%d zurückgestellte Mail(s) wieder im Fokus", "%d snoozed email(s) back in Focus", res.wokenCount), "info")
		}
		if res.errs[0] == nil {
			a.applyLoadedAccounts(res.accounts)
		}
		if res.errs[1] == nil && res.folders != nil {
			a.folders = res.folders
		}
		if res.errs[4] == nil && res.rules != nil {
			a.direct.rules = res.rules
		}
		if res.hasFocusCounts && !a.focusListed() {
			unread := 0
			for _, m := range res.focusMessages {
				if m.Unread && !a.isQuietAccount(m.AccountID) {
					unread++
				}
			}
			a.focusUnread = unread
			a.focusTotal = res.focusTotal
		}
		if res.errs[2] == nil && res.calendars != nil {
			a.calendars = res.calendars
			var calLabels []string
			calMap := make(map[string]string)
			for _, cal := range res.calendars {
				if cal.ReadOnly {
					continue
				}
				calLabels = append(calLabels, cal.Name)
				calMap[cal.Name] = cal.ID
			}
			a.eventCalLabels = calLabels
			a.eventCalByLabel = calMap
			if _, ok := calMap[a.eventCalendar]; !ok {
				a.eventCalendar = ""
			}
			if a.eventCalendar == "" && len(calLabels) > 0 {
				a.eventCalendar = calLabels[0]
			}
		}
		if res.errs[3] == nil && res.events != nil {
			a.events = res.events
			a.calLoadedStart = snap.calStart
			a.calLoadedEnd = snap.calEnd
		}
		var warn []string
		for i, label := range [][2]string{{"Konten", "Accounts"}, {"Ordner", "Folders"}, {"Kalender", "Calendars"}, {"Termine", "Events"}} {
			if res.errs[i] != nil {
				warn = append(warn, a.tr(label[0], label[1])+": "+a.errText(res.errs[i]))
			}
		}
		w := strings.Join(warn, " · ")
		if w != "" && w != a.lastLoadWarning {
			a.toast(a.tr("Teilweise geladen — ", "Partially loaded — ")+w, "warning")
		}
		a.lastLoadWarning = w
		if res.wokenCount > 0 {
			a.startMessageLoad(ctx)
		}
	})

	<-msgDone
	a.emitUpdate(func() {
		a.startModelLoad(ctx)
		a.lastSync = clockNow()
		a.finishRefresh(ctx)
	})
}

// refreshFoldersBackground reloads sidebar folder metadata (including unread badges).
func (a *App) refreshFoldersBackground(ctx context.Context) {
	bc, err := a.client()
	if err != nil {
		return
	}
	acc := a.selectedAccount
	wantFocusCount := !a.focusListed()
	go func() {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		folders, err := bc.Folders(c, acc)
		var focusMsgs []backend.MessageHeader
		var focusTot int
		hasFocus := false
		if wantFocusCount {
			if page, ferr := bc.Messages(c, backend.MessagesFilter{
				AccountID:       acc,
				UnreadOrFlagged: true,
				ExcludeSnoozed:  true,
				ExcludeMuted:    true,
				Days:            14,
				Limit:           100,
			}); ferr == nil {
				focusMsgs = page.Messages
				focusTot = max(page.Total, len(page.Messages))
				hasFocus = true
			}
		}
		if err != nil && !hasFocus {
			return
		}
		a.emitUpdate(func() {
			if a.selectedAccount == acc {
				if err == nil && folders != nil {
					a.folders = folders
				}
				if hasFocus && !a.focusListed() {
					focusUnread := 0
					for _, m := range focusMsgs {
						if m.Unread && !a.isQuietAccount(m.AccountID) {
							focusUnread++
						}
					}
					a.focusUnread = focusUnread
					a.focusTotal = focusTot
					a.notifyTray()
				}
			}
		})
	}()
}
