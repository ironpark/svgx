// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package rasterx

import (
	"encoding/binary"
	"image/color"
	"math"
)

// All 15 pure-Go scalar hot-loop kernels live in this file without build tags
// so both generic builds and GOEXPERIMENT=simd builds (tail/fallback and
// SIMD-vs-scalar tests) can call them directly.
//
// Floating-point expressions intentionally keep explicit float32(...)/float64(...)
// conversions around multiplied products that are added, preventing FMA
// contraction so output is bit-for-bit identical across arm64, amd64, and wasm.

func rowAlphasNonZeroScalar(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if n == 0 {
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]
	var acc float32
	var a uint16
	if n < 8 {
		for i, v := range cells {
			if v != 0 {
				acc += v
				a = uint16(almost65536 * min(abs(acc), 1))
			}
			out[i] = a
		}
		return
	}
	i := 0
	for i+4 <= n {
		c := cells[i : i+4 : i+4]
		b0 := math.Float32bits(c[0])
		b1 := math.Float32bits(c[1])
		b2 := math.Float32bits(c[2])
		b3 := math.Float32bits(c[3])
		o := out[i : i+4 : i+4]
		if ((b0 | b1 | b2 | b3) & 0x7fffffff) == 0 {
			o[0] = a
			o[1] = a
			o[2] = a
			o[3] = a
			i += 4
			continue
		}
		if (b0 & 0x7fffffff) != 0 {
			acc += c[0]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		o[0] = a
		if (b1 & 0x7fffffff) != 0 {
			acc += c[1]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		o[1] = a
		if (b2 & 0x7fffffff) != 0 {
			acc += c[2]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		o[2] = a
		if (b3 & 0x7fffffff) != 0 {
			acc += c[3]
			a = uint16(almost65536 * min(abs(acc), 1))
		}
		o[3] = a
		i += 4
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

func rowAlphasEvenOddScalar(cells []float32, out []uint16) {
	n := min(len(cells), len(out))
	if n == 0 {
		return
	}
	cells = cells[:n:n]
	out = out[:n:n]
	var acc float32
	var a uint16
	if n < 8 {
		for i, v := range cells {
			if v != 0 {
				acc += v
				a = evenOddAlpha(acc)
			}
			out[i] = a
		}
		return
	}
	i := 0
	for i+4 <= n {
		c := cells[i : i+4 : i+4]
		b0 := math.Float32bits(c[0])
		b1 := math.Float32bits(c[1])
		b2 := math.Float32bits(c[2])
		b3 := math.Float32bits(c[3])
		o := out[i : i+4 : i+4]
		if ((b0 | b1 | b2 | b3) & 0x7fffffff) == 0 {
			o[0] = a
			o[1] = a
			o[2] = a
			o[3] = a
			i += 4
			continue
		}
		if (b0 & 0x7fffffff) != 0 {
			acc += c[0]
			a = evenOddAlpha(acc)
		}
		o[0] = a
		if (b1 & 0x7fffffff) != 0 {
			acc += c[1]
			a = evenOddAlpha(acc)
		}
		o[1] = a
		if (b2 & 0x7fffffff) != 0 {
			acc += c[2]
			a = evenOddAlpha(acc)
		}
		o[2] = a
		if (b3 & 0x7fffffff) != 0 {
			acc += c[3]
			a = evenOddAlpha(acc)
		}
		o[3] = a
		i += 4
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

func scaleCoverageScalar(mask []uint16, sc uint32) {
	n := len(mask)
	if n == 0 {
		return
	}
	mask = mask[:n:n]
	i := 0
	for i+4 <= n {
		m := mask[i : i+4 : i+4]
		m[0] = uint16((uint32(m[0])*sc + 0x7fff) / 0xffff)
		m[1] = uint16((uint32(m[1])*sc + 0x7fff) / 0xffff)
		m[2] = uint16((uint32(m[2])*sc + 0x7fff) / 0xffff)
		m[3] = uint16((uint32(m[3])*sc + 0x7fff) / 0xffff)
		i += 4
	}
	for ; i < n; i++ {
		mask[i] = uint16((uint32(mask[i])*sc + 0x7fff) / 0xffff)
	}
}

func drawAlphaOne(dst *uint8, m uint16) {
	if m == 0 {
		return
	}
	if m == 0xffff {
		*dst = 0xff
		return
	}
	d := uint32(*dst)
	if d == 0 {
		*dst = uint8(m >> 8)
		return
	}
	ma := uint32(m)
	*dst = uint8((d*0x101*(0xffff-ma) + 0xffff*ma) / 0xffff >> 8)
}

func drawAlphaRowScalar(pix []uint8, mask []uint16) {
	n := len(mask)
	if n == 0 {
		return
	}
	pix = pix[:n:n]
	mask = mask[:n:n]
	i := 0
	for i < n {
		if i+4 <= n {
			m := mask[i : i+4 : i+4]
			m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
			if m0|m1|m2|m3 == 0 {
				i += 4
				continue
			}
			if m0&m1&m2&m3 == 0xffff {
				binary.LittleEndian.PutUint32(pix[i:i+4], 0xffffffff)
				i += 4
				continue
			}
		}
		drawAlphaOne(&pix[i], mask[i])
		i++
	}
}

func blendRowScalar(p []uint8, mask []uint16, c color.RGBA64) {
	n := len(mask)
	if n == 0 {
		return
	}
	sr, sg, sb, sa := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	if sr|sg|sb|sa == 0 {
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]

	if sa == 0xffff {
		px32 := uint32(uint8(sr>>8)) | uint32(uint8(sg>>8))<<8 | uint32(uint8(sb>>8))<<16 | 0xff000000
		if n < 8 {
			for i, m := range mask {
				if m == 0 {
					continue
				}
				q := p[4*i : 4*i+4 : 4*i+4]
				if m == 0xffff {
					binary.LittleEndian.PutUint32(q, px32)
					continue
				}
				ma := uint32(m)
				a257 := (0xffff - ma) * 0x101
				dp := binary.LittleEndian.Uint32(q)
				r := ((dp&0xff)*a257 + sr*ma) / 0xffff >> 8
				g := (((dp>>8)&0xff)*a257 + sg*ma) / 0xffff >> 8
				b := (((dp>>16)&0xff)*a257 + sb*ma) / 0xffff >> 8
				al := ((dp>>24)*a257 + 0xffff*ma) / 0xffff >> 8
				binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
			}
			return
		}
		px64 := uint64(px32) | (uint64(px32) << 32)
		i := 0
		for i < n {
			if i+4 <= n {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					i += 4
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					q16 := p[4*i : 4*i+16 : 4*i+16]
					binary.LittleEndian.PutUint64(q16[0:8], px64)
					binary.LittleEndian.PutUint64(q16[8:16], px64)
					i += 4
					continue
				}
			}
			m := mask[i]
			if m != 0 {
				q := p[4*i : 4*i+4 : 4*i+4]
				if m == 0xffff {
					binary.LittleEndian.PutUint32(q, px32)
				} else {
					ma := uint32(m)
					a257 := (0xffff - ma) * 0x101
					dp := binary.LittleEndian.Uint32(q)
					r := ((dp&0xff)*a257 + sr*ma) / 0xffff >> 8
					g := (((dp>>8)&0xff)*a257 + sg*ma) / 0xffff >> 8
					b := (((dp>>16)&0xff)*a257 + sb*ma) / 0xffff >> 8
					al := ((dp>>24)*a257 + 0xffff*ma) / 0xffff >> 8
					binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
				}
			}
			i++
		}
		return
	}

	if sr <= sa && sg <= sa && sb <= sa {
		a257Full := (0xffff - sa) * 0x101
		srFull := sr * 0xffff
		sgFull := sg * 0xffff
		sbFull := sb * 0xffff
		saFull := sa * 0xffff
		i := 0
		for i < n {
			if i+4 <= n {
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					i += 4
					continue
				}
				if m0&m1&m2&m3 == 0xffff {
					q16 := p[4*i : 4*i+16 : 4*i+16]
					for k := 0; k < 16; k += 4 {
						q := q16[k : k+4 : k+4]
						dp := binary.LittleEndian.Uint32(q)
						r := ((dp&0xff)*a257Full + srFull) / 0xffff >> 8
						g := (((dp>>8)&0xff)*a257Full + sgFull) / 0xffff >> 8
						b := (((dp>>16)&0xff)*a257Full + sbFull) / 0xffff >> 8
						al := ((dp>>24)*a257Full + saFull) / 0xffff >> 8
						binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
					}
					i += 4
					continue
				}
			}
			m := mask[i]
			if m != 0 {
				ma := uint32(m)
				a257 := (0xffff - (sa*ma)/0xffff) * 0x101
				q := p[4*i : 4*i+4 : 4*i+4]
				dp := binary.LittleEndian.Uint32(q)
				r := ((dp&0xff)*a257 + sr*ma) / 0xffff >> 8
				g := (((dp>>8)&0xff)*a257 + sg*ma) / 0xffff >> 8
				b := (((dp>>16)&0xff)*a257 + sb*ma) / 0xffff >> 8
				al := ((dp>>24)*a257 + sa*ma) / 0xffff >> 8
				binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
			}
			i++
		}
		return
	}

	// Ill-formed non-premultiplied color fallback: exact match to original uint32 formula.
	for i, m := range mask {
		if m == 0 {
			continue
		}
		ma := uint32(m)
		q := p[4*i : 4*i+4 : 4*i+4]
		a := 0xffff - (sa * ma / 0xffff)
		q[0] = uint8(uint16((uint32(q[0])*0x101*a+sr*ma)/0xffff) >> 8)
		q[1] = uint8(uint16((uint32(q[1])*0x101*a+sg*ma)/0xffff) >> 8)
		q[2] = uint8(uint16((uint32(q[2])*0x101*a+sb*ma)/0xffff) >> 8)
		q[3] = uint8(uint16((uint32(q[3])*0x101*a+sa*ma)/0xffff) >> 8)
	}
}

func blendMaskedRowScalar(p []uint8, mask []uint16, alphaMask []uint8, c color.RGBA64) {
	n := len(mask)
	if n == 0 {
		return
	}
	cr, cg, cb, ca := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	if cr|cg|cb|ca == 0 {
		return
	}
	p = p[: 4*n : 4*n]
	mask = mask[:n:n]
	alphaMask = alphaMask[:n:n]

	if ca == 0xffff {
		px32 := uint32(uint8(cr>>8)) | uint32(uint8(cg>>8))<<8 | uint32(uint8(cb>>8))<<16 | 0xff000000
		px64 := uint64(px32) | (uint64(px32) << 32)
		i := 0
		for i < n {
			if i+4 <= n {
				am4 := binary.LittleEndian.Uint32(alphaMask[i : i+4])
				if am4 == 0 {
					i += 4
					continue
				}
				m := mask[i : i+4 : i+4]
				m0, m1, m2, m3 := m[0], m[1], m[2], m[3]
				if m0|m1|m2|m3 == 0 {
					i += 4
					continue
				}
				if am4 == 0xffffffff && m0&m1&m2&m3 == 0xffff {
					q16 := p[4*i : 4*i+16 : 4*i+16]
					binary.LittleEndian.PutUint64(q16[0:8], px64)
					binary.LittleEndian.PutUint64(q16[8:16], px64)
					i += 4
					continue
				}
			}
			m := mask[i]
			if m != 0 {
				if am := uint32(alphaMask[i]); am != 0 {
					q := p[4*i : 4*i+4 : 4*i+4]
					if am == 255 {
						if m == 0xffff {
							binary.LittleEndian.PutUint32(q, px32)
						} else {
							ma := uint32(m)
							a257 := (0xffff - ma) * 0x101
							dp := binary.LittleEndian.Uint32(q)
							r := ((dp&0xff)*a257 + cr*ma) / 0xffff >> 8
							g := (((dp>>8)&0xff)*a257 + cg*ma) / 0xffff >> 8
							b := (((dp>>16)&0xff)*a257 + cb*ma) / 0xffff >> 8
							al := ((dp>>24)*a257 + 0xffff*ma) / 0xffff >> 8
							binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
						}
					} else {
						ma := uint32(m)
						sr := cr * am / 255
						sg := cg * am / 255
						sb := cb * am / 255
						sa := am * 0x101 // exact: 0xffff * am / 255 == am * 0x101
						a257 := (0xffff - (sa*ma)/0xffff) * 0x101
						dp := binary.LittleEndian.Uint32(q)
						r := ((dp&0xff)*a257 + sr*ma) / 0xffff >> 8
						g := (((dp>>8)&0xff)*a257 + sg*ma) / 0xffff >> 8
						b := (((dp>>16)&0xff)*a257 + sb*ma) / 0xffff >> 8
						al := ((dp>>24)*a257 + sa*ma) / 0xffff >> 8
						binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
					}
				}
			}
			i++
		}
		return
	}

	if cr <= ca && cg <= ca && cb <= ca {
		i := 0
		for i < n {
			if i+4 <= n {
				if binary.LittleEndian.Uint32(alphaMask[i:i+4]) == 0 {
					i += 4
					continue
				}
				m := mask[i : i+4 : i+4]
				if m[0]|m[1]|m[2]|m[3] == 0 {
					i += 4
					continue
				}
			}
			m := mask[i]
			if m != 0 {
				if am := uint32(alphaMask[i]); am != 0 {
					ma := uint32(m)
					sr, sg, sb, sa := cr, cg, cb, ca
					if am < 255 {
						sr = cr * am / 255
						sg = cg * am / 255
						sb = cb * am / 255
						sa = ca * am / 255
					}
					a257 := (0xffff - (sa*ma)/0xffff) * 0x101
					q := p[4*i : 4*i+4 : 4*i+4]
					dp := binary.LittleEndian.Uint32(q)
					r := ((dp&0xff)*a257 + sr*ma) / 0xffff >> 8
					g := (((dp>>8)&0xff)*a257 + sg*ma) / 0xffff >> 8
					b := (((dp>>16)&0xff)*a257 + sb*ma) / 0xffff >> 8
					al := ((dp>>24)*a257 + sa*ma) / 0xffff >> 8
					binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
				}
			}
			i++
		}
		return
	}

	// Ill-formed non-premultiplied color fallback.
	for i, m := range mask {
		if m == 0 {
			continue
		}
		am := uint32(alphaMask[i])
		if am == 0 {
			continue
		}
		ma := uint32(m)
		q := p[4*i : 4*i+4 : 4*i+4]
		if am == 255 {
			a := 0xffff - (ca * ma / 0xffff)
			q[0] = uint8(uint16((uint32(q[0])*0x101*a+cr*ma)/0xffff) >> 8)
			q[1] = uint8(uint16((uint32(q[1])*0x101*a+cg*ma)/0xffff) >> 8)
			q[2] = uint8(uint16((uint32(q[2])*0x101*a+cb*ma)/0xffff) >> 8)
			q[3] = uint8(uint16((uint32(q[3])*0x101*a+ca*ma)/0xffff) >> 8)
			continue
		}
		sr := cr * am / 255
		sg := cg * am / 255
		sb := cb * am / 255
		sa := ca * am / 255
		a := 0xffff - (sa * ma / 0xffff)
		q[0] = uint8(uint16((uint32(q[0])*0x101*a+sr*ma)/0xffff) >> 8)
		q[1] = uint8(uint16((uint32(q[1])*0x101*a+sg*ma)/0xffff) >> 8)
		q[2] = uint8(uint16((uint32(q[2])*0x101*a+sb*ma)/0xffff) >> 8)
		q[3] = uint8(uint16((uint32(q[3])*0x101*a+sa*ma)/0xffff) >> 8)
	}
}

func compositeUnmaskedOpaqueRowScalar(dRow, sRow []uint8) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if nBytes == 0 {
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]
	for i := 0; i < nBytes; i += 4 {
		s := sRow[i : i+4 : i+4]
		sp := binary.LittleEndian.Uint32(s)
		if sp == 0 {
			continue
		}
		d := dRow[i : i+4 : i+4]
		if sp >= 0xff000000 {
			binary.LittleEndian.PutUint32(d, sp)
			continue
		}
		sr8 := sp & 0xff
		sg8 := (sp >> 8) & 0xff
		sb8 := (sp >> 16) & 0xff
		sa8 := sp >> 24
		// (d*0x101*(255-sa8)*0x101 + sr8*0x101*0xffff) / 0xffff
		//   == (d*(255-sa8)*0x101)/255 + sr8*0x101 (exact, saturates super-luminous).
		k := (255 - sa8) * 0x101
		dp := binary.LittleEndian.Uint32(d)
		r := min(((dp&0xff)*k)/255+sr8*0x101, 0xffff) >> 8
		g := min((((dp>>8)&0xff)*k)/255+sg8*0x101, 0xffff) >> 8
		b := min((((dp>>16)&0xff)*k)/255+sb8*0x101, 0xffff) >> 8
		al := (((dp>>24)*k)/255 + sa8*0x101) >> 8
		binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
	}
}

func compositeUnmaskedOpacityRowScalar(dRow, sRow []uint8, op16 uint32) {
	nBytes := min(len(dRow), len(sRow)) &^ 3
	if nBytes == 0 {
		return
	}
	dRow = dRow[:nBytes:nBytes]
	sRow = sRow[:nBytes:nBytes]
	// Exact cancellation of 0x101 from numerator and 0xffff = 255*0x101:
	//   sa*op16 / 0xffff == (sa8*op16) / 255
	//   (d*0x101*a + sr8*0x101*op16) / 0xffff == (d*a + sr8*op16) / 255.
	// Max (d*a + sr8*op16) <= 33,422,850 (never overflows uint32 even for super-luminous pixels).
	i := 0
	for i < nBytes {
		if i+8 <= nBytes && binary.LittleEndian.Uint64(sRow[i:i+8]) == 0 {
			i += 8
			continue
		}
		s := sRow[i : i+4 : i+4]
		sp := binary.LittleEndian.Uint32(s)
		if sp == 0 {
			i += 4
			continue
		}
		sr8 := sp & 0xff
		sg8 := (sp >> 8) & 0xff
		sb8 := (sp >> 16) & 0xff
		sa8 := sp >> 24
		a := 0xffff - (sa8*op16)/255
		d := dRow[i : i+4 : i+4]
		dp := binary.LittleEndian.Uint32(d)
		r := min((dp&0xff)*a+sr8*op16, 0xffff*255) / 255 >> 8
		g := min(((dp>>8)&0xff)*a+sg8*op16, 0xffff*255) / 255 >> 8
		b := min(((dp>>16)&0xff)*a+sb8*op16, 0xffff*255) / 255 >> 8
		al := ((dp>>24)*a + sa8*op16) / 255 >> 8
		binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
		i += 4
	}
}

func compositeMaskedOpaqueRowScalar(dRow, sRow, mRow []uint8) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if w == 0 {
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]
	for x, am8 := range mRow {
		if am8 == 0 {
			continue
		}
		i := 4 * x
		s := sRow[i : i+4 : i+4]
		sp := binary.LittleEndian.Uint32(s)
		if sp == 0 {
			continue
		}
		d := dRow[i : i+4 : i+4]
		if am8 == 255 {
			if sp >= 0xff000000 {
				binary.LittleEndian.PutUint32(d, sp)
				continue
			}
			sr8 := sp & 0xff
			sg8 := (sp >> 8) & 0xff
			sb8 := (sp >> 16) & 0xff
			sa8 := sp >> 24
			k := (255 - sa8) * 0x101
			dp := binary.LittleEndian.Uint32(d)
			r := min(((dp&0xff)*k)/255+sr8*0x101, 0xffff) >> 8
			g := min((((dp>>8)&0xff)*k)/255+sg8*0x101, 0xffff) >> 8
			b := min((((dp>>16)&0xff)*k)/255+sb8*0x101, 0xffff) >> 8
			al := (((dp>>24)*k)/255 + sa8*0x101) >> 8
			binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
			continue
		}
		sr8 := sp & 0xff
		sg8 := (sp >> 8) & 0xff
		sb8 := (sp >> 16) & 0xff
		sa8 := sp >> 24
		am257 := uint32(am8) * 0x101
		sr := (sr8 * am257) / 255
		sg := (sg8 * am257) / 255
		sb := (sb8 * am257) / 255
		sa := (sa8 * am257) / 255
		a := 0xffff - sa
		dp := binary.LittleEndian.Uint32(d)
		// (d*0x101*a + sr*0xffff) / 0xffff == (d*a)/255 + sr.
		r := min(((dp&0xff)*a)/255+sr, 0xffff) >> 8
		g := min((((dp>>8)&0xff)*a)/255+sg, 0xffff) >> 8
		b := min((((dp>>16)&0xff)*a)/255+sb, 0xffff) >> 8
		al := (((dp>>24)*a)/255 + sa) >> 8
		binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
	}
}

func compositeMaskedOpacityRowScalar(dRow, sRow, mRow []uint8, op16 uint32) {
	w := min(len(mRow), min(len(dRow), len(sRow))/4)
	if w == 0 {
		return
	}
	dRow = dRow[: 4*w : 4*w]
	sRow = sRow[: 4*w : 4*w]
	mRow = mRow[:w:w]
	op64 := uint64(op16)
	const maxNum = uint64(0xffff * 0xffff) // 0xfffe0001; min(v, maxNum)/0xffff == min(v/0xffff, 0xffff)
	for x := 0; x < w; {
		if x+4 <= w && binary.LittleEndian.Uint32(mRow[x:x+4]) == 0 {
			x += 4
			continue
		}
		am8 := mRow[x]
		if am8 == 0 {
			x++
			continue
		}
		i := 4 * x
		s := sRow[i : i+4 : i+4]
		sp := binary.LittleEndian.Uint32(s)
		if sp == 0 {
			x++
			continue
		}
		sr8 := sp & 0xff
		sg8 := (sp >> 8) & 0xff
		sb8 := (sp >> 16) & 0xff
		sa8 := sp >> 24
		d := dRow[i : i+4 : i+4]
		dp := binary.LittleEndian.Uint32(d)
		if am8 == 255 {
			a := 0xffff - (sa8*op16)/255
			r := min((dp&0xff)*a+sr8*op16, 0xffff*255) / 255 >> 8
			g := min(((dp>>8)&0xff)*a+sg8*op16, 0xffff*255) / 255 >> 8
			b := min(((dp>>16)&0xff)*a+sb8*op16, 0xffff*255) / 255 >> 8
			al := ((dp>>24)*a + sa8*op16) / 255 >> 8
			binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
			x++
			continue
		}
		am257 := uint32(am8) * 0x101
		sr := (sr8 * am257) / 255
		sg := (sg8 * am257) / 255
		sb := (sb8 * am257) / 255
		sa := (sa8 * am257) / 255
		a := 0xffff - (sa*op16)/0xffff
		a257 := uint64(a * 0x101)
		// Clamp in uint64 to 0xfffe0001 before dividing in uint32:
		// avoids 64-bit UMULH division and handles super-luminous pixels branchlessly.
		r := uint32(min(uint64(dp&0xff)*a257+uint64(sr)*op64, maxNum)) / 0xffff >> 8
		g := uint32(min(uint64((dp>>8)&0xff)*a257+uint64(sg)*op64, maxNum)) / 0xffff >> 8
		b := uint32(min(uint64((dp>>16)&0xff)*a257+uint64(sb)*op64, maxNum)) / 0xffff >> 8
		al := uint32(uint64(dp>>24)*a257+uint64(sa)*op64) / 0xffff >> 8
		binary.LittleEndian.PutUint32(d, r|(g<<8)|(b<<16)|(al<<24))
		x++
	}
}

func mulAlphaRowScalar(dst, src []uint8) {
	n := min(len(dst), len(src))
	if n == 0 {
		return
	}
	dst = dst[:n:n]
	src = src[:n:n]
	i := 0
	for i+4 <= n {
		s := src[i : i+4 : i+4]
		d := dst[i : i+4 : i+4]
		s4 := binary.LittleEndian.Uint32(s)
		if s4 == 0xffffffff {
			i += 4
			continue
		}
		if s4 == 0 {
			binary.LittleEndian.PutUint32(d, 0)
			i += 4
			continue
		}
		d4 := binary.LittleEndian.Uint32(d)
		if d4 == 0 {
			i += 4
			continue
		}
		t0 := (d4&0xff)*(s4&0xff) + 128
		t1 := ((d4>>8)&0xff)*((s4>>8)&0xff) + 128
		t2 := ((d4>>16)&0xff)*((s4>>16)&0xff) + 128
		t3 := (d4>>24)*(s4>>24) + 128
		r0 := (t0 + (t0 >> 8)) >> 8
		r1 := (t1 + (t1 >> 8)) >> 8
		r2 := (t2 + (t2 >> 8)) >> 8
		r3 := (t3 + (t3 >> 8)) >> 8
		binary.LittleEndian.PutUint32(d, r0|(r1<<8)|(r2<<16)|(r3<<24))
		i += 4
	}
	for ; i < n; i++ {
		t := uint32(dst[i])*uint32(src[i]) + 128
		dst[i] = uint8((t + (t >> 8)) >> 8)
	}
}

func luminanceAlphaRowScalar(dst, srcRGBA []uint8) {
	n := min(len(dst), len(srcRGBA)/4)
	if n == 0 {
		return
	}
	dst = dst[:n:n]
	srcRGBA = srcRGBA[: 4*n : 4*n]
	i := 0
	for i+4 <= n {
		s := srcRGBA[4*i : 4*i+16 : 4*i+16]
		p0 := binary.LittleEndian.Uint32(s[0:4])
		p1 := binary.LittleEndian.Uint32(s[4:8])
		p2 := binary.LittleEndian.Uint32(s[8:12])
		p3 := binary.LittleEndian.Uint32(s[12:16])
		y0 := (2126*(p0&0xff) + 7152*((p0>>8)&0xff) + 722*((p0>>16)&0xff)) / 10000
		y1 := (2126*(p1&0xff) + 7152*((p1>>8)&0xff) + 722*((p1>>16)&0xff)) / 10000
		y2 := (2126*(p2&0xff) + 7152*((p2>>8)&0xff) + 722*((p2>>16)&0xff)) / 10000
		y3 := (2126*(p3&0xff) + 7152*((p3>>8)&0xff) + 722*((p3>>16)&0xff)) / 10000
		binary.LittleEndian.PutUint32(dst[i:i+4], y0|(y1<<8)|(y2<<16)|(y3<<24))
		i += 4
	}
	for ; i < n; i++ {
		px := srcRGBA[4*i : 4*i+4 : 4*i+4]
		dst[i] = uint8((2126*uint32(px[0]) + 7152*uint32(px[1]) + 722*uint32(px[2])) / 10000)
	}
}

//go:noinline
func blendGradOpaquePartial(q []uint8, ma uint32, r8, g8, b8 uint8) {
	a := 0xffff - ma
	dp := binary.LittleEndian.Uint32(q)
	r := ((dp&0xff)*a + uint32(r8)*ma) / 255 >> 8
	g := (((dp>>8)&0xff)*a + uint32(g8)*ma) / 255 >> 8
	b := (((dp>>16)&0xff)*a + uint32(b8)*ma) / 255 >> 8
	al := ((dp>>24)*a + 255*ma) / 255 >> 8
	binary.LittleEndian.PutUint32(q, r|(g<<8)|(b<<16)|(al<<24))
}

func findGradStop(stops []stop, seg int, t float64) int {
	nLast := len(stops) - 1
	for seg > 1 && !(t > stops[seg-1].offset) {
		seg--
	}
	for seg < nLast && t > stops[seg].offset {
		seg++
	}
	return seg
}

func gradLinearOpaqueRowScalar(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n == 0 {
		return
	}
	st := sp.table
	if st.spread != PadSpread {
		gradLinearOpaqueSpreadRow(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	dx, dy, d := sp.dx, sp.dy, sp.d
	p1x, p1y := sp.p1x, sp.p1y

	// Axis-aligned vertical gradient (dx == 0, toGrad.B == +0.0): t is row-constant.
	if dx == 0 && math.Float64bits(aB) == 0 && x0 >= 0 && aA*0 == 0 && ((fyC+aE)-p1x)*0 == 0 {
		gy := (0.0 + fyD) + aF
		t := float64(dy*(gy-p1y)) / d
		seg := 1
		blendRow(pix, mask, st.colorAt(t, &seg))
		return
	}

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	firstPx := uint32(firstR8) | uint32(firstG8)<<8 | uint32(firstB8)<<16 | 0xff000000
	lastPx := uint32(lastR8) | uint32(lastG8)<<8 | uint32(lastB8)<<16 | 0xff000000
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	const inv256 = 1.0 / 256.0
	r1, g1, b1 := s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
	r2, g2, b2 := s2.rf*inv256, s2.gf*inv256, s2.bf*inv256

	// Axis-aligned horizontal gradient (dy == 0, toGrad.B == +0.0, finite gy-p1y): gy term is +-0.0.
	if dy == 0 && math.Float64bits(aB) == 0 && x0 >= 0 && dy*(((0.0+fyD)+aF)-p1y) == 0 {
		if nStops == 2 && s0Off == 0 && sLastOff == 1 {
			for i := 0; i < n; {
				ma := mask[i]
				if ma == 0 {
					i++
					for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
						i += 4
					}
					continue
				}
				if ma == 0xffff {
					for ; i < n && mask[i] == 0xffff; i++ {
						fx := float64(x0+i) + 0.5
						gx := (float64(fx*aA) + fyC) + aE
						t := float64(dx*(gx-p1x)) / d
						var px uint32
						if t >= 1 {
							px = lastPx
						} else if !(t > 0) {
							px = firstPx
						} else {
							om := 1 - t
							r8 := uint8(float64(r1*om) + float64(r2*t))
							g8 := uint8(float64(g1*om) + float64(g2*t))
							b8 := uint8(float64(b1*om) + float64(b2*t))
							px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
						}
						binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
					}
					continue
				}
				fx := float64(x0+i) + 0.5
				gx := (float64(fx*aA) + fyC) + aE
				t := float64(dx*(gx-p1x)) / d
				var r8, g8, b8 uint8
				if t >= 1 {
					r8, g8, b8 = lastR8, lastG8, lastB8
				} else if !(t > 0) {
					r8, g8, b8 = firstR8, firstG8, firstB8
				} else {
					om := 1 - t
					r8 = uint8(float64(r1*om) + float64(r2*t))
					g8 = uint8(float64(g1*om) + float64(g2*t))
					b8 = uint8(float64(b1*om) + float64(b2*t))
				}
				blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
				i++
			}
			return
		}
		seg := 1
		for i := 0; i < n; {
			ma := mask[i]
			if ma == 0 {
				i++
				for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
					i += 4
				}
				continue
			}
			if ma == 0xffff {
				for ; i < n && mask[i] == 0xffff; i++ {
					fx := float64(x0+i) + 0.5
					gx := (float64(fx*aA) + fyC) + aE
					t := float64(dx*(gx-p1x)) / d
					var px uint32
					if t >= 1 || t > sLastOff {
						px = lastPx
					} else if !(t > 0) || !(t > s0Off) {
						px = firstPx
					} else {
						if !(t > off1) || t > off2 {
							seg = findGradStop(stops, seg, t)
							s1, s2 = &stops[seg-1], &stops[seg]
							off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
							r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
							r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
						}
						tp := (t - off1) / span
						om := 1 - tp
						r8 := uint8(float64(r1*om) + float64(r2*tp))
						g8 := uint8(float64(g1*om) + float64(g2*tp))
						b8 := uint8(float64(b1*om) + float64(b2*tp))
						px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
					}
					binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
				}
				continue
			}
			fx := float64(x0+i) + 0.5
			gx := (float64(fx*aA) + fyC) + aE
			t := float64(dx*(gx-p1x)) / d
			var r8, g8, b8 uint8
			if t >= 1 || t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else if !(t > 0) || !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
					r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8(float64(r1*om) + float64(r2*tp))
				g8 = uint8(float64(g1*om) + float64(g2*tp))
				b8 = uint8(float64(b1*om) + float64(b2*tp))
			}
			blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
			i++
		}
		return
	}

	seg := 1
	for i := 0; i < n; {
		ma := mask[i]
		if ma == 0 {
			i++
			for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
				i += 4
			}
			continue
		}
		if ma == 0xffff {
			for ; i < n && mask[i] == 0xffff; i++ {
				fx := float64(x0+i) + 0.5
				gx := (float64(fx*aA) + fyC) + aE
				gy := (float64(fx*aB) + fyD) + aF
				t := (float64(dx*(gx-p1x)) + float64(dy*(gy-p1y))) / d
				var px uint32
				if t >= 1 || t > sLastOff {
					px = lastPx
				} else if !(t > 0) || !(t > s0Off) {
					px = firstPx
				} else {
					if !(t > off1) || t > off2 {
						seg = findGradStop(stops, seg, t)
						s1, s2 = &stops[seg-1], &stops[seg]
						off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
						r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
						r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
					}
					tp := (t - off1) / span
					om := 1 - tp
					r8 := uint8(float64(r1*om) + float64(r2*tp))
					g8 := uint8(float64(g1*om) + float64(g2*tp))
					b8 := uint8(float64(b1*om) + float64(b2*tp))
					px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
				}
				binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
			}
			continue
		}
		fx := float64(x0+i) + 0.5
		gx := (float64(fx*aA) + fyC) + aE
		gy := (float64(fx*aB) + fyD) + aF
		t := (float64(dx*(gx-p1x)) + float64(dy*(gy-p1y))) / d
		var r8, g8, b8 uint8
		if t >= 1 || t > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else if !(t > 0) || !(t > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else {
			if !(t > off1) || t > off2 {
				seg = findGradStop(stops, seg, t)
				s1, s2 = &stops[seg-1], &stops[seg]
				off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
				r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
				r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
			}
			tp := (t - off1) / span
			om := 1 - tp
			r8 = uint8(float64(r1*om) + float64(r2*tp))
			g8 = uint8(float64(g1*om) + float64(g2*tp))
			b8 = uint8(float64(b1*om) + float64(b2*tp))
		}
		blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
		i++
	}
}

func gradLinearOpaqueSpreadRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	st := sp.table
	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	dx, dy, d := sp.dx, sp.dy, sp.d
	p1x, p1y := sp.p1x, sp.p1y

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	r1, g1, b1 := s1.rf, s1.gf, s1.bf
	r2, g2, b2 := s2.rf, s2.gf, s2.bf

	if st.spread == RepeatSpread {
		for i, ma := range mask {
			if ma == 0 {
				continue
			}
			fx := float64(x0+i) + 0.5
			gx := (float64(fx*aA) + fyC) + aE
			gy := (float64(fx*aB) + fyD) + aF
			t := (float64(dx*(gx-p1x)) + float64(dy*(gy-p1y))) / d
			t -= math.Floor(t)
			var r8, g8, b8 uint8
			if !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else if t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf, s1.gf, s1.bf
					r2, g2, b2 = s2.rf, s2.gf, s2.bf
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8((float64(r1*om) + float64(r2*tp)) / 256)
				g8 = uint8((float64(g1*om) + float64(g2*tp)) / 256)
				b8 = uint8((float64(b1*om) + float64(b2*tp)) / 256)
			}
			q := pix[4*i : 4*i+4 : 4*i+4]
			if ma == 0xffff {
				binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
			} else {
				blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
			}
		}
		return
	}

	// ReflectSpread
	for i, ma := range mask {
		if ma == 0 {
			continue
		}
		fx := float64(x0+i) + 0.5
		gx := (float64(fx*aA) + fyC) + aE
		gy := (float64(fx*aB) + fyD) + aF
		t := (float64(dx*(gx-p1x)) + float64(dy*(gy-p1y))) / d
		if t -= float64(2 * math.Floor(t/2)); t > 1 {
			t = 2 - t
		}
		var r8, g8, b8 uint8
		if !(t > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else if t > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else {
			if !(t > off1) || t > off2 {
				seg = findGradStop(stops, seg, t)
				s1, s2 = &stops[seg-1], &stops[seg]
				off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
				r1, g1, b1 = s1.rf, s1.gf, s1.bf
				r2, g2, b2 = s2.rf, s2.gf, s2.bf
			}
			tp := (t - off1) / span
			om := 1 - tp
			r8 = uint8((float64(r1*om) + float64(r2*tp)) / 256)
			g8 = uint8((float64(g1*om) + float64(g2*tp)) / 256)
			b8 = uint8((float64(b1*om) + float64(b2*tp)) / 256)
		}
		q := pix[4*i : 4*i+4 : 4*i+4]
		if ma == 0xffff {
			binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
		} else {
			blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
		}
	}
}

func gradRadialCenteredOpaqueRowScalar(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n == 0 {
		return
	}
	st := sp.table
	if st.spread != PadSpread {
		gradRadialCenteredOpaqueSpreadRow(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	cx, cy := sp.cx, sp.cy
	r2 := sp.r * sp.r

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	firstPx := uint32(firstR8) | uint32(firstG8)<<8 | uint32(firstB8)<<16 | 0xff000000
	lastPx := uint32(lastR8) | uint32(lastG8)<<8 | uint32(lastB8)<<16 | 0xff000000
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	const inv256 = 1.0 / 256.0
	r1, g1, b1 := s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
	r2c, g2c, b2c := s2.rf*inv256, s2.gf*inv256, s2.bf*inv256

	// Axis-aligned fast path: toGrad.B == +0.0 and fx > 0 => dy and (dy*dy)/r2 are row-constant.
	if math.Float64bits(aB) == 0 && x0 >= 0 {
		dy := ((0.0 + fyD) + aF) - cy
		dy2r2 := float64((dy * dy) / r2)
		if nStops == 2 && s0Off == 0 && sLastOff == 1 {
			for i := 0; i < n; {
				ma := mask[i]
				if ma == 0 {
					i++
					for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
						i += 4
					}
					continue
				}
				if ma == 0xffff {
					for ; i < n && mask[i] == 0xffff; i++ {
						fx := float64(x0+i) + 0.5
						dx := ((float64(fx*aA) + fyC) + aE) - cx
						t := math.Sqrt(float64(dx*dx/r2) + dy2r2)
						var px uint32
						if t >= 1 {
							px = lastPx
						} else if !(t > 0) {
							px = firstPx
						} else {
							om := 1 - t
							r8 := uint8(float64(r1*om) + float64(r2c*t))
							g8 := uint8(float64(g1*om) + float64(g2c*t))
							b8 := uint8(float64(b1*om) + float64(b2c*t))
							px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
						}
						binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
					}
					continue
				}
				fx := float64(x0+i) + 0.5
				dx := ((float64(fx*aA) + fyC) + aE) - cx
				t := math.Sqrt(float64(dx*dx/r2) + dy2r2)
				var r8, g8, b8 uint8
				if t >= 1 {
					r8, g8, b8 = lastR8, lastG8, lastB8
				} else if !(t > 0) {
					r8, g8, b8 = firstR8, firstG8, firstB8
				} else {
					om := 1 - t
					r8 = uint8(float64(r1*om) + float64(r2c*t))
					g8 = uint8(float64(g1*om) + float64(g2c*t))
					b8 = uint8(float64(b1*om) + float64(b2c*t))
				}
				blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
				i++
			}
			return
		}
		for i := 0; i < n; {
			ma := mask[i]
			if ma == 0 {
				i++
				for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
					i += 4
				}
				continue
			}
			if ma == 0xffff {
				for ; i < n && mask[i] == 0xffff; i++ {
					fx := float64(x0+i) + 0.5
					dx := ((float64(fx*aA) + fyC) + aE) - cx
					t := math.Sqrt(float64(dx*dx/r2) + dy2r2)
					var px uint32
					if t >= 1 || t > sLastOff {
						px = lastPx
					} else if !(t > 0) || !(t > s0Off) {
						px = firstPx
					} else {
						if !(t > off1) || t > off2 {
							seg = findGradStop(stops, seg, t)
							s1, s2 = &stops[seg-1], &stops[seg]
							off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
							r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
							r2c, g2c, b2c = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
						}
						tp := (t - off1) / span
						om := 1 - tp
						r8 := uint8(float64(r1*om) + float64(r2c*tp))
						g8 := uint8(float64(g1*om) + float64(g2c*tp))
						b8 := uint8(float64(b1*om) + float64(b2c*tp))
						px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
					}
					binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
				}
				continue
			}
			fx := float64(x0+i) + 0.5
			dx := ((float64(fx*aA) + fyC) + aE) - cx
			t := math.Sqrt(float64(dx*dx/r2) + dy2r2)
			var r8, g8, b8 uint8
			if t >= 1 || t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else if !(t > 0) || !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
					r2c, g2c, b2c = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8(float64(r1*om) + float64(r2c*tp))
				g8 = uint8(float64(g1*om) + float64(g2c*tp))
				b8 = uint8(float64(b1*om) + float64(b2c*tp))
			}
			blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
			i++
		}
		return
	}

	for i := 0; i < n; {
		ma := mask[i]
		if ma == 0 {
			i++
			for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
				i += 4
			}
			continue
		}
		if ma == 0xffff {
			for ; i < n && mask[i] == 0xffff; i++ {
				fx := float64(x0+i) + 0.5
				dx := ((float64(fx*aA) + fyC) + aE) - cx
				dy := ((float64(fx*aB) + fyD) + aF) - cy
				t := math.Sqrt(float64(dx*dx/r2) + float64((dy*dy)/r2))
				var px uint32
				if t >= 1 || t > sLastOff {
					px = lastPx
				} else if !(t > 0) || !(t > s0Off) {
					px = firstPx
				} else {
					if !(t > off1) || t > off2 {
						seg = findGradStop(stops, seg, t)
						s1, s2 = &stops[seg-1], &stops[seg]
						off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
						r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
						r2c, g2c, b2c = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
					}
					tp := (t - off1) / span
					om := 1 - tp
					r8 := uint8(float64(r1*om) + float64(r2c*tp))
					g8 := uint8(float64(g1*om) + float64(g2c*tp))
					b8 := uint8(float64(b1*om) + float64(b2c*tp))
					px = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
				}
				binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], px)
			}
			continue
		}
		fx := float64(x0+i) + 0.5
		dx := ((float64(fx*aA) + fyC) + aE) - cx
		dy := ((float64(fx*aB) + fyD) + aF) - cy
		t := math.Sqrt(float64(dx*dx/r2) + float64((dy*dy)/r2))
		var r8, g8, b8 uint8
		if t >= 1 || t > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else if !(t > 0) || !(t > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else {
			if !(t > off1) || t > off2 {
				seg = findGradStop(stops, seg, t)
				s1, s2 = &stops[seg-1], &stops[seg]
				off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
				r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
				r2c, g2c, b2c = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
			}
			tp := (t - off1) / span
			om := 1 - tp
			r8 = uint8(float64(r1*om) + float64(r2c*tp))
			g8 = uint8(float64(g1*om) + float64(g2c*tp))
			b8 = uint8(float64(b1*om) + float64(b2c*tp))
		}
		blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
		i++
	}
}

func gradRadialCenteredOpaqueSpreadRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	st := sp.table
	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	cx, cy := sp.cx, sp.cy
	r2 := sp.r * sp.r

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	r1, g1, b1 := s1.rf, s1.gf, s1.bf
	r2c, g2c, b2c := s2.rf, s2.gf, s2.bf

	if st.spread == RepeatSpread {
		for i, ma := range mask {
			if ma == 0 {
				continue
			}
			fx := float64(x0+i) + 0.5
			dx := ((float64(fx*aA) + fyC) + aE) - cx
			dy := ((float64(fx*aB) + fyD) + aF) - cy
			t := math.Sqrt(float64(dx*dx/r2) + float64((dy*dy)/r2))
			t -= math.Floor(t)
			var r8, g8, b8 uint8
			if !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else if t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf, s1.gf, s1.bf
					r2c, g2c, b2c = s2.rf, s2.gf, s2.bf
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8((float64(r1*om) + float64(r2c*tp)) / 256)
				g8 = uint8((float64(g1*om) + float64(g2c*tp)) / 256)
				b8 = uint8((float64(b1*om) + float64(b2c*tp)) / 256)
			}
			q := pix[4*i : 4*i+4 : 4*i+4]
			if ma == 0xffff {
				binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
			} else {
				blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
			}
		}
		return
	}

	// ReflectSpread
	for i, ma := range mask {
		if ma == 0 {
			continue
		}
		fx := float64(x0+i) + 0.5
		dx := ((float64(fx*aA) + fyC) + aE) - cx
		dy := ((float64(fx*aB) + fyD) + aF) - cy
		t := math.Sqrt(float64(dx*dx/r2) + float64((dy*dy)/r2))
		if t -= float64(2 * math.Floor(t/2)); t > 1 {
			t = 2 - t
		}
		var r8, g8, b8 uint8
		if !(t > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else if t > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else {
			if !(t > off1) || t > off2 {
				seg = findGradStop(stops, seg, t)
				s1, s2 = &stops[seg-1], &stops[seg]
				off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
				r1, g1, b1 = s1.rf, s1.gf, s1.bf
				r2c, g2c, b2c = s2.rf, s2.gf, s2.bf
			}
			tp := (t - off1) / span
			om := 1 - tp
			r8 = uint8((float64(r1*om) + float64(r2c*tp)) / 256)
			g8 = uint8((float64(g1*om) + float64(g2c*tp)) / 256)
			b8 = uint8((float64(b1*om) + float64(b2c*tp)) / 256)
		}
		q := pix[4*i : 4*i+4 : 4*i+4]
		if ma == 0xffff {
			binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
		} else {
			blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
		}
	}
}

