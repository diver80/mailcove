package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

const sampleAutoconfigXML = `<?xml version="1.0" encoding="UTF-8"?>
<clientConfig version="1.1">
  <emailProvider id="example.org">
    <domain>example.org</domain>
    <displayName>Example Mail</displayName>
    <displayShortName>Example</displayShortName>
    <incomingServer type="imap">
      <hostname>imap.example.org</hostname>
      <port>143</port>
      <socketType>STARTTLS</socketType>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>imap.example.org</hostname>
      <port>993</port>
      <socketType>SSL</socketType>
    </incomingServer>
    <outgoingServer type="smtp">
      <hostname>smtp.example.org</hostname>
      <port>587</port>
      <socketType>STARTTLS</socketType>
    </outgoingServer>
  </emailProvider>
</clientConfig>`

func TestPresetForEmailMatchesCommonProviders(t *testing.T) {
	cases := map[string]string{
		"alice@gmail.com":    "gmail",
		"bob@googlemail.com": "gmail",
		"carol@icloud.com":   "icloud",
		"dave@me.com":        "icloud",
		"erin@mac.com":       "icloud",
		"frank@t-online.de":  "tonline",
		"grace@magenta.de":   "tonline",
		"heidi@gmx.de":       "gmx",
		"ivan@gmx.at":        "gmx",
		"judy@web.de":        "webde",
		"karl@yahoo.de":      "yahoo",
		"laura@posteo.de":    "posteo",
		"max@mailbox.org":    "mailbox",
		"nina@freenet.de":    "freenet",
		"otto@outlook.com":   "m365-oauth",
		"paula@hotmail.de":   "m365-oauth",
		"quinn@fastmail.com": "fastmail",
		"rita@ionos.de":      "ionos",
		"sam@1und1.de":       "1und1",
		"tina@strato.de":     "strato",
	}
	for email, wantID := range cases {
		p, ok := PresetForEmail(email)
		if !ok {
			t.Errorf("PresetForEmail(%q): expected match %q, got none", email, wantID)
			continue
		}
		if p.ID != wantID {
			t.Errorf("PresetForEmail(%q): got %q, want %q", email, p.ID, wantID)
		}
		if p.IMAPHost == "" {
			t.Errorf("PresetForEmail(%q): empty IMAPHost for %q", email, p.ID)
		}
	}
	if _, ok := PresetForEmail("user@unknown-custom-domain.example"); ok {
		t.Fatal("expected unknown domain not to match built-in preset")
	}
}

func TestAutodiscoverBuiltinFirstNoNetwork(t *testing.T) {
	called := false
	res, ok, err := Autodiscover(context.Background(), "alice@t-online.de", AutodiscoverOptions{
		DomainURL: func(string) string { called = true; return "https://127.0.0.1:1/nope" },
		ISPDBURL:  func(string) string { called = true; return "https://127.0.0.1:1/nope" },
	})
	if err != nil || !ok {
		t.Fatalf("expected builtin match, ok=%v err=%v", ok, err)
	}
	if called {
		t.Fatal("expected builtin preset to resolve without network calls")
	}
	if res.Source != "builtin" || res.IMAPHost != "secureimap.t-online.de" || res.SMTPHost != "securesmtp.t-online.de" {
		t.Fatalf("unexpected builtin result: %+v", res)
	}
}

func TestAutodiscoverDomainThenISPDBFallback(t *testing.T) {
	var domainHits, ispdbHits int
	domainSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		domainHits++
		w.WriteHeader(http.StatusNotFound)
	}))
	defer domainSrv.Close()

	ispdbSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ispdbHits++
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(sampleAutoconfigXML))
	}))
	defer ispdbSrv.Close()

	// Share a transport trusting both TLS test servers.
	// Using two separate calls or one server with routing paths lets one TLS client trust it.
	mux := http.NewServeMux()
	mux.HandleFunc("/domain/", func(w http.ResponseWriter, r *http.Request) {
		domainHits++
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/ispdb/", func(w http.ResponseWriter, r *http.Request) {
		ispdbHits++
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(sampleAutoconfigXML))
	})
	tlsSrv := httptest.NewTLSServer(mux)
	defer tlsSrv.Close()
	domainHits, ispdbHits = 0, 0

	res, ok, err := Autodiscover(context.Background(), "user@custom-corp.example", AutodiscoverOptions{
		DomainURL:  func(d string) string { return tlsSrv.URL + "/domain/" + d },
		ISPDBURL:   func(d string) string { return tlsSrv.URL + "/ispdb/" + d },
		HTTPClient: tlsSrv.Client(),
	})
	if err != nil || !ok {
		t.Fatalf("expected ISPDB fallback success, ok=%v err=%v", ok, err)
	}
	if domainHits != 1 || ispdbHits != 1 {
		t.Fatalf("expected 1 domain attempt and 1 ISPDB attempt, got domain=%d ispdb=%d", domainHits, ispdbHits)
	}
	if res.Source != "ispdb" || res.IMAPHost != "imap.example.org" || res.IMAPPort != 993 || res.IMAPTLS != "tls" {
		t.Fatalf("expected SSL IMAP preferred over STARTTLS, got %+v", res)
	}
	if res.SMTPHost != "smtp.example.org" || res.SMTPPort != 587 || res.SMTPTLS != "starttls" {
		t.Fatalf("unexpected SMTP result: %+v", res)
	}
}

func TestAutodiscoverRejectsPlainHTTPAndPlainSocket(t *testing.T) {
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(sampleAutoconfigXML))
	}))
	defer httpSrv.Close()

	_, ok, err := Autodiscover(context.Background(), "user@custom.example", AutodiscoverOptions{
		DomainURL:  func(string) string { return httpSrv.URL },
		ISPDBURL:   func(string) string { return "" },
		HTTPClient: httpSrv.Client(),
	})
	if ok || err == nil {
		t.Fatalf("expected plain HTTP autoconfig URL to be rejected, ok=%v err=%v", ok, err)
	}

	plainXML := `<?xml version="1.0"?>
<clientConfig version="1.1"><emailProvider id="bad"><incomingServer type="imap"><hostname>imap.bad.org</hostname><port>143</port><socketType>plain</socketType></incomingServer></emailProvider></clientConfig>`
	if _, ok, err := ParseAutoconfigXML([]byte(plainXML), "ispdb"); err != nil || ok {
		t.Fatalf("expected unencrypted plain socketType to be ignored, ok=%v err=%v", ok, err)
	}
}

func TestConfigTextScaleAndCloudConsentNormalize(t *testing.T) {
	cfg := Default()
	if cfg.App.EffectiveTextScale() != 1.0 {
		t.Fatalf("default text scale = %v, want 1.0", cfg.App.EffectiveTextScale())
	}
	cfg.App.TextScale = 2.5
	cfg.AI.CloudConsentProviders = []string{" Gemini-API ", "openai", "gemini-api", ""}
	norm := Normalize(cfg)
	if norm.App.TextScale != 1.35 {
		t.Fatalf("clamped text scale = %v, want 1.35", norm.App.TextScale)
	}
	if len(norm.AI.CloudConsentProviders) != 2 || norm.AI.CloudConsentProviders[0] != "gemini-api" || norm.AI.CloudConsentProviders[1] != "openai" {
		t.Fatalf("normalized cloud consent = %v, want [gemini-api openai]", norm.AI.CloudConsentProviders)
	}
}
