// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !goexperiment.simd || (!arm64 && !amd64)

package rasterx

import "image/color"

func rowAlphasNonZero(cells []float32, out []uint16) {
	rowAlphasNonZeroScalar(cells, out)
}

func rowAlphasEvenOdd(cells []float32, out []uint16) {
	rowAlphasEvenOddScalar(cells, out)
}

func scaleCoverage(mask []uint16, sc uint32) {
	scaleCoverageScalar(mask, sc)
}

func drawAlphaRow(pix []uint8, mask []uint16) {
	drawAlphaRowScalar(pix, mask)
}

func blendRow(p []uint8, mask []uint16, c color.RGBA64) {
	blendRowScalar(p, mask, c)
}

func blendMaskedRow(p []uint8, mask []uint16, alphaMask []uint8, c color.RGBA64) {
	blendMaskedRowScalar(p, mask, alphaMask, c)
}

func compositeUnmaskedOpaqueRow(dRow, sRow []uint8) {
	compositeUnmaskedOpaqueRowScalar(dRow, sRow)
}

func compositeUnmaskedOpacityRow(dRow, sRow []uint8, op16 uint32) {
	compositeUnmaskedOpacityRowScalar(dRow, sRow, op16)
}

func compositeMaskedOpaqueRow(dRow, sRow, mRow []uint8) {
	compositeMaskedOpaqueRowScalar(dRow, sRow, mRow)
}

func compositeMaskedOpacityRow(dRow, sRow, mRow []uint8, op16 uint32) {
	compositeMaskedOpacityRowScalar(dRow, sRow, mRow, op16)
}

func mulAlphaRow(dst, src []uint8) {
	mulAlphaRowScalar(dst, src)
}

func luminanceAlphaRow(dst, srcRGBA []uint8) {
	luminanceAlphaRowScalar(dst, srcRGBA)
}

func gradLinearOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	gradLinearOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
}

func gradRadialCenteredOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	gradRadialCenteredOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
}

func gradRadialFocalOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	gradRadialFocalOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
}
