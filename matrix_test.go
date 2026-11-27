// Copyright 2014 Hajime Hoshi
// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"testing"

	"github.com/ironpark/svgx"
	"github.com/ironpark/svgx/internal/trig"
)

func TestMatrixInit(t *testing.T) {
	var m svgx.Matrix
	for i := range 2 {
		for j := range 3 {
			got := m.Element(i, j)
			var want float64
			if i == j {
				want = 1
			}
			if want != got {
				t.Errorf("m.Element(%d, %d) = %f, want %f", i, j, got, want)
			}
		}
	}
}

func TestMatrixAssign(t *testing.T) {
	var m svgx.Matrix
	m.SetElement(0, 0, 1)
	m2 := m
	m.SetElement(0, 0, 0)
	got := m2.Element(0, 0)
	want := 1.0
	if want != got {
		t.Errorf("m2.Element(%d, %d) = %f, want %f", 0, 0, got, want)
	}
}

func TestMatrixConcat(t *testing.T) {
	var matrix1 svgx.Matrix
	matrix1.Scale(2, 2)
	var matrix2 svgx.Matrix
	matrix2.Translate(1, 1)

	matrix3 := matrix1
	matrix3.Concat(matrix2)
	expected := [][]float64{
		{2, 0, 1},
		{0, 2, 1},
	}
	for i := range 2 {
		for j := range 3 {
			got := matrix3.Element(i, j)
			want := expected[i][j]
			if want != got {
				t.Errorf("matrix3.Element(%d, %d) = %f, want %f", i, j, got, want)
			}
		}
	}

	matrix4 := matrix2
	matrix4.Concat(matrix1)
	expected = [][]float64{
		{2, 0, 2},
		{0, 2, 2},
	}
	for i := range 2 {
		for j := range 3 {
			got := matrix4.Element(i, j)
			want := expected[i][j]
			if want != got {
				t.Errorf("matrix4.Element(%d, %d) = %f, want %f", i, j, got, want)
			}
		}
	}
}

func TestMatrixConcatSelf(t *testing.T) {
	m := svgx.NewMatrix(1, 2, 4, 5, 3, 6)
	m.Concat(m)
	expected := [][]float64{
		{9, 12, 18},
		{24, 33, 48},
	}
	for i := range 2 {
		for j := range 3 {
			got := m.Element(i, j)
			want := expected[i][j]
			if want != got {
				t.Errorf("m.Element(%d, %d) = %f, want %f", i, j, got, want)
			}
		}
	}
}

func matrixToString(m svgx.Matrix) string {
	return fmt.Sprintf("{a: %f, b: %f, c: %f, d: %f, tx: %f, ty: %f}",
		m.Element(0, 0), m.Element(0, 1), m.Element(1, 0),
		m.Element(1, 1), m.Element(0, 2), m.Element(1, 2))
}

func TestMatrixApply(t *testing.T) {
	var trans svgx.Matrix
	trans.Translate(1, 2)

	var scale svgx.Matrix
	scale.Scale(1.5, 2.5)

	var cpx svgx.Matrix
	cpx.Rotate(math.Pi)
	cpx.Scale(1.5, 2.5)
	cpx.Translate(-2, -3)

	cases := []struct {
		Matrix svgx.Matrix
		InX    float64
		InY    float64
		OutX   float64
		OutY   float64
	}{
		{Matrix: svgx.Matrix{}, InX: 3.14159, InY: 2.81828, OutX: 3.14159, OutY: 2.81828},
		{Matrix: trans, InX: 3.14159, InY: 2.81828, OutX: 4.14159, OutY: 4.81828},
		{Matrix: scale, InX: 3.14159, InY: 2.81828, OutX: 4.71239, OutY: 7.04570},
		{Matrix: cpx, InX: 3.14159, InY: 2.81828, OutX: -6.71239, OutY: -10.04570},
	}

	const delta = 0.00001
	for _, c := range cases {
		rx, ry := c.Matrix.Apply(c.InX, c.InY)
		if math.Abs(rx-c.OutX) > delta || math.Abs(ry-c.OutY) > delta {
			t.Errorf("%s.Apply(%f, %f) = (%f, %f), want (%f, %f)", matrixToString(c.Matrix), c.InX, c.InY, rx, ry, c.OutX, c.OutY)
		}
	}
}

