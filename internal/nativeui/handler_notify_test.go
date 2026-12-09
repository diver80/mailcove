package nativeui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// Since mygo 1.0 the views are rebuilt only when notifyUI bumps the revision: an event
// handler that changes App state – itself or through the App methods it calls – without
// anything on the way calling notifyUI (or emitUpdate, syncAuxWindows, a signal's Set) leaves
// the screen stale until some unrelated update (a sync tick) happens to rebuild it, like the
// event dialog's Close button that closed only after a long delay. OnChange handlers are left
// out: they mirror input into fields while typing, where a rebuild per key is what to avoid.
func TestHandlersThatChangeStateNotifyUI(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	methods := map[string]*handlerEffects{}
	var parsed []*ast.File
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(fs, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, af)
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if ok && fd.Body != nil && fd.Recv != nil && len(fd.Recv.List) == 1 && len(fd.Recv.List[0].Names) == 1 && fd.Recv.List[0].Names[0].Name == "a" {
				methods[fd.Name.Name] = effectsOf(fd.Body)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, m := range methods {
			for c := range m.callees {
				if cm := methods[c]; cm != nil {
					if cm.notifies && !m.notifies {
						m.notifies, changed = true, true
					}
					if cm.mutates && !m.mutates {
						m.mutates, changed = true, true
					}
				}
			}
		}
	}
	for _, af := range parsed {
		ast.Inspect(af, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !strings.HasPrefix(sel.Sel.Name, "On") || sel.Sel.Name == "OnChange" {
				return true
			}
			lit, ok := call.Args[0].(*ast.FuncLit)
			if !ok {
				return true
			}
			h := effectsOf(lit)
			mutates, notifies := h.mutates, h.notifies
			for c := range h.callees {
				if cm := methods[c]; cm != nil {
					mutates = mutates || cm.mutates
					notifies = notifies || cm.notifies
				}
			}
			if mutates && !notifies {
				t.Errorf("%s: %s handler changes App state without notifyUI", fs.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
}

// handlerEffects is what a function body does right away (goroutines and stored func
// literals run later): change App fields, trigger a rebuild, call App methods.
type handlerEffects struct {
	mutates, notifies bool
	callees           map[string]bool
}

var rebuildMethods = map[string]bool{"notifyUI": true, "NotifyUI": true, "emitUpdate": true, "syncAuxWindows": true}

func rootedAtApp(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok {
				return id.Name == "a"
			}
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return false
		}
	}
}

func effectsOf(body ast.Node) *handlerEffects {
	ef := &handlerEffects{callees: map[string]bool{}}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return x == body
		case *ast.GoStmt:
			return false
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				ef.mutates = ef.mutates || rootedAtApp(l)
			}
		case *ast.IncDecStmt:
			ef.mutates = ef.mutates || rootedAtApp(x.X)
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "delete" && len(x.Args) > 0 && rootedAtApp(x.Args[0]) {
				ef.mutates = true
			}
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if sel.Sel.Name == "Set" {
				ef.notifies = true
			}
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "a" {
				ef.callees[sel.Sel.Name] = true
				ef.notifies = ef.notifies || rebuildMethods[sel.Sel.Name]
			}
			if sel.Sel.Name == "batchUI" { // runs its func now
				for _, arg := range x.Args {
					if fl, ok := arg.(*ast.FuncLit); ok {
						sub := effectsOf(fl)
						ef.mutates = ef.mutates || sub.mutates
						ef.notifies = ef.notifies || sub.notifies
						for c := range sub.callees {
							ef.callees[c] = true
						}
					}
				}
			}
		}
		return true
	})
	return ef
}

func TestEventDetailCloseButtonClosesAtOnce(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.SetHooks(func(func()) {}, nil, nil, nil, nil)
	app.OpenEventDetails(backend.CalendarEvent{ID: "e1", CalendarID: "c1", Title: "Refinement Meeting", Start: "2026-12-09T10:00:00+01:00", End: "2026-12-09T11:00:00+01:00"})
	tt := ui.NewTester(app.RenderMain, 1280, 820)
	tt.Frame()
	if !tt.HasText("Refinement Meeting") {
		t.Fatal("event dialog not shown")
	}
	tt.Click("Schließen")
	tt.Frame()
	if app.evDetailOpen || tt.HasText("Refinement Meeting") {
		t.Fatalf("Close left the event dialog on screen (open=%v)", app.evDetailOpen)
	}
}
