// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package fx

import "math"

// Vec is a place or a direction.
type Vec [3]float64

func (a Vec) dot(b Vec) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2])
}

// Unit is a at length 1.
func (a Vec) Unit() Vec {
	l := math.Sqrt(a.dot(a))
	if l == 0 {
		return a
	}
	return Vec{a[0] / l, a[1] / l, a[2] / l}
}

// Light is a light source and the surface it falls on, in pixels.
type Light struct {
	Specular bool
	// Surface is the height of the surface where alpha is 1.
	Surface  float64
	K        float64 // diffuseConstant or specularConstant
	Exponent float64 // specularExponent
	Color    [3]float64

	Distant   bool
	Dir       Vec // toward a distant light
	Pos       Vec // of a point light or a spotlight
	Spot      bool
	At        Vec     // from a spotlight toward what it points at, at length 1
	SpotExp   float64 // its specularExponent
	ConeCos   float64 // the cosine of its limitingConeAngle
	ConeLimit bool
}

// Lit is the light on the surface b's alpha makes.
func (b *Buf) Lit(l *Light) *Buf {
	out := New(b.W, b.H)
	alpha := func(x, y int) float64 {
		x, y = max(0, min(x, b.W-1)), max(0, min(y, b.H-1))
		return float64(b.Pix[4*(b.W*y+x)+3]) / 0xffff
	}
	for y := range b.H {
		for x := range b.W {
			// Sobel's kernels; at the edges the pixels there are repeated.
			a00, a10, a20 := alpha(x-1, y-1), alpha(x, y-1), alpha(x+1, y-1)
			a01, a21 := alpha(x-1, y), alpha(x+1, y)
			a02, a12, a22 := alpha(x-1, y+1), alpha(x, y+1), alpha(x+1, y+1)
			nx := (a20 + 2*a21 + a22) - (a00 + 2*a01 + a02)
			ny := (a02 + 2*a12 + a22) - (a00 + 2*a10 + a20)
			n := Vec{-l.Surface * nx / 4, -l.Surface * ny / 4, 1}.Unit()
			dir := l.Dir
			strength := 1.0
			if !l.Distant {
				dir = Vec{l.Pos[0] - float64(x) - 0.5, l.Pos[1] - float64(y) - 0.5, l.Pos[2] - float64(l.Surface*alpha(x, y))}.Unit()
				if l.Spot {
					c := -dir.dot(l.At)
					if c <= 0 || l.ConeLimit && c < l.ConeCos {
						strength = 0
					} else {
						strength = math.Pow(c, l.SpotExp)
					}
				}
			}
			var k float64
			if l.Specular {
				h := Vec{dir[0], dir[1], dir[2] + 1}.Unit()
				k = l.K * math.Pow(max(0, n.dot(h)), l.Exponent) * strength
			} else {
				k = l.K * max(0, n.dot(dir)) * strength
			}
			o := out.Pix[4*(b.W*y+x):]
			var top uint16
			for c := range 3 {
				o[c] = Unit16(k * l.Color[c])
				top = max(top, o[c])
			}
			o[3] = 0xffff
			if l.Specular {
				o[3] = top
			}
		}
	}
	return out
}
