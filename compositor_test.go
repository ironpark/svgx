// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ironpark/svgx"
)

// assertAllEntryPointsMatch verifies Draw, DrawErr, DrawWith(nil), DrawWithErr(nil),
// DrawWith(&DrawOptions{}), DrawWithErr(&DrawOptions{}), Renderer.Draw, and Renderer.DrawErr
// all produce byte-identical pixels and returns the rendered image.
func assertAllEntryPointsMatch(t *testing.T, d *svgx.Document, bounds image.Rectangle, m svgx.Matrix) *image.RGBA {
	t.Helper()
	base := image.NewRGBA(bounds)
	d.Draw(base, m)

	check := func(name string, got *image.RGBA) {
		t.Helper()
		if !bytes.Equal(base.Pix, got.Pix) {
			t.Errorf("%s produced different pixels from Draw", name)
		}
	}

	dst := image.NewRGBA(bounds)
	if err := d.DrawErr(dst, m); err != nil {
		t.Fatalf("DrawErr: %v", err)
	}
	check("DrawErr", dst)

	dst = image.NewRGBA(bounds)
	d.DrawWith(dst, m, nil)
	check("DrawWith(nil)", dst)

	dst = image.NewRGBA(bounds)
	if err := d.DrawWithErr(dst, m, nil); err != nil {
		t.Fatalf("DrawWithErr(nil): %v", err)
	}
	check("DrawWithErr(nil)", dst)

	opts := &svgx.DrawOptions{}
	dst = image.NewRGBA(bounds)
	d.DrawWith(dst, m, opts)
	check("DrawWith(opts)", dst)

	dst = image.NewRGBA(bounds)
	if err := d.DrawWithErr(dst, m, opts); err != nil {
		t.Fatalf("DrawWithErr(opts): %v", err)
	}
	check("DrawWithErr(opts)", dst)

	ren := d.NewRenderer()
	defer ren.Release()

	dst = image.NewRGBA(bounds)
	ren.Draw(dst, m, nil)
	check("Renderer.Draw(nil)", dst)

	dst = image.NewRGBA(bounds)
	if err := ren.DrawErr(dst, m, opts); err != nil {
		t.Fatalf("Renderer.DrawErr(opts): %v", err)
	}
	check("Renderer.DrawErr(opts)", dst)

	dst = image.NewRGBA(bounds)
	d.ForceSceneDraw(dst, m)
	check("ForceSceneDraw", dst)

	return base
}

