// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && arm64

package rasterx

import (
	"encoding/binary"
	"image/color"
	"math"
	"simd/archsimd"
)

// ARM64 NEON implementations of all 15 rasterx hot-loop kernels.
//
// Correctness guarantees:
//   - 100% bit-for-bit identical to the *Scalar counterparts in kernels_scalar.go.
//   - ZERO floating-point FMA contraction: never calls Float32x4.MulAdd or
//     Float64x2.MulAdd; always uses separate .Mul() and .Add() so ARM64 emits
//     VFMUL + VFADD rather than VFMLA/FMADD.
//   - Small-span guards fall straight through to *Scalar to avoid SIMD setup
//     overhead on tiny spans (e.g. 24px/64px icons).

var (
	neonTblR     = [16]uint8{0, 255, 255, 255, 4, 255, 255, 255, 8, 255, 255, 255, 12, 255, 255, 255}
	neonTblG     = [16]uint8{1, 255, 255, 255, 5, 255, 255, 255, 9, 255, 255, 255, 13, 255, 255, 255}
	neonTblB     = [16]uint8{2, 255, 255, 255, 6, 255, 255, 255, 10, 255, 255, 255, 14, 255, 255, 255}
	neonTblA     = [16]uint8{3, 255, 255, 255, 7, 255, 255, 255, 11, 255, 255, 255, 15, 255, 255, 255}
	neonTblAAA   = [16]uint8{3, 3, 3, 3, 7, 7, 7, 7, 11, 11, 11, 11, 15, 15, 15, 15}
	neonTblMMMM  = [16]uint8{0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3}
	neonTblSa16  = [16]uint8{6, 7, 6, 7, 6, 7, 6, 7, 14, 15, 14, 15, 14, 15, 14, 15}
	neonTblLane0 = [16]uint8{0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3}
	neonTblLane1 = [16]uint8{4, 5, 6, 7, 4, 5, 6, 7, 4, 5, 6, 7, 4, 5, 6, 7}
	neonTblLane2 = [16]uint8{8, 9, 10, 11, 8, 9, 10, 11, 8, 9, 10, 11, 8, 9, 10, 11}
	neonTblLane3 = [16]uint8{12, 13, 14, 15, 12, 13, 14, 15, 12, 13, 14, 15, 12, 13, 14, 15}
)

// Exact unsigned integer division helpers for ARM64 NEON.

// div65535u32 computes exact floor(v / 0xffff) for 0 <= v <= 0xfffeffff.
func div65535u32(v, vOne archsimd.Uint32x4) archsimd.Uint32x4 {
	return v.Add(vOne).Add(v.ShiftAllRight(16)).ShiftAllRight(16)
}

// div65535Shift8u32 computes exact floor(v / 0xffff) >> 8 for 0 <= v <= 0xfffeffff.
func div65535Shift8u32(v, vOne archsimd.Uint32x4) archsimd.Uint32x4 {
	return v.Add(vOne).Add(v.ShiftAllRight(16)).ShiftAllRight(24)
}

// div255u32 computes exact floor(x / 255) for 0 <= x <= 255*65535 (= 16,711,425).
func div255u32(x, vOne archsimd.Uint32x4) archsimd.Uint32x4 {
	v := x.Add(x.ShiftAllLeft(8)) // x * 257 <= 0xfffe0001 <= 0xfffeffff
	return v.Add(vOne).Add(v.ShiftAllRight(16)).ShiftAllRight(16)
}

// packTopBytes4 extracts byte 3 (bits 24..31) of every uint32 lane across
// u0..u3 into a 16-byte Uint8x16 via three VUZP2 instructions (zero shifts).
func packTopBytes4(u0, u1, u2, u3 archsimd.Uint32x4) archsimd.Uint8x16 {
	p01 := u0.ReshapeToUint16s().ConcatOdd(u1.ReshapeToUint16s())
	p23 := u2.ReshapeToUint16s().ConcatOdd(u3.ReshapeToUint16s())
	return p01.ReshapeToUint8s().ConcatOdd(p23.ReshapeToUint8s())
}

// ---------------------------------------------------------------------------
// 1 & 2. rowAlphasNonZero & rowAlphasEvenOdd
// ---------------------------------------------------------------------------

func rowAlphasNonZeroChunk8(c []float32, o []uint16, acc float32, a uint16) (float32, uint16) {
	c = c[:8:8]
	o = o[:8:8]
	for k := 0; k < 8; k += 4 {
		ck := c[k : k+4 : k+4]
		ok := o[k : k+4 : k+4]
		b0 := math.Float32bits(ck[0])
		b1 := math.Float32bits(ck[1])
		b2 := math.Float32bits(ck[2])
		b3 := math.Float32bits(ck[3])
		if ((b0 | b1 | b2 | b3) & 0x7fffffff) == 0 {
			ok[0], ok[1], ok[2], ok[3] = a, a, a, a
			continue
		}
		if (b0 & 0x7fffffff) != 0 {
			acc += ck[0]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		ok[0] = a
		if (b1 & 0x7fffffff) != 0 {
			acc += ck[1]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		ok[1] = a
		if (b2 & 0x7fffffff) != 0 {
			acc += ck[2]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		ok[2] = a
		if (b3 & 0x7fffffff) != 0 {
			acc += ck[3]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		ok[3] = a
	}
	return acc, a
}

func rowAlphasNonZero(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if n < 32 {
		rowAlphasNonZeroScalar(cells, out)
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]
	var acc float32
	var a uint16
	va := archsimd.BroadcastUint16x8(0)
	i := 0
	for i+16 <= n {
		c0 := archsimd.LoadFloat32x4(cells[i:])
		c1 := archsimd.LoadFloat32x4(cells[i+4:])
		c2 := archsimd.LoadFloat32x4(cells[i+8:])
		c3 := archsimd.LoadFloat32x4(cells[i+12:])
		// Left-shifting bits by 1 clears bit 31 (sign bit), so both +0.0 and -0.0 become 0.
		b01 := c0.ToBits().Or(c1.ToBits())
		b23 := c2.ToBits().Or(c3.ToBits())
		if b01.Or(b23).ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i:])
			va.Store(out[i+8:])
			i += 16
			continue
		}
		if b01.ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i:])
		} else {
			acc, a = rowAlphasNonZeroChunk8(cells[i:], out[i:], acc, a)
			va = archsimd.BroadcastUint16x8(a)
		}
		if b23.ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i+8:])
		} else {
			acc, a = rowAlphasNonZeroChunk8(cells[i+8:], out[i+8:], acc, a)
			va = archsimd.BroadcastUint16x8(a)
		}
		i += 16
	}
	for ; i < n; i++ {
		v := cells[i]
		if v != 0 {
			acc += v
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		out[i] = a
	}
}

func rowAlphasEvenOddChunk8(c []float32, o []uint16, acc float32, a uint16) (float32, uint16) {
	c = c[:8:8]
	o = o[:8:8]
	for k := 0; k < 8; k += 4 {
		ck := c[k : k+4 : k+4]
		ok := o[k : k+4 : k+4]
		b0 := math.Float32bits(ck[0])
		b1 := math.Float32bits(ck[1])
		b2 := math.Float32bits(ck[2])
		b3 := math.Float32bits(ck[3])
		if ((b0 | b1 | b2 | b3) & 0x7fffffff) == 0 {
			ok[0], ok[1], ok[2], ok[3] = a, a, a, a
			continue
		}
		if (b0 & 0x7fffffff) != 0 {
			acc += ck[0]
			a = evenOddAlpha(acc)
		}
		ok[0] = a
		if (b1 & 0x7fffffff) != 0 {
			acc += ck[1]
			a = evenOddAlpha(acc)
		}
		ok[1] = a
		if (b2 & 0x7fffffff) != 0 {
			acc += ck[2]
			a = evenOddAlpha(acc)
		}
		ok[2] = a
		if (b3 & 0x7fffffff) != 0 {
			acc += ck[3]
			a = evenOddAlpha(acc)
		}
		ok[3] = a
	}
	return acc, a
}

func rowAlphasEvenOdd(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if n < 32 {
		rowAlphasEvenOddScalar(cells, out)
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]
	var acc float32
	var a uint16
	va := archsimd.BroadcastUint16x8(0)
	i := 0
	for i+16 <= n {
		c0 := archsimd.LoadFloat32x4(cells[i:])
		c1 := archsimd.LoadFloat32x4(cells[i+4:])
		c2 := archsimd.LoadFloat32x4(cells[i+8:])
		c3 := archsimd.LoadFloat32x4(cells[i+12:])
		b01 := c0.ToBits().Or(c1.ToBits())
		b23 := c2.ToBits().Or(c3.ToBits())
		if b01.Or(b23).ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i:])
			va.Store(out[i+8:])
			i += 16
			continue
		}
		if b01.ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i:])
		} else {
			acc, a = rowAlphasEvenOddChunk8(cells[i:], out[i:], acc, a)
			va = archsimd.BroadcastUint16x8(a)
		}
		if b23.ShiftAllLeft(1).ReduceMax() == 0 {
			va.Store(out[i+8:])
		} else {
			acc, a = rowAlphasEvenOddChunk8(cells[i+8:], out[i+8:], acc, a)
			va = archsimd.BroadcastUint16x8(a)
		}
		i += 16
	}
	for ; i < n; i++ {
		v := cells[i]
		if v != 0 {
			acc += v
			a = evenOddAlpha(acc)
		}
		out[i] = a
	}
}

// ---------------------------------------------------------------------------
// 3. scaleCoverage
// ---------------------------------------------------------------------------

func scaleCoverage(mask []uint16, sc uint32) {
	n := len(mask)
	if n < 8 || sc > 0xffff {
		scaleCoverageScalar(mask, sc)
		return
	}
	mask = mask[:n:n]
	vSc16 := archsimd.BroadcastUint16x8(uint16(sc))
	vRound := archsimd.BroadcastUint32x4(0x7fff)
	vOne := archsimd.BroadcastUint32x4(1)
	i := 0
	for i+8 <= n {
		vm := archsimd.LoadUint16x8(mask[i:])
		if vm.ReduceMax() == 0 {
			i += 8
			continue
		}
		lo := vm.MulWidenLo(vSc16).Add(vRound)
		hi := vm.HiToLo().MulWidenLo(vSc16).Add(vRound)
		// (v + 1 + (v >> 16)) has exact quotient (v / 0xffff) in the upper 16 bits of each uint32.
		lo = lo.Add(vOne).Add(lo.ShiftAllRight(16))
		hi = hi.Add(vOne).Add(hi.ShiftAllRight(16))
		lo.ReshapeToUint16s().ConcatOdd(hi.ReshapeToUint16s()).Store(mask[i:])
		i += 8
	}
	if i < n {
		scaleCoverageScalar(mask[i:], sc)
	}
}

// ---------------------------------------------------------------------------
// 4. drawAlphaRow
// ---------------------------------------------------------------------------

