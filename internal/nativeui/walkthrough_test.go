package nativeui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/config"
)

// TestRenderWalkthroughs builds the captioned walkthroughs of the README and the website into
// MAILCOVE_WALKTHROUGHS, in English and German:
//
//	MAILCOVE_WALKTHROUGHS=docs/walkthroughs go test -timeout 10m ./internal/nativeui -run TestRenderWalkthroughs
//
// Each is a title card, slides of the real UI with demo data, a caption and numbered frames, and
// an outro: <id>-<lang>.mp4 with its poster <id>-<lang>.png, and an English <id>-en.gif for the
// README. MAILCOVE_WALKTHROUGH_SLIDES=<dir> also writes every slide as a PNG, to check them.
// A frame is found by the UI text it surrounds: a text that is gone fails the test.
func TestRenderWalkthroughs(t *testing.T) {
	dir := os.Getenv("MAILCOVE_WALKTHROUGHS")
	if dir == "" {
		t.Skip("MAILCOVE_WALKTHROUGHS not set")
	}
	// go test runs in the package folder: relative paths mean the repository.
	if !filepath.IsAbs(dir) {
		dir = filepath.Join("..", "..", dir)
	}
	slideDir := os.Getenv("MAILCOVE_WALKTHROUGH_SLIDES")
	for _, d := range []string{dir, slideDir} {
		if d != "" {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	realHome, _ := os.UserHomeDir()
	ff := findFFmpeg(t, realHome)
	pinDocClock(t)
	t.Setenv("HOME", "/Users/you")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	icon := decodeAppIcon(t)
	for _, lang := range []string{"en", "de"} {
		for _, w := range walkthroughs() {
			name := w.id + "-" + lang
			frames := []wtFrame{{wtCard(icon, "Walkthrough", w.title.in(lang), w.sub.in(lang)), 2.6}}
			for i, s := range w.slides {
				img := s.render(t, lang, i+1, len(w.slides))
				if i == w.poster {
					writePNG(t, filepath.Join(dir, name+".png"), img)
				}
				frames = append(frames, wtFrame{img, 5.8})
			}
			frames = append(frames, wtFrame{wtCard(icon, "MailCove "+videoReleaseVersion(),
				loc{"Every inbox. One calm cove.", "Alle Postfächer. Ein ruhiger Ort."}.in(lang),
				loc{"Free and open source · github.com/diver80/mailcove", "Kostenlos und Open Source · github.com/diver80/mailcove"}.in(lang)), 3})
			if slideDir != "" {
				for i, f := range frames {
					writePNG(t, filepath.Join(slideDir, fmt.Sprintf("%s-%02d.png", name, i)), f.img)
				}
			}
			if !t.Failed() {
				encodeWalkthrough(t, ff, filepath.Join(dir, name), frames, lang == "en")
			}
		}
	}
}

const (
	wtW, wtH    = 1920, 1200
	wtCaptionH  = 200
	wtFPS       = 24
	wtFadeSteps = 9
	wtLogicalW  = 1280
)

// loc is a text in English and German.
type loc struct{ en, de string }

func (l loc) in(lang string) string {
	if lang == "de" {
		return l.de
	}
	return l.en
}

type walkthrough struct {
	id         string
	title, sub loc
	poster     int // index of the slide on the poster
	slides     []wtSlide
}

// wtSlide is one slide: setup puts the demo app into the state to show. marks are the texts to
// frame, numbered as the caption refers to them; "a|b" frames everything from a to b,
// and "<" in front takes in the icon left of the text.
type wtSlide struct {
	title, text loc
	theme       string
	setup       func(a *App, l func(en, de string) string)
	marks       []loc
	scroll      loc      // text to bring up into view first
	dialog      bool     // a tall dialog: more room, smaller
	compose     bool     // the compose window instead of the main window
	phones      []string // phone routes (or wtPhoneDrawer) side by side instead of the desktop
}

type wtFrame struct {
	img  *image.RGBA
	secs float64
}

// wtPhoneDrawer stands for the list with its drawer open in wtSlide.phones.
const wtPhoneDrawer = "drawer"

func (s wtSlide) render(t *testing.T, lang string, n, total int) *image.RGBA {
	t.Helper()
	l := func(en, de string) string { return loc{en, de}.in(lang) }
	out := image.NewRGBA(image.Rect(0, 0, wtW, wtH))
	shotH := wtH - wtCaptionH
	draw.Draw(out, image.Rect(0, wtH-wtCaptionH, wtW, wtH), vidRender(wtCaption(s.title.in(lang), s.text.in(lang), n, total), wtW, wtCaptionH, 1), image.Point{}, draw.Src)

	if len(s.phones) > 0 {
		draw.Draw(out, image.Rect(0, 0, wtW, shotH), image.NewUniform(vidBG), image.Point{}, draw.Src)
		const pw, ph, scale, gap = 390, 844, 1.1, 90
		const w, h = 429, 928 // pw, ph at scale
		x := (wtW - len(s.phones)*w - (len(s.phones)-1)*gap) / 2
		for _, route := range s.phones {
			app := walkthroughApp(t, lang, "diver")
			if s.setup != nil {
				s.setup(app, l)
			}
			if route == wtPhoneDrawer {
				route, app.phone.drawer = phoneRouteList, true
			}
			app.phone.router = ui.NewRouter(route)
			tt := ui.NewTester(app.RenderMain, pw, ph)
			tt.SetScale(scale)
			settle(tt)
			r := image.Rect(x, (shotH-h)/2, x+w, (shotH-h)/2+h)
			vidFillRRect(out, r.Inset(-10), 40, color.NRGBA{70, 74, 90, 255})
			under := vidCloneRGBA(out)
			draw.Draw(out, r, tt.Image(), image.Point{}, draw.Src)
			vidRoundCorners(out, under, r, 30, true, true)
			x += w + gap
		}
		return out
	}

	theme := s.theme
	if theme == "" {
		theme = "diver"
	}
	app := walkthroughApp(t, lang, theme)
	if s.setup != nil {
		s.setup(app, l)
	}
	view := app.RenderMain
	if s.compose {
		view = app.RenderComposeWindow
	}
	logicalW := float32(wtLogicalW)
	if s.dialog {
		logicalW = 1480
	}
	scale := wtW / logicalW
	tt := ui.NewTester(view, logicalW, float32(shotH)/scale)
	tt.SetScale(scale)
	settle(tt)
	if to := s.scroll.in(lang); to != "" {
		mid := pt(logicalW/2, float32(shotH)/scale/2)
		for range 60 {
			if r, ok := wtFind(tt, to); ok && r.Y < 190 {
				break
			}
			tt.Wheel(mid, 0, 40, false, 0)
			settle(tt)
		}
	}
	draw.Draw(out, image.Rect(0, 0, wtW, shotH), tt.Image(), image.Point{}, draw.Src)
	for i, m := range s.marks {
		var r ui.Rect
		texts, icon := strings.CutPrefix(m.in(lang), "<")
		for j, text := range strings.Split(texts, "|") {
			f, ok := wtFind(tt, text)
			if !ok {
				t.Errorf("%s %q: no %q among %q", lang, s.title.en, text, tt.Texts()[min(len(tt.Texts()), 85):])
				continue
			}
			if j == 0 {
				r = f
				continue
			}
			x2, y2 := max(r.X+r.W, f.X+f.W), max(r.Y+r.H, f.Y+f.H)
			r.X, r.Y = min(r.X, f.X), min(r.Y, f.Y)
			r.W, r.H = x2-r.X, y2-r.Y
		}
		if icon {
			r.X, r.W = r.X-24, r.W+24
		}
		px := image.Rect(int(r.X*scale)-13, int(r.Y*scale)-9, int((r.X+r.W)*scale)+13, int((r.Y+r.H)*scale)+9)
		wtMark(out, px.Intersect(image.Rect(4, 4, wtW-4, shotH-4)), i+1)
	}
	return out
}

// wtFind is Find for a text that is only the beginning of what the UI shows.
func wtFind(tt *ui.Tester, text string) (ui.Rect, bool) {
	if r, ok := tt.Find(text); ok {
		return r, true
	}
	for _, full := range tt.Texts() {
		if strings.HasPrefix(strings.TrimLeft(full, "✓ "), text) {
			return tt.Find(full)
		}
	}
	return ui.Rect{}, false
}

func settle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
}

var wtAccent = color.NRGBA{245, 158, 11, 255}

// wtMark draws a numbered frame around r.
func wtMark(dst *image.RGBA, r image.Rectangle, n int) {
	ring := func(r image.Rectangle, rad, width float64, c color.NRGBA) {
		inner := r.Inset(int(width))
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if cov := vidRRectCov(x, y, r, rad) - vidRRectCov(x, y, inner, rad-width); cov > 0 {
					vidOver(dst.Pix, dst.PixOffset(x, y), c, cov)
				}
			}
		}
	}
	ring(r.Inset(-3).Intersect(dst.Bounds()), 15, 10, color.NRGBA{0, 0, 0, 110})
	ring(r, 12, 4, wtAccent)
	const d = 38
	cx, cy := min(r.Max.X+9, dst.Bounds().Dx()-d/2-4), r.Max.Y+6
	vidFillCircle(dst, float64(cx), float64(cy), d/2+3, color.NRGBA{255, 255, 255, 255})
	vidFillCircle(dst, float64(cx), float64(cy), d/2, wtAccent)
	num := vidRender(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center),
			style.Background(style.RGB(wtAccent.R, wtAccent.G, wtAccent.B))).Children(func() {
			ui.Text(fmt.Sprint(n)).Style(style.FontSize(20), style.FontWeight(style.Bold), style.TextColor(style.RGB(20, 20, 28)))
		})
	}, 24, 26, 1)
	draw.Draw(dst, image.Rect(cx-12, cy-13, cx+12, cy+13), num, image.Point{}, draw.Src)
}

