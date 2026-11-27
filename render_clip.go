// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/color"

	"github.com/ironpark/svgx/internal/rasterx"
)

var whiteNRGBA = color.NRGBA{0xff, 0xff, 0xff, 0xff}

// scopeClip rasterizes the clipPath or mask scope at scopeIdx into a clipResult
// (cached in clips[scopeIdx]), reusing p's alpha mask pool and turning
// integer axis-aligned rect clipPaths into Scanner.SetClip with no mask.
// b is the target bounds in Dest coordinates (always valid even during bounds passes).
func scopeClip(p *painter, fr *frame, clips []clipResult, scopeIdx int32, t rasterx.Matrix2D, b image.Rectangle) clipResult {
	if scopeIdx < 0 || int(scopeIdx) >= len(fr.scopes) {
		return clipResult{}
	}
	if clips[scopeIdx].set {
		return clips[scopeIdx]
	}
	sc := &fr.scopes[scopeIdx]
	if sc.regEmpty {
		res := clipResult{set: true, empty: true}
		clips[scopeIdx] = res
		return res
	}
	var parent clipResult
	if sc.parent >= 0 {
		parent = scopeClip(p, fr, clips, sc.parent, t, b)
		if parent.empty {
			clips[scopeIdx] = parent
			return parent
		}
	}
	items := fr.clipItems[sc.itemStart : sc.itemStart+sc.itemCount]
	if len(items) == 0 {
		res := clipResult{set: true, empty: true}
		clips[scopeIdx] = res
		return res
	}

	targetRect := image.Rectangle{Max: b.Size()}

	// Fast path: single visible axis-aligned integer rect clipPath without sub-scope.
	if !sc.isMask && len(items) == 1 && items[0].kind == itemShape && items[0].visible && items[0].scope < 0 {
		if r, ok := axisAlignedIntRect(items[0].path, t.Mult(items[0].style.m)); ok {
			r = r.Intersect(targetRect)
			var res clipResult
			if !parent.set {
				if r.Empty() {
					res = clipResult{set: true, empty: true}
				} else {
					res = clipResult{set: true, rectOnly: true, rect: r}
				}
			} else if parent.rectOnly {
				r = r.Intersect(parent.rect)
				if r.Empty() {
					res = clipResult{set: true, empty: true}
				} else {
					res = clipResult{set: true, rectOnly: true, rect: r}
				}
			} else {
				r = r.Intersect(parent.rect)
				if r.Empty() {
					res = clipResult{set: true, empty: true}
				} else {
					res = clipResult{set: true, rect: r, mask: parent.mask}
				}
			}
			clips[scopeIdx] = res
			return res
		}
	}

	// Pre-resolve any nested clip/mask scopes referenced by items or groups in
	// this scope before touching p.clips so recursive scopes never clobber
	// p.clips's Dest/Touched/scratch state or dereference a nil Dest.
	for i := 0; i < len(items); i++ {
		it := &items[i]
		switch it.kind {
		case itemShape:
			if it.visible && it.scope >= 0 && !clips[it.scope].set {
				scopeClip(p, fr, clips, it.scope, t, b)
			}
		case itemGroupBegin:
			grp := &fr.groups[it.scope]
			if grp.opacity <= 0 {
				i = int(grp.endIdx)
				continue
			}
			if grp.scope >= 0 {
				if !clips[grp.scope].set {
					scopeClip(p, fr, clips, grp.scope, t, b)
				}
				if clips[grp.scope].empty {
					i = int(grp.endIdx)
					continue
				}
			}
		}
	}

	// For <clipPath>, classify visible shapes and check if geometric union or
	// per-child mask clipping is required.
	if !sc.isMask {
		visibleCount := 0
		hasChildMask := false
		for i := range items {
			it := &items[i]
			if it.kind != itemShape || !it.visible {
				continue
			}
			if it.scope >= 0 {
				sub := clips[it.scope]
				if sub.empty {
					continue
				}
				if sub.mask != nil {
					hasChildMask = true
				}
			}
			visibleCount++
		}
		if visibleCount == 0 {
			res := clipResult{set: true, empty: true}
			clips[scopeIdx] = res
			return res
		}
		if visibleCount >= 2 || hasChildMask {
			if p.union == nil {
				p.union = rasterx.NewUnionRasterizer(b.Dx(), b.Dy())
			} else {
				p.union.Reset(b.Dx(), b.Dy())
			}
			u := p.union
			for i := range items {
				it := &items[i]
				if it.kind != itemShape || !it.visible {
					continue
				}
				m := t.Mult(it.style.m)
				if it.scope >= 0 {
					sub := clips[it.scope]
					if sub.empty {
						continue
					}
					u.AddPathClipped(it.path, m, it.style.useNonZeroWinding, sub.rect, sub.mask)
				} else {
					u.AddPath(it.path, m, it.style.useNonZeroWinding)
				}
			}
			areaLocal := u.Bounds()
			if parent.set {
				areaLocal = areaLocal.Intersect(parent.rect)
			}
			if areaLocal.Empty() {
				res := clipResult{set: true, empty: true}
				clips[scopeIdx] = res
				return res
			}
			mask := p.allocAlpha(areaLocal, false)
			u.Rasterize(mask)
			if parent.set && parent.mask != nil {
				w := mask.Rect.Dx()
				for y := mask.Rect.Min.Y; y < mask.Rect.Max.Y; y++ {
					mRow := mask.Pix[mask.PixOffset(mask.Rect.Min.X, y) : mask.PixOffset(mask.Rect.Min.X, y)+w]
					pRow := parent.mask.Pix[parent.mask.PixOffset(mask.Rect.Min.X, y) : parent.mask.PixOffset(mask.Rect.Min.X, y)+w]
					for x := range w {
						mRow[x] = uint8((uint32(mRow[x])*uint32(pRow[x]) + 127) / 255)
					}
				}
			}
			res := clipResult{set: true, rect: mask.Rect, mask: mask}
			clips[scopeIdx] = res
			return res
		}
	}

	// For <mask>, classify explicit/default mask region rect in pixel space.
	// The region's outline is kept in p: a local would be allocated for
	// every scope, mask or not.
	p.regPath = p.regPath[:0]
	var regM rasterx.Matrix2D
	regIntRect := image.Rectangle{}
	hasRegIntRect := false
	hasRegMask := false
	if sc.isMask && sc.hasRegion {
		buildRect(&p.regPath, sc.regX, sc.regY, sc.regW, sc.regH, 0, 0, false, false)
		if len(p.regPath) == 0 {
			res := clipResult{set: true, empty: true}
			clips[scopeIdx] = res
			return res
		}
		regM = t.Mult(sc.regWorld)
		if r, ok := axisAlignedIntRect(p.regPath, regM); ok {
			r = r.Intersect(targetRect)
			if r.Empty() {
				res := clipResult{set: true, empty: true}
				clips[scopeIdx] = res
				return res
			}
			regIntRect = r
			hasRegIntRect = true
		} else {
			hasRegMask = true
		}
	}

	if p.clips == nil {
		p.clips = newPainter(0, 0, nil, image.Rectangle{})
	}
	c := p.clips
	c.dasher.SetBounds(b.Dx(), b.Dy())
	c.dasher.ShareDrawBudget(p.dasher)
	c.scanner.Targ = b

	// First pass: find touched bounding window without rasterizing.
	c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Touched = nil, nil, image.Rectangle{}
	measureItemsBounds(c, fr, clips, items, 0, len(items), t, b)
	area := c.scanner.Touched
	if parent.set {
		area = area.Intersect(parent.rect.Add(b.Min))
	}
	if hasRegIntRect {
		area = area.Intersect(regIntRect.Add(b.Min))
	}
	if hasRegMask && !area.Empty() {
		// Intersect area with the rotated/fractional mask region's touched bounds.
		c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Touched = nil, nil, image.Rectangle{}
		regStyle := defaultStyle
		regStyle.m = sc.regWorld
		regStyle.fillerColor = paint{color: whiteNRGBA}
		drawPath(c, &regStyle, p.regPath, 1, t, clipResult{}, trimSpec{}, nil)
		area = area.Intersect(c.scanner.Touched)
	}
	if area.Empty() {
		res := clipResult{set: true, empty: true}
		clips[scopeIdx] = res
		return res
	}

	var mask *image.Alpha
	if sc.isMask {
		dst := c.scratch(area)
		c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Touched = dst, nil, image.Rectangle{}
		renderItemRange(c, fr, clips, items, 0, len(items), 1, t, b)
		c.scanner.Dest = nil
		mask = p.allocAlpha(area, false)
		for i := range mask.Pix {
			px := dst.Pix[4*i : 4*i+4 : 4*i+4]
			// Premultiplied sRGB luminance (matches legacy clip.go).
			mask.Pix[i] = uint8((2126*uint32(px[0]) + 7152*uint32(px[1]) + 722*uint32(px[2])) / 10000)
		}
		if hasRegMask {
			regAlpha := p.allocAlpha(area, true)
			c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Touched = nil, regAlpha, image.Rectangle{}
			regStyle := defaultStyle
			regStyle.m = sc.regWorld
			regStyle.fillerColor = paint{color: whiteNRGBA}
			drawPath(c, &regStyle, p.regPath, 1, t, clipResult{}, trimSpec{}, nil)
			c.scanner.DestAlpha = nil
			for i := range mask.Pix {
				mask.Pix[i] = uint8((uint32(mask.Pix[i])*uint32(regAlpha.Pix[i]) + 127) / 255)
			}
		}
	} else {
		mask = p.allocAlpha(area, true)
		c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Touched = nil, mask, image.Rectangle{}
		for i := range items {
			it := &items[i]
			if it.kind != itemShape || !it.visible {
				continue
			}
			var subClip clipResult
			if it.scope >= 0 {
				subClip = clips[it.scope]
				if subClip.empty {
					continue
				}
			}
			c.currentColor = p.itemColor(it.style.color)
			drawPath(c, &it.style, it.path, 1, t, subClip, it.trim, it.lens)
		}
		c.scanner.DestAlpha = nil
	}

	mask.Rect = mask.Rect.Sub(b.Min)
	if parent.set && parent.mask != nil {
		w := mask.Rect.Dx()
		for y := mask.Rect.Min.Y; y < mask.Rect.Max.Y; y++ {
			mRow := mask.Pix[mask.PixOffset(mask.Rect.Min.X, y) : mask.PixOffset(mask.Rect.Min.X, y)+w]
			pRow := parent.mask.Pix[parent.mask.PixOffset(mask.Rect.Min.X, y) : parent.mask.PixOffset(mask.Rect.Min.X, y)+w]
			for x := range w {
				mRow[x] = uint8((uint32(mRow[x])*uint32(pRow[x]) + 127) / 255)
			}
		}
	}
	res := clipResult{set: true, rect: mask.Rect, mask: mask}
	clips[scopeIdx] = res
	return res
}
