// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"
)

func TestCSSKeyframeCalcVarTransformAnimation(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" width="400" height="120" viewBox="0 0 400 120">
  <style>
    .file { opacity: 0; transform-box: fill-box; transform-origin: center; }
    .upper { transform: translate(100px, 60px); --mid: 60px, -20px; --exit: 120px, -40px; --spin: -1turn; }
    @keyframes bounce {
      0% { transform: translateX(200px); opacity: 1; }
      50% { transform: translate(0, 0) rotate(0turn) scale(1); opacity: 1; }
      75% { transform: translate(var(--mid)) rotate(var(--spin)) scale(.75); }
      100% { transform: translate(var(--exit)) rotate(calc(2 * var(--spin))) scale(.5); opacity: 0; }
    }
    @media (prefers-reduced-motion: no-preference) {
      .file { animation: bounce 2s linear var(--delay) infinite; }
    }
  </style>
  <g class="upper" style="--delay: -0.5s">
    <g id="item" class="file">
      <rect x="0" y="-10" width="40" height="20" fill="#ff0000"/>
    </g>
  </g>
</svg>`

	doc, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if diags := doc.Diagnostics(); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !doc.Animated() {
		t.Fatal("expected Animated() == true")
	}

	// t=0 -> elapsed=0.5s (25%): translateX(100px) -> rect x in [200, 240], y in [50, 70]
	b0, ok := doc.Bounds("item", &DrawOptions{Time: 0})
	if !ok {
		t.Fatal("expected item bounds at t=0")
	}
	if math.Abs(b0.X-200) > 1 || math.Abs(b0.Y-50) > 1 || math.Abs(b0.W-40) > 1 || math.Abs(b0.H-20) > 1 {
		t.Fatalf("bounds at t=0 = %+v, want X=200 Y=50 W=40 H=20", b0)
	}

	// t=0.5s -> elapsed=1.0s (50%): translate(0, 0) -> rect x in [100, 140], y in [50, 70]
	b50, ok := doc.Bounds("item", &DrawOptions{Time: 500 * time.Millisecond})
	if !ok {
		t.Fatal("expected item bounds at t=500ms")
	}
	if math.Abs(b50.X-100) > 1 || math.Abs(b50.Y-50) > 1 {
		t.Fatalf("bounds at t=500ms = %+v, want X=100 Y=50", b50)
	}

	// t=0.75s -> elapsed=1.25s (62.5%, midpoint between 50% and 75%):
	// translate(30, -10), rotate(-180deg) around center (20, 0), scale(0.875)
	// center stays at (100+20+30, 60+0-10) = (150, 50); size = (35, 17.5).
	bMid, ok := doc.Bounds("item", &DrawOptions{Time: 750 * time.Millisecond})
	if !ok {
		t.Fatal("expected item bounds at t=750ms")
	}
	if math.Abs((bMid.X+bMid.W/2)-150) > 1 || math.Abs((bMid.Y+bMid.H/2)-50) > 1 ||
		math.Abs(bMid.W-35) > 1 || math.Abs(bMid.H-17.5) > 1 {
		t.Fatalf("bounds at t=750ms = %+v, want centered at (150,50) size (35,17.5)", bMid)
	}

	// t=1.25s -> elapsed=1.75s (87.5%, midpoint between 75% and 100%):
	// translate(90, -30), rotate(-540deg), scale(0.625)
	// center at (100+20+90, 60-30) = (210, 30); size = (25, 12.5).
	bLate, ok := doc.Bounds("item", &DrawOptions{Time: 1250 * time.Millisecond})
	if !ok {
		t.Fatal("expected item bounds at t=1250ms")
	}
	if math.Abs((bLate.X+bLate.W/2)-210) > 1 || math.Abs((bLate.Y+bLate.H/2)-30) > 1 ||
		math.Abs(bLate.W-25) > 1 || math.Abs(bLate.H-12.5) > 1 {
		t.Fatalf("bounds at t=1250ms = %+v, want centered at (210,30) size (25,12.5)", bLate)
	}

	// Verify Motion layers compose identically to Document.Draw across timestamps.
	m, err := doc.Motion(0, nil)
	if err != nil {
		t.Fatalf("Motion failed: %v", err)
	}
	for _, ts := range []time.Duration{0, 500 * time.Millisecond, 625 * time.Millisecond, 1000 * time.Millisecond, 1250 * time.Millisecond} {
		opts := &DrawOptions{Time: ts}
		want := image.NewRGBA(image.Rect(0, 0, 400, 400))
		if err := doc.Draw(want, doc.FitMatrix(400, 120), opts); err != nil {
			t.Fatal(err)
		}
		got := composeMotion(t, m, doc.FitMatrix(400, 120), opts, 400)
		if diff := maxDiff(got, want); diff > 3 {
			t.Errorf("Motion vs Draw max diff at %v = %d", ts, diff)
		}
	}

	// Verify binary Marshal/Unmarshal preserves the calc() keyframe animation.
	bin, err := doc.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary failed: %v", err)
	}
	var doc2 Document
	if err := doc2.UnmarshalBinary(bin); err != nil {
		t.Fatalf("UnmarshalBinary failed: %v", err)
	}
	img1 := image.NewRGBA(image.Rect(0, 0, 400, 120))
	img2 := image.NewRGBA(image.Rect(0, 0, 400, 120))
	opts := &DrawOptions{Time: 750 * time.Millisecond}
	_ = doc.Draw(img1, doc.FitMatrix(400, 120), opts)
	_ = doc2.Draw(img2, doc2.FitMatrix(400, 120), opts)
	if diff := maxDiff(img1, img2); diff != 0 {
		t.Errorf("binary roundtrip pixel diff = %d, want 0", diff)
	}
}

func TestStaticCSSTransformCalc(t *testing.T) {
	// Exercises static CSS transform, individual rotate/scale properties, and transform-origin with calc().
	const src = `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" viewBox="0 0 100 100">
  <style>
    #a { transform: translate(calc(50% + 10px), calc(2 * 10px)); }
    #b { rotate: calc(2 * 45deg); scale: calc(1 / 2); transform-origin: calc(20px + 30px) calc(10px + 40px); }
  </style>
  <rect id="a" x="0" y="0" width="10" height="10" fill="red"/>
  <rect id="b" x="50" y="50" width="20" height="10" fill="blue"/>
</svg>`
	doc, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	ba, ok := doc.Bounds("a", nil)
	if !ok {
		t.Fatal("missing bounds for #a")
	}
	// 50% of 100 + 10 = 60, 2 * 10 = 20
	if math.Abs(ba.X-60) > 0.5 || math.Abs(ba.Y-20) > 0.5 {
		t.Errorf("#a bounds = %+v, want X=60 Y=20", ba)
	}

	bb, ok := doc.Bounds("b", nil)
	if !ok {
		t.Fatal("missing bounds for #b")
	}
	// Origin (50, 50), rect [50..70]x[50..60] rotated +90deg and scaled 0.5 around (50,50) -> [45..50]x[50..60]
	if math.Abs(bb.X-45) > 0.5 || math.Abs(bb.Y-50) > 0.5 || math.Abs(bb.W-5) > 0.5 || math.Abs(bb.H-10) > 0.5 {
		t.Errorf("#b bounds = %+v, want X=45 Y=50 W=5 H=10", bb)
	}

	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	if err := doc.Draw(img, doc.FitMatrix(100, 100), nil); err != nil {
		t.Fatal(err)
	}
	gotRed := img.RGBAAt(65, 25)
	if gotRed != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("pixel (65,25) = %v, want red", gotRed)
	}
	gotBlue := img.RGBAAt(47, 55)
	if gotBlue != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("pixel (47,55) = %v, want blue", gotBlue)
	}
}

func TestParseOptionsColorSchemeAndReducedMotion(t *testing.T) {
	const src = `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="40" viewBox="0 0 100 40">
  <style>
    svg { color: #161b22; fill: currentColor; }
    @media (prefers-color-scheme: dark) {
      svg { color: #f0f6fc; }
      #badge { fill: #58a6ff; }
    }
    @keyframes slide {
      from { transform: translateX(0px); }
      to { transform: translateX(40px); }
    }
    @media (prefers-reduced-motion: no-preference) {
      #mover { animation: slide 1s linear infinite; }
    }
    @media (prefers-reduced-motion: reduce) {
      #mover { fill: #22aa44; }
    }
  </style>
  <style media="(prefers-color-scheme: dark)">
    #mediaTag { fill: #ffaa00; }
  </style>
  <rect id="fg" x="0" y="0" width="20" height="40"/>
  <rect id="badge" x="25" y="0" width="20" height="40" fill="#0969da"/>
  <rect id="mediaTag" x="50" y="0" width="20" height="40" fill="#888888"/>
  <rect id="mover" x="75" y="0" width="20" height="40" fill="#cc0000"/>
</svg>`

	renderPixel := func(d *Document, x, y int, tm time.Duration) color.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 100, 40))
		if err := d.Draw(img, d.FitMatrix(100, 40), &DrawOptions{Time: tm}); err != nil {
			t.Fatal(err)
		}
		return img.RGBAAt(x, y)
	}

	// Default (light + no-preference):
	lightDoc, err := ParseWithOptions(strings.NewReader(src), nil)
	if err != nil {
		t.Fatalf("Parse light failed: %v", err)
	}
	if !lightDoc.Animated() {
		t.Error("expected lightDoc.Animated() == true")
	}
	if got := renderPixel(lightDoc, 10, 20, 0); got != (color.RGBA{0x16, 0x1b, 0x22, 0xff}) {
		t.Errorf("light #fg = %v, want #161b22", got)
	}
	if got := renderPixel(lightDoc, 35, 20, 0); got != (color.RGBA{0x09, 0x69, 0xda, 0xff}) {
		t.Errorf("light #badge = %v, want #0969da", got)
	}
	if got := renderPixel(lightDoc, 60, 20, 0); got != (color.RGBA{0x88, 0x88, 0x88, 0xff}) {
		t.Errorf("light #mediaTag = %v, want #888888", got)
	}
	if b, ok := lightDoc.Bounds("mover", &DrawOptions{Time: 500 * time.Millisecond}); !ok || math.Abs(b.X-95) > 0.5 {
		t.Errorf("light #mover bounds at 500ms = %+v (ok=%v), want X=95", b, ok)
	}

	// Dark + ReducedMotion:
	darkReducedDoc, err := ParseWithOptions(strings.NewReader(src), &ParseOptions{
		ColorScheme:   ColorSchemeDark,
		ReducedMotion: true,
	})
	if err != nil {
		t.Fatalf("Parse dark+reduced failed: %v", err)
	}
	if darkReducedDoc.Animated() {
		t.Error("expected darkReducedDoc.Animated() == false when ReducedMotion is true")
	}
	if got := renderPixel(darkReducedDoc, 10, 20, 0); got != (color.RGBA{0xf0, 0xf6, 0xfc, 0xff}) {
		t.Errorf("dark #fg = %v, want #f0f6fc", got)
	}
	if got := renderPixel(darkReducedDoc, 35, 20, 0); got != (color.RGBA{0x58, 0xa6, 0xff, 0xff}) {
		t.Errorf("dark #badge = %v, want #58a6ff", got)
	}
	if got := renderPixel(darkReducedDoc, 60, 20, 0); got != (color.RGBA{0xff, 0xaa, 0x00, 0xff}) {
		t.Errorf("dark #mediaTag (<style media>) = %v, want #ffaa00", got)
	}
	if got := renderPixel(darkReducedDoc, 85, 20, 500*time.Millisecond); got != (color.RGBA{0x22, 0xaa, 0x44, 0xff}) {
		t.Errorf("reduced-motion #mover = %v, want #22aa44", got)
	}
	if b, ok := darkReducedDoc.Bounds("mover", &DrawOptions{Time: 500 * time.Millisecond}); !ok || math.Abs(b.X-75) > 0.5 {
		t.Errorf("reduced-motion #mover bounds at 500ms = %+v (ok=%v), want static X=75", b, ok)
	}
}
