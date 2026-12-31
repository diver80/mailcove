package nativeui

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/diver80/mailcove/internal/mailengine"
	"github.com/diver80/mailcove/internal/safe"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/ui"
)

type desktopShell struct {
	app             *App
	ctx             context.Context
	mainWin         *mygo.Window
	flyoutWin       *mygo.Window
	composeWin      *mygo.Window
	composeSpare    *mygo.Window // hidden, never shown compose window with a loaded editor (prewarmCompose)
	eventWin        *mygo.Window
	composeHost     *mygoComposeHost
	composeWinSeq   uint64
	eventWinSeq     uint64
	composeWinShown bool
	eventWinShown   bool
	tray            *mygo.Tray
	quitting        bool
	trayIcon        []byte
	appIcon         []byte
	flyBlurAt       time.Time
	mu              sync.Mutex
	// lastLaunchURL and lastLaunchAt drop a link that reaches the app twice: a second instance's
	// command line comes to OnSecondInstance, and its links of a registered scheme to OnOpenURL
	// too (main thread).
	lastLaunchURL string
	lastLaunchAt  time.Time
}

// linuxUsesWayland reports whether GTK will pick its Wayland backend given the environment.
func linuxUsesWayland(getenv func(string) string) bool {
	if strings.TrimSpace(getenv("WAYLAND_DISPLAY")) == "" {
		return false
	}
	backend, _, _ := strings.Cut(strings.TrimSpace(getenv("GDK_BACKEND")), ",")
	return backend == "" || backend == "*" || strings.EqualFold(backend, "wayland")
}

// configureLinuxRuntimeEnv applies safe Linux runtime defaults before GTK/mygo initializes.
// User-provided environment variables are always respected.
func configureLinuxRuntimeEnv(goos string, getenv func(string) string, setenv func(string, string) error) {
	if goos != "linux" {
		return
	}
	// mygo 1.0 (beta.13) runs on GTK 4 and loads WebKitGTK 6.0 only for web views. On Wayland
	// compositors (e.g. Hyprland/Omarchy) MailCove keeps to the CPU by default: MYGO_GPU=0 has
	// mygo's native UI draw without its Vulkan renderer and GTK 4 use GSK's Cairo renderer with
	// GL and Vulkan off (mygo internal/linux/gpu.go), which draws what changed and avoids the GPU
	// drivers' compositing differences between compositors. MYGO_GPU=1 opts into the GPU,
	// GDK_BACKEND=x11 into XWayland; a renderer chosen with GSK_RENDERER is kept.
	if getenv("MYGO_GPU") == "" && linuxUsesWayland(getenv) {
		_ = setenv("MYGO_GPU", "0")
	}
	// Prevent WebKitGTK's JavaScriptCore from overriding signal 10 (SIGUSR1) when WebView loads.
	if getenv("JSC_SIGNAL_FOR_GC") == "" {
		_ = setenv("JSC_SIGNAL_FOR_GC", "12")
	}
}

// launchURLRepeated reports whether rawURL is the link handled just before (main thread).
func (s *desktopShell) launchURLRepeated(rawURL string, now time.Time) bool {
	if rawURL == s.lastLaunchURL && now.Sub(s.lastLaunchAt) < 3*time.Second {
		return true
	}
	s.lastLaunchURL, s.lastLaunchAt = rawURL, now
	return false
}

// handleLaunchURL opens a mailcove-pair:// or mailto: link from OnOpenURL or a second instance's
// command line, keeping it for the main window when that does not exist yet. It reports whether
// rawURL is such a link.
func (s *desktopShell) handleLaunchURL(rawURL string) bool {
	pairing := isPairingLink(rawURL)
	if !pairing && !(len(rawURL) >= 7 && strings.EqualFold(rawURL[:7], "mailto:")) {
		return false
	}
	if s.launchURLRepeated(rawURL, clockNow()) {
		return true
	}
	u := rawURL
	if pairing {
		// A transfer link tapped on the phone: ask before importing anything.
		if s.mainWin == nil {
			s.app.pairLinkURI = u
			return true
		}
		s.app.emitUpdate(func() {
			s.showMain()
			s.app.OfferPairingLink(u)
		})
		return true
	}
	if s.mainWin == nil {
		s.app.pendingMailto = u
		return true
	}
	s.app.emitUpdate(func() {
		s.showMain()
		s.app.OpenComposeFromMailto(u)
	})
	return true
}

// handleSecondInstanceArgs takes the command line of a later launch (desktops): its first
// mailto: or mailcove-pair:// link opens, else the main window comes to the front.
func (s *desktopShell) handleSecondInstanceArgs(args []string) {
	for _, arg := range args {
		if s.handleLaunchURL(arg) {
			return
		}
	}
	s.app.emitUpdate(func() { s.showMain() })
}

// Run starts the native mygo desktop UI (main window, menu bar status widget, and native notifications).
func Run(ctx context.Context, opts Options) error {
	configureLinuxRuntimeEnv(runtime.GOOS, os.Getenv, os.Setenv)
	mygo.App.SetName("MailCove")
	if isMobileOS() {
		mailengine.BrowserOpener = mygo.Shell.OpenExternal
	}
	// Normally taken already, before the engine started (SetupPlatformSecrets); asking again is
	// cheap and covers callers that start here.
	if !ensureSingleInstance(runtime.GOOS, requestSingleInstanceLock, nil) {
		return nil
	}
	// The system language first, here on the main goroutine before the app runs: later, off the
	// main thread, asking mygo would wait for the main thread.
	detectSystemLang()

	app := NewApp(opts)
	app.onConfirmQuit = mygo.App.Quit
	s := &desktopShell{
		app:      app,
		ctx:      ctx,
		trayIcon: trayIconPNG(),
		appIcon:  RenderAppIconPNG(256),
	}

	isMobile := isMobileOS()
	if !isMobile {
		mygo.App.SetMenu(s.appMenu())
	}
	mygo.App.OnBeforeQuit(func(ev *mygo.QuitEvent) {
		if ev != nil && !ev.SessionEnding && s.askBeforeQuit() {
			ev.PreventDefault()
			return
		}
		s.quitting = true
		app.WaitPendingHandover()
		app.FlushComposeDraftOnQuit()
	})
	// With a tray the app keeps running in the menu bar; without one (--no-tray or tray
	// creation failed) closing the last window must quit instead of leaving an invisible process.
	mygo.App.OnWindowAllClosed(func() {
		if s.tray == nil {
			mygo.App.Quit()
		}
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && s.mainWin != nil {
			s.showMain()
		}
	})
	// Wire App hooks before registering notification/lifecycle listeners so cold-start
	// background wakeups never race with SetHooks or run emitUpdate off the UI thread.
	s.app.SetHooks(
		func(fn func()) {
			mygo.RunOnMain(func() {
				fn()
				if s.mainWin != nil && !s.mainWin.IsDestroyed() {
					s.mainWin.Invalidate()
				}
				if s.flyoutWin != nil && !s.flyoutWin.IsDestroyed() {
					s.flyoutWin.Invalidate()
				}
				if s.composeWin != nil && !s.composeWin.IsDestroyed() && s.composeWinShown {
					s.composeWin.Invalidate()
				}
				if s.eventWin != nil && !s.eventWin.IsDestroyed() && s.eventWinShown {
					s.eventWin.Invalidate()
				}
				s.syncAuxWindows()
			})
		},
		func() { s.updateTray() },
		func() { s.showMain() },
		func() { s.hideFlyout() },
		func(item AlertItem) { s.sendNativeNotification(item) },
	)
	mygo.App.OnNotificationClick(func(id string) {
		// App state is owned by the UI thread: post instead of touching it from the callback.
		app.emitUpdate(func() {
			s.showMain()
			app.HandleNotificationClick(id)
		})
	})
	mygo.App.OnNotificationAction(func(id, action string) {
		// Hold KeepRunning synchronously in the listener so mobile OSes keep the app alive
		// while a background notification action finishes.
		release := mygo.Power.KeepRunning("MailCove notification action")
		app.emitUpdate(func() {
			app.handleNotificationAction(id, action, release)
		})
	})
	mygo.App.OnOpenURL(func(rawURL string) {
		s.handleLaunchURL(rawURL)
	})
	mygo.App.OnSecondInstance(func(args []string, _ string) {
		s.handleSecondInstanceArgs(args)
	})

	mygo.App.WhenReady(func() {
		s.ready(opts)
	})
	s.setupBackgroundMail(ctx, opts)

	go func() {
		<-ctx.Done()
		mygo.RunOnMain(func() {
			s.quitting = true
			app.WaitPendingHandover()
			app.FlushComposeDraftOnQuit()
			if s.tray != nil {
				s.tray.Destroy()
			}
			mygo.App.Quit()
		})
	}()

	return mygo.App.Run()
}

