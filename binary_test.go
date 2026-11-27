// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ironpark/svgx"
)

// What a v1 binary form holds: fills by either rule, strokes with their caps,
// joins and dashes, opacity, shapes, and transforms on a shape and a group.
var binaryDocs = []string{
	svgDoc("0 0 24 24", `<path d="M12 15V3M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4m4-9 5 5 5-5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>`),
	svgDoc("0 0 24 24", `<path fill-rule="evenodd" d="M2 2h20v20H2zM8 8h8v8H8z" fill="#fff" fill-opacity=".5"/>`),
	svgDoc("2 3 20 18", `<g transform="translate(2 3) rotate(10)"><circle cx="9" cy="8" r="6" fill="#f00" stroke="#00f" stroke-width="1.3" stroke-dasharray="3 1.5" stroke-dashoffset="1"/><rect x="1" y="1" width="12" height="7" rx="2" transform="scale(1.1 .9)" fill="none" stroke="#0f0" stroke-linejoin="miter" stroke-miterlimit="3" stroke-opacity=".7" stroke-linecap="square"/></g>`),
	svgDoc("0 0 10 10", `<line x1="1" y1="1" x2="9" y2="9" stroke="#fff"/><polyline points="1,9 5,2 9,9" fill="none" stroke="#fff" stroke-linejoin="bevel"/><ellipse cx="5" cy="5" rx="4" ry="2"/>`),
	svgDoc("0 0 10 10", ``),
}

func TestABinaryFormDrawsAsTheDocumentItWasWrittenFrom(t *testing.T) {
	for i, src := range binaryDocs {
		d := parse(t, src)
		data, err := d.MarshalBinary()
		if err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
		if data[0] != 1 {
			t.Errorf("document %d: version = %d, want 1", i, data[0])
		}
		var back svgx.Document
		if err := back.UnmarshalBinary(data); err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
		x, y, w, h := d.ViewBox()
		if bx, by, bw, bh := back.ViewBox(); bx != x || by != y || bw != w || bh != h {
			t.Fatalf("document %d: view box %v %v %v %v read back as %v %v %v %v", i, x, y, w, h, bx, by, bw, bh)
		}
		var g svgx.Matrix
		g.Translate(-x, -y)
		g.Scale(3.7, 3.7)
		bounds := image.Rect(0, 0, 96, 96)
		want, got := drawInto(d, bounds, g), drawInto(&back, bounds, g)
		if !bytes.Equal(want.Pix, got.Pix) {
			t.Errorf("document %d draws differently from its binary form", i)
		}
		again, err := back.MarshalBinary()
		if err != nil || !bytes.Equal(again, data) {
			t.Errorf("document %d: the form read back writes a different one (%v)", i, err)
		}
	}
}

