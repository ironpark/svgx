// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image"
	"image/color"
	"math"

	"github.com/ironpark/svgx/internal/fx"
	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
	"github.com/ironpark/svgx/internal/trig"
)

func sincos(a float64) (sin, cos float64) { return trig.Sincos(a) }

// filterRun is a filter as a group is drawn through it: on box, in the
// user space world maps to the document's.
type filterRun struct {
	funcs []filterFunc
	box   svganim.Rect // what the group draws, without its strokes
	empty bool         // the group draws nothing
	world rasterx.Matrix2D
	color color.Color // currentColor
}

// deviceBox is the pixels r covers under m, all it touches.
func deviceBox(m rasterx.Matrix2D, r svganim.Rect) image.Rectangle {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{r.X, r.Y}, {r.X + r.W, r.Y}, {r.X, r.Y + r.H}, {r.X + r.W, r.Y + r.H}} {
		x, y := m.Transform(c[0], c[1])
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	if !(r.W > 0 && r.H > 0) || math.IsNaN(x0+y0+x1+y1) {
		return image.Rectangle{}
	}
	const eps = 1.0 / 64
	lim := func(v float64) int { return int(max(-1<<24, min(v, 1<<24))) }
	return image.Rect(lim(math.Floor(x0+eps)), lim(math.Floor(y0+eps)), lim(math.Ceil(x1-eps)), lim(math.Ceil(y1-eps)))
}

// box is the filter's region, in the user space of what it is on.
func (f *filterSpec) box(on svganim.Rect) svganim.Rect {
	if f.units == unitsUserSpaceOnUse {
		return svganim.Rect{
			X: f.x.resolveUser(f.vw), Y: f.y.resolveUser(f.vh),
			W: f.w.resolveUser(f.vw), H: f.h.resolveUser(f.vh),
		}
	}
	return svganim.Rect{
		X: on.X + float64(f.x.resolveOBB()*on.W), Y: on.Y + float64(f.y.resolveOBB()*on.H),
		W: f.w.resolveOBB() * on.W, H: f.h.resolveOBB() * on.H,
	}
}

// primScale is what a primitive's lengths along each axis are times.
func (f *filterSpec) primScale(on svganim.Rect) (x, y float64) {
	if f.primUnits == unitsObjectBoundingBox {
		return on.W, on.H
	}
	return 1, 1
}

// reach is how far from a pixel the filter looks, in user units.
func (f *filterSpec) reach(on svganim.Rect) float64 {
	kx, ky := f.primScale(on)
	sum := 0.0
	for i := range f.prims {
		p := &f.prims[i]
		blur := 3 * max(math.Abs(p.a*kx), math.Abs(p.b*ky))
		switch p.op {
		case "GaussianBlur":
			sum += blur
		case "DropShadow":
			sum += blur + max(math.Abs(p.k[0]*kx), math.Abs(p.k[1]*ky))
		case "Offset", "Morphology":
			sum += max(math.Abs(p.a*kx), math.Abs(p.b*ky))
		case "DisplacementMap":
			sum += math.Abs(p.a*max(kx, ky)) / 2
		case "ConvolveMatrix":
			sum += float64(max(p.kernel.W, p.kernel.H))
		}
	}
	return sum
}

// cost is about how often the filter goes over each pixel.
func (f *filterSpec) cost() int64 {
	n := 1
	for i := range f.prims {
		p := &f.prims[i]
		switch p.op {
		case "Turbulence":
			n += 4 * p.turbulence.Octaves
		case "ConvolveMatrix":
			n += 1 + p.kernel.W*p.kernel.H/4
		case "GaussianBlur", "DropShadow":
			n += 8
		default:
			n += 2 + len(p.inputs)
		}
	}
	return int64(n)
}

// visualBox is the box, in the filtered element's user space, of what the
// filter can draw.
func (fr *filterRun) visualBox() svganim.Rect {
	b := fr.box
	for i := range fr.funcs {
		f := fr.funcs[i].spec
		if f.css {
			r := f.reach(fr.box)
			b = svganim.Rect{X: b.X - r, Y: b.Y - r, W: b.W + 2*r, H: b.H + 2*r}
		} else {
			b = f.box(fr.box)
		}
	}
	return b
}

