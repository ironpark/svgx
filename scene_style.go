// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type patchBits uint64

const (
	pbFill patchBits = 1 << iota
	pbFillInherit
	pbStroke
	pbStrokeInherit
	pbColor
	pbOpacity
	pbFillOpacity
	pbStrokeOpacity
	pbStrokeWidth
	pbDash
	pbDashOffset
	pbLineCap
	pbLeadLineCap
	pbLineGap
	pbLineJoin
	pbMiterLimit
	pbFillRule
	pbClipRule
	pbDisplay
	pbVisibility
	pbClipPath
	pbClipPathInherit
	pbMask
	pbMaskInherit
	pbMarkerStart
	pbMarkerMid
	pbMarkerEnd
	pbTransform
	pbTransformOrigin
	pbTransformBox
	pbFontSize
	pbFontWeight
	pbFontFamily
	pbLetterSpacing
	pbTextAnchor
	pbFontStyle
	pbDominantBaseline
	pbTextDecoration
	pbWhiteSpace
)

type transformBoxKind uint8

const (
	tbViewBox transformBoxKind = iota
	tbFillBox
	tbStrokeBox
)

type stylePatch struct {
	bits patchBits

	fill        paint
	stroke      paint
	opacity     float64
	strokeWidth float64

	nonZeroFill bool
	nonZeroClip bool
	displayNone bool
	hidden      bool

	// extra holds less frequently set properties behind a pointer so common
	// elements (plain fills/strokes or empty groups) pay minimal memory.
	extra *stylePatchExtra
}

type stylePatchExtra struct {
	fillGradID    string
	strokeGradID  string
	fillPatID     string
	strokePatID   string
	color         color.Color
	fillOpacity   float64
	strokeOpacity float64

	dash        []float64
	dashOffset  float64
	lineCap     rasterx.CapFunc
	leadLineCap rasterx.CapFunc
	lineGap     rasterx.GapFunc
	lineJoin    rasterx.JoinMode
	miterLimit  float64

	clipID  string
	maskID  string
	markers [3]string

	xform       rasterx.Matrix2D
	xformVal    svganim.Value
	hasXformVal bool
	xformHasPct bool
	origin      [2]svganim.OriginAxis
	tbox        transformBoxKind

	fontSize      float64
	letterSpacing float64
	textAnchor    textAnchor
	fontBold      bool
	fontMono      bool
	fontSerif     bool
	fontItalic    bool
	baseline      textBaseline
	decoration    textDecor
	preserveSpace bool
}

func (p *stylePatch) ensureExtra() *stylePatchExtra {
	if p.extra == nil {
		p.extra = &stylePatchExtra{}
	}
	return p.extra
}

func resolveElementStylePatch(sc *scene, eid svganim.ElemID, fallbackClasses map[string][]svganim.Decl) {
	if sp := resolveElementStylePatchWithVars(sc, eid, fallbackClasses, nil, nil); sp != nil {
		sc.elems[eid].spec = sp
	}
}