func wtCaption(title, text string, n, total int) func() {
	accent := style.RGB(wtAccent.R, wtAccent.G, wtAccent.B)
	return func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(vidBG.R, vidBG.G, vidBG.B)), style.Padding(0, 60), style.Gap(26), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(7), style.Height(118), style.Radius(4), style.Background(accent), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(10)).Children(func() {
				ui.Text(title).Style(style.FontSize(40), style.FontWeight(style.Bold), style.TextColor(vidWhite))
				ui.Text(text).Style(style.FontSize(26), style.TextColor(style.RGBA(255, 255, 255, 0.82)))
			})
			ui.Text(fmt.Sprintf("%d / %d", n, total)).Style(style.FontSize(22), style.FontWeight(style.Bold), style.TextColor(accent), style.NoShrink(true))
		})
	}
}

func wtCard(icon image.Image, kicker, title, sub string) *image.RGBA {
	bmp := ui.NewBitmap(icon)
	return vidRender(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(vidBG.R, vidBG.G, vidBG.B)), style.Justify(style.Center), style.Padding(0, 170), style.Gap(26)).Children(func() {
			ui.Image(bmp).Style(style.Width(130), style.Height(130))
			ui.Text(kicker).Style(style.FontSize(30), style.FontWeight(style.Bold), style.TextColor(style.RGB(wtAccent.R, wtAccent.G, wtAccent.B)))
			ui.Text(title).Style(style.FontSize(88), style.FontWeight(style.Bold), style.TextColor(vidWhite))
			ui.Text(sub).Style(style.FontSize(36), style.TextColor(style.RGBA(255, 255, 255, 0.8)))
		})
	}, wtW, wtH, 1)
}

