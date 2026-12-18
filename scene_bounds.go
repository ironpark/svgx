// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"math"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type boundsCtx struct {
	work    int
	aborted bool
}

// elemLocalBounds computes the static fill-box of e in e's own local user space.
// If the traversal aborts due to the document's nesting or expansion limit, the
// unavailable result (zero rect, false) is remembered by boundsOnce rather than
// caching any partial rectangle.
func (sc *scene) elemLocalBounds(eid svganim.ElemID) (svganim.Rect, bool) {
	if eid < 0 || int(eid) >= len(sc.elems) {
		return svganim.Rect{}, false
	}
	e := &sc.elems[eid]
	lz := e.getLazy()
	lz.boundsOnce.Do(func() {
		var visited [16]svganim.ElemID
		var ctx boundsCtx
		r, ok := sc.computeLocalBounds(eid, visited[:0], 0, false, &ctx)
		if ctx.aborted {
			lz.localBox = svganim.Rect{}
			lz.hasBounds = false
		} else {
			lz.localBox = r
			lz.hasBounds = ok
		}
		lz.boundsDone.Store(true)
	})
	return lz.localBox, lz.hasBounds
}

// elemLocalBoundsCtx computes eid's local fill-box within an in-flight bounds
// query, reusing an already-cached top-level result if available and otherwise
// threading the caller's depth and work budget without writing into eid's cache
// (so a caller-depth abort cannot poison an otherwise valid child).
func (sc *scene) elemLocalBoundsCtx(eid svganim.ElemID, depth int, amplified bool, ctx *boundsCtx) (svganim.Rect, bool) {
	if ctx == nil {
		return sc.elemLocalBounds(eid)
	}
	if eid < 0 || int(eid) >= len(sc.elems) {
		return svganim.Rect{}, false
	}
	if lz := sc.elems[eid].lazy.Load(); lz != nil && lz.boundsDone.Load() {
		return lz.localBox, lz.hasBounds
	}
	var visited [16]svganim.ElemID
	r, ok := sc.computeLocalBounds(eid, visited[:0], depth, amplified, ctx)
	if ctx.aborted {
		return svganim.Rect{}, false
	}
	return r, ok
}

func (sc *scene) computeLocalBounds(eid svganim.ElemID, stack []svganim.ElemID, depth int, amplified bool, ctx *boundsCtx) (svganim.Rect, bool) {
	if ctx.aborted {
		return svganim.Rect{}, false
	}
	depth++
	if depth > sc.doc.limits.depth {
		ctx.aborted = true
		return svganim.Rect{}, false
	}
	if eid < 0 || int(eid) >= len(sc.elems) {
		return svganim.Rect{}, false
	}
	e := &sc.elems[eid]
	if e.kind == kindGradient || e.kind == kindNonRendered {
		return svganim.Rect{}, false
	}
	if e.tag == "defs" {
		return svganim.Rect{}, false
	}
	if e.isDisplayNone() {
		return svganim.Rect{}, false
	}
	if amplified {
		ctx.work++
		if ctx.work > sc.doc.limits.expanded {
			ctx.aborted = true
			return svganim.Rect{}, false
		}
	}
	if e.geom != nil && e.geom.kind == geomUse {
		if !strings.HasPrefix(e.geom.href, "#") {
			return svganim.Rect{}, false
		}
		targets := sc.byID[e.geom.href[1:]]
		if len(targets) == 0 {
			return svganim.Rect{}, false
		}
		target := targets[0]
		if slices.Contains(stack, target) {
			return svganim.Rect{}, false
		}
		stack = append(stack, eid, target)
		tm := sc.staticLocalMatrixCtx(target, depth, true, ctx)
		if ctx.aborted {
			return svganim.Rect{}, false
		}
		m := rasterx.Identity.Translate(e.geom.x, e.geom.y)
		if sc.elems[target].tag == "symbol" {
			m = m.Mult(symbolFitMatrix(sc, e, &sc.elems[target]))
		}
		m = m.Mult(tm)
		minX, minY, maxX, maxY, ok := sc.subtreeBounds(target, m, stack, depth, true, ctx)
		if ctx.aborted || !ok {
			return svganim.Rect{}, false
		}
		return svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
	}
	if e.tag == "text" {
		ts := sc.staticTextStyle(eid)
		if plain, ok := sc.isSimplePlainText(e, ts.preserveSpace); ok {
			x, _ := textAttrNum(e.attrs, "x")
			y, _ := textAttrNum(e.attrs, "y")
			dx, _ := textAttrNum(e.attrs, "dx")
			dy, _ := textAttrNum(e.attrs, "dy")
			tl, _ := textAttrNum(e.attrs, "textLength")
			key := textCacheKey{
				x: x + dx, y: y + dy, textLength: tl, stretchGlyphs: textStretchGlyphs(e.attrs),
				fontSize: ts.fontSize, letterSpacing: ts.letterSpacing,
				anchor: ts.anchor, baseline: ts.baseline, decoration: ts.decoration,
				bold: ts.bold, italic: ts.italic, mono: ts.mono, serif: ts.serif,
				preserveSpace: ts.preserveSpace,
			}
			p := sc.cachedSimpleTextPath(e, plain, key)
			minX, minY, maxX, maxY, ok := pathBoundsTransformed(p, rasterx.Identity)
			if !ok {
				return svganim.Rect{}, false
			}
			return svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
		}
		return svganim.Rect{}, false
	}
	if e.geom != nil && e.geom.kind != geomNone {
		minX, minY, maxX, maxY, ok := pathBoundsTransformed(e.path, rasterx.Identity)
		if !ok {
			return svganim.Rect{}, false
		}
		return svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
	}
	// Container (<g>, <svg>, <clipPath>, <mask>, <marker>): union of children in this element's local space.
	stack = append(stack, eid)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	found := false
	for _, cid := range e.children {
		if ctx.aborted {
			return svganim.Rect{}, false
		}
		c := &sc.elems[cid]
		if c.kind == kindDefs || c.kind == kindClipContent || c.kind == kindMaskContent ||
			c.kind == kindMarkerContent || c.kind == kindPatternContent || c.kind == kindGradient || c.kind == kindNonRendered {
			if e.kind != kindDefs && e.kind != kindClipContent && e.kind != kindMaskContent && e.kind != kindMarkerContent && e.kind != kindPatternContent {
				continue
			}
		}
		if c.tag == "defs" || c.tag == "clipPath" || c.tag == "mask" || c.tag == "marker" || c.tag == "pattern" ||
			c.kind == kindGradient || c.kind == kindNonRendered {
			continue
		}
		if c.isDisplayNone() {
			continue
		}
		cm := sc.staticLocalMatrixCtx(cid, depth, amplified, ctx)
		if ctx.aborted {
			return svganim.Rect{}, false
		}
		cx0, cy0, cx1, cy1, ok := sc.subtreeBounds(cid, cm, stack, depth, amplified, ctx)
		if ctx.aborted {
			return svganim.Rect{}, false
		}
		if ok {
			minX = min(minX, cx0)
			minY = min(minY, cy0)
			maxX = max(maxX, cx1)
			maxY = max(maxY, cy1)
			found = true
		}
	}
	if !found || ctx.aborted {
		return svganim.Rect{}, false
	}
	return svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
}