func resolveElementStylePatchWithVars(sc *scene, eid svganim.ElemID, fallbackClasses map[string][]svganim.Decl, varOverrides, varScratch map[string]string) *stylePatch {
	e := &sc.elems[eid]
	runtime := len(varOverrides) > 0
	var p stylePatch
	sawVar := false

	resolveVal := func(v string) (string, bool) {
		if svganim.ContainsVar(v) {
			sawVar = true
			if runtime {
				return sc.stylesheet.ResolveVarWithOverrides(eid, v, varOverrides, varScratch)
			}
			return sc.stylesheet.ResolveVar(eid, v)
		}
		return v, true
	}

	var styleAttr string
	// 1. Presentation attributes (lowest priority in cascade).
	for _, attr := range e.attrs {
		k := strings.ToLower(attr.Name.Local)
		switch k {
		case "style":
			styleAttr = attr.Value
		case "pathlength":
			if pl, err := parseFloat(attr.Value, 64); err == nil && pl > 0 && !math.IsNaN(pl) && !math.IsInf(pl, 0) {
				e.pathLen = pl
				sc.hasStaticSceneOnly = true
			}
		case "class", "d", "points", "id", "viewbox", "x", "y", "width", "height",
			"cx", "cy", "r", "rx", "ry", "x1", "y1", "x2", "y2", "href", "offset",
			"gradienttransform", "gradientunits", "spreadmethod",
			"refx", "refy", "markerwidth", "markerheight", "orient", "markerunits",
			"clippathunits", "maskunits", "maskcontentunits", "xmlns":
		default:
			if k == "space" && attr.Name.Space != "" && attr.Name.Space != "http://www.w3.org/XML/1998/namespace" && attr.Name.Space != "xml" {
				continue
			}
			if rv, ok := resolveVal(strings.TrimSpace(attr.Value)); ok {
				applyStyleDecl(&p, sc, k, rv, false)
			}
		}
	}

	// 2. Stylesheet rules (normal declarations first, !important saved for step 4).
	var cssImportant []svganim.Decl
	if sc.stylesheet != nil {
		for _, d := range sc.stylesheet.DeclsFor(sc, eid) {
			if strings.HasPrefix(d.Name, "--") {
				continue
			}
			if d.Important {
				cssImportant = append(cssImportant, d)
				if !runtime {
					sc.hasStaticSceneOnly = true
				}
				continue
			}
			if rv, ok := resolveVal(strings.TrimSpace(d.Value)); ok {
				applyStyleDecl(&p, sc, strings.ToLower(d.Name), rv, true)
			}
		}
	} else if len(e.classes) > 0 && len(fallbackClasses) > 0 {
		for _, cls := range e.classes {
			for _, d := range fallbackClasses[cls] {
				if strings.HasPrefix(d.Name, "--") {
					continue
				}
				if d.Important {
					cssImportant = append(cssImportant, d)
					sc.hasStaticSceneOnly = true
					continue
				}
				if rv, ok := resolveVal(strings.TrimSpace(d.Value)); ok {
					applyStyleDecl(&p, sc, strings.ToLower(d.Name), rv, true)
				}
			}
		}
	}

	// 3. Inline style="..." normal declarations.
	var inlineImportant []svganim.Decl
	if styleAttr != "" {
		for _, d := range parseInlineDecls(styleAttr) {
			if strings.HasPrefix(d.Name, "--") {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(d.Name))
			v := strings.TrimSpace(d.Value)
			if d.Important {
				inlineImportant = append(inlineImportant, svganim.Decl{Name: k, Value: v, Important: true})
				if !runtime {
					sc.hasStaticSceneOnly = true
				}
				continue
			}
			if rv, ok := resolveVal(v); ok {
				applyStyleDecl(&p, sc, k, rv, true)
			}
		}
	}

	// 4. Stylesheet !important declarations.
	for _, d := range cssImportant {
		if rv, ok := resolveVal(strings.TrimSpace(d.Value)); ok {
			applyStyleDecl(&p, sc, strings.ToLower(d.Name), rv, true)
		}
	}

	// 5. Inline !important declarations (highest static priority).
	for _, d := range inlineImportant {
		if rv, ok := resolveVal(d.Value); ok {
			applyStyleDecl(&p, sc, d.Name, rv, true)
		}
	}

	if !runtime {
		if sawVar {
			e.hasVar = true
			sc.hasStaticSceneOnly = true
		}
		// Track whether static scene-only features are active.
		if (p.bits&pbDisplay != 0 && p.displayNone) ||
			(p.bits&pbVisibility != 0 && p.hidden) ||
			(p.extra != nil && ((p.bits&pbTransformOrigin != 0 && (p.extra.origin[0].Val != 0 || p.extra.origin[1].Val != 0)) ||
				(p.bits&pbTransformBox != 0 && p.extra.tbox != tbViewBox) ||
				p.extra.xformHasPct)) {
			sc.hasStaticSceneOnly = true
		}
	}

	if p.bits != 0 {
		cp := p
		return &cp
	}
	return nil
}