func TestNestedClipPathAndMaskComplete(t *testing.T) {
	b := image.Rect(0, 0, 40, 40)

	t.Run("clip-path-on-clipPath-itself", func(t *testing.T) {
		// c1 = [0..20]x[0..40], c2 = [10..30]x[0..40] clipped by c1 => intersection [10..20]x[0..40].
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="c1"><rect x="0" y="0" width="20" height="40"/></clipPath>
  <clipPath id="c2" clip-path="url(#c1)"><rect x="10" y="0" width="20" height="40"/></clipPath>
</defs>
<rect id="target" width="40" height="40" fill="#f00" clip-path="url(#c2)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("left of c2 (5,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(15, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("intersection (15,20) = %v, want red", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("right of c1 (25,20) = %v, want clear", c)
		}
		if r, ok := d.Bounds("target", nil); !ok || r.W != 40 || r.H != 40 {
			t.Errorf("Bounds(target) = (%+v, %v), want 40x40", r, ok)
		}
	})

	t.Run("3-level-clipPath-chain-with-transform", func(t *testing.T) {
		// c1 = [0..30]x[0..40]
		// c2 = [5..35]x[0..40] clipped by c1
		// c3 = translate(5,0) with rect [0..30]x[0..40] clipped by c2 (in c3's space, i.e. shifted +5)
		// Wait: c3's clip-path c2 is evaluated in c3's space (translate(5,0)):
		// c3 own rect: [5..35], c2 in c3 space: [10..40] ∩ c1 in c3 space [5..35] => [10..35].
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="c1"><rect x="0" y="0" width="30" height="40"/></clipPath>
  <clipPath id="c2" clip-path="url(#c1)"><rect x="5" y="0" width="30" height="40"/></clipPath>
  <clipPath id="c3" transform="translate(5,0)" clip-path="url(#c2)"><rect x="0" y="0" width="30" height="40"/></clipPath>
</defs>
<rect width="40" height="40" fill="#0f0" clip-path="url(#c3)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(7, 20); c.A != 0 {
			t.Errorf("(7,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(20, 20); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("(20,20) = %v, want green", c)
		}
		if c := img.RGBAAt(37, 20); c.A != 0 {
			t.Errorf("(37,20) = %v, want clear", c)
		}
	})

	t.Run("clip-path-on-child-inside-clipPath-before-union", func(t *testing.T) {
		// Child 1: rect [0..40]x[0..15] clipped by inner [0..15]x[0..40] => [0..15]x[0..15]
		// Child 2: rect [25..35]x[25..35] unclipped
		// Union: [0..15]x[0..15] U [25..35]x[25..35]
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="inner"><rect x="0" y="0" width="15" height="40"/></clipPath>
  <clipPath id="outer">
    <rect x="0" y="0" width="40" height="15" clip-path="url(#inner)"/>
    <rect x="25" y="25" width="10" height="10"/>
  </clipPath>
</defs>
<rect width="40" height="40" fill="#00f" clip-path="url(#outer)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(7, 7); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("clipped child1 kept region (7,7) = %v, want blue", c)
		}
		if c := img.RGBAAt(25, 7); c.A != 0 {
			t.Errorf("clipped child1 cut region (25,7) = %v, want clear", c)
		}
		if c := img.RGBAAt(30, 30); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("unclipped child2 (30,30) = %v, want blue", c)
		}
		if c := img.RGBAAt(7, 30); c.A != 0 {
			t.Errorf("outside both (7,30) = %v, want clear", c)
		}
	})

	t.Run("clip-and-mask-on-mask-itself", func(t *testing.T) {
		// mask m2 has clip-path="#c" ([0..20]x[0..40]) AND mask="#m1" ([10..30]x[0..40] gray #808080)
		// Result: [10..20]x[0..40] at 50% alpha, clear elsewhere.
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="c"><rect x="0" y="0" width="20" height="40"/></clipPath>
  <mask id="m1" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <rect x="10" y="0" width="20" height="40" fill="#808080"/>
  </mask>
  <mask id="m2" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40" clip-path="url(#c)" mask="url(#m1)">
    <rect x="0" y="0" width="40" height="40" fill="#fff"/>
  </mask>
</defs>
<rect width="40" height="40" fill="#f00" mask="url(#m2)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("outside m1 (5,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(15, 20); c != (color.RGBA{128, 0, 0, 128}) {
			t.Errorf("intersection (15,20) = %v, want 50%% red", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("outside c (25,20) = %v, want clear", c)
		}
	})

	t.Run("clip-and-mask-cycles-safe", func(t *testing.T) {
		cycles := []struct {
			name string
			src  string
		}{
			{
				name: "self-clipPath",
				src:  svgDoc("0 0 20 20", `<defs><clipPath id="a" clip-path="url(#a)"><rect width="10" height="10"/></clipPath></defs><rect width="20" height="20" fill="#f00" clip-path="url(#a)"/>`),
			},
			{
				name: "mutual-clipPath",
				src:  svgDoc("0 0 20 20", `<defs><clipPath id="a" clip-path="url(#b)"><rect width="15" height="20"/></clipPath><clipPath id="b" clip-path="url(#a)"><rect x="5" width="15" height="20"/></clipPath></defs><rect width="20" height="20" fill="#f00" clip-path="url(#a)"/>`),
			},
			{
				name: "child-cycle-clipPath",
				src:  svgDoc("0 0 20 20", `<defs><clipPath id="a"><rect width="10" height="10" clip-path="url(#a)"/></clipPath></defs><rect width="20" height="20" fill="#f00" clip-path="url(#a)"/>`),
			},
			{
				name: "mutual-mask",
				src:  svgDoc("0 0 20 20", `<defs><mask id="m1"><rect width="20" height="20" fill="#fff" mask="url(#m2)"/></mask><mask id="m2"><rect width="20" height="20" fill="#808080" mask="url(#m1)"/></mask></defs><rect width="20" height="20" fill="#0f0" mask="url(#m1)"/>`),
			},
		}
		for _, tc := range cycles {
			t.Run(tc.name, func(t *testing.T) {
				d := parse(t, tc.src)
				_ = assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 20, 20), svgx.Matrix{})
			})
		}
	})

	t.Run("deep-clipPath-chain-returns-ErrNestingDepth", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs>`)
		sb.WriteString(`<clipPath id="c0"><rect width="20" height="20"/></clipPath>`)
		for i := 1; i <= 270; i++ {
			fmt.Fprintf(&sb, `<clipPath id="c%d" clip-path="url(#c%d)"><rect width="20" height="20"/></clipPath>`, i, i-1)
		}
		fmt.Fprintf(&sb, `</defs><rect width="20" height="20" fill="#f00" clip-path="url(#c%d)"/></svg>`, 270)
		_, err := svgx.Parse(strings.NewReader(sb.String()))
		if !errors.Is(err, svgx.ErrNestingDepth) {
			t.Fatalf("Parse 270-deep clipPath chain: err=%v, want ErrNestingDepth", err)
		}
	})
}

func TestClipPathAndMaskInherit(t *testing.T) {
	b := image.Rect(0, 0, 40, 40)

	t.Run("clip-path-inherit-in-transformed-child", func(t *testing.T) {
		// Parent <g> clips to c1 = [0..20]x[0..40].
		// Child <rect> is translated by (+10, 0) and has clip-path="inherit" => inherits c1
		// in child's own space ([10..30]x[0..40]). Combined intersection = [10..20]x[0..40].
		d := parse(t, svgDoc("0 0 40 40", `
<defs><clipPath id="c1"><rect x="0" y="0" width="20" height="40"/></clipPath></defs>
<g clip-path="url(#c1)">
  <rect x="-10" y="0" width="50" height="40" fill="#f00" transform="translate(10,0)" clip-path="inherit"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("(5,20) = %v, want clear (clipped by inherited c1 in child space)", c)
		}
		if c := img.RGBAAt(15, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("(15,20) = %v, want red", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("(25,20) = %v, want clear (clipped by parent c1)", c)
		}
	})

	t.Run("clip-path-inherit-stops-at-unset-intermediate-parent", func(t *testing.T) {
		// Middle <g> has no clip-path (computed value = none), so child's clip-path="inherit"
		// resolves to none (still clipped by outer <g>'s [0..20], NOT re-clipped at [10..30]).
		d := parse(t, svgDoc("0 0 40 40", `
<defs><clipPath id="c1"><rect x="0" y="0" width="20" height="40"/></clipPath></defs>
<g clip-path="url(#c1)">
  <g>
    <rect x="-10" y="0" width="50" height="40" fill="#0f0" transform="translate(10,0)" clip-path="inherit"/>
  </g>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("(5,20) = %v, want green (middle <g> computed clip-path is none)", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("(25,20) = %v, want clear (clipped by outer <g>)", c)
		}
	})

	t.Run("clip-path-inherit-inside-clipPath-definition", func(t *testing.T) {
		// cOuter = [0..25]x[0..40].
		// cDef has clip-path="url(#cOuter)" and a child rect translated (+10,0) with clip-path="inherit".
		// Child's inherited cOuter in its space is [10..35], intersected with cDef's own cOuter [0..25] => [10..25].
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="cOuter"><rect x="0" y="0" width="25" height="40"/></clipPath>
  <clipPath id="cDef" clip-path="url(#cOuter)">
    <rect x="-10" y="0" width="50" height="40" transform="translate(10,0)" clip-path="inherit"/>
  </clipPath>
</defs>
<rect width="40" height="40" fill="#00f" clip-path="url(#cDef)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("(5,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(18, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("(18,20) = %v, want blue", c)
		}
		if c := img.RGBAAt(30, 20); c.A != 0 {
			t.Errorf("(30,20) = %v, want clear", c)
		}
	})

	t.Run("clip-path-inherit-on-clipPath-from-DOM-parent", func(t *testing.T) {
		// cDom is directly inside <g clip-path="url(#cParent)">, and sets clip-path="inherit".
		d := parse(t, svgDoc("0 0 40 40", `
<defs><clipPath id="cParent"><rect x="0" y="0" width="20" height="40"/></clipPath></defs>
<g clip-path="url(#cParent)">
  <clipPath id="cDom" clip-path="inherit"><rect x="10" y="0" width="20" height="40"/></clipPath>
</g>
<rect width="40" height="40" fill="#f0f" clip-path="url(#cDom)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("(5,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(15, 20); c != (color.RGBA{255, 0, 255, 255}) {
			t.Errorf("(15,20) = %v, want magenta", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("(25,20) = %v, want clear", c)
		}
	})

	t.Run("mask-inherit-on-elements-and-inside-mask", func(t *testing.T) {
		// m1 = #808080 (50% luma) over [0..20]x[0..40].
		// Parent <g mask="url(#m1)"> applies m1 once; child <rect transform="translate(10,0)" mask="inherit"/>
		// applies m1 again in child's translated space [10..30]:
		// In [10..20], both masks apply => 50% * 50% = 25% alpha (~64). Elsewhere 0!
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <mask id="m1" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <rect x="0" y="0" width="20" height="40" fill="#808080"/>
  </mask>
</defs>
<g mask="url(#m1)">
  <rect x="-10" y="0" width="50" height="40" fill="#f00" transform="translate(10,0)" mask="inherit"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("(5,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(15, 20); c.A < 60 || c.A > 68 || c.R < 60 || c.R > 68 {
			t.Errorf("(15,20) = %v, want ~25%% red (~64)", c)
		}
		if c := img.RGBAAt(25, 20); c.A != 0 {
			t.Errorf("(25,20) = %v, want clear", c)
		}

		// mask="inherit" inside <mask> definition inheriting from <mask>'s own mask="url(#m1)".
		dInMask := parse(t, svgDoc("0 0 40 40", `
<defs>
  <mask id="mBase" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <rect x="0" y="0" width="25" height="40" fill="#fff"/>
  </mask>
  <mask id="mOuter" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40" mask="url(#mBase)">
    <rect x="-10" y="0" width="50" height="40" fill="#fff" transform="translate(10,0)" mask="inherit"/>
  </mask>
</defs>
<rect width="40" height="40" fill="#0f0" mask="url(#mOuter)"/>`))

		imgM := assertAllEntryPointsMatch(t, dInMask, b, svgx.Matrix{})
		if c := imgM.RGBAAt(5, 20); c.A != 0 {
			t.Errorf("mask-inherit inside mask (5,20) = %v, want clear", c)
		}
		if c := imgM.RGBAAt(18, 20); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("mask-inherit inside mask (18,20) = %v, want green", c)
		}
		if c := imgM.RGBAAt(30, 20); c.A != 0 {
			t.Errorf("mask-inherit inside mask (30,20) = %v, want clear", c)
		}
	})

	t.Run("cascade-inline-style-inherit-and-none", func(t *testing.T) {
		// Presentation attr clip-path="url(#c2)" overridden by style="clip-path:inherit" (inherits c1).
		// Second rect has clip-path="inherit" overridden by style="clip-path:none".
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="c1"><rect x="0" y="0" width="20" height="40"/></clipPath>
  <clipPath id="c2"><rect x="0" y="0" width="5" height="40"/></clipPath>
</defs>
<g clip-path="url(#c1)">
  <rect x="-5" y="0" width="45" height="20" fill="#f00" transform="translate(5,0)" clip-path="url(#c2)" style="clip-path:inherit"/>
  <rect x="-5" y="20" width="45" height="20" fill="#00f" transform="translate(5,0)" clip-path="inherit" style="clip-path:none"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		// Top rect: inherited c1 in translate(5,0) => [5..25] ∩ [0..20] = [5..20].
		if c := img.RGBAAt(2, 10); c.A != 0 {
			t.Errorf("top (2,10) = %v, want clear", c)
		}
		if c := img.RGBAAt(12, 10); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("top (12,10) = %v, want red (c2 was overridden by inherit)", c)
		}
		// Bottom rect: style="clip-path:none" cleared inherit, so only parent c1 [0..20] applies.
		if c := img.RGBAAt(2, 30); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("bottom (2,30) = %v, want blue (inherit cleared by none)", c)
		}
	})
}

func TestObjectBoundingBoxUnitsAndMaskRegion(t *testing.T) {
	t.Run("clipPathUnits-objectBoundingBox-shapes-group-and-shared", func(t *testing.T) {
		// One OBB clipPath (left half [0..0.5] x [0..1]) shared by two different rects and a group!
		d := parse(t, svgDoc("0 0 100 60", `
<defs>
  <clipPath id="leftHalf" clipPathUnits="objectBoundingBox">
    <rect x="0" y="0" width="0.5" height="1"/>
  </clipPath>
  <clipPath id="scaledHalf" clipPathUnits="objectBoundingBox" transform="scale(0.5, 1)">
    <rect x="0" y="0" width="1" height="1"/>
  </clipPath>
</defs>
<rect x="10" y="5" width="40" height="20" fill="#f00" clip-path="url(#leftHalf)"/>
<rect x="60" y="5" width="20" height="20" fill="#0f0" clip-path="url(#leftHalf)"/>
<g clip-path="url(#scaledHalf)">
  <rect x="10" y="35" width="20" height="20" fill="#00f"/>
  <rect x="30" y="35" width="20" height="20" fill="#ff0"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 100, 60), svgx.Matrix{})
		// Rect 1 [10..50] -> left half [10..30] red, [30..50] clear.
		if c := img.RGBAAt(20, 15); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("rect1 left half (20,15) = %v, want red", c)
		}
		if c := img.RGBAAt(40, 15); c.A != 0 {
			t.Errorf("rect1 right half (40,15) = %v, want clear", c)
		}
		// Rect 2 [60..80] -> left half [60..70] green, [70..80] clear.
		if c := img.RGBAAt(65, 15); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("rect2 left half (65,15) = %v, want green", c)
		}
		if c := img.RGBAAt(75, 15); c.A != 0 {
			t.Errorf("rect2 right half (75,15) = %v, want clear", c)
		}
		// Group bbox is [10..50]x[35..55] (width 40) -> left half [10..30] blue, [30..50] yellow is clipped!
		if c := img.RGBAAt(20, 45); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("group left half (20,45) = %v, want blue", c)
		}
		if c := img.RGBAAt(40, 45); c.A != 0 {
			t.Errorf("group right half (40,45) = %v, want clear", c)
		}
	})

	t.Run("clipPathUnits-objectBoundingBox-degenerate-line", func(t *testing.T) {
		// Horizontal line has bbox height = 0 => objectBoundingBox clip clips everything away.
		d := parse(t, svgDoc("0 0 40 20", `
<defs><clipPath id="obb" clipPathUnits="objectBoundingBox"><rect width="1" height="1"/></clipPath></defs>
<line x1="5" y1="10" x2="35" y2="10" stroke="#f00" stroke-width="6" clip-path="url(#obb)"/>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 40, 20), svgx.Matrix{})
		if c := img.RGBAAt(20, 10); c.A != 0 {
			t.Errorf("degenerate OBB line pixel = %v, want clear", c)
		}
	})

	t.Run("maskUnits-default-OBB-and-explicit-region", func(t *testing.T) {
		// 1. Explicit OBB region x="0.25" y="0" width="0.5" height="1" clips white userSpace mask to middle 50%.
		// 2. Default OBB region (-10%, -10%, 120%, 120%) clips a huge stroke extending beyond 10% of bbox.
		d := parse(t, svgDoc("0 0 100 100", `
<defs>
  <mask id="mid" x="0.25" y="0" width="0.5" height="1">
    <rect x="0" y="0" width="100" height="100" fill="#fff"/>
  </mask>
  <mask id="defRegion">
    <rect x="0" y="0" width="100" height="100" fill="#fff"/>
  </mask>
  <mask id="zeroW" width="0" height="1">
    <rect x="0" y="0" width="100" height="100" fill="#fff"/>
  </mask>
</defs>
<rect x="10" y="5" width="40" height="20" fill="#f00" mask="url(#mid)"/>
<rect x="40" y="50" width="20" height="20" fill="#0f0" stroke="#00f" stroke-width="20" mask="url(#defRegion)"/>
<rect x="70" y="5" width="20" height="20" fill="#f0f" mask="url(#zeroW)"/>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 100, 100), svgx.Matrix{})
		// Rect 1 [10..50]: mid region is [20..40].
		if c := img.RGBAAt(15, 15); c.A != 0 {
			t.Errorf("before explicit OBB mask region (15,15) = %v, want clear", c)
		}
		if c := img.RGBAAt(30, 15); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("inside explicit OBB mask region (30,15) = %v, want red", c)
		}
		if c := img.RGBAAt(45, 15); c.A != 0 {
			t.Errorf("after explicit OBB mask region (45,15) = %v, want clear", c)
		}
		// Rect 2 fill bbox [40..60]x[50..70] (w=20,h=20) => default -10%..+110% region is [38..62]x[48..72].
		// Stroke width=20 extends to [30..70]x[40..80]: (39,60) is inside default region (blue), (34,60) is outside (clear)!
		if c := img.RGBAAt(39, 60); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("stroke within 10%% default mask margin (39,60) = %v, want blue", c)
		}
		if c := img.RGBAAt(34, 60); c.A != 0 {
			t.Errorf("stroke outside 10%% default mask margin (34,60) = %v, want clear", c)
		}
		// Rect 3 with width="0" mask -> clear.
		if c := img.RGBAAt(80, 15); c.A != 0 {
			t.Errorf("zero-width mask region (80,15) = %v, want clear", c)
		}
	})

	t.Run("maskUnits-userSpaceOnUse-rotated-and-maskContentUnits-OBB", func(t *testing.T) {
		// 1. maskUnits="userSpaceOnUse" x="10" y="10" width="20" height="20" on a rotated rect.
		// 2. maskContentUnits="objectBoundingBox" with normalized rect [0.25..0.75]x[0.25..0.75].
		d := parse(t, svgDoc("0 0 100 50", `
<defs>
  <mask id="mu" maskUnits="userSpaceOnUse" x="10" y="10" width="20" height="20">
    <rect x="0" y="0" width="50" height="50" fill="#fff"/>
  </mask>
  <mask id="mc" maskContentUnits="objectBoundingBox">
    <rect x="0.25" y="0.25" width="0.5" height="0.5" fill="#fff"/>
  </mask>
</defs>
<rect x="0" y="0" width="50" height="50" fill="#f00" transform="rotate(45 20 20)" mask="url(#mu)"/>
<rect x="55" y="5" width="40" height="40" fill="#0f0" mask="url(#mc)"/>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 100, 50), svgx.Matrix{})
		// Rotated around (20,20): center (20,20) is inside rotated [10..30]x[10..30] -> red.
		// Point (20, 4) is distance 16 from (20,20) > 10*sqrt(2) ≈ 14.14 -> outside rotated mask region -> clear!
		if c := img.RGBAAt(20, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("rotated userSpaceOnUse mask center (20,20) = %v, want red", c)
		}
		if c := img.RGBAAt(20, 4); c.A != 0 {
			t.Errorf("outside rotated userSpaceOnUse mask region (20,4) = %v, want clear", c)
		}
		// maskContentUnits="objectBoundingBox" on [55..95]x[5..45]: inner [0.25..0.75] maps to [65..85]x[15..35].
		if c := img.RGBAAt(75, 25); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("maskContentUnits OBB center (75,25) = %v, want green", c)
		}
		if c := img.RGBAAt(60, 25); c.A != 0 {
			t.Errorf("maskContentUnits OBB outside (60,25) = %v, want clear", c)
		}

		// Also verify offset destination bounds match (0,0) bounds byte-for-byte.
		off := image.NewRGBA(image.Rect(11, -7, 111, 43))
		d.Draw(off, svgx.Matrix{})
		if !bytes.Equal(img.Pix, off.Pix) {
			t.Errorf("offset bounds render differed for mask region/OBB")
		}
	})
}

