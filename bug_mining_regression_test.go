// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/ironpark/svgx"
)

func TestBugMining_StrokerStateResetDeterminism(t *testing.T) {
	// Rounded rect with rx=1 produces a degenerate segment (a == b) right after Start.
	// Previously Stroker lacked Clear(), so stale trailPoint/leadPoint tangents leaked
	// across draws and documents through painterPool and Renderer.
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
		<defs>
			<linearGradient id="g1" gradientUnits="objectBoundingBox" spreadMethod="pad" x1="0" y1="0" x2="1" y2="1">
				<stop offset="0" stop-color="#ff00aa88"/>
				<stop offset="1" stop-color="#fff"/>
			</linearGradient>
		</defs>
		<rect id="e0" x="0" y="1" width="1" height="1" rx="1" fill="url(#g1)" stroke="currentColor" stroke-width="1" transform="rotate(-30 0 0)"/>
		<g id="e1" opacity="1"><rect x="4" y="4" width="20" height="20" fill="#000"/></g>
	</svg>`
	doc, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	opts := &svgx.DrawOptions{CurrentColor: color.NRGBA{R: 0x20, G: 0x80, B: 0xe0, A: 0xff}}
	m := doc.FitMatrix(64, 64)

	ref := image.NewRGBA(image.Rect(0, 0, 64, 64))
	if err := doc.Draw(ref, m, opts); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		got := image.NewRGBA(image.Rect(0, 0, 64, 64))
		if err := doc.Draw(got, m, opts); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ref.Pix, got.Pix) {
			t.Fatalf("Draw #%d differed from initial Draw: (0,0)=%v want %v", i+1, got.RGBAAt(0, 0), ref.RGBAAt(0, 0))
		}
	}

	// Renderer reuse after drawing another stroked document must match too.
	other, err := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 64 64"><path d="M0 0 L64 48" stroke="black" stroke-width="3"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Draw(image.NewRGBA(image.Rect(0, 0, 64, 64)), other.FitMatrix(64, 64), nil)
	fresh, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	got := image.NewRGBA(image.Rect(0, 0, 64, 64))
	if err := fresh.Draw(got, fresh.FitMatrix(64, 64), opts); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ref.Pix, got.Pix) {
		t.Fatalf("Cross-document pooled painter leak: (0,0)=%v want %v", got.RGBAAt(0, 0), ref.RGBAAt(0, 0))
	}
}

func TestBugMining_MotionDrawPattern(t *testing.T) {
	cases := []struct {
		name string
		svg  string
		px   image.Point
		want color.RGBA
	}{
		{
			name: "root_frames_pattern",
			svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
				<defs>
					<pattern id="p1" width="16" height="16" patternUnits="userSpaceOnUse">
						<rect width="16" height="16" fill="red"/>
						<rect x="4" y="4" width="8" height="8" fill="yellow"/>
					</pattern>
				</defs>
				<rect width="64" height="64" fill="url(#p1)"/>
			</svg>`,
			px:   image.Pt(20, 4),
			want: color.RGBA{255, 255, 0, 255},
		},
		{
			name: "static_layer_pattern",
			svg: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
				<defs>
					<pattern id="p1" width="16" height="16" patternUnits="userSpaceOnUse">
						<rect width="16" height="16" fill="green"/>
					</pattern>
				</defs>
				<rect x="0" y="0" width="32" height="32" fill="url(#p1)"/>
				<g id="mover">
					<rect x="32" y="0" width="16" height="16" fill="blue">
						<animateTransform attributeName="transform" type="translate" from="0 0" to="8 8" dur="1s"/>
					</rect>
				</g>
			</svg>`,
			px:   image.Pt(16, 16),
			want: color.RGBA{0, 128, 0, 255},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := svgx.Parse(strings.NewReader(tc.svg))
			if err != nil {
				t.Fatal(err)
			}
			mot, err := doc.Motion(0, nil)
			if err != nil {
				t.Fatal(err)
			}
			m := doc.FitMatrix(64, 64)
			got := image.NewRGBA(image.Rect(0, 0, 64, 64))
			if err := mot.Draw(got, 0, m, nil); err != nil {
				t.Fatal(err)
			}
			if c := got.RGBAAt(tc.px.X, tc.px.Y); c != tc.want {
				t.Fatalf("Motion.Draw pixel %v = %v, want %v", tc.px, c, tc.want)
			}
		})
	}
}

func TestBugMining_CSSVarStopColorAndCycleFallback(t *testing.T) {
	t.Run("var_in_stop_color", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
			<style>:root{--s:#ff0000;}</style>
			<defs><linearGradient id="g"><stop offset="0" stop-color="var(--s)"/><stop offset="1" stop-color="var(--s)"/></linearGradient></defs>
			<rect width="10" height="10" fill="url(#g)"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		dst := image.NewRGBA(image.Rect(0, 0, 10, 10))
		if err := doc.Draw(dst, doc.FitMatrix(10, 10), nil); err != nil {
			t.Fatal(err)
		}
		want := color.RGBA{255, 0, 0, 255}
		if got := dst.RGBAAt(5, 5); got != want {
			t.Fatalf("pixel (5,5) = %v, want %v", got, want)
		}

		// Binary roundtrip must preserve resolved stop color too.
		data, err := doc.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var restored svgx.Document
		if err := restored.UnmarshalBinary(data); err != nil {
			t.Fatal(err)
		}
		dst2 := image.NewRGBA(image.Rect(0, 0, 10, 10))
		if err := restored.Draw(dst2, restored.FitMatrix(10, 10), nil); err != nil {
			t.Fatal(err)
		}
		if got := dst2.RGBAAt(5, 5); got != want {
			t.Fatalf("restored pixel (5,5) = %v, want %v", got, want)
		}
	})

	t.Run("var_in_stop_color_currentColor", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
			<style>:root{--s:currentColor;}</style>
			<defs><linearGradient id="g"><stop offset="0" stop-color="var(--s)"/><stop offset="1" stop-color="var(--s)"/></linearGradient></defs>
			<rect width="10" height="10" fill="url(#g)"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		cc := color.NRGBA{R: 0x10, G: 0x80, B: 0xf0, A: 0xff}
		dst := image.NewRGBA(image.Rect(0, 0, 10, 10))
		if err := doc.Draw(dst, doc.FitMatrix(10, 10), &svgx.DrawOptions{CurrentColor: cc}); err != nil {
			t.Fatal(err)
		}
		want := color.RGBA{0x10, 0x80, 0xf0, 0xff}
		if got := dst.RGBAAt(5, 5); got != want {
			t.Fatalf("pixel (5,5) = %v, want %v", got, want)
		}
	})

	t.Run("var_cycle_uses_outer_fallback", func(t *testing.T) {
		cases := []struct {
			name string
			svg  string
		}{
			{
				name: "self_cycle",
				svg:  `<svg viewBox="0 0 10 10"><style>:root{--c:var(--c);}</style><rect width="10" height="10" fill="var(--c, red)"/></svg>`,
			},
			{
				name: "mutual_cycle",
				svg:  `<svg viewBox="0 0 10 10"><style>:root{--a:var(--b);--b:var(--a);}</style><rect width="10" height="10" fill="var(--a, red)"/></svg>`,
			},
			{
				name: "nested_fallback_after_cycle",
				svg:  `<svg viewBox="0 0 10 10"><style>:root{--a:var(--b);--b:var(--a);}</style><rect width="10" height="10" fill="var(--a, var(--b, red))"/></svg>`,
			},
		}
		want := color.RGBA{255, 0, 0, 255}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				doc, err := svgx.Parse(strings.NewReader(tc.svg))
				if err != nil {
					t.Fatal(err)
				}
				dst := image.NewRGBA(image.Rect(0, 0, 10, 10))
				if err := doc.Draw(dst, doc.FitMatrix(10, 10), nil); err != nil {
					t.Fatal(err)
				}
				if got := dst.RGBAAt(5, 5); got != want {
					t.Fatalf("pixel (5,5) = %v, want %v", got, want)
				}
			})
		}
	})
}

func TestBugMining_CSSVarExponentialExpansionBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><style>:root{`)
	const levels = 16
	for i := range levels {
		fmt.Fprintf(&b, `--v%d:`, i)
		if i == levels-1 {
			b.WriteString("red")
		} else {
			fmt.Fprintf(&b, `var(--v%d) var(--v%d) var(--v%d) var(--v%d)`, i+1, i+1, i+1, i+1)
		}
		b.WriteByte(';')
	}
	b.WriteString(`}</style><rect width="10" height="10" fill="var(--v0)"/></svg>`)

	start := time.Now()
	_, _ = svgx.Parse(strings.NewReader(b.String()))
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("CSS var exponential expansion took too long: %v", elapsed)
	}
}

