// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"image"
	"math"
)

// BlendMode is how a group's colors mix with those under them, one of the
// modes of CSS Compositing and Blending.
type BlendMode uint8

// The blend modes, in the order of their specification.
const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
	BlendPlusLighter
)

var blendNames = [...]string{
	"normal", "multiply", "screen", "overlay", "darken", "lighten", "color-dodge", "color-burn",
	"hard-light", "soft-light", "difference", "exclusion", "hue", "saturation", "color", "luminosity",
	"plus-lighter",
}

// ParseBlendMode returns the blend mode CSS calls name.
func ParseBlendMode(name string) (BlendMode, bool) {
	for i, n := range blendNames {
		if n == name {
			return BlendMode(i), true
		}
	}
	return BlendNormal, false
}

// CompositeBlendAt is CompositeOverAt with src's colors mixed with dst's by
// mode where both are.
func CompositeBlendAt(dst, src *image.RGBA, opacity float64, mask *image.Alpha, maskOffset image.Point, mode BlendMode) {
	if mode == BlendNormal {
		CompositeOverAt(dst, src, opacity, mask, image.Rectangle{}, maskOffset)
		return
	}
	if dst == nil || src == nil || !(opacity > 0) {
		return
	}
	opacity = min(opacity, 1)
	r := dst.Rect.Intersect(src.Rect)
	if mask != nil {
		r = r.Intersect(mask.Rect.Add(maskOffset))
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		d := dst.Pix[dst.PixOffset(r.Min.X, y):]
		s := src.Pix[src.PixOffset(r.Min.X, y):]
		for x := range r.Dx() {
			sp, dp := s[4*x:4*x+4:4*x+4], d[4*x:4*x+4:4*x+4]
			if sp[3] == 0 {
				continue
			}
			k := opacity / 255
			if mask != nil {
				k = k * float64(mask.Pix[mask.PixOffset(r.Min.X+x-maskOffset.X, y-maskOffset.Y)]) / 255
			}
			var cs, cb [4]float64
			for i := range 4 {
				cs[i] = float64(sp[i]) * k
				cb[i] = float64(dp[i]) / 255
			}
			out := BlendPixel(cb, cs, mode)
			for i := range 4 {
				dp[i] = uint8(float64(out[i]*255) + 0.5)
			}
		}
	}
}

// BlendPixel composites the premultiplied color cs over cb, mixed by mode.
func BlendPixel(cb, cs [4]float64, mode BlendMode) (out [4]float64) {
	as, ab := cs[3], cb[3]
	if mode == BlendPlusLighter {
		for i := range 4 {
			out[i] = min(cs[i]+cb[i], 1)
		}
		return out
	}
	out[3] = as + ab - float64(as*ab)
	if as <= 0 {
		return cb
	}
	if ab <= 0 {
		return cs
	}
	s := [3]float64{min(cs[0]/as, 1), min(cs[1]/as, 1), min(cs[2]/as, 1)}
	b := [3]float64{min(cb[0]/ab, 1), min(cb[1]/ab, 1), min(cb[2]/ab, 1)}
	m := mix(b, s, mode)
	both := as * ab
	for i := range 3 {
		v := float64(cs[i]*(1-ab)) + float64(cb[i]*(1-as)) + float64(both*m[i])
		out[i] = max(0, min(v, out[3]))
	}
	return out
}

// mix is the mode's function of the backdrop's color b and the source's s.
func mix(b, s [3]float64, mode BlendMode) (m [3]float64) {
	switch mode {
	case BlendHue:
		return setLum(setSat(s, sat(b)), lum(b))
	case BlendSaturation:
		return setLum(setSat(b, sat(s)), lum(b))
	case BlendColor:
		return setLum(s, lum(b))
	case BlendLuminosity:
		return setLum(b, lum(s))
	}
	for i := range 3 {
		m[i] = mixChannel(b[i], s[i], mode)
	}
	return m
}

func mixChannel(b, s float64, mode BlendMode) float64 {
	switch mode {
	case BlendMultiply:
		return b * s
	case BlendScreen:
		return b + s - float64(b*s)
	case BlendOverlay:
		return mixChannel(s, b, BlendHardLight)
	case BlendDarken:
		return min(b, s)
	case BlendLighten:
		return max(b, s)
	case BlendColorDodge:
		if b == 0 {
			return 0
		} else if s >= 1 {
			return 1
		}
		return min(1, b/(1-s))
	case BlendColorBurn:
		if b >= 1 {
			return 1
		} else if s <= 0 {
			return 0
		}
		return 1 - min(1, (1-b)/s)
	case BlendHardLight:
		if s <= 0.5 {
			return b * 2 * s
		}
		return mixChannel(b, 2*s-1, BlendScreen)
	case BlendSoftLight:
		if s <= 0.5 {
			return b - float64(float64((1-2*s)*b)*(1-b))
		}
		d := math.Sqrt(b)
		if b <= 0.25 {
			d = float64((float64((float64(16*b)-12)*b) + 4) * b)
		}
		return b + float64((2*s-1)*(d-b))
	case BlendDifference:
		return math.Abs(b - s)
	case BlendExclusion:
		return b + s - float64(2*b*s)
	}
	return s
}

func lum(c [3]float64) float64 {
	return float64(0.3*c[0]) + float64(0.59*c[1]) + float64(0.11*c[2])
}

func sat(c [3]float64) float64 {
	return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2])
}

func setLum(c [3]float64, l float64) [3]float64 {
	d := l - lum(c)
	for i := range c {
		c[i] += d
	}
	l = lum(c)
	if n := min(c[0], c[1], c[2]); n < 0 {
		for i := range c {
			c[i] = l + float64((c[i]-l)*l)/(l-n)
		}
	}
	if x := max(c[0], c[1], c[2]); x > 1 {
		for i := range c {
			c[i] = l + float64((c[i]-l)*(1-l))/(x-l)
		}
	}
	return c
}

func setSat(c [3]float64, s float64) [3]float64 {
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	if hi <= lo {
		return [3]float64{}
	}
	for i := range c {
		c[i] = float64((c[i]-lo)*s) / (hi - lo)
	}
	return c
}

// AlphaOf copies the alpha of packed RGBA pixels into dst.
func AlphaOf(dst, srcRGBA []uint8) {
	for i := range dst {
		dst[i] = srcRGBA[4*i+3]
	}
}
