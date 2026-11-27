// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"image"
	"math"
	"math/bits"
	"slices"

	"golang.org/x/image/math/fixed"
)

const (
	// maxUnionCurveSubdiv bounds Bezier flattening segments per curve so
	// extreme coordinates cannot exhaust CPU or memory.
	maxUnionCurveSubdiv = 4096
	// maxUnionEdges bounds total flattened edges accepted by one UnionRasterizer.
	maxUnionEdges = 1 << 20
	// maxRowBreakpoints and maxRowCrossings bound exact analytic slab work per
	// pixel row before falling back to stratified sub-scanlines for that row.
	maxRowBreakpoints = 256
	maxRowCrossings   = 256
	// maxRowSubsetSweeps bounds distinct mask-subset sweeps per row when
	// multiple child clipMasks overlap on the same scanline.
	maxRowSubsetSweeps = 32
	// allGroupsMask selects all shape mask groups in rasterizeRowCells.
	allGroupsMask = ^uint64(0)
	// fallbackSubScanlines is the vertical supersampling count used only when a
	// single pathological pixel row exceeds the exact slab thresholds.
	fallbackSubScanlines = 32
	// unionCoincidentEps merges collinear / shared edges within 1e-11 pixels
	// (six orders of magnitude finer than 16-bit alpha resolution).
	unionCoincidentEps = 1e-11
	// unionMinSlabHeight skips degenerate zero-height slabs.
	unionMinSlabHeight = 1e-12
	// maxRetainedUnionCap caps reusable buffer capacities dropped by Release.
	maxRetainedUnionCap = 8192
)

type unionShape struct {
	evenOdd   bool
	hasClip   bool
	clipRect  image.Rectangle
	clipMask  *image.Alpha
	maskGroup int32 // 0 = unmasked, 1..G = distinct non-nil clipMask index
}

type unionRawEdge struct {
	x0, y0  float64
	x1, y1  float64
	shapeID int32
	dir     int8
}

type unionClippedEdge struct {
	x0, y0   float64
	x1, y1   float64
	dxdy     float64
	shapeID  int32
	dir      int8
	leftEdge bool
}

