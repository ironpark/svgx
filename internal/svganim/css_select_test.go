// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import "testing"

func TestMediaMatches(t *testing.T) {
	for q, want := range map[string]bool{
		"": true, "all": true, "screen": true, "only screen": true, "print": false, "not print": true, "not screen": false,
		"print, screen": true, "(prefers-color-scheme: light)": true, "(prefers-color-scheme: dark)": false,
		"not (prefers-color-scheme: dark)":                          true,
		"screen and (prefers-reduced-motion: no-preference)":        true,
		"screen and (prefers-reduced-motion)":                       false,
		"(prefers-color-scheme: dark) or (prefers-contrast: more)":  false,
		"(prefers-color-scheme: light) or (prefers-contrast: more)": true,
		// Nothing is known of the size, whichever way it is asked.
		"(min-width: 100px)": false, "not (min-width: 100px)": false, "not all and (min-width: 100px)": false,
		"(": false, "screen and": false, "and": false,
	} {
		if got := MediaMatches(q); got != want {
			t.Errorf("MediaMatches(%q) = %t", q, got)
		}
	}
	for q, want := range map[string]bool{
		"(prefers-color-scheme: dark)":                              true,
		"(prefers-color-scheme: light)":                             false,
		"not (prefers-color-scheme: light)":                         true,
		"not (prefers-color-scheme: dark)":                          false,
		"screen and (prefers-color-scheme: dark)":                   true,
		"(prefers-color-scheme)":                                    true,
		"(prefers-reduced-motion: reduce)":                          true,
		"(prefers-reduced-motion)":                                  true,
		"(prefers-reduced-motion: no-preference)":                   false,
		"(prefers-color-scheme: dark) and (prefers-reduced-motion)": true,
		"(prefers-color-scheme: light) or (prefers-reduced-motion)": true,
	} {
		if got := MediaMatchesEnv(q, MediaEnv{DarkColorScheme: true, ReducedMotion: true}); got != want {
			t.Errorf("MediaMatchesEnv(%q, dark+reduce) = %t, want %t", q, got, want)
		}
	}
}

func TestParseNth(t *testing.T) {
	for s, want := range map[string][2]int{
		"odd": {2, 1}, "even": {2, 0}, "3": {0, 3}, "n": {1, 0}, "-n+3": {-1, 3}, "2n + 1": {2, 1}, "+3n-2": {3, -2},
	} {
		if a, b, ok := parseNth(s); !ok || [2]int{a, b} != want {
			t.Errorf("parseNth(%q) = %d, %d, %t", s, a, b, ok)
		}
	}
	for _, s := range []string{"", "x", "2n+", "2n 1", "n+n", "99999999999999999999"} {
		if _, _, ok := parseNth(s); ok {
			t.Errorf("parseNth(%q) is read", s)
		}
	}
}

func TestColor4(t *testing.T) {
	for s, want := range map[string][3]float64{
		"oklab(1 0 0)": {1, 1, 1}, "oklch(62.7966% 0.257704 29.2346)": {1, 0, 0}, "lab(0 0 0)": {0, 0, 0},
		"lch(54.2917 106.8390 40.8526)": {1, 0, 0}, "hwb(120 50% 0%)": {.5, 1, .5},
		"color(srgb-linear .5 .5 .5)": {.7354, .7354, .7354}, "color(display-p3 1 1 1)": {1, 1, 1},
		"color(xyz-d50 .9643 1 .8251)": {1, 1, 1}, "color(prophoto-rgb 1 1 1)": {1, 1, 1},
		"color(rec2020 1 1 1)": {1, 1, 1}, "color(a98-rgb 1 1 1)": {1, 1, 1},
		"color-mix(in srgb, red 25%, blue)": {.25, 0, .75}, "color-mix(in hsl, red, lime)": {1, 1, 0},
		"color-mix(in hsl longer hue, red, lime)": {0, 0, 1}, "color-mix(in oklab, white, white)": {1, 1, 1},
		"canvastext": {0, 0, 0},
	} {
		c, kind, err := ParseColor(s)
		if err != nil || kind != PaintColor {
			t.Errorf("%s: %v", s, err)
			continue
		}
		for i := range 3 {
			if d := c[i] - want[i]; d > .004 || d < -.004 {
				t.Errorf("%s = %v, want %v", s, c, want)
				break
			}
		}
	}
	for _, s := range []string{"oklch()", "lab(1 2)", "color(nope 1 1 1)", "color-mix(red, blue)", "color-mix(in srgb, red 0%, blue 0%)", "hwb(1, 2%, 3%)"} {
		if _, _, err := ParseColor(s); err == nil {
			t.Errorf("%s is read", s)
		}
	}
}
