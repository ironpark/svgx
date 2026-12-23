// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/ironpark/svgx/internal/trig"
)

// The color functions of CSS Color 4 and 5 beside rgb() and hsl(). What they
// give is in sRGB, clipped to it.

type mat3 [9]float64

func (m *mat3) mul(v [3]float64) (o [3]float64) {
	for i := range 3 {
		o[i] = float64(m[3*i]*v[0]) + float64(m[3*i+1]*v[1]) + float64(m[3*i+2]*v[2])
	}
	return o
}

var (
	xyzToLinear = mat3{
		3.2409699419045226, -1.537383177570094, -0.4986107602930034,
		-0.9692436362808796, 1.8759675015077202, 0.04155505740717559,
		0.05563007969699366, -0.20397695888897652, 1.0569715142428786,
	}
	linearToXYZ = mat3{
		0.41239079926595934, 0.357584339383878, 0.1804807884018343,
		0.21263900587151027, 0.715168678767756, 0.07219231536073371,
		0.01933081871559182, 0.11919477979462598, 0.9505321522496607,
	}
	d50ToD65 = mat3{
		0.9554734527042182, -0.023098536874261423, 0.0632593086610217,
		-0.028369706963208136, 1.0099954580058226, 0.021041398966943008,
		0.012314001688319899, -0.020507696433477912, 1.3303659366080753,
	}
	d65ToD50 = mat3{
		1.0479298208405488, 0.022946793341019088, -0.05019222954313557,
		0.029627815688159344, 0.990434484573249, -0.01707382502938514,
		-0.009243058152591178, 0.015055144896577895, 0.7518742899580008,
	}
	p3ToXYZ = mat3{
		0.4865709486482162, 0.26566769316909306, 0.1982172852343625,
		0.2289745640697488, 0.6917385218365064, 0.079286914093745,
		0, 0.04511338185890264, 1.043944368900976,
	}
	a98ToXYZ = mat3{
		0.5766690429101305, 0.1855582379065463, 0.1882286462349947,
		0.29734497525053605, 0.6273635662554661, 0.07529145849399788,
		0.02703136138641234, 0.07068885253582723, 0.9913375368376388,
	}
	rec2020ToXYZ = mat3{
		0.6369580483012914, 0.14461690358620832, 0.1688809751641721,
		0.2627002120112671, 0.6779980715188708, 0.05930171646986196,
		0, 0.028072693049087428, 1.060985057710791,
	}
	prophotoToXYZ50 = mat3{
		0.7977604896723027, 0.13518583717574031, 0.0313493495815248,
		0.2880711282292934, 0.7118432178101014, 0.00008565396060525902,
		0, 0, 0.8251046025104601,
	}
	linearToLMS = mat3{
		0.4122214708, 0.5363325363, 0.0514459929,
		0.2119034982, 0.6806995451, 0.1073969566,
		0.0883024619, 0.2817188376, 0.6299787005,
	}
	lmsToLinear = mat3{
		4.0767416621, -3.3077115913, 0.2309699292,
		-1.2684380046, 2.6097574011, -0.3413193965,
		-0.0041960863, -0.7034186147, 1.7076147010,
	}
	lmsToOklab = mat3{
		0.2104542553, 0.7936177850, -0.0040720468,
		1.9779984951, -2.4285922050, 0.4505937099,
		0.0259040371, 0.7827717662, -0.8086757660,
	}
	oklabToLMS = mat3{
		1, 0.3963377774, 0.2158037573,
		1, -0.1055613458, -0.0638541728,
		1, -0.0894841775, -1.2914855480,
	}
)

func each(c [3]float64, f func(float64) float64) [3]float64 {
	return [3]float64{f(c[0]), f(c[1]), f(c[2])}
}

func signedPow(v, e float64) float64 { return math.Copysign(math.Pow(math.Abs(v), e), v) }

func toLinear(v float64) float64 {
	if math.Abs(v) <= 0.04045 {
		return v / 12.92
	}
	return math.Copysign(math.Pow((math.Abs(v)+0.055)/1.055, 2.4), v)
}

func fromLinear(v float64) float64 {
	if math.Abs(v) <= 0.0031308 {
		return v * 12.92
	}
	return math.Copysign(float64(1.055*math.Pow(math.Abs(v), 1/2.4))-0.055, v)
}

// labWhite is D50, which lab() is relative to.
var labWhite = [3]float64{0.3457 / 0.3585, 1, (1 - 0.3457 - 0.3585) / 0.3585}

const (
	labKappa   = 24389.0 / 27
	labEpsilon = 216.0 / 24389
)

// colorSpace is a space colors are given or mixed in. hue is the index of
// the component that is an angle, or -1.
type colorSpace struct {
	hue      int
	to, from func([3]float64) [3]float64 // sRGB, not clipped
}

