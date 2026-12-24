//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"
)

// A server with a self-signed certificate (Proton Bridge, home servers) is refused until the
// user pins its exact SHA-256 fingerprint; system-CA verification is not weakened for anyone
// else, and a wrong pin is refused too.
func TestSelfSignedIMAPSNeedsExactFingerprintPin(t *testing.T) {
	forEachServer(t, false, func(t *testing.T, srv mailServer) {
		if srv.IMAPS == "" {
			t.Skipf("no implicit-TLS IMAP endpoint configured for %s", srv.Name)
		}
		user := srv.newUser(t, "tls")
		provisionUser(t, srv, user)
		appendRaw(t, srv, user, "INBOX", nil, newMail(user, "Over TLS"))

		h := newHarness(t)
		in := accountInput(t, srv, user)
		in.IMAPHost, in.IMAPPort = splitHostPort(t, srv.IMAPS)
		in.IMAPTLS = "tls"
		ctx := ctxT(t, time.Minute)

		res := h.eng.TestAccount(ctx, in, srv.password)
		if res.IMAPOK {
			t.Fatal("a self-signed certificate was accepted without a pin")
		}
		if res.IMAPUntrusted == nil || len(res.IMAPUntrusted.Fingerprint) != 64 {
			t.Fatalf("no certificate details offered for pinning: %+v (%s)", res.IMAPUntrusted, res.IMAPError)
		}
		fp := res.IMAPUntrusted.Fingerprint

		wrong := in
		wrong.TrustedCertFingerprints = []string{strings.Repeat("0", 64)}
		if r := h.eng.TestAccount(ctx, wrong, srv.password); r.IMAPOK {
			t.Fatal("a wrong pin was accepted")
		}

		in.TrustedCertFingerprints = []string{fp}
		acc := h.addAccount(srv, in)
		h.sync(acc.ID)
		h.messageBySubject(acc.ID, h.folderByType(acc.ID, "inbox").ID, "Over TLS")
	})
}
