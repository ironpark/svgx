// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

type easingKind uint8

const (
	easeLinear easingKind = iota
	easeCubicBezier
	easeSteps
	easeLinearStops
)

type stepPos uint8

const (
	stepJumpEnd stepPos = iota
	stepJumpStart
	stepJumpNone
	stepJumpBoth
)

type linearStop struct {
	input  float64
	output float64
}

type easing struct {
	kind    easingKind
	x1, y1  float64
	x2, y2  float64
	steps   int
	stepPos stepPos
	stops   []linearStop
}

var (
	easingLinear    = easing{kind: easeLinear}
	easingEase      = easing{kind: easeCubicBezier, x1: 0.25, y1: 0.1, x2: 0.25, y2: 1.0}
	easingEaseIn    = easing{kind: easeCubicBezier, x1: 0.42, y1: 0.0, x2: 1.0, y2: 1.0}
	easingEaseOut   = easing{kind: easeCubicBezier, x1: 0.0, y1: 0.0, x2: 0.58, y2: 1.0}
	easingEaseInOut = easing{kind: easeCubicBezier, x1: 0.42, y1: 0.0, x2: 0.58, y2: 1.0}
	easingStepStart = easing{kind: easeSteps, steps: 1, stepPos: stepJumpStart}
	easingStepEnd   = easing{kind: easeSteps, steps: 1, stepPos: stepJumpEnd}
)

// parseCSSEasing parses a CSS animation-timing-function value.
func parseCSSEasing(raw string) (easing, error) {
	s := strings.TrimSpace(raw)
	low := strings.ToLower(s)
	switch low {
	case "linear":
		return easingLinear, nil
	case "ease":
		return easingEase, nil
	case "ease-in":
		return easingEaseIn, nil
	case "ease-out":
		return easingEaseOut, nil
	case "ease-in-out":
		return easingEaseInOut, nil
	case "step-start":
		return easingStepStart, nil
	case "step-end":
		return easingStepEnd, nil
	}

	open := strings.IndexByte(low, '(')
	if open < 0 || !strings.HasSuffix(low, ")") {
		return easing{}, errors.New("invalid easing: " + raw)
	}
	fn := strings.TrimSpace(low[:open])
	inner := strings.TrimSpace(s[open+1 : len(s)-1])

	switch fn {
	case "cubic-bezier":
		parts := strings.Split(inner, ",")
		if len(parts) != 4 {
			return easing{}, errors.New("cubic-bezier requires 4 arguments")
		}
		var nums [4]float64
		for i, p := range parts {
			v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return easing{}, errors.New("invalid cubic-bezier argument")
			}
			nums[i] = v
		}
		return easing{
			kind: easeCubicBezier,
			x1:   clamp01(nums[0]),
			y1:   nums[1],
			x2:   clamp01(nums[2]),
			y2:   nums[3],
		}, nil

	case "steps":
		parts := strings.Split(inner, ",")
		if len(parts) < 1 || len(parts) > 2 {
			return easing{}, errors.New("steps requires 1 or 2 arguments")
		}
		n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || n < 1 {
			return easing{}, errors.New("steps count must be integer >= 1")
		}
		pos := stepJumpEnd
		if len(parts) == 2 {
			switch strings.ToLower(strings.TrimSpace(parts[1])) {
			case "jump-start", "start":
				pos = stepJumpStart
			case "jump-end", "end":
				pos = stepJumpEnd
			case "jump-none":
				if n < 2 {
					return easing{}, errors.New("steps(n, jump-none) requires n >= 2")
				}
				pos = stepJumpNone
			case "jump-both":
				pos = stepJumpBoth
			default:
				return easing{}, errors.New("invalid steps position: " + parts[1])
			}
		}
		return easing{kind: easeSteps, steps: n, stepPos: pos}, nil

	case "linear":
		return parseLinearEasing(inner)

	default:
		return easing{}, errors.New("unknown easing function: " + fn)
	}
}