// askBeforeQuit asks what quitting now would lose or delay, and reports whether it does (main
// thread). Never without a window to ask in, nor when a signal ends the app: the engine has
// stopped by then, and the mails go out at the next start.
func (s *desktopShell) askBeforeQuit() bool {
	if s.ctx.Err() != nil || s.mainWin == nil || s.mainWin.IsDestroyed() || !s.app.AskBeforeQuit() {
		return false
	}
	s.showMain()
	s.app.notifyUI()
	return true
}

func (s *desktopShell) ready(opts Options) {
	if opts.OnReady != nil {
		opts.OnReady()
	}
	isMobile := isMobileOS()
	if !isMobile && len(s.appIcon) > 0 {
		_ = mygo.App.Dock.SetIcon(s.appIcon)
	}
	winOpts := mygo.WindowOptions{
		Title:           s.mainTitle(),
		Width:           1380,
		Height:          860,
		Hidden:          opts.StartHidden && !isMobile,
		AutoHideMenuBar: runtime.GOOS == "linux",
		StateKey:        "mailcove-main",
		Content:         ui.View(s.app.RenderMain),
	}
	if !isMobile {
		winOpts.MinWidth = 960
		winOpts.MinHeight = 620
	}
	s.mainWin = mygo.NewWindow(winOpts)
	if !isMobile && len(s.appIcon) > 0 {
		_ = s.mainWin.SetIcon(s.appIcon)
	}
	s.mainWin.OnFocus(func() {
		// Back from the system's settings: they may have changed the default mail app.
		s.app.emitUpdate(func() {
			if s.app.settings.open {
				s.app.refreshMailHandler(time.Second)
			}
		})
	})
	s.mainWin.OnClose(func(e *mygo.CloseEvent) {
		if !s.quitting && !opts.DisableTray && s.tray != nil {
			e.PreventDefault()
			if s.app.sendQuitAsk || s.app.composeQuitAsk {
				s.app.StayOpen() // no question nobody sees, with the countdowns stopped
			}
			s.hideMain()
			return
		}
		// Without a tray this ends the app, and afterwards there is no window to ask in.
		if !s.quitting && s.askBeforeQuit() {
			e.PreventDefault()
			return
		}
		s.destroyComposeSpare()
	})
	if opts.StartHidden && runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}

	if runtime.GOOS == "darwin" && !isMobile && mygo.NotificationsSupported() {
		s.app.SetSystemNotifyProbe(macNotifyStatus, openMacNotifySettings)
	} else if runtime.GOOS == "android" {
		s.app.SetSystemNotifyProbe(androidNotifyStatus, openAndroidNotifySettings)
		s.app.askSystemNotifyPermissionAtStart()
	}
	s.app.SetMailHandler(systemMailHandler())
	if !isMobile {
		s.app.SetAuxWindowHook(func() {
			// The prewarmed window becomes the compose window at once, but shows only once the
			// current UI work returned: openers (Reply, Forward, …) call this before they fill
			// the body, and showing it draws it right away, with that half-made state.
			s.claimComposeSpare()
			go mygo.RunOnMain(func() { s.syncAuxWindows() })
		})
	}
	s.app.SetLanguageHook(func() {
		if s.mainWin != nil && !s.mainWin.IsDestroyed() {
			s.mainWin.SetTitle(s.mainTitle())
		}
		if s.composeWin != nil && !s.composeWin.IsDestroyed() {
			s.composeWin.SetTitle(s.app.ComposeWindowTitle())
			s.composeWin.Invalidate()
		}
		if s.eventWin != nil && !s.eventWin.IsDestroyed() {
			s.eventWin.SetTitle(s.app.EventWindowTitle())
			s.eventWin.Invalidate()
		}
		if !isMobile {
			mygo.App.SetMenu(s.appMenu())
		}
	})
	s.app.SetKeymapHook(func() {
		if !isMobile {
			mygo.App.SetMenu(s.appMenu())
		}
	})
	s.app.SetFilePickerHook(func(req FilePickRequest, onDone func(paths []string)) {
		go s.runFileDialog(req, onDone)
	})
	if isMobile {
		// Phones: the app's own folders are private, so saved files go where the user picks.
		s.app.SetSaveCopyHook(mygo.Dialog.SaveCopy)
		qrHost := newMygoCameraQRHost(s.mainWin)
		s.app.SetLiveQRScannerHost(qrHost)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			qrHost.Stop()
		})
	}
	s.app.SetPrintHook(func(title, htmlDoc string) {
		s.printHTMLDocument(title, htmlDoc)
	})
	// On Linux, avoid calling mygo.WebViewAvailable() eagerly at startup because it dlopens
	// WebKitGTK 6.0 / JavaScriptCore (~75 shared libraries) before any WebView is opened. Hosts
	// probe availability lazily on first use and fall back cleanly when webkitgtk-6.0 is absent.
	if runtime.GOOS == "linux" || mygo.WebViewAvailable() {
		readerHTMLHost := newMygoReaderHTMLHost(s.mainWin, s.app)
		s.app.SetReaderHTMLHost(readerHTMLHost)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			readerHTMLHost.Destroy()
		})
	}
	if !isMobile && (runtime.GOOS == "linux" || mygo.WebViewAvailable()) {
		previewHost := newMygoPreviewHost(s.mainWin, s.app)
		s.app.SetWebPreviewHost(previewHost)
		composeHost := newMygoComposeHost(func() *mygo.Window {
			if s.app.detachedAuxWindows {
				if s.composeWin != nil && !s.composeWin.IsDestroyed() {
					return s.composeWin
				}
				// The spare draws before syncComposeWindow claims it: its editor must stay
				// in it, never move to the main window (whose content cannot show it).
				if s.composeSpare != nil && !s.composeSpare.IsDestroyed() {
					return s.composeSpare
				}
			}
			return s.mainWin
		}, s.app)
		s.composeHost = composeHost
		s.app.SetComposeEditorHost(composeHost)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			previewHost.Destroy()
			s.destroyComposeSpare()
			composeHost.Destroy()
		})
		s.schedulePrewarmCompose(composePrewarmAtStart)
	}

	if !opts.DisableTray && !isMobile {
		tray, err := mygo.NewTray(mygo.TrayOptions{
			ID:             "mailcove-tray",
			Icon:           s.trayIcon,
			IconIsTemplate: true,
			Title:          s.app.TrayTitle(),
			ToolTip:        s.app.TrayTooltip(),
		})
		if err != nil {
			log.Printf("mailcove tray: %v", err)
		} else {
			s.tray = tray
			s.flyoutWin = mygo.NewFlyout(mygo.FlyoutOptions{
				Tray:            tray,
				Placement:       mygo.PlacementBottom,
				Gap:             6,
				Width:           400,
				Height:          510,
				Focusable:       true,
				Hidden:          true,
				Shadow:          true,
				Vibrancy:        mygo.VibrancyPopover,
				BackgroundColor: s.app.FlyoutBackgroundHex(),
				CornerRadius:    12,
				Content:         ui.View(s.app.RenderStatusWidget),
			})
			s.flyoutWin.OnBlur(func() {
				s.mu.Lock()
				s.flyBlurAt = clockNow()
				s.mu.Unlock()
				s.hideFlyout()
			})
			tray.OnClick(func() {
				s.toggleFlyout()
			})
			tray.OnRightClick(func() {
				s.hideFlyout()
				tray.SetMenu(s.trayMenu())
				defer tray.SetMenu(nil)
				tray.PopUpMenu()
			})
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
				tray.Destroy()
			})
		}
	}

	if s.tray == nil && opts.StartHidden {
		// Nothing would be visible: no menu bar item to reopen a hidden window.
		s.showMain()
	}

	s.app.RefreshAll(s.ctx)
	s.app.StartEventLoop(s.ctx)
	s.app.StartUpdateCheck(s.ctx)
	s.app.CheckPreviousCrash()
	if s.app.pendingMailto != "" {
		u := s.app.pendingMailto
		s.app.pendingMailto = ""
		s.app.OpenComposeFromMailto(u)
	}
	if s.app.pairLinkURI != "" {
		s.app.OfferPairingLink(s.app.pairLinkURI)
	}
}

