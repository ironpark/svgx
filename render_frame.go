// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sync"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

var framePool = sync.Pool{
	New: func() any {
		return &frame{}
	},
}

func renderFrame(p *painter, fr *frame, clipsBuf *[]clipResult, opacity float64, t rasterx.Matrix2D) {
	p.resetAlphaPool()
	p.Dasher.BeginDraw()
	nScopes := len(fr.scopes)
	var clips []clipResult
	if nScopes > 0 {
		if clipsBuf != nil {
			if cap(*clipsBuf) < nScopes {
				*clipsBuf = make([]clipResult, nScopes)
			} else {
				*clipsBuf = (*clipsBuf)[:nScopes]
				clear(*clipsBuf)
			}
			clips = *clipsBuf
		} else {
			clips = make([]clipResult, nScopes)
		}
	}

	prevCC := p.currentColor
	defer func() {
		p.Dasher.EndDraw()
		p.currentColor = prevCC
		p.resetAlphaPool()
		if clipsBuf != nil && len(*clipsBuf) > 0 {
			clear(*clipsBuf)
		}
	}()

	targetBounds := p.Scanner.Targ
	if p.Scanner.Dest != nil {
		targetBounds = p.Scanner.Dest.Bounds()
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
			p.currentColor = it.style.color
			svgp := svgPath{pathStyle: it.style, Path: it.path}
			svgp.drawThroughTrim(p, 1, t, clip, it.trim, it.lens)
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
			savedDest := p.Scanner.Dest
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

			// Measure tight touched window for this group without rasterizing.
			p.Scanner.Dest = nil
			p.Scanner.Touched = image.Rectangle{}
			measureItemsBounds(p, fr, clips, items, i+1, endIdx, t, targetBounds)
			area := p.Scanner.Touched.Intersect(limitRect)
			p.Scanner.Dest = savedDest
			if area.Empty() {
				i = endIdx
				continue
			}

			// Render group subtree into an isolated offscreen RGBA buffer.
			grpBuf := p.pushGroupBuf(area)
			p.Scanner.Dest = grpBuf
			renderItemRange(p, fr, clips, items, i+1, endIdx, 1, t, targetBounds)
			p.Scanner.Dest = savedDest

			// Composite isolated group once onto savedDest with effOpacity and optional mask.
			if savedDest != nil {
				rasterx.CompositeOverAt(savedDest, grpBuf, effOpacity, grpClip.mask, image.Rectangle{}, targetBounds.Min)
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
			p.currentColor = it.style.color
			svgp := svgPath{pathStyle: it.style, Path: it.path}
			svgp.drawThroughTrim(p, opacity, t, clip, it.trim, it.lens)
		}
	}
}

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

// Draw draws the renderer's document onto dst with m and opts using pooled
// scratch state. It discards any draw-time limit error; use DrawErr to observe
// ErrNestingDepth or ErrExpansionLimit.
func (r *Renderer) Draw(dst *image.RGBA, m Matrix, opts *DrawOptions) {
	_ = r.DrawErr(dst, m, opts)
}

// DrawErr draws the renderer's document onto dst with m and opts using pooled
// scratch state. If evaluation exceeds the nesting or expansion limit
// (returning ErrNestingDepth or ErrExpansionLimit), dst is left untouched,
// Bounds reports false for that state, and subsequent under-budget frames
// render normally.
func (r *Renderer) DrawErr(dst *image.RGBA, m Matrix, opts *DrawOptions) error {
	if r == nil || r.doc == nil || r.doc.icon == nil || dst == nil {
		return nil
	}
	b := dst.Bounds()
	if b.Empty() {
		return nil
	}
	if r.painter == nil {
		r.painter = newPainter(0, 0, nil, image.Rectangle{})
	}
	p := r.painter
	p.Scanner.Dest, p.Scanner.Targ = dst, b
	p.Dasher.SetBounds(b.Dx(), b.Dy())
	defer func() {
		// Drop reference to caller's dst image while keeping caches warm.
		p.Scanner.Dest = nil
		p.Scanner.SetCoverageScale(1)
		p.Scanner.SetPaint(rasterx.Paint{})
		p.Dasher.EndDraw()
		p.currentColor = nil
		if p.clips != nil {
			p.clips.Scanner.Dest = nil
			p.clips.Scanner.SetCoverageScale(1)
			p.clips.Scanner.SetPaint(rasterx.Paint{})
			p.clips.Dasher.EndDraw()
			p.clips.currentColor = nil
		}
		r.fr.reset()
	}()

	eo := makeEvalOptions(opts)
	err := r.doc.icon.drawWithPainter(p, &r.fr, &r.clips, 1, m.toRasterx(), &eo)
	if err != nil {
		if errors.Is(err, ErrNestingDepth) || errors.Is(err, ErrExpansionLimit) {
			return err
		}
		return fmt.Errorf("svgx: %w", err)
	}
	return nil
}

// Release frees cached painters and scratch buffers held by r.
func (r *Renderer) Release() {
	if r == nil {
		return
	}
	if r.painter != nil {
		r.painter.Release()
		r.painter.gradCache = nil
		r.painter.gradTables = nil
		r.painter = nil
	}
	r.fr = frame{}
	r.clips = nil
}