func TestMatrixIsInvertible(t *testing.T) {
	var zero svgx.Matrix
	zero.Scale(0, 0)

	var trans svgx.Matrix
	trans.Translate(1, 2)

	var scale svgx.Matrix
	scale.Scale(1.5, 2.5)

	var cpx svgx.Matrix
	cpx.Rotate(math.Pi)
	cpx.Scale(1.5, 2.5)
	cpx.Translate(-2, -3)

	var cpx2 svgx.Matrix
	cpx2.Scale(2, 3)
	cpx2.Rotate(0.234)
	cpx2.Translate(100, 100)

	var skew svgx.Matrix
	skew.Skew(1, 1)

	cases := []struct {
		Matrix     svgx.Matrix
		Invertible bool
	}{
		{Matrix: zero, Invertible: false},
		{Matrix: svgx.Matrix{}, Invertible: true},
		{Matrix: trans, Invertible: true},
		{Matrix: scale, Invertible: true},
		{Matrix: cpx, Invertible: true},
		{Matrix: cpx2, Invertible: true},
		{Matrix: skew, Invertible: true},
	}

	pts := []struct{ X, Y float64 }{
		{0, 0},
		{1, 1},
		{3.14159, 2.81828},
		{-1000, 1000},
	}

	const delta = 0.001
	for _, c := range cases {
		if c.Matrix.IsInvertible() != c.Invertible {
			t.Errorf("%s.IsInvertible(): got: %t, want: %t", matrixToString(c.Matrix), c.Matrix.IsInvertible(), c.Invertible)
		}
		if !c.Matrix.IsInvertible() {
			continue
		}
		inv := c.Matrix
		inv.Invert()
		for _, p := range pts {
			gotX, gotY := inv.Apply(c.Matrix.Apply(p.X, p.Y))
			if math.Abs(gotX-p.X) > delta || math.Abs(gotY-p.Y) > delta {
				t.Errorf("%s.Apply(%s.Apply(%f, %f)): got: (%f, %f), want: (%f, %f)", matrixToString(inv), matrixToString(c.Matrix), p.X, p.Y, gotX, gotY, p.X, p.Y)
			}
		}
	}
}

func TestMatrixSkew(t *testing.T) {
	testSkew := func(skewX, skewY float64, input, expected svgx.Matrix) {
		input.Skew(skewX, skewY)
		for i := range 2 {
			for j := range 3 {
				if got, want := input.Element(i, j), expected.Element(i, j); want != got {
					t.Errorf("Skew(%f, %f): got %s, want: %s", skewX, skewY, input.String(), expected.String())
					return
				}
			}
		}
	}
	testSkew(0.25, 0, svgx.Matrix{}, svgx.NewMatrix(1, math.Tan(0.25), math.Tan(0), 1, 0, 0))
	testSkew(0, 0.5, svgx.Matrix{}, svgx.NewMatrix(1, math.Tan(0), math.Tan(0.5), 1, 0, 0))
	testSkew(0.3, 0.8, svgx.Matrix{}, svgx.NewMatrix(1, math.Tan(0.3), math.Tan(0.8), 1, 0, 0))
	testSkew(0.4, -1.8, svgx.NewMatrix(1, 2, 3, 1, 0, 0),
		svgx.NewMatrix(1+3*math.Tan(0.4), 2+math.Tan(0.4), 3+math.Tan(-1.8), 1+2*math.Tan(-1.8), 0, 0))
	testSkew(-1.5, 1.5, svgx.NewMatrix(1, 0, 0, 1, 5, 6),
		svgx.NewMatrix(1, math.Tan(-1.5), math.Tan(1.5), 1, 5+math.Tan(-1.5)*6, 6+5*math.Tan(1.5)))
}

func TestMatrixEquals(t *testing.T) {
	tests := []struct {
		a, b svgx.Matrix
		want bool
	}{
		{svgx.Matrix{}, svgx.Matrix{}, true},
		{svgx.NewMatrix(3, 1, 4, 1, 5, 9), svgx.NewMatrix(3, 1, 4, 1, 5, 9), true},
		{svgx.NewMatrix(3, 1, 4, 1, 5, 9), svgx.NewMatrix(3, 1, 4, 1, 5, 10), false},
	}
	for _, test := range tests {
		if got := test.a == test.b; got != test.want {
			t.Errorf("%#v == %#v: got %t, want: %t", test.a, test.b, got, test.want)
		}
	}
}

type refM struct{ a1, b, c, d1, tx, ty float64 }

func mul(x, y float64) float64 {
	z, _ := new(big.Float).Mul(big.NewFloat(x), big.NewFloat(y)).Float64()
	return z
}

func newRefM(a, b, c, d, tx, ty float64) refM { return refM{a - 1, b, c, d - 1, tx, ty} }

