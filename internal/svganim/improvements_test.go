// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import "testing"

func TestContainsVarIdentBoundary(t *testing.T) {
	if ContainsVar("myvar(--x)") {
		t.Error("myvar(--x) must not match CSS var()")
	}
	if ContainsVar("foo-var(--x)") {
		t.Error("foo-var(--x) must not match CSS var()")
	}
	if ContainsVar("_var(--x)") {
		t.Error("_var(--x) must not match CSS var()")
	}
	if !ContainsVar("var(--x)") {
		t.Error("var(--x) must match CSS var()")
	}
	if !ContainsVar("1px solid VAR(--border, red)") {
		t.Error("space-preceded VAR() must match")
	}
	if !ContainsVar("rgb(var(--r), 0, 0)") {
		t.Error("paren-preceded var() must match")
	}
	// ResolveVar must leave non-var() identifiers intact.
	if got, ok := resolveVarImpl(nil, 0, "myvar(--x)"); !ok || got != "myvar(--x)" {
		t.Errorf("resolveVarImpl(myvar(--x)) = (%q, %v), want (\"myvar(--x)\", true)", got, ok)
	}
}

func TestDasharrayPercentAndFontUnits(t *testing.T) {
	v, err := parseDasharray("10% 5% 1em 2rem")
	if err != nil {
		t.Fatalf("parseDasharray: %v", err)
	}
	if len(v.List) != 4 || len(v.ListUnits) != 4 {
		t.Fatalf("unexpected dasharray result: %+v", v)
	}
	if v.ListUnits[0] != UnitPct || v.ListUnits[1] != UnitPct || v.ListUnits[2] != UnitEm || v.ListUnits[3] != UnitRem {
		t.Fatalf("unexpected ListUnits: %+v", v.ListUnits)
	}

	b, err := parseDasharray("20% 10% 2em 2rem")
	if err != nil {
		t.Fatalf("parseDasharray b: %v", err)
	}
	ctx := &EvalCtx{Viewport: Rect{W: 100, H: 100}, FontSize: 20}
	mid := interpolateDasharray(v, b, 0.5, ctx)
	// Viewport diagonal for 100x100 is 100.
	assertNear(t, mid.List[0], 15, 1e-6, "dash pct 0")
	assertNear(t, mid.List[1], 7.5, 1e-6, "dash pct 1")
	assertNear(t, mid.List[2], 30, 1e-6, "dash em 2")
	assertNear(t, mid.List[3], 32, 1e-6, "dash rem 3")
}
