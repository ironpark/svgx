// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"image/color"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"

	xfont "golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type textAnchor uint8

const (
	anchorStart textAnchor = iota
	anchorMiddle
	anchorEnd
)

type textStyle struct {
	fontSize      float64
	letterSpacing float64
	anchor        textAnchor
	bold          bool
	mono          bool
}

var defaultTextStyle = textStyle{
	fontSize: 16,
}

type textCacheKey struct {
	x, y          float64
	textLength    float64
	fontSize      float64
	letterSpacing float64
	anchor        textAnchor
	bold          bool
	mono          bool
}

type sfntFontSet struct {
	sans     *sfnt.Font
	sansBold *sfnt.Font
	mono     *sfnt.Font
	monoBold *sfnt.Font
}

var (
	primaryTextFontsOnce sync.Once
	primaryTextFonts     sfntFontSet

	fallbackTextFontsOnce sync.Once
	fallbackTextFonts     []*sfnt.Font
)

func loadPrimaryTextFonts() sfntFontSet {
	primaryTextFontsOnce.Do(func() {
		primaryTextFonts.sans, _ = sfnt.Parse(goregular.TTF)
		primaryTextFonts.sansBold, _ = sfnt.Parse(gobold.TTF)
		primaryTextFonts.mono, _ = sfnt.Parse(gomono.TTF)
		primaryTextFonts.monoBold, _ = sfnt.Parse(gomonobold.TTF)
	})
	return primaryTextFonts
}

func loadFallbackTextFonts() []*sfnt.Font {
	fallbackTextFontsOnce.Do(func() {
		var paths []string
		switch runtime.GOOS {
		case "darwin":
			paths = []string{
				"/System/Library/Fonts/Menlo.ttc",
				"/System/Library/Fonts/Apple Symbols.ttf",
				"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
				"/System/Library/Fonts/AppleSDGothicNeo.ttc",
				"/System/Library/Fonts/Hiragino Sans GB.ttc",
				"/System/Library/Fonts/STHeiti Light.ttc",
			}
		case "linux":
			paths = []string{
				"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
				"/usr/share/fonts/TTF/DejaVuSans.ttf",
				"/usr/share/fonts/truetype/noto/NotoSansSymbols2-Regular.ttf",
				"/usr/share/fonts/truetype/noto/NotoSansSymbols-Regular.ttf",
				"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
				"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
				"/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
			}
		case "windows":
			paths = []string{
				`C:\Windows\Fonts\seguisym.ttf`,
				`C:\Windows\Fonts\segoeui.ttf`,
				`C:\Windows\Fonts\malgun.ttf`,
				`C:\Windows\Fonts\meiryo.ttc`,
			}
		}
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			low := strings.ToLower(p)
			if strings.HasSuffix(low, ".ttc") || strings.HasSuffix(low, ".otc") {
				col, err := sfnt.ParseCollection(data)
				if err != nil || col.NumFonts() == 0 {
					continue
				}
				if f, err := col.Font(0); err == nil {
					fallbackTextFonts = append(fallbackTextFonts, f)
				}
				continue
			}
			if f, err := sfnt.Parse(data); err == nil {
				fallbackTextFonts = append(fallbackTextFonts, f)
			}
		}
	})
	return fallbackTextFonts
}

func primaryTextFont(bold, mono bool) *sfnt.Font {
	fs := loadPrimaryTextFonts()
	switch {
	case mono && bold:
		return fs.monoBold
	case mono:
		return fs.mono
	case bold:
		return fs.sansBold
	default:
		return fs.sans
	}
}

func resolveTextGlyph(buf *sfnt.Buffer, primary *sfnt.Font, r rune) (*sfnt.Font, sfnt.GlyphIndex) {
	if gid, err := primary.GlyphIndex(buf, r); err == nil && gid != 0 {
		return primary, gid
	}
	for _, fb := range loadFallbackTextFonts() {
		if gid, err := fb.GlyphIndex(buf, r); err == nil && gid != 0 {
			return fb, gid
		}
	}
	if gid, err := primary.GlyphIndex(buf, ' '); err == nil && gid != 0 {
		return primary, gid
	}
	return nil, 0
}

type textGlyphPos struct {
	font *sfnt.Font
	gid  sfnt.GlyphIndex
	x    float64
	upem float64
}

