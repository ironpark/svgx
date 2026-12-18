// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"math"
	"slices"
)

// Paint specifies an SVG fill or stroke paint override.
type Paint struct {
	kind  paintKind
	color color.Color
}

type paintKind uint8

const (
	paintUnset paintKind = iota
	paintNone
	paintColor
	paintCurrentColor
	paintInherit
)

// NoPaint represents SVG "none" (disables fill or stroke).
func NoPaint() Paint { return Paint{kind: paintNone} }

// ColorPaint paints with c. A nil c is equivalent to NoPaint().
func ColorPaint(c color.Color) Paint {
	if c == nil {
		return NoPaint()
	}
	return Paint{kind: paintColor, color: c}
}

// CurrentColorPaint resolves the element's computed CSS color at draw time.
func CurrentColorPaint() Paint { return Paint{kind: paintCurrentColor} }

// InheritPaint inherits the parent element's computed paint.
func InheritPaint() Paint { return Paint{kind: paintInherit} }

// Equal reports whether p and q represent the same paint.
func (p Paint) Equal(q Paint) bool {
	if p.kind != q.kind {
		return false
	}
	if p.kind != paintColor {
		return true
	}
	return colorsEqual(p.color, q.color)
}

// Pivot specifies the origin for NodeOverride Rotate, Scale, and Skew transforms.
type Pivot struct {
	box  bool
	x, y float64
}

// PivotAt specifies a pivot point in the node's local user space, mapped into parent
// space through the node's static and animated transform.
func PivotAt(x, y float64) Pivot { return Pivot{box: false, x: x, y: y} }

// PivotBox specifies a pivot as fractions of the node's static local fill bounding box
// (e.g. PivotBox(0.5, 0.5) is the center).
func PivotBox(fx, fy float64) Pivot { return Pivot{box: true, x: fx, y: fy} }

// Equal reports whether p and q represent the same pivot.
func (p Pivot) Equal(q Pivot) bool {
	return p.box == q.box && floatEq(p.x, q.x) && floatEq(p.y, q.y)
}

// Overrides maps SVG element IDs to programmatic overrides.
type Overrides map[string]NodeOverride

func (o Overrides) hasAny() bool {
	for _, v := range o {
		if !v.IsZero() {
			return true
		}
	}
	return false
}

// Equal reports whether o and p contain the same non-zero overrides.
func (o Overrides) Equal(p Overrides) bool {
	if len(o) == 0 && len(p) == 0 {
		return true
	}
	for k, v := range o {
		if v.IsZero() {
			continue
		}
		if !v.Equal(p[k]) {
			return false
		}
	}
	for k, v := range p {
		if v.IsZero() {
			continue
		}
		if !v.Equal(o[k]) {
			return false
		}
	}
	return true
}

type overrideBits uint32

const (
	ovTranslate overrideBits = 1 << iota
	ovRotate
	ovScale
	ovSkew
	ovPivot
	ovMatrix
	ovOpacity
	ovHidden
	ovVisible
	ovFill
	ovStroke
	ovColor
	ovFillOpacity
	ovStrokeOpacity
	ovStrokeWidth
	ovDash
	ovDashOffset
	ovTrim
	ovText
)

// NodeOverride describes programmatic overrides for an SVG element (and all its <use> instances).
// The zero value leaves the element unchanged. All setters return a modified copy.
type NodeOverride struct {
	mask overrideBits

	tx, ty        float64
	rotate        float64
	sx, sy        float64
	skewX, skewY  float64
	pivot         Pivot
	matrix        Matrix
	opacity       float64
	hidden        bool
	visible       bool
	fill          Paint
	stroke        Paint
	color         color.Color
	fillOpacity   float64
	strokeOpacity float64
	strokeWidth   float64
	dash          []float64
	dashOffset    float64
	trimStart     float64
	trimEnd       float64
	trimOffset    float64
	text          string
}

// IsZero reports whether no override properties are set.
func (o NodeOverride) IsZero() bool { return o.mask == 0 }

// Translate adds a parent-space translation (dx, dy). Clears Matrix if set.
func (o NodeOverride) Translate(dx, dy float64) NodeOverride {
	o.mask = (o.mask &^ ovMatrix) | ovTranslate
	o.tx, o.ty = dx, dy
	return o
}

// Rotate sets clockwise rotation in radians around Pivot in parent user space. Clears Matrix if set.
func (o NodeOverride) Rotate(rad float64) NodeOverride {
	o.mask = (o.mask &^ ovMatrix) | ovRotate
	o.rotate = rad
	return o
}

// Scale sets non-uniform scale around Pivot in parent user space. Clears Matrix if set.
func (o NodeOverride) Scale(sx, sy float64) NodeOverride {
	o.mask = (o.mask &^ ovMatrix) | ovScale
	o.sx, o.sy = sx, sy
	return o
}

// Skew sets skew angles in radians around Pivot in parent user space. Clears Matrix if set.
func (o NodeOverride) Skew(radX, radY float64) NodeOverride {
	o.mask = (o.mask &^ ovMatrix) | ovSkew
	o.skewX, o.skewY = radX, radY
	return o
}

// Pivot sets the transform origin for Rotate, Scale, and Skew.
func (o NodeOverride) Pivot(p Pivot) NodeOverride {
	o.mask |= ovPivot
	o.pivot = p
	return o
}

// Matrix sets an explicit parent-space transform matrix, replacing Translate/Rotate/Scale/Skew.
func (o NodeOverride) Matrix(m Matrix) NodeOverride {
	o.mask = (o.mask &^ (ovTranslate | ovRotate | ovScale | ovSkew)) | ovMatrix
	o.matrix = m
	return o
}

// Opacity multiplies the node's evaluated opacity by a.
func (o NodeOverride) Opacity(a float64) NodeOverride {
	o.mask |= ovOpacity
	o.opacity = a
	return o
}

