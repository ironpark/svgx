// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"bytes"
	"image"
	"math"
	"testing"

	"golang.org/x/image/math/fixed"
)

func rasterizeSingleScannerAlpha(w, h int, p Path, m Matrix2D, nonZero bool) *image.Alpha {
	dst := image.NewAlpha(image.Rect(0, 0, w, h))
	s := NewScannerGV(w, h, nil, dst.Rect)
	s.DestAlpha = dst
	f := NewFiller(w, h, s)
	f.SetWinding(nonZero)
	ma := &MatrixAdder{Adder: f, M: m}
	p.AddTo(ma)
	f.Draw()
	return dst
}

func makeRectPath(x0, y0, x1, y1 float64, ccw bool) Path {
	var p Path
	p.Start(ToFixedP(x0, y0))
	if ccw {
		p.Line(ToFixedP(x0, y1))
		p.Line(ToFixedP(x1, y1))
		p.Line(ToFixedP(x1, y0))
	} else {
		p.Line(ToFixedP(x1, y0))
		p.Line(ToFixedP(x1, y1))
		p.Line(ToFixedP(x0, y1))
	}
	p.Stop(true)
	return p
}

func makeTriPath(x0, y0, x1, y1, x2, y2 float64) Path {
	var p Path
	p.Start(ToFixedP(x0, y0))
	p.Line(ToFixedP(x1, y1))
	p.Line(ToFixedP(x2, y2))
	p.Stop(true)
	return p
}

func TestUnionIdenticalShapesExactNoOverdarkening(t *testing.T) {
	const w, h = 64, 64

	var circle Path
	AddCircle(32.25, 31.75, 18.375, &circle)

	var roundRect Path
	AddRoundRect(10.25, 12.5, 52.75, 48.25, 7.5, 6.25, 0, RoundGap, &roundRect)

	var quadShape Path
	quadShape.Start(ToFixedP(8.25, 50.5))
	quadShape.QuadBezier(ToFixedP(32.5, 4.25), ToFixedP(56.75, 50.5))
	quadShape.Line(ToFixedP(32.125, 42.375))
	quadShape.Stop(true)

	cases := []struct {
		name string
		path Path
		m    Matrix2D
	}{
		{"subpixel-rect", makeRectPath(10.25, 11.375, 48.6875, 51.8125, false), Identity},
		{"tilted-triangle", makeTriPath(7.25, 9.5, 55.75, 22.25, 18.5, 54.75), Identity},
		{"circle-cubic", circle, Identity},
		{"rounded-rect", roundRect, Identity.Translate(32, 32).Rotate(0.37).Translate(-32, -32)},
		{"quad-bezier", quadShape, Identity},
	}

	u := NewUnionRasterizer(w, h)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			singleScanner := rasterizeSingleScannerAlpha(w, h, tc.path, tc.m, true)

			// 1 copy via UnionRasterizer.
			u.Reset(w, h)
			u.AddPath(tc.path, tc.m, true)
			singleUnion := image.NewAlpha(image.Rect(0, 0, w, h))
			u.Rasterize(singleUnion)

			// 2 identical copies via UnionRasterizer.
			u.Reset(w, h)
			u.AddPath(tc.path, tc.m, true)
			u.AddPath(tc.path, tc.m, true)
			doubleUnion := image.NewAlpha(image.Rect(0, 0, w, h))
			u.Rasterize(doubleUnion)

			// 5 identical copies via UnionRasterizer.
			u.Reset(w, h)
			for range 5 {
				u.AddPath(tc.path, tc.m, true)
			}
			fiveUnion := image.NewAlpha(image.Rect(0, 0, w, h))
			u.Rasterize(fiveUnion)

			// Sanity: confirm the shape actually has antialiased edge pixels.
			aaPixels := 0
			for _, a := range singleUnion.Pix {
				if a > 0 && a < 255 {
					aaPixels++
				}
			}
			if aaPixels == 0 {
				t.Fatalf("test shape %s produced zero antialiased edge pixels", tc.name)
			}

			// Exact equality: 2 and 5 identical copies must equal 1 copy bit-for-bit!
			if !bytes.Equal(doubleUnion.Pix, singleUnion.Pix) {
				t.Errorf("2 identical shapes differed from 1 shape (maxDiff=%d)", maxByteDiff(doubleUnion.Pix, singleUnion.Pix))
			}
			if !bytes.Equal(fiveUnion.Pix, singleUnion.Pix) {
				t.Errorf("5 identical shapes differed from 1 shape (maxDiff=%d)", maxByteDiff(fiveUnion.Pix, singleUnion.Pix))
			}

			// Must also agree with single-shape ScannerGV (no over-darkening!).
			if d := maxByteDiff(singleUnion.Pix, singleScanner.Pix); d > 1 {
				t.Errorf("single UnionRasterizer vs ScannerGV maxDiff = %d; want <= 1", d)
			}
			if d := maxByteDiff(doubleUnion.Pix, singleScanner.Pix); d > 1 {
				t.Errorf("double UnionRasterizer vs ScannerGV maxDiff = %d; want <= 1", d)
			}

			// Contrast: sequential ScannerGV SrcOver on 2 identical copies WOULD over-darken.
			seqOver := image.NewAlpha(image.Rect(0, 0, w, h))
			s := NewScannerGV(w, h, nil, seqOver.Rect)
			s.DestAlpha = seqOver
			f := NewFiller(w, h, s)
			f.SetWinding(true)
			ma := &MatrixAdder{Adder: f, M: tc.m}
			for range 2 {
				f.Clear()
				tc.path.AddTo(ma)
				f.Draw()
			}
			if maxByteDiff(seqOver.Pix, singleScanner.Pix) == 0 {
				t.Errorf("expected sequential SrcOver baseline to show AA over-darkening for %s", tc.name)
			}
		})
	}
}

