// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"math"
	"sync"
	"testing"
	"time"
)

func TestPropMaskCapacityAndNewProps(t *testing.T) {
	if PropCount > 64 {
		t.Logf("PropCount=%d spans %d uint64 words", PropCount, len(PropMask{}))
	}
	var m PropMask
	newProps := []PropID{
		PropHref, PropMarkerStart, PropMarkerMid, PropMarkerEnd, PropMarker,
		PropRefX, PropRefY, PropMarkerWidth, PropMarkerHeight,
		PropOrient, PropMarkerUnits, PropViewBox,
	}
	for _, p := range newProps {
		if m.Has(p) {
			t.Errorf("empty PropMask unexpectedly has %v", p)
		}
		m.Set(p)
		if !m.Has(p) {
			t.Errorf("PropMask missing %v after Set", p)
		}
	}
	if !m.Any() {
		t.Error("PropMask.Any() = false after setting bits")
	}
}

func TestParseValueHrefAndMarkerProps(t *testing.T) {
	// href
	v, err := ParseValue(PropHref, "  #shape-1  ", SyntaxSVGAttr)
	if err != nil || v.Kind != ValString || v.Raw != "#shape-1" || v.URL != "shape-1" {
		t.Errorf("PropHref(#shape-1) = (%+v, %v)", v, err)
	}
	vExt, err := ParseValue(PropHref, "https://example.com/a.svg", SyntaxSVGAttr)
	if err != nil || vExt.Kind != ValString || vExt.Raw != "https://example.com/a.svg" || vExt.URL != "" {
		t.Errorf("PropHref(external) = (%+v, %v)", vExt, err)
	}
	if _, err := ParseValue(PropHref, "   ", SyntaxSVGAttr); err == nil {
		t.Error("empty PropHref should fail")
	}

	// marker references
	for _, p := range []PropID{PropMarkerStart, PropMarkerMid, PropMarkerEnd, PropMarker} {
		for _, raw := range []string{"url(#arrow)", `url("#arrow")`, `url('#arrow')`, `URL( #arrow )`} {
			mv, err := ParseValue(p, raw, SyntaxCSS)
			if err != nil || mv.Kind != ValURL || mv.URL != "arrow" {
				t.Errorf("ParseValue(%v, %q) = (%+v, %v)", p, raw, mv, err)
			}
		}
		for _, kw := range []string{"none", "NONE", "inherit", "INHERIT"} {
			mv, err := ParseValue(p, kw, SyntaxCSS)
			if err != nil || mv.Kind != ValKeyword || mv.Keyword != lower(kw) {
				t.Errorf("ParseValue(%v, %q) = (%+v, %v)", p, kw, mv, err)
			}
		}
		for _, bad := range []string{"", "url()", "url(#)", "url(http://x)", "url(#a) extra", `url("#a") url("#b")`, "red"} {
			if _, err := ParseValue(p, bad, SyntaxCSS); err == nil {
				t.Errorf("ParseValue(%v, %q) expected error", p, bad)
			}
		}
	}

	// orient
	for _, kw := range []string{"auto", "AUTO", "auto-start-reverse", "AUTO-START-REVERSE"} {
		ov, err := ParseValue(PropOrient, kw, SyntaxSVGAttr)
		if err != nil || ov.Kind != ValKeyword || ov.Keyword != lower(kw) {
			t.Errorf("PropOrient(%q) = (%+v, %v)", kw, ov, err)
		}
		if ov.AngleDeg() != 0 || ov.AngleRad() != 0 {
			t.Errorf("keyword orient AngleDeg/Rad should be 0, got %v/%v", ov.AngleDeg(), ov.AngleRad())
		}
	}
	angleCases := []struct {
		raw string
		deg float64
	}{
		{"0", 0},
		{"45", 45},
		{"-90deg", -90},
		{"100grad", 90},
		{"0.5turn", 180},
		{"3.141592653589793rad", 180},
	}
	for _, tc := range angleCases {
		ov, err := ParseValue(PropOrient, tc.raw, SyntaxSVGAttr)
		if err != nil || ov.Kind != ValAngle {
			t.Fatalf("PropOrient(%q) = (%+v, %v)", tc.raw, ov, err)
		}
		assertNear(t, ov.AngleDeg(), tc.deg, 1e-6, "orient deg "+tc.raw)
		assertNear(t, ov.AngleRad(), tc.deg*math.Pi/180, 1e-6, "orient rad "+tc.raw)
	}
	for _, bad := range []string{"", "auto-reverse", "45px", "NaN", "Inf"} {
		if _, err := ParseValue(PropOrient, bad, SyntaxSVGAttr); err == nil {
			t.Errorf("PropOrient(%q) expected error", bad)
		}
	}

	// markerUnits
	mu1, err := ParseValue(PropMarkerUnits, "strokeWidth", SyntaxSVGAttr)
	if err != nil || mu1.Kind != ValKeyword || mu1.Keyword != "strokeWidth" {
		t.Errorf("markerUnits strokeWidth: (%+v, %v)", mu1, err)
	}
	mu2, err := ParseValue(PropMarkerUnits, "userspaceonuse", SyntaxSVGAttr)
	if err != nil || mu2.Kind != ValKeyword || mu2.Keyword != "userSpaceOnUse" {
		t.Errorf("markerUnits userSpaceOnUse: (%+v, %v)", mu2, err)
	}
	if _, err := ParseValue(PropMarkerUnits, "objectBoundingBox", SyntaxSVGAttr); err == nil {
		t.Error("invalid markerUnits should fail")
	}

	// viewBox
	vb, err := ParseValue(PropViewBox, "-5.5, -2.5 20 10", SyntaxSVGAttr)
	if err != nil || vb.Kind != ValRect || vb.Rect != (Rect{-5.5, -2.5, 20, 10}) {
		t.Errorf("viewBox = (%+v, %v)", vb, err)
	}
	for _, bad := range []string{"", "none", "0 0 10", "0 0 10 10 10", "0 0 10px 10px", "0 0 NaN 10", "0 0 Inf 10"} {
		if _, err := ParseValue(PropViewBox, bad, SyntaxSVGAttr); err == nil {
			t.Errorf("viewBox(%q) expected error", bad)
		}
	}
}

