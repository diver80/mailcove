package nativeui

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/copilot"
)

// The assistant cites mails as [3] (see copilot.MailRef). Its answers show these numbers as links,
// and list the cited mails below.

// citationScheme is the link target of a citation; the number follows.
const citationScheme = "mailcove-mail:"

// maxCitedMails is how many cited mails an answer lists below it; the links work for all.
const maxCitedMails = 8

var citationRE = regexp.MustCompile(`\[\d{1,5}(?:\s*,\s*\d{1,5})*\]`)

func (a *App) chatRef(n int) (copilot.MailRef, bool) {
	for _, r := range a.chatRefs {
		if r.N == n {
			return r, true
		}
	}
	return copilot.MailRef{}, false
}

// eachCitation calls f with every citation of md: its place and its numbers, all of known mails.
// Code, links and images are left alone.
func (a *App) eachCitation(md string, f func(start, end int, nums []int)) {
	if len(a.chatRefs) == 0 {
		return
	}
	pos, fence := 0, ""
	for _, line := range strings.SplitAfter(md, "\n") {
		start := pos
		pos += len(line)
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		for _, m := range citationRE.FindAllStringIndex(line, -1) {
			from, to := m[0], m[1]
			if strings.Count(line[:from], "`")%2 == 1 || // in `code`
				from > 0 && line[from-1] == '\\' ||
				to < len(line) && (line[to] == '(' || line[to] == ':' && strings.TrimSpace(line[:from]) == "") {
				continue
			}
			var nums []int
			for _, p := range strings.Split(line[from+1:to-1], ",") {
				n, _ := strconv.Atoi(strings.TrimSpace(p))
				if _, ok := a.chatRef(n); !ok {
					nums = nil
					break
				}
				nums = append(nums, n)
			}
			if len(nums) > 0 {
				f(start+from, start+to, nums)
			}
		}
	}
}

// linkCitations makes the citations in an answer links.
func (a *App) linkCitations(md string) string {
	var b strings.Builder
	last := 0
	a.eachCitation(md, func(start, end int, nums []int) {
		b.WriteString(md[last:start])
		if start > 0 && md[start-1] == '!' {
			b.WriteString(" ") // "!" and a link make a picture
		}
		for i, n := range nums {
			if i > 0 {
				b.WriteString(", ") // the numbers show without brackets
			}
			fmt.Fprintf(&b, `[\[%d\]](%s%d)`, n, citationScheme, n)
		}
		last = end
	})
	return b.String() + md[last:]
}

// openCitation opens the mail cited as n (UI thread).
func (a *App) openCitation(ctx context.Context, n string) {
	num, _ := strconv.Atoi(n)
	ref, ok := a.chatRef(num)
	if !ok {
		return
	}
	switch a.navID {
	case "calendar", "contacts", "activity":
		a.setNav("recent")
		a.startMessageLoad(ctx)
	}
	a.SelectMessage(ctx, ref.ID)
	a.phoneShowRoutes(phoneRouteList, phoneRouteMail)
}

// renderCitedMails lists the mails an answer cites, each a button that opens it.
func (a *App) renderCitedMails(e ChatEntry) {
	var cited []copilot.MailRef
	seen := map[int]bool{}
	a.eachCitation(e.Content, func(_, _ int, nums []int) {
		for _, n := range nums {
			if ref, _ := a.chatRef(n); !seen[n] && len(cited) < maxCitedMails {
				seen[n] = true
				cited = append(cited, ref)
			}
		}
	})
	if len(cited) == 0 {
		return
	}
	ui.Column().Key("cites-"+e.ID).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for _, ref := range cited {
			n := strconv.Itoa(ref.N)
			subject := ref.Subject
			if subject == "" {
				subject = a.tr("(kein Betreff)", "(no subject)")
			}
			ui.Button("").Key("cite-"+e.ID+"-"+n).Label(a.trf("Mail %s öffnen: %s", "Open email %s: %s", n, subject)).
				Style(s.Width(s.Fill), s.Padding(5, 9)).Style(phoneTapHeight()...).OnClick(func() {
				a.openCitation(context.Background(), n)
				a.notifyUI()
			}).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
					ui.Text("["+n+"]").Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.NoShrink(true))
					ui.Text(subject).Style(s.FontSize(11.5), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
				})
			})
		}
	})
}
