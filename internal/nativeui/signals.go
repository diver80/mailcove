package nativeui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// uiSignalsState bridges App's UI-thread struct fields into MyGo 1.0 reactive signals.
// Bound inputs update their backing signal (and copy into the struct field on change) without
// bumping rev, so typing never tears down focused inputs; structural state transitions and
// emitUpdate callbacks call notifyUI() to re-render Dynamic panes.
type uiSignalsState struct {
	rev           *ui.Signal[uint64]
	batchDepth    int
	batchDirty    bool
	rebuilding    bool
	focusRestored bool
	focusedPtr    *string
	focusedCtx    *ui.Context
	focusedSelA   int
	focusedSelB   int
	focusedSelOK  bool
	textFocused   map[*ui.Context]*ui.Signal[bool]
	textFocusBind map[*ui.Context]*ui.Signal[int]
	escapeBlurred map[*ui.Context]bool
	textFocusSeq  int
	strSigs       map[*string]*ui.Signal[string]
	boolSigs      map[*bool]*ui.Signal[bool]
	intSigs       map[*int]*ui.Signal[int]
	f32Sigs       map[*float32]*ui.Signal[float32]
	timeSigs      map[*time.Time]*ui.Signal[time.Time]
	scrolls       map[string]*ui.ScrollState
}

func (a *App) revSignal() *ui.Signal[uint64] {
	if a.sigs.rev == nil {
		a.sigs.rev = ui.NewSignal(uint64(0))
	}
	return a.sigs.rev
}

func (a *App) syncSignals() {
	for ptr, sig := range a.sigs.strSigs {
		if ptr != nil && sig != nil && sig.Peek() != *ptr {
			sig.Set(*ptr)
		}
	}
	for ptr, sig := range a.sigs.boolSigs {
		if ptr != nil && sig != nil && sig.Peek() != *ptr {
			sig.Set(*ptr)
		}
	}
	for ptr, sig := range a.sigs.intSigs {
		if ptr != nil && sig != nil && sig.Peek() != *ptr {
			sig.Set(*ptr)
		}
	}
	for ptr, sig := range a.sigs.f32Sigs {
		if ptr != nil && sig != nil && sig.Peek() != *ptr {
			sig.Set(*ptr)
		}
	}
	for ptr, sig := range a.sigs.timeSigs {
		if ptr != nil && sig != nil && !sig.Peek().Equal(*ptr) {
			sig.Set(*ptr)
		}
	}
}

// batchUI coalesces nested notifyUI calls within fn into a single view revision bump.
func (a *App) batchUI(fn func()) {
	a.sigs.batchDepth++
	defer func() {
		a.sigs.batchDepth--
		if a.sigs.batchDepth == 0 && a.sigs.batchDirty {
			a.sigs.batchDirty = false
			a.notifyUI()
		}
	}()
	fn()
}

// notifyUI synchronizes any programmatically mutated backing fields into their bound signals
// and increments the view revision so Dynamic sections reflect the new state.
func (a *App) notifyUI() {
	if a.sigs.batchDepth > 0 {
		a.sigs.batchDirty = true
		return
	}
	a.syncSignals()
	if a.sigs.rev != nil {
		if len(a.sigs.escapeBlurred) > 0 {
			clear(a.sigs.escapeBlurred)
		}
		if a.focusSearch || a.focusChat || a.moveFocus || a.focusComposeAI {
			a.sigs.focusedPtr = nil
			a.sigs.focusedCtx = nil
			a.sigs.focusedSelOK = false
		}
		prevFocus := a.sigs.focusedPtr
		prevCtx := a.sigs.focusedCtx
		a.snapshotListAnchors()
		a.sigs.rebuilding = true
		a.sigs.focusRestored = false
		a.sigs.rev.Set(a.sigs.rev.Peek() + 1)
		a.sigs.rebuilding = false
		if prevFocus != nil && !a.sigs.focusRestored {
			a.sigs.focusedPtr = nil
			a.sigs.focusedCtx = nil
			a.sigs.focusedSelOK = false
			if prevCtx != nil {
				a.textFocusedSig(prevCtx).Set(false)
			}
		}
	}
}

