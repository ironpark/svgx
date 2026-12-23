// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	imagedraw "image/draw"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/math/f64"

	"github.com/ironpark/svgx"
)

const animatedFillSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8">
<rect id="r" width="8" height="8" fill="#f00"><set attributeName="fill" to="#00f" begin="0s"/></rect>
</svg>`

func mustParse(t *testing.T, src string) *svgx.Document {
	t.Helper()
	d, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return d
}

func drawNew(t *testing.T, d *svgx.Document, opts *svgx.DrawOptions) *image.RGBA {
	t.Helper()
	dst := image.NewRGBA(image.Rect(0, 0, 8, 8))
	if err := d.Draw(dst, svgx.Matrix{}, opts); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	return dst
}

// A nil *DrawOptions is the zero value: time zero, animations applied.
func TestDrawNilOptionsIsZeroValue(t *testing.T) {
	d := mustParse(t, animatedFillSVG)
	blue := color.RGBA{B: 0xff, A: 0xff}
	red := color.RGBA{R: 0xff, A: 0xff}

	if got := drawNew(t, d, nil).RGBAAt(4, 4); got != blue {
		t.Errorf("Draw(nil) = %v, want %v", got, blue)
	}
	if got := drawNew(t, d, &svgx.DrawOptions{}).RGBAAt(4, 4); got != blue {
		t.Errorf("Draw(&DrawOptions{}) = %v, want %v", got, blue)
	}
	if got := drawNew(t, d, &svgx.DrawOptions{Static: true}).RGBAAt(4, 4); got != red {
		t.Errorf("Draw(Static) = %v, want %v", got, red)
	}

	r := d.NewRenderer()
	defer r.Release()
	dst := image.NewRGBA(image.Rect(0, 0, 8, 8))
	if err := r.Draw(dst, svgx.Matrix{}, nil); err != nil {
		t.Fatal(err)
	}
	if got := dst.RGBAAt(4, 4); got != blue {
		t.Errorf("Renderer.Draw(nil) = %v, want %v", got, blue)
	}
}

// Static turns animation off without turning overrides off.
func TestDrawStaticWithOverrides(t *testing.T) {
	d := mustParse(t, animatedFillSVG)
	green := color.RGBA{G: 0xff, A: 0xff}
	opts := &svgx.DrawOptions{
		Static: true,
		Overrides: svgx.Overrides{
			"r": svgx.NodeOverride{}.Fill(svgx.ColorPaint(green)),
		},
	}
	if got := drawNew(t, d, opts).RGBAAt(4, 4); got != green {
		t.Errorf("Draw(Static, Fill override) = %v, want %v", got, green)
	}
}

// Any draw.Image is drawn as a *image.RGBA is.
func TestDrawGenericImage(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16">
<defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/><stop offset="1" stop-color="#00f"/></linearGradient></defs>
<circle cx="8" cy="8" r="6" fill="url(#g)" stroke="#080" stroke-width="1.5"/>
</svg>`
	d := mustParse(t, src)
	b := image.Rect(3, 5, 19, 21) // a non-zero origin

	want := image.NewRGBA(b)
	imagedraw.Draw(want, b, image.White, image.Point{}, imagedraw.Src)
	if err := d.Draw(want, svgx.Matrix{}, nil); err != nil {
		t.Fatal(err)
	}

	got := image.NewNRGBA(b)
	imagedraw.Draw(got, b, image.White, image.Point{}, imagedraw.Src)
	if err := d.Draw(got, svgx.Matrix{}, nil); err != nil {
		t.Fatal(err)
	}
	r := d.NewRenderer()
	defer r.Release()
	got2 := image.NewNRGBA(b)
	imagedraw.Draw(got2, b, image.White, image.Point{}, imagedraw.Src)
	if err := r.Draw(got2, svgx.Matrix{}, nil); err != nil {
		t.Fatal(err)
	}

	painted := false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			w := want.RGBAAt(x, y)
			if g := color.RGBAModel.Convert(got.At(x, y)); g != w {
				t.Fatalf("Document.Draw at (%d,%d): NRGBA %v, RGBA %v", x, y, g, w)
			}
			if g := color.RGBAModel.Convert(got2.At(x, y)); g != w {
				t.Fatalf("Renderer.Draw at (%d,%d): NRGBA %v, RGBA %v", x, y, g, w)
			}
			painted = painted || w != (color.RGBA{0xff, 0xff, 0xff, 0xff})
		}
	}
	if !painted {
		t.Fatal("nothing was drawn")
	}

	if err := d.Draw(nil, svgx.Matrix{}, nil); err != nil {
		t.Errorf("Draw(nil dst) = %v", err)
	}
	if err := d.Draw((*image.RGBA)(nil), svgx.Matrix{}, nil); err != nil {
		t.Errorf("Draw(nil *image.RGBA) = %v", err)
	}
}

