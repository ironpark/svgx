// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"math"
	"strings"
	"testing"
)

func TestCSSMathParseValues(t *testing.T) {
	t.Run("angles", func(t *testing.T) {
		cases := []struct {
			in      string
			wantDeg float64
		}{
			{"calc(2 * -1turn)", -720},
			{"calc(-1turn * 2)", -720},
			{"calc(2 * 1turn)", 720},
			{"calc(90deg + 0.25turn)", 180},
			{"calc(1turn / 4)", 90},
			{"calc(200grad - 90deg)", 90},
			{"calc(pi * 1rad)", 180},
			{"calc((1 + 1) * -0.5turn)", -360},
			{"calc(-(1turn + 90deg))", -450},
			{"min(90deg, 0.5turn, 200grad, 45deg)", 45},
			{"max(-1turn, -180deg, -0.75turn)", -180},
			{"clamp(-90deg, calc(2 * -1turn), 90deg)", -90},
			{"CALC(2 * 45DEG)", 90},
		}
		for _, tc := range cases {
			v, u, err := parseAngle(tc.in, false)
			if err != nil {
				t.Errorf("parseAngle(%q) error: %v", tc.in, err)
				continue
			}
			got := angleToDeg(v, u)
			if math.Abs(got-tc.wantDeg) > 1e-6 {
				t.Errorf("parseAngle(%q) = %g deg, want %g deg", tc.in, got, tc.wantDeg)
			}
		}
	})

	t.Run("lengths", func(t *testing.T) {
		cases := []struct {
			in       string
			wantVal  float64
			wantUnit UnitKind
		}{
			{"calc(10px + 20px)", 30, UnitPx},
			{"calc(1in + 10px)", 106, UnitPx},
			{"calc(50% - 10%)", 40, UnitPct},
			{"calc(2 * 1.5em)", 3, UnitEm},
			{"calc(2 * 1rem)", 2, UnitRem},
			{"calc(10px - -5px)", 15, UnitPx},
			{"min(10px, 20px, 5px, 15px)", 5, UnitPx},
			{"max(10px, 20px, 5px, 15px)", 20, UnitPx},
			{"clamp(10px, 50px, 30px)", 30, UnitPx},
			{"calc(100 / 4)", 25, UnitNone},
		}
		for _, tc := range cases {
			v, u, err := parseLength(tc.in)
			if err != nil {
				t.Errorf("parseLength(%q) error: %v", tc.in, err)
				continue
			}
			if u != tc.wantUnit || math.Abs(v-tc.wantVal) > 1e-6 {
				t.Errorf("parseLength(%q) = (%g, %v), want (%g, %v)", tc.in, v, u, tc.wantVal, tc.wantUnit)
			}
		}
	})

	t.Run("times", func(t *testing.T) {
		cases := []struct {
			in      string
			wantSec float64
		}{
			{"calc(2 * 3.2s)", 6.4},
			{"calc(500ms + 0.5s)", 1.0},
			{"calc(-1 * 160ms)", -0.16},
			{"min(2s, 1500ms)", 1.5},
			{"max(200ms, 1s)", 1.0},
			{"clamp(0.1s, 500ms, 0.4s)", 0.4},
		}
		for _, tc := range cases {
			got, err := parseCSSTime(tc.in)
			if err != nil {
				t.Errorf("parseCSSTime(%q) error: %v", tc.in, err)
				continue
			}
			if math.Abs(got-tc.wantSec) > 1e-9 {
				t.Errorf("parseCSSTime(%q) = %g, want %g", tc.in, got, tc.wantSec)
			}
		}
	})

	t.Run("numbers_scale_opacity", func(t *testing.T) {
		if v, err := parseScaleNum("calc(1 / 2)"); err != nil || math.Abs(v-0.5) > 1e-9 {
			t.Errorf("parseScaleNum(calc(1 / 2)) = %g, %v", v, err)
		}
		if v, err := parseScaleNum("calc(50% + 25%)"); err != nil || math.Abs(v-0.75) > 1e-9 {
			t.Errorf("parseScaleNum(calc(50%% + 25%%)) = %g, %v", v, err)
		}
		if v, err := parseOpacity("clamp(0, calc(0.8 + 0.5), 1)"); err != nil || math.Abs(v-1) > 1e-9 {
			t.Errorf("parseOpacity(clamp(...)) = %g, %v", v, err)
		}
		if v, err := parseCSSNumber("calc(1turn / 90deg)"); err != nil || math.Abs(v-4) > 1e-9 {
			t.Errorf("parseCSSNumber(calc(1turn / 90deg)) = %g, %v", v, err)
		}
	})

	t.Run("invalid_and_hardening", func(t *testing.T) {
		deep := "calc(" + strings.Repeat("(", 40) + "1deg" + strings.Repeat(")", 40) + ")"
		badAngles := []string{
			"calc()",
			"calc(10deg + 5)",
			"calc(10deg * 10deg)",
			"calc(10deg / 0)",
			"calc(10px)",
			"calc(0)",
			"calc(1e308deg + 1e308deg)",
			"calc(1deg) trailing",
			"clamp(10deg, 20deg)",
			"clamp(10deg, 20deg, 30deg, 40deg)",
			"min(10deg, 10px)",
			"foo(10deg)",
			deep,
		}
		for _, in := range badAngles {
			if v, u, err := parseAngle(in, false); err == nil {
				t.Errorf("parseAngle(%q) unexpectedly succeeded: %g %v", in, v, u)
			}
		}
		badLengths := []string{
			"calc(50% + 10px)",
			"calc(10px * 2px)",
			"calc(10px / 0)",
			"calc(10deg)",
			"calc(2s)",
		}
		for _, in := range badLengths {
			if v, u, err := parseLength(in); err == nil {
				t.Errorf("parseLength(%q) unexpectedly succeeded: %g %v", in, v, u)
			}
		}
		badTimes := []string{
			"calc(1s + 10)",
			"calc(10px)",
			"calc(1s / 0)",
			"calc(0)",
		}
		for _, in := range badTimes {
			if v, err := parseCSSTime(in); err == nil {
				t.Errorf("parseCSSTime(%q) unexpectedly succeeded: %g", in, v)
			}
		}
	})
}

