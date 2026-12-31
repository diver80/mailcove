//go:build windows

package nativeui

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows takes the default mail app from the user's own choice in its settings, which programs cannot
// change. MailCove registers as a candidate (Capabilities) and opens the settings at its page.
const (
	winMailProgID   = "MailCove.Url.mailto"
	winCapabilities = `Software\MailCove\Capabilities`
)

func systemMailHandler() mailHandler {
	return mailHandler{state: winMailHandlerState, use: winUseAsMailHandler}
}

func winUseAsMailHandler() error {
	exe, err := winExecutable()
	if err != nil {
		return err
	}
	if err := winRegisterMailApp("", exe); err != nil {
		return err
	}
	const assocChanged = 0x08000000 // SHCNE_ASSOCCHANGED
	_, _, _ = windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(assocChanged, 0, 0, 0)
	verb, _ := windows.UTF16PtrFromString("open")
	page, _ := windows.UTF16PtrFromString("ms-settings:defaultapps?registeredAppUser=MailCove")
	return windows.ShellExecute(0, verb, page, nil, nil, windows.SW_SHOWNORMAL)
}

func winExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

func winMailCommand(exe string) string { return `"` + exe + `" "%1"` }

// winRegisterMailApp writes what makes exe a candidate for email links to the current user's registry,
// below prefix (a test's own key, else "").
func winRegisterMailApp(prefix, exe string) error {
	class := prefix + `Software\Classes\` + winMailProgID
	icon := `"` + exe + `",0`
	for _, v := range []struct{ path, name, value string }{
		{class, "", "MailCove"},
		{class, "URL Protocol", ""},
		{class + `\DefaultIcon`, "", icon},
		{class + `\shell\open\command`, "", winMailCommand(exe)},
		{class + `\Application`, "ApplicationName", "MailCove"},
		{class + `\Application`, "ApplicationIcon", icon},
		{prefix + winCapabilities, "ApplicationName", "MailCove"},
		{prefix + winCapabilities, "ApplicationDescription", "Email, Calendar & Contacts"},
		{prefix + winCapabilities, "ApplicationIcon", icon},
		{prefix + winCapabilities + `\URLAssociations`, "mailto", winMailProgID},
		{prefix + `Software\RegisteredApplications`, "MailCove", winCapabilities},
	} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, v.path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(v.name, v.value)
		_ = k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Values of ASSOCSTR and ASSOCF.
const (
	assocStrCommand         = 1
	assocStrFriendlyAppName = 4
	assocFIsProtocol        = 0x1000
)

func winMailHandlerState() mailHandlerState {
	st := mailHandlerState{Supported: true, Asks: true, Current: winMailAssoc(assocStrFriendlyAppName)}
	if exe, err := winExecutable(); err == nil {
		st.Default = strings.EqualFold(winMailAssoc(assocStrCommand), winMailCommand(exe))
	}
	return st
}

// winMailAssoc asks for what Windows uses for email links, "" if there is none.
func winMailAssoc(what uintptr) string {
	link, _ := windows.UTF16PtrFromString("mailto")
	verb, _ := windows.UTF16PtrFromString("open")
	buf := make([]uint16, 2048)
	n := uint32(len(buf))
	hr, _, _ := windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW").Call(
		assocFIsProtocol, what, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if hr != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}