// syncAuxWindows creates, shows, focuses, or hides the detached Compose and Calendar Event
// native windows on desktop so the main window remains usable alongside them. Must run on main thread.
func (s *desktopShell) syncAuxWindows() {
	if isMobileOS() || s.quitting {
		return
	}
	s.syncComposeWindow()
	s.syncEventWindow()
}

// claimComposeSpare makes the prewarmed window the compose window, still hidden, as soon as
// Compose opens: its editor WebView is created and loaded already, so showing it skips the
// window, WebView and web-process start-up (~100–300 ms → ~50 ms). syncComposeWindow shows it.
func (s *desktopShell) claimComposeSpare() {
	if isMobileOS() || s.quitting || !s.app.composeOpen {
		return
	}
	if s.composeWin != nil && !s.composeWin.IsDestroyed() {
		return
	}
	spare := s.composeSpare
	if spare == nil || spare.IsDestroyed() {
		return
	}
	s.composeSpare = nil
	s.composeWin = spare
	s.composeWinShown = false
	spare.SetTitle(s.app.ComposeWindowTitle())
}

func (s *desktopShell) syncComposeWindow() {
	s.claimComposeSpare()
	if s.app.composeOpen {
		needFocus := !s.composeWinShown || s.composeWinSeq != s.app.composeWindowSeq
		s.composeWinSeq = s.app.composeWindowSeq
		if s.composeWin == nil || s.composeWin.IsDestroyed() {
			win := s.newComposeWindow(false)
			if win == nil {
				return
			}
			s.composeWin = win
			s.composeWinShown = true
			return
		}
		s.composeWin.SetTitle(s.app.ComposeWindowTitle())
		if needFocus {
			s.composeWinShown = true
			s.composeWin.Show()
			s.composeWin.Focus()
			s.repaintComposeSoon(s.composeWin)
		}
		s.composeWin.Invalidate()
		return
	}
	if s.composeWin != nil || s.composeWinShown {
		s.closeComposeWindow()
	}
}

// newComposeWindow creates the detached compose window, hidden for a prewarmed spare.
func (s *desktopShell) newComposeWindow(hidden bool) *mygo.Window {
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           s.app.ComposeWindowTitle(),
		Width:           920,
		Height:          660,
		MinWidth:        600,
		MinHeight:       460,
		Hidden:          hidden,
		AutoHideMenuBar: runtime.GOOS == "linux",
		StateKey:        "mailcove-compose",
		Content:         ui.View(s.app.RenderComposeWindow),
	})
	if win == nil {
		return nil
	}
	if len(s.appIcon) > 0 {
		_ = win.SetIcon(s.appIcon)
	}
	win.OnClose(func(e *mygo.CloseEvent) {
		if s.quitting {
			return
		}
		if s.composeSpare == win {
			s.composeSpare = nil
			if s.composeHost != nil {
				s.composeHost.Destroy()
			}
			return
		}
		if !s.app.TryCloseComposeWindow() {
			e.PreventDefault()
			win.Invalidate()
			return
		}
		// Let AppKit/OS close the native window cleanly (avoiding orderOut: artifacts
		// on macOS fullscreen Spaces and tiling WMs like AeroSpace) and restore focus
		// and Metal surface repaint to the main window right after.
		wasFS := !win.IsDestroyed() && win.IsFullScreen()
		if s.composeHost != nil {
			s.composeHost.Destroy()
		}
		if s.composeWin == win {
			s.composeWin = nil
		}
		s.composeWinShown = false
		mygo.RunOnMain(func() {
			s.restoreMainAfterAuxClose(wasFS)
		})
		s.schedulePrewarmCompose(composePrewarmAfterClose)
	})
	return win
}

const (
	// composePrewarmAtStart / composePrewarmAfterClose delay the spare compose window so it
	// never competes with start-up or with closing (and restoring focus to) the main window.
	composePrewarmAtStart    = 4 * time.Second
	composePrewarmAfterClose = 1500 * time.Millisecond
)

// composePrewarmSupported: macOS and Windows. Linux skips it, as WebKitGTK is only loaded
// on first use there (see ready).
func composePrewarmSupported() bool {
	return !isMobileOS() && (runtime.GOOS == "darwin" || runtime.GOOS == "windows")
}

func (s *desktopShell) schedulePrewarmCompose(after time.Duration) {
	if !composePrewarmSupported() {
		return
	}
	time.AfterFunc(after, func() { mygo.RunOnMain(s.prewarmCompose) })
}