func (s *svgIcon) drawWithPainter(p *painter, fr *frame, clipsBuf *[]clipResult, opacity float64, t rasterx.Matrix2D, opts *evalOptions) error {
	if s.canUseFastPath(opts) {
		prevCC := p.currentColor
		if opts != nil {
			p.currentColor = opts.currentColor
		} else {
			p.currentColor = nil
		}
		s.drawLegacyTransformed(p, opacity, t)
		p.currentColor = prevCC
		return nil
	}
	if s.scene == nil {
		// Unmarshaled binary icon has no scene; overrides are no-ops, currentColor works on fast path.
		prevCC := p.currentColor
		if opts != nil {
			p.currentColor = opts.currentColor
		} else {
			p.currentColor = nil
		}
		s.drawLegacyTransformed(p, opacity, t)
		p.currentColor = prevCC
		return nil
	}
	pooled := false
	if fr == nil {
		fr = framePool.Get().(*frame)
		pooled = true
	}
	err := s.scene.evaluate(fr, opts)
	if err == nil {
		renderFrame(p, fr, clipsBuf, opacity, t)
	}
	if pooled {
		fr.reset()
		framePool.Put(fr)
	}
	return err
}

// forceSceneDraw draws s unconditionally through the scene graph in static mode.
// Used by differential tests to verify pixel-identical output against legacy Draw.
func (s *svgIcon) forceSceneDraw(p *painter, opacity float64, t rasterx.Matrix2D) {
	if s.scene == nil {
		s.drawLegacyTransformed(p, opacity, t)
		return
	}
	fr := framePool.Get().(*frame)
	if err := s.scene.evaluate(fr, &evalOptions{animate: false}); err == nil {
		renderFrame(p, fr, nil, opacity, t)
	}
	fr.reset()
	framePool.Put(fr)
}

func (s *svgIcon) canUseFastPath(opts *evalOptions) bool {
	if s.scene == nil {
		return true
	}
	if s.needsSceneForStatic() {
		return false
	}
	if opts == nil {
		return true
	}
	if opts.animate && s.Animated() {
		return false
	}
	if opts.overrides.hasAny() {
		return false
	}
	return true
}

func (s *svgIcon) needsSceneForStatic() bool {
	if s == nil || s.scene == nil {
		return false
	}
	return s.scene.hasStaticSceneOnly || s.gradHasCurrentColor
}

// ---- Query methods on svgIcon (immutable, goroutine-safe) ----

func (s *svgIcon) Animated() bool {
	if s == nil || s.scene == nil || s.scene.animSet == nil {
		return false
	}
	return s.scene.animSet.Animated()
}

func (s *svgIcon) Timeline() svganim.Timeline {
	if s == nil || s.scene == nil || s.scene.animSet == nil {
		return svganim.Timeline{}
	}
	return s.scene.animSet.Timeline()
}

func (s *svgIcon) UsesCurrentColor() bool {
	if s == nil {
		return false
	}
	return s.usesCurrentColor
}

func (s *svgIcon) NextChange(t float64) (float64, bool) {
	if s == nil || s.scene == nil || s.scene.animSet == nil {
		return 0, false
	}
	return s.scene.animSet.NextChange(t)
}

func (s *svgIcon) Node(id string) (int32, bool) {
	if s == nil || s.scene == nil || id == "" {
		return -1, false
	}
	ids := s.scene.byID[id]
	if len(ids) == 0 {
		return -1, false
	}
	return int32(ids[0]), true
}

func (s *svgIcon) NodeID(idx int32) string {
	if s == nil || s.scene == nil || idx < 0 || int(idx) >= len(s.scene.elems) {
		return ""
	}
	return s.scene.elems[idx].id
}

func (s *svgIcon) NodeTag(idx int32) string {
	if s == nil || s.scene == nil || idx < 0 || int(idx) >= len(s.scene.elems) {
		return ""
	}
	return s.scene.elems[idx].tag
}

func (s *svgIcon) NodeLocalBounds(idx int32) (svganim.Rect, bool) {
	if s == nil || s.scene == nil || idx < 0 || int(idx) >= len(s.scene.elems) {
		return svganim.Rect{}, false
	}
	return s.scene.elemLocalBounds(svganim.ElemID(idx))
}

func (s *svgIcon) NodeIDs() []string {
	if s == nil || s.scene == nil || len(s.scene.idOrder) == 0 {
		return nil
	}
	return slices.Clone(s.scene.idOrder)
}

func (s *svgIcon) Bounds(id string, opts *evalOptions) (svganim.Rect, bool) {
	if s == nil || s.scene == nil || id == "" {
		return svganim.Rect{}, false
	}
	if len(s.scene.byID[id]) == 0 {
		return svganim.Rect{}, false
	}
	fr := framePool.Get().(*frame)
	defer func() {
		fr.reset()
		framePool.Put(fr)
	}()
	if err := s.scene.evaluate(fr, opts); err != nil {
		return svganim.Rect{}, false
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	found := false

	for i := range fr.items {
		it := &fr.items[i]
		if it.kind != itemShape || it.isMarker {
			continue
		}
		ancs := fr.ancPool[it.ancStart : it.ancStart+it.ancLen]
		matched := false
		for _, aeid := range ancs {
			if s.scene.elems[aeid].id == id {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		x0, y0, x1, y1, ok := pathBoundsTransformed(it.path, it.world)
		if ok {
			minX = min(minX, x0)
			minY = min(minY, y0)
			maxX = max(maxX, x1)
			maxY = max(maxY, y1)
			found = true
		}
	}
	if !found {
		return svganim.Rect{}, false
	}
	return svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
}
