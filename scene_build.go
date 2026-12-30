// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type sceneBuilder struct {
	sc                  *scene
	stack               []svganim.ElemID
	defsDepth           int
	fallbackClasses     map[string][]svganim.Decl
	sawRenderedElem     bool
	sawLateStyle        bool
	sawAdvancedCSSRules bool
	sawText             bool
	imageBudget         int   // pixels the document's images may still have
	imageErr            error // of the first image that cannot be read

	// Chunked parse-time arena slabs to avoid per-element heap allocations.
	geomSlab  []geometry
	patchSlab []stylePatch
	classSlab []string
	pathSlab  rasterx.Path
}

func slabAllocPtr[T any](slab *[]T, v T, chunk int) *T {
	s := *slab
	if len(s) == cap(s) {
		s = make([]T, 0, chunk)
	}
	idx := len(s)
	s = append(s, v)
	*slab = s
	return &s[idx]
}

func appendClassesSlab(slab *[]string, raw string) []string {
	s := *slab
	start := len(s)
	n := len(raw)
	i := 0
	for i < n {
		for i < n && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r' || raw[i] == '\f') {
			i++
		}
		if i >= n {
			break
		}
		tokStart := i
		for i < n && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' && raw[i] != '\f' {
			i++
		}
		if len(s) == cap(s) {
			curLen := len(s) - start
			newCap := min(max(cap(s)*2, 64), 4096)
			if newCap < curLen+1 {
				newCap = curLen*2 + 1
			}
			ns := make([]string, curLen, newCap)
			copy(ns, s[start:])
			start = 0
			s = ns
		}
		s = append(s, raw[tokStart:i])
	}
	*slab = s
	if len(s) == start {
		return nil
	}
	return s[start:len(s):len(s)]
}

func newSceneBuilder(doc *Document) *sceneBuilder {
	sc := &scene{
		doc:     doc,
		byID:    make(map[string][]svganim.ElemID),
		clips:   make(map[string]svganim.ElemID),
		markers: make(map[string]svganim.ElemID),
		grads:   doc.grads,
	}
	return &sceneBuilder{sc: sc}
}

func (b *sceneBuilder) currentElem() svganim.ElemID {
	if len(b.stack) == 0 {
		return -1
	}
	return b.stack[len(b.stack)-1]
}

func (b *sceneBuilder) inDefs() bool {
	return b.defsDepth > 0
}

func (b *sceneBuilder) startElement(se xml.StartElement) svganim.ElemID {
	tag := se.Name.Local
	parent := b.currentElem()
	var attrs []xml.Attr
	if len(se.Attr) > 0 {
		attrs = se.Attr
	}
	eid := b.appendElement(tag, attrs, parent, nil)
	b.stack = append(b.stack, eid)
	if tag == "defs" {
		b.defsDepth++
	}
	return eid
}

