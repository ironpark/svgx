// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// basicShape is one of CSS's basic shapes, as a clip-path is given: inset(),
// circle(), polygon() and so on, in a box of the element's.
type basicShape struct {
	name string
	args string
	box  string // the box's keyword, "" for the default
}

// parseBasicShape reads a clip-path that is a shape, a box or both.
func parseBasicShape(v string) (*basicShape, bool) {
	s := &basicShape{}
	for _, tok := range splitTopLevel(v) {
		low := strings.ToLower(tok)
		if open := strings.IndexByte(tok, '('); open > 0 && s.name == "" && strings.HasSuffix(tok, ")") {
			s.name, s.args = low[:open], strings.TrimSpace(tok[open+1:len(tok)-1])
			continue
		}
		switch low {
		case "border-box", "padding-box", "content-box", "margin-box", "fill-box", "stroke-box", "view-box":
			if s.box != "" {
				return nil, false
			}
			s.box = low
		default:
			return nil, false
		}
	}
	if s.name == "" && s.box == "" {
		return nil, false
	}
	var p rasterx.Path
	_, ok := s.build(&p, svganim.Rect{W: 100, H: 100}, 16)
	return s, ok
}

// build appends the shape in box to dst, and reports whether it is to be
// filled by the even-odd rule.
func (s *basicShape) build(dst *rasterx.Path, box svganim.Rect, em float64) (evenOdd, ok bool) {
	lc := lengthCtx{vw: box.W, vh: box.H, em: em}
	args, round, hasRound := s.args, "", false
	if i := strings.Index(strings.ToLower(args), "round"); i >= 0 && s.name != "path" {
		args, round, hasRound = strings.TrimSpace(args[:i]), strings.TrimSpace(args[i+len("round"):]), true
	}
	sides := func(want ...int) ([]float64, bool) {
		var v []float64
		for i, tok := range splitTopLevel(args) {
			ax := axisY
			if i%2 == 1 != (s.name == "xywh") {
				ax = axisX
			}
			l, err := parseLength(tok, lc, ax)
			if err != nil || !isFinite(l) {
				return nil, false
			}
			v = append(v, l)
		}
		for _, n := range want {
			if len(v) == n {
				return v, true
			}
		}
		return nil, false
	}
	switch s.name {
	case "":
		buildRect(dst, box.X, box.Y, box.W, box.H, 0, 0, false, false)
		return false, true
	case "inset", "rect", "xywh":
		var x0, y0, x1, y1 float64
		if s.name == "inset" {
			v, ok := sides(1, 2, 3, 4)
			if !ok {
				return false, false
			}
			// As a margin's: the sides that are not given are as those across.
			// A percentage of the one length for all is of each side's axis.
			t := [4]float64{v[0], v[0], v[0], v[0]}
			if len(v) == 1 {
				h, _ := parseLength(args, lc, axisX)
				t[1], t[3] = h, h
			}
			if len(v) > 1 {
				t[1], t[3] = v[1], v[1]
			}
			if len(v) > 2 {
				t[2] = v[2]
			}
			if len(v) > 3 {
				t[3] = v[3]
			}
			x0, y0, x1, y1 = t[3], t[0], box.W-t[1], box.H-t[2]
		} else if s.name == "rect" {
			args = strings.ReplaceAll(strings.ToLower(args), "auto", "none")
			toks := splitTopLevel(args)
			if len(toks) != 4 {
				return false, false
			}
			v := [4]float64{0, box.W, box.H, 0}
			for i, tok := range toks {
				if tok == "none" {
					continue
				}
				ax := axisY
				if i%2 == 1 {
					ax = axisX
				}
				l, err := parseLength(tok, lc, ax)
				if err != nil || !isFinite(l) {
					return false, false
				}
				v[i] = l
			}
			x0, y0, x1, y1 = v[3], v[0], v[1], v[2]
		} else {
			v, ok := sides(4)
			if !ok {
				return false, false
			}
			x0, y0, x1, y1 = v[0], v[1], v[0]+v[2], v[1]+v[3]
		}
		var r [4][2]float64
		if hasRound {
			var ok bool
			if r, ok = cornerRadii(round, lc); !ok {
				return false, false
			}
		}
		if x1 > x0 && y1 > y0 {
			roundedBox(dst, box.X+x0, box.Y+y0, x1-x0, y1-y0, r)
		}
		return false, true
	case "circle", "ellipse":
		radii, at := args, ""
		if low := strings.ToLower(args); low == "at" || strings.HasPrefix(low, "at ") {
			radii, at = "", args[2:]
		} else if i := strings.Index(low, " at "); i >= 0 {
			radii, at = args[:i], args[i+4:]
		}
		cx, cy, ok := shapePosition(at, lc)
		if !ok {
			return false, false
		}
		near := func(c, size float64) float64 { return min(abs(c), abs(size-c)) }
		far := func(c, size float64) float64 { return max(abs(c), abs(size-c)) }
		size := func(tok string, ax lengthAxis) (float64, bool) {
			x, y := near(cx, box.W), near(cy, box.H)
			switch strings.ToLower(tok) {
			case "closest-side":
			case "farthest-side":
				x, y = far(cx, box.W), far(cy, box.H)
				if s.name == "circle" {
					return max(x, y), true
				}
			default:
				l, err := parseLength(tok, lc, ax)
				return l, err == nil && l >= 0 && isFinite(l)
			}
			switch {
			case s.name == "circle":
				return min(x, y), true
			case ax == axisX:
				return x, true
			}
			return y, true
		}
		toks := splitTopLevel(radii)
		var rx, ry float64
		if s.name == "circle" {
			if len(toks) == 0 {
				toks = []string{"closest-side"}
			}
			if len(toks) != 1 {
				return false, false
			}
			rx, ok = size(toks[0], axisDiag)
			ry = rx
		} else {
			if len(toks) == 0 {
				toks = []string{"closest-side", "closest-side"}
			}
			if len(toks) != 2 {
				return false, false
			}
			var ok2 bool
			rx, ok = size(toks[0], axisX)
			ry, ok2 = size(toks[1], axisY)
			ok = ok && ok2
		}
		if !ok {
			return false, false
		}
		buildEllipse(dst, box.X+cx, box.Y+cy, rx, ry)
		return false, true
	case "polygon":
		var pts []float64
		for i, p := range strings.Split(args, ",") {
			toks := splitTopLevel(p)
			if i == 0 && len(toks) == 1 {
				switch strings.ToLower(toks[0]) {
				case "evenodd":
					evenOdd = true
					continue
				case "nonzero":
					continue
				}
			}
			if len(toks) != 2 {
				return false, false
			}
			x, err := parseLength(toks[0], lc, axisX)
			y, err2 := parseLength(toks[1], lc, axisY)
			if err != nil || err2 != nil || !isFinite(x) || !isFinite(y) {
				return false, false
			}
			pts = append(pts, box.X+x, box.Y+y)
		}
		buildPoly(dst, pts, true)
		return evenOdd, len(pts) > 0
	case "path":
		d := args
		if rule, rest, ok := strings.Cut(d, ","); ok {
			switch strings.ToLower(strings.TrimSpace(rule)) {
			case "evenodd":
				evenOdd, d = true, strings.TrimSpace(rest)
			case "nonzero":
				d = strings.TrimSpace(rest)
			}
		}
		if len(d) < 2 || d[0] != d[len(d)-1] || d[0] != '"' && d[0] != '\'' {
			return false, false
		}
		var pc pathParser
		if pc.compilePath(d[1:len(d)-1]) != nil {
			return false, false
		}
		a := rasterx.MatrixAdder{Adder: dst, M: rasterx.Identity.Translate(box.X, box.Y)}
		pc.Path.AddTo(&a)
		return evenOdd, true
	}
	return false, false
}

