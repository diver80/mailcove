package nativeui

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/mailengine"
)

// composeSuggestDebounce coalesces fast typing so the contact lookup runs once the user pauses.
const composeSuggestDebounce = 120 * time.Millisecond

// composeSuggestState drives the To/CC/BCC autocomplete. Lookups run off the UI thread and
// bump per-field revision signals, so new suggestions re-render only the chip row and never
// rebuild (and unfocus) the recipient input the user is typing in.
type composeSuggestState struct {
	seq    map[string]uint64
	revs   map[string]*ui.Signal[uint64]
	inputs map[string]*ui.TextInputElement
	// cursor is the suggestion ↑/↓ highlight per field; Enter takes it.
	cursor map[string]int
}

// composeSuggestCursor is the highlighted suggestion of field, within its list.
func (a *App) composeSuggestCursor(field string) int {
	n := len(a.composeSuggestFieldPtrs(field).list())
	c := a.composeSuggest.cursor[field]
	if c >= n {
		c = n - 1
	}
	return max(c, 0)
}

// moveComposeSuggestCursor moves field's highlight by delta and reports whether there was a list
// to move in.
func (a *App) moveComposeSuggestCursor(field string, delta int) bool {
	n := len(a.composeSuggestFieldPtrs(field).list())
	if n == 0 {
		return false
	}
	if a.composeSuggest.cursor == nil {
		a.composeSuggest.cursor = make(map[string]int)
	}
	a.composeSuggest.cursor[field] = min(max(a.composeSuggestCursor(field)+delta, 0), n-1)
	rev := a.composeSuggestRev(field)
	rev.Set(rev.Peek() + 1)
	return true
}

// composeSuggestRev is bumped whenever field's suggestion list changes.
func (a *App) composeSuggestRev(field string) *ui.Signal[uint64] {
	if a.composeSuggest.revs == nil {
		a.composeSuggest.revs = make(map[string]*ui.Signal[uint64])
	}
	sig := a.composeSuggest.revs[field]
	if sig == nil {
		sig = ui.NewSignal(uint64(0))
		a.composeSuggest.revs[field] = sig
	}
	return sig
}

type composeSuggestPtrs struct {
	listPtr  *[]mailengine.RecipientSuggestion
	lastPtr  *string
	valuePtr *string
}

func (p composeSuggestPtrs) list() []mailengine.RecipientSuggestion {
	if p.listPtr == nil {
		return nil
	}
	return *p.listPtr
}

func (a *App) composeSuggestFieldPtrs(field string) composeSuggestPtrs {
	switch field {
	case "event":
		return composeSuggestPtrs{&a.eventAttSuggest, &a.eventAttLastQuery, &a.eventAttendees}
	case "cc":
		return composeSuggestPtrs{&a.composeSuggestCC, &a.composeLastCCQuery, &a.composeCC}
	case "bcc":
		return composeSuggestPtrs{&a.composeSuggestBCC, &a.composeLastBCCQuery, &a.composeBCC}
	default:
		return composeSuggestPtrs{&a.composeSuggestTo, &a.composeLastToQuery, &a.composeTo}
	}
}

func (a *App) bumpComposeSuggestSeq(field string) uint64 {
	if a.composeSuggest.seq == nil {
		a.composeSuggest.seq = make(map[string]uint64)
	}
	a.composeSuggest.seq[field]++
	return a.composeSuggest.seq[field]
}

func (a *App) setComposeSuggestions(field string, list []mailengine.RecipientSuggestion) {
	p := a.composeSuggestFieldPtrs(field)
	if len(*p.listPtr) == 0 && len(list) == 0 {
		*p.listPtr = nil
		return
	}
	*p.listPtr = list
	delete(a.composeSuggest.cursor, field)
	rev := a.composeSuggestRev(field)
	rev.Set(rev.Peek() + 1)
}

// resetSuggestField clears one field's suggestions and drops its in-flight lookup.
func (a *App) resetSuggestField(field string) {
	a.bumpComposeSuggestSeq(field)
	*a.composeSuggestFieldPtrs(field).lastPtr = ""
	a.setComposeSuggestions(field, nil)
}

