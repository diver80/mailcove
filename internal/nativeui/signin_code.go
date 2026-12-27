package nativeui

import (
	"context"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/net/publicsuffix"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/signin"
)

// Sign-in codes and links: found locally in the mail's own text, never in encrypted mail and
// never by asking a server or an AI.

const (
	alertCodePrefix  = "mailcove-code-" // + mail ID: a click copies the code
	signInOfferFor   = 10 * time.Minute // how long the banner stays
	signInMaxAge     = 24 * time.Hour   // older mails offer nothing: their codes have expired
	signInLookWithin = 8 * time.Second
	signInMaxLooks   = 3 // mails of one batch whose body is read
)

// signInFind is what a sign-in mail offers. LinkURL is only set for an authenticated sender.
type signInFind struct {
	Code     string
	LinkURL  string
	LinkHost string
}

func (f signInFind) empty() bool { return f.Code == "" && f.LinkURL == "" }

// readerSignIn is what the open mail offers.
type readerSignIn struct {
	signInFind
	msgID string
}

// signInOffer is the banner above the mail list.
type signInOffer struct {
	signInFind
	MsgID string
	From  string
	Sent  time.Time // of the mail: a resent code replaces the older one, whichever loads first
	Until time.Time
}

var (
	signInNoticeRe = regexp.MustCompile(`(?i)\bnew (?:sign|log)[- ]?in\b|new device|neue[rs]? (?:anmeldung|login|gerät)`)
	signInLabelRe  = regexp.MustCompile(`(?i)^\W*(?:(?:click (?:here )?to |jetzt |now |hier )?(?:sign in|log in|login|sign-in|log-in|anmelden|einloggen)(?: (?:to|with|bei|now|jetzt|zu)\b.*)?|(?:open |use )?(?:magic|sign[- ]?in|log[- ]?in|anmelde)[- ]?link(?: öffnen| verwenden)?|(?:confirm|verify|complete|approve) (?:your |the )?(?:sign[- ]?in|log[- ]?in|email|e-mail)(?: address)?|(?:anmeldung|login|e-mail(?:-adresse)?) bestätigen)\W*$`)
)

// findSignIn looks for a sign-in code or link in msg. Encrypted mail offers nothing, also when it
// was decrypted for reading.
func findSignIn(msg *backend.MessageDetail) signInFind {
	if msg == nil || detailIsEncrypted(*msg) {
		return signInFind{}
	}
	if t, err := parseEventTime(msg.Date); err != nil || clockNow().Sub(t) > signInMaxAge {
		return signInFind{}
	}
	text := msg.BodyText
	f := signInFind{Code: signin.Code(msg.Subject, text)}
	if f.Code == "" && strings.TrimSpace(msg.BodyHtml) != "" {
		// The text part may be missing or say "please view this as HTML".
		text = signin.HTMLText(msg.BodyHtml)
		f.Code = signin.Code(msg.Subject, text)
	}
	if f.Code == "" {
		f.LinkURL, f.LinkHost = signInLink(msg, text)
	}
	return f
}

// signInLink finds the mail's sign-in link. One click may open it only if the sender is
// authenticated and the link leads to the sender's own domain.
func signInLink(msg *backend.MessageDetail, text string) (link, host string) {
	if !signin.SubjectRe.MatchString(msg.Subject) || signInNoticeRe.MatchString(msg.Subject) || !previewSenderAuthenticated(msg) {
		return "", ""
	}
	if !signin.HasLink(msg.Subject, text) {
		return "", ""
	}
	_, domain := extractPreviewSenderAddress(msg.From)
	site, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		return "", ""
	}
	for _, l := range ExtractMessageLinks(msg) {
		u, err := url.Parse(l.URL)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || !signInLabelRe.MatchString(l.Label) {
			continue
		}
		h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if s, err := publicsuffix.EffectiveTLDPlusOne(h); err != nil || s != site {
			continue
		}
		if link != "" && link != l.URL {
			return "", "" // two different ones: the user has to choose
		}
		link, host = l.URL, h
	}
	return link, host
}

