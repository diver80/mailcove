package nativeui

import "testing"

// The system language: environment variables first (Linux, macOS from a terminal), then the
// system's most preferred language (Android and Windows through mygo, macOS's AppleLanguages).
func TestDetectSystemLangFrom(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	list := func(tags ...string) func() []string { return func() []string { return tags } }
	for _, tc := range []struct {
		name      string
		env       map[string]string
		preferred func() []string
		mac       func() []string
		want      string
	}{
		{"LANG German", map[string]string{"LANG": "de_DE.UTF-8"}, list("en-US"), nil, "de"},
		{"override", map[string]string{"MAILCOVE_LANG": "en", "LANG": "de_DE.UTF-8"}, nil, nil, "en"},
		{"C locale falls through to Android", map[string]string{"LANG": "C.UTF-8"}, list("de-AT", "en-US"), nil, "de"},
		{"Windows English", nil, list("en-GB"), nil, "en"},
		{"first supported preferred", nil, list("fr-FR", "de-DE"), nil, "de"},
		{"none supported", nil, list("fr-FR", "es-ES"), list("de-DE"), "en"},
		{"LANGUAGE list", map[string]string{"LANGUAGE": "fr:de"}, nil, nil, "de"},
		{"macOS AppleLanguages", nil, nil, list("de-DE"), "de"},
		{"nothing known", nil, nil, nil, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectSystemLangFrom(env(tc.env), tc.preferred, tc.mac); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
