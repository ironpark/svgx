// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && (arm64 || amd64)

package rasterx

import (
	"bytes"
	"fmt"
	"image/color"
	"math"
	"math/rand"
	"slices"
	"testing"
)

func simdTestLengths() []int {
	lens := make([]int, 0, 69)
	for n := 0; n <= 67; n++ {
		lens = append(lens, n)
	}
	lens = append(lens, 1024)
	return lens
}

func TestSIMDRowAlphasBitExact(t *testing.T) {
	negZero := math.Float32frombits(1 << 31)
	rnd := rand.New(rand.NewSource(1001))

	for _, n := range simdTestLengths() {
		for _, align := range []int{0, 1, 3, 5} {
			if n == 1024 && align > 1 {
				continue
			}
			rawCells := make([]float32, n+align+4)
			cells := rawCells[align : align+n]
			// Pattern 1: sparse runs with +0.0, -0.0, edges, and large winding values.
			for i := range n {
				switch {
				case i%31 == 0:
					cells[i] = float32(rnd.Float64()*6 - 3)
				case i%17 == 5:
					cells[i] = negZero
				case i%19 == 7:
					cells[i] = float32(rnd.Float64()*0.5 - 0.25)
				default:
					cells[i] = 0
				}
			}
			// Inject 16-element all-zero and -0.0 runs if long enough.
			if n >= 32 {
				for i := range 16 {
					if i%2 == 0 {
						cells[i] = negZero
					} else {
						cells[i] = 0
					}
				}
				cells[16] = 0.75
				for i := 17; i < 32; i++ {
					cells[i] = negZero
				}
			}

			rawGot := make([]uint16, n+align+4)
			rawWant := make([]uint16, n+align+4)
			for i := range rawGot {
				rawGot[i] = 0xbeef
				rawWant[i] = 0xbeef
			}
			got := rawGot[align : align+n]
			want := rawWant[align : align+n]

			rowAlphasNonZero(cells, got)
			rowAlphasNonZeroScalar(cells, want)
			if !slices.Equal(rawGot, rawWant) {
				t.Fatalf("rowAlphasNonZero mismatch len=%d align=%d", n, align)
			}

			for i := range rawGot {
				rawGot[i] = 0xcafe
				rawWant[i] = 0xcafe
			}
			rowAlphasEvenOdd(cells, got)
			rowAlphasEvenOddScalar(cells, want)
			if !slices.Equal(rawGot, rawWant) {
				t.Fatalf("rowAlphasEvenOdd mismatch len=%d align=%d", n, align)
			}
		}
	}

	// Dense random non-zero cells including subnormals and alternating +/- values.
	cells := make([]float32, 259)
	for i := range cells {
		switch i % 7 {
		case 0:
			cells[i] = negZero
		case 1:
			cells[i] = math.SmallestNonzeroFloat32
		case 2:
			cells[i] = -math.SmallestNonzeroFloat32
		default:
			cells[i] = float32(rnd.Float64()*10 - 5)
		}
	}
	gotNZ, wantNZ := make([]uint16, len(cells)), make([]uint16, len(cells))
	rowAlphasNonZero(cells, gotNZ)
	rowAlphasNonZeroScalar(cells, wantNZ)
	if !slices.Equal(gotNZ, wantNZ) {
		t.Fatalf("rowAlphasNonZero dense mismatch")
	}
	gotEO, wantEO := make([]uint16, len(cells)), make([]uint16, len(cells))
	rowAlphasEvenOdd(cells, gotEO)
	rowAlphasEvenOddScalar(cells, wantEO)
	if !slices.Equal(gotEO, wantEO) {
		t.Fatalf("rowAlphasEvenOdd dense mismatch")
	}
}

func TestSIMDScaleCoverageBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1002))
	scales := []uint32{0, 1, 2, 0x0101, 0x7fff, 0x8000, 0x8001, 0xc345, 0xfffe, 0xffff}
	for _, sc := range scales {
		for _, n := range simdTestLengths() {
			for _, align := range []int{0, 1, 3} {
				if n == 1024 && align > 1 {
					continue
				}
				rawGot := make([]uint16, n+align+4)
				for i := range rawGot {
					rawGot[i] = 0xa5a5
				}
				m := rawGot[align : align+n]
				for i := range n {
					switch i % 11 {
					case 0, 1, 2:
						m[i] = 0
					case 3:
						m[i] = 0xffff
					case 4:
						m[i] = 1
					case 5:
						m[i] = 0x7fff
					case 6:
						m[i] = 0x8000
					default:
						m[i] = uint16(rnd.Intn(0x10000))
					}
				}
				if n >= 24 {
					for i := range 8 {
						m[i] = 0
						m[8+i] = 0xffff
					}
				}
				rawWant := slices.Clone(rawGot)
				scaleCoverage(rawGot[align:align+n], sc)
				scaleCoverageScalar(rawWant[align:align+n], sc)
				if !slices.Equal(rawGot, rawWant) {
					t.Fatalf("scaleCoverage mismatch sc=%#x len=%d align=%d", sc, n, align)
				}
			}
		}
	}
}

func TestSIMDDrawAlphaRowBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1003))
	for _, n := range simdTestLengths() {
		for _, align := range []int{0, 1, 3, 7} {
			if n == 1024 && align > 1 {
				continue
			}
			rawGot := make([]uint8, n+align+4)
			rnd.Read(rawGot)
			rawMask := make([]uint16, n+align+4)
			pix := rawGot[align : align+n]
			mask := rawMask[align : align+n]
			for i := range n {
				switch i % 10 {
				case 0:
					mask[i] = 0
				case 1:
					mask[i] = 0xffff
				case 2:
					pix[i] = 0
					mask[i] = uint16(rnd.Intn(0x10000))
				case 3:
					pix[i] = 255
					mask[i] = uint16(rnd.Intn(0x10000))
				default:
					mask[i] = uint16(rnd.Intn(0x10000))
				}
			}
			if n >= 48 {
				for i := range 16 {
					mask[i] = 0
					mask[16+i] = 0xffff
				}
			}
			rawWant := bytes.Clone(rawGot)
			drawAlphaRow(rawGot[align:align+n], mask)
			drawAlphaRowScalar(rawWant[align:align+n], mask)
			if !bytes.Equal(rawGot, rawWant) {
				t.Fatalf("drawAlphaRow mismatch len=%d align=%d", n, align)
			}
		}
	}
}

func TestSIMDBlendRowsBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1004))
	colors := []color.RGBA64{
		{0, 0, 0, 0},
		{0xffff, 0, 0, 0xffff},
		{0x1234, 0x5678, 0x9abc, 0xffff},
		{0xffff, 0xffff, 0xffff, 0xffff},
		{0, 0, 0, 0xffff},
		{0x4000, 0x2000, 0x1000, 0x8000},
		{0x7fff, 0x7fff, 0x7fff, 0x7fff},
		{0x0001, 0x0001, 0x0001, 0x0001},
		{0xfffe, 0x1234, 0xabcd, 0xfffe},
		// Ill-formed non-premultiplied super-luminous inputs (sr/sg/sb > sa).
		{0xffff, 0xffff, 0xffff, 0},
		{0xffff, 0x8000, 0x4000, 0x8000},
		{0x8000, 0xffff, 0x0001, 0x0001},
	}

	for _, c := range colors {
		for _, n := range simdTestLengths() {
			for _, align := range []int{0, 1, 3} {
				if n == 1024 && align > 1 {
					continue
				}
				rawP := make([]uint8, 4*(n+align+2))
				rnd.Read(rawP)
				rawMask := make([]uint16, n+align+2)
				rawAM := make([]uint8, n+align+2)
				mask := rawMask[align : align+n]
				am := rawAM[align : align+n]
				for i := range n {
					switch i % 7 {
					case 0:
						mask[i] = 0
					case 1:
						mask[i] = 0xffff
					case 2:
						mask[i] = 1
					case 3:
						mask[i] = 0xfffe
					default:
						mask[i] = uint16(rnd.Intn(0x10000))
					}
					switch i % 6 {
					case 0:
						am[i] = 0
					case 1:
						am[i] = 255
					case 2:
						am[i] = 1
					case 3:
						am[i] = 254
					default:
						am[i] = uint8(rnd.Intn(256))
					}
				}
				// Inject full 16-pixel runs of 0 and 0xffff/255.
				if n >= 64 {
					for i := range 16 {
						mask[i] = 0
						am[i] = 0
						mask[16+i] = 0xffff
						am[16+i] = 255
						mask[32+i] = 0xffff
						am[32+i] = uint8(i * 15)
					}
				}

				// blendRow
				got := bytes.Clone(rawP)
				want := bytes.Clone(rawP)
				blendRow(got[4*align:4*(align+n)], mask, c)
				blendRowScalar(want[4*align:4*(align+n)], mask, c)
				if !bytes.Equal(got, want) {
					t.Fatalf("blendRow mismatch c=%v len=%d align=%d", c, n, align)
				}

				// blendMaskedRow
				gotM := bytes.Clone(rawP)
				wantM := bytes.Clone(rawP)
				blendMaskedRow(gotM[4*align:4*(align+n)], mask, am, c)
				blendMaskedRowScalar(wantM[4*align:4*(align+n)], mask, am, c)
				if !bytes.Equal(gotM, wantM) {
					t.Fatalf("blendMaskedRow mismatch c=%v len=%d align=%d", c, n, align)
				}
			}
		}
	}
}

func TestSIMDCompositeRowsBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1005))
	opacities := []uint32{0, 1, 2, 128, 0x0101, 0x4000, 0x7fff, 0x8000, 0xc345, 0xfffe, 0xffff}

	for _, w := range simdTestLengths() {
		for _, align := range []int{0, 1, 3} {
			if w == 1024 && align > 1 {
				continue
			}
			rawD := make([]uint8, 4*(w+align+2)+3)
			rawS := make([]uint8, 4*(w+align+2)+3)
			rawM := make([]uint8, w+align+2)
			rnd.Read(rawD)
			rnd.Read(rawS) // intentionally includes super-luminous sr8/sg8/sb8 > sa8
			rnd.Read(rawM)

			// Sub-slice at potentially misaligned byte offsets (e.g. +1/+3 bytes for dRow/sRow).
			dOff := 4*align + (align % 3)
			sOff := 4*align + ((align * 2) % 3)
			dSlice := rawD[dOff : dOff+4*w]
			sSlice := rawS[sOff : sOff+4*w]
			mSlice := rawM[align : align+w]

			// Inject edge patterns: all-0 src runs, opaque src runs, super-luminous max over white dst.
			if w >= 64 {
				// 16 zero pixels
				clear(sSlice[0 : 4*16])
				// 16 opaque pixels
				for i := 16; i < 32; i++ {
					sSlice[4*i+3] = 255
					mSlice[i] = 255
				}
				// 16 zero mask pixels
				clear(mSlice[0:16])
				// Super-luminous extremes
				for i := 32; i < 40; i++ {
					sSlice[4*i+0] = 255
					sSlice[4*i+1] = 255
					sSlice[4*i+2] = 255
					sSlice[4*i+3] = uint8((i - 32) * 32)
					dSlice[4*i+0] = 255
					dSlice[4*i+1] = 255
					dSlice[4*i+2] = 255
					dSlice[4*i+3] = 255
					mSlice[i] = uint8(255 - (i-32)*31)
				}
			}

			// 1. compositeUnmaskedOpaqueRow
			got := bytes.Clone(rawD)
			want := bytes.Clone(rawD)
			compositeUnmaskedOpaqueRow(got[dOff:dOff+4*w], sSlice)
			compositeUnmaskedOpaqueRowScalar(want[dOff:dOff+4*w], sSlice)
			if !bytes.Equal(got, want) {
				t.Fatalf("compositeUnmaskedOpaqueRow mismatch w=%d align=%d", w, align)
			}

			// 2. compositeMaskedOpaqueRow
			got = bytes.Clone(rawD)
			want = bytes.Clone(rawD)
			compositeMaskedOpaqueRow(got[dOff:dOff+4*w], sSlice, mSlice)
			compositeMaskedOpaqueRowScalar(want[dOff:dOff+4*w], sSlice, mSlice)
			if !bytes.Equal(got, want) {
				t.Fatalf("compositeMaskedOpaqueRow mismatch w=%d align=%d", w, align)
			}

			// 3 & 4. Opacity variants
			for _, op16 := range opacities {
				if w == 1024 && op16 != 1 && op16 != 0x8000 && op16 != 0xfffe {
					continue
				}
				got = bytes.Clone(rawD)
				want = bytes.Clone(rawD)
				compositeUnmaskedOpacityRow(got[dOff:dOff+4*w], sSlice, op16)
				compositeUnmaskedOpacityRowScalar(want[dOff:dOff+4*w], sSlice, op16)
				if !bytes.Equal(got, want) {
					t.Fatalf("compositeUnmaskedOpacityRow mismatch w=%d align=%d op16=%#x", w, align, op16)
				}

				got = bytes.Clone(rawD)
				want = bytes.Clone(rawD)
				compositeMaskedOpacityRow(got[dOff:dOff+4*w], sSlice, mSlice, op16)
				compositeMaskedOpacityRowScalar(want[dOff:dOff+4*w], sSlice, mSlice, op16)
				if !bytes.Equal(got, want) {
					t.Fatalf("compositeMaskedOpacityRow mismatch w=%d align=%d op16=%#x", w, align, op16)
				}
			}
		}
	}

	// Check non-multiple-of-4 byte lengths on unmasked composite rows.
	for _, nBytes := range []int{0, 1, 2, 3, 5, 7, 15, 17, 19, 31, 35} {
		d1 := make([]uint8, nBytes)
		s := make([]uint8, nBytes)
		rnd.Read(d1)
		rnd.Read(s)
		d2 := bytes.Clone(d1)
		compositeUnmaskedOpaqueRow(d1, s)
		compositeUnmaskedOpaqueRowScalar(d2, s)
		if !bytes.Equal(d1, d2) {
			t.Fatalf("compositeUnmaskedOpaqueRow nBytes=%d mismatch", nBytes)
		}
		d3 := bytes.Clone(d1)
		d4 := bytes.Clone(d1)
		compositeUnmaskedOpacityRow(d3, s, 0x8123)
		compositeUnmaskedOpacityRowScalar(d4, s, 0x8123)
		if !bytes.Equal(d3, d4) {
			t.Fatalf("compositeUnmaskedOpacityRow nBytes=%d mismatch", nBytes)
		}
	}
}

func TestSIMDMulAlphaAndLuminanceBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1006))

	// Exhaustive 65,536 pairs for mulAlphaRow (256-byte row exercises full SIMD loop).
	for a := range 256 {
		got := make([]uint8, 256)
		src := make([]uint8, 256)
		for b := range 256 {
			got[b] = uint8(a)
			src[b] = uint8(b)
		}
		want := bytes.Clone(got)
		mulAlphaRow(got, src)
		mulAlphaRowScalar(want, src)
		if !bytes.Equal(got, want) {
			t.Fatalf("mulAlphaRow exhaustive mismatch for dst=%d", a)
		}
	}

	for _, n := range simdTestLengths() {
		for _, align := range []int{0, 1, 3, 7} {
			if n == 1024 && align > 1 {
				continue
			}
			// mulAlphaRow
			rawD := make([]uint8, n+align+4)
			rawS := make([]uint8, n+align+4)
			rnd.Read(rawD)
			rnd.Read(rawS)
			if n >= 48 {
				clear(rawS[align : align+16])
				for i := range 16 {
					rawS[align+16+i] = 255
					rawD[align+32+i] = 0
				}
			}
			wantD := bytes.Clone(rawD)
			mulAlphaRow(rawD[align:align+n], rawS[align:align+n])
			mulAlphaRowScalar(wantD[align:align+n], rawS[align:align+n])
			if !bytes.Equal(rawD, wantD) {
				t.Fatalf("mulAlphaRow mismatch len=%d align=%d", n, align)
			}

			// luminanceAlphaRow
			rawLumGot := make([]uint8, n+align+4)
			rawLumWant := make([]uint8, n+align+4)
			rnd.Read(rawLumGot)
			copy(rawLumWant, rawLumGot)
			rawRGBA := make([]uint8, 4*n+align+4)
			rnd.Read(rawRGBA)
			if n >= 5 {
				copy(rawRGBA[align:align+4], []uint8{0, 0, 0, 0})
				copy(rawRGBA[align+4:align+8], []uint8{255, 255, 255, 255})
				copy(rawRGBA[align+8:align+12], []uint8{255, 0, 0, 128})
				copy(rawRGBA[align+12:align+16], []uint8{0, 255, 0, 0})
				copy(rawRGBA[align+16:align+20], []uint8{0, 0, 255, 255})
			}
			luminanceAlphaRow(rawLumGot[align:align+n], rawRGBA[align:align+4*n])
			luminanceAlphaRowScalar(rawLumWant[align:align+n], rawRGBA[align:align+4*n])
			if !bytes.Equal(rawLumGot, rawLumWant) {
				t.Fatalf("luminanceAlphaRow mismatch len=%d align=%d", n, align)
			}
		}
	}
}