func (a *App) textFocusedSig(c *ui.Context) *ui.Signal[bool] {
	if a.sigs.textFocused == nil {
		a.sigs.textFocused = make(map[*ui.Context]*ui.Signal[bool])
	}
	sig := a.sigs.textFocused[c]
	if sig == nil {
		sig = ui.NewSignal(false)
		a.sigs.textFocused[c] = sig
	}
	return sig
}

func (a *App) snapshotListAnchors() {
	a.mailList.anchor.snapshot(&a.mailList.scroll)
	a.widgets.phoneListAnchor.snapshot(&a.widgets.phoneListScroll)
	a.widgets.contactsListAnchor.snapshot(&a.widgets.contactsListScroll)
}

func (a *App) scrollState(key string) *ui.ScrollState {
	if a.sigs.scrolls == nil {
		a.sigs.scrolls = make(map[string]*ui.ScrollState)
	}
	st := a.sigs.scrolls[key]
	if st == nil {
		st = ui.NewScrollState()
		a.sigs.scrolls[key] = st
	}
	return st
}

func (a *App) resetScroll(key string) {
	if a.sigs.scrolls != nil {
		delete(a.sigs.scrolls, key)
	}
}

// listScrollAnchor preserves a virtual ui.List's top visible item by key across DynamicOn rebuilds.
// Without it, TrackScroll restores the integer row index, so removing a row above the viewport
// shifts remaining rows upward and pushes the previous top visible item off-screen.
type listScrollAnchor struct {
	visible     func() (int, int, bool)
	lastIDs     []string
	snapID      string
	snapFirst   int
	snapLast    int
	snapHadOff  bool
	snapped     bool
	hasPending  bool
	pendingIdx  int
	pendingAlgn s.Alignment
}

func (a *listScrollAnchor) snapshot(scroll **ui.ScrollState) {
	if a.visible == nil || scroll == nil || *scroll == nil || len(a.lastIDs) == 0 {
		a.snapped = false
		return
	}
	first, last, ok := a.visible()
	if !ok {
		a.snapped = false
		return
	}
	if first < 0 {
		first = 0
	}
	if first >= len(a.lastIDs) {
		first = len(a.lastIDs) - 1
	}
	a.snapID = a.lastIDs[first]
	a.snapFirst = first
	a.snapLast = last
	a.snapHadOff = (*scroll).Y() > 0 || first > 0
	a.snapped = true
}

func (a *listScrollAnchor) reset(scroll **ui.ScrollState) {
	a.visible = nil
	a.lastIDs = nil
	a.snapID = ""
	a.snapFirst = 0
	a.snapLast = 0
	a.snapHadOff = false
	a.snapped = false
	a.hasPending = false
	a.pendingIdx = -1
	if scroll != nil {
		*scroll = ui.NewScrollState()
	}
}

func (a *listScrollAnchor) requestScrollTo(idx int, align s.Alignment) {
	if idx < 0 {
		return
	}
	a.hasPending = true
	a.pendingIdx = idx
	a.pendingAlgn = align
}

