// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"image"
	"math"
)

// CompositeOver composites premultiplied src onto premultiplied dst using exact
// SrcOver arithmetic matching ScannerGV, modulated by group opacity in [0, 1],
// an optional per-pixel alpha mask (may be nil), and an optional clip rectangle
// (zero image.Rectangle{} means unclipped).
//
// dst, src, mask, and clip share the same coordinate space. Use CompositeOverAt
// when mask and clip are expressed in target-local coordinates shifted by an
// offset relative to dst (e.g., when dst is a sub-image with non-zero Min).
func CompositeOver(dst, src *image.RGBA, opacity float64, mask *image.Alpha, clip image.Rectangle) {
	CompositeOverAt(dst, src, opacity, mask, clip, image.Point{})
}

// CompositeOverAt composites premultiplied src onto premultiplied dst using
// exact SrcOver arithmetic matching ScannerGV, modulated by opacity in [0, 1],
// an optional per-pixel alpha mask (may be nil), and an optional clip rectangle
// (zero image.Rectangle{} means unclipped).
//
// src and dst share the same coordinate space. maskOffset is added to mask.Rect
// and clip to map them into dst's coordinate space without mutating mask.Rect.
func CompositeOverAt(dst, src *image.RGBA, opacity float64, mask *image.Alpha, clip image.Rectangle, maskOffset image.Point) {
	if dst == nil || src == nil || opacity <= 0 || math.IsNaN(opacity) {
		return
	}
	var op16 uint32
	if opacity >= 1 {
		op16 = 0xffff
	} else {
		op16 = uint32(math.Round(opacity * 0xffff))
		if op16 == 0 {
			return
		}
		if op16 > 0xffff {
			op16 = 0xffff
		}
	}

	r := dst.Rect.Intersect(src.Rect)
	if clip != (image.Rectangle{}) {
		r = r.Intersect(clip.Add(maskOffset))
	}
	if mask != nil {
		r = r.Intersect(mask.Rect.Add(maskOffset))
	}
	if r.Empty() {
		return
	}

	w := r.Dx()
	if mask == nil {
		if op16 == 0xffff {
			compositeOverUnmaskedOpaque(dst, src, r, w)
		} else {
			compositeOverUnmaskedOpacity(dst, src, r, w, op16)
		}
		return
	}
	if op16 == 0xffff {
		compositeOverMaskedOpaque(dst, src, mask, r, w, maskOffset)
	} else {
		compositeOverMaskedOpacity(dst, src, mask, r, w, op16, maskOffset)
	}
}

