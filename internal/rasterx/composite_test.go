// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"testing"
)

func fillSolidRGBA(img *image.RGBA, c color.RGBA) {
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func TestCompositeOverMatchesScannerGV(t *testing.T) {
	const w, h = 16, 16

	bgColors := []color.RGBA{
		{0, 0, 0, 0},
		{255, 255, 255, 255},
		{20, 80, 140, 255},
		{10, 40, 60, 128},
		{1, 2, 3, 5},
	}
	srcColors := []color.RGBA{
		{0, 0, 0, 0},
		{255, 0, 0, 255},
		{100, 50, 25, 128},
		{0, 128, 64, 200},
		{1, 1, 1, 1},
	}
	opacities := []float64{0, 0.000001, 0.1, 0.25, 0.5, 0.73, 0.99, 1.0, 1.5}

	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	maskVals := []uint8{0, 1, 64, 127, 128, 200, 254, 255}
	for y := range h {
		for x := range w {
			mask.SetAlpha(x, y, color.Alpha{A: maskVals[(x+y)%len(maskVals)]})
		}
	}
	clips := []image.Rectangle{
		{},
		image.Rect(3, 2, 13, 14),
		image.Rect(10, 10, 10, 10), // non-zero empty clip
	}

	for _, bg := range bgColors {
		for _, sc := range srcColors {
			for _, op := range opacities {
				for _, useMask := range []bool{false, true} {
					for _, clip := range clips {
						got := image.NewRGBA(image.Rect(0, 0, w, h))
						want := image.NewRGBA(image.Rect(0, 0, w, h))
						fillSolidRGBA(got, bg)
						fillSolidRGBA(want, bg)

						src := image.NewRGBA(image.Rect(0, 0, w, h))
						fillSolidRGBA(src, sc)

						var m *image.Alpha
						if useMask {
							m = mask
						}

						CompositeOver(got, src, op, m, clip)

						// Reference: draw full-coverage rect of premultiplied sc with ScannerGV.
						s := NewScannerGV(w, h, want, want.Bounds())
						f := NewFiller(w, h, s)
						s.SetCoverageScale(op)
						s.SetAlphaMask(m)
						s.SetClip(clip)
						s.SetPaint(ColorPaint(sc))
						AddRect(0, 0, w, h, 0, f)
						f.Draw()

						if !bytes.Equal(got.Pix, want.Pix) {
							t.Fatalf("mismatch bg=%v src=%v op=%v mask=%v clip=%v (maxDiff=%d)",
								bg, sc, op, useMask, clip, maxByteDiff(got.Pix, want.Pix))
						}
					}
				}
			}
		}
	}
}

func TestCompositeOverIsolatedGroupNoOverlapOverdarkening(t *testing.T) {
	const w, h = 32, 32

	// Background: opaque white.
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fillSolidRGBA(dst, color.RGBA{255, 255, 255, 255})

	// Render two overlapping opaque shapes into an isolated group buffer:
	// Red [4,24)x[4,24), then Blue [12,28)x[12,28).
	group := image.NewRGBA(image.Rect(0, 0, w, h))
	s := NewScannerGV(w, h, group, group.Bounds())
	f := NewFiller(w, h, s)

	s.SetPaint(ColorPaint(color.RGBA{255, 0, 0, 255}))
	AddRect(4, 4, 24, 24, 0, f)
	f.Draw()

	f.Clear()
	s.SetPaint(ColorPaint(color.RGBA{0, 0, 255, 255}))
	AddRect(12, 12, 28, 28, 0, f)
	f.Draw()

	// Composite group once at opacity=0.5 over white.
	CompositeOver(dst, group, 0.5, nil, image.Rectangle{})

	// Overlap region (16,16) must be pure 50% blue over white (127, 127, 255, 255),
	// with NO red bleed-through (which shape-by-shape opacity would produce!).
	ov := dst.RGBAAt(16, 16)
	if ov.R != ov.G || ov.B != 255 || ov.A != 255 || ov.R < 127 || ov.R > 128 {
		t.Errorf("overlap pixel (16,16) = %v; want pure 50%% blue over white (~127,127,255,255)", ov)
	}
	// Red-only region (8,8) must be 50% red over white (~255, 127, 127, 255).
	redOnly := dst.RGBAAt(8, 8)
	if redOnly.R != 255 || redOnly.G != redOnly.B || redOnly.A != 255 || redOnly.G < 127 || redOnly.G > 128 {
		t.Errorf("red-only pixel (8,8) = %v; want ~255,127,127,255", redOnly)
	}
	// Outside group (1,1) stays white.
	if out := dst.RGBAAt(1, 1); out != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("outside pixel (1,1) = %v; want white", out)
	}
}

