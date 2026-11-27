// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package rasterx

import (
	"encoding/binary"
	"image/color"
	"math"
	"simd/archsimd"
)

// hasAVX2 caches the runtime AVX2 feature check once at package init.
// archsimd.X86.AVX2() guarantees both AVX and AVX2 are supported.
// All package-level tables below are plain Go arrays so package init executes
// zero AVX/AVX2 instructions on pre-AVX2 CPUs.
var hasAVX2 = archsimd.X86.AVX2()

var (
	// Reorders the 4x64-bit chunks produced by 256-bit VPACKUSDW
	// ([0..3, 8..11, 4..7, 12..15]) into contiguous [0..15] order via VPERMD.
	permPack16Tbl = [8]uint32{0, 1, 4, 5, 2, 3, 6, 7}

	// Broadcasts two pixel lanes across RGBA channels of two pixels in Uint32x8.
	permDup01Tbl = [8]uint32{0, 0, 0, 0, 1, 1, 1, 1}
	permDup23Tbl = [8]uint32{2, 2, 2, 2, 3, 3, 3, 3}
	permDup45Tbl = [8]uint32{4, 4, 4, 4, 5, 5, 5, 5}
	permDup67Tbl = [8]uint32{6, 6, 6, 6, 7, 7, 7, 7}

	// Extracts byte 1 of each uint16 lane in a Uint16x16 into disjoint halves
	// of the two 128-bit lanes for final GetLo().Or(GetHi()) packing to Uint8x16.
	shufOdd16To8Tbl = [32]int8{
		1, 3, 5, 7, 9, 11, 13, 15, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, 1, 3, 5, 7, 9, 11, 13, 15,
	}

	// Extracts byte 0 of each uint32 lane from two Uint32x8s into a single Uint8x16.
	shufByte0Px01Tbl = [32]int8{
		0, 4, 8, 12, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, 0, 4, 8, 12, -1, -1, -1, -1, -1, -1, -1, -1,
	}
	shufByte0Px23Tbl = [32]int8{
		-1, -1, -1, -1, -1, -1, -1, -1, 0, 4, 8, 12, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 0, 4, 8, 12,
	}

	// Extracts byte 1 of each uint32 lane from two Uint32x8s into a single Uint8x16.
	shufByte1Px01Tbl = [32]int8{
		1, 5, 9, 13, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, 1, 5, 9, 13, -1, -1, -1, -1, -1, -1, -1, -1,
	}
	shufByte1Px23Tbl = [32]int8{
		-1, -1, -1, -1, -1, -1, -1, -1, 1, 5, 9, 13, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 1, 5, 9, 13,
	}

	// Extracts byte 3 of each uint32 lane from two Uint32x8s into a single Uint8x16.
	shufByte3Px01Tbl = [32]int8{
		3, 7, 11, 15, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1,
		-1, -1, -1, -1, 3, 7, 11, 15, -1, -1, -1, -1, -1, -1, -1, -1,
	}
	shufByte3Px23Tbl = [32]int8{
		-1, -1, -1, -1, -1, -1, -1, -1, 3, 7, 11, 15, -1, -1, -1, -1,
		-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, 3, 7, 11, 15,
	}
)

// div65535u32x8 computes exact v / 0xffff for all 0 <= v <= 0xfffeffff.
func div65535u32x8(v, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	return v.Add(vOne).Add(v.ShiftAllRight(16)).ShiftAllRight(16)
}

// div65535u32x8Byte3 computes v + 1 + (v >> 16) so that byte 3 of each lane
// equals exact (v / 0xffff) >> 8 for all 0 <= v <= 0xfffeffff.
func div65535u32x8Byte3(v, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	return v.Add(vOne).Add(v.ShiftAllRight(16))
}

// div255u32x8 computes exact x / 255 for all 0 <= x <= 255*65535.
func div255u32x8(x, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	u := x.Add(x.ShiftAllLeft(8))
	return u.Add(vOne).Add(u.ShiftAllRight(16)).ShiftAllRight(16)
}

// div255u32x8Byte3 computes u + 1 + (u >> 16) where u = x*257, so byte 3 of
// each lane equals exact (x / 255) >> 8 for all 0 <= x <= 255*65535.
func div255u32x8Byte3(x, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	u := x.Add(x.ShiftAllLeft(8))
	return u.Add(vOne).Add(u.ShiftAllRight(16))
}

// expand16BToTwo32x8 zero-extends bytes 0..7 into lo and bytes 8..15 into hi.
func expand16BToTwo32x8(v archsimd.Uint8x16) (lo, hi archsimd.Uint32x8) {
	lo = v.ExtendLo8ToUint32()
	hi = v.AsUint32x4().PermuteScalars(2, 3, 2, 3).AsUint8x16().ExtendLo8ToUint32()
	return lo, hi
}

// expandU64ToU32x8 zero-extends the 8 little-endian bytes of v into Uint32x8.
func expandU64ToU32x8(v uint64) archsimd.Uint32x8 {
	var z archsimd.Uint32x4
	return z.SetElem(0, uint32(v)).SetElem(1, uint32(v>>32)).AsUint8x16().ExtendLo8ToUint32()
}

// packTwo32x8To16B extracts one byte per uint32 lane from a (lanes 0..7) and b
// (lanes 8..15) using preloaded grouped byte shuffle masks.
func packTwo32x8To16B(a, b archsimd.Uint32x8, shuf01, shuf23 archsimd.Int8x32) archsimd.Uint8x16 {
	m := a.AsUint8x32().PermuteOrZeroGrouped(shuf01).Or(b.AsUint8x32().PermuteOrZeroGrouped(shuf23))
	return m.GetLo().Or(m.GetHi())
}

func rowAlphasNonZero(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if !hasAVX2 || n < 16 {
		rowAlphasNonZeroScalar(cells, out)
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]

	var acc float32
	var a uint16
	vA := archsimd.Uint16x16{}
	signMask := archsimd.BroadcastUint32x8(0x7fffffff)

	i := 0
	for ; i+16 <= n; i += 16 {
		c0 := archsimd.LoadFloat32x8(cells[i:])
		c1 := archsimd.LoadFloat32x8(cells[i+8:])
		if c0.ToBits().Or(c1.ToBits()).And(signMask).IsZero() {
			vA.Store(out[i:])
			continue
		}
		if c0.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i:])
		} else {
			cs := cells[i : i+8 : i+8]
			os := out[i : i+8 : i+8]
			for k := range 8 {
				if v := cs[k]; v != 0 {
					acc += v
					a = uint16(almost65536 * min(abs(acc), 1))
				}
				os[k] = a
			}
			vA = archsimd.BroadcastUint16x16(a)
		}
		if c1.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i+8:])
		} else {
			cs := cells[i+8 : i+16 : i+16]
			os := out[i+8 : i+16 : i+16]
			for k := range 8 {
				if v := cs[k]; v != 0 {
					acc += v
					a = uint16(almost65536 * min(abs(acc), 1))
				}
				os[k] = a
			}
			vA = archsimd.BroadcastUint16x16(a)
		}
	}
	if i+8 <= n {
		c0 := archsimd.LoadFloat32x8(cells[i:])
		if c0.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i:])
			i += 8
		}
	}
	for ; i < n; i++ {
		if v := cells[i]; v != 0 {
			acc += v
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		out[i] = a
	}
}

