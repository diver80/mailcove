package mcp

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/triage"
)

func toolCallJSON(id int, name string, args map[string]any) string {
	b, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	return string(b)
}

type scopedStubEngine struct {
	actions    []string
	drafts     []backend.ComposeRequest
	activities []backend.ActivityLogRequest
	atts       map[string]backend.AttachmentData
}

func (*scopedStubEngine) Connected() bool { return true }

func (e *scopedStubEngine) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(raw, &p)

	switch method {
	case "accounts.list":
		return json.RawMessage(`{"accounts":[
			{"id":"acc1","name":"Work","type":"imap","identities":[{"id":"i1","email":"me@work.example"}]},
			{"id":"acc2","name":"Private","type":"imap","identities":[{"id":"i2","email":"me@home.example"}]},
			{"id":"acc3","name":"Board","type":"imap","identities":[{"id":"i3","email":"me@board.example"}]}
		]}`), nil
	case "folders.list":
		acc, _ := p["accountId"].(string)
		all := []backend.Folder{
			{ID: "f1", AccountID: "acc1", Name: "INBOX", Path: "/INBOX"},
			{ID: "f2", AccountID: "acc2", Name: "INBOX", Path: "/INBOX"},
			{ID: "f3", AccountID: "acc3", Name: "INBOX", Path: "/INBOX"},
		}
		var out []backend.Folder
		for _, f := range all {
			if acc == "" || f.AccountID == acc {
				out = append(out, f)
			}
		}
		b, _ := json.Marshal(map[string]any{"folders": out})
		return b, nil
	case "messages.list":
		all := []backend.MessageHeader{
			{ID: "m1", AccountID: "acc1", Subject: "Work Q4", From: "boss@work.example"},
			{ID: "m2", AccountID: "acc2", Subject: "Private Doctor", From: "clinic@home.example"},
			{ID: "m3", AccountID: "acc3", Subject: "Board Secret", From: "chair@board.example"},
		}
		reqAcc, _ := p["accountId"].(string)
		allowSet := map[string]bool{}
		if rawIDs, ok := p["accountIds"].([]any); ok {
			for _, v := range rawIDs {
				if s, ok := v.(string); ok {
					allowSet[s] = true
				}
			}
		}
		var out []backend.MessageHeader
		for _, m := range all {
			if reqAcc != "" && m.AccountID != reqAcc {
				continue
			}
			if len(allowSet) > 0 && !allowSet[m.AccountID] {
				continue
			}
			out = append(out, m)
		}
		b, _ := json.Marshal(backend.MessagesPage{Messages: out, Total: len(out)})
		return b, nil
	case "messages.get":
		id, _ := p["id"].(string)
		switch id {
		case "m1":
			return json.RawMessage(`{"id":"m1","messageId":"m1@work","accountId":"acc1","folder":"INBOX","subject":"Work Q4","from":"boss@work.example","bodyText":"Work body","security":{"encrypted":false,"decryption":"none"}}`), nil
		case "m2":
			return json.RawMessage(`{"id":"m2","messageId":"m2@home","accountId":"acc2","folder":"INBOX","subject":"Private Doctor","from":"clinic@home.example","bodyText":"Private medical body","security":{"encrypted":false,"decryption":"none"}}`), nil
		case "m3":
			return json.RawMessage(`{"id":"m3","messageId":"m3@board","accountId":"acc3","folder":"INBOX","subject":"Board Secret","from":"chair@board.example","bodyText":"Board body","security":{"encrypted":false,"decryption":"none"}}`), nil
		case "enc1":
			return json.RawMessage(`{"id":"enc1","messageId":"enc1@work","accountId":"acc1","folder":"INBOX","subject":"Encrypted","from":"sec@work.example","bodyText":"SECRET","security":{"encrypted":true,"decryption":"skipped"}}`), nil
		}
		return nil, fmt.Errorf("not_found: %s", id)
	case "messages.thread":
		id, _ := p["id"].(string)
		msgs := []triage.MessageInput{
			{ID: "m1", AccountID: "acc1", Subject: "Work Q4", From: "boss@work.example", BodyText: "Work thread msg"},
			{ID: "m2", AccountID: "acc2", Subject: "Private Leak", From: "clinic@home.example", BodyText: "Private thread msg"},
		}
		if id == "m2" {
			msgs = []triage.MessageInput{{ID: "m2", AccountID: "acc2", Subject: "Private", From: "clinic@home.example", BodyText: "Private"}}
		}
		b, _ := json.Marshal(map[string]any{"messages": msgs})
		return b, nil
	case "messages.attachment":
		id, _ := p["id"].(string)
		fn, _ := p["filename"].(string)
		pn, _ := p["partName"].(string)
		key := id + "|" + fn
		if att, ok := e.atts[key]; ok {
			b, _ := json.Marshal(att)
			return b, nil
		}
		if att, ok := e.atts[id+"|"+pn]; ok {
			b, _ := json.Marshal(att)
			return b, nil
		}
		return nil, fmt.Errorf("not_found: attachment")
	case "compose.draft":
		var req backend.ComposeRequest
		_ = json.Unmarshal(raw, &req)
		e.drafts = append(e.drafts, req)
		return json.RawMessage(`{"ok":true}`), nil
	case "messages.actions":
		id, _ := p["id"].(string)
		e.actions = append(e.actions, id)
		return json.RawMessage(`{"ok":true}`), nil
	case "activity.log":
		var req backend.ActivityLogRequest
		_ = json.Unmarshal(raw, &req)
		e.activities = append(e.activities, req)
		return json.RawMessage(`{"ok":true}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func TestMCPPerAccountPermissionsAllToolsAndDynamicReload(t *testing.T) {
	eng := &scopedStubEngine{
		atts: map[string]backend.AttachmentData{
			"m1|notes.txt": {AccountID: "acc1", MessageID: "m1@work", Name: "notes.txt", ContentType: "text/plain", Size: 5, Data: []byte("hello")},
			"m2|priv.txt":  {AccountID: "acc2", MessageID: "m2@home", Name: "priv.txt", ContentType: "text/plain", Size: 6, Data: []byte("secret")},
		},
	}
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.MCP.RestrictAccounts = true
	cfg.MCP.AllowedAccounts = []string{"acc1"}

	st := triage.NewStoreAt(t.TempDir())
	if _, err := st.SaveScanBatch([]triage.Classification{
		{MessageID: "m1", AccountID: "acc1", Subject: "Work Action", Bucket: triage.BucketAction, NeedsAttention: true, KanbanColumn: "action"},
		{MessageID: "m2", AccountID: "acc2", Subject: "Private Secret", Bucket: triage.BucketInvoice, NeedsAttention: true, KanbanColumn: "invoice"},
	}, nil); err != nil {
		t.Fatal(err)
	}

	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load, Store: st})
	srv := New(Options{
		Backend:           bc,
		Store:             st,
		LoadConfig:        load,
		AllowWrites:       true,
		AttachmentSaveDir: t.TempDir(),
	})

	// 1. Read tools strictly scoped to acc1
	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "list_accounts", map[string]any{}),
		toolCallJSON(2, "list_folders", map[string]any{}),
		toolCallJSON(3, "list_folders", map[string]any{"accountId": "acc2"}),
		toolCallJSON(4, "search_messages", map[string]any{}),
		toolCallJSON(5, "search_messages", map[string]any{"accountId": "acc2"}),
		toolCallJSON(6, "get_message", map[string]any{"id": "m2"}),
		toolCallJSON(7, "get_thread", map[string]any{"id": "m1"}),
		toolCallJSON(8, "get_thread", map[string]any{"id": "m2"}),
		toolCallJSON(9, "triage_summary", map[string]any{}),
		toolCallJSON(10, "get_attachment", map[string]any{"messageId": "m2", "filename": "priv.txt"}),
		toolCallJSON(11, "save_attachment", map[string]any{"messageId": "m2", "filename": "priv.txt"}),
	)

	// list_accounts: only acc1
	txt, isErr := resultText(t, resps[0])
	if isErr || !strings.Contains(txt, "acc1") || strings.Contains(txt, "acc2") || strings.Contains(txt, "acc3") {
		t.Fatalf("list_accounts leaked disallowed accounts: %s", txt)
	}
	// list_folders (all): only acc1
	txt, isErr = resultText(t, resps[1])
	if isErr || !strings.Contains(txt, "acc1") || strings.Contains(txt, "acc2") {
		t.Fatalf("list_folders leaked disallowed folders: %s", txt)
	}
	// list_folders (acc2): permission error
	if txt, isErr = resultText(t, resps[2]); !isErr || !strings.Contains(txt, "permission_denied") {
		t.Fatalf("list_folders(acc2) should fail with permission_denied, got err=%v %s", isErr, txt)
	}
	// search_messages (all): only acc1, total=1
	txt, isErr = resultText(t, resps[3])
	if isErr || !strings.Contains(txt, "Work Q4") || strings.Contains(txt, "Private Doctor") || strings.Contains(txt, "Board Secret") {
		t.Fatalf("search_messages leaked disallowed mail: %s", txt)
	}
	// search_messages (acc2): permission error
	if txt, isErr = resultText(t, resps[4]); !isErr || !strings.Contains(txt, "permission_denied") {
		t.Fatalf("search_messages(acc2) should fail: err=%v %s", isErr, txt)
	}
	// get_message (m2): permission error, no leak
	if txt, isErr = resultText(t, resps[5]); !isErr || strings.Contains(txt, "Private medical body") {
		t.Fatalf("get_message(m2) must fail without leaking: err=%v %s", isErr, txt)
	}
	// get_thread (m1): filters out acc2 message from cross-account thread
	txt, isErr = resultText(t, resps[6])
	if isErr || !strings.Contains(txt, "Work thread msg") || strings.Contains(txt, "Private thread msg") {
		t.Fatalf("get_thread(m1) leaked acc2 message: %s", txt)
	}
	// get_thread (m2): permission error
	if txt, isErr = resultText(t, resps[7]); !isErr || !strings.Contains(txt, "permission_denied") {
		t.Fatalf("get_thread(m2) must fail: err=%v %s", isErr, txt)
	}
	// triage_summary: only acc1 counted, Private Secret headline absent
	txt, isErr = resultText(t, resps[8])
	if isErr || strings.Contains(txt, "Private Secret") || !strings.Contains(txt, `"total": 1`) {
		t.Fatalf("triage_summary leaked disallowed account: %s", txt)
	}
	// get_attachment / save_attachment on disallowed acc2: permission error
	if txt, isErr = resultText(t, resps[9]); !isErr || !strings.Contains(txt, "permission_denied") {
		t.Fatalf("get_attachment(m2) must fail: err=%v %s", isErr, txt)
	}
	if txt, isErr = resultText(t, resps[10]); !isErr || !strings.Contains(txt, "permission_denied") {
		t.Fatalf("save_attachment(m2) must fail: err=%v %s", isErr, txt)
	}

	// 2. Write tools strictly blocked before mutating anything
	wResps := runMCPExchange(t, srv,
		toolCallJSON(1, "create_draft", map[string]any{"accountId": "acc2", "to": []string{"x@y.example"}, "subject": "Hi", "body": "Body"}),
		toolCallJSON(2, "create_draft", map[string]any{"replyToMessageId": "m2", "body": "Reply"}),
		toolCallJSON(3, "mark_message_read", map[string]any{"ids": []string{"m1", "m2"}, "read": true}),
		toolCallJSON(4, "move_message", map[string]any{"id": "m2", "archive": true}),
		toolCallJSON(5, "flag_message", map[string]any{"ids": []string{"m1", "m2"}, "flagged": true}),
	)
	for i, r := range wResps {
		if txt, isErr := resultText(t, r); !isErr || !strings.Contains(txt, "permission_denied") {
			t.Fatalf("write call %d should fail with permission_denied, got err=%v %s", i, isErr, txt)
		}
	}
	if len(eng.drafts) != 0 || len(eng.actions) != 0 {
		t.Fatalf("disallowed writes mutated state: drafts=%d actions=%v", len(eng.drafts), eng.actions)
	}

	// 3. Empty AllowedAccounts with RestrictAccounts=true exposes 0 accounts
	cfg.MCP.AllowedAccounts = nil
	zeroResps := runMCPExchange(t, srv,
		toolCallJSON(1, "list_accounts", map[string]any{}),
		toolCallJSON(2, "search_messages", map[string]any{}),
		toolCallJSON(3, "create_draft", map[string]any{"to": []string{"x@y.example"}, "subject": "Hi", "body": "Body"}),
	)
	if txt, isErr := resultText(t, zeroResps[0]); isErr || strings.Contains(txt, "acc1") {
		t.Fatalf("expected 0 accounts, got: %s", txt)
	}
	if txt, isErr := resultText(t, zeroResps[1]); isErr || strings.Contains(txt, "Work Q4") {
		t.Fatalf("expected 0 messages, got: %s", txt)
	}
	if _, isErr := resultText(t, zeroResps[2]); !isErr {
		t.Fatal("create_draft must fail when 0 accounts allowed")
	}

	// 4. Dynamic reload: enabling acc2 in config immediately allows get_message(m2) without restarting Server
	cfg.MCP.AllowedAccounts = []string{"acc2"}
	dynResps := runMCPExchange(t, srv, toolCallJSON(1, "get_message", map[string]any{"id": "m2"}))
	if txt, isErr := resultText(t, dynResps[0]); isErr || !strings.Contains(txt, "Private medical body") {
		t.Fatalf("dynamic config reload failed: err=%v %s", isErr, txt)
	}
}

func TestMCPCLIAccountsIntersectionCannotWidenConfig(t *testing.T) {
	eng := &scopedStubEngine{}
	cfg := config.Default()
	cfg.MCP.RestrictAccounts = true
	cfg.MCP.AllowedAccounts = []string{"acc1"}
	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load})

	// CLI tries to pass acc1 + acc2, but config only allows acc1 -> intersection is {acc1}.
	srv := New(Options{
		Backend:         bc,
		LoadConfig:      load,
		AllowedAccounts: []string{"acc1", "acc2"},
	})
	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "list_accounts", map[string]any{}),
		toolCallJSON(2, "get_message", map[string]any{"id": "m2"}),
		toolCallJSON(3, "get_message", map[string]any{"id": "m1"}),
	)
	if txt, isErr := resultText(t, resps[0]); isErr || !strings.Contains(txt, "acc1") || strings.Contains(txt, "acc2") {
		t.Fatalf("CLI widened config restriction: %s", txt)
	}
	if _, isErr := resultText(t, resps[1]); !isErr {
		t.Fatal("acc2 must remain blocked despite CLI --accounts including it")
	}
	if _, isErr := resultText(t, resps[2]); isErr {
		t.Fatal("acc1 should be allowed")
	}

	// Config unrestricted, CLI restricts to acc2 -> only acc2 allowed.
	cfg.MCP.RestrictAccounts = false
	cfg.MCP.AllowedAccounts = nil
	srv2 := New(Options{
		Backend:         bc,
		LoadConfig:      load,
		AllowedAccounts: []string{"acc2"},
	})
	r2 := runMCPExchange(t, srv2,
		toolCallJSON(1, "list_accounts", map[string]any{}),
		toolCallJSON(2, "get_message", map[string]any{"id": "m1"}),
	)
	if txt, isErr := resultText(t, r2[0]); isErr || !strings.Contains(txt, "acc2") || strings.Contains(txt, "acc1") {
		t.Fatalf("CLI restriction failed: %s", txt)
	}
	if _, isErr := resultText(t, r2[1]); !isErr {
		t.Fatal("acc1 must be blocked by CLI --accounts")
	}
}

func makeMinimalPDF(contentStream string, flate bool) []byte {
	streamData := []byte(contentStream)
	filter := ""
	if flate {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write(streamData)
		_ = zw.Close()
		streamData = buf.Bytes()
		filter = "/Filter /FlateDecode "
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n1 0 obj\n<< ")
	pdf.WriteString(filter)
	fmt.Fprintf(&pdf, "/Length %d >>\nstream\n", len(streamData))
	pdf.Write(streamData)
	pdf.WriteString("\nendstream\nendobj\n%%EOF\n")
	return pdf.Bytes()
}

func TestMCPGetAttachmentFormatsPDFEncryptedAndCaps(t *testing.T) {
	plainPDF := makeMinimalPDF("BT /F1 12 Tf 72 720 Td (Invoice #42 Total 199 EUR) Tj ET", false)
	flatePDF := makeMinimalPDF("BT /F1 12 Tf [(Hello ) -180 (FlatePDF)] TJ ET", true)
	scannedPDF := makeMinimalPDF("q 100 0 0 100 0 0 cm /Im0 Do Q", false)
	longText := strings.Repeat("A", maxAttachmentTextRunes+500)

	eng := &scopedStubEngine{
		atts: map[string]backend.AttachmentData{
			"m1|notes.txt":   {AccountID: "acc1", MessageID: "m1@work", Name: "notes.txt", ContentType: "text/plain", Size: 11, Data: []byte("plain hello")},
			"m1|data.csv":    {AccountID: "acc1", MessageID: "m1@work", Name: "data.csv", ContentType: "text/csv", Size: 14, Data: []byte("a,b\n1,2\n3,4\n")},
			"m1|info.json":   {AccountID: "acc1", MessageID: "m1@work", Name: "info.json", ContentType: "application/json", Size: 13, Data: []byte(`{"ok":true}`)},
			"m1|page.html":   {AccountID: "acc1", MessageID: "m1@work", Name: "page.html", ContentType: "text/html", Size: 68, Data: []byte(`<html><head><script>alert(1)</script></head><body><p>Safe Body</p></body></html>`)},
			"m1|inv.pdf":     {AccountID: "acc1", MessageID: "m1@work", Name: "inv.pdf", ContentType: "application/pdf", Size: int64(len(plainPDF)), Data: plainPDF},
			"m1|flate.pdf":   {AccountID: "acc1", MessageID: "m1@work", Name: "flate.pdf", ContentType: "application/pdf", Size: int64(len(flatePDF)), Data: flatePDF},
			"m1|scan.pdf":    {AccountID: "acc1", MessageID: "m1@work", Name: "scan.pdf", ContentType: "application/pdf", Size: int64(len(scannedPDF)), Data: scannedPDF},
			"m1|huge.txt":    {AccountID: "acc1", MessageID: "m1@work", Name: "huge.txt", ContentType: "text/plain", Size: int64(len(longText)), Data: []byte(longText)},
			"m1|too-big.txt": {AccountID: "acc1", MessageID: "m1@work", Name: "too-big.txt", ContentType: "text/plain", Size: 20 << 20, TooLarge: true},
			"m1|pic.png":     {AccountID: "acc1", MessageID: "m1@work", Name: "pic.png", ContentType: "image/png", Size: 128, Data: []byte{0x89, 'P', 'N', 'G'}},
			"enc1|sec.txt":   {AccountID: "acc1", MessageID: "enc1@work", Name: "sec.txt", ContentType: "text/plain", Size: 6, Data: []byte("SECRET")},
		},
	}
	cfg := config.Default()
	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load})
	srv := New(Options{Backend: bc, LoadConfig: load})

	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "get_attachment", map[string]any{"messageId": "m1", "filename": "notes.txt"}),
		toolCallJSON(2, "get_attachment", map[string]any{"messageId": "m1", "filename": "data.csv"}),
		toolCallJSON(3, "get_attachment", map[string]any{"messageId": "m1", "filename": "info.json"}),
		toolCallJSON(4, "get_attachment", map[string]any{"messageId": "m1", "filename": "page.html"}),
		toolCallJSON(5, "get_attachment", map[string]any{"messageId": "m1", "filename": "inv.pdf"}),
		toolCallJSON(6, "get_attachment", map[string]any{"messageId": "m1", "filename": "flate.pdf"}),
		toolCallJSON(7, "get_attachment", map[string]any{"messageId": "m1", "filename": "scan.pdf"}),
		toolCallJSON(8, "get_attachment", map[string]any{"messageId": "m1", "filename": "huge.txt"}),
		toolCallJSON(9, "get_attachment", map[string]any{"messageId": "m1", "filename": "too-big.txt"}),
		toolCallJSON(10, "get_attachment", map[string]any{"messageId": "m1", "filename": "pic.png"}),
		toolCallJSON(11, "get_attachment", map[string]any{"messageId": "enc1", "filename": "sec.txt"}),
	)

	// Text / CSV / JSON wrapped in <untrusted_attachment>
	for i, want := range []string{"plain hello", "1,2", `\"ok\":true`} {
		txt, isErr := resultText(t, resps[i])
		if isErr || !strings.Contains(txt, "<untrusted_attachment>") || !strings.Contains(txt, want) {
			t.Fatalf("case %d failed: err=%v %s", i, isErr, txt)
		}
	}
	// HTML stripped of script tags
	txt, isErr := resultText(t, resps[3])
	if isErr || !strings.Contains(txt, "Safe Body") || strings.Contains(txt, "alert(1)") {
		t.Fatalf("HTML strip failed: err=%v %s", isErr, txt)
	}
	// Plain PDF & FlateDecode PDF
	if txt, isErr = resultText(t, resps[4]); isErr || !strings.Contains(txt, "Invoice #42 Total 199 EUR") || !strings.Contains(txt, "<untrusted_attachment>") {
		t.Fatalf("plain PDF failed: err=%v %s", isErr, txt)
	}
	if txt, isErr = resultText(t, resps[5]); isErr || !strings.Contains(txt, "Hello FlatePDF") {
		t.Fatalf("flate PDF failed: err=%v %s", isErr, txt)
	}
	// Scanned PDF: clean honest note
	if txt, isErr = resultText(t, resps[6]); isErr || !strings.Contains(txt, "scanned/image-only") {
		t.Fatalf("scanned PDF note missing: err=%v %s", isErr, txt)
	}
	// Size cap truncates long text
	if txt, isErr = resultText(t, resps[7]); isErr || !strings.Contains(txt, `"truncated": true`) || !strings.Contains(txt, "[truncated]") {
		t.Fatalf("long text not truncated: err=%v %s", isErr, txt)
	}
	// Oversized attachment rejected cleanly with metadata
	if txt, isErr = resultText(t, resps[8]); !isErr || !strings.Contains(txt, "too-big.txt") || !strings.Contains(txt, "text/plain") {
		t.Fatalf("oversized attachment should fail with metadata: err=%v %s", isErr, txt)
	}
	// Binary attachment rejected cleanly with metadata
	if txt, isErr = resultText(t, resps[9]); !isErr || !strings.Contains(txt, "pic.png") || !strings.Contains(txt, "image/png") || !strings.Contains(txt, "128") {
		t.Fatalf("binary attachment should fail with metadata: err=%v %s", isErr, txt)
	}
	// Encrypted email hard-blocked
	if txt, isErr = resultText(t, resps[10]); !isErr || strings.Contains(txt, "SECRET") || !strings.Contains(txt, "encrypted") {
		t.Fatalf("encrypted attachment must be hard-blocked: err=%v %s", isErr, txt)
	}
}

