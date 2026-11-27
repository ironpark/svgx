// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import "github.com/ironpark/svgx"

// staticOpts draws a document's base rendering, without its animations.
var staticOpts = &svgx.DrawOptions{Static: true}

// viewBox returns d's viewBox as its four numbers.
func viewBox(d *svgx.Document) (x, y, w, h float64) {
	r := d.ViewBox()
	return r.X, r.Y, r.W, r.H
}