func rowAlphasEvenOdd(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if !hasAVX2 || n < 16 {
		rowAlphasEvenOddScalar(cells, out)
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]

	var acc float32
	var a uint16
	vA := archsimd.Uint16x16{}
	signMask := archsimd.BroadcastUint32x8(0x7fffffff)

	i := 0
	for ; i+16 <= n; i += 16 {
		c0 := archsimd.LoadFloat32x8(cells[i:])
		c1 := archsimd.LoadFloat32x8(cells[i+8:])
		if c0.ToBits().Or(c1.ToBits()).And(signMask).IsZero() {
			vA.Store(out[i:])
			continue
		}
		if c0.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i:])
		} else {
			cs := cells[i : i+8 : i+8]
			os := out[i : i+8 : i+8]
			for k := range 8 {
				if v := cs[k]; v != 0 {
					acc += v
					a = evenOddAlpha(acc)
				}
				os[k] = a
			}
			vA = archsimd.BroadcastUint16x16(a)
		}
		if c1.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i+8:])
		} else {
			cs := cells[i+8 : i+16 : i+16]
			os := out[i+8 : i+16 : i+16]
			for k := range 8 {
				if v := cs[k]; v != 0 {
					acc += v
					a = evenOddAlpha(acc)
				}
				os[k] = a
			}
			vA = archsimd.BroadcastUint16x16(a)
		}
	}
	if i+8 <= n {
		c0 := archsimd.LoadFloat32x8(cells[i:])
		if c0.ToBits().And(signMask).IsZero() {
			vA.GetLo().Store(out[i:])
			i += 8
		}
	}
	for ; i < n; i++ {
		if v := cells[i]; v != 0 {
			acc += v
			a = evenOddAlpha(acc)
		}
		out[i] = a
	}
}

func scaleCoverage(mask []uint16, sc uint32) {
	n := len(mask)
	if !hasAVX2 || n < 8 || sc > 0xffff {
		scaleCoverageScalar(mask, sc)
		return
	}
	mask = mask[:n:n]

	vSc := archsimd.BroadcastUint32x8(sc)
	vHalf := archsimd.BroadcastUint32x8(0x7fff)
	vOne := archsimd.BroadcastUint32x8(1)
	permPack := archsimd.LoadUint32x8Array(&permPack16Tbl)

	i := 0
	for ; i+16 <= n; i += 16 {
		vm := archsimd.LoadUint16x16(mask[i:])
		if vm.IsZero() {
			continue
		}
		lo := div65535u32x8(vm.GetLo().ExtendToUint32().Mul(vSc).Add(vHalf), vOne)
		hi := div65535u32x8(vm.GetHi().ExtendToUint32().Mul(vSc).Add(vHalf), vOne)
		packed := lo.AsInt32x8().SaturateToUint16ConcatGrouped(hi.AsInt32x8())
		packed.AsUint32x8().Permute(permPack).AsUint16x16().Store(mask[i:])
	}
	if i+8 <= n {
		vm := archsimd.LoadUint16x8(mask[i:])
		if !vm.IsZero() {
			r := div65535u32x8(vm.ExtendToUint32().Mul(vSc).Add(vHalf), vOne)
			r.GetLo().AsInt32x4().SaturateToUint16Concat(r.GetHi().AsInt32x4()).Store(mask[i:])
		}
		i += 8
	}
	if i < n {
		scaleCoverageScalar(mask[i:], sc)
	}
}

func drawAlphaRow(pix []uint8, mask []uint16) {
	n := len(mask)
	if !hasAVX2 || n < 16 {
		drawAlphaRowScalar(pix, mask)
		return
	}
	pix = pix[:n:n]
	mask = mask[:n:n]

	vFull16 := archsimd.BroadcastUint16x16(0xffff)
	vFF8 := archsimd.BroadcastUint8x16(0xff)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vOne := archsimd.BroadcastUint32x8(1)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte3Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte3Px23Tbl)

	i := 0
	for ; i+16 <= n; i += 16 {
		vm := archsimd.LoadUint16x16(mask[i:])
		if vm.IsZero() {
			continue
		}
		if vm.Xor(vFull16).IsZero() {
			vFF8.Store(pix[i:])
			continue
		}
		vd16 := archsimd.LoadUint8x16(pix[i:]).ExtendToUint16()
		dLo := vd16.GetLo().ExtendToUint32()
		dHi := vd16.GetHi().ExtendToUint32()
		mLo := vm.GetLo().ExtendToUint32()
		mHi := vm.GetHi().ExtendToUint32()

		// d*0x101*(0xffff-m) + m*0xffff, max <= 0xfffe0001 <= 0xfffeffff.
		// Exact /0xffff>>8 lands in byte 3 of div65535u32x8Byte3.
		vLo := dLo.Add(dLo.ShiftAllLeft(8)).Mul(vFFFF.Sub(mLo)).Add(mLo.ShiftAllLeft(16).Sub(mLo))
		vHi := dHi.Add(dHi.ShiftAllLeft(8)).Mul(vFFFF.Sub(mHi)).Add(mHi.ShiftAllLeft(16).Sub(mHi))
		rLo := div65535u32x8Byte3(vLo, vOne)
		rHi := div65535u32x8Byte3(vHi, vOne)
		packTwo32x8To16B(rLo, rHi, shuf01, shuf23).Store(pix[i:])
	}
	if i < n {
		drawAlphaRowScalar(pix[i:], mask[i:])
	}
}

func blendRow(p []uint8, mask []uint16, c color.RGBA64) {
	n := len(mask)
	if n == 0 {
		return
	}
	sr, sg, sb, sa := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	if sr|sg|sb|sa == 0 {
		return
	}
	if !hasAVX2 || n < 8 || sr > sa || sg > sa || sb > sa {
		blendRowScalar(p, mask, c)
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]

	vFull8 := archsimd.BroadcastUint16x8(0xffff)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vOne := archsimd.BroadcastUint32x8(1)
	perm01 := archsimd.LoadUint32x8Array(&permDup01Tbl)
	perm23 := archsimd.LoadUint32x8Array(&permDup23Tbl)
	perm45 := archsimd.LoadUint32x8Array(&permDup45Tbl)
	perm67 := archsimd.LoadUint32x8Array(&permDup67Tbl)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte3Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte3Px23Tbl)

	srcArr := [8]uint32{sr, sg, sb, sa, sr, sg, sb, sa}
	vSrc := archsimd.LoadUint32x8Array(&srcArr)

	i := 0
	if sa == 0xffff {
		px32 := uint32(uint8(sr>>8)) | uint32(uint8(sg>>8))<<8 | uint32(uint8(sb>>8))<<16 | 0xff000000
		vPx := archsimd.BroadcastUint32x8(px32).AsUint8x32()

		for ; i+8 <= n; i += 8 {
			vm := archsimd.LoadUint16x8(mask[i:])
			if vm.IsZero() {
				continue
			}
			if vm.Xor(vFull8).IsZero() {
				vPx.Store(p[4*i:])
				continue
			}
			vm32 := vm.ExtendToUint32()
			d01, d23 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i:]))
			d45, d67 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i+16:]))

			ma01 := vm32.Permute(perm01)
			r01 := div65535u32x8Byte3(d01.Add(d01.ShiftAllLeft(8)).Mul(vFFFF.Sub(ma01)).Add(vSrc.Mul(ma01)), vOne)
			ma23 := vm32.Permute(perm23)
			r23 := div65535u32x8Byte3(d23.Add(d23.ShiftAllLeft(8)).Mul(vFFFF.Sub(ma23)).Add(vSrc.Mul(ma23)), vOne)
			packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(p[4*i:])

			ma45 := vm32.Permute(perm45)
			r45 := div65535u32x8Byte3(d45.Add(d45.ShiftAllLeft(8)).Mul(vFFFF.Sub(ma45)).Add(vSrc.Mul(ma45)), vOne)
			ma67 := vm32.Permute(perm67)
			r67 := div65535u32x8Byte3(d67.Add(d67.ShiftAllLeft(8)).Mul(vFFFF.Sub(ma67)).Add(vSrc.Mul(ma67)), vOne)
			packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(p[4*i+16:])
		}
		if i < n {
			blendRowScalar(p[4*i:], mask[i:], c)
		}
		return
	}

	vSa := archsimd.BroadcastUint32x8(sa)
	vA257Full := archsimd.BroadcastUint32x8((0xffff - sa) * 0x101)
	srcFullArr := [8]uint32{sr * 0xffff, sg * 0xffff, sb * 0xffff, sa * 0xffff, sr * 0xffff, sg * 0xffff, sb * 0xffff, sa * 0xffff}
	vSrcFull := archsimd.LoadUint32x8Array(&srcFullArr)

	for ; i+8 <= n; i += 8 {
		vm := archsimd.LoadUint16x8(mask[i:])
		if vm.IsZero() {
			continue
		}
		d01, d23 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i:]))
		d45, d67 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i+16:]))

		if vm.Xor(vFull8).IsZero() {
			r01 := div65535u32x8Byte3(d01.Mul(vA257Full).Add(vSrcFull), vOne)
			r23 := div65535u32x8Byte3(d23.Mul(vA257Full).Add(vSrcFull), vOne)
			packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(p[4*i:])

			r45 := div65535u32x8Byte3(d45.Mul(vA257Full).Add(vSrcFull), vOne)
			r67 := div65535u32x8Byte3(d67.Mul(vA257Full).Add(vSrcFull), vOne)
			packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(p[4*i+16:])
			continue
		}

		vm32 := vm.ExtendToUint32()

		ma01 := vm32.Permute(perm01)
		a01 := vFFFF.Sub(div65535u32x8(vSa.Mul(ma01), vOne))
		r01 := div65535u32x8Byte3(d01.Add(d01.ShiftAllLeft(8)).Mul(a01).Add(vSrc.Mul(ma01)), vOne)

		ma23 := vm32.Permute(perm23)
		a23 := vFFFF.Sub(div65535u32x8(vSa.Mul(ma23), vOne))
		r23 := div65535u32x8Byte3(d23.Add(d23.ShiftAllLeft(8)).Mul(a23).Add(vSrc.Mul(ma23)), vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(p[4*i:])

		ma45 := vm32.Permute(perm45)
		a45 := vFFFF.Sub(div65535u32x8(vSa.Mul(ma45), vOne))
		r45 := div65535u32x8Byte3(d45.Add(d45.ShiftAllLeft(8)).Mul(a45).Add(vSrc.Mul(ma45)), vOne)

		ma67 := vm32.Permute(perm67)
		a67 := vFFFF.Sub(div65535u32x8(vSa.Mul(ma67), vOne))
		r67 := div65535u32x8Byte3(d67.Add(d67.ShiftAllLeft(8)).Mul(a67).Add(vSrc.Mul(ma67)), vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(p[4*i+16:])
	}
	if i < n {
		blendRowScalar(p[4*i:], mask[i:], c)
	}
}

