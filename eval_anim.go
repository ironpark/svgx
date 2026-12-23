// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"math"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

func (ev *evaluator) applyAnimations(
	eid svganim.ElemID,
	e *element,
	mask svganim.PropMask,
	st *evalState,
	parent evalState,
	elemOpacity *float64,
	displayNone *bool,
	localM *rasterx.Matrix2D,
	xformAnimated *bool,
	origin *[2]svganim.OriginAxis,
	hasOrigin *bool,
	tbox *transformBoxKind,
	geom *geometry,
	geomAnimated *bool,
) {
	sc := ev.sc
	a := sc.animSet
	t := ev.opts.timeSec
	ctx := sc.animCtx(eid)
	ctx.Color = colorToRGBA4(st.color)
	vb := ctx.Viewport
	diag := math.Hypot(vb.W, vb.H) / math.Sqrt2

	setCtxFillBox := func() {
		if *tbox == tbFillBox || *tbox == tbStrokeBox {
			ctx.FillBox = func() svganim.Rect { r, _ := sc.elemLocalBounds(eid); return r }
		} else {
			ctx.FillBox = nil
		}
	}
	setCtxFillBox()

	// 1. Color first so currentColor reflects animated color.
	if mask.Has(svganim.PropColor) {
		parentColor4 := colorToRGBA4(parent.color)
		base := svganim.Value{Kind: svganim.ValColor, Color: ctx.Color, Paint: svganim.PaintColor}
		colorCtx := ctx
		colorCtx.Color = parentColor4
		if v, ok := a.Eval(eid, svganim.PropColor, t, base, &colorCtx); ok {
			if v.Paint == svganim.PaintCurrentColor || v.Paint == svganim.PaintInherit ||
				(v.Kind == svganim.ValKeyword && strings.EqualFold(v.Keyword, "inherit")) {
				st.color = parent.color
				ctx.Color = parentColor4
			} else if v.Kind == svganim.ValColor {
				st.color = rgba4ToNRGBA(v.Color)
				ctx.Color = v.Color
			}
		}
	}
	if mask.Has(svganim.PropDisplay) {
		kw := "inline"
		if *displayNone {
			kw = "none"
		}
		if v, ok := a.Eval(eid, svganim.PropDisplay, t, svganim.Value{Kind: svganim.ValKeyword, Keyword: kw}, &ctx); ok {
			*displayNone = strings.EqualFold(v.Keyword, "none")
		}
	}
	if mask.Has(svganim.PropVisibility) {
		kw := "visible"
		if !st.visible {
			kw = "hidden"
		}
		if v, ok := a.Eval(eid, svganim.PropVisibility, t, svganim.Value{Kind: svganim.ValKeyword, Keyword: kw}, &ctx); ok {
			switch strings.ToLower(v.Keyword) {
			case "hidden", "collapse":
				st.visible = false
			case "visible":
				st.visible = true
			case "inherit":
				st.visible = parent.visible
			}
		}
	}
	if mask.Has(svganim.PropOpacity) {
		if v, ok := a.Eval(eid, svganim.PropOpacity, t, svganim.Value{Kind: svganim.ValNumber, Num: *elemOpacity}, &ctx); ok {
			*elemOpacity = max(0, min(v.Num, 1))
		}
	}
	if mask.Has(svganim.PropFillOpacity) {
		if v, ok := a.Eval(eid, svganim.PropFillOpacity, t, svganim.Value{Kind: svganim.ValNumber, Num: st.fillOpacity}, &ctx); ok {
			st.fillOpacity = max(0, min(v.Num, 1))
		}
	}
	if mask.Has(svganim.PropStrokeOpacity) {
		if v, ok := a.Eval(eid, svganim.PropStrokeOpacity, t, svganim.Value{Kind: svganim.ValNumber, Num: st.strokeOpacity}, &ctx); ok {
			st.strokeOpacity = max(0, min(v.Num, 1))
		}
	}
	if mask.Has(svganim.PropFill) {
		base := paintToAnimValue(st.style.fillerColor, ctx.Color)
		if v, ok := a.Eval(eid, svganim.PropFill, t, base, &ctx); ok {
			st.style.fillerColor = animValueToPaint(v, sc, parent.style.fillerColor)
		}
	}
	if mask.Has(svganim.PropStroke) {
		base := paintToAnimValue(st.style.linerColor, ctx.Color)
		if v, ok := a.Eval(eid, svganim.PropStroke, t, base, &ctx); ok {
			st.style.linerColor = animValueToPaint(v, sc, parent.style.linerColor)
		}
	}
	if mask.Has(svganim.PropFillRule) {
		kw := "evenodd"
		if st.style.useNonZeroWinding {
			kw = "nonzero"
		}
		if v, ok := a.Eval(eid, svganim.PropFillRule, t, svganim.Value{Kind: svganim.ValKeyword, Keyword: kw}, &ctx); ok {
			switch strings.ToLower(v.Keyword) {
			case "nonzero":
				st.style.useNonZeroWinding = true
			case "evenodd":
				st.style.useNonZeroWinding = false
			case "inherit":
				st.style.useNonZeroWinding = parent.style.useNonZeroWinding
			}
		}
	}
	if mask.Has(svganim.PropClipRule) {
		kw := "evenodd"
		if st.style.nonZeroClip {
			kw = "nonzero"
		}
		if v, ok := a.Eval(eid, svganim.PropClipRule, t, svganim.Value{Kind: svganim.ValKeyword, Keyword: kw}, &ctx); ok {
			switch strings.ToLower(v.Keyword) {
			case "nonzero":
				st.style.nonZeroClip = true
			case "evenodd":
				st.style.nonZeroClip = false
			case "inherit":
				st.style.nonZeroClip = parent.style.nonZeroClip
			}
		}
	}
	if mask.Has(svganim.PropStrokeWidth) {
		if v, ok := a.Eval(eid, svganim.PropStrokeWidth, t, svganim.Value{Kind: svganim.ValLength, Num: st.style.lineWidth}, &ctx); ok {
			st.style.lineWidth = resolveAnimLength(v, diag, ctx.FontSize)
		}
	}
	if mask.Has(svganim.PropStrokeDasharray) {
		var base svganim.Value
		if len(st.style.dash) == 0 {
			base = svganim.Value{Kind: svganim.ValKeyword, Keyword: "none"}
		} else {
			base = svganim.Value{Kind: svganim.ValNumberList, List: st.style.dash}
		}
		if v, ok := a.Eval(eid, svganim.PropStrokeDasharray, t, base, &ctx); ok {
			if v.Kind == svganim.ValKeyword {
				switch strings.ToLower(v.Keyword) {
				case "none":
					st.style.dash = nil
				case "inherit":
					st.style.dash = parent.style.dash
				}
			} else if v.Kind == svganim.ValNumberList {
				if len(v.ListUnits) == 0 {
					st.style.dash = v.List
				} else {
					dStart := len(ev.fr.dashScratch)
					for i, dv := range v.List {
						if i < len(v.ListUnits) {
							switch v.ListUnits[i] {
							case svganim.UnitPct:
								dv = dv * diag / 100
							case svganim.UnitEm:
								dv *= ctx.FontSize
							case svganim.UnitRem:
								dv *= 16
							}
						}
						ev.fr.dashScratch = append(ev.fr.dashScratch, dv)
					}
					st.style.dash = ev.fr.dashScratch[dStart:]
				}
			}
		}
	}
	if mask.Has(svganim.PropStrokeDashoffset) {
		if v, ok := a.Eval(eid, svganim.PropStrokeDashoffset, t, svganim.Value{Kind: svganim.ValLength, Num: st.style.dashOffset}, &ctx); ok {
			st.style.dashOffset = resolveAnimLength(v, diag, ctx.FontSize)
		}
	}
	if mask.Has(svganim.PropStrokeLinecap) {
		base := svganim.Value{Kind: svganim.ValKeyword, Keyword: capFuncKeyword(st.style.lineCap)}
		if v, ok := a.Eval(eid, svganim.PropStrokeLinecap, t, base, &ctx); ok {
			if strings.EqualFold(v.Keyword, "inherit") {
				st.style.lineCap = parent.style.lineCap
			} else if cf := parseCapFunc(v.Keyword); cf != nil {
				st.style.lineCap = cf
			}
		}
	}
	if mask.Has(svganim.PropStrokeLinejoin) {
		base := svganim.Value{Kind: svganim.ValKeyword, Keyword: joinModeKeyword(st.style.lineJoin)}
		if v, ok := a.Eval(eid, svganim.PropStrokeLinejoin, t, base, &ctx); ok {
			if strings.EqualFold(v.Keyword, "inherit") {
				st.style.lineJoin = parent.style.lineJoin
			} else if jm, ok := parseJoinMode(v.Keyword); ok {
				st.style.lineJoin = jm
			}
		}
	}
	if mask.Has(svganim.PropStrokeMiterlimit) {
		if v, ok := a.Eval(eid, svganim.PropStrokeMiterlimit, t, svganim.Value{Kind: svganim.ValNumber, Num: st.style.miterLimit}, &ctx); ok {
			st.style.miterLimit = v.Num
		}
	}
	if mask.Has(svganim.PropTransformBox) {
		base := svganim.Value{Kind: svganim.ValKeyword, Keyword: transformBoxKeyword(*tbox)}
		if v, ok := a.Eval(eid, svganim.PropTransformBox, t, base, &ctx); ok {
			if tb, ok := parseTransformBox(v.Keyword); ok {
				*tbox = tb
				setCtxFillBox()
			}
		}
	}
	if mask.Has(svganim.PropTransformOrigin) {
		base := svganim.Value{Kind: svganim.ValOrigin, Origin: *origin}
		if v, ok := a.Eval(eid, svganim.PropTransformOrigin, t, base, &ctx); ok && v.Kind == svganim.ValOrigin {
			*origin = v.Origin
			*hasOrigin = true
		}
	}
	if mask.Has(svganim.PropTransform) {
		var base svganim.Value
		if e.spec != nil && e.spec.extra != nil && e.spec.extra.hasXformVal {
			base = e.spec.extra.xformVal
		} else if *localM != rasterx.Identity {
			m := *localM
			xf := append(ev.fr.xfScratch[:0], svganim.TransformFn{
				Op:   svganim.TfMatrix,
				Args: [6]float64{m.A, m.B, m.C, m.D, m.E, m.F},
				N:    6,
			})
			ev.fr.xfScratch = xf
			base = svganim.Value{Kind: svganim.ValTransformList, Xf: xf[:1:1]}
		} else {
			base = svganim.Value{Kind: svganim.ValTransformList}
		}
		// The lists the evaluation makes go to the frame's scratch, which
		// is free again once the result is a matrix.
		ctx.Scratch = &ev.fr.xfScratch
		if v, ok := a.Eval(eid, svganim.PropTransform, t, base, &ctx); ok && v.Kind == svganim.ValTransformList {
			*localM = v.ToMatrix(&ctx)
			*xformAnimated = true
		}
		ctx.Scratch = nil
		ev.fr.xfScratch = ev.fr.xfScratch[:0]
	}

	// Marker references (marker-start, marker-mid, marker-end; `marker` shorthand
	// is already expanded by svganim into all three properties).
	evalMarkerRef := func(prop svganim.PropID, idx int) {
		if !mask.Has(prop) {
			return
		}
		var base svganim.Value
		if st.style.markers[idx] == "" {
			base = svganim.Value{Kind: svganim.ValKeyword, Keyword: "none"}
		} else {
			base = svganim.Value{Kind: svganim.ValURL, URL: st.style.markers[idx]}
		}
		if v, ok := a.Eval(eid, prop, t, base, &ctx); ok {
			switch v.Kind {
			case svganim.ValURL:
				st.style.markers[idx] = v.URL
			case svganim.ValKeyword:
				switch strings.ToLower(v.Keyword) {
				case "none":
					st.style.markers[idx] = ""
				case "inherit":
					st.style.markers[idx] = parent.style.markers[idx]
				}
			}
		}
	}
	evalMarkerRef(svganim.PropMarkerStart, 0)
	evalMarkerRef(svganim.PropMarkerMid, 1)
	evalMarkerRef(svganim.PropMarkerEnd, 2)

	// Geometry attributes.
	evalLen := func(prop svganim.PropID, cur, axis float64) (float64, bool) {
		if !mask.Has(prop) {
			return cur, false
		}
		v, ok := a.Eval(eid, prop, t, svganim.Value{Kind: svganim.ValLength, Num: cur}, &ctx)
		if !ok {
			return cur, false
		}
		return resolveAnimLength(v, axis, ctx.FontSize), true
	}

	switch geom.kind {
	case geomImage:
		if v, ok := evalLen(svganim.PropX, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropY, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropWidth, geom.w, vb.W); ok {
			geom.w, geom.setRx, *geomAnimated = v, true, true
		}
		if v, ok := evalLen(svganim.PropHeight, geom.h, vb.H); ok {
			geom.h, geom.setRy, *geomAnimated = v, true, true
		}
	case geomRect:
		if v, ok := evalLen(svganim.PropX, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropY, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropWidth, geom.w, vb.W); ok {
			geom.w, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropHeight, geom.h, vb.H); ok {
			geom.h, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropRx, geom.rx, vb.W); ok {
			geom.rx, geom.setRx, *geomAnimated = v, true, true
		}
		if v, ok := evalLen(svganim.PropRy, geom.ry, vb.H); ok {
			geom.ry, geom.setRy, *geomAnimated = v, true, true
		}
	case geomCircle:
		if v, ok := evalLen(svganim.PropCx, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropCy, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropR, geom.rx, diag); ok {
			geom.rx, geom.ry, *geomAnimated = v, v, true
		}
	case geomEllipse:
		if v, ok := evalLen(svganim.PropCx, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropCy, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropRx, geom.rx, vb.W); ok {
			geom.rx, geom.setRx, *geomAnimated = v, true, true
		}
		if v, ok := evalLen(svganim.PropRy, geom.ry, vb.H); ok {
			geom.ry, geom.setRy, *geomAnimated = v, true, true
		}
		geom.autoRadii()
	case geomLine:
		if v, ok := evalLen(svganim.PropX1, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropY1, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropX2, geom.w, vb.W); ok {
			geom.w, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropY2, geom.h, vb.H); ok {
			geom.h, *geomAnimated = v, true
		}
	case geomPolyline, geomPolygon:
		if mask.Has(svganim.PropPoints) {
			if v, ok := a.Eval(eid, svganim.PropPoints, t, svganim.Value{Kind: svganim.ValNumberList, List: geom.points}, &ctx); ok && v.Kind == svganim.ValNumberList {
				geom.points = v.List[:len(v.List)&^1]
				geom.bad = false
				*geomAnimated = true
			}
		}
	case geomPath:
		if mask.Has(svganim.PropD) {
			if v, ok := a.Eval(eid, svganim.PropD, t, svganim.Value{Kind: svganim.ValPathData, Raw: geom.d}, &ctx); ok && v.Kind == svganim.ValPathData {
				geom.d = v.Raw
				geom.bad = false
				*geomAnimated = true
			}
		}
	case geomUse:
		if v, ok := evalLen(svganim.PropX, geom.x, vb.W); ok {
			geom.x, *geomAnimated = v, true
		}
		if v, ok := evalLen(svganim.PropY, geom.y, vb.H); ok {
			geom.y, *geomAnimated = v, true
		}
		if mask.Has(svganim.PropHref) {
			base := svganim.Value{Kind: svganim.ValString, Raw: geom.href}
			if id, ok := strings.CutPrefix(geom.href, "#"); ok {
				base.URL = id
			}
			if v, ok := a.Eval(eid, svganim.PropHref, t, base, &ctx); ok && v.Kind == svganim.ValString {
				geom.href = v.Raw
				geom.bad = false
				*geomAnimated = true
			}
		}
	}
}

