package nativeui

import (
	"strings"
	"unicode"

	"github.com/diver80/mailcove/internal/config"
)

// Text snippets: ";alias" and Tab in the compose text becomes the saved template. A template's
// alias comes from its name ("Meeting follow-up" is ;meeting-follow-up), and the start of it is
// enough as long as only one template has it.

// composeSnippetKey is a template as the HTML editor knows it.
type composeSnippetKey struct {
	ID    string `json:"id"`
	Alias string `json:"alias"`
}

func isSnippetRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// composeSnippetAlias derives a template's alias from its name ("" when that has no letters).
func composeSnippetAlias(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !isSnippetRune(r) }), "-")
}

func (a *App) composeSnippetKeys() []composeSnippetKey {
	keys := make([]composeSnippetKey, 0, len(a.cfg.App.ComposeTemplates))
	for _, t := range a.cfg.App.ComposeTemplates {
		if al := composeSnippetAlias(t.Name); al != "" {
			keys = append(keys, composeSnippetKey{ID: t.ID, Alias: al})
		}
	}
	return keys
}

// matchComposeSnippet finds the template of a typed alias: the one with this alias, else the only
// one whose alias starts with it. The editor's page does the same (snippetFor in compose_editor.go).
func matchComposeSnippet(keys []composeSnippetKey, typed string) (id string) {
	typed = strings.ToLower(typed)
	if typed == "" {
		return ""
	}
	for _, k := range keys {
		if k.Alias == typed {
			return k.ID
		}
	}
	for _, k := range keys {
		if strings.HasPrefix(k.Alias, typed) {
			if id != "" {
				return ""
			}
			id = k.ID
		}
	}
	return id
}

// snippetBeforeCaret returns the alias typed right before the caret (rune offset) and where its
// ";" stands. The ";" must start a word.
func snippetBeforeCaret(body []rune, caret int) (start int, typed string, ok bool) {
	if caret < 0 || caret > len(body) {
		return 0, "", false
	}
	i := caret
	for i > 0 && (isSnippetRune(body[i-1]) || body[i-1] == '-') {
		i--
	}
	if i == 0 || i == caret || body[i-1] != ';' || i > 1 && !unicode.IsSpace(body[i-2]) {
		return 0, "", false
	}
	return i - 1, string(body[i:caret]), true
}

func (a *App) composeTemplateByID(id string) (config.ComposeTemplate, bool) {
	for _, t := range a.cfg.App.ComposeTemplates {
		if id != "" && t.ID == id {
			return t, true
		}
	}
	return config.ComposeTemplate{}, false
}

// expandComposeSnippet is Tab in the compose text field with the selection start..end: it puts the
// template in place of the alias before the caret, and reports whether there was one.
func (a *App) expandComposeSnippet(start, end int) bool {
	body := []rune(a.composeBody)
	at, typed, ok := snippetBeforeCaret(body, end)
	if start != end || !ok || a.composeBusy {
		return false
	}
	tpl, ok := a.composeTemplateByID(matchComposeSnippet(a.composeSnippetKeys(), typed))
	if !ok {
		return false
	}
	a.composeBody = string(body[:at]) + string(body[end:])
	a.composeCaret, a.composeCaretBody, a.composeCaretOK = at, a.composeBody, true
	a.insertComposeTemplate(tpl)
	a.notifyUI()
	return true
}

// NotifyComposeSnippet inserts the template whose alias the HTML editor just removed (UI thread).
func (a *App) NotifyComposeSnippet(id string) {
	if tpl, ok := a.composeTemplateByID(id); ok && a.composeOpen {
		a.insertComposeTemplate(tpl)
	}
}

// refreshComposeSnippets tells the HTML editor about changed templates.
func (a *App) refreshComposeSnippets() {
	if a.composeOpen && a.composeEditor != nil && a.composeEditor.Widget() != nil {
		a.composeEditor.UpdateTheme(a.composeThemePalette())
	}
}