func TestBinaryV3FullFeaturesRoundTrip(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		times     []time.Duration
		cc        []color.Color
		overrides []svgx.Overrides
		boundsIDs []string
	}{
		{
			name: "linear-gradient-full",
			src: svgDoc("0 0 40 40", `
<defs>
  <linearGradient id="g1" x1="0%" y1="0%" x2="100%" y2="50%" spreadMethod="reflect" gradientTransform="rotate(25 0.5 0.5)">
    <stop offset="0" stop-color="#f00" stop-opacity="0.8"/>
    <stop offset="0.5" stop-color="currentColor" stop-opacity="0.5"/>
    <stop offset="1" stop-color="#00f"/>
  </linearGradient>
  <linearGradient id="g2" x1="0" y1="0" x2="20" y2="0" gradientUnits="userSpaceOnUse" spreadMethod="repeat">
    <stop offset="0"/>
    <stop offset="1" stop-color="#0f0" stop-opacity="0.9"/>
  </linearGradient>
</defs>
<rect id="r1" x="2" y="2" width="16" height="36" fill="url(#g1)"/>
<rect id="r2" x="22" y="2" width="16" height="36" fill="#ff0" stroke="url(#g2)" stroke-width="3"/>`),
			cc:        []color.Color{nil, color.NRGBA{0x00, 0xff, 0x80, 0xff}},
			boundsIDs: []string{"r1", "r2"},
		},
		{
			name: "radial-gradient-focal",
			src: svgDoc("0 0 40 40", `
<defs>
  <radialGradient id="rg" cx="0.5" cy="0.5" fx="0.3" fy="0.3" r="0.6" spreadMethod="pad" gradientTransform="scale(1.1 0.9)">
    <stop offset="0" stop-color="#fff"/>
    <stop offset="0.4" stop-color="currentColor" stop-opacity="0.7"/>
    <stop offset="1" stop-color="#112233"/>
  </radialGradient>
</defs>
<circle id="c1" cx="20" cy="20" r="18" fill="url(#rg)"/>`),
			cc:        []color.Color{nil, color.NRGBA{0xff, 0x80, 0x00, 0xff}},
			boundsIDs: []string{"c1"},
		},
		{
			name: "clipPath-union-nested-obb-inherit",
			src: svgDoc("0 0 40 40", `
<defs>
  <clipPath id="outer">
    <circle cx="20" cy="20" r="18"/>
  </clipPath>
  <clipPath id="inner" clip-path="url(#outer)">
    <rect x="4" y="4" width="20" height="20"/>
    <circle cx="24" cy="24" r="12" clip-rule="evenodd"/>
  </clipPath>
  <clipPath id="obb" clipPathUnits="objectBoundingBox">
    <circle cx="0.5" cy="0.5" r="0.45"/>
  </clipPath>
</defs>
<g id="grp" clip-path="url(#inner)">
  <rect id="a" x="0" y="0" width="40" height="40" fill="#e23"/>
  <rect id="b" x="10" y="10" width="25" height="25" fill="#23e" clip-path="inherit"/>
</g>
<rect id="c" x="2" y="2" width="16" height="16" fill="#2e3" clip-path="url(#obb)"/>`),
			boundsIDs: []string{"grp", "a", "b", "c"},
		},
		{
			name: "mask-units-region-nested-inherit",
			src: svgDoc("0 0 40 40", `
<defs>
  <clipPath id="mc"><circle cx="20" cy="20" r="14"/></clipPath>
  <mask id="m1" maskUnits="userSpaceOnUse" x="5" y="5" width="30" height="30">
    <rect x="0" y="0" width="40" height="40" fill="#fff" clip-path="url(#mc)"/>
    <circle cx="20" cy="20" r="6" fill="#666"/>
  </mask>
  <mask id="m2" maskUnits="objectBoundingBox" maskContentUnits="objectBoundingBox" x="0" y="0" width="1" height="1">
    <rect x="0.1" y="0.1" width="0.8" height="0.8" fill="#ccc"/>
  </mask>
</defs>
<g id="mg" mask="url(#m1)">
  <rect x="0" y="0" width="40" height="40" fill="#f44"/>
  <circle id="mc2" cx="22" cy="22" r="12" fill="#44f" mask="inherit"/>
</g>
<rect id="mr" x="2" y="2" width="16" height="16" fill="#4f4" mask="url(#m2)"/>`),
			boundsIDs: []string{"mg", "mc2", "mr"},
		},
		{
			name: "marker-orient-units-viewBox",
			src: svgDoc("0 0 40 40", `
<defs>
  <marker id="k1" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="4" markerHeight="4" orient="auto-start-reverse" markerUnits="strokeWidth">
    <path d="M0 0 L10 5 L0 10 z" fill="#f00"/>
  </marker>
  <marker id="k2" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="6" markerHeight="6" orient="45deg" markerUnits="userSpaceOnUse">
    <circle cx="5" cy="5" r="4" fill="#00f"/>
  </marker>
</defs>
<polyline id="pl" points="5,20 20,8 35,20" fill="none" stroke="#111" stroke-width="2" marker-start="url(#k1)" marker-mid="url(#k2)" marker-end="url(#k1)"/>`),
			boundsIDs: []string{"pl"},
		},
		{
			name: "isolated-group-opacity-mask-transform",
			src: svgDoc("0 0 40 40", `
<defs>
  <mask id="gm"><rect x="4" y="4" width="32" height="32" fill="#aaa"/></mask>
</defs>
<g id="outer" opacity="0.5" transform="translate(2,2)">
  <g id="inner" opacity="0.6" mask="url(#gm)">
    <rect x="4" y="4" width="20" height="20" fill="#f00"/>
    <rect x="12" y="12" width="20" height="20" fill="#00f"/>
  </g>
</g>`),
			boundsIDs: []string{"outer", "inner"},
		},
		{
			name: "forward-use-and-overrides",
			src: svgDoc("0 0 40 40", `
<use id="u1" href="#later" x="4" y="4" fill="#f00"/>
<use id="u2" href="#later" x="20" y="16" fill="#0a0"/>
<defs>
  <g id="later">
    <rect id="leaf" width="12" height="12" rx="2"/>
  </g>
</defs>`),
			overrides: []svgx.Overrides{
				{"u1": svgx.NodeOverride{}.Translate(2, -1).Opacity(0.5)},
				{"leaf": svgx.NodeOverride{}.Fill(svgx.ColorPaint(color.NRGBA{0, 0, 255, 255}))},
			},
			boundsIDs: []string{"u1", "u2", "leaf"},
		},
		{
			name: "css-stylesheets-attr-selectors-and-scene-only",
			src: svgDoc("0 0 40 40", `
<rect id="r1" class="box primary" data-role="hero" data-tags="alpha beta" data-lang="en-US" data-code="Pre-Mid-End" x="2" y="2" width="16" height="16"/>
<rect id="r2" class="box" x="20" y="2" width="16" height="16" display="none"/>
<path id="p1" d="M4 30 H36" fill="none" stroke="#222" stroke-width="3" pathLength="100" stroke-dasharray="25 15"/>
<rect id="r3" x="20" y="20" width="12" height="12" fill="#fa0" transform-box="fill-box" transform-origin="50% 50%" transform="rotate(30)"/>
<style>
  .box { fill: #999; stroke: #000; stroke-width: 1; }
  rect[data-role="hero"][data-tags~="beta"][data-lang|="en"][data-code^="Pre"][data-code$="End"][data-code*="mid" i] { fill: #09f !important; }
</style>`),
			overrides: []svgx.Overrides{
				{"p1": svgx.NodeOverride{}.Trim(0.1, 0.7, 0)},
				{"r2": svgx.NodeOverride{}.Hidden(false).Fill(svgx.ColorPaint(color.NRGBA{255, 0, 255, 255}))},
			},
			boundsIDs: []string{"r1", "r2", "p1", "r3"},
		},
		{
			name: "smil-animations-continuous-and-discrete",
			src: svgDoc("0 0 40 40", `
<rect id="box" x="4" y="4" width="12" height="12" fill="#f00">
  <animate attributeName="x" from="4" to="24" dur="2s" fill="freeze"/>
  <animate attributeName="fill" values="#f00;#0f0;#00f" calcMode="discrete" dur="3s" repeatCount="indefinite"/>
  <set attributeName="stroke" to="#111" begin="0.5s" dur="1.5s"/>
  <animateTransform attributeName="transform" type="rotate" from="0 10 10" to="90 10 10" dur="2s"/>
</rect>`),
			times:     []time.Duration{0, 250 * time.Millisecond, 750 * time.Millisecond, 1500 * time.Millisecond, 2500 * time.Millisecond},
			boundsIDs: []string{"box"},
		},
		{
			name: "css-keyframes-and-steps-animation",
			src: svgDoc("0 0 40 40", `
<style>
  @keyframes pulse {
    0% { opacity: 0.2; fill: #f00; }
    50% { opacity: 1; fill: #00f; }
    100% { opacity: 0.2; fill: #f00; }
  }
  @keyframes blink {
    0% { visibility: visible; }
    50% { visibility: hidden; }
    100% { visibility: visible; }
  }
  #c1 { animation: pulse 2s linear infinite; }
  #c2 { animation: blink 1s steps(2, end) infinite; }
</style>
<circle id="c1" cx="12" cy="20" r="10" fill="#f00"/>
<circle id="c2" cx="28" cy="20" r="8" fill="#0a0"/>`),
			times:     []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, 750 * time.Millisecond, 1250 * time.Millisecond},
			boundsIDs: []string{"c1", "c2"},
		},
		{
			name: "smil-animated-href-and-marker-placement",
			src: svgDoc("0 0 40 40", `
<defs>
  <rect id="shapeA" width="10" height="10" fill="#f00"/>
  <circle id="shapeB" cx="5" cy="5" r="5" fill="#00f"/>
  <marker id="mk1" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="4" markerHeight="4" orient="0" markerUnits="strokeWidth">
    <path d="M0 0 L10 5 L0 10 z" fill="#e00"/>
    <animate attributeName="refX" from="2" to="8" dur="2s"/>
    <animate attributeName="markerWidth" from="3" to="6" dur="2s"/>
    <animate attributeName="orient" from="0deg" to="90deg" dur="2s"/>
    <animate attributeName="viewBox" from="0 0 10 10" to="0 0 20 20" dur="2s"/>
  </marker>
  <marker id="mk2" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="5" markerHeight="5" orient="auto">
    <circle cx="5" cy="5" r="4" fill="#0a0"/>
  </marker>
</defs>
<use id="u" href="#shapeA" x="4" y="4">
  <animate attributeName="href" values="#shapeA;#shapeB" dur="2s" repeatCount="indefinite"/>
</use>
<path id="edge" d="M6 30 L20 22 L34 30" fill="none" stroke="#111" stroke-width="2" marker-end="url(#mk1)">
  <animate attributeName="marker-end" values="url(#mk1);url(#mk2)" dur="2s" repeatCount="indefinite"/>
</path>`),
			times:     []time.Duration{0, 500 * time.Millisecond, 1200 * time.Millisecond, 1800 * time.Millisecond},
			boundsIDs: []string{"u", "edge"},
		},
		{
			name:      "explicit-color-with-currentColor-fill",
			src:       svgDoc("0 0 20 20", `<rect x="2" y="2" width="16" height="16" color="#0f0" fill="currentColor"/>`),
			cc:        []color.Color{nil, color.NRGBA{255, 0, 0, 255}},
			boundsIDs: nil,
		},
		{
			name: "plain-named-nodes-preserve-scene",
			src: svgDoc("0 0 24 24", `
<g id="root-g">
  <rect id="bg" x="2" y="2" width="20" height="20" fill="#123456"/>
  <path id="fg" d="M4 12 L12 4 L20 12 Z" fill="#abcdef"/>
</g>`),
			overrides: []svgx.Overrides{
				{"fg": svgx.NodeOverride{}.Scale(0.5, 0.5).Pivot(svgx.PivotBox(0.5, 0.5))},
			},
			boundsIDs: []string{"root-g", "bg", "fg"},
		},
	}

	bounds := image.Rect(0, 0, 80, 80)
	var m svgx.Matrix
	m.Scale(2, 2)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := parse(t, tc.src)
			data, err := d.MarshalBinary()
			if err != nil {
				t.Fatalf("MarshalBinary: %v", err)
			}
			if len(data) == 0 || data[0] != 3 {
				t.Fatalf("version = %v, want 3", data[:min(len(data), 1)])
			}

			var back svgx.Document
			if err := back.UnmarshalBinary(data); err != nil {
				t.Fatalf("UnmarshalBinary: %v", err)
			}

			// ViewBox & metadata checks.
			x, y, w, h := d.ViewBox()
			bx, by, bw, bh := back.ViewBox()
			if bx != x || by != y || bw != w || bh != h {
				t.Errorf("ViewBox = (%v,%v,%v,%v), want (%v,%v,%v,%v)", bx, by, bw, bh, x, y, w, h)
			}
			if back.UsesCurrentColor() != d.UsesCurrentColor() {
				t.Errorf("UsesCurrentColor = %v, want %v", back.UsesCurrentColor(), d.UsesCurrentColor())
			}
			if back.Animated() != d.Animated() {
				t.Errorf("Animated = %v, want %v", back.Animated(), d.Animated())
			}
			if back.Timeline() != d.Timeline() {
				t.Errorf("Timeline = %+v, want %+v", back.Timeline(), d.Timeline())
			}
			if !slices.Equal(back.NodeIDs(), d.NodeIDs()) {
				t.Errorf("NodeIDs = %v, want %v", back.NodeIDs(), d.NodeIDs())
			}

			// Node handles & LocalBounds checks.
			for _, id := range d.NodeIDs() {
				nWant, okWant := d.Node(id)
				nGot, okGot := back.Node(id)
				if okGot != okWant || nGot.Tag() != nWant.Tag() || nGot.ID() != nWant.ID() {
					t.Errorf("Node(%q) = (%v,%q,%q), want (%v,%q,%q)", id, okGot, nGot.Tag(), nGot.ID(), okWant, nWant.Tag(), nWant.ID())
				}
				lbWant, lbOkWant := nWant.LocalBounds()
				lbGot, lbOkGot := nGot.LocalBounds()
				if lbOkGot != lbOkWant || lbGot != lbWant {
					t.Errorf("Node(%q).LocalBounds() = (%+v,%v), want (%+v,%v)", id, lbGot, lbOkGot, lbWant, lbOkWant)
				}
			}

			// Static DrawErr pixel match.
			wantImg := image.NewRGBA(bounds)
			gotImg := image.NewRGBA(bounds)
			if err := d.DrawErr(wantImg, m); err != nil {
				t.Fatalf("orig DrawErr: %v", err)
			}
			if err := back.DrawErr(gotImg, m); err != nil {
				t.Fatalf("back DrawErr: %v", err)
			}
			if !bytes.Equal(wantImg.Pix, gotImg.Pix) {
				t.Errorf("static DrawErr pixels differ after v3 round-trip")
			}

			// Renderer.DrawErr pixel match.
			rend := back.NewRenderer()
			defer rend.Release()
			rendImg := image.NewRGBA(bounds)
			if err := rend.DrawErr(rendImg, m, nil); err != nil {
				t.Fatalf("Renderer.DrawErr: %v", err)
			}
			if !bytes.Equal(wantImg.Pix, rendImg.Pix) {
				t.Errorf("Renderer.DrawErr pixels differ after v3 round-trip")
			}

			// DrawWithErr + Bounds + NextChange checks across times, CurrentColors, and Overrides.
			times := tc.times
			if len(times) == 0 {
				times = []time.Duration{0}
			}
			ccs := tc.cc
			if len(ccs) == 0 {
				ccs = []color.Color{nil}
			}
			ovs := tc.overrides
			if len(ovs) == 0 {
				ovs = []svgx.Overrides{nil}
			}

			for _, tm := range times {
				ncWant, ncOkWant := d.NextChange(tm)
				ncGot, ncOkGot := back.NextChange(tm)
				if ncOkGot != ncOkWant || ncGot != ncWant {
					t.Errorf("NextChange(%v) = (%v,%v), want (%v,%v)", tm, ncGot, ncOkGot, ncWant, ncOkWant)
				}
				for _, cc := range ccs {
					for _, ov := range ovs {
						opts := &svgx.DrawOptions{Time: tm, CurrentColor: cc, Overrides: ov}
						wDst := image.NewRGBA(bounds)
						gDst := image.NewRGBA(bounds)
						if err := d.DrawWithErr(wDst, m, opts); err != nil {
							t.Fatalf("orig DrawWithErr: %v", err)
						}
						if err := back.DrawWithErr(gDst, m, opts); err != nil {
							t.Fatalf("back DrawWithErr: %v", err)
						}
						if !bytes.Equal(wDst.Pix, gDst.Pix) {
							t.Errorf("DrawWithErr(t=%v, cc=%v) pixels differ", tm, cc)
						}
						rDst := image.NewRGBA(bounds)
						if err := rend.DrawErr(rDst, m, opts); err != nil {
							t.Fatalf("Renderer.DrawErr(opts): %v", err)
						}
						if !bytes.Equal(wDst.Pix, rDst.Pix) {
							t.Errorf("Renderer.DrawErr(t=%v, cc=%v) pixels differ", tm, cc)
						}
						for _, bid := range tc.boundsIDs {
							rbWant, okWant := d.Bounds(bid, opts)
							rbGot, okGot := back.Bounds(bid, opts)
							if okGot != okWant || rbGot != rbWant {
								t.Errorf("Bounds(%q, t=%v) = (%+v,%v), want (%+v,%v)", bid, tm, rbGot, okGot, rbWant, okWant)
							}
						}
					}
				}
			}

			// Deterministic byte-for-byte re-marshal.
			again, err := back.MarshalBinary()
			if err != nil {
				t.Fatalf("re-MarshalBinary: %v", err)
			}
			if !bytes.Equal(again, data) {
				t.Errorf("v3 re-marshal produced %d bytes (differs from original %d bytes)", len(again), len(data))
			}
		})
	}
}

