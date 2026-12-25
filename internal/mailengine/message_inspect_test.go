package mailengine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diver80/mailcove/internal/config"
)

func TestParseReceived(t *testing.T) {
	for _, c := range []struct {
		in, from, ip, by, with string
		internal               bool
	}{
		{"from mail.a.example (mail.a.example [192.0.2.1]) by mx.b.example (Postfix) with ESMTPS id 4X for <me@b.example>; Fri, 25 Dec 2026 10:00:00 +0100 (CET)",
			"mail.a.example", "192.0.2.1", "mx.b.example", "ESMTPS", false},
		{"from mx.b.example ([10.0.0.4]) by store.b.example with LMTP id x; Fri, 25 Dec 2026 10:00:00 +0100", "mx.b.example", "10.0.0.4", "store.b.example", "LMTP", true},
		{"by 2002:a05:6402:1::1 with SMTP id q1; Fri, 25 Dec 2026 01:00:00 -0800 (PST)", "", "", "2002:a05:6402:1::1", "SMTP", true},
		{"from mail.a.example (mail.a.example. [2001:db8::5]) by mx.google.com with ESMTPS id a (version=TLS1_3 cipher=X; bits=256/256); Fri, 25 Dec 2026 01:00:00 -0800 (PST)",
			"mail.a.example", "2001:db8::5", "mx.google.com", "ESMTPS", false},
		// The sender names itself like an address or a server of ours.
		{"from [127.0.0.1] (evil.example [198.51.100.6]) by mx.b.example with ESMTP; Fri, 25 Dec 2026 10:00:00 +0100", "127.0.0.1", "198.51.100.6", "mx.b.example", "ESMTP", false},
		{"from [198.51.100.6] (helo=[10.0.0.1]) by mx.b.example with esmtp (Exim 4.9); Fri, 25 Dec 2026 10:00:00 +0100", "198.51.100.6", "198.51.100.6", "mx.b.example", "esmtp", false},
		{"from mx.b.example by mx.b.example; Fri, 25 Dec 2026 10:00:00 +0100", "mx.b.example", "", "mx.b.example", "", false}, // no address: not certain
		{"(qmail 123 invoked by uid 0); 25 Dec 2026 09:00:00 -0000", "", "", "", "", false},
		{"from a\u202Eb (x [192.0.2.1]) by c", "ab", "192.0.2.1", "c", "", false},
		{"", "", "", "", "", false},
		{"from (((((", "", "", "", "", false},
	} {
		h, internal := parseReceived(c.in)
		if h.From != c.from || h.FromIP != c.ip || h.By != c.by || h.With != c.with || internal != c.internal {
			t.Errorf("%s\n got %+v internal=%v", c.in, h, internal)
		}
		if wantTime := strings.Contains(c.in, "2026"); h.Time.IsZero() == wantTime {
			t.Errorf("%s: time %v", c.in, h.Time)
		}
	}
}

func TestParseHops(t *testing.T) {
	raw := "Received: from mx.b.example ([10.0.0.4])\r\n\tby store.b.example with LMTP; Fri, 25 Dec 2026 10:01:05 +0100\r\n" +
		"Received: from mail.a.example (mail.a.example [192.0.2.1])\r\n\tby mx.b.example with ESMTPS; Fri, 25 Dec 2026 10:01:00 +0100\r\n" +
		"Subject: x\r\n" +
		"received: from laptop ([10.0.0.9]) by mx.b.example with ESMTPSA; no date\r\n" +
		"Received: from forged ([10.0.0.8]) by mx.b.example with SMTP; Fri, 25 Dec 2026 09:02:00 +0000\r\n\r\nbody"
	hops := parseHops(ExtractRawHeaderLines([]byte(raw)))
	if len(hops) != 4 {
		t.Fatalf("%+v", hops)
	}
	for i, want := range []struct {
		by       string
		verified bool
		delay    time.Duration
		has      bool
	}{{"mx.b.example", false, 0, false}, {"mx.b.example", false, 0, false}, {"mx.b.example", true, -time.Minute, true}, {"store.b.example", true, 5 * time.Second, true}} {
		if h := hops[i]; h.By != want.by || h.Verified != want.verified || h.Delay != want.delay || h.HasDelay != want.has {
			t.Errorf("hop %d: %+v, want %+v", i, h, want)
		}
	}
}