func TestUnionOverlappingAntialiasedEdges(t *testing.T) {
	const w, h = 64, 64
	u := NewUnionRasterizer(w, h)

	// Two overlapping subpixel rects sharing left/right AA edges x=10.25 and x=30.75.
	r1 := makeRectPath(10.25, 10.375, 30.75, 40.5, false)
	r2 := makeRectPath(10.25, 25.5, 30.75, 55.625, false)
	merged := makeRectPath(10.25, 10.375, 30.75, 55.625, false)

	u.Reset(w, h)
	u.AddPath(r1, Identity, true)
	u.AddPath(r2, Identity, true)
	got := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got)

	u.Reset(w, h)
	u.AddPath(merged, Identity, true)
	want := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(want)

	if !bytes.Equal(got.Pix, want.Pix) {
		t.Errorf("overlapping subpixel rects differed from merged rect (maxDiff=%d)", maxByteDiff(got.Pix, want.Pix))
	}

	// Verify AA edge in overlap zone y=30 is exact (0.75 coverage on x=10, 0.75 on x=30).
	if a := got.AlphaAt(10, 30).A; a != want.AlphaAt(10, 30).A {
		t.Errorf("left AA edge (10,30) = %d; want %d", a, want.AlphaAt(10, 30).A)
	}
	if a := got.AlphaAt(30, 30).A; a != want.AlphaAt(30, 30).A {
		t.Errorf("right AA edge (30,30) = %d; want %d", a, want.AlphaAt(30, 30).A)
	}
}

func TestUnionOppositeWindingsNoCancellation(t *testing.T) {
	const w, h = 64, 64
	u := NewUnionRasterizer(w, h)

	// Identical CW and CCW subpixel rects: must NOT cancel!
	cw := makeRectPath(8.25, 9.5, 42.75, 44.25, false)
	ccw := makeRectPath(8.25, 9.5, 42.75, 44.25, true)

	u.Reset(w, h)
	u.AddPath(cw, Identity, true)
	wantSingle := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantSingle)

	u.Reset(w, h)
	u.AddPath(cw, Identity, true)
	u.AddPath(ccw, Identity, true)
	gotIdent := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotIdent)

	if !bytes.Equal(gotIdent.Pix, wantSingle.Pix) {
		t.Errorf("CW + identical CCW cancelled or differed (maxDiff=%d)", maxByteDiff(gotIdent.Pix, wantSingle.Pix))
	}

	// Partially overlapping CW and CCW rects: must equal merged rect bit-for-bit!
	cwLeft := makeRectPath(6.25, 10.5, 36.75, 45.25, false)
	ccwRight := makeRectPath(20.5, 10.5, 54.75, 45.25, true)
	merged := makeRectPath(6.25, 10.5, 54.75, 45.25, false)

	u.Reset(w, h)
	u.AddPath(cwLeft, Identity, true)
	u.AddPath(ccwRight, Identity, true)
	gotOverlap := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotOverlap)

	u.Reset(w, h)
	u.AddPath(merged, Identity, true)
	wantMerged := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantMerged)

	if !bytes.Equal(gotOverlap.Pix, wantMerged.Pix) {
		t.Errorf("overlapping CW + CCW differed from merged rect (maxDiff=%d)", maxByteDiff(gotOverlap.Pix, wantMerged.Pix))
	}
	if a := gotOverlap.AlphaAt(28, 25).A; a != 255 {
		t.Errorf("overlap interior (28,25) = %d; want 255", a)
	}
}

