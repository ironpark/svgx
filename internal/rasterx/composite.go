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
		compositeUnmaskedOpaqueRow(dRow, sRow)
	}
}

func compositeOverUnmaskedOpacity(dst, src *image.RGBA, r image.Rectangle, w int, op16 uint32) {
	nBytes := 4 * w
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		compositeUnmaskedOpacityRow(dRow, sRow, op16)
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
		compositeMaskedOpaqueRow(dRow, sRow, mRow)
	}
}

func compositeOverMaskedOpacity(dst, src *image.RGBA, mask *image.Alpha, r image.Rectangle, w int, op16 uint32, maskOffset image.Point) {
	nBytes := 4 * w
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dOff := dst.PixOffset(r.Min.X, y)
		sOff := src.PixOffset(r.Min.X, y)
		mOff := mask.PixOffset(r.Min.X-maskOffset.X, y-maskOffset.Y)
		dRow := dst.Pix[dOff : dOff+nBytes : dOff+nBytes]
		sRow := src.Pix[sOff : sOff+nBytes : sOff+nBytes]
		mRow := mask.Pix[mOff : mOff+w : mOff+w]
		compositeMaskedOpacityRow(dRow, sRow, mRow, op16)
	}
}
