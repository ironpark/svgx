// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"

	"github.com/ironpark/svgx/internal/svganim"
)

// parseSVGColorNum reads the SVG color string e.g. #FBD9BD
func parseSVGColorNum(colorStr string) (r, g, b uint8, err error) {
	colorStr = strings.TrimPrefix(colorStr, "#")
	var t uint64
	if len(colorStr) != 6 {
		if len(colorStr) != 3 {
			err = fmt.Errorf("color string %s is not length 3 or 6 as required by SVG specification",
				colorStr)
			return
		}
		// SVG specs say duplicate characters in case of 3 digit hex number
		colorStr = string([]byte{colorStr[0], colorStr[0],
			colorStr[1], colorStr[1], colorStr[2], colorStr[2]})
	}
	for _, v := range []struct {
		c *uint8
		s string
	}{
		{&r, colorStr[0:2]},
		{&g, colorStr[2:4]},
		{&b, colorStr[4:6]}} {
		t, err = strconv.ParseUint(v.s, 16, 8)
		if err != nil {
			return
		}
		*v.c = uint8(t)
	}
	return
}

// parseSVGColor parses an SVG color string in all forms
// including all SVG1.1 names, obtained from the image.colornames package
func parseSVGColor(colorStr string) (color.Color, error) {
	v := strings.ToLower(strings.TrimSpace(colorStr))
	if strings.HasPrefix(v, "url(") {
		return nil, fmt.Errorf("svgx: unresolved paint server %q", colorStr)
	}
	switch v {
	case "none", "":
		// nil signals that the function (fill or stroke) is off;
		// not the same as black
		return nil, nil
	default:
		cn, ok := colornames.Map[v]
		if ok {
			return color.NRGBA(cn), nil
		}
	}
	if cStr, ok := strings.CutPrefix(v, "rgb("); ok {
		cStr, ok = strings.CutSuffix(cStr, ")")
		if !ok {
			return color.NRGBA{}, errParamMismatch
		}
		vals := strings.Split(cStr, ",")
		if len(vals) != 3 {
			return color.NRGBA{}, errParamMismatch
		}
		var cvals [3]uint8
		var err error
		for i := range cvals {
			cvals[i], err = parseColorValue(vals[i])
			if err != nil {
				return nil, err
			}
		}
		return color.NRGBA{cvals[0], cvals[1], cvals[2], 0xFF}, nil
	}

	if cStr, ok := strings.CutPrefix(v, "hsl("); ok {
		cStr, ok = strings.CutSuffix(cStr, ")")
		if !ok {
			return color.NRGBA{}, errParamMismatch
		}
		vals := strings.Split(cStr, ",")
		if len(vals) != 3 {
			return color.NRGBA{}, errParamMismatch
		}

		H, err := strconv.ParseFloat(strings.TrimSpace(vals[0]), 64)
		if err != nil || math.IsNaN(H) || math.IsInf(H, 0) {
			return color.NRGBA{}, fmt.Errorf("invalid hue in hsl: '%s' (%v)", vals[0], err)
		}
		H = math.Mod(H, 360)
		if H < 0 {
			H += 360
		}

		S, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(vals[1]), "%"), 64)
		if err != nil || math.IsNaN(S) || math.IsInf(S, 0) {
			return color.NRGBA{}, fmt.Errorf("invalid saturation in hsl: '%s' (%v)", vals[1], err)
		}
		S = max(0, min(S/100, 1))

		L, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(vals[2]), "%"), 64)
		if err != nil || math.IsNaN(L) || math.IsInf(L, 0) {
			return color.NRGBA{}, fmt.Errorf("invalid lightness in hsl: '%s' (%v)", vals[2], err)
		}
		L = max(0, min(L/100, 1))

		C := (1 - math.Abs((2*L)-1)) * S
		X := C * (1 - math.Abs(math.Mod(H/60, 2)-1))
		m := L - float64(C/2) // not fused, as on arm64

		var rp, gp, bp float64
		if H < 60 {
			rp, gp, bp = float64(C), float64(X), float64(0)
		} else if H < 120 {
			rp, gp, bp = float64(X), float64(C), float64(0)
		} else if H < 180 {
			rp, gp, bp = float64(0), float64(C), float64(X)
		} else if H < 240 {
			rp, gp, bp = float64(0), float64(X), float64(C)
		} else if H < 300 {
			rp, gp, bp = float64(X), float64(0), float64(C)
		} else {
			rp, gp, bp = float64(C), float64(0), float64(X)
		}

		r := max(0, min(math.Round((rp+m)*255), 255))
		g := max(0, min(math.Round((gp+m)*255), 255))
		b := max(0, min(math.Round((bp+m)*255), 255))

		return color.NRGBA{
			uint8(r),
			uint8(g),
			uint8(b),
			0xFF,
		}, nil
	}

	if v[0] == '#' {
		r, g, b, err := parseSVGColorNum(v)
		if err != nil {
			return nil, err
		}
		return color.NRGBA{r, g, b, 0xFF}, nil
	}
	return nil, errParamMismatch
}

func parseColorValue(v string) (uint8, error) {
	v = strings.TrimSpace(v)
	if before, ok := strings.CutSuffix(v, "%"); ok {
		n, err := strconv.Atoi(strings.TrimSpace(before))
		if err != nil {
			return 0, err
		}
		n = max(0, min(n, 100))
		return uint8(n * 0xFF / 100), nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, err
	}
	n = max(0, min(n, 255))
	return uint8(n), nil
}

func parseColorFlexible(v string) (color.Color, error) {
	// Try svganim.ParseColor first (supports full CSS Color 4 once implemented).
	if c, kind, err := svganim.ParseColor(v); err == nil {
		switch kind {
		case svganim.PaintNone:
			return nil, nil
		case svganim.PaintColor:
			return rgba4ToNRGBA(c), nil
		}
	}
	lv := strings.ToLower(strings.TrimSpace(v))
	if lv == "transparent" {
		return color.NRGBA{0, 0, 0, 0}, nil
	}
	return parseSVGColor(v)
}

func rgba4ToNRGBA(c [4]float64) color.NRGBA {
	clampU8 := func(f float64) uint8 {
		if f <= 0 {
			return 0
		}
		if f >= 1 {
			return 255
		}
		return uint8(math.Round(f * 255))
	}
	return color.NRGBA{
		R: clampU8(c[0]),
		G: clampU8(c[1]),
		B: clampU8(c[2]),
		A: clampU8(c[3]),
	}
}

func colorToRGBA4(c color.Color) [4]float64 {
	n := toNRGBA(c)
	return [4]float64{
		float64(n.R) / 255,
		float64(n.G) / 255,
		float64(n.B) / 255,
		float64(n.A) / 255,
	}
}