func resolveAnimLength(v svganim.Value, axisLen, fontSize float64) float64 {
	switch v.Unit {
	case svganim.UnitPct:
		return (v.Num / 100) * axisLen
	case svganim.UnitEm:
		return v.Num * fontSize
	case svganim.UnitRem:
		return v.Num * 16
	default:
		return v.Num
	}
}

func capFuncKeyword(f rasterx.CapFunc) string {
	if idx, ok := funcIndex(binaryCaps, f); ok {
		switch idx {
		case 1:
			return "butt"
		case 2:
			return "square"
		case 3:
			return "round"
		case 4:
			return "cubic"
		case 5:
			return "quadratic"
		}
	}
	return "butt"
}

func joinModeKeyword(j rasterx.JoinMode) string {
	switch j {
	case rasterx.Miter:
		return "miter"
	case rasterx.MiterClip:
		return "miter-clip"
	case rasterx.ArcClip:
		return "arc-clip"
	case rasterx.Round:
		return "round"
	case rasterx.Arc:
		return "arc"
	case rasterx.Bevel:
		return "bevel"
	default:
		return "miter"
	}
}

func transformBoxKeyword(tb transformBoxKind) string {
	switch tb {
	case tbFillBox:
		return "fill-box"
	case tbStrokeBox:
		return "stroke-box"
	default:
		return "view-box"
	}
}

