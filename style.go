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
	fillerColor, linerColor           paint
	lineGap                           rasterx.GapFunc
	leadLineCap                       rasterx.CapFunc // This is used if different than lineCap
	lineCap                           rasterx.CapFunc
	lineJoin                          rasterx.JoinMode
	m                                 rasterx.Matrix2D // current transform
	order                             paintOrder
	// fine is how many times bigger than in the user space the path is; 0
	// is once. m makes it smaller again.
	fine       float64
	nonScaling bool // the stroke is as wide in pixels as in the document
	// markers are the ids of the markers at a shape's start, its inner
	// vertices and its end; see marker.go.
	markers [3]string
	// color is the inherited CSS color used to resolve currentColor on this element.
	// nil means inherit from the draw options root CurrentColor (default black).
	color color.Color
}

// paint is a fill or a stroke as a style names it: a color, a gradient,
// a pattern, currentColor, or, with none set, none.
type paint struct {
	color   color.Color
	grad    *rasterx.Gradient
	gradID  string
	patID   string
	patIdx  int32 // 1-based index into frame.patterns (0 means none)
	current bool
	context contextKind
	img     *imagePaint
}

// contextKind is a paint of the element a marker, or the content of a
// <use>, is drawn for.
type contextKind uint8

const (
	contextNone contextKind = iota
	contextFill
	contextStroke
)

func (p paint) none() bool {
	return !p.current && p.color == nil && p.grad == nil && p.patID == "" && p.patIdx == 0 && p.context == contextNone && p.img == nil
}

// currentColorSentinel is placed in rasterx.GradStop.StopColor for stops with
// stop-color="currentColor". Its RGBA method falls back to opaque black.
type currentColorSentinel struct{}

func (currentColorSentinel) RGBA() (r, g, b, a uint32) { return 0, 0, 0, 0xffff }

var currentColorMark color.Color = currentColorSentinel{}

// defaultStyle sets the default pathStyle to fill black, winding rule,
// full opacity, no stroke, and of a stroke, once one is given, 1 wide with
// butt caps and miter joins, as SVG has it.
var defaultStyle = pathStyle{
	fillOpacity: 1.0, lineOpacity: 1.0, lineWidth: 1.0, miterLimit: 4.0,
	useNonZeroWinding: true, nonZeroClip: true, fillerColor: paint{color: color.NRGBA{0x00, 0x00, 0x00, 0xff}},
	lineCap: rasterx.ButtCap, lineJoin: rasterx.Miter, m: rasterx.Identity,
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