// buildTextPath appends glyph outline commands for text at baseline (x, y) into dst.
func buildTextPath(dst *rasterx.Path, text string, x, y, textLength float64, ts textStyle) float64 {
	if text == "" || !(ts.fontSize > 0) || math.IsNaN(ts.fontSize+x+y) || math.IsInf(ts.fontSize+x+y, 0) {
		return 0
	}
	primary := primaryTextFont(ts.bold, ts.mono)
	if primary == nil {
		return 0
	}
	var buf sfnt.Buffer
	var glyphs []textGlyphPos
	var prevFont *sfnt.Font
	var prevGID sfnt.GlyphIndex
	penX := 0.0
	count := 0
	for _, r := range text {
		f, gid := resolveTextGlyph(&buf, primary, r)
		if f == nil {
			continue
		}
		upem := float64(f.UnitsPerEm())
		if upem <= 0 {
			continue
		}
		ppem := fixed.I(int(f.UnitsPerEm()))
		if count > 0 {
			if prevFont == f {
				if kern, err := f.Kern(&buf, prevGID, gid, ppem, xfont.HintingNone); err == nil {
					penX += (float64(kern) / 64.0) * (ts.fontSize / upem)
				}
			}
			penX += ts.letterSpacing
		}
		glyphs = append(glyphs, textGlyphPos{font: f, gid: gid, x: penX, upem: upem})
		if adv, err := f.GlyphAdvance(&buf, gid, ppem, xfont.HintingNone); err == nil {
			penX += (float64(adv) / 64.0) * (ts.fontSize / upem)
		}
		prevFont = f
		prevGID = gid
		count++
	}
	if len(glyphs) == 0 {
		return 0
	}
	totalW := penX
	scaleX := 1.0
	if textLength > 0 && totalW > 0 {
		scaleX = textLength / totalW
		totalW = textLength
	}
	startX := x
	switch ts.anchor {
	case anchorMiddle:
		startX = x - totalW/2
	case anchorEnd:
		startX = x - totalW
	}

	for _, g := range glyphs {
		ppem := fixed.I(int(g.upem))
		segs, err := g.font.LoadGlyph(&buf, g.gid, ppem, nil)
		if err != nil || len(segs) == 0 {
			continue
		}
		scale := ts.fontSize / g.upem
		gx := startX + g.x*scaleX
		inContour := false
		for _, seg := range segs {
			switch seg.Op {
			case sfnt.SegmentOpMoveTo:
				if inContour {
					dst.Stop(true)
				}
				dst.Start(rasterx.ToFixedP(
					gx+(float64(seg.Args[0].X)/64.0)*scale*scaleX,
					y+(float64(seg.Args[0].Y)/64.0)*scale,
				))
				inContour = true
			case sfnt.SegmentOpLineTo:
				dst.Line(rasterx.ToFixedP(
					gx+(float64(seg.Args[0].X)/64.0)*scale*scaleX,
					y+(float64(seg.Args[0].Y)/64.0)*scale,
				))
			case sfnt.SegmentOpQuadTo:
				dst.QuadBezier(
					rasterx.ToFixedP(
						gx+(float64(seg.Args[0].X)/64.0)*scale*scaleX,
						y+(float64(seg.Args[0].Y)/64.0)*scale,
					),
					rasterx.ToFixedP(
						gx+(float64(seg.Args[1].X)/64.0)*scale*scaleX,
						y+(float64(seg.Args[1].Y)/64.0)*scale,
					),
				)
			case sfnt.SegmentOpCubeTo:
				dst.CubeBezier(
					rasterx.ToFixedP(
						gx+(float64(seg.Args[0].X)/64.0)*scale*scaleX,
						y+(float64(seg.Args[0].Y)/64.0)*scale,
					),
					rasterx.ToFixedP(
						gx+(float64(seg.Args[1].X)/64.0)*scale*scaleX,
						y+(float64(seg.Args[1].Y)/64.0)*scale,
					),
					rasterx.ToFixedP(
						gx+(float64(seg.Args[2].X)/64.0)*scale*scaleX,
						y+(float64(seg.Args[2].Y)/64.0)*scale,
					),
				)
			}
		}
		if inContour {
			dst.Stop(true)
		}
	}
	return totalW
}

func textAttrNum(attrs []xml.Attr, name string) (float64, bool) {
	for _, a := range attrs {
		if a.Name.Local == name && a.Name.Space == "" {
			s := strings.TrimSpace(strings.ReplaceAll(a.Value, ",", " "))
			first, _, _ := strings.Cut(s, " ")
			return parseTextLengthVal(first, 16)
		}
	}
	return 0, false
}