func (e *unionClippedEdge) evalX(y float64) float64 {
	if y <= e.y0 {
		return e.x0
	}
	if y >= e.y1 {
		return e.x1
	}
	// Explicit float64(...) around product prevents FMA drift across architectures.
	x := e.x0 + float64((y-e.y0)*e.dxdy)
	lo, hi := e.x0, e.x1
	if lo > hi {
		lo, hi = hi, lo
	}
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

type unionSpanEdge struct {
	xa, xb  float64
	edgeIdx int32
	shapeID int32
	dir     int8
}

type unionLeftSpan struct {
	shapeID int32
	dir     int8
}

type unionSampleEdge struct {
	x       float64
	shapeID int32
	dir     int8
}

// UnionRasterizer computes the exact geometric union coverage of multiple
// paths (each with its own fill rule and optional clip rect/mask) into an
// *image.Alpha buffer without antialiased edge over-darkening.
//
// Each child shape's fill rule (nonzero or evenodd) is evaluated independently
// before unioning across shapes, so overlapping opposite-winding or evenodd
// shapes never cancel or carve XOR holes, and touching shapes sharing a
// subpixel edge union seamlessly without seams.
//
// It is designed to be reused across frames via Reset.
type UnionRasterizer struct {
	width, height int

	shapes          []unionShape
	rawEdges        []unionRawEdge
	maskPtrs        []*image.Alpha // index g-1 holds mask for maskGroup g (g >= 1)
	hasBaseShapes   bool
	boundsValid     bool
	minX, minY      float64
	maxX, maxY      float64
	openShapeActive bool
	shapeAdder      unionShapeAdder

	// Current shape ingestion state.
	curShapeID  int32
	curEdgeBase int
	curMaskBase int
	curFirst    fixed.Point26_6
	curPen      fixed.Point26_6
	curHasSub   bool
	curBoundsOK bool
	curMinX     float64
	curMinY     float64
	curMaxX     float64
	curMaxY     float64

	// Scratch buffers reused across Rasterize calls.
	clipped   []unionClippedEdge
	rowHead   []int32
	edgeNext  []int32
	active    []int32
	yBreaks   []float64
	subYs     []float64
	spans     []unionSpanEdge
	invBuf    []unionSpanEdge
	slabBuf   []unionSpanEdge
	leftSpans []unionLeftSpan
	samples   []unionSampleEdge
	winding   []int32
	touched   []int32
	rowCells  []float64
	baseCov   []float64
	combCov   []float64
	accCov    []float64
	allCov    []float64
	partProd  []float64
	fullBits  []uint64
	nzBits    []uint64
	doneBits  []bool
	activeGrp []bool
}

type unionShapeAdder struct {
	u *UnionRasterizer
}

func (a *unionShapeAdder) Start(p fixed.Point26_6) {
	u := a.u
	if u.curHasSub && u.curPen != u.curFirst {
		u.emitSegment(u.curPen, u.curFirst)
	}
	u.curFirst = p
	u.curPen = p
	u.curHasSub = true
}

func (a *unionShapeAdder) Line(b fixed.Point26_6) {
	u := a.u
	if !u.curHasSub {
		u.curFirst = fixed.Point26_6{}
		u.curPen = fixed.Point26_6{}
		u.curHasSub = true
	}
	u.emitSegment(u.curPen, b)
	u.curPen = b
}

func (a *unionShapeAdder) QuadBezier(b, c fixed.Point26_6) {
	u := a.u
	if !u.curHasSub {
		u.curFirst = fixed.Point26_6{}
		u.curPen = fixed.Point26_6{}
		u.curHasSub = true
	}
	u.flattenQuad(u.curPen, b, c)
}

func (a *unionShapeAdder) CubeBezier(b, c, d fixed.Point26_6) {
	u := a.u
	if !u.curHasSub {
		u.curFirst = fixed.Point26_6{}
		u.curPen = fixed.Point26_6{}
		u.curHasSub = true
	}
	u.flattenCubic(u.curPen, b, c, d)
}

func (a *unionShapeAdder) Stop(closeLoop bool) {
	u := a.u
	if u.curHasSub && u.curPen != u.curFirst {
		u.emitSegment(u.curPen, u.curFirst)
		u.curPen = u.curFirst
	}
}

// NewUnionRasterizer returns a reusable UnionRasterizer configured for the
// target pixel dimensions [0, width) x [0, height).
func NewUnionRasterizer(width, height int) *UnionRasterizer {
	u := &UnionRasterizer{}
	u.Reset(width, height)
	return u
}

// Reset clears any accumulated shapes and sets target pixel bounds to
// [0, width) x [0, height), reusing internal buffers.
func (u *UnionRasterizer) Reset(width, height int) {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	u.width = width
	u.height = height
	clear(u.shapes)
	u.shapes = u.shapes[:0]
	u.rawEdges = u.rawEdges[:0]
	clear(u.maskPtrs)
	u.maskPtrs = u.maskPtrs[:0]
	u.hasBaseShapes = false
	u.boundsValid = false
	u.minX, u.minY, u.maxX, u.maxY = 0, 0, 0, 0
	u.openShapeActive = false
	u.curHasSub = false
	u.shapeAdder.u = u
}

// Release frees oversized scratch buffers so a pooled UnionRasterizer does not
// pin large allocations between renders.
func (u *UnionRasterizer) Release() {
	u.Reset(0, 0)
	if cap(u.shapes) > 256 {
		u.shapes = nil
	}
	if cap(u.rawEdges) > maxRetainedUnionCap {
		u.rawEdges = nil
	}
	if cap(u.maskPtrs) > 32 {
		u.maskPtrs = nil
	}
	if cap(u.clipped) > maxRetainedUnionCap {
		u.clipped = nil
	}
	if cap(u.rowHead) > maxRetainedUnionCap {
		u.rowHead = nil
	}
	if cap(u.edgeNext) > maxRetainedUnionCap {
		u.edgeNext = nil
	}
	if cap(u.active) > maxRetainedUnionCap {
		u.active = nil
	}
	if cap(u.yBreaks) > 1024 {
		u.yBreaks = nil
	}
	if cap(u.subYs) > 1024 {
		u.subYs = nil
	}
	if cap(u.spans) > 1024 {
		u.spans = nil
	}
	if cap(u.invBuf) > 1024 {
		u.invBuf = nil
	}
	if cap(u.slabBuf) > 1024 {
		u.slabBuf = nil
	}
	if cap(u.leftSpans) > 1024 {
		u.leftSpans = nil
	}
	if cap(u.samples) > 1024 {
		u.samples = nil
	}
	if cap(u.winding) > 1024 {
		u.winding = nil
	}
	if cap(u.touched) > 1024 {
		u.touched = nil
	}
	if cap(u.rowCells) > maxRetainedUnionCap {
		u.rowCells = nil
	}
	if cap(u.baseCov) > maxRetainedUnionCap {
		u.baseCov = nil
	}
	if cap(u.combCov) > maxRetainedUnionCap {
		u.combCov = nil
	}
	if cap(u.accCov) > maxRetainedUnionCap {
		u.accCov = nil
	}
	if cap(u.allCov) > maxRetainedUnionCap {
		u.allCov = nil
	}
	if cap(u.partProd) > maxRetainedUnionCap {
		u.partProd = nil
	}
	if cap(u.fullBits) > maxRetainedUnionCap {
		u.fullBits = nil
	}
	if cap(u.nzBits) > maxRetainedUnionCap {
		u.nzBits = nil
	}
	if cap(u.doneBits) > maxRetainedUnionCap {
		u.doneBits = nil
	}
	if cap(u.activeGrp) > 64 {
		u.activeGrp = nil
	}
}

// Len returns the number of non-empty shapes accumulated.
func (u *UnionRasterizer) Len() int {
	u.finishOpenShape()
	return len(u.shapes)
}

// Bounds returns the tight integer pixel bounding rectangle of all added
// shapes, clamped to [0, width) x [0, height).
func (u *UnionRasterizer) Bounds() image.Rectangle {
	u.finishOpenShape()
	if !u.boundsValid || u.width <= 0 || u.height <= 0 {
		return image.Rectangle{}
	}
	x0 := clampIntFloat(math.Floor(u.minX), 0, u.width)
	y0 := clampIntFloat(math.Floor(u.minY), 0, u.height)
	x1 := clampIntFloat(math.Ceil(u.maxX), 0, u.width)
	y1 := clampIntFloat(math.Ceil(u.maxY), 0, u.height)
	if x0 >= x1 || y0 >= y1 {
		return image.Rectangle{}
	}
	return image.Rect(x0, y0, x1, y1)
}

func clampIntFloat(v float64, lo, hi int) int {
	if math.IsNaN(v) || v <= float64(lo) {
		return lo
	}
	if v >= float64(hi) {
		return hi
	}
	return int(v)
}

func isFiniteMatrix(m Matrix2D) bool {
	return !(math.IsNaN(m.A) || math.IsInf(m.A, 0) ||
		math.IsNaN(m.B) || math.IsInf(m.B, 0) ||
		math.IsNaN(m.C) || math.IsInf(m.C, 0) ||
		math.IsNaN(m.D) || math.IsInf(m.D, 0) ||
		math.IsNaN(m.E) || math.IsInf(m.E, 0) ||
		math.IsNaN(m.F) || math.IsInf(m.F, 0))
}

// BeginShape starts a new shape with the given fill rule (true = nonzero,
// false = evenodd) and returns an Adder for feeding geometry directly in pixel
// 26.6 fixed-point space. Subpaths are closed automatically.
func (u *UnionRasterizer) BeginShape(useNonZeroWinding bool) Adder {
	return u.BeginShapeClipped(useNonZeroWinding, image.Rectangle{}, nil)
}

// BeginShapeClipped is like BeginShape, additionally clipping this shape by an
// optional clipRect (zero Rectangle means unclipped) and an optional clipMask
// (nil means unmasked) before unioning with sibling shapes.
func (u *UnionRasterizer) BeginShapeClipped(useNonZeroWinding bool, clipRect image.Rectangle, clipMask *image.Alpha) Adder {
	u.finishOpenShape()
	u.shapeAdder.u = u
	u.startShapeInternal(useNonZeroWinding, clipRect, clipMask)
	return &u.shapeAdder
}

// AddPath transforms p by m, flattens curves identically to Filler, and adds
// it as a child shape in the union with the given fill rule (true = nonzero,
// false = evenodd).
func (u *UnionRasterizer) AddPath(p Path, m Matrix2D, useNonZeroWinding bool) {
	u.AddPathClipped(p, m, useNonZeroWinding, image.Rectangle{}, nil)
}

// AddPathClipped is like AddPath, additionally clipping this child shape by an
// optional clipRect (zero Rectangle means unclipped) and an optional clipMask
// (nil means unmasked) before unioning with sibling shapes.
func (u *UnionRasterizer) AddPathClipped(p Path, m Matrix2D, useNonZeroWinding bool, clipRect image.Rectangle, clipMask *image.Alpha) {
	u.finishOpenShape()
	if len(p) == 0 || !isFiniteMatrix(m) {
		return
	}
	if !u.startShapeInternal(useNonZeroWinding, clipRect, clipMask) {
		return
	}
	for i := 0; i < len(p); {
		switch PathCommand(p[i]) {
		case PathMoveTo:
			if i+3 > len(p) {
				i = len(p)
				break
			}
			u.shapeAdder.Start(m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]}))
			i += 3
		case PathLineTo:
			if i+3 > len(p) {
				i = len(p)
				break
			}
			u.shapeAdder.Line(m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]}))
			i += 3
		case PathQuadTo:
			if i+5 > len(p) {
				i = len(p)
				break
			}
			u.shapeAdder.QuadBezier(
				m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]}),
				m.TFixed(fixed.Point26_6{X: p[i+3], Y: p[i+4]}),
			)
			i += 5
		case PathCubicTo:
			if i+7 > len(p) {
				i = len(p)
				break
			}
			u.shapeAdder.CubeBezier(
				m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]}),
				m.TFixed(fixed.Point26_6{X: p[i+3], Y: p[i+4]}),
				m.TFixed(fixed.Point26_6{X: p[i+5], Y: p[i+6]}),
			)
			i += 7
		case PathClose:
			u.shapeAdder.Stop(true)
			i++
		default:
			i = len(p)
		}
	}
	u.finishOpenShape()
}

func (u *UnionRasterizer) startShapeInternal(useNonZeroWinding bool, clipRect image.Rectangle, clipMask *image.Alpha) bool {
	u.shapeAdder.u = u
	hasClip := clipRect != (image.Rectangle{})
	effClip := clipRect
	if clipMask != nil {
		if clipMask.Rect.Empty() {
			// Masked by an empty alpha image -> empty shape.
			u.openShapeActive = false
			return false
		}
		if hasClip {
			effClip = effClip.Intersect(clipMask.Rect)
		} else {
			effClip = clipMask.Rect
			hasClip = true
		}
	}
	if hasClip && effClip.Empty() {
		u.openShapeActive = false
		return false
	}
	u.curMaskBase = len(u.maskPtrs)
	var mg int32
	if clipMask != nil {
		found := false
		for idx, existing := range u.maskPtrs {
			if existing == clipMask {
				mg = int32(idx + 1)
				found = true
				break
			}
		}
		if !found {
			u.maskPtrs = append(u.maskPtrs, clipMask)
			mg = int32(len(u.maskPtrs))
		}
	}
	u.curShapeID = int32(len(u.shapes))
	u.shapes = append(u.shapes, unionShape{
		evenOdd:   !useNonZeroWinding,
		hasClip:   hasClip,
		clipRect:  effClip,
		clipMask:  clipMask,
		maskGroup: mg,
	})
	u.curEdgeBase = len(u.rawEdges)
	u.curFirst = fixed.Point26_6{}
	u.curPen = fixed.Point26_6{}
	u.curHasSub = false
	u.curBoundsOK = false
	u.curMinX, u.curMinY, u.curMaxX, u.curMaxY = 0, 0, 0, 0
	u.openShapeActive = true
	return true
}

