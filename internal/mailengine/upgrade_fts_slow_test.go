//go:build slow

package mailengine

import "testing"

// TestUpgradeFTSMigrationLarge runs the batched fts_rowid_v1 migration on ~50k messages
// (~130 MB of bodies) with the production batch size, after a simulated crash and on a clean
// start, and checks that the Go heap stays bounded (all bodies at once would need >130 MB).
// Run with: go test -tags slow ./internal/mailengine -run Upgrade
func TestUpgradeFTSMigrationLarge(t *testing.T) {
	runFTSMigrationUpgrade(t, 50000, 48<<20)
}
