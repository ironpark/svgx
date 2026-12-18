// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

const maxPatternTileDim = 1024

type parsedPattern struct {
	x, y            float64
	w, h            float64
	hasX, hasY      bool
	hasW, hasH      bool
	xPct, yPct      bool
	wPct, hPct      bool
	units           unitKind
	hasUnits        bool
	contentUnits    unitKind
	hasContentUnits bool
	transform       rasterx.Matrix2D
	hasTransform    bool
	viewBox         svganim.Rect
	hasViewBox      bool
	aspect          preserveAspectRatio
	hasAspect       bool
	href            string
}

type patternScope struct {
	x, y      float64
	w, h      float64
	transform rasterx.Matrix2D
	itemStart int32
	itemCount int32
	empty     bool
}

type patternScopeKey struct {
	patElem    svganim.ElemID
	targetBBox svganim.Rect
	hasBBox    bool
}

type patTileKey struct {
	patIdx int32
	w, h   int
}

func parsePatternAttrs(attrs []xml.Attr) parsedPattern {
	p := parsedPattern{
		units:        unitsObjectBoundingBox,
		contentUnits: unitsUserSpaceOnUse,
		transform:    rasterx.Identity,
	}
	var href, xlinkHref string
	for _, a := range attrs {
		switch a.Name.Local {
		case "x":
			if v, pct, ok := parsePatternCoord(a.Value); ok {
				p.x, p.xPct, p.hasX = v, pct, true
			}
		case "y":
			if v, pct, ok := parsePatternCoord(a.Value); ok {
				p.y, p.yPct, p.hasY = v, pct, true
			}
		case "width":
			if v, pct, ok := parsePatternCoord(a.Value); ok {
				p.w, p.wPct, p.hasW = v, pct, true
			}
		case "height":
			if v, pct, ok := parsePatternCoord(a.Value); ok {
				p.h, p.hPct, p.hasH = v, pct, true
			}
		case "patternUnits":
			switch strings.TrimSpace(a.Value) {
			case "userSpaceOnUse":
				p.units, p.hasUnits = unitsUserSpaceOnUse, true
			case "objectBoundingBox":
				p.units, p.hasUnits = unitsObjectBoundingBox, true
			}
		case "patternContentUnits":
			switch strings.TrimSpace(a.Value) {
			case "userSpaceOnUse":
				p.contentUnits, p.hasContentUnits = unitsUserSpaceOnUse, true
			case "objectBoundingBox":
				p.contentUnits, p.hasContentUnits = unitsObjectBoundingBox, true
			}
		case "patternTransform":
			var pp parser
			if m, err := pp.parseTransformFrom(rasterx.Identity, a.Value); err == nil {
				p.transform, p.hasTransform = m, true
			}
		case "viewBox":
			var pp pathParser
			if err := pp.readPoints(a.Value); err == nil && len(pp.points) == 4 && pp.points[2] > 0 && pp.points[3] > 0 {
				p.viewBox = svganim.Rect{X: pp.points[0], Y: pp.points[1], W: pp.points[2], H: pp.points[3]}
				p.hasViewBox = true
			}
		case "preserveAspectRatio":
			if par, ok := parsePreserveAspectRatio(a.Value); ok {
				p.aspect, p.hasAspect = par, true
			}
		case "href":
			if a.Name.Space == "" {
				href = strings.TrimSpace(a.Value)
			} else {
				xlinkHref = strings.TrimSpace(a.Value)
			}
		}
	}
	if href != "" {
		p.href = href
	} else {
		p.href = xlinkHref
	}
	return p
}

func parsePatternCoord(s string) (val float64, pct bool, ok bool) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "%") {
		f, err := parseFloat(strings.TrimSuffix(s, "%"), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false, false
		}
		return f / 100.0, true, true
	}
	s = strings.TrimSuffix(s, "px")
	f, err := parseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false, false
	}
	return f, false, true
}

