package config

import "testing"

// Normalize runs in many goroutines on configurations that share their lists.
func TestNormalizeLeavesTheCallersListsAlone(t *testing.T) {
	in := Default()
	in.Direct.Accounts = []DirectAccount{{ID: " a ", Email: " me@example.org "}}
	in.Direct.ICalFeeds = []ICalFeedConfig{{ID: " f "}}
	in.Mailbox.TriageJobs = []TriageJob{{ID: " j "}}
	out := Normalize(in)
	if in.Direct.Accounts[0].ID != " a " || in.Direct.Accounts[0].SyncLimit != 0 || in.Direct.ICalFeeds[0].Color != "" {
		t.Errorf("changed the caller's lists: %+v %+v", in.Direct.Accounts[0], in.Direct.ICalFeeds[0])
	}
	if out.Direct.Accounts[0].ID != "a" {
		t.Errorf("not normalized: %+v", out.Direct.Accounts[0])
	}
	if len(out.Mailbox.TriageJobs) > 0 && &out.Mailbox.TriageJobs[0] == &in.Mailbox.TriageJobs[0] {
		t.Error("triage jobs share the caller's list")
	}
}