func (m refM) elements() [2][3]float64 {
	return [2][3]float64{{m.a1 + 1, m.b, m.tx}, {m.c, m.d1 + 1, m.ty}}
}

func (m refM) apply(x, y float64) (float64, float64) {
	return mul(m.a1+1, x) + mul(m.b, y) + m.tx, mul(m.c, x) + mul(m.d1+1, y) + m.ty
}

func (m refM) concat(o refM) refM {
	return refM{
		a1: mul(o.a1+1, m.a1+1) + mul(o.b, m.c) - 1,
		b:  mul(o.a1+1, m.b) + mul(o.b, m.d1+1),
		tx: mul(o.a1+1, m.tx) + mul(o.b, m.ty) + o.tx,
		c:  mul(o.c, m.a1+1) + mul(o.d1+1, m.c),
		d1: mul(o.c, m.b) + mul(o.d1+1, m.d1+1) - 1,
		ty: mul(o.c, m.tx) + mul(o.d1+1, m.ty) + o.ty,
	}
}

func (m refM) scale(x, y float64) refM {
	return refM{mul(m.a1+1, x) - 1, mul(m.b, x), mul(m.c, y), mul(m.d1+1, y) - 1, mul(m.tx, x), mul(m.ty, y)}
}

func (m refM) rotate(theta float64) refM {
	sin, cos := trig.Sin(theta), trig.Cos(theta)
	return refM{
		a1: mul(cos, m.a1+1) - mul(sin, m.c) - 1,
		b:  mul(cos, m.b) - mul(sin, m.d1+1),
		tx: mul(cos, m.tx) - mul(sin, m.ty),
		c:  mul(sin, m.a1+1) + mul(cos, m.c),
		d1: mul(sin, m.b) + mul(cos, m.d1+1) - 1,
		ty: mul(sin, m.tx) + mul(cos, m.ty),
	}
}

func (m refM) skew(skewX, skewY float64) refM {
	sx, sy := trig.Tan(skewX), trig.Tan(skewY)
	return refM{
		a1: (m.a1 + 1) + mul(m.c, sx) - 1,
		b:  m.b + mul(m.d1+1, sx),
		c:  mul(m.a1+1, sy) + m.c,
		d1: mul(m.b, sy) + (m.d1 + 1) - 1,
		tx: m.tx + mul(m.ty, sx),
		ty: m.ty + mul(m.tx, sy),
	}
}

func (m refM) invert() refM {
	det := mul(m.a1+1, m.d1+1) - mul(m.b, m.c)
	return refM{
		a1: (m.d1+1)/det - 1,
		b:  -m.b / det,
		c:  -m.c / det,
		d1: (m.a1+1)/det - 1,
		tx: (mul(-(m.d1+1), m.tx) + mul(m.b, m.ty)) / det,
		ty: (mul(m.c, m.tx) + mul(-(m.a1+1), m.ty)) / det,
	}
}

func TestMatrixIsTheSameEverywhere(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	v := func() float64 { return (r.Float64() - 0.5) * math.Pow(10, float64(r.Intn(5)-2)) }
	check := func(op string, got svgx.Matrix, want refM) {
		t.Helper()
		w := want.elements()
		for i := range 2 {
			for j := range 3 {
				if g := got.Element(i, j); math.Float64bits(g) != math.Float64bits(w[i][j]) {
					t.Fatalf("%s: element (%d, %d) is %v; want %v", op, i, j, g, w[i][j])
				}
			}
		}
	}
	for range 10000 {
		e := [12]float64{}
		for i := range e {
			e[i] = v()
		}
		m, o := newRefM(e[0], e[1], e[2], e[3], e[4], e[5]), newRefM(e[6], e[7], e[8], e[9], e[10], e[11])
		gm, gom := svgx.NewMatrix(e[0], e[1], e[2], e[3], e[4], e[5]), svgx.NewMatrix(e[6], e[7], e[8], e[9], e[10], e[11])
		x, y := v(), v()

		g := gm
		gx, gy := g.Apply(x, y)
		if wx, wy := m.apply(x, y); gx != wx || gy != wy {
			t.Fatalf("Apply(%v, %v): (%v, %v); want (%v, %v)", x, y, gx, gy, wx, wy)
		}

		g = gm
		g.Concat(gom)
		check("Concat", g, m.concat(o))

		g = gm
		g.Scale(x, y)
		check("Scale", g, m.scale(x, y))

		g = gm
		g.Rotate(x)
		check("Rotate", g, m.rotate(x))

		g = gm
		g.Skew(x, y)
		check("Skew", g, m.skew(x, y))

		g = gm
		g.Invert()
		check("Invert", g, m.invert())
	}
}
