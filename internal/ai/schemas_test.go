package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/diver80/mailcove/internal/config"
)

func TestJSONSchemasValid(t *testing.T) {
	cls := classifyEmailJSONSchema()
	if cls == nil || cls.Name == "" || cls.Schema == nil || cls.Strict == nil || !*cls.Strict {
		t.Fatalf("unexpected classifyEmailJSONSchema: %+v", cls)
	}
	for _, mode := range []string{"summarize", "extract_events", "extract_contacts", "suggest_filter", "review_draft", "quick_replies"} {
		sc := analyzeMessageJSONSchema(mode)
		if sc == nil || sc.Name == "" || sc.Schema == nil {
			t.Fatalf("unexpected analyzeMessageJSONSchema(%q): %+v", mode, sc)
		}
		if _, err := json.Marshal(sc); err != nil {
			t.Fatalf("schema %q failed json.Marshal: %v", mode, err)
		}
	}
}

func TestCompleteWithSchemaFallbackChain(t *testing.T) {
	// 1. Server rejects json_schema, accepts json_object -> succeeds on 2nd attempt.
	var seenFormats []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			ResponseFormat *struct {
				Type string `json:"type"`
			} `json:"response_format"`
		}
		_ = json.Unmarshal(body, &payload)
		rfType := "none"
		if payload.ResponseFormat != nil {
			rfType = payload.ResponseFormat.Type
		}
		seenFormats = append(seenFormats, rfType)
		w.Header().Set("Content-Type", "application/json")
		if rfType == "json_schema" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format json_schema is not supported by this model"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","choices":[{"message":{"role":"assistant","content":"{\"bucket\":\"action\",\"urgency\":\"high\",\"summary\":\"ok\",\"actionHint\":\"\",\"deadline\":\"\",\"amount\":\"\",\"tags\":[],\"needsAttention\":true}"}}]}`))
	}))
	defer srv.Close()

	cfg := config.ProviderConfig{Backend: "openaicompat", Model: "test-model", Endpoint: srv.URL + "/v1"}
	c := NewAnyLLMCompleter(cfg)
	out, err := c.CompleteWithSchema(context.Background(), "sys", "user", classifyEmailJSONSchema())
	if err != nil {
		t.Fatalf("CompleteWithSchema fallback to json_object failed: %v", err)
	}
	if out == "" {
		t.Fatal("expected non-empty output")
	}
	if len(seenFormats) != 2 || seenFormats[0] != "json_schema" || seenFormats[1] != "json_object" {
		t.Fatalf("expected fallback [json_schema -> json_object], got %v", seenFormats)
	}

	// 2. Server rejects both json_schema and json_object -> succeeds on plain 3rd attempt.
	var attempts atomic.Int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			ResponseFormat *struct {
				Type string `json:"type"`
			} `json:"response_format"`
		}
		_ = json.Unmarshal(body, &payload)
		w.Header().Set("Content-Type", "application/json")
		if payload.ResponseFormat != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format is unsupported"}}`))
			return
		}
		if n != 3 {
			t.Errorf("expected plain fallback on attempt 3, got %d", n)
		}
		_, _ = w.Write([]byte(`{"id":"c2","choices":[{"message":{"role":"assistant","content":"{\"answer\":\"plain ok\"}"}}]}`))
	}))
	defer srv2.Close()

	c2 := NewAnyLLMCompleter(config.ProviderConfig{Backend: "openaicompat", Model: "test-model", Endpoint: srv2.URL + "/v1"})
	out2, err := c2.CompleteWithSchema(context.Background(), "sys", "user", analyzeMessageJSONSchema("summarize"))
	if err != nil {
		t.Fatalf("CompleteWithSchema fallback to plain failed: %v", err)
	}
	if out2 == "" || attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts and output, got attempts=%d out=%q", attempts.Load(), out2)
	}
}
