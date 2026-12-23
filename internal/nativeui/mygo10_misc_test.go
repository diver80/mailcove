package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

// mygo10MiscRevTester renders fn the way the app does: inside a subtree that re-runs on every
// revision bump (notifyUI), so a handler that forgets to bump it leaves the view stale.
func mygo10MiscRevTester(app *App, fn func()) *ui.Tester {
	return ui.NewTester(func() {
		ui.DynamicOn(func() uint64 { return app.revSignal().Get() }, func(uint64) {
			ui.Column().Style().Children(fn)
		})
	}, 1100, 800)
}

func mygo10MiscHas(tt *ui.Tester, sub string) bool {
	for _, s := range tt.Texts() {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// The web preview's ✕ closes the pane at once (it set p.open without a revision bump).
func TestMygo10MiscWebPreviewCloseHidesPane(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	app.preview.open = true
	tt := mygo10MiscRevTester(app, func() {
		if app.preview.open {
			app.renderWebPreviewPane()
		}
	})
	tt.Frame()
	if !mygo10MiscHas(tt, "No links found in this email.") {
		t.Fatalf("setup: web preview pane expected; texts=%v", tt.Texts())
	}
	mustClick(t, tt, "Close web preview")
	if app.preview.open || mygo10MiscHas(tt, "No links found in this email.") {
		t.Fatalf("web preview still shown after ✕: open=%v texts=%v", app.preview.open, tt.Texts())
	}
}

// The AI selection summary's ✕ closes the card at once.
func TestMygo10MiscSelectionSummaryCloseHidesCard(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	app.selSum = selectionSummary{open: true, count: 2, result: "Short summary of the pick"}
	tt := mygo10MiscRevTester(app, app.renderSelectionSummaryCard)
	tt.Frame()
	if !mygo10MiscHas(tt, "Short summary of the pick") {
		t.Fatalf("setup: summary card expected; texts=%v", tt.Texts())
	}
	mustClick(t, tt, "Close")
	if app.selSum.open || mygo10MiscHas(tt, "Short summary of the pick") {
		t.Fatalf("summary card still shown after ✕: open=%v texts=%v", app.selSum.open, tt.Texts())
	}
}

// An activity filter chip flips at once, not only when the reload returns (or never, when no
// kind is left to load).
func TestMygo10MiscActivityChipFlipsAtOnce(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	tt := mygo10MiscRevTester(app, app.renderActivityWorkspace)
	tt.Frame()
	if _, ok := tt.Find("✓ Deleted"); !ok {
		t.Fatalf("setup: Deleted chip should be on; texts=%v", tt.Texts())
	}
	mustClick(t, tt, "✓ Deleted")
	if !app.activity.off["trash"] {
		t.Fatal("click did not turn the Deleted filter off")
	}
	if _, ok := tt.Find("✓ Deleted"); ok {
		t.Fatalf("Deleted chip still shows on; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Deleted"); !ok {
		t.Fatalf("Deleted chip missing; texts=%v", tt.Texts())
	}

	mustClick(t, tt, "AI triage only")
	if _, ok := tt.Find("✓ AI triage only"); !ok {
		t.Fatalf("AI triage chip did not flip on; texts=%v", tt.Texts())
	}
}

// The contacts header's ".vcf Import/Export" shows the vCard bar at once.
func TestMygo10MiscContactsVCFToggleShowsBar(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	tt := mygo10MiscRevTester(app, app.renderContactsWorkspace)
	tt.Frame()
	if mygo10MiscHas(tt, "vCard (.vcf):") {
		t.Fatal("setup: vCard bar should start closed")
	}
	mustClick(t, tt, ".vcf Import/Export")
	if !mygo10MiscHas(tt, "vCard (.vcf):") {
		t.Fatalf("vCard bar not shown after the toggle; texts=%v", tt.Texts())
	}
	mustClick(t, tt, ".vcf Import/Export")
	if mygo10MiscHas(tt, "vCard (.vcf):") {
		t.Fatalf("vCard bar still shown after the second toggle; texts=%v", tt.Texts())
	}
}

// The duplicate merge view steps between groups, marks the picked value and closes at once.
func TestMygo10MiscContactDuplicatesNavigateAndClose(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	ct := &app.contacts
	ct.dupGroups = [][]backend.ContactRecord{
		{{ID: "a1", DisplayName: "Anna Alt", Company: "Alpha"}, {ID: "a2", DisplayName: "Anna Alt", Company: "Beta"}},
		{{ID: "b1", DisplayName: "Bernd Bau"}, {ID: "b2", DisplayName: "Bernd Bau"}},
	}
	ct.dupOpen = true
	ct.dupMerge = newContactMerge(ct.dupGroups[0])
	tt := mygo10MiscRevTester(app, func() {
		if ct.dupOpen {
			app.renderContactDuplicates()
		}
	})
	tt.Frame()
	if !mygo10MiscHas(tt, "Group 1 of 2") {
		t.Fatalf("setup: first group expected; texts=%v", tt.Texts())
	}

	// Picking the other company: the merge result changes, and with it what the view reads.
	other := 1 - ct.dupMerge.pick["company"]
	want := ct.dupGroups[0][other].Company
	mustClick(t, tt, want)
	if ct.dupMerge.pick["company"] != other {
		t.Fatalf("pick not taken: %v", ct.dupMerge.pick)
	}
	if merged, _ := ct.dupMerge.result(); merged.Company != want {
		t.Fatalf("merged company = %q, want %q", merged.Company, want)
	}

	mustClick(t, tt, "›")
	if !mygo10MiscHas(tt, "Group 2 of 2") {
		t.Fatalf("› did not show the next group; texts=%v", tt.Texts())
	}
	mustClick(t, tt, "‹")
	if !mygo10MiscHas(tt, "Group 1 of 2") {
		t.Fatalf("‹ did not show the previous group; texts=%v", tt.Texts())
	}
	mustClick(t, tt, "Close")
	if ct.dupOpen || mygo10MiscHas(tt, "Merge duplicates") {
		t.Fatalf("duplicates view still shown after Close; texts=%v", tt.Texts())
	}
}

// The contact header follows the name, email and company fields as they are typed (text fields
// do not bump the revision): heading, subtitle and the "Write Email" button.
func TestMygo10MiscContactHeaderFollowsTyping(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	ct := &app.contacts
	ct.editingNew = true
	tt := mygo10MiscRevTester(app, app.renderContactDetail)
	tt.Frame()
	if _, ok := tt.Find("Write Email"); ok {
		t.Fatal("setup: no Write Email button without an address")
	}
	rev := app.revSignal().Peek()

	// Typing sets the fields' signals; their OnChange copies them into ct afterwards.
	app.strSig(&ct.editDisplay).Set("Jane Doe")
	app.strSig(&ct.editEmail).Set("jane@example.com")
	app.strSig(&ct.editCompany).Set("ACME")
	tt.Frame()
	if app.revSignal().Peek() != rev {
		t.Fatal("setup: typing must not bump the revision")
	}
	if !tt.HasExactText("jane@example.com · ACME") {
		t.Fatalf("header subtitle did not follow typing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("Write Email"); !ok {
		t.Fatalf("Write Email button missing after typing an address; texts=%v", tt.Texts())
	}
	if !tt.HasExactText("Jane Doe") || !tt.HasExactText("New Contact") {
		t.Fatalf("heading/eyebrow did not follow typing; texts=%v", tt.Texts())
	}
}
