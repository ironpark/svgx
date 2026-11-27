// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCSSAttrSelectorOperators(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, map[string]string{"viewBox": "0 0 100 100"})
	r1 := sc.add("rect", "r1", []string{"box"}, svg, map[string]string{
		"fill":       "#f00",
		"data-empty": "",
		"data-words": "alpha\tbeta\ngamma\fdelta\r epsilon",
		"data-nbsp":  "foo\u00a0bar",
		"lang":       "en-US",
		"data-lang":  "en",
		"data-sub":   "hello-world-svg",
		"data-dash":  "-leading",
	})
	r2 := sc.add("rect", "r2", nil, svg, map[string]string{
		"fill":       "#F00",
		"lang":       "english",
		"data-words": "only",
		"data-sub":   "OTHER",
	})
	r3 := sc.add("circle", "r3", nil, svg, nil)

	css := `
	[fill] { p-exists: 1; }
	[data-empty] { p-empty-exists: 1; }
	[data-empty=""] { p-empty-exact: 1; }
	[data-empty~=""] { p-empty-word: 1; }
	[data-empty^=""] { p-empty-prefix: 1; }
	[data-empty$=""] { p-empty-suffix: 1; }
	[data-empty*=""] { p-empty-sub: 1; }
	[data-empty|=""] { p-empty-dash: 1; }
	[data-dash|=""] { p-leading-dash: 1; }
	[fill="#f00"] { p-exact: 1; }
	[fill="#f00" i] { p-exact-i: 1; }
	[fill="#f00" I] { p-exact-upper-i: 1; }
	[fill="#f00" s] { p-exact-s: 1; }
	[fill="#f00" S] { p-exact-upper-s: 1; }
	[data-words~="beta"] { p-word-beta: 1; }
	[data-words~="delta"] { p-word-delta: 1; }
	[data-words~="epsilon"] { p-word-eps: 1; }
	[data-words~="alpha beta"] { p-word-space: 1; }
	[data-words~="BETA" i] { p-word-i: 1; }
	[data-nbsp~="foo"] { p-nbsp-split: 1; }
	[lang|="en"] { p-dash-en: 1; }
	[data-lang|="en"] { p-dash-exact: 1; }
	[lang|="EN" i] { p-dash-i: 1; }
	[data-sub^="hello"] { p-prefix: 1; }
	[data-sub^="HELLO" i] { p-prefix-i: 1; }
	[data-sub$="svg"] { p-suffix: 1; }
	[data-sub$="SVG" i] { p-suffix-i: 1; }
	[data-sub*="world"] { p-sub: 1; }
	[data-sub*="WORLD" i] { p-sub-i: 1; }
	[data-sub*="other" i] { p-sub-other-i: 1; }
	[data-sub=OTHER] { p-unquoted: 1; }
	[data-sub=other i] { p-unquoted-i: 1; }
	[viewBox] { p-vb-case: 1; }
	[viewbox] { p-vb-lower: 1; }
	`

	b := NewBuilder()
	b.Stylesheet(css)
	_, sheet, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}

	declSet := func(e ElemID) map[string]bool {
		m := make(map[string]bool)
		for _, d := range sheet.DeclsFor(sc, e) {
			m[d.Name] = true
		}
		return m
	}

	got1 := declSet(r1)
	for _, want := range []string{
		"p-exists", "p-empty-exists", "p-empty-exact", "p-empty-dash", "p-leading-dash",
		"p-exact", "p-exact-i", "p-exact-upper-i", "p-exact-s", "p-exact-upper-s",
		"p-word-beta", "p-word-delta", "p-word-eps", "p-word-i",
		"p-dash-en", "p-dash-exact", "p-dash-i",
		"p-prefix", "p-prefix-i", "p-suffix", "p-suffix-i", "p-sub", "p-sub-i",
	} {
		if !got1[want] {
			t.Errorf("r1 missing expected decl %q (got=%v)", want, got1)
		}
	}
	for _, forbid := range []string{
		"p-empty-word", "p-empty-prefix", "p-empty-suffix", "p-empty-sub",
		"p-word-space", "p-nbsp-split", "p-sub-other-i", "p-unquoted", "p-unquoted-i",
	} {
		if got1[forbid] {
			t.Errorf("r1 unexpectedly matched %q", forbid)
		}
	}

	got2 := declSet(r2)
	for _, want := range []string{"p-exists", "p-exact-i", "p-exact-upper-i", "p-sub-other-i", "p-unquoted", "p-unquoted-i"} {
		if !got2[want] {
			t.Errorf("r2 missing expected decl %q (got=%v)", want, got2)
		}
	}
	for _, forbid := range []string{"p-exact", "p-exact-s", "p-exact-upper-s", "p-dash-en", "p-dash-i", "p-empty-exact"} {
		if got2[forbid] {
			t.Errorf("r2 unexpectedly matched %q", forbid)
		}
	}

	if got3 := declSet(r3); len(got3) != 0 {
		t.Errorf("r3 (no attrs) unexpectedly matched %v", got3)
	}

	gotSVG := declSet(svg)
	if !gotSVG["p-vb-case"] || gotSVG["p-vb-lower"] {
		t.Errorf("viewBox attribute name must be case-sensitive in SVG, got=%v", gotSVG)
	}
}

