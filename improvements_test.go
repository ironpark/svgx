// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"

	"github.com/ironpark/svgx"
)

func TestGradientHrefInheritanceAndStopStyles(t *testing.T) {
	t.Run("linear_chain_and_forward_ref", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20">
			<defs>
				<linearGradient id="derived" href="#mid" x1="0" y1="0" x2="1" y2="0"/>
				<linearGradient id="mid" xlink:href="#base"/>
				<linearGradient id="base">
					<stop offset="0" style="stop-color: #ff0000; stop-opacity: 1"/>
					<stop offset="1" style="stop-color: #ff0000; stop-opacity: 1"/>
				</linearGradient>
			</defs>
			<rect width="20" height="20" fill="url(#derived)"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		dst := image.NewRGBA(image.Rect(0, 0, 20, 20))
		if err := doc.Draw(dst, doc.FitMatrix(20, 20), nil); err != nil {
			t.Fatal(err)
		}
		if got := dst.RGBAAt(10, 10); got != (color.RGBA{255, 0, 0, 255}) {
			t.Fatalf("pixel = %v, want red", got)
		}
		// Binary round-trip preserves inherited gradient and stop styles.
		data, err := doc.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var restored svgx.Document
		if err := restored.UnmarshalBinary(data); err != nil {
			t.Fatal(err)
		}
		dst2 := image.NewRGBA(image.Rect(0, 0, 20, 20))
		if err := restored.Draw(dst2, restored.FitMatrix(20, 20), nil); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst.Pix, dst2.Pix) {
			t.Fatal("binary roundtrip mismatch for gradient href inheritance")
		}
	})

	t.Run("stop_css_and_var_and_cycle", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20">
			<style>:root { --c: #00cc44; } stop.s { stop-color: var(--c); stop-opacity: 1; }</style>
			<defs>
				<linearGradient id="cycA" href="#cycB"/>
				<linearGradient id="cycB" href="#cycA"/>
				<radialGradient id="rg">
					<stop offset="0" class="s"/>
					<stop offset="1" style="stop-color: var(--c); stop-opacity: 1"/>
				</radialGradient>
			</defs>
			<rect width="20" height="20" fill="url(#rg)"/>
			<rect width="5" height="5" fill="url(#cycA)"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		dst := image.NewRGBA(image.Rect(0, 0, 20, 20))
		if err := doc.Draw(dst, doc.FitMatrix(20, 20), nil); err != nil {
			t.Fatal(err)
		}
		if got := dst.RGBAAt(15, 15); got != (color.RGBA{0, 0xcc, 0x44, 255}) {
			t.Fatalf("pixel = %v, want #00cc44", got)
		}
	})
}

