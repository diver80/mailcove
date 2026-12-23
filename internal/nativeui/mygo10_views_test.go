package nativeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

func mygo10InspectorEventApp(t *testing.T) (*App, *backend.MessageDetail) {
	t.Helper()
	app := NewApp(Options{})
	app.lang = "en"
	msg := &backend.MessageDetail{MessageHeader: backend.MessageHeader{
		ID:   "m1",
		From: "Erika Mustermann <erika@example.com>",
		To:   []string{"max@example.com"},
	}}
	app.inspectorEvent = &ExtractedEvent{HasEvent: true, Title: "Planning", Start: "2026-12-28T10:00", End: "2026-12-28T11:00"}
	return app, msg
}

// "Add Event" from the AI result: the form shows the mail's people as attendees and invitations
// off. The form's fields read their signals, so these must hold the values once it is open (they
// were set after the open's revision bump and showed stale: no attendees, invitations on).
func TestMygo10InspectorEventShowsAttendees(t *testing.T) {
	app, msg := mygo10InspectorEventApp(t)
	// The fields' signals exist as an earlier event form made them.
	attSig := app.strSig(&app.eventAttendees)
	sendSig := app.boolSig(&app.eventSendInvites)

	app.openInspectorEvent(msg)

	if !app.eventOpen || app.eventTitle != "Planning" {
		t.Fatalf("event form not opened with the prefill: open=%v title=%q", app.eventOpen, app.eventTitle)
	}
	if got := attSig.Peek(); !strings.Contains(got, "erika@example.com") || !strings.Contains(got, "max@example.com") {
		t.Fatalf("attendee field shows %q, want the mail's people", got)
	}
	if sendSig.Peek() {
		t.Fatal("invite checkbox shows on, want off for attendees taken from a mail")
	}
	if app.eventIsDirty() {
		t.Fatal("an untouched prefilled form must not count as unsaved edits")
	}
}

// With another event form holding unsaved edits, "Add Event" only asks: that form keeps its own
// attendees and invite choice; the AI event with the mail's people opens after Discard.
func TestMygo10InspectorEventKeepsDirtyForm(t *testing.T) {
	app, msg := mygo10InspectorEventApp(t)
	app.OpenNewEventModal(nil)
	app.eventTitle = "My own draft"
	app.eventAttendees = "colleague@example.com, "
	if !app.eventIsDirty() {
		t.Fatal("setup: the open form should hold unsaved edits")
	}

	app.openInspectorEvent(msg)

	if !app.eventCloseAsk {
		t.Fatal("expected the Save/Discard question for the dirty form")
	}
	if app.eventTitle != "My own draft" || app.eventAttendees != "colleague@example.com, " || !app.eventSendInvites {
		t.Fatalf("dirty form was changed: title=%q attendees=%q send=%v", app.eventTitle, app.eventAttendees, app.eventSendInvites)
	}

	app.discardEventDialog()
	if app.eventTitle != "Planning" || !strings.Contains(app.eventAttendees, "erika@example.com") || app.eventSendInvites {
		t.Fatalf("after Discard want the AI event: title=%q attendees=%q send=%v", app.eventTitle, app.eventAttendees, app.eventSendInvites)
	}
}

// Typing a model name into the assistant's model field (CLI backends have no model list) marks
// the pick as session-only at once: pill and hint follow the field, not the next revision.
func TestMygo10CopilotTypedModelShowsSessionHint(t *testing.T) {
	app := NewApp(Options{})
	app.lang = "en"
	app.showCopilot = true
	app.copilotModelOpen = true
	app.agentBackend = "claude-cli"
	app.agentModel = ""
	app.modelChoices = nil
	app.agentSaved = config.ProviderConfig{Backend: "claude-cli"}

	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			app.renderCopilotModelPill("cp-model-pill")
			app.renderCopilotModelSettings()
		})
	}, 600, 600)
	tt.Frame()
	hasText := func(sub string) bool {
		for _, s := range tt.Texts() {
			if strings.Contains(s, sub) {
				return true
			}
		}
		return false
	}
	if !hasText("Saved choice") || hasText("This session only") {
		t.Fatalf("setup: want the saved-choice note; texts=%v", tt.Texts())
	}
	rev := app.revSignal().Peek()

	// Typing sets the field's signal (its OnChange copies it into the App afterwards) and does
	// not bump the revision.
	app.strSig(&app.agentModel).Set("opus-test")
	tt.Frame()
	if app.revSignal().Peek() != rev {
		t.Fatal("setup: typing must not bump the revision")
	}
	if !hasText("This session only") {
		t.Fatalf("session hint missing after typing a model; texts=%v", tt.Texts())
	}
	if !hasText("opus-test (session)") {
		t.Fatalf("model pill did not follow the typed model; texts=%v", tt.Texts())
	}
}