// maxFilterMargin bounds how far outside the target a filter looks.
const maxFilterMargin = 1024

// filterGroup draws items[start:end] through run, and returns the picture, in the
// coordinates of the target limit is in, or nil where there is none of it
// in limit.
func (p *painter) filterGroup(fr *frame, items []drawItem, start, end int, run *filterRun, t rasterx.Matrix2D, targetBounds, limit image.Rectangle) *image.RGBA {
	m := t.Mult(run.world)
	limit = limit.Sub(targetBounds.Min) // where t's pixels are
	place, turned := rasterx.Identity, false
	if tiny := 1e-6 * (math.Abs(m.A) + math.Abs(m.D)); math.Abs(m.B) > tiny || math.Abs(m.C) > tiny {
		// A filter works along the axes of the user space. Where those are
		// not the picture's, it is applied to a picture along them, which
		// is then put in its place.
		s := rasterx.Identity.Scale(math.Hypot(m.A, m.B), math.Hypot(m.C, m.D))
		w := run.world
		if d := float64(m.A*m.D) - float64(m.B*m.C); d == 0 || !isFinite(d) || float64(w.A*w.D) == float64(w.B*w.C) {
			return nil
		}
		place, turned = m.Mult(s.Invert()), true
		m, t = s, s.Mult(w.Invert())
	}
	scale := max(math.Hypot(m.A, m.B), math.Hypot(m.C, m.D))
	if run.empty || !(scale > 0) || math.IsInf(scale, 0) || limit.Empty() {
		return nil
	}
	view := limit
	if turned {
		view = deviceBox(place.Invert(), svganim.Rect{
			X: float64(limit.Min.X), Y: float64(limit.Min.Y), W: float64(limit.Dx()), H: float64(limit.Dy()),
		}).Inset(-1).Intersect(deviceBox(m, run.visualBox()).Inset(-2))
	}
	margin := 0.0
	for i := range run.funcs {
		margin += run.funcs[i].spec.reach(run.box) * scale
	}
	pad := int(math.Ceil(min(margin, maxFilterMargin, float64(256+2*max(view.Dx(), view.Dy()))))) + 2
	work := view.Inset(-pad)
	if !run.funcs[0].spec.css {
		// Only what is in its region counts for a filter.
		work = work.Intersect(deviceBox(m, run.funcs[0].spec.box(run.box)))
		for i := range run.funcs[1:] {
			if run.funcs[i+1].spec.css {
				work = work.Inset(-pad).Intersect(view.Inset(-pad))
			}
		}
	}
	if work.Empty() {
		return nil
	}

	// What is filtered is drawn by a painter of its own, whose target
	// reaches as far as the filter does.
	if p.filters == nil {
		p.filters = newPainter(0, 0, nil, image.Rectangle{})
	}
	c := p.filters
	b := image.Rect(0, 0, work.Dx(), work.Dy())
	src := c.scratch(b)
	c.scanner.SetBounds(b.Dx(), b.Dy())
	c.scanner.Dest, c.scanner.DestAlpha, c.scanner.Targ = src, nil, b
	c.scanner.Touched = image.Rectangle{}
	c.dasher.SetBounds(b.Dx(), b.Dy())
	c.dasher.ShareDrawBudget(p.dasher)
	p.aux(c)
	n := len(fr.scopes)
	if cap(c.scopeClips) < n {
		c.scopeClips = make([]clipResult, n)
	}
	c.scopeClips = c.scopeClips[:n]
	clear(c.scopeClips)
	used := c.alphaUsed
	shift := rasterx.Identity.Translate(float64(-work.Min.X), float64(-work.Min.Y))
	renderItemRange(c, fr, c.scopeClips, items, start, end, 1, shift.Mult(t), b)
	clear(c.scopeClips)
	c.alphaUsed = used
	c.scanner.Dest = nil

	fm := shift.Mult(m)
	pic := fx.FromRGBA(src)
	for i := range run.funcs {
		f := run.funcs[i].spec
		if p.filterWork != nil {
			if *p.filterWork -= f.cost() * int64(b.Dx()) * int64(b.Dy()); *p.filterWork < 0 {
				break
			}
		}
		pic = p.applyFilter(f, pic, fm, run)
	}
	pic.ToRGBA(src)
	src.Rect = src.Rect.Add(work.Min)
	if turned {
		out := image.NewRGBA(limit)
		resample(out, src, place.Invert())
		src = out
	}
	src.Rect = src.Rect.Add(targetBounds.Min)
	return src.SubImage(limit.Add(targetBounds.Min)).(*image.RGBA)
}

