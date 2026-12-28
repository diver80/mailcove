package nativeui

import (
	"slices"

	"github.com/egoist/mygo/style"

	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/mailengine"
)

// keepOriginalsChoices are the offered days (-1 = forever), and cur when it is another number.
func (a *App) keepOriginalsChoices(cur int) (labels []string, days []int) {
	days = []int{30, 90, 365, -1}
	if !slices.Contains(days, cur) {
		days = append([]int{cur}, days...)
	}
	for _, d := range days {
		switch d {
		case -1:
			labels = append(labels, a.tr("Immer behalten", "Keep forever"))
		case 365:
			labels = append(labels, a.tr("1 Jahr", "1 year"))
		default:
			labels = append(labels, a.trf("%d Tage", "%d days", d))
		}
	}
	return labels, days
}

// keepsLess reports whether keeping originals for next days drops some that cur days keep.
func keepsLess(cur, next int) bool {
	return next >= 0 && (cur < 0 || next < cur)
}

func (a *App) setKeepOriginals(days int) {
	if cfg, err := a.updateConfig(func(c *config.Config) error {
		c.Mailbox.KeepOriginalsDays = days
		return nil
	}); err == nil {
		a.applyConfig(cfg)
	} else {
		a.toast(a.tr("Einstellung nicht gespeichert: ", "Setting not saved: ")+a.errText(err), "error")
	}
	a.notifyUI()
}

// renderKeepOriginals draws the row in Settings → General → Storage. A longer time applies at once;
// a shorter one drops attachments from this device, so it asks first.
func (a *App) renderKeepOriginals(field func(key, label string, body func()), note func(string, style.Color)) {
	cur := a.cfg.Mailbox.EffectiveKeepOriginalsDays()
	labels, days := a.keepOriginalsChoices(cur)
	name := a.tr("Anhänge auf diesem Gerät behalten", "Keep attachments on this device")
	field("set-originals", name, func() {
		a.selectValue(labels[slices.Index(days, cur)], labels, func(picked string) {
			i := slices.Index(labels, picked)
			if i < 0 || days[i] == cur {
				return
			}
			if keepsLess(cur, days[i]) {
				a.settings.keepOriginalsAsk = days[i]
				a.armDestructive("originals", "")
				a.notifyUI()
				return
			}
			a.disarmDestructive()
			a.setKeepOriginals(days[i])
		}).Key("set-originals-s").Label(name).Style(append([]style.Attr{style.Grow(1), style.MinWidth(0)}, phoneTapHeight()...)...)
	})
	if next := a.settings.keepOriginalsAsk; a.destructiveArmed("originals", "") && keepsLess(cur, next) {
		label := labels[slices.Index(days, next)]
		a.renderDestructiveConfirm("set-originals-ask",
			a.trf("MailCove entfernt dann Anhänge und Bilder aller E-Mails, die älter sind als %s, von diesem Gerät. Auf dem Mailserver bleiben sie und werden bei Bedarf wieder geladen, ohne Verbindung sind sie nicht verfügbar. Später länger aufzubewahren holt sie nicht von selbst zurück.",
				"MailCove then removes the attachments and pictures of all emails older than %s from this device. They stay on the mail server and are fetched again when needed, but are not available without a connection. Keeping them longer later does not bring them back by itself.", label),
			a.trf("Auf %s verkürzen", "Shorten to %s", label), func() { a.setKeepOriginals(next) })
	}
	if cur < 0 {
		note(a.tr("Ab jetzt bleiben alle geladenen E-Mails samt Anhängen auf diesem Gerät. Das kann viele Gigabyte belegen. Anhänge, die schon entfernt sind, lädt MailCove erst wieder, wenn du sie öffnest.",
			"From now on all downloaded emails stay on this device with their attachments. That can take many gigabytes. Attachments that are already removed are fetched again only when you open them."), style.Palette.TextMuted)
	} else {
		note(a.tr("Bei älteren E-Mails bleibt der Text zum Lesen und Suchen auf diesem Gerät. Anhänge und Bilder lädt MailCove bei Bedarf wieder vom Mailserver, dafür ist eine Verbindung nötig. Verschlüsselte und signierte E-Mails bleiben vollständig, ebenso E-Mails, die einen Stern haben, bevor sie so alt sind. Gilt nur für dieses Gerät.",
			"Older emails keep their text on this device for reading and searching. MailCove fetches their attachments and pictures from the mail server again when needed, which takes a connection. Encrypted and signed emails stay complete, and so do emails starred before they are that old. Applies to this device only."), style.Palette.TextMuted)
	}
	if text, warn := a.storageStatusText(a.direct.storage); text != "" {
		color := style.Palette.TextMuted
		if warn {
			color = style.Palette.Warning
		}
		note(text, color)
	}
}

// storageStatusText says how large the database is and, when much of it is unused, whether MailCove
// can give that back (warn: it cannot, for lack of free disk space).
func (a *App) storageStatusText(st mailengine.StorageStatus) (text string, warn bool) {
	if st.Bytes <= 0 {
		return "", false
	}
	text = a.trf("Datenbank auf diesem Gerät: %s.", "Database on this device: %s.", humanBytes(st.Bytes))
	switch {
	case st.Shrinks:
		text += " " + a.trf("Davon sind %s ungenutzt. MailCove gibt sie frei, sobald einige Minuten lang keine E-Mail geöffnet oder geschrieben wird.",
			"%s of it are unused. MailCove gives them back once no email is opened or written for a few minutes.", humanBytes(st.Unused))
	case st.NeedFree > 0:
		return text + " " + a.trf("Davon sind %s ungenutzt. Um sie freizugeben, braucht MailCove vorübergehend %s freien Speicherplatz, frei sind %s.",
			"%s of it are unused. To give them back, MailCove temporarily needs %s of free disk space; %s are free.",
			humanBytes(st.Unused), humanBytes(int64(st.NeedFree)), humanBytes(int64(st.Free))), true
	}
	return text, false
}
