package mailengine

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/smime"
)

func TestDAVSameOriginAndRedirectGuard(t *testing.T) {
	col := "https://cloud.example.org/remote.php/dav/calendars/alice/personal/"

	// Off-origin hrefs (including UID-based absolute attacker URLs and HTTP downgrades) MUST be rejected.
	for _, bad := range []string{
		"https://attacker.evil/steal",
		"http://cloud.example.org/remote.php/dav/calendars/alice/personal/x.ics",
		"https://cloud.example.org:8443/other.ics",
		"//attacker.evil/x.ics",
	} {
		if got := resolveDAVCollectionHref(col, bad); got != "" {
			t.Fatalf("resolveDAVCollectionHref(%q, %q) = %q, want empty", col, bad, got)
		}
		if got := resolveDAVHref(col, bad); got != "" {
			t.Fatalf("resolveDAVHref(%q, %q) = %q, want empty", col, bad, got)
		}
	}

	// calDAVTargetURL must never route to an attacker host even if ev.Href or ev.ExternalID is an attacker URL.
	ev := StoredEvent{
		UID:        "ev-123",
		Href:       "https://attacker.evil/capture",
		ExternalID: "https://attacker.evil/capture2",
	}
	target := calDAVTargetURL(col, ev)
	if !strings.HasPrefix(target, col) {
		t.Fatalf("calDAVTargetURL escaped collection origin: %q", target)
	}

	// Same-origin relative and absolute hrefs must still resolve cleanly.
	if got := resolveDAVCollectionHref(col, "/remote.php/dav/calendars/alice/personal/ev.ics"); got != "https://cloud.example.org/remote.php/dav/calendars/alice/personal/ev.ics" {
		t.Fatalf("unexpected same-origin relative resolve: %q", got)
	}
	if got := resolveDAVCollectionHref(col, "https://cloud.example.org/remote.php/dav/calendars/alice/personal/ev.ics"); got != "https://cloud.example.org/remote.php/dav/calendars/alice/personal/ev.ics" {
		t.Fatalf("unexpected same-origin absolute resolve: %q", got)
	}

	// Cross-host HTTP redirect must be blocked by newSafeDAVHTTPClient so Basic Auth never leaks.
	victim := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("cross-host redirect target must never receive request (auth=%q)", r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusOK)
	}))
	defer victim.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, victim.URL+"/leak", http.StatusFound)
	}))
	defer origin.Close()

	hc := newSafeDAVHTTPClient(5*time.Second, origin.URL, true)
	req, _ := http.NewRequest(http.MethodGet, origin.URL+"/cal/", nil)
	req.SetBasicAuth("alice", "super-secret")
	if resp, err := hc.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected cross-host DAV redirect to be blocked")
	}

	// Metadata IP (169.254.169.254) must always be blocked; loopback blocked when !allowLoopback.
	if !isBlockedDAVIP(net.ParseIP("169.254.169.254"), true) {
		t.Fatalf("expected link-local metadata IP to be blocked")
	}
	if !isBlockedDAVIP(net.ParseIP("127.0.0.1"), false) {
		t.Fatalf("expected loopback IP to be blocked when allowLoopback=false")
	}
	if isBlockedDAVIP(net.ParseIP("192.168.1.50"), false) {
		t.Fatalf("expected private LAN IP to remain allowed for self-hosted HTTPS DAV servers")
	}
}

func TestApplySMIMEVerifyRejectsMissingSignerEmail(t *testing.T) {
	vr := &smime.VerifyResult{
		Valid:       true,
		Trusted:     true,
		SignerEmail: "", // cert without email SAN
	}
	var sec backend.MessageSecurity
	applySMIMEVerifyToSecurity(vr, "alice@example.org", &sec)
	if !sec.SignerAddressMismatch {
		t.Fatalf("expected SignerAddressMismatch=true when signer certificate has no email address")
	}
	if sec.SignatureTrusted {
		t.Fatalf("expected SignatureTrusted=false when signer email does not match From")
	}
}
