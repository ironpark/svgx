// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package fx

import "math"

const (
	noiseB  = 0x100
	noiseBM = 0xff
)

// Noise is the noise of feTurbulence for a seed, as its specification
// computes it.
type Noise struct {
	lattice [2*noiseB + 2]int
	grad    [4][2*noiseB + 2][2]float64
}

// NewNoise returns the noise for seed.
func NewNoise(seed int64) *Noise {
	const m, a, q, r = 2147483647, 16807, 127773, 2836
	if seed <= 0 {
		seed = -(seed % (m - 1)) + 1
	}
	seed = min(seed, m-1)
	next := func() int64 {
		seed = a*(seed%q) - r*(seed/q)
		if seed <= 0 {
			seed += m
		}
		return seed
	}
	n := new(Noise)
	for k := range 4 {
		for i := range noiseB {
			n.lattice[i] = i
			for j := range 2 {
				n.grad[k][i][j] = float64(next()%(2*noiseB)-noiseB) / noiseB
			}
			g := &n.grad[k][i]
			s := math.Sqrt(float64(g[0]*g[0]) + float64(g[1]*g[1]))
			g[0] /= s
			g[1] /= s
		}
	}
	for i := noiseB - 1; i > 0; i-- {
		j := next() % noiseB
		n.lattice[i], n.lattice[j] = n.lattice[j], n.lattice[i]
	}
	for i := range noiseB + 2 {
		n.lattice[noiseB+i] = n.lattice[i]
		for k := range 4 {
			n.grad[k][noiseB+i] = n.grad[k][i]
		}
	}
	return n
}

type stitch struct{ w, h, wrapX, wrapY int }

func (n *Noise) noise2(ch int, x, y float64, st *stitch) float64 {
	const perlin = 4096
	t := x + perlin
	bx0 := int(t)
	bx1 := bx0 + 1
	rx0 := t - math.Trunc(t)
	rx1 := rx0 - 1
	t = y + perlin
	by0 := int(t)
	by1 := by0 + 1
	ry0 := t - math.Trunc(t)
	ry1 := ry0 - 1
	if st != nil {
		if bx0 >= st.wrapX {
			bx0 -= st.w
		}
		if bx1 >= st.wrapX {
			bx1 -= st.w
		}
		if by0 >= st.wrapY {
			by0 -= st.h
		}
		if by1 >= st.wrapY {
			by1 -= st.h
		}
	}
	bx0, bx1, by0, by1 = bx0&noiseBM, bx1&noiseBM, by0&noiseBM, by1&noiseBM
	i, j := n.lattice[bx0], n.lattice[bx1]
	b00, b10, b01, b11 := n.lattice[i+by0], n.lattice[j+by0], n.lattice[i+by1], n.lattice[j+by1]
	curve := func(t float64) float64 { return t * t * (3 - float64(2*t)) }
	lerp := func(t, a, b float64) float64 { return a + float64(t*(b-a)) }
	dot := func(b int, x, y float64) float64 {
		g := &n.grad[ch][b]
		return float64(x*g[0]) + float64(y*g[1])
	}
	sx, sy := curve(rx0), curve(ry0)
	return lerp(sy, lerp(sx, dot(b00, rx0, ry0), dot(b10, rx1, ry0)), lerp(sx, dot(b01, rx0, ry1), dot(b11, rx1, ry1)))
}

// Turbulence is what a feTurbulence is made by. Tile, where stitched, is
// the box the noise is to meet itself at the ends of.
type Turbulence struct {
	FreqX, FreqY float64
	Octaves      int
	Fractal      bool
	Stitch       bool
	TileX, TileY float64
	TileW, TileH float64
}

// At is the color, not premultiplied, of the noise at x, y in user space.
func (n *Noise) At(t *Turbulence, x, y float64) (c [4]float64) {
	fx, fy := t.FreqX, t.FreqY
	var st *stitch
	if t.Stitch {
		fit := func(f, size float64) float64 {
			if f == 0 || size <= 0 {
				return f
			}
			lo, hi := math.Floor(size*f)/size, math.Ceil(size*f)/size
			if lo > 0 && f/lo < hi/f {
				return lo
			}
			return hi
		}
		fx, fy = fit(fx, t.TileW), fit(fy, t.TileH)
		st = &stitch{w: int(float64(t.TileW*fx) + 0.5), h: int(float64(t.TileH*fy) + 0.5)}
		st.wrapX = int(float64(t.TileX*fx)) + 4096 + st.w
		st.wrapY = int(float64(t.TileY*fy)) + 4096 + st.h
	}
	for ch := range 4 {
		vx, vy, ratio, sum := float64(x*fx), float64(y*fy), 1.0, 0.0
		var s *stitch
		if st != nil {
			cp := *st
			s = &cp
		}
		for range t.Octaves {
			v := n.noise2(ch, vx, vy, s)
			if !t.Fractal {
				v = math.Abs(v)
			}
			sum += v / ratio
			vx *= 2
			vy *= 2
			ratio *= 2
			if s != nil {
				s.w *= 2
				s.wrapX = 2*s.wrapX - 4096
				s.h *= 2
				s.wrapY = 2*s.wrapY - 4096
			}
		}
		if t.Fractal {
			sum = (sum + 1) / 2
		}
		c[ch] = max(0, min(sum, 1))
	}
	return c
}
