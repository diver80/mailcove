package mailengine

import "testing"

func TestTBSQLiteDSNFromSlash(t *testing.T) {
	cases := []struct{ in, want string }{
		{"/Users/max/Library/Thunderbird/Profiles/a b/calendar-data/local.sqlite",
			"file:///Users/max/Library/Thunderbird/Profiles/a%20b/calendar-data/local.sqlite?mode=ro&immutable=1"},
		{"C:/Users/Max/AppData/Roaming/Thunderbird/Profiles/x.default/abook.sqlite",
			"file:///C:/Users/Max/AppData/Roaming/Thunderbird/Profiles/x.default/abook.sqlite?mode=ro&immutable=1"},
		{"d:/tb/local.sqlite", "file:///d:/tb/local.sqlite?mode=ro&immutable=1"},
	}
	for _, tc := range cases {
		if got := tbSQLiteDSNFromSlash(tc.in); got != tc.want {
			t.Errorf("tbSQLiteDSNFromSlash(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