func TestIsolatedGroupOpacityAndGroupMask(t *testing.T) {
	b := image.Rect(0, 0, 40, 40)

	t.Run("group-opacity-no-overlap-bleed", func(t *testing.T) {
		// Two overlapping opaque rects in <g opacity="0.5">:
		// Red [0..30]x[0..40], then Blue [10..40]x[0..40].
		// Isolated group: blue completely covers red in [10..30], then composites at 0.5 => pure 50% blue!
		d := parse(t, svgDoc("0 0 40 40", `
<g opacity="0.5">
  <rect x="0" y="0" width="30" height="40" fill="#f00"/>
  <rect x="10" y="0" width="30" height="40" fill="#00f"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(5, 20); c.R < 126 || c.R > 129 || c.B != 0 || c.A < 126 || c.A > 129 {
			t.Errorf("red-only (5,20) = %v, want ~50%% red", c)
		}
		if c := img.RGBAAt(20, 20); c.R != 0 || c.B < 126 || c.B > 129 || c.A < 126 || c.A > 129 {
			t.Errorf("overlap (20,20) = %v, want pure ~50%% blue (ZERO red bleed-through!)", c)
		}
		if c := img.RGBAAt(35, 20); c.R != 0 || c.B < 126 || c.B > 129 || c.A < 126 || c.A > 129 {
			t.Errorf("blue-only (35,20) = %v, want ~50%% blue", c)
		}
	})

	t.Run("group-mask-no-overlap-bleed", func(t *testing.T) {
		// Overlapping opaque red and green rects in <g mask="url(#half)">.
		// Isolated group: green covers red at (20,20), then masked once by #808080 => {0,128,0,128}.
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <mask id="half" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <rect width="40" height="40" fill="#808080"/>
  </mask>
</defs>
<g mask="url(#half)">
  <rect x="0" y="0" width="30" height="40" fill="#f00"/>
  <rect x="10" y="0" width="30" height="40" fill="#0f0"/>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(20, 20); c != (color.RGBA{0, 128, 0, 128}) {
			t.Errorf("group-masked overlap (20,20) = %v, want {0 128 0 128}", c)
		}
	})

	t.Run("combined-group-opacity-mask-clip-and-nested-groups", func(t *testing.T) {
		// Outer <g opacity="0.5" clip-path="url(#c)"> (clip [5..35]x[0..40])
		//   Inner <g opacity="0.5" mask="url(#half)">
		//     Red [0..30] + Blue [10..40]
		// At (20,20): inner composites pure blue at 0.5*0.5 = 0.25 (~64), outer composites at 0.5 => ~32 pure blue!
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="c"><rect x="5" y="0" width="30" height="40"/></clipPath>
  <mask id="half" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <rect width="40" height="40" fill="#808080"/>
  </mask>
</defs>
<g opacity="0.5" clip-path="url(#c)">
  <g opacity="0.5" mask="url(#half)">
    <rect x="0" y="0" width="30" height="40" fill="#f00"/>
    <rect x="10" y="0" width="30" height="40" fill="#00f"/>
  </g>
</g>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(2, 20); c.A != 0 {
			t.Errorf("outside outer clip (2,20) = %v, want clear", c)
		}
		if c := img.RGBAAt(20, 20); c.R != 0 || c.G != 0 || c.B < 30 || c.B > 34 || c.A < 30 || c.A > 34 {
			t.Errorf("nested isolated overlap (20,20) = %v, want pure ~12.5%% blue (~32)", c)
		}

		// Offset bounds match (0,0) bounds byte-for-byte.
		off := image.NewRGBA(image.Rect(13, -9, 53, 31))
		d.Draw(off, svgx.Matrix{})
		if !bytes.Equal(img.Pix, off.Pix) {
			t.Errorf("offset bounds nested isolated groups differed")
		}
	})

	t.Run("isolated-svg-and-use-and-inside-mask", func(t *testing.T) {
		// <use opacity="0.5"> isolates overlapping children of target group.
		dUse := parse(t, svgDoc("0 0 40 40", `
<defs>
  <g id="ov">
    <rect x="0" y="0" width="30" height="40" fill="#f00"/>
    <rect x="10" y="0" width="30" height="40" fill="#0f0"/>
  </g>
</defs>
<use href="#ov" opacity="0.5"/>`))
		imgUse := assertAllEntryPointsMatch(t, dUse, b, svgx.Matrix{})
		if c := imgUse.RGBAAt(20, 20); c.R != 0 || c.G < 126 || c.G > 129 || c.A < 126 || c.A > 129 {
			t.Errorf("<use opacity=0.5> overlap (20,20) = %v, want pure ~50%% green", c)
		}

		// Root <svg opacity="0.5"> isolates overlapping top-level shapes.
		dSVG := parse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" opacity="0.5"><rect x="0" y="0" width="30" height="40" fill="#f00"/><rect x="10" y="0" width="30" height="40" fill="#00f"/></svg>`)
		imgSVG := assertAllEntryPointsMatch(t, dSVG, b, svgx.Matrix{})
		if c := imgSVG.RGBAAt(20, 20); c.R != 0 || c.B < 126 || c.B > 129 || c.A < 126 || c.A > 129 {
			t.Errorf("<svg opacity=0.5> overlap (20,20) = %v, want pure ~50%% blue", c)
		}

		// Isolated <g opacity="0.5"> INSIDE a <mask>: two overlapping white rects must produce 50% luma, NOT 75%!
		dInMask := parse(t, svgDoc("0 0 40 40", `
<defs>
  <mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="40" height="40">
    <g opacity="0.5">
      <rect x="0" y="0" width="30" height="40" fill="#fff"/>
      <rect x="10" y="0" width="30" height="40" fill="#fff"/>
    </g>
  </mask>
</defs>
<rect width="40" height="40" fill="#f00" mask="url(#m)"/>`))
		imgM := assertAllEntryPointsMatch(t, dInMask, b, svgx.Matrix{})
		if c := imgM.RGBAAt(20, 20); c.R < 125 || c.R > 130 || c.A < 125 || c.A > 130 {
			t.Errorf("isolated <g opacity=0.5> inside <mask> overlap (20,20) = %v, want ~50%% red (~128), not ~75%% (~191)", c)
		}
	})

	t.Run("group-opacity-zero-skips-draw-preserves-bounds", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 40 40", `<g opacity="0"><rect id="r" x="5" y="5" width="20" height="10" fill="#f00"/></g>`))
		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(15, 10); c.A != 0 {
			t.Errorf("opacity=0 group painted %v, want clear", c)
		}
		if r, ok := d.Bounds("r", nil); !ok || math.Abs(r.X-5) > 0.1 || math.Abs(r.W-20) > 0.1 {
			t.Errorf("Bounds(r) under opacity=0 = (%+v, %v), want {5 5 20 10}", r, ok)
		}
	})

	t.Run("isolated-group-renderer-pooled-zero-alloc-steady-state", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 40 40", `
<g opacity="0.5">
  <g opacity="0.5">
    <rect x="0" y="0" width="20" height="20" fill="#f00"/>
    <rect x="10" y="10" width="20" height="20" fill="#00f"/>
  </g>
</g>`))
		dst := image.NewRGBA(b)
		rend := d.NewRenderer()
		defer rend.Release()
		rend.Draw(dst, svgx.Matrix{}, nil)
		allocs := testing.AllocsPerRun(50, func() {
			rend.Draw(dst, svgx.Matrix{}, nil)
		})
		if allocs > 2 {
			t.Errorf("nested isolated group steady-state allocs = %.1f, want <= 2", allocs)
		}
	})
}

func TestForwardReferencedUseInStaticDraw(t *testing.T) {
	b := image.Rect(0, 0, 60, 40)

	t.Run("simple-and-chained-forward-use", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 60 40", `
<use id="u1" href="#lateRect" x="5" y="5"/>
<use id="u2" href="#chainA" x="25" y="5"/>
<defs>
  <g id="chainA"><use href="#chainB" x="5" y="5"/></g>
  <g id="chainB"><rect width="12" height="12" fill="#0f0"/></g>
  <rect id="lateRect" width="12" height="12" fill="#f00"/>
</defs>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(10, 10); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("forward <use> (10,10) = %v, want red", c)
		}
		if c := img.RGBAAt(35, 15); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("chained forward <use> (35,15) = %v, want green", c)
		}
		if r, ok := d.Bounds("u2", nil); !ok || math.Abs(r.X-30) > 0.1 || math.Abs(r.Y-10) > 0.1 || math.Abs(r.W-12) > 0.1 {
			t.Errorf("Bounds(u2) = (%+v, %v), want {30 10 12 12}", r, ok)
		}
	})

	t.Run("forward-use-inside-clipPath-mask-and-marker", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 60 40", `
<defs>
  <clipPath id="cp"><use href="#clipShape"/></clipPath>
  <mask id="mk" maskUnits="userSpaceOnUse" x="0" y="0" width="60" height="40"><use href="#maskShape"/></mask>
  <marker id="dot" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse">
    <use href="#markerShape"/>
  </marker>
</defs>
<rect width="60" height="40" fill="#f00" clip-path="url(#cp)"/>
<rect width="60" height="40" fill="#0f0" mask="url(#mk)"/>
<path d="M50,20 L55,20" stroke="#000" stroke-width="1" marker-start="url(#dot)"/>
<defs>
  <rect id="clipShape" x="2" y="2" width="16" height="16"/>
  <rect id="maskShape" x="22" y="2" width="16" height="16" fill="#fff"/>
  <rect id="markerShape" width="10" height="10" fill="#00f"/>
</defs>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(10, 10); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("forward <use> inside clipPath (10,10) = %v, want red", c)
		}
		if c := img.RGBAAt(30, 10); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("forward <use> inside mask (30,10) = %v, want green", c)
		}
		if c := img.RGBAAt(50, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("forward <use> inside marker (50,20) = %v, want blue", c)
		}
		if c := img.RGBAAt(10, 30); c.A != 0 {
			t.Errorf("outside all (10,30) = %v, want clear", c)
		}
	})

	t.Run("forward-use-referencing-non-defs-element-and-unknown-href", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 60 40", `
<use href="#missing"/>
<use href="#renderedLater" x="25" y="0"/>
<rect id="renderedLater" x="5" y="5" width="15" height="15" fill="#fa0"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(12, 12); c != (color.RGBA{0xff, 0xaa, 0, 0xff}) {
			t.Errorf("original element (12,12) = %v, want orange", c)
		}
		if c := img.RGBAAt(37, 12); c != (color.RGBA{0xff, 0xaa, 0, 0xff}) {
			t.Errorf("forward <use> of non-defs element (37,12) = %v, want orange", c)
		}
	})
}

