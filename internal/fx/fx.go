// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

// Package fx has the pixel operations SVG's filter primitives are made of.
// They work on premultiplied colors of 16 bits a channel, whose rounding
// hides what differs between processors in the last bits of a float.
package fx

import (
	"image"
	"math"
	"sync"

	"github.com/ironpark/svgx/internal/rasterx"
)

// Buf is a picture of w by h premultiplied RGBA pixels.
type Buf struct {
	W, H int
	Pix  []uint16
}

// New returns a clear picture.
func New(w, h int) *Buf {
	return &Buf{W: w, H: h, Pix: make([]uint16, 4*w*h)}
}

// FromRGBA is m as a Buf.
func FromRGBA(m *image.RGBA) *Buf {
	b := New(m.Rect.Dx(), m.Rect.Dy())
	for y := range b.H {
		row := m.Pix[y*m.Stride : y*m.Stride+4*b.W]
		out := b.Pix[4*b.W*y:]
		for i, v := range row {
			out[i] = uint16(v) * 0x101
		}
	}
	return b
}

// ToRGBA writes b into m, which is as large.
func (b *Buf) ToRGBA(m *image.RGBA) {
	for y := range b.H {
		row := m.Pix[y*m.Stride : y*m.Stride+4*b.W]
		in := b.Pix[4*b.W*y:]
		for i := range row {
			row[i] = uint8((uint32(in[i])*255 + 0x7fff) / 0xffff)
		}
	}
}

// Clone is a copy of b.
func (b *Buf) Clone() *Buf {
	return &Buf{W: b.W, H: b.H, Pix: append([]uint16(nil), b.Pix...)}
}

// Clip clears b outside r.
func (b *Buf) Clip(r image.Rectangle) {
	r = r.Intersect(image.Rect(0, 0, b.W, b.H))
	for y := range b.H {
		row := b.Pix[4*b.W*y : 4*b.W*(y+1)]
		if y < r.Min.Y || y >= r.Max.Y || r.Empty() {
			clear(row)
			continue
		}
		clear(row[:4*r.Min.X])
		clear(row[4*r.Max.X:])
	}
}

// Fill sets the pixels of r to the color c, premultiplied.
func (b *Buf) Fill(r image.Rectangle, c [4]uint16) {
	r = r.Intersect(image.Rect(0, 0, b.W, b.H))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			copy(b.Pix[4*(b.W*y+x):], c[:])
		}
	}
}

// AlphaOnly blackens b, leaving its alpha.
func (b *Buf) AlphaOnly() {
	for i := 0; i < len(b.Pix); i += 4 {
		b.Pix[i], b.Pix[i+1], b.Pix[i+2] = 0, 0, 0
	}
}

var (
	curvesOnce sync.Once
	toLinear   []uint16
	toSRGB     []uint16
)

func curves() (lin, srgb []uint16) {
	curvesOnce.Do(func() {
		toLinear, toSRGB = make([]uint16, 1<<16), make([]uint16, 1<<16)
		for i := range toLinear {
			v := float64(i) / 0xffff
			toLinear[i] = Unit16(Linear(v))
			s := 12.92 * v
			if v > 0.0031308 {
				s = float64(1.055*math.Pow(v, 1/2.4)) - 0.055
			}
			toSRGB[i] = Unit16(s)
		}
	})
	return toLinear, toSRGB
}

// Linear is the sRGB channel v in linear light.
func Linear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// Unit16 is v, of 0 to 1, in 16 bits.
func Unit16(v float64) uint16 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 0xffff
	}
	return uint16(float64(v*0xffff) + 0.5)
}

// SetLinear converts b between sRGB and linear light.
func (b *Buf) SetLinear(linear bool) {
	lin, srgb := curves()
	tab := srgb
	if linear {
		tab = lin
	}
	for i := 0; i < len(b.Pix); i += 4 {
		p := b.Pix[i : i+4 : i+4]
		a := uint32(p[3])
		switch a {
		case 0:
		case 0xffff:
			p[0], p[1], p[2] = tab[p[0]], tab[p[1]], tab[p[2]]
		default:
			for k := range 3 {
				p[k] = premul(uint32(tab[unpremul(uint32(p[k]), a)]), a)
			}
		}
	}
}

func premul(v, a uint32) uint16 { return uint16((v*a + 0x7fff) / 0xffff) }

func unpremul(v, a uint32) uint32 {
	if a == 0 {
		return 0
	}
	return min((v*0xffff+a/2)/a, 0xffff)
}

