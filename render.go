// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"image"
	"sync"

	"github.com/ironpark/svgx/internal/rasterx"
)

var framePool = sync.Pool{
	New: func() any {
		return &frame{}
	},
}

func renderFrame(p *painter, fr *frame, clipsBuf *[]clipResult, opacity float64, t rasterx.Matrix2D) {
	p.resetAlphaPool()
	p.dasher.BeginDraw()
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
		p.dasher.EndDraw()
		p.currentColor = prevCC
		p.resetAlphaPool()
		if clipsBuf != nil && len(*clipsBuf) > 0 {
			clear(*clipsBuf)
		}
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
			svgp := svgPath{pathStyle: it.style, path: it.path}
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
			svgp := svgPath{pathStyle: it.style, path: it.path}
			svgp.drawThroughTrim(p, opacity, t, clip, it.trim, it.lens)
		}
	}
}

func (s *Document) drawWithPainter(p *painter, fr *frame, clipsBuf *[]clipResult, opacity float64, t rasterx.Matrix2D, opts *evalOptions) error {
	// A document restored from the compact binary form has no scene: it is
	// static, and overrides have nothing to name.
	if s.canUseFastPath(opts) {
		prevCC := p.currentColor
		p.currentColor = opts.currentColor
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
func (s *Document) forceSceneDraw(p *painter, opacity float64, t rasterx.Matrix2D) {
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

func (s *Document) canUseFastPath(opts *evalOptions) bool {
	if s.scene == nil {
		return true
	}
	if s.needsSceneForStatic() {
		return false
	}
	if opts.animate && s.Animated() {
		return false
	}
	return !opts.overrides.hasAny()
}

func (s *Document) needsSceneForStatic() bool {
	if s == nil || s.scene == nil {
		return false
	}
	return s.scene.hasStaticSceneOnly || s.gradHasCurrentColor
}

func (s *Document) drawLegacyTransformed(p *painter, opacity float64, t rasterx.Matrix2D) {
	// Each clip or mask is drawn once per drawing, for every shape under it.
	p.resetAlphaPool()
	p.dasher.BeginDraw()
	defer p.dasher.EndDraw()
	usedClips := false
	for i := range s.paths {
		svgp := &s.paths[i]
		if svgp.clip == nil {
			svgp.draw(p, opacity, t)
			continue
		}
		if !usedClips {
			usedClips = true
			if p.clipMasks == nil {
				p.clipMasks = make(map[*clipUse]clipResult, 4)
			} else {
				clear(p.clipMasks)
			}
		}
		clip := svgp.clip.maskImage(p, t, p.clipMasks)
		svgp.drawThrough(p, opacity, t, clip)
	}
	if usedClips {
		clear(p.clipMasks)
		p.resetAlphaPool()
	}
}
