package mailengine

import (
	"strings"
	"testing"
)

func TestBuildStyledEmailHTML(t *testing.T) {
	// Unsigned plain mail -> returns empty so BuildRawMessage keeps lightweight text/plain.
	if got := BuildStyledEmailHTML("Hallo, bis morgen!"); got != "" {
		t.Fatalf("expected empty HTML for unsigned mail, got %q", got)
	}

	// Signed corporate mail with legal footer + quoted reply.
	body := "Hallo Team,\n\nbitte prueft <script>alert(1)</script> unter https://www.acme.example/docs.\n\n" +
		"-- \n" +
		"Alex Example\n" +
		"Acme Corp AG\n" +
		"───────────────\n" +
		"Musterstraße 1 · 10115 Berlin · Germany\n" +
		"T  +49 30 5550101\n" +
		"F  +49 30 5550102\n" +
		"M  +49 170 5550199\n" +
		"E  alex@acme.example\n" +
		"W  https://www.acme.example\n\n" +
		"Sitz: Berlin · Amtsgericht Charlottenburg, HRB 123456 · USt-IdNr.: DE000000000\n" +
		"Vorstand: Erika Muster (Vors.), Max Beispiel · Aufsichtsrat: Petra Demo\n\n" +
		"Am 20.11.2026 schrieb Max:\n> Hallo Alex"

	out := BuildStyledEmailHTML(body)
	if out == "" {
		t.Fatal("expected styled HTML alternative for signed mail")
	}
	if strings.Contains(out, "<script>") {
		t.Fatal("HTML output must escape raw tags")
	}
	for _, want := range []string{
		"border-left:3px solid #9d1140",
		`href="tel:+49305550101"`,
		`href="tel:+491705550199"`,
		`href="mailto:alex@acme.example"`,
		`href="https://www.acme.example"`,
		"HRB 123456",
		"<blockquote",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in generated HTML:\n%s", want, out)
		}
	}
	if strings.Contains(out, "───────────────") {
		t.Fatal("divider line should be replaced by left accent bar in HTML signature")
	}
}

// Contact lines with several fields ("T … · M …", "E … · W …") get one label and one link per
// field: a single tel: link over two numbers cannot be dialed, and a mailto: over the web
// address hid the website link (seen by recipients).
func TestStyledSignatureSplitsCombinedContactFields(t *testing.T) {
	plain := "Hi\n\n-- \nFrank Muster\nAcme AG\nT +49 711 123456 · M +49 171 1234567\nE frank@example.com | W www.example.com\n\nAcme AG · HRB 1"
	h := BuildStyledEmailHTML(plain)
	for _, want := range []string{
		`href="tel:+49711123456"`,
		`href="tel:+491711234567"`,
		`href="mailto:frank@example.com"`,
		`>frank@example.com</a>`,
		`href="https://www.example.com"`,
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("signature HTML misses %q:\n%s", want, h)
		}
	}
	for _, bad := range []string{`tel:+49711123456+49`, `>frank@example.com | W`} {
		if strings.Contains(h, bad) {
			t.Fatalf("signature HTML still merges fields (%q):\n%s", bad, h)
		}
	}
	// Name, company and contact lines share one block (no <div> per line), so text renderers
	// keep the signature compact; the legal footer stays its own block.
	sig := h[strings.Index(h, "border-left:3px"):]
	if n := strings.Count(sig, "<div"); n != 2 {
		t.Fatalf("want one lines block + one legal block inside the container, got %d divs:\n%s", n, sig)
	}
	if strings.Count(sig, "<br>") < 3 {
		t.Fatalf("signature lines should be joined with <br>:\n%s", sig)
	}
}

func TestStyledSignatureLinksBareWebDomain(t *testing.T) {
	h := BuildStyledEmailHTML("Hi\n\n-- \nFrank\nAcme\nW acme.example")
	if !strings.Contains(h, `href="https://acme.example"`) {
		t.Fatalf("labeled bare domain should link:\n%s", h)
	}
}