func TestParseWithOptionsLimits(t *testing.T) {
	const nested = `<svg xmlns="http://www.w3.org/2000/svg"><g><g><g><rect width="1" height="1"/></g></g></g></svg>`
	if _, err := svgx.Parse(strings.NewReader(nested)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := svgx.ParseWithOptions(strings.NewReader(nested), nil); err != nil {
		t.Fatalf("ParseWithOptions(nil): %v", err)
	}
	_, err := svgx.ParseWithOptions(strings.NewReader(nested), &svgx.ParseOptions{MaxNestingDepth: 3})
	if !errors.Is(err, svgx.ErrNestingDepth) {
		t.Errorf("MaxNestingDepth 3: got %v, want ErrNestingDepth", err)
	}
	if _, err := svgx.ParseWithOptions(strings.NewReader(nested), &svgx.ParseOptions{MaxNestingDepth: 5}); err != nil {
		t.Errorf("MaxNestingDepth 5: %v", err)
	}

	var uses strings.Builder
	uses.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"><defs><rect id="a" width="1" height="1"/></defs>`)
	for range 20 {
		uses.WriteString(`<use href="#a"/>`)
	}
	uses.WriteString(`</svg>`)
	if _, err := svgx.Parse(strings.NewReader(uses.String())); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	_, err = svgx.ParseWithOptions(strings.NewReader(uses.String()), &svgx.ParseOptions{MaxExpandedElements: 10})
	if !errors.Is(err, svgx.ErrExpansionLimit) {
		t.Errorf("MaxExpandedElements 10: got %v, want ErrExpansionLimit", err)
	}
}

func TestNodesIterator(t *testing.T) {
	d := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 4">
<g id="a"><rect id="b" width="1" height="1"/></g><circle id="c" r="1"/></svg>`)
	var ids []string
	for n := range d.Nodes() {
		if !n.Valid() {
			t.Fatal("Nodes yielded an invalid Node")
		}
		ids = append(ids, n.ID())
	}
	if want := d.NodeIDs(); !slices.Equal(ids, want) {
		t.Errorf("Nodes IDs = %v, want %v", ids, want)
	}
	if len(ids) != 3 {
		t.Errorf("len = %d, want 3", len(ids))
	}
	for range d.Nodes() {
		break // stopping early must not panic
	}
	var empty svgx.Document
	for range empty.Nodes() {
		t.Fatal("the zero Document has no nodes")
	}
	if (svgx.Node{}).Valid() {
		t.Error("the zero Node is valid")
	}
}

func TestFitMatrix(t *testing.T) {
	d := mustParse(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 20 40 20"><rect width="1" height="1"/></svg>`)
	if vb := d.ViewBox(); vb != (svgx.Rect{X: 10, Y: 20, W: 40, H: 20}) {
		t.Fatalf("ViewBox = %+v", vb)
	}
	m := d.FitMatrix(100, 100) // scale 2.5, 50px tall, centered vertically
	for _, tc := range []struct{ x, y, wx, wy float64 }{
		{10, 20, 0, 25},
		{50, 40, 100, 75},
		{30, 30, 50, 50},
	} {
		if x, y := m.Apply(tc.x, tc.y); x != tc.wx || y != tc.wy {
			t.Errorf("Apply(%v, %v) = (%v, %v), want (%v, %v)", tc.x, tc.y, x, y, tc.wx, tc.wy)
		}
	}
	if m := d.FitMatrix(0, 100); m != (svgx.Matrix{}) {
		t.Errorf("FitMatrix(0, 100) = %v, want identity", m)
	}
	var empty svgx.Document
	if m := empty.FitMatrix(10, 10); m != (svgx.Matrix{}) {
		t.Errorf("zero Document FitMatrix = %v, want identity", m)
	}
}

