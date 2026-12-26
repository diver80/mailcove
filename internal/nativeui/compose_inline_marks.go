package nativeui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The AI rewrites a selected passage of the HTML editor without seeing any HTML: every element
// becomes a pair of numbered marks around its text, ⟦3⟧like this⟦/3⟧ (⟦4/⟧ when it holds none).
// The answer is put together from the user's own elements again, so the formatting survives and the
// AI cannot add markup.

// markedPassage is a passage with marks and the elements behind them.
type markedPassage struct {
	Text        string
	els         []*html.Node // els[n-1] is the element of mark n
	hasText     []bool       // the element holds text
	blankEnd    []bool       // … which ends with a blank
	lead, trail string       // blanks around the passage, which the AI does not see
}

var passageMarkRE = regexp.MustCompile(`⟦\s*(/?)\s*(\d{1,4})\s*(/?)\s*⟧`)

func passageVoid(n *html.Node) bool {
	return n.DataAtom == atom.Img || n.DataAtom == atom.Hr
}

func passageBlock(n *html.Node) bool {
	switch n.DataAtom {
	case atom.P, atom.Div, atom.Li, atom.Blockquote, atom.Pre, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Td, atom.Th:
		return true
	}
	return passageContainer(n)
}

// passageContainer reports elements that hold other elements, never text.
func passageContainer(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Ul, atom.Ol, atom.Table, atom.Thead, atom.Tbody, atom.Tfoot, atom.Tr, atom.Colgroup:
		return true
	}
	return false
}

// passageNeeded reports elements that must be in the answer: without them content is lost.
func passageNeeded(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Img, atom.Hr, atom.A, atom.Table, atom.Thead, atom.Tbody, atom.Tfoot, atom.Tr, atom.Td, atom.Th:
		return true
	}
	return false
}

// passageCells finds a selection across the cells of a table: only parts of the table are in it.
var passageCells = regexp.MustCompile(`(?i)^\s*<(td|th|tr|tbody|thead|tfoot|caption)\b`)

// markPassage turns the HTML of a selection into text with marks.
func markPassage(frag string) (markedPassage, bool) {
	if passageCells.MatchString(frag) {
		return markedPassage{}, false
	}
	nodes, err := html.ParseFragment(strings.NewReader(frag), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return markedPassage{}, false
	}
	var p markedPassage
	var b strings.Builder
	noMarks := strings.NewReplacer("⟦", "[", "⟧", "]")
	var walk func(n *html.Node, pre bool)
	walk = func(n *html.Node, pre bool) {
		switch n.Type {
		case html.TextNode:
			if t := n.Data; pre {
				b.WriteString(noMarks.Replace(t))
			} else if strings.TrimSpace(t) != "" || !strings.Contains(t, "\n") {
				b.WriteString(noMarks.Replace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(t)))
			}
		case html.ElementNode:
			if n.DataAtom == atom.Br {
				b.WriteString("\n")
				return
			}
			p.els = append(p.els, n)
			num := len(p.els)
			from := b.Len()
			p.hasText, p.blankEnd = append(p.hasText, false), append(p.blankEnd, false)
			if passageVoid(n) {
				fmt.Fprintf(&b, "⟦%d/⟧", num)
				return
			}
			fmt.Fprintf(&b, "⟦%d⟧", num)
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, pre || n.DataAtom == atom.Pre)
			}
			own := passageMarkRE.ReplaceAllString(b.String()[from:], "")
			p.hasText[num-1] = strings.TrimSpace(own) != ""
			p.blankEnd[num-1] = !passageBlock(n) && strings.TrimRight(own, " \u00a0") != own
			fmt.Fprintf(&b, "⟦/%d⟧", num)
			if passageBlock(n) {
				b.WriteString("\n")
			}
		}
	}
	for _, n := range nodes {
		walk(n, false)
	}
	const blanks = " \u00a0"
	raw := b.String()
	p.Text = strings.TrimSpace(raw)
	if p.Text != "" {
		p.lead = raw[:len(raw)-len(strings.TrimLeft(raw, blanks))]
		p.trail = raw[len(strings.TrimRight(raw, blanks)):]
	}
	return p, strings.TrimSpace(plainPassage(p.Text)) != ""
}

// plainPassage is an answer without its marks.
func plainPassage(text string) string {
	return strings.TrimSpace(passageMarkRE.ReplaceAllString(text, ""))
}

// openTag writes the start tag of n.
func openTag(b *strings.Builder, n *html.Node) {
	b.WriteString("<" + n.Data)
	for _, at := range n.Attr {
		b.WriteString(" " + at.Key + `="` + html.EscapeString(at.Val) + `"`)
	}
	b.WriteString(">")
}