func lower(s string) string {
	b := make([]byte, len(s))
	for i := range len(s) {
		b[i] = asciiLowerByte(s[i])
	}
	return string(b)
}

func TestSMILHrefAnimation(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, nil)
	u1 := sc.add("use", "u1", nil, svg, map[string]string{"href": "#a"})
	u2 := sc.add("use", "u2", nil, svg, map[string]string{"xlink:href": "#a"})
	u3 := sc.add("use", "u3", nil, svg, map[string]string{"href": "#orig"})

	b := NewBuilder()
	// 1. <animate attributeName="href" values="#a;#b;#c" dur="3s" fill="freeze"/>
	b.SMILElement(smilStart("animate",
		"attributeName", "href", "values", "#a; #b; #c",
		"dur", "3s", "fill", "freeze",
	), u1, false)
	// 2. <set attributeName="xlink:href" to="#b" begin="1s" dur="2s"/>
	b.SMILElement(smilStart("set",
		"attributeName", "xlink:href", "to", "#b",
		"begin", "1s", "dur", "2s",
	), u2, false)
	// 3. External target via href preferred over xlink:href, animating xlink:href with to-animation
	b.SMILElement(smilStart("animate",
		"xlink:href", "#u1", "href", "#u3",
		"attributeName", "xlink:href", "to", "#target",
		"dur", "2s", "fill", "freeze",
	), svg, false)

	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !as.Animated() {
		t.Fatal("expected Animated() == true")
	}
	for _, e := range []ElemID{u1, u2, u3} {
		if !as.AnimatedProps(e).Has(PropHref) {
			t.Errorf("elem %v missing PropHref in AnimatedProps", e)
		}
	}

	tl := as.Timeline()
	if tl.Infinite || tl.End != 3*time.Second || tl.Span != 3*time.Second {
		t.Errorf("unexpected Timeline: %+v", tl)
	}

	baseA := Value{Kind: ValString, Raw: "#a", URL: "a"}
	// u1: [0,1)->#a, [1,2)->#b, [2,3]->#c, frozen at #c
	for _, tc := range []struct {
		ts   float64
		want string
		id   string
	}{
		{0.5, "#a", "a"},
		{1.5, "#b", "b"},
		{2.5, "#c", "c"},
		{5.0, "#c", "c"},
	} {
		v, ok := as.Eval(u1, PropHref, tc.ts, baseA, nil)
		if !ok || v.Kind != ValString || v.Raw != tc.want || v.URL != tc.id {
			t.Errorf("u1 href at %.1f: got (%+v, %v), want (%s, %s)", tc.ts, v, ok, tc.want, tc.id)
		}
	}

	// u2: <set> active only on [1, 3)
	if _, ok := as.Eval(u2, PropHref, 0.5, baseA, nil); ok {
		t.Error("u2 <set> should be inactive at 0.5")
	}
	if v, ok := as.Eval(u2, PropHref, 1.5, baseA, nil); !ok || v.Raw != "#b" || v.URL != "b" {
		t.Errorf("u2 <set> at 1.5: got (%+v, %v)", v, ok)
	}
	if _, ok := as.Eval(u2, PropHref, 3.5, baseA, nil); ok {
		t.Error("u2 <set> should revert after 3.0")
	}

	// u3: to-animation on discrete PropHref switches at 50% (t=1.0)
	baseOrig := Value{Kind: ValString, Raw: "#orig", URL: "orig"}
	if v, ok := as.Eval(u3, PropHref, 0.5, baseOrig, nil); !ok || v.Raw != "#orig" {
		t.Errorf("u3 to-anim at 0.5: got (%+v, %v), want #orig", v, ok)
	}
	if v, ok := as.Eval(u3, PropHref, 1.5, baseOrig, nil); !ok || v.Raw != "#target" || v.URL != "target" {
		t.Errorf("u3 to-anim at 1.5: got (%+v, %v), want #target", v, ok)
	}

	// NextChange across the discrete timeline: 0.5 -> 1.0, 1.5 -> 2.0, 2.5 -> 3.0 (u2 reverts), 3.0 -> false.
	for _, tc := range []struct {
		t, want float64
		ok      bool
	}{
		{0.5, 1.0, true},
		{1.5, 2.0, true},
		{2.5, 3.0, true},
		{3.0, 0.0, false},
	} {
		nt, ok := as.NextChange(tc.t)
		if ok != tc.ok || (ok && !approx(nt, tc.want, 1e-6)) {
			t.Errorf("href NextChange(%.1f) = (%.4f, %v), want (%.4f, %v)", tc.t, nt, ok, tc.want, tc.ok)
		}
	}
}

