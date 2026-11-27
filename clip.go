// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"

	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
)

// clipResult is the evaluated clip/mask for a draw call: either empty (lets
// nothing through), a pure integer rectangle (applied via Scanner.SetClip with
// no mask buffer), or an alpha mask (optionally further constrained by rect).
type clipResult struct {
	set      bool
	empty    bool
	rectOnly bool
	rect     image.Rectangle
	mask     *image.Alpha
}

// axisAlignedIntRect reports whether p transformed by m (using the rasterizer's
// exact 26.6 fixed-point TFixed transform) is a proper axis-aligned rectangle
// whose four vertices visit all four distinct bounding-box corners in perimeter
// order and lie exactly on integer pixel coordinates.
func axisAlignedIntRect(p rasterx.Path, m rasterx.Matrix2D) (image.Rectangle, bool) {
	var pts [5]fixed.Point26_6
	n := 0
	for i := 0; i < len(p); {
		switch rasterx.PathCommand(p[i]) {
		case rasterx.PathMoveTo:
			if n != 0 {
				return image.Rectangle{}, false // multiple subpaths
			}
			pts[0] = m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]})
			n = 1
			i += 3
		case rasterx.PathLineTo:
			if n >= 5 {
				return image.Rectangle{}, false
			}
			pts[n] = m.TFixed(fixed.Point26_6{X: p[i+1], Y: p[i+2]})
			n++
			i += 3
		case rasterx.PathClose:
			i++
			if i != len(p) {
				return image.Rectangle{}, false
			}
		default:
			return image.Rectangle{}, false
		}
	}
	if n == 5 && pts[4] == pts[0] {
		n = 4
	}
	if n != 4 {
		return image.Rectangle{}, false
	}
	// Every vertex must lie on an exact integer pixel (zero 26.6 fractional bits).
	for k := range 4 {
		if pts[k].X&63 != 0 || pts[k].Y&63 != 0 {
			return image.Rectangle{}, false
		}
	}
	minX, maxX := pts[0].X, pts[0].X
	minY, maxY := pts[0].Y, pts[0].Y
	for k := 1; k < 4; k++ {
		minX = min(minX, pts[k].X)
		maxX = max(maxX, pts[k].X)
		minY = min(minY, pts[k].Y)
		maxY = max(maxY, pts[k].Y)
	}
	if minX >= maxX || minY >= maxY {
		return image.Rectangle{}, false
	}
	// Require four distinct bounding-box corners visited in perimeter order
	// (no backtracking, no repeated corners, no diagonal crossings).
	var seen [4]bool
	for k := range 4 {
		a, b := pts[k], pts[(k+1)%4]
		if a == b || (a.X != b.X && a.Y != b.Y) {
			return image.Rectangle{}, false
		}
		var cx, cy int
		switch a.X {
		case minX:
			cx = 0
		case maxX:
			cx = 1
		default:
			return image.Rectangle{}, false
		}
		switch a.Y {
		case minY:
			cy = 0
		case maxY:
			cy = 2
		default:
			return image.Rectangle{}, false
		}
		corner := cx | cy
		if seen[corner] {
			return image.Rectangle{}, false
		}
		seen[corner] = true
	}
	return image.Rect(int(minX>>6), int(minY>>6), int(maxX>>6), int(maxY>>6)), true
}