func drawAlphaRow(pix []uint8, mask []uint16) {
	n := len(mask)
	if n < 16 {
		drawAlphaRowScalar(pix, mask)
		return
	}
	pix = pix[:n:n]
	mask = mask[:n:n]
	vFF8 := archsimd.BroadcastUint8x16(0xff)
	vFFFF16 := archsimd.BroadcastUint16x8(0xffff)
	vOne32 := archsimd.BroadcastUint32x4(1)
	i := 0
	for i+16 <= n {
		vm0 := archsimd.LoadUint16x8(mask[i:])
		vm1 := archsimd.LoadUint16x8(mask[i+8:])
		if vm0.Or(vm1).ReduceMax() == 0 {
			i += 16
			continue
		}
		if vm0.And(vm1).ReduceMin() == 0xffff {
			vFF8.Store(pix[i:])
			i += 16
			continue
		}
		vd := archsimd.LoadUint8x16(pix[i:])
		dLo16 := vd.ExtendLo8ToUint16()
		dLo257 := dLo16.Add(dLo16.ShiftAllLeft(8))
		inv0 := vFFFF16.Sub(vm0)
		lo0 := dLo257.MulWidenLo(inv0).Add(vm0.MulWidenLo(vFFFF16))
		hi0 := dLo257.HiToLo().MulWidenLo(inv0.HiToLo()).Add(vm0.HiToLo().MulWidenLo(vFFFF16))
		u0 := lo0.Add(vOne32).Add(lo0.ShiftAllRight(16))
		u1 := hi0.Add(vOne32).Add(hi0.ShiftAllRight(16))

		dHi16 := vd.HiToLo().ExtendLo8ToUint16()
		dHi257 := dHi16.Add(dHi16.ShiftAllLeft(8))
		inv1 := vFFFF16.Sub(vm1)
		lo1 := dHi257.MulWidenLo(inv1).Add(vm1.MulWidenLo(vFFFF16))
		hi1 := dHi257.HiToLo().MulWidenLo(inv1.HiToLo()).Add(vm1.HiToLo().MulWidenLo(vFFFF16))
		u2 := lo1.Add(vOne32).Add(lo1.ShiftAllRight(16))
		u3 := hi1.Add(vOne32).Add(hi1.ShiftAllRight(16))

		packTopBytes4(u0, u1, u2, u3).Store(pix[i:])
		i += 16
	}
	if i < n {
		drawAlphaRowScalar(pix[i:], mask[i:])
	}
}

// ---------------------------------------------------------------------------
// 5. blendRow
// ---------------------------------------------------------------------------

// blend4OpaqueColor blends 4 pixels of an opaque color (sa == 0xffff) through vMa.
func blend4OpaqueColor(dst []uint8, vMa, vSr, vSg, vSb, vFFFF, vOne archsimd.Uint32x4, tblR, tblG, tblB, tblA archsimd.Uint8x16) {
	dp := archsimd.LoadUint8x16(dst)
	vA := vFFFF.Sub(vMa)
	vA257 := vA.Add(vA.ShiftAllLeft(8))

	dR := dp.LookupOrZero(tblR).ReshapeToUint32s()
	dG := dp.LookupOrZero(tblG).ReshapeToUint32s()
	dB := dp.LookupOrZero(tblB).ReshapeToUint32s()
	dA := dp.LookupOrZero(tblA).ReshapeToUint32s()

	r := div65535Shift8u32(dR.MulAdd(vA257, vSr.Mul(vMa)), vOne)
	g := div65535Shift8u32(dG.MulAdd(vA257, vSg.Mul(vMa)), vOne)
	b := div65535Shift8u32(dB.MulAdd(vA257, vSb.Mul(vMa)), vOne)
	al := div65535Shift8u32(dA.MulAdd(vA257, vFFFF.Mul(vMa)), vOne)

	r.Or(g.ShiftAllLeft(8)).Or(b.ShiftAllLeft(16)).Or(al.ShiftAllLeft(24)).ReshapeToUint8s().Store(dst)
}