// appendElement appends a single element under parent (which must be -1 or < len(elems))
// and populates all scene indices (byID, idOrder, clips, clipSpecs, maskSpecs, markers, markerSpecs).
// If precompiledPath is non-nil and tag == "path", it is reused instead of re-compiling the `d` attribute.
// Shared by XML parsing and binary v3 decoding.
func (b *sceneBuilder) appendElement(tag string, attrs []xml.Attr, parent svganim.ElemID, precompiledPath rasterx.Path) svganim.ElemID {
	var id string
	var classes []string
	for _, a := range attrs {
		switch a.Name.Local {
		case "id":
			id = a.Value
		case "class":
			classes = appendClassesSlab(&b.classSlab, a.Value)
		}
	}

	kind := kindRendered
	switch tag {
	case "defs":
		kind = kindDefs
	case "clipPath":
		kind = kindClipContent
	case "mask":
		kind = kindMaskContent
	case "marker":
		kind = kindMarkerContent
	case "pattern":
		kind = kindPatternContent
	case "symbol":
		kind = kindSymbol
	case "linearGradient", "radialGradient", "stop":
		kind = kindGradient
	default:
		if parent >= 0 {
			pk := b.sc.elems[parent].kind
			if pk != kindRendered {
				kind = pk
			}
			if b.sc.elems[parent].tag == "switch" && tag != "#text" && !b.switchTakes(parent, tag, attrs) {
				kind = kindNonRendered
			}
		}
		if neverRendered[tag] {
			kind = kindNonRendered
		}
	}
	lc := lengthCtx{em: 16}
	lc.vw, lc.vh = b.sc.viewport(parent)
	b.sc.lens = append(b.sc.lens, lc)

	var geom geometry
	var path rasterx.Path
	if tag == "path" && precompiledPath != nil {
		geom.kind = geomPath
		for _, a := range attrs {
			if a.Name.Local == "d" {
				geom.d = a.Value
				break
			}
		}
		path = precompiledPath
	} else {
		geom, path = parseGeometryInto(tag, attrs, lc, &b.pathSlab)
	}
	var geomPtr *geometry
	if geom.kind != geomNone {
		geomPtr = slabAllocPtr(&b.geomSlab, geom, 64)
	}

	eid := svganim.ElemID(len(b.sc.elems))
	b.sc.elems = append(b.sc.elems, element{
		id:      id,
		tag:     tag,
		classes: classes,
		parent:  parent,
		attrs:   attrs,
		kind:    kind,
		geom:    geomPtr,
		path:    path,
	})
	if parent >= 0 {
		b.sc.elems[parent].children = append(b.sc.elems[parent].children, eid)
	} else {
		b.sc.roots = append(b.sc.roots, eid)
	}
	switch tag {
	case "clipPath":
		if b.sc.clipSpecs == nil {
			b.sc.clipSpecs = make(map[svganim.ElemID]parsedClipPath, 4)
		}
		b.sc.clipSpecs[eid] = parseClipPathAttrs(attrs)
	case "mask":
		if b.sc.maskSpecs == nil {
			b.sc.maskSpecs = make(map[svganim.ElemID]parsedMask, 4)
		}
		b.sc.maskSpecs[eid] = parseMaskAttrs(attrs)
	case "marker":
		if b.sc.markerSpecs == nil {
			b.sc.markerSpecs = make(map[svganim.ElemID]parsedMarker, 4)
		}
		b.sc.markerSpecs[eid] = parseMarkerAttrs(attrs)
	case "pattern":
		if b.sc.patternSpecs == nil {
			b.sc.patternSpecs = make(map[svganim.ElemID]parsedPattern, 4)
		}
		b.sc.patternSpecs[eid] = parsePatternAttrs(attrs)
	}
	if id != "" {
		if _, exists := b.sc.byID[id]; !exists {
			b.sc.idOrder = append(b.sc.idOrder, id)
		}
		b.sc.byID[id] = append(b.sc.byID[id], eid)
		switch tag {
		case "clipPath", "mask":
			b.sc.clips[id] = eid
		case "marker":
			b.sc.markers[id] = eid
		case "pattern":
			if b.sc.patterns == nil {
				b.sc.patterns = make(map[string]svganim.ElemID, 4)
			}
			b.sc.patterns[id] = eid
		}
	}
	if parent >= 0 && viewportTags[tag] {
		b.setInner(eid, tag, attrs, lc)
		if tag == "svg" {
			b.sc.hasStaticSceneOnly = true
		}
	}
	if tag == "svg" && parent < 0 {
		for _, a := range attrs {
			if a.Name.Local == "preserveAspectRatio" {
				if par, ok := parsePreserveAspectRatio(a.Value); ok {
					b.sc.doc.aspect = par
					b.sc.hasStaticSceneOnly = true
				}
				break
			}
		}
	}
	if tag == "symbol" {
		b.sc.hasStaticSceneOnly = true
	}
	if (tag == "image" && kind != kindNonRendered || tag == "feImage") && b.imageErr == nil {
		b.imageErr = b.loadImage(eid)
	}
	if tag == "text" {
		b.sawText = true
	}
	if kind == kindRendered && tag != "svg" {
		b.sawRenderedElem = true
	}
	return eid
}

