// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// svgIcon holds data from parsed SVGs.
type svgIcon struct {
	ViewBox   struct{ X, Y, W, H float64 }
	Grads     map[string]*rasterx.Gradient
	Defs      map[string][]definition
	SVGPaths  []svgPath
	clips     map[string]*captured // clipPath and mask elements, by id
	markers   map[string]*captured // marker elements, by id
	Transform rasterx.Matrix2D
	classes   map[string][]svganim.Decl

	scene               *scene
	usesCurrentColor    bool
	gradHasCurrentColor bool
}

// Draw draws the compiled SVG icon with p using s.Transform.
func (s *svgIcon) Draw(p *painter, opacity float64) {
	s.DrawTransformed(p, opacity, s.Transform)
}

// DrawTransformed draws the icon under t in place of its Transform.
// It mutates nothing in s.
func (s *svgIcon) DrawTransformed(p *painter, opacity float64, t rasterx.Matrix2D) {
	_ = s.DrawTransformedErr(p, opacity, t)
}

// DrawTransformedErr draws the icon under t, returning any evaluation limit
// error (ErrNestingDepth or ErrExpansionLimit) without touching p.Scanner.Dest.
func (s *svgIcon) DrawTransformedErr(p *painter, opacity float64, t rasterx.Matrix2D) error {
	if s.needsSceneForStatic() {
		fr := framePool.Get().(*frame)
		err := s.scene.evaluate(fr, &evalOptions{animate: false})
		if err == nil {
			renderFrame(p, fr, nil, opacity, t)
		}
		fr.reset()
		framePool.Put(fr)
		return err
	}
	s.drawLegacyTransformed(p, opacity, t)
	return nil
}

func (s *svgIcon) drawLegacyTransformed(p *painter, opacity float64, t rasterx.Matrix2D) {
	// Each clip or mask is drawn once per drawing, for every shape under it.
	p.resetAlphaPool()
	p.Dasher.BeginDraw()
	defer p.Dasher.EndDraw()
	usedClips := false
	for i := range s.SVGPaths {
		svgp := &s.SVGPaths[i]
		if svgp.clip == nil {
			svgp.DrawTransformed(p, opacity, t)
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