func TestMarkerRefAnimationsSMILAndCSS(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, nil)
	pSMIL := sc.add("path", "p1", nil, svg, nil)
	pCSS := sc.add("path", "p2", []string{"mk"}, svg, nil)

	b := NewBuilder()
	// SMIL marker shorthand with id for syncbase + later marker-end override
	b.SMILElement(smilStart("animate",
		"id", "msh", "attributeName", "marker",
		"values", "url(#m1); url(#m2)", "dur", "2s", "fill", "freeze",
	), pSMIL, false)
	b.SMILElement(smilStart("set",
		"attributeName", "marker-end", "to", "url(#endOverride)",
		"begin", "0.5s", "dur", "1s",
	), pSMIL, false)
	// Syncbase chained after shorthand finishes: verifies no duplicate intervals on msh!
	b.SMILElement(smilStart("set",
		"attributeName", "marker-start", "to", "none",
		"begin", "msh.end", "dur", "1s", "fill", "freeze",
	), pSMIL, false)

	// CSS @keyframes animating marker shorthand + marker-end override in same stop
	b.Stylesheet(`
		@keyframes mkAnim {
			0% { marker: url(#c1); marker-end: url(#cEnd1); }
			100% { marker: url(#c2); }
		}
		.mk { animation: mkAnim 2s linear 0s 1 forwards; }
	`)

	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}

	maskS := as.AnimatedProps(pSMIL)
	for _, p := range []PropID{PropMarkerStart, PropMarkerMid, PropMarkerEnd} {
		if !maskS.Has(p) {
			t.Errorf("pSMIL missing %v in AnimatedProps", p)
		}
	}

	baseNone := Value{Kind: ValKeyword, Keyword: "none"}
	// pSMIL at t=0.25: all three = m1
	for _, p := range []PropID{PropMarkerStart, PropMarkerMid, PropMarkerEnd} {
		v, ok := as.Eval(pSMIL, p, 0.25, baseNone, nil)
		if !ok || v.Kind != ValURL || v.URL != "m1" {
			t.Errorf("pSMIL %v at 0.25: got (%+v, %v), want url(#m1)", p, v, ok)
		}
	}
	// pSMIL at t=1.25: start=m2, mid=m2, end=endOverride (later begin wins in SMIL sandwich!)
	vStart, _ := as.Eval(pSMIL, PropMarkerStart, 1.25, baseNone, nil)
	vMid, _ := as.Eval(pSMIL, PropMarkerMid, 1.25, baseNone, nil)
	vEnd, _ := as.Eval(pSMIL, PropMarkerEnd, 1.25, baseNone, nil)
	if vStart.URL != "m2" || vMid.URL != "m2" || vEnd.URL != "endOverride" {
		t.Errorf("pSMIL at 1.25: start=%+v mid=%+v end=%+v", vStart, vMid, vEnd)
	}
	// pSMIL at t=2.5 (after msh.end=2.0): start=none (via syncbase), mid=m2, end=m2 (override removed at 1.5!)
	vStart, _ = as.Eval(pSMIL, PropMarkerStart, 2.5, baseNone, nil)
	vMid, _ = as.Eval(pSMIL, PropMarkerMid, 2.5, baseNone, nil)
	vEnd, _ = as.Eval(pSMIL, PropMarkerEnd, 2.5, baseNone, nil)
	if vStart.Kind != ValKeyword || vStart.Keyword != "none" || vMid.URL != "m2" || vEnd.URL != "m2" {
		t.Errorf("pSMIL at 2.5: start=%+v mid=%+v end=%+v", vStart, vMid, vEnd)
	}

	// pCSS at t=0.4 (< 50%): start=c1, mid=c1, end=cEnd1
	cStart, _ := as.Eval(pCSS, PropMarkerStart, 0.4, baseNone, nil)
	cMid, _ := as.Eval(pCSS, PropMarkerMid, 0.4, baseNone, nil)
	cEnd, _ := as.Eval(pCSS, PropMarkerEnd, 0.4, baseNone, nil)
	if cStart.URL != "c1" || cMid.URL != "c1" || cEnd.URL != "cEnd1" {
		t.Errorf("pCSS at 0.4: start=%+v mid=%+v end=%+v", cStart, cMid, cEnd)
	}
	// pCSS at t=1.2 (>= 50%): all three = c2
	for _, p := range []PropID{PropMarkerStart, PropMarkerMid, PropMarkerEnd} {
		v, ok := as.Eval(pCSS, p, 1.2, baseNone, nil)
		if !ok || v.Kind != ValURL || v.URL != "c2" {
			t.Errorf("pCSS %v at 1.2: got (%+v, %v), want url(#c2)", p, v, ok)
		}
	}

	// Timeline & NextChange (all tracks are discrete!)
	tl := as.Timeline()
	if tl.Infinite || tl.End != 3*time.Second {
		t.Errorf("marker ref Timeline = %+v, want End=3s", tl)
	}
	if nt, ok := as.NextChange(0.2); !ok || !approx(nt, 0.5, 1e-6) {
		t.Errorf("NextChange(0.2) = (%v, %v), want (0.5, true)", nt, ok)
	}
	if nt, ok := as.NextChange(0.5); !ok || !approx(nt, 1.0, 1e-6) {
		t.Errorf("NextChange(0.5) = (%v, %v), want (1.0, true)", nt, ok)
	}
	if nt, ok := as.NextChange(1.0); !ok || !approx(nt, 1.5, 1e-6) {
		t.Errorf("NextChange(1.0) = (%v, %v), want (1.5, true)", nt, ok)
	}
	if nt, ok := as.NextChange(1.5); !ok || !approx(nt, 2.0, 1e-6) {
		t.Errorf("NextChange(1.5) = (%v, %v), want (2.0, true)", nt, ok)
	}
}