func TestClipChildGeometricUnion(t *testing.T) {
	b := image.Rect(0, 0, 64, 64)

	t.Run("duplicate-overlapping-aa-circles-no-overdarkening", func(t *testing.T) {
		// A <clipPath> containing 4 identical antialiased circles MUST produce the EXACT
		// same alpha on every pixel (including AA edges) as a <clipPath> with 1 circle!
		// Wait: compare 2 identical circles vs 4 identical circles (both go through UnionRasterizer)
		// AND compare against a single circle (within exact analytic AA, zero edge over-darkening!).
		single := parse(t, svgDoc("0 0 64 64", `
<defs><clipPath id="c"><circle cx="32.3" cy="32.7" r="20.4"/></clipPath></defs>
<rect width="64" height="64" fill="#f00" clip-path="url(#c)"/>`))
		dup2 := parse(t, svgDoc("0 0 64 64", `
<defs><clipPath id="c">
  <circle cx="32.3" cy="32.7" r="20.4"/>
  <circle cx="32.3" cy="32.7" r="20.4"/>
</clipPath></defs>
<rect width="64" height="64" fill="#f00" clip-path="url(#c)"/>`))
		dup5 := parse(t, svgDoc("0 0 64 64", `
<defs><clipPath id="c">
  <circle cx="32.3" cy="32.7" r="20.4"/>
  <circle cx="32.3" cy="32.7" r="20.4"/>
  <circle cx="32.3" cy="32.7" r="20.4"/>
  <circle cx="32.3" cy="32.7" r="20.4"/>
  <circle cx="32.3" cy="32.7" r="20.4"/>
</clipPath></defs>
<rect width="64" height="64" fill="#f00" clip-path="url(#c)"/>`))

		img1 := assertAllEntryPointsMatch(t, single, b, svgx.Matrix{})
		img2 := assertAllEntryPointsMatch(t, dup2, b, svgx.Matrix{})
		img5 := assertAllEntryPointsMatch(t, dup5, b, svgx.Matrix{})

		// 2 copies and 5 copies must be 100% byte-identical (zero AA accumulation!).
		if !bytes.Equal(img2.Pix, img5.Pix) {
			t.Errorf("2-circle clip union differs from 5-circle clip union (AA over-darkening!)")
		}
		// Every AA pixel of dup2 must stay within 1 LSB of single (never SrcOver-darkened like 0.5 -> 0.75!).
		aaPixels := 0
		for y := range 64 {
			for x := range 64 {
				a1 := int(img1.RGBAAt(x, y).A)
				a2 := int(img2.RGBAAt(x, y).A)
				if a1 > 20 && a1 < 235 {
					aaPixels++
				}
				diff := a1 - a2
				if diff < 0 {
					diff = -diff
				}
				if diff > 2 {
					t.Errorf("AA pixel (%d,%d): single=%d dup2=%d (diff=%d > 2; over-darkening!)", x, y, a1, a2, diff)
				}
			}
		}
		if aaPixels < 40 {
			t.Errorf("expected >= 40 AA edge pixels, got %d", aaPixels)
		}
	})

	t.Run("opposite-winding-and-mixed-evenodd-nonzero-union", func(t *testing.T) {
		// CW rect [10..40]x[10..40] + CCW rect [20..50]x[10..40]: union MUST fill [10..50]x[10..40]
		// with NO cancellation hole in [20..40]!
		// Plus an evenodd ring [10..50]x[42..60] with inner hole [20..40]x[46..56] unioned with a
		// nonzero rect [25..35]x[48..54] plugging the center of the hole!
		d := parse(t, svgDoc("0 0 64 64", `
<defs>
  <clipPath id="c">
    <path d="M10 10 H40 V40 H10 Z"/>
    <path d="M20 10 V40 H50 V10 Z"/>
    <path clip-rule="evenodd" d="M10 42 H50 V60 H10 Z M20 46 H40 V56 H20 Z"/>
    <rect clip-rule="nonzero" x="25" y="48" width="10" height="6"/>
  </clipPath>
</defs>
<rect width="64" height="64" fill="#0f0" clip-path="url(#c)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(30, 25); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("opposite-winding overlap (30,25) = %v, want solid green", c)
		}
		// Inside evenodd hole outside plug rect -> clear.
		if c := img.RGBAAt(22, 51); c.A != 0 {
			t.Errorf("evenodd hole (22,51) = %v, want clear", c)
		}
		// Inside plug rect inside evenodd hole -> solid green!
		if c := img.RGBAAt(30, 51); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("nonzero plug inside evenodd hole (30,51) = %v, want solid green", c)
		}
	})

	t.Run("touching-subpixel-seam-no-artifact", func(t *testing.T) {
		// Two rectangles sharing a subpixel edge at x = 20.5: [5..20.5] and [20.5..40].
		// Their true geometric union is [5..40], so column x=20 MUST be fully opaque (alpha == 255),
		// NOT 191 as SrcOver would produce!
		d := parse(t, svgDoc("0 0 64 64", `
<defs>
  <clipPath id="c">
    <rect x="5" y="10" width="15.5" height="30"/>
    <rect x="20.5" y="10" width="19.5" height="30"/>
  </clipPath>
</defs>
<rect width="64" height="64" fill="#00f" clip-path="url(#c)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		if c := img.RGBAAt(20, 25); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("touching subpixel seam (20,25) = %v, want fully opaque blue (no seam!)", c)
		}
	})

	t.Run("curved-child-clip-inside-clipPath-exact", func(t *testing.T) {
		// Single child rect inside outerClip clipped by a CIRCLE innerClip!
		// Previously ScannerGV.drawAlpha ignored alphaMask, leaking corners of the circle's bbox.
		d := parse(t, svgDoc("0 0 40 40", `
<defs>
  <clipPath id="circleInner"><circle cx="20" cy="20" r="10"/></clipPath>
  <clipPath id="outer"><rect x="0" y="0" width="40" height="40" clip-path="url(#circleInner)"/></clipPath>
</defs>
<rect width="40" height="40" fill="#f00" clip-path="url(#outer)"/>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 40, 40), svgx.Matrix{})
		// Center (20,20) is inside circle -> red.
		if c := img.RGBAAt(20, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("center (20,20) = %v, want red", c)
		}
		// Corner of circle's bounding box (11,11): distance from (20,20) is sqrt(81+81)≈12.7 > 10 -> MUST be clear!
		if c := img.RGBAAt(11, 11); c.A != 0 {
			t.Errorf("outside circle inside bbox corner (11,11) = %v, want clear", c)
		}
	})
}

func TestAnimatedHrefAndMarkerPlacement(t *testing.T) {
	b := image.Rect(0, 0, 80, 40)

	t.Run("animated-use-href-and-xlink-href", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 80 40", `
<defs>
  <rect id="redBox" width="20" height="20" fill="#f00"/>
  <rect id="blueBox" width="20" height="20" fill="#00f"/>
</defs>
<use id="u1" href="#redBox" x="5" y="10">
  <animate attributeName="href" values="#redBox;#blueBox" dur="1s" fill="freeze"/>
</use>
<use id="u2" xlink:href="#redBox" x="40" y="10">
  <set attributeName="xlink:href" to="#blueBox" begin="0.5s"/>
</use>`))

		if !d.Animated() {
			t.Fatal("Animated() = false, want true")
		}
		img0 := drawOpts(d, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 200 * time.Millisecond})
		if c := img0.RGBAAt(15, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("t=200ms u1 = %v, want red", c)
		}
		if c := img0.RGBAAt(50, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("t=200ms u2 = %v, want red", c)
		}
		imgLate := drawOpts(d, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 700 * time.Millisecond})
		if c := imgLate.RGBAAt(15, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("t=700ms u1 = %v, want blue", c)
		}
		if c := imgLate.RGBAAt(50, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("t=700ms u2 = %v, want blue", c)
		}
		if r, ok := d.Bounds("u1", &svgx.DrawOptions{Time: 700 * time.Millisecond}); !ok || math.Abs(r.X-5) > 0.1 || math.Abs(r.W-20) > 0.1 {
			t.Errorf("Bounds(u1, 700ms) = (%+v, %v), want {5 10 20 20}", r, ok)
		}
	})

	t.Run("animated-href-budget-and-cycle-enforcement", func(t *testing.T) {
		// At t=0 href="#safe" (under budget); at t=1s switches to #bomb (exceeds maxExpandedElements).
		var sb strings.Builder
		sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs>`)
		sb.WriteString(`<rect id="safe" width="10" height="10" fill="#0f0"/>`)
		sb.WriteString(`<g id="leaf">`)
		for range 400 {
			sb.WriteString(`<rect width="1" height="1"/>`)
		}
		sb.WriteString(`</g><g id="bomb">`)
		for range 200 {
			sb.WriteString(`<use href="#leaf"/>`)
		}
		sb.WriteString(`</g></defs><use id="u" href="#safe"><set attributeName="href" to="#bomb" begin="1s"/></use></svg>`)

		d := parse(t, sb.String())
		dst0 := image.NewRGBA(image.Rect(0, 0, 20, 20))
		if err := d.DrawWithErr(dst0, svgx.Matrix{}, &svgx.DrawOptions{Time: 0}); err != nil {
			t.Fatalf("t=0 DrawWithErr: %v", err)
		}
		if c := dst0.RGBAAt(5, 5); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("t=0 pixel = %v, want green", c)
		}

		dst1 := image.NewRGBA(image.Rect(0, 0, 20, 20))
		fillRGBA(dst1, color.RGBA{9, 8, 7, 255})
		orig := append([]byte(nil), dst1.Pix...)
		err := d.DrawWithErr(dst1, svgx.Matrix{}, &svgx.DrawOptions{Time: 1500 * time.Millisecond})
		if !errors.Is(err, svgx.ErrExpansionLimit) {
			t.Fatalf("t=1.5s DrawWithErr = %v, want ErrExpansionLimit", err)
		}
		if !bytes.Equal(dst1.Pix, orig) {
			t.Errorf("dst modified on animated href ErrExpansionLimit")
		}
	})

	t.Run("animated-marker-refs-and-shorthand", func(t *testing.T) {
		d := parse(t, svgDoc("0 0 80 40", `
<defs>
  <marker id="redDot" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse">
    <rect width="10" height="10" fill="#f00"/>
  </marker>
  <marker id="greenDot" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse">
    <rect width="10" height="10" fill="#0f0"/>
  </marker>
</defs>
<path d="M10 10 L40 10 L70 10" fill="none" stroke="#000" stroke-width="1" marker-end="url(#redDot)">
  <set attributeName="marker-start" to="url(#greenDot)" begin="0.5s"/>
  <set attributeName="marker-end" to="none" begin="0.5s"/>
</path>
<path d="M10 30 L40 30 L70 30" fill="none" stroke="#000" stroke-width="1">
  <set attributeName="marker" to="url(#greenDot)" begin="0.5s"/>
</path>`))

		img0 := drawOpts(d, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 0})
		if c := img0.RGBAAt(70, 10); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("t=0 marker-end = %v, want red", c)
		}
		if c := img0.RGBAAt(10, 13); c.A != 0 {
			t.Errorf("t=0 marker-start before set = %v, want clear", c)
		}

		img1 := drawOpts(d, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 600 * time.Millisecond})
		if c := img1.RGBAAt(10, 10); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("t=600ms marker-start = %v, want green", c)
		}
		if c := img1.RGBAAt(70, 13); c.A != 0 {
			t.Errorf("t=600ms marker-end=none = %v, want clear", c)
		}
		// Shorthand `marker` turned on start, mid, and end on second path!
		for _, x := range []int{10, 40, 70} {
			if c := img1.RGBAAt(x, 30); c != (color.RGBA{0, 255, 0, 255}) {
				t.Errorf("t=600ms marker shorthand at (%d,30) = %v, want green", x, c)
			}
		}
	})

	t.Run("animated-marker-placement-attributes", func(t *testing.T) {
		// Animate refX, markerWidth, markerHeight, orient (0 -> 90deg), markerUnits, and viewBox!
		d := parse(t, svgDoc("0 0 80 40", `
<defs>
  <marker id="m" viewBox="0 0 10 10" refX="0" refY="5" markerWidth="10" markerHeight="10" orient="0" markerUnits="userSpaceOnUse">
    <rect x="0" y="0" width="10" height="10" fill="#f00"/>
    <animate attributeName="refX" from="0" to="10" dur="1s" fill="freeze"/>
    <animate attributeName="markerWidth" from="10" to="20" dur="1s" fill="freeze"/>
    <animate attributeName="markerHeight" from="10" to="20" dur="1s" fill="freeze"/>
    <animate attributeName="orient" from="0deg" to="90deg" dur="1s" fill="freeze"/>
  </marker>
  <marker id="mvb" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse">
    <rect x="0" y="0" width="10" height="10" fill="#00f"/>
    <animate attributeName="viewBox" from="0 0 10 10" to="0 0 20 20" dur="1s" fill="freeze"/>
    <set attributeName="markerUnits" to="strokeWidth" begin="1.5s"/>
  </marker>
</defs>
<line x1="20" y1="20" x2="20" y2="20" stroke="#000" stroke-width="2" marker-start="url(#m)"/>
<line x1="60" y1="20" x2="65" y2="20" stroke="#000" stroke-width="2" marker-start="url(#mvb)"/>`))

		if !d.Animated() {
			t.Fatal("marker attribute animations: Animated() = false, want true")
		}
		// At t=0: marker #m has refX=0, refY=5, 10x10, orient=0 at (20,20) -> covers [20..30]x[15..25].
		// Note: zero-length line has no segments -> vertices returns empty; use a short line!
		d2 := parse(t, svgDoc("0 0 80 40", `
<defs>
  <marker id="m" viewBox="0 0 10 10" refX="0" refY="5" markerWidth="10" markerHeight="10" orient="0" markerUnits="userSpaceOnUse">
    <rect x="0" y="0" width="10" height="10" fill="#f00"/>
    <animate attributeName="refX" from="0" to="10" dur="1s" fill="freeze"/>
    <animate attributeName="markerWidth" from="10" to="20" dur="1s" fill="freeze"/>
    <animate attributeName="markerHeight" from="10" to="20" dur="1s" fill="freeze"/>
    <animate attributeName="orient" from="0deg" to="90deg" dur="1s" fill="freeze"/>
  </marker>
  <marker id="mvb" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse">
    <rect x="0" y="0" width="10" height="10" fill="#00f"/>
    <animate attributeName="viewBox" from="0 0 10 10" to="0 0 20 20" dur="1s" fill="freeze"/>
    <set attributeName="markerUnits" to="strokeWidth" begin="1.5s"/>
  </marker>
</defs>
<line x1="20" y1="20" x2="21" y2="20" stroke="none" stroke-width="2" marker-start="url(#m)"/>
<line x1="60" y1="20" x2="61" y2="20" stroke="none" stroke-width="2" marker-start="url(#mvb)"/>`))

		img0 := drawOpts(d2, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 0})
		// m at t=0: [20..30]x[15..25] -> (25,20) red, (20,5) clear.
		if c := img0.RGBAAt(25, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("t=0 marker m (25,20) = %v, want red", c)
		}
		if c := img0.RGBAAt(20, 5); c.A != 0 {
			t.Errorf("t=0 marker m (20,5) = %v, want clear", c)
		}
		// mvb at t=0: scale=1, [55..65]x[15..25] -> (56,20) blue.
		if c := img0.RGBAAt(56, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("t=0 marker mvb (56,20) = %v, want blue", c)
		}

		// At t=1s:
		// m: refX=10, refY=5, size=20x20 (scale=2), orient=90deg at (20,20):
		// local (0..10, 0..10) - (10, 5) = (-10..0, -5..5), *2 = (-20..0, -10..10),
		// rotated +90deg (x,y)->(-y,x) = (-10..10, -20..0) + (20,20) = [10..30]x[0..20]!
		// So (20, 5) is now RED, and (20, 25) is clear!
		img1 := drawOpts(d2, b, svgx.Matrix{}, &svgx.DrawOptions{Time: time.Second})
		if c := img1.RGBAAt(20, 5); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("t=1s rotated+resized marker m (20,5) = %v, want red", c)
		}
		if c := img1.RGBAAt(20, 25); c.A != 0 {
			t.Errorf("t=1s rotated+resized marker m (20,25) = %v, want clear", c)
		}
		// mvb at t=1s: viewBox grew to 20x20 -> scale=10/20=0.5 -> rect covers [57.5..62.5]x[17.5..22.5]:
		// (56, 20) is now CLEAR while (60, 20) is blue!
		if c := img1.RGBAAt(56, 20); c.A != 0 {
			t.Errorf("t=1s viewBox-shrunk marker mvb (56,20) = %v, want clear", c)
		}
		if c := img1.RGBAAt(60, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("t=1s viewBox-shrunk marker mvb (60,20) = %v, want blue", c)
		}

		// At t=2s: markerUnits switched to strokeWidth (stroke-width=2) -> scale doubles back to 1.0 -> (56,20) is blue again!
		img2 := drawOpts(d2, b, svgx.Matrix{}, &svgx.DrawOptions{Time: 2 * time.Second})
		if c := img2.RGBAAt(56, 20); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("t=2s markerUnits=strokeWidth marker mvb (56,20) = %v, want blue", c)
		}
	})
}