// resample draws src, which is clear around it, onto dst, inv mapping dst's
// pixels to src's.
func resample(dst, src *image.RGBA, inv rasterx.Matrix2D) {
	at := func(x, y int) []uint8 {
		if !(image.Point{X: x, Y: y}).In(src.Rect) {
			return clearPixel[:]
		}
		o := src.PixOffset(x, y)
		return src.Pix[o : o+4 : o+4]
	}
	for y := dst.Rect.Min.Y; y < dst.Rect.Max.Y; y++ {
		o := dst.PixOffset(dst.Rect.Min.X, y)
		for x := dst.Rect.Min.X; x < dst.Rect.Max.X; x, o = x+1, o+4 {
			u, v := inv.Transform(float64(x)+0.5, float64(y)+0.5)
			u, v = u-0.5, v-0.5
			fu, fv := math.Floor(u), math.Floor(v)
			if !(fu >= -1<<24 && fu <= 1<<24 && fv >= -1<<24 && fv <= 1<<24) {
				continue
			}
			wu, wv := uint32((u-fu)*256), uint32((v-fv)*256)
			ix, iy := int(fu), int(fv)
			a, b, c, d := at(ix, iy), at(ix+1, iy), at(ix, iy+1), at(ix+1, iy+1)
			for k := range 4 {
				top := uint32(a[k])*(256-wu) + uint32(b[k])*wu
				bot := uint32(c[k])*(256-wu) + uint32(d[k])*wu
				dst.Pix[o+k] = uint8((top*(256-wv) + bot*wv + 1<<15) >> 16)
			}
		}
	}
}

var clearPixel [4]uint8