// writePNG writes img without alpha: ffmpeg starts over when the pixel format changes in between.
func writePNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	img = vidCloneRGBA(img)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// encodeWalkthrough writes base.mp4 with short cross-fades and, with gif, base.gif for places
// that play no video.
func encodeWalkthrough(t *testing.T, ff, base string, frames []wtFrame, gif bool) {
	t.Helper()
	cmd := exec.Command(ff, "-y", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", "rgba", "-s", fmt.Sprintf("%dx%d", wtW, wtH), "-r", fmt.Sprint(wtFPS), "-i", "-",
		"-an", "-c:v", "libx264", "-preset", "slow", "-tune", "stillimage", "-crf", "26", "-pix_fmt", "yuv420p", "-movflags", "+faststart", base+".mp4")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	write := func(pix []byte) {
		if _, err := in.Write(pix); err != nil {
			t.Fatalf("ffmpeg write: %v", err)
		}
	}
	for i, f := range frames {
		n := int(math.Round(f.secs * wtFPS))
		if i > 0 {
			for k := wtFadeSteps; k > 0; k-- {
				mix := vidCloneRGBA(f.img)
				vidBlend(mix, frames[i-1].img, float64(k)/(wtFadeSteps+1))
				write(mix.Pix)
				n--
			}
		}
		for range n {
			write(f.img.Pix)
		}
	}
	_ = in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("ffmpeg: %v", err)
	}
	if !gif {
		return
	}
	tmp := t.TempDir()
	var list strings.Builder
	for i, f := range frames {
		p := filepath.Join(tmp, fmt.Sprintf("%02d.png", i))
		writePNG(t, p, f.img)
		fmt.Fprintf(&list, "file '%s'\nduration %.1f\n", p, f.secs)
		if i == len(frames)-1 {
			fmt.Fprintf(&list, "file '%s'\n", p)
		}
	}
	lp := filepath.Join(tmp, "list.txt")
	if err := os.WriteFile(lp, []byte(list.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ff, "-y", "-loglevel", "error", "-f", "concat", "-safe", "0", "-i", lp,
		"-vf", "fps=2,scale=1080:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=160:stats_mode=diff[p];[b][p]paletteuse=dither=none:diff_mode=rectangle",
		"-loop", "0", base+".gif").CombinedOutput(); err != nil {
		t.Fatalf("gif: %v %s", err, out)
	}
}

