package mailengine

import (
	"context"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

func TestFilterBackupAddsEachRuleOnce(t *testing.T) {
	ctx := context.Background()
	eng, acc, _, _, _, cleanup := setupTestEngineWithIMAPAndSMTP(t, nil)
	defer cleanup()
	rule := func(name, sender string) {
		t.Helper()
		if _, err := eng.store.UpsertFilter(ctx, backend.FilterUpsertRequest{Mode: "create", AccountID: acc.ID, Name: name, Enabled: true,
			Conditions: []triage.NativeCondition{{Field: "from", Op: "is", Value: sender}},
			Actions:    []backend.FilterActionSpec{{Type: "moveToFolder", TargetFolderPath: "Archive"}}}); err != nil {
			t.Fatal(err)
		}
	}
	rule("Eins", "a@example.org")
	rule("Zwei", "b@example.org")
	if _, err := eng.store.SetSenderBlocked(ctx, acc.ID, "spam@example.org", "Blocked senders", true); err != nil {
		t.Fatal(err)
	}
	saved, err := eng.ExportFilters(ctx)
	if err != nil || len(saved) != 3 || saved[0].Name != "Blocked senders" {
		t.Fatalf("%+v (%v)", saved, err)
	}
	if n, err := eng.ImportFilters(ctx, saved); n != 0 || err != nil {
		t.Fatalf("all there: %d (%v)", n, err)
	}

	// Another device: one rule of the same name, one the same under another name.
	for _, name := range []string{"Blocked senders", "Eins", "Zwei"} {
		if err := eng.DeleteFilter(ctx, acc.ID, name); err != nil {
			t.Fatal(err)
		}
	}
	rule("Eins", "x@example.org")
	rule("Umbenannt", "b@example.org")
	saved = append(saved, backend.BackupFilter{ID: "flt-x", AccountID: "nobody", Name: "Fremd"})
	for i, want := range []int{2, 0} {
		if n, err := eng.ImportFilters(ctx, saved); n != want || err != nil {
			t.Fatalf("import %d: %d (%v)", i+1, n, err)
		}
	}
	fs, _ := eng.store.ListFilters(ctx, "")
	var names []string
	for _, f := range fs {
		names = append(names, f.Name)
	}
	if len(fs) != 4 || names[0] != "Eins" || names[1] != "Umbenannt" || names[2] != "Blocked senders" || names[3] != "Eins (2)" {
		t.Fatalf("rules: %q", names)
	}
	if !eng.store.SenderBlocked(ctx, acc.ID, "spam@example.org") {
		t.Fatal("the blocked sender must be known as such after the import")
	}
}