func (a *listScrollAnchor) bind(scroll **ui.ScrollState, el ui.Element, valid func() bool, visible func() (int, int), scrollTo func(int, s.Alignment, ...ui.Animation), ids []string) {
	handled := false
	if a.hasPending {
		idx, align := a.pendingIdx, a.pendingAlgn
		a.hasPending = false
		a.pendingIdx = -1
		if idx >= 0 && idx < len(ids) {
			alreadyVisible := a.snapped && idx >= a.snapFirst && idx < a.snapLast &&
				a.snapFirst >= 0 && a.snapFirst < len(ids) && ids[a.snapFirst] == a.snapID
			if !alreadyVisible {
				*scroll = ui.NewScrollState()
				el.TrackScroll(*scroll)
				scrollTo(idx, align)
				handled = true
			}
		}
	}
	if !handled {
		if a.snapped && a.snapHadOff && len(ids) > 0 {
			newIdx := -1
			for i, id := range ids {
				if id == a.snapID {
					newIdx = i
					break
				}
			}
			switch {
			case newIdx == a.snapFirst:
				// Same top row at same index: preserve exact pixel scroll offset.
				el.TrackScroll(ensureScroll(scroll))
			case newIdx >= 0:
				// Top visible item shifted (rows added/removed above viewport): keep it at top.
				*scroll = ui.NewScrollState()
				el.TrackScroll(*scroll)
				if newIdx > 0 {
					scrollTo(newIdx, s.Start)
				}
			default:
				// Previous top item itself was removed: land cleanly on the first surviving
				// successor (or predecessor) with zero stale sub-row offset.
				idIdx := make(map[string]int, len(ids))
				for i, id := range ids {
					idIdx[id] = i
				}
				target := -1
				for i := a.snapFirst + 1; i < len(a.lastIDs); i++ {
					if idx, ok := idIdx[a.lastIDs[i]]; ok {
						target = idx
						break
					}
				}
				if target < 0 {
					for i := min(a.snapFirst-1, len(a.lastIDs)-1); i >= 0; i-- {
						if idx, ok := idIdx[a.lastIDs[i]]; ok {
							target = idx
							break
						}
					}
				}
				*scroll = ui.NewScrollState()
				el.TrackScroll(*scroll)
				if target > 0 {
					scrollTo(target, s.Start)
				}
			}
		} else {
			el.TrackScroll(ensureScroll(scroll))
		}
	}
	a.snapped = false
	a.lastIDs = ids
	a.visible = func() (int, int, bool) {
		if !valid() {
			return 0, 0, false
		}
		first, last := visible()
		return first, last, true
	}
}

// NotifyUI triggers a reactive UI refresh after mutating App state directly (primarily for tests).
func (a *App) NotifyUI() {
	a.notifyUI()
}

func (a *App) strSig(ptr *string) *ui.Signal[string] {
	if a.sigs.strSigs == nil {
		a.sigs.strSigs = make(map[*string]*ui.Signal[string])
	}
	if sig, ok := a.sigs.strSigs[ptr]; ok {
		return sig
	}
	sig := ui.NewSignal(*ptr)
	a.sigs.strSigs[ptr] = sig
	return sig
}

func (a *App) boolSig(ptr *bool) *ui.Signal[bool] {
	if a.sigs.boolSigs == nil {
		a.sigs.boolSigs = make(map[*bool]*ui.Signal[bool])
	}
	if sig, ok := a.sigs.boolSigs[ptr]; ok {
		return sig
	}
	sig := ui.NewSignal(*ptr)
	a.sigs.boolSigs[ptr] = sig
	return sig
}

func (a *App) intSig(ptr *int) *ui.Signal[int] {
	if a.sigs.intSigs == nil {
		a.sigs.intSigs = make(map[*int]*ui.Signal[int])
	}
	if sig, ok := a.sigs.intSigs[ptr]; ok {
		return sig
	}
	sig := ui.NewSignal(*ptr)
	a.sigs.intSigs[ptr] = sig
	return sig
}

// segmented binds a MyGo 1.0 Segmented control to a persistent App int field.
func (a *App) segmented(ptr *int, labels ...string) *ui.ChoiceElement {
	sig := a.intSig(ptr)
	el := ui.Segmented(sig, labels...)
	el.OnChange(func() {
		*ptr = sig.Peek()
		a.notifyUI()
	})
	return el
}

func (a *App) f32Sig(ptr *float32) *ui.Signal[float32] {
	if a.sigs.f32Sigs == nil {
		a.sigs.f32Sigs = make(map[*float32]*ui.Signal[float32])
	}
	if sig, ok := a.sigs.f32Sigs[ptr]; ok {
		return sig
	}
	sig := ui.NewSignal(*ptr)
	a.sigs.f32Sigs[ptr] = sig
	return sig
}

