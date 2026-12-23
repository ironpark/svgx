// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type aspectAlign uint8

const (
	alignXMidYMid aspectAlign = iota // SVG default (zero value)
	alignNone
	alignXMinYMin
	alignXMidYMin
	alignXMaxYMin
	alignXMinYMid
	alignXMaxYMid
	alignXMinYMax
	alignXMidYMax
	alignXMaxYMax
)

type preserveAspectRatio struct {
	align aspectAlign
	slice bool
}

// parsePreserveAspectRatio parses an SVG preserveAspectRatio attribute value
// (e.g. "none", "xMinYMin meet", "xMaxYMid slice", "defer xMidYMid meet").
func parsePreserveAspectRatio(s string) (preserveAspectRatio, bool) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return preserveAspectRatio{}, false
	}
	if strings.EqualFold(fields[0], "defer") {
		fields = fields[1:]
		if len(fields) == 0 {
			return preserveAspectRatio{}, false
		}
	}
	var align aspectAlign
	switch strings.ToLower(fields[0]) {
	case "none":
		return preserveAspectRatio{align: alignNone}, true
	case "xminymin":
		align = alignXMinYMin
	case "xmidymin":
		align = alignXMidYMin
	case "xmaxymin":
		align = alignXMaxYMin
	case "xminymid":
		align = alignXMinYMid
	case "xmidymid":
		align = alignXMidYMid
	case "xmaxymid":
		align = alignXMaxYMid
	case "xminymax":
		align = alignXMinYMax
	case "xmidymax":
		align = alignXMidYMax
	case "xmaxymax":
		align = alignXMaxYMax
	default:
		return preserveAspectRatio{}, false
	}
	var slice bool
	if len(fields) >= 2 {
		switch strings.ToLower(fields[1]) {
		case "meet":
			slice = false
		case "slice":
			slice = true
		default:
			return preserveAspectRatio{}, false
		}
	}
	return preserveAspectRatio{align: align, slice: slice}, true
}

func (p preserveAspectRatio) params(vb Rect, dstW, dstH float64) (sx, sy, tx, ty float64, ok bool) {
	if !(vb.W > 0 && vb.H > 0 && dstW > 0 && dstH > 0) {
		return 1, 1, 0, 0, false
	}
	if p.align == alignNone {
		return dstW / vb.W, dstH / vb.H, 0, 0, true
	}
	var s float64
	if p.slice {
		s = max(dstW/vb.W, dstH/vb.H)
	} else {
		s = min(dstW/vb.W, dstH/vb.H)
	}
	remX := dstW - float64(vb.W*s)
	remY := dstH - float64(vb.H*s)
	switch p.align {
	case alignXMinYMin, alignXMinYMid, alignXMinYMax:
		tx = 0
	case alignXMidYMin, alignXMidYMid, alignXMidYMax:
		tx = remX / 2
	case alignXMaxYMin, alignXMaxYMid, alignXMaxYMax:
		tx = remX
	}
	switch p.align {
	case alignXMinYMin, alignXMidYMin, alignXMaxYMin:
		ty = 0
	case alignXMinYMid, alignXMidYMid, alignXMaxYMid:
		ty = remY / 2
	case alignXMinYMax, alignXMidYMax, alignXMaxYMax:
		ty = remY
	}
	return s, s, tx, ty, true
}

// fitMatrix maps vb into (0, 0)-(dstW, dstH) according to p.
func (p preserveAspectRatio) fitMatrix(vb Rect, dstW, dstH float64) Matrix {
	var m Matrix
	sx, sy, tx, ty, ok := p.params(vb, dstW, dstH)
	if !ok {
		return m
	}
	m.Translate(-vb.X, -vb.Y)
	m.Scale(sx, sy)
	m.Translate(tx, ty)
	return m
}

// fitMatrix2D maps vb into (0, 0)-(dstW, dstH) as a rasterx.Matrix2D.
func (p preserveAspectRatio) fitMatrix2D(vb svganim.Rect, dstW, dstH float64) rasterx.Matrix2D {
	sx, sy, tx, ty, ok := p.params(Rect(vb), dstW, dstH)
	if !ok {
		return rasterx.Identity
	}
	return rasterx.Identity.Translate(tx, ty).Scale(sx, sy).Translate(-vb.X, -vb.Y)
}

