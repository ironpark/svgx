// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type drawItemKind uint8

const (
	itemShape drawItemKind = iota
	itemGroupBegin
	itemGroupEnd
)

type groupSpec struct {
	opacity float64
	scope   int32
	endIdx  int32
}

type drawItem struct {
	elem     svganim.ElemID
	world    rasterx.Matrix2D
	style    pathStyle
	path     rasterx.Path
	lens     *lengthTable
	trim     trimSpec
	scope    int32 // itemShape: clipScope index (-1 if none); itemGroupBegin/End: groupSpec index
	kind     drawItemKind
	isMarker bool
	visible  bool
	ancStart int32
	ancLen   int32
}

type clipScope struct {
	defElem   svganim.ElemID
	isMask    bool
	parent    int32
	itemStart int32
	itemCount int32
	hasRegion bool
	regEmpty  bool
	regX      float64
	regY      float64
	regW      float64
	regH      float64
	regWorld  rasterx.Matrix2D
}

type clipScopeKey struct {
	defElem     svganim.ElemID
	isMask      bool
	refWorld    rasterx.Matrix2D
	targetBBox  svganim.Rect
	hasBBox     bool
	parentScope int32
}

type frame struct {
	items         []drawItem
	clipItems     []drawItem
	patItems      []drawItem
	scopes        []clipScope
	patterns      []patternScope
	groups        []groupSpec
	clipScopes    map[clipScopeKey]int32
	patScopes     map[patternScopeKey]int32
	gradOverrides map[string]*rasterx.Gradient
	varScratch    map[string]string
	ancPool       []svganim.ElemID
	ancScratch    []svganim.ElemID
	clipScratch   []svganim.ElemID
	patScratch    []svganim.ElemID
	pathScratch   rasterx.Path
	dashScratch   []float64
	xfScratch     []svganim.TransformFn // transform lists an animation makes

	// ev, probe and layer live with the pooled frame so an evaluation
	// does not allocate them; each is cleared once it is done, layer
	// keeping the storage of its sink.
	ev    evaluator
	probe motionProbe
	layer layerSelect
}

func (f *frame) reset() {
	clear(f.items)
	f.items = f.items[:0]
	clear(f.clipItems)
	f.clipItems = f.clipItems[:0]
	clear(f.patItems)
	f.patItems = f.patItems[:0]
	f.scopes = f.scopes[:0]
	f.patterns = f.patterns[:0]
	f.groups = f.groups[:0]
	clear(f.clipScopes)
	clear(f.patScopes)
	clear(f.gradOverrides)
	clear(f.varScratch)
	f.ancPool = f.ancPool[:0]
	f.ancScratch = f.ancScratch[:0]
	f.clipScratch = f.clipScratch[:0]
	f.patScratch = f.patScratch[:0]
	f.pathScratch = f.pathScratch[:0]
	f.dashScratch = f.dashScratch[:0]
	f.xfScratch = f.xfScratch[:0]
}

type evalState struct {
	world           rasterx.Matrix2D
	style           pathStyle
	text            textStyle
	accOpacity      float64
	fillOpacity     float64
	strokeOpacity   float64
	color           color.Color
	visible         bool
	trim            trimSpec
	scope           int32
	inheritedClipID string
	inheritedMaskID string
}

func defaultEvalState(world rasterx.Matrix2D, rootColor color.Color, scope int32) evalState {
	if rootColor == nil {
		rootColor = color.NRGBA{0, 0, 0, 0xff}
	}
	return evalState{
		world:         world,
		style:         defaultStyle,
		text:          defaultTextStyle,
		accOpacity:    1.0,
		fillOpacity:   1.0,
		strokeOpacity: 1.0,
		color:         rootColor,
		visible:       true,
		scope:         scope,
	}
}

type evaluator struct {
	sc          *scene
	opts        evalOptions
	fr          *frame
	destItems   *[]drawItem
	ancStack    []svganim.ElemID
	clipStack   []svganim.ElemID
	patStack    []svganim.ElemID
	depth       int
	expanded    int
	err         error
	markerDepth int
	inClip      bool
	inMarker    bool
}