// lookForSignIn reads m's body off the UI thread, without decrypting or marking it read, and
// shows the banner when it offers a sign-in. then runs on the UI thread with the result either way.
func (a *App) lookForSignIn(m backend.MessageHeader, then func(signInFind)) {
	bc, err := a.client()
	if err != nil {
		if then != nil {
			then(signInFind{})
		}
		return
	}
	go func() {
		find := readSignIn(context.Background(), bc, m.ID)
		a.emitUpdate(func() {
			if !find.empty() {
				a.offerSignIn(m, find)
			}
			if then != nil {
				then(find)
			}
		})
	}()
}

func readSignIn(ctx context.Context, bc *backend.Client, id string) signInFind {
	c, cancel := context.WithTimeout(ctx, signInLookWithin)
	defer cancel()
	detail, err := bc.Message(c, id, "both")
	if err != nil {
		return signInFind{}
	}
	return findSignIn(&detail)
}

// offerSignIn shows the banner for a while (UI thread).
func (a *App) offerSignIn(m backend.MessageHeader, find signInFind) {
	sent, err := parseEventTime(m.Date)
	if now := clockNow(); err != nil || sent.After(now) {
		sent = now // the sender's clock must not keep later codes away
	}
	if a.signIn != nil && a.signIn.Sent.After(sent) {
		return
	}
	offer := &signInOffer{signInFind: find, MsgID: m.ID, From: signInSender(m.From), Sent: sent, Until: clockNow().Add(signInOfferFor)}
	a.signIn = offer
	time.AfterFunc(signInOfferFor, func() {
		a.emitUpdate(func() {
			if a.signIn == offer {
				a.signIn = nil
			}
		})
	})
	a.notifyUI()
}

// signInSender is the address: the display name is whatever the sender likes.
func signInSender(from string) string {
	if addr, _ := extractPreviewSenderAddress(from); addr != "" {
		return addr
	}
	return shortSender(from)
}

// clipboardWriteSecretFn keeps the code out of clipboard histories where the system can.
var clipboardWriteSecretFn = func(text string) error {
	return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
}

func (a *App) copySignInCode(msgID, code string) {
	if err := clipboardWriteSecretFn(code); err != nil {
		a.toast(a.tr("Code konnte nicht kopiert werden", "Could not copy the code"), "error")
		a.notifyUI()
		return
	}
	a.toast(a.tr("Code kopiert", "Code copied"), "success")
	a.noteCodeCopied(msgID)
	if a.signIn != nil && a.signIn.MsgID == msgID {
		a.signIn = nil
	}
	a.notifyUI()
}

// codeArchiver archives mails whose code was copied (config.App.ArchiveCopiedCodes).
type codeArchiver interface {
	NoteCodeCopied(ctx context.Context, id string, now time.Time) error
	ArchiveCopiedCodes(ctx context.Context, now time.Time, openID string) (int, error)
}

var _ codeArchiver = (*mailengine.Engine)(nil)

func (a *App) noteCodeCopied(msgID string) {
	ca, ok := a.opts.Direct.(codeArchiver)
	if !ok || !a.cfg.App.ArchiveCopiedCodes || a.readOnly {
		return
	}
	now := clockNow()
	a.goSafe("ui.noteCodeCopied", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := ca.NoteCodeCopied(ctx, msgID, now); err != nil {
			log.Printf("mailcove: archive copied code: %v", err)
		}
	})
}

// mailOnScreen is the ID of the mail the user has open, "" in the phone's lists (UI thread).
func (a *App) mailOnScreen() string {
	if a.isPhone() {
		switch a.phoneRouter().Path() {
		case phoneRouteMail, phoneRouteAssistant: // the assistant goes back to the mail
		default:
			return ""
		}
	}
	return a.selectedID
}

// archiveCopiedCodesTicker runs every minute; the engine reports the moved mails as a sync event.
// The mail on screen waits until the user leaves it.
func (a *App) archiveCopiedCodesTicker(ctx context.Context) {
	a.postUI(func() {
		ca, ok := a.opts.Direct.(codeArchiver)
		if !ok || a.readOnly || !a.engineReady || a.networkOffline || isMobileOS() && !mygo.App.IsActive() {
			return
		}
		openID, now := a.mailOnScreen(), clockNow()
		a.goSafe("ui.archiveCopiedCodes", func() {
			c, cancel := context.WithTimeout(ctx, 50*time.Second)
			defer cancel()
			if _, err := ca.ArchiveCopiedCodes(c, now, openID); err != nil {
				log.Printf("mailcove: archive copied codes: %v", err)
			}
		})
	})
}