// prewarmCompose keeps a hidden compose window whose editor WebView has loaded the editor
// page, so opening Reply/Forward/New only shows it and loads the content (main thread).
// A window that was never shown is used, not a hidden former one: ordering a shown window
// out leaves artifacts on fullscreen Spaces and with tiling window managers.
func (s *desktopShell) prewarmCompose() {
	if s.quitting || s.composeHost == nil || !s.app.detachedAuxWindows || s.app.composeOpen {
		return
	}
	if (s.composeSpare != nil && !s.composeSpare.IsDestroyed()) || (s.composeWin != nil && !s.composeWin.IsDestroyed()) {
		return
	}
	win := s.newComposeWindow(true)
	if win == nil {
		return
	}
	doc := composeEditorDocumentHTML("", s.app.composeThemePalette(), s.app.uiLang())
	if err := s.composeHost.Prewarm(win, doc, s.app.composeThemePalette().Bg); err != nil {
		win.Destroy()
		return
	}
	s.composeSpare = win
}

// destroyComposeSpare drops the prewarmed window, e.g. so closing the last visible window
// still ends the app without a tray.
func (s *desktopShell) destroyComposeSpare() {
	spare := s.composeSpare
	s.composeSpare = nil
	if spare == nil || spare.IsDestroyed() {
		return
	}
	if s.composeHost != nil && s.composeWin == nil {
		s.composeHost.Destroy()
	}
	spare.Destroy()
}

func (s *desktopShell) closeComposeWindow() {
	win := s.composeWin
	s.composeWin = nil
	s.composeWinShown = false
	if s.composeHost != nil {
		s.composeHost.Destroy()
	}
	wasFS := false
	if win != nil && !win.IsDestroyed() {
		wasFS = win.IsFullScreen()
		win.Destroy()
	}
	s.restoreMainAfterAuxClose(wasFS)
	if win != nil {
		s.schedulePrewarmCompose(composePrewarmAfterClose)
	}
}

func (s *desktopShell) syncEventWindow() {
	if s.app.eventOpen {
		needFocus := !s.eventWinShown || s.eventWinSeq != s.app.eventWindowSeq
		s.eventWinSeq = s.app.eventWindowSeq
		if s.eventWin == nil || s.eventWin.IsDestroyed() {
			win := mygo.NewWindow(mygo.WindowOptions{
				Title:           s.app.EventWindowTitle(),
				Width:           560,
				Height:          580,
				MinWidth:        460,
				MinHeight:       460,
				AutoHideMenuBar: runtime.GOOS == "linux",
				StateKey:        "mailcove-event",
				Content:         ui.View(s.app.RenderEventWindow),
			})
			if win == nil {
				return
			}
			if len(s.appIcon) > 0 {
				_ = win.SetIcon(s.appIcon)
			}
			win.OnClose(func(e *mygo.CloseEvent) {
				if s.quitting {
					return
				}
				wasFS := !win.IsDestroyed() && win.IsFullScreen()
				s.app.eventOpen = false
				if s.eventWin == win {
					s.eventWin = nil
				}
				s.eventWinShown = false
				mygo.RunOnMain(func() {
					s.restoreMainAfterAuxClose(wasFS)
				})
			})
			s.eventWin = win
			s.eventWinShown = true
			return
		}
		s.eventWin.SetTitle(s.app.EventWindowTitle())
		if needFocus {
			s.eventWinShown = true
			s.eventWin.Show()
			s.eventWin.Focus()
		}
		s.eventWin.Invalidate()
		return
	}
	if s.eventWin != nil || s.eventWinShown {
		s.closeEventWindow()
	}
}

func (s *desktopShell) closeEventWindow() {
	win := s.eventWin
	s.eventWin = nil
	s.eventWinShown = false
	wasFS := false
	if win != nil && !win.IsDestroyed() {
		wasFS = win.IsFullScreen()
		win.Destroy()
	}
	s.restoreMainAfterAuxClose(wasFS)
}

// repaintComposeSoon draws a just-shown compose window again shortly after, once tiling window
// managers (AeroSpace) and fullscreen Spaces have placed it, so it never stays on an empty frame.
func (s *desktopShell) repaintComposeSoon(win *mygo.Window) {
	for _, d := range auxCloseRepaintDelays(true) {
		time.AfterFunc(d, func() {
			mygo.RunOnMain(func() {
				if s.quitting || win.IsDestroyed() || s.composeWin != win || !win.IsVisible() {
					return
				}
				win.Invalidate()
			})
		})
	}
}

// auxCloseRepaintDelays returns post-close repaint intervals so macOS AppKit / Metal surfaces
// and tiling window managers (e.g. AeroSpace) never remain stuck on a black or occluded frame
// after an auxiliary Compose or Event window closes.
func auxCloseRepaintDelays(wasFullScreen bool) []time.Duration {
	if wasFullScreen {
		return []time.Duration{80 * time.Millisecond, 450 * time.Millisecond}
	}
	return []time.Duration{80 * time.Millisecond}
}

// restoreMainAfterAuxClose returns focus and triggers fresh Metal/surface frames on the main
// window whenever an auxiliary window closes while the main window is visible. Must run on main thread.
func (s *desktopShell) restoreMainAfterAuxClose(wasFullScreen bool) {
	if s.quitting || s.mainWin == nil || s.mainWin.IsDestroyed() {
		return
	}
	if !s.mainWin.IsVisible() {
		return
	}
	s.mainWin.Show()
	s.mainWin.Focus()
	s.mainWin.Invalidate()
	for _, d := range auxCloseRepaintDelays(wasFullScreen) {
		time.AfterFunc(d, func() {
			mygo.RunOnMain(func() {
				if s.quitting || s.mainWin == nil || s.mainWin.IsDestroyed() || !s.mainWin.IsVisible() {
					return
				}
				s.mainWin.Invalidate()
			})
		})
	}
}

// printHTMLDocument opens a sandboxed print-preview window and invokes the OS print dialog,
// falling back to a temporary HTML page in the system browser when WebView is unavailable.
func (s *desktopShell) printHTMLDocument(title, htmlDoc string) {
	if isMobileOS() || !mygo.WebViewAvailable() {
		if err := openPrintHTMLFallback(htmlDoc); err != nil {
			s.app.toast(s.app.tr("Drucken fehlgeschlagen: ", "Print failed: ")+err.Error(), "error")
		}
		return
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:  s.app.tr("Druckvorschau — ", "Print Preview — ") + title,
		Width:  820,
		Height: 880,
		Page: mygo.PageOptions{
			Untrusted: true,
		},
	})
	if win == nil {
		_ = openPrintHTMLFallback(htmlDoc)
		return
	}
	p := win.Page()
	if p == nil {
		win.Close()
		_ = openPrintHTMLFallback(htmlDoc)
		return
	}
	// Block all navigations and popups inside the untrusted print-preview window.
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL != "about:blank" {
			e.PreventDefault()
		}
	})
	p.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions {
		return nil
	})
	printed := false
	p.OnDidFinishLoad(func() {
		if printed || win.IsDestroyed() {
			return
		}
		printed = true
		p.Print()
	})
	p.LoadHTML(htmlDoc, "about:blank")
}

