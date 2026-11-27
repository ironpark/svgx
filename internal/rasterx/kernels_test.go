// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"bytes"
	"image/color"
	"math"
	"math/rand"
	"slices"
	"testing"
)

func TestMulAlphaRowExact(t *testing.T) {
	// Exhaustive test over all 65,536 (dst, src) byte pairs.
	dst := make([]uint8, 256)
	src := make([]uint8, 256)
	want := make([]uint8, 256)
	for a := range 256 {
		for b := range 256 {
			dst[b] = uint8(a)
			src[b] = uint8(b)
			want[b] = uint8((uint32(a)*uint32(b) + 127) / 255)
		}
		MulAlpha(dst, src)
		if !bytes.Equal(dst, want) {
			t.Fatalf("MulAlpha mismatch for dst=%d", a)
		}
	}

	// Edge lengths including 0, non-multiples of 4, all-0 and all-255 fast paths.
	rnd := rand.New(rand.NewSource(42))
	for _, n := range []int{0, 1, 2, 3, 4, 5, 7, 8, 15, 16, 17, 33, 129} {
		d := make([]uint8, n)
		s := make([]uint8, n)
		rnd.Read(d)
		rnd.Read(s)
		// Inject 4-byte runs of 0 and 255.
		if n >= 12 {
			copy(s[0:4], []uint8{0, 0, 0, 0})
			copy(s[4:8], []uint8{255, 255, 255, 255})
			copy(d[8:12], []uint8{0, 0, 0, 0})
		}
		want := make([]uint8, n)
		for i := range n {
			want[i] = uint8((uint32(d[i])*uint32(s[i]) + 127) / 255)
		}
		MulAlpha(d, s)
		if !bytes.Equal(d, want) {
			t.Fatalf("MulAlpha len=%d mismatch", n)
		}
	}
}

func TestLuminanceAlphaRowExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(43))
	for _, n := range []int{0, 1, 2, 3, 4, 5, 7, 8, 15, 16, 17, 65} {
		src := make([]uint8, 4*n)
		rnd.Read(src)
		if n >= 2 {
			copy(src[0:4], []uint8{0, 0, 0, 0})
			copy(src[4:8], []uint8{255, 255, 255, 255})
		}
		got := make([]uint8, n)
		want := make([]uint8, n)
		for i := range n {
			px := src[4*i : 4*i+4]
			want[i] = uint8((2126*uint32(px[0]) + 7152*uint32(px[1]) + 722*uint32(px[2])) / 10000)
		}
		LuminanceAlpha(got, src)
		if !bytes.Equal(got, want) {
			t.Fatalf("LuminanceAlpha len=%d mismatch", n)
		}
	}
}

func TestScaleCoverageExact(t *testing.T) {
	scales := []uint32{0, 1, 2, 0x7fff, 0x8000, 0x8001, 0xfffe, 0xffff}
	masks := []uint16{0, 1, 2, 0x00ff, 0x0100, 0x7fff, 0x8000, 0xfffe, 0xffff}
	for _, sc := range scales {
		for _, n := range []int{0, 1, 2, 3, 4, 5, 9, 17} {
			got := make([]uint16, n)
			want := make([]uint16, n)
			for i := range n {
				m := masks[i%len(masks)]
				got[i] = m
				if m != 0 {
					want[i] = uint16((uint32(m)*sc + 0x7fff) / 0xffff)
				}
			}
			scaleCoverage(got, sc)
			if !slices.Equal(got, want) {
				t.Fatalf("scaleCoverage sc=%#x len=%d: got=%v want=%v", sc, n, got, want)
			}
		}
	}
}

func TestDrawAlphaRowExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(44))
	for _, n := range []int{0, 1, 2, 3, 4, 5, 8, 12, 17, 64} {
		pix := make([]uint8, n)
		mask := make([]uint16, n)
		rnd.Read(pix)
		for i := range n {
			switch i % 7 {
			case 0:
				mask[i] = 0
			case 1:
				mask[i] = 0xffff
			case 2:
				pix[i] = 0
				mask[i] = uint16(rnd.Intn(0x10000))
			default:
				mask[i] = uint16(rnd.Intn(0x10000))
			}
		}
		if n >= 12 {
			mask[0], mask[1], mask[2], mask[3] = 0, 0, 0, 0
			mask[4], mask[5], mask[6], mask[7] = 0xffff, 0xffff, 0xffff, 0xffff
		}
		want := bytes.Clone(pix)
		for i, m := range mask {
			ma := uint32(m)
			if ma == 0 {
				continue
			}
			if ma == 0xffff {
				want[i] = 0xff
				continue
			}
			d := uint32(want[i])
			if d == 0 {
				want[i] = uint8(ma >> 8)
				continue
			}
			a := 0xffff - ma
			want[i] = uint8(uint16((d*0x101*a+0xffff*ma)/0xffff) >> 8)
		}
		drawAlphaRow(pix, mask)
		if !bytes.Equal(pix, want) {
			t.Fatalf("drawAlphaRow len=%d mismatch", n)
		}
	}
}

func TestBlendRowsExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(45))
	colors := []color.RGBA64{
		{0, 0, 0, 0},
		{0xffff, 0, 0, 0xffff},
		{0x1234, 0x5678, 0x9abc, 0xffff},
		{0x4000, 0x2000, 0x1000, 0x8000},
		{0x0001, 0x0001, 0x0001, 0x0001},
		{0xffff, 0x8000, 0x4000, 0x8000}, // ill-formed sr > sa
	}
	for _, c := range colors {
		for _, n := range []int{0, 1, 2, 3, 4, 5, 12, 33} {
			p := make([]uint8, 4*n)
			rnd.Read(p)
			mask := make([]uint16, n)
			am := make([]uint8, n)
			for i := range n {
				switch i % 6 {
				case 0:
					mask[i] = 0
				case 1:
					mask[i] = 0xffff
				default:
					mask[i] = uint16(rnd.Intn(0x10000))
				}
				switch i % 5 {
				case 0:
					am[i] = 0
				case 1:
					am[i] = 255
				default:
					am[i] = uint8(rnd.Intn(256))
				}
			}
			if n >= 12 {
				mask[0], mask[1], mask[2], mask[3] = 0, 0, 0, 0
				mask[4], mask[5], mask[6], mask[7] = 0xffff, 0xffff, 0xffff, 0xffff
				am[4], am[5], am[6], am[7] = 255, 255, 255, 255
			}

			// Unmasked blendRow
			got := bytes.Clone(p)
			want := bytes.Clone(p)
			blendRow(got, mask, c)
			for i, m := range mask {
				if m != 0 {
					blendOne(want[4*i:4*i+4:4*i+4], uint32(m), c)
				}
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("blendRow c=%v len=%d mismatch", c, n)
			}

			// Masked blendMaskedRow
			gotM := bytes.Clone(p)
			wantM := bytes.Clone(p)
			blendMaskedRow(gotM, mask, am, c)
			for i, m := range mask {
				if m == 0 || am[i] == 0 {
					continue
				}
				mc := c
				if a := uint32(am[i]); a < 255 {
					mc = color.RGBA64{
						R: uint16(uint32(c.R) * a / 255),
						G: uint16(uint32(c.G) * a / 255),
						B: uint16(uint32(c.B) * a / 255),
						A: uint16(uint32(c.A) * a / 255),
					}
				}
				blendOne(wantM[4*i:4*i+4:4*i+4], uint32(m), mc)
			}
			if !bytes.Equal(gotM, wantM) {
				t.Fatalf("blendMaskedRow c=%v len=%d mismatch", c, n)
			}
		}
	}
}

