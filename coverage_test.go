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

// px is a pixel a picture is to have, each channel within tol.
type px struct {
	x, y int
	c    color.RGBA
	tol  int
}

var (
	cNone  = color.RGBA{}
	cRed   = color.RGBA{0xff, 0, 0, 0xff}
	cGreen = color.RGBA{0, 0x80, 0, 0xff}
	cBlue  = color.RGBA{0, 0, 0xff, 0xff}
	cBlack = color.RGBA{0, 0, 0, 0xff}
)

// twoByTwo is a 2 by 2 PNG, all of it opaque red.
const twoByTwo = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAEElEQVR4nGP4z8AARAwQCgAf7gP9i18U1AAAAABJRU5ErkJggg=="

// TestCoverage draws, in 100 by 100 units and pixels, what SVG has and a
// renderer may miss. What the pixels are to be was compared with a browser's.
func TestCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []px
	}{
		// Defaults and units.
		{"stroke width is 1", `<path d="M0 50.5h100" stroke="red"/>`, []px{{50, 50, cRed, 0}, {50, 49, cNone, 0}, {50, 51, cNone, 0}}},
		{"joins are mitered", `<path d="M20 80V20H80" fill="none" stroke="red" stroke-width="20"/>`, []px{{11, 11, cRed, 0}}},
		{"units", `<rect width="1in" height="15pt" fill="red"/>`, []px{{94, 18, cRed, 0}, {97, 5, cNone, 0}, {5, 21, cNone, 0}}},
		{"percentages", `<rect x="10%" y="50%" width="50%" height="25%" fill="red"/>`, []px{{11, 51, cRed, 0}, {59, 74, cRed, 0}, {61, 60, cNone, 0}}},
		{"calc", `<rect style="width:calc(50% + 10px);height:min(20px, 90%)" fill="red"/>`, []px{{59, 19, cRed, 0}, {61, 5, cNone, 0}, {5, 21, cNone, 0}}},
		{"em", `<g font-size="20"><rect width="2em" height="10" fill="red"/></g>`, []px{{39, 5, cRed, 0}, {41, 5, cNone, 0}}},
		{"tiny coordinates", `<g transform="scale(100)"><circle cx=".503" cy=".503" r=".3" fill="red"/><circle cx=".503" cy=".503" r=".3" fill="none" stroke="blue" stroke-width=".02"/></g>`,
			[]px{{50, 50, cRed, 0}, {50, 20, cBlue, 90}, {80, 50, cBlue, 90}, {50, 17, cNone, 0}}},

		// Shapes.
		{"dashes of a circle go clockwise from the right", `<circle cx="50" cy="50" r="40" fill="none" stroke="red" stroke-width="10" stroke-dasharray="60 1000"/>`,
			[]px{{78, 78, cRed, 0}, {78, 22, cNone, 0}}},
		{"ellipse with one radius", `<ellipse cx="50" cy="50" rx="20" fill="red"/>`, []px{{50, 32, cRed, 0}, {50, 28, cNone, 0}}},
		{"odd points", `<polygon points="0 0 50 0 50 50 0" fill="red"/>`, []px{{40, 10, cRed, 0}}},
		{"caps of a closed point", `<path d="M50 50z" stroke="red" stroke-width="20" stroke-linecap="round"/>`, []px{{50, 50, cRed, 0}, {57, 50, cRed, 0}, {59, 59, cNone, 0}}},
		{"css d and geometry", `<style>path{d:path("M0 0h20v20h-20z")}rect{x:50px;width:20px;height:20px}</style><path fill="red"/><rect fill="red"/>`,
			[]px{{10, 10, cRed, 0}, {55, 10, cRed, 0}, {45, 10, cNone, 0}}},
		{"css transforms", `<rect width="10" height="10" fill="red" style="translate:50px 20px;scale:2"/>`, []px{{65, 35, cRed, 0}, {5, 5, cNone, 0}}},

		// Viewports.
		{"nested svg", `<svg x="20" y="20" width="40" height="40" viewBox="0 0 10 10"><rect x="5" width="10" height="5" fill="red"/></svg>`,
			[]px{{45, 25, cRed, 0}, {35, 25, cNone, 0}, {62, 25, cNone, 0}, {45, 45, cNone, 0}}},
		{"nested svg that overflows", `<svg width="40" height="40" overflow="visible"><rect width="60" height="10" fill="red"/></svg>`, []px{{55, 5, cRed, 0}}},
		{"symbol without a size", `<symbol id="s" viewBox="0 0 10 10"><rect width="5" height="5" fill="red"/></symbol><use href="#s"/>`,
			[]px{{49, 49, cRed, 0}, {51, 51, cNone, 0}}},
		{"symbol alone is not drawn", `<symbol id="s"><rect width="50" height="50" fill="red"/></symbol>`, []px{{5, 5, cNone, 0}}},
		{"use of an svg", `<defs><svg id="s" viewBox="0 0 10 10"><rect width="10" height="10" fill="red"/></svg></defs><use href="#s" width="20" height="20"/>`,
			[]px{{19, 19, cRed, 0}, {21, 21, cNone, 0}}},

		// Painting.
		{"fill-opacity is inherited, not multiplied", `<g fill-opacity=".5"><rect width="50" height="50" fill="red" fill-opacity="1"/></g>`, []px{{5, 5, cRed, 0}}},
		{"opacity of a shape as a whole", `<rect x="20" y="20" width="60" height="60" fill="red" stroke="blue" stroke-width="20" opacity=".5"/>`,
			[]px{{25, 50, color.RGBA{0, 0, 128, 128}, 1}, {50, 50, color.RGBA{128, 0, 0, 128}, 1}}},
		{"paint-order", `<rect x="20" y="20" width="60" height="60" fill="red" stroke="blue" stroke-width="20" paint-order="stroke"/>`, []px{{25, 50, cRed, 0}, {15, 50, cBlue, 0}}},
		{"vector-effect", `<path d="M0 5h10" stroke="red" stroke-width="4" vector-effect="non-scaling-stroke" transform="scale(10)"/>`, []px{{50, 50, cRed, 0}, {50, 53, cNone, 0}}},
		{"mix-blend-mode", `<rect width="100" height="100" fill="#ff0"/><rect width="50" height="50" fill="#0ff" style="mix-blend-mode:multiply"/>`,
			[]px{{5, 5, color.RGBA{0, 0xff, 0, 0xff}, 0}, {60, 60, color.RGBA{0xff, 0xff, 0, 0xff}, 0}}},
		{"context paints", `<marker id="m" markerWidth="4" markerHeight="4" markerUnits="userSpaceOnUse" overflow="visible"><rect width="20" height="20" fill="context-stroke"/></marker><path d="M10 10h30" stroke="blue" marker-end="url(#m)"/>`,
			[]px{{50, 20, cBlue, 0}}},
		{"marker clips what overflows it", `<marker id="m" markerWidth="4" markerHeight="4" markerUnits="userSpaceOnUse"><rect width="20" height="20" fill="red"/></marker><path d="M10 10h30" marker-end="url(#m)"/>`,
			[]px{{42, 12, cRed, 0}, {50, 20, cNone, 0}}},
		{"radial gradient with a focal radius", `<radialGradient id="g" fr=".25"><stop stop-color="red"/><stop offset="1" stop-color="blue"/></radialGradient><rect width="100" height="100" fill="url(#g)"/>`,
			[]px{{50, 50, cRed, 0}, {60, 60, cRed, 0}, {2, 2, cBlue, 0}}},

		// Clips and masks.
		{"clip-path circle", `<rect width="100" height="100" fill="red" clip-path="circle(20px at 30px 30px)"/>`, []px{{30, 30, cRed, 0}, {45, 45, cNone, 0}}},
		{"clip-path polygon", `<rect width="100" height="100" fill="red" style="clip-path:polygon(0 0, 50% 0, 0 50%)"/>`, []px{{10, 10, cRed, 0}, {30, 30, cNone, 0}}},
		{"clip-path inset", `<rect width="100" height="100" fill="red" style="clip-path:inset(10px 20px round 30px)"/>`, []px{{50, 50, cRed, 0}, {15, 50, cNone, 0}, {22, 12, cNone, 0}}},
		{"clip in the box's units", `<clipPath id="c" clipPathUnits="objectBoundingBox"><circle cx=".5" cy=".5" r=".4"/></clipPath><rect width="100" height="100" fill="red" clip-path="url(#c)"/>`,
			[]px{{50, 11, cRed, 0}, {50, 8, cNone, 0}, {22, 22, cRed, 10}}},
		{"mask-type", `<mask id="m" style="mask-type:alpha"><rect width="50" height="100"/></mask><rect width="100" height="100" fill="red" mask="url(#m)"/>`, []px{{5, 5, cRed, 0}, {60, 5, cNone, 0}}},

		// Filters.
		{"blur", `<filter id="f"><feGaussianBlur stdDeviation="4"/></filter><rect x="30" y="30" width="40" height="40" fill="red" filter="url(#f)"/>`,
			[]px{{50, 50, cRed, 1}, {30, 50, color.RGBA{0x86, 0, 0, 0x86}, 10}, {10, 50, cNone, 0}}},
		{"offset and merge", `<filter id="f" x="-1" y="-1" width="5" height="3"><feOffset dx="40"/><feColorMatrix type="hueRotate" values="0"/><feMerge><feMergeNode/><feMergeNode in="SourceGraphic"/></feMerge></filter><rect x="10" y="10" width="20" height="20" fill="red" filter="url(#f)"/>`,
			[]px{{20, 20, cRed, 0}, {60, 20, cRed, 1}, {40, 20, cNone, 0}}},
		{"drop-shadow()", `<rect x="10" y="10" width="20" height="20" fill="red" style="filter:drop-shadow(40px 0 0 blue)"/>`, []px{{20, 20, cRed, 0}, {60, 20, cBlue, 0}}},
		{"grayscale()", `<rect width="20" height="20" fill="red" filter="grayscale(1)"/>`, []px{{10, 10, color.RGBA{54, 54, 54, 0xff}, 1}}},
		{"flood and composite", `<filter id="f" x="0" y="0" width="1" height="1"><feFlood flood-color="blue"/><feComposite in2="SourceAlpha" operator="out"/></filter><g filter="url(#f)"><rect width="20" height="20"/><rect x="60" y="60" width="20" height="20"/></g>`,
			[]px{{40, 40, cBlue, 0}, {10, 10, cNone, 0}, {90, 90, cNone, 0}}},
		{"turned filter", `<filter id="f" x="-3" y="-3" width="7" height="7"><feOffset dx="40"/></filter><g transform="rotate(90)"><rect x="10" y="-30" width="20" height="20" fill="red" filter="url(#f)"/></g>`,
			[]px{{20, 60, cRed, 0}, {20, 20, cNone, 0}}},
		{"clip is after the filter", `<filter id="f"><feGaussianBlur stdDeviation="4"/></filter><g clip-path="inset(0 50% 0 0) view-box"><rect x="10" y="10" width="80" height="80" fill="red" filter="url(#f)"/></g>`,
			[]px{{49, 50, cRed, 0}, {51, 50, cNone, 0}}},
		{"empty filter draws nothing", `<filter id="f"/><rect width="50" height="50" fill="red" filter="url(#f)"/>`, []px{{5, 5, cNone, 0}}},
		{"missing filter is ignored", `<rect width="50" height="50" fill="red" filter="url(#f)"/>`, []px{{5, 5, cRed, 0}}},

		// Images.
		{"image", `<image href="` + twoByTwo + `" x="10" y="10" width="80" height="40"/>`, []px{{50, 30, cRed, 0}, {25, 30, cNone, 0}, {50, 55, cNone, 0}}},
		{"image that is stretched", `<image href="` + twoByTwo + `" width="80" height="40" preserveAspectRatio="none" opacity=".5"/>`, []px{{5, 5, color.RGBA{128, 0, 0, 128}, 1}, {75, 35, color.RGBA{128, 0, 0, 128}, 1}}},

		// Elements.
		{"a", `<a href="x"><rect width="50" height="50" fill="red"/></a>`, []px{{5, 5, cRed, 0}}},
		{"switch", `<switch><foreignObject requiredExtensions="x"/><rect systemLanguage="xx" width="50" height="50" fill="blue"/><rect width="50" height="50" fill="red"/><rect width="50" height="50" fill="blue"/></switch>`, []px{{5, 5, cRed, 0}}},
		{"what says something of the document", `<title>t</title><desc>d</desc><metadata><x/></metadata><script>if (a) {}</script><rect width="50" height="50" fill="red"/>`, []px{{5, 5, cRed, 0}}},
		{"other namespaces", `<e:view xmlns:e="http://example.com"><rect width="50" height="50"/></e:view><rect id="r" e:id="q" xmlns:e="http://example.com" x="50" width="50" height="50" fill="red"/><use href="#r" y="50"/>`,
			[]px{{5, 5, cNone, 0}, {55, 5, cRed, 0}, {55, 55, cRed, 0}}},

		// Style.
		{"sibling and structural selectors", `<style>rect + circle{fill:red}rect ~ path{fill:blue}g > :not(.a):last-child{fill:green}</style><g><rect class="a" width="20" height="20"/><circle cx="40" cy="10" r="10"/><path d="M60 0h20v20h-20z"/><path d="M80 0h20v20h-20z"/></g>`,
			[]px{{10, 10, cBlack, 0}, {40, 10, cRed, 0}, {70, 10, cBlue, 0}, {90, 10, cGreen, 0}}},
		{"nth-child", `<style>rect:nth-child(2n+1){fill:red}</style><g><rect width="10" height="10"/><rect x="20" width="10" height="10"/><rect x="40" width="10" height="10"/></g>`,
			[]px{{5, 5, cRed, 0}, {25, 5, cBlack, 0}, {45, 5, cRed, 0}}},
		{"at-rules", `<style>@layer a{#r{fill:red}}@media print{rect{fill:blue}}@media screen{rect{fill:green}}@supports (fill:red){rect{opacity:.5}}</style><rect id="r" width="50" height="50"/>`,
			[]px{{5, 5, color.RGBA{0, 64, 0, 128}, 1}}},
		{"css-wide keywords", `<g fill="red"><rect width="20" height="20" style="fill:blue;fill:inherit"/><rect x="50" width="20" height="20" style="fill:initial"/></g>`, []px{{5, 5, cRed, 0}, {55, 5, cBlack, 0}}},
		{"colors", `<rect width="10" height="10" fill="oklch(0.627966 0.257704 29.2346)"/><rect x="20" width="10" height="10" fill="hwb(240 0% 0%)"/><rect x="40" width="10" height="10" fill="color(srgb 0 0 1)"/><rect x="60" width="10" height="10" fill="color-mix(in srgb, red, blue)"/><rect x="80" width="10" height="10" fill="lab(29.5676 68.2874 -112.0297)"/>`,
			[]px{{5, 5, cRed, 1}, {25, 5, cBlue, 1}, {45, 5, cBlue, 0}, {65, 5, color.RGBA{128, 0, 128, 255}, 1}, {85, 5, cBlue, 2}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := svgx.Parse(strings.NewReader(svgDoc("0 0 100 100", tc.body)))
			if err != nil {
				t.Fatal(err)
			}
			m := drawInto(d, image.Rect(0, 0, 100, 100), svgx.Matrix{})
			for _, p := range tc.want {
				if got := m.RGBAAt(p.x, p.y); !within(got, p.c, p.tol) {
					t.Errorf("pixel (%d, %d) is %v, want %v", p.x, p.y, got, p.c)
				}
			}
			// The binary form draws the same.
			b, err := d.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			var back svgx.Document
			if err := back.UnmarshalBinary(b); err != nil {
				t.Fatal(err)
			}
			if got := drawInto(&back, m.Rect, svgx.Matrix{}); !bytes.Equal(got.Pix, m.Pix) {
				t.Error("the binary form draws something else")
			}
		})
	}
}