func (s *desktopShell) mainTitle() string {
	return s.app.tr("MailCove — E-Mail, Kalender & Kontakte", "MailCove — Mail, Calendar & Contacts")
}

func (s *desktopShell) appMenu() *mygo.Menu {
	do := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if s.mainWin != nil {
				s.mainWin.Update(fn)
			}
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			{Label: s.app.tr("Command Center öffnen", "Open Command Center"), Click: do(func() { s.showMain() })},
			{Label: s.app.tr("Befehlspalette…", "Command Palette…"), Accelerator: s.app.menuAccelerator("app.palette"), Click: do(func() {
				if s.app.settings.open && s.app.settings.recording != "" {
					// The menu takes its key before the window sees it.
					if keys := parseKeys([]string{s.app.menuAccelerator("app.palette")}); len(keys) > 0 {
						s.app.recordKey(keys[0])
						s.app.notifyUI()
					}
					return
				}
				s.showMain()
				s.app.OpenCommandPalette()
			})},
			{Label: s.app.tr("Tages-Briefing (KI)", "Daily Briefing (AI)"), Click: do(func() { s.app.OpenDayBriefing(s.ctx) })},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Role: mygo.RoleEditMenu},
		{Role: mygo.RoleWindowMenu},
	})
}

func (s *desktopShell) trayMenu() *mygo.Menu {
	do := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if s.mainWin != nil {
				s.mainWin.Update(fn)
			}
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: s.app.TrayTooltip(), Disabled: true},
		mygo.Separator(),
		{Label: s.app.tr("Command Center öffnen", "Open Command Center"), Click: do(func() { s.showMain() })},
		{Label: s.app.tr("Status-Widget anzeigen", "Show Status Widget"), Click: do(func() { s.showFlyout() })},
		{Label: s.app.tr("Tages-Briefing (KI)", "Daily Briefing (AI)"), Click: do(func() { s.app.OpenDayBriefing(s.ctx) })},
		{Label: s.app.tr("Aktualisieren", "Refresh"), Click: do(func() { s.app.RefreshAll(s.ctx) })},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	})
}

func (s *desktopShell) showMain() {
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	}
	s.hideFlyout()
	if s.mainWin != nil {
		s.mainWin.Show()
		s.mainWin.Focus()
	}
	mygo.App.Focus()
}

func (s *desktopShell) hideMain() {
	if s.mainWin != nil {
		s.mainWin.Hide()
	}
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
}

func (s *desktopShell) toggleFlyout() {
	if s.flyoutWin == nil {
		s.showMain()
		return
	}
	if s.flyoutWin.IsVisible() {
		s.hideFlyout()
		return
	}
	s.mu.Lock()
	sinceBlur := time.Since(s.flyBlurAt)
	s.mu.Unlock()
	if sinceBlur < 350*time.Millisecond {
		return
	}
	s.showFlyout()
}

func (s *desktopShell) showFlyout() {
	if s.flyoutWin == nil {
		return
	}
	s.flyoutWin.Invalidate()
	s.flyoutWin.Show()
	s.flyoutWin.Focus()
}

func (s *desktopShell) hideFlyout() {
	if s.flyoutWin != nil && s.flyoutWin.IsVisible() {
		s.flyoutWin.Hide()
	}
}

func (s *desktopShell) updateTray() {
	if runtime.GOOS == "darwin" {
		mygo.App.SetBadgeCount(s.app.unreadCount())
	}
	if s.tray == nil {
		return
	}
	s.tray.SetTitle(s.app.TrayTitle())
	s.tray.SetToolTip(s.app.TrayTooltip())
	if s.flyoutWin != nil && s.flyoutWin.IsVisible() {
		s.flyoutWin.Invalidate()
	}
}

// sendNativeNotification runs on the UI thread (called from App.pushAlert).
func (s *desktopShell) sendNativeNotification(item AlertItem) {
	// Always show an in-window toast if the main window is visible.
	if s.mainWin != nil && !s.mainWin.IsDestroyed() && s.mainWin.IsVisible() {
		s.app.toast(item.Subtitle+": "+item.Title, "info")
		s.mainWin.Invalidate()
	}
	if !mygo.NotificationsSupported() {
		return
	}
	group := "mailcove-" + item.Kind
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:       item.ID,
		Title:    item.Title,
		Subtitle: item.Subtitle,
		Body:     item.Body,
		Group:    group,
		Actions:  s.app.notificationActions(item.ID),
	})
	go func() {
		if err := n.ShowContext(s.ctx); err != nil {
			log.Printf("mailcove notification: %v", err)
		}
	}()
}

// runFileDialog displays a native OS open/save dialog in a background goroutine
// and delivers the chosen path(s) back onto the UI thread.
func (s *desktopShell) runFileDialog(req FilePickRequest, onDone func(paths []string)) {
	var filters []mygo.FileFilter
	if len(req.Extensions) > 0 {
		name := req.FilterName
		if name == "" {
			name = "Dateien"
		}
		filters = []mygo.FileFilter{{Name: name, Extensions: req.Extensions}}
	}
	var parent *mygo.Window
	if s.mainWin != nil && !s.mainWin.IsDestroyed() {
		parent = s.mainWin
	}

	var paths []string
	var err error
	if req.Mode == "save" {
		var p string
		p, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:            parent,
			Title:             req.Title,
			DefaultPath:       req.DefaultPath,
			Filters:           filters,
			ShowHiddenFiles:   req.ShowHidden,
			CreateDirectories: true,
		})
		if err == nil && p != "" {
			paths = []string{p}
		}
	} else {
		paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:          parent,
			Title:           req.Title,
			DefaultPath:     req.DefaultPath,
			Filters:         filters,
			Directory:       req.Mode == "dir",
			Multiple:        req.Mode == "open-multi",
			ShowHiddenFiles: req.ShowHidden,
		})
	}
	if err != nil {
		log.Printf("mailcove dialog: %v", err)
		return
	}
	if len(paths) == 0 || onDone == nil {
		return
	}
	s.app.emitUpdate(func() {
		onDone(paths)
	})
}

// mygoPreviewHost embeds a native mygo.WebView inside the main window for the mail split preview panel.
// It uses a dedicated persistent session ("mailcove-preview") so Atlassian/Jira/Confluence/GitHub logins
// stay authenticated, while setting Untrusted: true so remote pages can never call Go bindings or access local files.
type mygoPreviewHost struct {
	mu  sync.Mutex
	win *mygo.Window
	app *App
	wv  *mygo.WebView
}

func newMygoPreviewHost(win *mygo.Window, app *App) *mygoPreviewHost {
	return &mygoPreviewHost{win: win, app: app}
}