// neverRendered are the elements that say something about a document, or
// are used by others in it, but draw nothing where they stand.
var neverRendered = map[string]bool{
	"style": true, "title": true, "desc": true, "metadata": true, "script": true,
	"filter": true, "view": true, "cursor": true, "color-profile": true,
	"font": true, "font-face": true, "glyph": true, "missing-glyph": true,
	"solidcolor": true, "hatch": true, "mesh": true, "handler": true, "listener": true,
}

// switchTakes reports whether tag is what the <switch> parent draws: the
// first of its children that asks for nothing this cannot do.
func (b *sceneBuilder) switchTakes(parent svganim.ElemID, tag string, attrs []xml.Attr) bool {
	if !knownTags[tag] {
		return false
	}
	for _, cid := range b.sc.elems[parent].children {
		if c := &b.sc.elems[cid]; c.tag != "#text" && c.kind != kindNonRendered {
			return false
		}
	}
	for _, a := range attrs {
		switch a.Name.Local {
		case "requiredExtensions":
			return false
		case "systemLanguage":
			en := false
			for l := range strings.SplitSeq(a.Value, ",") {
				l = strings.ToLower(strings.TrimSpace(l))
				en = en || l == "en" || strings.HasPrefix(l, "en-")
			}
			if !en {
				return false
			}
		}
	}
	return true
}

// viewportTags are the elements that make a viewport for their children.
var viewportTags = map[string]bool{"svg": true, "symbol": true, "marker": true, "pattern": true}

// setInner records the viewport eid makes: as large as its viewBox, or else
// as its width and height.
func (b *sceneBuilder) setInner(eid svganim.ElemID, tag string, attrs []xml.Attr, lc lengthCtx) {
	w, h := lc.vw, lc.vh
	for _, a := range attrs {
		switch a.Name.Local {
		case "viewBox":
			if vb, ok := parseViewBox(a.Value); ok {
				w, h = vb.W, vb.H
				goto done
			}
		case "width":
			if v, err := parseLength(a.Value, lc, axisX); err == nil && v > 0 && tag == "svg" {
				w = v
			}
		case "height":
			if v, err := parseLength(a.Value, lc, axisY); err == nil && v > 0 && tag == "svg" {
				h = v
			}
		}
	}
done:
	if w == lc.vw && h == lc.vh {
		return
	}
	if b.sc.inner == nil {
		b.sc.inner = make(map[svganim.ElemID][2]float64, 4)
	}
	b.sc.inner[eid] = [2]float64{w, h}
}

func (b *sceneBuilder) addTextData(s string) {
	if s == "" || len(b.stack) == 0 {
		return
	}
	parent := b.currentElem()
	b.appendElement("#text", []xml.Attr{{Name: xml.Name{Local: "v"}, Value: s}}, parent, nil)
}

func (b *sceneBuilder) addSMIL(se xml.StartElement, parent svganim.ElemID, inDefs bool) {
	b.sc.rawSMIL = append(b.sc.rawSMIL, smilRecord{
		tag:    se.Name.Local,
		attrs:  slices.Clone(se.Attr),
		parent: parent,
		inDefs: inDefs,
	})
}

func (b *sceneBuilder) endElement(se xml.EndElement) {
	if len(b.stack) == 0 {
		return
	}
	top := b.stack[len(b.stack)-1]
	b.stack = b.stack[:len(b.stack)-1]
	if b.sc.elems[top].tag == "defs" && b.defsDepth > 0 {
		b.defsDepth--
	}
}

func (b *sceneBuilder) addStylesheet(text string) {
	decls, adv := parseBraceAwareClasses(text)
	b.addStylesheetParsed(text, decls, adv)
}

