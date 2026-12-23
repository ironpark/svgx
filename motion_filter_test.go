// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"testing"
	"time"
)

// A document that filters, blends, nests or clips composes from its layers
// like any other, whatever of it moves.
func TestMotionComposesWhatIsDrawnApart(t *testing.T) {
	const spin = `<animateTransform attributeName="transform" type="rotate" from="0 50 50" to="90 50 50" dur="2s" repeatCount="indefinite"/>`
	const fade = `<animate attributeName="opacity" from="1" to=".2" dur="2s" repeatCount="indefinite"/>`
	for name, body := range map[string]string{
		"filter that moves":    `<filter id="f"><feGaussianBlur stdDeviation="3"/></filter><rect width="100" height="20" fill="blue"/><g filter="url(#f)">` + spin + `<rect x="30" y="30" width="20" height="30" fill="red"/></g>`,
		"filter around motion": `<filter id="f"><feDropShadow dx="4" dy="4"/></filter><g filter="url(#f)"><rect x="10" y="10" width="20" height="20"/><g>` + spin + `<rect x="30" y="30" width="20" height="30" fill="red"/></g></g>`,
		"blend with motion":    `<rect width="100" height="100" fill="yellow"/><g>` + spin + `<rect x="30" y="30" width="20" height="30" fill="red"/></g><rect width="60" height="60" fill="cyan" style="mix-blend-mode:multiply"/>`,
		"blend that fades":     `<rect width="100" height="100" fill="yellow"/><rect width="60" height="60" fill="cyan" style="mix-blend-mode:multiply">` + fade + `</rect>`,
		"nested svg":           `<svg x="20" y="20" width="50" height="50" viewBox="0 0 100 100"><g>` + spin + `<rect width="80" height="20" fill="red"/></g></svg>`,
		"symbol":               `<symbol id="s" viewBox="0 0 100 100"><g>` + spin + `<rect width="80" height="20" fill="red"/></g></symbol><use href="#s" x="10" width="60" height="60"/>`,
		"shape clip":           `<g clip-path="circle(30px at 50px 50px)"><g>` + spin + `<rect width="80" height="60" fill="red"/></g></g>`,
		"stroked and fading":   `<rect x="20" y="20" width="40" height="40" fill="red" stroke="blue" stroke-width="10">` + fade + `</rect>`,
		"css transform":        `<g style="translate:10px 5px;scale:.5"><g>` + spin + `<rect width="80" height="20" fill="red"/></g></g>`,
	} {
		t.Run(name, func(t *testing.T) {
			d := parseMotionDoc(t, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`+body+`</svg>`)
			m, err := d.Motion(0, nil)
			if err != nil {
				t.Fatal(err)
			}
			base := scaleMatrix(1.5)
			for _, at := range []time.Duration{0, 300 * time.Millisecond, 1100 * time.Millisecond, 1900 * time.Millisecond} {
				opts := &DrawOptions{Time: at}
				want := image.NewRGBA(image.Rect(0, 0, 150, 150))
				if err := d.Draw(want, base, opts); err != nil {
					t.Fatal(err)
				}
				if diff := maxDiff(composeMotion(t, m, base, opts, 150), want); diff > 3 {
					t.Errorf("at %v the layers differ from the document by %d", at, diff)
				}
				// No layer draws outside its bounds.
				for i, l := range m.Layers() {
					if l.Group.Valid() {
						continue
					}
					out := image.NewRGBA(image.Rect(0, 0, 350, 350))
					if err := m.Draw(out, i, NewMatrix(1, 0, 0, 1, 100, 100), opts); err != nil {
						t.Fatal(err)
					}
					b, _ := m.Bounds(i, opts)
					for y := -100; y < 250; y++ {
						for x := -100; x < 250; x++ {
							// Bounds leaves a stroke's half width out.
							const s = 8
							in := float64(x) >= b.X-s && float64(x) <= b.X+b.W+s && float64(y) >= b.Y-s && float64(y) <= b.Y+b.H+s
							if !in && out.RGBAAt(x+100, y+100).A > 2 {
								t.Fatalf("at %v layer %d draws at (%d, %d), outside %v", at, i, x, y, b)
							}
						}
					}
				}
			}
		})
	}
}