func abs(v float64) float64 { return max(v, -v) }

// shapePosition reads the position of a shape's center.
func shapePosition(s string, lc lengthCtx) (x, y float64, ok bool) {
	toks := splitTopLevel(strings.ToLower(s))
	x, y = lc.vw/2, lc.vh/2
	keyword := func(tok string) (v float64, ax lengthAxis, ok bool) {
		switch tok {
		case "left":
			return 0, axisX, true
		case "right":
			return lc.vw, axisX, true
		case "top":
			return 0, axisY, true
		case "bottom":
			return lc.vh, axisY, true
		}
		return 0, axisX, false
	}
	if len(toks) == 4 {
		// Each a side, and how far from it.
		for i := 0; i < 4; i += 2 {
			v, ax, ok := keyword(toks[i])
			d, err := parseLength(toks[i+1], lc, ax)
			if !ok || err != nil {
				return 0, 0, false
			}
			if v > 0 || toks[i] == "right" || toks[i] == "bottom" {
				d = v - d
			}
			if ax == axisX {
				x = d
			} else {
				y = d
			}
		}
		return x, y, isFinite(x) && isFinite(y)
	}
	if len(toks) > 2 {
		return 0, 0, false
	}
	for i, tok := range toks {
		if tok == "center" {
			continue
		}
		v, ax, ok := keyword(tok)
		if !ok {
			ax = axisX
			if i == 1 {
				ax = axisY
			}
			var err error
			if v, err = parseLength(tok, lc, ax); err != nil {
				return 0, 0, false
			}
		}
		if ax == axisX {
			x = v
		} else {
			y = v
		}
	}
	return x, y, isFinite(x) && isFinite(y)
}