func (b *sceneBuilder) addStylesheetParsed(text string, decls map[string][]svganim.Decl, adv bool) {
	if text != "" {
		b.sc.rawStyles = append(b.sc.rawStyles, text)
	}
	if b.sawRenderedElem {
		b.sawLateStyle = true
	}
	if adv {
		b.sawAdvancedCSSRules = true
	}
	if len(decls) > 0 {
		if b.fallbackClasses == nil {
			b.fallbackClasses = decls
		} else {
			for cls, list := range decls {
				b.fallbackClasses[cls] = append(b.fallbackClasses[cls], list...)
			}
		}
	}
}

func (b *sceneBuilder) finish(animBuilder svganim.Builder) *scene {
	sc := b.sc
	sc.grads = sc.doc.grads
	if animBuilder != nil {
		sc.animSet, sc.stylesheet, sc.diags = animBuilder.Compile(sc)
	}
	resolveGradients(sc, b.fallbackClasses)
	if b.sawLateStyle || b.sawText || len(sc.patterns) > 0 || (sc.stylesheet != nil && (b.sawAdvancedCSSRules || sc.stylesheet.HasCustomProps())) || hasOverlappingClassDecls(b.fallbackClasses) {
		sc.hasStaticSceneOnly = true
	}
	hasStyleRules := sc.stylesheet != nil || len(b.fallbackClasses) > 0
	for i := range sc.elems {
		if hasStyleRules && len(sc.elems[i].classes) > 1 {
			sc.hasStaticSceneOnly = true
		}
		resolveElementStylePatchInto(sc, svganim.ElemID(i), b.fallbackClasses, &b.patchSlab)
		sc.refitGeometry(svganim.ElemID(i))
	}
	sc.compileFilters()
	sc.fitImages()
	if !sc.hasStaticSceneOnly && sc.hasReachableSceneOnlyFeatures() {
		sc.hasStaticSceneOnly = true
	}
	if sc.doc.usesCurrentColor {
		sc.usesCurrentColor = true
	}
	if sc.animSet != nil && sc.animSet.UsesCurrentColor() {
		sc.usesCurrentColor = true
	}
	if sc.doc.gradHasCurrentColor {
		sc.gradHasCurrentColor = true
		sc.hasStaticSceneOnly = true
	}
	if sc.usesCurrentColor {
		sc.doc.usesCurrentColor = true
	}
	return sc
}

// refitGeometry reads e's shape again where its style has a say in it: in
// CSS geometry properties, and in the size of its font.
func (sc *scene) refitGeometry(eid svganim.ElemID) {
	e := &sc.elems[eid]
	attrs := e.attrs
	if e.spec != nil && e.spec.bits&pbGeometry != 0 {
		attrs = append(slices.Clone(attrs), e.spec.extra.geom...)
		sc.hasStaticSceneOnly = true
	} else if e.geom == nil || sc.lens[eid].em == 16 || !geomNeedsContext(attrs) {
		return
	}
	geom, path := parseGeometry(e.tag, attrs, sc.lens[eid])
	if geom.kind != geomNone {
		e.geom, e.path = &geom, path
	}
}