func (h *mygoPreviewHost) ensure() (*mygo.WebView, error) {
	h.mu.Lock()
	if h.wv != nil && !h.wv.IsDestroyed() {
		wv := h.wv
		h.mu.Unlock()
		return wv, nil
	}
	win := h.win
	h.mu.Unlock()

	if win == nil || win.IsDestroyed() {
		return nil, fmt.Errorf("main window unavailable")
	}

	pageOpts := mygo.PageOptions{
		Session:         mygo.NewSession("mailcove-preview"),
		Untrusted:       true,
		SwipeNavigation: true,
	}
	if runtime.GOOS == "darwin" {
		pageOpts.UserAgentSuffix = "Version/17.0 Safari/605.1.15"
	}
	wv, err := win.NewWebView(mygo.WebViewOptions{Page: pageOpts})
	if err != nil {
		return nil, err
	}

	p := wv.Page()
	// Allow only http(s) and about:blank navigations (including SSO redirects like Atlassian/Microsoft/Google),
	// while blocking file://, javascript:, data:, or custom schemes.
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL == "about:blank" || isSafeWebURL(e.URL) {
			return
		}
		e.PreventDefault()
	})
	// Never spawn external popup windows from embedded preview pages; open user-clicked links in-pane.
	p.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if req.UserInitiated && isSafeWebURL(req.URL) {
			_ = p.LoadURL(req.URL)
		}
		return nil
	})
	p.OnDidNavigate(func(u string) {
		if wv.IsDestroyed() {
			return
		}
		loading := p.IsLoading()
		h.app.emitUpdate(func() {
			h.app.NotifyPreviewNavigated(u, loading, "")
		})
	})
	p.OnDidFinishLoad(func() {
		if wv.IsDestroyed() {
			return
		}
		u := p.URL()
		h.app.emitUpdate(func() {
			h.app.NotifyPreviewNavigated(u, false, "")
		})
	})
	p.OnDidFailLoad(func(le *mygo.LoadError) {
		if wv.IsDestroyed() {
			return
		}
		msg := ""
		if le != nil {
			// Ignore cancelled loads across platforms (WKWebView -999/102, WebKitGTK 302, WebView2 14, Chromium -3).
			switch le.Code {
			case -999, 102, 302, 14, -3:
				return
			}
			msg = le.Error()
		}
		u := p.URL()
		h.app.emitUpdate(func() {
			h.app.NotifyPreviewNavigated(u, false, msg)
		})
	})

	h.mu.Lock()
	if h.wv != nil && !h.wv.IsDestroyed() {
		// Another goroutine raced and created one; keep existing and discard this duplicate.
		existing := h.wv
		h.mu.Unlock()
		wv.Destroy()
		return existing, nil
	}
	h.wv = wv
	h.mu.Unlock()
	return wv, nil
}

func (h *mygoPreviewHost) Destroy() {
	h.mu.Lock()
	wv := h.wv
	h.wv = nil
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		wv.Destroy()
	}
}

func (h *mygoPreviewHost) page() *mygo.Page {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil
	}
	return wv.Page()
}

func (h *mygoPreviewHost) Widget() ui.NativeWebView {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil
	}
	return wv
}

func (h *mygoPreviewHost) LoadURL(rawURL string) error {
	if !isSafeWebURL(rawURL) {
		return fmt.Errorf("invalid url")
	}
	wv, err := h.ensure()
	if err != nil {
		return err
	}
	return wv.Page().LoadURL(rawURL)
}

func (h *mygoPreviewHost) GoBack() {
	if p := h.page(); p != nil {
		p.GoBack()
	}
}

func (h *mygoPreviewHost) GoForward() {
	if p := h.page(); p != nil {
		p.GoForward()
	}
}

func (h *mygoPreviewHost) Reload() {
	if p := h.page(); p != nil {
		p.Reload()
	}
}

func (h *mygoPreviewHost) CanGoBack() bool {
	if p := h.page(); p != nil {
		return p.CanGoBack()
	}
	return false
}

func (h *mygoPreviewHost) CanGoForward() bool {
	if p := h.page(); p != nil {
		return p.CanGoForward()
	}
	return false
}

func (h *mygoPreviewHost) IsLoading() bool {
	if p := h.page(); p != nil {
		return p.IsLoading()
	}
	return false
}

func (h *mygoPreviewHost) CurrentURL() string {
	if p := h.page(); p != nil {
		return p.URL()
	}
	return ""
}

// mygoComposeHost embeds a native mygo.WebView for rich HTML WYSIWYG compose editing on desktop.
type mygoComposeHost struct {
	mu          sync.Mutex
	winFn       func() *mygo.Window
	win         *mygo.Window
	app         *App
	wv          *mygo.WebView
	pendingHTML string
	unavailable bool
}

func newMygoComposeHost(winFn func() *mygo.Window, app *App) *mygoComposeHost {
	return &mygoComposeHost{winFn: winFn, app: app}
}

// webViewAvailable is mygo.WebViewAvailable (tests replace it).
var webViewAvailable = mygo.WebViewAvailable

// Available reports whether the host can show the editor: false once a WebView could not be made
// (on Linux, where WebKitGTK 6.0 is optional, the first call probes for it), so compose offers no
// HTML/Markdown switch there and keeps the typed text in its text area.
func (h *mygoComposeHost) Available() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	unavailable, hasWV := h.unavailable, h.wv != nil && !h.wv.IsDestroyed()
	h.mu.Unlock()
	if unavailable {
		return false
	}
	if hasWV {
		return true
	}
	if !webViewAvailable() {
		h.markUnavailable()
		return false
	}
	return true
}

func (h *mygoComposeHost) markUnavailable() {
	h.mu.Lock()
	h.unavailable = true
	h.mu.Unlock()
}

func (h *mygoComposeHost) Ensure() error {
	targetWin := h.winFn()
	if targetWin == nil || targetWin.IsDestroyed() {
		return fmt.Errorf("compose window unavailable")
	}
	h.mu.Lock()
	if h.unavailable {
		h.mu.Unlock()
		return fmt.Errorf("webview unavailable")
	}
	if h.wv != nil && !h.wv.IsDestroyed() && h.win == targetWin {
		h.mu.Unlock()
		return nil
	}
	oldWV := h.wv
	h.wv = nil
	h.win = targetWin
	h.mu.Unlock()

	if oldWV != nil && !oldWV.IsDestroyed() {
		oldWV.Destroy()
	}

	if !webViewAvailable() {
		h.markUnavailable()
		return fmt.Errorf("webview unavailable")
	}

	wv, err := h.newEditorWebView(targetWin)
	if err != nil {
		h.markUnavailable()
		return err
	}

	h.mu.Lock()
	h.wv = wv
	pending := h.pendingHTML
	h.pendingHTML = ""
	h.mu.Unlock()

	if pending != "" {
		wv.Page().LoadHTML(pending, "https://compose.mailcove.local/")
	}
	return nil
}

// Prewarm makes win the host's window with an editor WebView that has loaded doc (a blank
// editor page), for a hidden spare compose window (desktopShell.prewarmCompose).
func (h *mygoComposeHost) Prewarm(win *mygo.Window, doc, bg string) error {
	if win == nil || win.IsDestroyed() {
		return fmt.Errorf("compose window unavailable")
	}
	h.mu.Lock()
	if h.unavailable {
		h.mu.Unlock()
		return fmt.Errorf("webview unavailable")
	}
	oldWV := h.wv
	h.wv = nil
	h.win = win
	h.pendingHTML = ""
	h.mu.Unlock()
	if oldWV != nil && !oldWV.IsDestroyed() {
		oldWV.Destroy()
	}
	if !webViewAvailable() {
		h.markUnavailable()
		return fmt.Errorf("webview unavailable")
	}
	wv, err := h.newEditorWebView(win)
	if err != nil {
		h.mu.Lock()
		h.win = nil
		h.unavailable = true
		h.mu.Unlock()
		return err
	}
	if bg != "" {
		_ = wv.SetBackgroundColor(bg)
	}
	h.mu.Lock()
	h.wv = wv
	h.mu.Unlock()
	wv.Page().LoadHTML(doc, "https://compose.mailcove.local/")
	return nil
}