// cornerRadii reads a border-radius: from the top left corner clockwise.
func cornerRadii(s string, lc lengthCtx) (r [4][2]float64, ok bool) {
	hor, ver, both := strings.Cut(s, "/")
	if !both {
		ver = hor
	}
	for k, part := range [2]string{hor, ver} {
		toks := splitTopLevel(part)
		if len(toks) == 0 || len(toks) > 4 {
			return r, false
		}
		for i := range 4 {
			j := i
			if j >= len(toks) {
				j -= 2
			}
			if j < 0 || j >= len(toks) {
				j = 0
			}
			l, err := parseLength(toks[j], lc, [2]lengthAxis{axisX, axisY}[k])
			if err != nil || !(l >= 0) || !isFinite(l) {
				return r, false
			}
			r[i][k] = l
		}
	}
	return r, true
}

// roundedBox appends a box with elliptic corners of the radii r, made
// smaller all alike where two do not fit on a side.
func roundedBox(dst *rasterx.Path, x, y, w, h float64, r [4][2]float64) {
	k := 1.0
	for _, s := range [4][2]float64{
		{r[0][0] + r[1][0], w}, {r[2][0] + r[3][0], w}, {r[1][1] + r[2][1], h}, {r[3][1] + r[0][1], h},
	} {
		if s[0] > s[1] {
			k = min(k, s[1]/s[0])
		}
	}
	const c = 0.5522847498307936 // of a quarter circle's Bézier curve
	pt := rasterx.ToFixedP
	for i := range r {
		r[i][0] *= k
		r[i][1] *= k
	}
	x1, y1 := x+w, y+h
	dst.Start(pt(x+r[0][0], y))
	dst.Line(pt(x1-r[1][0], y))
	corner := func(ax, ay, bx, by, cx, cy, rx, ry float64) {
		if rx > 0 && ry > 0 {
			dst.CubeBezier(pt(ax, ay), pt(bx, by), pt(cx, cy))
		}
	}
	q := 1 - c
	corner(x1-float64(q*r[1][0]), y, x1, y+float64(q*r[1][1]), x1, y+r[1][1], r[1][0], r[1][1])
	dst.Line(pt(x1, y1-r[2][1]))
	corner(x1, y1-float64(q*r[2][1]), x1-float64(q*r[2][0]), y1, x1-r[2][0], y1, r[2][0], r[2][1])
	dst.Line(pt(x+r[3][0], y1))
	corner(x+float64(q*r[3][0]), y1, x, y1-float64(q*r[3][1]), x, y1-r[3][1], r[3][0], r[3][1])
	dst.Line(pt(x, y+r[0][1]))
	corner(x, y+float64(q*r[0][1]), x+float64(q*r[0][0]), y, x+r[0][0], y, r[0][0], r[0][1])
	dst.Stop(true)
}

// pushShapeClip returns the scope of what is drawn in the shape s, on an
// element whose fill is in box.
func (ev *evaluator) pushShapeClip(s *basicShape, eid svganim.ElemID, st *evalState, box svganim.Rect, parent int32) int32 {
	lc := ev.sc.lens[eid]
	switch s.box {
	case "view-box":
		box = svganim.Rect{W: lc.vw, H: lc.vh}
	case "stroke-box", "border-box", "margin-box", "":
		if w := st.style.lineWidth / 2; w > 0 && !st.style.linerColor.none() && s.name != "" {
			box = svganim.Rect{X: box.X - w, Y: box.Y - w, W: box.W + 2*w, H: box.H + 2*w}
		}
	}
	from := len(ev.fr.pathScratch)
	evenOdd, _ := s.build(&ev.fr.pathScratch, box, lc.em)
	return ev.pushPathClip(st.world, ev.fr.pathScratch[from:len(ev.fr.pathScratch):len(ev.fr.pathScratch)], !evenOdd, parent)
}