func TestMCPSaveAttachmentSafetyNoOverwriteAndTraversal(t *testing.T) {
	saveRoot := t.TempDir()
	eng := &scopedStubEngine{
		atts: map[string]backend.AttachmentData{
			"m1|report.pdf":   {AccountID: "acc1", MessageID: "m1@work", Name: "report.pdf", ContentType: "application/pdf", Size: 9, Data: []byte("%PDF-1.4\n")},
			"m1|run.sh":       {AccountID: "acc1", MessageID: "m1@work", Name: "run.sh", ContentType: "application/x-sh", Size: 10, Data: []byte("#!/bin/sh\n")},
			"m1|setup.exe":    {AccountID: "acc1", MessageID: "m1@work", Name: "setup.exe", ContentType: "application/x-msdownload", Size: 4, Data: []byte("MZ\x90\x00")},
			"m1|tool.app":     {AccountID: "acc1", MessageID: "m1@work", Name: "tool.app", ContentType: "application/octet-stream", Size: 4, Data: []byte("test")},
			"m1|disk.dmg":     {AccountID: "acc1", MessageID: "m1@work", Name: "disk.dmg", ContentType: "application/x-apple-diskimage", Size: 4, Data: []byte("test")},
			"m1|phish.html":   {AccountID: "acc1", MessageID: "m1@work", Name: "phish.html", ContentType: "text/html", Size: 12, Data: []byte("<script/>")},
			"m1|icon.svg":     {AccountID: "acc1", MessageID: "m1@work", Name: "icon.svg", ContentType: "image/svg+xml", Size: 10, Data: []byte("<svg/>")},
			"m1|spoof.txt":    {AccountID: "acc1", MessageID: "m1@work", Name: "spoof.txt", ContentType: "text/html", Size: 12, Data: []byte("<script/>")},
			"m1|evil.exe.":    {AccountID: "acc1", MessageID: "m1@work", Name: "evil.exe.", ContentType: "application/octet-stream", Size: 4, Data: []byte("MZ\x90\x00")},
			"m1|p-space-exe":  {AccountID: "acc1", MessageID: "m1@work", Name: "evil.exe ", ContentType: "application/octet-stream", Size: 4, Data: []byte("MZ\x90\x00")},
			"m1|p-space-pdf":  {AccountID: "acc1", MessageID: "m1@work", Name: "report.pdf ", ContentType: "application/pdf", Size: 9, Data: []byte("%PDF-1.4\n")},
			"enc1|report.pdf": {AccountID: "acc1", MessageID: "enc1@work", Name: "report.pdf", ContentType: "application/pdf", Size: 9, Data: []byte("%PDF-1.4\n")},
		},
	}
	cfg := config.Default()
	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load})
	srv := New(Options{Backend: bc, LoadConfig: load, AttachmentSaveDir: saveRoot})

	// 1. Saves safely, wraps response in <untrusted_attachment>, and never overwrites (creates report.pdf, then report-1.pdf)
	r1 := runMCPExchange(t, srv,
		toolCallJSON(1, "save_attachment", map[string]any{"messageId": "m1", "filename": "report.pdf", "subfolder": "Invoices_2026"}),
		toolCallJSON(2, "save_attachment", map[string]any{"messageId": "m1", "filename": "report.pdf", "subfolder": "Invoices_2026"}),
	)
	for i, r := range r1 {
		txt, isErr := resultText(t, r)
		if isErr {
			t.Fatalf("save %d failed: %s", i, txt)
		}
		if !strings.Contains(txt, "<untrusted_attachment>") || !strings.Contains(txt, "</untrusted_attachment>") {
			t.Fatalf("save %d response must be wrapped in <untrusted_attachment>: %s", i, txt)
		}
	}
	p0 := filepath.Join(saveRoot, "Invoices_2026", "report.pdf")
	p1 := filepath.Join(saveRoot, "Invoices_2026", "report-1.pdf")
	if _, err := os.Stat(p0); err != nil {
		t.Fatalf("expected %s to exist: %v", p0, err)
	}
	if _, err := os.Stat(p1); err != nil {
		t.Fatalf("expected non-overwriting %s to exist: %v", p1, err)
	}

	// 2. Blocks dangerous files (including trailing dot & trailing space spoofing)
	for i, bad := range []string{"run.sh", "setup.exe", "tool.app", "disk.dmg", "phish.html", "icon.svg", "spoof.txt", "evil.exe."} {
		res := runMCPExchange(t, srv, toolCallJSON(i+10, "save_attachment", map[string]any{"messageId": "m1", "filename": bad}))
		if txt, isErr := resultText(t, res[0]); !isErr {
			t.Fatalf("dangerous file %q MUST be blocked, got: %s", bad, txt)
		}
	}
	for i, part := range []string{"p-space-exe", "p-space-pdf"} {
		res := runMCPExchange(t, srv, toolCallJSON(i+25, "save_attachment", map[string]any{"messageId": "m1", "partName": part}))
		if txt, isErr := resultText(t, res[0]); !isErr || !strings.Contains(txt, "trailing dot/space") {
			t.Fatalf("trailing-space attachment %q MUST be blocked, got err=%v %s", part, isErr, txt)
		}
	}

	// 3. Rejects path traversal & bad subfolders
	for i, badSub := range []string{"../escape", "..", "a/b", `a\b`, "/tmp", ".hidden", "CON"} {
		res := runMCPExchange(t, srv, toolCallJSON(i+30, "save_attachment", map[string]any{"messageId": "m1", "filename": "report.pdf", "subfolder": badSub}))
		if txt, isErr := resultText(t, res[0]); !isErr {
			t.Fatalf("bad subfolder %q MUST be rejected, got: %s", badSub, txt)
		}
	}

	// 4. Rejects symlink subfolder escaping saveRoot
	outside := t.TempDir()
	symSub := filepath.Join(saveRoot, "escape_link")
	if err := os.Symlink(outside, symSub); err == nil {
		res := runMCPExchange(t, srv, toolCallJSON(50, "save_attachment", map[string]any{"messageId": "m1", "filename": "report.pdf", "subfolder": "escape_link"}))
		if txt, isErr := resultText(t, res[0]); !isErr {
			t.Fatalf("symlink subfolder MUST be blocked, got: %s", txt)
		}
	}

	// 5. Encrypted email hard-blocked
	resEnc := runMCPExchange(t, srv, toolCallJSON(60, "save_attachment", map[string]any{"messageId": "enc1", "filename": "report.pdf"}))
	if txt, isErr := resultText(t, resEnc[0]); !isErr || !strings.Contains(txt, "encrypted") {
		t.Fatalf("encrypted save_attachment must be blocked: err=%v %s", isErr, txt)
	}
}

