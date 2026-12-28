package nativeui

import (
	"context"
	"errors"
	"strings"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
)

// The pictures embedded in an old mail may have to come from the server first (see
// config.MailboxPolicy.KeepOriginalsDays). A forwarded mail or a draft must not lose them silently.

const forwardedImagesTimeout = inlineImageLoadTimeout

func hasEmbeddedPictures(html string) bool {
	return strings.Contains(strings.ToLower(html), "cid:")
}

// forwardPictures are the pictures last loaded for writing. They stay usable when the mail they come
// from is moved or deleted elsewhere meanwhile.
type forwardPictures struct {
	msgID string
	imgs  map[string]mailengine.InlineImage
}

// composePictures reads the embedded pictures of a mail for forwarding or editing it (any goroutine).
func (a *App) composePictures(ctx context.Context, dc DirectController, msgID string) (map[string]mailengine.InlineImage, error) {
	imgs, err := dc.ReadAllInlineImages(ctx, msgID)
	if err != nil {
		if last := a.forwardPics.Load(); last != nil && last.msgID == msgID {
			return last.imgs, nil
		}
		return nil, err
	}
	a.forwardPics.Store(&forwardPictures{msgID, imgs})
	return imgs, nil
}

// forwardedImages returns the embedded pictures of the forwarded mail, or an error that must stop the
// mail from being sent or saved without them.
func (a *App) forwardedImages(ctx context.Context, dc DirectController, msgID, html string) (map[string]mailengine.InlineImage, error) {
	if dc == nil || msgID == "" || !hasEmbeddedPictures(html) {
		return nil, nil
	}
	return a.composePictures(ctx, dc, msgID)
}

// composePicturesPending reports whether the editor shows a forward or draft whose embedded
// pictures have not arrived in it. UI thread only.
func (a *App) composePicturesPending() bool {
	return a.composeForwardMsgID != "" && a.composePicsMissing == a.composeForwardMsgID
}

// errPicturesMissing stops a mail whose editor never got the pictures of the forwarded mail.
var errPicturesMissing = errors.New("pictures of the forwarded mail are missing")

// loadedPictures returns the pictures composePictures last read for the mail (UI thread).
func (a *App) loadedPictures(msgID string) (map[string]mailengine.InlineImage, bool) {
	if last := a.forwardPics.Load(); last != nil && last.msgID == msgID {
		return last.imgs, true
	}
	return nil, false
}

func needsPictures(msg *backend.MessageDetail) bool {
	return msg.OriginalMissing && hasEmbeddedPictures(msg.BodyHtml)
}

// waitsForPictures reports whether writing from msg has to wait for its embedded pictures: always
// when it has some that were not read yet, also when they are on this device. Opening first and
// adding them later left a moment in which typing kept them out of the editor for good.
func (a *App) waitsForPictures(msg *backend.MessageDetail) bool {
	if !hasEmbeddedPictures(msg.BodyHtml) || msg.Security.Encrypted && !msg.OriginalMissing {
		return false
	}
	_, loaded := a.loadedPictures(msg.ID)
	return !loaded
}

// withPictures runs open once the embedded pictures of msg are on this device: at once, unless they
// have to be fetched. The compose window then finds them before anyone can type (UI thread).
func (a *App) withPictures(msg *backend.MessageDetail, open func()) {
	dc := a.opts.Direct
	if dc == nil || !a.waitsForPictures(msg) {
		open()
		return
	}
	a.picturesSeq++
	seq := a.picturesSeq
	selID := a.selectedID
	if msg.OriginalMissing { // from the server: that takes a moment
		a.toast(a.tr("Lade die Bilder der E-Mail, dann öffnet sich das Fenster…", "Loading the pictures of the email, then the window opens…"), "info")
	}
	go func() {
		defer safe.Recover("ui.composePictures")
		ctx, cancel := context.WithTimeout(context.Background(), inlineImageLoadTimeout)
		defer cancel()
		_, err := a.composePictures(ctx, dc, msg.ID)
		a.emitUpdate(func() {
			if a.picturesSeq != seq || a.selectedID != selID || a.selectedMsg != nil && a.selectedMsg.ID != msg.ID {
				return // the user went on to write or read another mail: no window out of nowhere
			}
			if err != nil {
				a.toast(a.tr("Die Bilder der Mail lassen sich gerade nicht laden: ", "The pictures of the mail cannot be loaded just now: ")+a.errText(err), "error")
				return
			}
			msg.OriginalMissing = false
			open()
		})
	}()
}
