// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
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
	vertical      bool
	transform     textTransform
	wordSpacing   float64
	shift         float64 // of the baseline, up
}

// plain reports whether text in ts is one line of glyphs as they come, as
// buildTextPath sets it.
func (ts *textStyle) plain() bool {
	return !ts.vertical && ts.transform == transformNone && ts.wordSpacing == 0 && ts.shift == 0
}

// apply sets in ts what sp says of text.
func (ts *textStyle) apply(sp *stylePatch) {
	if sp == nil || sp.extra == nil {
		return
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
	if sp.bits&pbWordSpacing != 0 {
		ts.wordSpacing = ex.wordSpacing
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
	if sp.bits&pbTextTransform != 0 {
		ts.transform = ex.textTransform
	}
	if sp.bits&pbWritingMode != 0 {
		ts.vertical = ex.vertical
	}
	if sp.bits&pbBaselineShift != 0 {
		ts.shift += ex.baselineShift // it is around the text's, not instead
	}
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
		appendGlyph(dst, segs, pt)
	}

	if ts.decoration != 0 && totalW > 0 {
		appendDecorations(dst, &buf, primary, &ts, startX, startX+totalW, baseY)
	}
	return totalW
}

// appendDecorations draws the lines of ts's decoration from x0 to x1 for a
// baseline at y.
func appendDecorations(dst *rasterx.Path, buf *sfnt.Buffer, f *sfnt.Font, ts *textStyle, x0, x1, y float64) {
	upem := float64(f.UnitsPerEm())
	if upem <= 0 {
		return
	}
	m, err := f.Metrics(buf, fixed.I(int(f.UnitsPerEm())), xfont.HintingNone)
	if err != nil {
		return
	}
	sc := ts.fontSize / upem
	ascent := (float64(m.Ascent) / 64.0) * sc
	descent := (float64(m.Descent) / 64.0) * sc
	xHeight := (float64(m.XHeight) / 64.0) * sc
	thick := max(1.0, ts.fontSize/16.0)
	if ts.decoration&decorUnderline != 0 {
		appendTextDecorRect(dst, x0, x1, y+max(thick*0.5, descent*0.35), thick)
	}
	if ts.decoration&decorLineThrough != 0 {
		appendTextDecorRect(dst, x0, x1, y-xHeight*0.55, thick)
	}
	if ts.decoration&decorOverline != 0 {
		appendTextDecorRect(dst, x0, x1, y-ascent, thick)
	}
}

// fontSizes are the font sizes that have a name.
var fontSizes = map[string]float64{
	"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18,
	"x-large": 24, "xx-large": 32, "xxx-large": 48,
}

// parseFontSize reads a font size, relative to em, the size around it.
func parseFontSize(v string, em float64) (float64, bool) {
	low := strings.ToLower(strings.TrimSpace(v))
	if sz, ok := fontSizes[low]; ok {
		return sz, true
	}
	switch low {
	case "smaller":
		return em / 1.2, true
	case "larger":
		return em * 1.2, true
	}
	// A percentage is of the size around it, as an em is.
	sz, err := parseLength(low, lengthCtx{vw: em, em: em}, axisX)
	return sz, err == nil && sz > 0 && isFinite(sz)
}

type textTransform uint8

const (
	transformNone textTransform = iota
	transformUpper
	transformLower
	transformCapitalize
)

func parseTextTransform(v string) (textTransform, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "none":
		return transformNone, true
	case "uppercase":
		return transformUpper, true
	case "lowercase":
		return transformLower, true
	case "capitalize":
		return transformCapitalize, true
	}
	return transformNone, false
}

