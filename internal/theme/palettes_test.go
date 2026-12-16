package theme

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func parseHexRGB(t *testing.T, hex string) (float64, float64, float64) {
	t.Helper()
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) != 6 {
		t.Fatalf("invalid hex color %q", hex)
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		t.Fatalf("invalid hex color %q: %v", hex, err)
	}
	r := float64((v>>16)&0xff) / 255.0
	g := float64((v>>8)&0xff) / 255.0
	b := float64(v&0xff) / 255.0
	return r, g, b
}

func relativeLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(t *testing.T, fgHex, bgHex string) float64 {
	t.Helper()
	l1 := relativeLuminance(parseHexRGB(t, fgHex))
	l2 := relativeLuminance(parseHexRGB(t, bgHex))
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestLightPalettesMeetWCAGAA(t *testing.T) {
	const minContrast = 4.5
	lightCount := 0
	for _, p := range ListPresets() {
		if !p.IsLight {
			continue
		}
		lightCount++
		bgs := []struct {
			name string
			hex  string
		}{
			{"Background", p.Background},
			{"DarkBackground", p.DarkBackground},
		}
		fgs := []struct {
			name string
			hex  string
		}{
			{"Foreground", p.Foreground},
			{"DarkForeground", p.DarkForeground},
			{"Accent", p.Accent},
			{"Green", p.Green},
			{"Yellow", p.Yellow},
			{"Red", p.Red},
			{"Blue", p.Blue},
		}
		for _, bg := range bgs {
			for _, fg := range fgs {
				ratio := contrastRatio(t, fg.hex, bg.hex)
				if ratio < minContrast {
					t.Errorf("light palette %q: %s (%s) on %s (%s) has contrast %.2f:1, want >= %.1f:1",
						p.Name, fg.name, fg.hex, bg.name, bg.hex, ratio, minContrast)
				}
			}
		}
	}
	if lightCount < 5 {
		t.Fatalf("expected at least 5 light palettes, checked %d", lightCount)
	}
}