// newEditorWebView creates the compose editor's WebView in win, with its navigation guard
// and the title channel the editor page reports through.
func (h *mygoComposeHost) newEditorWebView(win *mygo.Window) (*mygo.WebView, error) {
	wv, err := win.NewWebView(mygo.WebViewOptions{
		Page: mygo.PageOptions{Untrusted: true},
	})
	if err != nil {
		return nil, err
	}
	p := wv.Page()
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL == "about:blank" || strings.HasPrefix(e.URL, "https://compose.mailcove.local/") {
			return
		}
		e.PreventDefault()
	})
	p.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		title := e.Title
		if strings.HasPrefix(title, "mdv:dirty:") {
			// Fired on every keystroke: bookkeeping only, no view rebuild.
			h.app.postUI(h.app.NotifyComposeDirty)
			return
		}
		h.app.emitUpdate(func() {
			switch {
			case strings.HasPrefix(title, "mdv:paste-plain"):
				h.app.NotifyComposePastePlain()
			case strings.HasPrefix(title, "mdv:snippet:"):
				id := strings.TrimPrefix(title, "mdv:snippet:")
				h.app.NotifyComposeSnippet(id[:max(strings.LastIndex(id, ":"), 0)])
			case strings.HasPrefix(title, "mdv:ai:"):
				op, _, _ := strings.Cut(strings.TrimPrefix(title, "mdv:ai:"), ":")
				h.app.NotifyComposeInlineAI(op)
			case strings.HasPrefix(title, "mdv:archive-send"):
				h.app.composeSendArchive(true)
			case strings.HasPrefix(title, "mdv:send"):
				h.app.NotifyComposeSend()
			case strings.HasPrefix(title, "mdv:paste-files"):
				h.app.NotifyComposePasteFiles()
			}
		})
	})
	return wv, nil
}

func (h *mygoComposeHost) Widget() ui.NativeWebView {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil
	}
	return wv
}

func (h *mygoComposeHost) LoadContent(initialHTML string, pal ComposeThemePalette, lang string) error {
	doc := composeEditorDocumentHTML(initialHTML, pal, lang)
	if err := h.Ensure(); err != nil {
		h.mu.Lock()
		h.pendingHTML = doc
		h.mu.Unlock()
		return err
	}
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return fmt.Errorf("compose webview destroyed")
	}
	if pal.Bg != "" {
		_ = wv.SetBackgroundColor(pal.Bg)
	}
	wv.Page().LoadHTML(doc, "https://compose.mailcove.local/")
	return nil
}

func (h *mygoComposeHost) UpdateSignature(sigHTML string) {
	b, _ := json.Marshal(sigHTML)
	h.evalAsync("window.__mdvSetSig && window.__mdvSetSig(" + string(b) + ")")
}

func (h *mygoComposeHost) UpdateTheme(pal ComposeThemePalette) {
	editorFg := "#1f2328"
	editorBg := pal.Surface
	if pal.Dark {
		editorFg = pal.Text
	} else {
		editorBg = "#ffffff"
	}
	payload, _ := json.Marshal(map[string]any{
		"bg":       pal.Bg,
		"surface":  pal.Surface,
		"text":     pal.Text,
		"muted":    pal.Muted,
		"border":   pal.Border,
		"accent":   pal.Accent,
		"edBg":     editorBg,
		"edFg":     editorFg,
		"toolbar":  pal.ToolbarOpen,
		"snippets": append([]composeSnippetKey{}, pal.Snippets...),
		"ai":       pal.AI,
	})
	h.evalAsync("window.__mdvSetTheme && window.__mdvSetTheme(" + string(payload) + ")")
}

func (h *mygoComposeHost) InsertHTML(fragHTML string) {
	h.focusNative()
	b, _ := json.Marshal(fragHTML)
	h.evalAsync("window.__mdvInsertHTML && window.__mdvInsertHTML(" + string(b) + ")")
}

func (h *mygoComposeHost) SetUserHTML(fragHTML string) {
	h.focusNative()
	b, _ := json.Marshal(fragHTML)
	h.evalAsync("window.__mdvSetUserHTML && window.__mdvSetUserHTML(" + string(b) + ")")
}

func (h *mygoComposeHost) focusNative() {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		wv.Focus()
	}
}

func (h *mygoComposeHost) evalAsync(code string) {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = wv.Page().EvalContext(ctx, code)
	}()
}

func (h *mygoComposeHost) ReadContent(ctx context.Context) (string, string, bool) {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return "", "", false
	}
	raw, err := wv.Page().EvalContext(ctx, "window.__mdvRead ? window.__mdvRead() : null")
	if err != nil || raw == nil {
		return "", "", false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return "", "", false
	}
	htmlStr, _ := m["html"].(string)
	textStr, _ := m["text"].(string)
	return htmlStr, textStr, true
}

func (h *mygoComposeHost) AIPassage(ctx context.Context) (editorPassage, bool) {
	raw, ok := h.eval(ctx, "window.__mdvAIPassage ? window.__mdvAIPassage() : null")
	m, isMap := raw.(map[string]any)
	if !ok || !isMap {
		return editorPassage{}, false
	}
	id, _ := m["id"].(float64)
	var p editorPassage
	p.ID = int(id)
	p.HTML, _ = m["html"].(string)
	p.Text, _ = m["text"].(string)
	return p, p.ID > 0
}

func (h *mygoComposeHost) PlaceAI(ctx context.Context, id int, fragHTML string) bool {
	b, _ := json.Marshal(fragHTML)
	raw, ok := h.eval(ctx, fmt.Sprintf("window.__mdvPlaceAI ? window.__mdvPlaceAI(%d, %s) : false", id, b))
	placed, _ := raw.(bool)
	return ok && placed
}

func (h *mygoComposeHost) eval(ctx context.Context, code string) (any, bool) {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil, false
	}
	raw, err := wv.Page().EvalContext(ctx, code)
	return raw, err == nil
}

func (h *mygoComposeHost) Focus() {
	h.focusNative()
	h.evalAsync("window.__mdvFocusEditor && window.__mdvFocusEditor(false)")
}

func (h *mygoComposeHost) Destroy() {
	h.mu.Lock()
	wv := h.wv
	h.wv = nil
	h.win = nil
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		wv.Destroy()
	}
}

// mygoReaderHTMLHost embeds a strictly sandboxed native mygo.WebView for the opt-in
// "HTML (Original)" reading view mode. It runs untrusted with an ephemeral session (where
// supported), blocks all navigations/popups/downloads/permissions, mutes audio, and routes
// clicked links through MailCove's safe link handler.
type mygoReaderHTMLHost struct {
	mu          sync.Mutex
	win         *mygo.Window
	app         *App
	wv          *mygo.WebView
	unavailable bool
	measureGen  uint64 // the latest measurement; older ones stop
}