func TestMCPRealEngineMultiAccountScopingAttachmentsAndActivityLog(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.MCP.RestrictAccounts = true
	cfg.MCP.AllowedAccounts = []string{"acc1", "acc3"}

	eng, err := mailengine.New(mailengine.Options{
		DBPath:         filepath.Join(t.TempDir(), "mcp-test.db"),
		ConfigLoader:   func() (config.Config, error) { return cfg, nil },
		ConfigSaver:    func(c config.Config) error { cfg = c; return nil },
		ActivitySource: mailengine.ActivityByMCP,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	st := eng.Store()
	for _, f := range []mailengine.StoredFolder{
		{ID: mailengine.FolderID("acc1", "INBOX"), AccountID: "acc1", Name: "INBOX", Path: "INBOX", Type: "inbox"},
		{ID: mailengine.FolderID("acc2", "INBOX"), AccountID: "acc2", Name: "INBOX", Path: "INBOX", Type: "inbox"},
		{ID: mailengine.FolderID("acc3", "INBOX"), AccountID: "acc3", Name: "INBOX", Path: "INBOX", Type: "inbox"},
	} {
		if err := st.UpsertFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}

	_, rawWork := mailengine.BuildRawMessage(mailengine.OutgoingMessage{
		FromEmail: "alice@work.example",
		To:        []string{"me@work.example"},
		Subject:   "Quarterly Report",
		Body:      "TOP_SECRET_BODY_DO_NOT_LOG",
		Attachments: []mailengine.OutgoingAttachment{
			{Filename: "summary.csv", ContentType: "text/csv", Data: []byte("metric,val\nrev,42\n")},
		},
	})
	parsedWork, _ := mailengine.ParseRawMessage(rawWork)
	m1 := mailengine.StoredMessage{
		ID:          mailengine.MessageStoreID("acc1", "INBOX", 1),
		AccountID:   "acc1",
		FolderID:    mailengine.FolderID("acc1", "INBOX"),
		FolderPath:  "INBOX",
		UID:         1,
		MessageID:   "work-1@example",
		Subject:     parsedWork.Subject,
		From:        parsedWork.From,
		To:          parsedWork.To,
		DateISO:     time.Now().Format(time.RFC3339),
		DateUnix:    time.Now().Unix(),
		BodyText:    parsedWork.BodyText,
		BodyFetched: true,
		Attachments: parsedWork.Attachments,
		Headers:     parsedWork.Headers,
		RawEML:      rawWork,
	}
	if err := st.UpsertMessage(ctx, m1); err != nil {
		t.Fatal(err)
	}

	m2 := mailengine.StoredMessage{
		ID:          mailengine.MessageStoreID("acc2", "INBOX", 1),
		AccountID:   "acc2",
		FolderID:    mailengine.FolderID("acc2", "INBOX"),
		FolderPath:  "INBOX",
		UID:         1,
		MessageID:   "priv-1@example",
		Subject:     "Private Banking",
		From:        "bank@home.example",
		DateISO:     time.Now().Format(time.RFC3339),
		DateUnix:    time.Now().Unix(),
		BodyText:    "Private account balance",
		BodyFetched: true,
	}
	if err := st.UpsertMessage(ctx, m2); err != nil {
		t.Fatal(err)
	}

	m3 := mailengine.StoredMessage{
		ID:          mailengine.MessageStoreID("acc3", "INBOX", 1),
		AccountID:   "acc3",
		FolderID:    mailengine.FolderID("acc3", "INBOX"),
		FolderPath:  "INBOX",
		UID:         1,
		MessageID:   "board-1@example",
		Subject:     "Board Minutes",
		From:        "chair@board.example",
		DateISO:     time.Now().Format(time.RFC3339),
		DateUnix:    time.Now().Unix(),
		BodyText:    "Board notes",
		BodyFetched: true,
	}
	if err := st.UpsertMessage(ctx, m3); err != nil {
		t.Fatal(err)
	}

	// Encrypted S/MIME message in allowed account must still be refused by ReadAttachmentNoDecrypt.
	mEnc := mailengine.StoredMessage{
		ID:          mailengine.MessageStoreID("acc1", "INBOX", 2),
		AccountID:   "acc1",
		FolderID:    mailengine.FolderID("acc1", "INBOX"),
		FolderPath:  "INBOX",
		UID:         2,
		MessageID:   "enc-1@example",
		Subject:     "Encrypted Mail",
		From:        "sec@work.example",
		DateISO:     time.Now().Format(time.RFC3339),
		DateUnix:    time.Now().Unix(),
		BodyFetched: true,
		Headers:     map[string]string{"content-type": "application/pkcs7-mime; smime-type=enveloped-data"},
		RawEML:      []byte("Content-Type: application/pkcs7-mime; name=smime.p7m\r\n\r\nCIPHERTEXT"),
	}
	if err := st.UpsertMessage(ctx, mEnc); err != nil {
		t.Fatal(err)
	}

	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load})
	saveDir := t.TempDir()
	srv := New(Options{
		Backend:           bc,
		LoadConfig:        load,
		AllowWrites:       true,
		AttachmentSaveDir: saveDir,
	})

	// Search without accountId: must only return acc1 (never leak acc2 or its total count!)
	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "search_messages", map[string]any{}),
		toolCallJSON(2, "get_message", map[string]any{"id": m1.ID}),
		toolCallJSON(3, "get_thread", map[string]any{"id": m1.ID}),
		toolCallJSON(4, "get_attachment", map[string]any{"messageId": m1.ID, "filename": "summary.csv"}),
		toolCallJSON(5, "save_attachment", map[string]any{"messageId": m1.ID, "filename": "summary.csv"}),
		toolCallJSON(6, "get_attachment", map[string]any{"messageId": mEnc.ID, "filename": "smime.p7m"}),
		toolCallJSON(7, "mark_message_read", map[string]any{"id": m1.ID, "read": true}),
	)

	if txt, isErr := resultText(t, resps[0]); isErr || strings.Contains(txt, "Private Banking") || !strings.Contains(txt, "Board Minutes") || !strings.Contains(txt, `"total": 3`) {
		t.Fatalf("SQLite multi-account search leaked disallowed account or count: err=%v %s", isErr, txt)
	}
	if txt, isErr := resultText(t, resps[3]); isErr || !strings.Contains(txt, "rev,42") {
		t.Fatalf("get_attachment failed: err=%v %s", isErr, txt)
	}
	if txt, isErr := resultText(t, resps[4]); isErr || !strings.Contains(txt, "summary.csv") {
		t.Fatalf("save_attachment failed: err=%v %s", isErr, txt)
	}
	if _, isErr := resultText(t, resps[5]); !isErr {
		t.Fatal("encrypted attachment must fail on real engine")
	}
	if txt, isErr := resultText(t, resps[6]); isErr {
		t.Fatalf("mark_message_read failed: %s", txt)
	}

	// Verify MCP activity entries recorded in SQLite under ActivityByMCP, without message body!
	entries, err := eng.ListActivity(ctx, mailengine.ActivityQuery{Source: mailengine.ActivityByMCP})
	if err != nil {
		t.Fatal(err)
	}
	wantKinds := map[string]bool{
		mailengine.ActivityMCPRead + "/get_message":     false,
		mailengine.ActivityMCPRead + "/get_thread":      false,
		mailengine.ActivityMCPRead + "/get_attachment":  false,
		mailengine.ActivityMCPRead + "/save_attachment": false,
		mailengine.ActivityRead + "/":                   false,
	}
	for _, e := range entries {
		if e.Source != mailengine.ActivityByMCP {
			t.Fatalf("expected ActivityByMCP, got %+v", e)
		}
		if strings.Contains(e.Subject, "TOP_SECRET_BODY") || strings.Contains(e.Target, "TOP_SECRET_BODY") {
			t.Fatalf("activity log leaked message body: %+v", e)
		}
		key := e.Kind + "/" + e.SourceName
		if _, ok := wantKinds[key]; ok {
			wantKinds[key] = true
		}
	}
	for k, seen := range wantKinds {
		if !seen {
			t.Fatalf("missing MCP activity entry %q in %+v", k, entries)
		}
	}
}