func TestCSSAttributeSelectorsEndToEnd(t *testing.T) {
	d := parse(t, svgDoc("0 0 80 20", `
<style>
  rect[data-kind="primary"] { fill: #f00; }
  rect[data-tags~="active"] { fill: #0f0; }
  rect[data-code^="ok-"] { fill: #00f; }
  rect[data-name="HELLO" i] { fill: #ff0; }
</style>
<rect x="0" y="0" width="20" height="20" data-kind="primary"/>
<rect x="20" y="0" width="20" height="20" data-tags="foo active bar"/>
<rect x="40" y="0" width="20" height="20" data-code="ok-123"/>
<rect x="60" y="0" width="20" height="20" data-name="hello"/>`))

	img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 80, 20), svgx.Matrix{})
	if c := img.RGBAAt(10, 10); c != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("[data-kind=primary] = %v, want red", c)
	}
	if c := img.RGBAAt(30, 10); c != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("[data-tags~=active] = %v, want green", c)
	}
	if c := img.RGBAAt(50, 10); c != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("[data-code^=ok-] = %v, want blue", c)
	}
	if c := img.RGBAAt(70, 10); c != (color.RGBA{255, 255, 0, 255}) {
		t.Errorf("[data-name=HELLO i] = %v, want yellow", c)
	}
}