func TestCSSAttrSelectorASCIICaseFoldingOnly(t *testing.T) {
	sc := &fakeScene{}
	// U+212A is Kelvin sign 'K': strings.EqualFold folds it to 'k', but CSS ASCII i-flag MUST NOT!
	e := sc.add("rect", "", nil, -1, map[string]string{
		"data-k": "\u212a",
	})
	b := NewBuilder()
	b.Stylesheet(`
		[data-k="k" i] { fill: red; }
		[data-k*="k" i] { stroke: red; }
		[data-k="\212a" i] { opacity: 0.5; }
	`)
	_, sheet, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	decls := sheet.DeclsFor(sc, e)
	if len(decls) != 1 || decls[0].Name != "opacity" {
		t.Errorf("ASCII case folding should not fold Kelvin sign U+212A to 'k'; got %+v", decls)
	}
}

func TestCSSAttrSelectorEscapesQuotesAndNamespaces(t *testing.T) {
	sc := &fakeScene{}
	e1 := sc.add("rect", "id.1", []string{"foo:bar"}, -1, map[string]string{
		"fill":       "#f00",
		"data-quote": `a"b'c\d`,
		"data-spec":  "a]b>c,d{e}f:g+h~i",
		"data-num":   "123",
		"data-cont":  "line1line2",
		"data-crlf":  "ab/*not-comment*/",
		"data-hex":   "hello world",
		"data-badcp": "\uFFFD",
		"href":       "#shapeA",
	})
	e2 := sc.add("use", "", nil, -1, map[string]string{
		"xlink:href": "#shapeB",
	})

	css := `
	[ data-quote = "a\"b'c\\d" ] { p-dq: 1; }
	[data-quote='a"b\'c\\d'] { p-sq: 1; }
	[data-spec="a]b>c,d{e}f:g+h~i"] { p-spec: 1; }
	[fill=\#f00] { p-esc-unq: 1; }
	[data-num=\31 23] { p-esc-hex-ident: 1; }
	[data-cont="line1\
line2"] { p-line-cont: 1; }
	[data-crlf="a\` + "\r\n" + `b/*not-comment*/"] { content: "x\` + "\r\n" + `}"; p-crlf-cont: 1; }
	[data-hex="hello\20 world"] { p-hex-space: 1; }
	[data-badcp="\0"] { p-null-fffd: 1; }
	[data-badcp="\110000"] { p-overflow-fffd: 1; }
	[\66 ill="#f00"] { p-esc-attrname: 1; }
	r\65 ct.foo\:bar#id\.1[data-num="123"] { p-esc-compound: 1; }
	[xlink\:href="#shapeA"] { p-xlink-to-href: 1; }
	[xlink|href="#shapeA"] { p-xlink-ns-to-href: 1; }
	[*|href="#shapeA"] { p-any-ns: 1; }
	[|href="#shapeA"] { p-empty-ns: 1; }
	[href="#shapeB"] { p-href-to-xlink: 1; }
	[*|href="#shapeB"] { p-any-ns-xlink: 1; }
	[id="id.1"] { p-id-fallback: 1; }
	[class~="foo:bar"] { p-class-fallback: 1; }
	[data-spec="a]b>c,d{e}f:g+h~i"i] { p-no-space-flag: 1; }
	`

	b := NewBuilder()
	b.Stylesheet(css)
	_, sheet, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}

	got1 := make(map[string]bool)
	for _, d := range sheet.DeclsFor(sc, e1) {
		got1[d.Name] = true
	}
	for _, want := range []string{
		"p-dq", "p-sq", "p-spec", "p-esc-unq", "p-esc-hex-ident",
		"p-line-cont", "p-crlf-cont", "p-hex-space", "p-null-fffd", "p-overflow-fffd",
		"p-esc-attrname", "p-esc-compound",
		"p-xlink-to-href", "p-xlink-ns-to-href", "p-any-ns", "p-empty-ns",
		"p-id-fallback", "p-class-fallback", "p-no-space-flag",
	} {
		if !got1[want] {
			t.Errorf("e1 missing %q (got=%v)", want, got1)
		}
	}

	got2 := make(map[string]bool)
	for _, d := range sheet.DeclsFor(sc, e2) {
		got2[d.Name] = true
	}
	for _, want := range []string{"p-href-to-xlink", "p-any-ns-xlink"} {
		if !got2[want] {
			t.Errorf("e2 missing %q (got=%v)", want, got2)
		}
	}
}

func TestCSSAttrSelectorSpecificityCombinatorsAndCascade(t *testing.T) {
	sc := &fakeScene{}
	svg := sc.add("svg", "", nil, -1, map[string]string{"viewBox": "0 0 100 100"})
	gOuter := sc.add("g", "", []string{"outer"}, svg, map[string]string{"data-role": "container"})
	gMid := sc.add("g", "", []string{"mid"}, gOuter, map[string]string{"data-role": "inner"})
	gInner := sc.add("g", "", []string{"inner"}, gMid, map[string]string{"data-role": "inner"})
	r := sc.add("rect", "hero", []string{"cls"}, gInner, map[string]string{
		"fill":   "#f00",
		"data-x": "a b",
		"data-y": "val",
	})

	css := `
	* { order: 0; }
	rect { order: 1; }
	[data-y] { order: 2; }
	.cls { order: 3; }
	*[data-y="val"] { order: 4; }
	rect[data-y="val"] { order: 5; }
	[id="hero"][data-y="val"] { order: 6; }
	rect[fill="#f00"][data-x~="a"].cls { order: 7; }
	g[data-role="container"] > g[data-role="inner"] rect[data-y="val"] { order: 8; }
	#hero { order: 9; }
	.cls[data-y] { fill: purple; }
	[data-y="val"] { order: 10 !important; }
	#hero { order: 11 !important; }
	`
	// Verify specificities:
	// *                                                              (0,0,0) -> 0
	// rect                                                           (0,0,1) -> 1
	// [data-y]                                                       (0,1,0) -> 2
	// .cls                                                           (0,1,0) -> 3
	// *[data-y="val"]                                                (0,1,0) -> 4
	// rect[data-y="val"]                                             (0,1,1) -> 5
	// [id="hero"][data-y="val"]                                      (0,2,0) -> 6
	// .cls[data-y]                                                   (0,2,0) -> fill:purple (after 6)
	// g[data-role="container"] > g[data-role="inner"] rect[data-y="val"] -> (0,3,3) -> 8!
	// Wait: rect[fill="#f00"][data-x~="a"].cls                       (0,3,1) -> 7 (< 0,3,3)!
	// #hero                                                          (1,0,0) -> 9
	// !important [data-y="val"]                                      (0,1,0) -> 10
	// !important #hero                                               (1,0,0) -> 11

	b := NewBuilder()
	b.Stylesheet(css)
	_, sheet, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}

	decls := sheet.DeclsFor(sc, r)
	var orders []string
	for _, d := range decls {
		if d.Name == "order" {
			orders = append(orders, d.Value)
		}
	}
	wantOrders := []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}
	if strings.Join(orders, ",") != strings.Join(wantOrders, ",") {
		t.Errorf("cascade order = %v, want %v (all decls=%+v)", orders, wantOrders, decls)
	}

	// Verify `.cls[data-y]` did NOT leak into legacy ClassDecls!
	clsDecls := sheet.ClassDecls()
	for _, d := range clsDecls["cls"] {
		if d.Name == "fill" && d.Value == "purple" {
			t.Errorf(".cls[data-y] leaked into legacy ClassDecls: %+v", clsDecls["cls"])
		}
	}
	if len(clsDecls["cls"]) != 1 || clsDecls["cls"][0].Name != "order" {
		t.Errorf("unexpected ClassDecls[cls]: %+v", clsDecls["cls"])
	}
}

func TestCSSAttrSelectorTriggersCSSAnimation(t *testing.T) {
	sc := &fakeScene{}
	e := sc.add("rect", "", nil, -1, map[string]string{"data-anim": "fade"})

	b := NewBuilder()
	b.Stylesheet(`
		@keyframes fadeIn { from { opacity: 0; } to { opacity: 1; } }
		rect[data-anim="fade"] { animation: fadeIn 2s linear 0s 1 forwards; }
	`)
	as, _, diags := b.Compile(sc)
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if !as.Animated() {
		t.Fatal("expected Animated() == true")
	}
	v, ok := as.Eval(e, PropOpacity, 1.0, Value{Kind: ValNumber, Num: 0}, nil)
	if !ok {
		t.Fatal("expected opacity animation via attribute selector")
	}
	assertNear(t, v.Num, 0.5, 1e-5, "attr-selected css anim midpoint")
}

func TestCSSAttrSelectorInvalidSyntaxRejected(t *testing.T) {
	badSelectors := []string{
		`[]`,
		`[ ]`,
		`[attr=]`,
		`[attr="unclosed]`,
		`[attr="unclosed`,
		"[attr=\"bad\nline\"]",
		`[attr=123]`,
		`[attr=-1]`,
		`[attr=#f00]`,
		`[attr i]`,
		`[attr s]`,
		`[attr="a" x]`,
		`[attr="a" ii]`,
		`[attr="a" i s]`,
		`[attr!=a]`,
		`[attr==a]`,
		`[|="a"]`,
		`[*|="a"]`,
		`[unknown|attr]`,
		`[xlink| attr]`,
		`rect[a="1"]rect`,
		`[a="1"]*`,
		`attr]`,
		`[attr~]`,
		`[attr|]`,
		`[attr^]`,
		`[attr$]`,
		`[attr*]`,
	}

	for _, sel := range badSelectors {
		if _, ok := parseSingleSelector(sel); ok {
			t.Errorf("parseSingleSelector(%q) succeeded, want false", sel)
		}
	}

	// Complete rules with invalid attribute selectors produce diagnostics without breaking sibling rules.
	ruleBadSelectors := []string{
		`[]`, `[ ]`, `[attr=]`, `[attr=123]`, `[attr=-1]`, `[attr=#f00]`,
		`[attr i]`, `[attr s]`, `[attr="a" x]`, `[attr="a" ii]`, `[attr="a" i s]`,
		`[attr!=a]`, `[attr==a]`, `[|="a"]`, `[*|="a"]`, `[unknown|attr]`, `[xlink| attr]`,
		`rect[a="1"]rect`, `[a="1"]*`, `attr]`,
	}
	for _, sel := range ruleBadSelectors {
		b := NewBuilder()
		b.Stylesheet(sel + " { fill: red; }\nrect[data-ok] { fill: green; }")
		_, sheet, diags := b.Compile(nil)
		if len(diags) == 0 {
			t.Errorf("selector %q should have produced diagnostic", sel)
		}
		sc := &fakeScene{}
		e := sc.add("rect", "", nil, -1, map[string]string{"data-ok": "1"})
		decls := sheet.DeclsFor(sc, e)
		if len(decls) != 1 || decls[0].Value != "green" {
			t.Errorf("sibling valid rule broken after bad selector %q: got %+v", sel, decls)
		}
	}

	// Bad-string token (unescaped newline inside quoted attr value) recovers cleanly across lines per CSS Syntax §4.3.5.
	{
		b := NewBuilder()
		b.Stylesheet("[attr=\"bad\nline\"]\n{ fill: red; }\nrect[data-ok] { fill: green; }")
		_, sheet, diags := b.Compile(nil)
		if len(diags) == 0 {
			t.Error("bad-string attr selector should produce diagnostic")
		}
		sc := &fakeScene{}
		e := sc.add("rect", "", nil, -1, map[string]string{"data-ok": "1"})
		decls := sheet.DeclsFor(sc, e)
		if len(decls) != 1 || decls[0].Value != "green" {
			t.Errorf("sibling valid rule broken after bad-string selector: got %+v", decls)
		}
	}
}

