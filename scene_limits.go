// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type limitClipKey struct {
	defElem svganim.ElemID
	isMask  bool
	world   rasterx.Matrix2D
	bbox    svganim.Rect
	hasBBox bool
}

// validateLimits checks that the static scene does not exceed the document's nesting
// or expansion limit (including forward <use> references, nested clips/masks, and markers).
func (sc *scene) validateLimits() error {
	if sc == nil || len(sc.roots) == 0 {
		return nil
	}
	var ancStack []svganim.ElemID
	var clipStack []svganim.ElemID
	var patStack []svganim.ElemID
	var seenClips map[limitClipKey]struct{}
	var seenPats map[svganim.ElemID]struct{}
	expanded := 0
	markerDepth := 0
	inClip := false

	var walk func(eid svganim.ElemID, world rasterx.Matrix2D, markers [3]string, inhClip, inhMask string, forceRender bool, depth int) error

	var walkClipDef func(defElem svganim.ElemID, isMask bool, refWorld rasterx.Matrix2D, targetElem svganim.ElemID, depth int) error
	walkClipDef = func(defElem svganim.ElemID, isMask bool, refWorld rasterx.Matrix2D, targetElem svganim.ElemID, depth int) error {
		if slices.Contains(clipStack, defElem) {
			return nil // cyclic clip/mask reference
		}
		var keyBBox svganim.Rect
		var keyHasBBox bool
		if sc.clipDefNeedsOBB(defElem, isMask) && targetElem >= 0 {
			keyBBox, keyHasBBox = sc.elemLocalBounds(targetElem)
		}
		key := limitClipKey{defElem: defElem, isMask: isMask, world: refWorld, bbox: keyBBox, hasBBox: keyHasBBox}
		if _, seen := seenClips[key]; seen {
			return nil
		}
		if seenClips == nil {
			seenClips = make(map[limitClipKey]struct{}, 4)
		}
		seenClips[key] = struct{}{}

		if depth+1 > sc.doc.limits.depth {
			return ErrNestingDepth
		}
		expanded++
		if expanded > sc.doc.limits.expanded {
			return ErrExpansionLimit
		}

		def := &sc.elems[defElem]
		if def.isDisplayNone() {
			return nil
		}
		defXform := rasterx.Identity
		if sp := def.spec; sp != nil && sp.extra != nil && sp.bits&pbTransform != 0 && !sp.extra.xformHasPct && sp.extra.xform != rasterx.Identity {
			defXform = sp.extra.xform
		}
		defWorld := refWorld.Mult(defXform)
		clipWorld := refWorld
		if !isMask && sc.clipSpecs[defElem].units == unitsObjectBoundingBox {
			if !keyHasBBox || keyBBox.W <= 0 || keyBBox.H <= 0 {
				return nil
			}
			clipWorld = clipWorld.Translate(keyBBox.X, keyBBox.Y).Scale(keyBBox.W, keyBBox.H)
		} else if isMask && sc.maskSpecs[defElem].maskContentUnits == unitsObjectBoundingBox {
			if !keyHasBBox || keyBBox.W <= 0 || keyBBox.H <= 0 {
				return nil
			}
			clipWorld = clipWorld.Translate(keyBBox.X, keyBBox.Y).Scale(keyBBox.W, keyBBox.H)
		}
		clipWorld = clipWorld.Mult(defXform)

		// Resolve clip-path / mask on the <clipPath> or <mask> definition itself.
		domClip, domMask := sc.domInheritedClipMask(defElem)
		defClipID := ""
		defMaskID := ""
		if sp := def.spec; sp != nil {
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
		}

		clipStack = append(clipStack, defElem)
		ancStack = append(ancStack, defElem)
		oldInClip := inClip
		defer func() {
			inClip = oldInClip
			ancStack = ancStack[:len(ancStack)-1]
			clipStack = clipStack[:len(clipStack)-1]
		}()

		if defClipID != "" {
			if cElem, ok := sc.clips[defClipID]; ok && sc.elems[cElem].tag == "clipPath" {
				if err := walkClipDef(cElem, false, defWorld, targetElem, depth+1); err != nil {
					return err
				}
			}
		}
		if isMask && defMaskID != "" {
			if mElem, ok := sc.clips[defMaskID]; ok && sc.elems[mElem].tag == "mask" {
				if err := walkClipDef(mElem, true, defWorld, targetElem, depth+1); err != nil {
					return err
				}
			}
		}

		inClip = !isMask
		for _, cid := range def.children {
			if err := walk(cid, clipWorld, [3]string{}, defClipID, defMaskID, true, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	useTarget := svganim.ElemID(-1)
	walk = func(eid svganim.ElemID, world rasterx.Matrix2D, markers [3]string, inhClip, inhMask string, forceRender bool, depth int) error {
		if eid < 0 || int(eid) >= len(sc.elems) {
			return nil
		}
		e := &sc.elems[eid]
		if !forceRender {
			if e.kind != kindRendered {
				return nil
			}
		} else {
			if e.kind == kindGradient || e.kind == kindNonRendered ||
				e.tag == "defs" || e.tag == "clipPath" || e.tag == "mask" || e.tag == "marker" || e.tag == "pattern" || e.tag == "symbol" && eid != useTarget {
				return nil
			}
		}
		depth++
		if depth > sc.doc.limits.depth {
			return ErrNestingDepth
		}
		if e.isDisplayNone() {
			return nil
		}
		if forceRender {
			expanded++
			if expanded > sc.doc.limits.expanded {
				return ErrExpansionLimit
			}
		}

		ancStack = append(ancStack, eid)
		defer func() { ancStack = ancStack[:len(ancStack)-1] }()

		clipID := ""
		maskID := ""
		if sp := e.spec; sp != nil {
			if sp.bits&pbClipPathInherit != 0 {
				clipID = inhClip
			} else if sp.bits&pbClipPath != 0 && sp.extra != nil {
				clipID = sp.extra.clipID
			}
			if sp.bits&pbMaskInherit != 0 {
				maskID = inhMask
			} else if sp.bits&pbMask != 0 && sp.extra != nil {
				maskID = sp.extra.maskID
			}
			if ex := sp.extra; ex != nil {
				if sp.bits&pbMarkerStart != 0 {
					markers[0] = ex.markers[0]
				}
				if sp.bits&pbMarkerMid != 0 {
					markers[1] = ex.markers[1]
				}
				if sp.bits&pbMarkerEnd != 0 {
					markers[2] = ex.markers[2]
				}
				if sp.bits&pbTransform != 0 && !ex.xformHasPct && ex.xform != rasterx.Identity {
					world = world.Mult(ex.xform)
				}
			}
		}

		if clipID != "" {
			if cElem, ok := sc.clips[clipID]; ok && sc.elems[cElem].tag == "clipPath" {
				if err := walkClipDef(cElem, false, world, eid, depth); err != nil {
					return err
				}
			}
		}
		if !inClip && maskID != "" {
			if mElem, ok := sc.clips[maskID]; ok && sc.elems[mElem].tag == "mask" {
				if err := walkClipDef(mElem, true, world, eid, depth); err != nil {
					return err
				}
			}
		}
		if !inClip && e.spec != nil && e.spec.extra != nil {
			for _, pid := range [2]string{e.spec.extra.fillPatID, e.spec.extra.strokePatID} {
				if pid == "" {
					continue
				}
				pElem, ok := sc.patterns[pid]
				if !ok || slices.Contains(patStack, pElem) {
					continue
				}
				if _, seen := seenPats[pElem]; seen {
					continue
				}
				if seenPats == nil {
					seenPats = make(map[svganim.ElemID]struct{}, 4)
				}
				seenPats[pElem] = struct{}{}
				expanded++
				if expanded > sc.doc.limits.expanded {
					return ErrExpansionLimit
				}
				_, pChildren := sc.resolvePatternSpec(pElem)
				patStack = append(patStack, pElem)
				for _, cid := range pChildren {
					if err := walk(cid, rasterx.Identity, [3]string{}, "", "", true, depth); err != nil {
						patStack = patStack[:len(patStack)-1]
						return err
					}
				}
				patStack = patStack[:len(patStack)-1]
			}
		}

		if e.geom != nil && e.geom.kind == geomUse {
			if !strings.HasPrefix(e.geom.href, "#") {
				return nil
			}
			targets := sc.byID[e.geom.href[1:]]
			if len(targets) == 0 {
				return nil
			}
			target := targets[0]
			if slices.Contains(ancStack, target) {
				return nil
			}
			useWorld := world
			if e.geom.x != 0 || e.geom.y != 0 {
				useWorld = world.Translate(e.geom.x, e.geom.y)
			}
			useTarget = target // a <symbol> is drawn as one, and nowhere else
			return walk(target, useWorld, markers, clipID, maskID, true, depth)
		}

		if e.geom != nil && e.geom.kind != geomNone && len(e.path) > 0 {
			if !inClip && markers != [3]string{} && markerShapes[e.tag] && markerDepth < 4 {
				vs := e.getVertices()
				markerDepth++
				for i := range vs {
					which := 1
					if i == 0 {
						which = 0
					} else if i == len(vs)-1 {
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
					if depth+1 > sc.doc.limits.depth {
						return ErrNestingDepth
					}
					ancStack = append(ancStack, mElem)
					mDef := &sc.elems[mElem]
					mClipID, mMaskID := "", ""
					if msp := mDef.spec; msp != nil {
						if msp.bits&(pbClipPathInherit|pbMaskInherit) != 0 {
							domClip, domMask := sc.domInheritedClipMask(mElem)
							if msp.bits&pbClipPathInherit != 0 {
								mClipID = domClip
							}
							if msp.bits&pbMaskInherit != 0 {
								mMaskID = domMask
							}
						}
						if msp.bits&pbClipPath != 0 && msp.extra != nil {
							mClipID = msp.extra.clipID
						}
						if msp.bits&pbMask != 0 && msp.extra != nil {
							mMaskID = msp.extra.maskID
						}
					}
					if mClipID != "" {
						if cElem, ok := sc.clips[mClipID]; ok && sc.elems[cElem].tag == "clipPath" {
							if err := walkClipDef(cElem, false, world, mElem, depth+1); err != nil {
								return err
							}
						}
					}
					if mMaskID != "" {
						if mkElem, ok := sc.clips[mMaskID]; ok && sc.elems[mkElem].tag == "mask" {
							if err := walkClipDef(mkElem, true, world, mElem, depth+1); err != nil {
								return err
							}
						}
					}
					for _, cid := range mDef.children {
						if err := walk(cid, world, [3]string{}, mClipID, mMaskID, true, depth+1); err != nil {
							return err
						}
					}
					ancStack = ancStack[:len(ancStack)-1]
				}
				markerDepth--
			}
		}

		for _, cid := range e.children {
			if err := walk(cid, world, markers, clipID, maskID, forceRender, depth); err != nil {
				return err
			}
		}
		return nil
	}

	for _, rid := range sc.roots {
		if err := walk(rid, rasterx.Identity, [3]string{}, "", "", false, 0); err != nil {
			return err
		}
	}
	return nil
}
