package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// MyGo 1.0.0-beta.13 keeps the focus on Escape; MailCove's text fields still let go of it, so the
// single-key shortcuts come back, while a parent that wants Escape (a dialog closing) still gets it.
func TestEscapeLeavesTextFieldAndReachesParent(t *testing.T) {
	app, loop, _, _ := markdownTestApp(t, false)
	_ = loop
	var ctx *ui.Context
	var name string
	parentEscapes := 0
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		ui.Column().OnShortcut(0, ui.KeyEscape, func() { parentEscapes++ }).Children(func() {
			app.textInput(&name).Label("Name")
		})
	}, 400, 200)
	tt.Frame()
	if err := tt.Focus("Name"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("Erika")
	if !app.textFocusedSig(ctx).Peek() || name != "Erika" {
		t.Fatalf("focused=%v name=%q, want a focused field holding the typed text", app.textFocusedSig(ctx).Peek(), name)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.textFocusedSig(ctx).Peek() {
		t.Fatal("Escape must take the focus from a text field")
	}
	if name != "Erika" {
		t.Fatalf("Escape must keep a plain field's text, got %q", name)
	}
	if parentEscapes != 1 {
		t.Fatalf("Escape must still reach the field's parent, ran %d times", parentEscapes)
	}
}