func rgbSpace(m *mat3, d50 bool, decode func(float64) float64) colorSpace {
	return colorSpace{hue: -1, to: func(c [3]float64) [3]float64 {
		xyz := m.mul(each(c, decode))
		if d50 {
			xyz = d50ToD65.mul(xyz)
		}
		return each(xyzToLinear.mul(xyz), fromLinear)
	}}
}

func identity(v float64) float64 { return v }

// polar is the space s in polar coordinates: lightness, chroma, hue.
func polar(s colorSpace) colorSpace {
	return colorSpace{
		hue: 2,
		to: func(c [3]float64) [3]float64 {
			sin, cos := trig.Sincos(c[2] * math.Pi / 180)
			r := max(0, c[1])
			return s.to([3]float64{c[0], r * cos, r * sin})
		},
		from: func(c [3]float64) [3]float64 {
			c = s.from(c)
			r := math.Hypot(c[1], c[2])
			h := trig.Atan2(c[2], c[1]) * 180 / math.Pi
			if r < 1e-4 || c[0] > 1 && r < 0.02 {
				h = math.NaN() // it has none
			}
			return [3]float64{c[0], r, h}
		},
	}
}

var colorSpaces = func() map[string]colorSpace {
	xyz := colorSpace{
		hue:  -1,
		to:   func(c [3]float64) [3]float64 { return each(xyzToLinear.mul(c), fromLinear) },
		from: func(c [3]float64) [3]float64 { return linearToXYZ.mul(each(c, toLinear)) },
	}
	lab := colorSpace{
		hue: -1,
		to: func(c [3]float64) [3]float64 {
			fy := (c[0] + 16) / 116
			f := [3]float64{fy + c[1]/500, fy, fy - c[2]/200}
			var v [3]float64
			for i := range 3 {
				if v[i] = f[i] * f[i] * f[i]; v[i] <= labEpsilon {
					v[i] = (float64(116*f[i]) - 16) / labKappa
				}
				v[i] *= labWhite[i]
			}
			return xyz.to(d50ToD65.mul(v))
		},
		from: func(c [3]float64) [3]float64 {
			v := d65ToD50.mul(xyz.from(c))
			for i := range 3 {
				if v[i] /= labWhite[i]; v[i] > labEpsilon {
					v[i] = math.Cbrt(v[i])
				} else {
					v[i] = (float64(labKappa*v[i]) + 16) / 116
				}
			}
			return [3]float64{float64(116*v[1]) - 16, 500 * (v[0] - v[1]), 200 * (v[1] - v[2])}
		},
	}
	oklab := colorSpace{
		hue: -1,
		to: func(c [3]float64) [3]float64 {
			lms := each(oklabToLMS.mul(c), func(v float64) float64 { return v * v * v })
			return each(lmsToLinear.mul(lms), fromLinear)
		},
		from: func(c [3]float64) [3]float64 {
			return lmsToOklab.mul(each(linearToLMS.mul(each(c, toLinear)), math.Cbrt))
		},
	}
	hwb := colorSpace{
		hue: 0,
		to: func(c [3]float64) [3]float64 {
			w, b := c[1], c[2]
			if w+b >= 1 {
				g := w / (w + b)
				return [3]float64{g, g, g}
			}
			r, g, bl := hslToRGB(c[0], 1, 0.5)
			return each([3]float64{r, g, bl}, func(v float64) float64 { return float64(v*(1-w-b)) + w })
		},
		from: func(c [3]float64) [3]float64 {
			h := rgbHue(c)
			return [3]float64{h, min(c[0], c[1], c[2]), 1 - max(c[0], c[1], c[2])}
		},
	}
	hsl := colorSpace{
		hue: 0,
		to: func(c [3]float64) [3]float64 {
			r, g, b := hslToRGB(c[0], clamp01(c[1]), clamp01(c[2]))
			return [3]float64{r, g, b}
		},
		from: func(c [3]float64) [3]float64 {
			lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
			l, s := (lo+hi)/2, 0.0
			if hi > lo && l > 0 && l < 1 {
				s = (hi - l) / min(l, 1-l)
			}
			return [3]float64{rgbHue(c), s, l}
		},
	}
	same := func(c [3]float64) [3]float64 { return c }
	xyz50 := colorSpace{
		hue:  -1,
		to:   func(c [3]float64) [3]float64 { return xyz.to(d50ToD65.mul(c)) },
		from: func(c [3]float64) [3]float64 { return d65ToD50.mul(xyz.from(c)) },
	}
	return map[string]colorSpace{
		"srgb": {hue: -1, to: same, from: same},
		"srgb-linear": {
			hue:  -1,
			to:   func(c [3]float64) [3]float64 { return each(c, fromLinear) },
			from: func(c [3]float64) [3]float64 { return each(c, toLinear) },
		},
		"display-p3": rgbSpace(&p3ToXYZ, false, toLinear),
		"a98-rgb":    rgbSpace(&a98ToXYZ, false, func(v float64) float64 { return signedPow(v, 563.0/256) }),
		"rec2020": rgbSpace(&rec2020ToXYZ, false, func(v float64) float64 {
			const a, b = 1.09929682680944, 0.018053968510807
			if math.Abs(v) < b*4.5 {
				return v / 4.5
			}
			return math.Copysign(math.Pow((math.Abs(v)+a-1)/a, 1/0.45), v)
		}),
		"prophoto-rgb": rgbSpace(&prophotoToXYZ50, true, func(v float64) float64 {
			if math.Abs(v) <= 16.0/512 {
				return v / 16
			}
			return signedPow(v, 1.8)
		}),
		"xyz": xyz, "xyz-d65": xyz, "xyz-d50": xyz50,
		"lab": lab, "oklab": oklab, "lch": polar(lab), "oklch": polar(oklab),
		"hsl": hsl, "hwb": hwb,
	}
}()