// parseViewBox reads a viewBox attribute, which has to have an area.
func parseViewBox(s string) (Rect, bool) {
	var pp pathParser
	if err := pp.readPoints(s); err != nil || len(pp.points) != 4 || !(pp.points[2] > 0 && pp.points[3] > 0) {
		return Rect{}, false
	}
	return Rect{X: pp.points[0], Y: pp.points[1], W: pp.points[2], H: pp.points[3]}, true
}

// viewportFit is where a nested <svg> or a <symbol> stands: its viewport, a
// box in the user space around it, and what maps its content there.
type viewportFit struct {
	box     Rect
	content rasterx.Matrix2D // from the content's user space into the one around it
	clip    bool             // what overflows the box is not drawn
}

// fitViewport places the <svg> or <symbol> eid, in the size the <use> that
// draws it gives, if one does (use is -1 where none does). An <svg> without a
// size, or a <symbol>, is as large as the viewport around it.
func (sc *scene) fitViewport(eid, use svganim.ElemID) viewportFit {
	e := &sc.elems[eid]
	lc := sc.lens[eid]
	at := lc
	if use >= 0 {
		at = sc.lens[use]
	}
	f := viewportFit{box: Rect{W: at.vw, H: at.vh}, content: rasterx.Identity, clip: true}
	if sp := e.spec; sp != nil && sp.bits&pbOverflow != 0 {
		f.clip = !sp.extra.overflowVisible
	}
	var vb, refX, refY = Rect{}, "", ""
	hasVB := false
	var par preserveAspectRatio
	size := func(a xml.Attr, lc lengthCtx) {
		switch a.Name.Local {
		case "width":
			if v, err := parseLength(a.Value, lc, axisX); err == nil && v >= 0 && isFinite(v) {
				f.box.W = v
			}
		case "height":
			if v, err := parseLength(a.Value, lc, axisY); err == nil && v >= 0 && isFinite(v) {
				f.box.H = v
			}
		}
	}
	for _, a := range e.attrs {
		switch a.Name.Local {
		case "x":
			if v, err := parseLength(a.Value, lc, axisX); err == nil && isFinite(v) {
				f.box.X = v
			}
		case "y":
			if v, err := parseLength(a.Value, lc, axisY); err == nil && isFinite(v) {
				f.box.Y = v
			}
		case "viewBox":
			vb, hasVB = parseViewBox(a.Value)
		case "preserveAspectRatio":
			if p, ok := parsePreserveAspectRatio(a.Value); ok {
				par = p
			}
		case "refX":
			refX = a.Value
		case "refY":
			refY = a.Value
		default:
			size(a, lc)
		}
	}
	if e.spec != nil && e.spec.bits&pbGeometry != 0 {
		for _, a := range e.spec.extra.geom {
			size(a, lc)
		}
	}
	if use >= 0 {
		for _, a := range sc.elems[use].attrs {
			size(a, at)
		}
	}
	f.content = rasterx.Identity.Translate(f.box.X, f.box.Y)
	inner := Rect{W: f.box.W, H: f.box.H}
	if hasVB {
		f.content = f.content.Mult(par.fitMatrix2D(svganim.Rect(vb), f.box.W, f.box.H))
		inner = vb
	}
	if e.tag == "symbol" && (refX != "" || refY != "") {
		x := symbolRef(refX, inner.X, inner.W)
		y := symbolRef(refY, inner.Y, inner.H)
		dx, dy := f.content.Transform(x, y)
		f.box.X -= dx
		f.box.Y -= dy
		f.content = rasterx.Identity.Translate(-dx, -dy).Mult(f.content)
	}
	return f
}

// symbolRef reads a refX or refY: a length, or a place in the box from at,
// size long.
func symbolRef(s string, at, size float64) float64 {
	switch s = strings.ToLower(strings.TrimSpace(s)); s {
	case "left", "top":
		return at
	case "center":
		return at + float64(size/2)
	case "right", "bottom":
		return at + size
	}
	v, err := parseLength(s, lengthCtx{vw: size, em: 16}, axisX)
	if err != nil || !isFinite(v) {
		return 0
	}
	return v
}