// parseKeySplines parses a SMIL keySplines attribute (semicolon-separated 4-tuples in [0, 1]).
func parseKeySplines(raw string) ([]easing, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty keySplines")
	}
	groups := splitSemicolonTrimmed(s)
	if len(groups) == 0 {
		return nil, errors.New("empty keySplines")
	}
	out := make([]easing, 0, len(groups))
	for _, g := range groups {
		fields := splitSpaceOrComma(g)
		if len(fields) != 4 {
			return nil, errors.New("keySplines group must have 4 numbers")
		}
		var v [4]float64
		for i, f := range fields {
			n, err := strconv.ParseFloat(f, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1 {
				return nil, errors.New("keySplines values must be in [0, 1]")
			}
			v[i] = n
		}
		out = append(out, easing{
			kind: easeCubicBezier,
			x1:   v[0],
			y1:   v[1],
			x2:   v[2],
			y2:   v[3],
		})
	}
	return out, nil
}

// eval evaluates the easing curve at progress t in [0, 1].
func (e easing) eval(t float64) float64 {
	switch e.kind {
	case easeLinear:
		return t
	case easeSteps:
		return e.evalSteps(t)
	case easeCubicBezier:
		return e.evalCubicBezier(t)
	case easeLinearStops:
		return e.evalLinearStops(t)
	default:
		return t
	}
}

// parseLinearEasing parses a CSS Easing Level 2 linear() stop list:
// e.g. linear(0, 0.25 75%, 1) or linear(0, 0.5 25% 75%, 1).
func parseLinearEasing(inner string) (easing, error) {
	if inner == "" {
		return easing{}, errors.New("linear() requires at least 2 stops")
	}
	parts := strings.Split(inner, ",")
	stops := make([]linearStop, 0, len(parts))
	hasInput := make([]bool, 0, len(parts))
	for _, raw := range parts {
		fields := strings.Fields(raw)
		if len(fields) < 1 || len(fields) > 3 {
			return easing{}, errors.New("invalid linear() stop: " + raw)
		}
		out, err := strconv.ParseFloat(fields[0], 64)
		if err != nil || math.IsNaN(out) || math.IsInf(out, 0) {
			return easing{}, errors.New("invalid linear() output value: " + fields[0])
		}
		if len(fields) == 1 {
			stops = append(stops, linearStop{output: out})
			hasInput = append(hasInput, false)
			continue
		}
		for _, pctStr := range fields[1:] {
			if !strings.HasSuffix(pctStr, "%") {
				return easing{}, errors.New("invalid linear() stop position: " + pctStr)
			}
			pct, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(pctStr, "%")), 64)
			if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) {
				return easing{}, errors.New("invalid linear() stop position: " + pctStr)
			}
			stops = append(stops, linearStop{input: pct / 100.0, output: out})
			hasInput = append(hasInput, true)
		}
	}
	if len(stops) < 2 {
		return easing{}, errors.New("linear() requires at least 2 stops")
	}
	if !hasInput[0] {
		stops[0].input = 0
		hasInput[0] = true
	}
	if !hasInput[len(stops)-1] {
		stops[len(stops)-1].input = 1
		hasInput[len(stops)-1] = true
	}
	// Make input positions monotonically non-decreasing (running max).
	largest := stops[0].input
	for i := range stops {
		if hasInput[i] {
			if stops[i].input < largest {
				stops[i].input = largest
			} else {
				largest = stops[i].input
			}
		}
	}
	// Linearly fill missing intermediate stop positions.
	i := 0
	for i < len(stops)-1 {
		if !hasInput[i+1] {
			j := i + 1
			for j < len(stops) && !hasInput[j] {
				j++
			}
			startIn, endIn := stops[i].input, stops[j].input
			span := float64(j - i)
			for k := i + 1; k < j; k++ {
				stops[k].input = startIn + (endIn-startIn)*(float64(k-i)/span)
			}
			i = j
		} else {
			i++
		}
	}
	return easing{kind: easeLinearStops, stops: stops}, nil
}

