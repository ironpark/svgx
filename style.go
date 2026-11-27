// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"image/color"

	"github.com/ironpark/svgx/internal/rasterx"
)

// pathStyle holds the state of the SVG style.
type pathStyle struct {
	fillOpacity, lineOpacity          float64
	lineWidth, dashOffset, miterLimit float64
	dash                              []float64
	useNonZeroWinding                 bool
	nonZeroClip                       bool // clip-rule: nonzero, for a clipPath's shapes
	displayNone                       bool // element or ancestor has display:none
	fillerColor, linerColor           paint
	lineGap                           rasterx.GapFunc
	leadLineCap                       rasterx.CapFunc // This is used if different than lineCap
	lineCap                           rasterx.CapFunc
	lineJoin                          rasterx.JoinMode
	m                                 rasterx.Matrix2D // current transform
	// clip is the clip or mask the shapes are drawn through, inherited by
	// a group's; nil for none. See clip.go.
	clip *clipUse
	// markers are the ids of the markers at a shape's start, its inner
	// vertices and its end; see marker.go.
	markers [3]string
	// color is the inherited CSS color used to resolve currentColor on this element.
	// nil means inherit from the draw options root CurrentColor (default black).
	color color.Color
}

// paint is a fill or a stroke as a style names it: a color, a gradient,
// currentColor, or, with none set, none.
type paint struct {
	color   color.Color
	grad    *rasterx.Gradient
	gradID  string
	current bool
}

func (p paint) none() bool { return !p.current && p.color == nil && p.grad == nil }

// currentColorSentinel is placed in rasterx.GradStop.StopColor for stops with
// stop-color="currentColor". Its RGBA method falls back to opaque black.
type currentColorSentinel struct{}

func (currentColorSentinel) RGBA() (r, g, b, a uint32) { return 0, 0, 0, 0xffff }

var currentColorMark color.Color = currentColorSentinel{}

// defaultStyle sets the default pathStyle to fill black, winding rule,
// full opacity, no stroke, ButtCap line end and Bevel line connect.
var defaultStyle = pathStyle{
	fillOpacity: 1.0, lineOpacity: 1.0, lineWidth: 2.0, miterLimit: 4.0,
	useNonZeroWinding: true, nonZeroClip: true, fillerColor: paint{color: color.NRGBA{0x00, 0x00, 0x00, 0xff}},
	lineCap: rasterx.ButtCap, lineJoin: rasterx.Bevel, m: rasterx.Identity,
}

// rootColorMarker stands for the currentColor a draw call is given, in a frame
// evaluated ahead of any draw call: see Document.staticFrame. It is black
// should it ever be drawn as it is.
type rootColorMarker struct{}

func (*rootColorMarker) RGBA() (r, g, b, a uint32) { return 0, 0, 0, 0xffff }

// rootCurrentColor is the one rootColorMarker.
var rootCurrentColor color.Color = &rootColorMarker{}

// isRootColor reports whether c is rootCurrentColor. It is a type assertion
// rather than a comparison, which would panic on a caller's uncomparable color.
func isRootColor(c color.Color) bool {
	_, ok := c.(*rootColorMarker)
	return ok
}