func (u *UnionRasterizer) finishOpenShape() {
	if !u.openShapeActive {
		return
	}
	if u.curHasSub && u.curPen != u.curFirst {
		u.emitSegment(u.curPen, u.curFirst)
		u.curPen = u.curFirst
	}
	u.openShapeActive = false
	u.curHasSub = false

	// Discard completely empty or degenerate-width/height shapes.
	if len(u.rawEdges) == u.curEdgeBase || !u.curBoundsOK || u.curMinX >= u.curMaxX || u.curMinY >= u.curMaxY {
		u.rawEdges = u.rawEdges[:u.curEdgeBase]
		u.shapes[u.curShapeID] = unionShape{}
		u.shapes = u.shapes[:u.curShapeID]
		if len(u.maskPtrs) > u.curMaskBase {
			clear(u.maskPtrs[u.curMaskBase:])
			u.maskPtrs = u.maskPtrs[:u.curMaskBase]
		}
		return
	}
	if u.shapes[u.curShapeID].maskGroup == 0 {
		u.hasBaseShapes = true
	}
	if !u.boundsValid {
		u.boundsValid = true
		u.minX, u.minY = u.curMinX, u.curMinY
		u.maxX, u.maxY = u.curMaxX, u.curMaxY
	} else {
		u.minX = min(u.minX, u.curMinX)
		u.minY = min(u.minY, u.curMinY)
		u.maxX = max(u.maxX, u.curMaxX)
		u.maxY = max(u.maxY, u.curMaxY)
	}
}

func (u *UnionRasterizer) recordShapePoint(x, y float64) {
	if !u.curBoundsOK {
		u.curBoundsOK = true
		u.curMinX, u.curMaxX = x, x
		u.curMinY, u.curMaxY = y, y
		return
	}
	u.curMinX = min(u.curMinX, x)
	u.curMaxX = max(u.curMaxX, x)
	u.curMinY = min(u.curMinY, y)
	u.curMaxY = max(u.curMaxY, y)
}

