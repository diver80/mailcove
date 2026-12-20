package ai

import (
	"testing"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

func TestBodyForAIAndFallbackNeverExposeEncryptedContent(t *testing.T) {
	msg := triage.MessageInput{
		ID:          "enc-1",
		Subject:     "Secret",
		From:        "alice@example.org",
		BodyText:    "TOP_SECRET_DECRYPTED_BODY_12345",
		Snippet:     "TOP_SECRET_SNIPPET_12345",
		Attachments: []string{"secret-plan.pdf"},
		Encrypted:   true,
	}
	if got := msg.BodyForAI(); got != triage.EncryptedPlaceholder {
		t.Fatalf("BodyForAI() leaked encrypted body: %q", got)
	}
	cls := ClassifyLocalWithBase(config.Default().AI, msg, triage.Classification{MessageID: msg.ID}, "", "")
	if cls.Summary != "" && (cls.Summary == msg.BodyText || cls.Summary == msg.Snippet) {
		t.Fatalf("ClassifyLocalWithBase leaked encrypted content in summary: %q", cls.Summary)
	}
}
