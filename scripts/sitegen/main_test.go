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
	s, err := readText(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGeneratedFilesAreCurrent(t *testing.T) {
	files, err := siteFiles(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if want := 3 + 2*len(topics); len(files) != want {
		t.Errorf("%d files, want %d", len(files), want)
	}
	for name, want := range files {
		if got, err := readText(name); err != nil || got != want {
			t.Errorf("%s is out of date (%v): go run ./scripts/sitegen", name, err)
		}
	}
}

func TestGermanPageIsGerman(t *testing.T) {
	page := read(t, "docs", "de", "index.html")
	en, err := texts(read(t, "docs", "index.html"), "en")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hero.lead", "faq.title", "meta.title", "tri.sub", "guide.tb.d"} {
		if visible, _, _ := strings.Cut(page, "const i18n"); en[key] == "" || strings.Contains(visible, html.EscapeString(en[key])) {
			t.Errorf("%s is missing or still English", key)
		}
	}
}

// Every topic page has its own title and description that search results show in full, links that
// lead somewhere, and a link from the start page.
func TestTopicPages(t *testing.T) {
	root := filepath.Join("..", "..")
	local := regexp.MustCompile(`(?:src|href)="([^"#?:]+)(?:#[^"]*)?"`)
	seen := map[string]string{}
	for _, lang := range []string{"en", "de"} {
		dir := filepath.Join(root, "docs")
		if lang == "de" {
			dir = filepath.Join(dir, "de")
		}
		start, err := readText(filepath.Join(dir, "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		for _, slug := range topics {
			name := lang + "/" + slug
			p, err := loadTopic(root, slug, lang)
			if err != nil {
				t.Fatal(err)
			}
			if n := len([]rune(p.Title)); n > 70 {
				t.Errorf("%s: the title has %d characters, search results cut it", name, n)
			}
			if n := len([]rune(p.Desc)); n > 160 {
				t.Errorf("%s: the description has %d characters, search results cut it", name, n)
			}
			for _, s := range []string{p.Title, p.Desc, p.H1} {
				if seen[s] != "" {
					t.Errorf("%s and %s share %q", name, seen[s], s)
				}
				seen[s] = name
			}
			if !strings.Contains(start, `href="`+slug+`/"`) {
				t.Errorf("%s is not linked from the start page", name)
			}
			if !strings.Contains(start, html.EscapeString(p.Card)) || !strings.Contains(start, html.EscapeString(p.Short)) {
				t.Errorf("%s: the start page describes it differently", name)
			}
			page, err := readText(filepath.Join(dir, slug, "index.html"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(page, `<html lang="`+lang+`"`) || !strings.Contains(page, `<link rel="canonical" href="`+p.URL+`" />`) || strings.Count(page, "<h1") != 1 {
				t.Errorf("%s: language, canonical link or heading is wrong", name)
			}
			for _, m := range local.FindAllStringSubmatch(page, -1) {
				if _, err := os.Stat(filepath.Join(dir, slug, filepath.FromSlash(m[1]))); err != nil {
					t.Errorf("%s links to a missing file: %s", name, m[1])
				}
			}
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
