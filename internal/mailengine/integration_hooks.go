//go:build integration

package mailengine

// AllowLoopbackDAVForIntegrationTests lets CalDAV/CardDAV and iCal feeds talk plain http:// to a
// loopback server (the Radicale container of the integration tests). It exists only in builds
// with the "integration" tag: release builds keep the https-only, no-loopback DAV rules.
// Call it before the engine starts syncing.
func (e *Engine) AllowLoopbackDAVForIntegrationTests() {
	e.allowLoopbackICal = true
}