// blend4SemiColor blends 4 pixels of a premultiplied semi-transparent color through vMa.
func blend4SemiColor(dst []uint8, vMa, vSr, vSg, vSb, vSa, vFFFF, vOne archsimd.Uint32x4, tblR, tblG, tblB, tblA archsimd.Uint8x16) {
	dp := archsimd.LoadUint8x16(dst)
	vA := vFFFF.Sub(div65535u32(vSa.Mul(vMa), vOne))
	vA257 := vA.Add(vA.ShiftAllLeft(8))

	dR := dp.LookupOrZero(tblR).ReshapeToUint32s()
	dG := dp.LookupOrZero(tblG).ReshapeToUint32s()
	dB := dp.LookupOrZero(tblB).ReshapeToUint32s()
	dA := dp.LookupOrZero(tblA).ReshapeToUint32s()

	r := div65535Shift8u32(dR.MulAdd(vA257, vSr.Mul(vMa)), vOne)
	g := div65535Shift8u32(dG.MulAdd(vA257, vSg.Mul(vMa)), vOne)
	b := div65535Shift8u32(dB.MulAdd(vA257, vSb.Mul(vMa)), vOne)
	al := div65535Shift8u32(dA.MulAdd(vA257, vSa.Mul(vMa)), vOne)

	r.Or(g.ShiftAllLeft(8)).Or(b.ShiftAllLeft(16)).Or(al.ShiftAllLeft(24)).ReshapeToUint8s().Store(dst)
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
	// Delegate tiny spans and ill-formed non-premultiplied colors directly to scalar.
	if n < 8 || sr > sa || sg > sa || sb > sa {
		blendRowScalar(p, mask, c)
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]

	tblR := archsimd.LoadUint8x16Array(&neonTblR)
	tblG := archsimd.LoadUint8x16Array(&neonTblG)
	tblB := archsimd.LoadUint8x16Array(&neonTblB)
	tblA := archsimd.LoadUint8x16Array(&neonTblA)
	vFFFF := archsimd.BroadcastUint32x4(0xffff)
	vOne := archsimd.BroadcastUint32x4(1)
	vSr := archsimd.BroadcastUint32x4(sr)
	vSg := archsimd.BroadcastUint32x4(sg)
	vSb := archsimd.BroadcastUint32x4(sb)

	if sa == 0xffff {
		px32 := uint32(uint8(sr>>8)) | uint32(uint8(sg>>8))<<8 | uint32(uint8(sb>>8))<<16 | 0xff000000
		vPx := archsimd.BroadcastUint32x4(px32).ReshapeToUint8s()
		i := 0
		for i+16 <= n {
			vm0 := archsimd.LoadUint16x8(mask[i:])
			vm1 := archsimd.LoadUint16x8(mask[i+8:])
			if vm0.Or(vm1).ReduceMax() == 0 {
				i += 16
				continue
			}
			if vm0.And(vm1).ReduceMin() == 0xffff {
				vPx.Store(p[4*i:])
				vPx.Store(p[4*i+16:])
				vPx.Store(p[4*i+32:])
				vPx.Store(p[4*i+48:])
				i += 16
				continue
			}
			if vm0.ReduceMax() != 0 {
				if vm0.ReduceMin() == 0xffff {
					vPx.Store(p[4*i:])
					vPx.Store(p[4*i+16:])
				} else {
					m0 := vm0.ExtendLo4ToUint32()
					if m0.ReduceMax() != 0 {
						if m0.ReduceMin() == 0xffff {
							vPx.Store(p[4*i:])
						} else {
							blend4OpaqueColor(p[4*i:], m0, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
						}
					}
					m1 := vm0.HiToLo().ExtendLo4ToUint32()
					if m1.ReduceMax() != 0 {
						if m1.ReduceMin() == 0xffff {
							vPx.Store(p[4*i+16:])
						} else {
							blend4OpaqueColor(p[4*i+16:], m1, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
						}
					}
				}
			}
			if vm1.ReduceMax() != 0 {
				if vm1.ReduceMin() == 0xffff {
					vPx.Store(p[4*i+32:])
					vPx.Store(p[4*i+48:])
				} else {
					m2 := vm1.ExtendLo4ToUint32()
					if m2.ReduceMax() != 0 {
						if m2.ReduceMin() == 0xffff {
							vPx.Store(p[4*i+32:])
						} else {
							blend4OpaqueColor(p[4*i+32:], m2, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
						}
					}
					m3 := vm1.HiToLo().ExtendLo4ToUint32()
					if m3.ReduceMax() != 0 {
						if m3.ReduceMin() == 0xffff {
							vPx.Store(p[4*i+48:])
						} else {
							blend4OpaqueColor(p[4*i+48:], m3, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
						}
					}
				}
			}
			i += 16
		}
		for i+8 <= n {
			vm := archsimd.LoadUint16x8(mask[i:])
			if vm.ReduceMax() == 0 {
				i += 8
				continue
			}
			if vm.ReduceMin() == 0xffff {
				vPx.Store(p[4*i:])
				vPx.Store(p[4*i+16:])
				i += 8
				continue
			}
			m0 := vm.ExtendLo4ToUint32()
			if m0.ReduceMax() != 0 {
				if m0.ReduceMin() == 0xffff {
					vPx.Store(p[4*i:])
				} else {
					blend4OpaqueColor(p[4*i:], m0, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
				}
			}
			m1 := vm.HiToLo().ExtendLo4ToUint32()
			if m1.ReduceMax() != 0 {
				if m1.ReduceMin() == 0xffff {
					vPx.Store(p[4*i+16:])
				} else {
					blend4OpaqueColor(p[4*i+16:], m1, vSr, vSg, vSb, vFFFF, vOne, tblR, tblG, tblB, tblA)
				}
			}
			i += 8
		}
		if i < n {
			blendRowScalar(p[4*i:], mask[i:], c)
		}
		return
	}

	// Premultiplied semi-transparent color (sa < 0xffff).
	// AoS 4-pixel path with VUZP2 byte packing (no deinterleaving or shift-OR).
	vSa := archsimd.BroadcastUint32x4(sa)
	vA257Full := archsimd.BroadcastUint32x4((0xffff - sa) * 0x101)
	vSrcFull := archsimd.LoadUint32x4Array(&[4]uint32{sr * 0xffff, sg * 0xffff, sb * 0xffff, sa * 0xffff})
	i := 0
	for i+8 <= n {
		vm := archsimd.LoadUint16x8(mask[i:])
		if vm.ReduceMax() == 0 {
			i += 8
			continue
		}
		if vm.ReduceMin() == 0xffff {
			for k := 0; k < 32; k += 16 {
				dst := p[4*i+k : 4*i+k+16 : 4*i+k+16]
				dp := archsimd.LoadUint8x16(dst)
				dLo16 := dp.ExtendLo8ToUint16()
				dHi16 := dp.HiToLo().ExtendLo8ToUint16()
				v0 := dLo16.ExtendLo4ToUint32().MulAdd(vA257Full, vSrcFull)
				v1 := dLo16.HiToLo().ExtendLo4ToUint32().MulAdd(vA257Full, vSrcFull)
				v2 := dHi16.ExtendLo4ToUint32().MulAdd(vA257Full, vSrcFull)
				v3 := dHi16.HiToLo().ExtendLo4ToUint32().MulAdd(vA257Full, vSrcFull)
				u0 := v0.Add(vOne).Add(v0.ShiftAllRight(16))
				u1 := v1.Add(vOne).Add(v1.ShiftAllRight(16))
				u2 := v2.Add(vOne).Add(v2.ShiftAllRight(16))
				u3 := v3.Add(vOne).Add(v3.ShiftAllRight(16))
				packTopBytes4(u0, u1, u2, u3).Store(dst)
			}
			i += 8
			continue
		}
		m0 := vm.ExtendLo4ToUint32()
		if m0.ReduceMax() != 0 {
			blend4SemiColor(p[4*i:], m0, vSr, vSg, vSb, vSa, vFFFF, vOne, tblR, tblG, tblB, tblA)
		}
		m1 := vm.HiToLo().ExtendLo4ToUint32()
		if m1.ReduceMax() != 0 {
			blend4SemiColor(p[4*i+16:], m1, vSr, vSg, vSb, vSa, vFFFF, vOne, tblR, tblG, tblB, tblA)
		}
		i += 8
	}
	if i < n {
		blendRowScalar(p[4*i:], mask[i:], c)
	}
}

// ---------------------------------------------------------------------------
// 6. blendMaskedRow
// ---------------------------------------------------------------------------

func blendMaskedRow(p []uint8, mask []uint16, alphaMask []uint8, c color.RGBA64) {
	n := len(mask)
	if n == 0 {
		return
	}
	cr, cg, cb, ca := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	if cr|cg|cb|ca == 0 {
		return
	}
	if n < 16 || cr > ca || cg > ca || cb > ca {
		blendMaskedRowScalar(p, mask, alphaMask, c)
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]
	alphaMask = alphaMask[:n:n]

	tblR := archsimd.LoadUint8x16Array(&neonTblR)
	tblG := archsimd.LoadUint8x16Array(&neonTblG)
	tblB := archsimd.LoadUint8x16Array(&neonTblB)
	tblA := archsimd.LoadUint8x16Array(&neonTblA)
	vFFFF := archsimd.BroadcastUint32x4(0xffff)
	vOne := archsimd.BroadcastUint32x4(1)
	vCr := archsimd.BroadcastUint32x4(cr)
	vCg := archsimd.BroadcastUint32x4(cg)
	vCb := archsimd.BroadcastUint32x4(cb)
	vCa := archsimd.BroadcastUint32x4(ca)

	if ca == 0xffff {
		px32 := uint32(uint8(cr>>8)) | uint32(uint8(cg>>8))<<8 | uint32(uint8(cb>>8))<<16 | 0xff000000
		vPx := archsimd.BroadcastUint32x4(px32).ReshapeToUint8s()
		i := 0
		for i+16 <= n {
			vam := archsimd.LoadUint8x16(alphaMask[i:])
			if vam.ReduceMax() == 0 {
				i += 16
				continue
			}
			vm0 := archsimd.LoadUint16x8(mask[i:])
			vm1 := archsimd.LoadUint16x8(mask[i+8:])
			if vm0.Or(vm1).ReduceMax() == 0 {
				i += 16
				continue
			}
			if vam.ReduceMin() == 255 && vm0.And(vm1).ReduceMin() == 0xffff {
				vPx.Store(p[4*i:])
				vPx.Store(p[4*i+16:])
				vPx.Store(p[4*i+32:])
				vPx.Store(p[4*i+48:])
				i += 16
				continue
			}
			// Mixed 16-pixel chunk: process 4 pixels at a time via scalar 4-byte alphaMask check.
			for k := 0; k < 16; k += 4 {
				am4 := binary.LittleEndian.Uint32(alphaMask[i+k : i+k+4])
				if am4 == 0 {
					continue
				}
				m := mask[i+k : i+k+4 : i+k+4]
				if m[0]|m[1]|m[2]|m[3] == 0 {
					continue
				}
				dst := p[4*(i+k) : 4*(i+k)+16 : 4*(i+k)+16]
				if am4 == 0xffffffff {
					if m[0]&m[1]&m[2]&m[3] == 0xffff {
						vPx.Store(dst)
					} else {
						vMa := archsimd.LoadUint32x4Array(&[4]uint32{uint32(m[0]), uint32(m[1]), uint32(m[2]), uint32(m[3])})
						blend4OpaqueColor(dst, vMa, vCr, vCg, vCb, vFFFF, vOne, tblR, tblG, tblB, tblA)
					}
					continue
				}
				vMa := archsimd.LoadUint32x4Array(&[4]uint32{uint32(m[0]), uint32(m[1]), uint32(m[2]), uint32(m[3])})
				vAm := archsimd.BroadcastUint32x4(am4).ReshapeToUint8s().ExtendLo8ToUint16().ExtendLo4ToUint32()
				sr := div255u32(vCr.Mul(vAm), vOne)
				sg := div255u32(vCg.Mul(vAm), vOne)
				sb := div255u32(vCb.Mul(vAm), vOne)
				sa := vAm.Add(vAm.ShiftAllLeft(8))
				vA := vFFFF.Sub(div65535u32(sa.Mul(vMa), vOne))
				vA257 := vA.Add(vA.ShiftAllLeft(8))

				dp := archsimd.LoadUint8x16(dst)
				dR := dp.LookupOrZero(tblR).ReshapeToUint32s()
				dG := dp.LookupOrZero(tblG).ReshapeToUint32s()
				dB := dp.LookupOrZero(tblB).ReshapeToUint32s()
				dA := dp.LookupOrZero(tblA).ReshapeToUint32s()

				r := div65535Shift8u32(dR.MulAdd(vA257, sr.Mul(vMa)), vOne)
				g := div65535Shift8u32(dG.MulAdd(vA257, sg.Mul(vMa)), vOne)
				b := div65535Shift8u32(dB.MulAdd(vA257, sb.Mul(vMa)), vOne)
				al := div65535Shift8u32(dA.MulAdd(vA257, sa.Mul(vMa)), vOne)
				r.Or(g.ShiftAllLeft(8)).Or(b.ShiftAllLeft(16)).Or(al.ShiftAllLeft(24)).ReshapeToUint8s().Store(dst)
			}
			i += 16
		}
		if i < n {
			blendMaskedRowScalar(p[4*i:], mask[i:], alphaMask[i:], c)
		}
		return
	}

	// Premultiplied semi-transparent color (ca < 0xffff).
	i := 0
	for i+16 <= n {
		vam := archsimd.LoadUint8x16(alphaMask[i:])
		if vam.ReduceMax() == 0 {
			i += 16
			continue
		}
		vm0 := archsimd.LoadUint16x8(mask[i:])
		vm1 := archsimd.LoadUint16x8(mask[i+8:])
		if vm0.Or(vm1).ReduceMax() == 0 {
			i += 16
			continue
		}
		for k := 0; k < 16; k += 4 {
			am4 := binary.LittleEndian.Uint32(alphaMask[i+k : i+k+4])
			if am4 == 0 {
				continue
			}
			m := mask[i+k : i+k+4 : i+k+4]
			if m[0]|m[1]|m[2]|m[3] == 0 {
				continue
			}
			dst := p[4*(i+k) : 4*(i+k)+16 : 4*(i+k)+16]
			vMa := archsimd.LoadUint32x4Array(&[4]uint32{uint32(m[0]), uint32(m[1]), uint32(m[2]), uint32(m[3])})
			if am4 == 0xffffffff {
				blend4SemiColor(dst, vMa, vCr, vCg, vCb, vCa, vFFFF, vOne, tblR, tblG, tblB, tblA)
				continue
			}
			vAm := archsimd.BroadcastUint32x4(am4).ReshapeToUint8s().ExtendLo8ToUint16().ExtendLo4ToUint32()
			sr := div255u32(vCr.Mul(vAm), vOne)
			sg := div255u32(vCg.Mul(vAm), vOne)
			sb := div255u32(vCb.Mul(vAm), vOne)
			sa := div255u32(vCa.Mul(vAm), vOne)
			vA := vFFFF.Sub(div65535u32(sa.Mul(vMa), vOne))
			vA257 := vA.Add(vA.ShiftAllLeft(8))

			dp := archsimd.LoadUint8x16(dst)
			dR := dp.LookupOrZero(tblR).ReshapeToUint32s()
			dG := dp.LookupOrZero(tblG).ReshapeToUint32s()
			dB := dp.LookupOrZero(tblB).ReshapeToUint32s()
			dA := dp.LookupOrZero(tblA).ReshapeToUint32s()

			r := div65535Shift8u32(dR.MulAdd(vA257, sr.Mul(vMa)), vOne)
			g := div65535Shift8u32(dG.MulAdd(vA257, sg.Mul(vMa)), vOne)
			b := div65535Shift8u32(dB.MulAdd(vA257, sb.Mul(vMa)), vOne)
			al := div65535Shift8u32(dA.MulAdd(vA257, sa.Mul(vMa)), vOne)
			r.Or(g.ShiftAllLeft(8)).Or(b.ShiftAllLeft(16)).Or(al.ShiftAllLeft(24)).ReshapeToUint8s().Store(dst)
		}
		i += 16
	}
	if i < n {
		blendMaskedRowScalar(p[4*i:], mask[i:], alphaMask[i:], c)
	}
}

// ---------------------------------------------------------------------------
// 7, 8, 9, 10. Composite kernels
// ---------------------------------------------------------------------------

// composite4UnmaskedOpaque computes 4 RGBA pixels of SrcOver (op16 == 0xffff)
// in pure 16-bit NEON using the exact identity for all d, sa8 in 0..255:
//
//	p = d * (255 - sa8)  (in 0..65025)
//	floor(p*257 / 255) == p + ((p + ((p + 1 + (p>>8)) >> 8)) >> 7)
//
// AddSaturated handles super-luminous pixels (sr8 > sa8) identically to min(..., 0xffff).
func composite4UnmaskedOpaque(dst []uint8, spx, tblAAA, v255_8 archsimd.Uint8x16, vOne16 archsimd.Uint16x8) {
	sA8 := spx.LookupOrZero(tblAAA)
	if sA8.ReduceMin() == 255 {
		spx.Store(dst)
		return
	}
	invA8 := v255_8.Sub(sA8)
	dpx := archsimd.LoadUint8x16(dst)

	pLo := dpx.MulWidenLo(invA8)
	q1Lo := pLo.Add(vOne16).Add(pLo.ShiftAllRight(8)).ShiftAllRight(8)
	dkLo := pLo.Add(pLo.Add(q1Lo).ShiftAllRight(7))
	sLo16 := spx.ExtendLo8ToUint16()
	resLo := dkLo.AddSaturated(sLo16.Add(sLo16.ShiftAllLeft(8)))

	dHi := dpx.HiToLo()
	invHi := invA8.HiToLo()
	sHi := spx.HiToLo()
	pHi := dHi.MulWidenLo(invHi)
	q1Hi := pHi.Add(vOne16).Add(pHi.ShiftAllRight(8)).ShiftAllRight(8)
	dkHi := pHi.Add(pHi.Add(q1Hi).ShiftAllRight(7))
	sHi16 := sHi.ExtendLo8ToUint16()
	resHi := dkHi.AddSaturated(sHi16.Add(sHi16.ShiftAllLeft(8)))

	// ConcatOdd extracts the high byte of every uint16, performing >> 8 in one instruction.
	resLo.ReshapeToUint8s().ConcatOdd(resHi.ReshapeToUint8s()).Store(dst)
}

func compositeUnmaskedOpaqueRow(dRow, sRow []uint8) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if nBytes < 16 {
		compositeUnmaskedOpaqueRowScalar(dRow, sRow)
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]
	tblAAA := archsimd.LoadUint8x16Array(&neonTblAAA)
	v255_8 := archsimd.BroadcastUint8x16(255)
	vOne16 := archsimd.BroadcastUint16x8(1)
	i := 0
	for i+16 <= nBytes {
		spx := archsimd.LoadUint8x16(sRow[i:])
		if spx.ReduceMax() == 0 {
			i += 16
			continue
		}
		composite4UnmaskedOpaque(dRow[i:], spx, tblAAA, v255_8, vOne16)
		i += 16
	}
	if i < nBytes {
		compositeUnmaskedOpaqueRowScalar(dRow[i:], sRow[i:])
	}
}

func compositeUnmaskedOpacityRow(dRow, sRow []uint8, op16 uint32) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if nBytes < 16 || op16 > 0xffff {
		compositeUnmaskedOpacityRowScalar(dRow, sRow, op16)
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]
	tblL0 := archsimd.LoadUint8x16Array(&neonTblLane0)
	tblL1 := archsimd.LoadUint8x16Array(&neonTblLane1)
	tblL2 := archsimd.LoadUint8x16Array(&neonTblLane2)
	tblL3 := archsimd.LoadUint8x16Array(&neonTblLane3)
	vOp16 := archsimd.BroadcastUint32x4(op16)
	vOp257 := archsimd.BroadcastUint32x4(op16 * 0x101)
	vFFFF := archsimd.BroadcastUint32x4(0xffff)
	vMax65535 := archsimd.BroadcastUint32x4(0xfffeffff)
	vOne := archsimd.BroadcastUint32x4(1)
	i := 0
	for i+16 <= nBytes {
		spx := archsimd.LoadUint8x16(sRow[i:])
		if spx.ReduceMax() == 0 {
			i += 16
			continue
		}
		dst := dRow[i : i+16 : i+16]
		sA4 := spx.ReshapeToUint32s().ShiftAllRight(24)
		a4 := vFFFF.Sub(div255u32(sA4.Mul(vOp16), vOne))
		// Multiply a4 by 257 once per 4 pixels and op16 by 257 once outside the loop:
		// (d*(a*257) + s*(op16*257)) / 0xffff == (d*a + s*op16) / 255 (exact).
		a257 := a4.Add(a4.ShiftAllLeft(8)).ReshapeToUint8s()

		dpx := archsimd.LoadUint8x16(dst)
		dLo16 := dpx.ExtendLo8ToUint16()
		dHi16 := dpx.HiToLo().ExtendLo8ToUint16()
		sLo16 := spx.ExtendLo8ToUint16()
		sHi16 := spx.HiToLo().ExtendLo8ToUint16()

		v0 := dLo16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL0).ReshapeToUint32s()).AddSaturated(sLo16.ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
		v1 := dLo16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL1).ReshapeToUint32s()).AddSaturated(sLo16.HiToLo().ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
		v2 := dHi16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL2).ReshapeToUint32s()).AddSaturated(sHi16.ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
		v3 := dHi16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL3).ReshapeToUint32s()).AddSaturated(sHi16.HiToLo().ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)

		u0 := v0.Add(vOne).Add(v0.ShiftAllRight(16))
		u1 := v1.Add(vOne).Add(v1.ShiftAllRight(16))
		u2 := v2.Add(vOne).Add(v2.ShiftAllRight(16))
		u3 := v3.Add(vOne).Add(v3.ShiftAllRight(16))

		packTopBytes4(u0, u1, u2, u3).Store(dst)
		i += 16
	}
	if i < nBytes {
		compositeUnmaskedOpacityRowScalar(dRow[i:], sRow[i:], op16)
	}
}