// at is the pixel at x, y, transparent outside b.
func (b *Buf) at(x, y int) (p [4]uint16) {
	if x >= 0 && y >= 0 && x < b.W && y < b.H {
		copy(p[:], b.Pix[4*(b.W*y+x):])
	}
	return p
}

// Offset is b moved by dx, dy, which need not be whole pixels.
func (b *Buf) Offset(dx, dy float64) *Buf {
	out := New(b.W, b.H)
	fx, fy := math.Floor(dx), math.Floor(dy)
	if !(math.Abs(fx) <= float64(b.W)+1 && math.Abs(fy) <= float64(b.H)+1) {
		return out
	}
	ix, iy := int(fx), int(fy)
	wx, wy := uint64(float64((dx-fx)*256)+0.5), uint64(float64((dy-fy)*256)+0.5)
	for y := range b.H {
		for x := range b.W {
			o := out.Pix[4*(b.W*y+x):]
			if wx == 0 && wy == 0 {
				p := b.at(x-ix, y-iy)
				copy(o, p[:])
				continue
			}
			p00, p10 := b.at(x-ix, y-iy), b.at(x-ix-1, y-iy)
			p01, p11 := b.at(x-ix, y-iy-1), b.at(x-ix-1, y-iy-1)
			for k := range 4 {
				top := uint64(p00[k])*(256-wx) + uint64(p10[k])*wx
				bot := uint64(p01[k])*(256-wx) + uint64(p11[k])*wx
				o[k] = uint16((top*(256-wy) + bot*wy + 1<<15) >> 16)
			}
		}
	}
	return out
}

// Blur is b blurred by a Gaussian of the deviations sx and sy, in pixels.
func (b *Buf) Blur(sx, sy float64) *Buf {
	out := b.Clone()
	tmp := make([]uint16, 4*max(b.W, b.H))
	line := make([]uint16, 4*max(b.W, b.H))
	pass := func(n, count, step, next int, sigma float64) {
		if !(sigma > 0.01) || n == 0 {
			return
		}
		blur := lineBlur(sigma, n)
		for i := range count {
			at := i * next
			empty := true
			for j := range n {
				copy(line[4*j:4*j+4], out.Pix[at+j*step:])
				empty = empty && line[4*j+3] == 0
			}
			if empty {
				continue
			}
			blur(tmp[:4*n], line[:4*n])
			for j := range n {
				copy(out.Pix[at+j*step:at+j*step+4], tmp[4*j:])
			}
		}
	}
	pass(b.W, b.H, 4, 4*b.W, sx)
	pass(b.H, b.W, 4*b.W, 4, sy)
	return out
}

// lineBlur blurs a line of n pixels: by the Gaussian itself where it is
// narrow, and else by three boxes, as the specification allows.
func lineBlur(sigma float64, n int) func(dst, src []uint16) {
	if sigma < 6 {
		r := int(math.Ceil(sigma * 3))
		k := make([]uint32, 2*r+1)
		fk := make([]float64, 2*r+1)
		sum := 0.0
		for i := range fk {
			d := float64(i - r)
			fk[i] = math.Exp(-float64(d*d) / float64(2*sigma*sigma))
			sum += fk[i]
		}
		total := uint32(0)
		for i := range k {
			k[i] = uint32(math.Round(fk[i] / sum * 65536))
			total += k[i]
		}
		k[r] += 65536 - total
		return func(dst, src []uint16) {
			for x := range n {
				var acc [4]uint64
				for i := max(0, x-r); i <= min(n-1, x+r); i++ {
					w := uint64(k[i-x+r])
					acc[0] += w * uint64(src[4*i])
					acc[1] += w * uint64(src[4*i+1])
					acc[2] += w * uint64(src[4*i+2])
					acc[3] += w * uint64(src[4*i+3])
				}
				for c := range 4 {
					dst[4*x+c] = uint16((acc[c] + 1<<15) >> 16)
				}
			}
		}
	}
	d := int(math.Floor(float64(sigma*3*math.Sqrt(2*math.Pi)/4) + 0.5))
	d = max(1, min(d, 2*n+1))
	tmp := make([]uint16, 4*n)
	return func(dst, src []uint16) {
		if d%2 == 1 {
			box(dst, src, n, d, d/2)
			box(tmp, dst, n, d, d/2)
			box(dst, tmp, n, d, d/2)
			return
		}
		box(dst, src, n, d, d/2)
		box(tmp, dst, n, d, d/2-1)
		box(dst, tmp, n, d+1, d/2)
	}
}

