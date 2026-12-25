package nativeui

import (
	"testing"

	"github.com/diver80/mailcove/internal/backend"
)

func TestCleanLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://shop.example/p/1?utm_source=nl&utm_medium=email":              "https://shop.example/p/1",
		"https://shop.example/p?id=7&utm_source=nl&color=a%20b+c#size":         "https://shop.example/p?id=7&color=a%20b+c#size",
		"https://shop.example/p?b=2&a=1&fbclid=x&&c":                           "https://shop.example/p?b=2&a=1&&c",
		"https://shop.example/?UTM_Campaign=x&q=%C3%A4":                        "https://shop.example/?q=%C3%A4",
		"https://news.example/a?mc_cid=1&mc_eid=2#top":                         "https://news.example/a#top",
		"https://news.example/a?_hsenc=1&_hsmi=2&page=3":                       "https://news.example/a?page=3",
		"https://www.zalando.de/x.html?size=42&wickedid=1&gclid=2":             "https://www.zalando.de/x.html?size=42",
		"https://click.tracker.com/c?u=https%3A%2F%2Fa.de%2F%3Futm_source%3D1": "https://click.tracker.com/c?u=https%3A%2F%2Fa.de%2F%3Futm_source%3D1",
	} {
		if got := cleanLink(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	for _, same := range []string{
		"https://a.example/x",
		"https://a.example/x?",
		"https://a.example/x?id=1&ref=mail",
		"https://a.example/x#utm_source=1",
		"https://a.example/login?utm_source=1&t=2",
		"https://a.example/verify-email?utm_source=1",
		"https://a.example/unsubscribe?id=1&utm_source=nl",
		"https://a.example/abmelden?utm_source=nl",
		"https://a.example/password/reset?utm_source=nl",
		"https://a.example/team/invite/abc?utm_source=nl",
		"https://a.example/x?token=abc&utm_source=nl",
		"https://a.example/file?utm_source=nl&X-Amz-Signature=abc",
		"https://a.example/x?utm_source=nl&sig=abc",
		"https://a.example/x?action=unsubscribe&utm_source=nl",
	} {
		if got := cleanLink(same); got != same {
			t.Errorf("changed %s to %s", same, got)
		}
	}
}

func TestMailLinkTarget(t *testing.T) {
	app := newParityApp(t, nil, nil)
	const raw, clean = "https://a.example/x?id=1&utm_source=nl", "https://a.example/x?id=1"
	if got := app.mailLinkTarget(&backend.MessageDetail{}, raw); got != clean {
		t.Errorf("on by default: %s", got)
	}
	m := &backend.MessageDetail{BodyText: "Click the link to sign in"}
	m.Subject = "Sign in to Example"
	if got := app.mailLinkTarget(m, raw); got != raw {
		t.Errorf("changed a link of a sign-in mail: %s", got)
	}
	off := false
	app.cfg.App.CleanLinks = &off
	if got := app.mailLinkTarget(nil, raw); got != raw {
		t.Errorf("switched off: %s", got)
	}
}