// resolveGradients resolves <stop> styles (presentation attrs with var(), CSS
// rules, and inline style="...") and <linearGradient>/<radialGradient> href /
// xlink:href template inheritance once stylesheets have been compiled.
func resolveGradients(sc *scene, fallbackClasses map[string][]svganim.Decl) {
	if len(sc.grads) == 0 {
		return
	}
	gradElems := make(map[string]svganim.ElemID, len(sc.grads))
	for i := range sc.elems {
		el := &sc.elems[i]
		if (el.tag != "linearGradient" && el.tag != "radialGradient") || el.id == "" {
			continue
		}
		gradElems[el.id] = svganim.ElemID(i)
		g := sc.grads[el.id]
		if g == nil || len(g.Stops) == 0 {
			continue
		}
		stopIdx := 0
		for _, cid := range el.children {
			if sc.elems[cid].tag != "stop" {
				continue
			}
			if stopIdx >= len(g.Stops) {
				break
			}
			if resolveStopDecls(sc, cid, &g.Stops[stopIdx], fallbackClasses, nil, nil) {
				if sc.gradHasVar == nil {
					sc.gradHasVar = make(map[string]bool, 4)
				}
				sc.gradHasVar[el.id] = true
			}
			stopIdx++
		}
	}

	// Snapshot base gradients before applying href inheritance so forward/chain
	// references resolve deterministically regardless of document order.
	bases := make(map[string]rasterx.Gradient, len(gradElems))
	for id, eid := range gradElems {
		if g := sc.grads[id]; g != nil {
			g.FocalR = sc.focalRadius(eid, g.Units)
			cp := *g
			if len(g.Stops) > 0 {
				cp.Stops = slices.Clone(g.Stops)
			}
			bases[id] = cp
		}
	}

	for id, eid := range gradElems {
		g := sc.grads[id]
		if g == nil {
			continue
		}
		href := elemHref(&sc.elems[eid])
		if !strings.HasPrefix(href, "#") {
			sc.userGradDefaults(g, eid, parseGradFieldMask(&sc.elems[eid]))
			continue
		}
		sc.hasStaticSceneOnly = true
		own := parseGradFieldMask(&sc.elems[eid])
		hasMask := own
		resolved := bases[id]
		var visited [8]svganim.ElemID
		seen := append(visited[:0], eid)
		curHref := href
		for strings.HasPrefix(curHref, "#") {
			refID := curHref[1:]
			refElem, ok := gradElems[refID]
			if !ok || slices.Contains(seen, refElem) {
				break
			}
			base, ok := bases[refID]
			if !ok {
				break
			}
			seen = append(seen, refElem)
			baseMask := parseGradFieldMask(&sc.elems[refElem])
			if hasMask&gfUnits == 0 && baseMask&gfUnits != 0 {
				resolved.Units = base.Units
				hasMask |= gfUnits
			}
			if hasMask&gfTransform == 0 && baseMask&gfTransform != 0 {
				resolved.Matrix = base.Matrix
				hasMask |= gfTransform
			}
			if hasMask&gfSpread == 0 && baseMask&gfSpread != 0 {
				resolved.Spread = base.Spread
				hasMask |= gfSpread
			}
			if !resolved.IsRadial && !base.IsRadial {
				if hasMask&gfX1 == 0 && baseMask&gfX1 != 0 {
					resolved.Points[0] = base.Points[0]
					hasMask |= gfX1
				}
				if hasMask&gfY1 == 0 && baseMask&gfY1 != 0 {
					resolved.Points[1] = base.Points[1]
					hasMask |= gfY1
				}
				if hasMask&gfX2 == 0 && baseMask&gfX2 != 0 {
					resolved.Points[2] = base.Points[2]
					hasMask |= gfX2
				}
				if hasMask&gfY2 == 0 && baseMask&gfY2 != 0 {
					resolved.Points[3] = base.Points[3]
					hasMask |= gfY2
				}
			} else if resolved.IsRadial && base.IsRadial {
				if hasMask&gfCX == 0 && baseMask&gfCX != 0 {
					resolved.Points[0] = base.Points[0]
					hasMask |= gfCX
				}
				if hasMask&gfCY == 0 && baseMask&gfCY != 0 {
					resolved.Points[1] = base.Points[1]
					hasMask |= gfCY
				}
				if hasMask&gfFX == 0 && baseMask&gfFX != 0 {
					resolved.Points[2] = base.Points[2]
					hasMask |= gfFX
				}
				if hasMask&gfFY == 0 && baseMask&gfFY != 0 {
					resolved.Points[3] = base.Points[3]
					hasMask |= gfFY
				}
				if hasMask&gfR == 0 && baseMask&gfR != 0 {
					resolved.Points[4] = base.Points[4]
					hasMask |= gfR
				}
				if hasMask&gfFR == 0 && baseMask&gfFR != 0 {
					resolved.FocalR = base.FocalR
					hasMask |= gfFR
				}
			}
			if len(resolved.Stops) == 0 && len(base.Stops) > 0 {
				resolved.Stops = slices.Clone(base.Stops)
				if sc.gradHasVar[refID] {
					if sc.gradHasVar == nil {
						sc.gradHasVar = make(map[string]bool, 4)
					}
					sc.gradHasVar[id] = true
				}
				for _, s := range resolved.Stops {
					if s.StopColor == currentColorMark {
						sc.doc.usesCurrentColor = true
						sc.doc.gradHasCurrentColor = true
						break
					}
				}
			}
			curHref = elemHref(&sc.elems[refElem])
		}
		if resolved.IsRadial {
			if hasMask&gfFX == 0 {
				resolved.Points[2] = resolved.Points[0]
			}
			if hasMask&gfFY == 0 {
				resolved.Points[3] = resolved.Points[1]
			}
		}
		*g = resolved
		sc.userGradDefaults(g, eid, hasMask)
	}
}

