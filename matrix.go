// Copyright 2014 Hajime Hoshi
// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"fmt"

	"golang.org/x/image/math/f64"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/trig"
)

// Matrix represents a 2D affine transformation matrix:
//
//	[ a  b  tx ]
//	[ c  d  ty ]
//	[ 0  0   1 ]
//
// The zero value of Matrix is the identity transform.
//
// Its methods round as amd64 and wasm do on every architecture: each product
// that is added is converted to float64, keeping the compiler from fusing it
// with the addition on arm64, and Rotate and Skew use internal/trig rather
// than math.
type Matrix struct {
	a_1 float64 // a - 1, so the zero value is identity
	b   float64
	c   float64
	d_1 float64 // d - 1, so the zero value is identity
	tx  float64
	ty  float64
}

// NewMatrix returns a Matrix with row 0 = [a, b, tx] and row 1 = [c, d, ty].
func NewMatrix(a, b, c, d, tx, ty float64) Matrix {
	return Matrix{
		a_1: a - 1,
		b:   b,
		c:   c,
		d_1: d - 1,
		tx:  tx,
		ty:  ty,
	}
}

// MatrixFromAff3 returns the Matrix holding the same transform as a, whose
// elements are in row-major order as golang.org/x/image/math/f64 defines.
func MatrixFromAff3(a f64.Aff3) Matrix {
	return NewMatrix(a[0], a[1], a[3], a[4], a[2], a[5])
}

// Aff3 returns m as an f64.Aff3, for use with golang.org/x/image/draw and
// other packages that take affine transforms in that form.
func (m Matrix) Aff3() f64.Aff3 {
	return f64.Aff3{m.a_1 + 1, m.b, m.tx, m.c, m.d_1 + 1, m.ty}
}

// String returns a string representation of m.
func (m Matrix) String() string {
	return fmt.Sprintf("[[%f, %f, %f], [%f, %f, %f]]", m.a_1+1, m.b, m.tx, m.c, m.d_1+1, m.ty)
}

// Reset resets m to the identity matrix.
func (m *Matrix) Reset() {
	*m = Matrix{}
}

// Apply transforms point (x, y) by m (calculates m * [x, y, 1]^T).
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return float64((m.a_1+1)*x) + float64(m.b*y) + m.tx,
		float64(m.c*x) + float64((m.d_1+1)*y) + m.ty
}

// Element returns the matrix element at row i (0..1), column j (0..2).
func (m Matrix) Element(i, j int) float64 {
	switch {
	case i == 0 && j == 0:
		return m.a_1 + 1
	case i == 0 && j == 1:
		return m.b
	case i == 0 && j == 2:
		return m.tx
	case i == 1 && j == 0:
		return m.c
	case i == 1 && j == 1:
		return m.d_1 + 1
	case i == 1 && j == 2:
		return m.ty
	default:
		panic("svgx: matrix index out of range")
	}
}

// SetElement sets the matrix element at row i (0..1), column j (0..2).
func (m *Matrix) SetElement(i, j int, element float64) {
	switch {
	case i == 0 && j == 0:
		m.a_1 = element - 1
	case i == 0 && j == 1:
		m.b = element
	case i == 0 && j == 2:
		m.tx = element
	case i == 1 && j == 0:
		m.c = element
	case i == 1 && j == 1:
		m.d_1 = element - 1
	case i == 1 && j == 2:
		m.ty = element
	default:
		panic("svgx: matrix index out of range")
	}
}

// Concat left-multiplies m by other (m = other * m).
func (m *Matrix) Concat(other Matrix) {
	a := float64((other.a_1+1)*(m.a_1+1)) + float64(other.b*m.c)
	b := float64((other.a_1+1)*m.b) + float64(other.b*(m.d_1+1))
	tx := float64((other.a_1+1)*m.tx) + float64(other.b*m.ty) + other.tx
	c := float64(other.c*(m.a_1+1)) + float64((other.d_1+1)*m.c)
	d := float64(other.c*m.b) + float64((other.d_1+1)*(m.d_1+1))
	ty := float64(other.c*m.tx) + float64((other.d_1+1)*m.ty) + other.ty

	m.a_1 = a - 1
	m.b = b
	m.c = c
	m.d_1 = d - 1
	m.tx = tx
	m.ty = ty
}

// Scale scales m by (x, y).
func (m *Matrix) Scale(x, y float64) {
	// Converted so that a-1 and d-1 are not fused; assigned in place so Scale is inlined.
	m.a_1 = float64((m.a_1+1)*x) - 1
	m.b *= x
	m.tx *= x
	m.c *= y
	m.d_1 = float64((m.d_1+1)*y) - 1
	m.ty *= y
}

// Translate translates m by (tx, ty).
func (m *Matrix) Translate(tx, ty float64) {
	m.tx += tx
	m.ty += ty
}

// Rotate rotates m clockwise by theta radians.
func (m *Matrix) Rotate(theta float64) {
	if theta == 0 {
		return
	}

	sin, cos := trig.Sincos(theta)

	a := float64(cos*(m.a_1+1)) - float64(sin*m.c)
	b := float64(cos*m.b) - float64(sin*(m.d_1+1))
	tx := float64(cos*m.tx) - float64(sin*m.ty)
	c := float64(sin*(m.a_1+1)) + float64(cos*m.c)
	d := float64(sin*m.b) + float64(cos*(m.d_1+1))
	ty := float64(sin*m.tx) + float64(cos*m.ty)

	m.a_1 = a - 1
	m.b = b
	m.c = c
	m.d_1 = d - 1
	m.tx = tx
	m.ty = ty
}

// Skew skews m by (skewX, skewY) in radians.
func (m *Matrix) Skew(skewX, skewY float64) {
	sx := trig.Tan(skewX)
	sy := trig.Tan(skewY)

	a := (m.a_1 + 1) + float64(m.c*sx)
	b := m.b + float64((m.d_1+1)*sx)
	c := float64((m.a_1+1)*sy) + m.c
	d := float64(m.b*sy) + (m.d_1 + 1)
	tx := m.tx + float64(m.ty*sx)
	ty := m.ty + float64(m.tx*sy)

	m.a_1 = a - 1
	m.b = b
	m.c = c
	m.d_1 = d - 1
	m.tx = tx
	m.ty = ty
}

func (m Matrix) det2x2() float64 {
	return float64((m.a_1+1)*(m.d_1+1)) - float64(m.b*m.c)
}

// IsInvertible reports whether m is invertible.
func (m Matrix) IsInvertible() bool {
	return m.det2x2() != 0
}

// Invert inverts m in place. It panics if m is not invertible.
func (m *Matrix) Invert() {
	det := m.det2x2()
	if det == 0 {
		panic("svgx: matrix is not invertible")
	}

	a := (m.d_1 + 1) / det
	b := -m.b / det
	c := -m.c / det
	d := (m.a_1 + 1) / det
	tx := (float64(-(m.d_1+1)*m.tx) + float64(m.b*m.ty)) / det
	ty := (float64(m.c*m.tx) + float64(-(m.a_1+1)*m.ty)) / det

	m.a_1 = a - 1
	m.b = b
	m.c = c
	m.d_1 = d - 1
	m.tx = tx
	m.ty = ty
}

func (m Matrix) toRasterx() rasterx.Matrix2D {
	return rasterx.Matrix2D{
		A: m.a_1 + 1, C: m.b, E: m.tx,
		B: m.c, D: m.d_1 + 1, F: m.ty,
	}
}