func paintToAnimValue(p paint, curColor [4]float64) svganim.Value {
	if p.current {
		return svganim.Value{Kind: svganim.ValPaint, Paint: svganim.PaintCurrentColor, Color: curColor}
	}
	if p.patID != "" {
		return svganim.Value{Kind: svganim.ValPaint, Paint: svganim.PaintURL, URL: p.patID}
	}
	if p.grad != nil {
		return svganim.Value{Kind: svganim.ValPaint, Paint: svganim.PaintURL, URL: p.gradID}
	}
	if p.color != nil {
		return svganim.Value{Kind: svganim.ValPaint, Paint: svganim.PaintColor, Color: colorToRGBA4(p.color)}
	}
	return svganim.Value{Kind: svganim.ValPaint, Paint: svganim.PaintNone}
}

func animValueToPaint(v svganim.Value, sc *scene, inherited paint) paint {
	if v.Kind == svganim.ValColor {
		return paint{color: rgba4ToNRGBA(v.Color)}
	}
	if v.Kind != svganim.ValPaint {
		return inherited
	}
	switch v.Paint {
	case svganim.PaintNone:
		return paint{}
	case svganim.PaintColor:
		return paint{color: rgba4ToNRGBA(v.Color)}
	case svganim.PaintCurrentColor:
		return paint{current: true}
	case svganim.PaintURL:
		if g, ok := sc.grads[v.URL]; ok {
			return paint{grad: localizeGradIfStopClrNil(g, inherited), gradID: v.URL}
		}
		if _, ok := sc.patterns[v.URL]; ok {
			return paint{patID: v.URL}
		}
		return paint{}
	case svganim.PaintInherit:
		return inherited
	default:
		return paint{}
	}
}