func rgbHue(c [3]float64) float64 {
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	d := hi - lo
	if d < 1e-5 {
		return math.NaN()
	}
	var h float64
	switch hi {
	case c[0]:
		h = (c[1] - c[2]) / d
		if h < 0 {
			h += 6
		}
	case c[1]:
		h = (c[2]-c[0])/d + 2
	default:
		h = (c[0]-c[1])/d + 4
	}
	return h * 60
}

// component parses a component of a color: a number, a percentage of full,
// or none.
func component(s string, full float64) (float64, error) {
	if strings.EqualFold(s, "none") {
		return 0, nil
	}
	num, pct := strings.CutSuffix(s, "%")
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("invalid color component: " + s)
	}
	if pct {
		v = v / 100 * full
	}
	return v, nil
}

// parseColor4 parses the color functions of CSS Color 4 and 5, low being s in
// lower case. ok is false for what is none.
func parseColor4(low string) (col [4]float64, ok bool, err error) {
	name, _, isFunc := strings.Cut(low, "(")
	if !isFunc {
		c, ok := systemColors[low]
		for i := range 3 {
			col[i] = float64(c>>(16-8*i)&0xff) / 255
		}
		col[3] = 1
		return col, ok, nil
	}
	name = strings.TrimSpace(name)
	switch name {
	case "color-mix":
		col, err = colorMix(low)
		return col, true, err
	case "color":
		// The space is where a component would be: color(space a b c / d).
		inner := strings.TrimSpace(strings.TrimPrefix(low, "color("))
		i := strings.IndexAny(inner, " \t\r\n")
		if i < 0 {
			return col, true, errors.New("malformed color()")
		}
		sp, known := colorSpaces[inner[:i]]
		if !known || inner[:i] == "lab" || inner[:i] == "oklab" || sp.hue >= 0 {
			return col, true, errors.New("unknown color space: " + inner[:i])
		}
		col, err = parseIn(sp, "color("+inner[i:], [3]float64{1, 1, 1})
		return col, true, err
	case "oklab":
		col, err = parseIn(colorSpaces[name], low, [3]float64{1, 0.4, 0.4})
	case "oklch":
		col, err = parseIn(colorSpaces[name], low, [3]float64{1, 0.4, 0})
	case "lab":
		col, err = parseIn(colorSpaces[name], low, [3]float64{100, 125, 125})
	case "lch":
		col, err = parseIn(colorSpaces[name], low, [3]float64{100, 150, 0})
	case "hwb":
		col, err = parseIn(colorSpaces[name], low, [3]float64{0, 1, 1})
	default:
		return col, false, nil
	}
	return col, true, err
}

func parseIn(sp colorSpace, raw string, full [3]float64) (col [4]float64, err error) {
	if strings.Contains(raw, ",") {
		return col, errors.New("malformed color function: " + raw)
	}
	ch, alpha, err := splitColorFuncArgs(raw)
	if err != nil {
		return col, err
	}
	var c [3]float64
	for i, s := range ch {
		switch {
		case i == sp.hue && s == "none":
		case i == sp.hue:
			c[i], err = parseAngleDeg(s, true)
		case sp.hue == 0 && !strings.HasSuffix(s, "%"): // hwb's may be plain numbers
			c[i], err = component(s, 1)
			c[i] /= 100
		default:
			c[i], err = component(s, full[i])
		}
		if err != nil {
			return col, err
		}
	}
	if full[0] > 1 || full[1] < 1 { // a lightness, which has an end
		c[0] = max(0, min(c[0], max(1, full[0])))
	}
	if alpha == "none" {
		alpha = "0"
	}
	a, err := parseAlphaValue(alpha)
	if err != nil {
		return col, err
	}
	c = sp.to(c)
	return [4]float64{clamp01(c[0]), clamp01(c[1]), clamp01(c[2]), a}, nil
}

