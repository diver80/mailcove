package mailengine

import (
	"strings"
	"testing"
)

func TestMarkdownToHTMLBlocks(t *testing.T) {
	md := "# Plan\n\nHallo Erika,\nzweite Zeile\n\n1. eins\n2. **zwei**\n\n- a\n* b\n\n> zitiert\n> weiter\n\n---\n\n```\n<b>x</b>\n```\n\n~~alt~~ neu"
	h := MarkdownToHTML(md)
	for _, want := range []string{
		`<h1 style="margin:0 0 6px 0;`, ">Plan</h1>",
		"Hallo Erika,<br>zweite Zeile</p>",
		`<ol style=`, `<li style="margin:2px 0;"><strong>zwei</strong></li>`, "</ol>",
		`<ul style=`, ">a</li>", ">b</li>",
		`<blockquote style=`, "zitiert<br>weiter", "</blockquote>",
		"<hr ",
		"<pre style=", "&lt;b&gt;x&lt;/b&gt;</pre>",
		"<s>alt</s> neu",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q in\n%s", want, h)
		}
	}
	if strings.Contains(h, "<b>x</b>") {
		t.Fatal("code must be escaped")
	}
	if h := MarkdownToHTML("3. drei\n4. vier"); !strings.Contains(h, `<ol start="3"`) {
		t.Fatalf("ordered list start: %s", h)
	}
	// A table directly under a text line stays a table.
	if h := MarkdownToHTML("Liste:\n| a | b |\n|---|---|\n| 1 | 2 |"); !strings.Contains(h, "Liste:</p><table") {
		t.Fatalf("table: %s", h)
	}
}

func TestMarkdownMarkupTriggersHTML(t *testing.T) {
	for _, s := range []string{"## Titel\nText", "- a\n- b", "1. a\n2. b", "```\nx\n```", "~~weg~~"} {
		if !hasMarkdownMarkup(s) {
			t.Errorf("%q should count as markup", s)
		}
	}
	for _, s := range []string{"Hallo,\nbis morgen", "10. Mai passt mir", "> zitierte Zeile", "#hashtag"} {
		if hasMarkdownMarkup(s) {
			t.Errorf("%q is plain text", s)
		}
	}
}