func blendMaskedPair(d, ma, am, vColor, vFFFF, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	s := div255u32x8(vColor.Mul(am), vOne)
	sa := s.PermuteScalarsGrouped(3, 3, 3, 3)
	a := vFFFF.Sub(div65535u32x8(sa.Mul(ma), vOne))
	v := d.Add(d.ShiftAllLeft(8)).Mul(a).Add(s.Mul(ma))
	return div65535u32x8Byte3(v, vOne)
}

func blendMaskedRow(p []uint8, mask []uint16, alphaMask []uint8, c color.RGBA64) {
	n := len(mask)
	if n == 0 {
		return
	}
	cr, cg, cb, ca := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	if cr|cg|cb|ca == 0 {
		return
	}
	if !hasAVX2 || n < 8 || cr > ca || cg > ca || cb > ca {
		blendMaskedRowScalar(p, mask, alphaMask, c)
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]
	alphaMask = alphaMask[:n:n]

	vFull8 := archsimd.BroadcastUint16x8(0xffff)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vOne := archsimd.BroadcastUint32x8(1)
	perm01 := archsimd.LoadUint32x8Array(&permDup01Tbl)
	perm23 := archsimd.LoadUint32x8Array(&permDup23Tbl)
	perm45 := archsimd.LoadUint32x8Array(&permDup45Tbl)
	perm67 := archsimd.LoadUint32x8Array(&permDup67Tbl)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte3Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte3Px23Tbl)

	colorArr := [8]uint32{cr, cg, cb, ca, cr, cg, cb, ca}
	vColor := archsimd.LoadUint32x8Array(&colorArr)
	vCa := archsimd.BroadcastUint32x8(ca)

	var vPx archsimd.Uint8x32
	if ca == 0xffff {
		px32 := uint32(uint8(cr>>8)) | uint32(uint8(cg>>8))<<8 | uint32(uint8(cb>>8))<<16 | 0xff000000
		vPx = archsimd.BroadcastUint32x8(px32).AsUint8x32()
	}

	i := 0
	for ; i+8 <= n; i += 8 {
		am64 := binary.LittleEndian.Uint64(alphaMask[i : i+8])
		if am64 == 0 {
			continue
		}
		vm := archsimd.LoadUint16x8(mask[i:])
		if vm.IsZero() {
			continue
		}
		if ca == 0xffff && am64 == 0xffffffffffffffff && vm.Xor(vFull8).IsZero() {
			vPx.Store(p[4*i:])
			continue
		}

		vm32 := vm.ExtendToUint32()
		d01, d23 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i:]))
		d45, d67 := expand16BToTwo32x8(archsimd.LoadUint8x16(p[4*i+16:]))

		if am64 == 0xffffffffffffffff {
			ma01 := vm32.Permute(perm01)
			a01 := vFFFF.Sub(div65535u32x8(vCa.Mul(ma01), vOne))
			r01 := div65535u32x8Byte3(d01.Add(d01.ShiftAllLeft(8)).Mul(a01).Add(vColor.Mul(ma01)), vOne)

			ma23 := vm32.Permute(perm23)
			a23 := vFFFF.Sub(div65535u32x8(vCa.Mul(ma23), vOne))
			r23 := div65535u32x8Byte3(d23.Add(d23.ShiftAllLeft(8)).Mul(a23).Add(vColor.Mul(ma23)), vOne)
			packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(p[4*i:])

			ma45 := vm32.Permute(perm45)
			a45 := vFFFF.Sub(div65535u32x8(vCa.Mul(ma45), vOne))
			r45 := div65535u32x8Byte3(d45.Add(d45.ShiftAllLeft(8)).Mul(a45).Add(vColor.Mul(ma45)), vOne)

			ma67 := vm32.Permute(perm67)
			a67 := vFFFF.Sub(div65535u32x8(vCa.Mul(ma67), vOne))
			r67 := div65535u32x8Byte3(d67.Add(d67.ShiftAllLeft(8)).Mul(a67).Add(vColor.Mul(ma67)), vOne)
			packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(p[4*i+16:])
			continue
		}

		vam32 := expandU64ToU32x8(am64)
		r01 := blendMaskedPair(d01, vm32.Permute(perm01), vam32.Permute(perm01), vColor, vFFFF, vOne)
		r23 := blendMaskedPair(d23, vm32.Permute(perm23), vam32.Permute(perm23), vColor, vFFFF, vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(p[4*i:])

		r45 := blendMaskedPair(d45, vm32.Permute(perm45), vam32.Permute(perm45), vColor, vFFFF, vOne)
		r67 := blendMaskedPair(d67, vm32.Permute(perm67), vam32.Permute(perm67), vColor, vFFFF, vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(p[4*i+16:])
	}
	if i < n {
		blendMaskedRowScalar(p[4*i:], mask[i:], alphaMask[i:], c)
	}
}

// compositeOpaquePair computes exact min(((d*(255-sa8)*0x101)/255) + s*0x101, 0xffff)
// for two RGBA pixels in Uint32x8; the 8-bit result sits in byte 1 of each lane.
func compositeOpaquePair(d, s, v255, v66049, vFFFF, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	sa := s.PermuteScalarsGrouped(3, 3, 3, 3)
	// d*(255-sa)*257/255 == div65535(d*(255-sa)*257*257), max = 65025*66049 = 0xfffe0001.
	u := d.Mul(v255.Sub(sa)).Mul(v66049)
	q := div65535u32x8(u, vOne)
	return q.Add(s.Add(s.ShiftAllLeft(8))).Min(vFFFF)
}