func (sc *scene) evaluate(fr *frame, opts *evalOptions) error {
	fr.reset()
	ev := &fr.ev
	*ev = evaluator{
		sc:        sc,
		fr:        fr,
		destItems: &fr.items,
		ancStack:  fr.ancScratch[:0],
		clipStack: fr.clipScratch[:0],
		patStack:  fr.patScratch[:0],
	}
	if opts != nil {
		ev.opts = *opts
	}
	rootColor := ev.opts.currentColor
	if rootColor == nil {
		rootColor = color.NRGBA{0, 0, 0, 0xff}
	}
	rootState := defaultEvalState(rasterx.Identity, rootColor, -1)
	for _, rid := range sc.roots {
		ev.evalElem(rid, rootState, false)
		if ev.err != nil {
			break
		}
	}
	err := ev.err
	fr.ancScratch = ev.ancStack[:0]
	fr.clipScratch = ev.clipStack[:0]
	fr.patScratch = ev.patStack[:0]
	*ev = evaluator{} // hold no scene, options or error in the pool
	if err != nil {
		fr.reset()
	}
	return err
}

func (ev *evaluator) evalElem(eid svganim.ElemID, parent evalState, forceRender bool) {
	if ev.err != nil {
		return
	}
	sc := ev.sc
	if eid < 0 || int(eid) >= len(sc.elems) {
		return
	}
	e := &sc.elems[eid]

	if !forceRender {
		if e.kind != kindRendered {
			return
		}
	} else {
		if e.kind == kindGradient || e.kind == kindNonRendered ||
			e.tag == "defs" || e.tag == "clipPath" || e.tag == "mask" || e.tag == "marker" || e.tag == "pattern" || e.tag == "#text" || e.tag == "tspan" {
			return
		}
	}
	if e.tag == "#text" || e.tag == "tspan" {
		return
	}
	ev.depth++
	if ev.depth > ev.sc.doc.limits.depth {
		ev.depth--
		ev.err = ErrNestingDepth
		return
	}

	ev.ancStack = append(ev.ancStack, eid)
	defer func() {
		ev.ancStack = ev.ancStack[:len(ev.ancStack)-1]
		ev.depth--
	}()

	isOwner := false
	if ls := ev.opts.layer; ls != nil {
		skip, own, entered, saved := ls.enter(ev, eid)
		if skip {
			return
		}
		isOwner = own
		if entered {
			defer ls.leave(ev, saved)
		}
	}

	st := parent
	sp := e.spec
	if len(ev.opts.vars) > 0 && e.hasVar {
		if ev.fr.varScratch == nil {
			ev.fr.varScratch = make(map[string]string, len(ev.opts.vars)+4)
		}
		sp = resolveElementStylePatchWithVars(sc, eid, nil, ev.opts.vars, ev.fr.varScratch)
	}

	// Non-inherited local properties.
	elemOpacity := 1.0
	displayNone := false
	localM := rasterx.Identity
	var origin [2]svganim.OriginAxis
	hasOrigin := false
	var tbox transformBoxKind
	clipID := ""
	maskID := ""

	// 1. Apply static cascade stylePatch onto inherited state.
	if sp != nil {
		ex := sp.extra
		if ex != nil && sp.bits&pbColor != 0 && ex.color != nil {
			st.color = ex.color
		}
		if sp.bits&pbFill != 0 {
			if ex != nil && ex.fillGradID != "" {
				if g := ev.lookupGrad(ex.fillGradID); g != nil {
					st.style.fillerColor = paint{grad: localizeGradIfStopClrNil(g, parent.style.fillerColor), gradID: ex.fillGradID}
				}
			} else if ex != nil && ex.fillPatID != "" {
				st.style.fillerColor = paint{patID: ex.fillPatID}
			} else {
				st.style.fillerColor = sp.fill
			}
		}
		if sp.bits&pbStroke != 0 {
			if ex != nil && ex.strokeGradID != "" {
				if g := ev.lookupGrad(ex.strokeGradID); g != nil {
					st.style.linerColor = paint{grad: localizeGradIfStopClrNil(g, parent.style.linerColor), gradID: ex.strokeGradID}
				}
			} else if ex != nil && ex.strokePatID != "" {
				st.style.linerColor = paint{patID: ex.strokePatID}
			} else {
				st.style.linerColor = sp.stroke
			}
		}
		if sp.bits&pbFillRule != 0 {
			st.style.useNonZeroWinding = sp.nonZeroFill
		}
		if sp.bits&pbClipRule != 0 {
			st.style.nonZeroClip = sp.nonZeroClip
		}
		if sp.bits&pbStrokeWidth != 0 {
			st.style.lineWidth = sp.strokeWidth
		}
		if sp.bits&pbVisibility != 0 {
			st.visible = !sp.hidden
		}
		if sp.bits&pbOpacity != 0 {
			elemOpacity = sp.opacity
		}
		displayNone = sp.bits&pbDisplay != 0 && sp.displayNone

		if ex != nil {
			if sp.bits&pbLineGap != 0 {
				st.style.lineGap = ex.lineGap
			}
			if sp.bits&pbLeadLineCap != 0 {
				st.style.leadLineCap = ex.leadLineCap
			}
			if sp.bits&pbLineCap != 0 {
				st.style.lineCap = ex.lineCap
			}
			if sp.bits&pbLineJoin != 0 {
				st.style.lineJoin = ex.lineJoin
			}
			if sp.bits&pbMiterLimit != 0 {
				st.style.miterLimit = ex.miterLimit
			}
			if sp.bits&pbDash != 0 {
				st.style.dash = ex.dash
			}
			if sp.bits&pbDashOffset != 0 {
				st.style.dashOffset = ex.dashOffset
			}
			// Quirk q1: fill-opacity and stroke-opacity multiply down the tree statically.
			if sp.bits&pbFillOpacity != 0 {
				st.fillOpacity *= ex.fillOpacity
			}
			if sp.bits&pbStrokeOpacity != 0 {
				st.strokeOpacity *= ex.strokeOpacity
			}
			if sp.bits&pbMarkerStart != 0 {
				st.style.markers[0] = ex.markers[0]
			}
			if sp.bits&pbMarkerMid != 0 {
				st.style.markers[1] = ex.markers[1]
			}
			if sp.bits&pbMarkerEnd != 0 {
				st.style.markers[2] = ex.markers[2]
			}
			if sp.bits&pbTransform != 0 && !ex.xformHasPct {
				localM = ex.xform
			}
			origin = ex.origin
			hasOrigin = sp.bits&pbTransformOrigin != 0
			tbox = ex.tbox
			if sp.bits&pbFontSize != 0 {
				st.text.fontSize = ex.fontSize
			}
			if sp.bits&pbFontWeight != 0 {
				st.text.bold = ex.fontBold
			}
			if sp.bits&pbFontStyle != 0 {
				st.text.italic = ex.fontItalic
			}
			if sp.bits&pbFontFamily != 0 {
				st.text.mono = ex.fontMono
				st.text.serif = ex.fontSerif
			}
			if sp.bits&pbLetterSpacing != 0 {
				st.text.letterSpacing = ex.letterSpacing
			}
			if sp.bits&pbTextAnchor != 0 {
				st.text.anchor = ex.textAnchor
			}
			if sp.bits&pbDominantBaseline != 0 {
				st.text.baseline = ex.baseline
			}
			if sp.bits&pbTextDecoration != 0 {
				st.text.decoration = ex.decoration
			}
			if sp.bits&pbWhiteSpace != 0 {
				st.text.preserveSpace = ex.preserveSpace
			}
		}
		if sp.bits&pbClipPathInherit != 0 {
			clipID = parent.inheritedClipID
		} else if sp.bits&pbClipPath != 0 && ex != nil {
			clipID = ex.clipID
		}
		if sp.bits&pbMaskInherit != 0 {
			maskID = parent.inheritedMaskID
		} else if sp.bits&pbMask != 0 && ex != nil {
			maskID = ex.maskID
		}
	}

	// Track whether geometry or transform was modified by animations.
	geom := e.getGeom()
	geomAnimated := false
	xformAnimated := false

	// 2. Apply SMIL & CSS animations via svganim.AnimSet.
	if ev.opts.animate && sc.animSet != nil {
		if mask := sc.animSet.AnimatedProps(eid); mask.Any() {
			ev.applyAnimations(eid, e, mask, &st, parent, &elemOpacity, &displayNone,
				&localM, &xformAnimated, &origin, &hasOrigin, &tbox, &geom, &geomAnimated)
		}
	}
	if !xformAnimated && sp != nil && sp.extra != nil && sp.bits&pbTransform != 0 && sp.extra.hasXformVal && sp.extra.xformHasPct {
		localM = sc.resolveTransformValue(eid, sp.extra.xformVal, tbox)
	}

	// 3. Apply programmatic NodeOverride (highest precedence).
	var ov *NodeOverride
	if e.id != "" && len(ev.opts.overrides) > 0 {
		if o, ok := ev.opts.overrides[e.id]; ok && !o.IsZero() {
			ov = &o
			applyNodeOverrideState(ov, &st, parent, &elemOpacity, &displayNone, true)
		}
	}

	if displayNone {
		return
	}
	if forceRender {
		ev.expanded++
		if ev.expanded > ev.sc.doc.limits.expanded {
			ev.err = ErrExpansionLimit
			return
		}
	}

	// 4. Compose transform: M_node = O · T(origin) · M_local · T(-origin).
	mBase := localM
	if hasOrigin && mBase != rasterx.Identity {
		ox, oy := sc.resolveOrigin(eid, origin, tbox)
		if ox != 0 || oy != 0 {
			mBase = rasterx.Identity.Translate(ox, oy).Mult(mBase).Translate(-ox, -oy)
		}
	}
	mNode := mBase
	if ov != nil {
		mNode = applyOverrideTransform(sc, eid, mBase, ov)
	}
	if mNode != rasterx.Identity {
		st.world = parent.world.Mult(mNode)
	}
	if isOwner {
		// A Motion's layer: the group's transform and opacity are the
		// layer's, and what is drawn is in its user space.
		st.world = rasterx.Identity
		elemOpacity = 1
		parent.accOpacity = 1
	}
	if pr := ev.opts.probe; pr != nil && pr.movers[eid] && !ev.inClip && !ev.inMarker {
		if l := pr.layerOf[eid]; l >= 0 {
			pr.out[l] = MotionState{Transform: matrixFromRasterx(st.world), Opacity: max(0, min(elemOpacity, 1))}
		}
		st.world = rasterx.Identity
		elemOpacity = 1
		parent.accOpacity = 1
	}

	// Propagate this element's computed clip-path/mask IDs for explicit "inherit" on children.
	st.inheritedClipID = clipID
	st.inheritedMaskID = maskID
	elemOpacity = max(0, min(elemOpacity, 1))

	// Build shape path once if this element has geometry (needed for both OBB and rendering).
	var shapePath rasterx.Path
	if geom.kind != geomNone && geom.kind != geomUse {
		if geomAnimated {
			if geom.kind == geomPath {
				if e.geom != nil && geom.d == e.geom.d {
					shapePath = e.path
				} else {
					shapePath = sc.compiledPath(geom.d)
				}
			} else {
				startIdx := len(ev.fr.pathScratch)
				geom.buildInto(&ev.fr.pathScratch)
				shapePath = ev.fr.pathScratch[startIdx:]
			}
		} else {
			shapePath = e.path
		}
	}

	// 5. Resolve clip-path and mask references (in the element's evaluated world space).
	cElem := svganim.ElemID(-1)
	if clipID != "" {
		if id, ok := sc.clips[clipID]; ok && sc.elems[id].tag == "clipPath" {
			cElem = id
		}
	}
	mElem := svganim.ElemID(-1)
	if !ev.inClip && maskID != "" {
		if id, ok := sc.clips[maskID]; ok && sc.elems[id].tag == "mask" {
			mElem = id
		}
	}

	var elemBBox svganim.Rect
	var hasElemBBox bool
	needBBox := (cElem >= 0 && sc.clipDefNeedsOBB(cElem, false)) ||
		(mElem >= 0 && sc.clipDefNeedsOBB(mElem, true))
	if needBBox {
		elemBBox, hasElemBBox = ev.evalElementLocalBounds(eid, geom, shapePath, geomAnimated)
	}

	// Containers (<g>, <svg>, <use>) with opacity < 1 or a mask render into an
	// isolated offscreen buffer and composite once onto the parent target.
	isContainer := e.tag == "g" || e.tag == "svg" || e.tag == "symbol" || geom.kind == geomUse
	isolated := !ev.inClip && isContainer && (elemOpacity < 1 || mElem >= 0)

	var grpIdx int32 = -1
	var grpBeginPos int
	if isolated {
		groupScope := st.scope
		if cElem >= 0 {
			groupScope = ev.pushClipScope(cElem, false, st.world, elemBBox, hasElemBBox, groupScope)
			if ev.err != nil {
				return
			}
		}
		if mElem >= 0 {
			groupScope = ev.pushClipScope(mElem, true, st.world, elemBBox, hasElemBBox, groupScope)
			if ev.err != nil {
				return
			}
		}
		groupOpacity := max(0, min(parent.accOpacity*elemOpacity, 1))
		st.accOpacity = 1.0
		st.scope = -1

		grpIdx = int32(len(ev.fr.groups))
		ev.fr.groups = append(ev.fr.groups, groupSpec{
			opacity: groupOpacity,
			scope:   groupScope,
		})
		grpBeginPos = len(*ev.destItems)
		*ev.destItems = append(*ev.destItems, drawItem{
			elem:    eid,
			scope:   grpIdx,
			kind:    itemGroupBegin,
			visible: true,
		})
	} else {
		st.accOpacity = parent.accOpacity * elemOpacity
		if cElem >= 0 {
			st.scope = ev.pushClipScope(cElem, false, st.world, elemBBox, hasElemBBox, st.scope)
			if ev.err != nil {
				return
			}
		}
		if mElem >= 0 {
			st.scope = ev.pushClipScope(mElem, true, st.world, elemBBox, hasElemBBox, st.scope)
			if ev.err != nil {
				return
			}
		}
	}

	// 6. Expand <use> at evaluate time.
	if geom.kind == geomUse {
		if !geom.bad && strings.HasPrefix(geom.href, "#") {
			if targets := sc.byID[geom.href[1:]]; len(targets) > 0 {
				target := targets[0]
				if !slices.Contains(ev.ancStack, target) {
					useState := st
					if geom.x != 0 || geom.y != 0 {
						useState.world = st.world.Translate(geom.x, geom.y)
					}
					if sc.elems[target].tag == "symbol" {
						useState.world = useState.world.Mult(symbolFitMatrix(sc, e, &sc.elems[target]))
					}
					ev.evalElem(target, useState, true)
				}
			}
		}
		if isolated {
			ev.closeIsolatedGroup(eid, grpIdx, grpBeginPos)
		}
		return
	}

	// 6b. Render <text> element (and its <tspan> children).
	if e.tag == "text" {
		ev.evalText(eid, e, st, ov)
		if isolated {
			ev.closeIsolatedGroup(eid, grpIdx, grpBeginPos)
		}
		return
	}

	// 7. Emit shape drawItem (if this element has geometry).
	if geom.kind != geomNone {
		path := shapePath
		var lt *lengthTable
		if len(path) > 0 {
			itemStyle := st.style
			itemStyle.m = st.world
			itemStyle.fillOpacity = st.accOpacity * st.fillOpacity
			itemStyle.lineOpacity = st.accOpacity * st.strokeOpacity
			itemStyle.color = st.color
			// A currentColor paint becomes the color it names, unless that is
			// the one the draw call has yet to give: the painter resolves it.
			if !isRootColor(st.color) {
				if itemStyle.fillerColor.current {
					itemStyle.fillerColor = paint{color: st.color}
				}
				if itemStyle.linerColor.current {
					itemStyle.linerColor = paint{color: st.color}
				}
			}
			// Scale dasharray / dashoffset when pathLength > 0.
			if e.pathLen > 0 && !ev.inClip && !itemStyle.linerColor.none() && (len(itemStyle.dash) > 0 || itemStyle.dashOffset != 0) {
				if !geomAnimated {
					lt = e.getLengthTable()
				} else {
					lt = buildLengthTable(path)
				}
				if lt.total > 0 {
					factor := lt.total / e.pathLen
					if len(itemStyle.dash) > 0 {
						dStart := len(ev.fr.dashScratch)
						for _, d := range itemStyle.dash {
							ev.fr.dashScratch = append(ev.fr.dashScratch, d*factor)
						}
						itemStyle.dash = ev.fr.dashScratch[dStart:]
					}
					itemStyle.dashOffset *= factor
				}
			}
			itemTrim := st.trim
			if itemTrim.set && lt == nil && !geomAnimated {
				lt = e.getLengthTable()
			}
			if ev.inClip {
				itemStyle.fillerColor = paint{color: color.NRGBA{0xff, 0xff, 0xff, 0xff}}
				itemStyle.linerColor = paint{}
				itemStyle.fillOpacity = 1
				itemStyle.useNonZeroWinding = st.style.nonZeroClip
				itemTrim = trimSpec{}
			} else {
				// Resolve pattern paint references against this shape's fill bbox.
				if itemStyle.fillerColor.patID != "" {
					if patElem, ok := sc.patterns[itemStyle.fillerColor.patID]; ok {
						if !hasElemBBox && sc.patternNeedsOBB(patElem) {
							elemBBox, hasElemBBox = ev.evalElementLocalBounds(eid, geom, path, geomAnimated)
						}
						if idx := ev.pushPattern(patElem, elemBBox, hasElemBBox); idx >= 0 {
							itemStyle.fillerColor.patIdx = idx + 1
						} else {
							itemStyle.fillerColor = paint{}
						}
					} else {
						itemStyle.fillerColor = paint{}
					}
				}
				if itemStyle.linerColor.patID != "" {
					if patElem, ok := sc.patterns[itemStyle.linerColor.patID]; ok {
						if !hasElemBBox && sc.patternNeedsOBB(patElem) {
							elemBBox, hasElemBBox = ev.evalElementLocalBounds(eid, geom, path, geomAnimated)
						}
						if idx := ev.pushPattern(patElem, elemBBox, hasElemBBox); idx >= 0 {
							itemStyle.linerColor.patIdx = idx + 1
						} else {
							itemStyle.linerColor = paint{}
						}
					} else {
						itemStyle.linerColor = paint{}
					}
				}
			}
			if ev.err != nil {
				return
			}
			ancStart := int32(len(ev.fr.ancPool))
			ev.fr.ancPool = append(ev.fr.ancPool, ev.ancStack...)
			*ev.destItems = append(*ev.destItems, drawItem{
				elem:     eid,
				world:    st.world,
				style:    itemStyle,
				path:     path,
				lens:     lt,
				trim:     itemTrim,
				scope:    st.scope,
				kind:     itemShape,
				isMarker: ev.inMarker,
				visible:  st.visible,
				ancStart: ancStart,
				ancLen:   int32(len(ev.ancStack)),
			})

			// 8. Draw-time markers (follow shape's display & visibility; inherit shape's scope).
			if !ev.inClip && st.visible && st.style.markers != [3]string{} && markerShapes[e.tag] && ev.markerDepth < 4 {
				ev.emitMarkers(e, path, geomAnimated, st.world, st.style.lineWidth, st.style.markers, st.scope)
			}
		}
	}

	// 9. Recurse into children.
	for _, cid := range e.children {
		ev.evalElem(cid, st, forceRender)
		if ev.err != nil {
			return
		}
	}
	if isolated {
		ev.closeIsolatedGroup(eid, grpIdx, grpBeginPos)
	}
}