func TestUnionEvenOddAndMixedRules(t *testing.T) {
	const w, h = 64, 64
	u := NewUnionRasterizer(w, h)

	// 1. Two identical evenodd shapes must NOT XOR-cancel into empty!
	r := makeRectPath(10.25, 10.25, 45.75, 45.75, false)
	u.Reset(w, h)
	u.AddPath(r, Identity, false)
	wantOne := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantOne)

	u.Reset(w, h)
	u.AddPath(r, Identity, false)
	u.AddPath(r, Identity, false)
	gotTwoEO := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotTwoEO)

	if !bytes.Equal(gotTwoEO.Pix, wantOne.Pix) {
		t.Errorf("two identical evenodd shapes differed from single shape (maxDiff=%d)", maxByteDiff(gotTwoEO.Pix, wantOne.Pix))
	}

	// 2. Overlapping evenodd shapes must NOT carve an XOR hole in their overlap!
	rA := makeRectPath(5.25, 10.5, 35.75, 45.5, false)
	rB := makeRectPath(20.25, 10.5, 50.75, 45.5, false)
	rAB := makeRectPath(5.25, 10.5, 50.75, 45.5, false)

	u.Reset(w, h)
	u.AddPath(rA, Identity, false)
	u.AddPath(rB, Identity, false)
	gotOverlapEO := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotOverlapEO)

	u.Reset(w, h)
	u.AddPath(rAB, Identity, false)
	wantOverlapEO := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantOverlapEO)

	if !bytes.Equal(gotOverlapEO.Pix, wantOverlapEO.Pix) {
		t.Errorf("overlapping evenodd shapes differed from merged rect (maxDiff=%d)", maxByteDiff(gotOverlapEO.Pix, wantOverlapEO.Pix))
	}

	// 3. Even-odd ring (outer [4,60] with hole [14,50]) unioned with nonzero
	// square [24,40] inside the hole AND another nonzero square [42,56] crossing
	// the hole boundary: evenodd hole must be respected BEFORE unioning.
	var ring Path
	AddRect(4, 4, 60, 60, 0, &ring)
	AddRect(14, 14, 50, 50, 0, &ring)

	island := makeRectPath(24, 24, 36, 36, false)
	bridge := makeRectPath(42, 24, 56, 36, true) // CCW nonzero crossing ring boundary

	u.Reset(w, h)
	u.AddPath(ring, Identity, false)  // evenodd
	u.AddPath(island, Identity, true) // nonzero
	u.AddPath(bridge, Identity, true) // nonzero (CCW)
	mixed := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(mixed)

	checks := []struct {
		name string
		x, y int
		want uint8
	}{
		{"outside", 2, 2, 0},
		{"ring-wall", 8, 30, 255},
		{"hole-preserved", 18, 18, 0},
		{"hole-preserved-right", 40, 20, 0},
		{"island-in-hole", 30, 30, 255},
		{"bridge-in-hole", 45, 30, 255},
		{"bridge-overlap-ring", 53, 30, 255},
	}
	for _, c := range checks {
		if got := mixed.AlphaAt(c.x, c.y).A; got != c.want {
			t.Errorf("mixed evenodd+nonzero %s at (%d,%d) = %d; want %d", c.name, c.x, c.y, got, c.want)
		}
	}
}

