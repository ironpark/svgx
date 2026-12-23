// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
)

// svgPath binds a style to a path.
type svgPath struct {
	pathStyle
	path rasterx.Path
}

// drawPath draws path in style st with p under t at opacity, clipped or masked
// by clip where it is set, its stroke cut to trim. It changes neither st nor
// path, so that a document can be drawn from several goroutines at once.
func drawPath(p *painter, st *pathStyle, path rasterx.Path, opacity float64, t rasterx.Matrix2D, clip clipResult, trim trimSpec, lt *lengthTable) {
	if clip.empty {
		return
	}
	if clip.set {
		p.scanner.SetClip(clip.rect)
		p.scanner.SetAlphaMask(clip.mask)
		defer func() {
			p.scanner.SetClip(image.Rectangle{})
			p.scanner.SetAlphaMask(nil)
		}()
	}
	if st.order&strokeFirst != 0 {
		strokePath(p, st, path, opacity, t, trim, lt)
		fillPath(p, st, path, opacity, t)
		return
	}
	fillPath(p, st, path, opacity, t)
	strokePath(p, st, path, opacity, t, trim, lt)
}

func fillPath(p *painter, st *pathStyle, path rasterx.Path, opacity float64, t rasterx.Matrix2D) {
	if st.fillerColor.none() {
		return
	}
	r, rf, adder := p.dasher, &p.dasher.Filler, &p.adder
	adder.M = t.Mult(st.m)
	r.Clear()
	adder.Adder = rf
	path.AddTo(adder)
	rf.SetWinding(st.useNonZeroWinding)
	rf.SetPaint(st.fillerColor.paint(p, path, st.fillOpacity*opacity, adder.M, st.fine))
	rf.Draw()
}

func strokePath(p *painter, st *pathStyle, path rasterx.Path, opacity float64, t rasterx.Matrix2D, trim trimSpec, lt *lengthTable) {
	if st.linerColor.none() || !(st.lineWidth > 0) {
		return
	}
	r, adder := p.dasher, &p.adder
	adder.M = t.Mult(st.m)
	tMode, trimA, trimB := trim.classify()
	if tMode == trimEmpty {
		return
	}
	r.Clear()
	// A stroke's outline overlaps itself where it turns: non-zero
	// fills it all, whatever the fill's rule.
	r.SetWinding(true)
	adder.Adder = r
	lineGap := st.lineGap
	if lineGap == nil {
		lineGap = defaultStyle.lineGap
	}
	lineCap := st.lineCap
	if lineCap == nil {
		lineCap = defaultStyle.lineCap
	}
	leadLineCap := lineCap
	if st.leadLineCap != nil {
		leadLineCap = st.leadLineCap
	}
	// A stroke is as wide as its transform makes it: user units, not
	// pixels. Where the transform keeps shapes, turning and scaling
	// alike in every direction, the stroke of the placed path at the
	// scaled width is that stroke. Elsewhere the outline itself has to
	// be transformed, being wider along one axis than the other. It is
	// then made of the path scaled alike in both, by as much as the
	// transform stretches where it stretches most, so that the rest
	// of the transform, which places it, only ever shrinks: what the
	// stroker rounds to a 64th stays within a 64th of a pixel, and
	// curves are flattened finely enough for the pixels they cover.
	m := adder.M
	sq := float64(m.A*m.A) + float64(m.B*m.B) + float64(m.C*m.C) + float64(m.D*m.D)
	det := float64(m.A*m.D) - float64(m.B*m.C)
	scale := math.Sqrt((sq + math.Sqrt(max(float64(sq*sq)-float64(4*det*det), 0))) / 2)
	if scale == 0 {
		return // nothing of the picture is left to see
	}
	// userScale is what a stroke's lengths are times, in the space it is
	// made in.
	userScale := scale
	dashOffset := st.dashOffset
	if st.nonScaling {
		userScale = 1
	} else if st.fine != 0 {
		userScale *= st.fine
		dashOffset *= st.fine
	}
	boundsOnly := p.scanner.Dest == nil && p.scanner.DestAlpha == nil
	dash := st.dash
	if boundsOnly {
		// Measurement pass uses the undashed stroke envelope so dash
		// generation and per-draw transition charging happen only once,
		// during the paint pass.
		dash = nil
	} else if len(dash) > 0 {
		p.dash = p.dash[:0]
		for _, d := range dash {
			p.dash = append(p.dash, d*userScale)
		}
		dash = p.dash
	}
	const near = 1e-9
	turned := math.Abs(m.A-m.D) <= near*scale && math.Abs(m.B+m.C) <= near*scale
	flipped := math.Abs(m.A+m.D) <= near*scale && math.Abs(m.B-m.C) <= near*scale
	if !turned && !flipped && !st.nonScaling {
		adder.M = rasterx.Matrix2D{A: scale, D: scale}
		p.outline.Adder = &r.Filler
		p.outline.M = rasterx.Matrix2D{A: m.A / scale, B: m.B / scale, C: m.C / scale, D: m.D / scale, E: m.E, F: m.F}
		r.Out = &p.outline
		defer func() { r.Out = nil }()
	}
	// The stroker halves the width: rounded to a whole half, it is
	// within a 64th of what was asked for.
	r.SetStroke(2*fixed.Int26_6(math.Round(st.lineWidth*userScale*32)),
		fixed.Int26_6(st.miterLimit*64), leadLineCap, lineCap,
		lineGap, st.lineJoin, dash, st.dashOffset*userScale)
	if tMode == trimCut {
		if lt == nil {
			lt = buildLengthTable(path)
		}
		emitTrimmedStroke(lt, trimA, trimB, adder.M, r, len(r.Dashes) > 0, dashOffset, scale)
	} else {
		addStroked(path, adder)
	}
	r.SetPaint(st.linerColor.paint(p, path, st.lineOpacity*opacity, m, st.fine))
	r.Draw()
}