func compositeOverUnmaskedOpaque(dst, src *image.RGBA, r image.Rectangle, w int) {
	nBytes := 4 * w
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		for i := 0; i < nBytes; i += 4 {
			sr8, sg8, sb8, sa8 := sRow[i], sRow[i+1], sRow[i+2], sRow[i+3]
			if sr8|sg8|sb8|sa8 == 0 {
				continue
			}
			if sa8 == 0xff {
				dRow[i], dRow[i+1], dRow[i+2], dRow[i+3] = sr8, sg8, sb8, 0xff
				continue
			}
			sr := uint64(sr8) * 0x101
			sg := uint64(sg8) * 0x101
			sb := uint64(sb8) * 0x101
			sa := uint64(sa8) * 0x101
			a := uint64(0xffff) - sa
			dRow[i+0] = uint8(min((uint64(dRow[i+0])*0x101*a+sr*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+1] = uint8(min((uint64(dRow[i+1])*0x101*a+sg*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+2] = uint8(min((uint64(dRow[i+2])*0x101*a+sb*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+3] = uint8(min((uint64(dRow[i+3])*0x101*a+sa*0xffff)/0xffff, 0xffff) >> 8)
		}
	}
}

func compositeOverUnmaskedOpacity(dst, src *image.RGBA, r image.Rectangle, w int, op16 uint32) {
	nBytes := 4 * w
	op := uint64(op16)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		for i := 0; i < nBytes; i += 4 {
			sr8, sg8, sb8, sa8 := sRow[i], sRow[i+1], sRow[i+2], sRow[i+3]
			if sr8|sg8|sb8|sa8 == 0 {
				continue
			}
			sr := uint64(sr8) * 0x101
			sg := uint64(sg8) * 0x101
			sb := uint64(sb8) * 0x101
			sa := uint64(sa8) * 0x101
			a := uint64(0xffff) - (sa * op / 0xffff)
			dRow[i+0] = uint8(min((uint64(dRow[i+0])*0x101*a+sr*op)/0xffff, 0xffff) >> 8)
			dRow[i+1] = uint8(min((uint64(dRow[i+1])*0x101*a+sg*op)/0xffff, 0xffff) >> 8)
			dRow[i+2] = uint8(min((uint64(dRow[i+2])*0x101*a+sb*op)/0xffff, 0xffff) >> 8)
			dRow[i+3] = uint8(min((uint64(dRow[i+3])*0x101*a+sa*op)/0xffff, 0xffff) >> 8)
		}
	}
}

func compositeOverMaskedOpaque(dst, src *image.RGBA, mask *image.Alpha, r image.Rectangle, w int, maskOffset image.Point) {
	nBytes := 4 * w
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		mOff := mask.PixOffset(r.Min.X-maskOffset.X, y-maskOffset.Y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		mRow := mask.Pix[mOff : mOff+w : mOff+w]
		for x := range w {
			am := uint64(mRow[x])
			if am == 0 {
				continue
			}
			i := 4 * x
			sr8, sg8, sb8, sa8 := sRow[i], sRow[i+1], sRow[i+2], sRow[i+3]
			if sr8|sg8|sb8|sa8 == 0 {
				continue
			}
			if am == 255 {
				if sa8 == 0xff {
					dRow[i], dRow[i+1], dRow[i+2], dRow[i+3] = sr8, sg8, sb8, 0xff
					continue
				}
				sr := uint64(sr8) * 0x101
				sg := uint64(sg8) * 0x101
				sb := uint64(sb8) * 0x101
				sa := uint64(sa8) * 0x101
				a := uint64(0xffff) - sa
				dRow[i+0] = uint8(min((uint64(dRow[i+0])*0x101*a+sr*0xffff)/0xffff, 0xffff) >> 8)
				dRow[i+1] = uint8(min((uint64(dRow[i+1])*0x101*a+sg*0xffff)/0xffff, 0xffff) >> 8)
				dRow[i+2] = uint8(min((uint64(dRow[i+2])*0x101*a+sb*0xffff)/0xffff, 0xffff) >> 8)
				dRow[i+3] = uint8(min((uint64(dRow[i+3])*0x101*a+sa*0xffff)/0xffff, 0xffff) >> 8)
				continue
			}
			sr := uint64(sr8) * 0x101 * am / 255
			sg := uint64(sg8) * 0x101 * am / 255
			sb := uint64(sb8) * 0x101 * am / 255
			sa := uint64(sa8) * 0x101 * am / 255
			a := uint64(0xffff) - sa
			dRow[i+0] = uint8(min((uint64(dRow[i+0])*0x101*a+sr*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+1] = uint8(min((uint64(dRow[i+1])*0x101*a+sg*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+2] = uint8(min((uint64(dRow[i+2])*0x101*a+sb*0xffff)/0xffff, 0xffff) >> 8)
			dRow[i+3] = uint8(min((uint64(dRow[i+3])*0x101*a+sa*0xffff)/0xffff, 0xffff) >> 8)
		}
	}
}

func compositeOverMaskedOpacity(dst, src *image.RGBA, mask *image.Alpha, r image.Rectangle, w int, op16 uint32, maskOffset image.Point) {
	nBytes := 4 * w
	op := uint64(op16)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		mOff := mask.PixOffset(r.Min.X-maskOffset.X, y-maskOffset.Y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		mRow := mask.Pix[mOff : mOff+w : mOff+w]
		for x := range w {
			am := uint64(mRow[x])
			if am == 0 {
				continue
			}
			i := 4 * x
			sr8, sg8, sb8, sa8 := sRow[i], sRow[i+1], sRow[i+2], sRow[i+3]
			if sr8|sg8|sb8|sa8 == 0 {
				continue
			}
			var sr, sg, sb, sa uint64
			if am == 255 {
				sr = uint64(sr8) * 0x101
				sg = uint64(sg8) * 0x101
				sb = uint64(sb8) * 0x101
				sa = uint64(sa8) * 0x101
			} else {
				sr = uint64(sr8) * 0x101 * am / 255
				sg = uint64(sg8) * 0x101 * am / 255
				sb = uint64(sb8) * 0x101 * am / 255
				sa = uint64(sa8) * 0x101 * am / 255
			}
			a := uint64(0xffff) - (sa * op / 0xffff)
			dRow[i+0] = uint8(min((uint64(dRow[i+0])*0x101*a+sr*op)/0xffff, 0xffff) >> 8)
			dRow[i+1] = uint8(min((uint64(dRow[i+1])*0x101*a+sg*op)/0xffff, 0xffff) >> 8)
			dRow[i+2] = uint8(min((uint64(dRow[i+2])*0x101*a+sb*op)/0xffff, 0xffff) >> 8)
			dRow[i+3] = uint8(min((uint64(dRow[i+3])*0x101*a+sa*op)/0xffff, 0xffff) >> 8)
		}
	}
}
