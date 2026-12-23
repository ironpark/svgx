// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// length reads a stroke's or a text's length, noting in p where it depends
// on the font's size.
func (lc *styleCtx) length(p *stylePatch, v string) (float64, error) {
	if isRelativeLength(v) {
		p.bits |= pbUsesEm
	}
	f, err := parseLength(v, lc.lengthCtx, axisDiag)
	if err == nil && !isFinite(f) {
		err = errParamMismatch
	}
	return f, err
}

// isCSSWide reports whether v is a keyword that every property takes.
func isCSSWide(v string) bool {
	switch len(v) {
	case len("unset"), len("revert"), len("initial"), len("revert-layer"):
		switch strings.ToLower(v) {
		case "inherit", "initial", "unset", "revert", "revert-layer":
			return true
		}
	}
	return false
}

// initialValues are the initial values of the properties that have one of
// their own to go back to.
var initialValues = map[string]string{
	"fill": "black", "stroke": "none", "color": "black",
	"fill-rule": "nonzero", "clip-rule": "nonzero",
	"fill-opacity": "1", "stroke-opacity": "1", "opacity": "1",
	"stroke-width": "1", "stroke-linecap": "butt", "stroke-linejoin": "miter", "stroke-miterlimit": "4",
	"stroke-dasharray": "none", "stroke-dashoffset": "0",
	"visibility": "visible", "display": "inline",
	"marker": "none", "marker-start": "none", "marker-mid": "none", "marker-end": "none",
	"clip-path": "none", "mask": "none", "filter": "none", "transform": "none",
	"translate": "none", "rotate": "none", "scale": "none",
	"mix-blend-mode": "normal", "isolation": "auto", "paint-order": "normal", "vector-effect": "none",
	"font-size": "medium", "font-weight": "normal", "font-style": "normal", "font-family": "sans-serif",
	"letter-spacing": "normal", "word-spacing": "normal", "text-anchor": "start", "text-transform": "none",
	"text-decoration": "none", "white-space": "normal", "dominant-baseline": "auto",
	"baseline-shift": "baseline", "writing-mode": "horizontal-tb", "mask-type": "luminance",
}

// inheritedBits are the bits of the properties that inherit: without them,
// an element has its parent's value.
var inheritedBits = map[string]patchBits{
	"fill": 0, "stroke": 0, // which have a bit for inheriting
	"color": pbColor, "fill-rule": pbFillRule, "clip-rule": pbClipRule,
	"fill-opacity": pbFillOpacity, "stroke-opacity": pbStrokeOpacity,
	"stroke-width": pbStrokeWidth, "stroke-linecap": pbLineCap, "stroke-linejoin": pbLineJoin,
	"stroke-miterlimit": pbMiterLimit, "stroke-dasharray": pbDash, "stroke-dashoffset": pbDashOffset,
	"visibility": pbVisibility,
	"marker":     pbMarkerStart | pbMarkerMid | pbMarkerEnd, "marker-start": pbMarkerStart,
	"marker-mid": pbMarkerMid, "marker-end": pbMarkerEnd,
	"paint-order": pbPaintOrder,
	"font-size":   pbFontSize, "font-weight": pbFontWeight, "font-style": pbFontStyle, "font-family": pbFontFamily,
	"letter-spacing": pbLetterSpacing, "word-spacing": pbWordSpacing, "text-anchor": pbTextAnchor,
	"text-transform": pbTextTransform, "white-space": pbWhiteSpace, "dominant-baseline": pbDominantBaseline,
	"writing-mode": pbWritingMode,
}

// cssWideValue is the value the keyword v stands for in property k, or false
// where it is the parent's.
func cssWideValue(k, v string) (string, bool) {
	v = strings.ToLower(v)
	if v == "inherit" {
		return v, false
	}
	_, inherits := inheritedBits[k]
	if v != "initial" && inherits {
		return "inherit", false
	}
	if init, ok := initialValues[k]; ok {
		return init, true
	}
	return v, false
}

// keywordPaint is the paint a keyword of fill and stroke names.
func keywordPaint(kw string) paint {
	switch kw {
	case "context-fill":
		return paint{context: contextFill}
	case "context-stroke":
		return paint{context: contextStroke}
	}
	return paint{current: true}
}