func TestMCPPDFTokenizerUnmatchedDelimsAndCMapCaps(t *testing.T) {
	// Regression: unmatched ')' / '{' / '}' inside PDF content stream must never loop forever.
	weirdPDF := makeMinimalPDF("BT ) {} ET\nBT ) {} (Still works) Tj ET", false)
	txt, enc, ok := extractPDFText(weirdPDF)
	if enc || !ok || txt != "Still works" {
		t.Fatalf("unexpected PDF result for unmatched delims: txt=%q enc=%v ok=%v", txt, enc, ok)
	}
	emptyWeirdPDF := makeMinimalPDF("BT ) {} ET", false)
	if _, _, ok := extractPDFText(emptyWeirdPDF); ok {
		t.Fatal("expected empty result for BT ) {} ET")
	}

	// Regression: ToUnicode CMap entry count cap.
	var cmapBuf strings.Builder
	cmapBuf.WriteString("beginbfrange\n")
	for lo := 0; lo < 70000; lo += 1000 {
		fmt.Fprintf(&cmapBuf, "<%04X> <%04X> <0041>\n", lo, lo+999)
	}
	cmapBuf.WriteString("endbfrange\n")
	cmap := parsePDFToUnicodeCMaps([][]byte{[]byte(cmapBuf.String())})
	if len(cmap) != maxPDFCMapEntries {
		t.Fatalf("CMap entry cap mismatch: got %d, want %d", len(cmap), maxPDFCMapEntries)
	}

	// Regression: CMap replacement value length cap (> 64 bytes skipped, <= 64 bytes kept).
	valStream := "beginbfchar\n" +
		"<00FF> <" + strings.Repeat("0042", 80) + ">\n" +
		"<00AA> <" + strings.Repeat("0058", 30) + ">\n" +
		"endbfchar\n"
	valMap := parsePDFToUnicodeCMaps([][]byte{[]byte(valStream)})
	if _, exists := valMap[0x00FF]; exists {
		t.Fatal("oversized CMap value (>64 bytes) must be skipped")
	}
	if got := valMap[0x00AA]; got != strings.Repeat("X", 30) {
		t.Fatalf("expected valid 30-byte CMap entry to be kept, got %q", got)
	}

	// Amplification test: 10,000 copies of <00AA> (expanding 60x -> 600KB) must cap at maxPDFExtractedBytes.
	ampMap := map[uint32]string{0x00AA: strings.Repeat("X", 60)}
	hugeHex := strings.Repeat("00AA", 10000)
	stream := []byte("BT <" + hugeHex + "> Tj ET")
	out := extractPDFContentStreamText(stream, ampMap, maxPDFExtractedBytes)
	if len(out) == 0 || len(out) > maxPDFExtractedBytes+64 {
		t.Fatalf("amplified PDF extraction out of bounds: len=%d max=%d", len(out), maxPDFExtractedBytes)
	}
}

