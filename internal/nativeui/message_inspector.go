package nativeui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
)

// messageInspector is the state of the tabs beside a mail's source: parts, authentication and
// delivery path.
type messageInspector struct {
	tab   int // 0 source, 1 parts, 2 authentication, 3 delivery path
	msgID string
	busy  bool
	err   string
	data  mailengine.MessageInspection
}

// renderSourceInspector is the reader's source view (UI thread).
func (a *App) renderSourceInspector(msg *backend.MessageDetail) {
	in := &a.inspector
	ui.Column().Key("mail-inspector-"+msg.ID).Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		a.pillTabs("src-tabs", &in.tab, []string{
			a.tr("Quelltext", "Source"), a.tr("Teile", "Parts"), a.tr("Echtheit", "Authentication"), a.tr("Zustellweg", "Delivery path"),
		}, false, true)
		if in.tab == 0 {
			a.renderMailSource(msg)
			return
		}
		a.ensureInspectionLoaded(context.Background(), msg)
		switch {
		case in.busy:
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(8, 0)).Children(func() {
				ui.Spinner()
				inspectorNote(a.tr("Lade Nachricht…", "Loading message…"))
			})
		case in.err != "":
			ui.Text(a.tr("Nachricht konnte nicht geladen werden: ", "Could not load the message: ")+in.err).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			softBtn("inspect-retry", nil, a.tr("Erneut versuchen", "Try again"), "").OnClick(func() {
				in.msgID = ""
				a.notifyUI()
			})
		case !in.data.HasRaw:
			inspectorNote(a.tr("Für diese Nachricht gibt es keine Rohdaten.", "There is no raw data for this message."))
		case in.tab == 1:
			a.renderMailParts(msg, in.data)
		case in.tab == 2:
			a.renderMailAuth(msg, in.data)
		default:
			a.renderMailHops(in.data)
		}
	})
}

func (a *App) ensureInspectionLoaded(ctx context.Context, msg *backend.MessageDetail) {
	in := &a.inspector
	if in.msgID == msg.ID {
		return
	}
	*in = messageInspector{tab: in.tab, msgID: msg.ID}
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	in.busy = true
	id := msg.ID
	go func() {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		data, err := dc.InspectMessage(c, id)
		a.emitUpdate(func() {
			if a.inspector.msgID != id {
				return
			}
			a.inspector.busy = false
			if err != nil {
				a.inspector.err = a.errText(err)
				return
			}
			a.inspector.data = data
		})
	}()
}

func inspectorNote(text string) {
	ui.Text(text).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
}

func inspectorCard(key string, children func()) {
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(4), style.Padding(9, 11), style.Radius(8), style.Background(style.Palette.Surface),
		style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(children)
}

func (a *App) renderMailParts(msg *backend.MessageDetail, in mailengine.MessageInspection) {
	if len(in.Parts) == 0 {
		inspectorNote(a.tr("Der Aufbau dieser Nachricht ist fehlerhaft oder zu groß und lässt sich nicht lesen. Der Quelltext zeigt, was ankam.",
			"The structure of this message is broken or too large and cannot be read. The source shows what arrived."))
		return
	}
	if msg.Security.Encrypted {
		inspectorNote(a.tr("Verschlüsselte Nachricht: Hier steht, was verschickt wurde, nicht der entschlüsselte Inhalt.",
			"Encrypted message: this is what was sent, not the decrypted content."))
	}
	for _, p := range in.Parts {
		ui.Row().Key("part-"+p.Path).Style(style.Width(style.Fill), style.Padding(0, 0, 0, float32(min(p.Depth, 5))*14)).Children(func() {
			inspectorCard("card", func() {
				title := p.ContentType
				if p.Path != "" {
					title = p.Path + " · " + title
				}
				ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(style.Bold))
				if p.Name != "" {
					ui.Text(mailengine.SanitizeDownloadFilename(p.Name)).Style(style.FontSize(12))
				}
				if p.Container {
					return
				}
				meta := []string{formatByteSize(p.Size)}
				for _, s := range []string{p.Encoding, p.Charset, p.Disposition} {
					if s != "" {
						meta = append(meta, s)
					}
				}
				inspectorNote(strings.Join(meta, " · "))
				ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
					if partPreviewable(p) {
						softBtn("view", iconEye, a.tr("Ansehen", "View"), "").OnClick(func() {
							a.openMailPart(context.Background(), msg.ID, p)
							a.notifyUI()
						})
					}
					softBtn("save", iconDownload, a.tr("Speichern", "Save"), "").OnClick(func() {
						a.saveMailPart(context.Background(), msg.ID, p.Path)
					})
				})
			})
		})
	}
	if in.PartsCut {
		inspectorNote(a.trf("Es gibt noch mehr Teile, gezeigt werden die ersten %d.", "There are more parts, the first %d are shown.", len(in.Parts)))
	}
}