func (sc *scene) subtreeBounds(eid svganim.ElemID, m rasterx.Matrix2D, stack []svganim.ElemID, depth int, amplified bool, ctx *boundsCtx) (minX, minY, maxX, maxY float64, ok bool) {
	if ctx.aborted {
		return 0, 0, 0, 0, false
	}
	depth++
	if depth > sc.doc.limits.depth {
		ctx.aborted = true
		return 0, 0, 0, 0, false
	}
	if eid < 0 || int(eid) >= len(sc.elems) {
		return 0, 0, 0, 0, false
	}
	e := &sc.elems[eid]
	if e.isDisplayNone() {
		return 0, 0, 0, 0, false
	}
	if amplified {
		ctx.work++
		if ctx.work > sc.doc.limits.expanded {
			ctx.aborted = true
			return 0, 0, 0, 0, false
		}
	}
	if e.geom != nil && e.geom.kind == geomUse {
		if !strings.HasPrefix(e.geom.href, "#") {
			return 0, 0, 0, 0, false
		}
		targets := sc.byID[e.geom.href[1:]]
		if len(targets) == 0 {
			return 0, 0, 0, 0, false
		}
		target := targets[0]
		if slices.Contains(stack, target) {
			return 0, 0, 0, 0, false
		}
		stack = append(stack, eid, target)
		lm := sc.staticLocalMatrixCtx(target, depth, true, ctx)
		if ctx.aborted {
			return 0, 0, 0, 0, false
		}
		tm := m.Translate(e.geom.x, e.geom.y)
		if sc.elems[target].tag == "symbol" {
			tm = tm.Mult(symbolFitMatrix(sc, e, &sc.elems[target]))
		}
		tm = tm.Mult(lm)
		return sc.subtreeBounds(target, tm, stack, depth, true, ctx)
	}
	if e.tag == "text" {
		ts := sc.staticTextStyle(eid)
		if plain, ok := sc.isSimplePlainText(e, ts.preserveSpace); ok {
			x, _ := textAttrNum(e.attrs, "x")
			y, _ := textAttrNum(e.attrs, "y")
			dx, _ := textAttrNum(e.attrs, "dx")
			dy, _ := textAttrNum(e.attrs, "dy")
			tl, _ := textAttrNum(e.attrs, "textLength")
			key := textCacheKey{
				x: x + dx, y: y + dy, textLength: tl, stretchGlyphs: textStretchGlyphs(e.attrs),
				fontSize: ts.fontSize, letterSpacing: ts.letterSpacing,
				anchor: ts.anchor, baseline: ts.baseline, decoration: ts.decoration,
				bold: ts.bold, italic: ts.italic, mono: ts.mono, serif: ts.serif,
				preserveSpace: ts.preserveSpace,
			}
			p := sc.cachedSimpleTextPath(e, plain, key)
			return pathBoundsTransformed(p, m)
		}
		return 0, 0, 0, 0, false
	}
	if e.geom != nil && e.geom.kind != geomNone {
		return pathBoundsTransformed(e.path, m)
	}
	stack = append(stack, eid)
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, cid := range e.children {
		if ctx.aborted {
			return 0, 0, 0, 0, false
		}
		c := &sc.elems[cid]
		if c.tag == "defs" || c.tag == "clipPath" || c.tag == "mask" || c.tag == "marker" || c.tag == "pattern" ||
			c.kind == kindGradient || c.kind == kindNonRendered {
			continue
		}
		if c.isDisplayNone() {
			continue
		}
		lm := sc.staticLocalMatrixCtx(cid, depth, amplified, ctx)
		if ctx.aborted {
			return 0, 0, 0, 0, false
		}
		cm := m.Mult(lm)
		cx0, cy0, cx1, cy1, cok := sc.subtreeBounds(cid, cm, stack, depth, amplified, ctx)
		if ctx.aborted {
			return 0, 0, 0, 0, false
		}
		if cok {
			minX = min(minX, cx0)
			minY = min(minY, cy0)
			maxX = max(maxX, cx1)
			maxY = max(maxY, cy1)
			ok = true
		}
	}
	if ctx.aborted {
		return 0, 0, 0, 0, false
	}
	return minX, minY, maxX, maxY, ok
}

