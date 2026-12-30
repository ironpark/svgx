// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"math"
	"strconv"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

func transformHasPercent(v svganim.Value) bool {
	if v.Kind != svganim.ValTransformList {
		return false
	}
	for _, fn := range v.Xf {
		if fn.Op == svganim.TfTranslate {
			if fn.Units[0] == svganim.UnitPct || fn.Units[1] == svganim.UnitPct {
				return true
			}
		}
	}
	return false
}

// parseTransformCSSRef parses SVG/CSS 2D transform lists including angle/px/% units
// and 3D translation/scale (ignoring z), resolving % lengths against (refW, refH).
func parseTransformCSSRef(v string, refW, refH float64) (rasterx.Matrix2D, error) {
	m := rasterx.Identity
	v = strings.TrimSpace(v)
	if v == "" || strings.EqualFold(v, "none") {
		return m, nil
	}
	for len(v) > 0 {
		openIdx := strings.IndexByte(v, '(')
		if openIdx < 0 {
			return m, errParamMismatch
		}
		closeIdx := -1
		depth := 1
		for i := openIdx + 1; i < len(v); i++ {
			switch v[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					closeIdx = i
				}
			}
			if closeIdx >= 0 {
				break
			}
		}
		if closeIdx < 0 {
			return m, errParamMismatch
		}
		fnName := strings.ToLower(strings.TrimSpace(v[:openIdx]))
		fnName = strings.TrimSpace(strings.TrimLeft(fnName, ","))
		argsStr := strings.TrimSpace(v[openIdx+1 : closeIdx])
		v = strings.TrimSpace(v[closeIdx+1:])
		if argsStr == "" {
			return m, errParamMismatch
		}
		args := splitTopLevel(argsStr)
		switch fnName {
		case "translate":
			if len(args) != 1 && len(args) != 2 {
				return m, errParamMismatch
			}
			tx, err := parseLengthRef(args[0], refW)
			if err != nil {
				return m, err
			}
			var ty float64
			if len(args) == 2 {
				ty, err = parseLengthRef(args[1], refH)
				if err != nil {
					return m, err
				}
			}
			m = m.Translate(tx, ty)
		case "translatex":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			tx, err := parseLengthRef(args[0], refW)
			if err != nil {
				return m, err
			}
			m = m.Translate(tx, 0)
		case "translatey":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			ty, err := parseLengthRef(args[0], refH)
			if err != nil {
				return m, err
			}
			m = m.Translate(0, ty)
		case "translate3d":
			if len(args) != 3 {
				return m, errParamMismatch
			}
			tx, err := parseLengthRef(args[0], refW)
			if err != nil {
				return m, err
			}
			ty, err := parseLengthRef(args[1], refH)
			if err != nil {
				return m, err
			}
			if _, err := parseLengthRef(args[2], 0); err != nil {
				return m, err
			}
			m = m.Translate(tx, ty)
		case "scale":
			if len(args) != 1 && len(args) != 2 {
				return m, errParamMismatch
			}
			sx, err := parseScaleArg(args[0])
			if err != nil {
				return m, err
			}
			sy := sx
			if len(args) == 2 {
				sy, err = parseScaleArg(args[1])
				if err != nil {
					return m, err
				}
			}
			m = m.Scale(sx, sy)
		case "scalex":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			sx, err := parseScaleArg(args[0])
			if err != nil {
				return m, err
			}
			m = m.Scale(sx, 1)
		case "scaley":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			sy, err := parseScaleArg(args[0])
			if err != nil {
				return m, err
			}
			m = m.Scale(1, sy)
		case "scale3d":
			if len(args) != 3 {
				return m, errParamMismatch
			}
			sx, err := parseScaleArg(args[0])
			if err != nil {
				return m, err
			}
			sy, err := parseScaleArg(args[1])
			if err != nil {
				return m, err
			}
			if _, err := parseScaleArg(args[2]); err != nil {
				return m, err
			}
			m = m.Scale(sx, sy)
		case "rotate", "rotatez":
			if len(args) != 1 && len(args) != 3 {
				return m, errParamMismatch
			}
			rad, err := parseAngleRad(args[0])
			if err != nil {
				return m, err
			}
			if len(args) == 1 {
				m = m.Rotate(rad)
			} else {
				cx, err1 := parseLengthRef(args[1], refW)
				cy, err2 := parseLengthRef(args[2], refH)
				if err1 != nil || err2 != nil {
					return m, errParamMismatch
				}
				m = m.Translate(cx, cy).Rotate(rad).Translate(-cx, -cy)
			}
		case "skewx":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			rad, err := parseAngleRad(args[0])
			if err != nil {
				return m, err
			}
			m = m.SkewX(rad)
		case "skewy":
			if len(args) != 1 {
				return m, errParamMismatch
			}
			rad, err := parseAngleRad(args[0])
			if err != nil {
				return m, err
			}
			m = m.SkewY(rad)
		case "skew":
			if len(args) != 1 && len(args) != 2 {
				return m, errParamMismatch
			}
			rx, err := parseAngleRad(args[0])
			if err != nil {
				return m, err
			}
			m = m.SkewX(rx)
			if len(args) == 2 {
				ry, err := parseAngleRad(args[1])
				if err != nil {
					return m, err
				}
				m = m.SkewY(ry)
			}
		case "matrix":
			if len(args) != 6 {
				return m, errParamMismatch
			}
			var vals [6]float64
			for i := range 6 {
				f, err := parseFloat(args[i], 64)
				if err != nil {
					return m, err
				}
				vals[i] = f
			}
			m = m.Mult(rasterx.Matrix2D{
				A: vals[0], B: vals[1], C: vals[2], D: vals[3], E: vals[4], F: vals[5],
			})
		default:
			return m, errParamMismatch
		}
	}
	return m, nil
}