func compositeMaskedOpaqueRow(dRow, sRow, mRow []uint8) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if w < 4 {
		compositeMaskedOpaqueRowScalar(dRow, sRow, mRow)
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]

	tblAAA := archsimd.LoadUint8x16Array(&neonTblAAA)
	tblMMMM := archsimd.LoadUint8x16Array(&neonTblMMMM)
	tblSa16 := archsimd.LoadUint8x16Array(&neonTblSa16)
	v255_8 := archsimd.BroadcastUint8x16(255)
	vOne16 := archsimd.BroadcastUint16x8(1)
	vFFFF16 := archsimd.BroadcastUint16x8(0xffff)
	vOne32 := archsimd.BroadcastUint32x4(1)

	x := 0
	for x+4 <= w {
		m4 := binary.LittleEndian.Uint32(mRow[x : x+4])
		if m4 == 0 {
			x += 4
			continue
		}
		off := 4 * x
		spx := archsimd.LoadUint8x16(sRow[off:])
		if spx.ReduceMax() == 0 {
			x += 4
			continue
		}
		dst := dRow[off : off+16 : off+16]
		if m4 == 0xffffffff {
			composite4UnmaskedOpaque(dst, spx, tblAAA, v255_8, vOne16)
			x += 4
			continue
		}
		// Compute s16 = (s8 * am8 * 257) / 255 in 16-bit AoS for all 4 pixels (16 channels).
		vAm8 := archsimd.BroadcastUint32x4(m4).ReshapeToUint8s().LookupOrZero(tblMMMM)
		pLo := spx.MulWidenLo(vAm8)
		q1Lo := pLo.Add(vOne16).Add(pLo.ShiftAllRight(8)).ShiftAllRight(8)
		s16Lo := pLo.Add(pLo.Add(q1Lo).ShiftAllRight(7))

		pHi := spx.HiToLo().MulWidenLo(vAm8.HiToLo())
		q1Hi := pHi.Add(vOne16).Add(pHi.ShiftAllRight(8)).ShiftAllRight(8)
		s16Hi := pHi.Add(pHi.Add(q1Hi).ShiftAllRight(7))

		aLo16 := vFFFF16.Sub(s16Lo.ReshapeToUint8s().LookupOrZero(tblSa16).ReshapeToUint16s())
		aHi16 := vFFFF16.Sub(s16Hi.ReshapeToUint8s().LookupOrZero(tblSa16).ReshapeToUint16s())

		dpx := archsimd.LoadUint8x16(dst)
		dLo16 := dpx.ExtendLo8ToUint16()
		dHi16 := dpx.HiToLo().ExtendLo8ToUint16()

		da0 := div255u32(dLo16.MulWidenLo(aLo16), vOne32)
		da1 := div255u32(dLo16.HiToLo().MulWidenLo(aLo16.HiToLo()), vOne32)
		resLo := da0.ReshapeToUint16s().ConcatEven(da1.ReshapeToUint16s()).AddSaturated(s16Lo)

		da2 := div255u32(dHi16.MulWidenLo(aHi16), vOne32)
		da3 := div255u32(dHi16.HiToLo().MulWidenLo(aHi16.HiToLo()), vOne32)
		resHi := da2.ReshapeToUint16s().ConcatEven(da3.ReshapeToUint16s()).AddSaturated(s16Hi)

		resLo.ReshapeToUint8s().ConcatOdd(resHi.ReshapeToUint8s()).Store(dst)
		x += 4
	}
	if x < w {
		compositeMaskedOpaqueRowScalar(dRow[4*x:], sRow[4*x:], mRow[x:])
	}
}

func compositeMaskedOpacityRow(dRow, sRow, mRow []uint8, op16 uint32) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if w < 4 || op16 > 0xffff {
		compositeMaskedOpacityRowScalar(dRow, sRow, mRow, op16)
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]

	tblMMMM := archsimd.LoadUint8x16Array(&neonTblMMMM)
	tblL0 := archsimd.LoadUint8x16Array(&neonTblLane0)
	tblL1 := archsimd.LoadUint8x16Array(&neonTblLane1)
	tblL2 := archsimd.LoadUint8x16Array(&neonTblLane2)
	tblL3 := archsimd.LoadUint8x16Array(&neonTblLane3)
	vOne16 := archsimd.BroadcastUint16x8(1)
	vOp16_16 := archsimd.BroadcastUint16x8(uint16(op16))
	vOp16 := archsimd.BroadcastUint32x4(op16)
	vOp257 := archsimd.BroadcastUint32x4(op16 * 0x101)
	vFFFF := archsimd.BroadcastUint32x4(0xffff)
	vMax65535 := archsimd.BroadcastUint32x4(0xfffeffff)
	vOne32 := archsimd.BroadcastUint32x4(1)

	x := 0
	for x+4 <= w {
		m4 := binary.LittleEndian.Uint32(mRow[x : x+4])
		if m4 == 0 {
			x += 4
			continue
		}
		off := 4 * x
		spx := archsimd.LoadUint8x16(sRow[off:])
		if spx.ReduceMax() == 0 {
			x += 4
			continue
		}
		dst := dRow[off : off+16 : off+16]
		if m4 == 0xffffffff {
			sA4 := spx.ReshapeToUint32s().ShiftAllRight(24)
			a4 := vFFFF.Sub(div255u32(sA4.Mul(vOp16), vOne32))
			a257 := a4.Add(a4.ShiftAllLeft(8)).ReshapeToUint8s()

			dpx := archsimd.LoadUint8x16(dst)
			dLo16 := dpx.ExtendLo8ToUint16()
			dHi16 := dpx.HiToLo().ExtendLo8ToUint16()
			sLo16 := spx.ExtendLo8ToUint16()
			sHi16 := spx.HiToLo().ExtendLo8ToUint16()

			v0 := dLo16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL0).ReshapeToUint32s()).AddSaturated(sLo16.ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
			v1 := dLo16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL1).ReshapeToUint32s()).AddSaturated(sLo16.HiToLo().ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
			v2 := dHi16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL2).ReshapeToUint32s()).AddSaturated(sHi16.ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)
			v3 := dHi16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL3).ReshapeToUint32s()).AddSaturated(sHi16.HiToLo().ExtendLo4ToUint32().Mul(vOp257)).Min(vMax65535)

			u0 := v0.Add(vOne32).Add(v0.ShiftAllRight(16))
			u1 := v1.Add(vOne32).Add(v1.ShiftAllRight(16))
			u2 := v2.Add(vOne32).Add(v2.ShiftAllRight(16))
			u3 := v3.Add(vOne32).Add(v3.ShiftAllRight(16))

			packTopBytes4(u0, u1, u2, u3).Store(dst)
			x += 4
			continue
		}

		// Compute s16 = (s8 * am8 * 257) / 255 in 16-bit AoS for all 4 pixels.
		vAm8 := archsimd.BroadcastUint32x4(m4).ReshapeToUint8s().LookupOrZero(tblMMMM)
		pLo := spx.MulWidenLo(vAm8)
		q1Lo := pLo.Add(vOne16).Add(pLo.ShiftAllRight(8)).ShiftAllRight(8)
		s16Lo := pLo.Add(pLo.Add(q1Lo).ShiftAllRight(7))

		pHi := spx.HiToLo().MulWidenLo(vAm8.HiToLo())
		q1Hi := pHi.Add(vOne16).Add(pHi.ShiftAllRight(8)).ShiftAllRight(8)
		s16Hi := pHi.Add(pHi.Add(q1Hi).ShiftAllRight(7))

		// Extract [sa0, sa1, sa2, sa3] via two VUZP2 instructions -> compute a257 for all 4 pixels at once.
		saPairs := s16Lo.ConcatOdd(s16Hi)
		sa4 := saPairs.ConcatOdd(saPairs)
		a4 := vFFFF.Sub(div65535u32(sa4.MulWidenLo(vOp16_16), vOne32))
		a257 := a4.Add(a4.ShiftAllLeft(8)).ReshapeToUint8s()

		dpx := archsimd.LoadUint8x16(dst)
		dLo16 := dpx.ExtendLo8ToUint16()
		dHi16 := dpx.HiToLo().ExtendLo8ToUint16()

		// AddSaturated + Min(0xfffeffff) matches min((uint64(d)*0x101*a + sr*op)/0xffff, 0xffff) >> 8
		// bit-for-bit even on super-luminous inputs.
		v0 := dLo16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL0).ReshapeToUint32s()).AddSaturated(s16Lo.MulWidenLo(vOp16_16)).Min(vMax65535)
		v1 := dLo16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL1).ReshapeToUint32s()).AddSaturated(s16Lo.HiToLo().MulWidenLo(vOp16_16)).Min(vMax65535)
		v2 := dHi16.ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL2).ReshapeToUint32s()).AddSaturated(s16Hi.MulWidenLo(vOp16_16)).Min(vMax65535)
		v3 := dHi16.HiToLo().ExtendLo4ToUint32().Mul(a257.LookupOrZero(tblL3).ReshapeToUint32s()).AddSaturated(s16Hi.HiToLo().MulWidenLo(vOp16_16)).Min(vMax65535)

		u0 := v0.Add(vOne32).Add(v0.ShiftAllRight(16))
		u1 := v1.Add(vOne32).Add(v1.ShiftAllRight(16))
		u2 := v2.Add(vOne32).Add(v2.ShiftAllRight(16))
		u3 := v3.Add(vOne32).Add(v3.ShiftAllRight(16))

		packTopBytes4(u0, u1, u2, u3).Store(dst)
		x += 4
	}
	if x < w {
		compositeMaskedOpacityRowScalar(dRow[4*x:], sRow[4*x:], mRow[x:], op16)
	}
}

// ---------------------------------------------------------------------------
// 11. mulAlphaRow
// ---------------------------------------------------------------------------

func mulAlphaRow(dst, src []uint8) {
	n := min(len(dst), len(src))
	if n < 16 {
		mulAlphaRowScalar(dst, src)
		return
	}
	dst = dst[:n:n]
	src = src[:n:n]
	vZero8 := archsimd.BroadcastUint8x16(0)
	v128 := archsimd.BroadcastUint16x8(128)
	i := 0
	for i+16 <= n {
		vs := archsimd.LoadUint8x16(src[i:])
		if vs.ReduceMin() == 255 {
			i += 16
			continue
		}
		if vs.ReduceMax() == 0 {
			vZero8.Store(dst[i:])
			i += 16
			continue
		}
		vd := archsimd.LoadUint8x16(dst[i:])
		if vd.ReduceMax() == 0 {
			i += 16
			continue
		}
		tLo := vd.MulWidenLo(vs).Add(v128)
		tHi := vd.HiToLo().MulWidenLo(vs.HiToLo()).Add(v128)
		rLo := tLo.Add(tLo.ShiftAllRight(8))
		rHi := tHi.Add(tHi.ShiftAllRight(8))
		rLo.ReshapeToUint8s().ConcatOdd(rHi.ReshapeToUint8s()).Store(dst[i:])
		i += 16
	}
	if i < n {
		mulAlphaRowScalar(dst[i:], src[i:])
	}
}

