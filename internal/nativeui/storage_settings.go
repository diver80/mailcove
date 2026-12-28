package nativeui

import (
	"slices"

	"github.com/egoist/mygo/style"

	"github.com/diver80/mailcove/internal/config"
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

// renderKeepOriginals draws the row in Settings → General → Storage. It applies at once.
func (a *App) renderKeepOriginals(field func(key, label string, body func()), note func(string, style.Color)) {
	cur := a.cfg.Mailbox.EffectiveKeepOriginalsDays()
	labels, days := a.keepOriginalsChoices(cur)
	name := a.tr("Originale mit Anhängen", "Originals with attachments")
	field("set-originals", name, func() {
		a.selectValue(labels[slices.Index(days, cur)], labels, func(picked string) {
			i := slices.Index(labels, picked)
			if i < 0 {
				return
			}
			if cfg, err := a.updateConfig(func(c *config.Config) error {
				c.Mailbox.KeepOriginalsDays = days[i]
				return nil
			}); err == nil {
				a.applyConfig(cfg)
			}
			a.notifyUI()
		}).Key("set-originals-s").Label(name).Style(append([]style.Attr{style.Grow(1), style.MinWidth(0)}, phoneTapHeight()...)...)
	})
	if cur < 0 {
		note(a.tr("Alle geladenen Mails bleiben samt Anhängen auf diesem Gerät. Das kann viele Gigabyte belegen.",
			"All downloaded mails stay on this device with their attachments. That can take many gigabytes."), style.Palette.TextMuted)
		return
	}
	note(a.tr("Bei älteren Mails bleibt der Text zum Lesen und Suchen auf diesem Gerät. Anhänge und Bilder lädt MailCove bei Bedarf wieder vom Server. Verschlüsselte und signierte Mails bleiben vollständig, ebenso Mails, die einen Stern haben, bevor sie so alt sind.",
		"Older mails keep their text on this device for reading and searching. MailCove fetches attachments and pictures from the server again when needed. Encrypted and signed mails stay complete, and so do mails starred before they are that old."), style.Palette.TextMuted)
}