func (ev *evaluator) closeIsolatedGroup(eid svganim.ElemID, grpIdx int32, grpBeginPos int) {
	if ev.err != nil {
		return
	}
	if len(*ev.destItems) == grpBeginPos+1 {
		*ev.destItems = (*ev.destItems)[:grpBeginPos]
		if int(grpIdx) == len(ev.fr.groups)-1 {
			ev.fr.groups = ev.fr.groups[:grpIdx]
		}
		return
	}
	ev.fr.groups[grpIdx].endIdx = int32(len(*ev.destItems))
	*ev.destItems = append(*ev.destItems, drawItem{
		elem:    eid,
		scope:   grpIdx,
		kind:    itemGroupEnd,
		visible: true,
	})
}

func (ev *evaluator) evalElementLocalBounds(eid svganim.ElemID, geom geometry, shapePath rasterx.Path, geomAnimated bool) (svganim.Rect, bool) {
	sc := ev.sc
	if geom.kind != geomNone && geom.kind != geomUse {
		if geomAnimated {
			x0, y0, x1, y1, ok := pathBoundsTransformed(shapePath, rasterx.Identity)
			if !ok {
				return svganim.Rect{}, false
			}
			return svganim.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
		}
		return sc.elemLocalBounds(eid)
	}
	if geom.kind == geomUse && geomAnimated {
		if geom.bad || !strings.HasPrefix(geom.href, "#") {
			return svganim.Rect{}, false
		}
		targets := sc.byID[geom.href[1:]]
		if len(targets) == 0 {
			return svganim.Rect{}, false
		}
		target := targets[0]
		var visited [16]svganim.ElemID
		var bctx boundsCtx
		stack := append(visited[:0], eid, target)
		tm := sc.staticLocalMatrixCtx(target, 1, true, &bctx)
		if bctx.aborted {
			return svganim.Rect{}, false
		}
		m := rasterx.Identity.Translate(geom.x, geom.y).Mult(tm)
		x0, y0, x1, y1, ok := sc.subtreeBounds(target, m, stack, 1, true, &bctx)
		if bctx.aborted || !ok {
			return svganim.Rect{}, false
		}
		return svganim.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
	}
	return sc.elemLocalBounds(eid)
}