func gradRadialFocalOpaqueRowScalar(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	if n == 0 {
		return
	}
	st := sp.table
	if st.spread != PadSpread {
		gradRadialFocalOpaqueSpreadRow(sp, pix, mask, x0, fyC, fyD)
		return
	}
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	fxp, fyp, r := sp.fx, sp.fy, sp.r
	gx, gy, den := sp.gx, sp.gy, sp.den

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	firstPx := uint32(firstR8) | uint32(firstG8)<<8 | uint32(firstB8)<<16 | 0xff000000
	lastPx := uint32(lastR8) | uint32(lastG8)<<8 | uint32(lastB8)<<16 | 0xff000000
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	const inv256 = 1.0 / 256.0
	r1, g1, b1 := s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
	r2, g2, b2 := s2.rf*inv256, s2.gf*inv256, s2.bf*inv256

	// Axis-aligned fast path: toGrad.B == +0.0 and fx > 0 => py, dy, gy*dy, dy*dy are row-constant.
	if math.Float64bits(aB) == 0 && x0 >= 0 {
		py := (0.0 + fyD) + aF
		dy := py/r - fyp
		gydy := float64(gy * dy)
		dydy := float64(dy * dy)
		if nStops == 2 && s0Off == 0 && sLastOff == 1 {
			for i := 0; i < n; {
				ma := mask[i]
				if ma == 0 {
					i++
					for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
						i += 4
					}
					continue
				}
				if ma == 0xffff {
					for ; i < n && mask[i] == 0xffff; i++ {
						fx := float64(x0+i) + 0.5
						px := (float64(fx*aA) + fyC) + aE
						dx := px/r - fxp
						gd := float64(gx*dx) + gydy
						dd := float64(dx*dx) + dydy
						t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
						var outPx uint32
						if dd < float64(epsilonF*t)*t || t >= 1 {
							outPx = lastPx
						} else if !(t > 0) {
							outPx = firstPx
						} else {
							om := 1 - t
							r8 := uint8(float64(r1*om) + float64(r2*t))
							g8 := uint8(float64(g1*om) + float64(g2*t))
							b8 := uint8(float64(b1*om) + float64(b2*t))
							outPx = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
						}
						binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], outPx)
					}
					continue
				}
				fx := float64(x0+i) + 0.5
				px := (float64(fx*aA) + fyC) + aE
				dx := px/r - fxp
				gd := float64(gx*dx) + gydy
				dd := float64(dx*dx) + dydy
				t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
				var r8, g8, b8 uint8
				if dd < float64(epsilonF*t)*t || t >= 1 {
					r8, g8, b8 = lastR8, lastG8, lastB8
				} else if !(t > 0) {
					r8, g8, b8 = firstR8, firstG8, firstB8
				} else {
					om := 1 - t
					r8 = uint8(float64(r1*om) + float64(r2*t))
					g8 = uint8(float64(g1*om) + float64(g2*t))
					b8 = uint8(float64(b1*om) + float64(b2*t))
				}
				blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
				i++
			}
			return
		}
		for i := 0; i < n; {
			ma := mask[i]
			if ma == 0 {
				i++
				for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
					i += 4
				}
				continue
			}
			if ma == 0xffff {
				for ; i < n && mask[i] == 0xffff; i++ {
					fx := float64(x0+i) + 0.5
					px := (float64(fx*aA) + fyC) + aE
					dx := px/r - fxp
					gd := float64(gx*dx) + gydy
					dd := float64(dx*dx) + dydy
					t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
					var outPx uint32
					if dd < float64(epsilonF*t)*t || t >= 1 || t > sLastOff {
						outPx = lastPx
					} else if !(t > 0) || !(t > s0Off) {
						outPx = firstPx
					} else {
						if !(t > off1) || t > off2 {
							seg = findGradStop(stops, seg, t)
							s1, s2 = &stops[seg-1], &stops[seg]
							off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
							r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
							r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
						}
						tp := (t - off1) / span
						om := 1 - tp
						r8 := uint8(float64(r1*om) + float64(r2*tp))
						g8 := uint8(float64(g1*om) + float64(g2*tp))
						b8 := uint8(float64(b1*om) + float64(b2*tp))
						outPx = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
					}
					binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], outPx)
				}
				continue
			}
			fx := float64(x0+i) + 0.5
			px := (float64(fx*aA) + fyC) + aE
			dx := px/r - fxp
			gd := float64(gx*dx) + gydy
			dd := float64(dx*dx) + dydy
			t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
			var r8, g8, b8 uint8
			if dd < float64(epsilonF*t)*t || t >= 1 || t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else if !(t > 0) || !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
					r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8(float64(r1*om) + float64(r2*tp))
				g8 = uint8(float64(g1*om) + float64(g2*tp))
				b8 = uint8(float64(b1*om) + float64(b2*tp))
			}
			blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
			i++
		}
		return
	}

	for i := 0; i < n; {
		ma := mask[i]
		if ma == 0 {
			i++
			for i+4 <= n && mask[i]|mask[i+1]|mask[i+2]|mask[i+3] == 0 {
				i += 4
			}
			continue
		}
		if ma == 0xffff {
			for ; i < n && mask[i] == 0xffff; i++ {
				fx := float64(x0+i) + 0.5
				px := (float64(fx*aA) + fyC) + aE
				py := (float64(fx*aB) + fyD) + aF
				dx, dy := px/r-fxp, py/r-fyp
				gd := float64(gx*dx) + float64(gy*dy)
				dd := float64(dx*dx) + float64(dy*dy)
				t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
				var outPx uint32
				if dd < float64(epsilonF*t)*t || t >= 1 || t > sLastOff {
					outPx = lastPx
				} else if !(t > 0) || !(t > s0Off) {
					outPx = firstPx
				} else {
					if !(t > off1) || t > off2 {
						seg = findGradStop(stops, seg, t)
						s1, s2 = &stops[seg-1], &stops[seg]
						off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
						r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
						r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
					}
					tp := (t - off1) / span
					om := 1 - tp
					r8 := uint8(float64(r1*om) + float64(r2*tp))
					g8 := uint8(float64(g1*om) + float64(g2*tp))
					b8 := uint8(float64(b1*om) + float64(b2*tp))
					outPx = uint32(r8) | uint32(g8)<<8 | uint32(b8)<<16 | 0xff000000
				}
				binary.LittleEndian.PutUint32(pix[4*i:4*i+4:4*i+4], outPx)
			}
			continue
		}
		fx := float64(x0+i) + 0.5
		px := (float64(fx*aA) + fyC) + aE
		py := (float64(fx*aB) + fyD) + aF
		dx, dy := px/r-fxp, py/r-fyp
		gd := float64(gx*dx) + float64(gy*dy)
		dd := float64(dx*dx) + float64(dy*dy)
		t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
		var r8, g8, b8 uint8
		if dd < float64(epsilonF*t)*t || t >= 1 || t > sLastOff {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else if !(t > 0) || !(t > s0Off) {
			r8, g8, b8 = firstR8, firstG8, firstB8
		} else {
			if !(t > off1) || t > off2 {
				seg = findGradStop(stops, seg, t)
				s1, s2 = &stops[seg-1], &stops[seg]
				off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
				r1, g1, b1 = s1.rf*inv256, s1.gf*inv256, s1.bf*inv256
				r2, g2, b2 = s2.rf*inv256, s2.gf*inv256, s2.bf*inv256
			}
			tp := (t - off1) / span
			om := 1 - tp
			r8 = uint8(float64(r1*om) + float64(r2*tp))
			g8 = uint8(float64(g1*om) + float64(g2*tp))
			b8 = uint8(float64(b1*om) + float64(b2*tp))
		}
		blendGradOpaquePartial(pix[4*i:4*i+4:4*i+4], uint32(ma), r8, g8, b8)
		i++
	}
}

