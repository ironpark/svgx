// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import "image"

// staticOpts draws a document's base rendering, without its animations.
var staticOpts = &DrawOptions{Static: true}

// ForceSceneDraw draws d through the scene graph in static mode (test hook for differential tests).
func (d *Document) ForceSceneDraw(dst *image.RGBA, m Matrix) {
	if d == nil || dst == nil {
		return
	}
	b := dst.Bounds()
	if b.Empty() {
		return
	}
	p := painterPool.Get().(*painter)
	p.scanner.Dest, p.scanner.Targ = dst, b
	p.dasher.SetBounds(b.Dx(), b.Dy())
	d.forceSceneDraw(p, 1, m.toRasterx())
	p.release()
	painterPool.Put(p)
}