func compositeUnmaskedOpaqueRow(dRow, sRow []uint8) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if !hasAVX2 || nBytes < 32 {
		compositeUnmaskedOpaqueRowScalar(dRow, sRow)
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]

	vAlphaMask := archsimd.BroadcastUint32x8(0xff000000)
	v255 := archsimd.BroadcastUint32x8(255)
	v66049 := archsimd.BroadcastUint32x8(0x101 * 0x101)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vOne := archsimd.BroadcastUint32x8(1)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte1Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte1Px23Tbl)

	i := 0
	for ; i+32 <= nBytes; i += 32 {
		vs := archsimd.LoadUint8x32(sRow[i:])
		if vs.IsZero() {
			continue
		}
		if vs.AsUint32x8().And(vAlphaMask).Xor(vAlphaMask).IsZero() {
			vs.Store(dRow[i:])
			continue
		}
		vd := archsimd.LoadUint8x32(dRow[i:])
		s01, s23 := expand16BToTwo32x8(vs.GetLo())
		d01, d23 := expand16BToTwo32x8(vd.GetLo())
		r01 := compositeOpaquePair(d01, s01, v255, v66049, vFFFF, vOne)
		r23 := compositeOpaquePair(d23, s23, v255, v66049, vFFFF, vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[i:])

		s45, s67 := expand16BToTwo32x8(vs.GetHi())
		d45, d67 := expand16BToTwo32x8(vd.GetHi())
		r45 := compositeOpaquePair(d45, s45, v255, v66049, vFFFF, vOne)
		r67 := compositeOpaquePair(d67, s67, v255, v66049, vFFFF, vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[i+16:])
	}
	if i < nBytes {
		compositeUnmaskedOpaqueRowScalar(dRow[i:], sRow[i:])
	}
}

// compositeOpacityPair computes exact min(d*a + s*op16, 0xffff*255) / 255 >> 8
// where a = 0xffff - (sa*op16)/255; the 8-bit result sits in byte 3 of each lane.
func compositeOpacityPair(d, s, vOp, vFFFF, vMaxNum, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	sa := s.PermuteScalarsGrouped(3, 3, 3, 3)
	a := vFFFF.Sub(div255u32x8(sa.Mul(vOp), vOne))
	// Max d*a + s*op16 <= 33,422,850 (never overflows uint32 even for super-luminous inputs).
	num := d.Mul(a).Add(s.Mul(vOp)).Min(vMaxNum)
	return div255u32x8Byte3(num, vOne)
}

func compositeUnmaskedOpacityRow(dRow, sRow []uint8, op16 uint32) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if !hasAVX2 || nBytes < 32 || op16 > 0xffff {
		compositeUnmaskedOpacityRowScalar(dRow, sRow, op16)
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]

	vOp := archsimd.BroadcastUint32x8(op16)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vMaxNum := archsimd.BroadcastUint32x8(0xffff * 255)
	vOne := archsimd.BroadcastUint32x8(1)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte3Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte3Px23Tbl)

	i := 0
	for ; i+32 <= nBytes; i += 32 {
		vs := archsimd.LoadUint8x32(sRow[i:])
		if vs.IsZero() {
			continue
		}
		vd := archsimd.LoadUint8x32(dRow[i:])
		s01, s23 := expand16BToTwo32x8(vs.GetLo())
		d01, d23 := expand16BToTwo32x8(vd.GetLo())
		r01 := compositeOpacityPair(d01, s01, vOp, vFFFF, vMaxNum, vOne)
		r23 := compositeOpacityPair(d23, s23, vOp, vFFFF, vMaxNum, vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[i:])

		s45, s67 := expand16BToTwo32x8(vs.GetHi())
		d45, d67 := expand16BToTwo32x8(vd.GetHi())
		r45 := compositeOpacityPair(d45, s45, vOp, vFFFF, vMaxNum, vOne)
		r67 := compositeOpacityPair(d67, s67, vOp, vFFFF, vMaxNum, vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[i+16:])
	}
	if i < nBytes {
		compositeUnmaskedOpacityRowScalar(dRow[i:], sRow[i:], op16)
	}
}

// compositeMaskedOpaquePair computes exact min((d*(0xffff-sa16))/255 + s16, 0xffff)
// where s16 = (s8 * (am8*0x101)) / 255; the 8-bit result sits in byte 1 of each lane.
func compositeMaskedOpaquePair(d, s8, am8, vFFFF, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	am257 := am8.Add(am8.ShiftAllLeft(8))
	s16 := div255u32x8(s8.Mul(am257), vOne)
	sa16 := s16.PermuteScalarsGrouped(3, 3, 3, 3)
	a := vFFFF.Sub(sa16)
	q := div255u32x8(d.Mul(a), vOne)
	return q.Add(s16).Min(vFFFF)
}

func compositeMaskedOpaqueRow(dRow, sRow, mRow []uint8) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if !hasAVX2 || w < 8 {
		compositeMaskedOpaqueRowScalar(dRow, sRow, mRow)
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]

	vAlphaMask := archsimd.BroadcastUint32x8(0xff000000)
	v255 := archsimd.BroadcastUint32x8(255)
	v66049 := archsimd.BroadcastUint32x8(0x101 * 0x101)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vOne := archsimd.BroadcastUint32x8(1)
	perm01 := archsimd.LoadUint32x8Array(&permDup01Tbl)
	perm23 := archsimd.LoadUint32x8Array(&permDup23Tbl)
	perm45 := archsimd.LoadUint32x8Array(&permDup45Tbl)
	perm67 := archsimd.LoadUint32x8Array(&permDup67Tbl)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte1Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte1Px23Tbl)

	i := 0
	for ; i+8 <= w; i += 8 {
		am64 := binary.LittleEndian.Uint64(mRow[i : i+8])
		if am64 == 0 {
			continue
		}
		vs := archsimd.LoadUint8x32(sRow[4*i:])
		if vs.IsZero() {
			continue
		}
		if am64 == 0xffffffffffffffff {
			if vs.AsUint32x8().And(vAlphaMask).Xor(vAlphaMask).IsZero() {
				vs.Store(dRow[4*i:])
				continue
			}
			vd := archsimd.LoadUint8x32(dRow[4*i:])
			s01, s23 := expand16BToTwo32x8(vs.GetLo())
			d01, d23 := expand16BToTwo32x8(vd.GetLo())
			r01 := compositeOpaquePair(d01, s01, v255, v66049, vFFFF, vOne)
			r23 := compositeOpaquePair(d23, s23, v255, v66049, vFFFF, vOne)
			packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[4*i:])

			s45, s67 := expand16BToTwo32x8(vs.GetHi())
			d45, d67 := expand16BToTwo32x8(vd.GetHi())
			r45 := compositeOpaquePair(d45, s45, v255, v66049, vFFFF, vOne)
			r67 := compositeOpaquePair(d67, s67, v255, v66049, vFFFF, vOne)
			packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[4*i+16:])
			continue
		}

		vd := archsimd.LoadUint8x32(dRow[4*i:])
		vam32 := expandU64ToU32x8(am64)

		s01, s23 := expand16BToTwo32x8(vs.GetLo())
		d01, d23 := expand16BToTwo32x8(vd.GetLo())
		r01 := compositeMaskedOpaquePair(d01, s01, vam32.Permute(perm01), vFFFF, vOne)
		r23 := compositeMaskedOpaquePair(d23, s23, vam32.Permute(perm23), vFFFF, vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[4*i:])

		s45, s67 := expand16BToTwo32x8(vs.GetHi())
		d45, d67 := expand16BToTwo32x8(vd.GetHi())
		r45 := compositeMaskedOpaquePair(d45, s45, vam32.Permute(perm45), vFFFF, vOne)
		r67 := compositeMaskedOpaquePair(d67, s67, vam32.Permute(perm67), vFFFF, vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[4*i+16:])
	}
	if i < w {
		compositeMaskedOpaqueRowScalar(dRow[4*i:], sRow[4*i:], mRow[i:])
	}
}

