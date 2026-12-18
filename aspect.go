// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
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

// symbolFitMatrix returns the viewBox-to-viewport matrix for <use href="#sym">.
func symbolFitMatrix(sc *scene, useElem, symElem *element) rasterx.Matrix2D {
	var vb svganim.Rect
	var hasVB bool
	var par preserveAspectRatio
	for _, a := range symElem.attrs {
		switch a.Name.Local {
		case "viewBox":
			var pp pathParser
			if err := pp.readPoints(a.Value); err == nil && len(pp.points) == 4 && pp.points[2] > 0 && pp.points[3] > 0 {
				vb = svganim.Rect{X: pp.points[0], Y: pp.points[1], W: pp.points[2], H: pp.points[3]}
				hasVB = true
			}
		case "preserveAspectRatio":
			if p, ok := parsePreserveAspectRatio(a.Value); ok {
				par = p
			}
		}
	}
	if !hasVB {
		return rasterx.Identity
	}
	w, h := vb.W, vb.H
	hasW, hasH := false, false
	for _, a := range useElem.attrs {
		switch a.Name.Local {
		case "width":
			if v, pct, ok := parsePatternCoord(a.Value); ok && v > 0 {
				if pct {
					v *= sc.doc.viewBox.W
				}
				w, hasW = v, true
			}
		case "height":
			if v, pct, ok := parsePatternCoord(a.Value); ok && v > 0 {
				if pct {
					v *= sc.doc.viewBox.H
				}
				h, hasH = v, true
			}
		}
	}
	if !hasW && hasH {
		w = vb.W * (h / vb.H)
	} else if hasW && !hasH {
		h = vb.H * (w / vb.W)
	}
	return par.fitMatrix2D(vb, w, h)
}