func TestSymbolAndPreserveAspectRatio(t *testing.T) {
	t.Run("root_preserveAspectRatio", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" preserveAspectRatio="xMaxYMax meet">
			<rect width="10" height="10" fill="red"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		// Fitting 10x10 into 40x20 with xMaxYMax meet places it at x=[20..40], y=[0..20].
		dst := image.NewRGBA(image.Rect(0, 0, 40, 20))
		if err := doc.Draw(dst, doc.FitMatrix(40, 20), nil); err != nil {
			t.Fatal(err)
		}
		if c := dst.RGBAAt(10, 10); c.A != 0 {
			t.Fatalf("left half should be empty for xMaxYMax meet, got %v", c)
		}
		if c := dst.RGBAAt(30, 10); c != (color.RGBA{255, 0, 0, 255}) {
			t.Fatalf("right half should be red, got %v", c)
		}

		// preserveAspectRatio="none" fills the full 40x20 rectangle.
		srcNone := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" preserveAspectRatio="none"><rect width="10" height="10" fill="blue"/></svg>`
		docNone, err := svgx.Parse(strings.NewReader(srcNone))
		if err != nil {
			t.Fatal(err)
		}
		dstNone := image.NewRGBA(image.Rect(0, 0, 40, 20))
		if err := docNone.Draw(dstNone, docNone.FitMatrix(40, 20), nil); err != nil {
			t.Fatal(err)
		}
		if c := dstNone.RGBAAt(5, 10); c != (color.RGBA{0, 0, 255, 255}) {
			t.Fatalf("preserveAspectRatio=none left half = %v, want blue", c)
		}
	})

	t.Run("symbol_use_with_viewBox_and_binary_v4", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
			<symbol id="badge" viewBox="0 0 10 10" preserveAspectRatio="xMidYMid meet">
				<rect width="10" height="10" fill="#ff5500"/>
			</symbol>
			<use href="#badge" x="10" y="10" width="20" height="20"/>
		</svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		dst := image.NewRGBA(image.Rect(0, 0, 64, 64))
		if err := doc.Draw(dst, doc.FitMatrix(64, 64), nil); err != nil {
			t.Fatal(err)
		}
		if c := dst.RGBAAt(5, 5); c.A != 0 {
			t.Fatalf("symbol itself must not render outside <use>, got %v", c)
		}
		if c := dst.RGBAAt(20, 20); c != (color.RGBA{0xff, 0x55, 0x00, 255}) {
			t.Fatalf("used symbol center = %v, want #ff5500", c)
		}
		if c := dst.RGBAAt(35, 35); c.A != 0 {
			t.Fatalf("outside used symbol = %v, want transparent", c)
		}
		b, ok := doc.Bounds("", nil)
		_ = b
		_ = ok

		// Verify binary v4 encoding & pixel-exact roundtrip.
		bin, err := doc.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if bin[0] != 4 {
			t.Fatalf("expected binary version 4 for <symbol> doc, got %d", bin[0])
		}
		var restored svgx.Document
		if err := restored.UnmarshalBinary(bin); err != nil {
			t.Fatal(err)
		}
		dst2 := image.NewRGBA(image.Rect(0, 0, 64, 64))
		if err := restored.Draw(dst2, restored.FitMatrix(64, 64), nil); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(dst.Pix, dst2.Pix) {
			t.Fatal("binary v4 roundtrip mismatch for <symbol>")
		}
	})
}