// addStroked adds path to q, to be stroked. A closed subpath that goes
// nowhere is an open one there: it has no way to turn, but its caps show.
func addStroked(path rasterx.Path, q *rasterx.MatrixAdder) {
	done, from, moved := 0, 0, true
	for i := 0; i < len(path); {
		n := 1
		switch rasterx.PathCommand(path[i]) {
		case rasterx.PathMoveTo:
			from, moved = i, false
			i += 3
			continue
		case rasterx.PathLineTo:
			n = 3
		case rasterx.PathQuadTo:
			n = 5
		case rasterx.PathCubicTo:
			n = 7
		case rasterx.PathClose:
			if !moved {
				path[done:from].AddTo(q)
				p := fixed.Point26_6{X: path[from+1], Y: path[from+2]}
				q.Start(p)
				q.Line(p)
				q.Stop(false)
				done = i + 1
			}
			moved = true
		}
		for j := i + 1; j < i+n; j += 2 {
			moved = moved || path[j] != path[from+1] || path[j+1] != path[from+2]
		}
		i += n
	}
	path[done:].AddTo(q)
}

// paint is p as drawn at opacity for path, in the user space m maps: a
// gradient in that space or in the path's bounding box there, its fill's,
// for the stroke too, which SVG leaves out of it.
func (p paint) paint(pt *painter, path rasterx.Path, opacity float64, m rasterx.Matrix2D, fine float64) rasterx.Paint {
	if fine != 0 {
		m = m.Scale(fine, fine) // that of the user space, not of the path
	}
	if p.current {
		c := pt.currentColor
		if c == nil {
			c = color.NRGBA{0, 0, 0, 0xff}
		}
		return rasterx.ColorPaint(rasterx.ApplyOpacity(c, opacity))
	}
	if p.img != nil {
		return p.img.paint(&pt.imgSpan, opacity, m)
	}
	if p.patIdx > 0 {
		return pt.patternPaint(p.patIdx-1, opacity, m)
	}
	if p.grad == nil {
		return rasterx.ColorPaint(rasterx.ApplyOpacity(p.color, opacity))
	}
	resolved := pt.resolveGrad(p.grad, pt.currentColor)
	g := *resolved
	if g.Units == rasterx.ObjectBoundingBox {
		minX, minY, maxX, maxY := path.Bounds()
		if minX >= maxX || minY >= maxY {
			// A box without width or height, as a line's, has no place
			// for the gradient, which SVG says is then not drawn.
			return rasterx.Paint{}
		}
		if fine != 0 {
			minX, minY, maxX, maxY = minX/fine, minY/fine, maxX/fine, maxY/fine
		}
		g.Bounds.X, g.Bounds.Y = minX, minY
		g.Bounds.W, g.Bounds.H = maxX-minX, maxY-minY
	}
	table := pt.gradTable(resolved, opacity)
	return g.FillSpan(&pt.gradSpan, table, opacity, m)
}