// compositeMaskedOpacityPair computes exact min((d*0x101*a + s16*op16)/0xffff, 0xffff) >> 8
// with exact unsigned-overflow saturation to 0xfffeffff for ill-formed super-luminous inputs.
// The 8-bit result sits in byte 3 of each lane.
func compositeMaskedOpacityPair(d, s8, am8, vOp, vFFFF, vMaxSat, vOne archsimd.Uint32x8) archsimd.Uint32x8 {
	am257 := am8.Add(am8.ShiftAllLeft(8))
	s16 := div255u32x8(s8.Mul(am257), vOne)
	sa16 := s16.PermuteScalarsGrouped(3, 3, 3, 3)
	a := vFFFF.Sub(div65535u32x8(sa16.Mul(vOp), vOne))

	t1 := d.Add(d.ShiftAllLeft(8)).Mul(a)
	t2 := s16.Mul(vOp)
	sum := t1.Add(t2)
	// Unsigned 32-bit add wraps iff sum < t1; saturate to vMaxSat (0xfffeffff)
	// before exact /0xffff so super-luminous pixels clamp to 0xff branchlessly.
	clamped := vMaxSat.IfElse(sum.Less(t1), sum.Min(vMaxSat))
	return div65535u32x8Byte3(clamped, vOne)
}

func compositeMaskedOpacityRow(dRow, sRow, mRow []uint8, op16 uint32) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if !hasAVX2 || w < 8 || op16 > 0xffff {
		compositeMaskedOpacityRowScalar(dRow, sRow, mRow, op16)
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]

	vOp := archsimd.BroadcastUint32x8(op16)
	vFFFF := archsimd.BroadcastUint32x8(0xffff)
	vMaxNum255 := archsimd.BroadcastUint32x8(0xffff * 255)
	vMaxSat := archsimd.BroadcastUint32x8(0xfffeffff)
	vOne := archsimd.BroadcastUint32x8(1)
	perm01 := archsimd.LoadUint32x8Array(&permDup01Tbl)
	perm23 := archsimd.LoadUint32x8Array(&permDup23Tbl)
	perm45 := archsimd.LoadUint32x8Array(&permDup45Tbl)
	perm67 := archsimd.LoadUint32x8Array(&permDup67Tbl)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte3Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte3Px23Tbl)

	i := 0
	for ; i+8 <= w; i += 8 {
		am64 := binary.LittleEndian.Uint64(mRow[i : i+8])
		if am64 == 0 {
			continue
		}
		vs := archsimd.LoadUint8x32(sRow[4*i:])
		if vs.IsZero() {
			continue
		}
		vd := archsimd.LoadUint8x32(dRow[4*i:])
		if am64 == 0xffffffffffffffff {
			s01, s23 := expand16BToTwo32x8(vs.GetLo())
			d01, d23 := expand16BToTwo32x8(vd.GetLo())
			r01 := compositeOpacityPair(d01, s01, vOp, vFFFF, vMaxNum255, vOne)
			r23 := compositeOpacityPair(d23, s23, vOp, vFFFF, vMaxNum255, vOne)
			packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[4*i:])

			s45, s67 := expand16BToTwo32x8(vs.GetHi())
			d45, d67 := expand16BToTwo32x8(vd.GetHi())
			r45 := compositeOpacityPair(d45, s45, vOp, vFFFF, vMaxNum255, vOne)
			r67 := compositeOpacityPair(d67, s67, vOp, vFFFF, vMaxNum255, vOne)
			packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[4*i+16:])
			continue
		}

		vam32 := expandU64ToU32x8(am64)

		s01, s23 := expand16BToTwo32x8(vs.GetLo())
		d01, d23 := expand16BToTwo32x8(vd.GetLo())
		r01 := compositeMaskedOpacityPair(d01, s01, vam32.Permute(perm01), vOp, vFFFF, vMaxSat, vOne)
		r23 := compositeMaskedOpacityPair(d23, s23, vam32.Permute(perm23), vOp, vFFFF, vMaxSat, vOne)
		packTwo32x8To16B(r01, r23, shuf01, shuf23).Store(dRow[4*i:])

		s45, s67 := expand16BToTwo32x8(vs.GetHi())
		d45, d67 := expand16BToTwo32x8(vd.GetHi())
		r45 := compositeMaskedOpacityPair(d45, s45, vam32.Permute(perm45), vOp, vFFFF, vMaxSat, vOne)
		r67 := compositeMaskedOpacityPair(d67, s67, vam32.Permute(perm67), vOp, vFFFF, vMaxSat, vOne)
		packTwo32x8To16B(r45, r67, shuf01, shuf23).Store(dRow[4*i+16:])
	}
	if i < w {
		compositeMaskedOpacityRowScalar(dRow[4*i:], sRow[4*i:], mRow[i:], op16)
	}
}

func mulAlphaRow(dst, src []uint8) {
	n := min(len(dst), len(src))
	if !hasAVX2 || n < 16 {
		mulAlphaRowScalar(dst, src)
		return
	}
	dst = dst[:n:n]
	src = src[:n:n]

	vZero := archsimd.Uint8x16{}
	vFF := archsimd.BroadcastUint8x16(0xff)
	v128 := archsimd.BroadcastUint16x16(128)
	shufOdd := archsimd.LoadInt8x32Array(&shufOdd16To8Tbl)

	i := 0
	for ; i+16 <= n; i += 16 {
		vs := archsimd.LoadUint8x16(src[i:])
		if vs.Xor(vFF).IsZero() {
			continue
		}
		if vs.IsZero() {
			vZero.Store(dst[i:])
			continue
		}
		vd := archsimd.LoadUint8x16(dst[i:])
		if vd.IsZero() {
			continue
		}
		// Exact (d*s + 127) / 255 == (t + (t >> 8)) >> 8 where t = d*s + 128 <= 65153.
		// Final u = t + (t >> 8) <= 65407 fits in uint16; result is in byte 1 of each lane.
		t := vd.ExtendToUint16().Mul(vs.ExtendToUint16()).Add(v128)
		u := t.Add(t.ShiftAllRight(8))
		shuf := u.AsUint8x32().PermuteOrZeroGrouped(shufOdd)
		shuf.GetLo().Or(shuf.GetHi()).Store(dst[i:])
	}
	if i < n {
		mulAlphaRowScalar(dst[i:], src[i:])
	}
}

// luminance8 computes 8 luminance values in Uint32x8 (each in 0..255) from 32B RGBA.
func luminance8(px archsimd.Uint32x8, vFF, v2126, v7152, v722, vMagic archsimd.Uint32x8) archsimd.Uint32x8 {
	r := px.And(vFF)
	g := px.ShiftAllRight(8).And(vFF)
	b := px.ShiftAllRight(16).And(vFF)
	sum := r.Mul(v2126).Add(g.Mul(v7152)).Add(b.Mul(v722))
	// Exact /10000 for 0 <= sum <= 2,550,000 via (sum * 3518437209) >> 45.
	even := sum.MulWidenEven(vMagic).ShiftAllRight(45)
	odd := sum.AsUint64x4().ShiftAllRight(32).AsUint32x8().MulWidenEven(vMagic).ShiftAllRight(45)
	return even.Or(odd.ShiftAllLeft(32)).AsUint32x8()
}