func (sc *scene) resolvePatternSpec(eid svganim.ElemID) (parsedPattern, []svganim.ElemID) {
	spec := sc.patternSpecs[eid]
	children := sc.elems[eid].children
	if spec.href == "" {
		return spec, children
	}
	var visited [8]svganim.ElemID
	seen := append(visited[:0], eid)
	cur := spec
	for strings.HasPrefix(cur.href, "#") {
		refID := cur.href[1:]
		baseID, ok := sc.patterns[refID]
		if !ok || slices.Contains(seen, baseID) {
			break
		}
		seen = append(seen, baseID)
		base := sc.patternSpecs[baseID]
		if !spec.hasX && base.hasX {
			spec.x, spec.xPct, spec.hasX = base.x, base.xPct, true
		}
		if !spec.hasY && base.hasY {
			spec.y, spec.yPct, spec.hasY = base.y, base.yPct, true
		}
		if !spec.hasW && base.hasW {
			spec.w, spec.wPct, spec.hasW = base.w, base.wPct, true
		}
		if !spec.hasH && base.hasH {
			spec.h, spec.hPct, spec.hasH = base.h, base.hPct, true
		}
		if !spec.hasUnits && base.hasUnits {
			spec.units, spec.hasUnits = base.units, true
		}
		if !spec.hasContentUnits && base.hasContentUnits {
			spec.contentUnits, spec.hasContentUnits = base.contentUnits, true
		}
		if !spec.hasTransform && base.hasTransform {
			spec.transform, spec.hasTransform = base.transform, true
		}
		if !spec.hasViewBox && base.hasViewBox {
			spec.viewBox, spec.hasViewBox = base.viewBox, true
		}
		if !spec.hasAspect && base.hasAspect {
			spec.aspect, spec.hasAspect = base.aspect, true
		}
		if len(children) == 0 && len(sc.elems[baseID].children) > 0 {
			children = sc.elems[baseID].children
		}
		cur = base
	}
	return spec, children
}

func (sc *scene) patternNeedsOBB(patElem svganim.ElemID) bool {
	spec, _ := sc.resolvePatternSpec(patElem)
	return spec.units == unitsObjectBoundingBox || (!spec.hasViewBox && spec.contentUnits == unitsObjectBoundingBox)
}

func (ev *evaluator) pushPattern(patElem svganim.ElemID, targetBBox svganim.Rect, hasTargetBBox bool) int32 {
	if ev.err != nil {
		return -1
	}
	if slices.Contains(ev.patStack, patElem) {
		return -1 // cyclic pattern reference
	}
	sc := ev.sc
	spec, children := sc.resolvePatternSpec(patElem)

	var keyBBox svganim.Rect
	var keyHasBBox bool
	if sc.patternNeedsOBB(patElem) {
		keyBBox, keyHasBBox = targetBBox, hasTargetBBox
	}
	key := patternScopeKey{
		patElem:    patElem,
		targetBBox: keyBBox,
		hasBBox:    keyHasBBox,
	}
	if idx, ok := ev.fr.patScopes[key]; ok {
		return idx
	}

	ev.expanded++
	if ev.expanded > sc.doc.limits.expanded {
		ev.err = ErrExpansionLimit
		return -1
	}

	vb := sc.doc.viewBox
	var x, y, w, h float64
	if spec.units == unitsUserSpaceOnUse {
		if spec.xPct {
			x = spec.x * vb.W
		} else {
			x = spec.x
		}
		if spec.yPct {
			y = spec.y * vb.H
		} else {
			y = spec.y
		}
		if spec.wPct {
			w = spec.w * vb.W
		} else {
			w = spec.w
		}
		if spec.hPct {
			h = spec.h * vb.H
		} else {
			h = spec.h
		}
	} else {
		if !hasTargetBBox || targetBBox.W <= 0 || targetBBox.H <= 0 {
			return -1
		}
		x = targetBBox.X + spec.x*targetBBox.W
		y = targetBBox.Y + spec.y*targetBBox.H
		w = spec.w * targetBBox.W
		h = spec.h * targetBBox.H
	}

	patIdx := int32(len(ev.fr.patterns))
	ps := patternScope{
		x:         x,
		y:         y,
		w:         w,
		h:         h,
		transform: spec.transform,
	}
	if !spec.hasW || !spec.hasH || w <= 0 || h <= 0 || math.IsNaN(x+y+w+h) || math.IsInf(x+y+w+h, 0) || len(children) == 0 {
		ps.empty = true
		ev.fr.patterns = append(ev.fr.patterns, ps)
		if ev.fr.patScopes == nil {
			ev.fr.patScopes = make(map[patternScopeKey]int32, 4)
		}
		ev.fr.patScopes[key] = patIdx
		return patIdx
	}

	contentM := rasterx.Identity
	if spec.hasViewBox && spec.viewBox.W > 0 && spec.viewBox.H > 0 {
		contentM = spec.aspect.fitMatrix2D(spec.viewBox, w, h)
	} else if spec.contentUnits == unitsObjectBoundingBox && hasTargetBBox {
		contentM = rasterx.Identity.Scale(targetBBox.W, targetBBox.H)
	}

	ev.fr.patterns = append(ev.fr.patterns, ps)
	if ev.fr.patScopes == nil {
		ev.fr.patScopes = make(map[patternScopeKey]int32, 4)
	}
	ev.fr.patScopes[key] = patIdx

	ev.patStack = append(ev.patStack, patElem)
	savedDest := ev.destItems
	savedInClip := ev.inClip
	itemStart := int32(len(ev.fr.patItems))
	ev.destItems = &ev.fr.patItems
	ev.inClip = false

	rootColor := ev.opts.currentColor
	if rootColor == nil {
		rootColor = color.NRGBA{0, 0, 0, 0xff}
	}
	patState := defaultEvalState(contentM, rootColor, -1)
	for _, cid := range children {
		ev.evalElem(cid, patState, true)
		if ev.err != nil {
			break
		}
	}

	ev.inClip = savedInClip
	ev.destItems = savedDest
	ev.patStack = ev.patStack[:len(ev.patStack)-1]

	ev.fr.patterns[patIdx].itemStart = itemStart
	ev.fr.patterns[patIdx].itemCount = int32(len(ev.fr.patItems)) - itemStart
	if ev.fr.patterns[patIdx].itemCount == 0 {
		ev.fr.patterns[patIdx].empty = true
	}
	return patIdx
}