type gradFieldMask uint16

const (
	gfUnits gradFieldMask = 1 << iota
	gfTransform
	gfSpread
	gfX1
	gfY1
	gfX2
	gfY2
	gfCX
	gfCY
	gfFX
	gfFY
	gfR
	gfFR
)

// userGradDefaults sets the geometry a gradient in user space leaves out,
// which is a part of the viewport's; set are the fields given.
func (sc *scene) userGradDefaults(g *rasterx.Gradient, eid svganim.ElemID, set gradFieldMask) {
	if g.Units != rasterx.UserSpaceOnUse {
		return
	}
	lc := sc.lens[eid]
	def := func(i int, f gradFieldMask, v float64) {
		if set&f == 0 {
			g.Points[i] = v
		}
	}
	if !g.IsRadial {
		def(0, gfX1, 0)
		def(1, gfY1, 0)
		def(2, gfX2, lc.vw)
		def(3, gfY2, 0)
		return
	}
	def(0, gfCX, lc.vw/2)
	def(1, gfCY, lc.vh/2)
	def(4, gfR, lc.axis(axisDiag)/2)
	def(2, gfFX, g.Points[0])
	def(3, gfFY, g.Points[1])
}

// focalRadius is the fr of the gradient eid.
func (sc *scene) focalRadius(eid svganim.ElemID, units rasterx.GradientUnits) float64 {
	for _, a := range sc.elems[eid].attrs {
		if a.Name.Local == "fr" {
			if v, err := parseGradLength(a.Value, sc.lens[eid], axisDiag, units); err == nil && v > 0 && isFinite(v) {
				sc.hasStaticSceneOnly = true
				return v
			}
		}
	}
	return 0
}

func parseGradFieldMask(el *element) gradFieldMask {
	var m gradFieldMask
	for _, a := range el.attrs {
		switch a.Name.Local {
		case "gradientUnits":
			m |= gfUnits
		case "gradientTransform":
			m |= gfTransform
		case "spreadMethod":
			m |= gfSpread
		case "x1":
			m |= gfX1
		case "y1":
			m |= gfY1
		case "x2":
			m |= gfX2
		case "y2":
			m |= gfY2
		case "cx":
			m |= gfCX
		case "cy":
			m |= gfCY
		case "fx":
			m |= gfFX
		case "fy":
			m |= gfFY
		case "r":
			m |= gfR
		case "fr":
			m |= gfFR
		}
	}
	return m
}

func elemHref(el *element) string {
	var href, xlinkHref string
	for _, a := range el.attrs {
		if a.Name.Local == "href" {
			if a.Name.Space == "" {
				href = strings.TrimSpace(a.Value)
			} else {
				xlinkHref = strings.TrimSpace(a.Value)
			}
		}
	}
	if href != "" {
		return href
	}
	return xlinkHref
}

