// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"image/color"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"

	"github.com/ironpark/svgx/internal/rasterx"
)

// unitSuffixes are suffixes sometimes applied to the width and height attributes
// of the svg element.
var unitSuffixes = []string{"cm", "mm", "px", "pt"}

// trimSuffixes removes unitSuffixes from any number that is not just numeric
func trimSuffixes(a string) (b string) {
	if a == "" || (a[len(a)-1] >= '0' && a[len(a)-1] <= '9') {
		return a
	}
	b = a
	for _, v := range unitSuffixes {
		b = strings.TrimSuffix(b, v)
	}
	return
}

// parseFloat is a helper function that strips suffixes before passing to strconv.ParseFloat
func parseFloat(s string, bitSize int) (float64, error) {
	val := trimSuffixes(strings.TrimSpace(s))
	return strconv.ParseFloat(val, bitSize)
}

// splitOnCommaOrSpace returns a list of strings after splitting the input on comma and space delimiters
func splitOnCommaOrSpace(s string) []string {
	return strings.FieldsFunc(s,
		func(r rune) bool {
			return r == ',' || r == ' '
		})
}

func readFraction(v string) (f float64, err error) {
	v = strings.TrimSpace(v)
	d := 1.0
	if strings.HasSuffix(v, "%") {
		d = 100
		v = strings.TrimSuffix(v, "%")
	}
	f, err = parseFloat(v, 64)
	f /= d
	// Is this is an unnecessary restriction? For now fractions can be all values not just in the range [0,1]
	// if f > 1 {
	// 	f = 1
	// } else if f < 0 {
	// 	f = 0
	// }
	return
}

// getColor is a helper function to get the background color
// if ReadGradUrl needs it.
func getColor(clr paint) color.Color {
	if clr.grad != nil { // This is a bit lazy but oh well
		for _, s := range clr.grad.Stops {
			if s.StopColor != nil {
				return s.StopColor
			}
		}
	} else if c, ok := clr.color.(color.NRGBA); ok {
		return c
	}
	return colornames.Black
}

func localizeGradIfStopClrNil(g *rasterx.Gradient, defaultColor paint) *rasterx.Gradient {
	hasNil := false
	for _, s := range g.Stops {
		if s.StopColor == nil {
			hasNil = true
			break
		}
	}
	if !hasNil {
		return g
	}
	grad := *g
	stops := make([]rasterx.GradStop, len(grad.Stops))
	copy(stops, grad.Stops)
	grad.Stops = stops
	clr := getColor(defaultColor)
	for i, s := range stops {
		if s.StopColor == nil {
			grad.Stops[i].StopColor = clr
		}
	}
	return &grad
}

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

// parseURLPaintRef parses an SVG paint server reference "url(#id)" with an
// optional SVG 2 fallback paint ("url(#id) #color" or "url(#id) none").
func parseURLPaintRef(v string) (id, fallback string, ok bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "url(") {
		return "", "", false
	}
	end := strings.IndexByte(v, ')')
	if end < 0 {
		return "", "", false
	}
	ref, hasHash := strings.CutPrefix(strings.Trim(strings.TrimSpace(v[4:end]), `'"`), "#")
	if !hasHash || ref == "" {
		return "", "", false
	}
	return ref, strings.TrimSpace(v[end+1:]), true
}
