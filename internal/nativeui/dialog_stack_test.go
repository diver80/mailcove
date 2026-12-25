package nativeui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A function that can return before it calls a.modal has to track its dialog first. Otherwise
// single-key shortcuts act on the mails behind the dialog until it was drawn once.
func TestDialogsAreTracked(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	dialogs := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || fd.Name.Name == "modal" {
				continue
			}
			var modal, tracked, ret token.Pos
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncLit:
					return false // its returns are its own
				case *ast.ReturnStmt:
					if ret == 0 {
						ret = n.Pos()
					}
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "modal":
							if modal == 0 {
								modal = n.Pos()
							}
						case "trackDialog", "untrackDialog":
							if tracked == 0 {
								tracked = n.Pos()
							}
						}
					}
				}
				return true
			})
			if modal == 0 {
				continue
			}
			dialogs++
			if ret != 0 && ret < modal && (tracked == 0 || tracked > ret) {
				t.Errorf("%s: %s may return before a.modal: call a.trackDialog first", fs.Position(ret), fd.Name.Name)
			}
		}
	}
	if dialogs < 20 {
		t.Errorf("found only %d dialogs", dialogs)
	}
}

// A new dialog, also one over another, keeps the shortcuts off without being listed anywhere,
// and Escape closes one dialog at a time.
func TestNestedDialogsIsolateShortcuts(t *testing.T) {
	app, loop, _ := keymapApp(t)
	var outer, inner bool
	tt := ui.NewTester(app.reactiveTestView(func() {
		app.winW, app.winH = 1000, 700
		app.handleShortcuts()
		app.modal(&outer, func() { ui.Text("outer dialog") })
		app.modal(&inner, func() { ui.Text("inner dialog") })
	}), 1000, 700)
	tt.Frame()
	press := func(k ui.Key) {
		tt.Key(0, k)
		tt.Frame()
		loop.drain()
		tt.Frame()
	}
	if app.modalOpen() {
		t.Fatal("no dialog is open yet")
	}
	outer, inner = true, true
	if !app.modalOpen() {
		t.Fatal("open before it is drawn")
	}
	app.notifyUI()
	tt.Frame()
	press(ui.KeyJ)
	if app.selectedID != "" {
		t.Fatal("j opened a mail behind two dialogs")
	}
	press(ui.KeyEscape)
	if !outer || inner || !app.modalOpen() {
		t.Fatalf("first Escape: outer %v, inner %v", outer, inner)
	}
	press(ui.KeyJ)
	if app.selectedID != "" {
		t.Fatal("j opened a mail behind a dialog")
	}
	press(ui.KeyEscape)
	if outer || app.modalOpen() {
		t.Fatal("second Escape closes the outer dialog")
	}
	press(ui.KeyJ)
	if app.selectedID == "" {
		t.Fatal("j works again")
	}
}

// drawOnce draws the main window once, as the app does before anybody can open a dialog.
func drawOnce(app *App, w, h float32) {
	ui.NewTester(app.RenderMain, w, h).Frame()
}