// ---------------------------------------------------------------------------
// 12. luminanceAlphaRow
// ---------------------------------------------------------------------------

func luminance4Pixels(src []uint8, tblR, tblG, tblB archsimd.Uint8x16, v2126, v7152, v722, vDiv10k archsimd.Uint32x4) archsimd.Uint32x4 {
	spx := archsimd.LoadUint8x16(src)
	r := spx.LookupOrZero(tblR).ReshapeToUint32s()
	g := spx.LookupOrZero(tblG).ReshapeToUint32s()
	b := spx.LookupOrZero(tblB).ReshapeToUint32s()
	sum := b.MulAdd(v722, g.MulAdd(v7152, r.Mul(v2126)))
	qLo := sum.MulWidenLo(vDiv10k).ShiftAllRight(45)
	qHi := sum.HiToLo().MulWidenLo(vDiv10k).ShiftAllRight(45)
	return qLo.ReshapeToUint32s().ConcatEven(qHi.ReshapeToUint32s())
}

func luminanceAlphaRow(dst, srcRGBA []uint8) {
	n := min(len(dst), len(srcRGBA)/4)
	if n < 8 {
		luminanceAlphaRowScalar(dst, srcRGBA)
		return
	}
	dst = dst[:n:n]
	srcRGBA = srcRGBA[: 4*n : 4*n]
	tblR := archsimd.LoadUint8x16Array(&neonTblR)
	tblG := archsimd.LoadUint8x16Array(&neonTblG)
	tblB := archsimd.LoadUint8x16Array(&neonTblB)
	v2126 := archsimd.BroadcastUint32x4(2126)
	v7152 := archsimd.BroadcastUint32x4(7152)
	v722 := archsimd.BroadcastUint32x4(722)
	vDiv10k := archsimd.BroadcastUint32x4(3518437209)

	i := 0
	for i+16 <= n {
		q0 := luminance4Pixels(srcRGBA[4*i:], tblR, tblG, tblB, v2126, v7152, v722, vDiv10k)
		q1 := luminance4Pixels(srcRGBA[4*i+16:], tblR, tblG, tblB, v2126, v7152, v722, vDiv10k)
		q2 := luminance4Pixels(srcRGBA[4*i+32:], tblR, tblG, tblB, v2126, v7152, v722, vDiv10k)
		q3 := luminance4Pixels(srcRGBA[4*i+48:], tblR, tblG, tblB, v2126, v7152, v722, vDiv10k)
		p01 := q0.ReshapeToUint16s().ConcatEven(q1.ReshapeToUint16s())
		p23 := q2.ReshapeToUint16s().ConcatEven(q3.ReshapeToUint16s())
		p01.ReshapeToUint8s().ConcatEven(p23.ReshapeToUint8s()).Store(dst[i:])
		i += 16
	}
	for i+4 <= n {
		q0 := luminance4Pixels(srcRGBA[4*i:], tblR, tblG, tblB, v2126, v7152, v722, vDiv10k)
		p16 := q0.ReshapeToUint16s().ConcatEven(q0.ReshapeToUint16s())
		p8 := p16.ReshapeToUint8s().ConcatEven(p16.ReshapeToUint8s())
		binary.LittleEndian.PutUint32(dst[i:i+4], p8.ReshapeToUint32s().GetElem(0))
		i += 4
	}
	if i < n {
		luminanceAlphaRowScalar(dst[i:], srcRGBA[4*i:])
	}
}

// ---------------------------------------------------------------------------
// 13, 14, 15. Gradient opaque row kernels (leaf Float64x2 loops, ZERO FMA)
// ---------------------------------------------------------------------------

// maxLT1 is the largest float64 strictly less than 1.0 (0x3fefffffffffffff).
// For any float64 t (including NaN and Inf), (t < 1.0) == (t <= maxLT1).
var maxLT1 = math.Nextafter(1.0, 0.0)

// isExactPow2 reports whether x is an exact normal power of two in [2^-10, 2^10].
// For such x, IEEE-754 float64 division (y / x) is bit-for-bit identical to
// multiplication (y * (1.0 / x)) across all normal, subnormal, zero, Inf, and NaN y.
func isExactPow2(x float64) bool {
	return x >= 1.0/1024.0 && x <= 1024.0 && (math.Float64bits(x)&((1<<52)-1)) == 0
}

// allTrue4 returns true iff all 4 lanes across m0 and m1 are true.
func allTrue4(m0, m1 archsimd.Mask64x2) bool {
	return m0.And(m1).ToInt64x2().ToBits().ReshapeToUint32s().ReduceMin() != 0
}

// gradSegBounds returns the exact inclusive upper bound segHi and strict lower
// bound segLo for which t in (segLo, segHi] interpolates inside stops[seg-1..seg].
func gradSegBounds(spread SpreadMethod, s0Off, sLastOff, off1, off2 float64) (segLo, segHi float64) {
	if spread == PadSpread {
		minT := max(0.0, s0Off)
		maxT := min(1.0, sLastOff)
		segLo = max(minT, off1)
		if off2 < maxT {
			segHi = off2
		} else if maxT >= 1.0 {
			segHi = maxLT1
		} else {
			segHi = maxT
		}
		return segLo, segHi
	}
	return max(s0Off, off1), min(sLastOff, off2)
}

// storeGradRGB4 packs 4 interpolated RGBA pixels (alpha = 0xff) and stores 16 bytes.
// Computes R, G, B sequentially to minimize live V-register pressure; uses separate
// Mul and Add (ZERO FMA).
func storeGradRGB4(dst []uint8, tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2 archsimd.Float64x2, vAlphaFF archsimd.Uint32x4) {
	om0 := vOne.Sub(tp0)
	om1 := vOne.Sub(tp1)

	r0 := vR1.Mul(om0).Add(vR2.Mul(tp0)).Mul(vInv256).ConvertToUint64()
	r1 := vR1.Mul(om1).Add(vR2.Mul(tp1)).Mul(vInv256).ConvertToUint64()
	rgba := r0.ReshapeToUint32s().ConcatEven(r1.ReshapeToUint32s()).Or(vAlphaFF)

	g0 := vG1.Mul(om0).Add(vG2.Mul(tp0)).Mul(vInv256).ConvertToUint64()
	g1 := vG1.Mul(om1).Add(vG2.Mul(tp1)).Mul(vInv256).ConvertToUint64()
	rgba = rgba.Or(g0.ReshapeToUint32s().ConcatEven(g1.ReshapeToUint32s()).ShiftAllLeft(8))

	b0 := vB1.Mul(om0).Add(vB2.Mul(tp0)).Mul(vInv256).ConvertToUint64()
	b1 := vB1.Mul(om1).Add(vB2.Mul(tp1)).Mul(vInv256).ConvertToUint64()
	rgba.Or(b0.ReshapeToUint32s().ConcatEven(b1.ReshapeToUint32s()).ShiftAllLeft(16)).ReshapeToUint8s().Store(dst)
}

// applySpreadPair applies RepeatSpread or ReflectSpread to two Float64x2 vectors.
func applySpreadPair(spread SpreadMethod, t0, t1, vOne, vTwo, vHalf archsimd.Float64x2) (archsimd.Float64x2, archsimd.Float64x2) {
	if spread == RepeatSpread {
		return t0.Sub(t0.Floor()), t1.Sub(t1.Floor())
	}
	// ReflectSpread: t -= 2*floor(t/2); if t > 1 { t = 2 - t }
	t0 = t0.Sub(vTwo.Mul(t0.Mul(vHalf).Floor()))
	t1 = t1.Sub(vTwo.Mul(t1.Mul(vHalf).Floor()))
	t0 = vTwo.Sub(t0).IfElse(t0.Greater(vOne), t0)
	t1 = vTwo.Sub(t1).IfElse(t1.Greater(vOne), t1)
	return t0, t1
}

