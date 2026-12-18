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

type textBaseline uint8

const (
	baselineAuto textBaseline = iota
	baselineAlphabetic
	baselineMiddle
	baselineCentral
	baselineHanging
	baselineTextTop
	baselineTextBottom
	baselineMathematical
	baselineIdeographic
)

type textDecor uint8

const (
	decorUnderline textDecor = 1 << iota
	decorLineThrough
	decorOverline
)

// FontSet configures custom fonts used to render <text> and <tspan> elements.
// Missing slots fall back cleanly within the set and then to Go's embedded
// Go Regular/Bold/Mono fonts.
type FontSet struct {
	Sans            *sfnt.Font
	SansBold        *sfnt.Font
	SansItalic      *sfnt.Font
	SansBoldItalic  *sfnt.Font
	Mono            *sfnt.Font
	MonoBold        *sfnt.Font
	MonoItalic      *sfnt.Font
	MonoBoldItalic  *sfnt.Font
	Serif           *sfnt.Font
	SerifBold       *sfnt.Font
	SerifItalic     *sfnt.Font
	SerifBoldItalic *sfnt.Font
	Fallback        []*sfnt.Font
	// DisableSystemFallback skips loading OS font files, ensuring
	// bit-identical cross-platform text rendering.
	DisableSystemFallback bool
}

type textStyle struct {
	fontSize      float64
	letterSpacing float64
	anchor        textAnchor
	baseline      textBaseline
	decoration    textDecor
	bold          bool
	italic        bool
	mono          bool
	serif         bool
	preserveSpace bool
}

var defaultTextStyle = textStyle{
	fontSize: 16,
}

