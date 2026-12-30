// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"math"
	"slices"
	"strings"
	"unicode"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
	"github.com/ironpark/svgx/internal/trig"
)

// textRun is a stretch of a <text> in the style of one of its elements.
type textRun struct {
	node svganim.ElemID
	path rasterx.Path
}

// textChar is a character of a <text>, and where the text's attributes and
// its layout put it.
type textChar struct {
	r        rune
	node     int // index of its textNode
	x, y     float64
	dx, dy   float64 // NaN where not given, as x, y and rotate
	rotate   float64
	font     *sfnt.Font
	gid      sfnt.GlyphIndex
	adv      float64 // along the line, without what spacing adds
	before   float64 // kerning and spacing before it
	stretch  float64 // of the glyph along the line
	px, py   float64 // the place of its origin
	angle    float64
	rotated  bool // on its side, in a vertical line
	upright  bool
	hidden   bool // off its path
	onPath   int  // 1-based index of its textPath
	newChunk bool
}

// textNode is an element in a <text>.
type textNode struct {
	id svganim.ElemID
	ts textStyle
}

// textGuide is a <textPath>'s path.
type textGuide struct {
	lt    *lengthTable
	m     rasterx.Matrix2D
	start float64
}

var nan = math.NaN()

// textLayout lays out one <text>.
type textLayout struct {
	sc      *scene
	patchOf func(svganim.ElemID) *stylePatch
	chars   []textChar
	nodes   []textNode
	guides  []textGuide
	buf     sfnt.Buffer
}

// layoutText lays out the <text> eid in the style ts, or, if override is
// not nil, that text in place of its content. patchOf gives the style of the
// elements in it.
func (sc *scene) layoutText(eid svganim.ElemID, ts textStyle, override *string, patchOf func(svganim.ElemID) *stylePatch) []textRun {
	l := &textLayout{sc: sc, patchOf: patchOf}
	l.walk(eid, ts, 0, override, 0)
	l.dropSpace()
	if len(l.chars) == 0 {
		return nil
	}
	l.place()
	return l.outline()
}

// walk gathers the characters of id's content, and gives them the positions
// its attributes have for them, those of an inner element first.
func (l *textLayout) walk(id svganim.ElemID, ts textStyle, onPath int, override *string, depth int) {
	if depth > l.sc.doc.limits.depth {
		return
	}
	e := &l.sc.elems[id]
	node := len(l.nodes)
	l.nodes = append(l.nodes, textNode{id: id, ts: ts})
	first := len(l.chars)
	if override != nil {
		l.add(*override, node, onPath)
	} else {
		for _, cid := range e.children {
			c := &l.sc.elems[cid]
			switch c.tag {
			case "#text":
				for _, a := range c.attrs {
					if a.Name.Local == "v" {
						l.add(a.Value, node, onPath)
					}
				}
			case "tspan", "a", "textPath":
				sp := l.patchOf(cid)
				if sp != nil && sp.bits&pbDisplay != 0 && sp.displayNone {
					continue
				}
				cts, on := ts, onPath
				cts.apply(sp)
				if c.tag == "textPath" {
					g, ok := l.guide(cid, cts.fontSize)
					if !ok {
						continue // a textPath without its path is not drawn
					}
					l.guides = append(l.guides, g)
					on = len(l.guides)
				}
				l.walk(cid, cts, on, nil, depth+1)
			}
		}
	}

	lc := l.sc.lens[id]
	lc.em = ts.fontSize
	// The positions are for the characters that are left once space has been
	// collapsed; a mark of 0 is on those that will not be.
	var own []*textChar
	for i := first; i < len(l.chars); i++ {
		if l.chars[i].r != 0 {
			own = append(own, &l.chars[i])
		}
	}
	if len(own) == 0 {
		return
	}
	for _, a := range e.attrs {
		if a.Name.Space != "" {
			continue
		}
		var field func(*textChar) *float64
		ax := axisX
		switch a.Name.Local {
		case "x":
			field = func(c *textChar) *float64 { return &c.x }
		case "y":
			ax, field = axisY, func(c *textChar) *float64 { return &c.y }
		case "dx":
			field = func(c *textChar) *float64 { return &c.dx }
		case "dy":
			ax, field = axisY, func(c *textChar) *float64 { return &c.dy }
		case "rotate":
			field = func(c *textChar) *float64 { return &c.rotate }
		default:
			continue
		}
		if e.tag == "textPath" || e.tag == "a" {
			continue
		}
		list, err := parseLengthList(a.Value, lc, ax)
		if err != nil || len(list) == 0 {
			continue
		}
		for i, c := range own {
			if i >= len(list) && a.Name.Local != "rotate" {
				break
			}
			// The last rotation is that of all the characters after it.
			if v := list[min(i, len(list)-1)]; math.IsNaN(*field(c)) && isFinite(v) {
				*field(c) = v
			}
		}
	}
	for _, a := range e.attrs {
		if a.Name.Local == "textLength" && a.Name.Space == "" {
			if v, err := parseLength(a.Value, lc, axisX); err == nil && v > 0 && isFinite(v) {
				l.shape(first)
				l.fit(own, v, textStretchGlyphs(e.attrs))
			}
		}
	}
}

