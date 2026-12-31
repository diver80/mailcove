package nativeui

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	_ "github.com/diver80/mailcove/internal/androidmailto" // Android: the activity for email links
)

// mailHandlerID names MailCove where the system wants an identifier: the bundle on macOS, the hidden
// desktop entry on Linux.
const mailHandlerID = "dev.mailcove.app"

// mailHandlerState is which app the system opens email links (mailto:) with. Browsers pass them on.
type mailHandlerState struct {
	Supported bool   // MailCove can be made the default from here
	Default   bool   // MailCove is it
	Current   string // the name of the app that is, "" if there is none or it is unknown
	Asks      bool   // the system lets the user choose in its own settings (Windows)
}

// mailHandler asks the system and changes it. Both run off the UI thread.
type mailHandler struct {
	state func() mailHandlerState
	use   func() error
}

// SetMailHandler lets the settings show and change the system's default mail app.
func (a *App) SetMailHandler(h mailHandler) { a.mailHandler = h }

// refreshMailHandler asks the system again, so the settings follow a change made elsewhere (UI thread).
func (a *App) refreshMailHandler(minAge time.Duration) {
	if a.mailHandler.state == nil || a.mailHandlerBusy || time.Since(a.mailHandlerAt) < minAge {
		return
	}
	a.mailHandlerBusy, a.mailHandlerAt = true, clockNow()
	state, seq := a.mailHandler.state, a.mailHandlerSeq
	go func() {
		st := state()
		a.emitUpdate(func() {
			a.mailHandlerBusy = false
			if seq != a.mailHandlerSeq {
				return // from before the user's click
			}
			a.mailHandlerState = st
			if st.Default {
				a.mailHandlerHint = ""
			}
		})
	}()
}

// useAsMailHandler makes MailCove the default mail app. Only ever called by the user's click (UI thread).
func (a *App) useAsMailHandler() {
	if a.mailHandler.use == nil || a.mailHandlerSetting {
		return
	}
	a.mailHandlerSetting = true
	a.mailHandlerSeq++
	a.mailHandlerHint, a.mailHandlerErr = "", false
	h := a.mailHandler
	a.notifyUI()
	go func() {
		err := h.use()
		st := h.state()
		a.emitUpdate(func() {
			a.mailHandlerSetting = false
			a.mailHandlerSeq++
			a.mailHandlerAt = clockNow()
			a.mailHandlerState = st
			switch {
			case err != nil:
				a.mailHandlerErr = true
				a.mailHandlerHint = a.tr("Das System hat die Änderung nicht übernommen: ", "The system did not accept the change: ") + a.errText(err)
			case st.Default:
			case st.Asks:
				a.mailHandlerHint = a.tr("Wähle in den Windows-Einstellungen, die sich gerade öffnen, bei „MAILTO“ MailCove aus.",
					"In the Windows settings that are opening, choose MailCove for “MAILTO”.")
			default:
				a.mailHandlerErr = true
				a.mailHandlerHint = a.tr("Das System öffnet E-Mail-Links weiterhin mit einem anderen Programm.",
					"The system still opens email links with another app.")
			}
		})
	}()
}

// renderMailHandlerSettings shows which app opens email links and offers to make it MailCove.
func (a *App) renderMailHandlerSettings(field func(key, label string, body func()), note func(string, s.Color)) {
	label := a.tr("Standard-Mailprogramm", "Default mail app")
	if mailHandlerIsAndroid() {
		field("set-mailapp", label, func() {
			ui.Text(a.tr("Tippst du auf eine E-Mail-Adresse, bietet Android MailCove zur Auswahl an. Mit „Immer“ bleibt es dabei. Fragt Android nicht, ist schon eine andere App festgelegt: Entferne das in den Android-Einstellungen dieser App unter „Standardmäßig öffnen“.",
				"When you tap an email address, Android offers MailCove as a choice. “Always” keeps it. If Android does not ask, another app is already set: clear that in this app's Android settings under “Open by default”.")).
				Key("set-mailapp-android").Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
		})
		return
	}
	if a.mailHandler.state == nil {
		return
	}
	a.refreshMailHandler(10 * time.Second)
	st := a.mailHandlerState
	if !st.Supported {
		return
	}
	field("set-mailapp", label, func() {
		text := a.tr("E-Mail-Links aus Browser und anderen Programmen öffnet noch kein Programm.", "No app opens email links from the browser and other apps yet.")
		switch {
		case st.Default:
			text = a.tr("E-Mail-Links aus Browser und anderen Programmen öffnen sich in MailCove.", "Email links from the browser and other apps open in MailCove.")
		case st.Current != "":
			text = a.trf("E-Mail-Links aus Browser und anderen Programmen öffnet derzeit „%s“.", "Email links from the browser and other apps currently open in “%s”.", st.Current)
		}
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(8), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Text(text).Key("set-mailapp-state").Style(s.FontSize(12), s.Grow(1), s.MinWidth(180))
			if !st.Default {
				ui.Button(a.tr("MailCove verwenden", "Use MailCove")).Key("set-mailapp-use").Disabled(a.mailHandlerSetting).Style(tapStyle()...).OnClick(a.useAsMailHandler)
			}
		})
	})
	if a.mailHandlerHint != "" {
		color := s.Palette.TextMuted
		if a.mailHandlerErr {
			color = s.Palette.Danger
		}
		note(a.mailHandlerHint, color)
	}
}

// Swappable in tests.
var mailHandlerIsAndroid = func() bool { return runtime.GOOS == "android" }
