package main

import (
	"bytes"
	"fmt"
	"html/template"
	"path/filepath"
	"regexp"
	"strings"
)

const siteURL = "https://diver80.github.io/mailcove/"

// topics are the pages about one question each, in the order they are listed. The texts are in
// scripts/sitegen/topics/<slug>.<lang>.html: "key: value" lines, "---", then the body.
var topics = []string{"thunderbird-alternative", "claude-email-mcp", "smime-linux"}

type topic struct {
	Slug, Lang                    string
	Title, Desc, Short, Card, H1  string
	Body                          template.HTML
	Root                          string // from the page to docs/
	URL, URLEN, URLDE             string
	ToEN, ToDE                    string
	Others                        []topic
	Download, Source, More, Guide string
	CTATitle, CTAText, Setup      string
}

func loadTopic(root, slug, lang string) (topic, error) {
	t := topic{
		Slug: slug, Lang: lang, Root: "../",
		URLEN: siteURL + slug + "/", URLDE: siteURL + "de/" + slug + "/",
		ToEN: "./", ToDE: "../de/" + slug + "/",
		Download: "Download free (MIT)", Source: "Source code on GitHub", More: "More guides", Guide: "Guide",
		CTATitle: "Try MailCove", CTAText: "Free and open source for macOS, Linux, Windows and Android. No account needed.",
		Setup: "Setup guide",
	}
	t.URL = t.URLEN
	if lang == "de" {
		t.Root, t.URL, t.ToEN, t.ToDE = "../../", t.URLDE, "../../"+slug+"/", "./"
		t.Download, t.Source, t.More, t.Guide = "Kostenlos laden (MIT)", "Quellcode auf GitHub", "Weitere Anleitungen", "Anleitung"
		t.CTATitle, t.CTAText = "MailCove ausprobieren", "Kostenlos und Open Source für macOS, Linux, Windows und Android. Ohne Konto."
		t.Setup = "Einrichtung (Englisch)"
	}
	name := slug + "." + lang + ".html"
	src, err := readText(filepath.Join(root, "scripts", "sitegen", "topics", name))
	if err != nil {
		return t, err
	}
	head, body, ok := strings.Cut(src, "\n---\n")
	if !ok {
		return t, fmt.Errorf("%s: no --- line after the head", name)
	}
	fields := map[string]*string{"title": &t.Title, "desc": &t.Desc, "short": &t.Short, "card": &t.Card, "h1": &t.H1}
	for _, line := range strings.Split(head, "\n") {
		k, v, _ := strings.Cut(line, ": ")
		if fields[k] == nil {
			return t, fmt.Errorf("%s: unknown line %q", name, line)
		}
		*fields[k] = v
	}
	for k, v := range fields {
		if *v == "" {
			return t, fmt.Errorf("%s: no %s", name, k)
		}
	}
	// {{shot "file" "what it shows" width height}} is a screenshot.
	tmpl, err := template.New(name).Funcs(template.FuncMap{"shot": func(file, alt string, w, h int) template.HTML {
		return template.HTML(fmt.Sprintf(`<figure><img src="%sscreenshots/%s" alt="%s" width="%d" height="%d" loading="lazy" /></figure>`,
			t.Root, file, template.HTMLEscapeString(alt), w, h))
	}}).Parse(body)
	if err != nil {
		return t, err
	}
	var b strings.Builder
	err = tmpl.Execute(&b, nil)
	t.Body = template.HTML(strings.TrimSpace(b.String()))
	return t, err
}

var styleRe = regexp.MustCompile(`(?s)<style>\n(.*?)\s*</style>`)

// addTopics adds the topic pages, their stylesheet (the one of the start page and a few rules for
// running text) and the sitemap.
func addTopics(files map[string]string, root, index string) error {
	style := styleRe.FindStringSubmatch(index)
	if style == nil {
		return fmt.Errorf("no styles in the start page")
	}
	files[filepath.Join(root, "docs", "topics.css")] = "/* Written by go run ./scripts/sitegen from docs/index.html: do not edit. */\n" + style[1] + topicStyle

	page, err := template.New("page").Parse(topicPage)
	if err != nil {
		return err
	}
	for _, lang := range []string{"en", "de"} {
		var all []topic
		for _, slug := range topics {
			t, err := loadTopic(root, slug, lang)
			if err != nil {
				return err
			}
			all = append(all, t)
		}
		for i, t := range all {
			t.Others = append(append([]topic{}, all[:i]...), all[i+1:]...)
			var b bytes.Buffer
			if err := page.Execute(&b, t); err != nil {
				return err
			}
			dir := filepath.Join(root, "docs", t.Slug)
			if lang == "de" {
				dir = filepath.Join(root, "docs", "de", t.Slug)
			}
			files[filepath.Join(dir, "index.html")] = b.String()
		}
	}
	files[filepath.Join(root, "docs", "sitemap.xml")] = sitemap()
	return nil
}

func sitemap() string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">
`)
	for _, path := range append([]string{""}, topics...) {
		if path != "" {
			path += "/"
		}
		en, de := siteURL+path, siteURL+"de/"+path
		for _, loc := range []string{en, de} {
			fmt.Fprintf(&b, `  <url>
    <loc>%s</loc>
    <xhtml:link rel="alternate" hreflang="en" href="%s" />
    <xhtml:link rel="alternate" hreflang="de" href="%s" />
    <xhtml:link rel="alternate" hreflang="x-default" href="%s" />
  </url>