// add appends s's characters. Space that collapses becomes a 0, which
// dropSpace takes out.
func (l *textLayout) add(s string, node, onPath int) {
	ts := &l.nodes[node].ts
	wordStart := true
	for _, v := range slices.Backward(l.chars) {
		if r := v.r; r != 0 {
			wordStart = r == ' '
			break
		}
	}
	atSpace := wordStart
	for _, r := range s {
		if r == '\t' || r == '\n' || r == '\r' {
			r = ' '
		}
		switch ts.transform {
		case transformUpper:
			r = unicode.ToUpper(r)
		case transformLower:
			r = unicode.ToLower(r)
		case transformCapitalize:
			if wordStart {
				r = unicode.ToUpper(r)
			}
		}
		wordStart = r == ' '
		if r == ' ' && atSpace && !ts.preserveSpace {
			r = 0
		} else {
			atSpace = r == ' '
		}
		l.chars = append(l.chars, textChar{
			r: r, node: node, onPath: onPath, stretch: 1,
			x: nan, y: nan, dx: nan, dy: nan, rotate: nan,
		})
	}
}

// dropSpace takes out the space that has collapsed, and that at the end.
func (l *textLayout) dropSpace() {
	for i := len(l.chars) - 1; i >= 0; i-- {
		c := &l.chars[i]
		if c.r == 0 {
			continue
		}
		if c.r != ' ' || l.nodes[c.node].ts.preserveSpace {
			break
		}
		c.r = 0
	}
	out := l.chars[:0]
	for _, c := range l.chars {
		if c.r != 0 {
			out = append(out, c)
		}
	}
	l.chars = out
}

// guide reads the <textPath> id.
func (l *textLayout) guide(id svganim.ElemID, em float64) (g textGuide, ok bool) {
	sc := l.sc
	href := elemHref(&sc.elems[id])
	if !strings.HasPrefix(href, "#") || len(sc.byID[href[1:]]) == 0 {
		return g, false
	}
	target := sc.byID[href[1:]][0]
	t := &sc.elems[target]
	if t.geom == nil || t.geom.kind == geomUse || t.geom.kind == geomImage || len(t.path) == 0 {
		return g, false
	}
	g.lt = t.getLengthTable()
	if !(g.lt.total > 0) {
		return g, false
	}
	var ctx boundsCtx
	g.m = sc.staticLocalMatrixCtx(target, 0, true, &ctx)
	for _, a := range sc.elems[id].attrs {
		if a.Name.Local == "startOffset" {
			if v, err := parseLength(a.Value, lengthCtx{vw: g.lt.total, em: em}, axisX); err == nil && isFinite(v) {
				g.start = v
				if t.pathLen > 0 && !strings.HasSuffix(strings.TrimSpace(a.Value), "%") {
					g.start = v * g.lt.total / t.pathLen
				}
			}
		}
	}
	return g, true
}

