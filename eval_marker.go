// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"math"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

func (ev *evaluator) emitMarkers(e *element, path rasterx.Path, geomAnimated bool, shapeWorld rasterx.Matrix2D, lineWidth float64, markers [3]string, shapeScope int32) {
	sc := ev.sc
	var vs []vertex
	if !geomAnimated {
		vs = e.getVertices()
	} else {
		vs = vertices(path)
	}
	rootColor := ev.opts.currentColor
	if rootColor == nil {
		rootColor = color.NRGBA{0, 0, 0, 0xff}
	}

	ev.markerDepth++
	oldInMarker := ev.inMarker
	ev.inMarker = true
	defer func() {
		ev.inMarker = oldInMarker
		ev.markerDepth--
	}()

	for i, v := range vs {
		which, first := 1, false
		switch i {
		case 0:
			which, first = 0, true
		case len(vs) - 1:
			which = 2
		}
		id := markers[which]
		if id == "" {
			continue
		}
		mElem, ok := sc.markers[id]
		if !ok {
			continue
		}
		def := &sc.elems[mElem]
		sp := def.spec
		displayNone := false
		localM := rasterx.Identity
		var origin [2]svganim.OriginAxis
		hasOrigin := false
		var tbox transformBoxKind

		pm := sc.markerSpecs[mElem]
		if ev.opts.animate && sc.animSet != nil {
			if mMask := sc.animSet.AnimatedProps(mElem); mMask.Any() {
				ev.applyMarkerAnimations(mElem, mMask, &pm)
			}
		}
		if pm.w <= 0 || pm.h <= 0 || (pm.hasViewBox && (pm.viewBox[2] <= 0 || pm.viewBox[3] <= 0)) {
			continue
		}
		mWorld := pm.place(shapeWorld, v, first, lineWidth)
		mState := defaultEvalState(mWorld, rootColor, shapeScope)
		elemOpacity := 1.0
		mClipID := ""
		mMaskID := ""
		if sp != nil {
			displayNone = sp.bits&pbDisplay != 0 && sp.displayNone
			if sp.bits&pbFillRule != 0 {
				mState.style.useNonZeroWinding = sp.nonZeroFill
			}
			if sp.bits&pbClipRule != 0 {
				mState.style.nonZeroClip = sp.nonZeroClip
			}
			if sp.bits&pbOpacity != 0 {
				elemOpacity = sp.opacity
			}
			if sp.bits&(pbClipPathInherit|pbMaskInherit) != 0 {
				domClip, domMask := sc.domInheritedClipMask(mElem)
				if sp.bits&pbClipPathInherit != 0 {
					mClipID = domClip
				}
				if sp.bits&pbMaskInherit != 0 {
					mMaskID = domMask
				}
			}
			if sp.bits&pbClipPath != 0 && sp.extra != nil {
				mClipID = sp.extra.clipID
			}
			if sp.bits&pbMask != 0 && sp.extra != nil {
				mMaskID = sp.extra.maskID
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
		baseMState := mState
		if ev.opts.animate && sc.animSet != nil {
			if mask := sc.animSet.AnimatedProps(mElem); mask.Any() {
				ev.applyAnimations(mElem, def, mask, &mState, baseMState, &elemOpacity, &displayNone,
					&localM, &xformAnimated, &origin, &hasOrigin, &tbox, &dummyGeom, &dummyAnim)
			}
		}
		if !xformAnimated && sp != nil && sp.extra != nil && sp.bits&pbTransform != 0 && sp.extra.hasXformVal && sp.extra.xformHasPct {
			localM = sc.resolveTransformValue(mElem, sp.extra.xformVal, tbox)
		}
		var ov *NodeOverride
		if def.id != "" && len(ev.opts.overrides) > 0 {
			if o, ok := ev.opts.overrides[def.id]; ok && !o.IsZero() {
				ov = &o
				applyNodeOverrideState(ov, &mState, baseMState, &elemOpacity, &displayNone, true)
			}
		}
		if displayNone {
			continue
		}
		mBase := localM
		if hasOrigin && mBase != rasterx.Identity {
			ox, oy := sc.resolveOrigin(mElem, origin, tbox)
			if ox != 0 || oy != 0 {
				mBase = rasterx.Identity.Translate(ox, oy).Mult(mBase).Translate(-ox, -oy)
			}
		}
		mNode := mBase
		if ov != nil {
			mNode = applyOverrideTransform(sc, mElem, mBase, ov)
		}
		if mNode != rasterx.Identity {
			mState.world = mWorld.Mult(mNode)
		}
		mState.inheritedClipID = mClipID
		mState.inheritedMaskID = mMaskID
		elemOpacity = max(0, min(elemOpacity, 1))

		mcElem := svganim.ElemID(-1)
		if mClipID != "" {
			if cid, ok := sc.clips[mClipID]; ok && sc.elems[cid].tag == "clipPath" {
				mcElem = cid
			}
		}
		mmElem := svganim.ElemID(-1)
		if mMaskID != "" {
			if mid, ok := sc.clips[mMaskID]; ok && sc.elems[mid].tag == "mask" {
				mmElem = mid
			}
		}
		var mBBox svganim.Rect
		var hasMBBox bool
		if (mcElem >= 0 && sc.clipDefNeedsOBB(mcElem, false)) ||
			(mmElem >= 0 && sc.clipDefNeedsOBB(mmElem, true)) {
			mBBox, hasMBBox = sc.elemLocalBounds(mElem)
		}

		isolateMarker := elemOpacity < 1 || mmElem >= 0
		var mGrpIdx int32 = -1
		var mGrpBegin int
		if isolateMarker {
			gScope := mState.scope
			if mcElem >= 0 {
				gScope = ev.pushClipScope(mcElem, false, mState.world, mBBox, hasMBBox, gScope)
				if ev.err != nil {
					return
				}
			}
			if mmElem >= 0 {
				gScope = ev.pushClipScope(mmElem, true, mState.world, mBBox, hasMBBox, gScope)
				if ev.err != nil {
					return
				}
			}
			mState.accOpacity = 1.0
			mState.scope = -1
			mGrpIdx = int32(len(ev.fr.groups))
			ev.fr.groups = append(ev.fr.groups, groupSpec{
				opacity: elemOpacity,
				scope:   gScope,
			})
			mGrpBegin = len(*ev.destItems)
			*ev.destItems = append(*ev.destItems, drawItem{
				elem:    mElem,
				scope:   mGrpIdx,
				kind:    itemGroupBegin,
				visible: true,
			})
		} else {
			mState.accOpacity = elemOpacity
			if mcElem >= 0 {
				mState.scope = ev.pushClipScope(mcElem, false, mState.world, mBBox, hasMBBox, mState.scope)
				if ev.err != nil {
					return
				}
			}
		}

		ev.depth++
		if ev.depth > ev.sc.doc.limits.depth {
			ev.depth--
			ev.err = ErrNestingDepth
			return
		}
		oldAnc := ev.ancStack
		ev.ancStack = append(ev.ancStack, mElem)
		for _, cid := range def.children {
			ev.evalElem(cid, mState, true)
			if ev.err != nil {
				ev.ancStack = oldAnc
				ev.depth--
				return
			}
		}
		ev.ancStack = oldAnc
		ev.depth--
		if isolateMarker {
			ev.closeIsolatedGroup(mElem, mGrpIdx, mGrpBegin)
		}
	}
}

func (ev *evaluator) applyMarkerAnimations(mElem svganim.ElemID, mask svganim.PropMask, pm *parsedMarker) {
	sc := ev.sc
	a := sc.animSet
	t := ev.opts.timeSec
	vb := sc.doc.viewBox
	ctx := svganim.EvalCtx{
		Viewport: svganim.Rect{X: 0, Y: 0, W: vb.W, H: vb.H},
		FontSize: 16,
	}
	scaleDirty := false
	if mask.Has(svganim.PropRefX) {
		if v, ok := a.Eval(mElem, svganim.PropRefX, t, svganim.Value{Kind: svganim.ValLength, Num: pm.refX}, &ctx); ok {
			pm.refX = resolveAnimLength(v, vb.W, ctx.FontSize)
		}
	}
	if mask.Has(svganim.PropRefY) {
		if v, ok := a.Eval(mElem, svganim.PropRefY, t, svganim.Value{Kind: svganim.ValLength, Num: pm.refY}, &ctx); ok {
			pm.refY = resolveAnimLength(v, vb.H, ctx.FontSize)
		}
	}
	if mask.Has(svganim.PropMarkerWidth) {
		if v, ok := a.Eval(mElem, svganim.PropMarkerWidth, t, svganim.Value{Kind: svganim.ValLength, Num: pm.w}, &ctx); ok {
			pm.w = max(0, resolveAnimLength(v, vb.W, ctx.FontSize))
			scaleDirty = true
		}
	}
	if mask.Has(svganim.PropMarkerHeight) {
		if v, ok := a.Eval(mElem, svganim.PropMarkerHeight, t, svganim.Value{Kind: svganim.ValLength, Num: pm.h}, &ctx); ok {
			pm.h = max(0, resolveAnimLength(v, vb.H, ctx.FontSize))
			scaleDirty = true
		}
	}
	if mask.Has(svganim.PropViewBox) {
		var base svganim.Value
		if pm.hasViewBox {
			base = svganim.Value{
				Kind: svganim.ValRect,
				Rect: svganim.Rect{X: pm.viewBox[0], Y: pm.viewBox[1], W: pm.viewBox[2], H: pm.viewBox[3]},
			}
		}
		if v, ok := a.Eval(mElem, svganim.PropViewBox, t, base, &ctx); ok && v.Kind == svganim.ValRect {
			pm.viewBox = [4]float64{v.Rect.X, v.Rect.Y, max(0, v.Rect.W), max(0, v.Rect.H)}
			pm.hasViewBox = true
			scaleDirty = true
		}
	}
	if mask.Has(svganim.PropMarkerUnits) {
		kw := "strokeWidth"
		if !pm.strokeUnits {
			kw = "userSpaceOnUse"
		}
		if v, ok := a.Eval(mElem, svganim.PropMarkerUnits, t, svganim.Value{Kind: svganim.ValKeyword, Keyword: kw}, &ctx); ok && v.Kind == svganim.ValKeyword {
			pm.strokeUnits = !strings.EqualFold(v.Keyword, "userSpaceOnUse")
		}
	}
	if mask.Has(svganim.PropOrient) {
		var base svganim.Value
		switch pm.orientKind {
		case markerOrientAuto:
			base = svganim.Value{Kind: svganim.ValKeyword, Keyword: "auto"}
		case markerOrientAutoStartReverse:
			base = svganim.Value{Kind: svganim.ValKeyword, Keyword: "auto-start-reverse"}
		default:
			base = svganim.Value{Kind: svganim.ValAngle, Num: pm.angleRad * 180 / math.Pi, Unit: svganim.UnitDeg}
		}
		if v, ok := a.Eval(mElem, svganim.PropOrient, t, base, &ctx); ok {
			switch v.Kind {
			case svganim.ValKeyword:
				switch strings.ToLower(v.Keyword) {
				case "auto":
					pm.orientKind = markerOrientAuto
				case "auto-start-reverse":
					pm.orientKind = markerOrientAutoStartReverse
				}
			case svganim.ValAngle:
				pm.orientKind = markerOrientFixed
				pm.angleRad = v.AngleRad()
			}
		}
	}
	if scaleDirty {
		pm.recomputeScale()
	}
}
