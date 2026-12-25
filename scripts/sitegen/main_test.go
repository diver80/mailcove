package main

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n") // a checkout on Windows
}

func TestGermanPageIsCurrent(t *testing.T) {
	want, err := germanPage(read(t, "docs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if read(t, "docs", "de", "index.html") != want {
		t.Fatal("docs/de/index.html is out of date: go run ./scripts/sitegen")
	}
	en, err := texts(read(t, "docs", "index.html"), "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hero.lead", "faq.title", "meta.title", "tri.sub"} {
		if visible, _, _ := strings.Cut(want, "const i18n"); en[key] == "" || strings.Contains(visible, html.EscapeString(en[key])) {
			t.Errorf("%s is missing or still English", key)
		}
	}
}

// The texts in the page itself are what search engines read first: they must match the dictionary,
// and both languages must have the same texts.
func TestPagesForSearchEngines(t *testing.T) {
	src := read(t, "docs", "index.html")
	en, err := texts(src, "en")
	if err != nil {
		t.Fatal(err)
	}
	de, err := texts(src, "de")
	if err != nil {
		t.Fatal(err)
	}
	for k := range en {
		if de[k] == "" {
			t.Errorf("no German text for %q", k)
		}
	}
	for k := range de {
		if en[k] == "" {
			t.Errorf("no English text for %q", k)
		}
	}
	local := regexp.MustCompile(`(?:src|href|poster|data-full)="([^"#?:]+)"`)
	for _, p := range []struct {
		dir, url string
		dict     map[string]string
	}{{"docs", "https://diver80.github.io/mailcove/", en}, {filepath.Join("docs", "de"), "https://diver80.github.io/mailcove/de/", de}} {
		page := read(t, p.dir, "index.html")
		for _, want := range []string{
			"<title data-i18n=\"meta.title\">" + html.EscapeString(p.dict["meta.title"]) + "</title>",
			`content="` + html.EscapeString(p.dict["meta.desc"]) + `"`,
			`<link rel="canonical" href="` + p.url + `" />`,
			`hreflang="de" href="https://diver80.github.io/mailcove/de/"`,
			`hreflang="en" href="https://diver80.github.io/mailcove/"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: no %s", p.dir, want)
			}
		}
		if n := len([]rune(p.dict["meta.title"])); n > 65 {
			t.Errorf("%s: the title has %d characters, search results cut it", p.dir, n)
		}
		if n := len([]rune(p.dict["meta.desc"])); n > 160 {
			t.Errorf("%s: the description has %d characters, search results cut it", p.dir, n)
		}
		_, ld, _ := strings.Cut(page, `<script type="application/ld+json">`)
		ld, _, _ = strings.Cut(ld, "</script>")
		var app map[string]any
		if err := json.Unmarshal([]byte(ld), &app); err != nil || app["description"] != p.dict["meta.desc"] {
			t.Errorf("%s: app data: %v %v", p.dir, err, app["description"])
		}
		for _, m := range local.FindAllStringSubmatch(page, -1) {
			if _, err := os.Stat(filepath.Join("..", "..", p.dir, filepath.FromSlash(m[1]))); err != nil {
				t.Errorf("%s links to a missing file: %s", p.dir, m[1])
			}
		}
		if !strings.Contains(read(t, "docs", "sitemap.xml"), "<loc>"+p.url+"</loc>") {
			t.Errorf("%s is not in the sitemap", p.url)
		}
	}
}
