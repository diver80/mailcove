package nativeui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/copilot"
	"github.com/diver80/mailcove/internal/smime"
)

func TestComposeSnippets(t *testing.T) {
	keys := []composeSnippetKey{{ID: "1", Alias: composeSnippetAlias("Meeting – Follow-up!")}, {ID: "2", Alias: "meet"}, {ID: "3", Alias: "größe"}}
	if keys[0].Alias != "meeting-follow-up" {
		t.Fatalf("alias %q", keys[0].Alias)
	}
	for typed, want := range map[string]string{"meet": "2", "Meeti": "1", "me": "", "grö": "3", "x": "", "": ""} {
		if got := matchComposeSnippet(keys, typed); got != want {
			t.Errorf("%q: %q, want %q", typed, got, want)
		}
	}
	for body, want := range map[string]string{"Hi ;meet": "meet", ";a-b": "a-b", "a;meet": "", "Hi ;": "", "x\n;ö": "ö"} {
		if _, got, _ := snippetBeforeCaret([]rune(body), len([]rune(body))); got != want {
			t.Errorf("%q: %q, want %q", body, got, want)
		}
	}
	app, _, _ := keymapApp(t)
	app.cfg.App.ComposeTemplates = []config.ComposeTemplate{{ID: "t1", Name: "Danke", Body: "Vielen Dank!"}}
	app.OpenComposeNew()
	app.composeEditor = nil
	app.composeBody = "Hallo ;da Ende"
	if !app.expandComposeSnippet(9, 9) || !strings.HasPrefix(app.composeBody, "Hallo") || !strings.Contains(app.composeBody, "Vielen Dank!") || strings.Contains(app.composeBody, ";da") || !strings.Contains(app.composeBody, "Ende") {
		t.Fatalf("%q", app.composeBody)
	}
	if app.expandComposeSnippet(2, 2) {
		t.Fatal("Tab without an alias is a plain Tab")
	}
}