func (e easing) evalLinearStops(t float64) float64 {
	stops := e.stops
	n := len(stops)
	if n == 0 {
		return t
	}
	if n == 1 {
		return stops[0].output
	}
	if t < stops[0].input {
		if dx := stops[1].input - stops[0].input; dx > 1e-12 {
			return stops[0].output + (t-stops[0].input)*(stops[1].output-stops[0].output)/dx
		}
		return stops[0].output
	}
	if t >= stops[n-1].input {
		if dx := stops[n-1].input - stops[n-2].input; dx > 1e-12 {
			return stops[n-1].output + (t-stops[n-1].input)*(stops[n-1].output-stops[n-2].output)/dx
		}
		return stops[n-1].output
	}
	for i := 0; i < n-1; i++ {
		a, b := stops[i], stops[i+1]
		if t >= a.input && t < b.input {
			dx := b.input - a.input
			if dx <= 1e-12 {
				return b.output
			}
			return a.output + (b.output-a.output)*((t-a.input)/dx)
		}
	}
	return stops[n-1].output
}

func (e easing) evalSteps(t float64) float64 {
	n := e.steps
	if n <= 0 {
		return t
	}
	if t < 0 {
		return 0
	}
	jumps := n
	switch e.stepPos {
	case stepJumpNone:
		jumps = max(n-1, 1)
	case stepJumpBoth:
		jumps = n + 1
	}

	cur := math.Floor(t * float64(n))
	if e.stepPos == stepJumpStart || e.stepPos == stepJumpBoth {
		cur += 1
	}
	if cur < 0 {
		cur = 0
	}
	if cur > float64(jumps) {
		cur = float64(jumps)
	}
	return cur / float64(jumps)
}

func (e easing) evalCubicBezier(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	if e.x1 == e.y1 && e.x2 == e.y2 {
		return t
	}

	cx := 3 * e.x1
	bx := 3*(e.x2-e.x1) - cx
	ax := 1 - cx - bx

	cy := 3 * e.y1
	by := 3*(e.y2-e.y1) - cy
	ay := 1 - cy - by

	sampleX := func(u float64) float64 { return ((ax*u+bx)*u + cx) * u }
	sampleDX := func(u float64) float64 { return (3*ax*u+2*bx)*u + cx }
	sampleY := func(u float64) float64 { return ((ay*u+by)*u + cy) * u }

	// Newton-Raphson first
	u := t
	converged := false
	for range 8 {
		err := sampleX(u) - t
		if math.Abs(err) < 1e-7 {
			converged = true
			break
		}
		dx := sampleDX(u)
		if math.Abs(dx) < 1e-6 {
			break
		}
		next := u - err/dx
		if next < 0 || next > 1 {
			break
		}
		u = next
	}

	// Bisection fallback for guaranteed convergence
	if !converged {
		lo, hi := 0.0, 1.0
		u = t
		for range 60 {
			x := sampleX(u)
			if math.Abs(x-t) < 1e-7 || hi-lo < 1e-12 {
				break
			}
			if x < t {
				lo = u
			} else {
				hi = u
			}
			u = 0.5 * (lo + hi)
		}
	}

	return sampleY(u)
}

// nextStepBoundary returns the next progress boundary strictly > t in (0, 1] for stepped easings.
func (e easing) nextStepBoundary(t float64) (float64, bool) {
	if e.kind != easeSteps || e.steps <= 0 {
		return 0, false
	}
	if t >= 1 {
		return 0, false
	}
	if t < 0 {
		return 0, true
	}
	n := float64(e.steps)
	next := (math.Floor(t*n+1e-12) + 1) / n
	if next > 1 {
		next = 1
	}
	return next, true
}

// prevStepBoundary returns the next step boundary strictly < t in [0, 1) when moving in reverse.
func (e easing) prevStepBoundary(t float64) (float64, bool) {
	if e.kind != easeSteps || e.steps <= 0 {
		return 0, false
	}
	if t <= 0 {
		return 0, false
	}
	if t > 1 {
		return 1, true
	}
	n := float64(e.steps)
	prev := (math.Ceil(t*n-1e-12) - 1) / n
	if prev < 0 {
		prev = 0
	}
	return prev, true
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func splitSemicolonTrimmed(s string) []string {
	raw := strings.Split(s, ";")
	out := make([]string, 0, len(raw))
	for i, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" && i == len(raw)-1 {
			continue
		}
		out = append(out, p)
	}
	return out
}

func splitSpaceOrComma(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}
