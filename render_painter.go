// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/color"

	"github.com/ironpark/svgx/internal/rasterx"
)

type gradCacheKey struct {
	grad *rasterx.Gradient
	col  color.NRGBA
}

type gradTableKey struct {
	grad    *rasterx.Gradient
	opacity float64
}

// painter is what a document is drawn with: a Dasher over a ScannerGV, and
// what drawing keeps between paths and drawings so as not to make it
// again. It draws one doc at a time.
type painter struct {
	scanner *rasterx.ScannerGV
	dasher  *rasterx.Dasher

	// currentColor is the resolved CSS color for paint{current: true} and
	// currentColor gradient stops during the active draw call. nil means black.
	currentColor color.Color
	// rootColor is the currentColor of the draw call in progress, which a
	// frame evaluated ahead of it names with rootCurrentColor.
	rootColor color.Color
	// evalOpts holds the options of the draw call in progress, so that taking
	// their address does not allocate.
	evalOpts evalOptions
	// gradCache caches resolved copies of gradients whose stops reference currentColor.
	gradCache map[gradCacheKey]*rasterx.Gradient
	// gradTables caches decoded stop tables per (gradient, opacity).
	gradTables map[gradTableKey]*rasterx.GradTable
	// gradSpan is reused across gradient shapes to avoid per-shape allocations.
	gradSpan rasterx.GradSpan

	// adder places a path. One made for each, given to Path.AddTo as an
	// Adder, would be moved to the heap.
	adder rasterx.MatrixAdder
	// outline places a stroke's outline, and dash holds its dashes, when
	// the stroke is made in a space other than the picture's; see
	// drawThrough.
	outline rasterx.MatrixAdder
	dash    []float64
	// clips draws clips and masks; see clip.go. It is made when one is
	// first drawn.
	clips *painter
	// union rasterizes multi-shape <clipPath> geometric unions without
	// antialiased edge over-darkening.
	union *rasterx.UnionRasterizer
	// drawn is what luminance masks draw into, kept for its pixels.
	drawn *image.RGBA
	// alphaPool holds reusable alpha mask buffers for clipPath/mask scopes
	// within a single draw call, avoiding per-draw allocations.
	alphaPool []image.Alpha
	alphaUsed int
	// groupPool holds reusable offscreen RGBA buffers for nested isolated
	// groups (opacity < 1 or group mask), indexed by groupDepth.
	groupPool  []image.RGBA
	groupDepth int
	// scopeClips holds the clip and mask scopes of the frame being drawn, as
	// far as they have been resolved.
	scopeClips []clipResult
	// regPath is the outline of the mask region being resolved.
	regPath rasterx.Path
	// frame is the active frame during renderFrame, for pattern tile lookup.
	frame *frame
	// patPainter rasterizes <pattern> tiles on demand; patTiles caches them
	// for the duration of a single renderFrame call.
	patPainter *painter
	patTiles   map[patTileKey]*image.RGBA
	patSpan    patternSpanPainter
	imgSpan    imageSpan
	// filters draws what a filter is applied to; see render_filter.go.
	filters *painter
	// filterWork is what is left of the pixels filters may go over in the
	// draw call in progress.
	filterWork *int64
	filterLeft int64 // what filterWork is of the painter of the draw call
}

// aux makes c, which draws a part of what p draws, know the frame that is
// drawn.
func (p *painter) aux(c *painter) *painter {
	c.frame, c.rootColor, c.currentColor = p.frame, p.rootColor, p.currentColor
	c.filterWork = p.filterWork
	return c
}

// endFrame lets go of what p and the painters under it keep of a frame.
func (p *painter) endFrame() {
	if p == nil {
		return
	}
	clear(p.patTiles)
	p.frame, p.rootColor, p.currentColor, p.filterWork = nil, nil, nil, nil
	p.imgSpan = imageSpan{}
	p.resetAlphaPool()
	p.clips.endFrame()
	p.filters.endFrame()
	p.patPainter.endFrame()
}