func TestAlwaysBCCFollowsTheAccount(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.cfg.Direct.Accounts = []config.DirectAccount{{ID: "acc1", Email: "a@x.de", AlwaysBCC: "crm@x.de"}, {ID: "acc2", Email: "b@x.de", AlwaysBCC: "log@y.de, eve@z.de"}}
	app.accounts = []backend.Account{{ID: "acc1", Name: "A"}, {ID: "acc2", Name: "B"}}
	app.composeBCC = app.accountAlwaysBCC("acc1") + ", Eve <eve@z.de>"
	app.moveAlwaysBCC("acc1", "acc2")
	if app.composeBCC != `"Eve" <eve@z.de>, log@y.de` {
		t.Fatalf("%q", app.composeBCC)
	}
	app.OpenComposeReply(&backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1", AccountID: "acc1", From: "Ann <ann@x.de>", Subject: "Q"}}, "")
	if app.composeBCC != "crm@x.de" {
		t.Fatalf("reply has BCC %q", app.composeBCC)
	}
}

func TestSendAndArchiveButton(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.opts.Direct = &msCalDirect{}
	app.cfg.Direct.Accounts = []config.DirectAccount{{ID: "acc1", Email: "me@x.de", Enabled: true}}
	msg := &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1", MessageID: "m1@x", AccountID: "acc1", From: "Ann <ann@x.de>", Subject: "Q", InInbox: true}}
	app.OpenComposeReply(msg, "Ja")
	app.composeEditor = nil
	tt := ui.NewTester(app.RenderComposeWindow, 900, 680)
	tt.Frame()
	if _, ok := tt.Find("Senden & archivieren"); !ok {
		t.Fatalf("%v", tt.Texts())
	}
	app.composeSendArchive(true)
	if !app.composeSendArmed() || app.buildComposeReq(false).ArchiveMessageID != "m1" {
		t.Fatal("the first press arms Send & archive")
	}
	// Changing to plain Send needs two presses again and archives nothing.
	app.composeSendKey(true)
	if !app.composeSendArmed() || app.composeArchive || app.buildComposeReq(false).ArchiveMessageID != "" || app.composeBusy {
		t.Fatal("Send after Send & archive only arms")
	}
	app.restoreComposeFromBackup(app.captureComposeBackup())
	if !app.composeCanArchive() {
		t.Fatal("gone after taking the mail back")
	}
	msg2 := *msg
	msg2.InInbox = false
	app.composeSourceMsg = &msg2
	if app.composeCanArchive() {
		t.Fatal("nothing to archive outside the inbox")
	}
}

func TestCitationsBecomeLinks(t *testing.T) {
	app, loop, _ := keymapApp(t)
	app.chatRefs = []copilot.MailRef{{N: 1, ID: "m1", Subject: "Eins"}, {N: 2, ID: "m2", Subject: "Zwei"}}
	link := func(n string) string { return `[\[` + n + `\]](mailcove-mail:` + n + `)` }
	for in, want := range map[string]string{
		"Ja [1], nein [1, 2].":      "Ja " + link("1") + ", nein " + link("1") + ", " + link("2") + ".",
		"Unbekannt [7] und [1, 7]":  "Unbekannt [7] und [1, 7]",
		"`a[1]` [1](http://x) ![9]": "`a[1]` [1](http://x) ![9]", "Danke![1]": "Danke! " + link("1"),
		"```\n[1]\n```\n[2]": "```\n[1]\n```\n" + link("2"),
		"[1]: http://x":      "[1]: http://x",
	} {
		if got := app.linkCitations(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	app.chatEntries = []ChatEntry{{ID: "a1", Role: "assistant", Content: "Ann wartet [2]."}}
	tt := ui.NewTester(func() { app.renderCitedMails(app.chatEntries[0]) }, 380, 200)
	tt.Frame()
	if _, ok := tt.Find("Zwei"); !ok {
		t.Fatalf("%v", tt.Texts())
	}
	app.aiAnswerLink("mailcove-mail:2")
	if !loop.waitUntil(t, 2*time.Second, func() bool { return app.selectedID == "m2" }) {
		t.Fatalf("selected %q", app.selectedID)
	}
	app.openCitation(context.Background(), "9") // unknown: nothing
	if app.selectedID != "m2" {
		t.Fatal("an unknown number opened something")
	}
}

type keysDirect struct {
	msCalDirect
	certs []smime.CertInfo
}

func (f *keysDirect) ListSMIMEContacts() []smime.CertInfo   { return f.certs }
func (f *keysDirect) ListSMIMEIdentities() []smime.CertInfo { return nil }

func TestEncryptedReplyLeavesOutAlwaysBCCWithoutKey(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.accounts = []backend.Account{{ID: "acc1", Name: "A"}}
	app.cfg.Direct.Accounts = []config.DirectAccount{{ID: "acc1", Email: "a@x.de", AlwaysBCC: "crm@x.de, log@x.de"}}
	app.opts.Direct = &keysDirect{certs: []smime.CertInfo{{Email: "ann@x.de"}, {Email: "log@x.de"}}}
	msg := &backend.MessageDetail{MessageHeader: backend.MessageHeader{ID: "m1", AccountID: "acc1", From: "Ann <ann@x.de>", Subject: "Q"}}
	msg.Security.Encrypted = true
	app.OpenComposeReply(msg, "")
	if !app.composeEncrypt || app.composeBCC != "log@x.de" {
		t.Fatalf("encrypt=%v bcc=%q", app.composeEncrypt, app.composeBCC)
	}
	// Somebody in CC without a key: not encrypted, so everybody gets their copy.
	app.discardCompose()
	msg.CC = []string{"nokey@x.de"}
	app.OpenComposeReplyAll(msg, "")
	if app.composeEncrypt || app.composeBCC != "crm@x.de, log@x.de" || app.composeBCCLeft != "" {
		t.Fatalf("reply all: encrypt=%v bcc=%q left=%q", app.composeEncrypt, app.composeBCC, app.composeBCCLeft)
	}
}