func partPreviewable(p mailengine.MailPart) bool {
	switch p.ContentType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return true
	}
	return strings.HasPrefix(p.ContentType, "text/") || strings.HasPrefix(p.ContentType, "message/")
}

// openMailPart shows a part in the attachment preview, HTML as its source.
func (a *App) openMailPart(ctx context.Context, msgID string, p mailengine.MailPart) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	a.openPreview(ctx, msgID, p.Path, p.FileName(), true, func(c context.Context) (mailengine.AttachmentPreviewData, error) {
		return dc.ReadMessagePart(c, msgID, p.Path)
	})
}

// saveMailPart saves a part and shows it in its folder, but never opens it (UI thread).
func (a *App) saveMailPart(ctx context.Context, msgID, path string) {
	dc := a.opts.Direct
	if dc == nil {
		return
	}
	saveCopy := a.onSaveCopy
	go func() {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		saved, err := dc.SaveMessagePart(c, msgID, path)
		if err != nil {
			a.emitUpdate(func() { a.toast(a.tr("Speichern fehlgeschlagen: ", "Saving failed: ")+err.Error(), "error") })
			return
		}
		name := filepath.Base(saved)
		if saveCopy != nil {
			dest, serr := saveCopy(saved, name)
			a.emitUpdate(func() { a.toastSavedCopy(name, dest, serr, isRiskyAttachmentExt(saved)) })
			return
		}
		_ = revealLocalFileFn(saved)
		a.emitUpdate(func() { a.toast(a.trf("In Downloads gespeichert: %s", "Saved to Downloads: %s", name), "success") })
	}()
}

// authCheck is one result of an Authentication-Results header.
type authCheck struct {
	method, result, domain string
}