func TestBinaryV3ConcurrentDrawSafe(t *testing.T) {
	src := svgDoc("0 0 40 40", `
<defs>
  <linearGradient id="g"><stop offset="0" stop-color="currentColor"/><stop offset="1" stop-color="#00f"/></linearGradient>
  <clipPath id="c"><circle cx="20" cy="20" r="16"/></clipPath>
</defs>
<g id="grp" opacity="0.7" clip-path="url(#c)">
  <rect id="r" x="2" y="2" width="36" height="36" fill="url(#g)">
    <animate attributeName="x" from="2" to="10" dur="1s" repeatCount="indefinite"/>
  </rect>
</g>`)
	d := parse(t, src)
	data, err := d.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var back svgx.Document
	if err := back.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	bounds := image.Rect(0, 0, 40, 40)
	ref := drawOpts(&back, bounds, svgx.Matrix{}, &svgx.DrawOptions{
		Time:         500 * time.Millisecond,
		CurrentColor: color.NRGBA{255, 0, 0, 255},
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				got := drawOpts(&back, bounds, svgx.Matrix{}, &svgx.DrawOptions{
					Time:         500 * time.Millisecond,
					CurrentColor: color.NRGBA{255, 0, 0, 255},
				})
				if !bytes.Equal(ref.Pix, got.Pix) {
					t.Errorf("concurrent DrawWith on v3 doc produced mismatched pixels")
				}
				_, _ = back.Bounds("r", nil)
				if n, ok := back.Node("grp"); ok {
					_, _ = n.LocalBounds()
				}
			}
		}()
	}
	wg.Wait()
}