// applyFilter is what f makes of src, m mapping the user space it is in to
// src's pixels.
func (p *painter) applyFilter(f *filterSpec, src *fx.Buf, m rasterx.Matrix2D, run *filterRun) *fx.Buf {
	all := image.Rect(0, 0, src.W, src.H)
	region := all
	var userBox svganim.Rect
	if !f.css {
		userBox = f.box(run.box)
		region = deviceBox(m, userBox).Intersect(all)
		src.Clip(region)
	}
	if len(f.prims) == 0 || region.Empty() {
		return fx.New(src.W, src.H)
	}
	// Lengths go by the scale along each axis, and places by the matrix.
	sx, sy := math.Hypot(m.A, m.B), math.Hypot(m.C, m.D)
	kx, ky := f.primScale(run.box)
	vector := func(x, y float64) (float64, float64) {
		x, y = x*kx, y*ky
		return float64(m.A*x) + float64(m.C*y), float64(m.B*x) + float64(m.D*y)
	}

	type picture struct {
		b      *fx.Buf
		linear bool
		sub    image.Rectangle
	}
	last := picture{src, false, region}
	results := map[string]picture{}
	// input is the picture in names, in the color space asked for. It must
	// not be written to.
	input := func(name string, linear bool) picture {
		pic := last
		switch name {
		case "":
		case "SourceGraphic", "SourceAlpha":
			pic = picture{src, false, region}
			if name == "SourceAlpha" {
				pic.b = src.Clone()
				pic.b.AlphaOnly()
			}
		case "BackgroundImage", "BackgroundAlpha", "FillPaint", "StrokePaint":
			pic = picture{fx.New(src.W, src.H), linear, region}
		default:
			if r, ok := results[name]; ok {
				pic = r
			}
		}
		if pic.linear != linear {
			pic.b = pic.b.Clone()
			pic.b.SetLinear(linear)
			pic.linear = linear
		}
		return pic
	}
	paintOf := func(pr *filterPrim) (c [4]float64) {
		col := pr.color
		if pr.current {
			col = toNRGBA(p.itemColor(run.color))
		}
		for i, v := range [3]uint8{col.R, col.G, col.B} {
			if c[i] = float64(v) / 255; pr.linear {
				c[i] = fx.Linear(c[i])
			}
		}
		c[3] = float64(col.A) / 255 * pr.alpha
		return c
	}
	flood := func(c [4]float64) (o [4]uint16) {
		for i := range 3 {
			o[i] = fx.Unit16(c[i] * c[3])
		}
		o[3] = fx.Unit16(c[3])
		return o
	}

	for i := range f.prims {
		pr := &f.prims[i]
		sub := region
		if pr.hasX || pr.hasY || pr.hasW || pr.hasH {
			sub = deviceBox(m, f.primBox(pr, userBox, run.box)).Intersect(region)
		}
		in := input(pr.in, pr.linear)
		out := picture{linear: pr.linear, sub: sub}
		switch pr.op {
		case "GaussianBlur":
			if pr.a < 0 || pr.b < 0 {
				out.b = in.b.Clone()
				break
			}
			out.b = in.b.Blur(pr.a*kx*sx, pr.b*ky*sy)
		case "Offset":
			out.b = in.b.Offset(vector(pr.a, pr.b))
		case "Flood":
			out.b = fx.New(src.W, src.H)
			out.b.Fill(sub, flood(paintOf(pr)))
		case "DropShadow":
			sh := in.b.Offset(vector(pr.k[0], pr.k[1])).Blur(pr.a*kx*sx, pr.b*ky*sy)
			c := flood(paintOf(pr))
			for j := 0; j < len(sh.Pix); j += 4 {
				a := uint32(sh.Pix[j+3])
				for k := range 4 {
					sh.Pix[j+k] = uint16((uint32(c[k])*a + 0x7fff) / 0xffff)
				}
			}
			in.b.Over(sh)
			out.b = sh
		case "Blend":
			out.b = in.b.Blend(input(pr.in2, pr.linear).b, pr.mode)
		case "Composite":
			out.b = in.b.Composite(input(pr.in2, pr.linear).b, pr.operator, pr.k)
		case "ColorMatrix":
			out.b = in.b.Clone()
			out.b.Matrix(pr.matrix)
		case "ComponentTransfer":
			out.b = in.b.Clone()
			out.b.Each(func(c [4]float64) [4]float64 {
				for k, tf := range pr.transfer {
					if tf != nil {
						c[k] = tf(c[k])
					}
				}
				return c
			})
		case "Merge":
			out.b = fx.New(src.W, src.H)
			for _, name := range pr.inputs {
				input(name, pr.linear).b.Over(out.b)
			}
		case "Morphology":
			rx, ry := math.Round(pr.a*kx*sx), math.Round(pr.b*ky*sy)
			if pr.a < 0 || pr.b < 0 || !(rx > 0 || ry > 0) {
				out.b = in.b.Clone()
				break
			}
			lim := func(v float64) int { return int(max(0, min(v, 1<<20))) }
			out.b = in.b.Morphology(lim(rx), lim(ry), pr.operator != "dilate")
		case "DisplacementMap":
			out.b = in.b.Displace(input(pr.in2, pr.linear).b, pr.a*kx*sx, pr.a*ky*sy, pr.chX, pr.chY)
		case "Turbulence":
			out.b = turbulence(pr, src.W, src.H, sub, m, f.primBox(pr, userBox, run.box))
		case "Tile":
			out.b = in.b.Tile(in.sub)
		case "ConvolveMatrix":
			if len(pr.kernel.K) == 0 {
				out.b = fx.New(src.W, src.H)
				break
			}
			out.b = in.b.Convolve(pr.kernel)
		case "DiffuseLighting", "SpecularLighting":
			l := pr.light
			l.Surface *= (sx + sy) / 2
			c := paintOf(pr)
			l.Color = [3]float64{c[0], c[1], c[2]}
			place := func(v fx.Vec) fx.Vec {
				x, y := v[0], v[1]
				if f.primUnits == unitsObjectBoundingBox {
					x, y = run.box.X+float64(x*kx), run.box.Y+float64(y*ky)
				}
				x, y = m.Transform(x, y)
				return fx.Vec{x, y, v[2] * (sx + sy) / 2}
			}
			if !l.Distant {
				l.Pos = place(l.Pos)
				at := place(l.At)
				l.At = fx.Vec{at[0] - l.Pos[0], at[1] - l.Pos[1], at[2] - l.Pos[2]}.Unit()
			}
			out.b = in.b.Lit(&l)
		case "Image":
			tmp := image.NewRGBA(all)
			if pr.img != nil {
				if box, im, ok := pr.img.place(f.primBox(pr, userBox, run.box), pr.aspect); ok {
					var path rasterx.Path
					buildRect(&path, box.X, box.Y, box.W, box.H, 0, 0, false, false)
					st := defaultStyle
					st.m = m
					st.fillerColor = paint{img: &imagePaint{img: pr.img, m: im}}
					ip := newPainter(src.W, src.H, tmp, all)
					drawPath(ip, &st, path, 1, rasterx.Identity, clipResult{}, trimSpec{}, nil)
				}
			}
			out.b = fx.FromRGBA(tmp)
			out.linear = false
		default:
			out.b = in.b.Clone()
		}
		if sub != all {
			out.b.Clip(sub)
		}
		last = out
		if pr.result != "" {
			results[pr.result] = out
		}
	}
	if last.linear {
		last.b = last.b.Clone()
		last.b.SetLinear(false)
	}
	return last.b
}