func TestMarkerPlacementAndViewportAnimations(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, nil)
	defs := sc.add("defs", "", nil, svg, nil)
	mk := sc.add("marker", "arrow", nil, defs, nil)

	b := NewBuilder()
	// 1. refX: negative to positive with mixed units (px -> %)
	b.SMILElement(smilStart("animate",
		"attributeName", "refX", "from", "-10px", "to", "50%",
		"dur", "2s", "fill", "freeze",
	), mk, true)
	// 2. refY: from+by with accumulate=sum
	b.SMILElement(smilStart("animate",
		"attributeName", "refY", "from", "2", "by", "4",
		"dur", "1s", "repeatCount", "2", "accumulate", "sum", "fill", "freeze",
	), mk, true)
	// 3. markerWidth: shrinking past 0 via negative `by` is clamped to 0!
	b.SMILElement(smilStart("animate",
		"attributeName", "markerWidth", "by", "-10",
		"dur", "2s", "fill", "freeze",
	), mk, true)
	// 4. markerHeight: spline easing 4 -> 12
	b.SMILElement(smilStart("animate",
		"attributeName", "markerHeight", "values", "4; 12",
		"calcMode", "spline", "keySplines", "0.42 0 0.58 1",
		"dur", "2s", "fill", "freeze",
	), mk, true)
	// 5. markerUnits: discrete strokeWidth -> userSpaceOnUse
	b.SMILElement(smilStart("animate",
		"attributeName", "markerUnits", "values", "strokeWidth; userSpaceOnUse",
		"dur", "2s", "fill", "freeze",
	), mk, true)
	// 6. viewBox: 4-number rect interpolation with from+by (including negative dw/dh) + clamping test
	b.SMILElement(smilStart("animate",
		"attributeName", "viewBox", "from", "0 0 20 40", "by", "-10 -20 -10 -20",
		"dur", "2s", "fill", "freeze",
	), mk, true)

	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !as.Animated() {
		t.Fatal("expected Animated() == true for <marker> animations inside <defs>")
	}
	mask := as.AnimatedProps(mk)
	for _, p := range []PropID{PropRefX, PropRefY, PropMarkerWidth, PropMarkerHeight, PropMarkerUnits, PropViewBox} {
		if !mask.Has(p) {
			t.Errorf("marker missing %v in AnimatedProps", p)
		}
	}

	ctx := &EvalCtx{Viewport: Rect{0, 0, 200, 100}}

	// refX at t=1.0: -10px -> 50% of 200 (100) => midpoint = 45
	vRefX, ok := as.Eval(mk, PropRefX, 1.0, Value{Kind: ValLength, Num: 0}, ctx)
	if !ok {
		t.Fatal("refX inactive")
	}
	assertNear(t, vRefX.Num, 45, 1e-5, "refX mixed px/% midpoint")
	// Negative refX at t=0.0 preserved (NOT clamped!)
	vRefX0, _ := as.Eval(mk, PropRefX, 0.0, Value{Kind: ValLength, Num: 0}, ctx)
	assertNear(t, vRefX0.Num, -10, 1e-5, "refX negative preserved")

	// refY at t=1.5 (iter 1, p=0.5): from=2, to=6 -> iter0=[2..6], iter1=[8..12] -> mid=10
	vRefY, _ := as.Eval(mk, PropRefY, 1.5, Value{Kind: ValLength, Num: 0}, ctx)
	assertNear(t, vRefY.Num, 10, 1e-5, "refY from+by accumulate")

	// markerWidth at t=1.5 (base 3 + by -7.5 = -4.5): clamped to 0!
	vMW, _ := as.Eval(mk, PropMarkerWidth, 1.5, Value{Kind: ValLength, Num: 3}, ctx)
	if vMW.Num != 0 {
		t.Errorf("markerWidth negative value not clamped to 0: got %v", vMW.Num)
	}
	// markerWidth at t=0.4 (base 3 + by -2.0 = 1.0): positive preserved!
	vMWPos, _ := as.Eval(mk, PropMarkerWidth, 0.4, Value{Kind: ValLength, Num: 3}, ctx)
	assertNear(t, vMWPos.Num, 1.0, 1e-5, "markerWidth positive")

	// markerHeight at t=1.0 (symmetric ease-in-out midpoint): 8
	vMH, _ := as.Eval(mk, PropMarkerHeight, 1.0, Value{Kind: ValLength, Num: 3}, ctx)
	assertNear(t, vMH.Num, 8, 1e-4, "markerHeight spline midpoint")

	// markerUnits: [0,1) -> strokeWidth, [1,2] -> userSpaceOnUse
	vMU0, _ := as.Eval(mk, PropMarkerUnits, 0.5, Value{Kind: ValKeyword, Keyword: "strokeWidth"}, ctx)
	vMU1, _ := as.Eval(mk, PropMarkerUnits, 1.5, Value{Kind: ValKeyword, Keyword: "strokeWidth"}, ctx)
	if vMU0.Keyword != "strokeWidth" || vMU1.Keyword != "userSpaceOnUse" {
		t.Errorf("markerUnits: t=0.5:%+v t=1.5:%+v", vMU0, vMU1)
	}

	// viewBox: from=(0,0,20,40), to=(-10,-20,10,20) => at t=1.0: (-5,-10,15,30)
	vVB, ok := as.Eval(mk, PropViewBox, 1.0, Value{Kind: ValRect, Rect: Rect{0, 0, 10, 10}}, ctx)
	if !ok || vVB.Kind != ValRect {
		t.Fatalf("viewBox at 1.0: got (%+v, %v)", vVB, ok)
	}
	assertNear(t, vVB.Rect.X, -5, 1e-5, "viewBox.X")
	assertNear(t, vVB.Rect.Y, -10, 1e-5, "viewBox.Y")
	assertNear(t, vVB.Rect.W, 15, 1e-5, "viewBox.W")
	assertNear(t, vVB.Rect.H, 30, 1e-5, "viewBox.H")

	// Zero allocs per Eval for viewBox (ValRect is inline value type!)
	baseVB := Value{Kind: ValRect, Rect: Rect{0, 0, 10, 10}}
	allocs := testing.AllocsPerRun(50, func() {
		_, _ = as.Eval(mk, PropViewBox, 1.0, baseVB, ctx)
	})
	if allocs > 0 {
		t.Errorf("PropViewBox Eval allocated %.1f times/run, want 0", allocs)
	}
}