func TestUnmarshalBinaryRefusesWhatIsNotAForm(t *testing.T) {
	// Verify truncation, trailing byte, and unknown version on both v1 and v3 blobs.
	v3Src := svgDoc("0 0 24 24", `
<defs>
  <linearGradient id="g"><stop offset="0" stop-color="#f00"/><stop offset="1" stop-color="currentColor" stop-opacity="0.5"/></linearGradient>
</defs>
<style>.cls { stroke: #000; }</style>
<path id="p" class="cls" d="M2 2 L20 20" fill="url(#g)">
  <animate attributeName="opacity" from="0" to="1" dur="1s"/>
</path>`)
	for _, tc := range []struct {
		name string
		src  string
		want byte
	}{
		{"v1", binaryDocs[0], 1},
		{"v3", v3Src, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := parse(t, tc.src).MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			if data[0] != tc.want {
				t.Fatalf("version = %d, want %d", data[0], tc.want)
			}
			var d svgx.Document
			for n := 0; n < len(data); n++ {
				if err := d.UnmarshalBinary(data[:n]); err == nil {
					t.Fatalf("the first %d of %d bytes read as a document", n, len(data))
				}
			}
			if err := d.UnmarshalBinary(append(bytes.Clone(data), 0)); err == nil {
				t.Error("a form with a byte after it read as a document")
			}
			for _, badVer := range []byte{0, 4, 0xff} {
				newer := bytes.Clone(data)
				newer[0] = badVer
				if err := d.UnmarshalBinary(newer); err == nil {
					t.Errorf("a form of version %d read as a document", badVer)
				}
			}
		})
	}
}

// appendTestFloat matches binary.go's float encoding for crafting malformed v3 tests.
func appendTestFloat(b []byte, v float64) []byte {
	if f := float32(v); float64(f) == v {
		return binary.LittleEndian.AppendUint32(append(b, 4), math.Float32bits(f))
	}
	return binary.LittleEndian.AppendUint64(append(b, 8), math.Float64bits(v))
}