// at is the place d along the guide, and the way it runs there.
func (g *textGuide) at(d float64) (x, y, angle float64, ok bool) {
	if d < 0 || d > g.lt.total {
		return 0, 0, 0, false
	}
	for i := range g.lt.subpaths {
		s := &g.lt.subpaths[i]
		for j := range s.segs {
			seg := &s.segs[j]
			if d > seg.cum && !(i == len(g.lt.subpaths)-1 && j == len(s.segs)-1) {
				continue
			}
			if seg.len <= 0 {
				continue
			}
			t := seg.paramAtLength(d - (seg.cum - seg.len))
			// The tangent is that of what is left of the curve, or at its
			// end, of what comes before.
			a, b := t, min(1, t+1e-3)
			if b-a < 5e-4 {
				a, b = max(0, t-1e-3), t
			}
			_, pts := splitSeg(seg, a, b)
			n := 2
			if seg.kind == arcQuad {
				n = 4
			} else if seg.kind == arcCubic {
				n = 6
			}
			x0, y0 := g.m.Transform(pts[0], pts[1])
			x1, y1 := g.m.Transform(pts[n], pts[n+1])
			x, y = x0, y0
			if a < t {
				x, y = x1, y1
			}
			return x, y, trig.Atan2(y1-y0, x1-x0), true
		}
	}
	return 0, 0, 0, false
}

// shape finds the glyphs of the characters from first on, and how far each
// goes.
func (l *textLayout) shape(first int) {
	custom := l.sc.doc.fonts
	prev := -1
	for i := first - 1; i >= 0 && prev < 0; i-- {
		if l.chars[i].r != 0 {
			prev = i
		}
	}
	for i := first; i < len(l.chars); i++ {
		c := &l.chars[i]
		if c.r == 0 {
			continue
		}
		if c.font != nil {
			prev = i
			continue
		}
		ts := &l.nodes[c.node].ts
		if !(ts.fontSize > 0) || !isFinite(ts.fontSize) {
			continue
		}
		primary, _ := resolveTextFont(custom, ts.bold, ts.italic, ts.mono, ts.serif)
		if primary == nil {
			continue
		}
		f, gid := resolveTextGlyphWithFS(custom, &l.buf, primary, c.r)
		if f == nil || f.UnitsPerEm() <= 0 {
			continue
		}
		c.font, c.gid = f, gid
		ppem := fixed.I(int(f.UnitsPerEm()))
		scale := ts.fontSize / float64(f.UnitsPerEm()) / 64
		if adv, err := f.GlyphAdvance(&l.buf, gid, ppem, xfont.HintingNone); err == nil {
			c.adv = float64(adv) * scale
		}
		if ts.vertical && c.onPath == 0 {
			if c.upright = isWide(c.r); c.upright {
				c.px = -c.adv / 2 // kept until it is placed
				c.adv = ts.fontSize
			} else {
				c.rotated = true
			}
		}
		if prev >= 0 {
			p := &l.chars[prev]
			if p.font == f && p.node == c.node && !c.upright {
				if k, err := f.Kern(&l.buf, p.gid, gid, ppem, xfont.HintingNone); err == nil {
					c.before += float64(k) * scale
				}
			}
			pts := &l.nodes[p.node].ts
			c.before += pts.letterSpacing
			if p.r == ' ' || p.r == '\u00a0' {
				c.before += pts.wordSpacing
			}
		}
		prev = i
	}
}