func parseLengthRef(s string, refSize float64) (float64, error) {
	s = strings.TrimSpace(s)
	if before, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(before), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, errParamMismatch
		}
		return (f / 100) * refSize, nil
	}
	f, err := parseLength(s, lengthCtx{vw: refSize, vh: refSize, em: 16}, axisX)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errParamMismatch
	}
	return f, nil
}

func parseScaleArg(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, ")") {
		v, err := svganim.ParseValue(svganim.PropOpacity, s, svganim.SyntaxCSS)
		if err != nil || v.Kind != svganim.ValNumber || math.IsNaN(v.Num) || math.IsInf(v.Num, 0) {
			return 0, errParamMismatch
		}
		return v.Num, nil
	}
	if before, ok := strings.CutSuffix(s, "%"); ok {
		f, err := strconv.ParseFloat(strings.TrimSpace(before), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, errParamMismatch
		}
		return f / 100, nil
	}
	f, err := parseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errParamMismatch
	}
	return f, nil
}

func parseAngleRad(s string) (float64, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if strings.HasSuffix(s, ")") {
		v, err := svganim.ParseValue(svganim.PropOrient, s, svganim.SyntaxCSS)
		if err != nil || v.Kind != svganim.ValAngle {
			return 0, errParamMismatch
		}
		return v.AngleRad(), nil
	}
	switch {
	case strings.HasSuffix(s, "deg"):
		v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-3]), 64)
		return v * math.Pi / 180, err
	case strings.HasSuffix(s, "grad"):
		v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-4]), 64)
		return v * math.Pi / 200, err
	case strings.HasSuffix(s, "turn"):
		v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-4]), 64)
		return v * 2 * math.Pi, err
	case strings.HasSuffix(s, "rad"):
		return strconv.ParseFloat(strings.TrimSpace(s[:len(s)-3]), 64)
	default:
		v, err := strconv.ParseFloat(s, 64)
		return v * math.Pi / 180, err
	}
}