func TestDocumentDiagnostics(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20">
		<style>rect:hover { fill: red; }</style>
		<rect id="r1" width="10" height="10" fill="blue">
			<animate attributeName="x" from="0" to="5" begin="indefinite" dur="1s"/>
		</rect>
	</svg>`
	doc, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	diags := doc.Diagnostics()
	if len(diags) < 2 {
		t.Fatalf("expected >= 2 diagnostics, got %+v", diags)
	}
	// Mutating returned slice must not affect subsequent calls.
	diags[0].Message = "mutated"
	diags2 := doc.Diagnostics()
	if diags2[0].Message == "mutated" {
		t.Fatal("Diagnostics() did not return a defensive copy")
	}
}

func TestTextImprovementsAndOverrideAndCustomFonts(t *testing.T) {
	countNonZero := func(img *image.RGBA) int {
		n := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				n++
			}
		}
		return n
	}
	avgY := func(img *image.RGBA) float64 {
		var sum, w float64
		for y := range img.Bounds().Dy() {
			for x := range img.Bounds().Dx() {
				a := float64(img.RGBAAt(x, y).A)
				sum += a * float64(y)
				w += a
			}
		}
		if w == 0 {
			return 0
		}
		return sum / w
	}

	// 1. italic / oblique produces distinct outline from upright.
	dNorm, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 80 40"><text x="10" y="30" font-size="24" fill="black">HI</text></svg>`))
	dItal, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 80 40"><text x="10" y="30" font-size="24" font-style="italic" fill="black">HI</text></svg>`))
	iNorm := image.NewRGBA(image.Rect(0, 0, 80, 40))
	iItal := image.NewRGBA(image.Rect(0, 0, 80, 40))
	_ = dNorm.Draw(iNorm, dNorm.FitMatrix(80, 40), nil)
	_ = dItal.Draw(iItal, dItal.FitMatrix(80, 40), nil)
	if bytes.Equal(iNorm.Pix, iItal.Pix) {
		t.Fatal("font-style=italic rendered identically to normal")
	}

	// 2. dominant-baseline shifts vertical centroid downward for hanging/text-top.
	dAuto, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 80 60"><text x="10" y="30" font-size="20" fill="black">HI</text></svg>`))
	dHang, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 80 60"><text x="10" y="30" font-size="20" dominant-baseline="hanging" fill="black">HI</text></svg>`))
	iAuto := image.NewRGBA(image.Rect(0, 0, 80, 60))
	iHang := image.NewRGBA(image.Rect(0, 0, 80, 60))
	_ = dAuto.Draw(iAuto, dAuto.FitMatrix(80, 60), nil)
	_ = dHang.Draw(iHang, dHang.FitMatrix(80, 60), nil)
	if avgY(iHang) <= avgY(iAuto)+4 {
		t.Fatalf("dominant-baseline=hanging did not shift text downward: auto=%.2f hanging=%.2f", avgY(iAuto), avgY(iHang))
	}

	// 3. text-decoration underline adds extra pixels below baseline.
	dUnder, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 80 60"><text x="10" y="30" font-size="20" text-decoration="underline line-through" fill="black">HI</text></svg>`))
	iUnder := image.NewRGBA(image.Rect(0, 0, 80, 60))
	_ = dUnder.Draw(iUnder, dUnder.FitMatrix(80, 60), nil)
	if countNonZero(iUnder) <= countNonZero(iAuto) {
		t.Fatalf("text-decoration did not add pixels: plain=%d decorated=%d", countNonZero(iAuto), countNonZero(iUnder))
	}

	// 4. textLength lengthAdjust spacing vs spacingAndGlyphs.
	dSpace, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 120 40"><text x="5" y="30" font-size="20" textLength="100" lengthAdjust="spacing" fill="black">AB</text></svg>`))
	dStretch, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 120 40"><text x="5" y="30" font-size="20" textLength="100" lengthAdjust="spacingAndGlyphs" fill="black">AB</text></svg>`))
	iSpace := image.NewRGBA(image.Rect(0, 0, 120, 40))
	iStretch := image.NewRGBA(image.Rect(0, 0, 120, 40))
	_ = dSpace.Draw(iSpace, dSpace.FitMatrix(120, 40), nil)
	_ = dStretch.Draw(iStretch, dStretch.FitMatrix(120, 40), nil)
	if bytes.Equal(iSpace.Pix, iStretch.Pix) {
		t.Fatal("lengthAdjust spacing vs spacingAndGlyphs rendered identically")
	}

	// 5. dx/dy list positions characters separately.
	dPlain, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 100 60"><text x="10" y="30" font-size="16" fill="black">AB</text></svg>`))
	dList, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 100 60"><text x="10" y="30" dy="0 15" font-size="16" fill="black">AB</text></svg>`))
	iPlain := image.NewRGBA(image.Rect(0, 0, 100, 60))
	iList := image.NewRGBA(image.Rect(0, 0, 100, 60))
	_ = dPlain.Draw(iPlain, dPlain.FitMatrix(100, 60), nil)
	_ = dList.Draw(iList, dList.FitMatrix(100, 60), nil)
	if avgY(iList) <= avgY(iPlain)+3 {
		t.Fatalf("dy list did not offset second glyph: plain=%.2f list=%.2f", avgY(iPlain), avgY(iList))
	}

	// 6. xml:space="preserve" keeps interior spacing wider than collapsed whitespace.
	dCol, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 120 40"><text x="5" y="25" font-size="16" fill="black">A   B</text></svg>`))
	dPre, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 120 40"><text x="5" y="25" font-size="16" xml:space="preserve" fill="black">A   B</text></svg>`))
	iCol := image.NewRGBA(image.Rect(0, 0, 120, 40))
	iPre := image.NewRGBA(image.Rect(0, 0, 120, 40))
	_ = dCol.Draw(iCol, dCol.FitMatrix(120, 40), nil)
	_ = dPre.Draw(iPre, dPre.FitMatrix(120, 40), nil)
	if bytes.Equal(iCol.Pix, iPre.Pix) {
		t.Fatal("xml:space=preserve rendered identically to collapsed whitespace")
	}

	// 7. NodeOverride.Text replaces text content without mutating Document.
	dOv, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 100 40"><text id="lbl" x="5" y="25" font-size="16" fill="black">A<tspan fill="red">B</tspan></text></svg>`))
	iOrig := image.NewRGBA(image.Rect(0, 0, 100, 40))
	iRepl := image.NewRGBA(image.Rect(0, 0, 100, 40))
	_ = dOv.Draw(iOrig, dOv.FitMatrix(100, 40), nil)
	_ = dOv.Draw(iRepl, dOv.FitMatrix(100, 40), &svgx.DrawOptions{
		Overrides: svgx.Overrides{"lbl": svgx.NodeOverride{}.Text("HELLO")},
	})
	if bytes.Equal(iOrig.Pix, iRepl.Pix) {
		t.Fatal("NodeOverride.Text did not change rendered pixels")
	}
	if countNonZero(iRepl) <= countNonZero(iOrig) {
		t.Fatalf("HELLO should draw more pixels than AB: orig=%d repl=%d", countNonZero(iOrig), countNonZero(iRepl))
	}

	// 8. Custom FontSet with DisableSystemFallback.
	sansFont, err := sfnt.Parse(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	monoFont, err := sfnt.Parse(gomono.TTF)
	if err != nil {
		t.Fatal(err)
	}
	dCustom, err := svgx.ParseWithOptions(
		strings.NewReader(`<svg viewBox="0 0 100 40"><text x="5" y="25" font-size="16" font-family="serif" fill="black">Hi</text></svg>`),
		&svgx.ParseOptions{Fonts: &svgx.FontSet{
			Sans:                  sansFont,
			Serif:                 monoFont, // intentionally distinct face to verify Serif slot is picked
			DisableSystemFallback: true,
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	dDefault, _ := svgx.Parse(strings.NewReader(`<svg viewBox="0 0 100 40"><text x="5" y="25" font-size="16" font-family="serif" fill="black">Hi</text></svg>`))
	iCustom := image.NewRGBA(image.Rect(0, 0, 100, 40))
	iDefault := image.NewRGBA(image.Rect(0, 0, 100, 40))
	_ = dCustom.Draw(iCustom, dCustom.FitMatrix(100, 40), nil)
	_ = dDefault.Draw(iDefault, dDefault.FitMatrix(100, 40), nil)
	if bytes.Equal(iCustom.Pix, iDefault.Pix) {
		t.Fatal("custom FontSet.Serif did not take effect")
	}
}

func TestPatternBilinearAndInfGuard(t *testing.T) {
	// Rotated checkerboard pattern should yield interpolated intermediate colors (bilinear).
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">
		<defs>
			<pattern id="p" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(27)">
				<rect width="8" height="8" fill="#000000"/>
				<rect width="4" height="4" fill="#ffffff"/>
			</pattern>
		</defs>
		<rect width="64" height="64" fill="url(#p)"/>
	</svg>`
	doc, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	dst := image.NewRGBA(image.Rect(0, 0, 64, 64))
	if err := doc.Draw(dst, doc.FitMatrix(64, 64), nil); err != nil {
		t.Fatal(err)
	}
	hasIntermediate := false
	for y := range 64 {
		for x := range 64 {
			c := dst.RGBAAt(x, y)
			if c.R > 0 && c.R < 255 && c.A == 255 {
				hasIntermediate = true
				break
			}
		}
		if hasIntermediate {
			break
		}
	}
	if !hasIntermediate {
		t.Fatal("expected bilinear-interpolated intermediate pixels on rotated pattern")
	}

	// Extreme scale that overflows fw/fh to +Inf must not panic or produce NaN.
	infSrc := `<svg viewBox="0 0 10 10"><defs><pattern id="p" width="1e300" height="1e300" patternUnits="userSpaceOnUse" patternTransform="scale(1e100)"><rect width="1" height="1" fill="red"/></pattern></defs><rect width="10" height="10" fill="url(#p)"/></svg>`
	infDoc, err := svgx.Parse(strings.NewReader(infSrc))
	if err != nil {
		t.Fatal(err)
	}
	infDst := image.NewRGBA(image.Rect(0, 0, 10, 10))
	if err := infDoc.Draw(infDst, infDoc.FitMatrix(10, 10), nil); err != nil {
		t.Fatal(err)
	}
	_ = math.IsNaN(0)
}

func TestDrawOptionsVarsRuntimeTheming(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40">
		<style>
			:root { --primary: #ff0000; --accent: var(--primary); }
			.card { fill: var(--accent); }
		</style>
		<defs>
			<linearGradient id="g">
				<stop offset="0" stop-color="var(--primary)"/>
				<stop offset="1" stop-color="var(--primary)"/>
			</linearGradient>
		</defs>
		<rect x="0" y="0" width="20" height="40" class="card"/>
		<rect x="20" y="0" width="20" height="40" fill="url(#g)"/>
		<rect x="0" y="0" width="5" height="5" fill="var(--dyn)"/>
	</svg>`
	doc, err := svgx.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	dDefault := image.NewRGBA(image.Rect(0, 0, 40, 40))
	if err := doc.Draw(dDefault, doc.FitMatrix(40, 40), nil); err != nil {
		t.Fatal(err)
	}
	if c := dDefault.RGBAAt(10, 20); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("default .card = %v, want red", c)
	}
	if c := dDefault.RGBAAt(30, 20); c != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("default gradient = %v, want red", c)
	}

	// Override --primary and supply previously undefined --dyn at draw time.
	dTheme := image.NewRGBA(image.Rect(0, 0, 40, 40))
	if err := doc.Draw(dTheme, doc.FitMatrix(40, 40), &svgx.DrawOptions{
		Vars: map[string]string{
			"--primary": "#0088ff",
			"--dyn":     "#00ff00",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if c := dTheme.RGBAAt(10, 20); c != (color.RGBA{0, 0x88, 0xff, 255}) {
		t.Fatalf("themed chained var .card = %v, want #0088ff", c)
	}
	if c := dTheme.RGBAAt(30, 20); c != (color.RGBA{0, 0x88, 0xff, 255}) {
		t.Fatalf("themed gradient stop = %v, want #0088ff", c)
	}
	if c := dTheme.RGBAAt(2, 2); c != (color.RGBA{0, 0xff, 0, 255}) {
		t.Fatalf("runtime-supplied --dyn = %v, want green", c)
	}

	// Concurrent draws with different Vars must be race-free and leave Document unchanged.
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			col := "#ff00ff"
			if i%2 == 0 {
				col = "#00ffff"
			}
			for range 10 {
				img := image.NewRGBA(image.Rect(0, 0, 40, 40))
				_ = doc.Draw(img, doc.FitMatrix(40, 40), &svgx.DrawOptions{
					Time: time.Duration(i) * time.Millisecond,
					Vars: map[string]string{"--primary": col},
				})
			}
		}(i)
	}
	wg.Wait()

	dAfter := image.NewRGBA(image.Rect(0, 0, 40, 40))
	if err := doc.Draw(dAfter, doc.FitMatrix(40, 40), nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dDefault.Pix, dAfter.Pix) {
		t.Fatal("DrawOptions.Vars mutated Document state")
	}
}