// gradEval4PadCold is the cold scalar fallback for 4 opaque pixels that straddle
// a stop boundary, hit NaN, or sit at t == 1.0 under PadSpread.
//
//go:noinline
func gradEval4PadCold(st *GradTable, dst []uint8, t0, t1, t2, t3 float64, seg int) int {
	stops := st.stops
	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	ts := [4]float64{t0, t1, t2, t3}
	for k, tv := range ts {
		var r8, g8, b8 uint8
		if tv >= 1 {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else if !(tv > 0) || !(tv > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else if tv > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else {
			if !(tv > stops[seg-1].offset) || tv > stops[seg].offset {
				seg = findGradStop(stops, seg, tv)
			}
			s1, s2 := &stops[seg-1], &stops[seg]
			tp := (tv - s1.offset) / (s2.offset - s1.offset)
			om := 1 - tp
			r8 = uint8((float64(s1.rf*om) + float64(s2.rf*tp)) / 256)
			g8 = uint8((float64(s1.gf*om) + float64(s2.gf*tp)) / 256)
			b8 = uint8((float64(s1.bf*om) + float64(s2.bf*tp)) / 256)
		}
		binary.LittleEndian.PutUint32(dst[4*k:4*k+4], uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
	}
	return seg
}

// gradEval4SpreadCold is the cold scalar fallback for 4 opaque post-spread pixels.
//
//go:noinline
func gradEval4SpreadCold(st *GradTable, dst []uint8, t0, t1, t2, t3 float64, seg int) int {
	stops := st.stops
	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	ts := [4]float64{t0, t1, t2, t3}
	for k, tv := range ts {
		var r8, g8, b8 uint8
		if !(tv > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else if tv > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else {
			if !(tv > stops[seg-1].offset) || tv > stops[seg].offset {
				seg = findGradStop(stops, seg, tv)
			}
			s1, s2 := &stops[seg-1], &stops[seg]
			tp := (tv - s1.offset) / (s2.offset - s1.offset)
			om := 1 - tp
			r8 = uint8((float64(s1.rf*om) + float64(s2.rf*tp)) / 256)
			g8 = uint8((float64(s1.gf*om) + float64(s2.gf*tp)) / 256)
			b8 = uint8((float64(s1.bf*om) + float64(s2.bf*tp)) / 256)
		}
		binary.LittleEndian.PutUint32(dst[4*k:4*k+4], uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
	}
	return seg
}

// gradEval4FocalCold is the cold scalar fallback for 4 opaque focal-radial pixels.
//
//go:noinline
func gradEval4FocalCold(st *GradTable, dst []uint8, t0, t1, t2, t3, dd0, dd1, dd2, dd3 float64, seg int) int {
	stops := st.stops
	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	ts := [4]float64{t0, t1, t2, t3}
	dds := [4]float64{dd0, dd1, dd2, dd3}
	for k, tv := range ts {
		var r8, g8, b8 uint8
		if dds[k] < float64(epsilonF*tv)*tv {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else if st.spread == PadSpread {
			if tv >= 1 {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else if !(tv > 0) || !(tv > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else if tv > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				if !(tv > stops[seg-1].offset) || tv > stops[seg].offset {
					seg = findGradStop(stops, seg, tv)
				}
				s1, s2 := &stops[seg-1], &stops[seg]
				tp := (tv - s1.offset) / (s2.offset - s1.offset)
				om := 1 - tp
				r8 = uint8((float64(s1.rf*om) + float64(s2.rf*tp)) / 256)
				g8 = uint8((float64(s1.gf*om) + float64(s2.gf*tp)) / 256)
				b8 = uint8((float64(s1.bf*om) + float64(s2.bf*tp)) / 256)
			}
		} else {
			if st.spread == RepeatSpread {
				tv -= math.Floor(tv)
			} else if tv -= float64(2 * math.Floor(tv/2)); tv > 1 {
				tv = 2 - tv
			}
			if !(tv > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else if tv > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				if !(tv > stops[seg-1].offset) || tv > stops[seg].offset {
					seg = findGradStop(stops, seg, tv)
				}
				s1, s2 := &stops[seg-1], &stops[seg]
				tp := (tv - s1.offset) / (s2.offset - s1.offset)
				om := 1 - tp
				r8 = uint8((float64(s1.rf*om) + float64(s2.rf*tp)) / 256)
				g8 = uint8((float64(s1.gf*om) + float64(s2.gf*tp)) / 256)
				b8 = uint8((float64(s1.bf*om) + float64(s2.bf*tp)) / 256)
			}
		}
		binary.LittleEndian.PutUint32(dst[4*k:4*k+4], uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
	}
	return seg
}

// ---------------------------------------------------------------------------
// 13. gradLinearOpaqueRow
// ---------------------------------------------------------------------------

// gradLinearHorizRunPow2 is a call-free leaf loop for opaque horizontal PadSpread
// linear gradient runs where both d and span are exact powers of 2 (zero VFDIV,
// zero vector spills).
//
//go:noinline
func gradLinearHorizRunPow2(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, dx, p1x, invD, segLo, segHi, off1, invSpan, r1, g1, b1, r2, g2, b2, minT float64,
	firstPx, lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vDx := archsimd.BroadcastFloat64x2(dx)
	vP1x := archsimd.BroadcastFloat64x2(p1x)
	vInvD := archsimd.BroadcastFloat64x2(invD)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		vFirstPx := archsimd.BroadcastUint32x4(firstPx).ReshapeToUint8s()
		vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
		vMinT := archsimd.BroadcastFloat64x2(minT)
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			gx0 := vFx0.Mul(vA).Add(vFyC).Add(vE)
			gx1 := vFx1.Mul(vA).Add(vFyC).Add(vE)
			t0 := vDx.Mul(gx0.Sub(vP1x)).Mul(vInvD)
			t1 := vDx.Mul(gx1.Sub(vP1x)).Mul(vInvD)
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
			} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
				vLastPx.Store(dst)
			} else if minT < 1.0 && allTrue4(t0.LessEqual(vMinT), t1.LessEqual(vMinT)) {
				vFirstPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vInvSpan := archsimd.BroadcastFloat64x2(invSpan)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		gx0 := vFx0.Mul(vA).Add(vFyC).Add(vE)
		gx1 := vFx1.Mul(vA).Add(vFyC).Add(vE)
		t0 := vDx.Mul(gx0.Sub(vP1x)).Mul(vInvD)
		t1 := vDx.Mul(gx1.Sub(vP1x)).Mul(vInvD)
		if !allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			return i
		}
		tp0 := t0.Sub(vOff1).Mul(vInvSpan)
		tp1 := t1.Sub(vOff1).Mul(vInvSpan)
		storeGradRGB4(pix[4*i:4*i+16:4*i+16], tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradLinearHorizRunDiv is the exact-division leaf loop for non-power-of-2 d or span.
//
//go:noinline
func gradLinearHorizRunDiv(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, dx, p1x, d, segLo, segHi, off1, span, r1, g1, b1, r2, g2, b2, minT float64,
	firstPx, lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vDx := archsimd.BroadcastFloat64x2(dx)
	vP1x := archsimd.BroadcastFloat64x2(p1x)
	vD := archsimd.BroadcastFloat64x2(d)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		vFirstPx := archsimd.BroadcastUint32x4(firstPx).ReshapeToUint8s()
		vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
		vMinT := archsimd.BroadcastFloat64x2(minT)
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			gx0 := vFx0.Mul(vA).Add(vFyC).Add(vE)
			gx1 := vFx1.Mul(vA).Add(vFyC).Add(vE)
			t0 := vDx.Mul(gx0.Sub(vP1x)).Div(vD)
			t1 := vDx.Mul(gx1.Sub(vP1x)).Div(vD)
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
			} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
				vLastPx.Store(dst)
			} else if minT < 1.0 && allTrue4(t0.LessEqual(vMinT), t1.LessEqual(vMinT)) {
				vFirstPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		gx0 := vFx0.Mul(vA).Add(vFyC).Add(vE)
		gx1 := vFx1.Mul(vA).Add(vFyC).Add(vE)
		t0 := vDx.Mul(gx0.Sub(vP1x)).Div(vD)
		t1 := vDx.Mul(gx1.Sub(vP1x)).Div(vD)
		if !allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			return i
		}
		tp0 := t0.Sub(vOff1).Div(vSpan)
		tp1 := t1.Sub(vOff1).Div(vSpan)
		storeGradRGB4(pix[4*i:4*i+16:4*i+16], tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradLinearGenRun is a call-free leaf loop for rotated/diagonal/spread linear gradients.
//
//go:noinline
func gradLinearGenRun(pix []uint8, mask []uint16, i, x0 int, spread SpreadMethod,
	aA, aB, fyC, fyD, aE, aF, dx, dy, p1x, p1y, d, segLo, segHi, off1, span, r1, g1, b1, r2, g2, b2 float64) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vB := archsimd.BroadcastFloat64x2(aB)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vFyD := archsimd.BroadcastFloat64x2(fyD)
	vE := archsimd.BroadcastFloat64x2(aE)
	vF := archsimd.BroadcastFloat64x2(aF)
	vDx := archsimd.BroadcastFloat64x2(dx)
	vDy := archsimd.BroadcastFloat64x2(dy)
	vP1x := archsimd.BroadcastFloat64x2(p1x)
	vP1y := archsimd.BroadcastFloat64x2(p1y)
	vD := archsimd.BroadcastFloat64x2(d)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vTwo := archsimd.BroadcastFloat64x2(2.0)
	vHalf := archsimd.BroadcastFloat64x2(0.5)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		gx0 := vFx0.Mul(vA).Add(vFyC).Add(vE)
		gy0 := vFx0.Mul(vB).Add(vFyD).Add(vF)
		gx1 := vFx1.Mul(vA).Add(vFyC).Add(vE)
		gy1 := vFx1.Mul(vB).Add(vFyD).Add(vF)
		t0 := vDx.Mul(gx0.Sub(vP1x)).Add(vDy.Mul(gy0.Sub(vP1y))).Div(vD)
		t1 := vDx.Mul(gx1.Sub(vP1x)).Add(vDy.Mul(gy1.Sub(vP1y))).Div(vD)
		if spread != PadSpread {
			t0, t1 = applySpreadPair(spread, t0, t1, vOne, vTwo, vHalf)
		}
		if !allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			return i
		}
		tp0 := t0.Sub(vOff1).Div(vSpan)
		tp1 := t1.Sub(vOff1).Div(vSpan)
		storeGradRGB4(pix[4*i:4*i+16:4*i+16], tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

func gradLinearOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n == 0 {
		return
	}
	st := sp.table
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	dx, dy, d := sp.dx, sp.dy, sp.d
	p1x, p1y := sp.p1x, sp.p1y

	// Axis-aligned vertical PadSpread gradient: t is row-constant -> SIMD blendRow!
	// Handles both +0.0 and -0.0 in aB (Matrix2D.Invert produces -0.0 when B == 0).
	if st.spread == PadSpread && dx == 0 && aB == 0 && x0 >= 0 && aA*0 == 0 && ((fyC+aE)-p1x)*0 == 0 {
		gy := (math.Copysign(0, aB) + fyD) + aF
		t := float64(dy*(gy-p1y)) / d
		seg := 1
		blendRow(pix, mask, st.colorAt(t, &seg))
		return
	}

	if n < 16 || x0 < -(1<<48) || x0 > (1<<48) {
		gradLinearOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	stops := st.stops
	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	minT := max(0.0, s0Off)
	firstPx := uint32(uint8(st.first.R>>8)) | uint32(uint8(st.first.G>>8))<<8 | uint32(uint8(st.first.B>>8))<<16 | 0xff000000
	lastPx := uint32(uint8(st.last.R>>8)) | uint32(uint8(st.last.G>>8))<<8 | uint32(uint8(st.last.B>>8))<<16 | 0xff000000
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	segLo, segHi := gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)

	horizFast := st.spread == PadSpread && dy == 0 && aB == 0 && x0 >= 0 && dy*(((math.Copysign(0, aB)+fyD)+aF)-p1y) == 0
	pow2D := isExactPow2(d)
	invD := 1.0 / d

	i := 0
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
		if m0|m1|m2|m3 == 0 {
			i += 4
			continue
		}
		if m0&m1&m2&m3 != 0xffff {
			gradLinearOpaqueRowScalar(sp, pix[4*i:4*i+16], m, x0+i, fyC, fyD)
			i += 4
			continue
		}
		// Run call-free NEON leaf loop while opaque pixels remain in active segment.
		span := s2.offset - s1.offset
		unitSeg := s1.offset == 0 && span == 1
		if horizFast {
			if pow2D && (unitSeg || isExactPow2(span)) {
				i = gradLinearHorizRunPow2(pix, mask, i, x0,
					aA, fyC, aE, dx, p1x, invD, segLo, segHi, s1.offset, 1.0/span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, minT, firstPx, lastPx, unitSeg)
			} else {
				i = gradLinearHorizRunDiv(pix, mask, i, x0,
					aA, fyC, aE, dx, p1x, d, segLo, segHi, s1.offset, span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, minT, firstPx, lastPx, unitSeg)
			}
		} else {
			i = gradLinearGenRun(pix, mask, i, x0, st.spread,
				aA, aB, fyC, fyD, aE, aF, dx, dy, p1x, p1y, d, segLo, segHi, s1.offset, span,
				s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf)
		}
		if i+4 > n {
			break
		}
		m = mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			continue
		}
		// Cold straddle/clamp for these 4 opaque pixels; updates seg for the next leaf run.
		var ts [4]float64
		for k := range 4 {
			fx := float64(x0+i+k) + 0.5
			gx := (float64(fx*aA) + fyC) + aE
			if horizFast {
				ts[k] = float64(dx*(gx-p1x)) / d
			} else {
				gy := (float64(fx*aB) + fyD) + aF
				tv := (float64(dx*(gx-p1x)) + float64(dy*(gy-p1y))) / d
				if st.spread == RepeatSpread {
					tv -= math.Floor(tv)
				} else if st.spread == ReflectSpread {
					if tv -= float64(2 * math.Floor(tv/2)); tv > 1 {
						tv = 2 - tv
					}
				}
				ts[k] = tv
			}
		}
		var newSeg int
		if st.spread == PadSpread {
			newSeg = gradEval4PadCold(st, pix[4*i:4*i+16], ts[0], ts[1], ts[2], ts[3], seg)
		} else {
			newSeg = gradEval4SpreadCold(st, pix[4*i:4*i+16], ts[0], ts[1], ts[2], ts[3], seg)
		}
		if newSeg != seg {
			seg = newSeg
			s1, s2 = &stops[seg-1], &stops[seg]
			segLo, segHi = gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)
		}
		i += 4
	}
	if i < n {
		gradLinearOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}

// ---------------------------------------------------------------------------
// 14. gradRadialCenteredOpaqueRow
// ---------------------------------------------------------------------------

// gradRadialCenteredAxisRunPow2 is a call-free leaf loop for axis-aligned PadSpread
// radial centered gradients where r2 and span are exact powers of 2 (zero VFDIV,
// zero vector spills). Handles both interior segment and t >= 1 corners in-loop.
//
//go:noinline
func gradRadialCenteredAxisRunPow2(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, cx, invR2, dy2r2, segLo, segHi, off1, invSpan, r1, g1, b1, r2c, g2c, b2c float64,
	lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vCx := archsimd.BroadcastFloat64x2(cx)
	vInvR2 := archsimd.BroadcastFloat64x2(invR2)
	vDy2r2 := archsimd.BroadcastFloat64x2(dy2r2)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2c)
	vG2 := archsimd.BroadcastFloat64x2(g2c)
	vB2 := archsimd.BroadcastFloat64x2(b2c)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
			dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
			t0 := dx0.Mul(dx0).Mul(vInvR2).Add(vDy2r2).Sqrt()
			t1 := dx1.Mul(dx1).Mul(vInvR2).Add(vDy2r2).Sqrt()
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
			} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
				vLastPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vInvSpan := archsimd.BroadcastFloat64x2(invSpan)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		t0 := dx0.Mul(dx0).Mul(vInvR2).Add(vDy2r2).Sqrt()
		t1 := dx1.Mul(dx1).Mul(vInvR2).Add(vDy2r2).Sqrt()
		dst := pix[4*i : 4*i+16 : 4*i+16]
		if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			tp0 := t0.Sub(vOff1).Mul(vInvSpan)
			tp1 := t1.Sub(vOff1).Mul(vInvSpan)
			storeGradRGB4(dst, tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
			vLastPx.Store(dst)
		} else {
			return i
		}
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradRadialCenteredAxisRunDiv is the exact-division leaf loop for axis-aligned PadSpread radial centered gradients.
//
//go:noinline
func gradRadialCenteredAxisRunDiv(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, cx, r2, dy2r2, segLo, segHi, off1, span, r1, g1, b1, r2c, g2c, b2c float64,
	lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vCx := archsimd.BroadcastFloat64x2(cx)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vDy2r2 := archsimd.BroadcastFloat64x2(dy2r2)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2c := archsimd.BroadcastFloat64x2(r2c)
	vG2c := archsimd.BroadcastFloat64x2(g2c)
	vB2c := archsimd.BroadcastFloat64x2(b2c)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
			dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
			t0 := dx0.Mul(dx0).Div(vR2).Add(vDy2r2).Sqrt()
			t1 := dx1.Mul(dx1).Div(vR2).Add(vDy2r2).Sqrt()
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2c, vG2c, vB2c, vAlphaFF)
			} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
				vLastPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		t0 := dx0.Mul(dx0).Div(vR2).Add(vDy2r2).Sqrt()
		t1 := dx1.Mul(dx1).Div(vR2).Add(vDy2r2).Sqrt()
		dst := pix[4*i : 4*i+16 : 4*i+16]
		if allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			tp0 := t0.Sub(vOff1).Div(vSpan)
			tp1 := t1.Sub(vOff1).Div(vSpan)
			storeGradRGB4(dst, tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2c, vG2c, vB2c, vAlphaFF)
		} else if allTrue4(t0.GreaterEqual(vOne), t1.GreaterEqual(vOne)) {
			vLastPx.Store(dst)
		} else {
			return i
		}
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradRadialCenteredGenRun is a call-free leaf loop for general radial centered gradients.
//
//go:noinline
func gradRadialCenteredGenRun(pix []uint8, mask []uint16, i, x0 int, spread SpreadMethod,
	aA, aB, fyC, fyD, aE, aF, cx, cy, r2, segLo, segHi, off1, span, r1, g1, b1, r2c, g2c, b2c float64) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vB := archsimd.BroadcastFloat64x2(aB)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vFyD := archsimd.BroadcastFloat64x2(fyD)
	vE := archsimd.BroadcastFloat64x2(aE)
	vF := archsimd.BroadcastFloat64x2(aF)
	vCx := archsimd.BroadcastFloat64x2(cx)
	vCy := archsimd.BroadcastFloat64x2(cy)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2c := archsimd.BroadcastFloat64x2(r2c)
	vG2c := archsimd.BroadcastFloat64x2(g2c)
	vB2c := archsimd.BroadcastFloat64x2(b2c)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vTwo := archsimd.BroadcastFloat64x2(2.0)
	vHalf := archsimd.BroadcastFloat64x2(0.5)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		dy0 := vFx0.Mul(vB).Add(vFyD).Add(vF).Sub(vCy)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Sub(vCx)
		dy1 := vFx1.Mul(vB).Add(vFyD).Add(vF).Sub(vCy)
		t0 := dx0.Mul(dx0).Div(vR2).Add(dy0.Mul(dy0).Div(vR2)).Sqrt()
		t1 := dx1.Mul(dx1).Div(vR2).Add(dy1.Mul(dy1).Div(vR2)).Sqrt()
		if spread != PadSpread {
			t0, t1 = applySpreadPair(spread, t0, t1, vOne, vTwo, vHalf)
		}
		if !allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			return i
		}
		tp0 := t0.Sub(vOff1).Div(vSpan)
		tp1 := t1.Sub(vOff1).Div(vSpan)
		storeGradRGB4(pix[4*i:4*i+16:4*i+16], tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2c, vG2c, vB2c, vAlphaFF)
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

func gradRadialCenteredOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n < 16 || x0 < -(1<<48) || x0 > (1<<48) {
		gradRadialCenteredOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	st := sp.table
	stops := st.stops
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	cx, cy := sp.cx, sp.cy
	r2 := sp.r * sp.r

	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	lastPx := uint32(uint8(st.last.R>>8)) | uint32(uint8(st.last.G>>8))<<8 | uint32(uint8(st.last.B>>8))<<16 | 0xff000000
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	segLo, segHi := gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)

	axisPad := st.spread == PadSpread && aB == 0 && x0 >= 0
	var dy2r2 float64
	if axisPad {
		dy := ((math.Copysign(0, aB) + fyD) + aF) - cy
		dy2r2 = float64((dy * dy) / r2)
	}
	pow2R2 := isExactPow2(r2)
	invR2 := 1.0 / r2

	i := 0
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
		if m0|m1|m2|m3 == 0 {
			i += 4
			continue
		}
		if m0&m1&m2&m3 != 0xffff {
			gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:4*i+16], m, x0+i, fyC, fyD)
			i += 4
			continue
		}
		span := s2.offset - s1.offset
		unitSeg := s1.offset == 0 && span == 1
		if axisPad {
			if pow2R2 && (unitSeg || isExactPow2(span)) {
				i = gradRadialCenteredAxisRunPow2(pix, mask, i, x0,
					aA, fyC, aE, cx, invR2, dy2r2, segLo, segHi, s1.offset, 1.0/span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, lastPx, unitSeg)
			} else {
				i = gradRadialCenteredAxisRunDiv(pix, mask, i, x0,
					aA, fyC, aE, cx, r2, dy2r2, segLo, segHi, s1.offset, span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, lastPx, unitSeg)
			}
		} else {
			i = gradRadialCenteredGenRun(pix, mask, i, x0, st.spread,
				aA, aB, fyC, fyD, aE, aF, cx, cy, r2, segLo, segHi, s1.offset, span,
				s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf)
		}
		if i+4 > n {
			break
		}
		m = mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			continue
		}
		var ts [4]float64
		for k := range 4 {
			fx := float64(x0+i+k) + 0.5
			dx := ((float64(fx*aA) + fyC) + aE) - cx
			if axisPad {
				ts[k] = math.Sqrt(float64(dx*dx/r2) + dy2r2)
			} else {
				dy := ((float64(fx*aB) + fyD) + aF) - cy
				tv := math.Sqrt(float64(dx*dx/r2) + float64((dy*dy)/r2))
				if st.spread == RepeatSpread {
					tv -= math.Floor(tv)
				} else if st.spread == ReflectSpread {
					if tv -= float64(2 * math.Floor(tv/2)); tv > 1 {
						tv = 2 - tv
					}
				}
				ts[k] = tv
			}
		}
		var newSeg int
		if st.spread == PadSpread {
			newSeg = gradEval4PadCold(st, pix[4*i:4*i+16], ts[0], ts[1], ts[2], ts[3], seg)
		} else {
			newSeg = gradEval4SpreadCold(st, pix[4*i:4*i+16], ts[0], ts[1], ts[2], ts[3], seg)
		}
		if newSeg != seg {
			seg = newSeg
			s1, s2 = &stops[seg-1], &stops[seg]
			segLo, segHi = gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)
		}
		i += 4
	}
	if i < n {
		gradRadialCenteredOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}

