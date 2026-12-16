package nativeui

import (
	"testing"
	"time"
)

// A second desktop instance exits once mygo handed its command line to the first; phones (one
// instance by the system) never ask.
func TestEnsureSingleInstance(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "darwin"} {
		exited := 0
		if !ensureSingleInstance(goos, func() bool { return true }, func() { exited++ }) || exited != 0 {
			t.Fatalf("%s: first instance must run", goos)
		}
		if ensureSingleInstance(goos, func() bool { return false }, func() { exited++ }) || exited != 1 {
			t.Fatalf("%s: second instance must exit (exited %d)", goos, exited)
		}
	}
	for _, goos := range []string{"android", "ios"} {
		asked := false
		if !ensureSingleInstance(goos, func() bool { asked = true; return false }, func() { t.Fatal("exit") }) || asked {
			t.Fatalf("%s: no lock on phones", goos)
		}
	}
}

// A link a second instance hands over reaches the app once, though mygo passes a registered
// scheme's link to OnOpenURL as well as to OnSecondInstance.
func TestSecondInstanceLinksOpenOnce(t *testing.T) {
	app := newParityApp(t, nil, nil)
	sh := &desktopShell{app: app.App}
	sh.handleSecondInstanceArgs([]string{"--minimized", "mailto:bob@example.org?subject=Hi"})
	if app.pendingMailto != "mailto:bob@example.org?subject=Hi" {
		t.Fatalf("pending mailto = %q", app.pendingMailto)
	}
	app.pendingMailto = ""
	if !sh.handleLaunchURL("mailto:bob@example.org?subject=Hi") || app.pendingMailto != "" {
		t.Fatalf("the same link right after must not open again (pending %q)", app.pendingMailto)
	}
	if sh.launchURLRepeated("mailto:bob@example.org?subject=Hi", time.Now().Add(5*time.Second)) {
		t.Fatal("the same link later opens again")
	}
	if sh.handleLaunchURL("https://example.org") {
		t.Fatal("other URLs are not launch links")
	}
}