func TestUnionTouchingSubpixelEdgesNoSeam(t *testing.T) {
	const w, h = 64, 64
	u := NewUnionRasterizer(w, h)

	// 1. Vertical shared subpixel edge at x = 20.375.
	left := makeRectPath(5.25, 6.5, 20.375, 48.75, false)
	right := makeRectPath(20.375, 6.5, 52.625, 48.75, false)
	whole := makeRectPath(5.25, 6.5, 52.625, 48.75, false)

	u.Reset(w, h)
	u.AddPath(left, Identity, true)
	u.AddPath(right, Identity, true)
	gotV := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotV)

	u.Reset(w, h)
	u.AddPath(whole, Identity, true)
	wantWhole := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantWhole)

	if !bytes.Equal(gotV.Pix, wantWhole.Pix) {
		t.Errorf("vertical subpixel touching rects differed from whole rect (maxDiff=%d)", maxByteDiff(gotV.Pix, wantWhole.Pix))
	}
	if a := gotV.AlphaAt(20, 25).A; a != 255 {
		t.Errorf("seam pixel (20,25) = %d; want 255", a)
	}

	// 2. Horizontal shared subpixel edge at y = 24.375.
	top := makeRectPath(5.25, 6.5, 52.625, 24.375, false)
	bot := makeRectPath(5.25, 24.375, 52.625, 48.75, true) // opposite winding too!

	u.Reset(w, h)
	u.AddPath(top, Identity, true)
	u.AddPath(bot, Identity, false) // evenodd + nonzero!
	gotH := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotH)

	if !bytes.Equal(gotH.Pix, wantWhole.Pix) {
		t.Errorf("horizontal subpixel touching rects differed from whole rect (maxDiff=%d)", maxByteDiff(gotH.Pix, wantWhole.Pix))
	}
	if a := gotH.AlphaAt(25, 24).A; a != 255 {
		t.Errorf("horizontal seam pixel (25,24) = %d; want 255", a)
	}

	// 3. Diagonal shared subpixel edge: two triangles tiling a tilted/subpixel rect.
	tri1 := makeTriPath(5.25, 6.5, 52.625, 6.5, 52.625, 48.75)
	tri2 := makeTriPath(5.25, 6.5, 52.625, 48.75, 5.25, 48.75)

	u.Reset(w, h)
	u.AddPath(tri1, Identity, true)
	u.AddPath(tri2, Identity, true)
	gotDiag := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotDiag)

	if !bytes.Equal(gotDiag.Pix, wantWhole.Pix) {
		t.Errorf("diagonal touching triangles differed from whole rect (maxDiff=%d)", maxByteDiff(gotDiag.Pix, wantWhole.Pix))
	}

	// 4. T-junction shared diagonal edge (left triangle + two right sub-triangles).
	midX, midY := (5.25+52.625)/2, (6.5+48.75)/2 // (28.9375, 27.625) exact 1/64ths
	triA := makeTriPath(5.25, 6.5, 52.625, 6.5, midX, midY)
	triB := makeTriPath(52.625, 6.5, 52.625, 48.75, midX, midY)

	u.Reset(w, h)
	u.AddPath(tri2, Identity, true)
	u.AddPath(triA, Identity, true)
	u.AddPath(triB, Identity, false)
	gotT := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotT)

	if !bytes.Equal(gotT.Pix, wantWhole.Pix) {
		t.Errorf("T-junction touching triangles differed from whole rect (maxDiff=%d)", maxByteDiff(gotT.Pix, wantWhole.Pix))
	}
}

func TestUnionCrossingPolygonsExactAnalyticArea(t *testing.T) {
	// Two crossing convex triangles: exact pixel coverage via inclusion-exclusion
	// area(A ∪ B) = area(A) + area(B) - area(A ∩ B).
	const w, h = 48, 48
	polyA := [][2]float64{{6.25, 8.5}, {42.75, 14.25}, {12.5, 41.75}}
	polyB := [][2]float64{{10.5, 6.25}, {39.25, 40.5}, {7.75, 33.25}}

	pA := makeTriPath(polyA[0][0], polyA[0][1], polyA[1][0], polyA[1][1], polyA[2][0], polyA[2][1])
	pB := makeTriPath(polyB[0][0], polyB[0][1], polyB[1][0], polyB[1][1], polyB[2][0], polyB[2][1])

	u := NewUnionRasterizer(w, h)
	u.AddPath(pA, Identity, true)
	u.AddPath(pB, Identity, true)
	got := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got)

	// Compute A ∩ B using Sutherland-Hodgman polygon intersection (both are CW in screen Y-down).
	inter := clipConvexPoly(polyA, polyB)

	worstErr := 0.0
	for y := range h {
		for x := range w {
			exact := pixelCoverage(polyA, float64(x), float64(y)) +
				pixelCoverage(polyB, float64(x), float64(y)) -
				pixelCoverage(inter, float64(x), float64(y))
			wantByte := covToAlphaByte(exact)
			gotByte := got.AlphaAt(x, y).A
			diff := math.Abs(float64(gotByte) - float64(wantByte))
			if diff > worstErr {
				worstErr = diff
			}
			if diff > 1 {
				t.Errorf("crossing triangles at (%d,%d): got %d, want %d (exact cov=%.6f)", x, y, gotByte, wantByte, exact)
			}
		}
	}
	t.Logf("crossing triangles max byte diff vs exact analytic area: %.0f", worstErr)
}