func (u *UnionRasterizer) emitSegment(a, b fixed.Point26_6) {
	if !u.openShapeActive || a.Y == b.Y || len(u.rawEdges) >= maxUnionEdges {
		return
	}
	x0, y0 := float64(a.X)/64.0, float64(a.Y)/64.0
	x1, y1 := float64(b.X)/64.0, float64(b.Y)/64.0
	dir := int8(1)
	if y0 > y1 {
		dir = -1
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	if y1-y0 <= unionMinSlabHeight {
		return
	}

	sh := &u.shapes[u.curShapeID]
	if !sh.hasClip {
		// Still clip vertically to target [0, height] if height > 0.
		if u.height > 0 {
			h := float64(u.height)
			if y1 <= 0 || y0 >= h {
				return
			}
			if y0 < 0 {
				t := (0 - y0) / (y1 - y0)
				x0 = x0 + float64((x1-x0)*t)
				y0 = 0
			}
			if y1 > h {
				t := (h - y0) / (y1 - y0)
				x1 = x0 + float64((x1-x0)*t)
				y1 = h
			}
			if y1-y0 <= unionMinSlabHeight {
				return
			}
		}
		u.appendRawEdge(x0, y0, x1, y1, dir)
		return
	}

	// Exact geometric clipping of the closed shape to its axis-aligned clipRect:
	// clip vertically to [cy0, cy1], then split at cx0 and cx1 and clamp outside
	// pieces onto the vertical lines x = cx0 and x = cx1 (preserving winding
	// inside [cx0, cx1] and zeroing winding outside for every closed polygon).
	cr := sh.clipRect
	cy0, cy1 := float64(cr.Min.Y), float64(cr.Max.Y)
	if u.height > 0 {
		cy0 = max(cy0, 0)
		cy1 = min(cy1, float64(u.height))
	}
	if cy0 >= cy1 || y1 <= cy0 || y0 >= cy1 {
		return
	}
	if y0 < cy0 {
		t := (cy0 - y0) / (y1 - y0)
		x0 = x0 + float64((x1-x0)*t)
		y0 = cy0
	}
	if y1 > cy1 {
		t := (cy1 - y0) / (y1 - y0)
		x1 = x0 + float64((x1-x0)*t)
		y1 = cy1
	}
	if y1-y0 <= unionMinSlabHeight {
		return
	}

	cx0, cx1 := float64(cr.Min.X), float64(cr.Max.X)
	if cx0 >= cx1 {
		return
	}
	u.emitXClampedSegment(x0, y0, x1, y1, cx0, cx1, dir)
}

func (u *UnionRasterizer) emitXClampedSegment(x0, y0, x1, y1, cx0, cx1 float64, dir int8) {
	// Split at cx0 if strictly crossed.
	if (x0 < cx0 && x1 > cx0) || (x0 > cx0 && x1 < cx0) {
		t := (cx0 - x0) / (x1 - x0)
		ym := y0 + float64((y1-y0)*t)
		ym = max(y0, min(y1, ym))
		u.emitXClampedSegment(x0, y0, cx0, ym, cx0, cx1, dir)
		u.emitXClampedSegment(cx0, ym, x1, y1, cx0, cx1, dir)
		return
	}
	// Split at cx1 if strictly crossed.
	if (x0 < cx1 && x1 > cx1) || (x0 > cx1 && x1 < cx1) {
		t := (cx1 - x0) / (x1 - x0)
		ym := y0 + float64((y1-y0)*t)
		ym = max(y0, min(y1, ym))
		u.emitXClampedSegment(x0, y0, cx1, ym, cx0, cx1, dir)
		u.emitXClampedSegment(cx1, ym, x1, y1, cx0, cx1, dir)
		return
	}
	if y1-y0 <= unionMinSlabHeight || len(u.rawEdges) >= maxUnionEdges {
		return
	}
	if x0 <= cx0 && x1 <= cx0 {
		x0, x1 = cx0, cx0
	} else if x0 >= cx1 && x1 >= cx1 {
		x0, x1 = cx1, cx1
	} else {
		x0 = max(cx0, min(cx1, x0))
		x1 = max(cx0, min(cx1, x1))
	}
	u.appendRawEdge(x0, y0, x1, y1, dir)
}

func (u *UnionRasterizer) appendRawEdge(x0, y0, x1, y1 float64, dir int8) {
	if len(u.rawEdges) >= maxUnionEdges {
		return
	}
	u.recordShapePoint(x0, y0)
	u.recordShapePoint(x1, y1)
	u.rawEdges = append(u.rawEdges, unionRawEdge{
		x0:      x0,
		y0:      y0,
		x1:      x1,
		y1:      y1,
		shapeID: u.curShapeID,
		dir:     dir,
	})
}

// flattenQuad matches Filler.QuadBezierF bit-for-bit (with a safety cap).
func (u *UnionRasterizer) flattenQuad(a, b, c fixed.Point26_6) {
	if !u.openShapeActive {
		return
	}
	if a == b || b == c {
		u.emitSegment(a, c)
		u.curPen = c
		return
	}
	const inv64 = 1.0 / 64.0
	ax, ay := float32(a.X)*inv64, float32(a.Y)*inv64
	bx, by := float32(b.X)*inv64, float32(b.Y)*inv64
	cx, cy := float32(c.X)*inv64, float32(c.Y)*inv64
	devsq := devSquared(ax, ay, bx, by, cx, cy)
	prev := a
	if devsq >= 0.333 {
		const tol = 3
		n := 1 + int(math.Sqrt(math.Sqrt(tol*float64(devsq))))
		if n > maxUnionCurveSubdiv {
			n = maxUnionCurveSubdiv
		}
		t, nInv := float32(0), 1/float32(n)
		for i := 0; i < n-1; i++ {
			t += nInv
			mt := 1 - t
			t1 := mt * mt
			t2 := float32(mt*t) * 2
			t3 := t * t
			x := float32(ax*t1) + float32(bx*t2) + float32(cx*t3)
			y := float32(ay*t1) + float32(by*t2) + float32(cy*t3)
			pt := fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
			u.emitSegment(prev, pt)
			prev = pt
		}
	}
	u.emitSegment(prev, c)
	u.curPen = c
}

// flattenCubic matches Filler.CubeBezierF bit-for-bit (with a safety cap).
func (u *UnionRasterizer) flattenCubic(a, b, c, d fixed.Point26_6) {
	if !u.openShapeActive {
		return
	}
	if (a == b && c == d) || (a == b && b == c) || (c == b && d == c) {
		u.emitSegment(a, d)
		u.curPen = d
		return
	}
	const inv64 = 1.0 / 64.0
	ax, ay := float32(a.X)*inv64, float32(a.Y)*inv64
	bx, by := float32(b.X)*inv64, float32(b.Y)*inv64
	cx, cy := float32(c.X)*inv64, float32(c.Y)*inv64
	dx, dy := float32(d.X)*inv64, float32(d.Y)*inv64
	devsq := devSquared(ax, ay, bx, by, dx, dy)
	if devsqAlt := devSquared(ax, ay, cx, cy, dx, dy); devsq < devsqAlt {
		devsq = devsqAlt
	}
	prev := a
	if devsq >= 0.333 {
		const tol = 3
		n := 1 + int(math.Sqrt(math.Sqrt(tol*float64(devsq))))
		if n > maxUnionCurveSubdiv {
			n = maxUnionCurveSubdiv
		}
		t, nInv := float32(0), 1/float32(n)
		for i := 0; i < n-1; i++ {
			t += nInv
			tsq := t * t
			mt := 1 - t
			mtsq := mt * mt
			t1 := mtsq * mt
			t2 := mtsq * t * 3
			t3 := mt * tsq * 3
			t4 := tsq * t
			x := float32(ax*t1) + float32(bx*t2) + float32(cx*t3) + float32(dx*t4)
			y := float32(ay*t1) + float32(by*t2) + float32(cy*t3) + float32(dy*t4)
			pt := fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
			u.emitSegment(prev, pt)
			prev = pt
		}
	}
	u.emitSegment(prev, d)
	u.curPen = d
}

// Rasterize computes the exact geometric union coverage of all added shapes
// into dst. Every pixel in dst.Rect is written (dst does not need to be
// pre-cleared), using dst.Rect as the pixel-space window.
func (u *UnionRasterizer) Rasterize(dst *image.Alpha) {
	u.finishOpenShape()
	if dst == nil || dst.Rect.Empty() {
		return
	}
	win := u.Bounds().Intersect(dst.Rect)
	if win.Empty() || len(u.rawEdges) == 0 {
		clearAlphaRect(dst, dst.Rect)
		return
	}

	// Clear any border pixels in dst.Rect outside win.
	if win != dst.Rect {
		clearAlphaOutside(dst, win)
	}

	u.prepareWindowEdges(win)
	if len(u.clipped) == 0 {
		clearAlphaRect(dst, win)
		return
	}

	w := win.Dx()
	h := win.Dy()
	nShapes := len(u.shapes)
	u.winding = growInt32(u.winding, nShapes)
	u.rowCells = growFloat64(u.rowCells, w+1)

	numMasks := len(u.maskPtrs)
	if numMasks > 0 {
		u.baseCov = growFloat64(u.baseCov, w)
		u.combCov = growFloat64(u.combCov, w)
		if numMasks >= 2 {
			u.accCov = growFloat64(u.accCov, w)
			u.allCov = growFloat64(u.allCov, w)
			u.partProd = growFloat64(u.partProd, w)
			u.fullBits = growUint64(u.fullBits, w)
			u.nzBits = growUint64(u.nzBits, w)
			if cap(u.doneBits) < w {
				u.doneBits = make([]bool, w)
			} else {
				u.doneBits = u.doneBits[:w]
			}
			if cap(u.activeGrp) < numMasks+1 {
				u.activeGrp = make([]bool, numMasks+1)
			} else {
				u.activeGrp = u.activeGrp[:numMasks+1]
			}
		}
	}

	// Build row buckets (flat linked list via rowHead and edgeNext).
	u.rowHead = growInt32(u.rowHead, h)
	for i := range u.rowHead {
		u.rowHead[i] = -1
	}
	u.edgeNext = growInt32(u.edgeNext, len(u.clipped))
	for i := len(u.clipped) - 1; i >= 0; i-- {
		r := int(math.Floor(u.clipped[i].y0)) - win.Min.Y
		if r < 0 {
			r = 0
		} else if r >= h {
			continue
		}
		u.edgeNext[i] = u.rowHead[r]
		u.rowHead[r] = int32(i)
	}

	u.active = u.active[:0]
	for row := 0; row < h; row++ {
		y := win.Min.Y + row
		yTop := float64(y)
		yBot := yTop + 1.0

		// Retire edges ending at or before yTop.
		n := 0
		for _, idx := range u.active {
			if u.clipped[idx].y1 > yTop {
				u.active[n] = idx
				n++
			}
		}
		u.active = u.active[:n]

		// Insert edges starting in this row.
		for idx := u.rowHead[row]; idx >= 0; idx = u.edgeNext[idx] {
			if u.clipped[idx].y1 > yTop {
				u.active = append(u.active, idx)
			}
		}

		dstOff := dst.PixOffset(win.Min.X, y)
		dstRow := dst.Pix[dstOff : dstOff+w : dstOff+w]

		if len(u.active) == 0 {
			clear(dstRow)
			continue
		}

		if numMasks == 0 {
			u.rasterizeRowCells(win, yTop, yBot, u.active, allGroupsMask)
			writeRowCoverageToAlpha(dstRow, u.rowCells[:w])
			continue
		}

		u.rasterizeMaskedRow(dstRow, win, y, yTop, yBot, u.active)
	}
}

func (u *UnionRasterizer) prepareWindowEdges(win image.Rectangle) {
	u.clipped = u.clipped[:0]
	minX, maxX := float64(win.Min.X), float64(win.Max.X)
	minY, maxY := float64(win.Min.Y), float64(win.Max.Y)
	for i := range u.rawEdges {
		re := &u.rawEdges[i]
		y0, y1 := re.y0, re.y1
		if y1 <= minY || y0 >= maxY {
			continue
		}
		x0, x1 := re.x0, re.x1
		if y0 < minY {
			t := (minY - y0) / (y1 - y0)
			x0 = x0 + float64((x1-x0)*t)
			y0 = minY
		}
		if y1 > maxY {
			t := (maxY - y0) / (y1 - y0)
			x1 = x0 + float64((x1-x0)*t)
			y1 = maxY
		}
		if y1-y0 <= unionMinSlabHeight {
			continue
		}
		u.emitWindowSplitEdge(x0, y0, x1, y1, minX, maxX, re.shapeID, re.dir)
	}
}

func (u *UnionRasterizer) emitWindowSplitEdge(x0, y0, x1, y1, minX, maxX float64, shapeID int32, dir int8) {
	// Split at minX if strictly crossed.
	if (x0 < minX && x1 > minX) || (x0 > minX && x1 < minX) {
		t := (minX - x0) / (x1 - x0)
		ym := y0 + float64((y1-y0)*t)
		ym = max(y0, min(y1, ym))
		u.emitWindowSplitEdge(x0, y0, minX, ym, minX, maxX, shapeID, dir)
		u.emitWindowSplitEdge(minX, ym, x1, y1, minX, maxX, shapeID, dir)
		return
	}
	// Split at maxX if strictly crossed.
	if (x0 < maxX && x1 > maxX) || (x0 > maxX && x1 < maxX) {
		t := (maxX - x0) / (x1 - x0)
		ym := y0 + float64((y1-y0)*t)
		ym = max(y0, min(y1, ym))
		u.emitWindowSplitEdge(x0, y0, maxX, ym, minX, maxX, shapeID, dir)
		u.emitWindowSplitEdge(maxX, ym, x1, y1, minX, maxX, shapeID, dir)
		return
	}
	dy := y1 - y0
	if dy <= unionMinSlabHeight {
		return
	}
	// Wholly right of the window affects no pixel inside [minX, maxX).
	if x0 >= maxX && x1 >= maxX {
		return
	}
	// Wholly at or left of minX contributes pure left-boundary winding.
	if x0 <= minX && x1 <= minX {
		u.clipped = append(u.clipped, unionClippedEdge{
			x0:       minX,
			y0:       y0,
			x1:       minX,
			y1:       y1,
			dxdy:     0,
			shapeID:  shapeID,
			dir:      dir,
			leftEdge: true,
		})
		return
	}
	x0 = max(minX, min(maxX, x0))
	x1 = max(minX, min(maxX, x1))
	u.clipped = append(u.clipped, unionClippedEdge{
		x0:       x0,
		y0:       y0,
		x1:       x1,
		y1:       y1,
		dxdy:     (x1 - x0) / dy,
		shapeID:  shapeID,
		dir:      dir,
		leftEdge: false,
	})
}

// shapeAllowed checks whether shapeID matches groupBits:
//   - allGroupsMask: all shapes allowed
//   - 0: use u.activeGrp[mg] (for >63 distinct child masks)
//   - otherwise: bitmask of allowed maskGroup indices (0..63)
func (u *UnionRasterizer) shapeAllowed(shapeID int32, groupBits uint64) bool {
	if groupBits == allGroupsMask {
		return true
	}
	mg := u.shapes[shapeID].maskGroup
	if groupBits == 0 {
		return u.activeGrp[mg]
	}
	return mg < 64 && (groupBits&(uint64(1)<<uint(mg))) != 0
}

// rasterizeRowCells accumulates exact analytic union coverage deltas into
// u.rowCells[0..win.Dx()] for the pixel row [yTop, yBot].
func (u *UnionRasterizer) rasterizeRowCells(win image.Rectangle, yTop, yBot float64, active []int32, groupBits uint64) {
	clear(u.rowCells)
	minX := float64(win.Min.X)
	maxX := float64(win.Max.X)
	minXInt := win.Min.X
	w := win.Dx()

	// Collect all distinct vertex y-breakpoints strictly inside (yTop, yBot).
	yBreaks := u.yBreaks[:0]
	yBreaks = append(yBreaks, yTop, yBot)
	tooManyBreaks := false
	for _, idx := range active {
		e := &u.clipped[idx]
		if !u.shapeAllowed(e.shapeID, groupBits) {
			continue
		}
		if e.y0 > yTop && e.y0 < yBot {
			yBreaks = append(yBreaks, e.y0)
		}
		if e.y1 > yTop && e.y1 < yBot {
			yBreaks = append(yBreaks, e.y1)
		}
		if len(yBreaks) > maxRowBreakpoints+2 {
			tooManyBreaks = true
			break
		}
	}
	if tooManyBreaks {
		u.yBreaks = yBreaks[:0]
		u.fallbackInterval(win, active, yTop, yBot, groupBits)
		return
	}

	sortFloat64s(yBreaks)
	yBreaks = dedupFloat64s(yBreaks)
	u.yBreaks = yBreaks

	for bi := 0; bi+1 < len(yBreaks); bi++ {
		ta, tb := yBreaks[bi], yBreaks[bi+1]
		if tb-ta <= unionMinSlabHeight {
			continue
		}
		yMid := float64(0.5 * (ta + tb))

		leftSpans := u.leftSpans[:0]
		spans := u.spans[:0]
		for _, idx := range active {
			e := &u.clipped[idx]
			if !u.shapeAllowed(e.shapeID, groupBits) {
				continue
			}
			// Every active edge either completely misses (ta, tb) or spans [ta, tb].
			if e.y0 >= yMid || e.y1 <= yMid {
				continue
			}
			if e.leftEdge {
				leftSpans = append(leftSpans, unionLeftSpan{shapeID: e.shapeID, dir: e.dir})
			} else {
				spans = append(spans, unionSpanEdge{
					xa:      e.evalX(ta),
					xb:      e.evalX(tb),
					edgeIdx: idx,
					shapeID: e.shapeID,
					dir:     e.dir,
				})
			}
		}
		u.leftSpans = leftSpans
		u.spans = spans

		if len(spans) == 0 {
			if len(leftSpans) > 0 && u.leftSpansInside(leftSpans) {
				d := tb - ta
				u.rowCells[0] += d
				u.rowCells[w] -= d
			}
			continue
		}

		// Sort spans by (xa, xb) ascending.
		sortSpansByStart(spans)

		// Fast check: no inversions in xb means zero crossings inside (ta, tb).
		hasInversion := false
		for i := 1; i < len(spans); i++ {
			if spans[i].xb < spans[i-1].xb {
				hasInversion = true
				break
			}
		}

		if !hasInversion {
			u.sweepSlab(leftSpans, spans, tb-ta, minX, maxX, minXInt)
			continue
		}

		// Find all interior crossing y-coordinates by counting inversions via
		// insertion sort on xb (strictly bounded by maxRowCrossings).
		inv := growSpanSlice(u.invBuf, len(spans))
		copy(inv, spans)
		subYs := u.subYs[:0]
		subYs = append(subYs, ta, tb)
		crossings := 0
		exceeded := false
		for i := 1; i < len(inv); i++ {
			cur := inv[i]
			j := i - 1
			for j >= 0 && inv[j].xb > cur.xb {
				if inv[j].xa < cur.xa {
					crossings++
					if crossings > maxRowCrossings {
						exceeded = true
						break
					}
					d0 := cur.xa - inv[j].xa
					d1 := inv[j].xb - cur.xb
					frac := d0 / (d0 + d1)
					yc := ta + float64((tb-ta)*frac)
					if yc > ta && yc < tb {
						subYs = append(subYs, yc)
					}
				}
				inv[j+1] = inv[j]
				j--
			}
			if exceeded {
				break
			}
			inv[j+1] = cur
		}
		u.invBuf = inv

		if exceeded {
			u.subYs = subYs[:0]
			u.fallbackInterval(win, active, ta, tb, groupBits)
			continue
		}

		sortFloat64s(subYs)
		subYs = dedupFloat64s(subYs)
		u.subYs = subYs

		slabBuf := growSpanSlice(u.slabBuf, len(spans))
		for si := 0; si+1 < len(subYs); si++ {
			sa, sb := subYs[si], subYs[si+1]
			if sb-sa <= unionMinSlabHeight {
				continue
			}
			for k, sp := range spans {
				e := &u.clipped[sp.edgeIdx]
				slabBuf[k] = unionSpanEdge{
					xa:      e.evalX(sa),
					xb:      e.evalX(sb),
					edgeIdx: sp.edgeIdx,
					shapeID: sp.shapeID,
					dir:     sp.dir,
				}
			}
			sortSpansByMid(slabBuf)
			u.sweepSlab(leftSpans, slabBuf, sb-sa, minX, maxX, minXInt)
		}
		u.slabBuf = slabBuf
	}
}

func inFillRule(w int32, evenOdd bool) bool {
	if evenOdd {
		return (w & 1) != 0
	}
	return w != 0
}

func (u *UnionRasterizer) leftSpansInside(leftSpans []unionLeftSpan) bool {
	insideCount := 0
	touched := u.touched[:0]
	for _, le := range leftSpans {
		oldW := u.winding[le.shapeID]
		if oldW == 0 {
			touched = append(touched, le.shapeID)
		}
		newW := oldW + int32(le.dir)
		u.winding[le.shapeID] = newW
		eo := u.shapes[le.shapeID].evenOdd
		wasIn := inFillRule(oldW, eo)
		nowIn := inFillRule(newW, eo)
		if wasIn != nowIn {
			if nowIn {
				insideCount++
			} else {
				insideCount--
			}
		}
	}
	for _, id := range touched {
		u.winding[id] = 0
	}
	u.touched = touched[:0]
	return insideCount > 0
}

func (u *UnionRasterizer) sweepSlab(leftSpans []unionLeftSpan, spans []unionSpanEdge, height, minX, maxX float64, minXInt int) {
	insideCount := 0
	touched := u.touched[:0]
	winding := u.winding
	shapes := u.shapes

	for _, le := range leftSpans {
		oldW := winding[le.shapeID]
		if oldW == 0 {
			touched = append(touched, le.shapeID)
		}
		newW := oldW + int32(le.dir)
		winding[le.shapeID] = newW
		eo := shapes[le.shapeID].evenOdd
		wasIn := inFillRule(oldW, eo)
		nowIn := inFillRule(newW, eo)
		if wasIn != nowIn {
			if nowIn {
				insideCount++
			} else {
				insideCount--
			}
		}
	}

	inUnion := insideCount > 0
	var openXa, openXb float64
	if inUnion {
		openXa, openXb = minX, minX
	}

	rowCells := u.rowCells
	for i := 0; i < len(spans); {
		baseXa := spans[i].xa
		baseXb := spans[i].xb
		j := i
		for j < len(spans) &&
			math.Abs(spans[j].xa-baseXa) <= unionCoincidentEps &&
			math.Abs(spans[j].xb-baseXb) <= unionCoincidentEps {
			sid := spans[j].shapeID
			oldW := winding[sid]
			if oldW == 0 {
				touched = append(touched, sid)
			}
			newW := oldW + int32(spans[j].dir)
			winding[sid] = newW
			eo := shapes[sid].evenOdd
			wasIn := inFillRule(oldW, eo)
			nowIn := inFillRule(newW, eo)
			if wasIn != nowIn {
				if nowIn {
					insideCount++
				} else {
					insideCount--
				}
			}
			j++
		}
		nowIn := insideCount > 0
		if nowIn != inUnion {
			if nowIn {
				openXa, openXb = baseXa, baseXb
			} else {
				emitUnionTrapezoid(rowCells, openXa, openXb, baseXa, baseXb, height, minXInt)
			}
			inUnion = nowIn
		}
		i = j
	}

	if inUnion {
		emitUnionTrapezoid(rowCells, openXa, openXb, maxX, maxX, height, minXInt)
	}

	for _, id := range touched {
		winding[id] = 0
	}
	u.touched = touched[:0]
}

// fallbackInterval handles pathological rows/intervals with huge vertex or
// crossing counts in bounded O(K * M log M) time via stratified horizontal
// sub-scanlines with exact continuous X interval integration.
func (u *UnionRasterizer) fallbackInterval(win image.Rectangle, active []int32, ta, tb float64, groupBits uint64) {
	minX := float64(win.Min.X)
	maxX := float64(win.Max.X)
	minXInt := win.Min.X
	h := (tb - ta) / fallbackSubScanlines
	if h <= unionMinSlabHeight {
		return
	}
	winding := u.winding
	shapes := u.shapes
	rowCells := u.rowCells

	for s := 0; s < fallbackSubScanlines; s++ {
		ys := ta + float64((float64(s)+0.5)*h)
		insideCount := 0
		touched := u.touched[:0]
		samples := u.samples[:0]

		for _, idx := range active {
			e := &u.clipped[idx]
			if !u.shapeAllowed(e.shapeID, groupBits) {
				continue
			}
			if ys < e.y0 || ys >= e.y1 {
				continue
			}
			if e.leftEdge {
				sid := e.shapeID
				oldW := winding[sid]
				if oldW == 0 {
					touched = append(touched, sid)
				}
				newW := oldW + int32(e.dir)
				winding[sid] = newW
				eo := shapes[sid].evenOdd
				wasIn := inFillRule(oldW, eo)
				nowIn := inFillRule(newW, eo)
				if wasIn != nowIn {
					if nowIn {
						insideCount++
					} else {
						insideCount--
					}
				}
			} else {
				samples = append(samples, unionSampleEdge{
					x:       e.evalX(ys),
					shapeID: e.shapeID,
					dir:     e.dir,
				})
			}
		}

		sortSampleEdges(samples)
		u.samples = samples

		inUnion := insideCount > 0
		openX := minX
		for i := 0; i < len(samples); {
			bx := samples[i].x
			j := i
			for j < len(samples) && math.Abs(samples[j].x-bx) <= unionCoincidentEps {
				sid := samples[j].shapeID
				oldW := winding[sid]
				if oldW == 0 {
					touched = append(touched, sid)
				}
				newW := oldW + int32(samples[j].dir)
				winding[sid] = newW
				eo := shapes[sid].evenOdd
				wasIn := inFillRule(oldW, eo)
				nowIn := inFillRule(newW, eo)
				if wasIn != nowIn {
					if nowIn {
						insideCount++
					} else {
						insideCount--
					}
				}
				j++
			}
			nowIn := insideCount > 0
			if nowIn != inUnion {
				if nowIn {
					openX = bx
				} else {
					emitUnionTrapezoid(rowCells, openX, openX, bx, bx, h, minXInt)
				}
				inUnion = nowIn
			}
			i = j
		}
		if inUnion {
			emitUnionTrapezoid(rowCells, openX, openX, maxX, maxX, h, minXInt)
		}

		for _, id := range touched {
			winding[id] = 0
		}
		u.touched = touched[:0]
	}
}

func emitUnionTrapezoid(buf []float64, lxa, lxb, rxa, rxb, height float64, minX int) {
	if lxa > rxa {
		mid := float64(0.5 * (lxa + rxa))
		lxa, rxa = mid, mid
	}
	if lxb > rxb {
		mid := float64(0.5 * (lxb + rxb))
		lxb, rxb = mid, mid
	}
	if lxa == rxa && lxb == rxb {
		return
	}
	addSlabEdge(buf, lxa, lxb, height, minX)
	addSlabEdge(buf, rxa, rxb, -height, minX)
}

// addSlabEdge accumulates the exact analytic area deltas of a single monotone
// trapezoid edge from (xa, sa) to (xb, sb) with signed height d into buf.
// All products are explicitly converted via float64(...) to prevent FMA drift.
func addSlabEdge(buf []float64, xa, xb, d float64, minX int) {
	x0, x1 := xa, xb
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	x0i := int(math.Floor(x0))
	x0Floor := float64(x0i)
	x1i := int(math.Ceil(x1))
	x1Ceil := float64(x1i)
	maxIdx := len(buf) - 1

	addCell := func(col int, v float64) {
		idx := col - minX
		if idx < 0 {
			idx = 0
		} else if idx > maxIdx {
			idx = maxIdx
		}
		buf[idx] += v
	}

	if x1i <= x0i+1 {
		xmf := float64(0.5*(x0+x1)) - x0Floor
		p := float64(d * xmf)
		addCell(x0i, d-p)
		addCell(x0i+1, p)
		return
	}

	s := 1.0 / (x1 - x0)
	x0f := x0 - x0Floor
	oneMinusX0f := 1.0 - x0f
	a0 := float64(float64(0.5*s)*oneMinusX0f) * oneMinusX0f
	x1f := x1 - x1Ceil + 1.0
	am := float64(float64(0.5*s)*x1f) * x1f

	addCell(x0i, float64(d*a0))
	if x1i == x0i+2 {
		addCell(x0i+1, float64(d*(1.0-a0-am)))
	} else {
		a1 := float64(s * (1.5 - x0f))
		addCell(x0i+1, float64(d*(a1-a0)))
		dTimesS := float64(d * s)
		lo := x0i + 2
		hi := x1i - 1
		if lo < minX {
			leftEnd := min(hi, minX)
			buf[0] += float64(float64(leftEnd-lo) * dTimesS)
			lo = leftEnd
		}
		maxCol := minX + maxIdx
		visEnd := min(hi, maxCol)
		if lo < visEnd {
			span := buf[lo-minX : visEnd-minX]
			for i := range span {
				span[i] += dTimesS
			}
		}
		a2 := a1 + float64(s*float64(x1i-x0i-3))
		addCell(x1i-1, float64(d*(1.0-a2-am)))
	}
	addCell(x1i, float64(d*am))
}

func prefixSumCoverage(out []float64, cells []float64) {
	acc := 0.0
	for i, v := range cells {
		acc += v
		c := acc
		if c < 0 {
			c = 0
		} else if c > 1 {
			c = 1
		}
		out[i] = c
	}
}

func writeRowCoverageToAlpha(dstRow []uint8, cells []float64) {
	acc := 0.0
	for i, v := range cells {
		acc += v
		if acc <= 0 {
			dstRow[i] = 0
			continue
		}
		if acc >= 1 {
			dstRow[i] = 0xff
			continue
		}
		ma := uint32(almost65536 * float32(acc))
		dstRow[i] = uint8(ma >> 8)
	}
}

func covToAlphaByte(c float64) uint8 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 0xff
	}
	ma := uint32(almost65536 * float32(c))
	return uint8(ma >> 8)
}