func TestMCPLoadConfigErrorFailsClosed(t *testing.T) {
	eng := &scopedStubEngine{}
	failLoad := func() (config.Config, error) {
		return config.Config{}, fmt.Errorf("corrupt config.json")
	}
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: failLoad})
	srv := New(Options{
		Backend:     bc,
		LoadConfig:  failLoad,
		AllowDrafts: true,
		AllowWrites: true,
	})

	// Write tools must not be exposed when config load fails.
	for _, tool := range srv.Tools() {
		switch tool.Name {
		case "create_draft", "create_calendar_event", "mark_message_read", "move_message", "flag_message":
			t.Fatalf("write tool %q must not be exposed when LoadConfig fails", tool.Name)
		case "save_attachment":
			if tool.Annotations["readOnlyHint"] != false {
				t.Fatalf("save_attachment must have readOnlyHint=false, got %+v", tool.Annotations)
			}
		}
	}

	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "list_accounts", map[string]any{}),
		toolCallJSON(2, "search_messages", map[string]any{}),
		toolCallJSON(3, "get_message", map[string]any{"id": "m1"}),
		toolCallJSON(4, "create_draft", map[string]any{"to": []string{"a@b.example"}, "subject": "Hi", "body": "Body"}),
		toolCallJSON(5, "move_message", map[string]any{"id": "m1", "archive": true}),
	)
	if txt, isErr := resultText(t, resps[0]); isErr || strings.Contains(txt, "acc1") {
		t.Fatalf("failing LoadConfig must expose 0 accounts: err=%v %s", isErr, txt)
	}
	if txt, isErr := resultText(t, resps[1]); isErr || strings.Contains(txt, "Work Q4") {
		t.Fatalf("failing LoadConfig must expose 0 messages: err=%v %s", isErr, txt)
	}
	for i := 2; i <= 4; i++ {
		if _, isErr := resultText(t, resps[i]); !isErr {
			t.Fatalf("call %d must fail closed when LoadConfig returns error", i)
		}
	}
	if len(eng.drafts) != 0 || len(eng.actions) != 0 {
		t.Fatalf("failing LoadConfig mutated state: drafts=%d actions=%v", len(eng.drafts), eng.actions)
	}
}