func appendTestStr(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func makeV3Header(flags byte) []byte {
	b := []byte{3, flags}
	for _, v := range []float64{0, 0, 10, 10} {
		b = appendTestFloat(b, v)
	}
	return b
}

func TestUnmarshalBinaryV3MalformedAndHardened(t *testing.T) {
	// Verify UnmarshalBinary failure leaves an existing valid Document untouched.
	goodDoc := parse(t, binaryDocs[0])
	goodBin, err := goodDoc.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var existing svgx.Document
	if err := existing.UnmarshalBinary(goodBin); err != nil {
		t.Fatal(err)
	}
	if err := existing.UnmarshalBinary([]byte{3, 0xff}); err == nil {
		t.Fatal("expected error for unknown v3 header flags")
	}
	if _, _, w, h := existing.ViewBox(); w != 24 || h != 24 {
		t.Errorf("failed UnmarshalBinary clobbered existing Document ViewBox to %v×%v", w, h)
	}

	// Non-finite floats in v3 ViewBox or Gradient return ErrNoBinaryForm on MarshalBinary.
	nanGrad := parse(t, svgDoc("0 0 20 20", `<defs><linearGradient id="g" x1="NaN"><stop offset="0" stop-color="#f00"/><stop offset="1" stop-color="#00f"/></linearGradient></defs><rect width="10" height="10" fill="url(#g)"/>`))
	if _, err := nanGrad.MarshalBinary(); !errors.Is(err, svgx.ErrNoBinaryForm) {
		t.Errorf("NaN gradient MarshalBinary err = %v, want ErrNoBinaryForm", err)
	}

	crafted := []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{
			name: "viewbox-nan",
			data: func() []byte {
				b := []byte{3, 0}
				b = appendTestFloat(b, math.NaN())
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, 10)
				b = appendTestFloat(b, 10)
				return append(b, 0)
			}(),
		},
		{
			name: "viewbox-inf",
			data: func() []byte {
				b := []byte{3, 0}
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, math.Inf(1))
				b = appendTestFloat(b, 10)
				return append(b, 0)
			}(),
		},
		{
			name: "grad-points-nan",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 0)
				b = appendTestFloat(b, math.NaN())
				for range 3 {
					b = appendTestFloat(b, 0)
				}
				return append(b, 0, 0)
			}(),
		},
		{
			name: "grad-points-inf",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 1) // radial (5 pts)
				for range 4 {
					b = appendTestFloat(b, 0.5)
				}
				b = appendTestFloat(b, math.Inf(-1))
				return append(b, 0, 0)
			}(),
		},
		{
			name: "grad-matrix-nan",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 1<<4) // hasMatrix
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = appendTestFloat(b, math.NaN())
				for range 5 {
					b = appendTestFloat(b, 0)
				}
				return append(b, 0, 0)
			}(),
		},
		{
			name: "grad-matrix-inf",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 1<<4) // hasMatrix
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				for range 5 {
					b = appendTestFloat(b, 1)
				}
				b = appendTestFloat(b, math.Inf(1))
				return append(b, 0, 0)
			}(),
		},
		{
			name: "grad-bounds-nan",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 1<<5) // hasBounds
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, math.NaN())
				b = appendTestFloat(b, 10)
				b = appendTestFloat(b, 10)
				return append(b, 0, 0)
			}(),
		},
		{
			name: "grad-bounds-inf",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 1<<5) // hasBounds
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, math.Inf(1))
				b = appendTestFloat(b, 10)
				return append(b, 0, 0)
			}(),
		},
		{
			name: "attr-namespaced-empty-space",
			// elem 0: hasAttrs, tag="use"(10), parent=0, nAttrs=1, v3AttrNamespaced(90), literal "" space(0,0), local="href"(59), val="#a"
			data: func() []byte {
				b := makeV3Header(0)
				b = append(b, 1, 1, 10, 0, 1, 90, 0, 0, 59)
				return appendTestStr(b, "#a")
			}(),
		},
		{
			name: "attr-namespaced-out-of-range-space-dict",
			data: func() []byte {
				b := makeV3Header(0)
				b = append(b, 1, 1, 10, 0, 1, 90, 99, 59)
				return appendTestStr(b, "#a")
			}(),
		},
		{
			name: "attr-out-of-range-dict",
			data: func() []byte {
				b := makeV3Header(0)
				b = append(b, 1, 1, 10, 0, 1, 91) // > v3AttrNamespaced(90)
				return appendTestStr(b, "#a")
			}(),
		},
		{
			name: "unknown-header-flag-bit",
			data: append(makeV3Header(0x08), 0),
		},
		{
			name: "hasGrads-flag-with-zero-grads",
			data: append(makeV3Header(1<<0), 0, 0),
		},
		{
			name: "huge-grad-count-no-oom",
			data: append(makeV3Header(1<<0), 0xff, 0xff, 0xff, 0xff, 0x0f),
		},
		{
			name: "grad-unknown-flag-bit",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1) // 1 grad
				b = appendTestStr(b, "g")
				b = append(b, 0x40) // reserved bit 6
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 0, 0) // 0 stops, 0 elems
				return b
			}(),
		},
		{
			name: "grad-invalid-spread-3",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 3<<1) // spread = 3 (invalid)
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 0, 0)
				return b
			}(),
		},
		{
			name: "grad-duplicate-id",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 2)
				for range 2 {
					b = appendTestStr(b, "g")
					b = append(b, 0)
					for range 4 {
						b = appendTestFloat(b, 0)
					}
					b = append(b, 0)
				}
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "grad-unsorted-ids",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 2)
				for _, id := range []string{"b", "a"} {
					b = appendTestStr(b, id)
					b = append(b, 0)
					for range 4 {
						b = appendTestFloat(b, 0)
					}
					b = append(b, 0)
				}
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "grad-invalid-stop-color-kind",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 0)
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 1, 3) // 1 stop, colorKind=3 (invalid)
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, 1)
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "grad-non-monotonic-stop-offset",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 0)
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 2) // 2 stops
				b = append(b, 0)
				b = appendTestFloat(b, 0.8)
				b = appendTestFloat(b, 1)
				b = append(b, 0)
				b = appendTestFloat(b, 0.2) // decreasing!
				b = appendTestFloat(b, 1)
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "grad-nan-stop-offset",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 0)
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 1, 0)
				b = appendTestFloat(b, math.NaN())
				b = appendTestFloat(b, 1)
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "grad-inf-stop-opacity",
			data: func() []byte {
				b := makeV3Header(1 << 0)
				b = append(b, 1)
				b = appendTestStr(b, "g")
				b = append(b, 0)
				for range 4 {
					b = appendTestFloat(b, 0)
				}
				b = append(b, 1, 0)
				b = appendTestFloat(b, 0)
				b = appendTestFloat(b, math.Inf(1))
				b = append(b, 0)
				return b
			}(),
		},
		{
			name: "huge-elem-count-no-oom",
			data: append(makeV3Header(0), 0xff, 0xff, 0xff, 0xff, 0x0f),
		},
		{
			name: "elem-unknown-flag",
			data: append(makeV3Header(0), 1, 0x04, 1, 0), // 1 elem, flag=0x04, tag="svg"(1), parent=-1(0)
		},
		{
			name: "elem-empty-tag",
			data: append(makeV3Header(0), 1, 0, 0, 0, 0), // 1 elem, flag=0, tag=literal "", parent=0
		},
		{
			name: "elem-out-of-range-tag-dict",
			data: append(makeV3Header(0), 1, 0, 99, 0),
		},
		{
			name: "elem-self-parent-cycle",
			data: append(makeV3Header(0), 1, 0, 1, 1), // elem 0 claims parentPlusOne=1 (elem 0 itself!)
		},
		{
			name: "elem-forward-parent",
			data: append(makeV3Header(0), 2, 0, 1, 2, 0, 2, 0), // elem 0 claims parent=elem 1
		},
		{
			name: "elem-hasPath-on-non-path-tag",
			// elem 0: eflags=v3ElemHasPath(2), tag="rect"(4), parent=0, path=[PathClose]
			data: append(makeV3Header(0), 1, 2, 4, 0, 1, 8),
		},
		{
			name: "elem-hasPath-empty-path",
			// elem 0: eflags=v3ElemHasPath(2), tag="path"(3), parent=0, path len=0
			data: append(makeV3Header(0), 1, 2, 3, 0, 0),
		},
		{
			name: "elem-hasPath-invalid-command",
			// elem 0: eflags=v3ElemHasPath(2), tag="path"(3), parent=0, path=[99]
			data: append(makeV3Header(0), 1, 2, 3, 0, 1, 198, 1),
		},
		{
			name: "elem-hasAttrs-with-zero-attrs",
			// elem 0: eflags=v3ElemHasAttrs(1), tag="svg"(1), parent=0, nAttrs=0
			data: append(makeV3Header(0), 1, 1, 1, 0, 0),
		},
		{
			name: "elem-deep-tree-exceeds-maxNestingDepth",
			data: func() []byte {
				const depth = 257
				b := makeV3Header(0)
				b = binary.AppendUvarint(b, depth)
				for i := range depth {
					b = append(b, 0, 2) // flag=0, tag="g"(2)
					b = binary.AppendUvarint(b, uint64(i))
				}
				return b
			}(),
			wantErr: svgx.ErrNestingDepth,
		},
		{
			name: "hasStyles-zero-count",
			data: append(makeV3Header(1<<1), 0, 0), // 0 elems, 0 styles
		},
		{
			name: "hasStyles-empty-css-string",
			data: append(makeV3Header(1<<1), 0, 1, 0), // 0 elems, 1 style, len=0
		},
		{
			name: "hasSMIL-zero-count",
			data: append(makeV3Header(1<<2), 0, 0), // 0 elems, 0 smil
		},
		{
			name: "hasSMIL-non-smil-tag",
			// 1 elem (svg), 1 SMIL with tag="rect"(4)
			data: append(makeV3Header(1<<2), 1, 0, 1, 0, 1, 0, 4, 1),
		},
		{
			name: "hasSMIL-parent-out-of-range",
			// 1 elem (svg), 1 SMIL tag="set"(22) with parentPlusOne=2 (> nElems=1)
			data: append(makeV3Header(1<<2), 1, 0, 1, 0, 1, 0, 22, 2),
		},
		{
			name: "hasSMIL-unknown-flags",
			data: append(makeV3Header(1<<2), 1, 0, 1, 0, 1, 0x04, 22, 1),
		},
		{
			name: "crafted-quadratic-use-expansion-bomb",
			data: func() []byte {
				// 1 <svg>, 1 <defs>, 1 <g id="a"> containing 300 <rect/>, plus 300 <use href="#a"/> -> 90,000 expansions > 65,536!
				const n = 300
				nElems := 3 + n + n
				b := makeV3Header(0)
				b = binary.AppendUvarint(b, uint64(nElems))
				// elem 0: <svg>
				b = append(b, 0, 1, 0)
				// elem 1: <defs> (parent 0 -> 1)
				b = append(b, 0, 11, 1)
				// elem 2: <g id="a"> (parent 1 -> 2)
				b = append(b, 1, 2, 2, 1, 1) // hasAttrs, tag="g"(2), parentPlusOne=2, nAttrs=1, attr="id"(1)
				b = appendTestStr(b, "a")
				// elems 3..3+n-1: <rect/> (parent 2 -> 3)
				for range n {
					b = append(b, 0, 4, 3)
				}
				// elems 3+n..3+2n-1: <use href="#a"/> (parent 0 -> 1)
				for range n {
					b = append(b, 1, 10, 1, 1, 0) // hasAttrs, tag="use"(10), parentPlusOne=1, nAttrs=1, literal attr name
					b = appendTestStr(b, "href")
					b = appendTestStr(b, "#a")
				}
				return b
			}(),
			wantErr: svgx.ErrExpansionLimit,
		},
		{
			name: "crafted-deep-use-chain",
			data: func() []byte {
				// <svg><defs><rect id="u0"/> <g id="u1"><use href="#u0"/></g> ... </defs><use href="#u260"/></svg>
				const chain = 260
				nElems := 2 + 1 + 2*chain + 1
				b := makeV3Header(0)
				b = binary.AppendUvarint(b, uint64(nElems))
				// elem 0: <svg>
				b = append(b, 0, 1, 0)
				// elem 1: <defs> (parent 0 -> 1)
				b = append(b, 0, 11, 1)
				// elem 2: <rect id="u0"/> (parent 1 -> 2)
				b = append(b, 1, 4, 2, 1, 1)
				b = appendTestStr(b, "u0")
				nextIdx := 3
				for k := 1; k <= chain; k++ {
					gIdx := nextIdx
					nextIdx++
					// <g id="uK"> (parent 1 -> 2)
					b = append(b, 1, 2, 2, 1, 1)
					b = appendTestStr(b, fmt.Sprintf("u%d", k))
					// <use href="#u(K-1)"/> (parent gIdx -> gIdx+1)
					nextIdx++
					b = append(b, 1, 10)
					b = binary.AppendUvarint(b, uint64(gIdx+1))
					b = append(b, 1, 0)
					b = appendTestStr(b, "href")
					b = appendTestStr(b, fmt.Sprintf("#u%d", k-1))
				}
				// root <use href="#u260"/> (parent 0 -> 1)
				b = append(b, 1, 10, 1, 1, 0)
				b = appendTestStr(b, "href")
				b = appendTestStr(b, fmt.Sprintf("#u%d", chain))
				return b
			}(),
			wantErr: svgx.ErrNestingDepth,
		},
	}

	for _, tc := range crafted {
		t.Run(tc.name, func(t *testing.T) {
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			var d svgx.Document
			err := d.UnmarshalBinary(tc.data)
			runtime.ReadMemStats(&m1)
			if err == nil {
				t.Fatalf("UnmarshalBinary accepted crafted input %q", tc.name)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("UnmarshalBinary error = %v, want %v", err, tc.wantErr)
			}
			if alloc := m1.TotalAlloc - m0.TotalAlloc; alloc > 4*1024*1024 {
				t.Errorf("crafted %q allocated %d bytes (> 4 MiB)", tc.name, alloc)
			}
		})
	}
}