func maskRowSlice(m *image.Alpha, win image.Rectangle, y int) (row []uint8, startX, endX int) {
	if m == nil || y < m.Rect.Min.Y || y >= m.Rect.Max.Y {
		return nil, 0, 0
	}
	sx := max(win.Min.X, m.Rect.Min.X)
	ex := min(win.Max.X, m.Rect.Max.X)
	if sx >= ex {
		return nil, 0, 0
	}
	off := m.PixOffset(sx, y)
	return m.Pix[off : off+(ex-sx) : off+(ex-sx)], sx, ex
}

func maskByteAt(row []uint8, sx, ex, x int) uint8 {
	if x < sx || x >= ex {
		return 0
	}
	return row[x-sx]
}

func (u *UnionRasterizer) rasterizeMaskedRow(dstRow []uint8, win image.Rectangle, y int, yTop, yBot float64, active []int32) {
	w := win.Dx()
	numMasks := len(u.maskPtrs)

	if numMasks == 1 {
		mRow, sx, ex := maskRowSlice(u.maskPtrs[0], win, y)
		anyNonZero := false
		all255 := sx == win.Min.X && ex == win.Max.X
		for _, b := range mRow {
			if b != 0 {
				anyNonZero = true
			}
			if b != 255 {
				all255 = false
			}
		}
		if !anyNonZero {
			if !u.hasBaseShapes {
				clear(dstRow)
				return
			}
			u.rasterizeRowCells(win, yTop, yBot, active, 1<<0)
			writeRowCoverageToAlpha(dstRow, u.rowCells[:w])
			return
		}
		if all255 {
			u.rasterizeRowCells(win, yTop, yBot, active, allGroupsMask)
			writeRowCoverageToAlpha(dstRow, u.rowCells[:w])
			return
		}
		if !u.hasBaseShapes {
			u.rasterizeRowCells(win, yTop, yBot, active, 1<<1)
			prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
			for i := range w {
				mb := maskByteAt(mRow, sx, ex, win.Min.X+i)
				if mb == 0 {
					dstRow[i] = 0
				} else if mb == 255 {
					dstRow[i] = covToAlphaByte(u.combCov[i])
				} else {
					dstRow[i] = covToAlphaByte(float64(u.combCov[i] * (float64(mb) / 255.0)))
				}
			}
			return
		}

		// Both unmasked base shapes and 1 masked group on a mixed row.
		u.rasterizeRowCells(win, yTop, yBot, active, 1<<0)
		prefixSumCoverage(u.baseCov[:w], u.rowCells[:w])
		u.rasterizeRowCells(win, yTop, yBot, active, allGroupsMask)
		prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
		for i := range w {
			mb := maskByteAt(mRow, sx, ex, win.Min.X+i)
			switch mb {
			case 0:
				dstRow[i] = covToAlphaByte(u.baseCov[i])
			case 255:
				dstRow[i] = covToAlphaByte(u.combCov[i])
			default:
				delta := u.combCov[i] - u.baseCov[i]
				if delta < 0 {
					delta = 0
				}
				c := u.baseCov[i] + float64(delta*(float64(mb)/255.0))
				dstRow[i] = covToAlphaByte(c)
			}
		}
		return
	}

	if numMasks <= 63 {
		if u.rasterizeMaskedRowBits(dstRow, win, y, yTop, yBot, active) {
			return
		}
	}
	u.rasterizeMaskedRowFallback(dstRow, win, y, yTop, yBot, active)
}