func isMonoFontFamily(v string) bool {
	v = strings.ToLower(v)
	return strings.Contains(v, "mono") || strings.Contains(v, "menlo") ||
		strings.Contains(v, "consolas") || strings.Contains(v, "courier") ||
		strings.Contains(v, "fira code") || strings.Contains(v, "jetbrains")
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
		if n := len(sizePart); n == 0 || sizePart[n-1] >= '0' && sizePart[n-1] <= '9' {
			continue // a weight: a size has a unit or a name
		}
		if f, okLen := parseFontSize(sizePart, curSize); okLen {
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

// textKey is what the outline of a plain text depends on, but for its
// characters.
func (sc *scene) textKey(eid svganim.ElemID, ts *textStyle) (key textCacheKey, ok bool) {
	e := &sc.elems[eid]
	key = textCacheKey{
		fontSize: ts.fontSize, letterSpacing: ts.letterSpacing,
		anchor: ts.anchor, baseline: ts.baseline, decoration: ts.decoration,
		bold: ts.bold, italic: ts.italic, mono: ts.mono, serif: ts.serif,
		preserveSpace: ts.preserveSpace, stretchGlyphs: textStretchGlyphs(e.attrs),
	}
	if !ts.plain() {
		return key, false
	}
	lc := sc.lens[eid]
	lc.em = ts.fontSize
	for _, a := range e.attrs {
		if a.Name.Space != "" {
			continue
		}
		ax, to := axisX, (*float64)(nil)
		switch a.Name.Local {
		case "x", "dx":
			to = &key.x
		case "y", "dy":
			ax, to = axisY, &key.y
		case "textLength":
			to = &key.textLength
		case "rotate":
			return key, false
		default:
			continue
		}
		l, err := parseLengthList(a.Value, lc, ax)
		if err != nil || len(l) == 0 {
			continue
		}
		if len(l) > 1 || !isFinite(l[0]) {
			return key, false
		}
		*to += l[0]
	}
	return key, true
}

// textBounds is the static box of the <text> eid.
func (sc *scene) textBounds(eid svganim.ElemID, m rasterx.Matrix2D) (minX, minY, maxX, maxY float64, ok bool) {
	ts := sc.staticTextStyle(eid)
	if key, plain := sc.textKey(eid, &ts); plain {
		if s, ok := sc.isSimplePlainText(&sc.elems[eid], ts.preserveSpace); ok {
			return pathBoundsTransformed(sc.cachedSimpleTextPath(&sc.elems[eid], s, key), m)
		}
	}
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, r := range sc.layoutText(eid, ts, nil, func(id svganim.ElemID) *stylePatch { return sc.elems[id].spec }) {
		if x0, y0, x1, y1, has := pathBoundsTransformed(r.path, m); has {
			minX, minY, maxX, maxY = min(minX, x0), min(minY, y0), max(maxX, x1), max(maxY, y1)
			ok = true
		}
	}
	return minX, minY, maxX, maxY, ok
}

// evalText draws a <text> element: each run of characters in one style as a
// shape.
func (ev *evaluator) evalText(eid svganim.ElemID, e *element, st *evalState, ov *NodeOverride) {
	sc := ev.sc
	var override *string
	if ov != nil && ov.mask&ovText != 0 {
		if ov.text == "" {
			return
		}
		override = &ov.text
	}
	// A plain text's outline is kept.
	if key, ok := sc.textKey(eid, &st.text); ok && override == nil {
		if plain, ok := sc.isSimplePlainText(e, st.text.preserveSpace); ok {
			path := sc.cachedSimpleTextPath(e, plain, key)
			ev.emitTextRun(eid, st, path)
			return
		}
	}
	runs := sc.layoutText(eid, st.text, override, ev.patchOf)
	// A pattern or gradient in the text's box is in that of all of it.
	box, hasBox := svganim.Rect{}, false
	if len(runs) > 1 {
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, r := range runs {
			if a, b, c, d, ok := pathBoundsTransformed(r.path, rasterx.Identity); ok {
				x0, y0, x1, y1, hasBox = min(x0, a), min(y0, b), max(x1, c), max(y1, d), true
			}
		}
		box = svganim.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	for _, r := range runs {
		rs := *st
		ev.applyTextAncestry(&rs, r.node, eid)
		if !hasBox {
			ev.emitTextRun(eid, &rs, r.path)
			continue
		}
		ev.emitTextDrawItem(eid, &rs, r.path, box, true)
	}
}

func (ev *evaluator) emitTextRun(eid svganim.ElemID, st *evalState, path rasterx.Path) {
	x0, y0, x1, y1 := path.Bounds()
	ev.emitTextDrawItem(eid, st, path, svganim.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, x0 < x1 && y0 < y1)
}

// applyTextAncestry gives st, the state of the <text> root, the styles of
// the elements in it down to node.
func (ev *evaluator) applyTextAncestry(st *evalState, node, root svganim.ElemID) {
	if node == root || node < 0 {
		return
	}
	ev.applyTextAncestry(st, ev.sc.elems[node].parent, root)
	if sp := ev.patchOf(node); sp != nil {
		parent := *st
		ev.applyPatch(st, sp, &parent)
		if sp.bits&pbOpacity != 0 {
			st.accOpacity *= max(0, min(sp.opacity, 1))
		}
	}
}

// emitTextDrawItem draws path as a text in st, of glyphs in box.
func (ev *evaluator) emitTextDrawItem(eid svganim.ElemID, st *evalState, path rasterx.Path, box svganim.Rect, hasBox bool) {
	if len(path) == 0 {
		return
	}
	itemStyle := ev.itemStyle(st)
	if ev.inClip {
		itemStyle.clipShape(st)
	} else {
		bounds := func() (svganim.Rect, bool) { return box, hasBox }
		itemStyle.fillerColor = ev.placePattern(itemStyle.fillerColor, bounds)
		itemStyle.linerColor = ev.placePattern(itemStyle.linerColor, bounds)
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
		isMarker: ev.inMarker,
		visible:  st.visible,
		ancStart: ancStart,
		ancLen:   int32(len(ev.ancStack)),
	})
}

func (sc *scene) staticTextStyle(eid svganim.ElemID) textStyle {
	if eid < 0 {
		return defaultTextStyle
	}
	ts := sc.staticTextStyle(sc.elems[eid].parent)
	ts.shift = 0
	ts.apply(sc.elems[eid].spec)
	return ts
}
