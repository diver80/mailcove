package nativeui

import "testing"

func TestPassageKeepsItsFormatting(t *testing.T) {
	for _, c := range []struct{ frag, marked, answer, want string }{
		{"Hallo <b>Ann</b>, passt.", "Hallo ⟦1⟧Ann⟦/1⟧, passt.", "Hi ⟦1⟧Ann⟦/1⟧, ok.", "Hi <b>Ann</b>, ok."},
		{`<p style="margin:0">Eins</p><p>Zwei <a href="https://x.de/?a=1&amp;b=2">Link</a></p>`, "⟦1⟧Eins⟦/1⟧\n⟦2⟧Zwei ⟦3⟧Link⟦/3⟧⟦/2⟧",
			"⟦1⟧1⟦/1⟧\n\n⟦2⟧Zum ⟦3⟧Link⟦/3⟧⟦/2⟧", `<p style="margin:0">1</p><p>Zum <a href="https://x.de/?a=1&amp;b=2">Link</a></p>`},
		// The link got lost: refused.
		{`Zum <a href="https://x.de">Link</a>`, "Zum ⟦1⟧Link⟦/1⟧", "Zum Link", ""},
		// Lost emphasis is fine; markup of the AI stays text; unknown and doubled marks go.
		{"<b>A</b> & B", "⟦1⟧A⟦/1⟧ & B", "<i>A</i> ⟦9⟧&⟦/9⟧ C", "&lt;i&gt;A&lt;/i&gt; &amp; C"},
		{"<b>A</b> B", "⟦1⟧A⟦/1⟧ B", "⟦1⟧A⟦/1⟧ ⟦1⟧B⟦/1⟧", "<b>A</b> B"},
		// Wrong nesting and missing ends.
		{"<b>A <i>B</i></b>", "⟦1⟧A ⟦2⟧B⟦/2⟧⟦/1⟧", "⟦1⟧A ⟦2⟧B⟦/1⟧ C", "<b>A <i>B</i></b> C"},
		{"<b>A</b>", "⟦1⟧A⟦/1⟧", "⟦1⟧A", "<b>A</b>"},
		// Lists: nothing between the items; line breaks and pictures stay.
		{"<ul>\n<li>A</li>\n<li>B<br>C</li></ul>", "⟦1⟧⟦2⟧A⟦/2⟧\n⟦3⟧B\nC⟦/3⟧\n⟦/1⟧", "⟦1⟧\n⟦2⟧A⟦/2⟧\n⟦3⟧B\nC⟦/3⟧\n⟦/1⟧", "<ul><li>A</li><li>B<br>C</li></ul>"},
		{"<ul><li>A</li></ul>", "⟦1⟧⟦2⟧A⟦/2⟧\n⟦/1⟧", "⟦1⟧A⟦/1⟧", ""},
		{`A <img src="data:image/png;base64,xx">`, "A ⟦1/⟧", "B ⟦1/⟧", `B <img src="data:image/png;base64,xx">`},
		{`A <img src="cid:1">`, "A ⟦1/⟧", "B", ""},
		// Text beside the paragraphs becomes one.
		{"<p>A</p><p>B</p>", "⟦1⟧A⟦/1⟧\n⟦2⟧B⟦/2⟧", "Neu\n⟦1⟧A⟦/1⟧\nEnde", "<p>Neu</p><p>A</p><p>Ende</p>"},
		{"a ⟦7⟧ b", "a [7] b", "c", "c"},
	} {
		p, ok := markPassage(c.frag)
		if !ok || p.Text != c.marked {
			t.Errorf("%s\n marked %q\n   want %q", c.frag, p.Text, c.marked)
			continue
		}
		if got, ok := p.html(c.answer); ok != (c.want != "") || ok && got != c.want {
			t.Errorf("%s + %q\n got %q (%v)\nwant %q", c.frag, c.answer, got, ok, c.want)
		}
	}
	for _, empty := range []string{"", " ", "<p><br></p>", `<img src="x">`} {
		if _, ok := markPassage(empty); ok {
			t.Errorf("%q has nothing to rewrite", empty)
		}
	}
	if got := plainPassage("⟦1⟧A⟦/1⟧ ⟦2/⟧B"); got != "A B" {
		t.Errorf("%q", got)
	}
}