// walkthroughs are the storyboards. A caption says what the reader sees and why it helps.
func walkthroughs() []walkthrough {
	return []walkthrough{
		{
			id:    "daily",
			title: loc{"A day with MailCove", "Ein Tag mit MailCove"},
			sub:   loc{"Focus, keyboard, snooze, rules, calendar and phone", "Fokus, Tastatur, Zurückstellen, Regeln, Kalender und Handy"},
			slides: []wtSlide{
				{
					title: loc{"Only what needs you", "Nur, was dich braucht"},
					text:  loc{"Focus (1) collects unread and starred mail from all accounts. The next meeting (2) is one click away.", "Fokus (1) sammelt ungelesene Mails und solche mit Stern aus allen Konten. Das nächste Meeting (2) ist einen Klick entfernt."},
					marks: []loc{{"<Focus", "<Fokus"}, {"Q4 Architecture Review|Join", "Q4 Architecture Review|Beitreten"}},
				},
				{
					title: loc{"Everything is one ⌘K away", "Alles ist ein ⌘K entfernt"},
					text:  loc{"Commands, folders and accounts in one search field. It also shows you the shortcuts.", "Befehle, Ordner und Konten in einem Suchfeld. Nebenbei lernst du die Tastenkürzel."},
					setup: func(a *App, _ func(en, de string) string) { a.OpenCommandPalette() },
				},
				{
					title: loc{"Not now? Snooze it", "Nicht jetzt? Zurückstellen"},
					text:  loc{"Press b and the mail comes back when you need it: pick a time or type one, such as “fri 3pm”.", "Taste b, und die Mail kommt zurück, wenn du sie brauchst: Zeit wählen oder eintippen, etwa „morgen 8:30“."},
					setup: func(a *App, _ func(en, de string) string) { a.snoozeKey() },
				},
				{
					title: loc{"Your keys, not ours", "Deine Kürzel, nicht unsere"},
					text:  loc{"Start with the Gmail, Superhuman or Thunderbird preset (1), then give any action a key of its own.", "Starte mit der Voreinstellung für Gmail, Superhuman oder Thunderbird (1) und belege jede Aktion neu."},
					setup: func(a *App, _ func(en, de string) string) {
						a.OpenSettings()
						a.settings.tab = settingsTabKeyboard
						a.settings.keyboard = config.Keyboard{Preset: keyPresetGmail}
					},
					marks:  []loc{{"Gmail", "Gmail"}},
					dialog: true,
				},
				{
					title:  loc{"Rules from an example", "Regeln aus einem Beispiel"},
					text:   loc{"Check two mails, press q: MailCove suggests the rule and shows what it would catch before you save it.", "Zwei Mails markieren, Taste q: MailCove schlägt die Regel vor und zeigt vor dem Speichern, was sie erfasst."},
					setup:  wtQuickRule,
					dialog: true,
				},
				{
					title: loc{"The calendar sits beside your mail", "Der Kalender liegt neben der Mail"},
					text:  loc{"Google, Microsoft 365 and CalDAV synced both ways, next to local calendars and iCal feeds.", "Google, Microsoft 365 und CalDAV in beide Richtungen synchron, dazu lokale Kalender und iCal-Abos."},
					theme: "diver-light",
					setup: func(a *App, _ func(en, de string) string) {
						a.navID, a.calViewMode = "calendar", 1
					},
				},
				{
					title:  loc{"The same on Android", "Genauso auf Android"},
					text:   loc{"Starts in Focus, folders behind ☰, swipes in list and mail. Accounts move over from the desktop by QR code.", "Start im Fokus, Ordner hinter ☰, Wischen in Liste und Mail. Konten kommen per QR-Code vom Computer."},
					phones: []string{phoneRouteList, wtPhoneDrawer, phoneRouteMail},
				},
			},
		},
		{
			id:     "ai",
			title:  loc{"AI on your terms", "KI nach deinen Regeln"},
			poster: 4,
			sub:    loc{"Local or cloud, and you set the limits", "Lokal oder Cloud, und du setzt die Grenzen"},
			slides: []wtSlide{
				{
					title: loc{"The point of a long mail", "Lange Mail, kurzer Sinn"},
					text:  loc{"Press ⇧A for the key facts and deadlines (1). It reads the mail and changes nothing.", "⇧A nennt Kernaussage und Fristen (1). Die Mail wird nur gelesen, nicht verändert."},
					setup: func(a *App, l func(en, de string) string) {
						a.inspectorMode = "summarize"
						a.inspectorResult = l("**In short:** Alice needs your approval for the Q4 rollout (**17,800 EUR**) and suggests a call today at **2 pm**.\n\n- **Deadline:** Friday\n- **Open question:** does 2 pm work for you?",
							"**Kernaussage:** Alice braucht deine Freigabe für das Q4-Rollout (**17.800 EUR**) und schlägt heute um **14:00 Uhr** ein Gespräch vor.\n\n- **Frist:** Freitag\n- **Offene Frage:** Passt dir 14:00 Uhr?")
					},
					marks: []loc{{"In short:", "Kernaussage:"}},
				},
				{
					title: loc{"One standard AI, local if you like", "Eine Standard-KI, gern lokal"},
					text:  loc{"Set it once (1) and every feature uses it. With a local model in Ollama, llama.cpp or MTPLX your mail stays on your computer.", "Einmal einstellen (1), alle Funktionen nutzen sie. Mit lokalem Modell in Ollama, llama.cpp oder MTPLX bleiben Mails auf deinem Computer."},
					setup: func(a *App, _ func(en, de string) string) {
						a.direct.ux.aiReadyFn = func(config.AIConfig, string) (bool, string) { return true, "" }
						a.OpenSettings()
						a.settings.tab = settingsTabAI
						a.settings.std.backend, a.settings.std.model = "ollama", "qwen3"
						a.settings.triageOn, a.settings.job.on = true, true
					},
					marks:  []loc{{"Standard AI", "Standard-KI"}},
					dialog: true,
				},
				{
					title: loc{"Writing help beside your text", "Schreibhilfe neben deinem Text"},
					text:  loc{"Draft, shorten or change the tone, then take the result over (1). You press send, never the AI.", "Entwerfen, kürzen, Ton ändern und das Ergebnis übernehmen (1). Senden drückst nur du, nie die KI."},
					setup: func(a *App, l func(en, de string) string) {
						a.OpenComposeReply(a.selectedMsg, l("Hi Alice,\n\n2 pm works for me.", "Hallo Alice,\n\n14:00 Uhr passt mir."))
						a.composeAIOpen = true
						a.composeAIResult = l("Hi Alice,\n\nthank you for the final numbers. The 17,800 EUR are approved. Let us go through the details at 2 pm.",
							"Hallo Alice,\n\nvielen Dank für die finale Kalkulation. Die 17.800 EUR sind freigegeben. Die Details klären wir um 14:00 Uhr.")
					},
					marks:   []loc{{"Use Draft|Insert", "Übernehmen|Einfügen"}},
					compose: true,
				},
				{
					title: loc{"Ask about your day", "Frag nach deinem Tag"},
					text:  loc{"The assistant looks through mail and calendar and shows which tools it used (1).", "Der Assistent sucht in Mails und Kalender und zeigt, welche Werkzeuge er benutzt hat (1)."},
					setup: func(a *App, l func(en, de string) string) {
						a.showCopilot = true
						a.chatEntries = []ChatEntry{
							{ID: "u1", Role: "user", Content: l("What matters today?", "Was steht heute Wichtiges an?")},
							{ID: "a1", Role: "assistant", Tools: []ToolTrace{
								{ID: "t1", Name: "search_messages", Summary: l("4 emails", "4 Mails"), Done: true},
								{ID: "t2", Name: "list_calendar_events", Summary: l("4 events", "4 Termine"), Done: true},
							}, Content: l("- **Budget approval:** Alice needs an answer by Friday (**17,800 EUR**)\n- **Next meeting:** Q4 Architecture Review in 4 minutes\n- **Waiting:** Jonas suggested dates for the workshop",
								"- **Budget-Freigabe:** Alice braucht bis Freitag eine Antwort (**17.800 EUR**)\n- **Nächstes Meeting:** Q4 Architecture Review in 4 Minuten\n- **Offen:** Jonas hat Termine für den Workshop vorgeschlagen")},
						}
					},
					marks: []loc{{"search_messages|list_calendar_events", "search_messages|list_calendar_events"}},
				},
				{
					title:  loc{"AI sorts, you set the limits", "Die KI sortiert, du setzt die Grenzen"},
					text:   loc{"It suggests one action per mail and does only what you allow. Apply whole groups (1), undo a run (2).", "Sie schlägt pro Mail eine Aktion vor und erledigt nur, was du erlaubst. Gruppen übernehmen (1), Läufe zurücknehmen (2)."},
					setup:  wtTriageReview,
					dialog: true,
					marks:  []loc{{"Apply|Dismiss", "Übernehmen|Verwerfen"}, {"Undo", "Rückgängig"}},
				},
				{
					title:  loc{"Let Claude in, account by account", "Claude reinlassen, Konto für Konto"},
					text:   loc{"Read-only by default (1). You choose which mail accounts agents may see (2). They never send mail.", "Standard ist nur Lesen (1). Du wählst, welche Mailkonten Agenten sehen (2). Senden können sie nie."},
					setup:  wtMCP,
					dialog: true,
					scroll: loc{"Local MCP Server", "Lokaler MCP-Server"},
					marks:  []loc{{"Read-only", "Nur Lesen"}, {"Allowed accounts|private@example.org", "Erlaubte Konten|privat@example.org"}},
				},
			},
		},
		{
			id:     "privacy",
			title:  loc{"Private and safe by default", "Privat und sicher ab Werk"},
			poster: 1,
			sub:    loc{"Trackers, fake links, sign-in codes, encryption, backup", "Tracker, falsche Links, Anmeldecodes, Verschlüsselung, Sicherung"},
			slides: []wtSlide{
				{
					title: loc{"Trackers stay outside", "Tracker bleiben draußen"},
					text:  loc{"MailCove counts and blocks tracking pixels (1). Until you load images, senders do not learn when you read.", "MailCove zählt und blockiert Tracking-Pixel (1). Solange du keine Bilder lädst, erfährt der Absender nicht, wann du liest."},
					marks: []loc{{"<1 tracker blocked", "<1 Tracker blockiert"}},
				},
				{
					title: loc{"Fake links are called out", "Falsche Links fallen auf"},
					text:  loc{"When a link opens another site (1) than its text says (2), MailCove asks before it opens anything.", "Öffnet ein Link eine andere Seite (1), als sein Text sagt (2), fragt MailCove, bevor sich etwas öffnet."},
					setup: func(a *App, _ func(en, de string) string) {
						a.linkWarn = linkWarnState{open: true, shown: "bank.example", host: "bank-login.phish.example", run: func() {}}
					},
					marks: []loc{{"The link opens|bank-login.phish.example", "Der Link öffnet|bank-login.phish.example"}, {"Its text says|bank.example", "Sein Text nennt|bank.example"}},
				},
				{
					title: loc{"Sign-in codes, one click", "Anmeldecodes mit einem Klick"},
					text:  loc{"The code of a new mail is ready to copy (1). AI and agents get neither its subject nor its text.", "Der Code aus einer neuen Mail liegt zum Kopieren bereit (1). KI und Agenten bekommen weder Betreff noch Text."},
					setup: func(a *App, _ func(en, de string) string) {
						a.signIn = &signInOffer{signInFind: signInFind{Code: "482 913"}, MsgID: "m9", From: "GitLab <no-reply@gitlab.example>", Sent: clockNow(), Until: clockNow().Add(10 * time.Minute)}
					},
					marks: []loc{{"Sign-in code|Copy code", "Anmeldecode|Code kopieren"}},
				},
				{
					title: loc{"Is it really from Alice?", "Ist das wirklich von Alice?"},
					text:  loc{"The inspector explains in plain words what your mail server found out about the sender.", "Der Inspektor erklärt in klaren Worten, was dein Mailserver über den Absender herausgefunden hat."},
					setup: wtInspector,
				},
				{
					title: loc{"Encryption built in", "Verschlüsselung eingebaut"},
					text:  loc{"S/MIME and OpenPGP without extra tools (1). The content of encrypted mail never goes to an AI.", "S/MIME und OpenPGP ohne Zusatzprogramme (1). Der Inhalt verschlüsselter Mails geht nie an eine KI."},
					setup: func(a *App, l func(en, de string) string) {
						a.OpenComposeReply(a.selectedMsg, l("Hi Alice,\n\nthe contract is attached.\n\nBest regards\nAlex", "Hallo Alice,\n\nder Vertrag liegt bei.\n\nViele Grüße\nAlex"))
						a.composeEncrypt, a.composeSign = true, 1
					},
					marks:   []loc{{"Security:|OpenPGP", "Sicherheit:|OpenPGP"}},
					compose: true,
				},
				{
					title:  loc{"One file for a new computer", "Eine Datei für den neuen Computer"},
					text:   loc{"Accounts, rules and settings in a backup encrypted with your passphrase. No MailCove server involved.", "Konten, Regeln und Einstellungen in einer Sicherung, verschlüsselt mit deinem Kennwort. Ganz ohne MailCove-Server."},
					setup:  func(a *App, _ func(en, de string) string) { wtIntegrations(a) },
					dialog: true,
					scroll: loc{"Backup File", "Sicherungsdatei"},
				},
			},
		},
	}
}