func applyStyleDecl(p *stylePatch, sc *scene, k, v string, fromCSS bool) {
	if v == "" && k != "fill" && k != "stroke" {
		return
	}
	switch k {
	case "fill":
		lv := strings.ToLower(v)
		switch lv {
		case "inherit":
			p.bits = (p.bits &^ pbFill) | pbFillInherit
			p.fill = paint{}
			if p.extra != nil {
				p.extra.fillGradID = ""
				p.extra.fillPatID = ""
			}
		case "currentcolor":
			p.bits = (p.bits &^ pbFillInherit) | pbFill
			p.fill = paint{current: true}
			if p.extra != nil {
				p.extra.fillGradID = ""
				p.extra.fillPatID = ""
			}
			sc.usesCurrentColor = true
		default:
			if id, fb, ok := parseURLPaintRef(v); ok {
				if _, ok := sc.grads[id]; ok {
					p.bits = (p.bits &^ pbFillInherit) | pbFill
					p.fill = paint{}
					ex := p.ensureExtra()
					ex.fillGradID = id
					ex.fillPatID = ""
					return
				}
				if _, ok := sc.patterns[id]; ok {
					p.bits = (p.bits &^ pbFillInherit) | pbFill
					p.fill = paint{}
					ex := p.ensureExtra()
					ex.fillGradID = ""
					ex.fillPatID = id
					return
				}
				if fb != "" {
					applyStyleDecl(p, sc, "fill", fb, fromCSS)
					return
				}
			}
			if col, err := parseColorFlexible(v); err == nil {
				p.bits = (p.bits &^ pbFillInherit) | pbFill
				p.fill = paint{color: col}
				if p.extra != nil {
					p.extra.fillGradID = ""
					p.extra.fillPatID = ""
				}
			}
		}
	case "stroke":
		lv := strings.ToLower(v)
		switch lv {
		case "inherit":
			p.bits = (p.bits &^ pbStroke) | pbStrokeInherit
			p.stroke = paint{}
			if p.extra != nil {
				p.extra.strokeGradID = ""
				p.extra.strokePatID = ""
			}
		case "currentcolor":
			p.bits = (p.bits &^ pbStrokeInherit) | pbStroke
			p.stroke = paint{current: true}
			if p.extra != nil {
				p.extra.strokeGradID = ""
				p.extra.strokePatID = ""
			}
			sc.usesCurrentColor = true
		default:
			if id, fb, ok := parseURLPaintRef(v); ok {
				if _, ok := sc.grads[id]; ok {
					p.bits = (p.bits &^ pbStrokeInherit) | pbStroke
					p.stroke = paint{}
					ex := p.ensureExtra()
					ex.strokeGradID = id
					ex.strokePatID = ""
					return
				}
				if _, ok := sc.patterns[id]; ok {
					p.bits = (p.bits &^ pbStrokeInherit) | pbStroke
					p.stroke = paint{}
					ex := p.ensureExtra()
					ex.strokeGradID = ""
					ex.strokePatID = id
					return
				}
				if fb != "" {
					applyStyleDecl(p, sc, "stroke", fb, fromCSS)
					return
				}
			}
			if col, err := parseColorFlexible(v); err == nil {
				p.bits = (p.bits &^ pbStrokeInherit) | pbStroke
				p.stroke = paint{color: col}
				if p.extra != nil {
					p.extra.strokeGradID = ""
					p.extra.strokePatID = ""
				}
			}
		}
	case "color":
		lv := strings.ToLower(v)
		if lv == "inherit" || lv == "currentcolor" {
			p.bits &^= pbColor
			if p.extra != nil {
				p.extra.color = nil
			}
			return
		}
		if col, err := parseColorFlexible(v); err == nil && col != nil {
			p.bits |= pbColor
			p.ensureExtra().color = col
		}
	case "fill-rule":
		switch strings.ToLower(v) {
		case "nonzero":
			p.bits |= pbFillRule
			p.nonZeroFill = true
		case "evenodd":
			p.bits |= pbFillRule
			p.nonZeroFill = false
		case "inherit":
			p.bits &^= pbFillRule
		}
	case "clip-rule":
		switch strings.ToLower(v) {
		case "nonzero":
			p.bits |= pbClipRule
			p.nonZeroClip = true
		case "evenodd":
			p.bits |= pbClipRule
			p.nonZeroClip = false
		case "inherit":
			p.bits &^= pbClipRule
		}
	case "stroke-linegap":
		switch strings.ToLower(v) {
		case "flat":
			p.bits |= pbLineGap
			p.ensureExtra().lineGap = rasterx.FlatGap
		case "round":
			p.bits |= pbLineGap
			p.ensureExtra().lineGap = rasterx.RoundGap
		case "cubic":
			p.bits |= pbLineGap
			p.ensureExtra().lineGap = rasterx.CubicGap
		case "quadratic":
			p.bits |= pbLineGap
			p.ensureExtra().lineGap = rasterx.QuadraticGap
		}
	case "stroke-leadlinecap":
		if capFn := parseCapFunc(v); capFn != nil {
			p.bits |= pbLeadLineCap
			p.ensureExtra().leadLineCap = capFn
		}
	case "stroke-linecap":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbLineCap
		} else if capFn := parseCapFunc(v); capFn != nil {
			p.bits |= pbLineCap
			p.ensureExtra().lineCap = capFn
		}
	case "stroke-linejoin":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbLineJoin
		} else if jm, ok := parseJoinMode(v); ok {
			p.bits |= pbLineJoin
			p.ensureExtra().lineJoin = jm
		}
	case "stroke-miterlimit":
		if ml, err := parseFloat(v, 64); err == nil {
			p.bits |= pbMiterLimit
			p.ensureExtra().miterLimit = ml
		}
	case "stroke-width":
		if w, err := parseFloat(v, 64); err == nil {
			p.bits |= pbStrokeWidth
			p.strokeWidth = w
		}
	case "stroke-dashoffset":
		if off, err := parseFloat(v, 64); err == nil {
			p.bits |= pbDashOffset
			p.ensureExtra().dashOffset = off
		}
	case "stroke-dasharray":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbDash
			return
		}
		if strings.EqualFold(v, "none") {
			p.bits |= pbDash
			p.ensureExtra().dash = nil
			return
		}
		parts := splitOnCommaOrSpace(v)
		dList := make([]float64, 0, len(parts))
		for _, dstr := range parts {
			d, err := parseFloat(strings.TrimSpace(dstr), 64)
			if err != nil {
				return
			}
			dList = append(dList, d)
		}
		p.bits |= pbDash
		p.ensureExtra().dash = dList
	case "opacity":
		if op, err := parseOpacityVal(v); err == nil {
			p.bits |= pbOpacity
			p.opacity = op
		}
	case "fill-opacity":
		if op, err := parseOpacityVal(v); err == nil {
			p.bits |= pbFillOpacity
			p.ensureExtra().fillOpacity = op
		}
	case "stroke-opacity":
		if op, err := parseOpacityVal(v); err == nil {
			p.bits |= pbStrokeOpacity
			p.ensureExtra().strokeOpacity = op
		}
	case "display":
		p.bits |= pbDisplay
		p.displayNone = strings.EqualFold(v, "none")
	case "visibility":
		switch strings.ToLower(v) {
		case "hidden", "collapse":
			p.bits |= pbVisibility
			p.hidden = true
		case "visible":
			p.bits |= pbVisibility
			p.hidden = false
		case "inherit":
			p.bits &^= pbVisibility
		}
	case "transform":
		if strings.EqualFold(v, "none") {
			p.bits |= pbTransform
			ex := p.ensureExtra()
			ex.xform = rasterx.Identity
			ex.xformVal = svganim.Value{}
			ex.hasXformVal = false
			ex.xformHasPct = false
			return
		}
		syn1, syn2 := svganim.SyntaxSVGAttr, svganim.SyntaxCSS
		if fromCSS {
			syn1, syn2 = svganim.SyntaxCSS, svganim.SyntaxSVGAttr
		}
		sv, err := svganim.ParseValue(svganim.PropTransform, v, syn1)
		if err != nil || sv.Kind != svganim.ValTransformList {
			sv, err = svganim.ParseValue(svganim.PropTransform, v, syn2)
		}
		if err == nil && sv.Kind == svganim.ValTransformList {
			p.bits |= pbTransform
			ex := p.ensureExtra()
			ex.xformVal = sv
			ex.hasXformVal = true
			ex.xformHasPct = transformHasPercent(sv)
			if ex.xformHasPct {
				// Defer %-dependent resolution until element children and transform-box are finalized.
				ex.xform = rasterx.Identity
			} else {
				ctx := svganim.EvalCtx{
					Viewport: svganim.Rect{X: 0, Y: 0, W: sc.doc.viewBox.W, H: sc.doc.viewBox.H},
					FontSize: 16,
				}
				ex.xform = sv.ToMatrix(&ctx)
			}
			return
		}
		if m, err := parseTransformCSSRef(v, sc.doc.viewBox.W, sc.doc.viewBox.H); err == nil {
			p.bits |= pbTransform
			ex := p.ensureExtra()
			ex.xform = m
			ex.xformVal = svganim.Value{}
			ex.hasXformVal = false
			ex.xformHasPct = false
		}
	case "transform-origin":
		if orig, ok := parseTransformOrigin(v); ok {
			p.bits |= pbTransformOrigin
			p.ensureExtra().origin = orig
		}
	case "transform-box":
		if tb, ok := parseTransformBox(v); ok {
			p.bits |= pbTransformBox
			p.ensureExtra().tbox = tb
		}
	case "font":
		curSize := 16.0
		if p.extra != nil && p.bits&pbFontSize != 0 && p.extra.fontSize > 0 {
			curSize = p.extra.fontSize
		}
		if sz, bold, italic, mono, serif, ok := parseFontShorthand(v, curSize); ok {
			p.bits |= pbFontSize | pbFontWeight | pbFontStyle | pbFontFamily
			ex := p.ensureExtra()
			ex.fontSize = sz
			ex.fontBold = bold
			ex.fontItalic = italic
			ex.fontMono = mono
			ex.fontSerif = serif
		}
	case "font-size":
		curSize := 16.0
		if p.extra != nil && p.bits&pbFontSize != 0 && p.extra.fontSize > 0 {
			curSize = p.extra.fontSize
		}
		if sz, ok := parseTextLengthVal(v, curSize); ok && sz > 0 {
			p.bits |= pbFontSize
			p.ensureExtra().fontSize = sz
		}
	case "font-weight":
		low := strings.ToLower(strings.TrimSpace(v))
		switch low {
		case "bold", "bolder":
			p.bits |= pbFontWeight
			p.ensureExtra().fontBold = true
		case "normal", "lighter":
			p.bits |= pbFontWeight
			p.ensureExtra().fontBold = false
		default:
			if w, err := strconv.Atoi(low); err == nil {
				p.bits |= pbFontWeight
				p.ensureExtra().fontBold = w >= 600
			}
		}
	case "font-style":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "italic", "oblique":
			p.bits |= pbFontStyle
			p.ensureExtra().fontItalic = true
		case "normal":
			p.bits |= pbFontStyle
			p.ensureExtra().fontItalic = false
		}
	case "font-family":
		p.bits |= pbFontFamily
		ex := p.ensureExtra()
		ex.fontMono = isMonoFontFamily(v)
		ex.fontSerif = !ex.fontMono && isSerifFontFamily(v)
	case "dominant-baseline", "alignment-baseline":
		if bl, ok := parseTextBaseline(v); ok {
			p.bits |= pbDominantBaseline
			p.ensureExtra().baseline = bl
		}
	case "text-decoration":
		if dec, ok := parseTextDecoration(v); ok {
			p.bits |= pbTextDecoration
			p.ensureExtra().decoration = dec
		}
	case "white-space":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "pre", "pre-wrap", "break-spaces":
			p.bits |= pbWhiteSpace
			p.ensureExtra().preserveSpace = true
		case "normal", "nowrap", "pre-line":
			p.bits |= pbWhiteSpace
			p.ensureExtra().preserveSpace = false
		}
	case "space":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "preserve":
			p.bits |= pbWhiteSpace
			p.ensureExtra().preserveSpace = true
		case "default":
			p.bits |= pbWhiteSpace
			p.ensureExtra().preserveSpace = false
		}
	case "letter-spacing":
		if strings.EqualFold(strings.TrimSpace(v), "normal") {
			p.bits |= pbLetterSpacing
			p.ensureExtra().letterSpacing = 0
		} else {
			curSize := 16.0
			if p.extra != nil && p.bits&pbFontSize != 0 && p.extra.fontSize > 0 {
				curSize = p.extra.fontSize
			}
			if ls, ok := parseTextLengthVal(v, curSize); ok {
				p.bits |= pbLetterSpacing
				p.ensureExtra().letterSpacing = ls
			}
		}
	case "text-anchor":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "start":
			p.bits |= pbTextAnchor
			p.ensureExtra().textAnchor = anchorStart
		case "middle":
			p.bits |= pbTextAnchor
			p.ensureExtra().textAnchor = anchorMiddle
		case "end":
			p.bits |= pbTextAnchor
			p.ensureExtra().textAnchor = anchorEnd
		}
	case "clip-path":
		if strings.EqualFold(v, "inherit") {
			p.bits = (p.bits &^ pbClipPath) | pbClipPathInherit
			if p.extra != nil {
				p.extra.clipID = ""
			}
		} else if strings.EqualFold(v, "none") {
			p.bits &^= pbClipPath | pbClipPathInherit
			if p.extra != nil {
				p.extra.clipID = ""
			}
		} else if id := urlID(v); id != "" {
			p.bits = (p.bits &^ pbClipPathInherit) | pbClipPath
			p.ensureExtra().clipID = id
		}
	case "mask":
		if strings.EqualFold(v, "inherit") {
			p.bits = (p.bits &^ pbMask) | pbMaskInherit
			if p.extra != nil {
				p.extra.maskID = ""
			}
		} else if strings.EqualFold(v, "none") {
			p.bits &^= pbMask | pbMaskInherit
			if p.extra != nil {
				p.extra.maskID = ""
			}
		} else if id := urlID(v); id != "" {
			p.bits = (p.bits &^ pbMaskInherit) | pbMask
			p.ensureExtra().maskID = id
		}
	case "marker-start":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbMarkerStart
		} else {
			p.bits |= pbMarkerStart
			p.ensureExtra().markers[0] = urlID(v)
		}
	case "marker-mid":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbMarkerMid
		} else {
			p.bits |= pbMarkerMid
			p.ensureExtra().markers[1] = urlID(v)
		}
	case "marker-end":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbMarkerEnd
		} else {
			p.bits |= pbMarkerEnd
			p.ensureExtra().markers[2] = urlID(v)
		}
	case "marker":
		if strings.EqualFold(v, "inherit") {
			p.bits &^= pbMarkerStart | pbMarkerMid | pbMarkerEnd
		} else {
			id := urlID(v)
			p.bits |= pbMarkerStart | pbMarkerMid | pbMarkerEnd
			p.ensureExtra().markers = [3]string{id, id, id}
		}
	}
}

func parseCapFunc(v string) rasterx.CapFunc {
	switch strings.ToLower(v) {
	case "butt":
		return rasterx.ButtCap
	case "round":
		return rasterx.RoundCap
	case "square":
		return rasterx.SquareCap
	case "cubic":
		return rasterx.CubicCap
	case "quadratic":
		return rasterx.QuadraticCap
	default:
		return nil
	}
}

func parseJoinMode(v string) (rasterx.JoinMode, bool) {
	switch strings.ToLower(v) {
	case "miter":
		return rasterx.Miter, true
	case "miter-clip":
		return rasterx.MiterClip, true
	case "arc-clip":
		return rasterx.ArcClip, true
	case "round":
		return rasterx.Round, true
	case "arc":
		return rasterx.Arc, true
	case "bevel":
		return rasterx.Bevel, true
	default:
		return 0, false
	}
}

func parseOpacityVal(v string) (float64, error) {
	v = strings.TrimSpace(v)
	if before, ok := strings.CutSuffix(v, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(before), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, errParamMismatch
		}
		return f / 100, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errParamMismatch
	}
	return f, nil
}