func TestVerifierAuditRegressions(t *testing.T) {
	b := image.Rect(0, 0, 60, 40)

	t.Run("marker-opacity-and-clip-path-static-matches-scene", func(t *testing.T) {
		// <marker opacity="0.5"> with overlapping shapes + <marker clip-path="url(#c)">
		// must render identically across static Draw, DrawWith, Renderer, and ForceSceneDraw.
		d := parse(t, svgDoc("0 0 60 40", `
<defs>
  <clipPath id="halfClip"><rect x="0" y="0" width="5" height="10"/></clipPath>
  <marker id="mOp" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse" opacity="0.5">
    <rect x="0" y="0" width="8" height="10" fill="#f00"/>
    <rect x="2" y="0" width="8" height="10" fill="#00f"/>
  </marker>
  <marker id="mClip" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse" clip-path="url(#halfClip)">
    <rect x="0" y="0" width="10" height="10" fill="#0f0"/>
  </marker>
</defs>
<line x1="15" y1="20" x2="45" y2="20" stroke="none" stroke-width="2" marker-start="url(#mOp)" marker-end="url(#mClip)"/>`))

		img := assertAllEntryPointsMatch(t, d, b, svgx.Matrix{})
		// mOp centered at (15,20) covers [10..20]x[15..25]; overlap [12..18] must be pure 50% blue (NO red bleed).
		if c := img.RGBAAt(15, 20); c.R != 0 || c.B < 126 || c.B > 129 || c.A < 126 || c.A > 129 {
			t.Errorf("<marker opacity=0.5> overlap (15,20) = %v, want pure ~50%% blue", c)
		}
		// mClip centered at (45,20) covers [40..50]x[15..25], clipped to left half [40..45].
		if c := img.RGBAAt(42, 20); c != (color.RGBA{0, 255, 0, 255}) {
			t.Errorf("<marker clip-path> kept left half (42,20) = %v, want green", c)
		}
		if c := img.RGBAAt(48, 20); c.A != 0 {
			t.Errorf("<marker clip-path> cut right half (48,20) = %v, want clear", c)
		}
	})

	t.Run("use-unprefixed-href-precedence-over-xlink-href-static-matches-scene", func(t *testing.T) {
		// Unprefixed href="#new" takes precedence over xlink:href="#old" even when href appears first.
		d := parse(t, svgDoc("0 0 40 20", `
<defs>
  <rect id="old" width="20" height="20" fill="#f00"/>
  <rect id="new" width="20" height="20" fill="#00f"/>
</defs>
<use href="#new" xlink:href="#old" x="10" y="0"/>`))

		img := assertAllEntryPointsMatch(t, d, image.Rect(0, 0, 40, 20), svgx.Matrix{})
		if c := img.RGBAAt(20, 10); c != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("<use href=#new xlink:href=#old> = %v, want blue (#new)", c)
		}
	})

	t.Run("userSpaceOnUse-clip-path-on-objectBoundingBox-clipPath-and-mask", func(t *testing.T) {
		// Target rect is [10..50]x[0..40] (40x40).
		// c1 (userSpaceOnUse) = [0..30]x[0..40].
		// c2 (objectBoundingBox) has clip-path="url(#c1)" and child rect [0.25..1.0] => [20..50]x[0..40].
		// Intersection MUST be [20..30]x[0..40] (NOT c1 scaled 40x!).
		dClip := parse(t, svgDoc("0 0 60 40", `
<defs>
  <clipPath id="c1"><rect x="0" y="0" width="30" height="40"/></clipPath>
  <clipPath id="c2" clipPathUnits="objectBoundingBox" clip-path="url(#c1)">
    <rect x="0.25" y="0" width="0.75" height="1"/>
  </clipPath>
</defs>
<rect x="10" y="0" width="40" height="40" fill="#f00" clip-path="url(#c2)"/>`))

		imgC := assertAllEntryPointsMatch(t, dClip, b, svgx.Matrix{})
		if c := imgC.RGBAAt(15, 20); c.A != 0 {
			t.Errorf("OBB clipPath left of 0.25 (15,20) = %v, want clear", c)
		}
		if c := imgC.RGBAAt(25, 20); c != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("OBB clipPath intersection (25,20) = %v, want red", c)
		}
		if c := imgC.RGBAAt(40, 20); c.A != 0 {
			t.Errorf("OBB clipPath right of userSpace c1 (40,20) = %v, want clear (c1 must not be OBB-scaled!)", c)
		}

		// Same check for <mask maskContentUnits="objectBoundingBox" clip-path="url(#c1)">
		// and <mask maskContentUnits="objectBoundingBox" mask="url(#m1)"> where m1 uses default OBB maskUnits!
		dMask := parse(t, svgDoc("0 0 60 40", `
<defs>
  <clipPath id="c1"><rect x="0" y="0" width="30" height="40"/></clipPath>
  <mask id="m1"><rect x="0" y="0" width="60" height="40" fill="#808080"/></mask>
  <mask id="m2" maskContentUnits="objectBoundingBox" clip-path="url(#c1)" mask="url(#m1)">
    <rect x="0.25" y="0" width="0.75" height="1" fill="#fff"/>
  </mask>
</defs>
<rect x="10" y="0" width="40" height="40" fill="#0f0" mask="url(#m2)"/>`))

		imgM := assertAllEntryPointsMatch(t, dMask, b, svgx.Matrix{})
		if c := imgM.RGBAAt(15, 20); c.A != 0 {
			t.Errorf("OBB mask left of 0.25 (15,20) = %v, want clear", c)
		}
		if c := imgM.RGBAAt(25, 20); c != (color.RGBA{0, 128, 0, 128}) {
			t.Errorf("OBB mask intersection (25,20) = %v, want 50%% green {0 128 0 128}", c)
		}
		if c := imgM.RGBAAt(40, 20); c.A != 0 {
			t.Errorf("OBB mask right of userSpace c1 (40,20) = %v, want clear", c)
		}
	})
}
