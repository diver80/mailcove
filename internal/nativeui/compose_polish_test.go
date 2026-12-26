package nativeui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

func TestDetectMissingAttachmentKeyword(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"de_anhang", "Hallo,\nanbei die gewünschte Datei.\nViele Grüße", "anbei"},
		{"de_angehaengt", "Ich habe das PDF angehängt.", "angehängt"},
		{"en_attached", "Hi Alex,\nPlease find the invoice attached.", "attached"},
		{"ignore_quote", "Alles klar, danke!\n\nAm 20.11.2026 schrieb Bob:\n> Please see attached PDF.", ""},
		{"ignore_sig", "Bis morgen!\n\n-- \nMax Muster\nAnhang: Disclaimer", ""},
		{"no_match", "Hallo, wir telefonieren morgen um 10 Uhr.", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectMissingAttachmentKeyword(extractComposeUserTextOnly(tc.body))
			if !strings.EqualFold(got, tc.want) {
				t.Fatalf("got %q, want %q for body %q", got, tc.want, tc.body)
			}
		})
	}
}

func TestSignaturePositionAndCustomHTML(t *testing.T) {
	cfg := config.Default()
	cfg.Direct.Accounts = []config.DirectAccount{
		{
			ID:                "acc-1",
			Email:             "alex@example.com",
			Signature:         "Alex Example\nExample GmbH",
			SignatureHTML:     `<p><b>Alex</b> Example</p><script>alert(1)</script>`,
			SignaturePosition: "below",
		},
	}
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	plain, customHTML, below := app.composeSignatureParts("acc-1", "alex@example.com")
	if !below || !strings.Contains(plain, "Alex Example") || !strings.Contains(customHTML, "<b>Alex</b>") {
		t.Fatalf("unexpected signature parts: plain=%q html=%q below=%v", plain, customHTML, below)
	}
	sigBlock := composeSignatureBlockHTMLFromParts(plain, customHTML)
	if strings.Contains(sigBlock, "<script>") || !strings.Contains(sigBlock, `data-mdv-sig="1"`) || !strings.Contains(sigBlock, "<b>Alex</b>") {
		t.Fatalf("unexpected sanitized signature block: %s", sigBlock)
	}

	plainComposed := appendAccountSignatureWithQuote("Danke!", plain, "\n\nAm Montag schrieb Bob:\n> Hi", true)
	sigIdx := strings.Index(plainComposed, "-- \nAlex Example")
	quoteIdx := strings.Index(plainComposed, "> Hi")
	if sigIdx < 0 || quoteIdx < 0 || sigIdx < quoteIdx {
		t.Fatalf("expected signature below quote, got:\n%s", plainComposed)
	}

	htmlComposed := buildComposeEditorInitialHTMLWithSig("Danke!", sigBlock, true, "", "", nil, "Am Montag schrieb Bob:\n> Hi")
	hSigIdx := strings.Index(htmlComposed, `data-mdv-sig="1"`)
	hQuoteIdx := strings.Index(htmlComposed, `data-mdv-quote="1"`)
	if hSigIdx < 0 || hQuoteIdx < 0 || hSigIdx < hQuoteIdx {
		t.Fatalf("expected HTML signature after blockquote when belowQuote=true, got:\n%s", htmlComposed)
	}
}

func TestExtractHTMLBodyInnerAndTruncateUTF8(t *testing.T) {
	full := `<!doctype html><html><head><meta charset="utf-8"></head><body style="color:#111;"><p>Hallo Welt</p></body></html>`
	got := extractHTMLBodyInner(full)
	if got != `<p>Hallo Welt</p>` {
		t.Fatalf("extractHTMLBodyInner got %q", got)
	}
	raw := []byte("äöü€€")
	cut, truncated := truncateUTF8Bytes(raw, 7) // lands mid-'€'
	if !truncated || string(cut) != "äöü" {
		t.Fatalf("truncateUTF8Bytes mid-rune failed: truncated=%v got=%q", truncated, string(cut))
	}
}

func TestComposeTemplatesSaveInsertAndDelete(t *testing.T) {
	cfg := config.Default()
	app := NewApp(Options{
		ConfigLoader: func() (config.Config, error) { return cfg, nil },
		ConfigSaver:  func(c config.Config) error { cfg = c; return nil },
		Store:        triage.NewStoreAt(t.TempDir()),
	})
	if !app.saveNewComposeTemplate("Eingangsbestätigung", "Rückmeldung zu Ihrer Anfrage", "Vielen Dank für Ihre Nachricht.") {
		t.Fatalf("expected saveNewComposeTemplate to succeed")
	}
	if len(app.cfg.App.ComposeTemplates) != 1 {
		t.Fatalf("expected 1 saved template, got %d", len(app.cfg.App.ComposeTemplates))
	}
	tpl := app.cfg.App.ComposeTemplates[0]

	app.OpenComposeNew()
	app.insertComposeTemplate(tpl)
	if app.composeSubject != "Rückmeldung zu Ihrer Anfrage" || !strings.Contains(app.composeBody, "Vielen Dank für Ihre Nachricht.") {
		t.Fatalf("expected inserted template in compose, subj=%q body=%q", app.composeSubject, app.composeBody)
	}

	app.deleteComposeTemplate(tpl.ID)
	if len(app.cfg.App.ComposeTemplates) != 0 {
		t.Fatalf("expected template deleted, got %+v", app.cfg.App.ComposeTemplates)
	}
}

func TestComposeDecryptedBackupAndMultiDayCalendarLayout(t *testing.T) {
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return config.Default(), nil }})
	app.OpenComposeNew()
	app.composeHasDecrypted = true
	b := app.captureComposeBackup()
	if !b.HasDecrypted {
		t.Fatal("captureComposeBackup must preserve HasDecrypted")
	}
	app.composeHasDecrypted = false
	app.restoreComposeFromBackup(b)
	if !app.composeHasDecrypted {
		t.Fatal("restoreComposeFromBackup must restore HasDecrypted")
	}

	// RunComposeAI must refuse when composeHasDecrypted is set.
	app.engineReady = true
	app.RunComposeAI(context.Background(), "polish", "")
	if app.composeAIError == "" {
		t.Fatal("RunComposeAI must block decrypted content from being sent to AI")
	}

	// Multi-day all-day event (exclusive end) and overnight timed event span all overlapped days.
	allDay := backend.CalendarEvent{AllDay: true, Start: "2026-05-01", End: "2026-05-04"}
	if got := strings.Join(eventDayKeys(allDay), ","); got != "2026-05-01,2026-05-02,2026-05-03" {
		t.Fatalf("all-day keys = %q", got)
	}
	overnight := backend.CalendarEvent{Start: "2026-05-01T23:45", End: "2026-05-02T01:30"}
	if got := strings.Join(eventDayKeys(overnight), ","); got != "2026-05-01,2026-05-02" {
		t.Fatalf("overnight keys = %q", got)
	}
	d1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.Local)
	blocks := layoutDayEvents([]backend.CalendarEvent{overnight}, d1)
	if len(blocks) != 1 || blocks[0].startMin != 23*60+45 || blocks[0].endMin != 24*60 {
		t.Fatalf("late-night startMin/endMin shifted unexpectedly: %+v", blocks)
	}
	d2 := time.Date(2026, 5, 2, 0, 0, 0, 0, time.Local)
	blocks2 := layoutDayEvents([]backend.CalendarEvent{overnight}, d2)
	if len(blocks2) != 1 || blocks2[0].startMin != 0 || blocks2[0].endMin != 90 {
		t.Fatalf("overnight continuation on day 2 wrong: %+v", blocks2)
	}
}
