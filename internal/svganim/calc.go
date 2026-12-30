// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

type calcDim uint8

const (
	dimNumber calcDim = iota
	dimPx
	dimPct
	dimEm
	dimRem
	dimDeg
	dimSec
)

type calcVal struct {
	val float64
	dim calcDim
}

const maxCalcDepth = 32

// isCSSMathFunc reports whether trimmed string s is a CSS math function call
// (calc(), min(), max(), or clamp()).
func isCSSMathFunc(s string) bool {
	if len(s) < 6 || s[len(s)-1] != ')' {
		return false
	}
	open := strings.IndexByte(s, '(')
	if open < 3 || open > 5 {
		return false
	}
	name := strings.ToLower(s[:open])
	return name == "calc" || name == "min" || name == "max" || name == "clamp"
}

// evalCSSMath evaluates a CSS math function expression (calc, min, max, clamp)
// into a single typed numeric value. Expressions mixing incompatible dimensions
// (e.g. 50% + 10px) return an error.
func evalCSSMath(s string) (calcVal, error) {
	s = strings.TrimSpace(s)
	if !isCSSMathFunc(s) {
		return calcVal{}, errors.New("not a CSS math function: " + s)
	}
	p := calcParser{s: s}
	v, ok := p.funcCall(0)
	p.space()
	if !ok || p.i != len(s) || math.IsNaN(v.val) || math.IsInf(v.val, 0) {
		return calcVal{}, errors.New("invalid CSS math expression: " + s)
	}
	return v, nil
}

type calcParser struct {
	s string
	i int
}

func (p *calcParser) space() {
	for p.i < len(p.s) && isCSSSpace(p.s[p.i]) {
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

func (p *calcParser) sum(depth int) (calcVal, bool) {
	v, ok := p.product(depth)
	for ok {
		op := p.peek()
		if op != '+' && op != '-' {
			break
		}
		p.i++
		w, wok := p.product(depth)
		if !wok || v.dim != w.dim {
			return calcVal{}, false
		}
		if op == '-' {
			v.val -= w.val
		} else {
			v.val += w.val
		}
		if math.IsNaN(v.val) || math.IsInf(v.val, 0) {
			return calcVal{}, false
		}
	}
	return v, ok
}

func (p *calcParser) product(depth int) (calcVal, bool) {
	v, ok := p.value(depth)
	for ok {
		op := p.peek()
		if op != '*' && op != '/' {
			break
		}
		p.i++
		w, wok := p.value(depth)
		if !wok {
			return calcVal{}, false
		}
		if op == '*' {
			switch {
			case v.dim == dimNumber:
				v = calcVal{val: v.val * w.val, dim: w.dim}
			case w.dim == dimNumber:
				v = calcVal{val: v.val * w.val, dim: v.dim}
			default:
				return calcVal{}, false
			}
		} else {
			if w.val == 0 {
				return calcVal{}, false
			}
			switch {
			case w.dim == dimNumber:
				v = calcVal{val: v.val / w.val, dim: v.dim}
			case v.dim == w.dim:
				v = calcVal{val: v.val / w.val, dim: dimNumber}
			default:
				return calcVal{}, false
			}
		}
		if math.IsNaN(v.val) || math.IsInf(v.val, 0) {
			return calcVal{}, false
		}
	}
	return v, ok
}

func (p *calcParser) value(depth int) (calcVal, bool) {
	if depth > maxCalcDepth {
		return calcVal{}, false
	}
	p.space()
	if p.i >= len(p.s) {
		return calcVal{}, false
	}

	// Nested parenthesized sub-expression or nested math function.
	if p.s[p.i] == '(' {
		return p.funcCall(depth)
	}
	if isIdentStartByte(p.s[p.i]) {
		saved := p.i
		if v, ok := p.funcCall(depth); ok {
			return v, true
		}
		p.i = saved
		// CSS Values 4 math constants: pi, e.
		start := p.i
		for p.i < len(p.s) && ((p.s[p.i] >= 'a' && p.s[p.i] <= 'z') || (p.s[p.i] >= 'A' && p.s[p.i] <= 'Z')) {
			p.i++
		}
		switch strings.ToLower(p.s[start:p.i]) {
		case "pi":
			return calcVal{val: math.Pi, dim: dimNumber}, true
		case "e":
			return calcVal{val: math.E, dim: dimNumber}, true
		default:
			return calcVal{}, false
		}
	}

	// Numeric literal with optional leading sign and unit.
	start := p.i
	if p.s[p.i] == '+' || p.s[p.i] == '-' {
		p.i++
		// Handle unary sign before parenthesized group like -(1turn).
		if p.i < len(p.s) && p.s[p.i] == '(' {
			v, ok := p.funcCall(depth)
			if !ok {
				return calcVal{}, false
			}
			if p.s[start] == '-' {
				v.val = -v.val
			}
			return v, true
		}
	}
	numStart := p.i
	hasDigit := false
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		hasDigit = true
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			hasDigit = true
			p.i++
		}
	}
	if !hasDigit {
		return calcVal{}, false
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		expPos := p.i
		j := expPos + 1
		if j < len(p.s) && (p.s[j] == '+' || p.s[j] == '-') {
			j++
		}
		expDigits := false
		for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
			expDigits = true
			j++
		}
		if expDigits {
			p.i = j
		}
	}
	numEnd := p.i
	numStr := p.s[start:numEnd]
	if numStart == numEnd {
		return calcVal{}, false
	}
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return calcVal{}, false
	}

	// Optional unit suffix (% or ASCII letters).
	unitStart := p.i
	if p.i < len(p.s) && p.s[p.i] == '%' {
		p.i++
	} else {
		for p.i < len(p.s) && ((p.s[p.i] >= 'a' && p.s[p.i] <= 'z') || (p.s[p.i] >= 'A' && p.s[p.i] <= 'Z')) {
			p.i++
		}
	}
	unit := strings.ToLower(p.s[unitStart:p.i])
	return makeCalcAtom(v, unit)
}