func newMygoReaderHTMLHost(win *mygo.Window, app *App) *mygoReaderHTMLHost {
	return &mygoReaderHTMLHost{win: win, app: app}
}

func (h *mygoReaderHTMLHost) Available() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	unavailable, hasWV := h.unavailable, h.wv != nil && !h.wv.IsDestroyed()
	h.mu.Unlock()
	if unavailable {
		return false
	}
	if hasWV {
		return true
	}
	if !webViewAvailable() {
		h.markUnavailable()
		return false
	}
	return true
}

func (h *mygoReaderHTMLHost) markUnavailable() {
	h.mu.Lock()
	h.unavailable = true
	h.mu.Unlock()
}

func (h *mygoReaderHTMLHost) ensure() (*mygo.WebView, error) {
	h.mu.Lock()
	if h.unavailable {
		h.mu.Unlock()
		return nil, fmt.Errorf("webview unavailable")
	}
	if h.wv != nil && !h.wv.IsDestroyed() {
		wv := h.wv
		h.mu.Unlock()
		return wv, nil
	}
	win := h.win
	h.mu.Unlock()

	if win == nil || win.IsDestroyed() {
		return nil, fmt.Errorf("main window unavailable")
	}
	if !webViewAvailable() {
		h.markUnavailable()
		return nil, fmt.Errorf("webview unavailable")
	}

	pageOpts := mygo.PageOptions{
		Untrusted: true,
		// The phone shows desktop-wide layouts: let a pinch magnify them.
		PinchZoom: runtime.GOOS == "android" || runtime.GOOS == "ios",
	}
	// Android WebView supports only the default session; other platforms use a dedicated
	// in-memory ephemeral session so HTML emails never touch cookies or disk storage.
	if runtime.GOOS != "android" {
		pageOpts.Session = mygo.NewEphemeralSession()
	}
	wv, err := win.NewWebView(mygo.WebViewOptions{
		Page:            pageOpts,
		BackgroundColor: "#ffffff",
		// The view is as tall as its document (setReaderHTMLHeight), so the reading pane
		// scrolls through it like through any other mail.
		ScrollToContainer: true,
	})
	if err != nil {
		h.markUnavailable()
		return nil, err
	}

	p := wv.Page()
	p.SetAudioMuted(true)
	p.SetPermissionHandler(func(mygo.PermissionRequest) bool {
		return false
	})
	p.OnWillDownload(func(e *mygo.DownloadEvent) {
		e.PreventDefault()
	})
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL == readerHTMLBaseURL || strings.HasPrefix(e.URL, readerHTMLBaseURL+"#") {
			return // our own LoadHTML, or an anchor inside the mail
		}
		e.PreventDefault()
		if e.UserInitiated { // never a page that navigates by itself
			h.app.HandleReaderHTMLLink(e.URL)
		}
	})
	p.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if req.UserInitiated {
			h.app.HandleReaderHTMLLink(req.URL)
		}
		return nil
	})
	p.OnDidFinishLoad(func() { h.measure(wv) })

	h.mu.Lock()
	if h.wv != nil && !h.wv.IsDestroyed() {
		existing := h.wv
		h.mu.Unlock()
		wv.Destroy()
		return existing, nil
	}
	h.wv = wv
	h.mu.Unlock()
	return wv, nil
}

func (h *mygoReaderHTMLHost) Widget() ui.NativeWebView {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv == nil || wv.IsDestroyed() {
		return nil
	}
	return wv
}

func (h *mygoReaderHTMLHost) LoadHTML(htmlDoc string) error {
	wv, err := h.ensure()
	if err != nil {
		return err
	}
	// Not about:blank: WebView2 caps documents without a served base URL at 2 MB.
	wv.Page().LoadHTML(htmlDoc, readerHTMLBaseURL)
	return nil
}

// Remeasure reads the document's height again after its width changed.
func (h *mygoReaderHTMLHost) Remeasure() {
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		h.measure(wv)
	}
}

// measure reports the document's height to the app, a few times as images and fonts settle.
// The evaluated script is ours and runs beside the page, whose own scripts the CSP forbids.
func (h *mygoReaderHTMLHost) measure(wv *mygo.WebView) {
	h.mu.Lock()
	h.measureGen++
	gen := h.measureGen
	h.mu.Unlock()
	go func() {
		defer safe.Recover("ui.readerHTML.measure")
		for _, wait := range []time.Duration{50 * time.Millisecond, 300 * time.Millisecond, 1200 * time.Millisecond} {
			time.Sleep(wait)
			h.mu.Lock()
			current := h.wv == wv && h.measureGen == gen
			h.mu.Unlock()
			if !current || wv.IsDestroyed() {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			v, err := wv.Page().EvalContext(ctx, readerHTMLHeightScript)
			cancel()
			height, ok := v.(float64)
			if err != nil || !ok {
				continue
			}
			h.app.postUI(func() {
				h.mu.Lock()
				current := h.wv == wv
				h.mu.Unlock()
				if current {
					h.app.setReaderHTMLHeight(float32(height))
				}
			})
		}
	}()
}

// Clear destroys the web view, so no (possibly decrypted) mail stays in it; the next LoadHTML
// makes a new one.
func (h *mygoReaderHTMLHost) Clear() {
	if h == nil {
		return
	}
	h.mu.Lock()
	wv := h.wv
	h.wv = nil
	h.mu.Unlock()
	if wv != nil && !wv.IsDestroyed() {
		wv.Destroy()
	}
}

func (h *mygoReaderHTMLHost) Destroy() {
	if h == nil {
		return
	}
	h.Clear()
	h.mu.Lock()
	h.win = nil
	h.mu.Unlock()
}

// mygoCameraQRHost wraps mygo/plugins/camera (v0.11.1+) for live in-app QR scanning on Android/iOS.
type mygoCameraQRHost struct {
	mu  sync.Mutex
	win *mygo.Window
	cam *camera.Camera
}

func newMygoCameraQRHost(win *mygo.Window) *mygoCameraQRHost {
	return &mygoCameraQRHost{win: win}
}

func (h *mygoCameraQRHost) Start(onCode func(text string)) error {
	h.Stop()
	h.mu.Lock()
	win := h.win
	h.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return fmt.Errorf("camera window unavailable")
	}
	cam, err := camera.New(win, camera.Options{
		Front: false,
		OnCode: func(code camera.Code) {
			if onCode != nil && code.Text != "" {
				onCode(code.Text)
			}
		},
	})
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.cam = cam
	h.mu.Unlock()
	return nil
}

func (h *mygoCameraQRHost) Widget() ui.NativeWebView {
	h.mu.Lock()
	cam := h.cam
	h.mu.Unlock()
	if cam == nil {
		return nil
	}
	return cam
}

func (h *mygoCameraQRHost) Stop() {
	h.mu.Lock()
	cam := h.cam
	h.cam = nil
	h.mu.Unlock()
	if cam != nil {
		cam.Destroy()
	}
}