type textCacheKey struct {
	x, y          float64
	textLength    float64
	stretchGlyphs bool
	fontSize      float64
	letterSpacing float64
	anchor        textAnchor
	baseline      textBaseline
	decoration    textDecor
	bold          bool
	italic        bool
	mono          bool
	serif         bool
	preserveSpace bool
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

func resolveTextFont(custom *FontSet, bold, italic, mono, serif bool) (font *sfnt.Font, syntheticItalic bool) {
	pick := func(reg, b, it, bi *sfnt.Font) (*sfnt.Font, bool) {
		switch {
		case bold && italic:
			if bi != nil {
				return bi, true
			}
			if b != nil {
				return b, false
			}
			if it != nil {
				return it, true
			}
			return reg, false
		case bold:
			if b != nil {
				return b, false
			}
			return reg, false
		case italic:
			if it != nil {
				return it, true
			}
			return reg, false
		default:
			return reg, false
		}
	}
	if custom != nil {
		if mono {
			if f, isIt := pick(custom.Mono, custom.MonoBold, custom.MonoItalic, custom.MonoBoldItalic); f != nil {
				return f, italic && !isIt
			}
		} else if serif {
			if f, isIt := pick(custom.Serif, custom.SerifBold, custom.SerifItalic, custom.SerifBoldItalic); f != nil {
				return f, italic && !isIt
			}
		}
		if f, isIt := pick(custom.Sans, custom.SansBold, custom.SansItalic, custom.SansBoldItalic); f != nil {
			return f, italic && !isIt
		}
	}
	return primaryTextFont(bold, mono), italic
}

func resolveTextGlyphWithFS(custom *FontSet, buf *sfnt.Buffer, primary *sfnt.Font, r rune) (*sfnt.Font, sfnt.GlyphIndex) {
	if gid, err := primary.GlyphIndex(buf, r); err == nil && gid != 0 {
		return primary, gid
	}
	if custom != nil {
		for _, fb := range custom.Fallback {
			if fb == nil {
				continue
			}
			if gid, err := fb.GlyphIndex(buf, r); err == nil && gid != 0 {
				return fb, gid
			}
		}
	}
	if custom == nil || !custom.DisableSystemFallback {
		for _, fb := range loadFallbackTextFonts() {
			if gid, err := fb.GlyphIndex(buf, r); err == nil && gid != 0 {
				return fb, gid
			}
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
	y    float64
	upem float64
}

type textLayoutOpts struct {
	fonts         *FontSet
	stretchGlyphs bool
	xList         []float64
	yList         []float64
	dxList        []float64
	dyList        []float64
}

func baselineOffsetY(f *sfnt.Font, buf *sfnt.Buffer, fontSize float64, bl textBaseline) float64 {
	if bl == baselineAuto || bl == baselineAlphabetic || f == nil {
		return 0
	}
	upem := float64(f.UnitsPerEm())
	if upem <= 0 {
		return 0
	}
	ppem := fixed.I(int(f.UnitsPerEm()))
	m, err := f.Metrics(buf, ppem, xfont.HintingNone)
	if err != nil {
		return 0
	}
	scale := fontSize / upem
	ascent := (float64(m.Ascent) / 64.0) * scale
	descent := (float64(m.Descent) / 64.0) * scale
	xHeight := (float64(m.XHeight) / 64.0) * scale
	capHeight := (float64(m.CapHeight) / 64.0) * scale
	switch bl {
	case baselineMiddle:
		return xHeight * 0.5
	case baselineCentral:
		return (ascent - descent) * 0.5
	case baselineHanging:
		return ascent * 0.8
	case baselineTextTop:
		return ascent
	case baselineTextBottom, baselineIdeographic:
		return -descent
	case baselineMathematical:
		return capHeight * 0.5
	default:
		return 0
	}
}

func appendTextDecorRect(dst *rasterx.Path, x0, x1, y, h float64) {
	if x1 <= x0 || h <= 0 {
		return
	}
	dst.Start(rasterx.ToFixedP(x0, y))
	dst.Line(rasterx.ToFixedP(x1, y))
	dst.Line(rasterx.ToFixedP(x1, y+h))
	dst.Line(rasterx.ToFixedP(x0, y+h))
	dst.Stop(true)
}

// buildTextPath appends glyph outline commands for text at baseline (x, y) into dst.
func buildTextPath(dst *rasterx.Path, text string, x, y, textLength float64, ts textStyle, opts textLayoutOpts) float64 {
	if text == "" || !(ts.fontSize > 0) || math.IsNaN(ts.fontSize+x+y) || math.IsInf(ts.fontSize+x+y, 0) {
		return 0
	}
	primary, synthItalic := resolveTextFont(opts.fonts, ts.bold, ts.italic, ts.mono, ts.serif)
	if primary == nil {
		return 0
	}
	var buf sfnt.Buffer
	baseY := y + baselineOffsetY(primary, &buf, ts.fontSize, ts.baseline)

	var glyphs []textGlyphPos
	var prevFont *sfnt.Font
	var prevGID sfnt.GlyphIndex
	penX := 0.0
	penY := baseY
	count := 0
	for _, r := range text {
		f, gid := resolveTextGlyphWithFS(opts.fonts, &buf, primary, r)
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
		if count > 0 && count < len(opts.xList) {
			penX = opts.xList[count] - x
		}
		if count > 0 && count < len(opts.yList) {
			penY = opts.yList[count] + baselineOffsetY(primary, &buf, ts.fontSize, ts.baseline)
		}
		if count < len(opts.dxList) {
			penX += opts.dxList[count]
		}
		if count < len(opts.dyList) {
			penY += opts.dyList[count]
		}
		glyphs = append(glyphs, textGlyphPos{font: f, gid: gid, x: penX, y: penY, upem: upem})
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
		if !opts.stretchGlyphs && len(glyphs) > 1 {
			extra := (textLength - totalW) / float64(len(glyphs)-1)
			for i := 1; i < len(glyphs); i++ {
				glyphs[i].x += float64(i) * extra
			}
			totalW = textLength
		} else if opts.stretchGlyphs {
			scaleX = textLength / totalW
			totalW = textLength
		}
	}
	startX := x
	switch ts.anchor {
	case anchorMiddle:
		startX = x - totalW/2
	case anchorEnd:
		startX = x - totalW
	}

	const obliqueTan = 0.21255656 // tan(12°)
	for _, g := range glyphs {
		ppem := fixed.I(int(g.upem))
		segs, err := g.font.LoadGlyph(&buf, g.gid, ppem, nil)
		if err != nil || len(segs) == 0 {
			continue
		}
		scale := ts.fontSize / g.upem
		gx := startX + g.x*scaleX
		gy := g.y
		pt := func(p fixed.Point26_6) fixed.Point26_6 {
			dy := (float64(p.Y) / 64.0) * scale
			dx := (float64(p.X) / 64.0) * scale * scaleX
			if synthItalic {
				dx -= dy * obliqueTan
			}
			return rasterx.ToFixedP(gx+dx, gy+dy)
		}
		inContour := false
		for _, seg := range segs {
			switch seg.Op {
			case sfnt.SegmentOpMoveTo:
				if inContour {
					dst.Stop(true)
				}
				dst.Start(pt(seg.Args[0]))
				inContour = true
			case sfnt.SegmentOpLineTo:
				dst.Line(pt(seg.Args[0]))
			case sfnt.SegmentOpQuadTo:
				dst.QuadBezier(pt(seg.Args[0]), pt(seg.Args[1]))
			case sfnt.SegmentOpCubeTo:
				dst.CubeBezier(pt(seg.Args[0]), pt(seg.Args[1]), pt(seg.Args[2]))
			}
		}
		if inContour {
			dst.Stop(true)
		}
	}

	if ts.decoration != 0 && totalW > 0 {
		upem := float64(primary.UnitsPerEm())
		if upem > 0 {
			ppem := fixed.I(int(primary.UnitsPerEm()))
			if m, err := primary.Metrics(&buf, ppem, xfont.HintingNone); err == nil {
				sc := ts.fontSize / upem
				ascent := (float64(m.Ascent) / 64.0) * sc
				descent := (float64(m.Descent) / 64.0) * sc
				xHeight := (float64(m.XHeight) / 64.0) * sc
				thick := max(1.0, ts.fontSize/16.0)
				if ts.decoration&decorUnderline != 0 {
					appendTextDecorRect(dst, startX, startX+totalW, baseY+max(thick*0.5, descent*0.35), thick)
				}
				if ts.decoration&decorLineThrough != 0 {
					appendTextDecorRect(dst, startX, startX+totalW, baseY-xHeight*0.55, thick)
				}
				if ts.decoration&decorOverline != 0 {
					appendTextDecorRect(dst, startX, startX+totalW, baseY-ascent, thick)
				}
			}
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

func textAttrNumList(attrs []xml.Attr, name string) []float64 {
	for _, a := range attrs {
		if a.Name.Local == name && a.Name.Space == "" {
			s := strings.ReplaceAll(a.Value, ",", " ")
			fields := strings.Fields(s)
			if len(fields) == 0 {
				return nil
			}
			out := make([]float64, 0, len(fields))
			for _, f := range fields {
				if v, ok := parseTextLengthVal(f, 16); ok {
					out = append(out, v)
				}
			}
			if len(out) == 0 {
				return nil
			}
			return out
		}
	}
	return nil
}

func textStretchGlyphs(attrs []xml.Attr) bool {
	for _, a := range attrs {
		if a.Name.Local == "lengthAdjust" && a.Name.Space == "" {
			return strings.EqualFold(strings.TrimSpace(a.Value), "spacingAndGlyphs")
		}
	}
	return false
}

func normalizeTextWS(raw string, preserve bool) string {
	if !preserve {
		return strings.Join(strings.Fields(raw), " ")
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, raw)
}

func isSerifFontFamily(v string) bool {
	v = strings.ToLower(v)
	if strings.Contains(v, "sans-serif") || strings.Contains(v, "sans serif") {
		v = strings.ReplaceAll(v, "sans-serif", "")
		v = strings.ReplaceAll(v, "sans serif", "")
	}
	return strings.Contains(v, "serif") || strings.Contains(v, "georgia") ||
		strings.Contains(v, "times") || strings.Contains(v, "garamond") ||
		strings.Contains(v, "palatino")
}

func parseTextBaseline(v string) (textBaseline, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "auto":
		return baselineAuto, true
	case "alphabetic":
		return baselineAlphabetic, true
	case "middle":
		return baselineMiddle, true
	case "central":
		return baselineCentral, true
	case "hanging":
		return baselineHanging, true
	case "text-top", "text-before-edge":
		return baselineTextTop, true
	case "text-bottom", "text-after-edge":
		return baselineTextBottom, true
	case "mathematical":
		return baselineMathematical, true
	case "ideographic":
		return baselineIdeographic, true
	default:
		return baselineAuto, false
	}
}

func parseTextDecoration(v string) (textDecor, bool) {
	fields := strings.Fields(strings.ToLower(v))
	if len(fields) == 0 {
		return 0, false
	}
	var dec textDecor
	matched := false
	for _, f := range fields {
		switch f {
		case "none":
			return 0, true
		case "underline":
			dec |= decorUnderline
			matched = true
		case "line-through":
			dec |= decorLineThrough
			matched = true
		case "overline":
			dec |= decorOverline
			matched = true
		}
	}
	return dec, matched
}

func parseFontShorthand(v string, curSize float64) (size float64, bold, italic, mono, serif, ok bool) {
	tokens := splitFontTokens(v)
	if len(tokens) == 0 {
		return 0, false, false, false, false, false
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
		return 0, false, false, false, false, false
	}
	for _, tok := range tokens[:sizeIdx] {
		low := strings.ToLower(tok)
		switch low {
		case "bold", "bolder":
			bold = true
		case "italic", "oblique":
			italic = true
		case "normal", "lighter", "small-caps":
		default:
			if w, err := strconv.Atoi(low); err == nil && w >= 600 {
				bold = true
			}
		}
	}
	if sizeIdx+1 < len(tokens) {
		fam := strings.Join(tokens[sizeIdx+1:], " ")
		mono = isMonoFontFamily(fam)
		serif = !mono && isSerifFontFamily(fam)
	}
	return size, bold, italic, mono, serif, true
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
func (sc *scene) isSimplePlainText(e *element, preserveSpace bool) (string, bool) {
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
	s := normalizeTextWS(sb.String(), preserveSpace)
	if s == "" {
		return "", false
	}
	return s, true
}

func (sc *scene) cachedSimpleTextPath(e *element, text string, key textCacheKey) rasterx.Path {
	build := func(dst *rasterx.Path) {
		buildTextPath(dst, text, key.x, key.y, key.textLength, textStyle{
			fontSize:      key.fontSize,
			letterSpacing: key.letterSpacing,
			anchor:        key.anchor,
			baseline:      key.baseline,
			decoration:    key.decoration,
			bold:          key.bold,
			italic:        key.italic,
			mono:          key.mono,
			serif:         key.serif,
			preserveSpace: key.preserveSpace,
		}, textLayoutOpts{
			fonts:         sc.doc.fonts,
			stretchGlyphs: key.stretchGlyphs,
		})
	}
	lz := e.getLazy()
	lz.textOnce.Do(func() {
		var p rasterx.Path
		build(&p)
		lz.textKey = key
		lz.textPath = p
	})
	if lz.textKey == key {
		return lz.textPath
	}
	var p rasterx.Path
	build(&p)
	return p
}

// evalText evaluates a <text> element (and any nested <tspan> children) and
// emits one or more shape drawItems into ev.destItems.
func (ev *evaluator) evalText(eid svganim.ElemID, e *element, st evalState, ov *NodeOverride) {
	sc := ev.sc
	xList := textAttrNumList(e.attrs, "x")
	yList := textAttrNumList(e.attrs, "y")
	dxList := textAttrNumList(e.attrs, "dx")
	dyList := textAttrNumList(e.attrs, "dy")
	var x, y float64
	if len(xList) > 0 {
		x = xList[0]
	}
	if len(yList) > 0 {
		y = yList[0]
	}
	if len(dxList) > 0 {
		x += dxList[0]
	}
	if len(dyList) > 0 {
		y += dyList[0]
	}
	tl, _ := textAttrNum(e.attrs, "textLength")
	stretch := textStretchGlyphs(e.attrs)
	hasListPos := len(xList) > 1 || len(yList) > 1 || len(dxList) > 1 || len(dyList) > 1

	// Programmatic text override bypasses cached path and original <tspan> children.
	if ov != nil && ov.mask&ovText != 0 {
		if ov.text == "" || !st.visible {
			return
		}
		startIdx := len(ev.fr.pathScratch)
		buildTextPath(&ev.fr.pathScratch, normalizeTextWS(ov.text, st.text.preserveSpace), x, y, tl, st.text, textLayoutOpts{
			fonts:         sc.doc.fonts,
			stretchGlyphs: stretch,
			xList:         xList,
			yList:         yList,
			dxList:        dxList,
			dyList:        dyList,
		})
		ev.emitTextDrawItem(eid, st, ev.fr.pathScratch[startIdx:])
		return
	}

	// Fast path: plain <text> without <tspan> children or per-rune offset lists uses cached glyph path.
	if !hasListPos {
		if plain, ok := sc.isSimplePlainText(e, st.text.preserveSpace); ok {
			key := textCacheKey{
				x: x, y: y, textLength: tl, stretchGlyphs: stretch,
				fontSize: st.text.fontSize, letterSpacing: st.text.letterSpacing,
				anchor: st.text.anchor, baseline: st.text.baseline, decoration: st.text.decoration,
				bold: st.text.bold, italic: st.text.italic, mono: st.text.mono, serif: st.text.serif,
				preserveSpace: st.text.preserveSpace,
			}
			path := sc.cachedSimpleTextPath(e, plain, key)
			ev.emitTextDrawItem(eid, st, path)
			return
		}
	}

	// General path: walk #text and <tspan> children preserving styles & positions.
	type spanRun struct {
		text       string
		x, y       float64
		textLength float64
		stretch    bool
		xList      []float64
		yList      []float64
		dxList     []float64
		dyList     []float64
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
			s := normalizeTextWS(raw, cur.text.preserveSpace)
			if s == "" || !cur.visible {
				return
			}
			stl, sStretch := tl, stretch
			rxList, ryList, rdxList, rdyList := xList, yList, dxList, dyList
			if n.parent >= 0 {
				parentEl := &sc.elems[n.parent]
				if ptl, ok := textAttrNum(parentEl.attrs, "textLength"); ok {
					stl = ptl
					sStretch = textStretchGlyphs(parentEl.attrs)
				}
				if n.parent != eid {
					rxList = textAttrNumList(parentEl.attrs, "x")
					ryList = textAttrNumList(parentEl.attrs, "y")
					rdxList = textAttrNumList(parentEl.attrs, "dx")
					rdyList = textAttrNumList(parentEl.attrs, "dy")
				}
			}
			runs = append(runs, spanRun{
				text: s, x: curX, y: curY, textLength: stl, stretch: sStretch,
				xList: rxList, yList: ryList, dxList: rdxList, dyList: rdyList,
				st: cur,
			})
			return
		}
		if !isRoot {
			if n.tag != "tspan" {
				return
			}
			sp := n.spec
			if len(ev.opts.vars) > 0 && n.hasVar {
				if ev.fr.varScratch == nil {
					ev.fr.varScratch = make(map[string]string, len(ev.opts.vars)+4)
				}
				sp = resolveElementStylePatchWithVars(sc, nid, nil, ev.opts.vars, ev.fr.varScratch)
			}
			if sp != nil {
				if sp.bits&pbDisplay != 0 && sp.displayNone {
					return
				}
				applyStaticStyleToEval(&cur, sc, sp, cur, ev)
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
		_ = buildTextPath(&ev.fr.pathScratch, r.text, r.x, r.y, r.textLength, r.st.text, textLayoutOpts{
			fonts:         sc.doc.fonts,
			stretchGlyphs: r.stretch,
			xList:         r.xList,
			yList:         r.yList,
			dxList:        r.dxList,
			dyList:        r.dyList,
		})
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

func applyStaticStyleToEval(st *evalState, sc *scene, sp *stylePatch, parent evalState, ev *evaluator) {
	ex := sp.extra
	if ex != nil && sp.bits&pbColor != 0 && ex.color != nil {
		st.color = ex.color
	}
	if sp.bits&pbFill != 0 {
		if ex != nil && ex.fillGradID != "" {
			if g := ev.lookupGrad(ex.fillGradID); g != nil {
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
			if g := ev.lookupGrad(ex.strokeGradID); g != nil {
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
		if sp.bits&pbFontStyle != 0 {
			st.text.italic = ex.fontItalic
		}
		if sp.bits&pbFontFamily != 0 {
			st.text.mono = ex.fontMono
			st.text.serif = ex.fontSerif
		}
		if sp.bits&pbLetterSpacing != 0 {
			st.text.letterSpacing = ex.letterSpacing
		}
		if sp.bits&pbTextAnchor != 0 {
			st.text.anchor = ex.textAnchor
		}
		if sp.bits&pbDominantBaseline != 0 {
			st.text.baseline = ex.baseline
		}
		if sp.bits&pbTextDecoration != 0 {
			st.text.decoration = ex.decoration
		}
		if sp.bits&pbWhiteSpace != 0 {
			st.text.preserveSpace = ex.preserveSpace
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
		if sp.bits&pbFontStyle != 0 {
			ts.italic = ex.fontItalic
		}
		if sp.bits&pbFontFamily != 0 {
			ts.mono = ex.fontMono
			ts.serif = ex.fontSerif
		}
		if sp.bits&pbLetterSpacing != 0 {
			ts.letterSpacing = ex.letterSpacing
		}
		if sp.bits&pbTextAnchor != 0 {
			ts.anchor = ex.textAnchor
		}
		if sp.bits&pbDominantBaseline != 0 {
			ts.baseline = ex.baseline
		}
		if sp.bits&pbTextDecoration != 0 {
			ts.decoration = ex.decoration
		}
		if sp.bits&pbWhiteSpace != 0 {
			ts.preserveSpace = ex.preserveSpace
		}
	}
	return ts
}
