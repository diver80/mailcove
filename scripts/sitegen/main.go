// Command sitegen writes the parts of the website that follow from docs/index.html and the texts in
// scripts/sitegen/topics: the German page docs/de/index.html (the same page with its German texts in
// place, so that search engines find it without running the script that switches languages), the
// topic pages in both languages, their stylesheet and the sitemap.
//
//	go run ./scripts/sitegen
package main

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func main() {
	files, err := siteFiles(".")
	for name, content := range files {
		if err == nil {
			err = os.MkdirAll(filepath.Dir(name), 0o755)
		}
		if err == nil {
			err = os.WriteFile(name, []byte(content), 0o644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sitegen:", err)
		os.Exit(1)
	}
}

// siteFiles returns the generated files by their path below root (which is part of the path).
func siteFiles(root string) (map[string]string, error) {
	src, err := readText(filepath.Join(root, "docs", "index.html"))
	if err != nil {
		return nil, err
	}
	de, err := germanPage(src)
	if err != nil {
		return nil, err
	}
	files := map[string]string{filepath.Join(root, "docs", "de", "index.html"): de}
	return files, addTopics(files, root, src)
}

func readText(path string) (string, error) {
	b, err := os.ReadFile(path)
	return strings.ReplaceAll(string(b), "\r\n", "\n"), err // a checkout on Windows
}

var (
	entryRe = regexp.MustCompile(`"([a-z0-9.\-]+)":\s*("(?:[^"\\]|\\.)*")`)
	tagRe   = regexp.MustCompile(`<([a-z0-9]+)\b[^>]*\bdata-i18n(-html|-content|-alt)?="([^"]+)"[^>]*>`)
	assetRe = regexp.MustCompile(`(["'])(screenshots/|video/|walkthroughs/|icon\.svg)`)
	walkRe  = regexp.MustCompile(`(walkthroughs/[a-z]+)-en\.`)
	jsonLD  = regexp.MustCompile(`(?s)<script type="application/ld\+json">.*?</script>`)
)

// texts reads one language of the page's own dictionary.
func texts(page, lang string) (map[string]string, error) {
	_, block, ok := strings.Cut(page, "\n      "+lang+": {\n")
	block, _, end := strings.Cut(block, "\n      }")
	if !ok || !end {
		return nil, fmt.Errorf("no %q texts in the page", lang)
	}
	out := map[string]string{}
	for _, m := range entryRe.FindAllStringSubmatch(block, -1) {
		var v string
		if err := json.Unmarshal([]byte(m[2]), &v); err != nil {
			return nil, fmt.Errorf("%s: %w", m[1], err)
		}
		out[m[1]] = v
	}
	return out, nil
}

func germanPage(page string) (string, error) {
	de, err := texts(page, "de")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	rest := page
	for {
		m := tagRe.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		name, kind, key := rest[m[2]:m[3]], "", rest[m[6]:m[7]]
		if m[4] >= 0 {
			kind = rest[m[4]:m[5]]
		}
		text, ok := de[key]
		if !ok {
			return "", fmt.Errorf("no German text for %q", key)
		}
		tag := rest[m[0]:m[1]]
		b.WriteString(rest[:m[0]])
		rest = rest[m[1]:]
		switch kind {
		case "-content", "-alt":
			attr := kind[1:] + `="`
			before, after, ok := strings.Cut(tag, " "+attr)
			_, after, end := strings.Cut(after, `"`)
			if !ok || !end {
				return "", fmt.Errorf("%q has no %s", key, kind[1:])
			}
			b.WriteString(before + " " + attr + html.EscapeString(text) + `"` + after)
		default:
			end := closingTag(rest, name)
			if end < 0 {
				return "", fmt.Errorf("%q: <%s> does not end", key, name)
			}
			if kind == "" {
				text = html.EscapeString(text)
			}
			b.WriteString(tag + text)
			rest = rest[end:]
		}
	}
	b.WriteString(rest)
	out := b.String()

	ld := jsonLD.FindString(out)
	for _, r := range [][2]string{
		{`<html lang="en"`, `<html lang="de"`},
		{`<link rel="canonical" href="https://diver80.github.io/mailcove/" />`, `<link rel="canonical" href="https://diver80.github.io/mailcove/de/" />`},
		{`<meta property="og:url" content="https://diver80.github.io/mailcove/" />`, `<meta property="og:url" content="https://diver80.github.io/mailcove/de/" />`},
		{`<meta property="og:locale" content="en_US" />`, `<meta property="og:locale" content="de_DE" />`},
		{`<meta property="og:locale:alternate" content="de_DE" />`, `<meta property="og:locale:alternate" content="en_US" />`},
		{ld, strings.ReplaceAll(ld, `"description": `+quoted(html.UnescapeString(metaDescription(page))), `"description": `+quoted(de["meta.desc"]))},
		{`id="btn-en" class="active" href="./"`, `id="btn-en" href="../"`},
		{`id="btn-de" href="de/"`, `id="btn-de" class="active" href="./"`},
	} {
		if r[0] == "" || !strings.Contains(out, r[0]) {
			return "", fmt.Errorf("the page does not contain %q", r[0])
		}
		out = strings.Replace(out, r[0], r[1], 1)
	}
	out = strings.ReplaceAll(out, "screenshots/app-main-en.png", "screenshots/app-main.png")
	out = strings.ReplaceAll(out, `currentLang === "de" ? "screenshots/app-main.png" : "screenshots/app-main.png"`, `currentLang === "de" ? "screenshots/app-main.png" : "screenshots/app-main-en.png"`)
	out = walkRe.ReplaceAllString(out, "$1-de.")
	out = assetRe.ReplaceAllString(out, "$1../$2")
	return strings.Replace(out, "<head>\n", "<head>\n  <!-- Written by go run ./scripts/sitegen from docs/index.html: do not edit. -->\n", 1), nil
}

var descRe = regexp.MustCompile(`<meta name="description"[^>]* content="([^"]*)"`)

func metaDescription(page string) string {
	if m := descRe.FindStringSubmatch(page); m != nil {
		return m[1]
	}
	return ""
}

func quoted(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	return strings.TrimSpace(b.String())
}

// closingTag is where the element name, whose start tag was just read, ends in s.
func closingTag(s, name string) int {
	depth, at := 1, 0
	for {
		i := strings.Index(s[at:], "<")
		if i < 0 {
			return -1
		}
		at += i
		switch {
		case strings.HasPrefix(s[at:], "</"+name+">"):
			if depth--; depth == 0 {
				return at
			}
		case strings.HasPrefix(s[at:], "<"+name+" "), strings.HasPrefix(s[at:], "<"+name+">"):
			depth++
		}
		at++
	}
}
