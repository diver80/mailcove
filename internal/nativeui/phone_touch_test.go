package nativeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// In the phone layout the shared icon buttons and the undo bar's ✕ are 44-point touch targets;
// on desktops iconBtn stays compact.
func TestPhoneTouchTargets(t *testing.T) {
	app := newParityApp(t, nil, nil)
	app.undo = &undoAction{Kind: "move", Label: "Archiviert", CreatedAt: time.Now()}
	view := func(w float32) func() {
		return func() {
			app.winW, app.winH = w, 760
			ui.Column().Children(func() {
				app.isPhone()
				iconBtn("t-icon", iconX, "Symbol", s.Color{}, false)
				if app.isPhone() {
					app.renderPhoneUndoBars()
				}
			})
		}
	}
	tt := ui.NewTester(view(380), 380, 760)
	tt.Frame()
	for _, label := range []string{"Symbol", "Schließen"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s not found: %v", label, tt.Texts())
		}
		if r.W < 44 || r.H < 44 {
			t.Fatalf("%s is %.0f×%.0f on the phone, want ≥ 44×44", label, r.W, r.H)
		}
	}

	desk := ui.NewTester(view(1200), 1200, 760)
	desk.Frame()
	if r, ok := desk.Find("Symbol"); !ok || r.H >= 44 {
		t.Fatalf("desktop icon button %v (found %v), want compact", r, ok)
	}
}

// A phone dialog follows the safe area as it changes: side insets (cutout, landscape) keep it
// off the edges, and when the keyboard comes up the focused field scrolls into view above it.
func TestPhoneModalFollowsSafeAreaAndKeyboard(t *testing.T) {
	app := newParityApp(t, nil, nil)
	open, val := true, ""
	tt := ui.NewTester(func() {
		app.winW, app.winH = 380, 760
		app.modal(&open, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Background(s.Palette.Surface)).Children(func() {
				ui.Text("Kopfzeile")
				ui.Box().Style(s.Height(560), s.Width(10))
				app.textInput(&val).Placeholder("Feld unten").Style(s.Width(s.Fill))
			})
		})
	}, 380, 760)
	tt.Frame()
	tt.SetInsets(24, 30, 16, 30)
	swipeSettle(tt, 100*time.Millisecond)
	head, ok := tt.Find("Kopfzeile")
	if !ok {
		t.Fatalf("dialog not shown: %v", tt.Texts())
	}
	if head.X < 30 || head.Y < 24 {
		t.Fatalf("dialog under the side/top insets: %+v", head)
	}
	if err := tt.Click("Feld unten"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("Feld unten") {
		t.Fatal("field not focused")
	}
	tt.SetInsets(24, 30, 400, 30) // the keyboard
	swipeSettle(tt, 300*time.Millisecond)
	field, ok := tt.Find("Feld unten")
	if !ok {
		t.Fatal("field gone")
	}
	// mygo scrolls the caret (the field's text line) into view.
	if field.Y+field.H/2 > 760-400 || field.Y < 24 {
		t.Fatalf("focused field %+v not above the keyboard (top of the keyboard at %d)", field, 760-400)
	}
}