func TestBinaryV3EmptyAndZeroPathDocument(t *testing.T) {
	// Valid v3 blob with 0 elements must decode, draw, and re-marshal cleanly.
	emptyV3 := append(makeV3Header(0), 0)
	var d svgx.Document
	if err := d.UnmarshalBinary(emptyV3); err != nil {
		t.Fatalf("UnmarshalBinary empty v3: %v", err)
	}
	dst := drawInto(&d, image.Rect(0, 0, 16, 16), svgx.Matrix{})
	for i, px := range dst.Pix {
		if px != 0 {
			t.Fatalf("non-zero pixel at %d on empty v3 doc", i)
		}
	}
	again, err := d.MarshalBinary()
	if err != nil {
		t.Fatalf("re-MarshalBinary empty v3: %v", err)
	}
	if !bytes.Equal(again, emptyV3) {
		t.Errorf("empty v3 re-marshal mismatch: got %x, want %x", again, emptyV3)
	}

	// Valid SVG with custom non-dict attribute name (e.g. data-custom-attr) round-trips cleanly.
	customSrc := svgDoc("0 0 20 20", `<rect id="x" data-custom-attr="hello" width="10" height="10" fill="#123"/>`)
	doc := parse(t, customSrc)
	bin, err := doc.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if bin[0] != 3 {
		t.Fatalf("version = %d, want 3", bin[0])
	}
	var round svgx.Document
	if err := round.UnmarshalBinary(bin); err != nil {
		t.Fatal(err)
	}
	rebin, err := round.MarshalBinary()
	if err != nil || !bytes.Equal(rebin, bin) {
		t.Fatalf("custom-attr round-trip mismatch: err=%v", err)
	}
	if !strings.Contains(string(bin), "data-custom-attr") {
		t.Errorf("expected custom attribute name to be preserved in v3 binary")
	}
}

