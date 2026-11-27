// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"slices"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
)

// captured is an element whose content is not drawn where it is, but
// where something names it: a clipPath or a mask, through which shapes are
// drawn, or a marker, drawn at a shape's vertices. Its elements are kept as
// a definition's are, for expandDefs.
type captured struct {
	mask   bool       // a mask, not a clipPath; for a marker, false
	attrs  []xml.Attr // the element's own
	defs   []definition
	marker parsedMarker // pre-parsed marker attributes (for <marker> elements)
}

// capturing reports whether se is kept rather than drawn: inside a
// clipPath, a mask or a marker being read, or one beginning. A gradient
// there, and its stops, are not: they are read where they are, as in
// defs, their ids the document's.
func (c *parser) capturing(se xml.StartElement) bool {
	if c.capture != nil && (c.inGrad || isGradient(se.Name.Local)) {
		return false
	}
	if c.capture != nil {
		c.captureDepth++
		c.capture.defs = append(c.capture.defs, definition{tag: se.Name.Local, attrs: se.Attr})
		return true
	}
	id := ""
	for _, a := range se.Attr {
		if a.Name.Local == "id" {
			id = a.Value
		}
	}
	switch se.Name.Local {
	case "clipPath", "mask":
		c.capture = &captured{mask: se.Name.Local == "mask", attrs: se.Attr}
		if id != "" {
			c.doc.clips[id] = c.capture
		}
	case "marker":
		c.capture = &captured{attrs: se.Attr, marker: parseMarkerAttrs(se.Attr)}
		if id != "" {
			c.doc.markers[id] = c.capture
		}
	default:
		return false
	}
	c.captureDepth = 0
	return true
}

// endCapture reports whether se ends an element kept by capturing, or the
// element it began.
func (c *parser) endCapture(se xml.EndElement) bool {
	if c.capture == nil || c.inGrad {
		return false
	}
	if c.captureDepth == 0 {
		c.capture = nil
		return true
	}
	c.captureDepth--
	if se.Name.Local == "g" {
		c.capture.defs = append(c.capture.defs, definition{tag: "endg"})
	}
	return true
}

func isGradient(tag string) bool { return tag == "linearGradient" || tag == "radialGradient" }

// urlID is the id a url(#id) names, "" for none.
func urlID(v string) string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "url(") || !strings.HasSuffix(v, ")") {
		return ""
	}
	id, ok := strings.CutPrefix(strings.Trim(strings.TrimSpace(v[4:len(v)-1]), `'"`), "#")
	if !ok {
		return ""
	}
	return id
}

// expandCaptured draws def's elements as shapes of their own, apart from
// the document's, under the transform m and the default style: what a clip
// or mask covers, or a marker's shapes. A marker's are added to the
// document's paths too, as add says; a clip's are returned.
func (c *parser) expandCaptured(def *captured, m rasterx.Matrix2D, add bool) ([]svgPath, error) {
	c.depth++
	if c.depth > c.doc.limits.depth {
		c.depth--
		return nil, ErrNestingDepth
	}
	start := len(c.doc.paths)
	stack := c.styleStack
	inDefs := c.inDefs
	c.inDefs = false
	defer func() {
		c.inDefs = inDefs
		c.styleStack = stack
		c.depth--
	}()
	base := defaultStyle
	base.m = m
	c.styleStack = []pathStyle{base}
	// The element's own transform, as a clipPath's, places what it holds,
	// and its rules are its shapes'.
	if err := c.pushStyle(placing(def.attrs)); err != nil {
		return nil, err
	}
	err := c.expandDefs(def.defs)
	if add || err != nil {
		return nil, err
	}
	paths := slices.Clone(c.doc.paths[start:])
	c.doc.paths = c.doc.paths[:start]
	return paths, nil
}

// placing is attrs' transform and fill and clip rules, alone.
func placing(attrs []xml.Attr) []xml.Attr {
	var p []xml.Attr
	for _, a := range attrs {
		switch a.Name.Local {
		case "transform", "fill-rule", "clip-rule":
			p = append(p, a)
		}
	}
	return p
}