func gradRadialFocalOpaqueSpreadRow(sp *GradSpan, pix []uint8, mask []uint16, x0 int, fyC, fyD float64) {
	n := len(mask)
	pix = pix[: 4*n : 4*n]
	mask = mask[:n:n]

	st := sp.table
	stops := st.stops
	nStops := len(stops)
	toGrad := sp.toGrad
	aA, aB, aE, aF := toGrad.A, toGrad.B, toGrad.E, toGrad.F
	fxp, fyp, r := sp.fx, sp.fy, sp.r
	gx, gy, den := sp.gx, sp.gy, sp.den

	firstR8, firstG8, firstB8 := uint8(st.first.R>>8), uint8(st.first.G>>8), uint8(st.first.B>>8)
	lastR8, lastG8, lastB8 := uint8(st.last.R>>8), uint8(st.last.G>>8), uint8(st.last.B>>8)
	s0Off := stops[0].offset
	sLastOff := stops[nStops-1].offset
	seg := 1
	s1, s2 := &stops[0], &stops[1]
	off1, off2, span := s1.offset, s2.offset, s2.offset-s1.offset
	r1, g1, b1 := s1.rf, s1.gf, s1.bf
	r2, g2, b2 := s2.rf, s2.gf, s2.bf

	if st.spread == RepeatSpread {
		for i, ma := range mask {
			if ma == 0 {
				continue
			}
			fx := float64(x0+i) + 0.5
			px := (float64(fx*aA) + fyC) + aE
			py := (float64(fx*aB) + fyD) + aF
			dx, dy := px/r-fxp, py/r-fyp
			gd := float64(gx*dx) + float64(gy*dy)
			dd := float64(dx*dx) + float64(dy*dy)
			t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
			var r8, g8, b8 uint8
			if dd < float64(epsilonF*t)*t {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				t -= math.Floor(t)
				if !(t > s0Off) {
					r8, g8, b8 = firstR8, firstG8, firstB8
				} else if t > sLastOff {
					r8, g8, b8 = lastR8, lastG8, lastB8
				} else {
					if !(t > off1) || t > off2 {
						seg = findGradStop(stops, seg, t)
						s1, s2 = &stops[seg-1], &stops[seg]
						off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
						r1, g1, b1 = s1.rf, s1.gf, s1.bf
						r2, g2, b2 = s2.rf, s2.gf, s2.bf
					}
					tp := (t - off1) / span
					om := 1 - tp
					r8 = uint8((float64(r1*om) + float64(r2*tp)) / 256)
					g8 = uint8((float64(g1*om) + float64(g2*tp)) / 256)
					b8 = uint8((float64(b1*om) + float64(b2*tp)) / 256)
				}
			}
			q := pix[4*i : 4*i+4 : 4*i+4]
			if ma == 0xffff {
				binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
			} else {
				blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
			}
		}
		return
	}

	// ReflectSpread
	for i, ma := range mask {
		if ma == 0 {
			continue
		}
		fx := float64(x0+i) + 0.5
		px := (float64(fx*aA) + fyC) + aE
		py := (float64(fx*aB) + fyD) + aF
		dx, dy := px/r-fxp, py/r-fyp
		gd := float64(gx*dx) + float64(gy*dy)
		dd := float64(dx*dx) + float64(dy*dy)
		t := (gd + math.Sqrt(float64(gd*gd)+float64(dd*den))) / den
		var r8, g8, b8 uint8
		if dd < float64(epsilonF*t)*t {
			r8, g8, b8 = lastR8, lastG8, lastB8
		} else {
			if t -= float64(2 * math.Floor(t/2)); t > 1 {
				t = 2 - t
			}
			if !(t > s0Off) {
				r8, g8, b8 = firstR8, firstG8, firstB8
			} else if t > sLastOff {
				r8, g8, b8 = lastR8, lastG8, lastB8
			} else {
				if !(t > off1) || t > off2 {
					seg = findGradStop(stops, seg, t)
					s1, s2 = &stops[seg-1], &stops[seg]
					off1, off2, span = s1.offset, s2.offset, s2.offset-s1.offset
					r1, g1, b1 = s1.rf, s1.gf, s1.bf
					r2, g2, b2 = s2.rf, s2.gf, s2.bf
				}
				tp := (t - off1) / span
				om := 1 - tp
				r8 = uint8((float64(r1*om) + float64(r2*tp)) / 256)
				g8 = uint8((float64(g1*om) + float64(g2*tp)) / 256)
				b8 = uint8((float64(b1*om) + float64(b2*tp)) / 256)
			}
		}
		q := pix[4*i : 4*i+4 : 4*i+4]
		if ma == 0xffff {
			binary.LittleEndian.PutUint32(q, uint32(r8)|uint32(g8)<<8|uint32(b8)<<16|0xff000000)
		} else {
			blendGradOpaquePartial(q, uint32(ma), r8, g8, b8)
		}
	}
}