func TestMCPCreateDraftUnknownAllowedAccountCannotDivert(t *testing.T) {
	// 1. MCP layer: allowedAccounts contains only a deleted/unknown ID -> must fail, never divert to another account.
	eng := &scopedStubEngine{}
	cfg := config.Default()
	cfg.Mailbox.ReadOnly = false
	cfg.MCP.RestrictAccounts = true
	cfg.MCP.AllowedAccounts = []string{"deleted-acc"}
	load := func() (config.Config, error) { return cfg, nil }
	bc := backend.New(backend.Options{Engine: eng, LoadConfig: load})
	srv := New(Options{Backend: bc, LoadConfig: load, AllowDrafts: true})

	resps := runMCPExchange(t, srv,
		toolCallJSON(1, "create_draft", map[string]any{"to": []string{"a@b.example"}, "subject": "Hi", "body": "Body"}),
		toolCallJSON(2, "create_draft", map[string]any{"accountId": "deleted-acc", "to": []string{"a@b.example"}, "subject": "Hi", "body": "Body"}),
	)
	for i, r := range resps {
		if txt, isErr := resultText(t, r); !isErr {
			t.Fatalf("call %d with deleted/unknown allowed account MUST fail, got: %s", i, txt)
		}
	}
	if len(eng.drafts) != 0 {
		t.Fatalf("draft must not be created for unknown account: %+v", eng.drafts)
	}

	// 2. Engine layer: pickOutgoingAccount must return not_found for an explicit unknown accountID
	// instead of silently falling back to the first enabled account.
	realCfg := config.Default()
	realCfg.Mailbox.ReadOnly = false
	realCfg.Direct.Accounts = []config.DirectAccount{
		{ID: "acc1", Name: "Work", Email: "me@work.example", Enabled: true},
	}
	realEng, err := mailengine.New(mailengine.Options{
		DBPath:       filepath.Join(t.TempDir(), "compose-scope.db"),
		ConfigLoader: func() (config.Config, error) { return realCfg, nil },
		ConfigSaver:  func(c config.Config) error { realCfg = c; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = realEng.Close() }()

	_, err = realEng.Call(context.Background(), "compose.draft", backend.ComposeRequest{
		AccountID: "deleted-acc",
		To:        []string{"bob@example.com"},
		Subject:   "Should fail",
		Body:      "Hello",
	})
	if err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("expected not_found error for unknown accountID in compose.draft, got: %v", err)
	}
}