func TestBinaryV1AndV2BackwardCompat(t *testing.T) {
	// Hardcoded v1 blob: viewBox(0,0,10,10), 1 path (fill=#ff0000ff, opacity=1, NonZero, rect 0..10).
	var v1 []byte
	v1 = append(v1, 1) // version 1
	for _, f := range []float64{0, 0, 10, 10} {
		v1 = appendTestFloat(v1, f)
	}
	v1 = append(v1, 1)                // 1 path
	v1 = append(v1, 1|4)              // binaryFill | binaryNonZero
	v1 = append(v1, 0xff, 0, 0, 0xff) // red
	v1 = appendTestFloat(v1, 1)       // FillOpacity = 1
	// Path: MoveTo(0,0), LineTo(10,0), LineTo(10,10), LineTo(0,10), Close
	pathOps := []int64{0, 0, 0, 1, 640, 0, 1, 640, 640, 1, 0, 640, 4}
	v1 = binary.AppendUvarint(v1, uint64(len(pathOps)))
	for _, op := range pathOps {
		v1 = binary.AppendVarint(v1, op)
	}

	var d1 svgx.Document
	if err := d1.UnmarshalBinary(v1); err != nil {
		t.Fatalf("UnmarshalBinary v1 golden: %v", err)
	}
	if d1.UsesCurrentColor() || d1.Animated() {
		t.Errorf("v1 golden metadata unexpected: cc=%v anim=%v", d1.UsesCurrentColor(), d1.Animated())
	}
	img1 := drawInto(&d1, image.Rect(0, 0, 10, 10), svgx.Matrix{})
	if got := img1.RGBAAt(5, 5); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("v1 golden pixel(5,5) = %v, want opaque red", got)
	}
	re1, err := d1.MarshalBinary()
	if err != nil || !bytes.Equal(re1, v1) {
		t.Errorf("v1 golden re-marshal mismatch (err=%v)", err)
	}

	// Hardcoded v2 blob: viewBox(0,0,10,10), 1 path (fill=currentColor, opacity=1, NonZero, rect 0..10).
	var v2 []byte
	v2 = append(v2, 2) // version 2
	for _, f := range []float64{0, 0, 10, 10} {
		v2 = appendTestFloat(v2, f)
	}
	v2 = append(v2, 1)          // 1 path
	v2 = append(v2, 32|4)       // binaryFillCurrent | binaryNonZero
	v2 = appendTestFloat(v2, 1) // FillOpacity = 1
	v2 = binary.AppendUvarint(v2, uint64(len(pathOps)))
	for _, op := range pathOps {
		v2 = binary.AppendVarint(v2, op)
	}

	var d2 svgx.Document
	if err := d2.UnmarshalBinary(v2); err != nil {
		t.Fatalf("UnmarshalBinary v2 golden: %v", err)
	}
	if !d2.UsesCurrentColor() || d2.Animated() {
		t.Errorf("v2 golden metadata unexpected: cc=%v anim=%v", d2.UsesCurrentColor(), d2.Animated())
	}
	img2 := drawOpts(&d2, image.Rect(0, 0, 10, 10), svgx.Matrix{}, &svgx.DrawOptions{
		CurrentColor: color.NRGBA{0, 0, 255, 255},
	})
	if got := img2.RGBAAt(5, 5); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("v2 golden pixel(5,5) = %v, want opaque blue", got)
	}
	re2, err := d2.MarshalBinary()
	if err != nil || !bytes.Equal(re2, v2) {
		t.Errorf("v2 golden re-marshal mismatch (err=%v)", err)
	}
}

