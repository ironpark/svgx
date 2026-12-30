// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"math"
	"slices"
	"strings"

	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
)

type geomKind uint8

const (
	geomNone geomKind = iota
	geomRect
	geomCircle
	geomEllipse
	geomLine
	geomPolyline
	geomPolygon
	geomPath
	geomUse
	geomImage
)

// geometry stores the parsed shape parameters for an element so that its path
// can be compiled once statically and rebuilt at draw time when geometry
// attributes are animated.
type geometry struct {
	kind geomKind

	// Rect: x, y, w, h, rx, ry, setRx, setRy
	// Circle/Ellipse: cx, cy, rx, ry (for circle, r is stored in rx and ry)
	// Line: x1, y1, x2, y2
	// Use: x, y, href
	x, y, w, h   float64
	rx, ry       float64
	setRx, setRy bool

	points []float64
	d      string
	href   string
	img    *imageData // of an image, whose setRx and setRy say if it has a size
	aspect preserveAspectRatio
	// scale is what d is times, where it is not once.
	scale float64
	bad   bool // parse error on static geometry: the shape is skipped
}

func buildRect(dst *rasterx.Path, x, y, w, h, rx, ry float64, setRx, setRy bool) {
	if w <= 0 || h <= 0 {
		return
	}
	if rx < 0 {
		rx = 0
	}
	if ry < 0 {
		ry = 0
	}
	// One radius given is both, as the specification has it.
	if setRx && !setRy {
		ry = rx
	} else if setRy && !setRx {
		rx = ry
	}
	rasterx.AddRoundRect(x, y, w+x, h+y, rx, ry, 0, rasterx.RoundGap, dst)
}

func buildEllipse(dst *rasterx.Path, cx, cy, rx, ry float64) {
	if rx <= 0 || ry <= 0 {
		return
	}
	px, py := cx+rx, cy
	dst.Start(fixed.Point26_6{
		X: fixed.Int26_6(px * 64),
		Y: fixed.Int26_6(py * 64),
	})
	// Clockwise, from the right, as SVG has it: dashes and trims follow it.
	half := [7]float64{rx, ry, 0, 0, 1, cx - rx, cy}
	rasterx.AddArc(half[:], cx, cy, px, py, dst)
	half[5] = px
	rasterx.AddArc(half[:], cx, cy, cx-rx, cy, dst)
	dst.Stop(true)
}

func buildLine(dst *rasterx.Path, x1, y1, x2, y2 float64) {
	dst.Start(fixed.Point26_6{
		X: fixed.Int26_6(x1 * 64),
		Y: fixed.Int26_6(y1 * 64),
	})
	dst.Line(fixed.Point26_6{
		X: fixed.Int26_6(x2 * 64),
		Y: fixed.Int26_6(y2 * 64),
	})
}

func buildPoly(dst *rasterx.Path, pts []float64, closed bool) {
	if len(pts) >= 4 {
		dst.Start(fixed.Point26_6{
			X: fixed.Int26_6(pts[0] * 64),
			Y: fixed.Int26_6(pts[1] * 64),
		})
		for i := 2; i < len(pts)-1; i += 2 {
			dst.Line(fixed.Point26_6{
				X: fixed.Int26_6(pts[i] * 64),
				Y: fixed.Int26_6(pts[i+1] * 64),
			})
		}
		if closed {
			dst.Stop(true)
		}
	}
}

func buildPathString(dst *rasterx.Path, d string, scale float64) error {
	pc := pathParser{scale: scale}
	err := pc.compilePath(d)
	if len(pc.Path) > 0 {
		*dst = append(*dst, pc.Path...)
	}
	return err
}

// scaled is g k times as big.
func (g geometry) scaled(k float64) *geometry {
	g.x, g.y, g.w, g.h = g.x*k, g.y*k, g.w*k, g.h*k
	g.rx, g.ry = g.rx*k, g.ry*k
	g.scale = k
	pts := make([]float64, len(g.points))
	for i, v := range g.points {
		pts[i] = v * k
	}
	g.points = pts
	return &g
}

