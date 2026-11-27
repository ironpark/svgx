// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

func applyNodeOverrideState(o *NodeOverride, st *evalState, parent evalState, elemOpacity *float64, displayNone *bool, applyOpacity bool) {
	if o.mask&ovHidden != 0 {
		*displayNone = o.hidden
	}
	if o.mask&ovVisible != 0 {
		st.visible = o.visible
	}
	if o.mask&ovColor != 0 && o.color != nil {
		st.color = o.color
	}
	if o.mask&ovFill != 0 {
		st.style.fillerColor = applyPaintOverride(o.fill, parent.style.fillerColor)
	}
	if o.mask&ovStroke != 0 {
		st.style.linerColor = applyPaintOverride(o.stroke, parent.style.linerColor)
	}
	if applyOpacity && o.mask&ovOpacity != 0 {
		*elemOpacity = max(0, min((*elemOpacity)*o.opacity, 1))
	}
	if o.mask&ovFillOpacity != 0 {
		st.fillOpacity = max(0, min(o.fillOpacity, 1))
	}
	if o.mask&ovStrokeOpacity != 0 {
		st.strokeOpacity = max(0, min(o.strokeOpacity, 1))
	}
	if o.mask&ovStrokeWidth != 0 {
		st.style.lineWidth = o.strokeWidth
	}
	if o.mask&ovDash != 0 {
		st.style.dash = o.dash
	}
	if o.mask&ovDashOffset != 0 {
		st.style.dashOffset = o.dashOffset
	}
	if o.mask&ovTrim != 0 {
		st.trim = trimSpec{
			start:  o.trimStart,
			end:    o.trimEnd,
			offset: o.trimOffset,
			set:    true,
		}
	}
}

func applyPaintOverride(p Paint, parentPaint paint) paint {
	switch p.kind {
	case paintNone:
		return paint{}
	case paintColor:
		if p.color == nil {
			return paint{}
		}
		return paint{color: toNRGBA(p.color)}
	case paintCurrentColor:
		return paint{current: true}
	case paintInherit:
		return parentPaint
	default:
		return paint{}
	}
}

func applyOverrideTransform(sc *scene, eid svganim.ElemID, mBase rasterx.Matrix2D, ov *NodeOverride) rasterx.Matrix2D {
	if ov.mask&ovMatrix != 0 {
		return ov.matrix.toRasterx().Mult(mBase)
	}
	hasRSS := ov.mask&(ovRotate|ovSkew|ovScale) != 0
	if ov.mask&ovTranslate == 0 && !hasRSS {
		return mBase
	}
	o := rasterx.Identity
	if ov.mask&ovTranslate != 0 {
		o = o.Translate(ov.tx, ov.ty)
	}
	if hasRSS {
		var lpx, lpy float64
		if ov.mask&ovPivot != 0 {
			if ov.pivot.box {
				if box, ok := sc.elemLocalBounds(eid); ok {
					lpx = box.X + ov.pivot.x*box.W
					lpy = box.Y + ov.pivot.y*box.H
				}
			} else {
				lpx, lpy = ov.pivot.x, ov.pivot.y
			}
		}
		// Map local pivot point into parent user space through the node's static+animated transform.
		pvx, pvy := mBase.Transform(lpx, lpy)
		if pvx != 0 || pvy != 0 {
			o = o.Translate(pvx, pvy)
		}
		if ov.mask&ovRotate != 0 && ov.rotate != 0 {
			o = o.Rotate(ov.rotate)
		}
		if ov.mask&ovSkew != 0 {
			if ov.skewX != 0 {
				o = o.SkewX(ov.skewX)
			}
			if ov.skewY != 0 {
				o = o.SkewY(ov.skewY)
			}
		}
		if ov.mask&ovScale != 0 {
			o = o.Scale(ov.sx, ov.sy)
		}
		if pvx != 0 || pvy != 0 {
			o = o.Translate(-pvx, -pvy)
		}
	}
	return o.Mult(mBase)
}