const inspectEML = "Received: from mail.a.example ([192.0.2.1]) by mx.b.example with ESMTPS; Fri, 25 Dec 2026 10:01:00 +0100\r\n" +
	"Authentication-Results: mx.a.example; dmarc=pass header.from=a.example\r\n" +
	"From: a@a.example\r\nTo: b@b.example\r\nSubject: parts\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=o\r\n\r\n" +
	"--o\r\nContent-Type: multipart/alternative; boundary=i\r\n\r\n" +
	"--i\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nGr=C3=BC=C3=9Fe\r\n" +
	"--i\r\nContent-Type: text/html; charset=x-unknown\r\n\r\n<p>Hi</p>\r\n--i--\r\n" +
	"--o\r\nContent-Type: application/pdf; name=\"../../a.pdf\"\r\nContent-Disposition: attachment\r\nContent-Transfer-Encoding: base64\r\n\r\nSGVsbG8=\r\n--o--\r\n"

func TestInspectMessage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	st, err := OpenStore(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng := &Engine{store: st, loadCfg: func() (config.Config, error) { return config.Default(), nil }}
	ctx := context.Background()
	m := StoredMessage{ID: "m1", AccountID: "acc", FolderPath: "INBOX", UID: 1, MessageID: "x@a", RawEML: []byte(inspectEML), BodyFetched: true}
	if err := eng.store.UpsertMessage(ctx, m); err != nil {
		t.Fatal(err)
	}
	in, err := eng.InspectMessage(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if in.AuthResults != "" || !in.UntrustedAuth || len(in.Hops) != 1 || !in.Hops[0].Verified {
		t.Errorf("%+v", in)
	}
	var got []string
	for _, p := range in.Parts {
		got = append(got, p.Path+" "+p.ContentType)
	}
	if s := strings.Join(got, "|"); s != " multipart/mixed|1 multipart/alternative|1.1 text/plain|1.2 text/html|2 application/pdf" {
		t.Fatalf("parts %s", s)
	}
	if p := in.Parts[2]; p.Size != int64(len("Grüße")) || p.Encoding != "quoted-printable" || p.Charset != "utf-8" || p.Depth != 2 {
		t.Errorf("%+v", p)
	}
	d, err := eng.ReadMessagePart(ctx, "m1", "1.2")
	if err != nil || strings.TrimSpace(string(d.Data)) != "<p>Hi</p>" || d.Name != "part-1-2.html" {
		t.Errorf("%+v %v", d, err)
	}
	for _, path := range []string{"", "1", "9"} {
		if _, err := eng.ReadMessagePart(ctx, "m1", path); err == nil {
			t.Errorf("part %q was read", path)
		}
	}
	saved, err := eng.SaveMessagePart(ctx, "m1", "2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(saved, home) || strings.Contains(filepath.Base(saved), "/") {
		t.Errorf("saved as %s", saved)
	}
	if b, _ := os.ReadFile(saved); string(b) != "Hello" {
		t.Errorf("content %q", b)
	}
}

// A mail made of nothing but nested or countless parts is cut off, not followed to the end.
func TestInspectPartLimits(t *testing.T) {
	many := "Content-Type: multipart/mixed; boundary=o\r\n\r\n" + strings.Repeat("--o\r\n\r\nx\r\n", 5000) + "--o--\r\n"
	if n := len(listMailParts([]byte(many))); n != maxInspectParts {
		t.Errorf("%d parts", n)
	}
	var deep strings.Builder
	for i := range 40 {
		b := "b" + strings.Repeat("x", i)
		deep.WriteString("Content-Type: multipart/mixed; boundary=" + b + "\r\n\r\n--" + b + "\r\n")
	}
	if n := len(listMailParts([]byte(deep.String()))); n != maxInspectDepth+1 {
		t.Errorf("%d levels", n)
	}
	if p := listMailParts([]byte("Subject: x\r\n\r\nhello")); len(p) != 1 || p[0].Path != "1" || p[0].Size != 5 {
		t.Errorf("%+v", p)
	}
}