// isWide reports whether r stands upright in a vertical line.
func isWide(r rune) bool {
	return r >= 0x1100 && (r <= 0x11ff || r >= 0x2e80 && r <= 0xd7ff || r >= 0xf900 && r <= 0xfaff ||
		r >= 0xfe30 && r <= 0xfe4f || r >= 0xff01 && r <= 0xff60 || r >= 0xffe0 && r <= 0xffe6 || r >= 0x1f300 && r <= 0x3ffff)
}

// fit makes the characters cs, but for collapsed ones, as long as length:
// by the space between them, or by stretching them.
func (l *textLayout) fit(cs []*textChar, length float64, glyphs bool) {
	for len(cs) > 0 && cs[len(cs)-1].r == ' ' && !l.nodes[cs[len(cs)-1].node].ts.preserveSpace {
		cs = cs[:len(cs)-1]
	}
	total := 0.0
	for i, c := range cs {
		total += c.adv
		if i > 0 {
			total += c.before
		}
	}
	if !(total > 0) {
		return
	}
	if glyphs {
		k := length / total
		for i, c := range cs {
			c.adv *= k
			c.stretch *= k
			if i > 0 {
				c.before *= k
			}
		}
		return
	}
	if len(cs) > 1 {
		extra := (length - total) / float64(len(cs)-1)
		for _, c := range cs[1:] {
			c.before += extra
		}
	}
}

// place puts each character where it goes: chunk by chunk, a chunk being
// what an absolute position starts, which is anchored as a whole.
func (l *textLayout) place() {
	l.shape(0)
	x, y := 0.0, 0.0
	or0 := func(v float64) float64 {
		if math.IsNaN(v) {
			return 0
		}
		return v
	}
	for i := 0; i < len(l.chars); {
		c := &l.chars[i]
		vertical := l.nodes[c.node].ts.vertical && c.onPath == 0
		if !math.IsNaN(c.x) {
			x = c.x
		}
		if !math.IsNaN(c.y) {
			y = c.y
		}
		c.newChunk = true
		end := i + 1
		for end < len(l.chars) {
			n := &l.chars[end]
			if n.onPath != c.onPath || n.onPath == 0 && (!math.IsNaN(n.x) || !math.IsNaN(n.y)) {
				break
			}
			end++
		}
		if c.onPath > 0 {
			x, y = l.guides[c.onPath-1].start, 0
		}
		startX, startY := x, y
		for j := i; j < end; j++ {
			n := &l.chars[j]
			if j > i {
				if vertical {
					y += n.before
				} else {
					x += n.before
				}
			}
			x += or0(n.dx)
			y += or0(n.dy)
			if n.upright {
				n.px += x // which has it to the left of the line's middle
			} else {
				n.px = x
			}
			n.py = y
			if vertical {
				y += n.adv
			} else {
				x += n.adv
			}
		}
		// The anchor moves the chunk back along the line.
		along := x - startX
		if vertical {
			along = y - startY
		}
		switch l.nodes[c.node].ts.anchor {
		case anchorMiddle:
			along /= 2
		case anchorStart:
			along = 0
		}
		for j := i; j < end; j++ {
			if vertical {
				l.chars[j].py -= along
			} else {
				l.chars[j].px -= along
			}
		}
		if vertical {
			y -= along
		} else {
			x -= along
		}
		if c.onPath > 0 {
			g := &l.guides[c.onPath-1]
			for j := i; j < end; j++ {
				n := &l.chars[j]
				px, py, a, ok := g.at(n.px + float64(n.adv/2))
				if !ok {
					n.hidden = true
					continue
				}
				sin, cos := sincos(a)
				back, off := -n.adv/2, n.py
				n.angle = a
				n.px = px + float64(cos*back) - float64(sin*off)
				n.py = py + float64(sin*back) + float64(cos*off)
			}
			// What follows goes on from the end of the path.
			x, y, _, _ = g.at(g.lt.total)
		}
		i = end
	}
}

