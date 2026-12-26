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
	const date = "; Fri, 25 Dec 2026 10:00:00 +0100 (CET)"
	for _, c := range []struct {
		in, name, host, ip, by, with string
		internal                     bool
	}{
		{"from mail.a.example (mail.a.example [192.0.2.1]) by mx.b.example (Postfix) with ESMTPS id 4X for <me@b.example>", "mail.a.example", "mail.a.example", "192.0.2.1", "mx.b.example", "ESMTPS", false},
		{"from mx.b.example ([10.0.0.4]) by store.b.example with LMTP id x", "mx.b.example", "", "10.0.0.4", "store.b.example", "LMTP", true},
		{"from mx.b.example (10.1.2.3) by store.b.example (10.1.2.4) with Microsoft SMTP Server id 15", "mx.b.example", "", "10.1.2.3", "store.b.example", "Microsoft", true}, // Exchange
		{"by 2002:a05:6402:1::1 with SMTP id q1", "", "", "", "2002:a05:6402:1::1", "SMTP", true},
		{"from mail.a.example (mail.a.example. [2001:db8::5]) by mx.google.com with ESMTPS id a (version=TLS1_3 cipher=X; bits=256/256)", "mail.a.example", "mail.a.example", "2001:db8::5", "mx.google.com", "ESMTPS", false},
		// The sender names itself like an address or a server of ours.
		{"from [127.0.0.1] (evil.example [198.51.100.6]) by mx.b.example with ESMTP", "127.0.0.1", "evil.example", "198.51.100.6", "mx.b.example", "ESMTP", false},
		{"from a([10.0.0.1])with (evil.example [198.51.100.6]) by mx.b.example with ESMTP id 1", "a", "", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{`from x (evil.example\) [10.0.0.1]) by mx.b.example with ESMTP`, "x", "evil.example)", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from a([10.0.0.1])by()mx.b.example()with()ESMTP( (evil.example [198.51.100.6]) by mx.b.example with ESMTP id 1", "a", "", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from a ([10.0.0.1]) by mx.b.example with ESMTP ( (evil.example [198.51.100.6]) by mx.b.example with ESMTP id 1", "a", "", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from\tmx.b.example  (mx.b.example [10.0.0.4])\tby store.b.example (Postfix) with ESMTPS id x", "mx.b.example", "mx.b.example", "10.0.0.4", "store.b.example", "ESMTPS", true},
		{"from [198.51.100.6]:2525 (helo=mail.x) by mx.b.example with esmtp", "mail.x", "", "198.51.100.6", "mx.b.example", "esmtp", false},
		{"from a\v([10.0.0.1])\vby\vx\v()with (evil.example [198.51.100.6]) by mx.b.example with ESMTP id 1", "a", "", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from a\u00a0([10.0.0.1])\u00a0by\u00a0x\u00a0()with (evil.example [198.51.100.6]) by mx.b.example with ESMTP id 1", "a", "", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from x ((a) [10.0.0.1]) by mx.b.example with ESMTP", "x", "(a)", "10.0.0.1", "mx.b.example", "ESMTP", false},
		{"from [198.51.100.6] (port=1 helo=[10.0.0.1]) by mx.b.example with esmtp (Exim 4.9)", "10.0.0.1", "", "198.51.100.6", "mx.b.example", "esmtp", false},
		{"from evil.example ([198.51.100.6] helo=[8.8.8.8]) by mx.b.example with esmtp", "8.8.8.8", "evil.example", "198.51.100.6", "mx.b.example", "esmtp", false},
		{"from evil.example ([198.51.100.6]:25 helo=x) by mx.b.example with esmtp", "x", "evil.example", "198.51.100.6", "mx.b.example", "esmtp", false},
		{"from x ([10.0.0.4] helo=[8.8.8.8]) by mx.b.example with esmtp", "8.8.8.8", "x", "10.0.0.4", "mx.b.example", "esmtp", false},
		{"from mx.b.example by mx.b.example with SMTP", "mx.b.example", "", "", "mx.b.example", "SMTP", false}, // no address: not certain
		{"from =?utf-8?q?[10.0.0.1]_by?= (evil.example [198.51.100.6]) by mx.b.example (Postfix) with ESMTPS id 4X", "=?utf-8?q?[10.0.0.1]_by?=", "evil.example", "198.51.100.6", "mx.b.example", "ESMTPS", false},
		{"from unknown (HELO 10.0.0.1) (u@198.51.100.6) by mx.b.example with SMTP", "10.0.0.1", "", "198.51.100.6", "mx.b.example", "SMTP", false},
		{"from unknown (HELO [10.0.0.1]) (198.51.100.6) by mx.b.example with SMTP", "10.0.0.1", "", "198.51.100.6", "mx.b.example", "SMTP", false},
		{"from [10.0.0.1] (unknown [unknown]) by mx.b.example (Postfix) with SMTP", "10.0.0.1", "", "", "mx.b.example", "SMTP", false},
		{"from x ([10.0.0.1]) by y (evil.example [198.51.100.6]) by mx.b.example with SMTP", "x", "", "10.0.0.1", "y", "SMTP", false},
		// What a mail program hands over is not the server's.
		{"from laptop ([10.0.0.9]) by mx.b.example with ESMTPSA id 1", "laptop", "", "10.0.0.9", "mx.b.example", "ESMTPSA", false},
		{"by web.b.example with HTTP", "", "", "", "web.b.example", "HTTP", false},
		{"(qmail 123 invoked by uid 0)", "", "", "", "", "", false},
		{"from a\u202Eb (x [192.0.2.1]) by c", "ab", "x", "192.0.2.1", "c", "", false},
		{"", "", "", "", "", "", false},
		{"from (((((", "", "", "", "", "", false},
	} {
		h, internal := parseReceived(c.in + date)
		if h.Name != c.name || h.Host != c.host || h.IP != c.ip || h.By != c.by || h.With != c.with || internal != c.internal {
			t.Errorf("%s\n got %+v internal=%v", c.in, h, internal)
		}
		if h.Time.IsZero() != (strings.Contains(c.in, "(((") || strings.Contains(c.in, "( (")) {
			t.Errorf("%s: time %v", c.in, h.Time)
		}
	}
	if h, _ := parseReceived("from " + strings.Repeat("a", 1<<20) + " by x"); len(h.Name) > 1000 {
		t.Errorf("name of %d bytes", len(h.Name))
	}
}

// A name in an encoded word must not become a part of the header.
func TestHopsIgnoreEncodedWords(t *testing.T) {
	raw := "Received: from =?utf-8?q?[10.0.0.1]_by?= (evil.example [198.51.100.6])\r\n\tby mx.b.example (Postfix) with ESMTPS id 4X; Fri, 25 Dec 2026 10:00:00 +0100\r\n" +
		"Received: from ceo ([10.0.0.7]) by mail.paypal.example with ESMTP; Fri, 25 Dec 2026 09:00:00 +0100\r\n\r\n"
	hops, _ := parseHops(rawHeaderLines([]byte(raw)))
	if len(hops) != 2 || hops[0].Verified || !hops[1].Verified || hops[1].IP != "198.51.100.6" {
		t.Errorf("%+v", hops)
	}
}

// Headers of many folded lines are read in one go.
func TestRawHeaderLinesFolded(t *testing.T) {
	start := time.Now()
	h := ExtractRawHeaderLines([]byte("X-A:\r\n b\r\n  c \r\n \r\nno colon\r\n d\r\nX-B: " + strings.Repeat("x\r\n ", 500_000) + "\r\n\r\nbody"))
	if len(h) != 2 || h[0].Value != "b c d" || len(h[1].Value) != 999_999 {
		t.Errorf("%d headers", len(h))
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestParseHops(t *testing.T) {
	raw := "Received: from mx.b.example ([10.0.0.4])\r\n\tby store.b.example with LMTP; Fri, 25 Dec 2026 10:01:05 +0100\r\n" +
		"Received: from mail.a.example (mail.a.example [192.0.2.1])\r\n\tby mx.b.example with ESMTPS; Fri, 25 Dec 2026 10:01:00 +0100\r\n" +
		"Subject: x\r\n" +
		"received: from laptop ([10.0.0.9]) by mx.b.example with ESMTPSA; no date\r\n" +
		"Received: from forged ([10.0.0.8]) by mx.b.example with SMTP; Fri, 25 Dec 2026 09:02:00 +0000\r\n\r\nbody"
	hops, cut := parseHops(rawHeaderLines([]byte(raw)))
	if len(hops) != 4 || cut {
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
	if !in.HasRaw || in.AuthResults != "" || !in.UntrustedAuth || len(in.Hops) != 1 || !in.Hops[0].Verified {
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
	if p, cut := listMailParts([]byte(many)); len(p) != maxInspectParts || !cut {
		t.Errorf("%d parts, cut %v", len(p), cut)
	}
	var deep strings.Builder
	for i := range 40 {
		b := "b" + strings.Repeat("x", i)
		deep.WriteString("Content-Type: multipart/mixed; boundary=" + b + "\r\n\r\n--" + b + "\r\n")
	}
	if p, _ := listMailParts([]byte(deep.String())); len(p) != maxInspectDepth+1 {
		t.Errorf("%d levels", len(p))
	}
	if p, _ := listMailParts([]byte("Subject: x\r\n\r\nhello")); len(p) != 1 || p[0].Path != "1" || p[0].Size != 5 {
		t.Errorf("%+v", p)
	}
}

func TestInspectBrokenMail(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	eng := &Engine{store: st, loadCfg: func() (config.Config, error) { return config.Default(), nil }}
	raw := "Received: from a ([192.0.2.1]) by mx with SMTP; Fri, 25 Dec 2026 10:00:00 +0100\r\nX Bad Header\r\nSubject: x\r\n\r\nbody"
	if err := st.UpsertMessage(context.Background(), StoredMessage{ID: "m1", AccountID: "acc", FolderPath: "INBOX", UID: 1, RawEML: []byte(raw), BodyFetched: true}); err != nil {
		t.Fatal(err)
	}
	in, err := eng.InspectMessage(context.Background(), "m1")
	if err != nil || !in.HasRaw || len(in.Hops) != 1 || len(in.Parts) != 0 {
		t.Errorf("%+v %v", in, err)
	}
}

func TestInspectHostilePart(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	raw := "Content-Type: multipart/mixed; boundary=o\r\n\r\n--o\r\nContent-Type: " + long + "/b; charset=" + long + "; name=\"" + long + ".pdf\"\r\nContent-Disposition: " + long + "\r\n\r\nx\r\n--o--\r\n"
	parts, _ := listMailParts([]byte(raw))
	if len(parts) != 2 {
		t.Fatalf("%d parts", len(parts))
	}
	p := parts[1]
	for _, s := range []string{p.ContentType, p.Charset, p.Disposition, p.Encoding, p.Name} {
		if len(s) > 1000 {
			t.Errorf("a text of %d bytes", len(s))
		}
	}
	if p.Name != "" && !strings.HasSuffix(p.Name, ".pdf") {
		t.Errorf("name %s", p.Name)
	}
}
