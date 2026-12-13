// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"
)

const motionDoc = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
  <rect x="5" y="5" width="90" height="20" fill="#336"/>
  <g id="arm" transform="translate(50 50)">
    <animateTransform attributeName="transform" type="rotate" additive="sum" values="0;90;0" keyTimes="0;0.5;1" dur="2s" repeatCount="indefinite" calcMode="spline" keySplines="0.4 0 0.6 1;0.4 0 0.6 1"/>
    <rect x="-5" y="-30" width="10" height="30" fill="#c33"/>
    <g id="hand" opacity="0.8">
      <animateTransform attributeName="transform" type="translate" values="0 0;8 -4;0 0" dur="1s" repeatCount="indefinite"/>
      <animate attributeName="opacity" values="1;0.4;1" dur="1s" repeatCount="indefinite"/>
      <circle cx="0" cy="-30" r="6" fill="#3c3"/>
    </g>
    <rect x="-3" y="-36" width="6" height="12" fill="#cc3"/>
  </g>
  <circle cx="80" cy="80" r="12" fill="#39c"/>
</svg>`

func parseMotionDoc(t testing.TB, src string) *Document {
	t.Helper()
	d, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// The layers are the document's picture in paint order: content, the arm,
// the arm's content up to its hand, the hand, the arm's content after the
// hand, over it, and the document's after the arm.
func TestMotionSplitsThePictureInPaintOrder(t *testing.T) {
	d := parseMotionDoc(t, motionDoc)
	m, err := d.Motion(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range m.Layers() {
		if l.Group.Valid() {
			got = append(got, "group "+l.Group.ID())
		} else {
			got = append(got, "content")
		}
	}
	want := "content, group arm, content, group hand, content, content, content"
	if strings.Join(got, ", ") != want {
		t.Fatalf("layers %s, want %s", strings.Join(got, ", "), want)
	}
}

// Drawing each content layer through the transforms and opacities of the
// groups it is in, as a compositor would, makes the picture the document
// draws, at any moment.
func TestMotionLayersComposeToTheDocument(t *testing.T) {
	d := parseMotionDoc(t, motionDoc)
	m, err := d.Motion(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{0, 130 * time.Millisecond, 500 * time.Millisecond, 777 * time.Millisecond, 1500 * time.Millisecond} {
		opts := &DrawOptions{Time: at}
		want := image.NewRGBA(image.Rect(0, 0, 200, 200))
		if err := d.Draw(want, scaleMatrix(2), opts); err != nil {
			t.Fatal(err)
		}
		got := composeMotion(t, m, scaleMatrix(2), opts, 200)
		if diff := maxDiff(got, want); diff > 3 {
			t.Errorf("at %v the layers differ from the document by %d", at, diff)
		}
	}
}

// What only frames can draw becomes a content layer of frames, in a group
// of its own, and the layers still compose to the document.
func TestMotionDrawsInFramesWhatOnlyFramesCan(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		from      time.Duration
		frames    int
	}{
		{"fill", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="4" height="4" fill="red"/><rect x="3" y="3" width="6" height="6" fill="red">
		  <animate attributeName="fill" values="red;blue" dur="1s" repeatCount="indefinite"/></rect><circle cx="7" cy="7" r="2" fill="green"/></svg>`, 0, 1},
		{"fill_ended", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="red">
		  <animate attributeName="fill" values="red;blue" dur="1s" fill="freeze"/></rect>
		  <g id="spin"><animateTransform attributeName="transform" type="rotate" values="0;360" dur="1s" repeatCount="indefinite"/><rect width="2" height="2"/></g></svg>`, 2 * time.Second, 0},
		{"clipped_group", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><clipPath id="c"><rect width="5" height="5"/></clipPath>
		  <g clip-path="url(#c)"><g id="spin" transform="translate(4 4)"><animateTransform attributeName="transform" type="rotate" additive="sum" values="0;360" dur="1s" repeatCount="indefinite"/><rect x="-3" y="-1" width="6" height="2"/></g></g></svg>`, 0, 1},
		{"animated_clip", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><clipPath id="c"><rect width="2" height="10"><animate attributeName="width" values="2;9;2" dur="1s" repeatCount="indefinite"/></rect></clipPath>
		  <rect width="10" height="10" fill="teal" clip-path="url(#c)"/></svg>`, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := parseMotionDoc(t, tc.src)
			m, err := d.Motion(tc.from, nil)
			if err != nil {
				t.Fatal(err)
			}
			frames := 0
			for _, l := range m.Layers() {
				if l.Frames {
					frames++
				}
			}
			if frames != tc.frames {
				t.Fatalf("%d layers of frames in %+v, want %d", frames, m.Layers(), tc.frames)
			}
			first := image.NewRGBA(image.Rect(0, 0, 100, 100))
			if err := d.Draw(first, scaleMatrix(10), &DrawOptions{Time: tc.from}); err != nil {
				t.Fatal(err)
			}
			changes := false
			for _, at := range []time.Duration{tc.from, tc.from + 250*time.Millisecond, tc.from + 600*time.Millisecond} {
				opts := &DrawOptions{Time: at}
				want := image.NewRGBA(image.Rect(0, 0, 100, 100))
				if err := d.Draw(want, scaleMatrix(10), opts); err != nil {
					t.Fatal(err)
				}
				if diff := maxDiff(composeMotion(t, m, scaleMatrix(10), opts, 100), want); diff > 3 {
					t.Errorf("at %v the layers differ from the document by %d", at, diff)
				}
				changes = changes || maxDiff(first, want) > 0
			}
			if !changes {
				t.Fatal("the document does not change: nothing is tested")
			}
		})
	}
}

// Overrides that move an element make a group of it, though nothing
// animates it.
func TestMotionMakesAGroupOfWhatOverridesMove(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><g id="eye"><rect width="2" height="2"/></g></svg>`
	m, err := parseMotionDoc(t, src).Motion(0, Overrides{"eye": NodeOverride{}.Translate(1, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(m.Layers()); n != 4 || m.Layers()[1].Group.ID() != "eye" {
		t.Fatalf("layers %+v", m.Layers())
	}
}

func scaleMatrix(s float64) Matrix { return NewMatrix(s, 0, 0, s, 0, 0) }

// composeMotion draws m's layers into a size by size image as a compositor
// would: each content layer through the transforms of the groups it is in,
// at their opacities, drawn once, as it stands when m starts, unless it is
// one of frames.
func composeMotion(t *testing.T, m *Motion, base Matrix, opts *DrawOptions, size int) *image.RGBA {
	t.Helper()
	states, err := m.At(nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	layers := m.Layers()
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for i, l := range layers {
		if l.Group.Valid() {
			continue
		}
		mat, alpha := base, 1.0
		var chain []Matrix
		for p := l.Parent; p >= 0; p = layers[p].Parent {
			chain = append(chain, states[p].Transform)
			alpha *= states[p].Opacity
		}
		for k := len(chain) - 1; k >= 0; k-- {
			mat = mulMatrix(mat, chain[k])
		}
		layer := image.NewRGBA(out.Bounds())
		drawAt := &DrawOptions{Time: m.From()}
		if l.Frames {
			drawAt = opts
		}
		if err := m.Draw(layer, i, mat, drawAt); err != nil {
			t.Fatal(err)
		}
		over(out, layer, alpha)
	}
	return out
}

// mulMatrix returns a·b: b's space through b into a's, then through a.
func mulMatrix(a, b Matrix) Matrix {
	return matrixFromRasterx(a.toRasterx().Mult(b.toRasterx()))
}

func over(dst, src *image.RGBA, alpha float64) {
	for i := 0; i < len(dst.Pix); i += 4 {
		sa := float64(src.Pix[i+3]) * alpha / 255
		for c := range 4 {
			s := float64(src.Pix[i+c]) * alpha
			dst.Pix[i+c] = uint8(math.Round(s + float64(dst.Pix[i+c])*(1-sa)))
		}
	}
}

func maxDiff(a, b *image.RGBA) int {
	worst := 0
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		worst = max(worst, d, -d)
	}
	return worst
}

// The layers compose to the document at whatever moment, scale and
// placement.
func FuzzMotionLayersComposeToTheDocument(f *testing.F) {
	f.Add(int64(0), 2.0, 0.0, 0.0)
	f.Add(int64(333), 1.5, 7.0, -3.0)
	f.Add(int64(1999), 0.75, -10.0, 20.0)
	d := parseMotionDoc(f, motionDoc)
	m, err := d.Motion(0, nil)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, ms int64, scale, dx, dy float64) {
		if math.IsNaN(scale+dx+dy) || scale < 0.25 || scale > 3 || math.Abs(dx) > 50 || math.Abs(dy) > 50 {
			return
		}
		at := time.Duration(ms%4000) * time.Millisecond
		if at < 0 {
			at = -at
		}
		base := NewMatrix(scale, 0, 0, scale, dx, dy)
		opts := &DrawOptions{Time: at}
		want := image.NewRGBA(image.Rect(0, 0, 200, 200))
		if err := d.Draw(want, base, opts); err != nil {
			t.Fatal(err)
		}
		got := composeMotion(t, m, base, opts, 200)
		if diff := maxDiff(got, want); diff > 3 {
			t.Errorf("at %v, scale %g, offset %g,%g the layers differ from the document by %d", at, scale, dx, dy, diff)
		}
	})
}
