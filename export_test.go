// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import "image"

// ForceSceneDraw draws d through the scene graph in static mode (test hook for differential tests).
func (d *Document) ForceSceneDraw(dst *image.RGBA, m Matrix) {
	if d == nil || d.icon == nil || dst == nil {
		return
	}
	b := dst.Bounds()
	if b.Empty() {
		return
	}
	p := getPainter()
	p.Scanner.Dest, p.Scanner.Targ = dst, b
	p.Dasher.SetBounds(b.Dx(), b.Dy())
	d.icon.forceSceneDraw(p, 1, m.toRasterx())
	p.Release()
	putPainter(p)
}
