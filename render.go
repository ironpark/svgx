// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"image"
	"image/color"
	"sync"

	"github.com/ironpark/svgx/internal/rasterx"
)

// filterBudgetPerPixel is how many times over a draw call's filters may go
// over its target, primitive by primitive. Beyond that, elements are drawn
// without theirs.
const filterBudgetPerPixel = 4096

var framePool = sync.Pool{
	New: func() any {
		return &frame{}
	},
}

// renderFrame draws fr with p. rootColor is the draw call's currentColor, for
// the items of a frame that was evaluated with rootCurrentColor.
func renderFrame(p *painter, fr *frame, opacity float64, t rasterx.Matrix2D, rootColor color.Color) {
	p.resetAlphaPool()
	prevRoot := p.rootColor
	prevFrame := p.frame
	p.rootColor = rootColor
	p.frame = fr
	b := p.scanner.Targ
	p.filterLeft = filterBudgetPerPixel * (int64(b.Dx())*int64(b.Dy()) + 1<<14)
	p.filterWork = &p.filterLeft
	p.dasher.BeginDraw()
	nScopes := len(fr.scopes)
	if cap(p.scopeClips) < nScopes {
		p.scopeClips = make([]clipResult, nScopes)
	} else {
		p.scopeClips = p.scopeClips[:nScopes]
		clear(p.scopeClips)
	}
	clips := p.scopeClips

	prevCC := p.currentColor
	defer func() {
		p.dasher.EndDraw()
		p.endFrame()
		p.currentColor = prevCC
		p.rootColor = prevRoot
		p.frame = prevFrame
		clear(clips) // let go of the masks
	}()

	targetBounds := p.scanner.Targ
	if p.scanner.Dest != nil {
		targetBounds = p.scanner.Dest.Bounds()
	}
	renderItemRange(p, fr, clips, fr.items, 0, len(fr.items), opacity, t, targetBounds)
}

// measureItemsBounds runs a bounds-only pass over items[start:end] updating
// p.Scanner.Touched without rasterizing or charging dash transitions.
func measureItemsBounds(p *painter, fr *frame, clips []clipResult, items []drawItem, start, end int, t rasterx.Matrix2D, targetBounds image.Rectangle) {
	for i := start; i < end; i++ {
		it := &items[i]
		switch it.kind {
		case itemGroupBegin:
			grp := &fr.groups[it.scope]
			if grp.opacity <= 0 {
				i = int(grp.endIdx)
				continue
			}
			if grp.scope >= 0 && clips[grp.scope].set && clips[grp.scope].empty {
				i = int(grp.endIdx)
				continue
			}
			if grp.filter != nil {
				// What a filter draws is not where its shapes are.
				if !grp.filter.empty {
					r := deviceBox(t.Mult(grp.filter.world), grp.filter.visualBox()).Inset(-2)
					if grp.scope >= 0 && clips[grp.scope].set {
						r = r.Intersect(clips[grp.scope].rect)
					}
					p.scanner.Touched = p.scanner.Touched.Union(r.Add(targetBounds.Min).Intersect(targetBounds))
				}
				i = int(grp.endIdx)
				continue
			}
		case itemGroupEnd:
		case itemShape:
			if !it.visible {
				continue
			}
			var clip clipResult
			if it.scope >= 0 && clips[it.scope].set {
				clip = clips[it.scope]
				if clip.empty {
					continue
				}
			}
			p.currentColor = p.itemColor(it.style.color)
			drawPath(p, &it.style, it.path, 1, t, clip, it.trim, it.lens)
		}
	}
}