func TestBinaryV3AttributeNamespacePreservation(t *testing.T) {
	// Tests SVG 2 precedence when both xlink:href and unprefixed href appear on the
	// same <use> and <animate> elements, CSS [xlink|href] vs [href] selectors, and
	// custom XML namespace attributes.
	const src = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:ns="http://example.com/ns" viewBox="0 0 40 40">
<style>
  use[xlink|href="#a"] { stroke: #00ff00; stroke-width: 4; }
  use[href="#b"] { fill-opacity: 0.5; }
</style>
<defs>
  <rect id="a" x="2" y="2" width="16" height="16" fill="#ff0000"/>
  <rect id="b" x="2" y="2" width="16" height="16" fill="#0000ff"/>
</defs>
<use id="u" xlink:href="#a" href="#b" ns:flag="yes"/>
<rect id="u1" x="22" y="2" width="16" height="16" fill="#ff0000"/>
<rect id="u2" x="22" y="22" width="16" height="16" fill="#00ff00"/>
<animate xlink:href="#u1" href="#u2" attributeName="opacity" from="1" to="0" dur="1s" fill="freeze"/>
</svg>`

	orig := parse(t, src)
	data, err := orig.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary: %v", err)
	}
	if data[0] != 3 {
		t.Fatalf("version = %d, want 3", data[0])
	}
	var back svgx.Document
	if err := back.UnmarshalBinary(data); err != nil {
		t.Fatalf("UnmarshalBinary: %v", err)
	}

	bounds := image.Rect(0, 0, 40, 40)
	// 1. Static render: <use xlink:href="#a" href="#b"/> must render #b (blue at 0.5 fill-opacity, green stroke), NOT #a (red).
	wantStatic := drawInto(orig, bounds, svgx.Matrix{})
	gotStatic := drawInto(&back, bounds, svgx.Matrix{})
	if !bytes.Equal(wantStatic.Pix, gotStatic.Pix) {
		t.Fatalf("static pixels differ after v3 round-trip")
	}
	// Center of rect at (10,10) must be semi-transparent blue (B>0, R==0), proving href="#b" won and [href="#b"] matched.
	center := gotStatic.RGBAAt(10, 10)
	if center.B == 0 || center.R != 0 || center.A >= 200 {
		t.Errorf("use center pixel(10,10) = %v, want semi-transparent blue (href=#b + CSS [href])", center)
	}
	// Stroke border of rect at (2,10) must have green from CSS [xlink|href="#a"].
	border := gotStatic.RGBAAt(2, 10)
	if border.G < 200 {
		t.Errorf("use border pixel(2,10) = %v, want green stroke from CSS [xlink|href=\"#a\"]", border)
	}

	// 2. Animated render at t=1s: <animate xlink:href="#u1" href="#u2"/> must fade #u2 to 0 while #u1 stays opaque red.
	opts := &svgx.DrawOptions{Time: time.Second}
	wantAnim := drawOpts(orig, bounds, svgx.Matrix{}, opts)
	gotAnim := drawOpts(&back, bounds, svgx.Matrix{}, opts)
	if !bytes.Equal(wantAnim.Pix, gotAnim.Pix) {
		t.Fatalf("animated pixels at t=1s differ after v3 round-trip")
	}
	if px := gotAnim.RGBAAt(30, 10); px != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("#u1 pixel(30,10) at t=1s = %v, want opaque red (unaffected by animate)", px)
	}
	if px := gotAnim.RGBAAt(30, 30); px.A != 0 {
		t.Errorf("#u2 pixel(30,30) at t=1s = %v, want transparent (animated by href=#u2)", px)
	}

	// 3. Deterministic round-trip (custom namespace URI preserved too).
	again, err := back.MarshalBinary()
	if err != nil || !bytes.Equal(again, data) {
		t.Fatalf("re-MarshalBinary mismatch (err=%v)", err)
	}
	if !strings.Contains(string(data), "http://example.com/ns") {
		t.Errorf("expected custom namespace URI to be preserved in v3 binary")
	}
}

func TestBinaryV3GoldenCorpusRoundTrip(t *testing.T) {
	views := []goldenView{goldenViews[1], goldenViews[6], goldenViews[7]} // s64, min, rot
	for _, gd := range goldenDocs {
		t.Run(gd.name, func(t *testing.T) {
			orig := parse(t, gd.src)
			data, err := orig.MarshalBinary()
			if err != nil {
				t.Fatalf("MarshalBinary(%s): %v", gd.name, err)
			}
			var back svgx.Document
			if err := back.UnmarshalBinary(data); err != nil {
				t.Fatalf("UnmarshalBinary(%s): %v", gd.name, err)
			}
			for _, v := range views {
				m := v.transform()
				want := image.NewRGBA(v.bounds)
				got := image.NewRGBA(v.bounds)
				if err := orig.DrawErr(want, m); err != nil {
					t.Fatalf("%s/%s orig DrawErr: %v", gd.name, v.name, err)
				}
				if err := back.DrawErr(got, m); err != nil {
					t.Fatalf("%s/%s back DrawErr: %v", gd.name, v.name, err)
				}
				if !bytes.Equal(want.Pix, got.Pix) {
					t.Errorf("%s/%s pixels differ after binary round-trip (v%d)", gd.name, v.name, data[0])
				}
			}
			again, err := back.MarshalBinary()
			if err != nil || !bytes.Equal(again, data) {
				t.Errorf("%s: re-MarshalBinary mismatch (err=%v)", gd.name, err)
			}
		})
	}
}

// Whatever bytes it is given, UnmarshalBinary returns a document that can
// be drawn and re-marshaled, or an error.
func FuzzUnmarshalBinary(f *testing.F) {
	seeds := append([]string(nil), binaryDocs...)
	seeds = append(seeds,
		svgDoc("0 0 24 24", `<rect x="2" y="2" width="10" height="10" fill="currentColor"/>`),
		svgDoc("0 0 24 24", `<defs><linearGradient id="g"><stop offset="0" stop-color="#f00"/><stop offset="1" stop-color="currentColor"/></linearGradient></defs><rect id="r" width="20" height="20" fill="url(#g)"/>`),
		svgDoc("0 0 24 24", `<defs><clipPath id="c"><rect width="12" height="12"/><circle cx="12" cy="12" r="8"/></clipPath><mask id="m"><rect width="20" height="20" fill="#fff"/></mask></defs><g id="g1" opacity="0.5" clip-path="url(#c)" mask="url(#m)"><path d="M2 2 L20 20" stroke="#000"/></g>`),
		svgDoc("0 0 24 24", `<style>.a{fill:#f00}@keyframes k{0%{opacity:0}100%{opacity:1}}.a{animation:k 1s infinite}</style><rect id="r" class="a" width="10" height="10"><animate attributeName="x" from="0" to="10" dur="1s"/></rect>`),
	)
	for _, src := range seeds {
		d, err := svgx.Parse(bytes.NewReader([]byte(src)))
		if err != nil {
			f.Fatal(err)
		}
		data, err := d.MarshalBinary()
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte{3, 0})
	f.Add(append(makeV3Header(0), 0))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<12 {
			return
		}
		var d svgx.Document
		if d.UnmarshalBinary(data) != nil {
			return
		}
		var g svgx.Matrix
		g.Scale(2, 2)
		bounds := image.Rect(0, 0, 32, 32)
		dst := image.NewRGBA(bounds)
		_ = d.DrawErr(dst, g)
		_ = d.DrawWithErr(dst, g, &svgx.DrawOptions{
			Time:         500 * time.Millisecond,
			CurrentColor: color.NRGBA{255, 128, 0, 255},
		})
		_ = d.Animated()
		_ = d.Timeline()
		_, _ = d.NextChange(0)
		for _, id := range d.NodeIDs() {
			if n, ok := d.Node(id); ok {
				_, _ = n.LocalBounds()
			}
			_, _ = d.Bounds(id, nil)
		}
		if _, err := d.MarshalBinary(); err != nil {
			t.Fatalf("a form that was read cannot be written: %v", err)
		}
	})
}