func (a *App) timeSig(ptr *time.Time) *ui.Signal[time.Time] {
	if a.sigs.timeSigs == nil {
		a.sigs.timeSigs = make(map[*time.Time]*ui.Signal[time.Time])
	}
	if sig, ok := a.sigs.timeSigs[ptr]; ok {
		return sig
	}
	sig := ui.NewSignal(*ptr)
	a.sigs.timeSigs[ptr] = sig
	return sig
}

// switchToggle binds a MyGo 1.0 Switch to a persistent App bool field.
func (a *App) switchToggle(ptr *bool, label string, onChange ...func(bool)) ui.Element {
	sig := a.boolSig(ptr)
	el := ui.Switch(sig, label)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
		a.notifyUI()
	})
	return el
}

// dateInput binds a MyGo 1.0 DateInput to a persistent App time.Time field.
func (a *App) dateInput(ptr *time.Time, onChange ...func(time.Time)) ui.Element {
	sig := a.timeSig(ptr)
	el := ui.DateInput(sig)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
		a.notifyUI()
	})
	return el
}

// timeInput binds a MyGo 1.0 TimeInput to a persistent App time.Time field.
func (a *App) timeInput(ptr *time.Time, onChange ...func(time.Time)) ui.Element {
	sig := a.timeSig(ptr)
	el := ui.TimeInput(sig)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
		a.notifyUI()
	})
	return el
}

// textFocusBindSig is the window's FocusBind signal of its text fields: each field binds its own
// number, and setting zero takes the focus from whichever of them has it.
func (a *App) textFocusBindSig(c *ui.Context) *ui.Signal[int] {
	if a.sigs.textFocusBind == nil {
		a.sigs.textFocusBind = make(map[*ui.Context]*ui.Signal[int])
	}
	sig := a.sigs.textFocusBind[c]
	if sig == nil {
		sig = ui.NewSignal(0)
		a.sigs.textFocusBind[c] = sig
	}
	return sig
}

// cleanupContext releases per-window focus tracking maps when a window context is disposed.
func (a *App) cleanupContext(c *ui.Context) {
	if c == nil {
		return
	}
	delete(a.sigs.textFocused, c)
	delete(a.sigs.textFocusBind, c)
	delete(a.sigs.escapeBlurred, c)
	if a.sigs.focusedCtx == c {
		a.sigs.focusedCtx = nil
		a.sigs.focusedPtr = nil
		a.sigs.focusedSelOK = false
	}
}

// trackWindowContext drops a window's entries in the per-context focus maps once the window is
// gone (its view disposed), so opening and closing Compose and Event windows leaks nothing. Call
// it at the top of the window's view. The cleanup changes no state on screen: no rebuild.
func (a *App) trackWindowContext(c *ui.Context) {
	if c == nil {
		return
	}
	ui.OnCleanup(a.contextCleanup(c))
}

func (a *App) contextCleanup(c *ui.Context) func() {
	return func() { a.cleanupContext(c) }
}

func (a *App) markEscapeBlurred(c *ui.Context) {
	if c == nil {
		return
	}
	if a.sigs.escapeBlurred == nil {
		a.sigs.escapeBlurred = make(map[*ui.Context]bool)
	}
	a.sigs.escapeBlurred[c] = true
}

func (a *App) hasEscapeBlurred(c *ui.Context) bool {
	return c != nil && a.sigs.escapeBlurred != nil && a.sigs.escapeBlurred[c]
}

func (a *App) consumeEscapeBlurred(c *ui.Context) bool {
	if !a.hasEscapeBlurred(c) {
		return false
	}
	delete(a.sigs.escapeBlurred, c)
	return true
}

// blurTextFocus releases focus from any focused text input in c so single-key shortcuts resume
// immediately (e.g. after submitting search or sending a quick reply).
func (a *App) blurTextFocus(c *ui.Context) {
	if c == nil {
		return
	}
	a.sigs.focusedPtr = nil
	a.sigs.focusedCtx = nil
	a.sigs.focusedSelOK = false
	a.textFocusBindSig(c).Set(0)
	a.textFocusedSig(c).Set(false)
}

