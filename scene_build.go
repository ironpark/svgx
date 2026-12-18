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
	attrs := slices.Clone(se.Attr)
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
			if f := strings.Fields(a.Value); len(f) > 0 {
				classes = f
			}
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
	case "linearGradient", "radialGradient", "stop":
		kind = kindGradient
	case "style", "title", "desc":
		kind = kindNonRendered
	default:
		if parent >= 0 {
			pk := b.sc.elems[parent].kind
			if pk != kindRendered {
				kind = pk
			}
		}
	}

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
		geom, path = parseGeometry(tag, attrs)
	}
	var geomPtr *geometry
	if geom.kind != geomNone {
		gp := geom
		geomPtr = &gp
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
	if tag == "text" {
		b.sawText = true
	}
	if kind == kindRendered && tag != "svg" {
		b.sawRenderedElem = true
	}
	return eid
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
	if text != "" {
		b.sc.rawStyles = append(b.sc.rawStyles, text)
	}
	if b.sawRenderedElem {
		b.sawLateStyle = true
	}
	decls, adv := parseBraceAwareClasses(text)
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
	if b.sawLateStyle || b.sawText || len(sc.patterns) > 0 || (sc.stylesheet != nil && (b.sawAdvancedCSSRules || sc.stylesheet.HasCustomProps())) || hasOverlappingClassDecls(b.fallbackClasses) {
		sc.hasStaticSceneOnly = true
	}
	hasStyleRules := sc.stylesheet != nil || len(b.fallbackClasses) > 0
	for i := range sc.elems {
		if hasStyleRules && len(sc.elems[i].classes) > 1 {
			sc.hasStaticSceneOnly = true
		}
		resolveElementStylePatch(sc, svganim.ElemID(i), b.fallbackClasses)
	}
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
		isContainer := e.tag == "g" || e.tag == "svg" || e.tag == "marker" || (e.geom != nil && e.geom.kind == geomUse)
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