func TestCompositeRowsExactIncludingSuperLuminous(t *testing.T) {
	rnd := rand.New(rand.NewSource(46))
	const w = 128
	dInit := make([]uint8, 4*w)
	sRow := make([]uint8, 4*w)
	mRow := make([]uint8, w)
	rnd.Read(dInit)
	rnd.Read(sRow) // intentionally includes super-luminous pixels where sr8 > sa8
	rnd.Read(mRow)
	// Inject edge pixels: zero, opaque, super-luminous max, premultiplied.
	copy(sRow[0:4], []uint8{0, 0, 0, 0})
	copy(sRow[4:8], []uint8{10, 20, 30, 255})
	copy(sRow[8:12], []uint8{255, 255, 255, 0})
	copy(sRow[12:16], []uint8{255, 255, 255, 128})
	copy(sRow[16:20], []uint8{100, 50, 25, 200})
	copy(dInit[8:16], []uint8{255, 255, 255, 255, 255, 255, 255, 255})
	mRow[0], mRow[1], mRow[2], mRow[3], mRow[4] = 0, 255, 254, 128, 1

	refComposite := func(dst, src, mask []uint8, op16 uint32) {
		op := uint64(op16)
		for x := range w {
			am := uint64(255)
			if mask != nil {
				am = uint64(mask[x])
				if am == 0 {
					continue
				}
			}
			i := 4 * x
			sr8, sg8, sb8, sa8 := src[i], src[i+1], src[i+2], src[i+3]
			if sr8|sg8|sb8|sa8 == 0 {
				continue
			}
			var sr, sg, sb, sa uint64
			if am == 255 {
				if op16 == 0xffff && sa8 == 0xff {
					dst[i], dst[i+1], dst[i+2], dst[i+3] = sr8, sg8, sb8, 0xff
					continue
				}
				sr, sg, sb, sa = uint64(sr8)*0x101, uint64(sg8)*0x101, uint64(sb8)*0x101, uint64(sa8)*0x101
			} else {
				sr = uint64(sr8) * 0x101 * am / 255
				sg = uint64(sg8) * 0x101 * am / 255
				sb = uint64(sb8) * 0x101 * am / 255
				sa = uint64(sa8) * 0x101 * am / 255
			}
			a := uint64(0xffff) - (sa * op / 0xffff)
			dst[i+0] = uint8(min((uint64(dst[i+0])*0x101*a+sr*op)/0xffff, 0xffff) >> 8)
			dst[i+1] = uint8(min((uint64(dst[i+1])*0x101*a+sg*op)/0xffff, 0xffff) >> 8)
			dst[i+2] = uint8(min((uint64(dst[i+2])*0x101*a+sb*op)/0xffff, 0xffff) >> 8)
			dst[i+3] = uint8(min((uint64(dst[i+3])*0x101*a+sa*op)/0xffff, 0xffff) >> 8)
		}
	}

	// 1. Unmasked opaque
	got, want := bytes.Clone(dInit), bytes.Clone(dInit)
	compositeUnmaskedOpaqueRow(got, sRow)
	refComposite(want, sRow, nil, 0xffff)
	if !bytes.Equal(got, want) {
		t.Fatalf("compositeUnmaskedOpaqueRow mismatch (maxDiff=%d)", maxByteDiff(got, want))
	}

	// 2. Masked opaque
	got, want = bytes.Clone(dInit), bytes.Clone(dInit)
	compositeMaskedOpaqueRow(got, sRow, mRow)
	refComposite(want, sRow, mRow, 0xffff)
	if !bytes.Equal(got, want) {
		t.Fatalf("compositeMaskedOpaqueRow mismatch (maxDiff=%d)", maxByteDiff(got, want))
	}

	// 3 & 4. Unmasked and masked opacity
	for _, op16 := range []uint32{1, 128, 0x4000, 0x8000, 0xc345, 0xfffe} {
		got, want = bytes.Clone(dInit), bytes.Clone(dInit)
		compositeUnmaskedOpacityRow(got, sRow, op16)
		refComposite(want, sRow, nil, op16)
		if !bytes.Equal(got, want) {
			t.Fatalf("compositeUnmaskedOpacityRow op16=%#x mismatch (maxDiff=%d)", op16, maxByteDiff(got, want))
		}

		got, want = bytes.Clone(dInit), bytes.Clone(dInit)
		compositeMaskedOpacityRow(got, sRow, mRow, op16)
		refComposite(want, sRow, mRow, op16)
		if !bytes.Equal(got, want) {
			t.Fatalf("compositeMaskedOpacityRow op16=%#x mismatch (maxDiff=%d)", op16, maxByteDiff(got, want))
		}
	}
}