func (p *calcParser) funcCall(depth int) (calcVal, bool) {
	if depth > maxCalcDepth {
		return calcVal{}, false
	}
	p.space()
	nameStart := p.i
	for p.i < len(p.s) && ((p.s[p.i] >= 'a' && p.s[p.i] <= 'z') || (p.s[p.i] >= 'A' && p.s[p.i] <= 'Z')) {
		p.i++
	}
	if p.i >= len(p.s) || p.s[p.i] != '(' {
		return calcVal{}, false
	}
	name := strings.ToLower(p.s[nameStart:p.i])
	switch name {
	case "", "calc", "min", "max", "clamp":
	default:
		return calcVal{}, false
	}

	var args [3]calcVal
	n := 0
	for {
		p.i++ // skip '(' or ','
		v, ok := p.sum(depth + 1)
		if !ok {
			return calcVal{}, false
		}
		if n > 0 && v.dim != args[0].dim {
			return calcVal{}, false
		}
		switch {
		case n < len(args):
			args[n] = v
		case name == "min":
			args[0].val = min(args[0].val, v.val)
		case name == "max":
			args[0].val = max(args[0].val, v.val)
		default:
			return calcVal{}, false
		}
		n++
		c := p.peek()
		if c == ')' {
			p.i++
			break
		}
		if c != ',' {
			return calcVal{}, false
		}
	}

	res := args[0]
	switch name {
	case "", "calc":
		if n != 1 {
			return calcVal{}, false
		}
	case "min":
		for _, a := range args[1:min(n, 3)] {
			res.val = min(res.val, a.val)
		}
	case "max":
		for _, a := range args[1:min(n, 3)] {
			res.val = max(res.val, a.val)
		}
	case "clamp":
		if n != 3 {
			return calcVal{}, false
		}
		res.val = max(args[0].val, min(args[1].val, args[2].val))
	}
	return res, true
}

func makeCalcAtom(v float64, unit string) (calcVal, bool) {
	switch unit {
	case "":
		return calcVal{val: v, dim: dimNumber}, true
	case "%":
		return calcVal{val: v, dim: dimPct}, true
	case "em":
		return calcVal{val: v, dim: dimEm}, true
	case "rem":
		return calcVal{val: v, dim: dimRem}, true
	case "deg":
		return calcVal{val: v, dim: dimDeg}, true
	case "rad":
		return calcVal{val: v * 180.0 / math.Pi, dim: dimDeg}, true
	case "grad":
		return calcVal{val: v * 0.9, dim: dimDeg}, true
	case "turn":
		return calcVal{val: v * 360.0, dim: dimDeg}, true
	case "s":
		return calcVal{val: v, dim: dimSec}, true
	case "ms":
		return calcVal{val: v * 0.001, dim: dimSec}, true
	default:
		for _, u := range absoluteUnits {
			if unit == u.name {
				return calcVal{val: v * u.px, dim: dimPx}, true
			}
		}
		return calcVal{}, false
	}
}
