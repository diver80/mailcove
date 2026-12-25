package triage

import (
	"strings"
	"testing"
)

func TestHideSignIn(t *testing.T) {
	for _, m := range []MessageInput{
		{Subject: "444412 is your verification code"},
		{Subject: "Verify", BodyText: "Your verification code is 444412"},
		{Subject: "Verify", BodyHTML: "<p>Your verification code is</p><p>444412</p>"},
		{Subject: "Verify", Snippet: "Your verification code is 444412"},
	} {
		if h := HideSignIn(m); strings.Contains(h.Subject+h.Snippet+h.BodyText+h.BodyHTML, "444412") {
			t.Errorf("%+v", h)
		}
	}
	if m := (MessageInput{Subject: "Lunch", BodyText: "Room 444412"}); HideSignIn(m).BodyText != m.BodyText {
		t.Error("hid an ordinary mail")
	}
}