func TestSIMDGradientOpaqueRowsBitExact(t *testing.T) {
	rnd := rand.New(rand.NewSource(1007))
	stopSets := [][]GradStop{
		// Standard 2-stop 0..1
		{
			{StopColor: color.NRGBA{255, 0, 0, 255}, Offset: 0, Opacity: 1},
			{StopColor: color.NRGBA{0, 0, 255, 255}, Offset: 1, Opacity: 1},
		},
		// Subrange 3-stop
		{
			{StopColor: color.NRGBA{255, 255, 255, 255}, Offset: 0.15, Opacity: 1},
			{StopColor: color.NRGBA{255, 128, 0, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{0, 64, 255, 255}, Offset: 0.85, Opacity: 1},
		},
		// Hard-edge duplicate stop offsets + multi-stop straddling
		{
			{StopColor: color.NRGBA{10, 20, 30, 255}, Offset: 0.0, Opacity: 1},
			{StopColor: color.NRGBA{200, 100, 50, 255}, Offset: 0.25, Opacity: 1},
			{StopColor: color.NRGBA{50, 200, 100, 255}, Offset: 0.25, Opacity: 1},
			{StopColor: color.NRGBA{100, 50, 200, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{250, 250, 10, 255}, Offset: 0.75, Opacity: 1},
			{StopColor: color.NRGBA{0, 255, 255, 255}, Offset: 1.0, Opacity: 1},
		},
		// Initial duplicate stop (off1 == off2 == 0)
		{
			{StopColor: color.NRGBA{255, 0, 0, 255}, Offset: 0.0, Opacity: 1},
			{StopColor: color.NRGBA{0, 255, 0, 255}, Offset: 0.0, Opacity: 1},
			{StopColor: color.NRGBA{0, 0, 255, 255}, Offset: 1.0, Opacity: 1},
		},
		// Degenerate identical stops (s0Off == sLastOff)
		{
			{StopColor: color.NRGBA{255, 0, 0, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{0, 0, 255, 255}, Offset: 0.5, Opacity: 1},
		},
		// Out-of-range monotonic offsets (< 0 and > 1)
		{
			{StopColor: color.NRGBA{255, 10, 20, 255}, Offset: -0.25, Opacity: 1},
			{StopColor: color.NRGBA{20, 255, 10, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{10, 20, 255, 255}, Offset: 1.25, Opacity: 1},
		},
	}

	matrices := []Matrix2D{
		Identity,
		Identity.Rotate(0.45).Scale(1.25, 0.8),
		Identity.Scale(1, -1), // introduces -0.0 in off-diagonal terms
		{A: 0.01, B: 0.005, C: -0.005, D: 0.01, E: 0.1, F: 0.2},
	}

	grads := []*Gradient{
		// Linear horizontal
		{Points: [5]float64{0, 0, 1, 0, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Linear vertical
		{Points: [5]float64{0, 0, 0, 1, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Linear diagonal
		{Points: [5]float64{0, 0, 1, 1, 0}, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Radial centered
		{Points: [5]float64{0.5, 0.5, 0.5, 0.5, 0.5}, IsRadial: true, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Radial focal (off-center, exercises dd < epsilonF*t*t near focal point)
		{Points: [5]float64{0.5, 0.5, 0.25, 0.3, 0.5}, IsRadial: true, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
		// Radial focal very close to boundary (high eccentricity)
		{Points: [5]float64{0.5, 0.5, 0.99, 0.5, 0.5}, IsRadial: true, Bounds: struct{ X, Y, W, H float64 }{10, 10, 80, 80}},
	}

	// Test every length 0..67 and 1024 on representative configs, plus exhaustive matrix/stop/spread grid.
	lengths := simdTestLengths()
	for _, n := range lengths {
		mask := make([]uint16, n)
		for i := range n {
			switch {
			case i < n/5:
				mask[i] = 0
			case i%13 == 0:
				mask[i] = 0x3456
			case i%13 == 1:
				mask[i] = 0x8000
			default:
				mask[i] = 0xffff
			}
		}
		bg := make([]uint8, 4*n)
		rnd.Read(bg)

		for gi, base := range grads {
			if n > 20 && n != 67 && n != 1024 && gi%2 == 1 {
				continue
			}
			for _, spread := range []SpreadMethod{PadSpread, RepeatSpread, ReflectSpread} {
				g := *base
				g.Spread = spread
				g.Stops = stopSets[gi%len(stopSets)]
				g.Matrix = matrices[(gi+int(spread))%len(matrices)]
				var sp GradSpan
				p := g.FillSpan(&sp, nil, 1.0, Identity)
				if p.Span == nil {
					t.Fatalf("unexpected nil span")
				}
				y := 34 // passes near focal point y = 10 + 0.3*80 = 34
				fy := float64(y) + 0.5
				fyC := float64(fy * sp.toGrad.C)
				fyD := float64(fy * sp.toGrad.D)
				got := bytes.Clone(bg)
				want := bytes.Clone(bg)
				switch sp.kind {
				case gradSpanLinear:
					gradLinearOpaqueRow(&sp, got, mask, 5, fyC, fyD)
					gradLinearOpaqueRowScalar(&sp, want, mask, 5, fyC, fyD)
				case gradSpanRadialCentered:
					gradRadialCenteredOpaqueRow(&sp, got, mask, 5, fyC, fyD)
					gradRadialCenteredOpaqueRowScalar(&sp, want, mask, 5, fyC, fyD)
				case gradSpanRadialFocal:
					gradRadialFocalOpaqueRow(&sp, got, mask, 5, fyC, fyD)
					gradRadialFocalOpaqueRowScalar(&sp, want, mask, 5, fyC, fyD)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("grad=%d spread=%d len=%d mismatch (maxDiff=%d)", gi, spread, n, maxByteDiff(got, want))
				}
			}
		}
	}

	// Exhaustive stop/spread/matrix/x0/y grid including negative x0 and NaN edge cases.
	const n = 100
	maskFull := make([]uint16, n)
	for i := range maskFull {
		maskFull[i] = 0xffff
	}
	maskMixed := make([]uint16, n)
	for i := range maskMixed {
		switch i % 11 {
		case 0:
			maskMixed[i] = 0
		case 1:
			maskMixed[i] = 0x1234
		default:
			maskMixed[i] = 0xffff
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
						continue
					}
					for _, x0 := range []int{-12, 0, 10} {
						for _, y := range []int{-5, 34, 50, 95} {
							fy := float64(y) + 0.5
							fyC := float64(fy * sp.toGrad.C)
							fyD := float64(fy * sp.toGrad.D)
							for _, mask := range [][]uint16{maskFull, maskMixed} {
								got := bytes.Clone(bg)
								want := bytes.Clone(bg)
								switch sp.kind {
								case gradSpanLinear:
									gradLinearOpaqueRow(&sp, got, mask, x0, fyC, fyD)
									gradLinearOpaqueRowScalar(&sp, want, mask, x0, fyC, fyD)
								case gradSpanRadialCentered:
									gradRadialCenteredOpaqueRow(&sp, got, mask, x0, fyC, fyD)
									gradRadialCenteredOpaqueRowScalar(&sp, want, mask, x0, fyC, fyD)
								case gradSpanRadialFocal:
									gradRadialFocalOpaqueRow(&sp, got, mask, x0, fyC, fyD)
									gradRadialFocalOpaqueRowScalar(&sp, want, mask, x0, fyC, fyD)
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

	// NaN-edge case: singular matrix -> Inf/NaN in toGrad.
	for _, spread := range []SpreadMethod{PadSpread, RepeatSpread, ReflectSpread} {
		for _, kind := range []gradSpanKind{gradSpanLinear, gradSpanRadialCentered, gradSpanRadialFocal} {
			g := Gradient{
				Points:   [5]float64{0.5, 0.5, 0.25, 0.3, 0.5},
				IsRadial: kind != gradSpanLinear,
				Spread:   spread,
				Stops:    stopSets[1],
				Bounds:   struct{ X, Y, W, H float64 }{0, 0, 100, 100},
			}
			var sp GradSpan
			g.FillSpan(&sp, nil, 1.0, Identity)
			sp.kind = kind
			sp.toGrad = Matrix2D{A: math.NaN(), B: 0, C: 0, D: 1, E: 0, F: 0}
			sp.d = 1
			sp.dx = 1
			sp.r = 1
			sp.den = 0.5
			got := bytes.Clone(bg)
			want := bytes.Clone(bg)
			switch kind {
			case gradSpanLinear:
				gradLinearOpaqueRow(&sp, got, maskFull, 0, 0, 0.5)
				gradLinearOpaqueRowScalar(&sp, want, maskFull, 0, 0, 0.5)
			case gradSpanRadialCentered:
				gradRadialCenteredOpaqueRow(&sp, got, maskFull, 0, 0, 0.5)
				gradRadialCenteredOpaqueRowScalar(&sp, want, maskFull, 0, 0, 0.5)
			case gradSpanRadialFocal:
				gradRadialFocalOpaqueRow(&sp, got, maskFull, 0, 0, 0.5)
				gradRadialFocalOpaqueRowScalar(&sp, want, maskFull, 0, 0, 0.5)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("NaN grad kind=%d spread=%d mismatch", kind, spread)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Microbenchmarks comparing SIMD dispatch vs *Scalar for all 15 kernels
// ---------------------------------------------------------------------------

func BenchmarkKernelsSIMDvsScalar(b *testing.B) {
	for _, n := range []int{64, 1024} {
		rnd := rand.New(rand.NewSource(2000 + int64(n)))
		cells := make([]float32, n)
		cells[2] = 1.0
		cells[n-3] = -1.0
		out := make([]uint16, n)

		b.Run(fmt.Sprintf("rowAlphasNonZero/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				rowAlphasNonZero(cells, out)
			}
		})
		b.Run(fmt.Sprintf("rowAlphasNonZero/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				rowAlphasNonZeroScalar(cells, out)
			}
		})

		b.Run(fmt.Sprintf("rowAlphasEvenOdd/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				rowAlphasEvenOdd(cells, out)
			}
		})
		b.Run(fmt.Sprintf("rowAlphasEvenOdd/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				rowAlphasEvenOddScalar(cells, out)
			}
		})

		mask := make([]uint16, n)
		for i := range mask {
			if i >= 2 && i < n-2 {
				mask[i] = 0xffff
			}
		}
		mask[1], mask[n-2] = 0x8000, 0x4000
		maskBuf := make([]uint16, n)
		b.Run(fmt.Sprintf("scaleCoverage/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				copy(maskBuf, mask)
				scaleCoverage(maskBuf, 0x8000)
			}
		})
		b.Run(fmt.Sprintf("scaleCoverage/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				copy(maskBuf, mask)
				scaleCoverageScalar(maskBuf, 0x8000)
			}
		})

		alphaPix := make([]uint8, n)
		b.Run(fmt.Sprintf("drawAlphaRow/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				drawAlphaRow(alphaPix, mask)
			}
		})
		b.Run(fmt.Sprintf("drawAlphaRow/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				drawAlphaRowScalar(alphaPix, mask)
			}
		})

		pix := make([]uint8, 4*n)
		rnd.Read(pix)
		opaqueC := color.RGBA64{0xcc00, 0x3300, 0x3300, 0xffff}
		semiC := color.RGBA64{0x6600, 0x1900, 0x1900, 0x8000}
		b.Run(fmt.Sprintf("blendRowOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendRow(pix, mask, opaqueC)
			}
		})
		b.Run(fmt.Sprintf("blendRowOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendRowScalar(pix, mask, opaqueC)
			}
		})
		b.Run(fmt.Sprintf("blendRowSemi/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendRow(pix, mask, semiC)
			}
		})
		b.Run(fmt.Sprintf("blendRowSemi/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendRowScalar(pix, mask, semiC)
			}
		})

		am := make([]uint8, n)
		for i := range am {
			if i >= 4 && i < n-4 {
				am[i] = 255
			}
		}
		am[3], am[n-4] = 128, 192
		b.Run(fmt.Sprintf("blendMaskedRow/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendMaskedRow(pix, mask, am, opaqueC)
			}
		})
		b.Run(fmt.Sprintf("blendMaskedRow/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				blendMaskedRowScalar(pix, mask, am, opaqueC)
			}
		})

		src := make([]uint8, 4*n)
		for i := range n {
			a := uint8(180)
			src[4*i+0] = uint8(i) % a
			src[4*i+1] = uint8(i*3) % a
			src[4*i+2] = uint8(i*7) % a
			src[4*i+3] = a
		}
		b.Run(fmt.Sprintf("compositeUnmaskedOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeUnmaskedOpaqueRow(pix, src)
			}
		})
		b.Run(fmt.Sprintf("compositeUnmaskedOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeUnmaskedOpaqueRowScalar(pix, src)
			}
		})
		b.Run(fmt.Sprintf("compositeUnmaskedOpacity/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeUnmaskedOpacityRow(pix, src, 0x8000)
			}
		})
		b.Run(fmt.Sprintf("compositeUnmaskedOpacity/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeUnmaskedOpacityRowScalar(pix, src, 0x8000)
			}
		})
		amHalf := make([]uint8, n)
		for i := range amHalf {
			amHalf[i] = 180
		}
		b.Run(fmt.Sprintf("compositeMaskedOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeMaskedOpaqueRow(pix, src, amHalf)
			}
		})
		b.Run(fmt.Sprintf("compositeMaskedOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeMaskedOpaqueRowScalar(pix, src, amHalf)
			}
		})
		b.Run(fmt.Sprintf("compositeMaskedOpacity/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeMaskedOpacityRow(pix, src, amHalf, 0x8000)
			}
		})
		b.Run(fmt.Sprintf("compositeMaskedOpacity/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				compositeMaskedOpacityRowScalar(pix, src, amHalf, 0x8000)
			}
		})

		maDst := make([]uint8, n)
		maSrc := make([]uint8, n)
		rnd.Read(maDst)
		rnd.Read(maSrc)
		b.Run(fmt.Sprintf("mulAlphaRow/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				mulAlphaRow(maDst, maSrc)
			}
		})
		b.Run(fmt.Sprintf("mulAlphaRow/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				mulAlphaRowScalar(maDst, maSrc)
			}
		})

		lumDst := make([]uint8, n)
		b.Run(fmt.Sprintf("luminanceAlphaRow/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				luminanceAlphaRow(lumDst, src)
			}
		})
		b.Run(fmt.Sprintf("luminanceAlphaRow/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				luminanceAlphaRowScalar(lumDst, src)
			}
		})

		// Gradients
		stops := []GradStop{
			{StopColor: color.NRGBA{255, 0, 0, 255}, Offset: 0, Opacity: 1},
			{StopColor: color.NRGBA{0, 255, 0, 255}, Offset: 0.5, Opacity: 1},
			{StopColor: color.NRGBA{0, 0, 255, 255}, Offset: 1, Opacity: 1},
		}
		var spLin, spRad, spFoc GradSpan
		(&Gradient{
			Points: [5]float64{0, 0, 1, 0, 0},
			Stops:  stops,
			Matrix: Identity,
			Bounds: struct{ X, Y, W, H float64 }{0, 0, float64(n), float64(n)},
		}).FillSpan(&spLin, nil, 1, Identity)
		(&Gradient{
			Points:   [5]float64{0.5, 0.5, 0.5, 0.5, 0.5},
			IsRadial: true,
			Stops:    stops,
			Matrix:   Identity,
			Bounds:   struct{ X, Y, W, H float64 }{0, 0, float64(n), float64(n)},
		}).FillSpan(&spRad, nil, 1, Identity)
		(&Gradient{
			Points:   [5]float64{0.5, 0.5, 0.3, 0.3, 0.5},
			IsRadial: true,
			Stops:    stops,
			Matrix:   Identity,
			Bounds:   struct{ X, Y, W, H float64 }{0, 0, float64(n), float64(n)},
		}).FillSpan(&spFoc, nil, 1, Identity)

		fy := float64(n)/2 + 0.5
		b.Run(fmt.Sprintf("gradLinearOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradLinearOpaqueRow(&spLin, pix, mask, 0, fy*spLin.toGrad.C, fy*spLin.toGrad.D)
			}
		})
		b.Run(fmt.Sprintf("gradLinearOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradLinearOpaqueRowScalar(&spLin, pix, mask, 0, fy*spLin.toGrad.C, fy*spLin.toGrad.D)
			}
		})
		b.Run(fmt.Sprintf("gradRadialCenteredOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradRadialCenteredOpaqueRow(&spRad, pix, mask, 0, fy*spRad.toGrad.C, fy*spRad.toGrad.D)
			}
		})
		b.Run(fmt.Sprintf("gradRadialCenteredOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradRadialCenteredOpaqueRowScalar(&spRad, pix, mask, 0, fy*spRad.toGrad.C, fy*spRad.toGrad.D)
			}
		})
		b.Run(fmt.Sprintf("gradRadialFocalOpaque/SIMD/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradRadialFocalOpaqueRow(&spFoc, pix, mask, 0, fy*spFoc.toGrad.C, fy*spFoc.toGrad.D)
			}
		})
		b.Run(fmt.Sprintf("gradRadialFocalOpaque/Scalar/%d", n), func(b *testing.B) {
			for b.Loop() {
				gradRadialFocalOpaqueRowScalar(&spFoc, pix, mask, 0, fy*spFoc.toGrad.C, fy*spFoc.toGrad.D)
			}
		})
	}
}