// outline is the glyphs as placed, run by run.
func (l *textLayout) outline() []textRun {
	var runs []textRun
	for i := 0; i < len(l.chars); {
		node := l.chars[i].node
		end := i
		for end < len(l.chars) && l.chars[end].node == node {
			end++
		}
		run := textRun{node: l.nodes[node].id}
		ts := &l.nodes[node].ts
		custom := l.sc.doc.fonts
		primary, synth := resolveTextFont(custom, ts.bold, ts.italic, ts.mono, ts.serif)
		if primary != nil && ts.fontSize > 0 && isFinite(ts.fontSize) {
			base := baselineOffsetY(primary, &l.buf, ts.fontSize, ts.baseline) - ts.shift
			middle := baselineOffsetY(primary, &l.buf, ts.fontSize, baselineCentral)
			for j := i; j < end; j++ {
				l.glyph(&run.path, &l.chars[j], ts, base, middle, synth)
			}
			if ts.decoration != 0 {
				l.decorate(&run.path, l.chars[i:end], ts, primary, base)
			}
		}
		if len(run.path) > 0 {
			runs = append(runs, run)
		}
		i = end
	}
	return runs
}

func (l *textLayout) glyph(dst *rasterx.Path, c *textChar, ts *textStyle, base, middle float64, synthItalic bool) {
	if c.font == nil || c.hidden || !isFinite(c.px) || !isFinite(c.py) {
		return
	}
	segs, err := c.font.LoadGlyph(&l.buf, c.gid, fixed.I(int(c.font.UnitsPerEm())), nil)
	if err != nil || len(segs) == 0 {
		return
	}
	angle := c.angle
	if !math.IsNaN(c.rotate) {
		angle += c.rotate * math.Pi / 180
	}
	switch {
	case c.rotated:
		angle += math.Pi / 2
		base = middle - ts.shift
	case c.upright:
		base = float64(ts.fontSize * 0.88)
	}
	m := rasterx.Identity.Translate(c.px, c.py)
	if angle != 0 {
		m = m.Rotate(angle)
	}
	scale := ts.fontSize / float64(c.font.UnitsPerEm()) / 64
	appendGlyph(dst, segs, func(p fixed.Point26_6) fixed.Point26_6 {
		gx, gy := float64(p.X)*scale, float64(p.Y)*scale
		if synthItalic {
			gx -= float64(gy * obliqueTan)
		}
		return rasterx.ToFixedP(m.Transform(gx*c.stretch, gy+base))
	})
}

const obliqueTan = 0.21255656 // tan(12°)

func appendGlyph(dst *rasterx.Path, segs sfnt.Segments, pt func(fixed.Point26_6) fixed.Point26_6) {
	open := false
	for _, seg := range segs {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			if open {
				dst.Stop(true)
			}
			dst.Start(pt(seg.Args[0]))
			open = true
		case sfnt.SegmentOpLineTo:
			dst.Line(pt(seg.Args[0]))
		case sfnt.SegmentOpQuadTo:
			dst.QuadBezier(pt(seg.Args[0]), pt(seg.Args[1]))
		case sfnt.SegmentOpCubeTo:
			dst.CubeBezier(pt(seg.Args[0]), pt(seg.Args[1]), pt(seg.Args[2]))
		}
	}
	if open {
		dst.Stop(true)
	}
}

// decorate draws ts's lines along cs, as far as they are on one line.
func (l *textLayout) decorate(dst *rasterx.Path, cs []textChar, ts *textStyle, primary *sfnt.Font, base float64) {
	for i := 0; i < len(cs); {
		end := i + 1
		for end < len(cs) && !cs[end].newChunk && cs[end].py == cs[i].py {
			end++
		}
		a, b := &cs[i], &cs[end-1]
		if a.onPath == 0 && !ts.vertical {
			appendDecorations(dst, &l.buf, primary, ts, a.px, b.px+b.adv, a.py+base)
		}
		i = end
	}
}