func luminanceAlphaRow(dst, srcRGBA []uint8) {
	n := min(len(dst), len(srcRGBA)/4)
	if !hasAVX2 || n < 8 {
		luminanceAlphaRowScalar(dst, srcRGBA)
		return
	}
	dst = dst[:n:n]
	srcRGBA = srcRGBA[: 4*n : 4*n]

	vFF := archsimd.BroadcastUint32x8(0xff)
	v2126 := archsimd.BroadcastUint32x8(2126)
	v7152 := archsimd.BroadcastUint32x8(7152)
	v722 := archsimd.BroadcastUint32x8(722)
	vMagic := archsimd.BroadcastUint32x8(3518437209)
	shuf01 := archsimd.LoadInt8x32Array(&shufByte0Px01Tbl)
	shuf23 := archsimd.LoadInt8x32Array(&shufByte0Px23Tbl)

	i := 0
	for ; i+16 <= n; i += 16 {
		y0 := luminance8(archsimd.LoadUint8x32(srcRGBA[4*i:]).AsUint32x8(), vFF, v2126, v7152, v722, vMagic)
		y1 := luminance8(archsimd.LoadUint8x32(srcRGBA[4*i+32:]).AsUint32x8(), vFF, v2126, v7152, v722, vMagic)
		packTwo32x8To16B(y0, y1, shuf01, shuf23).Store(dst[i:])
	}
	if i+8 <= n {
		y0 := luminance8(archsimd.LoadUint8x32(srcRGBA[4*i:]).AsUint32x8(), vFF, v2126, v7152, v722, vMagic)
		shuf := y0.AsUint8x32().PermuteOrZeroGrouped(shuf01)
		out8 := shuf.GetLo().Or(shuf.GetHi()).AsUint32x4()
		binary.LittleEndian.PutUint32(dst[i:i+4], out8.GetElem(0))
		binary.LittleEndian.PutUint32(dst[i+4:i+8], out8.GetElem(1))
		i += 8
	}
	if i < n {
		luminanceAlphaRowScalar(dst[i:], srcRGBA[4*i:])
	}
}

// gradSegAVX2 holds the active stop segment constants for 4-wide Float64x4
// opaque gradient interpolation (strictly non-FMA: separate Mul and Add).
type gradSegAVX2 struct {
	stops    []stop
	spread   SpreadMethod
	seg      int
	firstPx  uint32
	lastPx   uint32
	vFirstPx archsimd.Uint8x16
	vLastPx  archsimd.Uint8x16
	s0Off    float64
	sLastOff float64
	vS0Off   archsimd.Float64x4
	vSLast   archsimd.Float64x4

	off1, off2, span float64
	r1, g1, b1       float64
	r2, g2, b2       float64

	vOff1   archsimd.Float64x4
	vOff2   archsimd.Float64x4
	vSpan   archsimd.Float64x4
	vSegLo  archsimd.Float64x4
	vR1     archsimd.Float64x4
	vG1     archsimd.Float64x4
	vB1     archsimd.Float64x4
	vR2     archsimd.Float64x4
	vG2     archsimd.Float64x4
	vB2     archsimd.Float64x4
	vZero   archsimd.Float64x4
	vOne    archsimd.Float64x4
	vHalf   archsimd.Float64x4
	vTwo    archsimd.Float64x4
	vInv256 archsimd.Float64x4
	vAlpha  archsimd.Uint32x4
	unitSeg bool
	okSpan  bool
}

func initGradSegAVX2(st *GradTable) gradSegAVX2 {
	stops := st.stops
	firstPx := uint32(uint8(st.first.R>>8)) | uint32(uint8(st.first.G>>8))<<8 | uint32(uint8(st.first.B>>8))<<16 | 0xff000000
	lastPx := uint32(uint8(st.last.R>>8)) | uint32(uint8(st.last.G>>8))<<8 | uint32(uint8(st.last.B>>8))<<16 | 0xff000000
	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	g := gradSegAVX2{
		stops:    stops,
		spread:   st.spread,
		seg:      1,
		firstPx:  firstPx,
		lastPx:   lastPx,
		vFirstPx: archsimd.BroadcastUint32x4(firstPx).AsUint8x16(),
		vLastPx:  archsimd.BroadcastUint32x4(lastPx).AsUint8x16(),
		s0Off:    s0Off,
		sLastOff: sLastOff,
		vS0Off:   archsimd.BroadcastFloat64x4(s0Off),
		vSLast:   archsimd.BroadcastFloat64x4(sLastOff),
		vOne:     archsimd.BroadcastFloat64x4(1.0),
		vHalf:    archsimd.BroadcastFloat64x4(0.5),
		vTwo:     archsimd.BroadcastFloat64x4(2.0),
		vInv256:  archsimd.BroadcastFloat64x4(1.0 / 256.0),
		vAlpha:   archsimd.BroadcastUint32x4(0xff000000),
	}
	g.loadSeg(1)
	return g
}

func (g *gradSegAVX2) loadSeg(seg int) {
	g.seg = seg
	s1, s2 := &g.stops[seg-1], &g.stops[seg]
	g.off1, g.off2 = s1.offset, s2.offset
	g.span = g.off2 - g.off1
	g.r1, g.g1, g.b1 = s1.rf, s1.gf, s1.bf
	g.r2, g.g2, g.b2 = s2.rf, s2.gf, s2.bf
	g.vOff1 = archsimd.BroadcastFloat64x4(g.off1)
	g.vOff2 = archsimd.BroadcastFloat64x4(g.off2)
	g.vSpan = archsimd.BroadcastFloat64x4(g.span)
	segLo := g.off1
	if g.spread == PadSpread && segLo < 0 {
		segLo = 0
	}
	g.vSegLo = archsimd.BroadcastFloat64x4(segLo)
	g.vR1 = archsimd.BroadcastFloat64x4(g.r1)
	g.vG1 = archsimd.BroadcastFloat64x4(g.g1)
	g.vB1 = archsimd.BroadcastFloat64x4(g.b1)
	g.vR2 = archsimd.BroadcastFloat64x4(g.r2)
	g.vG2 = archsimd.BroadcastFloat64x4(g.g2)
	g.vB2 = archsimd.BroadcastFloat64x4(g.b2)
	g.unitSeg = g.off1 == 0 && g.span == 1
	g.okSpan = g.span > 0 && !math.IsInf(g.span, 0)
}

// storePad4 is the hot inlineable PadSpread fast path; misses go to storePadFallback4.
func (g *gradSegAVX2) storePad4(dst []uint8, vT archsimd.Float64x4) {
	if g.okSpan {
		var inSeg archsimd.Mask64x4
		if g.off2 < 1.0 {
			inSeg = vT.Greater(g.vSegLo).And(vT.LessEqual(g.vOff2))
		} else {
			inSeg = vT.Greater(g.vSegLo).And(vT.Less(g.vOne))
		}
		if inSeg.ToBits() == 0xf {
			g.interpStore4(dst, vT)
			return
		}
	}
	g.storePadFallback4(dst, vT)
}

//go:noinline
func (g *gradSegAVX2) storePadFallback4(dst []uint8, vT archsimd.Float64x4) {
	allLast := vT.GreaterEqual(g.vOne).Or(vT.Greater(g.vZero).And(vT.Greater(g.vSLast)))
	if allLast.ToBits() == 0xf {
		g.vLastPx.Store(dst)
		return
	}
	allFirst := vT.Less(g.vOne).And(vT.LessEqual(g.vZero).Or(vT.LessEqual(g.vS0Off)))
	if allFirst.ToBits() == 0xf {
		g.vFirstPx.Store(dst)
		return
	}
	var ts [4]float64
	vT.StoreArray(&ts)
	for k := range 4 {
		binary.LittleEndian.PutUint32(dst[4*k:4*k+4], g.evalPostSpreadScalar(ts[k]))
	}
}

// storeRepeat4 is the hot inlineable RepeatSpread fast path.
func (g *gradSegAVX2) storeRepeat4(dst []uint8, vT archsimd.Float64x4) {
	vT = vT.Sub(vT.Floor())
	if g.okSpan && vT.Greater(g.vOff1).And(vT.LessEqual(g.vOff2)).ToBits() == 0xf {
		g.interpStore4(dst, vT)
		return
	}
	g.storeSpreadFallback4(dst, vT)
}

// storeReflect4 is the hot inlineable ReflectSpread fast path.
func (g *gradSegAVX2) storeReflect4(dst []uint8, vT archsimd.Float64x4) {
	vT = vT.Sub(g.vTwo.Mul(vT.Mul(g.vHalf).Floor()))
	vT = g.vTwo.Sub(vT).IfElse(vT.Greater(g.vOne), vT)
	if g.okSpan && vT.Greater(g.vOff1).And(vT.LessEqual(g.vOff2)).ToBits() == 0xf {
		g.interpStore4(dst, vT)
		return
	}
	g.storeSpreadFallback4(dst, vT)
}