// newPainter returns a painter of a width by height mask, placed at targ
// in dest; see rasterx.ScannerGV.
func newPainter(width, height int, dest *image.RGBA, targ image.Rectangle) *painter {
	s := rasterx.NewScannerGV(width, height, dest, targ)
	return &painter{scanner: s, dasher: rasterx.NewDasher(width, height, s)}
}

// release lets go of the target and of the last paints, which may hold a
// mask, so that p can be kept for another drawing in painterPool.
func (p *painter) release() {
	p.releaseWith(true)
}

// releaseWith resets per-draw references and caps oversized scratch buffers.
// When clearGradCache is false (stateful Renderer bound to one Document),
// gradCache stays warm up to its entry cap.
func (p *painter) releaseWith(clearGradCache bool) {
	p.scanner.Dest = nil
	p.scanner.DestAlpha = nil
	p.scanner.SetAlphaMask(nil)
	p.scanner.SetClip(image.Rectangle{})
	p.scanner.SetCoverageScale(1)
	p.scanner.SetPaint(rasterx.Paint{})
	p.scanner.Release()
	p.dasher.Release()
	p.currentColor = nil
	p.rootColor = nil
	p.frame = nil
	clear(p.patTiles)
	p.evalOpts = evalOptions{}
	p.alphaUsed = 0
	p.groupDepth = 0
	clear(p.scopeClips)
	p.scopeClips = p.scopeClips[:0]
	if cap(p.regPath) > 4096 {
		p.regPath = nil
	}
	if len(p.gradCache) > 256 {
		p.gradCache = nil
	} else if clearGradCache {
		clear(p.gradCache)
	}
	if len(p.gradTables) > 256 {
		p.gradTables = nil
	}
	const maxRetainedDrawnBytes = 8 * 1024 * 1024
	if p.drawn != nil && cap(p.drawn.Pix) > maxRetainedDrawnBytes {
		p.drawn = nil
	}
	var retainedAlpha int
	for i := range p.alphaPool {
		c := cap(p.alphaPool[i].Pix)
		if retainedAlpha+c > maxRetainedDrawnBytes {
			p.alphaPool[i] = image.Alpha{}
		} else {
			retainedAlpha += c
		}
	}
	var retainedGroup int
	for i := range p.groupPool {
		c := cap(p.groupPool[i].Pix)
		if retainedGroup+c > maxRetainedDrawnBytes {
			p.groupPool[i] = image.RGBA{}
		} else {
			retainedGroup += c
		}
	}
	if cap(p.dash) > 1024 {
		p.dash = nil
	}
	if p.clips != nil {
		p.clips.releaseWith(clearGradCache)
	}
	if p.patPainter != nil {
		p.patPainter.releaseWith(clearGradCache)
	}
	if p.filters != nil {
		p.filters.releaseWith(clearGradCache)
	}
	p.filterWork = nil
	p.imgSpan = imageSpan{}
	if p.union != nil {
		p.union.Release()
	}
}

// gradTable returns a cached decoded stop table for g at opacity.
func (p *painter) gradTable(g *rasterx.Gradient, opacity float64) *rasterx.GradTable {
	if len(g.Stops) < 2 {
		return nil
	}
	key := gradTableKey{grad: g, opacity: opacity}
	if p != nil && p.gradTables != nil {
		if t, ok := p.gradTables[key]; ok {
			return t
		}
	}
	t := g.BuildGradTable(opacity)
	if p != nil {
		if p.gradTables == nil {
			p.gradTables = make(map[gradTableKey]*rasterx.GradTable, 8)
		} else if len(p.gradTables) >= 256 {
			clear(p.gradTables)
		}
		p.gradTables[key] = t
	}
	return t
}