// clipConvexPoly returns the intersection of two CW (in screen Y-down) convex polygons.
func clipConvexPoly(subject, clip [][2]float64) [][2]float64 {
	out := append([][2]float64(nil), subject...)
	for i := range clip {
		if len(out) == 0 {
			return nil
		}
		c1 := clip[i]
		c2 := clip[(i+1)%len(clip)]
		// Inside half-plane for CW in Y-down: cross(c2-c1, p-c1) >= 0.
		inside := func(p [2]float64) bool {
			return (c2[0]-c1[0])*(p[1]-c1[1])-(c2[1]-c1[1])*(p[0]-c1[0]) >= 0
		}
		intersect := func(a, b [2]float64) [2]float64 {
			dcx, dcy := c2[0]-c1[0], c2[1]-c1[1]
			dpx, dpy := b[0]-a[0], b[1]-a[1]
			denom := dcx*dpy - dcy*dpx
			if denom == 0 {
				return a
			}
			t := ((c1[0]-a[0])*dcy - (c1[1]-a[1])*dcx) / (-denom)
			return [2]float64{a[0] + t*dpx, a[1] + t*dpy}
		}
		var next [][2]float64
		for j, b := range out {
			a := out[(j+len(out)-1)%len(out)]
			inA, inB := inside(a), inside(b)
			switch {
			case inA && inB:
				next = append(next, b)
			case inA:
				next = append(next, intersect(a, b))
			case inB:
				next = append(next, intersect(a, b), b)
			}
		}
		out = next
	}
	return out
}