`, loc, en, de, en)
		}
	}
	b.WriteString("</urlset>\n")
	return b.String()
}

const topicStyle = `

    /* Topic pages */
    .topic { max-width: 780px; padding-top: 44px; padding-bottom: 72px; }
    .topic .crumbs { font-size: 13px; color: var(--muted); margin-bottom: 18px; }
    .topic h1 { margin: 0 0 18px; max-width: none; font-size: clamp(30px, 4.6vw, 46px); line-height: 1.12; letter-spacing: -0.03em; }
    .topic .lead { margin: 0 0 26px; max-width: none; color: var(--text-2); }
    .topic h2 { margin: 46px 0 12px; font-family: var(--display); font-size: 26px; line-height: 1.25; letter-spacing: -0.02em; }
    .topic h3 { margin: 24px 0 6px; font-size: 17px; }
    .topic p, .topic li, .topic td, .topic th { font-size: 16px; line-height: 1.65; }
    .topic p, .topic li { color: var(--text-2); }
    .topic li { margin-bottom: 9px; }
    .topic strong { color: var(--text); }
    .topic article a { text-decoration: underline; text-underline-offset: 3px; }
    .topic figure { margin: 30px 0; }
    .topic figure img { display: block; width: 100%; height: auto; border-radius: 12px; box-shadow: var(--shadow-card); border: 1px solid var(--border); }
    .topic code { font-family: var(--mono); font-size: 0.88em; background: var(--surface-2); padding: 2px 6px; border-radius: 6px; }
    .topic pre { background: var(--code-bg); color: #e8eaf2; padding: 16px 18px; border-radius: 12px; overflow-x: auto; border: 1px solid var(--border); }
    .topic pre code { background: none; padding: 0; font-size: 13.5px; }
    .topic .table-wrap { overflow-x: auto; margin: 18px 0; }
    .topic table { width: 100%; border-collapse: collapse; }
    .topic th, .topic td { text-align: left; vertical-align: top; padding: 11px 14px 11px 0; border-bottom: 1px solid var(--border); color: var(--text-2); }
    .topic th { color: var(--text); font-size: 14px; }
    .topic td:first-child { min-width: 170px; color: var(--text); }
    .topic .cta-banner { margin: 54px 0 0; }
    .topic .more { list-style: none; margin: 0; padding: 0; }
    .topic .more a { font-weight: 650; }
    .topic .more span { display: block; font-size: 14.5px; color: var(--muted); }
`

const topicPage = `<!doctype html>
<html lang="{{.Lang}}" data-theme="dark">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>{{.Title}}</title>
  <meta name="description" content="{{.Desc}}" />
  <link rel="canonical" href="{{.URL}}" />
  <link rel="alternate" hreflang="en" href="{{.URLEN}}" />
  <link rel="alternate" hreflang="de" href="{{.URLDE}}" />
  <link rel="alternate" hreflang="x-default" href="{{.URLEN}}" />
  <meta name="color-scheme" content="dark light" />
  <meta property="og:type" content="article" />
  <meta property="og:site_name" content="MailCove" />
  <meta property="og:url" content="{{.URL}}" />
  <meta property="og:title" content="{{.Title}}" />
  <meta property="og:description" content="{{.Desc}}" />
  <meta property="og:image" content="` + siteURL + `screenshots/{{if eq .Lang "de"}}app-main.png{{else}}app-main-en.png{{end}}" />
  <meta name="twitter:card" content="summary_large_image" />
  <link rel="icon" type="image/svg+xml" href="{{.Root}}icon.svg" />
  <link rel="stylesheet" href="{{.Root}}topics.css" />
  <script>
    try { if (localStorage.getItem("mailcove_theme") === "light") document.documentElement.setAttribute("data-theme", "light"); } catch (_) {}
  </script>
</head>
<body>
  <header>
    <div class="container nav">
      <a class="brand" href="../">
        <img src="{{.Root}}icon.svg" alt="" />
        <span>MailCove</span>
      </a>
      <div class="nav-controls">
        <div class="pill-switch" role="group" aria-label="Language">
          <a{{if eq .Lang "en"}} class="active"{{end}} href="{{.ToEN}}" hreflang="en" lang="en" title="English">EN</a>
          <a{{if eq .Lang "de"}} class="active"{{end}} href="{{.ToDE}}" hreflang="de" lang="de" title="Deutsch">DE</a>
        </div>
        <a class="nav-dl" href="https://github.com/diver80/mailcove/releases/latest">Download</a>
      </div>
    </div>
  </header>

  <main class="container topic">
    <div class="crumbs"><a href="../">MailCove</a> › {{.Guide}}</div>
    <article>
      <h1>{{.H1}}</h1>
{{.Body}}
    </article>

    <div class="cta-banner">
      <div>
        <h3>{{.CTATitle}}</h3>
        <p>{{.CTAText}}</p>
      </div>
      <div class="cta-row" style="margin:0;">
        <a class="btn primary" href="https://github.com/diver80/mailcove/releases/latest">{{.Download}}</a>
        <a class="btn" href="https://github.com/diver80/mailcove">{{.Source}}</a>
      </div>
    </div>

    <h2>{{.More}}</h2>
    <ul class="more">
{{- range .Others}}
      <li><a href="../{{.Slug}}/">{{.Short}}</a><span>{{.Card}}</span></li>
{{- end}}
      <li><a href="https://github.com/diver80/mailcove/blob/main/docs/SETUP.md">{{.Setup}}</a></li>
    </ul>
  </main>

  <footer>
    <div class="container foot-row">
      <span>© 2026 MailCove · MIT</span>
      <div class="foot-links">
        <a href="../">MailCove</a>
        <a href="https://github.com/diver80/mailcove">GitHub</a>
        <a href="https://github.com/diver80/mailcove/releases">Releases</a>
      </div>
    </div>
  </footer>
</body>
</html>
`
