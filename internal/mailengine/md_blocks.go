package mailengine

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// Markdown blocks in outgoing mail. Compose writes Markdown the way people type mail: a blank line
// separates blocks, and a single line break stays a line break (unlike CommonMark). Within a
// block, headings (#), lists (-, *, •, 1.), quotes (>), rules (---), fenced code (```) and
// tables become their HTML elements. Everything is escaped and styled inline, as mail clients
// ignore style sheets.

var (
	mdHeadingRE = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
	mdOrderedRE = regexp.MustCompile(`^(\d{1,4})[.)]\s+(.*)$`)
	mdRuleRE    = regexp.MustCompile(`^(?:(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$`)
	mdStrikeRE  = regexp.MustCompile(`~~([^~\n]+)~~`)
)

const (
	mdCodeBlockStyle = `padding:8px 10px;border-radius:6px;background:rgba(127,127,127,0.12);font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12.5px;line-height:1.45;white-space:pre-wrap;`
	mdQuoteStyle     = `padding:0 0 0 12px;border-left:3px solid #d0d7de;color:#57606a;`
)

// MarkdownToHTML renders compose Markdown as an HTML fragment for a mail body: escaped, with
// inline styles only.
func MarkdownToHTML(md string) string {
	md = strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n")
	var b strings.Builder
	writeMarkdownHTML(&b, md)
	return b.String()
}

// hasMarkdownMarkup reports whether text uses Markdown worth an HTML alternative: emphasis,
// code, links, tables, lists or headings. A "> " quote alone does not count: plain replies
// quote that way.
func hasMarkdownMarkup(text string) bool {
	if mdBoldRE.MatchString(text) || mdCodeRE.MatchString(text) || mdStrikeRE.MatchString(text) ||
		mdLinkRE.MatchString(text) || hasMarkdownTable(text) {
		return true
	}
	prevOrdered := false
	for _, ln := range strings.Split(text, "\n") {
		tr := strings.TrimSpace(ln)
		if mdBulletText(tr) != "" || mdHeadingRE.MatchString(tr) || strings.HasPrefix(tr, "```") {
			return true
		}
		// Two numbered lines in a row: one alone is as likely a date ("10. Mai …").
		ordered := mdOrderedRE.MatchString(tr)
		if ordered && prevOrdered {
			return true
		}
		prevOrdered = ordered
	}
	return false
}

// mdBulletText returns a bullet line's text ("- a" -> "a"), or "" for any other line.
func mdBulletText(tr string) string {
	for _, p := range []string{"- ", "* ", "• ", "+ "} {
		if strings.HasPrefix(tr, p) {
			if t := strings.TrimSpace(tr[len(p):]); t != "" {
				return t
			}
		}
	}
	return ""
}

func mdBlockMargin(first bool) string {
	if first {
		return "margin:0;"
	}
	return "margin:10px 0 0 0;"
}

// writeMarkdownHTML writes text block by block.
func writeMarkdownHTML(b *strings.Builder, text string) {
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	first := true
	var para []string
	flush := func() {
		if len(para) > 0 {
			writeBlock(b, para, first)
			first, para = false, nil
		}
	}
	for i := 0; i < len(lines); {
		tr := strings.TrimSpace(lines[i])
		switch {
		case tr == "":
			flush()
			i++
		case strings.HasPrefix(tr, "```"):
			flush()
			end := i + 1
			for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), "```") {
				end++
			}
			b.WriteString(`<pre style="` + mdBlockMargin(first) + mdCodeBlockStyle + `">`)
			b.WriteString(html.EscapeString(strings.Join(lines[i+1:min(end, len(lines))], "\n")))
			b.WriteString(`</pre>`)
			first = false
			i = end + 1
		case mdHeadingRE.MatchString(tr):
			flush()
			m := mdHeadingRE.FindStringSubmatch(tr)
			lvl := len(m[1])
			size := map[int]string{1: "22px", 2: "18px", 3: "16px"}[lvl]
			if size == "" {
				size = "14px"
			}
			top := "16px"
			if first {
				top = "0"
			}
			tag := "h" + strconv.Itoa(lvl)
			b.WriteString("<" + tag + ` style="margin:` + top + ` 0 6px 0;font-size:` + size + `;font-weight:700;line-height:1.3;">`)
			b.WriteString(formatRichInlineHTML(m[2]))
			b.WriteString("</" + tag + ">")
			first = false
			i++
		case mdRuleRE.MatchString(tr) && !strings.Contains(tr, "|"):
			flush()
			b.WriteString(`<hr style="border:none;border-top:1px solid #d0d7de;margin:14px 0;">`)
			first = false
			i++
		case mdBulletText(tr) != "" || mdOrderedRE.MatchString(tr):
			flush()
			ordered := mdBulletText(tr) == ""
			end := i
			var items []string
			for end < len(lines) {
				t := strings.TrimSpace(lines[end])
				if ordered {
					m := mdOrderedRE.FindStringSubmatch(t)
					if m == nil {
						break
					}
					items = append(items, m[2])
				} else {
					it := mdBulletText(t)
					if it == "" {
						break
					}
					items = append(items, it)
				}
				end++
			}
			tag, start := "ul", ""
			if ordered {
				tag = "ol"
				if m := mdOrderedRE.FindStringSubmatch(tr); m != nil && m[1] != "1" {
					start = ` start="` + m[1] + `"`
				}
			}
			top := "8px"
			if first {
				top = "0"
			}
			b.WriteString("<" + tag + start + ` style="margin:` + top + ` 0 0 0;padding-left:22px;">`)
			for _, it := range items {
				b.WriteString(`<li style="margin:2px 0;">`)
				b.WriteString(formatRichInlineHTML(it))
				b.WriteString(`</li>`)
			}
			b.WriteString("</" + tag + ">")
			first = false
			i = end
		case strings.HasPrefix(tr, ">"):
			flush()
			end := i
			var inner []string
			for end < len(lines) {
				t := strings.TrimSpace(lines[end])
				if !strings.HasPrefix(t, ">") {
					break
				}
				t = strings.TrimPrefix(t, ">")
				inner = append(inner, strings.TrimPrefix(t, " "))
				end++
			}
			b.WriteString(`<blockquote style="` + mdBlockMargin(first) + mdQuoteStyle + `">`)
			writeMarkdownHTML(b, strings.Join(inner, "\n"))
			b.WriteString(`</blockquote>`)
			first = false
			i = end
		default:
			para = append(para, lines[i])
			i++
		}
	}
	flush()
}