func TestUnionPerChildClipRectAndClipMask(t *testing.T) {
	const w, h = 64, 64
	u := NewUnionRasterizer(w, h)

	// 1. Child with ClipRect: big square [0,60] clipped to [10,30]x[10,30],
	// unioned with unclipped square [20,50]x[10,30].
	big := makeRectPath(0, 0, 60, 60, false)
	right := makeRectPath(20, 10, 50, 30, false)
	wantRect := makeRectPath(10, 10, 50, 30, false)

	u.Reset(w, h)
	u.AddPathClipped(big, Identity, true, image.Rect(10, 10, 30, 30), nil)
	u.AddPath(right, Identity, true)
	got := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got)

	u.Reset(w, h)
	u.AddPath(wantRect, Identity, true)
	want := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(want)

	if !bytes.Equal(got.Pix, want.Pix) {
		t.Errorf("per-child ClipRect union differed from expected rect (maxDiff=%d)", maxByteDiff(got.Pix, want.Pix))
	}

	// 2. U-shape wrapping around ClipRect (must produce all-zero mask!).
	var uShape Path
	AddRect(0, 0, 10, 60, 0, &uShape)
	AddRect(50, 0, 60, 60, 0, &uShape)
	AddRect(0, 50, 60, 60, 0, &uShape)
	u.Reset(w, h)
	u.AddPathClipped(uShape, Identity, true, image.Rect(20, 10, 40, 40), nil)
	gotU := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(gotU)
	for i, a := range gotU.Pix {
		if a != 0 {
			t.Fatalf("U-shape clipped to empty notch had non-zero alpha %d at idx %d", a, i)
		}
	}

	// 3. Per-child ClipMask: two identical circles sharing the SAME ClipMask
	// must produce the EXACT same alpha as one circle with that ClipMask (zero over-darkening!).
	var c Path
	AddCircle(32.25, 32.25, 20.5, &c)
	subMask := rasterizeSingleScannerAlpha(w, h, makeRectPath(15.5, 10.5, 48.5, 50.5, false), Identity, true)

	u.Reset(w, h)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask)
	oneMasked := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(oneMasked)

	u.Reset(w, h)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask)
	twoMasked := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(twoMasked)

	if !bytes.Equal(twoMasked.Pix, oneMasked.Pix) {
		t.Errorf("two identical children sharing ClipMask differed from one (maxDiff=%d)", maxByteDiff(twoMasked.Pix, oneMasked.Pix))
	}

	// 4. Unmasked child + masked child overlapping where mask==255: ZERO over-darkening!
	u.Reset(w, h)
	u.AddPath(c, Identity, true)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask)
	unmaskedPlusMasked := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(unmaskedPlusMasked)

	u.Reset(w, h)
	u.AddPath(c, Identity, true)
	justCircle := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(justCircle)

	if !bytes.Equal(unmaskedPlusMasked.Pix, justCircle.Pix) {
		t.Errorf("circle ∪ (circle ∩ mask) differed from circle (maxDiff=%d)", maxByteDiff(unmaskedPlusMasked.Pix, justCircle.Pix))
	}

	// 5. Two distinct ClipMasks on overlapping children: inside both masks (255)
	// must still produce exact geometric union without over-darkening.
	subMask2 := rasterizeSingleScannerAlpha(w, h, makeRectPath(10.5, 15.5, 52.5, 48.5, false), Identity, true)
	u.Reset(w, h)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask)
	u.AddPathClipped(c, Identity, true, image.Rectangle{}, subMask2)
	twoDistinctMasks := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(twoDistinctMasks)

	// Inside intersection of subMask and subMask2 (e.g. y in [18..46], x in [18..46]),
	// twoDistinctMasks must match justCircle bit-for-bit!
	for y := 18; y <= 46; y++ {
		for x := 18; x <= 46; x++ {
			if g, wantA := twoDistinctMasks.AlphaAt(x, y).A, justCircle.AlphaAt(x, y).A; g != wantA {
				t.Fatalf("two distinct masks at (%d,%d) = %d; want %d", x, y, g, wantA)
			}
		}
	}

	// 6. Verifier regression cases for multi-mask rows (numMasks >= 2):
	// Shape C has an exact 0.5 AA edge along column x=10 (rect [10.5, 25] x [10, 30]).
	shapeC := makeRectPath(10.5, 10, 25, 30, false)
	u.Reset(w, h)
	u.AddPath(shapeC, Identity, true)
	wantC := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(wantC)
	edgeC := wantC.AlphaAt(10, 20).A
	if edgeC < 126 || edgeC > 128 {
		t.Fatalf("expected ~50%% AA edge for shapeC at (10,20), got %d", edgeC)
	}

	fillAlphaConst := func(r image.Rectangle, v uint8) *image.Alpha {
		m := image.NewAlpha(r)
		for i := range m.Pix {
			m.Pix[i] = v
		}
		return m
	}

	// 6a. Child 1 (C, M1=255) + Child 2 (C, M2=128): (C∩M1)∪(C∩M2) == C (exact 0.5, no over-darkening to 0.625).
	mFull := fillAlphaConst(image.Rect(0, 0, w, h), 255)
	mHalf := fillAlphaConst(image.Rect(0, 0, w, h), 128)
	u.Reset(w, h)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, mFull)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, mHalf)
	got6a := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6a)
	if !bytes.Equal(got6a.Pix, wantC.Pix) {
		t.Errorf("case 6a (M1=255, M2=128 on identical C): got (10,20)=%d want %d (maxDiff=%d)",
			got6a.AlphaAt(10, 20).A, edgeC, maxByteDiff(got6a.Pix, wantC.Pix))
	}

	// 6b. Child 1 (C, M1=255) + Child 2 (C, M2=255) + Child 3 (disjoint rect [40,55] with M3=0 at C, M3=255 at [40,55]).
	m1 := fillAlphaConst(image.Rect(0, 0, 35, h), 255)
	m2 := fillAlphaConst(image.Rect(0, 0, 35, h), 255)
	m3 := fillAlphaConst(image.Rect(38, 0, w, h), 255)
	disjoint := makeRectPath(40.5, 10, 55, 30, false)
	u.Reset(w, h)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m1)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m2)
	u.AddPathClipped(disjoint, Identity, true, image.Rectangle{}, m3)
	got6b := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6b)
	if g := got6b.AlphaAt(10, 20).A; g != edgeC {
		t.Errorf("case 6b (disjoint M3=0 on same row): at (10,20) got %d; want %d", g, edgeC)
	}
	if g := got6b.AlphaAt(40, 20).A; g != edgeC {
		t.Errorf("case 6b (disjoint child 3 AA edge): at (40,20) got %d; want %d", g, edgeC)
	}
	if g := got6b.AlphaAt(48, 20).A; g != 255 {
		t.Errorf("case 6b (disjoint child 3 interior): at (48,20) got %d; want 255", g)
	}

	// 6c. Child 1 (C, M1=255) + Child 2 (C, M2=255) + Child 3 (overlapping rect [0,55] covering C's pixel,
	// with M3=0 at C's pixel and M3=255 on x>=38): C must NOT over-darken AND child 3 must NOT leak at x=10!
	coverAll := makeRectPath(0, 10, 55, 30, false)
	u.Reset(w, h)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m1)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m2)
	u.AddPathClipped(coverAll, Identity, true, image.Rectangle{}, m3)
	got6c := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6c)
	if g := got6c.AlphaAt(10, 20).A; g != edgeC {
		t.Errorf("case 6c (overlapping child 3 with M3=0 at C): at (10,20) got %d; want %d", g, edgeC)
	}
	if g := got6c.AlphaAt(5, 20).A; g != 0 {
		t.Errorf("case 6c (outside C where M3=0): at (5,20) got %d; want 0", g)
	}
	if g := got6c.AlphaAt(45, 20).A; g != 255 {
		t.Errorf("case 6c (where M3=255): at (45,20) got %d; want 255", g)
	}

	// 6d. Two partial masks (M1=200, M2=200) on identical C: monotonicity guarantees alpha <= edgeC!
	m200a := fillAlphaConst(image.Rect(0, 0, w, h), 200)
	m200b := fillAlphaConst(image.Rect(0, 0, w, h), 200)
	u.Reset(w, h)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m200a)
	u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, m200b)
	got6d := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6d)
	if g := got6d.AlphaAt(10, 20).A; g > edgeC {
		t.Errorf("case 6d (two partial masks on C): got %d > upper bound %d", g, edgeC)
	}

	// 6e. Multi-partial continuity: base covers left half of col 10 ([10, 10.5]),
	// partial child 1 covers right half ([10.5, 11]) with M1=254, partial child 2 with M2=1.
	// Total at (10,20) must be ~254 (not double-damped down to ~191!).
	baseHalf := makeRectPath(5, 10, 10.5, 30, false)
	rightHalf := makeRectPath(10.5, 10, 20, 30, false)
	m254 := fillAlphaConst(image.Rect(0, 0, w, h), 254)
	m1Byte := fillAlphaConst(image.Rect(0, 0, w, h), 1)
	u.Reset(w, h)
	u.AddPath(baseHalf, Identity, true)
	u.AddPathClipped(rightHalf, Identity, true, image.Rectangle{}, m254)
	u.AddPathClipped(rightHalf, Identity, true, image.Rectangle{}, m1Byte)
	got6e := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6e)
	if g := got6e.AlphaAt(10, 20).A; g < 253 {
		t.Errorf("case 6e (multi-partial continuity): at (10,20) got %d; want >= 253", g)
	}

	// 6f. Fallback path (>63 distinct masks): 70 distinct masks on identical C must
	// stay bounded and never exceed edgeC.
	u.Reset(w, h)
	for range 70 {
		u.AddPathClipped(shapeC, Identity, true, image.Rectangle{}, fillAlphaConst(image.Rect(0, 0, w, h), 200))
	}
	got6f := image.NewAlpha(image.Rect(0, 0, w, h))
	u.Rasterize(got6f)
	if g := got6f.AlphaAt(10, 20).A; g > edgeC || g == 0 {
		t.Errorf("case 6f (>63 masks fallback): at (10,20) got %d; want in (0, %d]", g, edgeC)
	}
}