func parseTextLengthVal(v string, em float64) (float64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	unit := 1.0
	low := strings.ToLower(v)
	switch {
	case strings.HasSuffix(low, "px"):
		v = v[:len(v)-2]
	case strings.HasSuffix(low, "pt"):
		v, unit = v[:len(v)-2], 4.0/3
	case strings.HasSuffix(low, "rem"):
		v, unit = v[:len(v)-3], 16
	case strings.HasSuffix(low, "em"):
		v, unit = v[:len(v)-2], em
	case strings.HasSuffix(low, "%"):
		return 0, false
	}
	f, err := parseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f * unit, true
}

func isMonoFontFamily(v string) bool {
	v = strings.ToLower(v)
	return strings.Contains(v, "mono") || strings.Contains(v, "menlo") ||
		strings.Contains(v, "consolas") || strings.Contains(v, "courier") ||
		strings.Contains(v, "fira code") || strings.Contains(v, "jetbrains")
}

func parseFontShorthand(v string, curSize float64) (size float64, bold bool, mono bool, ok bool) {
	tokens := splitFontTokens(v)
	if len(tokens) == 0 {
		return 0, false, false, false
	}
	sizeIdx := -1
	for i, tok := range tokens {
		sizePart, _, _ := strings.Cut(tok, "/")
		low := strings.ToLower(sizePart)
		hasUnit := strings.HasSuffix(low, "px") || strings.HasSuffix(low, "pt") ||
			strings.HasSuffix(low, "em") || strings.HasSuffix(low, "rem")
		if !hasUnit {
			continue
		}
		if f, okLen := parseTextLengthVal(sizePart, curSize); okLen && f > 0 {
			sizeIdx = i
			size = f
			break
		}
	}
	if sizeIdx < 0 {
		return 0, false, false, false
	}
	for _, tok := range tokens[:sizeIdx] {
		low := strings.ToLower(tok)
		switch low {
		case "bold", "bolder":
			bold = true
		case "normal", "lighter", "italic", "oblique", "small-caps":
		default:
			if w, err := strconv.Atoi(low); err == nil && w >= 600 {
				bold = true
			}
		}
	}
	if sizeIdx+1 < len(tokens) {
		mono = isMonoFontFamily(strings.Join(tokens[sizeIdx+1:], " "))
	}
	return size, bold, mono, true
}