func (g *geometry) buildInto(dst *rasterx.Path) {
	if g.bad {
		return
	}
	switch g.kind {
	case geomRect:
		buildRect(dst, g.x, g.y, g.w, g.h, g.rx, g.ry, g.setRx, g.setRy)
	case geomCircle, geomEllipse:
		buildEllipse(dst, g.x, g.y, g.rx, g.ry)
	case geomLine:
		buildLine(dst, g.x, g.y, g.w, g.h)
	case geomPolyline:
		buildPoly(dst, g.points, false)
	case geomPolygon:
		buildPoly(dst, g.points, true)
	case geomImage:
		if g.img != nil {
			if box, _, ok := g.img.place(g.imageBox(), g.aspect); ok {
				buildRect(dst, box.X, box.Y, box.W, box.H, 0, 0, false, false)
			}
		}
	case geomPath:
		_ = buildPathString(dst, g.d, g.scale)
	}
}

// geomAttrs are the attributes a shape is made from, all but href also
// properties of CSS for the shapes that have them.
var geomAttrs = map[string]bool{
	"x": true, "y": true, "width": true, "height": true,
	"cx": true, "cy": true, "r": true, "rx": true, "ry": true, "d": true,
}

// geomNeedsContext reports whether one of a shape's lengths depends on where
// the shape stands: on its viewport or its font.
func geomNeedsContext(attrs []xml.Attr) bool {
	for _, a := range attrs {
		switch a.Name.Local {
		case "x", "y", "width", "height", "cx", "cy", "r", "rx", "ry", "x1", "y1", "x2", "y2":
			if isRelativeLength(a.Value) {
				return true
			}
		}
	}
	return false
}

// parseGeometry reads the shape tag and attrs describe, its relative lengths
// measured by lc, and compiles its path.
func parseGeometry(tag string, attrs []xml.Attr, lc lengthCtx) (geometry, rasterx.Path) {
	return parseGeometryInto(tag, attrs, lc, nil)
}