// rasterizeMaskedRowBits computes exact per-pixel subset geometric unions for
// 2..63 distinct child clipMasks on row y. Returns false if the row exceeds
// maxRowSubsetSweeps so the caller can fall back to the bounded O(G) path.
func (u *UnionRasterizer) rasterizeMaskedRowBits(dstRow []uint8, win image.Rectangle, y int, yTop, yBot float64, active []int32) bool {
	w := win.Dx()
	numMasks := len(u.maskPtrs)

	var baseBit uint64
	if u.hasBaseShapes {
		baseBit = 1
	}
	fullBits := u.fullBits[:w]
	nzBits := u.nzBits[:w]
	for i := range w {
		fullBits[i] = baseBit
		nzBits[i] = baseBit
	}
	for g := 1; g <= numMasks; g++ {
		mRow, sx, _ := maskRowSlice(u.maskPtrs[g-1], win, y)
		if len(mRow) == 0 {
			continue
		}
		bit := uint64(1) << uint(g)
		off := sx - win.Min.X
		for k, mb := range mRow {
			if mb == 0 {
				continue
			}
			nzBits[off+k] |= bit
			if mb == 255 {
				fullBits[off+k] |= bit
			}
		}
	}

	// Pass 1: exact geometric union coverage of F(i) = {g : m_g(i) == 255}.
	fullCov := u.baseCov[:w]
	done := u.doneBits[:w]
	clear(done)
	sweeps := 0
	hasPartial := false
	for i := range w {
		if nzBits[i] != fullBits[i] {
			hasPartial = true
		}
		if done[i] {
			continue
		}
		fb := fullBits[i]
		if fb == 0 {
			for j := i; j < w; j++ {
				if fullBits[j] == 0 {
					fullCov[j] = 0
					done[j] = true
				}
			}
			continue
		}
		sweeps++
		if sweeps > maxRowSubsetSweeps {
			return false
		}
		u.rasterizeRowCells(win, yTop, yBot, active, fb)
		prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
		for j := i; j < w; j++ {
			if fullBits[j] == fb {
				fullCov[j] = u.combCov[j]
				done[j] = true
			}
		}
	}

	// Fast exit: no pixel on this row has a fractional mask value (0 < m < 255).
	if !hasPartial {
		for i := range w {
			dstRow[i] = covToAlphaByte(fullCov[i])
		}
		return true
	}

	// Pass 2: exact geometric union upper bound of NZ(i) = {g : m_g(i) > 0}
	// for pixels with at least one partial mask.
	maxCov := u.allCov[:w]
	clear(done)
	hasMultiPartial := false
	for i := range w {
		if nzBits[i] == fullBits[i] {
			maxCov[i] = fullCov[i]
			done[i] = true
			continue
		}
		if bits.OnesCount64(nzBits[i]&^fullBits[i]) >= 2 {
			hasMultiPartial = true
		}
		if done[i] {
			continue
		}
		nb := nzBits[i]
		sweeps++
		if sweeps > maxRowSubsetSweeps {
			return false
		}
		u.rasterizeRowCells(win, yTop, yBot, active, nb)
		prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
		for j := i; j < w; j++ {
			if !done[j] && nzBits[j] == nb {
				maxCov[j] = u.combCov[j]
				done[j] = true
			}
		}
	}

	// Pass 3: when >=2 partial masks overlap on the same pixel with maxCov > fullCov,
	// compute order-independent product over per-group incremental deltas inside
	// [fullCov, maxCov], guaranteeing monotonicity and zero over-darkening.
	partProd := u.partProd[:w]
	if hasMultiPartial {
		for i := range w {
			partProd[i] = 1.0
		}
		for g := 1; g <= numMasks; g++ {
			bit := uint64(1) << uint(g)
			mRow, sx, ex := maskRowSlice(u.maskPtrs[g-1], win, y)
			if len(mRow) == 0 {
				continue
			}
			clear(done)
			for i := range w {
				if done[i] {
					continue
				}
				pb := nzBits[i] &^ fullBits[i]
				if pb&bit == 0 || bits.OnesCount64(pb) < 2 || maxCov[i] <= fullCov[i] {
					done[i] = true
					continue
				}
				targetBits := fullBits[i] | bit
				sweeps++
				if sweeps > maxRowSubsetSweeps {
					return false
				}
				u.rasterizeRowCells(win, yTop, yBot, active, targetBits)
				prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
				for j := i; j < w; j++ {
					if done[j] {
						continue
					}
					pbj := nzBits[j] &^ fullBits[j]
					if pbj&bit == 0 || bits.OnesCount64(pbj) < 2 || maxCov[j] <= fullCov[j] {
						done[j] = true
						continue
					}
					if (fullBits[j] | bit) != targetBits {
						continue
					}
					done[j] = true
					delta := u.combCov[j] - fullCov[j]
					if delta <= 0 {
						continue
					}
					remMax := maxCov[j] - fullCov[j]
					mb := maskByteAt(mRow, sx, ex, win.Min.X+j)
					frac := float64(delta*(float64(mb)/255.0)) / remMax
					if frac > 1 {
						frac = 1
					}
					partProd[j] = float64(partProd[j] * (1.0 - frac))
				}
			}
		}
	}

	// Combine results per pixel.
	for i := range w {
		pb := nzBits[i] &^ fullBits[i]
		if pb == 0 || maxCov[i] <= fullCov[i] {
			dstRow[i] = covToAlphaByte(fullCov[i])
			continue
		}
		remMax := maxCov[i] - fullCov[i]
		if bits.OnesCount64(pb) == 1 {
			g := bits.TrailingZeros64(pb)
			mRow, sx, ex := maskRowSlice(u.maskPtrs[g-1], win, y)
			mb := maskByteAt(mRow, sx, ex, win.Min.X+i)
			c := fullCov[i] + float64(remMax*(float64(mb)/255.0))
			dstRow[i] = covToAlphaByte(c)
			continue
		}
		c := fullCov[i] + float64(remMax*(1.0-partProd[i]))
		if c > maxCov[i] {
			c = maxCov[i]
		}
		dstRow[i] = covToAlphaByte(c)
	}
	return true
}

