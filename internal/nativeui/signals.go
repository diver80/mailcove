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
	rev        *ui.Signal[uint64]
	batchDepth int
	batchDirty bool
	strSigs    map[*string]*ui.Signal[string]
	boolSigs   map[*bool]*ui.Signal[bool]
	intSigs    map[*int]*ui.Signal[int]
	f32Sigs    map[*float32]*ui.Signal[float32]
	timeSigs   map[*time.Time]*ui.Signal[time.Time]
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
		a.sigs.rev.Set(a.sigs.rev.Peek() + 1)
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

// textInput binds a MyGo 1.0 TextInput to a persistent App string field without triggering a
// full Dynamic rebuild on every keystroke.
func (a *App) textInput(ptr *string, onChange ...func(string)) *ui.TextInputElement {
	sig := a.strSig(ptr)
	el := ui.TextInput(sig)
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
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
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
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
	el.OnChange(func() {
		v := sig.Peek()
		*ptr = v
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

// boxSize returns a combined Width+Height style attribute for fixed-size icons and boxes.
func boxSize(w, h float32) s.Attr {
	return s.Of(s.Width(w), s.Height(h))
}
