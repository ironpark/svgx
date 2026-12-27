package svgx

import (
	"bytes"
	"image"
	"strings"
	"testing"
)

func TestRendererDrawCapsOversizedScratch(t *testing.T) {
	doc, err := Parse(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1600 400" width="1600" height="400">
		<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
			<stop offset="0" stop-color="currentColor"/>
			<stop offset="1" stop-color="#00f"/>
		</linearGradient></defs>
		<rect x="2" y="2" width="1596" height="396" rx="20" fill="none" stroke="url(#g)" stroke-width="2"/>
	</svg>`))
	if err != nil {
		t.Fatal(err)
	}
	r := doc.NewRenderer()
	defer r.Release()

	m := NewMatrix(1, 0, 0, 1, 0, 0)
	big := image.NewRGBA(image.Rect(0, 0, 1600, 400))
	if err := r.Draw(big, m, nil); err != nil {
		t.Fatal(err)
	}
	// Gradient cache stays warm for the bound document, while scanner's >1 MiB
	// cell array (1601*400*4 ≈ 2.56 MB) must not remain pinned between frames.
	if len(r.painter.gradTables) == 0 {
		t.Fatal("expected Renderer.Draw to keep gradTables warm")
	}
	if r.painter.scanner.Dest != nil {
		t.Fatal("Renderer.Draw leaked destination image reference")
	}

	// Drawing again after scratch release must produce identical pixels.
	big2 := image.NewRGBA(image.Rect(0, 0, 1600, 400))
	if err := r.Draw(big2, m, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(big.Pix, big2.Pix) {
		t.Fatal("Renderer.Draw output changed after releasing oversized scratch")
	}
}