// patternPaint renders the single pattern tile for patIdx at the device scale
// implied by m and returns a repeating rasterx.FuncPaint.
func (p *painter) patternPaint(patIdx int32, opacity float64, m rasterx.Matrix2D) rasterx.Paint {
	if p == nil || p.frame == nil || patIdx < 0 || int(patIdx) >= len(p.frame.patterns) || opacity <= 0 {
		return rasterx.Paint{}
	}
	pat := &p.frame.patterns[patIdx]
	if pat.empty || pat.w <= 0 || pat.h <= 0 || pat.itemCount <= 0 {
		return rasterx.Paint{}
	}
	// Bounds-only measurement pass: report coverage without rasterizing the tile.
	if p.scanner.Dest == nil && p.scanner.DestAlpha == nil {
		return rasterx.ColorPaint(color.NRGBA{0xff, 0xff, 0xff, 0xff})
	}
	tileToDev := m.Mult(pat.transform)
	det := tileToDev.A*tileToDev.D - tileToDev.B*tileToDev.C
	if math.Abs(det) < 1e-12 || math.IsNaN(det) || math.IsInf(det, 0) {
		return rasterx.Paint{}
	}
	scaleX := math.Hypot(tileToDev.A, tileToDev.B)
	scaleY := math.Hypot(tileToDev.C, tileToDev.D)
	if !(scaleX > 0) || !(scaleY > 0) {
		return rasterx.Paint{}
	}
	fw := pat.w * scaleX
	fh := pat.h * scaleY
	if math.IsNaN(fw) || math.IsNaN(fh) || fw <= 0 || fh <= 0 {
		return rasterx.Paint{}
	}
	if math.IsInf(fw, 0) {
		fw = maxPatternTileDim
	}
	if math.IsInf(fh, 0) {
		fh = maxPatternTileDim
	}
	if fw > maxPatternTileDim || fh > maxPatternTileDim {
		shrink := min(maxPatternTileDim/fw, maxPatternTileDim/fh)
		fw *= shrink
		fh *= shrink
	}
	tilePxW := max(1, min(maxPatternTileDim, int(math.Ceil(fw))))
	tilePxH := max(1, min(maxPatternTileDim, int(math.Ceil(fh))))

	tile := p.rasterizePatternTile(patIdx, pat, tilePxW, tilePxH)
	if tile == nil {
		return rasterx.Paint{}
	}

	inv := tileToDev.Invert()
	ps := &p.patSpan
	*ps = patternSpanPainter{
		pix:     tile.Pix,
		stride:  tile.Stride,
		tileW:   tilePxW,
		tileH:   tilePxH,
		patX:    pat.x,
		patY:    pat.y,
		patW:    pat.w,
		patH:    pat.h,
		invPatW: 1.0 / pat.w,
		invPatH: 1.0 / pat.h,
		kx:      float64(tilePxW) / pat.w,
		ky:      float64(tilePxH) / pat.h,
		inv:     inv,
		op:      min(max(opacity, 0), 1),
		fullOp:  opacity >= 1.0-1e-9,
		nearest: (tilePxW == 1 && tilePxH == 1) || (math.Abs(tileToDev.B) < 1e-6 && math.Abs(tileToDev.C) < 1e-6 && math.Abs(math.Abs(fw-float64(tilePxW))) < 1e-3 && math.Abs(math.Abs(fh-float64(tilePxH))) < 1e-3 && math.Abs(scaleX-float64(tilePxW)/pat.w) < 1e-6 && math.Abs(scaleY-float64(tilePxH)/pat.h) < 1e-6),
	}
	return rasterx.Paint{Span: ps}
}