func (sc *scene) staticRawTransformCtx(eid svganim.ElemID, depth int, amplified bool, ctx *boundsCtx) rasterx.Matrix2D {
	sp := sc.elems[eid].spec
	if sp == nil || sp.bits&pbTransform == 0 || sp.extra == nil {
		return rasterx.Identity
	}
	ex := sp.extra
	if ex.hasXformVal && ex.xformHasPct {
		return sc.resolveTransformValueCtx(eid, ex.xformVal, ex.tbox, depth, amplified, ctx)
	}
	return ex.xform
}

func (sc *scene) resolveTransformValue(eid svganim.ElemID, v svganim.Value, tbox transformBoxKind) rasterx.Matrix2D {
	return sc.resolveTransformValueCtx(eid, v, tbox, 0, false, nil)
}

func (sc *scene) resolveTransformValueCtx(eid svganim.ElemID, v svganim.Value, tbox transformBoxKind, depth int, amplified bool, bctx *boundsCtx) rasterx.Matrix2D {
	vb := sc.doc.viewBox
	ctx := svganim.EvalCtx{
		Viewport: svganim.Rect{X: 0, Y: 0, W: vb.W, H: vb.H},
		FontSize: 16,
	}
	if tbox == tbFillBox || tbox == tbStrokeBox {
		ctx.FillBox = func() svganim.Rect { r, _ := sc.elemLocalBoundsCtx(eid, depth, amplified, bctx); return r }
	}
	return v.ToMatrix(&ctx)
}

func (sc *scene) staticLocalMatrixCtx(eid svganim.ElemID, depth int, amplified bool, ctx *boundsCtx) rasterx.Matrix2D {
	sp := sc.elems[eid].spec
	if sp == nil || sp.bits&pbTransform == 0 || sp.extra == nil {
		return rasterx.Identity
	}
	m := sc.staticRawTransformCtx(eid, depth, amplified, ctx)
	if ctx != nil && ctx.aborted {
		return rasterx.Identity
	}
	if sp.bits&pbTransformOrigin != 0 {
		ox, oy := sc.resolveOriginCtx(eid, sp.extra.origin, sp.extra.tbox, depth, amplified, ctx)
		if ctx != nil && ctx.aborted {
			return rasterx.Identity
		}
		if ox != 0 || oy != 0 {
			m = rasterx.Identity.Translate(ox, oy).Mult(m).Translate(-ox, -oy)
		}
	}
	return m
}

func (sc *scene) resolveOrigin(eid svganim.ElemID, origin [2]svganim.OriginAxis, tbox transformBoxKind) (ox, oy float64) {
	return sc.resolveOriginCtx(eid, origin, tbox, 0, false, nil)
}

func (sc *scene) resolveOriginCtx(eid svganim.ElemID, origin [2]svganim.OriginAxis, tbox transformBoxKind, depth int, amplified bool, ctx *boundsCtx) (ox, oy float64) {
	var box svganim.Rect
	switch tbox {
	case tbFillBox, tbStrokeBox:
		box, _ = sc.elemLocalBoundsCtx(eid, depth, amplified, ctx)
	default: // tbViewBox: CSS Transforms 1 defines reference box origin (0,0), size viewBox W×H.
		box = svganim.Rect{X: 0, Y: 0, W: sc.doc.viewBox.W, H: sc.doc.viewBox.H}
	}
	if origin[0].Unit == svganim.UnitPct {
		ox = box.X + (origin[0].Val/100)*box.W
	} else {
		ox = box.X + origin[0].Val
	}
	if origin[1].Unit == svganim.UnitPct {
		oy = box.Y + (origin[1].Val/100)*box.H
	} else {
		oy = box.Y + origin[1].Val
	}
	return ox, oy
}
