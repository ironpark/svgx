// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"math"
	"strconv"
	"strings"
)

// lengthAxis is what a percentage length is a percentage of.
type lengthAxis uint8

const (
	axisX    lengthAxis = iota // the viewport's width
	axisY                      // the viewport's height
	axisDiag                   // the viewport's diagonal, over the square root of 2
)

// lengthCtx is what relative lengths are measured by where they stand: the
// size of the nearest viewport and the font size, in user units.
type lengthCtx struct {
	vw, vh float64
	em     float64
}

func (c lengthCtx) axis(ax lengthAxis) float64 {
	switch ax {
	case axisX:
		return c.vw
	case axisY:
		return c.vh
	default:
		return math.Sqrt((float64(c.vw*c.vw) + float64(c.vh*c.vh)) / 2)
	}
}

// absoluteUnits are the CSS units of a fixed size, in user units.
var absoluteUnits = [...]struct {
	suffix string
	size   float64
}{
	{"px", 1}, {"pt", 96.0 / 72}, {"pc", 16}, {"in", 96},
	{"cm", 96 / 2.54}, {"mm", 96 / 25.4}, {"q", 96 / 101.6},
}

// splitUnit cuts the unit from the end of a number, lowercased.
func splitUnit(s string) (num, unit string) {
	i := len(s)
	for i > 0 {
		c := s[i-1]
		if c != '%' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			break
		}
		i--
	}
	return s[:i], strings.ToLower(s[i:])
}

// isRelativeLength reports whether s depends on a lengthCtx.
func isRelativeLength(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || (s[len(s)-1] >= '0' && s[len(s)-1] <= '9') {
		return false
	}
	if s[len(s)-1] == ')' {
		return true
	}
	_, unit := splitUnit(s)
	switch unit {
	case "", "auto":
		return false
	}
	for _, u := range absoluteUnits {
		if u.suffix == unit {
			return false
		}
	}
	return true
}

// parseLength reads a CSS length: a number of user units, or one with a
// unit, a percentage of c's viewport along ax, or a calc() of those.
func parseLength(s string, c lengthCtx, ax lengthAxis) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errParamMismatch
	}
	if s[len(s)-1] == ')' {
		p := calcParser{s: s, c: c, ax: ax}
		v, ok := p.product(0)
		if p.space(); !ok || p.i != len(s) || !isFinite(v) {
			return 0, errParamMismatch
		}
		return v, nil
	}
	num, unit := splitUnit(s)
	size := 1.0
	if unit != "" {
		var ok bool
		if size, ok = c.unit(unit, ax); !ok {
			return 0, errParamMismatch
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil {
		return 0, err
	}
	return v * size, nil
}

// unit is the size of a unit in user units.
func (c lengthCtx) unit(unit string, ax lengthAxis) (float64, bool) {
	for _, u := range absoluteUnits {
		if u.suffix == unit {
			return u.size, true
		}
	}
	switch unit {
	case "%":
		return c.axis(ax) / 100, true
	case "em":
		return c.em, true
	case "rem":
		return 16, true
	case "ex", "ch":
		return c.em / 2, true
	case "vw":
		return c.vw / 100, true
	case "vh":
		return c.vh / 100, true
	case "vmin":
		return min(c.vw, c.vh) / 100, true
	case "vmax":
		return max(c.vw, c.vh) / 100, true
	}
	return 0, false
}

// parseLengthList reads lengths with commas or spaces between them.
func parseLengthList(s string, c lengthCtx, ax lengthAxis) ([]float64, error) {
	parts := splitOnCommaOrSpace(s)
	if strings.IndexByte(s, '(') >= 0 {
		parts = splitTopLevel(s)
	}
	list := make([]float64, 0, len(parts))
	for _, p := range parts {
		v, err := parseLength(p, c, ax)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, nil
}

// splitTopLevel splits s at the commas and spaces outside parentheses.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, -1
	for i := 0; i <= len(s); i++ {
		sep := i == len(s)
		if !sep {
			switch s[i] {
			case '(':
				depth++
			case ')':
				depth--
			case ',', ' ', '\t', '\n', '\r':
				sep = depth <= 0
			}
		}
		if !sep {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			out = append(out, s[start:i])
			start = -1
		}
	}
	return out
}

// calcParser evaluates a CSS math function.
type calcParser struct {
	s  string
	i  int
	c  lengthCtx
	ax lengthAxis
}

// maxCalcDepth bounds how deep calc() expressions nest.
const maxCalcDepth = 32

func (p *calcParser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

func (p *calcParser) peek() byte {
	p.space()
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *calcParser) sum(depth int) (float64, bool) {
	v, ok := p.product(depth)
	for ok {
		op := p.peek()
		if op != '+' && op != '-' {
			break
		}
		p.i++
		var w float64
		if w, ok = p.product(depth); op == '-' {
			w = -w
		}
		v += w
	}
	return v, ok
}

func (p *calcParser) product(depth int) (float64, bool) {
	v, ok := p.value(depth)
	for ok {
		op := p.peek()
		if op != '*' && op != '/' {
			break
		}
		p.i++
		var w float64
		if w, ok = p.value(depth); op == '*' {
			v *= w
		} else {
			v /= w
		}
	}
	return v, ok
}

func (p *calcParser) value(depth int) (float64, bool) {
	if depth > maxCalcDepth {
		return 0, false
	}
	p.peek()
	start := p.i
	for p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] >= 'a' && p.s[p.i] <= 'z' || p.s[p.i] >= 'A' && p.s[p.i] <= 'Z') {
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '(' {
		name := strings.ToLower(p.s[start:p.i])
		var args [3]float64
		n := 0
		for {
			p.i++ // the '(' or a ','
			v, ok := p.sum(depth + 1)
			if !ok {
				return 0, false
			}
			switch {
			case n < len(args):
				args[n] = v
			case name == "min":
				args[0] = min(args[0], v)
			case name == "max":
				args[0] = max(args[0], v)
			default:
				return 0, false
			}
			n++
			if c := p.peek(); c == ')' {
				p.i++
				break
			} else if c != ',' {
				return 0, false
			}
		}
		v := args[0]
		switch name {
		case "", "calc", "-":
			if n != 1 {
				return 0, false
			}
			if name == "-" {
				v = -v
			}
		case "min":
			for _, a := range args[1:min(n, 3)] {
				v = min(v, a)
			}
		case "max":
			for _, a := range args[1:min(n, 3)] {
				v = max(v, a)
			}
		case "clamp":
			if n != 3 {
				return 0, false
			}
			v = max(args[0], min(args[1], args[2]))
		default:
			return 0, false
		}
		return v, true
	}
	p.i = start
	if c := p.peek(); c == '+' || c == '-' {
		p.i++
	}
	for p.i < len(p.s) {
		c := p.s[p.i]
		exp := (c == '+' || c == '-') && p.i > start && (p.s[p.i-1] == 'e' || p.s[p.i-1] == 'E') &&
			p.i > start+1 && p.s[p.i-2] <= '9'
		if c != '.' && c != '%' && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && !exp {
			break
		}
		p.i++
	}
	if tok := p.s[start:p.i]; tok != "" && tok[len(tok)-1] != ')' {
		v, err := parseLength(tok, p.c, p.ax)
		return v, err == nil
	}
	return 0, false
}
