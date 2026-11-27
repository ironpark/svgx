// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/draw"

	"github.com/ironpark/svgx/internal/rasterx"
)

// Renderer is a reusable, stateful renderer bound to a single Document.
// It is NOT goroutine-safe; create one per consumer and call Release when done.
type Renderer struct {
	doc     *Document
	painter *painter
	fr      frame
	clips   []clipResult
}

// NewRenderer creates a reusable Renderer for d.
func (d *Document) NewRenderer() *Renderer {
	if d == nil {
		return &Renderer{}
	}
	return &Renderer{
		doc:     d,
		painter: newPainter(0, 0, nil, image.Rectangle{}),
	}
}

// Draw draws the renderer's document over dst as Document.Draw does, keeping
// its scratch buffers for the next call.
func (r *Renderer) Draw(dst draw.Image, m Matrix, opts *DrawOptions) error {
	if r == nil || r.doc == nil {
		return nil
	}
	rgba, copied := rgbaTarget(dst)
	if rgba == nil {
		return nil
	}
	b := rgba.Bounds()
	if r.painter == nil {
		r.painter = newPainter(0, 0, nil, image.Rectangle{})
	}
	p := r.painter
	p.scanner.Dest, p.scanner.Targ = rgba, b
	p.dasher.SetBounds(b.Dx(), b.Dy())
	p.evalOpts = makeEvalOptions(opts)
	err := r.doc.drawWithPainter(p, &r.fr, &r.clips, 1, m.toRasterx(), &p.evalOpts)

	// Drop references to the caller's image and options while keeping caches warm.
	p.evalOpts = evalOptions{}
	p.scanner.Dest = nil
	p.scanner.SetCoverageScale(1)
	p.scanner.SetPaint(rasterx.Paint{})
	p.dasher.EndDraw()
	p.currentColor = nil
	if p.clips != nil {
		p.clips.scanner.Dest = nil
		p.clips.scanner.SetCoverageScale(1)
		p.clips.scanner.SetPaint(rasterx.Paint{})
		p.clips.dasher.EndDraw()
		p.clips.currentColor = nil
	}
	r.fr.reset()

	if err != nil {
		return wrapErr(err)
	}
	if copied {
		draw.Draw(dst, b, rgba, b.Min, draw.Src)
	}
	return nil
}

// Release frees cached painters and scratch buffers held by r.
func (r *Renderer) Release() {
	if r == nil {
		return
	}
	if r.painter != nil {
		r.painter.release()
		r.painter.gradCache = nil
		r.painter.gradTables = nil
		r.painter = nil
	}
	r.fr = frame{}
	r.clips = nil
}