func TestCompositeOverAtSubImageOffset(t *testing.T) {
	offset := image.Pt(13, 17)
	w, h := 24, 20

	// Zero-origin reference.
	dstRef := image.NewRGBA(image.Rect(0, 0, w, h))
	srcRef := image.NewRGBA(image.Rect(0, 0, w, h))
	mask := image.NewAlpha(image.Rect(2, 3, w-2, h-1))
	for y := range h {
		for x := range w {
			dstRef.SetRGBA(x, y, color.RGBA{uint8(x * 5), uint8(y * 7), 80, 200})
			srcRef.SetRGBA(x, y, color.RGBA{uint8(100 - x*2), uint8(y * 3), 120, 180})
			if (image.Pt(x, y)).In(mask.Rect) {
				mask.SetAlpha(x, y, color.Alpha{A: uint8((x*17 + y*29) & 0xff)})
			}
		}
	}
	clip := image.Rect(4, 2, 20, 17)
	origMaskRect := mask.Rect

	CompositeOver(dstRef, srcRef, 0.6, mask, clip)

	// Offset sub-image case (sentinel border outside sub-image must stay untouched).
	parentDst := image.NewRGBA(image.Rect(0, 0, 64, 64))
	sentinel := color.RGBA{0xde, 0xad, 0xbe, 0xef}
	fillSolidRGBA(parentDst, sentinel)
	subDst := parentDst.SubImage(image.Rect(offset.X, offset.Y, offset.X+w, offset.Y+h)).(*image.RGBA)
	subSrc := image.NewRGBA(subDst.Rect)
	for y := range h {
		for x := range w {
			subDst.SetRGBA(offset.X+x, offset.Y+y, color.RGBA{uint8(x * 5), uint8(y * 7), 80, 200})
			subSrc.SetRGBA(offset.X+x, offset.Y+y, color.RGBA{uint8(100 - x*2), uint8(y * 3), 120, 180})
		}
	}

	CompositeOverAt(subDst, subSrc, 0.6, mask, clip, offset)

	if mask.Rect != origMaskRect {
		t.Fatalf("CompositeOverAt mutated mask.Rect from %v to %v", origMaskRect, mask.Rect)
	}
	for y := range 64 {
		for x := range 64 {
			p := image.Pt(x, y)
			if p.In(subDst.Rect) {
				got := parentDst.RGBAAt(x, y)
				want := dstRef.RGBAAt(x-offset.X, y-offset.Y)
				if got != want {
					t.Fatalf("sub-image pixel (%d,%d) = %v; want %v", x, y, got, want)
				}
			} else if got := parentDst.RGBAAt(x, y); got != sentinel {
				t.Fatalf("border pixel (%d,%d) clobbered: got %v, want %v", x, y, got, sentinel)
			}
		}
	}
}

func TestCompositeOverEdgeCases(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 8, 8))
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	fillSolidRGBA(dst, color.RGBA{10, 20, 30, 255})
	fillSolidRGBA(src, color.RGBA{200, 100, 50, 255})
	before := bytes.Clone(dst.Pix)

	// Nil, NaN, <=0 opacity, and disjoint rects are no-ops.
	CompositeOver(nil, src, 0.5, nil, image.Rectangle{})
	CompositeOver(dst, nil, 0.5, nil, image.Rectangle{})
	CompositeOver(dst, src, math.NaN(), nil, image.Rectangle{})
	CompositeOver(dst, src, -1, nil, image.Rectangle{})
	CompositeOver(dst, src, 0, nil, image.Rectangle{})
	CompositeOver(dst, src, 0.5, nil, image.Rect(100, 100, 110, 110))
	CompositeOver(dst, src, 0.5, image.NewAlpha(image.Rect(100, 100, 110, 110)), image.Rectangle{})
	if !bytes.Equal(dst.Pix, before) {
		t.Fatalf("no-op CompositeOver calls modified dst")
	}

	// Non-premultiplied out-of-range source channels must saturate to 255 rather
	// than wrapping uint16 to 0.
	fillSolidRGBA(dst, color.RGBA{255, 255, 255, 255})
	fillSolidRGBA(src, color.RGBA{255, 255, 255, 128})
	CompositeOver(dst, src, 0.5, nil, image.Rectangle{})
	if px := dst.RGBAAt(0, 0); px.R != 255 || px.G != 255 || px.B != 255 || px.A != 255 {
		t.Errorf("super-luminous saturation = %v; want {255,255,255,255}", px)
	}
}

func BenchmarkCompositeOver256(b *testing.B) {
	dst := image.NewRGBA(image.Rect(0, 0, 256, 256))
	src := image.NewRGBA(image.Rect(0, 0, 256, 256))
	mask := image.NewAlpha(image.Rect(0, 0, 256, 256))
	fillSolidRGBA(dst, color.RGBA{40, 80, 120, 255})
	fillSolidRGBA(src, color.RGBA{120, 60, 30, 200})
	for i := range mask.Pix {
		mask.Pix[i] = uint8(i)
	}

	b.Run("unmasked-opacity", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			CompositeOver(dst, src, 0.5, nil, image.Rectangle{})
		}
	})
	b.Run("masked-opacity", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			CompositeOver(dst, src, 0.5, mask, image.Rectangle{})
		}
	})
}