func TestCSSMathTransformsAndKeyframes(t *testing.T) {
	// Valid CSS transforms with calc/min/max/clamp.
	v, err := ParseValue(PropTransform, "translate(calc(100px + 15px), min(-10px, -33px)) rotate(calc(2 * -1turn)) scale(calc(0.24 * 2))", SyntaxCSS)
	if err != nil {
		t.Fatalf("ParseValue transform with calc failed: %v", err)
	}
	if len(v.Xf) != 3 {
		t.Fatalf("got %d transform fns, want 3", len(v.Xf))
	}
	assertNear(t, v.Xf[0].Args[0], 115, 1e-6, "translate x")
	assertNear(t, v.Xf[0].Args[1], -33, 1e-6, "translate y")
	assertNear(t, angleToDeg(v.Xf[1].Args[0], v.Xf[1].Units[0]), -720, 1e-6, "rotate deg")
	assertNear(t, v.Xf[2].Args[0], 0.48, 1e-6, "scale")

	// CSS transform must still reject unparenthesized whitespace-separated args.
	if _, err := ParseValue(PropTransform, "translate(10px 20px)", SyntaxCSS); err == nil {
		t.Error("expected error for space-separated CSS translate args")
	}

	// transform-origin and stroke-dasharray with calc().
	orig, err := ParseValue(PropTransformOrigin, "calc(50% - 10%) calc(20px + 5px)", SyntaxCSS)
	if err != nil {
		t.Fatalf("ParseValue transform-origin with calc failed: %v", err)
	}
	assertNear(t, orig.Origin[0].Val, 40, 1e-6, "origin x")
	if orig.Origin[0].Unit != UnitPct {
		t.Errorf("origin x unit = %v, want UnitPct", orig.Origin[0].Unit)
	}
	assertNear(t, orig.Origin[1].Val, 25, 1e-6, "origin y")

	dash, err := ParseValue(PropStrokeDasharray, "calc(10px + 5px) min(4px, 8px)", SyntaxCSS)
	if err != nil {
		t.Fatalf("ParseValue stroke-dasharray with calc failed: %v", err)
	}
	if len(dash.List) != 2 || math.Abs(dash.List[0]-15) > 1e-6 || math.Abs(dash.List[1]-4) > 1e-6 {
		t.Errorf("stroke-dasharray = %v, want [15 4]", dash.List)
	}

	// End-to-end @keyframes with inherited custom properties + calc(2 * var(--spin))
	// and calc() in animation shorthand duration/delay.
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, nil)
	upper := sc.add("g", "u", []string{"upper"}, svg, map[string]string{"style": "--delay: calc(-1 * 0.16s)"})
	file := sc.add("g", "f", []string{"file"}, upper, nil)

	css := `
	.upper { --mid: 115px, -33px; --exit: 206px, -108px; --spin: -1turn; }
	@keyframes bounce {
		0% { transform: translateX(480px); opacity: 1; }
		5% { transform: translate(0, 0) rotate(0turn) scale(1); opacity: 1; }
		8.5% { transform: translate(var(--mid)) rotate(var(--spin)) scale(.72); }
		12%, 100% { transform: translate(var(--exit)) rotate(calc(2 * var(--spin))) scale(.48); opacity: 0; }
	}
	.file { animation: bounce calc(2 * 3.2s) linear var(--delay) infinite; }
	`
	b := NewBuilder()
	b.Stylesheet(css)
	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	mask := as.AnimatedProps(file)
	if !mask.Has(PropTransform) || !mask.Has(PropOpacity) {
		t.Fatalf("expected both transform and opacity animated on file, got mask %v", mask)
	}

	baseXf := Value{Kind: ValTransformList}
	// t=0: elapsed=0.16s (2.5%, midpoint between 0% translateX(480px) and 5% translate(0,0))
	v0, ok := as.Eval(file, PropTransform, 0, baseXf, nil)
	if !ok || len(v0.Xf) < 1 {
		t.Fatalf("Eval transform at t=0 failed: ok=%v v=%+v", ok, v0)
	}
	assertNear(t, v0.Xf[0].Args[0], 240, 1e-5, "t=0 translate x")
	assertNear(t, v0.Xf[0].Args[1], 0, 1e-5, "t=0 translate y")

	// t=0.16s: elapsed=0.32s (5% impact)
	v5, _ := as.Eval(file, PropTransform, 0.16, baseXf, nil)
	assertNear(t, v5.Xf[0].Args[0], 0, 1e-5, "t=0.16 translate x")
	assertNear(t, angleToDeg(v5.Xf[1].Args[0], v5.Xf[1].Units[0]), 0, 1e-5, "t=0.16 rotate")
	assertNear(t, v5.Xf[2].Args[0], 1, 1e-5, "t=0.16 scale")

	// t=0.384s: elapsed=0.544s (8.5% mid)
	v85, _ := as.Eval(file, PropTransform, 0.384, baseXf, nil)
	assertNear(t, v85.Xf[0].Args[0], 115, 1e-5, "t=0.384 translate x")
	assertNear(t, v85.Xf[0].Args[1], -33, 1e-5, "t=0.384 translate y")
	assertNear(t, angleToDeg(v85.Xf[1].Args[0], v85.Xf[1].Units[0]), -360, 1e-4, "t=0.384 rotate")
	assertNear(t, v85.Xf[2].Args[0], 0.72, 1e-5, "t=0.384 scale")

	// t=0.496s: elapsed=0.656s (10.25%, midpoint between 8.5% and 12% -> rotate = -1.5turn = -540deg)
	vMid, _ := as.Eval(file, PropTransform, 0.496, baseXf, nil)
	assertNear(t, vMid.Xf[0].Args[0], 160.5, 1e-4, "t=0.496 translate x")
	assertNear(t, vMid.Xf[0].Args[1], -70.5, 1e-4, "t=0.496 translate y")
	assertNear(t, angleToDeg(vMid.Xf[1].Args[0], vMid.Xf[1].Units[0]), -540, 1e-3, "t=0.496 rotate")
	assertNear(t, vMid.Xf[2].Args[0], 0.60, 1e-5, "t=0.496 scale")

	// t=0.608s: elapsed=0.768s (12% exit -> rotate = -2turn = -720deg)
	v12, _ := as.Eval(file, PropTransform, 0.608, baseXf, nil)
	assertNear(t, v12.Xf[0].Args[0], 206, 1e-5, "t=0.608 translate x")
	assertNear(t, v12.Xf[0].Args[1], -108, 1e-5, "t=0.608 translate y")
	assertNear(t, angleToDeg(v12.Xf[1].Args[0], v12.Xf[1].Units[0]), -720, 1e-4, "t=0.608 rotate")
	assertNear(t, v12.Xf[2].Args[0], 0.48, 1e-5, "t=0.608 scale")
}