// escapeLeavesText makes Escape let go of a text field, as MyGo did before 1.0.0-beta.13 (which
// keeps the focus where it is, as a browser): the single-key shortcuts only come back once no
// field has the focus. keep reports an Escape the field itself takes instead (a search field
// clearing its text first). The key goes on to the field and its parents either way, so dialogs
// and layers still close on it, while markEscapeBlurred prevents the main window's list Escape
// shortcut from also firing on the same keypress.
func (a *App) escapeLeavesText(el ui.Element, ctx *ui.Context, keep func() bool) {
	sig := a.textFocusBindSig(ctx)
	a.sigs.textFocusSeq++
	id := a.sigs.textFocusSeq
	el.FocusBind(sig, id)
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 && sig.Peek() == id && (keep == nil || !keep()) {
			a.markEscapeBlurred(ctx)
			sig.Set(0)
		}
		return false
	})
}

func (a *App) bindTextFocus(el ui.Element, ptr *string, getSel func() (int, int), setSel func(int, int), extraFocus func(bool)) {
	a.bindTextFocusKeep(el, ptr, getSel, setSel, extraFocus, nil)
}

func (a *App) bindTextFocusKeep(el ui.Element, ptr *string, getSel func() (int, int), setSel func(int, int), extraFocus func(bool), keepEscape func() bool) {
	ctx := ui.Current()
	a.escapeLeavesText(el, ctx, keepEscape)
	el.OnFocus(func(focused bool) {
		if focused {
			delete(a.sigs.escapeBlurred, ctx)
			a.sigs.focusedPtr = ptr
			a.sigs.focusedCtx = ctx
			a.sigs.focusedSelA, a.sigs.focusedSelB = getSel()
			a.sigs.focusedSelOK = true
			a.textFocusedSig(ctx).Set(true)
		} else if !a.sigs.rebuilding && a.sigs.focusedPtr == ptr {
			a.sigs.focusedPtr = nil
			a.sigs.focusedCtx = nil
			a.sigs.focusedSelOK = false
			a.textFocusedSig(ctx).Set(false)
		}
		if extraFocus != nil {
			extraFocus(focused)
		}
	})
	if a.sigs.rebuilding && a.sigs.focusedPtr == ptr {
		a.sigs.focusRestored = true
		el.AutoFocus(ui.FocusOptions{PreventScroll: true})
		if a.sigs.focusedSelOK {
			setSel(a.sigs.focusedSelA, a.sigs.focusedSelB)
		}
	}
}

// textInput binds a MyGo 1.0 TextInput to a persistent App string field without triggering a
// full Dynamic rebuild on every keystroke.
func (a *App) textInput(ptr *string, onChange ...func(string)) *ui.TextInputElement {
	sig := a.strSig(ptr)
	el := ui.TextInput(sig)
	a.bindTextFocus(el.Element, ptr, el.TextSelection, func(start, end int) { el.SetTextSelection(start, end) }, nil)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		if a.sigs.focusedPtr == ptr {
			a.sigs.focusedSelA, a.sigs.focusedSelB = el.TextSelection()
			a.sigs.focusedSelOK = true
		}
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
	})
	return el
}

// searchField binds a MyGo 1.0 SearchField to a persistent App string field.
func (a *App) searchField(ptr *string, onChange ...func(string)) *ui.TextInputElement {
	sig := a.strSig(ptr)
	el := ui.SearchField(sig)
	a.bindTextFocusKeep(el.Element, ptr, el.TextSelection, func(start, end int) { el.SetTextSelection(start, end) }, nil,
		func() bool { return sig.Peek() != "" })
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		if a.sigs.focusedPtr == ptr {
			a.sigs.focusedSelA, a.sigs.focusedSelB = el.TextSelection()
			a.sigs.focusedSelOK = true
		}
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
	})
	return el
}