// ---------------------------------------------------------------------------
// 15. gradRadialFocalOpaqueRow
// ---------------------------------------------------------------------------

// gradRadialFocalAxisRunPow2 is a call-free leaf loop for axis-aligned PadSpread
// radial focal gradients where r (and span if !unitSeg) is an exact power of 2.
//
//go:noinline
func gradRadialFocalAxisRunPow2(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, invR, fxp, gx, gydy, dydy, den, segLo, segHi, off1, invSpan, r1, g1, b1, r2, g2, b2 float64,
	lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vInvR := archsimd.BroadcastFloat64x2(invR)
	vFxp := archsimd.BroadcastFloat64x2(fxp)
	vGx := archsimd.BroadcastFloat64x2(gx)
	vGyDy := archsimd.BroadcastFloat64x2(gydy)
	vDyDy := archsimd.BroadcastFloat64x2(dydy)
	vDen := archsimd.BroadcastFloat64x2(den)
	vEps := archsimd.BroadcastFloat64x2(epsilonF)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Mul(vInvR).Sub(vFxp)
			dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Mul(vInvR).Sub(vFxp)
			gd0 := vGx.Mul(dx0).Add(vGyDy)
			gd1 := vGx.Mul(dx1).Add(vGyDy)
			dd0 := dx0.Mul(dx0).Add(vDyDy)
			dd1 := dx1.Mul(dx1).Add(vDyDy)
			t0 := gd0.Add(gd0.Mul(gd0).Add(dd0.Mul(vDen)).Sqrt()).Div(vDen)
			t1 := gd1.Add(gd1.Mul(gd1).Add(dd1.Mul(vDen)).Sqrt()).Div(vDen)
			eps0 := vEps.Mul(t0).Mul(t0)
			eps1 := vEps.Mul(t1).Mul(t1)
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(dd0.GreaterEqual(eps0).And(t0.Greater(vSegLo)).And(t0.LessEqual(vSegHi)),
				dd1.GreaterEqual(eps1).And(t1.Greater(vSegLo)).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
			} else if allTrue4(dd0.Less(eps0).Or(t0.GreaterEqual(vOne)), dd1.Less(eps1).Or(t1.GreaterEqual(vOne))) {
				vLastPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vInvSpan := archsimd.BroadcastFloat64x2(invSpan)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Mul(vInvR).Sub(vFxp)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Mul(vInvR).Sub(vFxp)
		gd0 := vGx.Mul(dx0).Add(vGyDy)
		gd1 := vGx.Mul(dx1).Add(vGyDy)
		dd0 := dx0.Mul(dx0).Add(vDyDy)
		dd1 := dx1.Mul(dx1).Add(vDyDy)
		t0 := gd0.Add(gd0.Mul(gd0).Add(dd0.Mul(vDen)).Sqrt()).Div(vDen)
		t1 := gd1.Add(gd1.Mul(gd1).Add(dd1.Mul(vDen)).Sqrt()).Div(vDen)
		eps0 := vEps.Mul(t0).Mul(t0)
		eps1 := vEps.Mul(t1).Mul(t1)
		dst := pix[4*i : 4*i+16 : 4*i+16]
		if allTrue4(dd0.GreaterEqual(eps0).And(t0.Greater(vSegLo)).And(t0.LessEqual(vSegHi)),
			dd1.GreaterEqual(eps1).And(t1.Greater(vSegLo)).And(t1.LessEqual(vSegHi))) {
			tp0 := t0.Sub(vOff1).Mul(vInvSpan)
			tp1 := t1.Sub(vOff1).Mul(vInvSpan)
			storeGradRGB4(dst, tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		} else if allTrue4(dd0.Less(eps0).Or(t0.GreaterEqual(vOne)), dd1.Less(eps1).Or(t1.GreaterEqual(vOne))) {
			vLastPx.Store(dst)
		} else {
			return i
		}
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradRadialFocalAxisRunDiv is the exact-division leaf loop for axis-aligned PadSpread focal radial gradients.
//
//go:noinline
func gradRadialFocalAxisRunDiv(pix []uint8, mask []uint16, i, x0 int,
	aA, fyC, aE, r, fxp, gx, gydy, dydy, den, segLo, segHi, off1, span, r1, g1, b1, r2, g2, b2 float64,
	lastPx uint32, unitSeg bool) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vE := archsimd.BroadcastFloat64x2(aE)
	vR := archsimd.BroadcastFloat64x2(r)
	vFxp := archsimd.BroadcastFloat64x2(fxp)
	vGx := archsimd.BroadcastFloat64x2(gx)
	vGyDy := archsimd.BroadcastFloat64x2(gydy)
	vDyDy := archsimd.BroadcastFloat64x2(dydy)
	vDen := archsimd.BroadcastFloat64x2(den)
	vEps := archsimd.BroadcastFloat64x2(epsilonF)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vLastPx := archsimd.BroadcastUint32x4(lastPx).ReshapeToUint8s()
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	if unitSeg {
		for i+4 <= n {
			m := mask[i : i+4 : i+4]
			if m[0]&m[1]&m[2]&m[3] != 0xffff {
				return i
			}
			dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
			dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
			gd0 := vGx.Mul(dx0).Add(vGyDy)
			gd1 := vGx.Mul(dx1).Add(vGyDy)
			dd0 := dx0.Mul(dx0).Add(vDyDy)
			dd1 := dx1.Mul(dx1).Add(vDyDy)
			t0 := gd0.Add(gd0.Mul(gd0).Add(dd0.Mul(vDen)).Sqrt()).Div(vDen)
			t1 := gd1.Add(gd1.Mul(gd1).Add(dd1.Mul(vDen)).Sqrt()).Div(vDen)
			eps0 := vEps.Mul(t0).Mul(t0)
			eps1 := vEps.Mul(t1).Mul(t1)
			dst := pix[4*i : 4*i+16 : 4*i+16]
			if allTrue4(dd0.GreaterEqual(eps0).And(t0.Greater(vSegLo)).And(t0.LessEqual(vSegHi)),
				dd1.GreaterEqual(eps1).And(t1.Greater(vSegLo)).And(t1.LessEqual(vSegHi))) {
				storeGradRGB4(dst, t0, t1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
			} else if allTrue4(dd0.Less(eps0).Or(t0.GreaterEqual(vOne)), dd1.Less(eps1).Or(t1.GreaterEqual(vOne))) {
				vLastPx.Store(dst)
			} else {
				return i
			}
			vFx0 = vFx0.Add(vStep4)
			vFx1 = vFx1.Add(vStep4)
			i += 4
		}
		return i
	}

	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
		gd0 := vGx.Mul(dx0).Add(vGyDy)
		gd1 := vGx.Mul(dx1).Add(vGyDy)
		dd0 := dx0.Mul(dx0).Add(vDyDy)
		dd1 := dx1.Mul(dx1).Add(vDyDy)
		t0 := gd0.Add(gd0.Mul(gd0).Add(dd0.Mul(vDen)).Sqrt()).Div(vDen)
		t1 := gd1.Add(gd1.Mul(gd1).Add(dd1.Mul(vDen)).Sqrt()).Div(vDen)
		eps0 := vEps.Mul(t0).Mul(t0)
		eps1 := vEps.Mul(t1).Mul(t1)
		dst := pix[4*i : 4*i+16 : 4*i+16]
		if allTrue4(dd0.GreaterEqual(eps0).And(t0.Greater(vSegLo)).And(t0.LessEqual(vSegHi)),
			dd1.GreaterEqual(eps1).And(t1.Greater(vSegLo)).And(t1.LessEqual(vSegHi))) {
			tp0 := t0.Sub(vOff1).Div(vSpan)
			tp1 := t1.Sub(vOff1).Div(vSpan)
			storeGradRGB4(dst, tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		} else if allTrue4(dd0.Less(eps0).Or(t0.GreaterEqual(vOne)), dd1.Less(eps1).Or(t1.GreaterEqual(vOne))) {
			vLastPx.Store(dst)
		} else {
			return i
		}
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

// gradRadialFocalGenRun is a call-free leaf loop for general focal radial gradients.
//
//go:noinline
func gradRadialFocalGenRun(pix []uint8, mask []uint16, i, x0 int, spread SpreadMethod,
	aA, aB, fyC, fyD, aE, aF, r, fxp, fyp, gx, gy, den, segLo, segHi, off1, span, r1, g1, b1, r2, g2, b2 float64) int {
	n := len(mask)
	vA := archsimd.BroadcastFloat64x2(aA)
	vB := archsimd.BroadcastFloat64x2(aB)
	vFyC := archsimd.BroadcastFloat64x2(fyC)
	vFyD := archsimd.BroadcastFloat64x2(fyD)
	vE := archsimd.BroadcastFloat64x2(aE)
	vF := archsimd.BroadcastFloat64x2(aF)
	vR := archsimd.BroadcastFloat64x2(r)
	vFxp := archsimd.BroadcastFloat64x2(fxp)
	vFyp := archsimd.BroadcastFloat64x2(fyp)
	vGx := archsimd.BroadcastFloat64x2(gx)
	vGy := archsimd.BroadcastFloat64x2(gy)
	vDen := archsimd.BroadcastFloat64x2(den)
	vEps := archsimd.BroadcastFloat64x2(epsilonF)
	vSegLo := archsimd.BroadcastFloat64x2(segLo)
	vSegHi := archsimd.BroadcastFloat64x2(segHi)
	vOff1 := archsimd.BroadcastFloat64x2(off1)
	vSpan := archsimd.BroadcastFloat64x2(span)
	vR1 := archsimd.BroadcastFloat64x2(r1)
	vG1 := archsimd.BroadcastFloat64x2(g1)
	vB1 := archsimd.BroadcastFloat64x2(b1)
	vR2 := archsimd.BroadcastFloat64x2(r2)
	vG2 := archsimd.BroadcastFloat64x2(g2)
	vB2 := archsimd.BroadcastFloat64x2(b2)
	vOne := archsimd.BroadcastFloat64x2(1.0)
	vTwo := archsimd.BroadcastFloat64x2(2.0)
	vHalf := archsimd.BroadcastFloat64x2(0.5)
	vInv256 := archsimd.BroadcastFloat64x2(1.0 / 256.0)
	vAlphaFF := archsimd.BroadcastUint32x4(0xff000000)
	vStep4 := archsimd.BroadcastFloat64x2(4.0)
	vFx0 := archsimd.LoadFloat64x2Array(&[2]float64{float64(x0+i) + 0.5, float64(x0+i+1) + 0.5})
	vFx1 := vFx0.Add(archsimd.BroadcastFloat64x2(2.0))

	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			return i
		}
		dx0 := vFx0.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
		dy0 := vFx0.Mul(vB).Add(vFyD).Add(vF).Div(vR).Sub(vFyp)
		dx1 := vFx1.Mul(vA).Add(vFyC).Add(vE).Div(vR).Sub(vFxp)
		dy1 := vFx1.Mul(vB).Add(vFyD).Add(vF).Div(vR).Sub(vFyp)
		gd0 := vGx.Mul(dx0).Add(vGy.Mul(dy0))
		dd0 := dx0.Mul(dx0).Add(dy0.Mul(dy0))
		gd1 := vGx.Mul(dx1).Add(vGy.Mul(dy1))
		dd1 := dx1.Mul(dx1).Add(dy1.Mul(dy1))
		t0 := gd0.Add(gd0.Mul(gd0).Add(dd0.Mul(vDen)).Sqrt()).Div(vDen)
		t1 := gd1.Add(gd1.Mul(gd1).Add(dd1.Mul(vDen)).Sqrt()).Div(vDen)
		eps0 := vEps.Mul(t0).Mul(t0)
		eps1 := vEps.Mul(t1).Mul(t1)
		if !allTrue4(dd0.GreaterEqual(eps0), dd1.GreaterEqual(eps1)) {
			return i
		}
		if spread != PadSpread {
			t0, t1 = applySpreadPair(spread, t0, t1, vOne, vTwo, vHalf)
		}
		if !allTrue4(t0.Greater(vSegLo).And(t0.LessEqual(vSegHi)), t1.Greater(vSegLo).And(t1.LessEqual(vSegHi))) {
			return i
		}
		tp0 := t0.Sub(vOff1).Div(vSpan)
		tp1 := t1.Sub(vOff1).Div(vSpan)
		storeGradRGB4(pix[4*i:4*i+16:4*i+16], tp0, tp1, vOne, vInv256, vR1, vG1, vB1, vR2, vG2, vB2, vAlphaFF)
		vFx0 = vFx0.Add(vStep4)
		vFx1 = vFx1.Add(vStep4)
		i += 4
	}
	return i
}

func gradRadialFocalOpaqueRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n < 16 || x0 < -(1<<48) || x0 > (1<<48) {
		gradRadialFocalOpaqueRowScalar(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	st := sp.table
	stops := st.stops
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	fxp, fyp, r := sp.fx, sp.fy, sp.r
	gx, gy, den := sp.gx, sp.gy, sp.den

	s0Off := stops[0].offset
	sLastOff := stops[len(stops)-1].offset
	lastPx := uint32(uint8(st.last.R>>8)) | uint32(uint8(st.last.G>>8))<<8 | uint32(uint8(st.last.B>>8))<<16 | 0xff000000
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	segLo, segHi := gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)

	axisPad := st.spread == PadSpread && aB == 0 && x0 >= 0
	var gydy, dydy float64
	if axisPad {
		py := (math.Copysign(0, aB) + fyD) + aF
		dy := py/r - fyp
		gydy = float64(gy * dy)
		dydy = float64(dy * dy)
	}
	pow2R := isExactPow2(r)
	invR := 1.0 / r

	i := 0
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
		if m0|m1|m2|m3 == 0 {
			i += 4
			continue
		}
		if m0&m1&m2&m3 != 0xffff {
			gradRadialFocalOpaqueRowScalar(sp, pix[4*i:4*i+16], m, x0+i, fyC, fyD)
			i += 4
			continue
		}
		span := s2.offset - s1.offset
		unitSeg := s1.offset == 0 && span == 1
		if axisPad {
			if pow2R && (unitSeg || isExactPow2(span)) {
				i = gradRadialFocalAxisRunPow2(pix, mask, i, x0,
					aA, fyC, aE, invR, fxp, gx, gydy, dydy, den, segLo, segHi, s1.offset, 1.0/span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, lastPx, unitSeg)
			} else {
				i = gradRadialFocalAxisRunDiv(pix, mask, i, x0,
					aA, fyC, aE, r, fxp, gx, gydy, dydy, den, segLo, segHi, s1.offset, span,
					s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf, lastPx, unitSeg)
			}
		} else {
			i = gradRadialFocalGenRun(pix, mask, i, x0, st.spread,
				aA, aB, fyC, fyD, aE, aF, r, fxp, fyp, gx, gy, den, segLo, segHi, s1.offset, span,
				s1.rf, s1.gf, s1.bf, s2.rf, s2.gf, s2.bf)
		}
		if i+4 > n {
			break
		}
		m = mask[i : i+4 : i+4]
		if m[0]&m[1]&m[2]&m[3] != 0xffff {
			continue
		}
		var ts, dds [4]float64
		for k := range 4 {
			fx := float64(x0+i+k) + 0.5
			px := (float64(fx*aA) + fyC) + aE
			dx := px/r - fxp
			if axisPad {
				gd := float64(gx*dx) + gydy
				dd := float64(dx*dx) + dydy
				ts[k] = (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
				dds[k] = dd
			} else {
				py := (float64(fx*aB) + fyD) + aF
				dy := py/r - fyp
				gd := float64(gx*dx) + float64(gy*dy)
				dd := float64(dx*dx) + float64(dy*dy)
				ts[k] = (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
				dds[k] = dd
			}
		}
		newSeg := gradEval4FocalCold(st, pix[4*i:4*i+16], ts[0], ts[1], ts[2], ts[3], dds[0], dds[1], dds[2], dds[3], seg)
		if newSeg != seg {
			seg = newSeg
			s1, s2 = &stops[seg-1], &stops[seg]
			segLo, segHi = gradSegBounds(st.spread, s0Off, sLastOff, s1.offset, s2.offset)
		}
		i += 4
	}
	if i < n {
		gradRadialFocalOpaqueRowScalar(sp, pix[4*i:], mask[i:], x0+i, fyC, fyD)
	}
}