// rasterizeMaskedRowFallback handles rows with >63 distinct child masks or
// >maxRowSubsetSweeps mask-subset combinations in bounded O(G) sweeps while
// preserving the hard monotonicity bound accCov[i] <= allCov[i].
func (u *UnionRasterizer) rasterizeMaskedRowFallback(dstRow []uint8, win image.Rectangle, y int, yTop, yBot float64, active []int32) {
	w := win.Dx()
	numMasks := len(u.maskPtrs)

	clear(u.activeGrp)
	u.activeGrp[0] = u.hasBaseShapes
	activeMaskCount := 0
	for g := 1; g <= numMasks; g++ {
		mRow, _, _ := maskRowSlice(u.maskPtrs[g-1], win, y)
		for _, b := range mRow {
			if b != 0 {
				u.activeGrp[g] = true
				activeMaskCount++
				break
			}
		}
	}

	if activeMaskCount == 0 {
		if !u.hasBaseShapes {
			clear(dstRow)
			return
		}
		u.rasterizeRowCells(win, yTop, yBot, active, 1<<0)
		writeRowCoverageToAlpha(dstRow, u.rowCells[:w])
		return
	}

	if u.hasBaseShapes {
		u.rasterizeRowCells(win, yTop, yBot, active, 1<<0)
		prefixSumCoverage(u.baseCov[:w], u.rowCells[:w])
	} else {
		clear(u.baseCov[:w])
	}
	copy(u.accCov[:w], u.baseCov[:w])

	// Exact geometric union of all row-active groups as hard monotonicity cap.
	u.rasterizeRowCells(win, yTop, yBot, active, 0)
	prefixSumCoverage(u.allCov[:w], u.rowCells[:w])

	for g := 1; g <= numMasks; g++ {
		mRow, sx, ex := maskRowSlice(u.maskPtrs[g-1], win, y)
		anyNZ := false
		for _, b := range mRow {
			if b != 0 {
				anyNZ = true
				break
			}
		}
		if !anyNZ {
			continue
		}
		clear(u.activeGrp)
		u.activeGrp[0] = u.hasBaseShapes
		u.activeGrp[g] = true
		u.rasterizeRowCells(win, yTop, yBot, active, 0)
		prefixSumCoverage(u.combCov[:w], u.rowCells[:w])
		for i := range w {
			mb := maskByteAt(mRow, sx, ex, win.Min.X+i)
			if mb == 0 {
				continue
			}
			inc := u.combCov[i] - u.baseCov[i]
			if inc <= 0 {
				continue
			}
			eff := inc
			if mb < 255 {
				eff = float64(inc * (float64(mb) / 255.0))
			}
			rem := 1.0 - u.accCov[i]
			if rem > 0 {
				u.accCov[i] += float64(rem * eff)
			}
		}
	}

	for i := range w {
		c := u.accCov[i]
		if c > u.allCov[i] {
			c = u.allCov[i]
		}
		dstRow[i] = covToAlphaByte(c)
	}
}