// box averages d pixels, from lead before each on.
func box(dst, src []uint16, n, d, lead int) {
	var acc [4]uint64
	for i := range min(n, max(0, d-lead)) {
		for c := range 4 {
			acc[c] += uint64(src[4*i+c])
		}
	}
	for x := range n {
		for c := range 4 {
			dst[4*x+c] = uint16((acc[c] + uint64(d/2)) / uint64(d))
		}
		if i := x - lead; i >= 0 && i < n {
			for c := range 4 {
				acc[c] -= uint64(src[4*i+c])
			}
		}
		if i := x - lead + d; i >= 0 && i < n {
			for c := range 4 {
				acc[c] += uint64(src[4*i+c])
			}
		}
	}
}

// Each maps b's pixels, as unpremultiplied colors of 0 to 1.
func (b *Buf) Each(f func(c [4]float64) [4]float64) {
	var last, res [4]uint16
	first := true
	for i := 0; i < len(b.Pix); i += 4 {
		p := b.Pix[i : i+4 : i+4]
		in := [4]uint16(p)
		if first || in != last {
			first, last = false, in
			a := uint32(in[3])
			var c [4]float64
			for k := range 3 {
				c[k] = float64(unpremul(uint32(in[k]), a)) / 0xffff
			}
			c[3] = float64(a) / 0xffff
			c = f(c)
			oa := uint32(Unit16(c[3]))
			for k := range 3 {
				res[k] = premul(uint32(Unit16(c[k])), oa)
			}
			res[3] = uint16(oa)
		}
		copy(p, res[:])
	}
}

// Matrix maps b's colors by the 4 by 5 matrix m.
func (b *Buf) Matrix(m [20]float64) {
	b.Each(func(c [4]float64) (o [4]float64) {
		for i := range 4 {
			r := m[5*i : 5*i+5]
			o[i] = float64(r[0]*c[0]) + float64(r[1]*c[1]) + float64(r[2]*c[2]) + float64(r[3]*c[3]) + r[4]
		}
		return o
	})
}

// Over draws b over dst, the result in dst.
func (b *Buf) Over(dst *Buf) {
	for i := 0; i < len(b.Pix); i += 4 {
		a := uint32(b.Pix[i+3])
		if a == 0 {
			continue
		}
		for k := range 4 {
			dst.Pix[i+k] = uint16(min(uint32(b.Pix[i+k])+(uint32(dst.Pix[i+k])*(0xffff-a)+0x7fff)/0xffff, 0xffff))
		}
	}
}

// Blend is b over back, mixed by mode.
func (b *Buf) Blend(back *Buf, mode rasterx.BlendMode) *Buf {
	out := New(b.W, b.H)
	for i := 0; i < len(b.Pix); i += 4 {
		var cs, cb [4]float64
		for k := range 4 {
			cs[k], cb[k] = float64(b.Pix[i+k])/0xffff, float64(back.Pix[i+k])/0xffff
		}
		c := rasterx.BlendPixel(cb, cs, mode)
		for k := range 4 {
			out.Pix[i+k] = Unit16(c[k])
		}
	}
	return out
}

// Composite is b and b2 put together by one of feComposite's operators,
// k being what arithmetic is given.
func (b *Buf) Composite(b2 *Buf, op string, k [4]float64) *Buf {
	out := New(b.W, b.H)
	for i := 0; i < len(b.Pix); i += 4 {
		aa, ab := uint32(b.Pix[i+3]), uint32(b2.Pix[i+3])
		var fa, fb uint32
		switch op {
		case "in":
			fa = ab
		case "out":
			fa = 0xffff - ab
		case "atop":
			fa, fb = ab, 0xffff-aa
		case "xor":
			fa, fb = 0xffff-ab, 0xffff-aa
		case "lighter":
			fa, fb = 0xffff, 0xffff
		case "arithmetic":
			var c [4]float64
			for j := range 4 {
				x, y := float64(b.Pix[i+j])/0xffff, float64(b2.Pix[i+j])/0xffff
				c[j] = float64(k[0]*x*y) + float64(k[1]*x) + float64(k[2]*y) + k[3]
			}
			a := Unit16(c[3])
			for j := range 3 {
				out.Pix[i+j] = min(Unit16(c[j]), a)
			}
			out.Pix[i+3] = a
			continue
		default:
			fa, fb = 0xffff, 0xffff-aa
		}
		for j := range 4 {
			v := uint64(b.Pix[i+j])*uint64(fa) + uint64(b2.Pix[i+j])*uint64(fb)
			out.Pix[i+j] = uint16(min((v+0x7fff)/0xffff, 0xffff))
		}
	}
	return out
}