func TestBugMining_TrimPeriodicityAndRounding(t *testing.T) {
	cases := []struct {
		name      string
		svg       string
		s, e, off float64
	}{
		{
			name: "closed_rect_rounding",
			svg:  `<svg viewBox="0 0 64 64"><path id="p" d="M10 10 L50 10 L50 50 L10 50 Z" fill="none" stroke="black" stroke-width="2" stroke-linecap="butt"/></svg>`,
			s:    9.992007221626412e-17,
			e:    0.1,
			off:  0,
		},
		{
			name: "open_line_wrap_above_1",
			svg:  `<svg viewBox="0 0 64 64"><path id="p" d="M10 32 L54 32" fill="none" stroke="black" stroke-width="2" stroke-linecap="round"/></svg>`,
			s:    0.1,
			e:    0.2,
			off:  0.8,
		},
		{
			name: "open_line_start_near_1",
			svg:  `<svg viewBox="0 0 64 64"><path id="p" d="M10 32 L54 32" fill="none" stroke="black" stroke-width="2" stroke-linecap="round"/></svg>`,
			s:    0.1,
			e:    0.15000000000000002,
			off:  0.8999999999999998,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := svgx.Parse(strings.NewReader(tc.svg))
			if err != nil {
				t.Fatal(err)
			}
			m := doc.FitMatrix(64, 64)
			d1 := image.NewRGBA(image.Rect(0, 0, 64, 64))
			d2 := image.NewRGBA(image.Rect(0, 0, 64, 64))
			if err := doc.Draw(d1, m, &svgx.DrawOptions{Overrides: svgx.Overrides{"p": svgx.NodeOverride{}.Trim(tc.s, tc.e, tc.off)}}); err != nil {
				t.Fatal(err)
			}
			if err := doc.Draw(d2, m, &svgx.DrawOptions{Overrides: svgx.Overrides{"p": svgx.NodeOverride{}.Trim(tc.s, tc.e, tc.off+1)}}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(d1.Pix, d2.Pix) {
				t.Fatalf("Trim(%.17g, %.17g, %.17g) differed from offset+1", tc.s, tc.e, tc.off)
			}
		})
	}
}
