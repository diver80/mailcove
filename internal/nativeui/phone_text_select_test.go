package nativeui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/diver80/mailcove/internal/backend"
)

// The mail body is selectable on phones again (no ShareSelection workaround). Guard the two
// touch behaviours that relies on: a tap still follows a link, and a long press offers Copy.
func TestPhoneSelectableMarkdownKeepsLinkTapsAndOffersCopy(t *testing.T) {
	var followed string
	opts := &markdown.Options{OnLink: func(u string) bool { followed = u; return true }}
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			markdown.View("Hallo Frank, bitte [Accept invite](https://example.com/x) klicken und diesen langen Satz markieren.", opts)
		})
	}, 390, 300)
	tt.Frame()
	r, ok := tt.Find("Hallo Frank, bitte Accept invite klicken und diesen langen Satz markieren.")
	if !ok {
		t.Fatalf("paragraph not found; texts=%v", tt.Texts())
	}
	link := ui.Point{X: r.X + 165, Y: r.Y + 9}
	tt.FingerDown(link)
	tt.Frame()
	tt.FingerUp(link)
	tt.Frame()
	if followed != "https://example.com/x" {
		t.Fatalf("finger tap on link in selectable text did not follow it: %q", followed)
	}

	word := ui.Point{X: r.X + 40, Y: r.Y + 9}
	tt.FingerDown(word)
	for i := 0; i < 8; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Fatalf("long press on selectable mail text should offer Copy, edit menu=%v", menu)
	}
	tt.FingerUp(word)
	tt.Frame()
	if !tt.Command("copy") || tt.Clipboard() != "Frank" {
		t.Fatalf("held on a word, copied %q", tt.Clipboard())
	}
}

func TestPhoneSelectableBodyTextPrefersPlainPart(t *testing.T) {
	if got := phoneSelectableBodyText(&backend.MessageDetail{BodyText: " Hallo \n"}, "md"); got != "Hallo" {
		t.Fatalf("plain part: got %q", got)
	}
	if got := phoneSelectableBodyText(&backend.MessageDetail{}, " aus HTML "); got != "aus HTML" {
		t.Fatalf("HTML fallback: got %q", got)
	}
}