func parseGeometryInto(tag string, attrs []xml.Attr, lc lengthCtx, pathSlab *rasterx.Path) (geometry, rasterx.Path) {
	var g geometry
	var err error
	switch tag {
	case "rect":
		g.kind = geomRect
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "x":
				g.x, err = parseLength(attr.Value, lc, axisX)
			case "y":
				g.y, err = parseLength(attr.Value, lc, axisY)
			case "width":
				g.w, err = parseLength(attr.Value, lc, axisX)
			case "height":
				g.h, err = parseLength(attr.Value, lc, axisY)
			case "rx":
				g.rx, g.setRx, err = parseRadius(attr.Value, lc, axisX)
			case "ry":
				g.ry, g.setRy, err = parseRadius(attr.Value, lc, axisY)
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
	case "circle", "ellipse":
		if tag == "circle" {
			g.kind = geomCircle
		} else {
			g.kind = geomEllipse
		}
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "cx":
				g.x, err = parseLength(attr.Value, lc, axisX)
			case "cy":
				g.y, err = parseLength(attr.Value, lc, axisY)
			case "r":
				if tag == "circle" {
					g.rx, err = parseLength(attr.Value, lc, axisDiag)
					g.ry = g.rx
				}
			case "rx":
				if tag == "ellipse" {
					g.rx, g.setRx, err = parseRadius(attr.Value, lc, axisX)
				}
			case "ry":
				if tag == "ellipse" {
					g.ry, g.setRy, err = parseRadius(attr.Value, lc, axisY)
				}
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
		if tag == "ellipse" {
			g.autoRadii()
		}
	case "image":
		g.kind = geomImage
		g.aspect = imageAspect(attrs)
		for _, attr := range attrs {
			auto := strings.EqualFold(strings.TrimSpace(attr.Value), "auto")
			switch attr.Name.Local {
			case "x":
				g.x, err = parseLength(attr.Value, lc, axisX)
			case "y":
				g.y, err = parseLength(attr.Value, lc, axisY)
			case "width":
				if g.setRx = !auto; g.setRx {
					g.w, err = parseLength(attr.Value, lc, axisX)
				}
			case "height":
				if g.setRy = !auto; g.setRy {
					g.h, err = parseLength(attr.Value, lc, axisY)
				}
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
		return g, nil // its path waits for its picture
	case "line":
		g.kind = geomLine
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "x1":
				g.x, err = parseLength(attr.Value, lc, axisX)
			case "y1":
				g.y, err = parseLength(attr.Value, lc, axisY)
			case "x2":
				g.w, err = parseLength(attr.Value, lc, axisX)
			case "y2":
				g.h, err = parseLength(attr.Value, lc, axisY)
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
	case "polyline", "polygon":
		if tag == "polyline" {
			g.kind = geomPolyline
		} else {
			g.kind = geomPolygon
		}
		var pc pathParser
		for _, attr := range attrs {
			if attr.Name.Local == "points" {
				err = pc.readPoints(attr.Value)
				// What was read before an error is drawn, and so is what
				// comes before a coordinate without its pair.
				pc.points = pc.points[:len(pc.points)&^1]
				err = nil
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
		if len(pc.points) > 0 {
			g.points = slices.Clone(pc.points)
		}
	case "path":
		g.kind = geomPath
		var p rasterx.Path
		for _, attr := range attrs {
			if attr.Name.Local == "d" {
				g.d = attr.Value
				p = nil
				var pc pathParser
				err = pc.compilePath(attr.Value)
				if len(pc.Path) > 0 {
					p = append(p, pc.Path...)
				}
				if err != nil {
					// A path that stops being readable keeps whatever partial
					// path was accumulated before the error.
					return g, p
				}
			}
		}
		return g, p
	case "use":
		g.kind = geomUse
		hasUnprefixedHref := false
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "href":
				if attr.Name.Space == "" {
					g.href = attr.Value
					hasUnprefixedHref = true
				} else if !hasUnprefixedHref {
					g.href = attr.Value
				}
			case "x":
				g.x, err = parseLength(attr.Value, lc, axisX)
			case "y":
				g.y, err = parseLength(attr.Value, lc, axisY)
			}
			if err != nil {
				g.bad = true
				return g, nil
			}
		}
		return g, nil
	default:
		return g, nil
	}

	var initCap int
	switch g.kind {
	case geomRect:
		if g.setRx || g.setRy {
			initCap = 41
		} else {
			initCap = 13
		}
	case geomLine:
		initCap = 6
	case geomCircle, geomEllipse:
		initCap = 32
	case geomPolyline, geomPolygon:
		if n := len(g.points); n >= 4 {
			initCap = (n/2)*3 + 1
		}
	}
	if pathSlab != nil {
		s := *pathSlab
		if cap(s)-len(s) < initCap {
			s = make(rasterx.Path, 0, max(initCap, 1024))
		}
		start := len(s)
		g.buildInto(&s)
		*pathSlab = s
		if len(s) == start {
			return g, nil
		}
		return g, s[start:len(s):len(s)]
	}
	p := make(rasterx.Path, 0, initCap)
	g.buildInto(&p)
	return g, p
}

// parseRadius reads a corner or ellipse radius, and whether it is given at
// all: auto takes the other one's.
func parseRadius(s string, lc lengthCtx, ax lengthAxis) (r float64, set bool, err error) {
	if strings.EqualFold(strings.TrimSpace(s), "auto") {
		return 0, false, nil
	}
	r, err = parseLength(s, lc, ax)
	if err == nil && r < 0 {
		return 0, false, nil // invalid, and so as if not given
	}
	return r, err == nil, err
}

// autoRadii gives an ellipse with one radius that one for both.
func (g *geometry) autoRadii() {
	if g.setRx && !g.setRy {
		g.ry = g.rx
	} else if g.setRy && !g.setRx {
		g.rx = g.ry
	}
}

// pathBoundsTransformed computes the exact axis-aligned bounding box of p
// after transforming every point and Bezier curve by m.
func pathBoundsTransformed(p rasterx.Path, m rasterx.Matrix2D) (minX, minY, maxX, maxY float64, ok bool) {
	if len(p) == 0 {
		return 0, 0, 0, 0, false
	}
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	add := func(x, y float64) {
		minX = min(minX, x)
		minY = min(minY, y)
		maxX = max(maxX, x)
		maxY = max(maxY, y)
	}
	pt := func(i int) (float64, float64) {
		return m.Transform(float64(p[i])/64, float64(p[i+1])/64)
	}
	var x0, y0 float64
	for i := 0; i < len(p); {
		switch rasterx.PathCommand(p[i]) {
		case rasterx.PathMoveTo, rasterx.PathLineTo:
			x0, y0 = pt(i + 1)
			add(x0, y0)
			i += 3
		case rasterx.PathQuadTo:
			x1, y1 := pt(i + 1)
			x2, y2 := pt(i + 3)
			addQuadBounds(x0, x1, x2, y0, y1, y2, add)
			x0, y0 = x2, y2
			add(x0, y0)
			i += 5
		case rasterx.PathCubicTo:
			x1, y1 := pt(i + 1)
			x2, y2 := pt(i + 3)
			x3, y3 := pt(i + 5)
			addCubicBounds(x0, x1, x2, x3, y0, y1, y2, y3, add)
			x0, y0 = x3, y3
			add(x0, y0)
			i += 7
		case rasterx.PathClose:
			i++
		default:
			return 0, 0, 0, 0, false
		}
	}
	if minX > maxX {
		return 0, 0, 0, 0, false
	}
	return minX, minY, maxX, maxY, true
}

func addQuadBounds(ax, bx, cx, ay, by, cy float64, add func(x, y float64)) {
	eval := func(a, b, c, t float64) float64 {
		mt := 1 - t
		return mt*mt*a + 2*mt*t*b + t*t*c
	}
	if d := ax - 2*bx + cx; d != 0 {
		if t := (ax - bx) / d; t > 0 && t < 1 {
			add(eval(ax, bx, cx, t), eval(ay, by, cy, t))
		}
	}
	if d := ay - 2*by + cy; d != 0 {
		if t := (ay - by) / d; t > 0 && t < 1 {
			add(eval(ax, bx, cx, t), eval(ay, by, cy, t))
		}
	}
}

func addCubicBounds(ax, bx, cx, dx, ay, by, cy, dy float64, add func(x, y float64)) {
	eval := func(a, b, c, d, t float64) float64 {
		mt := 1 - t
		return mt*mt*mt*a + 3*mt*mt*t*b + 3*mt*t*t*c + t*t*t*d
	}
	solve := func(a, b, c, d float64) {
		A := -a + 3*b - 3*c + d
		B := a - 2*b + c
		C := b - a
		if A == 0 {
			if B != 0 {
				if t := -C / (2 * B); t > 0 && t < 1 {
					add(eval(ax, bx, cx, dx, t), eval(ay, by, cy, dy, t))
				}
			}
			return
		}
		disc := B*B - A*C
		if disc < 0 {
			return
		}
		sd := math.Sqrt(disc)
		for _, t := range [2]float64{(-B + sd) / A, (-B - sd) / A} {
			if t > 0 && t < 1 {
				add(eval(ax, bx, cx, dx, t), eval(ay, by, cy, dy, t))
			}
		}
	}
	solve(ax, bx, cx, dx)
	solve(ay, by, cy, dy)
}