func splitFontTokens(v string) []string {
	var out []string
	n := len(v)
	i := 0
	for i < n {
		for i < n && (v[i] == ' ' || v[i] == '\t' || v[i] == '\n' || v[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && v[i] != ' ' && v[i] != '\t' && v[i] != '\n' && v[i] != '\r' {
			if v[i] == '"' || v[i] == '\'' {
				q := v[i]
				i++
				for i < n && v[i] != q {
					if v[i] == '\\' && i+1 < n {
						i += 2
						continue
					}
					i++
				}
				if i < n {
					i++
				}
				continue
			}
			i++
		}
		out = append(out, v[start:i])
	}
	return out
}

// isSimplePlainText reports whether <text> element e contains only #text
// children (no <tspan> children), allowing its glyph outline path to be cached
// once on e.lazy and reused across animation frames with zero allocations.
func (sc *scene) isSimplePlainText(e *element) (string, bool) {
	if len(e.children) == 0 {
		return "", false
	}
	var sb strings.Builder
	for _, cid := range e.children {
		ch := &sc.elems[cid]
		if ch.tag != "#text" {
			return "", false
		}
		for _, a := range ch.attrs {
			if a.Name.Local == "v" {
				sb.WriteString(a.Value)
				break
			}
		}
	}
	s := strings.Join(strings.Fields(sb.String()), " ")
	if s == "" {
		return "", false
	}
	return s, true
}

func (sc *scene) cachedSimpleTextPath(e *element, text string, key textCacheKey) rasterx.Path {
	lz := e.getLazy()
	lz.textOnce.Do(func() {
		var p rasterx.Path
		buildTextPath(&p, text, key.x, key.y, key.textLength, textStyle{
			fontSize:      key.fontSize,
			letterSpacing: key.letterSpacing,
			anchor:        key.anchor,
			bold:          key.bold,
			mono:          key.mono,
		})
		lz.textKey = key
		lz.textPath = p
	})
	if lz.textKey == key {
		return lz.textPath
	}
	var p rasterx.Path
	buildTextPath(&p, text, key.x, key.y, key.textLength, textStyle{
		fontSize:      key.fontSize,
		letterSpacing: key.letterSpacing,
		anchor:        key.anchor,
		bold:          key.bold,
		mono:          key.mono,
	})
	return p
}

// evalText evaluates a <text> element (and any nested <tspan> children) and
// emits one or more shape drawItems into ev.destItems.
func (ev *evaluator) evalText(eid svganim.ElemID, e *element, st evalState) {
	sc := ev.sc
	x, _ := textAttrNum(e.attrs, "x")
	y, _ := textAttrNum(e.attrs, "y")
	dx, _ := textAttrNum(e.attrs, "dx")
	dy, _ := textAttrNum(e.attrs, "dy")
	x += dx
	y += dy
	tl, _ := textAttrNum(e.attrs, "textLength")

	// Fast path: plain <text> without <tspan> children uses cached glyph path.
	if plain, ok := sc.isSimplePlainText(e); ok {
		key := textCacheKey{
			x: x, y: y, textLength: tl,
			fontSize: st.text.fontSize, letterSpacing: st.text.letterSpacing,
			anchor: st.text.anchor, bold: st.text.bold, mono: st.text.mono,
		}
		path := sc.cachedSimpleTextPath(e, plain, key)
		ev.emitTextDrawItem(eid, st, path)
		return
	}

	// General path: walk #text and <tspan> children preserving styles & positions.
	type spanRun struct {
		text       string
		x, y       float64
		textLength float64
		st         evalState
	}
	var runs []spanRun
	curX, curY := x, y
	var walk func(nid svganim.ElemID, cur evalState, isRoot bool)
	walk = func(nid svganim.ElemID, cur evalState, isRoot bool) {
		n := &sc.elems[nid]
		if n.tag == "#text" {
			var raw string
			for _, a := range n.attrs {
				if a.Name.Local == "v" {
					raw = a.Value
					break
				}
			}
			s := strings.Join(strings.Fields(raw), " ")
			if s == "" || !cur.visible {
				return
			}
			stl := tl
			if n.parent >= 0 {
				if ptl, ok := textAttrNum(sc.elems[n.parent].attrs, "textLength"); ok {
					stl = ptl
				}
			}
			runs = append(runs, spanRun{text: s, x: curX, y: curY, textLength: stl, st: cur})
			return
		}
		if !isRoot {
			if n.tag != "tspan" {
				return
			}
			if sp := n.spec; sp != nil {
				if sp.bits&pbDisplay != 0 && sp.displayNone {
					return
				}
				applyStaticStyleToEval(&cur, sc, sp, cur)
			}
			if nx, ok := textAttrNum(n.attrs, "x"); ok {
				curX = nx
			}
			if ny, ok := textAttrNum(n.attrs, "y"); ok {
				curY = ny
			}
			if ndx, ok := textAttrNum(n.attrs, "dx"); ok {
				curX += ndx
			}
			if ndy, ok := textAttrNum(n.attrs, "dy"); ok {
				curY += ndy
			}
		}
		for _, cid := range n.children {
			walk(cid, cur, false)
		}
	}
	walk(eid, st, true)
	for _, r := range runs {
		startIdx := len(ev.fr.pathScratch)
		adv := buildTextPath(&ev.fr.pathScratch, r.text, r.x, r.y, r.textLength, r.st.text)
		_ = adv
		path := ev.fr.pathScratch[startIdx:]
		ev.emitTextDrawItem(eid, r.st, path)
	}
}

func (ev *evaluator) emitTextDrawItem(eid svganim.ElemID, st evalState, path rasterx.Path) {
	if len(path) == 0 {
		return
	}
	sc := ev.sc
	itemStyle := st.style
	itemStyle.m = st.world
	itemStyle.fillOpacity = st.accOpacity * st.fillOpacity
	itemStyle.lineOpacity = st.accOpacity * st.strokeOpacity
	itemStyle.color = st.color
	if !isRootColor(st.color) {
		if itemStyle.fillerColor.current {
			itemStyle.fillerColor = paint{color: st.color}
		}
		if itemStyle.linerColor.current {
			itemStyle.linerColor = paint{color: st.color}
		}
	}
	if ev.inClip {
		itemStyle.fillerColor = paint{color: color.NRGBA{0xff, 0xff, 0xff, 0xff}}
		itemStyle.linerColor = paint{}
		itemStyle.fillOpacity = 1
		itemStyle.useNonZeroWinding = st.style.nonZeroClip
	} else {
		if itemStyle.fillerColor.patID != "" {
			if patElem, ok := sc.patterns[itemStyle.fillerColor.patID]; ok {
				var bbox svganim.Rect
				var hasBBox bool
				if sc.patternNeedsOBB(patElem) {
					minX, minY, maxX, maxY := path.Bounds()
					if minX < maxX && minY < maxY {
						bbox, hasBBox = svganim.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
					}
				}
				if idx := ev.pushPattern(patElem, bbox, hasBBox); idx >= 0 {
					itemStyle.fillerColor.patIdx = idx + 1
				} else {
					itemStyle.fillerColor = paint{}
				}
			} else {
				itemStyle.fillerColor = paint{}
			}
		}
	}
	if ev.err != nil {
		return
	}
	ancStart := int32(len(ev.fr.ancPool))
	ev.fr.ancPool = append(ev.fr.ancPool, ev.ancStack...)
	*ev.destItems = append(*ev.destItems, drawItem{
		elem:     eid,
		world:    st.world,
		style:    itemStyle,
		path:     path,
		scope:    st.scope,
		kind:     itemShape,
		visible:  st.visible,
		ancStart: ancStart,
		ancLen:   int32(len(ev.ancStack)),
	})
}

func applyStaticStyleToEval(st *evalState, sc *scene, sp *stylePatch, parent evalState) {
	ex := sp.extra
	if ex != nil && sp.bits&pbColor != 0 && ex.color != nil {
		st.color = ex.color
	}
	if sp.bits&pbFill != 0 {
		if ex != nil && ex.fillGradID != "" {
			if g, ok := sc.grads[ex.fillGradID]; ok {
				st.style.fillerColor = paint{grad: localizeGradIfStopClrNil(g, parent.style.fillerColor), gradID: ex.fillGradID}
			}
		} else if ex != nil && ex.fillPatID != "" {
			st.style.fillerColor = paint{patID: ex.fillPatID}
		} else {
			st.style.fillerColor = sp.fill
		}
	}
	if sp.bits&pbStroke != 0 {
		if ex != nil && ex.strokeGradID != "" {
			if g, ok := sc.grads[ex.strokeGradID]; ok {
				st.style.linerColor = paint{grad: localizeGradIfStopClrNil(g, parent.style.linerColor), gradID: ex.strokeGradID}
			}
		} else if ex != nil && ex.strokePatID != "" {
			st.style.linerColor = paint{patID: ex.strokePatID}
		} else {
			st.style.linerColor = sp.stroke
		}
	}
	if sp.bits&pbOpacity != 0 {
		st.accOpacity *= sp.opacity
	}
	if sp.bits&pbFillOpacity != 0 && ex != nil {
		st.fillOpacity = ex.fillOpacity
	}
	if sp.bits&pbStrokeOpacity != 0 && ex != nil {
		st.strokeOpacity = ex.strokeOpacity
	}
	if sp.bits&pbStrokeWidth != 0 {
		st.style.lineWidth = sp.strokeWidth
	}
	if sp.bits&pbVisibility != 0 {
		st.visible = !sp.hidden
	}
	if ex != nil {
		if sp.bits&pbFontSize != 0 {
			st.text.fontSize = ex.fontSize
		}
		if sp.bits&pbFontWeight != 0 {
			st.text.bold = ex.fontBold
		}
		if sp.bits&pbFontFamily != 0 {
			st.text.mono = ex.fontMono
		}
		if sp.bits&pbLetterSpacing != 0 {
			st.text.letterSpacing = ex.letterSpacing
		}
		if sp.bits&pbTextAnchor != 0 {
			st.text.anchor = ex.textAnchor
		}
	}
}

func (sc *scene) staticTextStyle(eid svganim.ElemID) textStyle {
	var chain [32]svganim.ElemID
	n := 0
	for cur := eid; cur >= 0 && int(cur) < len(sc.elems) && n < len(chain); cur = sc.elems[cur].parent {
		chain[n] = cur
		n++
	}
	ts := defaultTextStyle
	for i := n - 1; i >= 0; i-- {
		sp := sc.elems[chain[i]].spec
		if sp == nil || sp.extra == nil {
			continue
		}
		ex := sp.extra
		if sp.bits&pbFontSize != 0 {
			ts.fontSize = ex.fontSize
		}
		if sp.bits&pbFontWeight != 0 {
			ts.bold = ex.fontBold
		}
		if sp.bits&pbFontFamily != 0 {
			ts.mono = ex.fontMono
		}
		if sp.bits&pbLetterSpacing != 0 {
			ts.letterSpacing = ex.letterSpacing
		}
		if sp.bits&pbTextAnchor != 0 {
			ts.anchor = ex.textAnchor
		}
	}
	return ts
}
