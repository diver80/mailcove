//go:build windows

package nativeui

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// The registration goes below a key of the test's own; the machine's default mail app stays.
func TestWindowsRegistersAsMailAppCandidate(t *testing.T) {
	const root = `Software\MailCoveTest`
	drop := func(paths ...string) {
		for _, p := range paths {
			_ = registry.DeleteKey(registry.CURRENT_USER, root+p)
		}
	}
	class := `\Software\Classes\` + winMailProgID
	t.Cleanup(func() {
		drop(class+`\shell\open\command`, class+`\shell\open`, class+`\shell`, class+`\DefaultIcon`, class+`\Application`, class,
			`\Software\Classes`, `\`+winCapabilities+`\URLAssociations`, `\`+winCapabilities, `\Software\MailCove`,
			`\Software\RegisteredApplications`, `\Software`, ``)
	})
	exe := `C:\Program Files\MailCove\mailcove.exe`
	if err := winRegisterMailApp(root+`\`, exe); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ path, name, value string }{
		{class + `\shell\open\command`, "", `"C:\Program Files\MailCove\mailcove.exe" "%1"`},
		{`\` + winCapabilities + `\URLAssociations`, "mailto", winMailProgID},
		{`\Software\RegisteredApplications`, "MailCove", winCapabilities},
	} {
		k, err := registry.OpenKey(registry.CURRENT_USER, root+want.path, registry.QUERY_VALUE)
		if err != nil {
			t.Fatalf("%s: %v", want.path, err)
		}
		got, _, err := k.GetStringValue(want.name)
		_ = k.Close()
		if err != nil || got != want.value {
			t.Errorf("%s %q = %q, %v; want %q", want.path, want.name, got, err, want.value)
		}
	}
	if st := winMailHandlerState(); !st.Supported || st.Default {
		t.Errorf("a test program is not the default mail app: %+v", st)
	}
}