//go:noinline
func (g *gradSegAVX2) storeSpreadFallback4(dst []uint8, vT archsimd.Float64x4) {
	if vT.LessEqual(g.vS0Off).ToBits() == 0xf {
		g.vFirstPx.Store(dst)
		return
	}
	if vT.Greater(g.vSLast).ToBits() == 0xf {
		g.vLastPx.Store(dst)
		return
	}
	var ts [4]float64
	vT.StoreArray(&ts)
	for k := range 4 {
		binary.LittleEndian.PutUint32(dst[4*k:4*k+4], g.evalPostSpreadScalar(ts[k]))
	}
}

func (g *gradSegAVX2) interpStore4(dst []uint8, vT archsimd.Float64x4) {
	vTp := vT
	if !g.unitSeg {
		vTp = vT.Sub(g.vOff1).Div(g.vSpan)
	}
	vOm := g.vOne.Sub(vTp)
	// Strictly separate Mul and Add (VMULPD + VADDPD, never FMA).
	ri := g.vR1.Mul(vOm).Add(g.vR2.Mul(vTp)).Mul(g.vInv256).ConvertToInt32().AsUint32x4()
	gi := g.vG1.Mul(vOm).Add(g.vG2.Mul(vTp)).Mul(g.vInv256).ConvertToInt32().AsUint32x4()
	bi := g.vB1.Mul(vOm).Add(g.vB2.Mul(vTp)).Mul(g.vInv256).ConvertToInt32().AsUint32x4()
	px := ri.Or(gi.ShiftAllLeft(8)).Or(bi.ShiftAllLeft(16)).Or(g.vAlpha)
	px.AsUint8x16().Store(dst)
}

func (g *gradSegAVX2) evalPostSpreadScalar(t float64) uint32 {
	if g.spread == PadSpread {
		if t >= 1 {
			return g.lastPx
		}
		if !(t > 0) || !(t > g.s0Off) {
			return g.firstPx
		}
		if t > g.sLastOff {
			return g.lastPx
		}
	} else {
		if !(t > g.s0Off) {
			return g.firstPx
		}
		if t > g.sLastOff {
			return g.lastPx
		}
	}
	if !(t > g.off1) || t > g.off2 {
		g.loadSeg(findGradStop(g.stops, g.seg, t))
	}
	tp := (t - g.off1) / g.span
	om := 1 - tp
	r8 := uint8((float64(g.r1*om) + float64(g.r2*tp)) / 256)
	g8 := uint8((float64(g.g1*om) + float64(g.g2*tp)) / 256)
	b8 := uint8((float64(g.b1*om) + float64(g.b2*tp)) / 256)
	return uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
}

func (g *gradSegAVX2) evalPreSpreadScalar(t float64) uint32 {
	switch g.spread {
	case RepeatSpread:
		t -= math.Floor(t)
	case ReflectSpread:
		if t -= float64(2 * math.Floor(t/2)); t > 1 {
			t = 2 - t
		}
	}
	return g.evalPostSpreadScalar(t)
}

//go:noinline
func (g *gradSegAVX2) storeFocalEpsFallback4(dst []uint8, vDd, vT archsimd.Float64x4, epsBits uint8) {
	if epsBits == 0xf {
		g.vLastPx.Store(dst)
		return
	}
	var dds, ts [4]float64
	vDd.StoreArray(&dds)
	vT.StoreArray(&ts)
	for k := range 4 {
		if dds[k] < float64(epsilonF*ts[k])*ts[k] {
			binary.LittleEndian.PutUint32(dst[4*k:4*k+4], g.lastPx)
		} else {
			binary.LittleEndian.PutUint32(dst[4*k:4*k+4], g.evalPreSpreadScalar(ts[k]))
		}
	}
}

func gradLinearOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	st := sp.table
	if !hasAVX2 || n < 4 || len(st.stops) < 2 || x0 < -(1<<48) || x0 > (1<<48)-n {
		gradLinearOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}

	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	dx, dy, d := sp.dx, sp.dy, sp.d
	p1x, p1y := sp.p1x, sp.p1y

	// Axis-aligned vertical gradient (PadSpread): t is row-constant; delegate to AVX2 blendRow.
	if st.spread == PadSpread && dx == 0 && math.Float64bits(aB) == 0 && x0 >= 0 && aA*0 == 0 && ((fyC+aE)-p1x)*0 == 0 {
		gy := (0.0 + fyD) + aF
		t := float64(dy*(gy-p1y)) / d
		seg := 1
		blendRow(pix, mask, st.colorAt(t, &seg))
		return
	}

	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	g := initGradSegAVX2(st)
	fxInit := [4]float64{float64(x0) + 0.5, float64(x0+1) + 0.5, float64(x0+2) + 0.5, float64(x0+3) + 0.5}
	vFx := archsimd.LoadFloat64x4Array(&fxInit)
	vStep4 := archsimd.BroadcastFloat64x4(4.0)

	vAA := archsimd.BroadcastFloat64x4(aA)
	vAE := archsimd.BroadcastFloat64x4(aE)
	vFyC := archsimd.BroadcastFloat64x4(fyC)
	vDx := archsimd.BroadcastFloat64x4(dx)
	vD := archsimd.BroadcastFloat64x4(d)
	vP1x := archsimd.BroadcastFloat64x4(p1x)

	// Axis-aligned horizontal PadSpread shortcut matching scalar's exact arithmetic.
	if st.spread == PadSpread && dy == 0 && math.Float64bits(aB) == 0 && x0 >= 0 && dy*(((0.0+fyD)+aF)-p1y) == 0 {
		i := 0
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vGx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vT := vDx.Mul(vGx.Sub(vP1x)).Div(vD)
				g.storePad4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradLinearOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
		if i < n {
			gradLinearOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
		}
		return
	}

	vAB := archsimd.BroadcastFloat64x4(aB)
	vAF := archsimd.BroadcastFloat64x4(aF)
	vFyD := archsimd.BroadcastFloat64x4(fyD)
	vDy := archsimd.BroadcastFloat64x4(dy)
	vP1y := archsimd.BroadcastFloat64x4(p1y)

	i := 0
	switch st.spread {
	case PadSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vGx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vGy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vT := vDx.Mul(vGx.Sub(vP1x)).Add(vDy.Mul(vGy.Sub(vP1y))).Div(vD)
				g.storePad4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradLinearOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	case RepeatSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vGx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vGy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vT := vDx.Mul(vGx.Sub(vP1x)).Add(vDy.Mul(vGy.Sub(vP1y))).Div(vD)
				g.storeRepeat4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradLinearOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	default: // ReflectSpread
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vGx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vGy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vT := vDx.Mul(vGx.Sub(vP1x)).Add(vDy.Mul(vGy.Sub(vP1y))).Div(vD)
				g.storeReflect4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradLinearOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	}
	if i < n {
		gradLinearOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}

func gradRadialCenteredOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	st := sp.table
	if !hasAVX2 || n < 4 || len(st.stops) < 2 || x0 < -(1<<48) || x0 > (1<<48)-n {
		gradRadialCenteredOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	cx, cy := sp.cx, sp.cy
	r2 := sp.r * sp.r

	g := initGradSegAVX2(st)
	fxInit := [4]float64{float64(x0) + 0.5, float64(x0+1) + 0.5, float64(x0+2) + 0.5, float64(x0+3) + 0.5}
	vFx := archsimd.LoadFloat64x4Array(&fxInit)
	vStep4 := archsimd.BroadcastFloat64x4(4.0)

	vAA := archsimd.BroadcastFloat64x4(aA)
	vAE := archsimd.BroadcastFloat64x4(aE)
	vFyC := archsimd.BroadcastFloat64x4(fyC)
	vCx := archsimd.BroadcastFloat64x4(cx)
	vR2 := archsimd.BroadcastFloat64x4(r2)

	// Axis-aligned fast path: toGrad.B == +0.0 and fx > 0 => dy and (dy*dy)/r2 are row-constant.
	if math.Float64bits(aB) == 0 && x0 >= 0 {
		dy := ((0.0 + fyD) + aF) - cy
		vDy2r2 := archsimd.BroadcastFloat64x4(float64((dy * dy) / r2))
		i := 0
		switch st.spread {
		case PadSpread:
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
					vT := vDx.Mul(vDx).Div(vR2).Add(vDy2r2).Sqrt()
					g.storePad4(pix[4*i:], vT)
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		case RepeatSpread:
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
					vT := vDx.Mul(vDx).Div(vR2).Add(vDy2r2).Sqrt()
					g.storeRepeat4(pix[4*i:], vT)
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		default: // ReflectSpread
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
					vT := vDx.Mul(vDx).Div(vR2).Add(vDy2r2).Sqrt()
					g.storeReflect4(pix[4*i:], vT)
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		}
		if i < n {
			gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
		}
		return
	}

	vAB := archsimd.BroadcastFloat64x4(aB)
	vAF := archsimd.BroadcastFloat64x4(aF)
	vFyD := archsimd.BroadcastFloat64x4(fyD)
	vCy := archsimd.BroadcastFloat64x4(cy)

	i := 0
	switch st.spread {
	case PadSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
				vDy := vFx.Mul(vAB).Add(vFyD).Add(vAF).Sub(vCy)
				vT := vDx.Mul(vDx).Div(vR2).Add(vDy.Mul(vDy).Div(vR2)).Sqrt()
				g.storePad4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	case RepeatSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
				vDy := vFx.Mul(vAB).Add(vFyD).Add(vAF).Sub(vCy)
				vT := vDx.Mul(vDx).Div(vR2).Add(vDy.Mul(vDy).Div(vR2)).Sqrt()
				g.storeRepeat4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	default: // ReflectSpread
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vDx := vFx.Mul(vAA).Add(vFyC).Add(vAE).Sub(vCx)
				vDy := vFx.Mul(vAB).Add(vFyD).Add(vAF).Sub(vCy)
				vT := vDx.Mul(vDx).Div(vR2).Add(vDy.Mul(vDy).Div(vR2)).Sqrt()
				g.storeReflect4(pix[4*i:], vT)
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	}
	if i < n {
		gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}

func gradRadialFocalOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	st := sp.table
	if !hasAVX2 || n < 4 || len(st.stops) < 2 || x0 < -(1<<48) || x0 > (1<<48)-n {
		gradRadialFocalOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	fxp, fyp, r := sp.fx, sp.fy, sp.r
	gx, gy, den := sp.gx, sp.gy, sp.den

	g := initGradSegAVX2(st)
	fxInit := [4]float64{float64(x0) + 0.5, float64(x0+1) + 0.5, float64(x0+2) + 0.5, float64(x0+3) + 0.5}
	vFx := archsimd.LoadFloat64x4Array(&fxInit)
	vStep4 := archsimd.BroadcastFloat64x4(4.0)

	vAA := archsimd.BroadcastFloat64x4(aA)
	vAE := archsimd.BroadcastFloat64x4(aE)
	vFyC := archsimd.BroadcastFloat64x4(fyC)
	vR := archsimd.BroadcastFloat64x4(r)
	vFxp := archsimd.BroadcastFloat64x4(fxp)
	vGx := archsimd.BroadcastFloat64x4(gx)
	vDen := archsimd.BroadcastFloat64x4(den)
	vEps := archsimd.BroadcastFloat64x4(epsilonF)

	// Axis-aligned fast path: toGrad.B == +0.0 and fx > 0 => py, dy, gy*dy, dy*dy are row-constant.
	if math.Float64bits(aB) == 0 && x0 >= 0 {
		py := (0.0 + fyD) + aF
		dy := py/r - fyp
		vGydy := archsimd.BroadcastFloat64x4(float64(gy * dy))
		vDydy := archsimd.BroadcastFloat64x4(float64(dy * dy))
		i := 0
		switch st.spread {
		case PadSpread:
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
					vDx := vPx.Div(vR).Sub(vFxp)
					vGd := vGx.Mul(vDx).Add(vGydy)
					vDd := vDx.Mul(vDx).Add(vDydy)
					vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
					if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
						g.storePad4(pix[4*i:], vT)
					} else {
						g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
					}
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		case RepeatSpread:
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
					vDx := vPx.Div(vR).Sub(vFxp)
					vGd := vGx.Mul(vDx).Add(vGydy)
					vDd := vDx.Mul(vDx).Add(vDydy)
					vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
					if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
						g.storeRepeat4(pix[4*i:], vT)
					} else {
						g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
					}
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		default: // ReflectSpread
			for ; i+4 <= n; i += 4 {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					vFx = vFx.Add(vStep4)
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
					vDx := vPx.Div(vR).Sub(vFxp)
					vGd := vGx.Mul(vDx).Add(vGydy)
					vDd := vDx.Mul(vDx).Add(vDydy)
					vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
					if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
						g.storeReflect4(pix[4*i:], vT)
					} else {
						g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
					}
					vFx = vFx.Add(vStep4)
					continue
				}
				gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
				vFx = vFx.Add(vStep4)
			}
		}
		if i < n {
			gradRadialFocalOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
		}
		return
	}

	vAB := archsimd.BroadcastFloat64x4(aB)
	vAF := archsimd.BroadcastFloat64x4(aF)
	vFyD := archsimd.BroadcastFloat64x4(fyD)
	vFyp := archsimd.BroadcastFloat64x4(fyp)
	vGy := archsimd.BroadcastFloat64x4(gy)

	i := 0
	switch st.spread {
	case PadSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vPy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vDx := vPx.Div(vR).Sub(vFxp)
				vDy := vPy.Div(vR).Sub(vFyp)
				vGd := vGx.Mul(vDx).Add(vGy.Mul(vDy))
				vDd := vDx.Mul(vDx).Add(vDy.Mul(vDy))
				vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
				if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
					g.storePad4(pix[4*i:], vT)
				} else {
					g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
				}
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	case RepeatSpread:
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vPy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vDx := vPx.Div(vR).Sub(vFxp)
				vDy := vPy.Div(vR).Sub(vFyp)
				vGd := vGx.Mul(vDx).Add(vGy.Mul(vDy))
				vDd := vDx.Mul(vDx).Add(vDy.Mul(vDy))
				vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
				if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
					g.storeRepeat4(pix[4*i:], vT)
				} else {
					g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
				}
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	default: // ReflectSpread
		for ; i+4 <= n; i += 4 {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				vFx = vFx.Add(vStep4)
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				vPx := vFx.Mul(vAA).Add(vFyC).Add(vAE)
				vPy := vFx.Mul(vAB).Add(vFyD).Add(vAF)
				vDx := vPx.Div(vR).Sub(vFxp)
				vDy := vPy.Div(vR).Sub(vFyp)
				vGd := vGx.Mul(vDx).Add(vGy.Mul(vDy))
				vDd := vDx.Mul(vDx).Add(vDy.Mul(vDy))
				vT := vGd.Add(vGd.Mul(vGd).Add(vDd.Mul(vDen)).Sqrt()).Div(vDen)
				if epsBits := vDd.Less(vEps.Mul(vT).Mul(vT)).ToBits(); epsBits == 0 {
					g.storeReflect4(pix[4*i:], vT)
				} else {
					g.storeFocalEpsFallback4(pix[4*i:], vDd, vT, epsBits)
				}
				vFx = vFx.Add(vStep4)
				continue
			}
			gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*(i+4)], mask[i:i+4], x0+i, fyC, fyD)
			vFx = vFx.Add(vStep4)
		}
	}
	if i < n {
		gradRadialFocalOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}
