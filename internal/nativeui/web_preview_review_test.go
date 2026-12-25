package nativeui

import (
	"testing"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/config"
)

// jiraAuthResultsHeaders is what the receiving server records for a genuine Jira Cloud mail.
var jiraAuthResultsHeaders = map[string]string{
	"authentication-results": "mx.example.org; dkim=pass (2048-bit key) header.d=atlassian.net header.s=s1; " +
		"spf=pass smtp.mailfrom=bounce.atlassian.net; dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=acme.atlassian.net",
}

// A forged From that matches a preview rule must not load the (attacker's) page without a click.
func TestReviewWebPreviewSpoofedFromDoesNotAutoLoad(t *testing.T) {
	cfg := config.Default()
	cfg.App.LinkPreview.Enabled = true
	cfg.App.LinkPreview.AutoLoad = true
	app := NewApp(Options{ConfigLoader: func() (config.Config, error) { return cfg, nil }})
	app.cfg.App.LinkPreview.Enabled = true
	app.cfg.App.LinkPreview.AutoLoad = true
	host := &fakePreviewHost{}
	app.SetWebPreviewHost(host)

	forged := &backend.MessageDetail{
		ID:       "m-forged",
		From:     "Jira <jira@atlassian.net>",
		BodyHtml: `<a href="https://attacker.atlassian.net/browse/OPS-1">OPS-1</a>`,
	}
	app.syncPreviewForMessage(forged)
	if app.preview.open || len(host.loaded) != 0 || app.preview.activeURL != "" {
		t.Fatalf("forged sender must not auto-load a preview: %+v loaded=%v", app.preview, host.loaded)
	}
	if len(app.preview.links) == 0 {
		t.Fatal("links must stay available for the one-click Open Web Preview button")
	}

	// A panel the user left open does not load the forged mail's page either.
	app.preview.open = true
	app.preview.msgID = ""
	app.syncPreviewForMessage(forged)
	if len(host.loaded) != 0 || app.preview.activeURL != "" {
		t.Fatalf("open panel must not auto-load for a forged sender: %+v loaded=%v", app.preview, host.loaded)
	}

	// The same mail with DMARC pass for the From domain loads as before.
	app.preview.open = false
	app.preview.msgID = ""
	genuine := *forged
	genuine.ID = "m-genuine"
	genuine.Headers = map[string]string{"authentication-results": "mx.example.org; dmarc=pass header.from=atlassian.net"}
	app.syncPreviewForMessage(&genuine)
	if !app.preview.open || len(host.loaded) == 0 {
		t.Fatalf("authenticated sender must auto-load: %+v", app.preview)
	}

	// Loaded without a click, the address has no tracking parameters either.
	tracked := genuine
	tracked.ID, tracked.BodyHtml = "m-tracked", `<a href="https://acme.atlassian.net/browse/OPS-2?focus=1&amp;utm_source=mail">OPS-2</a>`
	app.syncPreviewForMessage(&tracked)
	if want := "https://acme.atlassian.net/browse/OPS-2?focus=1"; app.preview.activeURL != want {
		t.Fatalf("auto-loaded %s, want %s", app.preview.activeURL, want)
	}
}

func TestReviewAuthResultsVouchForDomain(t *testing.T) {
	cases := []struct {
		name, header, domain string
		want                 bool
	}{
		{"dmarc pass", "mx; dmarc=pass (p=none) header.from=acme.atlassian.net", "acme.atlassian.net", true},
		{"dmarc pass other domain", "mx; dmarc=pass header.from=evil.example", "acme.atlassian.net", false},
		{"dmarc fail", "mx; dmarc=fail header.from=acme.atlassian.net", "acme.atlassian.net", false},
		{"dkim aligned parent", "mx; dkim=pass header.d=atlassian.net", "acme.atlassian.net", true},
		{"dkim header.i", "mx; dkim=pass header.i=@atlassian.net", "acme.atlassian.net", true},
		{"dkim unaligned", "mx; dkim=pass header.d=evil.example", "acme.atlassian.net", false},
		{"dkim suffix trick", "mx; dkim=pass header.d=lassian.net", "acme.atlassian.net", false},
		{"dkim tld only", "mx; dkim=pass header.d=net", "acme.atlassian.net", false},
		{"dkim fail", "mx; dkim=fail header.d=atlassian.net", "acme.atlassian.net", false},
		{"comment smuggling", "mx; dkim=fail (dkim=pass header.d=atlassian.net) header.d=atlassian.net", "acme.atlassian.net", false},
		{"authserv-id only", "dkim=pass header.d=atlassian.net", "acme.atlassian.net", false},
		{"none", "mx; none", "acme.atlassian.net", false},
		{"empty", "", "acme.atlassian.net", false},
	}
	for _, c := range cases {
		if got := authResultsVouchForDomain(c.header, c.domain); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestReviewPreviewSenderAuthenticatedBySignature(t *testing.T) {
	msg := &backend.MessageDetail{}
	msg.From = "Jira <jira@acme.atlassian.net>"
	msg.Security = backend.MessageSecurity{Signed: true, SignatureValid: true, SignatureTrusted: true, SignerEmail: "jira@acme.atlassian.net"}
	if !previewSenderAuthenticated(msg) {
		t.Fatal("valid trusted signature by the From address must count as authenticated")
	}
	msg.Security.SignerAddressMismatch = true
	if previewSenderAuthenticated(msg) {
		t.Fatal("signer mismatch must not count as authenticated")
	}
	msg.Security = backend.MessageSecurity{Signed: true, SignatureValid: true, SignatureTrusted: true, SignerEmail: "other@acme.atlassian.net"}
	if previewSenderAuthenticated(msg) {
		t.Fatal("signature by another address must not count as authenticated")
	}
}