func TestOrientContinuousAndDiscreteInterpolation(t *testing.T) {
	sc := &fakeScene{}
	mkCont := sc.add("marker", "mCont", nil, -1, nil)
	mkMixed := sc.add("marker", "mMixed", nil, -1, nil)
	mkToAuto := sc.add("marker", "mToAuto", nil, -1, nil)
	mkAcc := sc.add("marker", "mAcc", nil, -1, nil)

	// 1. Continuous mixed-unit angles: 0deg -> 0.5turn (=180deg)
	bCont := NewBuilder()
	bCont.SMILElement(smilStart("animate",
		"attributeName", "orient", "from", "0deg", "to", "0.5turn",
		"begin", "1s", "dur", "2s", "fill", "freeze",
	), mkCont, true)
	asCont, _, diags := bCont.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("bCont diags: %v", diags)
	}
	// Before begin: NextChange(0.5) == 1.0
	if nt, ok := asCont.NextChange(0.5); !ok || !approx(nt, 1.0, 1e-6) {
		t.Errorf("orient cont before begin: (%v, %v), want (1.0, true)", nt, ok)
	}
	// During continuous angle-to-angle: NextChange(1.5) == (0, false)
	if nt, ok := asCont.NextChange(1.5); ok || nt != 0 {
		t.Errorf("orient cont active: (%v, %v), want (0, false)", nt, ok)
	}
	// Midpoint t=2.0 -> 90deg
	vMid, ok := asCont.Eval(mkCont, PropOrient, 2.0, Value{Kind: ValAngle, Num: 0, Unit: UnitDeg}, nil)
	if !ok || vMid.Kind != ValAngle {
		t.Fatalf("orient cont mid: (%+v, %v)", vMid, ok)
	}
	assertNear(t, vMid.AngleDeg(), 90, 1e-5, "orient 0deg->0.5turn midpoint")

	// 2. Mixed discrete+continuous segments: values="auto; 0deg; 90deg" dur="4s"
	//    Segment 0 [0, 2): auto -> 0deg (discrete flip at t=1.0)
	//    Segment 1 [2, 4): 0deg -> 90deg (continuous!)
	bMixed := NewBuilder()
	bMixed.SMILElement(smilStart("animate",
		"attributeName", "orient", "values", "auto; 0deg; 90deg",
		"dur", "4s", "fill", "freeze",
	), mkMixed, true)
	asMixed, _, diags := bMixed.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("bMixed diags: %v", diags)
	}
	v0, _ := asMixed.Eval(mkMixed, PropOrient, 0.5, Value{Kind: ValAngle, Num: 0, Unit: UnitDeg}, nil)
	if v0.Kind != ValKeyword || v0.Keyword != "auto" {
		t.Errorf("mixed orient at 0.5: got %+v, want auto", v0)
	}
	if nt, ok := asMixed.NextChange(0.5); !ok || !approx(nt, 1.0, 1e-6) {
		t.Errorf("mixed orient NextChange(0.5) = (%v, %v), want (1.0, true)", nt, ok)
	}
	v1, _ := asMixed.Eval(mkMixed, PropOrient, 1.5, Value{Kind: ValAngle, Num: 0, Unit: UnitDeg}, nil)
	if v1.Kind != ValAngle || !approx(v1.AngleDeg(), 0, 1e-5) {
		t.Errorf("mixed orient at 1.5: got %+v, want 0deg", v1)
	}
	if nt, ok := asMixed.NextChange(1.5); !ok || !approx(nt, 2.0, 1e-6) {
		t.Errorf("mixed orient NextChange(1.5) = (%v, %v), want (2.0, true)", nt, ok)
	}
	// Now in continuous angle->angle segment [2, 4): NextChange returns (0, false), value at t=3.0 is 45deg!
	if nt, ok := asMixed.NextChange(2.5); ok || nt != 0 {
		t.Errorf("mixed orient continuous segment NextChange(2.5) = (%v, %v), want (0, false)", nt, ok)
	}
	v3, _ := asMixed.Eval(mkMixed, PropOrient, 3.0, Value{Kind: ValAngle, Num: 0, Unit: UnitDeg}, nil)
	if v3.Kind != ValAngle {
		t.Fatalf("mixed orient at 3.0: got %+v, want ValAngle", v3)
	}
	assertNear(t, v3.AngleDeg(), 45, 1e-5, "mixed orient continuous segment midpoint")

	// 3. formTo with to="auto-start-reverse": discrete flip at 50% and discrete NextChange
	bToAuto := NewBuilder()
	bToAuto.SMILElement(smilStart("animate",
		"attributeName", "orient", "to", "auto-start-reverse",
		"dur", "2s", "fill", "freeze",
	), mkToAuto, true)
	asToAuto, _, _ := bToAuto.Compile(sc)
	base30 := Value{Kind: ValAngle, Num: 30, Unit: UnitDeg}
	if nt, ok := asToAuto.NextChange(0.4); !ok || !approx(nt, 1.0, 1e-6) {
		t.Errorf("orient to=auto-start-reverse NextChange(0.4) = (%v, %v), want (1.0, true)", nt, ok)
	}
	vt0, _ := asToAuto.Eval(mkToAuto, PropOrient, 0.4, base30, nil)
	vt1, _ := asToAuto.Eval(mkToAuto, PropOrient, 1.4, base30, nil)
	if vt0.Kind != ValAngle || !approx(vt0.AngleDeg(), 30, 1e-5) {
		t.Errorf("orient to=auto-start-reverse at 0.4: got %+v, want 30deg", vt0)
	}
	if vt1.Kind != ValKeyword || vt1.Keyword != "auto-start-reverse" {
		t.Errorf("orient to=auto-start-reverse at 1.4: got %+v, want auto-start-reverse", vt1)
	}

	// 4. Angle additive + accumulate: by=90deg, repeatCount=2, accumulate=sum on base=15deg
	bAcc := NewBuilder()
	bAcc.SMILElement(smilStart("animate",
		"attributeName", "orient", "by", "90deg",
		"dur", "1s", "repeatCount", "2", "accumulate", "sum", "fill", "freeze",
	), mkAcc, true)
	asAcc, _, _ := bAcc.Compile(sc)
	// At t=1.5 (iter 1, p=0.5): track val = 45 + 1*90 = 135, + base 15 = 150deg
	vAcc, ok := asAcc.Eval(mkAcc, PropOrient, 1.5, Value{Kind: ValAngle, Num: 15, Unit: UnitDeg}, nil)
	if !ok || vAcc.Kind != ValAngle {
		t.Fatalf("orient by+accumulate: (%+v, %v)", vAcc, ok)
	}
	assertNear(t, vAcc.AngleDeg(), 150, 1e-5, "orient by+accumulate")
}