// textArea binds a MyGo 1.0 TextArea to a persistent App string field.
func (a *App) textArea(ptr *string, onChange ...func(string)) *ui.TextAreaElement {
	sig := a.strSig(ptr)
	el := ui.TextArea(sig)
	a.bindTextFocus(el.Element, ptr, el.TextSelection, func(start, end int) { el.SetTextSelection(start, end) }, nil)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		if a.sigs.focusedPtr == ptr {
			a.sigs.focusedSelA, a.sigs.focusedSelB = el.TextSelection()
			a.sigs.focusedSelOK = true
		}
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
	})
	return el
}

// checkbox binds a MyGo 1.0 Checkbox to a persistent App bool field and refreshes the UI on toggle.
func (a *App) checkbox(ptr *bool, label string, onChange ...func(bool)) ui.Element {
	sig := a.boolSig(ptr)
	el := ui.Checkbox(sig, label)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
		a.notifyUI()
	})
	return el
}

// selectBox binds a MyGo 1.0 Select to a persistent App string field and refreshes the UI on change.
func (a *App) selectBox(ptr *string, options []string, onChange ...func(string)) ui.Element {
	sig := a.strSig(ptr)
	el := ui.Select(sig, options)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
		for _, fn := range onChange {
			if fn != nil {
				fn(v)
			}
		}
		a.notifyUI()
	})
	return el
}

// selectValue binds a MyGo 1.0 Select to an ephemeral/computed value (not stored directly at a
// fixed pointer address) and notifies the caller when the user picks a new option.
func (a *App) selectValue(current string, options []string, onChange func(string)) ui.Element {
	sig := ui.NewSignal(current)
	el := ui.Select(sig, options)
	el.OnChange(func() {
		v := sig.Peek()
		if onChange != nil {
			onChange(v)
		}
		a.notifyUI()
	})
	return el
}

// watchChange runs fn whenever sig changes AFTER the initial mount (ignoring Watch's initial call).
func watchChange[T comparable](sig *ui.Signal[T], fn func(v T)) {
	first := true
	ui.Watch(sig.Get, func(v, _ T) {
		if first {
			first = false
			return
		}
		fn(v)
	})
}

// watchedBoolSig returns a persistent bool signal that mirrors user-driven changes back to *ptr.
func (a *App) watchedBoolSig(ptr *bool, notify bool) *ui.Signal[bool] {
	sig := a.boolSig(ptr)
	watchChange(sig, func(v bool) {
		if *ptr != v {
			*ptr = v
			if notify {
				a.notifyUI()
			}
		}
	})
	return sig
}

// splitSig returns a persistent float32 signal for ui.Split/SplitPercent that mirrors user drags back to *ptr.
func (a *App) splitSig(ptr *float32) *ui.Signal[float32] {
	sig := a.f32Sig(ptr)
	watchChange(sig, func(v float32) {
		*ptr = v
	})
	return sig
}

// popover attaches a MyGo 1.0 Popover to anchor backed by a persistent *bool field.
func (a *App) popover(anchor ui.Element, open *bool, fn func(panel ui.Element), place ...ui.Placement) {
	sig := a.watchedBoolSig(open, true)
	ui.Popover(anchor, sig, fn, place...)
}

// ensureScroll lazily allocates a MyGo 1.0 ScrollState so zero-valued widget structs stay safe.
func ensureScroll(p **ui.ScrollState) *ui.ScrollState {
	if *p == nil {
		*p = ui.NewScrollState()
	}
	return *p
}

// currentTheme reads the window's active theme untracked inside DynamicOn view builders (theme
// switches trigger notifyUI, so views re-run automatically without subscribing the outer owner).
func currentTheme(c *ui.Context) *ui.Theme {
	return ui.Untrack(func() *ui.Theme { return c.Theme() })
}

// boxSize returns a combined Width+Height style attribute for fixed-size icons and boxes.
func boxSize(w, h float32) s.Attr {
	return s.Of(s.Width(w), s.Height(h))
}