func resolveStopDecls(sc *scene, cid svganim.ElemID, stop *rasterx.GradStop, fallbackClasses map[string][]svganim.Decl, varOverrides, varScratch map[string]string) bool {
	sawVar := false
	runtime := len(varOverrides) > 0
	applyDecl := func(k, raw string) {
		if k != "stop-color" && k != "stop-opacity" {
			return
		}
		v := strings.TrimSpace(raw)
		if svganim.ContainsVar(v) {
			sawVar = true
			var res string
			var ok bool
			if runtime {
				res, ok = sc.stylesheet.ResolveVarWithOverrides(cid, v, varOverrides, varScratch)
			} else {
				res, ok = sc.stylesheet.ResolveVar(cid, v)
			}
			if !ok {
				return
			}
			v = strings.TrimSpace(res)
		}
		switch k {
		case "stop-color":
			if strings.EqualFold(v, "currentcolor") {
				stop.StopColor = currentColorMark
				if !runtime {
					sc.doc.usesCurrentColor = true
					sc.doc.gradHasCurrentColor = true
				}
			} else if c, err := parseColorFlexible(v); err == nil {
				stop.StopColor = c
			}
		case "stop-opacity":
			if op, err := parseOpacityVal(v); err == nil {
				stop.Opacity = op
			}
		}
	}

	el := &sc.elems[cid]
	// 1. Presentation attributes with var().
	var styleAttr string
	for _, a := range el.attrs {
		k := strings.ToLower(a.Name.Local)
		if k == "style" {
			styleAttr = a.Value
			continue
		}
		if (k == "stop-color" || k == "stop-opacity") && svganim.ContainsVar(a.Value) {
			applyDecl(k, a.Value)
		}
	}
	// 2. Stylesheet rules (normal first, !important saved).
	var cssImp []svganim.Decl
	if sc.stylesheet != nil {
		for _, d := range sc.stylesheet.DeclsFor(sc, cid) {
			k := strings.ToLower(d.Name)
			if k != "stop-color" && k != "stop-opacity" {
				continue
			}
			if d.Important {
				cssImp = append(cssImp, d)
				continue
			}
			applyDecl(k, d.Value)
		}
	} else if len(el.classes) > 0 && len(fallbackClasses) > 0 {
		for _, cls := range el.classes {
			for _, d := range fallbackClasses[cls] {
				k := strings.ToLower(d.Name)
				if k != "stop-color" && k != "stop-opacity" {
					continue
				}
				if d.Important {
					cssImp = append(cssImp, d)
					continue
				}
				applyDecl(k, d.Value)
			}
		}
	}
	// 3. Inline style="..." (normal first, !important saved).
	var inlineImp []svganim.Decl
	if styleAttr != "" {
		if !runtime {
			sc.hasStaticSceneOnly = true
		}
		for _, d := range parseInlineDecls(styleAttr) {
			k := strings.ToLower(strings.TrimSpace(d.Name))
			if k != "stop-color" && k != "stop-opacity" {
				continue
			}
			if d.Important {
				inlineImp = append(inlineImp, svganim.Decl{Name: k, Value: d.Value, Important: true})
				continue
			}
			applyDecl(k, d.Value)
		}
	}
	// 4. CSS !important.
	for _, d := range cssImp {
		applyDecl(strings.ToLower(d.Name), d.Value)
	}
	// 5. Inline !important.
	for _, d := range inlineImp {
		applyDecl(d.Name, d.Value)
	}
	return sawVar
}