var tagsAtEndRE = regexp.MustCompile(`(?:<[^<>]*>)+$`)

// blankBetween reports whether the text written so far ends with a blank or the rest of the answer
// starts with one, whatever tags and marks are in between.
func blankBetween(written, rest string) bool {
	const blanks = " \u00a0"
	for {
		m := passageMarkRE.FindStringIndex(rest)
		if m == nil || m[0] != 0 {
			break
		}
		rest = rest[m[1]:]
	}
	written = tagsAtEndRE.ReplaceAllString(written, "")
	return strings.TrimRight(written, blanks) != written || strings.TrimLeft(rest, blanks) != rest
}

// html puts the AI's answer back into the elements of the passage. ok is false when an element is
// missing or empty without which content would be lost, or text stands where none can.
func (p markedPassage) html(answer string) (out string, ok bool) {
	answer = strings.TrimSpace(strings.ReplaceAll(answer, "\r\n", "\n"))
	hasBlocks := false
	for _, n := range p.els {
		hasBlocks = hasBlocks || passageBlock(n)
	}
	var b strings.Builder
	var stack []int
	seen := make([]bool, len(p.els))
	filled := make([]bool, len(p.els))
	closed := make([]bool, len(p.els)) // by its own mark, not by the end of the text
	loose := false                     // text outside of every block, in a paragraph of its own
	closeLoose := func() {
		if loose {
			b.WriteString("</p>")
			loose = false
		}
	}
	pop := func() {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b.WriteString("</" + p.els[n-1].Data + ">")
	}
	inBlock := func() (in, container bool) {
		for i := len(stack) - 1; i >= 0; i-- {
			if n := p.els[stack[i]-1]; passageBlock(n) {
				return true, passageContainer(n)
			}
		}
		return false, false
	}
	ok = true
	text := func(t string, blockBefore, blockAfter bool) {
		if t == "" {
			return
		}
		in, container := inBlock()
		if strings.TrimSpace(t) == "" && strings.Contains(t, "\n") && hasBlocks && (container || !in && !loose) {
			return // the line breaks between blocks
		}
		if container {
			ok = ok && strings.TrimSpace(t) == ""
			return
		}
		if hasBlocks && !in && !loose {
			if t = strings.TrimLeft(t, "\n "); t == "" {
				return
			}
			b.WriteString("<p>")
			loose = true
		}
		if hasBlocks && blockBefore {
			t = strings.TrimLeft(t, "\n")
		}
		if hasBlocks && blockAfter {
			t = strings.TrimRight(t, "\n")
		}
		b.WriteString(strings.ReplaceAll(html.EscapeString(t), "\n", "<br>"))
		if strings.TrimSpace(t) != "" {
			for _, n := range stack {
				filled[n-1] = true
			}
		}
	}
	isBlockMark := func(m []int) bool {
		n, _ := strconv.Atoi(answer[m[4]:m[5]])
		return n >= 1 && n <= len(p.els) && passageBlock(p.els[n-1])
	}
	pos, before := 0, true
	marks := passageMarkRE.FindAllStringSubmatchIndex(answer, -1)
	for _, m := range marks {
		text(answer[pos:m[0]], before, isBlockMark(m))
		pos, before = m[1], isBlockMark(m)
		num, _ := strconv.Atoi(answer[m[4]:m[5]])
		if num < 1 || num > len(p.els) {
			continue
		}
		n := p.els[num-1]
		switch closing := m[2] != m[3]; {
		case passageVoid(n):
			if !closing && !seen[num-1] {
				seen[num-1] = true
				openTag(&b, n)
			}
		case closing:
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == num {
					closed[num-1] = true
					if p.blankEnd[num-1] && !blankBetween(b.String(), answer[m[1]:]) {
						b.WriteString(" ") // or the next word sticks to it
					}
					for len(stack) > i {
						pop()
					}
					break
				}
			}
		default:
			if seen[num-1] {
				continue // once only: a second one could repeat a link or a cell
			}
			if passageBlock(n) {
				closeLoose()
			}
			seen[num-1] = true
			openTag(&b, n)
			if m[6] != m[7] { // ⟦3/⟧ for an element with text: empty now
				b.WriteString("</" + n.Data + ">")
				continue
			}
			stack = append(stack, num)
		}
	}
	text(answer[pos:], before, true)
	for len(stack) > 0 {
		pop()
	}
	closeLoose()
	for i, n := range p.els {
		if passageNeeded(n) && (!seen[i] || p.hasText[i] && (!filled[i] || !closed[i])) {
			return "", false
		}
	}
	return p.lead + b.String() + p.trail, ok
}
