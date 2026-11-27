// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"math"
	"slices"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

func (ev *evaluator) pushClipScope(defElem svganim.ElemID, isMask bool, refWorld rasterx.Matrix2D, targetBBox svganim.Rect, hasTargetBBox bool, parentScope int32) int32 {
	if ev.err != nil {
		return parentScope
	}
	if slices.Contains(ev.clipStack, defElem) {
		return parentScope // cyclic clip-path / mask reference
	}
	sc := ev.sc
	var keyBBox svganim.Rect
	var keyHasBBox bool
	if sc.clipDefNeedsOBB(defElem, isMask) {
		keyBBox, keyHasBBox = targetBBox, hasTargetBBox
	}
	key := clipScopeKey{
		defElem:     defElem,
		isMask:      isMask,
		refWorld:    refWorld,
		targetBBox:  keyBBox,
		hasBBox:     keyHasBBox,
		parentScope: parentScope,
	}
	if idx, ok := ev.fr.clipScopes[key]; ok {
		return idx
	}

	ev.expanded++
	if ev.expanded > ev.sc.doc.limits.expanded {
		ev.err = ErrExpansionLimit
		return parentScope
	}

	def := &sc.elems[defElem]
	sp := def.spec

	scopeIdx := int32(len(ev.fr.scopes))
	ev.fr.scopes = append(ev.fr.scopes, clipScope{
		defElem: defElem,
		isMask:  isMask,
		parent:  parentScope,
	})
	if ev.fr.clipScopes == nil {
		ev.fr.clipScopes = make(map[clipScopeKey]int32, 4)
	}
	ev.fr.clipScopes[key] = scopeIdx

	// Evaluate the clipPath/mask element's own transform, rules, clip-path/mask,
	// animations, and overrides.
	displayNone := false
	localM := rasterx.Identity
	var origin [2]svganim.OriginAxis
	hasOrigin := false
	var tbox transformBoxKind

	domClip, domMask := sc.domInheritedClipMask(defElem)
	defClipID := ""
	defMaskID := ""

	rootColor := ev.opts.currentColor
	if rootColor == nil {
		rootColor = color.NRGBA{0, 0, 0, 0xff}
	}
	clipState := defaultEvalState(refWorld, rootColor, -1)
	elemOpacity := 1.0
	if sp != nil {
		displayNone = sp.bits&pbDisplay != 0 && sp.displayNone
		if sp.bits&pbFillRule != 0 {
			clipState.style.useNonZeroWinding = sp.nonZeroFill
		}
		if sp.bits&pbClipRule != 0 {
			clipState.style.nonZeroClip = sp.nonZeroClip
		}
		if isMask && sp.bits&pbOpacity != 0 {
			elemOpacity = sp.opacity
		}
		if sp.bits&pbClipPathInherit != 0 {
			defClipID = domClip
		} else if sp.bits&pbClipPath != 0 && sp.extra != nil {
			defClipID = sp.extra.clipID
		}
		if sp.bits&pbMaskInherit != 0 {
			defMaskID = domMask
		} else if sp.bits&pbMask != 0 && sp.extra != nil {
			defMaskID = sp.extra.maskID
		}
		if ex := sp.extra; ex != nil {
			if sp.bits&pbTransform != 0 && !ex.xformHasPct {
				localM = ex.xform
			}
			origin = ex.origin
			hasOrigin = sp.bits&pbTransformOrigin != 0
			tbox = ex.tbox
		}
	}

	var dummyGeom geometry
	var dummyAnim bool
	xformAnimated := false
	baseClipState := clipState
	if ev.opts.animate && sc.animSet != nil {
		if mask := sc.animSet.AnimatedProps(defElem); mask.Any() {
			ev.applyAnimations(defElem, def, mask, &clipState, baseClipState, &elemOpacity, &displayNone,
				&localM, &xformAnimated, &origin, &hasOrigin, &tbox, &dummyGeom, &dummyAnim)
		}
	}
	if !xformAnimated && sp != nil && sp.extra != nil && sp.bits&pbTransform != 0 && sp.extra.hasXformVal && sp.extra.xformHasPct {
		localM = sc.resolveTransformValue(defElem, sp.extra.xformVal, tbox)
	}

	var ov *NodeOverride
	if def.id != "" && len(ev.opts.overrides) > 0 {
		if o, ok := ev.opts.overrides[def.id]; ok && !o.IsZero() {
			ov = &o
			applyNodeOverrideState(ov, &clipState, baseClipState, &elemOpacity, &displayNone, isMask)
		}
	}

	if displayNone {
		return scopeIdx // empty clip/mask -> lets nothing through
	}

	mBase := localM
	if hasOrigin && mBase != rasterx.Identity {
		ox, oy := sc.resolveOrigin(defElem, origin, tbox)
		if ox != 0 || oy != 0 {
			mBase = rasterx.Identity.Translate(ox, oy).Mult(mBase).Translate(-ox, -oy)
		}
	}
	mNode := mBase
	if ov != nil {
		mNode = applyOverrideTransform(sc, defElem, mBase, ov)
	}

	validOBB := hasTargetBBox && targetBBox.W > 0 && targetBBox.H > 0 &&
		!math.IsNaN(targetBBox.X) && !math.IsNaN(targetBBox.Y) &&
		!math.IsNaN(targetBBox.W) && !math.IsNaN(targetBBox.H) &&
		!math.IsInf(targetBBox.X, 0) && !math.IsInf(targetBBox.Y, 0) &&
		!math.IsInf(targetBBox.W, 0) && !math.IsInf(targetBBox.H, 0)

	if !isMask {
		// <clipPath>: apply clipPathUnits before <clipPath>'s own transform.
		baseWorld := refWorld
		if sc.clipSpecs[defElem].units == unitsObjectBoundingBox {
			if !validOBB {
				return scopeIdx // degenerate objectBoundingBox -> empty clip
			}
			baseWorld = refWorld.Translate(targetBBox.X, targetBBox.Y).Scale(targetBBox.W, targetBBox.H)
		}
		clipState.world = baseWorld.Mult(mNode)
	} else {
		// <mask>: compute explicit/default mask region (maskUnits) and content transform (maskContentUnits).
		pm := sc.maskSpecs[defElem]
		regWorld := refWorld.Mult(mNode)
		if pm.maskUnits == unitsObjectBoundingBox {
			if !validOBB {
				ev.fr.scopes[scopeIdx].hasRegion = true
				ev.fr.scopes[scopeIdx].regEmpty = true
				return scopeIdx
			}
			rx := targetBBox.X + pm.x.resolveOBB()*targetBBox.W
			ry := targetBBox.Y + pm.y.resolveOBB()*targetBBox.H
			rw := pm.w.resolveOBB() * targetBBox.W
			rh := pm.h.resolveOBB() * targetBBox.H
			if rw <= 0 || rh <= 0 || math.IsNaN(rx) || math.IsNaN(ry) || math.IsNaN(rw) || math.IsNaN(rh) ||
				math.IsInf(rx, 0) || math.IsInf(ry, 0) || math.IsInf(rw, 0) || math.IsInf(rh, 0) {
				ev.fr.scopes[scopeIdx].hasRegion = true
				ev.fr.scopes[scopeIdx].regEmpty = true
				return scopeIdx
			}
			ev.fr.scopes[scopeIdx].hasRegion = true
			ev.fr.scopes[scopeIdx].regX = rx
			ev.fr.scopes[scopeIdx].regY = ry
			ev.fr.scopes[scopeIdx].regW = rw
			ev.fr.scopes[scopeIdx].regH = rh
			ev.fr.scopes[scopeIdx].regWorld = regWorld
		} else {
			vb := sc.doc.viewBox
			if pm.hasExplicitRect || (vb.W > 0 && vb.H > 0) {
				rx := pm.x.resolveUser(vb.W)
				ry := pm.y.resolveUser(vb.H)
				rw := pm.w.resolveUser(vb.W)
				rh := pm.h.resolveUser(vb.H)
				if rw <= 0 || rh <= 0 || math.IsNaN(rx) || math.IsNaN(ry) || math.IsNaN(rw) || math.IsNaN(rh) ||
					math.IsInf(rx, 0) || math.IsInf(ry, 0) || math.IsInf(rw, 0) || math.IsInf(rh, 0) {
					ev.fr.scopes[scopeIdx].hasRegion = true
					ev.fr.scopes[scopeIdx].regEmpty = true
					return scopeIdx
				}
				ev.fr.scopes[scopeIdx].hasRegion = true
				ev.fr.scopes[scopeIdx].regX = rx
				ev.fr.scopes[scopeIdx].regY = ry
				ev.fr.scopes[scopeIdx].regW = rw
				ev.fr.scopes[scopeIdx].regH = rh
				ev.fr.scopes[scopeIdx].regWorld = regWorld
			}
		}

		contentBase := refWorld
		if pm.maskContentUnits == unitsObjectBoundingBox {
			if !validOBB {
				return scopeIdx // degenerate objectBoundingBox -> empty mask
			}
			contentBase = refWorld.Translate(targetBBox.X, targetBBox.Y).Scale(targetBBox.W, targetBBox.H)
		}
		clipState.world = contentBase.Mult(mNode)
	}

	ev.depth++
	if ev.depth > ev.sc.doc.limits.depth {
		ev.depth--
		ev.err = ErrNestingDepth
		return scopeIdx
	}
	oldDest := ev.destItems
	oldInClip := ev.inClip
	oldAnc := ev.ancStack
	oldClipStack := ev.clipStack
	ev.ancStack = append(ev.ancStack, defElem)
	ev.clipStack = append(ev.clipStack, defElem)

	// Apply clip-path (and mask for <mask>) specified directly on the definition
	// element itself in defWorld (user space without OBB scaling), passing
	// targetBBox so any referenced OBB clip/mask resolves against the target
	// element's bounding box rather than normalized [0..1] content coords.
	defWorld := refWorld.Mult(mNode)
	effectiveParent := parentScope
	if defClipID != "" {
		if cElem, ok := sc.clips[defClipID]; ok && sc.elems[cElem].tag == "clipPath" {
			effectiveParent = ev.pushClipScope(cElem, false, defWorld, targetBBox, hasTargetBBox, effectiveParent)
		}
	}
	if isMask && defMaskID != "" && ev.err == nil {
		if mElem, ok := sc.clips[defMaskID]; ok && sc.elems[mElem].tag == "mask" {
			effectiveParent = ev.pushClipScope(mElem, true, defWorld, targetBBox, hasTargetBBox, effectiveParent)
		}
	}
	ev.fr.scopes[scopeIdx].parent = effectiveParent
	clipState.inheritedClipID = defClipID
	clipState.inheritedMaskID = defMaskID

	var ownBuf [4]drawItem
	ownItems := ownBuf[:0]
	ev.destItems = &ownItems
	ev.inClip = !isMask

	elemOpacity = max(0, min(elemOpacity, 1))
	isolateMaskOpacity := isMask && elemOpacity < 1
	var maskGrpIdx int32 = -1
	if isolateMaskOpacity {
		maskGrpIdx = int32(len(ev.fr.groups))
		ev.fr.groups = append(ev.fr.groups, groupSpec{
			opacity: elemOpacity,
			scope:   -1,
		})
		ownItems = append(ownItems, drawItem{
			elem:    defElem,
			scope:   maskGrpIdx,
			kind:    itemGroupBegin,
			visible: true,
		})
	} else if isMask {
		clipState.accOpacity = elemOpacity
	}

	if ev.err == nil {
		for _, cid := range def.children {
			ev.evalElem(cid, clipState, true)
			if ev.err != nil {
				break
			}
		}
	}

	if isolateMaskOpacity && ev.err == nil {
		if len(ownItems) == 1 {
			ownItems = ownItems[:0]
			if int(maskGrpIdx) == len(ev.fr.groups)-1 {
				ev.fr.groups = ev.fr.groups[:maskGrpIdx]
			}
		} else {
			ev.fr.groups[maskGrpIdx].endIdx = int32(len(ownItems))
			ownItems = append(ownItems, drawItem{
				elem:    defElem,
				scope:   maskGrpIdx,
				kind:    itemGroupEnd,
				visible: true,
			})
		}
	}

	ev.clipStack = oldClipStack
	ev.ancStack = oldAnc
	ev.inClip = oldInClip
	ev.destItems = oldDest
	ev.depth--

	start := len(ev.fr.clipItems)
	ev.fr.clipItems = append(ev.fr.clipItems, ownItems...)
	ev.fr.scopes[scopeIdx].itemStart = int32(start)
	ev.fr.scopes[scopeIdx].itemCount = int32(len(ownItems))
	return scopeIdx
}