// patternSpanPainter blends a repeating pattern tile directly over a row span
// without per-pixel FuncPaint closures or math.Mod calls.
type patternSpanPainter struct {
	pix     []uint8
	stride  int
	tileW   int
	tileH   int
	patX    float64
	patY    float64
	patW    float64
	patH    float64
	invPatW float64
	invPatH float64
	kx      float64
	ky      float64
	inv     rasterx.Matrix2D
	op      float64
	fullOp  bool
	nearest bool
}

func wrapUnitFloat(d, period, invPeriod float64) float64 {
	r := d - float64(math.Floor(d*invPeriod)*period)
	if r < 0 {
		r += period
	} else if r >= period {
		r -= period
	}
	return r
}

func (ps *patternSpanPainter) BlendSpan(pix []uint8, mask []uint16, alphaMask []uint8, x0, y int) {
	fx := float64(x0) + 0.5
	fy := float64(y) + 0.5
	px := float64(ps.inv.A*fx) + float64(ps.inv.C*fy) + ps.inv.E - ps.patX
	py := float64(ps.inv.B*fx) + float64(ps.inv.D*fy) + ps.inv.F - ps.patY
	stepX, stepY := ps.inv.A, ps.inv.B
	tw, th := ps.tileW, ps.tileH
	tpix, stride := ps.pix, ps.stride
	patW, patH := ps.patW, ps.patH
	invW, invH := ps.invPatW, ps.invPatH
	kx, ky := ps.kx, ps.ky
	op, fullOp := ps.op, ps.fullOp
	nearest := ps.nearest

	for i, ma16 := range mask {
		if ma16 == 0 {
			px += stepX
			py += stepY
			continue
		}
		var am uint32 = 255
		if alphaMask != nil {
			am = uint32(alphaMask[i])
			if am == 0 {
				px += stepX
				py += stepY
				continue
			}
		}
		u := wrapUnitFloat(px, patW, invW)
		v := wrapUnitFloat(py, patH, invH)
		px += stepX
		py += stepY

		var sr, sg, sb, sa uint32
		if nearest {
			tx := int(u * kx)
			if tx >= tw {
				tx = tw - 1
			} else if tx < 0 {
				tx = 0
			}
			ty := int(v * ky)
			if ty >= th {
				ty = th - 1
			} else if ty < 0 {
				ty = 0
			}
			off := ty*stride + tx*4
			sa = uint32(tpix[off+3])
			if sa == 0 {
				continue
			}
			sr = uint32(tpix[off]) * 0x101
			sg = uint32(tpix[off+1]) * 0x101
			sb = uint32(tpix[off+2]) * 0x101
			sa *= 0x101
		} else {
			su := float64(u*kx) - 0.5
			sv := float64(v*ky) - 0.5
			if math.IsNaN(su) || math.IsNaN(sv) {
				continue
			}
			x0f := math.Floor(su)
			y0f := math.Floor(sv)
			wx := su - x0f
			wy := sv - y0f
			tx0 := int(x0f) % tw
			if tx0 < 0 {
				tx0 += tw
			}
			ty0 := int(y0f) % th
			if ty0 < 0 {
				ty0 += th
			}
			tx1 := tx0 + 1
			if tx1 >= tw {
				tx1 = 0
			}
			ty1 := ty0 + 1
			if ty1 >= th {
				ty1 = 0
			}
			o00 := ty0*stride + tx0*4
			o10 := ty0*stride + tx1*4
			o01 := ty1*stride + tx0*4
			o11 := ty1*stride + tx1*4
			omx := 1.0 - wx
			omy := 1.0 - wy
			w00 := float64(omx * omy)
			w10 := float64(wx * omy)
			w01 := float64(omx * wy)
			w11 := float64(wx * wy)
			fa := float64(float64(tpix[o00+3])*w00) + float64(float64(tpix[o10+3])*w10) + float64(float64(tpix[o01+3])*w01) + float64(float64(tpix[o11+3])*w11)
			if fa <= 0 {
				continue
			}
			fr := float64(float64(tpix[o00])*w00) + float64(float64(tpix[o10])*w10) + float64(float64(tpix[o01])*w01) + float64(float64(tpix[o11])*w11)
			fg := float64(float64(tpix[o00+1])*w00) + float64(float64(tpix[o10+1])*w10) + float64(float64(tpix[o01+1])*w01) + float64(float64(tpix[o11+1])*w11)
			fb := float64(float64(tpix[o00+2])*w00) + float64(float64(tpix[o10+2])*w10) + float64(float64(tpix[o01+2])*w01) + float64(float64(tpix[o11+2])*w11)
			sr = min(uint32(float64(fr*257.0)+0.5), 65535)
			sg = min(uint32(float64(fg*257.0)+0.5), 65535)
			sb = min(uint32(float64(fb*257.0)+0.5), 65535)
			sa = min(uint32(float64(fa*257.0)+0.5), 65535)
		}
		if !fullOp {
			sr = uint32(float64(float64(sr)*op) + 0.5)
			sg = uint32(float64(float64(sg)*op) + 0.5)
			sb = uint32(float64(float64(sb)*op) + 0.5)
			sa = uint32(float64(float64(sa)*op) + 0.5)
		}
		if am < 255 {
			sr = sr * am / 255
			sg = sg * am / 255
			sb = sb * am / 255
			sa = sa * am / 255
		}
		q := pix[4*i : 4*i+4 : 4*i+4]
		ma := uint32(ma16)
		if ma == 0xffff && sa == 0xffff {
			q[0], q[1], q[2], q[3] = uint8(sr>>8), uint8(sg>>8), uint8(sb>>8), 0xff
			continue
		}
		a := 0xffff - (sa * ma / 0xffff)
		q[0] = uint8(uint16((uint32(q[0])*0x101*a+sr*ma)/0xffff) >> 8)
		q[1] = uint8(uint16((uint32(q[1])*0x101*a+sg*ma)/0xffff) >> 8)
		q[2] = uint8(uint16((uint32(q[2])*0x101*a+sb*ma)/0xffff) >> 8)
		q[3] = uint8(uint16((uint32(q[3])*0x101*a+sa*ma)/0xffff) >> 8)
	}
}