func TestCSSAttrSelectorHardeningAndIndexing(t *testing.T) {
	t.Run("4000-exact-attr-rules", func(t *testing.T) {
		const n = 4000
		var css strings.Builder
		sc := &fakeScene{}
		for i := range n {
			fmt.Fprintf(&css, `rect[data-id="id-%d"] { fill: #%06x; }`+"\n", i, i&0xffffff)
			sc.add("rect", "", nil, -1, map[string]string{"data-id": fmt.Sprintf("id-%d", i)})
		}
		start := time.Now()
		b := NewBuilder()
		b.Stylesheet(css.String())
		_, sheet, diags := b.Compile(sc)
		if len(diags) != 0 {
			t.Fatalf("unexpected diags: %v", diags)
		}
		for i := range n {
			decls := sheet.DeclsFor(sc, ElemID(i))
			want := fmt.Sprintf("#%06x", i&0xffffff)
			if len(decls) != 1 || decls[0].Value != want {
				t.Fatalf("elem %d: got %+v, want fill=%s", i, decls, want)
			}
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("4000 exact attr rules x 4000 elems took %v (expected indexed O(N))", d)
		}
	})

	t.Run("deep-descendant-attr-no-exponential-backtrack", func(t *testing.T) {
		sc := &fakeScene{}
		parent := ElemID(-1)
		for range 30 {
			parent = sc.add("g", "", nil, parent, map[string]string{"data-a": "1"})
		}
		// 20 chained descendant parts where the root fails to match [data-missing]:
		// without stopOnFirstMatch this would take C(30, 20) = 30M recursive calls!
		sel := "[data-missing]" + strings.Repeat(" g[data-a=\"1\"]", 20)
		b := NewBuilder()
		b.Stylesheet(sel + " { fill: red; }")
		_, sheet, diags := b.Compile(sc)
		if len(diags) != 0 {
			t.Fatalf("unexpected diags: %v", diags)
		}
		start := time.Now()
		if decls := sheet.DeclsFor(sc, parent); len(decls) != 0 {
			t.Fatalf("unexpected match: %+v", decls)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Fatalf("deep descendant selector took %v", d)
		}
	})

	t.Run("alternating-child-descendant-no-exponential-backtrack", func(t *testing.T) {
		sc := &fakeScene{}
		parent := ElemID(-1)
		for range 36 {
			parent = sc.add("g", "", nil, parent, map[string]string{"data-a": "1"})
		}
		// Alternating `g > g` pairs joined by descendant combinators where root fails [data-missing]:
		// without child-run grouping this would backtrack exponentially across the 12 pairs!
		sel := `[data-missing]` + strings.Repeat(` g[data-a="1"] > g[data-a="1"]`, 12)
		b := NewBuilder()
		b.Stylesheet(sel + " { fill: red; }")
		_, sheet, diags := b.Compile(sc)
		if len(diags) != 0 {
			t.Fatalf("unexpected diags: %v", diags)
		}
		start := time.Now()
		if decls := sheet.DeclsFor(sc, parent); len(decls) != 0 {
			t.Fatalf("unexpected match: %+v", decls)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Fatalf("alternating child/descendant selector took %v", d)
		}

		// Also verify positive match when an earlier deeper child-run fails its parent check
		// but a higher ancestor child-run succeeds (`[data-top] > g[data-m] g[data-m] > rect`).
		sc2 := &fakeScene{}
		n0 := sc2.add("g", "", nil, -1, map[string]string{"data-top": "1"})
		n1 := sc2.add("g", "", nil, n0, map[string]string{"data-m": "1"})
		n2 := sc2.add("g", "", nil, n1, map[string]string{"data-other": "1"})
		n3 := sc2.add("g", "", nil, n2, map[string]string{"data-m": "1"})
		n4 := sc2.add("rect", "", nil, n3, nil)
		b2 := NewBuilder()
		b2.Stylesheet(`[data-top="1"] > g[data-m="1"] g[data-m="1"] > rect { fill: green; }`)
		_, sheet2, diags2 := b2.Compile(sc2)
		if len(diags2) != 0 {
			t.Fatalf("unexpected diags: %v", diags2)
		}
		decls2 := sheet2.DeclsFor(sc2, n4)
		if len(decls2) != 1 || decls2[0].Value != "green" {
			t.Fatalf("positive alternating child/descendant match failed: got %+v", decls2)
		}
	})

	t.Run("large-case-insensitive-substring", func(t *testing.T) {
		bigVal := strings.Repeat("A", 20000)
		bigNeedle := strings.Repeat("a", 5000) + "b"
		sc := &fakeScene{}
		e := sc.add("rect", "", nil, -1, map[string]string{"data-big": bigVal})
		b := NewBuilder()
		b.Stylesheet(fmt.Sprintf(`[data-big*="%s" i] { fill: red; }`, bigNeedle))
		_, sheet, diags := b.Compile(sc)
		if len(diags) != 0 {
			t.Fatalf("unexpected diags: %v", diags)
		}
		start := time.Now()
		if decls := sheet.DeclsFor(sc, e); len(decls) != 0 {
			t.Fatalf("unexpected match: %+v", decls)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Fatalf("large case-insensitive substring took %v", d)
		}
	})
}