func TestUnionSubImageBoundsBeginShapeAndReuse(t *testing.T) {
	// Test BeginShape Adder, tight Bounds, sub-image Rasterize (preserving border),
	// and zero-alloc steady-state reuse.
	u := NewUnionRasterizer(100, 100)
	a1 := u.BeginShape(true)
	AddCircle(30.5, 30.5, 10, a1)
	a2 := u.BeginShape(false)
	AddRect(25, 25, 45, 45, 0, a2)

	if u.Len() != 2 {
		t.Fatalf("Len() = %d; want 2", u.Len())
	}
	b := u.Bounds()
	if !b.In(image.Rect(20, 20, 46, 46)) || b.Empty() {
		t.Fatalf("unexpected Bounds() = %v", b)
	}

	// Sub-image inside a 100x100 parent pre-filled with 0xAA sentinel.
	parent := image.NewAlpha(image.Rect(0, 0, 100, 100))
	for i := range parent.Pix {
		parent.Pix[i] = 0xAA
	}
	sub := parent.SubImage(image.Rect(15, 15, 55, 55)).(*image.Alpha)
	u.Rasterize(sub)

	// Verify border outside sub.Rect is untouched (0xAA).
	for y := range 100 {
		for x := range 100 {
			if !(image.Pt(x, y)).In(sub.Rect) {
				if v := parent.AlphaAt(x, y).A; v != 0xAA {
					t.Fatalf("pixel (%d,%d) outside sub-image clobbered: got %#x, want 0xAA", x, y, v)
				}
			}
		}
	}
	// Verify pixels inside sub.Rect but outside shapes were cleared to 0.
	if v := sub.AlphaAt(16, 16).A; v != 0 {
		t.Errorf("sub-image empty corner (16,16) = %d; want 0", v)
	}
	// Verify interior of union is 255.
	if v := sub.AlphaAt(30, 30).A; v != 255 {
		t.Errorf("sub-image interior (30,30) = %d; want 255", v)
	}

	// Verify steady-state reuse allocates 0 bytes.
	p1 := makeRectPath(10.25, 10.25, 40.75, 40.75, false)
	p2 := makeTriPath(20.5, 5.25, 55.75, 30.5, 15.25, 50.75)
	dst := image.NewAlpha(image.Rect(0, 0, 64, 64))
	runOnce := func() {
		u.Reset(64, 64)
		u.AddPath(p1, Identity, true)
		u.AddPath(p2, Identity, false)
		u.Rasterize(dst)
	}
	runOnce() // warm up
	allocs := testing.AllocsPerRun(50, runOnce)
	if allocs > 0 {
		t.Errorf("steady-state UnionRasterizer reuse did %.1f allocs/run; want 0", allocs)
	}

	u.Release()
	runOnce() // must still work cleanly after Release!
	if dst.AlphaAt(30, 30).A != 255 {
		t.Errorf("after Release, interior (30,30) = %d; want 255", dst.AlphaAt(30, 30).A)
	}
}