// Hidden sets display:none on the node (skips subtree, bounds, and markers).
func (o NodeOverride) Hidden(h bool) NodeOverride {
	o.mask |= ovHidden
	o.hidden = h
	return o
}

// Visible sets inherited CSS visibility on the node.
func (o NodeOverride) Visible(v bool) NodeOverride {
	o.mask |= ovVisible
	o.visible = v
	return o
}

// Fill overrides the node's fill paint (inherited by descendants without their own fill).
func (o NodeOverride) Fill(p Paint) NodeOverride {
	o.mask |= ovFill
	o.fill = p
	return o
}

// Stroke overrides the node's stroke paint.
func (o NodeOverride) Stroke(p Paint) NodeOverride {
	o.mask |= ovStroke
	o.stroke = p
	return o
}

// Color overrides CSS color (currentColor) for the node's subtree.
func (o NodeOverride) Color(c color.Color) NodeOverride {
	o.mask |= ovColor
	o.color = c
	return o
}

// FillOpacity overrides the node's fill-opacity.
func (o NodeOverride) FillOpacity(a float64) NodeOverride {
	o.mask |= ovFillOpacity
	o.fillOpacity = a
	return o
}

// StrokeOpacity overrides the node's stroke-opacity.
func (o NodeOverride) StrokeOpacity(a float64) NodeOverride {
	o.mask |= ovStrokeOpacity
	o.strokeOpacity = a
	return o
}

// StrokeWidth overrides the node's stroke-width.
func (o NodeOverride) StrokeWidth(w float64) NodeOverride {
	o.mask |= ovStrokeWidth
	o.strokeWidth = w
	return o
}

// Dash overrides stroke-dasharray (a defensive copy of d is stored). Passing no arguments clears dashing.
func (o NodeOverride) Dash(d ...float64) NodeOverride {
	o.mask |= ovDash
	if len(d) == 0 {
		o.dash = nil
	} else {
		o.dash = slices.Clone(d)
	}
	return o
}

// DashOffset overrides stroke-dashoffset.
func (o NodeOverride) DashOffset(v float64) NodeOverride {
	o.mask |= ovDashOffset
	o.dashOffset = v
	return o
}

// Trim trims the stroked geometry to the normalized arc-length window [start, end] shifted by offset.
// Passing NaN for start or end leaves Trim unset.
func (o NodeOverride) Trim(start, end, offset float64) NodeOverride {
	if math.IsNaN(start) || math.IsNaN(end) {
		o.mask &^= ovTrim
		return o
	}
	if math.IsNaN(offset) {
		offset = 0
	}
	o.mask |= ovTrim
	o.trimStart, o.trimEnd, o.trimOffset = start, end, offset
	return o
}

// Text overrides the rendered text content of a <text> element.
func (o NodeOverride) Text(s string) NodeOverride {
	o.mask |= ovText
	o.text = s
	return o
}

// Equal reports whether o and p are identical overrides.
func (o NodeOverride) Equal(p NodeOverride) bool {
	if o.mask != p.mask {
		return false
	}
	if o.mask == 0 {
		return true
	}
	if o.mask&ovTranslate != 0 && (!floatEq(o.tx, p.tx) || !floatEq(o.ty, p.ty)) {
		return false
	}
	if o.mask&ovRotate != 0 && !floatEq(o.rotate, p.rotate) {
		return false
	}
	if o.mask&ovScale != 0 && (!floatEq(o.sx, p.sx) || !floatEq(o.sy, p.sy)) {
		return false
	}
	if o.mask&ovSkew != 0 && (!floatEq(o.skewX, p.skewX) || !floatEq(o.skewY, p.skewY)) {
		return false
	}
	if o.mask&ovPivot != 0 && !o.pivot.Equal(p.pivot) {
		return false
	}
	if o.mask&ovMatrix != 0 {
		for r := range 2 {
			for c := range 3 {
				if !floatEq(o.matrix.Element(r, c), p.matrix.Element(r, c)) {
					return false
				}
			}
		}
	}
	if o.mask&ovOpacity != 0 && !floatEq(o.opacity, p.opacity) {
		return false
	}
	if o.mask&ovHidden != 0 && o.hidden != p.hidden {
		return false
	}
	if o.mask&ovVisible != 0 && o.visible != p.visible {
		return false
	}
	if o.mask&ovFill != 0 && !o.fill.Equal(p.fill) {
		return false
	}
	if o.mask&ovStroke != 0 && !o.stroke.Equal(p.stroke) {
		return false
	}
	if o.mask&ovColor != 0 && !colorsEqual(o.color, p.color) {
		return false
	}
	if o.mask&ovFillOpacity != 0 && !floatEq(o.fillOpacity, p.fillOpacity) {
		return false
	}
	if o.mask&ovStrokeOpacity != 0 && !floatEq(o.strokeOpacity, p.strokeOpacity) {
		return false
	}
	if o.mask&ovStrokeWidth != 0 && !floatEq(o.strokeWidth, p.strokeWidth) {
		return false
	}
	if o.mask&ovDash != 0 && !slices.EqualFunc(o.dash, p.dash, floatEq) {
		return false
	}
	if o.mask&ovDashOffset != 0 && !floatEq(o.dashOffset, p.dashOffset) {
		return false
	}
	if o.mask&ovTrim != 0 && (!floatEq(o.trimStart, p.trimStart) || !floatEq(o.trimEnd, p.trimEnd) || !floatEq(o.trimOffset, p.trimOffset)) {
		return false
	}
	if o.mask&ovText != 0 && o.text != p.text {
		return false
	}
	return true
}

func floatEq(a, b float64) bool {
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}

func colorsEqual(a, b color.Color) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}
