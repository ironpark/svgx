// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/trig"
)

// A shape that names markers, as a diagram's edges name the arrowheads
// they end in, has each marker's shapes drawn after it at the vertex it is
// for: turned as the shape runs there (or as the marker's orient says),
// sized by the shape's stroke and the marker's view box, with its refX and
// refY on the vertex. Its shapes take their style from the marker's
// ancestors, not from the shape.

// markerShapes are the elements markers may be put on.
var markerShapes = map[string]bool{"path": true, "line": true, "polyline": true, "polygon": true}

type markerOrientKind uint8

const (
	markerOrientFixed markerOrientKind = iota
	markerOrientAuto
	markerOrientAutoStartReverse
)

// parsedMarker caches the parsed geometric attributes of a <marker> element
// so placement at each vertex only performs matrix math.
type parsedMarker struct {
	refX, refY  float64
	w, h        float64
	viewBox     Rect
	hasViewBox  bool
	aspect      preserveAspectRatio
	sx, sy      float64
	tx, ty      float64
	strokeUnits bool
	orientKind  markerOrientKind
	angleRad    float64
}

func (pm *parsedMarker) recomputeScale() {
	if pm.hasViewBox && pm.viewBox.W > 0 && pm.viewBox.H > 0 {
		if sx, sy, tx, ty, ok := pm.aspect.params(pm.viewBox, pm.w, pm.h); ok {
			pm.sx, pm.sy, pm.tx, pm.ty = sx, sy, tx, ty
			return
		}
	}
	pm.sx, pm.sy, pm.tx, pm.ty = 1.0, 1.0, 0.0, 0.0
}

// markerLength reads a length of a marker's; refX and refY may be keywords.
func markerLength(s string) (float64, error) {
	return parseLength(s, lengthCtx{em: 16}, axisX)
}

func parseMarkerAttrs(attrs []xml.Attr) parsedMarker {
	refXs, refYs, w, h := "", "", 3.0, 3.0
	orient, strokeUnits := "0", true
	var box [4]float64
	boxN := 0
	var aspect preserveAspectRatio
	for _, a := range attrs {
		switch a.Name.Local {
		case "refX":
			refXs = a.Value
		case "refY":
			refYs = a.Value
		case "markerWidth":
			w, _ = markerLength(a.Value)
		case "markerHeight":
			h, _ = markerLength(a.Value)
		case "orient":
			orient = strings.TrimSpace(a.Value)
		case "markerUnits":
			strokeUnits = a.Value != "userSpaceOnUse"
		case "preserveAspectRatio":
			if par, ok := parsePreserveAspectRatio(a.Value); ok {
				aspect = par
			}
		case "viewBox":
			boxN = 0
			for _, f := range splitOnCommaOrSpace(a.Value) {
				if n, err := strconv.ParseFloat(f, 64); err == nil {
					if boxN < 4 {
						box[boxN] = n
					}
					boxN++
				}
			}
		}
	}
	pm := parsedMarker{
		w:           w,
		h:           h,
		viewBox:     Rect{X: box[0], Y: box[1], W: box[2], H: box[3]},
		hasViewBox:  boxN == 4,
		aspect:      aspect,
		strokeUnits: strokeUnits,
	}
	pm.recomputeScale()
	b := pm.box()
	pm.refX, pm.refY = symbolRef(refXs, b.X, b.W), symbolRef(refYs, b.Y, b.H)
	switch orient {
	case "auto":
		pm.orientKind = markerOrientAuto
	case "auto-start-reverse":
		pm.orientKind = markerOrientAutoStartReverse
	default:
		pm.orientKind = markerOrientFixed
		if rad, err := parseAngleRad(orient); err == nil {
			pm.angleRad = rad
		}
	}
	return pm
}

func (pm *parsedMarker) place(shapeWorld rasterx.Matrix2D, v vertex, first bool, lineWidth float64) rasterx.Matrix2D {
	sx, sy := pm.sx, pm.sy
	if pm.strokeUnits {
		sx *= lineWidth
		sy *= lineWidth
	}
	var angle float64
	switch pm.orientKind {
	case markerOrientAuto:
		angle = v.angle
	case markerOrientAutoStartReverse:
		angle = v.angle
		if first {
			angle += math.Pi
		}
	default:
		angle = pm.angleRad
	}
	return shapeWorld.Translate(v.x, v.y).Rotate(angle).Scale(sx, sy).Translate(-pm.refX, -pm.refY)
}

// box is the marker's viewport, in the user space of its content.
func (pm *parsedMarker) box() Rect {
	b := Rect{W: pm.w, H: pm.h}
	if pm.hasViewBox && pm.sx > 0 && pm.sy > 0 {
		b = Rect{X: pm.viewBox.X - pm.tx/pm.sx, Y: pm.viewBox.Y - pm.ty/pm.sy, W: pm.w / pm.sx, H: pm.h / pm.sy}
	}
	return b
}

// overflows reports whether e shows what is outside its viewport.
func (e *element) overflows() bool {
	return e.spec != nil && e.spec.bits&pbOverflow != 0 && e.spec.extra.overflowVisible
}

// vertex is where a marker goes, and the way the shape runs there, in
// radians.
type vertex struct{ x, y, angle float64 }

// vertices are a path's vertices, in order, each turned as the path runs
// through it: halfway between the segments either side of an inner one. A
// curve runs toward and away from its control points.
func vertices(p rasterx.Path) []vertex {
	var vs []vertex
	var cur, start [2]float64
	var lastOut float64
	pt := func(i int) [2]float64 { return [2]float64{float64(p[i]) / 64, float64(p[i+1]) / 64} }
	dir := func(a, b [2]float64) float64 { return trig.Atan2(b[1]-a[1], b[0]-a[0]) }
	// seg is a segment from cur to to, leaving toward in and arriving from
	// out: a line's are its ends.
	seg := func(in, out, to [2]float64) {
		din, dout := dir(cur, in), dir(out, to)
		if in == cur {
			din = dir(cur, to)
		}
		if out == to {
			dout = dir(cur, to)
		}
		if n := len(vs); n > 0 && vs[n-1].x == cur[0] && vs[n-1].y == cur[1] {
			if n > 1 {
				d := math.Mod(din-lastOut+3*math.Pi, 2*math.Pi) - math.Pi
				vs[n-1].angle = lastOut + float64(d/2) // not fused, as on arm64
			} else {
				vs[n-1].angle = din
			}
		} else {
			vs = append(vs, vertex{cur[0], cur[1], din})
		}
		vs = append(vs, vertex{to[0], to[1], dout})
		lastOut = dout
		cur = to
	}
	for i := 0; i < len(p); {
		switch rasterx.PathCommand(p[i]) {
		case rasterx.PathMoveTo:
			cur = pt(i + 1)
			start = cur
			i += 3
		case rasterx.PathLineTo:
			to := pt(i + 1)
			seg(to, cur, to)
			i += 3
		case rasterx.PathQuadTo:
			ctl, to := pt(i+1), pt(i+3)
			seg(ctl, ctl, to)
			i += 5
		case rasterx.PathCubicTo:
			c1, c2, to := pt(i+1), pt(i+3), pt(i+5)
			seg(c1, c2, to)
			i += 7
		case rasterx.PathClose:
			if cur != start {
				seg(start, cur, start)
			}
			i++
		default:
			return vs
		}
	}
	return vs
}