func TestUnionAdversarialAndFallbackBounded(t *testing.T) {
	u := NewUnionRasterizer(64, 64)
	dst := image.NewAlpha(image.Rect(0, 0, 64, 64))

	// 1. NaN / Inf matrices must be skipped safely.
	r := makeRectPath(10, 10, 30, 30, false)
	u.AddPath(r, Matrix2D{A: math.NaN(), D: 1}, true)
	u.AddPath(r, Matrix2D{A: math.Inf(1), D: 1}, true)
	u.Rasterize(dst)
	for i, a := range dst.Pix {
		if a != 0 {
			t.Fatalf("NaN/Inf matrix produced non-zero alpha %d at %d", a, i)
		}
	}

	// 2. Truncated / invalid Path opcodes must not panic.
	bad := Path{fixed.Int26_6(PathMoveTo), 10, fixed.Int26_6(PathCubicTo), 1}
	u.Reset(64, 64)
	u.AddPath(bad, Identity, true)
	u.AddPath(Path{fixed.Int26_6(99)}, Identity, true)
	u.Rasterize(dst)

	// 3. Nil / empty dst, empty BeginShapeClipped, and negative bounds must not panic.
	u.Reset(64, 64)
	emptyAdder := u.BeginShapeClipped(true, image.Rect(5, 5, 5, 5), nil)
	AddCircle(20, 20, 10, emptyAdder)
	emptyMaskAdder := u.BeginShapeClipped(true, image.Rectangle{}, image.NewAlpha(image.Rect(0, 0, 0, 0)))
	AddRect(0, 0, 30, 30, 0, emptyMaskAdder)
	if u.Len() != 0 {
		t.Fatalf("empty clipped shapes produced Len() = %d; want 0", u.Len())
	}
	u.Rasterize(dst)

	u.Reset(-10, -5)
	u.AddPath(r, Identity, true)
	u.Rasterize(nil)
	u.Rasterize(dst)

	// 4. Pathological 1-row starburst (>300 crossings inside ONE single pixel row!)
	// must hit the stratified fallback cleanly with bounded work and valid coverage.
	u.Reset(64, 64)
	for i := range 40 {
		x0 := 2.0 + float64(i)*1.4
		x1 := 60.0 - float64(i)*1.4
		p := makeTriPath(x0, 10.0, x0+0.8, 10.0, x1, 11.0)
		u.AddPath(p, Identity, true)
	}
	u.Rasterize(dst)
	// Row 10 must have substantial coverage, and rows 9 and 11 must be 0.
	nonZeroRow10 := 0
	for x := range 64 {
		if dst.AlphaAt(x, 10).A > 0 {
			nonZeroRow10++
		}
		if dst.AlphaAt(x, 9).A != 0 || dst.AlphaAt(x, 11).A != 0 {
			t.Fatalf("unexpected leakage outside row 10 at x=%d", x)
		}
	}
	if nonZeroRow10 == 0 {
		t.Errorf("fallback row 10 produced zero coverage")
	}

	// 5. Huge offscreen geometry crossing left/right of window.
	u.Reset(32, 32)
	huge := makeRectPath(-100000, -100000, 100000, 100000, false)
	u.AddPath(huge, Identity, true)
	small := image.NewAlpha(image.Rect(0, 0, 32, 32))
	u.Rasterize(small)
	for i, a := range small.Pix {
		if a != 255 {
			t.Fatalf("huge covering rect at idx %d = %d; want 255", i, a)
		}
	}
}

func BenchmarkUnionTwoCircles64(b *testing.B) {
	var c1, c2 Path
	AddCircle(26.25, 32.5, 20.25, &c1)
	AddCircle(38.75, 32.5, 20.25, &c2)
	u := NewUnionRasterizer(64, 64)
	dst := image.NewAlpha(image.Rect(0, 0, 64, 64))
	// Warm up
	u.Reset(64, 64)
	u.AddPath(c1, Identity, true)
	u.AddPath(c2, Identity, true)
	u.Rasterize(dst)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		u.Reset(64, 64)
		u.AddPath(c1, Identity, true)
		u.AddPath(c2, Identity, true)
		u.Rasterize(dst)
	}
}
