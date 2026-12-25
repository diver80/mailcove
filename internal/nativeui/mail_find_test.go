package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
)

func longMail(id string) string {
	var b strings.Builder
	for i := range 90 {
		if i%30 == 10 {
			fmt.Fprintf(&b, "Zeile %d: Rechnung hier\\n\\n", i)
		} else {
			fmt.Fprintf(&b, "Zeile %d ohne Treffer\\n\\n", i)
		}
	}
	return `{"id":"` + id + `","messageId":"` + id + `@x","accountId":"acc1","folder":"INBOX","subject":"Betreff","from":"Alice <alice@acme.de>","bodyText":"` + b.String() + `","read":true}`
}

func TestFindInOpenMail(t *testing.T) {
	for _, width := range []float32{1380, 400} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			app, loop, st := keymapApp(t)
			st.rpc.mu.Lock()
			st.rpc.getJSON = longMail("m1")
			st.rpc.answers = map[string]string{"messages.conversation": `{"threadId":"t","messages":[
				{"id":"m1","messageId":"m1@x","subject":"Betreff","from":"Alice <alice@acme.de>"},
				{"id":"m0","messageId":"m0@x","subject":"Betreff","from":"Bob <bob@acme.de>","snippet":"Rechnung im Anriss"}]}`}
			st.rpc.mu.Unlock()
			phone := width < 700
			if phone {
				app.winW = width
			}
			tt := ui.NewTester(app.RenderMain, width, 800)
			tt.Frame()
			if !phone {
				tt.Key(ui.Cmd, ui.KeyF)
				tt.Frame()
				if app.find.open || app.sigs.focusedPtr != &app.searchQuery {
					t.Fatal("without an open mail the key goes to the search field")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
			}
			app.SelectMessage(st.ctx, "m1")
			if phone {
				app.phoneRouter().Push(phoneRouteMail)
			}
			if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedMsg != nil && app.conversationSize("m1") == 2 }) {
				t.Fatal("mail not loaded")
			}
			frames := func() {
				for range 4 {
					tt.Frame()
				}
			}
			frames()
			if phone {
				app.phone.more = true
				app.notifyUI()
				frames()
				if !tt.HasText("In dieser Mail suchen") {
					t.Fatalf("no find in the sheet: %v", tt.Texts())
				}
				app.phone.more = false
				app.findInMail()
				app.notifyUI()
			} else {
				tt.Key(ui.Cmd, ui.KeyF)
			}
			frames()
			tt.Type("rech")
			frames()
			app.notifyUI() // new mail arrives while typing
			frames()
			tt.Type("nung")
			frames()
			expect := func(want string) {
				t.Helper()
				if !tt.HasExactText(want) {
					t.Fatalf("no %q in %v", want, slices.DeleteFunc(tt.Texts(), func(s string) bool { return strings.HasPrefix(s, "Zeile") }))
				}
			}
			if app.find.query != "rechnung" {
				t.Fatalf("typed %q", app.find.query)
			}
			expect("1 von 3")
			if app.searchQuery != "" || app.selectedID != "m1" || len(app.messages) != 3 {
				t.Fatal("finding changed the list")
			}
			scroll := ensureScroll(&app.widgets.inspectorScroll)
			if phone {
				scroll = app.scrollState("ph-mail-scroll")
			}
			first := scroll.Y()
			tt.Key(0, ui.KeyEnter)
			frames()
			expect("2 von 3")
			second := scroll.Y()
			if second <= first {
				t.Fatalf("the next match did not scroll: %v → %v", first, second)
			}
			app.notifyUI()
			frames()
			if app.find.away.Peek() || scroll.Y() != second {
				t.Fatalf("a redraw at the match: away %v, %v → %v", app.find.away.Peek(), second, scroll.Y())
			}
			// Scrolled away, a redraw does not jump back.
			scroll.ScrollTo(0, 0)
			frames()
			app.notifyUI()
			frames()
			if scroll.Y() != 0 {
				t.Fatalf("a redraw scrolled back to the match: %v", scroll.Y())
			}
			tt.Key(0, ui.KeyEnter)
			frames()
			expect("3 von 3")
			if scroll.Y() <= second {
				t.Fatalf("the last match: %v", scroll.Y())
			}
			tt.Key(0, ui.KeyEnter)
			frames()
			expect("1 von 3")
			tt.Key(ui.Shift, ui.KeyEnter)
			frames()
			expect("3 von 3")
			tt.Key(ui.Cmd, ui.KeyG)
			frames()
			expect("1 von 3")

			// The folded mail counts once unfolded.
			st.rpc.mu.Lock()
			st.rpc.getJSON = `{"id":"m0","messageId":"m0@x","accountId":"acc1","subject":"Betreff","from":"Bob <bob@acme.de>","bodyText":"Die Rechnung von Bob","read":true}`
			st.rpc.mu.Unlock()
			r, ok := tt.Find("Auch in 1 weiteren Mails der Unterhaltung suchen")
			if !ok {
				t.Fatal("no button to unfold")
			}
			tt.ClickAt(pt(r.X+r.W/2, r.Y+r.H/2))
			if !loop.waitUntil(t, 5*time.Second, func() bool { it := app.conversation.open["m0"]; return it != nil && it.detail != nil }) {
				t.Fatal("not unfolded")
			}
			frames()
			expect("1 von 4")

			// Nothing found, then closed with the mail still open.
			app.findInMail()
			app.notifyUI()
			frames()
			tt.Type("gibtsnicht")
			frames()
			expect("Keine Treffer")
			tt.Key(0, ui.KeyEscape)
			frames()
			if app.find.open || app.selectedID != "m1" {
				t.Fatalf("Escape: open %v, mail %q", app.find.open, app.selectedID)
			}
			// Closing the mail ends the search: opened again, it starts without the bar.
			app.findInMail()
			app.notifyUI()
			frames()
			if phone {
				app.phoneRouter().Back()
			} else {
				app.selectedID, app.selectedMsg = "", nil
				app.notifyUI()
			}
			frames()
			app.SelectMessage(st.ctx, "m1")
			if phone {
				app.phoneRouter().Push(phoneRouteMail)
			}
			if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedMsg != nil }) {
				t.Fatal("mail not opened again")
			}
			frames()
			if app.find.open {
				t.Fatal("the bar is back")
			}
			if !phone {
				tt.Key(0, ui.KeyJ)
				loop.drain()
				frames()
				if app.selectedID != "m2" {
					t.Fatalf("single keys after closing: %q", app.selectedID)
				}
			}
		})
	}
}

