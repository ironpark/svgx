// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"
)

// DrawOptions configures a render pass. A nil *DrawOptions is the same as a
// pointer to the zero value: the document as it stands at time zero, with
// currentColor black and no overrides.
type DrawOptions struct {
	// Time is the document animation timestamp to evaluate.
	Time time.Duration
	// Static draws the document's base rendering, as if it had no animations;
	// Time is then ignored. CurrentColor and Overrides still apply.
	Static bool
	// CurrentColor resolves SVG currentColor references at the document root (nil = black).
	CurrentColor color.Color
	// Overrides maps element IDs to programmatic property overrides.
	// Must not be mutated concurrently during Draw.
	Overrides Overrides
	// Vars overrides CSS custom properties (--name) at draw time without
	// mutating or re-parsing the Document. Must not be mutated concurrently
	// during Draw.
	Vars map[string]string
}

type evalOptions struct {
	timeSec      float64
	currentColor color.Color
	overrides    Overrides
	vars         map[string]string
	animate      bool
	layer        *layerSelect // draw one layer of a Motion
	probe        *motionProbe // record a Motion's groups
}

func makeEvalOptions(opts *DrawOptions) evalOptions {
	if opts == nil {
		return evalOptions{animate: true}
	}
	return evalOptions{
		timeSec:      opts.Time.Seconds(),
		currentColor: opts.CurrentColor,
		overrides:    opts.Overrides,
		vars:         opts.Vars,
		animate:      !opts.Static,
	}
}

// Draw draws d over dst, with m mapping document user space to dst pixels
// (the origin being dst.Bounds().Min) and opts choosing the time, currentColor
// and overrides; a nil opts draws the document at time zero. It mutates
// nothing in d and is safe to call concurrently from multiple goroutines.
//
// A *image.RGBA is drawn into directly. Any other draw.Image is drawn through
// an intermediate *image.RGBA of the same size, which costs a copy each way.
//
// The error is ErrNestingDepth or ErrExpansionLimit when evaluating this
// frame exceeds the document's limits; dst is then left untouched, and later
// frames that stay within the limits draw normally.
//
// For repeated drawing of one document, such as animation playback, a
// Renderer keeps its scratch buffers between frames.
func (d *Document) Draw(dst draw.Image, m Matrix, opts *DrawOptions) error {
	if d == nil {
		return nil
	}
	rgba, copied := rgbaTarget(dst)
	if rgba == nil {
		return nil
	}
	b := rgba.Bounds()
	p := painterPool.Get().(*painter)
	p.scanner.Dest, p.scanner.Targ = rgba, b
	p.dasher.SetBounds(b.Dx(), b.Dy())
	p.evalOpts = makeEvalOptions(opts)
	err := d.drawWithPainter(p, nil, 1, m.toRasterx(), &p.evalOpts)
	// Release dst and any retained masks before returning the painter to the pool.
	p.release()
	painterPool.Put(p)
	if err != nil {
		return wrapErr(err)
	}
	if copied {
		draw.Draw(dst, b, rgba, b.Min, draw.Src)
	}
	return nil
}

var painterPool = sync.Pool{
	New: func() any {
		return newPainter(0, 0, nil, image.Rectangle{})
	},
}

// rgbaTarget returns the *image.RGBA to draw into for dst: dst itself when it
// is one, and otherwise a copy of it, which the caller writes back once the
// drawing has succeeded. It returns nil when there is nothing to draw into.
func rgbaTarget(dst draw.Image) (rgba *image.RGBA, copied bool) {
	if rgba, ok := dst.(*image.RGBA); ok {
		if rgba == nil || rgba.Bounds().Empty() {
			return nil, false
		}
		return rgba, false
	}
	if dst == nil {
		return nil, false
	}
	b := dst.Bounds()
	if b.Empty() {
		return nil, false
	}
	rgba = image.NewRGBA(b)
	draw.Draw(rgba, b, dst, b.Min, draw.Src)
	return rgba, true
}