// renderItemRange renders items[start:end] onto p.Scanner.Dest (handling nested
// isolated groups via p's pooled group buffer stack).
func renderItemRange(p *painter, fr *frame, clips []clipResult, items []drawItem, start, end int, opacity float64, t rasterx.Matrix2D, targetBounds image.Rectangle) {
	for i := start; i < end; i++ {
		it := &items[i]
		switch it.kind {
		case itemGroupBegin:
			grp := &fr.groups[it.scope]
			endIdx := int(grp.endIdx)
			effOpacity := grp.opacity * opacity
			if effOpacity <= 0 {
				i = endIdx
				continue
			}
			var grpClip clipResult
			if grp.scope >= 0 {
				grpClip = scopeClip(p, fr, clips, grp.scope, t, targetBounds)
				if grpClip.empty {
					i = endIdx
					continue
				}
			}
			savedDest := p.scanner.Dest
			limitRect := targetBounds
			if savedDest != nil {
				limitRect = limitRect.Intersect(savedDest.Rect)
			}
			if grpClip.set {
				limitRect = limitRect.Intersect(grpClip.rect.Add(targetBounds.Min))
			}
			if limitRect.Empty() {
				i = endIdx
				continue
			}

			if grp.filter != nil {
				area := limitRect.Intersect(deviceBox(t.Mult(grp.filter.world), grp.filter.visualBox()).Inset(-2).Add(targetBounds.Min))
				if savedDest == nil {
					p.scanner.Touched = p.scanner.Touched.Union(area)
				} else if out := p.filterGroup(fr, items, i+1, endIdx, grp.filter, t, targetBounds, area); out != nil {
					rasterx.CompositeBlendAt(savedDest, out, effOpacity, grpClip.mask, targetBounds.Min, grp.blend)
				}
				i = endIdx
				continue
			}

			// Measure tight touched window for this group without rasterizing.
			p.scanner.Dest = nil
			p.scanner.Touched = image.Rectangle{}
			measureItemsBounds(p, fr, clips, items, i+1, endIdx, t, targetBounds)
			area := p.scanner.Touched.Intersect(limitRect)
			p.scanner.Dest = savedDest
			if area.Empty() {
				i = endIdx
				continue
			}

			// Render group subtree into an isolated offscreen RGBA buffer.
			grpBuf := p.pushGroupBuf(area)
			p.scanner.Dest = grpBuf
			renderItemRange(p, fr, clips, items, i+1, endIdx, 1, t, targetBounds)
			p.scanner.Dest = savedDest

			// Composite isolated group once onto savedDest with effOpacity and optional mask.
			if savedDest != nil {
				rasterx.CompositeBlendAt(savedDest, grpBuf, effOpacity, grpClip.mask, targetBounds.Min, grp.blend)
			}
			p.popGroupBuf()
			i = endIdx
		case itemGroupEnd:
		case itemShape:
			if !it.visible {
				continue
			}
			var clip clipResult
			if it.scope >= 0 {
				clip = scopeClip(p, fr, clips, it.scope, t, targetBounds)
			}
			p.currentColor = p.itemColor(it.style.color)
			drawPath(p, &it.style, it.path, opacity, t, clip, it.trim, it.lens)
		}
	}
}

// staticCache is a document's picture when nothing changes it: no animation
// and no overrides. It is evaluated once, on the first draw that wants it, and
// drawn from any number of goroutines after that.
type staticCache struct {
	once sync.Once
	fr   frame
	err  error
}

// staticFrame returns the document's frame evaluated without animation or
// overrides, with rootCurrentColor standing for the draw call's currentColor,
// or the limit error that evaluating it met. The frame is shared: read only.
func (s *Document) staticFrame() (*frame, error) {
	c := s.static
	if c == nil {
		return nil, nil // the zero Document
	}
	c.once.Do(func() {
		if s.scene != nil {
			c.err = s.scene.evaluate(&c.fr, &evalOptions{currentColor: rootCurrentColor})
			return
		}
		// A document read from the compact binary form is its paths alone.
		c.fr.items = make([]drawItem, len(s.paths))
		for i := range s.paths {
			sp := &s.paths[i]
			st := sp.pathStyle
			st.color = rootCurrentColor
			c.fr.items[i] = drawItem{elem: -1, world: st.m, style: st, path: sp.path, scope: -1, kind: itemShape, visible: true}
		}
	})
	if c.err != nil {
		return nil, c.err
	}
	return &c.fr, nil
}

func (s *Document) drawWithPainter(p *painter, fr *frame, opacity float64, t rasterx.Matrix2D, opts *evalOptions) error {
	if s.scene == nil || !(opts.animate && s.Animated()) && !opts.overrides.hasAny() && len(opts.vars) == 0 {
		static, err := s.staticFrame()
		if static != nil {
			renderFrame(p, static, opacity, t, opts.currentColor)
		}
		return err
	}
	pooled := false
	if fr == nil {
		fr = framePool.Get().(*frame)
		pooled = true
	}
	err := s.scene.evaluate(fr, opts)
	if err == nil {
		renderFrame(p, fr, opacity, t, nil)
	}
	if pooled {
		fr.reset()
		framePool.Put(fr)
	}
	return err
}

// forceSceneDraw draws s through a fresh static evaluation of the scene graph
// rather than the cached one. Differential tests compare the two.
func (s *Document) forceSceneDraw(p *painter, opacity float64, t rasterx.Matrix2D) {
	if s.scene == nil {
		if static, _ := s.staticFrame(); static != nil {
			renderFrame(p, static, opacity, t, nil)
		}
		return
	}
	fr := framePool.Get().(*frame)
	if err := s.scene.evaluate(fr, &evalOptions{animate: false}); err == nil {
		renderFrame(p, fr, opacity, t, nil)
	}
	fr.reset()
	framePool.Put(fr)
}

// needsSceneForStatic reports whether the document's flat path list falls
// short of its picture, so that only the full binary form can hold it.
func (s *Document) needsSceneForStatic() bool {
	if s == nil || s.scene == nil {
		return false
	}
	return s.scene.hasStaticSceneOnly || s.gradHasCurrentColor
}
