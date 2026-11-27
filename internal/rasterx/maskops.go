// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

// MulAlpha modulates dst in place by src/255 (rounded):
// dst[i] = uint8((uint32(dst[i])*uint32(src[i]) + 127) / 255).
func MulAlpha(dst, src []uint8) {
	mulAlphaRow(dst, src)
}

// LuminanceAlpha computes premultiplied sRGB luminance from packed RGBA pixels
// in srcRGBA into dst:
// dst[i] = uint8((2126*uint32(px[0]) + 7152*uint32(px[1]) + 722*uint32(px[2])) / 10000).
func LuminanceAlpha(dst, srcRGBA []uint8) {
	luminanceAlphaRow(dst, srcRGBA)
}