func within(a, b color.RGBA, tol int) bool {
	near := func(x, y uint8) bool { return int(x)-int(y) <= tol && int(y)-int(x) <= tol }
	return near(a.R, b.R) && near(a.G, b.G) && near(a.B, b.B) && near(a.A, b.A)
}

// inkBox is the box of what is not clear in m.
func inkBox(m *image.RGBA) (r image.Rectangle) {
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		for x := m.Rect.Min.X; x < m.Rect.Max.X; x++ {
			if m.RGBAAt(x, y).A > 32 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

func TestTextLayout(t *testing.T) {
	ink := func(t *testing.T, body string) image.Rectangle {
		t.Helper()
		d := mustParse(t, svgDoc("0 0 200 100", body))
		return inkBox(drawInto(d, image.Rect(0, 0, 200, 100), svgx.Matrix{}))
	}
	same := func(name, a, b string) {
		t.Run(name, func(t *testing.T) {
			ra, rb := ink(t, a), ink(t, b)
			if ra.Empty() || ra != rb {
				t.Errorf("%s is at %v, and %s at %v", a, ra, b, rb)
			}
		})
	}
	const f = `<text font-size="20" `
	same("a tspan flows on", f+`x="5" y="50">abcd</text>`, f+`x="5" y="50">ab<tspan fill="red">cd</tspan></text>`)
	same("space collapses across runs", f+`x="5" y="50">a b</text>`, f+`x="5" y="50">a <tspan> b </tspan>
	</text>`)
	same("anchoring takes the whole line", f+`x="90" y="50" text-anchor="middle">abcd</text>`, f+`x="90" y="50" text-anchor="middle">ab<tspan>cd</tspan></text>`)
	same("percentages", f+`x="50" y="50">ab</text>`, f+`x="25%" y="50%">ab</text>`)
	same("font-size in em", f+`x="5" y="50">ab</text>`, `<g font-size="10"><text x="5" y="50" font-size="2em">ab</text></g>`)
	same("text-transform", f+`x="5" y="50">ABC</text>`, f+`x="5" y="50" style="text-transform:uppercase">abc</text>`)
	same("baseline-shift", f+`x="5" y="40">ab</text>`, f+`x="5" y="50"><tspan baseline-shift="10">ab</tspan></text>`)
	same("lines", f+`x="5" y="40">ab</text>`, f+`x="50" y="10"><tspan x="5" dy="30">ab</tspan></text>`)
	same("textPath along a line", f+`x="25" y="50">ab</text>`, `<defs><path id="p" d="M5 50h150"/></defs>`+f+`><textPath href="#p" startOffset="20">ab</textPath></text>`)

	if r := ink(t, f+`x="50" y="10" writing-mode="vertical-rl">abcd</text>`); r.Dy() < 2*r.Dx() {
		t.Errorf("vertical text covers %v", r)
	}
	if a, b := ink(t, f+`x="5" y="50">a b</text>`), ink(t, f+`x="5" y="50" word-spacing="30">a b</text>`); b.Dx()-a.Dx() != 30 {
		t.Errorf("word-spacing of 30 made %v of %v", b, a)
	}
	// A pattern on a stroke once was not resolved, which was a nil pointer.
	ink(t, `<pattern id="p" width="4" height="4" patternUnits="userSpaceOnUse"><rect width="2" height="4" fill="red"/></pattern>`+f+`x="5" y="50" stroke="url(#p)" fill="none">ab</text>`)
}

func TestParseTolerates(t *testing.T) {
	for name, src := range map[string]string{
		"entities": `<!DOCTYPE svg [<!ENTITY ns "http://www.w3.org/2000/svg"><!ENTITY c "red">]><svg xmlns="&ns;" viewBox="0 0 10 10"><rect width="10" height="10" fill="&c;"/></svg>`,
		"latin1":   "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\"><title>\xe9</title><rect width=\"10\" height=\"10\" fill=\"red\"/></svg>",
	} {
		t.Run(name, func(t *testing.T) {
			d := mustParse(t, src)
			if c := drawInto(d, image.Rect(0, 0, 10, 10), svgx.Matrix{}).RGBAAt(5, 5); c != cRed {
				t.Errorf("drew %v", c)
			}
		})
	}
	// Entities do not make a small document a large one.
	bomb := `<!DOCTYPE svg [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;">]><svg xmlns="http://www.w3.org/2000/svg"><title>&b;</title></svg>`
	if _, err := svgx.Parse(strings.NewReader(bomb)); err == nil {
		t.Error("an entity made of entities was read")
	}
	for name, body := range map[string]string{
		"image outside the document": `<image href="a.png" width="10" height="10"/>`,
		"image that is none":         `<image href="data:image/png;base64,AAAA" width="10" height="10"/>`,
		"foreignObject":              `<foreignObject width="10" height="10"/>`,
	} {
		if _, err := svgx.Parse(strings.NewReader(svgDoc("0 0 10 10", body))); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// What a small document can ask for in filters, selectors and shapes stays
// bounded.
func TestUntrustedCoverageBounded(t *testing.T) {
	var many strings.Builder
	for i := range 200 {
		fmt.Fprintf(&many, `<rect x="%d" width="50" height="50" filter="url(#f)"/>`, i%50)
	}
	for name, body := range map[string]string{
		"large blur":         `<filter id="f" x="-1e6" y="-1e6" width="1e9" height="1e9"><feGaussianBlur stdDeviation="1e9"/></filter><rect width="50" height="50" filter="url(#f)"/>`,
		"many primitives":    `<filter id="f">` + strings.Repeat(`<feTurbulence baseFrequency=".1" numOctaves="99"/>`, 1000) + `</filter>` + many.String(),
		"large morphology":   `<filter id="f"><feMorphology operator="dilate" radius="1e6"/></filter>` + many.String(),
		"kernel":             `<filter id="f"><feConvolveMatrix order="1000" kernelMatrix="1"/></filter>` + many.String(),
		"sibling selectors":  `<style>` + strings.Repeat(`g ~ g + g ~ rect{fill:red}`, 2000) + `</style>` + strings.Repeat(`<g/>`, 5000),
		"structural":         `<style>` + strings.Repeat(`:nth-last-child(3n+1):not(rect){fill:red}`, 200) + `</style>` + strings.Repeat(`<g/>`, 5000),
		"nested pseudos":     `<style>` + strings.Repeat(`:not(`, 5000) + `g` + strings.Repeat(`)`, 5000) + `{fill:red}</style>`,
		"nested color-mix":   `<rect style="--a:0" width="1" height="1"/><style>rect{fill:` + strings.Repeat(`color-mix(in srgb,red,`, 40) + `blue` + strings.Repeat(`)`, 40) + `}</style>`,
		"text along nothing": `<path id="p" d="M0 0"/><text><textPath href="#p">` + strings.Repeat("a", 10000) + `</textPath></text>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			d, err := svgx.Parse(strings.NewReader(svgDoc("0 0 100 100", body)))
			if err != nil {
				t.Skip(err)
			}
			_ = d.Draw(image.NewRGBA(image.Rect(0, 0, 100, 100)), svgx.Matrix{}, nil)
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}