func (ev *evaluator) lookupGrad(id string) *rasterx.Gradient {
	sc := ev.sc
	g, ok := sc.grads[id]
	if !ok || g == nil {
		return nil
	}
	if len(ev.opts.vars) == 0 || !sc.gradHasVar[id] {
		return g
	}
	if cached, ok := ev.fr.gradOverrides[id]; ok {
		return cached
	}
	cp := *g
	if len(g.Stops) > 0 {
		cp.Stops = slices.Clone(g.Stops)
		// Find the gradient element (or the first ancestor in its href chain that owns stops).
		var gradElem svganim.ElemID = -1
		for _, cand := range sc.byID[id] {
			tag := sc.elems[cand].tag
			if tag == "linearGradient" || tag == "radialGradient" {
				gradElem = cand
			}
		}
		if gradElem >= 0 {
			var visited [8]svganim.ElemID
			seen := append(visited[:0], gradElem)
			stopOwner := gradElem
			for {
				hasStop := false
				for _, cid := range sc.elems[stopOwner].children {
					if sc.elems[cid].tag == "stop" {
						hasStop = true
						break
					}
				}
				if hasStop {
					break
				}
				href := elemHref(&sc.elems[stopOwner])
				if !strings.HasPrefix(href, "#") {
					stopOwner = -1
					break
				}
				next := svganim.ElemID(-1)
				for _, cand := range sc.byID[href[1:]] {
					tag := sc.elems[cand].tag
					if tag == "linearGradient" || tag == "radialGradient" {
						next = cand
					}
				}
				if next < 0 || slices.Contains(seen, next) {
					stopOwner = -1
					break
				}
				seen = append(seen, next)
				stopOwner = next
			}
			if stopOwner >= 0 {
				stopIdx := 0
				for _, cid := range sc.elems[stopOwner].children {
					if sc.elems[cid].tag != "stop" {
						continue
					}
					if stopIdx >= len(cp.Stops) {
						break
					}
					if ev.fr.varScratch == nil {
						ev.fr.varScratch = make(map[string]string, len(ev.opts.vars)+4)
					}
					resolveStopDecls(sc, cid, &cp.Stops[stopIdx], nil, ev.opts.vars, ev.fr.varScratch)
					stopIdx++
				}
			}
		}
	}
	if ev.fr.gradOverrides == nil {
		ev.fr.gradOverrides = make(map[string]*rasterx.Gradient, 4)
	}
	ev.fr.gradOverrides[id] = &cp
	return &cp
}
