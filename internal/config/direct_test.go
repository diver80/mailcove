package config

import "testing"

func TestPortableCalendarIDs(t *testing.T) {
	if got := PortableCalendarIDs([]string{"android-cal-1", "local"}); len(got) != 1 || got[0] != "local" {
		t.Fatalf("got %v", got)
	}
}