func TestMatrixAff3(t *testing.T) {
	a := f64.Aff3{2, 3, 5, 7, 11, 13}
	m := svgx.MatrixFromAff3(a)
	if got := m.Aff3(); got != a {
		t.Errorf("round trip = %v, want %v", got, a)
	}
	x, y := m.Apply(1, 1)
	if x != 2+3+5 || y != 7+11+13 {
		t.Errorf("Apply(1, 1) = (%v, %v)", x, y)
	}
	if got := (svgx.Matrix{}).Aff3(); got != (f64.Aff3{1, 0, 0, 0, 1, 0}) {
		t.Errorf("identity Aff3 = %v", got)
	}
}

func TestAppendBinary(t *testing.T) {
	d := mustParse(t, animatedFillSVG)
	want, err := d.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte("prefix")
	got, err := d.AppendBinary(slices.Clone(prefix))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, prefix) || !bytes.Equal(got[len(prefix):], want) {
		t.Error("AppendBinary did not append MarshalBinary's bytes after the prefix")
	}

	// A failed UnmarshalBinary leaves the document as it was.
	before := drawNew(t, d, nil)
	if err := d.UnmarshalBinary([]byte{0xff, 0x00}); err == nil {
		t.Fatal("UnmarshalBinary accepted garbage")
	}
	if after := drawNew(t, d, nil); !bytes.Equal(before.Pix, after.Pix) {
		t.Error("a failed UnmarshalBinary changed the document")
	}
	if err := d.UnmarshalBinary(want); err != nil {
		t.Fatal(err)
	}
	if after := drawNew(t, d, nil); !bytes.Equal(before.Pix, after.Pix) {
		t.Error("the document read back draws differently")
	}
	if n, ok := d.Node("r"); !ok || n.ID() != "r" {
		t.Error("Node(\"r\") not found after UnmarshalBinary")
	}
}

// Parse checks style values wherever they are, drawn or not.
func TestParseChecksStyleEverywhere(t *testing.T) {
	wrap := func(body string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8">` + body + `</svg>`
	}
	for _, tc := range []struct {
		name, body string
		wantErr    bool
	}{
		{"drawn", `<rect width="8" height="8" fill="notacolor"/>`, true},
		{"unused in defs", `<defs><rect id="a" width="8" height="8" fill="notacolor"/></defs>`, true},
		{"unused clip content", `<defs><clipPath id="c"><rect width="8" height="8" opacity="abc"/></clipPath></defs>`, true},
		{"unused marker content", `<defs><marker id="m"><path d="M0 0h1" stroke-width="wide"/></marker></defs>`, true},
		{"inline style in defs", `<defs><g id="a" style="transform: bogus(1)"/></defs>`, true},
		{"missing paint server", `<rect width="8" height="8" fill="url(#none)"/>`, true},
		{"missing paint server in defs", `<defs><rect id="a" width="8" height="8" stroke="url(#none)"/></defs>`, true},
		{"paint server defined later", `<rect width="8" height="8" fill="url(#g)"/><defs><linearGradient id="g"><stop offset="0" stop-color="#00f"/></linearGradient></defs>`, false},
		{"paint server later in defs", `<defs><rect id="a" width="8" height="8" fill="url(#g)"/><linearGradient id="g"><stop offset="0" stop-color="#00f"/></linearGradient></defs><use href="#a"/>`, false},
		{"unknown element in defs", `<defs><filter id="f"><feGaussianBlur stdDeviation="2" flood-opacity="abc"/></filter></defs><rect width="8" height="8"/>`, false},
		{"unknown element drawn", `<foreignObject width="8" height="8"/>`, true},
		{"filter where it is drawn", `<filter id="f"/>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := svgx.Parse(strings.NewReader(wrap(tc.body)))
			if (err != nil) != tc.wantErr {
				t.Fatalf("Parse error = %v, want error: %t", err, tc.wantErr)
			}
			if err != nil || !strings.Contains(tc.name, "paint server") {
				return
			}
			blue := color.RGBA{B: 0xff, A: 0xff}
			if got := drawNew(t, d, nil).RGBAAt(4, 4); got != blue {
				t.Errorf("pixel = %v, want %v: the gradient was not found", got, blue)
			}
		})
	}
}
