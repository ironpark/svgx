package rasterx

import (
	"image"
	"image/color"
	"testing"
)

func TestScannerGVReleaseCapsOversizedBuffers(t *testing.T) {
	// Small render retains reusable scratch buffers.
	small := image.NewRGBA(image.Rect(0, 0, 128, 128))
	s := NewScannerGV(128, 128, small, small.Bounds())
	f := NewFiller(128, 128, s)
	s.SetPaint(ColorPaint(color.RGBA{R: 255, A: 255}))
	AddRect(0, 0, 128, 128, 0, f)
	f.Draw()
	s.Release()
	if cap(s.z.cells) == 0 {
		t.Fatal("small ScannerGV render unexpectedly dropped reusable cells buffer")
	}

	// Huge render (> 1 MiB cells) releases its oversized cells buffer on Release.
	big := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	s.Dest, s.Targ = big, big.Bounds()
	s.SetBounds(1024, 1024)
	f.SetBounds(1024, 1024)
	AddRect(0, 0, 1024, 1024, 0, f)
	f.Draw()
	if cap(s.z.cells) <= 256*1024 {
		t.Fatalf("expected huge render to grow cells past cap, got %d", cap(s.z.cells))
	}
	s.Release()
	if cap(s.z.cells) != 0 {
		t.Fatalf("oversized ScannerGV cells buffer survived Release: cap=%d", cap(s.z.cells))
	}

	// Reusing the released scanner renders accurately afterward.
	again := image.NewRGBA(image.Rect(0, 0, 32, 32))
	s.Dest, s.Targ = again, again.Bounds()
	s.SetBounds(32, 32)
	f.SetBounds(32, 32)
	s.SetPaint(ColorPaint(color.RGBA{G: 200, A: 255}))
	AddRect(4, 4, 28, 28, 0, f)
	f.Draw()
	if got := again.RGBAAt(16, 16); got != (color.RGBA{G: 200, A: 255}) {
		t.Fatalf("render after Release gave %v, want {0 200 0 255}", got)
	}
}