func clearAlphaRect(dst *image.Alpha, r image.Rectangle) {
	r = r.Intersect(dst.Rect)
	if r.Empty() {
		return
	}
	w := r.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := dst.PixOffset(r.Min.X, y)
		clear(dst.Pix[off : off+w])
	}
}

func clearAlphaOutside(dst *image.Alpha, keep image.Rectangle) {
	r := dst.Rect
	// Top strip
	if keep.Min.Y > r.Min.Y {
		clearAlphaRect(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, keep.Min.Y))
	}
	// Bottom strip
	if keep.Max.Y < r.Max.Y {
		clearAlphaRect(dst, image.Rect(r.Min.X, keep.Max.Y, r.Max.X, r.Max.Y))
	}
	// Left strip
	if keep.Min.X > r.Min.X {
		clearAlphaRect(dst, image.Rect(r.Min.X, keep.Min.Y, keep.Min.X, keep.Max.Y))
	}
	// Right strip
	if keep.Max.X < r.Max.X {
		clearAlphaRect(dst, image.Rect(keep.Max.X, keep.Min.Y, r.Max.X, keep.Max.Y))
	}
}

func growInt32(s []int32, n int) []int32 {
	if n > cap(s) {
		return make([]int32, n)
	}
	s = s[:n]
	clear(s)
	return s
}

func growFloat64(s []float64, n int) []float64 {
	if n > cap(s) {
		return make([]float64, n)
	}
	s = s[:n]
	clear(s)
	return s
}

func growUint64(s []uint64, n int) []uint64 {
	if n > cap(s) {
		return make([]uint64, n)
	}
	s = s[:n]
	clear(s)
	return s
}

func growSpanSlice(s []unionSpanEdge, n int) []unionSpanEdge {
	if n > cap(s) {
		return make([]unionSpanEdge, n)
	}
	return s[:n]
}

func sortFloat64s(s []float64) {
	if len(s) <= 24 {
		for i := 1; i < len(s); i++ {
			v := s[i]
			j := i - 1
			for j >= 0 && s[j] > v {
				s[j+1] = s[j]
				j--
			}
			s[j+1] = v
		}
		return
	}
	slices.Sort(s)
}

func dedupFloat64s(s []float64) []float64 {
	if len(s) <= 1 {
		return s
	}
	n := 1
	for i := 1; i < len(s); i++ {
		if s[i] != s[n-1] {
			s[n] = s[i]
			n++
		}
	}
	return s[:n]
}

func spanLessStart(a, b unionSpanEdge) bool {
	if a.xa != b.xa {
		return a.xa < b.xa
	}
	if a.xb != b.xb {
		return a.xb < b.xb
	}
	if a.shapeID != b.shapeID {
		return a.shapeID < b.shapeID
	}
	return a.edgeIdx < b.edgeIdx
}

func sortSpansByStart(s []unionSpanEdge) {
	if len(s) <= 24 {
		for i := 1; i < len(s); i++ {
			v := s[i]
			j := i - 1
			for j >= 0 && spanLessStart(v, s[j]) {
				s[j+1] = s[j]
				j--
			}
			s[j+1] = v
		}
		return
	}
	slices.SortFunc(s, func(a, b unionSpanEdge) int {
		if spanLessStart(a, b) {
			return -1
		}
		if spanLessStart(b, a) {
			return 1
		}
		return 0
	})
}

func spanLessMid(a, b unionSpanEdge) bool {
	ma, mb := a.xa+a.xb, b.xa+b.xb
	if ma != mb {
		return ma < mb
	}
	da, db := a.xb-a.xa, b.xb-b.xa
	if da != db {
		return da < db
	}
	if a.shapeID != b.shapeID {
		return a.shapeID < b.shapeID
	}
	return a.edgeIdx < b.edgeIdx
}

func sortSpansByMid(s []unionSpanEdge) {
	if len(s) <= 24 {
		for i := 1; i < len(s); i++ {
			v := s[i]
			j := i - 1
			for j >= 0 && spanLessMid(v, s[j]) {
				s[j+1] = s[j]
				j--
			}
			s[j+1] = v
		}
		return
	}
	slices.SortFunc(s, func(a, b unionSpanEdge) int {
		if spanLessMid(a, b) {
			return -1
		}
		if spanLessMid(b, a) {
			return 1
		}
		return 0
	})
}

func sampleLess(a, b unionSampleEdge) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.shapeID != b.shapeID {
		return a.shapeID < b.shapeID
	}
	return a.dir < b.dir
}

func sortSampleEdges(s []unionSampleEdge) {
	if len(s) <= 24 {
		for i := 1; i < len(s); i++ {
			v := s[i]
			j := i - 1
			for j >= 0 && sampleLess(v, s[j]) {
				s[j+1] = s[j]
				j--
			}
			s[j+1] = v
		}
		return
	}
	slices.SortFunc(s, func(a, b unionSampleEdge) int {
		if sampleLess(a, b) {
			return -1
		}
		if sampleLess(b, a) {
			return 1
		}
		return 0
	})
}
