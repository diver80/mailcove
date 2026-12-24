// Package uniqueid makes IDs for records MailCove creates itself (filter rules, events,
// templates). Time alone is not enough: Windows' clock advances in coarse steps, so two
// records created in the same moment got the same time-based ID.
package uniqueid

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// New returns prefix, the current time in nanoseconds and 8 random hex digits, e.g.
// "flt-1766550000000000000-3f9a01bc". IDs still sort roughly by creation time.
func New(prefix string) string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails on supported platforms
	return fmt.Sprintf("%s%d-%s", prefix, time.Now().UnixNano(), hex.EncodeToString(b[:]))
}