func (a *App) openSignInLink(msgID, link string) {
	if a.signIn != nil && a.signIn.MsgID == msgID {
		a.signIn = nil
	}
	a.notifyUI()
	go func() {
		if err := openExternalURLFn(link); err != nil {
			a.emitUpdate(func() {
				a.toast(a.tr("Link konnte nicht geöffnet werden: ", "Could not open link: ")+err.Error(), "error")
			})
		}
	}()
}

// copySignInCodeOf copies the code of a clicked notification, reading the mail again when the app
// was started by the click (UI thread).
func (a *App) copySignInCodeOf(ctx context.Context, msgID string) {
	a.copySignInCodeOfDone(ctx, msgID, nil)
}

func (a *App) copySignInCodeOfDone(ctx context.Context, msgID string, onDone func()) {
	finish := func() {
		if onDone != nil {
			onDone()
		}
	}
	if o := a.signIn; o != nil && o.MsgID == msgID && o.Code != "" {
		a.copySignInCode(msgID, o.Code)
		finish()
		return
	}
	bc, err := a.client()
	if err != nil {
		finish()
		return
	}
	go func() {
		posted := false
		defer func() {
			if !posted {
				finish()
			}
		}()
		find := readSignIn(ctx, bc, msgID)
		posted = true
		a.emitUpdate(func() {
			defer finish()
			if find.Code == "" {
				a.toast(a.tr("Code nicht mehr verfügbar – bitte in der Mail nachsehen", "Code no longer available – please check the mail"), "error")
				return
			}
			a.copySignInCode(msgID, find.Code)
		})
	}()
}

// signInAlertText is the notification's text. The code itself stays out, and so does the subject,
// which often holds it: they would show on a locked screen.
func (a *App) signInAlertText() string {
	return a.tr("Zum Kopieren antippen oder klicken", "Tap or click to copy it")
}

// renderSignInBanner offers the newest sign-in above the mail list (desktop and phone).
func (a *App) renderSignInBanner(phone bool) {
	o := a.signIn
	if o == nil || clockNow().After(o.Until) {
		return
	}
	padV, padH := float32(6), float32(14)
	if phone {
		padV, padH = 9, 16
	}
	ui.Row().Key("signin-banner").Style(style.Width(style.Fill), style.Padding(padV, padH), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.12))).Children(func() {
		a.renderSignInOffer("signin-banner", o.MsgID, o.From, o.signInFind, phone)
		iconBtn("signin-banner-x", iconX, a.tr("Ausblenden", "Hide"), style.Color{}, false).OnClick(func() {
			a.signIn = nil
			a.notifyUI()
		})
	})
}

// renderSignInCard offers the open mail's sign-in above its text (desktop and phone).
func (a *App) renderSignInCard(msg *backend.MessageDetail) {
	if a.readerSignIn.msgID != msg.ID || a.readerSignIn.empty() {
		return
	}
	ui.Row().Key("signin-card").Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Gap(8), style.Align(style.Center),
		style.Background(withAlpha(style.Palette.Accent, 0.12))).Children(func() {
		a.renderSignInOffer("signin-card", msg.ID, signInSender(msg.From), a.readerSignIn.signInFind, a.isPhone())
	})
}

func (a *App) renderSignInOffer(key, msgID, from string, f signInFind, phone bool) {
	fs := float32(12.5)
	if phone {
		fs = 14
	}
	title, sub := a.tr("Anmeldecode ", "Sign-in code ")+f.Code, from
	if f.Code == "" {
		// Where it leads is what the user has to check: never cut off.
		title, sub = a.tr("Anmeldelink zu ", "Sign-in link to ")+f.LinkHost, from
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
		ui.Text(title).Style(style.FontSize(fs), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.MaxLines(3))
		ui.Text(sub).Style(style.FontSize(fs-1.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})
	if f.Code != "" {
		ui.PrimaryButton(a.tr("Code kopieren", "Copy code")).Key(key + "-copy").Style(style.NoShrink(true)).Style(phoneTapHeight()...).OnClick(func() {
			a.copySignInCode(msgID, f.Code)
		})
		return
	}
	ui.PrimaryButton(a.tr("Link öffnen", "Open link")).Key(key + "-open").Style(style.NoShrink(true)).Style(phoneTapHeight()...).Tooltip(f.LinkURL).OnClick(func() {
		a.openSignInLink(msgID, f.LinkURL)
	})
}
