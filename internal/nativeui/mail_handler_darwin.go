//go:build darwin && !ios

package nativeui

import (
	"errors"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// macMailHandlerWait leaves time to answer the question macOS may ask before it changes the default.
const macMailHandlerWait = 2 * time.Minute

func systemMailHandler() mailHandler {
	return mailHandler{
		state: func() mailHandlerState { return macMailHandlerState("mailto") },
		use:   func() error { return macUseAsHandler("mailto") },
	}
}

func nsStr(v string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), v)
}

func goStr(v objc.ID) string {
	if v == 0 {
		return ""
	}
	return objc.Send[string](v, objc.RegisterName("UTF8String"))
}

// macMailHandlerState asks which app opens links of scheme. A plain binary outside of MailCove.app
// cannot be the default: only bundles can.
func macMailHandlerState(scheme string) (st mailHandlerState) {
	mygo.RunOnMain(func() { // with an autorelease pool
		main := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		own := goStr(main.Send(objc.RegisterName("bundleIdentifier")))
		st.Supported = own == mailHandlerID
		link := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("URLWithString:"), nsStr(scheme+":"))
		ws := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
		app := ws.Send(objc.RegisterName("URLForApplicationToOpenURL:"), link)
		if app == 0 {
			return
		}
		if b := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("bundleWithURL:"), app); b != 0 {
			st.Default = own != "" && goStr(b.Send(objc.RegisterName("bundleIdentifier"))) == own
		}
		name := app.Send(objc.RegisterName("URLByDeletingPathExtension")).Send(objc.RegisterName("lastPathComponent"))
		st.Current = goStr(name)
	})
	return st
}

// macUseAsHandler makes the running app the default for links of scheme and waits for macOS' answer.
func macUseAsHandler(scheme string) error {
	done := make(chan string, 1)
	blk := objc.NewBlock(func(_ objc.Block, err objc.ID) {
		if err == 0 {
			done <- ""
			return
		}
		msg := goStr(err.Send(objc.RegisterName("localizedDescription")))
		if msg == "" {
			msg = "macOS"
		}
		done <- msg
	})
	defer blk.Release() // the workspace keeps its own copy until it calls back
	mygo.RunOnMain(func() {
		main := objc.ID(objc.GetClass("NSBundle")).Send(objc.RegisterName("mainBundle"))
		ws := objc.ID(objc.GetClass("NSWorkspace")).Send(objc.RegisterName("sharedWorkspace"))
		ws.Send(objc.RegisterName("setDefaultApplicationAtURL:toOpenURLsWithScheme:completionHandler:"),
			main.Send(objc.RegisterName("bundleURL")), nsStr(scheme), blk)
	})
	select {
	case msg := <-done:
		if msg != "" {
			return errors.New(msg)
		}
		return nil
	case <-time.After(macMailHandlerWait):
		return errors.New("timeout")
	}
}
