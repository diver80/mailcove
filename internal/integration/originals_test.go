//go:build integration

package integration

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// A mail older than the limit for originals is synced without its original and gets it from the
// server again when it is needed, also after the server was unreachable for a while.
func TestOldMailFetchesItsOriginalFromTheServer(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		user := srv.newUser(t, "originals")
		provisionUser(t, srv, user)
		long := time.Now().AddDate(0, 0, -200)
		old, offline, recent := newMail(user, "Old report"), newMail(user, "Old while offline"), newMail(user, "Fresh report")
		old.Date, old.Body = long, "The figures of last summer."
		offline.Date, offline.Body = long.Add(time.Hour), "Asked for without a connection."
		appendRaw(t, srv, user, "INBOX", nil, old, offline, recent)

		proxy := newFaultProxy(t, srv.IMAP)
		h := newHarness(t)
		in := accountInput(t, srv, user)
		in.IMAPPort = proxy.port()
		acc := h.addAccount(srv, in)
		h.sync(acc.ID)
		inbox := h.folderByType(acc.ID, "inbox")
		ctx := ctxT(t, 3*time.Minute)

		stored := func(m testMail) []byte {
			t.Helper()
			sm, err := h.eng.Store().GetMessage(ctx, h.messageBySubject(acc.ID, inbox.ID, m.Subject).ID)
			if err != nil {
				t.Fatalf("%s: %v", m.Subject, err)
			}
			body := m.Body
			if body == "" {
				body = "Body of " + m.Subject
			}
			if !sm.BodyFetched || !strings.Contains(sm.BodyText, body) {
				t.Fatalf("%s is not readable offline: fetched=%v text=%q", m.Subject, sm.BodyFetched, sm.BodyText)
			}
			return sm.RawEML
		}
		if len(stored(recent)) == 0 {
			t.Fatal("the recent mail was synced without its original")
		}
		if n := len(stored(old)); n != 0 {
			t.Fatalf("the old mail was synced with its original (%d bytes)", n)
		}

		// Needed: fetched from the server, byte for byte, and kept.
		src, err := h.eng.ReadMessageSource(ctx, h.messageBySubject(acc.ID, inbox.ID, old.Subject).ID)
		if err != nil {
			t.Fatalf("source of the old mail: %v", err)
		}
		if !strings.Contains(src.RawSource, old.MessageID) || !strings.Contains(src.RawSource, old.Body) {
			t.Fatalf("not the old mail: %q", src.RawSource)
		}
		if got, want := stored(old), fetchRaw(t, srv, user, "INBOX", old.Subject); !bytes.Equal(got, want) {
			t.Fatalf("the kept original differs from the server's:\n%q\n%q", got, want)
		}

		// Without a connection the user learns why, and it works again afterwards.
		proxy.setDown(true)
		offID := h.messageBySubject(acc.ID, inbox.ID, offline.Subject).ID
		if _, err := h.eng.ReadMessageSource(ctx, offID); backend.ErrorCode(err) != backend.ErrCodeOriginalUnavailable {
			t.Fatalf("offline: want %s, got %v", backend.ErrCodeOriginalUnavailable, err)
		}
		if n := len(stored(offline)); n != 0 {
			t.Fatalf("offline: %d bytes of an original appeared", n)
		}
		proxy.setDown(false)
		waitFor(t, time.Minute, "the original after the connection is back", func() (bool, string) {
			src, err := h.eng.ReadMessageSource(ctx, offID)
			if err != nil {
				return false, err.Error()
			}
			return strings.Contains(src.RawSource, offline.Body), "body missing"
		})
	})
}
