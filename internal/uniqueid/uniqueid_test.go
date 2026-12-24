package uniqueid

import (
	"strings"
	"testing"
)

func TestNewIsUniqueInATightLoop(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 10000; i++ {
		id := New("flt-")
		if !strings.HasPrefix(id, "flt-") {
			t.Fatalf("missing prefix: %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate id %q after %d calls", id, i)
		}
		seen[id] = true
	}
}
