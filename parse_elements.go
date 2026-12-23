// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"encoding/xml"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// knownTags are the elements a document may hold where it is drawn. Parse
// refuses any other there; see parseDocument.
var knownTags = map[string]bool{
	"svg": true, "g": true, "use": true,
	"line": true, "rect": true, "circle": true, "ellipse": true,
	"polyline": true, "polygon": true, "path": true,
	"text": true, "tspan": true, "textPath": true, "image": true,
	"a": true, "switch": true, "#text": true,
	"defs": true, "style": true, "title": true, "desc": true,
	"linearGradient": true, "radialGradient": true, "stop": true,
}

// svgFunc reads an element's attributes into the parser or its document.
type svgFunc func(c *parser, attrs []xml.Attr) error

var (
	// svgF reads the outermost <svg>.
	svgF svgFunc = func(c *parser, attrs []xml.Attr) error {
		if c.sawSVG {
			return nil // one within it, whose viewport is its own
		}
		c.sawSVG = true
		c.doc.viewBox = Rect{}
		lc := lengthCtx{em: 16}
		var width, height float64
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "viewBox":
				if vb, ok := parseViewBox(attr.Value); ok {
					c.doc.viewBox = vb
				}
			case "width":
				// A width such as 100% is one of the page's, which only the
				// one drawing the document knows, and so none here.
				width, _ = parseLength(attr.Value, lc, axisX)
			case "height":
				height, _ = parseLength(attr.Value, lc, axisY)
			case "preserveAspectRatio":
				if par, ok := parsePreserveAspectRatio(attr.Value); ok {
					c.doc.aspect = par
				}
			}
		}
		if c.doc.viewBox.W == 0 {
			c.doc.viewBox.W = width
		}
		if c.doc.viewBox.H == 0 {
			c.doc.viewBox.H = height
		}
		return nil
	}
	linearGradientF svgFunc = func(c *parser, attrs []xml.Attr) error {
		var err error
		c.inGrad = true
		c.grad = &rasterx.Gradient{Points: [5]float64{0, 0, 1, 0, 0},
			IsRadial: false, Bounds: rasterx.Rect(c.doc.viewBox), Matrix: rasterx.Identity}
		c.readGradUnits(attrs)
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "id":
				if attr.Value != "" {
					c.doc.grads[attr.Value] = c.grad
				}
			case "x1":
				c.grad.Points[0], err = c.gradLength(attr.Value, axisX)
			case "y1":
				c.grad.Points[1], err = c.gradLength(attr.Value, axisY)
			case "x2":
				c.grad.Points[2], err = c.gradLength(attr.Value, axisX)
			case "y2":
				c.grad.Points[3], err = c.gradLength(attr.Value, axisY)
			default:
				err = c.readGradAttr(attr)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	radialGradientF svgFunc = func(c *parser, attrs []xml.Attr) error {
		c.inGrad = true
		c.grad = &rasterx.Gradient{Points: [5]float64{0.5, 0.5, 0.5, 0.5, 0.5},
			IsRadial: true, Bounds: rasterx.Rect(c.doc.viewBox), Matrix: rasterx.Identity}
		c.readGradUnits(attrs)
		var setFx, setFy bool
		var err error
		for _, attr := range attrs {
			switch attr.Name.Local {
			case "id":
				if attr.Value != "" {
					c.doc.grads[attr.Value] = c.grad
				}
			case "r":
				c.grad.Points[4], err = c.gradLength(attr.Value, axisDiag)
			case "cx":
				c.grad.Points[0], err = c.gradLength(attr.Value, axisX)
			case "cy":
				c.grad.Points[1], err = c.gradLength(attr.Value, axisY)
			case "fx":
				setFx = true
				c.grad.Points[2], err = c.gradLength(attr.Value, axisX)
			case "fy":
				setFy = true
				c.grad.Points[3], err = c.gradLength(attr.Value, axisY)
			default:
				err = c.readGradAttr(attr)
			}
			if err != nil {
				return err
			}
		}
		if !setFx { // set fx to cx by default
			c.grad.Points[2] = c.grad.Points[0]
		}
		if !setFy { // set fy to cy by default
			c.grad.Points[3] = c.grad.Points[1]
		}
		return nil
	}
	stopF svgFunc = func(c *parser, attrs []xml.Attr) error {
		var err error
		if c.inGrad {
			stop := rasterx.GradStop{Opacity: 1.0}
			for _, attr := range attrs {
				switch attr.Name.Local {
				case "offset":
					stop.Offset, err = readFraction(attr.Value)
				case "stop-color":
					if strings.EqualFold(strings.TrimSpace(attr.Value), "currentcolor") {
						stop.StopColor = currentColorMark
						c.doc.usesCurrentColor = true
						c.doc.gradHasCurrentColor = true
					} else if svganim.ContainsVar(attr.Value) {
						// Resolved in sceneBuilder.finish once stylesheets are compiled.
					} else {
						stop.StopColor, err = parseColorFlexible(attr.Value)
					}
				case "stop-opacity":
					stop.Opacity, err = parseOpacityVal(attr.Value)
				}
				if err != nil {
					return err
				}
			}
			// An offset is in [0, 1], and none is less than the one before
			// it: the stops keep the document's order, as SVG has it.
			stop.Offset = max(0, min(stop.Offset, 1))
			if n := len(c.grad.Stops); n > 0 {
				stop.Offset = max(stop.Offset, c.grad.Stops[n-1].Offset)
			}
			c.grad.Stops = append(c.grad.Stops, stop)
		}
		return nil
	}
)