// resetComposeSuggestions clears all fields and drops in-flight lookups (new compose session).
func (a *App) resetComposeSuggestions() {
	for _, f := range []string{"to", "cc", "bcc"} {
		a.resetSuggestField(f)
	}
}

// refreshComposeSuggestions schedules a debounced, off-thread lookup for the last recipient
// token of field. It never blocks the UI thread and never triggers a full view rebuild.
func (a *App) refreshComposeSuggestions(field, raw string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	p := a.composeSuggestFieldPtrs(field)
	tok := lastRecipientToken(raw)
	if tok == *p.lastPtr {
		return
	}
	*p.lastPtr = tok
	seq := a.bumpComposeSuggestSeq(field)
	if len(tok) < 2 {
		a.setComposeSuggestions(field, nil)
		return
	}
	current := func() bool { return a.composeSuggest.seq[field] == seq }
	go func() {
		time.Sleep(composeSuggestDebounce)
		a.postUI(func() {
			if !current() {
				return // superseded by a newer keystroke
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				res := dc.SuggestRecipients(ctx, tok, 5)
				a.postUI(func() {
					if current() {
						a.setComposeSuggestions(field, res)
					}
				})
			}()
		})
	}()
}

// applyComposeSuggestion completes the last recipient token and returns keyboard focus to the
// input with the caret at the end, so the user can keep typing the next address.
func (a *App) applyComposeSuggestion(field string, s mailengine.RecipientSuggestion) {
	p := a.composeSuggestFieldPtrs(field)
	*p.valuePtr = replaceLastRecipient(*p.valuePtr, formatEmailAddress(s.DisplayName, s.Email))
	*p.lastPtr = ""
	a.bumpComposeSuggestSeq(field)
	a.setComposeSuggestions(field, nil)

	n := utf8.RuneCountInString(*p.valuePtr)
	a.sigs.focusedPtr = p.valuePtr
	a.sigs.focusedCtx = nil
	a.sigs.focusedSelA, a.sigs.focusedSelB = n, n
	a.sigs.focusedSelOK = true
	a.notifyUI()
	// A click on a chip moved the focus to the chip; hand it back to the input explicitly.
	if el := a.composeSuggest.inputs[field]; el != nil {
		el.Focus(ui.FocusOptions{PreventScroll: true})
		el.SetTextSelection(n, n)
	}
}

// acceptFirstComposeSuggestion handles Enter in a recipient input: it takes the highlighted
// suggestion (the first one unless ↑/↓ moved the highlight).
func (a *App) acceptFirstComposeSuggestion(field string) bool {
	list := a.composeSuggestFieldPtrs(field).list()
	if len(list) == 0 {
		return false
	}
	a.applyComposeSuggestion(field, list[a.composeSuggestCursor(field)])
	return true
}

// composeRecipientInput renders a To/CC/BCC input wired to the async autocomplete.
func (a *App) composeRecipientInput(field string, placeholder string) *ui.TextInputElement {
	p := a.composeSuggestFieldPtrs(field)
	el := a.textInput(p.valuePtr, func(v string) {
		a.refreshComposeSuggestions(field, v)
	}).Placeholder(placeholder).OnSubmit(func() {
		a.acceptFirstComposeSuggestion(field)
	})
	// ↑/↓ walk the suggestions (only while there are some, so the keys keep their caret moves).
	el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || (k.Key != ui.KeyDown && k.Key != ui.KeyUp) {
			return false
		}
		delta := 1
		if k.Key == ui.KeyUp {
			delta = -1
		}
		return a.moveComposeSuggestCursor(field, delta)
	})
	if a.composeSuggest.inputs == nil {
		a.composeSuggest.inputs = make(map[string]*ui.TextInputElement)
	}
	a.composeSuggest.inputs[field] = el
	return el
}

// renderComposeSuggestionRow re-renders only the chip row when lookup results arrive.
func (a *App) renderComposeSuggestionRow(field string) {
	ui.DynamicOn(a.composeSuggestRev(field).Get, func(uint64) {
		a.renderComposeSuggestions(field, a.composeSuggestFieldPtrs(field).list())
	})
}