// Morphology is b with each channel the most, or with erode the least, of
// those within rx and ry pixels.
func (b *Buf) Morphology(rx, ry int, erode bool) *Buf {
	out := b.Clone()
	pass := func(n, count, step, next, r int) {
		if r <= 0 {
			return
		}
		r = min(r, n)
		line, best := make([]uint16, n+2*r), make([]int, n+2*r)
		for i := range count {
			for c := range 4 {
				at := i*next + c
				for j := range n {
					line[r+j] = out.Pix[at+j*step]
				}
				// best is a queue of places, each better than those after.
				head, tail := 0, 0
				for j := range line {
					for tail > head && (erode && line[best[tail-1]] >= line[j] || !erode && line[best[tail-1]] <= line[j]) {
						tail--
					}
					best[tail] = j
					tail++
					if best[head] < j-2*r {
						head++
					}
					if j >= 2*r {
						out.Pix[at+(j-2*r)*step] = line[best[head]]
					}
				}
			}
		}
	}
	pass(b.W, b.H, 4, 4*b.W, rx)
	pass(b.H, b.W, 4*b.W, 4, ry)
	return out
}

// Displace is b with each pixel taken from where m's channels cx and cy
// say, up to half of sx and sy away. m holds plain colors.
func (b *Buf) Displace(m *Buf, sx, sy float64, cx, cy int) *Buf {
	out := New(b.W, b.H)
	for y := range b.H {
		for x := range b.W {
			i := 4 * (b.W*y + x)
			a := uint32(m.Pix[i+3])
			ch := func(c int) float64 {
				if c == 3 {
					return float64(a) / 0xffff
				}
				return float64(unpremul(uint32(m.Pix[i+c]), a)) / 0xffff
			}
			dx, dy := float64(sx*(ch(cx)-0.5)), float64(sy*(ch(cy)-0.5))
			p := b.at(int(math.Floor(float64(x)+0.5+dx)), int(math.Floor(float64(y)+0.5+dy)))
			copy(out.Pix[i:i+4], p[:])
		}
	}
	return out
}

// Tile is b with its part r repeated all over.
func (b *Buf) Tile(r image.Rectangle) *Buf {
	out := New(b.W, b.H)
	r = r.Intersect(image.Rect(0, 0, b.W, b.H))
	if r.Empty() {
		return out
	}
	mod := func(a, n int) int { return ((a % n) + n) % n }
	for y := range b.H {
		sy := r.Min.Y + mod(y-r.Min.Y, r.Dy())
		for x := range b.W {
			sx := r.Min.X + mod(x-r.Min.X, r.Dx())
			copy(out.Pix[4*(b.W*y+x):], b.Pix[4*(b.W*sy+sx):4*(b.W*sy+sx)+4])
		}
	}
	return out
}

// Kernel is a feConvolveMatrix.
type Kernel struct {
	W, H             int
	K                []float64
	Divisor, Bias    float64
	TargetX, TargetY int
	Edge             string // duplicate, wrap or none
	PreserveAlpha    bool
}

// Convolve is b under the kernel k.
func (b *Buf) Convolve(k Kernel) *Buf {
	out := New(b.W, b.H)
	for y := range b.H {
		for x := range b.W {
			var acc [4]float64
			for j := range k.H {
				for i := range k.W {
					sx, sy := x-k.TargetX+i, y-k.TargetY+j
					switch k.Edge {
					case "duplicate":
						sx, sy = max(0, min(sx, b.W-1)), max(0, min(sy, b.H-1))
					case "wrap":
						sx, sy = (sx%b.W+b.W)%b.W, (sy%b.H+b.H)%b.H
					}
					p := b.at(sx, sy)
					w := k.K[k.W*(k.H-1-j)+k.W-1-i]
					for c := range 4 {
						v := float64(p[c]) / 0xffff
						if k.PreserveAlpha && c < 3 {
							v = float64(unpremul(uint32(p[c]), uint32(p[3]))) / 0xffff
						}
						acc[c] += float64(w * v)
					}
				}
			}
			o := out.Pix[4*(b.W*y+x):]
			a := Unit16(acc[3]/k.Divisor + k.Bias)
			if k.PreserveAlpha {
				a = b.at(x, y)[3]
			}
			for c := range 3 {
				v := Unit16(acc[c]/k.Divisor + k.Bias)
				if k.PreserveAlpha {
					v = premul(uint32(v), uint32(a))
				}
				o[c] = min(v, a)
			}
			o[3] = a
		}
	}
	return out
}