// authChecks returns the SPF, DKIM and DMARC results of header (RFC 8601), nil when it cannot be
// read for certain.
func authChecks(header string) []authCheck {
	const maxChecks = 20
	parts := splitAuthResults(strings.ToLower(header))
	if len(parts) < 2 {
		return nil
	}
	var out []authCheck
	for _, part := range parts[1:] { // parts[0] is the server's name
		fields := authFields(part)
		if len(fields) == 0 {
			continue
		}
		method, result, ok := strings.Cut(fields[0], "=")
		if !ok || method != "spf" && method != "dkim" && method != "dmarc" || len(out) == maxChecks {
			continue
		}
		c := authCheck{method: method, result: truncateRunes(result, 30)}
		for _, prop := range map[string][]string{"spf": {"smtp.mailfrom", "smtp.helo"}, "dkim": {"header.d", "header.i"}, "dmarc": {"header.from"}}[method] {
			for _, f := range fields[1:] {
				if k, v, _ := strings.Cut(f, "="); k == prop && c.domain == "" && !strings.Contains(v, "=") {
					c.domain = truncateRunes(strings.Trim(v[strings.LastIndex(v, "@")+1:], ".<>"), 200)
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// authText says what a result means.
func (a *App) authText(c authCheck) string {
	d := c.domain
	if d == "" && c.method == "spf" {
		d = a.tr("die Rücksende-Adresse", "the return address")
	} else if d == "" {
		d = a.tr("die Absender-Domain", "the sender's domain")
	}
	switch c.result {
	case "pass":
		switch c.method {
		case "spf":
			return a.trf("Der einliefernde Server darf für %s senden.", "The sending server may send for %s.", d)
		case "dkim":
			return a.trf("Die Signatur von %s ist gültig, die signierten Teile sind unverändert.", "The signature of %s is valid, the signed parts are unchanged.", d)
		}
		return a.trf("Der sichtbare Absender gehört wirklich zu %s.", "The visible sender really belongs to %s.", d)
	case "none":
		switch c.method {
		case "spf":
			return a.trf("%s sagt nicht, welche Server senden dürfen.", "%s does not say which servers may send.", d)
		case "dkim":
			return a.tr("Die Mail trägt keine Signatur.", "The mail carries no signature.")
		}
		return a.trf("%s sagt nicht, wie mit Fälschungen umzugehen ist.", "%s does not say what to do with forgeries.", d)
	case "temperror", "permerror":
		return a.trf("Die Prüfung für %s ist nicht gelungen.", "The check for %s did not succeed.", d)
	case "fail", "hardfail", "softfail":
	default:
		return a.trf("Kein klares Ergebnis für %s.", "No clear result for %s.", d)
	}
	switch c.method {
	case "spf":
		return a.trf("Der einliefernde Server darf nicht für %s senden. Das kommt auch bei Weiterleitungen vor.", "The sending server may not send for %s. This also happens to forwarded mail.", d)
	case "dkim":
		return a.trf("Die Signatur von %s ließ sich nicht bestätigen. Das kommt bei Mailinglisten vor, aber auch bei veränderten oder gefälschten Mails.", "The signature of %s could not be confirmed. This happens with mailing lists, but also with changed or forged mail.", d)
	}
	return a.trf("Es ist nicht belegt, dass die Mail von %s kommt. Sie könnte gefälscht sein.", "Nothing shows that the mail comes from %s. It could be forged.", d)
}

func authTint(result string) style.Color {
	switch result {
	case "pass":
		return style.Palette.Success
	case "fail", "hardfail":
		return style.Palette.Danger
	case "softfail", "temperror", "permerror":
		return style.Palette.Warning
	}
	return style.Palette.TextMuted
}

func (a *App) renderMailAuth(msg *backend.MessageDetail, in mailengine.MessageInspection) {
	checks := authChecks(in.AuthResults)
	if len(checks) == 0 {
		text := a.tr("Dein Mailserver hat kein Prüfergebnis in diese Mail geschrieben.", "Your mail server wrote no check result into this mail.")
		if in.AuthResults != "" {
			text = a.tr("Dein Mailserver hat kein lesbares Ergebnis für SPF, DKIM oder DMARC in diese Mail geschrieben.", "Your mail server wrote no readable result for SPF, DKIM or DMARC into this mail.")
		}
		if in.UntrustedAuth {
			text = a.tr("Die Mail enthält ein Prüfergebnis, aber es ist nicht sicher, dass es von deinem Mailserver stammt. Auch der Absender könnte es geschrieben haben.",
				"The mail contains a check result, but it is not certain that your mail server wrote it. The sender could have done so as well.")
		}
		inspectorNote(text)
		return
	}
	_, domain := extractPreviewSenderAddress(msg.From)
	ok := authResultsVouchForDomain(in.AuthResults, domain)
	tint, text := style.Palette.Success, a.trf("Der Absender %s ist bestätigt.", "The sender %s is confirmed.", domain)
	if !ok {
		tint, text = style.Palette.Warning, a.tr("Der Absender ist nicht bestätigt.", "The sender is not confirmed.")
		if domain != "" {
			text = a.trf("Der Absender %s ist nicht bestätigt.", "The sender %s is not confirmed.", domain)
		}
	}
	ui.Row().Key("auth-sum").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		statusDot(tint, 9)
		ui.Text(text).Style(style.FontSize(13), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
	})
	for i, c := range checks {
		inspectorCard(fmt.Sprintf("auth-%d", i), func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text(strings.ToUpper(c.method)).Style(style.FontSize(12.5), style.FontWeight(style.Bold))
				pillBadge(c.result, withAlpha(authTint(c.result), 0.16), authTint(c.result))
			})
			ui.Text(a.authText(c)).Style(style.FontSize(12))
		})
	}
	inspectorNote(a.tr("Laut deinem Mailserver. Bestätigt ist nur die Domain, nicht dass der Absender es gut meint.",
		"According to your mail server. Only the domain is confirmed, not that the sender means well."))
}

// durationText is short and the same in both languages: "1 h 30 min".
func durationText(d time.Duration) string {
	switch d = d.Round(time.Second); {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d d %d h", int(d.Hours())/24, int(d.Hours())%24)
}

// hopDelayText says how long the mail took since the last entry; proven tells whether that entry is
// verified, too.
func (a *App) hopDelayText(d time.Duration, proven bool) string {
	var s string
	switch d = d.Round(time.Second); {
	case d < 0:
		return a.tr("Uhren gehen verschieden", "clocks differ")
	case d == 0:
		s = a.tr("sofort", "at once")
	default:
		s = a.tr("nach ", "after ") + durationText(d)
	}
	if !proven {
		s += a.tr(" (laut nicht belegter Uhrzeit)", " (going by a time not verified)")
	}
	return s
}

func (a *App) renderMailHops(in mailengine.MessageInspection) {
	hops := in.Hops
	if len(hops) == 0 {
		inspectorNote(a.tr("Kein Server hat einen Eintrag hinterlassen, zum Beispiel weil du die Mail selbst geschrieben hast.",
			"No server left an entry, for example because you wrote the mail yourself."))
		return
	}
	if !hops[0].Verified {
		inspectorNote(a.tr("„Nicht belegt“ heißt: Der Eintrag stammt von fremden Servern oder vom Absender und könnte erfunden sein. Die übrigen sind, soweit erkennbar, von deinem Mailserver.",
			"“Not verified” means: the entry comes from other servers or the sender and could be made up. The others are your mail server's, as far as can be told."))
	}
	if in.HopsCut {
		inspectorNote(a.trf("Es gibt noch ältere Einträge, gezeigt werden die letzten %d.", "There are older entries, the last %d are shown.", len(hops)))
	}
	var first, last mailengine.MailHop // of those with a time
	for i, h := range hops {
		proven := last.Verified
		if !h.Time.IsZero() {
			if last = h; first.Time.IsZero() {
				first = h
			}
		}
		inspectorCard(fmt.Sprintf("hop-%d", i), func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				by := h.By
				if by == "" {
					by = a.tr("Unbekannter Server", "Unknown server")
				}
				ui.Text(by).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.MinWidth(0))
				if !h.Verified {
					pillBadge(a.tr("Nicht belegt", "Not verified"), withAlpha(style.Palette.Warning, 0.18), style.Palette.Warning)
				}
			})
			var from []string
			switch {
			case h.Host != "" && h.IP != "":
				from = append(from, a.tr("von ", "from ")+h.Host+" ("+h.IP+")")
			case h.IP != "":
				from = append(from, a.tr("von ", "from ")+h.IP)
			}
			if h.Name != "" && !strings.EqualFold(strings.TrimSuffix(h.Name, "."), h.Host) && h.Name != h.IP {
				from = append(from, a.tr("nennt sich ", "calls itself ")+h.Name)
			}
			if len(from) > 0 {
				ui.Text(strings.Join(from, ", ")).Style(style.FontSize(12))
			}
			var meta []string
			if !h.Time.IsZero() {
				meta = append(meta, h.Time.Local().Format("2006-01-02 15:04:05"))
			}
			if h.HasDelay {
				meta = append(meta, a.hopDelayText(h.Delay, proven))
			}
			if h.With != "" {
				meta = append(meta, h.With)
			}
			if len(meta) > 0 {
				inspectorNote(strings.Join(meta, " · "))
			}
		})
	}
	if d := last.Time.Sub(first.Time); d > 0 {
		text := a.tr("Insgesamt unterwegs: ", "Total time: ") + durationText(d)
		if !first.Verified {
			text += a.tr(" (laut nicht belegter Uhrzeit)", " (going by a time not verified)")
		}
		inspectorNote(text)
	}
}