func (p *painter) rasterizePatternTile(patIdx int32, pat *patternScope, w, h int) *image.RGBA {
	key := patTileKey{patIdx: patIdx, w: w, h: h}
	if p.patTiles != nil {
		if cached, ok := p.patTiles[key]; ok {
			return cached
		}
	}
	tile := image.NewRGBA(image.Rect(0, 0, w, h))
	if p.patPainter == nil {
		p.patPainter = newPainter(w, h, tile, tile.Bounds())
	} else {
		p.patPainter.scanner.SetBounds(w, h)
		p.patPainter.scanner.Dest = tile
		p.patPainter.scanner.Targ = tile.Bounds()
		p.patPainter.dasher.SetBounds(w, h)
	}
	pp := p.patPainter
	prevFrame := pp.frame
	prevRoot := pp.rootColor
	prevCC := pp.currentColor
	pp.frame = p.frame
	pp.rootColor = p.rootColor
	pp.currentColor = p.currentColor
	pp.dasher.BeginDraw()
	nScopes := len(p.frame.scopes)
	if cap(pp.scopeClips) < nScopes {
		pp.scopeClips = make([]clipResult, nScopes)
	} else {
		pp.scopeClips = pp.scopeClips[:nScopes]
		clear(pp.scopeClips)
	}
	t := rasterx.Identity.Scale(float64(w)/pat.w, float64(h)/pat.h)
	start := int(pat.itemStart)
	end := start + int(pat.itemCount)
	renderItemRange(pp, p.frame, pp.scopeClips, p.frame.patItems, start, end, 1, t, tile.Bounds())
	pp.dasher.EndDraw()
	pp.scanner.Dest = nil
	pp.frame = prevFrame
	pp.rootColor = prevRoot
	pp.currentColor = prevCC
	pp.resetAlphaPool()
	clear(pp.scopeClips)

	if p.patTiles == nil {
		p.patTiles = make(map[patTileKey]*image.RGBA, 4)
	}
	if len(p.patTiles) < 64 {
		p.patTiles[key] = tile
	}
	return tile
}
