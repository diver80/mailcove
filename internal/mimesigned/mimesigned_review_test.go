package mimesigned

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/emersion/go-message"
)

const hdr = "From: a@example.org\r\nContent-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=\"ZZ\"\r\n\r\n"

const sigPart = "Content-Type: application/pgp-signature\r\n\r\nSIG\r\n"

// rendererFirstPart returns part 1 as the reader/indexer sees it (go-message entity walk).
func rendererFirstPart(t testing.TB, raw []byte) (message.Header, []byte, bool) {
	t.Helper()
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return message.Header{}, nil, false
	}
	mr := e.MultipartReader()
	if mr == nil {
		return message.Header{}, nil, false
	}
	p, err := mr.NextPart()
	if err != nil {
		return message.Header{}, nil, false
	}
	b, err := io.ReadAll(p.Body)
	if err != nil {
		return message.Header{}, nil, false
	}
	return p.Header, b, true
}

func entityOf(t testing.TB, signed []byte) (message.Header, []byte) {
	t.Helper()
	e, err := message.Read(bytes.NewReader(signed))
	if err != nil && !message.IsUnknownCharset(err) {
		t.Fatalf("signed part not parseable: %v", err)
	}
	b, err := io.ReadAll(e.Body)
	if err != nil {
		t.Fatalf("signed part body: %v", err)
	}
	return e.Header, b
}

func TestSplitStrictCRLF(t *testing.T) {
	raw := []byte(hdr + "preamble --ZZ\r\n--ZZ\r\nContent-Type: text/plain\r\n\r\nSIGNED\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\nepilogue\r\n")
	sp, err := Split(raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(sp.Signed); got != "Content-Type: text/plain\r\n\r\nSIGNED" {
		t.Fatalf("part 1 = %q", got)
	}
	if string(sp.SigBody) != "SIG" || sp.SigHeader.Get("Content-Type") != "application/pgp-signature" {
		t.Fatalf("part 2 = %q / %q", sp.SigBody, sp.SigHeader.Get("Content-Type"))
	}
}

func TestSplitLFMode(t *testing.T) {
	raw := []byte("Content-Type: multipart/signed; boundary=ZZ\n\n--ZZ\nContent-Type: text/plain\n\nSIGNED\n--ZZ\nContent-Type: application/pgp-signature\n\nSIG\n--ZZ--\n")
	sp, err := Split(raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(sp.Signed) != "Content-Type: text/plain\n\nSIGNED" {
		t.Fatalf("part 1 = %q", sp.Signed)
	}
}

// The F2/F3 attack: "x--ZZ" inside the preamble is no delimiter, so part 1 is what the renderer
// shows (the attacker part), never the hidden genuinely signed part.
func TestSplitPreambleTrickYieldsRenderedPart(t *testing.T) {
	raw := []byte(hdr + "x--ZZ\r\nContent-Type: text/plain\r\n\r\nGENUINE\r\n--ZZ\r\nContent-Type: text/plain\r\n\r\nATTACKER\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\n")
	sp, err := Split(raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sp.Signed, []byte("GENUINE")) || !bytes.Contains(sp.Signed, []byte("ATTACKER")) {
		t.Fatalf("part 1 must equal the rendered part, got %q", sp.Signed)
	}
}

// "--ZZx" does not end part 1 for the renderer, so it must not end it here either.
func TestSplitBoundaryPrefixIsNotADelimiter(t *testing.T) {
	raw := []byte(hdr + "--ZZ\r\nContent-Type: text/plain\r\n\r\nGENUINE\r\n--ZZx\r\nATTACKER\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\n")
	sp, err := Split(raw, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(sp.Signed, []byte("--ZZx\r\nATTACKER")) {
		t.Fatalf("part 1 must run to the real delimiter, got %q", sp.Signed)
	}
}

func TestSplitRejectsExtraAndMissingParts(t *testing.T) {
	extra := []byte(hdr + "--ZZ\r\nContent-Type: text/plain\r\n\r\nA\r\n--ZZ\r\n" + sigPart + "--ZZ\r\nContent-Type: text/plain\r\n\r\nEXTRA\r\n--ZZ--\r\n")
	if _, err := Split(extra, 1<<20); !errors.Is(err, ErrPartCount) {
		t.Fatalf("third part: err=%v", err)
	}
	unterminated := []byte(hdr + "--ZZ\r\nContent-Type: text/plain\r\n\r\nA\r\n--ZZ\r\n" + sigPart)
	if _, err := Split(unterminated, 1<<20); err == nil {
		t.Fatal("missing closing delimiter must fail")
	}
	single := []byte(hdr + "--ZZ\r\nContent-Type: text/plain\r\n\r\nA\r\n--ZZ--\r\n")
	if _, err := Split(single, 1<<20); err == nil {
		t.Fatal("missing signature part must fail")
	}
	if _, err := Split([]byte("Content-Type: text/plain\r\n\r\nhi\r\n"), 1<<20); !errors.Is(err, ErrNotSigned) {
		t.Fatalf("plain text: err=%v", err)
	}
}

// FuzzSplitMatchesRenderer checks the core invariant: whenever Split accepts an input, the
// bytes it hands to signature verification parse to exactly the part 1 the renderer shows.
func FuzzSplitMatchesRenderer(f *testing.F) {
	seeds := []string{
		hdr + "--ZZ\r\nContent-Type: text/plain\r\n\r\nSIGNED\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\n",
		hdr + "x--ZZ\r\nA\r\n--ZZ\r\nContent-Type: text/plain\r\n\r\nB\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\n",
		hdr + "--ZZ \t\r\nContent-Type: text/plain\r\n\r\nA\r\n--ZZx\r\nB\n--ZZ\r\n" + sigPart + "--ZZ--",
		hdr + "--ZZ\nContent-Type: text/plain\n\nA\r\n--ZZ-\r\n--ZZ\n" + sigPart + "--ZZ--\n",
		hdr + "--ZZ\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nA=3D\r\n--ZZ\r\n" + sigPart + "--ZZ--\r\n",
		"Content-Type: multipart/signed; boundary=ZZ\n\n--ZZ\n\nA\n--ZZ\nContent-Type: x\n\nS\n--ZZ--\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		sp, err := Split(raw, 1<<20)
		if err != nil {
			return
		}
		rh, rb, ok := rendererFirstPart(t, raw)
		if !ok {
			// The renderer drops a part it cannot decode (e.g. unknown transfer encoding); the
			// reader then shows only signed bytes, so there is nothing unsigned to compare.
			return
		}
		sh, sb := entityOf(t, sp.Signed)
		if !bytes.Equal(rb, sb) {
			t.Fatalf("verified body %q != rendered body %q (raw %q)", sb, rb, raw)
		}
		a, b := sh.Fields(), rh.Fields()
		for {
			na, nb := a.Next(), b.Next()
			if na != nb {
				t.Fatalf("header field count differs (raw %q)", raw)
			}
			if !na {
				break
			}
			if a.Key() != b.Key() || a.Value() != b.Value() {
				t.Fatalf("header %q=%q vs %q=%q (raw %q)", a.Key(), a.Value(), b.Key(), b.Value(), raw)
			}
		}
	})
}
