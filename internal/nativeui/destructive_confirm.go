package nativeui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Destructive one-click actions (own keys, outbox mails, calendar/contact sources, filter rules)
// first arm an inline confirm box that names what is lost; only its confirm button acts.
//
// The armed state reuses the app's single press-again slot (keyArmSig/keyArmAt, see confirmKey)
// with its own "destroy:" prefix, so at most one confirm box is open at a time and arming one
// disarms any other. UI thread only.

// destructiveConfirmWindow is how long an armed confirm box stays visible: long enough to read
// the warning, short enough that a forgotten box does not linger.
const destructiveConfirmWindow = 60 * time.Second

const destructiveSigPrefix = "destroy:"

func destructiveSig(action, id string) string {
	return destructiveSigPrefix + action + ":" + id
}

// armDestructive opens the confirm box for action/id.
func (a *App) armDestructive(action, id string) {
	a.keyArmSig, a.keyArmAt = destructiveSig(action, id), clockNow()
}

// destructiveArmed reports whether the confirm box for action/id is open.
func (a *App) destructiveArmed(action, id string) bool {
	return a.keyArmSig == destructiveSig(action, id) && clockNow().Sub(a.keyArmAt) < destructiveConfirmWindow
}

// disarmDestructive closes any open confirm box (keyboard press-again state is left alone).
func (a *App) disarmDestructive() {
	if strings.HasPrefix(a.keyArmSig, destructiveSigPrefix) {
		a.keyArmSig = ""
	}
}

// renderDestructiveConfirm draws the red confirm box: the message naming what is lost, then
// Cancel and the danger button. On phones the buttons are 44pt high and stacked so a mis-tap
// can't hit the other one.
func (a *App) renderDestructiveConfirm(key, message, confirmLabel string, onConfirm func()) {
	phone := phoneTouchTargets()
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Gap(6),
		style.Background(withAlpha(style.Palette.Danger, 0.12)), style.BorderWidth(1), style.BorderColor(withAlpha(style.Palette.Danger, 0.45))).Children(func() {
		ui.Text(message).Style(style.FontSize(11.5), style.TextColor(style.Palette.Text))
		buttons := func() {
			if !phone {
				ui.Spacer()
			}
			ui.Button(a.tr("Abbrechen", "Cancel")).Key(key + "-cancel").Style(a.confirmBtnStyle(phone, false)...).OnClick(func() {
				a.disarmDestructive()
				a.notifyUI()
			})
			ui.Button(confirmLabel).Key(key + "-confirm").Style(a.confirmBtnStyle(phone, true)...).OnClick(func() {
				a.disarmDestructive()
				onConfirm()
				a.notifyUI()
			})
		}
		if phone {
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(buttons)
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(buttons)
		}
	})
}

func (a *App) confirmBtnStyle(phone, danger bool) []style.Attr {
	var attrs []style.Attr
	if phone {
		attrs = append(attrs, style.Width(style.Fill), style.MinHeight(44), style.Padding(8, 12))
	} else {
		attrs = append(attrs, style.Padding(4, 10))
	}
	if danger {
		attrs = append(attrs, style.Background(withAlpha(style.Palette.Danger, 0.2)), style.TextColor(style.Palette.Danger), style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
	}
	return attrs
}
