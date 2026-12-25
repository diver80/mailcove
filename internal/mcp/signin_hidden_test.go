package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/signin"
)

// codeEngine has one sign-in mail, whose code is in the subject, and one only in the HTML.
type codeEngine struct{}

func (codeEngine) Connected() bool { return true }
func (codeEngine) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	head := map[string]any{"id": "m1", "accountId": "a", "from": "no-reply@example.org", "subject": "444412 is your verification code", "snippet": "Use 444412 to sign in"}
	switch method {
	case "messages.list":
		return json.Marshal(map[string]any{"messages": []any{head, map[string]any{"id": "m3", "subject": "Lunch", "snippet": "At noon"}}, "total": 2})
	case "messages.thread":
		head["bodyText"] = "Use 444412 to sign in"
		return json.Marshal(map[string]any{"messages": []any{head}})
	case "messages.get":
		head["attachments"] = []any{map[string]any{"name": "444412.txt", "partName": "2"}}
		switch {
		case strings.Contains(string(raw), `"m2"`):
			head["subject"], head["snippet"], head["bodyText"] = "Verify your identity", "", "Please view this mail as HTML."
			if strings.Contains(string(raw), `"both"`) {
				head["bodyHtml"] = "<p>Your verification code is</p><h1>444412</h1>"
			}
		case strings.Contains(string(raw), `"m3"`):
			head["subject"], head["snippet"], head["bodyText"], head["bodyHtml"] = "Lunch", "", "At noon, room 444412", "<p>At noon</p>"
		default:
			head["bodyText"] = "Use 444412 to sign in"
		}
		return json.Marshal(head)
	}
	return json.RawMessage(`{}`), nil
}

func TestSignInMailsAreHiddenFromAgents(t *testing.T) {
	cfg := config.Default()
	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: codeEngine{}, LoadConfig: load})
	s := &Server{opts: Options{Backend: bc, LoadConfig: load}}
	for _, call := range []struct{ tool, args string }{
		{"search_messages", `{"q":"code"}`},
		{"get_message", `{"id":"m1"}`},
		{"get_message", `{"id":"m2"}`},
		{"get_thread", `{"id":"m1"}`},
		{"get_attachment", `{"messageId":"m1","partName":"2"}`},
	} {
		out, _ := json.Marshal(s.callTool(context.Background(), call.tool, json.RawMessage(call.args)))
		if strings.Contains(string(out), "444412") || !strings.Contains(strings.ToLower(string(out)), "hidden") {
			t.Errorf("%s %s: %s", call.tool, call.args, out)
		}
	}
	w := &Server{opts: Options{Backend: bc, LoadConfig: load, AllowDrafts: true}}
	for _, args := range []string{`{"replyToMessageId":"m1","replyType":"forward","to":["x@example.org"],"body":"b"}`, `{"replyToMessageId":"m1","replyType":"reply","body":"b"}`} {
		out, _ := json.Marshal(w.execCreateDraft(context.Background(), bc.ForAgents(), json.RawMessage(args)))
		if strings.Contains(string(out), "444412") || !strings.Contains(string(out), "hidden") {
			t.Errorf("draft %s: %s", args, out)
		}
	}
	out, _ := json.Marshal(s.callTool(context.Background(), "get_message", json.RawMessage(`{"id":"m3"}`)))
	if !strings.Contains(string(out), "At noon, room 444412") {
		t.Errorf("an ordinary mail: %s", out)
	}
	// The user's own client sees everything.
	if d, _ := bc.Message(context.Background(), "m1", "text"); d.Subject == signin.Hidden || d.BodyText == signin.Hidden {
		t.Errorf("hidden from the user: %+v", d)
	}
}