// maxColorMix bounds how long a color-mix(), which may have others in it, is.
const maxColorMix = 1024

func colorMix(raw string) (col [4]float64, err error) {
	bad := errors.New("malformed color-mix()")
	if !strings.HasSuffix(raw, ")") || len(raw) > maxColorMix {
		return col, bad
	}
	parts := splitTopLevelComma(raw[len("color-mix(") : len(raw)-1])
	if len(parts) != 3 {
		return col, bad
	}
	in := strings.Fields(parts[0])
	if len(in) < 2 || in[0] != "in" {
		return col, bad
	}
	sp, ok := colorSpaces[in[1]]
	if !ok || sp.from == nil {
		return col, bad
	}
	method := "shorter"
	if len(in) == 4 && in[3] == "hue" && sp.hue >= 0 {
		method = in[2]
	} else if len(in) != 2 {
		return col, bad
	}
	var c [2][4]float64
	pct := [2]float64{-1, -1}
	for i, p := range parts[1:] {
		p = strings.TrimSpace(p)
		// The percentage stands before or after the color.
		cut := func(s string) (float64, bool) {
			num, ok := strings.CutSuffix(s, "%")
			v, err := strconv.ParseFloat(num, 64)
			return v / 100, ok && err == nil && v >= 0 && v <= 100
		}
		if j := strings.LastIndexAny(p, " \t\n"); j >= 0 {
			if v, ok := cut(p[j+1:]); ok {
				pct[i], p = v, strings.TrimSpace(p[:j])
			}
		}
		if j := strings.IndexAny(p, " \t\n"); j >= 0 && pct[i] < 0 {
			if v, ok := cut(p[:j]); ok {
				pct[i], p = v, strings.TrimSpace(p[j:])
			}
		}
		col, kind, err := parseColorImpl(p)
		if err != nil || kind != PaintColor {
			return col, bad
		}
		c[i] = col
	}
	a, b := pct[0], pct[1]
	switch {
	case a < 0 && b < 0:
		a, b = 0.5, 0.5
	case a < 0:
		a = 1 - b
	case b < 0:
		b = 1 - a
	}
	sum := a + b
	if !(sum > 0) {
		return col, bad
	}
	a, b = a/sum, b/sum
	alpha := float64(c[0][3]*a) + float64(c[1][3]*b)
	x := sp.from([3]float64{c[0][0], c[0][1], c[0][2]})
	y := sp.from([3]float64{c[1][0], c[1][1], c[1][2]})
	var m [3]float64
	for i := range 3 {
		if i == sp.hue {
			m[i] = mixHue(x[i], y[i], b, method)
		} else if alpha > 0 {
			m[i] = (float64(x[i]*c[0][3]*a) + float64(y[i]*c[1][3]*b)) / alpha
		}
	}
	m = sp.to(m)
	return [4]float64{clamp01(m[0]), clamp01(m[1]), clamp01(m[2]), clamp01(alpha * min(sum, 1))}, nil
}

func mixHue(x, y, t float64, method string) float64 {
	switch {
	case math.IsNaN(x) && math.IsNaN(y):
		return 0
	case math.IsNaN(x):
		return y
	case math.IsNaN(y):
		return x
	}
	d := math.Mod(math.Mod(y-x, 360)+360, 360) // increasing
	switch method {
	case "decreasing":
		if d > 0 {
			d -= 360
		}
	case "longer":
		if d > 0 && d < 180 {
			d -= 360
		}
	case "increasing":
	default:
		if d > 180 {
			d -= 360
		}
	}
	return x + float64(d*t)
}

// systemColors are CSS's system colors, as they are in a light scheme.
var systemColors = map[string]uint32{
	"accentcolor": 0x0075ff, "accentcolortext": 0xffffff,
	"activetext": 0xff0000, "buttonborder": 0x000000, "buttonface": 0xefefef,
	"buttontext": 0x000000, "canvas": 0xffffff, "canvastext": 0x000000,
	"field": 0xffffff, "fieldtext": 0x000000, "graytext": 0x808080,
	"highlight": 0xb5d5ff, "highlighttext": 0x000000, "linktext": 0x0000ee,
	"mark": 0xffff00, "marktext": 0x000000, "visitedtext": 0x551a8b,
	"windowtext": 0x000000, "window": 0xffffff,
}
