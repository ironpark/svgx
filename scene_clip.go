// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"math"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/svganim"
)

type unitKind uint8

const (
	unitsUserSpaceOnUse unitKind = iota
	unitsObjectBoundingBox
)

type maskLength struct {
	val   float64
	isPct bool
}

type parsedClipPath struct {
	units unitKind
}

type parsedMask struct {
	maskUnits        unitKind
	maskContentUnits unitKind
	x, y, w, h       maskLength
	hasExplicitRect  bool
}

func parseClipPathAttrs(attrs []xml.Attr) parsedClipPath {
	pc := parsedClipPath{units: unitsUserSpaceOnUse}
	for _, a := range attrs {
		if a.Name.Local == "clipPathUnits" {
			if strings.TrimSpace(a.Value) == "objectBoundingBox" {
				pc.units = unitsObjectBoundingBox
			}
		}
	}
	return pc
}

func parseMaskLength(raw string) (maskLength, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return maskLength{}, false
	}
	if before, ok := strings.CutSuffix(s, "%"); ok {
		f, err := parseFloat(strings.TrimSpace(before), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return maskLength{}, false
		}
		return maskLength{val: f, isPct: true}, true
	}
	ls := strings.ToLower(s)
	if strings.HasSuffix(ls, "rem") {
		f, err := parseFloat(strings.TrimSpace(s[:len(s)-3]), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return maskLength{}, false
		}
		return maskLength{val: f * 16}, true
	}
	if strings.HasSuffix(ls, "em") {
		f, err := parseFloat(strings.TrimSpace(s[:len(s)-2]), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return maskLength{}, false
		}
		return maskLength{val: f * 16}, true
	}
	f, err := parseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return maskLength{}, false
	}
	return maskLength{val: f}, true
}

func parseMaskAttrs(attrs []xml.Attr) parsedMask {
	// SVG 1.1 §14.4 defaults: maskUnits="objectBoundingBox",
	// maskContentUnits="userSpaceOnUse", x="-10%", y="-10%", width="120%", height="120%".
	pm := parsedMask{
		maskUnits:        unitsObjectBoundingBox,
		maskContentUnits: unitsUserSpaceOnUse,
		x:                maskLength{val: -10, isPct: true},
		y:                maskLength{val: -10, isPct: true},
		w:                maskLength{val: 120, isPct: true},
		h:                maskLength{val: 120, isPct: true},
	}
	for _, a := range attrs {
		switch a.Name.Local {
		case "maskUnits":
			switch strings.TrimSpace(a.Value) {
			case "userSpaceOnUse":
				pm.maskUnits = unitsUserSpaceOnUse
			case "objectBoundingBox":
				pm.maskUnits = unitsObjectBoundingBox
			}
		case "maskContentUnits":
			switch strings.TrimSpace(a.Value) {
			case "objectBoundingBox":
				pm.maskContentUnits = unitsObjectBoundingBox
			case "userSpaceOnUse":
				pm.maskContentUnits = unitsUserSpaceOnUse
			}
		case "x":
			if ml, ok := parseMaskLength(a.Value); ok {
				pm.x = ml
				pm.hasExplicitRect = true
			}
		case "y":
			if ml, ok := parseMaskLength(a.Value); ok {
				pm.y = ml
				pm.hasExplicitRect = true
			}
		case "width":
			if ml, ok := parseMaskLength(a.Value); ok {
				pm.w = ml
				pm.hasExplicitRect = true
			}
		case "height":
			if ml, ok := parseMaskLength(a.Value); ok {
				pm.h = ml
				pm.hasExplicitRect = true
			}
		}
	}
	return pm
}

func (ml maskLength) resolveOBB() float64 {
	if ml.isPct {
		return ml.val / 100
	}
	return ml.val
}

func (ml maskLength) resolveUser(axisLen float64) float64 {
	if ml.isPct {
		return (ml.val / 100) * axisLen
	}
	return ml.val
}

// domInheritedClipMask resolves the computed clip-path and mask IDs of eid's
// direct DOM parent (walking up only while parents specify "inherit").
func (sc *scene) domInheritedClipMask(eid svganim.ElemID) (clipID, maskID string) {
	if eid < 0 || int(eid) >= len(sc.elems) {
		return "", ""
	}
	parent := sc.elems[eid].parent
	// Resolve clip-path along the DOM parent chain while "inherit" is set.
	for cur, steps := parent, 0; cur >= 0 && int(cur) < len(sc.elems) && steps <= sc.doc.limits.depth; steps++ {
		sp := sc.elems[cur].spec
		if sp == nil {
			break
		}
		if sp.bits&pbClipPathInherit != 0 {
			cur = sc.elems[cur].parent
			continue
		}
		if sp.bits&pbClipPath != 0 && sp.extra != nil {
			clipID = sp.extra.clipID
		}
		break
	}
	// Resolve mask along the DOM parent chain while "inherit" is set.
	for cur, steps := parent, 0; cur >= 0 && int(cur) < len(sc.elems) && steps <= sc.doc.limits.depth; steps++ {
		sp := sc.elems[cur].spec
		if sp == nil {
			break
		}
		if sp.bits&pbMaskInherit != 0 {
			cur = sc.elems[cur].parent
			continue
		}
		if sp.bits&pbMask != 0 && sp.extra != nil {
			maskID = sp.extra.maskID
		}
		break
	}
	return clipID, maskID
}

// clipDefNeedsOBB reports whether defElem or any clip-path/mask directly
// attached to defElem (transitively) depends on objectBoundingBox units.
func (sc *scene) clipDefNeedsOBB(defElem svganim.ElemID, isMask bool) bool {
	var seenBuf [16]svganim.ElemID
	seen := seenBuf[:0]
	var check func(id svganim.ElemID, mask bool, depth int) bool
	check = func(id svganim.ElemID, mask bool, depth int) bool {
		if id < 0 || int(id) >= len(sc.elems) || depth > sc.doc.limits.depth {
			return false
		}
		if slices.Contains(seen, id) {
			return false
		}
		seen = append(seen, id)
		if mask {
			pm := sc.maskSpecs[id]
			if pm.maskUnits == unitsObjectBoundingBox || pm.maskContentUnits == unitsObjectBoundingBox {
				return true
			}
		} else {
			if sc.clipSpecs[id].units == unitsObjectBoundingBox {
				return true
			}
		}
		sp := sc.elems[id].spec
		if sp == nil {
			return false
		}
		var defClipID, defMaskID string
		if sp.bits&(pbClipPathInherit|pbMaskInherit) != 0 {
			domClip, domMask := sc.domInheritedClipMask(id)
			if sp.bits&pbClipPathInherit != 0 {
				defClipID = domClip
			}
			if sp.bits&pbMaskInherit != 0 {
				defMaskID = domMask
			}
		}
		if sp.bits&pbClipPath != 0 && sp.extra != nil {
			defClipID = sp.extra.clipID
		}
		if sp.bits&pbMask != 0 && sp.extra != nil {
			defMaskID = sp.extra.maskID
		}
		if defClipID != "" {
			if cElem, ok := sc.clips[defClipID]; ok && sc.elems[cElem].tag == "clipPath" {
				if check(cElem, false, depth+1) {
					return true
				}
			}
		}
		if mask && defMaskID != "" {
			if mElem, ok := sc.clips[defMaskID]; ok && sc.elems[mElem].tag == "mask" {
				if check(mElem, true, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return check(defElem, isMask, 0)
}