// hasReachableSceneOnlyFeatures reports whether any element reachable from
// rendered content uses features that require the scene evaluator in static
// Draw:
//   - multi-shape, nested, forward-referenced, or objectBoundingBox <clipPath>
//   - any <mask> (explicit region, objectBoundingBox, isolated group masking)
//   - explicit clip-path="inherit" or mask="inherit"
//   - isolated container groups (<g>, <svg>, <use>) with opacity < 1 or mask
//   - forward-referenced or non-<defs> <use>
//   - forward-referenced <marker>
//
// Unreferenced resources in <defs> are ignored so plain documents keep their v1/v2 binary form.
func (sc *scene) hasReachableSceneOnlyFeatures() bool {
	// Pre-classify <clipPath> definitions that are more than a single shape, which the compact binary form cannot hold.
	complexClip := func(defID svganim.ElemID) bool {
		def := &sc.elems[defID]
		if sc.clipSpecs[defID].units == unitsObjectBoundingBox {
			return true
		}
		if sp := def.spec; sp != nil {
			if sp.bits&(pbClipPath|pbClipPathInherit|pbMask|pbMaskInherit) != 0 {
				return true
			}
		}
		shapes := 0
		var inspect func(eid svganim.ElemID) bool
		inspect = func(eid svganim.ElemID) bool {
			e := &sc.elems[eid]
			if sp := e.spec; sp != nil &&
				(sp.bits&(pbClipPath|pbClipPathInherit|pbMask|pbMaskInherit) != 0) {
				return true
			}
			if e.geom != nil {
				if e.geom.kind == geomUse {
					return true
				}
				if e.geom.kind != geomNone {
					shapes++
					if shapes > 1 {
						return true
					}
				}
			}
			return slices.ContainsFunc(e.children, inspect)
		}
		return slices.ContainsFunc(def.children, inspect)
	}

	visited := make([]bool, len(sc.elems))
	var queue []svganim.ElemID
	enqueue := func(id svganim.ElemID) {
		if id >= 0 && int(id) < len(sc.elems) && !visited[id] {
			visited[id] = true
			queue = append(queue, id)
		}
	}
	for _, rid := range sc.roots {
		enqueue(rid)
	}
	for len(queue) > 0 {
		eid := queue[0]
		queue = queue[1:]
		e := &sc.elems[eid]
		isContainer := e.tag == "g" || e.tag == "svg" || e.tag == "a" || e.tag == "switch" || e.tag == "marker" || (e.geom != nil && e.geom.kind == geomUse)
		if sp := e.spec; sp != nil {
			if sp.bits&(pbClipPathInherit|pbMaskInherit) != 0 {
				return true
			}
			if isContainer && sp.bits&pbOpacity != 0 && sp.opacity < 1 {
				return true
			}
			if ex := sp.extra; ex != nil {
				if sp.bits&pbMask != 0 && ex.maskID != "" {
					if mElem, ok := sc.clips[ex.maskID]; ok && sc.elems[mElem].tag == "mask" {
						return true
					}
				}
				if sp.bits&pbClipPath != 0 && ex.clipID != "" {
					if cElem, ok := sc.clips[ex.clipID]; ok && sc.elems[cElem].tag == "clipPath" {
						if e.tag == "marker" || cElem > eid || complexClip(cElem) {
							return true
						}
						enqueue(cElem)
					}
				}
				for _, mid := range ex.markers {
					if mid != "" {
						if mElem, ok := sc.markers[mid]; ok {
							if mElem > eid {
								return true
							}
							enqueue(mElem)
						}
					}
				}
			}
		}
		if e.geom != nil && e.geom.kind == geomUse && strings.HasPrefix(e.geom.href, "#") {
			if targets := sc.byID[e.geom.href[1:]]; len(targets) > 0 {
				target := targets[0]
				if target > eid || sc.elems[target].kind != kindDefs {
					return true
				}
				enqueue(target)
			}
		}
		for _, cid := range e.children {
			c := &sc.elems[cid]
			if c.kind == kindRendered || e.kind == kindDefs || e.kind == kindClipContent ||
				e.kind == kindMaskContent || e.kind == kindMarkerContent {
				if c.tag != "defs" && c.tag != "clipPath" && c.tag != "mask" && c.tag != "marker" {
					enqueue(cid)
				}
			}
		}
	}
	return false
}

func hasOverlappingClassDecls(classes map[string][]svganim.Decl) bool {
	if len(classes) == 0 {
		return false
	}
	for _, decls := range classes {
		if len(decls) < 2 {
			continue
		}
		seen := make(map[string]struct{}, len(decls))
		for _, d := range decls {
			k := strings.ToLower(d.Name)
			if _, ok := seen[k]; ok {
				return true
			}
			seen[k] = struct{}{}
		}
	}
	return false
}