func TestViewBoxNegativeDimensionsClampedAndByAccumulate(t *testing.T) {
	sc := &fakeScene{}
	mk := sc.add("marker", "m", nil, -1, nil)

	b := NewBuilder()
	// Shrink width/height past 0: base (0,0,10,10) + by (0,0,-20,-20) -> at t=1.0, W=-10, H=-10 -> clamped to 0, 0!
	b.SMILElement(smilStart("animate",
		"attributeName", "viewBox", "by", "-5 -5 -20 -20",
		"dur", "1s", "fill", "freeze",
	), mk, true)
	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	v, ok := as.Eval(mk, PropViewBox, 1.0, Value{Kind: ValRect, Rect: Rect{0, 0, 10, 10}}, nil)
	if !ok || v.Kind != ValRect {
		t.Fatalf("viewBox clamped eval: (%+v, %v)", v, ok)
	}
	assertNear(t, v.Rect.X, -5, 1e-5, "viewBox negative X preserved")
	assertNear(t, v.Rect.Y, -5, 1e-5, "viewBox negative Y preserved")
	assertNear(t, v.Rect.W, 0, 1e-5, "viewBox negative W clamped to 0")
	assertNear(t, v.Rect.H, 0, 1e-5, "viewBox negative H clamped to 0")
}

