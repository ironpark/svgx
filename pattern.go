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
		contentM = rasterx.Identity.Scale(w/spec.viewBox.W, h/spec.viewBox.H).Translate(-spec.viewBox.X, -spec.viewBox.Y)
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
	if fw > maxPatternTileDim || fh > maxPatternTileDim {
		shrink := min(maxPatternTileDim/fw, maxPatternTileDim/fh)
		fw *= shrink
		fh *= shrink
	}
	tilePxW := max(1, int(math.Ceil(fw)))
	tilePxH := max(1, int(math.Ceil(fh)))

	tile := p.rasterizePatternTile(patIdx, pat, tilePxW, tilePxH)
	if tile == nil {
		return rasterx.Paint{}
	}

	inv := tileToDev.Invert()
	kx := float64(tilePxW) / pat.w
	ky := float64(tilePxH) / pat.h
	patX, patY, patW, patH := pat.x, pat.y, pat.w, pat.h
	pix := tile.Pix
	stride := tile.Stride
	op := min(max(opacity, 0), 1)
	fullOp := op >= 1.0-1e-9

	return rasterx.FuncPaint(func(x, y int) color.RGBA64 {
		fx := float64(x) + 0.5
		fy := float64(y) + 0.5
		px := inv.A*fx + inv.C*fy + inv.E
		py := inv.B*fx + inv.D*fy + inv.F
		u := math.Mod(px-patX, patW)
		if u < 0 {
			u += patW
		}
		v := math.Mod(py-patY, patH)
		if v < 0 {
			v += patH
		}
		tx := int(u * kx)
		if tx >= tilePxW {
			tx = tilePxW - 1
		} else if tx < 0 {
			tx = 0
		}
		ty := int(v * ky)
		if ty >= tilePxH {
			ty = tilePxH - 1
		} else if ty < 0 {
			ty = 0
		}
		off := ty*stride + tx*4
		r, g, b, a := uint32(pix[off]), uint32(pix[off+1]), uint32(pix[off+2]), uint32(pix[off+3])
		if a == 0 {
			return color.RGBA64{}
		}
		r *= 0x101
		g *= 0x101
		b *= 0x101
		a *= 0x101
		if !fullOp {
			r = uint32(math.Round(float64(r) * op))
			g = uint32(math.Round(float64(g) * op))
			b = uint32(math.Round(float64(b) * op))
			a = uint32(math.Round(float64(a) * op))
		}
		return color.RGBA64{R: uint16(r), G: uint16(g), B: uint16(b), A: uint16(a)}
	})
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