func TestMuteAndBlockFromTheKeyboardAndMenus(t *testing.T) {
	app, loop, st := keymapApp(t)
	st.rpc.mu.Lock()
	st.rpc.getJSON = `{"id":"m1","messageId":"m1@x","accountId":"acc1","folder":"INBOX","subject":"Eins","from":"Alice <alice@acme.de>","bodyText":"Hallo","unread":true}`
	st.rpc.answers = map[string]string{"messages.mute": `{"ids":["m1"]}`, "senders.block": `{"changed":true}`}
	st.rpc.mu.Unlock()
	tt := ui.NewTester(app.RenderMain, 1380, 860)
	tt.Frame()
	open := func() {
		t.Helper()
		app.SelectMessage(st.ctx, "m1")
		if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedMsg != nil && app.selectedMsg.ID == "m1" }) {
			t.Fatal("mail not loaded")
		}
		tt.Frame()
	}
	open()
	if !app.canBlockSender(app.selectedMsg) {
		t.Fatal("the sender cannot be blocked")
	}
	// In a list that keeps muted mails, Undo clears the open mail too.
	app.navID = "recent"
	app.setMailsMuted(st.ctx, []string{"m1"}, true)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.visibleUndo() != nil }) || app.selectedMsg == nil || !app.selectedMsg.Muted {
		t.Fatal("the open mail must show as muted")
	}
	app.PerformUndo(st.ctx)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedMsg != nil && !app.selectedMsg.Muted }) {
		t.Fatal("after Undo the open mail must not show as muted")
	}
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.undoBusy }) {
		t.Fatal("undo still runs")
	}
	app.navID = "focus"
	app.setSenderBlocked(st.ctx, app.selectedMsg, true)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.visibleUndo() != nil }) {
		t.Fatal("no undo for blocking")
	}
	if p := st.rpc.lastParams("senders.block"); p["blocked"] != true || p["accountId"] != "acc1" || !strings.Contains(p["sender"].(string), "alice@acme.de") {
		t.Fatalf("block: %v", p)
	}
	if app.selectedMsg == nil || !app.selectedMsg.SenderBlocked || app.blockLabel(app.selectedMsg) != "Absender nicht mehr blockieren" {
		t.Fatal("the menu must offer to unblock")
	}
	app.PerformUndo(st.ctx)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.undoBusy }) || st.rpc.lastParams("senders.block")["blocked"] != false {
		t.Fatalf("undo: %v", st.rpc.lastParams("senders.block"))
	}

	tt.Frame()
	tt.Key(0, ui.KeyM)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return app.selectedID != "m1" && app.visibleUndo() != nil }) {
		t.Fatalf("muting in Focus must open the next mail, still %q", app.selectedID)
	}
	if p := st.rpc.lastParams("messages.mute"); p["muted"] != true {
		t.Fatalf("mute: %v", p)
	}
	app.PerformUndo(st.ctx)
	if !loop.waitUntil(t, 5*time.Second, func() bool { return !app.undoBusy }) || st.rpc.lastParams("messages.mute")["muted"] != false {
		t.Fatalf("undo: %v", st.rpc.lastParams("messages.mute"))
	}
	if p := st.rpc.lastParams("messages.list"); !loop.waitUntil(t, 5*time.Second, func() bool { p = st.rpc.lastParams("messages.list"); return p["excludeMuted"] == true }) {
		t.Fatalf("Focus asks for muted mails: %v", p)
	}

	app.readOnly = true
	if app.canBlockSender(&backend.MessageDetail{MessageHeader: backend.MessageHeader{From: "a@b.de"}}) {
		t.Fatal("blocking in read-only mode")
	}
}

func TestMutedMailRaisesNoAlert(t *testing.T) {
	app, _, _ := keymapApp(t)
	app.notifyEnabled = true
	before := len(app.recentAlerts)
	app.notifyNewMail([]backend.MessageHeader{{ID: "n1", AccountID: "acc1", From: "x@y.de", Subject: "Re: Lärm", Muted: true}})
	if len(app.recentAlerts) != before {
		t.Fatalf("alerts: %v %v", app.recentAlerts, before)
	}
	app.notifyNewMail([]backend.MessageHeader{{ID: "n2", AccountID: "acc1", From: "x@y.de", Subject: "Neu"}})
	if len(app.recentAlerts) != before+1 {
		t.Fatal("another mail must still alert")
	}
}