func splitTopLevelSpace(s string) []string {
	if !strings.ContainsRune(s, '(') {
		return strings.Fields(s)
	}
	var out []string
	depth := 0
	start := -1
	for i := 0; i <= len(s); i++ {
		sep := i == len(s)
		if !sep {
			switch s[i] {
			case '(':
				depth++
			case ')':
				if depth > 0 {
					depth--
				}
			case ' ', '\t', '\n', '\r', '\f':
				sep = depth == 0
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

func parseTransformOrigin(raw string) ([2]svganim.OriginAxis, bool) {
	fields := splitTopLevelSpace(strings.ToLower(raw))
	if len(fields) == 0 {
		return [2]svganim.OriginAxis{}, false
	}
	// Ignore 3rd value (Z axis in 3D CSS transforms).
	if len(fields) > 2 {
		fields = fields[:2]
	}
	if len(fields) == 1 {
		switch fields[0] {
		case "left":
			return [2]svganim.OriginAxis{{Val: 0, Unit: svganim.UnitPct}, {Val: 50, Unit: svganim.UnitPct}}, true
		case "right":
			return [2]svganim.OriginAxis{{Val: 100, Unit: svganim.UnitPct}, {Val: 50, Unit: svganim.UnitPct}}, true
		case "center":
			return [2]svganim.OriginAxis{{Val: 50, Unit: svganim.UnitPct}, {Val: 50, Unit: svganim.UnitPct}}, true
		case "top":
			return [2]svganim.OriginAxis{{Val: 50, Unit: svganim.UnitPct}, {Val: 0, Unit: svganim.UnitPct}}, true
		case "bottom":
			return [2]svganim.OriginAxis{{Val: 50, Unit: svganim.UnitPct}, {Val: 100, Unit: svganim.UnitPct}}, true
		default:
			ax, ok := parseOriginAxis(fields[0])
			if !ok {
				return [2]svganim.OriginAxis{}, false
			}
			return [2]svganim.OriginAxis{ax, {Val: 50, Unit: svganim.UnitPct}}, true
		}
	}
	f0, f1 := fields[0], fields[1]
	// Reorder if first is vertical keyword or second is horizontal keyword.
	if f0 == "top" || f0 == "bottom" || f1 == "left" || f1 == "right" {
		f0, f1 = f1, f0
	}
	x, okX := parseOriginAxisX(f0)
	y, okY := parseOriginAxisY(f1)
	if !okX || !okY {
		return [2]svganim.OriginAxis{}, false
	}
	return [2]svganim.OriginAxis{x, y}, true
}

func parseOriginAxisX(tok string) (svganim.OriginAxis, bool) {
	switch tok {
	case "left":
		return svganim.OriginAxis{Val: 0, Unit: svganim.UnitPct}, true
	case "center":
		return svganim.OriginAxis{Val: 50, Unit: svganim.UnitPct}, true
	case "right":
		return svganim.OriginAxis{Val: 100, Unit: svganim.UnitPct}, true
	default:
		return parseOriginAxis(tok)
	}
}

func parseOriginAxisY(tok string) (svganim.OriginAxis, bool) {
	switch tok {
	case "top":
		return svganim.OriginAxis{Val: 0, Unit: svganim.UnitPct}, true
	case "center":
		return svganim.OriginAxis{Val: 50, Unit: svganim.UnitPct}, true
	case "bottom":
		return svganim.OriginAxis{Val: 100, Unit: svganim.UnitPct}, true
	default:
		return parseOriginAxis(tok)
	}
}

func parseOriginAxis(tok string) (svganim.OriginAxis, bool) {
	if before, ok := strings.CutSuffix(tok, "%"); ok {
		v, err := strconv.ParseFloat(before, 64)
		if err != nil {
			return svganim.OriginAxis{}, false
		}
		return svganim.OriginAxis{Val: v, Unit: svganim.UnitPct}, true
	}
	v, err := parseLength(tok, lengthCtx{em: 16}, axisX)
	if err != nil {
		return svganim.OriginAxis{}, false
	}
	return svganim.OriginAxis{Val: v, Unit: svganim.UnitPx}, true
}

func parseTransformBox(raw string) (transformBoxKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "view-box":
		return tbViewBox, true
	case "fill-box", "content-box":
		return tbFillBox, true
	case "stroke-box", "border-box":
		return tbStrokeBox, true
	default:
		return tbViewBox, false
	}
}