// primBox is a primitive's subregion in user space: the filter's region
// where it does not say otherwise.
func (f *filterSpec) primBox(p *filterPrim, region, on svganim.Rect) svganim.Rect {
	b := region
	set := func(has bool, to *float64, l maskLength, vp, at, size float64) {
		switch {
		case !has:
		case f.primUnits == unitsObjectBoundingBox:
			*to = at + float64(l.resolveOBB()*size)
		default:
			*to = l.resolveUser(vp)
		}
	}
	set(p.hasX, &b.X, p.x, f.vw, on.X, on.W)
	set(p.hasY, &b.Y, p.y, f.vh, on.Y, on.H)
	set(p.hasW, &b.W, p.w, f.vw, 0, on.W)
	set(p.hasH, &b.H, p.h, f.vh, 0, on.H)
	return b
}

func turbulence(p *filterPrim, w, h int, sub image.Rectangle, m rasterx.Matrix2D, box svganim.Rect) *fx.Buf {
	out := fx.New(w, h)
	t := p.turbulence
	if t.FreqX < 0 || t.FreqY < 0 || math.Abs(float64(m.A*m.D)-float64(m.B*m.C)) < 1e-12 {
		return out
	}
	t.TileX, t.TileY, t.TileW, t.TileH = box.X, box.Y, box.W, box.H
	inv := m.Invert()
	for y := sub.Min.Y; y < sub.Max.Y; y++ {
		for x := sub.Min.X; x < sub.Max.X; x++ {
			ux, uy := inv.Transform(float64(x)+0.5, float64(y)+0.5)
			if math.Abs(ux*t.FreqX) > 1e6 || math.Abs(uy*t.FreqY) > 1e6 {
				continue
			}
			c := p.noise.At(&t, ux, uy)
			o := out.Pix[4*(w*y+x):]
			for k := range 3 {
				o[k] = fx.Unit16(c[k] * c[3])
			}
			o[3] = fx.Unit16(c[3])
		}
	}
	return out
}
