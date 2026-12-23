// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"encoding/xml"
	"math"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// parser holds what reading a document's XML needs beside the scene builder:
// the gradients and the viewBox, which it reads itself, and the checking of
// style values, which Parse refuses a document for.
type parser struct {
	pathParser // its points are the numbers of the transform being read
	doc        *Document
	grad       *rasterx.Gradient // the gradient being read, for its stops
	inGrad     bool
	sawSVG     bool // the outermost <svg> has been read
	inStyle    bool // inside a <style> element, whose text is a stylesheet
	depth      int
	// classes are the declarations of the stylesheets read so far, by class,
	// which an element naming the class is checked against.
	classes map[string][]svganim.Decl
	// paints are the fill and stroke values that name a paint server not yet
	// read, checked once the whole document has been.
	paints   []string
	patterns map[string]bool
}

// checkStyle reports the first value among an element's presentation
// attributes, the declarations of its classes and its style attribute that
// cannot be read. Parse fails on it, wherever the element is: drawn, kept in
// defs, or part of a clip, mask or marker.
func (c *parser) checkStyle(attrs []xml.Attr) error {
	var styleAttr, className string
	for _, attr := range attrs {
		k := strings.ToLower(attr.Name.Local)
		switch k {
		case "style":
			styleAttr = attr.Value
		case "class":
			className = attr.Value
		case "d", "points", "id", "viewbox", "x", "y", "width", "height",
			"cx", "cy", "r", "rx", "ry", "x1", "y1", "x2", "y2", "href", "offset":
			// Geometry and structure, not style.
		default:
			if err := c.checkStyleValue(k, strings.TrimSpace(attr.Value)); err != nil {
				return err
			}
		}
	}
	if className != "" && len(c.classes) > 0 {
		for cls := range strings.FieldsSeq(className) {
			for _, d := range c.classes[cls] {
				if err := c.checkStyleValue(strings.ToLower(d.Name), d.Value); err != nil {
					return err
				}
			}
		}
	}
	if styleAttr != "" {
		for _, d := range parseInlineDecls(styleAttr) {
			if err := c.checkStyleValue(strings.ToLower(strings.TrimSpace(d.Name)), strings.TrimSpace(d.Value)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkStyleValue reports whether the value v of the style property k can be
// read. A property it does not know is none of its business.
func (c *parser) checkStyleValue(k, v string) error {
	if svganim.ContainsVar(v) {
		return nil
	}
	if isCSSWide(v) {
		return nil
	}
	switch k {
	case "fill", "stroke":
		if strings.EqualFold(v, "currentcolor") || strings.EqualFold(v, "context-fill") || strings.EqualFold(v, "context-stroke") {
			return nil
		}
		if id, _, ok := parseURLPaintRef(v); ok {
			// The paint server may be further down the document.
			if _, ok := c.doc.grads[id]; !ok && !c.patterns[id] {
				c.paints = append(c.paints, v)
			}
			return nil
		}
		_, err := parseColorFlexible(v)
		return err
	case "stroke-miterlimit":
		_, err := parseFloat(v, 64)
		return err
	case "stroke-width", "stroke-dashoffset":
		_, err := parseLength(v, lengthCtx{}, axisDiag)
		return err
	case "stroke-dasharray":
		if v == "none" {
			return nil
		}
		_, err := parseLengthList(v, lengthCtx{}, axisDiag)
		return err
	case "opacity", "stroke-opacity", "fill-opacity":
		_, err := parseOpacityVal(v)
		return err
	case "transform":
		if _, err := c.parseTransformFrom(rasterx.Identity, v); err != nil {
			// The CSS syntax: units, percentages, none.
			if _, err2 := parseTransformCSSRef(v, c.doc.viewBox.W, c.doc.viewBox.H); err2 != nil {
				return err
			}
		}
	}
	return nil
}

// checkPaints reports the first fill or stroke that names a paint server the
// document does not have, and has no color to fall back on.
func (c *parser) checkPaints() error {
	for _, v := range c.paints {
		id, fb, ok := parseURLPaintRef(v)
		if ok {
			if _, exists := c.doc.grads[id]; exists {
				continue
			}
			if c.patterns[id] {
				continue
			}
			// SVG 2 paint fallback: "url(#missing) #color" or "url(#missing) none".
			if fb != "" {
				if strings.EqualFold(fb, "currentcolor") || strings.EqualFold(fb, "inherit") {
					continue
				}
				if _, err := parseColorFlexible(fb); err == nil {
					continue
				}
			}
		}
		if _, err := parseColorFlexible(v); err != nil {
			return err
		}
	}
	return nil
}

// readGradUnits reads the gradientUnits, which the other attributes are
// read by.
func (c *parser) readGradUnits(attrs []xml.Attr) {
	for _, a := range attrs {
		if a.Name.Local == "gradientUnits" && strings.TrimSpace(a.Value) == "userSpaceOnUse" {
			c.grad.Units = rasterx.UserSpaceOnUse
		}
	}
}

// gradLength reads a coordinate of the gradient being read.
func (c *parser) gradLength(v string, ax lengthAxis) (float64, error) {
	return parseGradLength(v, lengthCtx{vw: c.doc.viewBox.W, vh: c.doc.viewBox.H, em: 16}, ax, c.grad.Units)
}

// parseGradLength reads a gradient's coordinate: a part of a box in
// objectBoundingBox units, where 50% is 0.5, and else a length.
func parseGradLength(v string, lc lengthCtx, ax lengthAxis, units rasterx.GradientUnits) (float64, error) {
	if units == rasterx.ObjectBoundingBox {
		return readFraction(v)
	}
	return parseLength(v, lc, ax)
}

// readGradAttr reads an SVG gradient attribute
func (c *parser) readGradAttr(attr xml.Attr) (err error) {
	switch attr.Name.Local {
	case "gradientTransform":
		c.grad.Matrix, err = c.parseTransformFrom(rasterx.Identity, attr.Value)
	case "spreadMethod":
		switch strings.TrimSpace(attr.Value) {
		case "pad":
			c.grad.Spread = rasterx.PadSpread
		case "reflect":
			c.grad.Spread = rasterx.ReflectSpread
		case "repeat":
			c.grad.Spread = rasterx.RepeatSpread
		}
	}
	return
}

func (c *parser) readTransformAttr(m1 rasterx.Matrix2D, k string) (rasterx.Matrix2D, error) {
	ln := len(c.points)
	switch k {
	case "rotate":
		if ln == 1 {
			m1 = m1.Rotate(c.points[0] * math.Pi / 180)
		} else if ln == 3 {
			m1 = m1.Translate(c.points[1], c.points[2]).
				Rotate(c.points[0]*math.Pi/180).
				Translate(-c.points[1], -c.points[2])
		} else {
			return m1, errParamMismatch
		}
	case "translate":
		if ln == 1 {
			m1 = m1.Translate(c.points[0], 0)
		} else if ln == 2 {
			m1 = m1.Translate(c.points[0], c.points[1])
		} else {
			return m1, errParamMismatch
		}
	case "skewx":
		if ln == 1 {
			m1 = m1.SkewX(c.points[0] * math.Pi / 180)
		} else {
			return m1, errParamMismatch
		}
	case "skewy":
		if ln == 1 {
			m1 = m1.SkewY(c.points[0] * math.Pi / 180)
		} else {
			return m1, errParamMismatch
		}
	case "scale":
		if ln == 1 {
			m1 = m1.Scale(c.points[0], c.points[0])
		} else if ln == 2 {
			m1 = m1.Scale(c.points[0], c.points[1])
		} else {
			return m1, errParamMismatch
		}
	case "matrix":
		if ln == 6 {
			m1 = m1.Mult(rasterx.Matrix2D{
				A: c.points[0],
				B: c.points[1],
				C: c.points[2],
				D: c.points[3],
				E: c.points[4],
				F: c.points[5]})
		} else {
			return m1, errParamMismatch
		}
	default:
		return m1, errParamMismatch
	}
	return m1, nil
}

func (c *parser) parseTransformFrom(m1 rasterx.Matrix2D, v string) (rasterx.Matrix2D, error) {
	ts := strings.SplitSeq(v, ")")
	for t := range ts {
		// Functions may have commas between them.
		t = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(t), ","))
		if len(t) == 0 {
			continue
		}
		d := strings.Split(t, "(")
		if len(d) != 2 || len(d[1]) < 1 {
			return m1, errParamMismatch // badly formed transformation
		}
		err := c.readPoints(d[1])
		if err != nil {
			return m1, err
		}
		m1, err = c.readTransformAttr(m1, strings.ToLower(strings.TrimSpace(d[0])))
		if err != nil {
			return m1, err
		}
	}
	return m1, nil
}