func TestConcurrentAttrCascadeAndNewAnimProps(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, nil)
	mk := sc.add("marker", "mk", nil, svg, map[string]string{"orient": "0deg"})
	u := sc.add("use", "u", nil, svg, map[string]string{"href": "#a", "data-kind": "icon"})
	p := sc.add("path", "p", nil, svg, map[string]string{"data-edge": "directed"})

	b := NewBuilder()
	b.Stylesheet(`
		@keyframes mka { from { marker: url(#mk); } to { marker: none; } }
		path[data-edge="directed"] { animation: mka 2s linear infinite; }
		use[href^="#"] { opacity: 0.8; }
	`)
	b.SMILElement(smilStart("animate", "attributeName", "href", "values", "#a;#b", "dur", "2s", "repeatCount", "indefinite"), u, false)
	b.SMILElement(smilStart("animate", "attributeName", "orient", "values", "auto; 0deg; 180deg", "dur", "3s", "repeatCount", "indefinite"), mk, true)
	b.SMILElement(smilStart("animate", "attributeName", "viewBox", "from", "0 0 10 10", "to", "0 0 20 20", "dur", "2s", "repeatCount", "indefinite"), mk, true)

	as, sheet, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 100 {
				ts := float64(id*100+i) * 0.013
				as.Eval(u, PropHref, ts, Value{Kind: ValString, Raw: "#a", URL: "a"}, nil)
				as.Eval(p, PropMarkerEnd, ts, Value{Kind: ValKeyword, Keyword: "none"}, nil)
				as.Eval(mk, PropOrient, ts, Value{Kind: ValAngle, Num: 0, Unit: UnitDeg}, nil)
				as.Eval(mk, PropViewBox, ts, Value{Kind: ValRect, Rect: Rect{0, 0, 10, 10}}, nil)
				as.NextChange(ts)
				as.Timeline()
				sheet.DeclsFor(sc, u)
				sheet.DeclsFor(sc, p)
			}
		}(g)
	}
	wg.Wait()
}