// allocAlpha returns a reusable alpha buffer sized to r from p's pool.
// If zero is true, its pixels are cleared before returning.
func (p *painter) allocAlpha(r image.Rectangle, zero bool) *image.Alpha {
	n := r.Dx() * r.Dy()
	idx := p.alphaUsed
	p.alphaUsed++
	if idx >= len(p.alphaPool) {
		p.alphaPool = append(p.alphaPool, image.Alpha{})
	}
	m := &p.alphaPool[idx]
	if cap(m.Pix) < n {
		m.Pix = make([]uint8, n)
	} else {
		m.Pix = m.Pix[:n]
		if zero {
			clear(m.Pix)
		}
	}
	m.Stride = r.Dx()
	m.Rect = r
	return m
}

func (p *painter) resetAlphaPool() {
	p.alphaUsed = 0
}

// pushGroupBuf returns a clear pooled RGBA buffer sized to r for an isolated
// group at the current nesting depth. Must be paired with popGroupBuf.
func (p *painter) pushGroupBuf(r image.Rectangle) *image.RGBA {
	n := 4 * r.Dx() * r.Dy()
	idx := p.groupDepth
	p.groupDepth++
	if idx >= len(p.groupPool) {
		p.groupPool = append(p.groupPool, image.RGBA{})
	}
	g := &p.groupPool[idx]
	if cap(g.Pix) < n {
		g.Pix = make([]uint8, n)
	} else {
		g.Pix = g.Pix[:n]
		clear(g.Pix)
	}
	g.Stride = 4 * r.Dx()
	g.Rect = r
	return g
}

func (p *painter) popGroupBuf() {
	if p.groupDepth > 0 {
		p.groupDepth--
	}
}

// resolveGrad returns g with any currentColor stops resolved to col.
// If g has no currentColor stops, g is returned unchanged.
func (p *painter) resolveGrad(g *rasterx.Gradient, col color.Color) *rasterx.Gradient {
	hasCurrent := false
	for _, s := range g.Stops {
		if s.StopColor == currentColorMark {
			hasCurrent = true
			break
		}
	}
	if !hasCurrent {
		return g
	}
	nrgba := toNRGBA(col)
	key := gradCacheKey{grad: g, col: nrgba}
	if p != nil && p.gradCache != nil {
		if cached, ok := p.gradCache[key]; ok {
			return cached
		}
	}
	cp := *g
	stops := make([]rasterx.GradStop, len(g.Stops))
	copy(stops, g.Stops)
	for i := range stops {
		if stops[i].StopColor == currentColorMark {
			stops[i].StopColor = nrgba
		}
	}
	cp.Stops = stops
	res := &cp
	if p != nil {
		if p.gradCache == nil {
			p.gradCache = make(map[gradCacheKey]*rasterx.Gradient, 8)
		} else if len(p.gradCache) >= 256 {
			clear(p.gradCache)
		}
		p.gradCache[key] = res
	}
	return res
}

func toNRGBA(c color.Color) color.NRGBA {
	if c == nil {
		return color.NRGBA{0, 0, 0, 0xff}
	}
	if n, ok := c.(color.NRGBA); ok {
		return n
	}
	return color.NRGBAModel.Convert(c).(color.NRGBA)
}

// scratch is a clear image of r, over drawn's pixels if they are enough.
func (p *painter) scratch(r image.Rectangle) *image.RGBA {
	n := 4 * r.Dx() * r.Dy()
	if p.drawn == nil || cap(p.drawn.Pix) < n {
		p.drawn = image.NewRGBA(r)
		return p.drawn
	}
	m := p.drawn
	m.Pix, m.Stride, m.Rect = m.Pix[:n], 4*r.Dx(), r
	clear(m.Pix)
	return m
}

// itemColor is the currentColor an item of color c is drawn with.
func (p *painter) itemColor(c color.Color) color.Color {
	if isRootColor(c) {
		return p.rootColor
	}
	return c
}