// setGeometry notes a CSS geometry property.
func (p *stylePatch) setGeometry(k, v string) {
	if k == "d" {
		if strings.EqualFold(v, "none") {
			v = ""
		} else if arg, ok := strings.CutPrefix(v, "path("); ok {
			v = strings.Trim(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(arg), ")")), `'"`)
		} else {
			return
		}
	} else {
		auto := strings.EqualFold(v, "auto")
		if auto && (k == "width" || k == "height") {
			v = "0"
		} else if auto && k != "rx" && k != "ry" {
			return
		}
		if _, err := parseLength(v, lengthCtx{}, axisX); err != nil && !auto {
			return // as if not declared
		}
	}
	p.bits |= pbGeometry
	ex := p.ensureExtra()
	ex.geom = append(ex.geom[:len(ex.geom):len(ex.geom)], xml.Attr{Name: xml.Name{Local: k}, Value: v})
}

// setTransformProp reads the translate, rotate or scale property.
func (p *stylePatch) setTransformProp(k, v string, lc *styleCtx) {
	bit := map[string]patchBits{"translate": pbTranslate, "rotate": pbRotate, "scale": pbScale}[k]
	if strings.EqualFold(v, "none") {
		p.bits &^= bit
		return
	}
	f := splitTopLevel(v)
	if len(f) == 0 || len(f) > 3 {
		return
	}
	switch k {
	case "translate":
		var t [2]svganim.OriginAxis
		for i := range min(len(f), 2) {
			if num, ok := strings.CutSuffix(f[i], "%"); ok {
				n, err := parseFloat(num, 64)
				if err != nil {
					return
				}
				t[i] = svganim.OriginAxis{Val: n, Unit: svganim.UnitPct}
				continue
			}
			n, err := lc.length(p, f[i])
			if err != nil {
				return
			}
			t[i] = svganim.OriginAxis{Val: n, Unit: svganim.UnitPx}
		}
		p.ensureExtra().translate = t
	case "rotate":
		if len(f) == 2 && strings.EqualFold(f[0], "z") {
			f = f[1:]
		}
		a, err := parseAngleRad(f[0])
		if err != nil || len(f) != 1 || !isFinite(a) {
			return
		}
		p.ensureExtra().rotate = a
	case "scale":
		x, err := parseScaleArg(f[0])
		if err != nil {
			return
		}
		y := x
		if len(f) > 1 {
			if y, err = parseScaleArg(f[1]); err != nil {
				return
			}
		}
		p.ensureExtra().scale = [2]float64{x, y}
	}
	p.bits |= bit
}

// transformProps is what the translate, rotate and scale properties of sp
// make before its transform; box is what percentages are of.
func (sp *stylePatch) transformProps(box svganim.Rect) (rasterx.Matrix2D, bool) {
	m := rasterx.Identity
	if sp == nil || sp.bits&(pbTranslate|pbRotate|pbScale) == 0 {
		return m, false
	}
	ex := sp.extra
	if sp.bits&pbTranslate != 0 {
		at := func(a svganim.OriginAxis, size float64) float64 {
			if a.Unit == svganim.UnitPct {
				return a.Val / 100 * size
			}
			return a.Val
		}
		m = m.Translate(at(ex.translate[0], box.W), at(ex.translate[1], box.H))
	}
	if sp.bits&pbRotate != 0 {
		m = m.Rotate(ex.rotate)
	}
	if sp.bits&pbScale != 0 {
		m = m.Scale(ex.scale[0], ex.scale[1])
	}
	return m, true
}

// paintOrder is the order a shape's parts are painted in.
type paintOrder uint8

const (
	strokeFirst  paintOrder = 1 << iota // the stroke before the fill
	markersFirst                        // the markers before both
)

func parsePaintOrder(v string) (paintOrder, bool) {
	var o paintOrder
	f := strings.Fields(strings.ToLower(v))
	if len(f) == 0 || len(f) > 3 {
		return 0, false
	}
	at := map[string]int{"fill": 3, "stroke": 4, "markers": 5} // after what is named
	if f[0] != "normal" {
		for i, w := range f {
			if n, ok := at[w]; !ok || n < 3 {
				return 0, false
			}
			at[w] = i
		}
	}
	if at["stroke"] < at["fill"] {
		o |= strokeFirst
	}
	if at["markers"] < at["fill"] && at["markers"] < at["stroke"] {
		o |= markersFirst
	}
	return o, true
}