func TestRowAlphasExact(t *testing.T) {
	negZero := math.Float32frombits(1 << 31)
	rnd := rand.New(rand.NewSource(47))
	for _, n := range []int{0, 1, 2, 3, 4, 5, 8, 17, 65} {
		cells := make([]float32, n)
		for i := range n {
			switch i % 8 {
			case 0, 1, 2, 3:
				cells[i] = 0
			case 4:
				cells[i] = negZero
			default:
				cells[i] = float32(rnd.Float64()*4 - 2)
			}
		}
		if n >= 8 {
			cells[0], cells[1], cells[2], cells[3] = negZero, 0, negZero, 0
		}

		// NonZero
		gotNZ := make([]uint16, n)
		wantNZ := make([]uint16, n)
		for i := range gotNZ {
			gotNZ[i] = 0xbeef // verify overwrite of previous row data
		}
		rowAlphasNonZero(cells, gotNZ)
		var acc float32
		var a uint16
		for i, v := range cells {
			if v != 0 {
				acc += v
				a = uint16(almost65536 * min(abs(acc), 1))
			}
			wantNZ[i] = a
		}
		if !slices.Equal(gotNZ, wantNZ) {
			t.Fatalf("rowAlphasNonZero len=%d mismatch", n)
		}

		// EvenOdd
		gotEO := make([]uint16, n)
		wantEO := make([]uint16, n)
		for i := range gotEO {
			gotEO[i] = 0xbeef
		}
		rowAlphasEvenOdd(cells, gotEO)
		acc, a = 0, 0
		for i, v := range cells {
			if v != 0 {
				acc += v
				a = evenOddAlpha(acc)
			}
			wantEO[i] = a
		}
		if !slices.Equal(gotEO, wantEO) {
			t.Fatalf("rowAlphasEvenOdd len=%d mismatch", n)
		}
	}
}

func TestGradOpaqueRowsMatchAt(t *testing.T) {
	rnd := rand.New(rand.NewSource(48))
	stopSets := [][]GradStop{
		{
			{StopColor: color.NRGBA{255, 0, 0, 255}, Offset: 0, Opacity: 1},
			{StopColor: color.NRGBA{0, 0, 255, 255}, Offset: 1, Opacity: 1},
		},
		{
			{StopColor: color.NRGBA{255, 255, 255, 255}, Offset: 0.15, Opacity: 1},
			{StopColor: color.NRGBA{255, 128, 0, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{0, 64, 255, 255}, Offset: 0.85, Opacity: 1},
		},
	}
	matrices := []Matrix2D{
		Identity,
		Identity.Rotate(0.4).Scale(1.2, 0.8),
		Identity.Scale(1, -1), // may yield -0.0 in off-diagonal
	}
	grads := []*Gradient{
		// Horizontal linear
		{Points: [5]float64{0, 0, 1, 0, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Vertical linear
		{Points: [5]float64{0, 0, 0, 1, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Diagonal linear
		{Points: [5]float64{0, 0, 1, 1, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Radial centered
		{Points: [5]float64{0.5, 0.5, 0.5, 0.5, 0.5}, IsRadial: true, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Radial focal
		{Points: [5]float64{0.5, 0.5, 0.25, 0.3, 0.5}, IsRadial: true, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
	}

	const n = 110
	mask := make([]uint16, n)
	for i := range n {
		switch i % 9 {
		case 0:
			mask[i] = 0
		case 1:
			mask[i] = 0x1234
		case 2:
			mask[i] = 0x8000
		default:
			mask[i] = 0xffff
		}
	}
	bg := make([]uint8, 4*n)
	rnd.Read(bg)

	for gi, base := range grads {
		for _, spread := range []SpreadMethod{PadSpread, RepeatSpread, ReflectSpread} {
			for si, stops := range stopSets {
				for mi, mat := range matrices {
					g := *base
					g.Spread = spread
					g.Stops = stops
					g.Matrix = mat
					var sp GradSpan
					p := g.FillSpan(&sp, nil, 1.0, Identity)
					if p.Span == nil {
						t.Fatalf("unexpected nil span")
					}
					for _, x0 := range []int{-5, 0, 7} {
						for _, y := range []int{-2, 15, 50, 95} {
							got := bytes.Clone(bg)
							want := bytes.Clone(bg)
							sp.BlendSpan(got, mask, nil, x0, y)
							for i, ma := range mask {
								if ma != 0 {
									blendOne(want[4*i:4*i+4:4*i+4], uint32(ma), sp.At(x0+i, y))
								}
							}
							if !bytes.Equal(got, want) {
								t.Fatalf("grad=%d spread=%d stops=%d mat=%d x0=%d y=%d mismatch (maxDiff=%d)",
									gi, spread, si, mi, x0, y, maxByteDiff(got, want))
							}
						}
					}
				}
			}
		}
	}
}
