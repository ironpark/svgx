// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"image/color"
	"math"
	reflectlite "reflect" // the package has a function named reflect
	"slices"

	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// The binary form of a document is a compact, versioned encoding that can be
// restored with UnmarshalBinary without re-parsing XML:
//   - v1: static plain-color icons (flat compiled paths).
//   - v2: v1 plus SVG currentColor fills and strokes.
//   - v3: full document IR supporting gradients, clipPath, mask, marker,
//     isolated groups, forward <use>, CSS stylesheets, named nodes/bounds/overrides,
//     and SMIL/CSS animations.
//
// The first byte is the version. A newer reader reads every older version;
// an older reader refuses a newer one.
const (
	binaryVersionV1 = 1
	binaryVersionV2 = 2
	binaryVersionV3 = 3
)

// ErrNoBinaryForm is returned when a document cannot be encoded in binary form.
var ErrNoBinaryForm = errors.New("svgx: an icon with gradients, clips, masks, markers, or animations has no binary form")

// The stroke functions by their numbers in the binary form, zero for none.
var (
	binaryCaps = []rasterx.CapFunc{nil, rasterx.ButtCap, rasterx.SquareCap, rasterx.RoundCap, rasterx.CubicCap, rasterx.QuadraticCap}
	binaryGaps = []rasterx.GapFunc{nil, rasterx.FlatGap, rasterx.RoundGap, rasterx.CubicGap, rasterx.QuadraticGap}
)

func funcIndex[F any](list []F, f F) (byte, bool) {
	p := reflectlite.ValueOf(f).Pointer()
	for i, c := range list {
		if reflectlite.ValueOf(c).Pointer() == p {
			return byte(i), true
		}
	}
	return 0, false
}

// Flags of a path in the v1/v2 binary form.
const (
	binaryFill = 1 << iota
	binaryLine
	binaryNonZero
	binaryMatrix
	// binarySame: painted, stroked and transformed as the path before it,
	// which most of an icon's paths are, so none of that follows.
	binarySame
	// v2 flags: fill or stroke uses SVG currentColor (no 4-byte RGBA follows).
	binaryFillCurrent
	binaryLineCurrent
	binaryKnownFlagsV1 = binaryFill | binaryLine | binaryNonZero | binaryMatrix | binarySame
	binaryKnownFlagsV2 = binaryKnownFlagsV1 | binaryFillCurrent | binaryLineCurrent
)

// Flags and tags for binary format v3.
const (
	v3FlagHasGrads = 1 << iota
	v3FlagHasStyles
	v3FlagHasSMIL
	v3KnownFlags = v3FlagHasGrads | v3FlagHasStyles | v3FlagHasSMIL
)

const (
	v3GradRadial     = 1 << 0
	v3GradSpreadShf  = 1 // 2 bits: bits 1..2
	v3GradUserSpace  = 1 << 3
	v3GradHasMatrix  = 1 << 4
	v3GradHasBounds  = 1 << 5
	v3GradKnownFlags = v3GradRadial | (3 << v3GradSpreadShf) | v3GradUserSpace | v3GradHasMatrix | v3GradHasBounds
)

const (
	v3StopColorNil          byte = 0
	v3StopColorCurrentColor byte = 1
	v3StopColorNRGBA        byte = 2
)

const (
	v3ElemHasAttrs = 1 << iota
	v3ElemHasPath
	v3ElemKnownFlags = v3ElemHasAttrs | v3ElemHasPath
)

const (
	v3SMILInDefs = 1 << iota
	v3SMILHasAttrs
	v3SMILKnownFlags = v3SMILInDefs | v3SMILHasAttrs
)

// Static dictionaries for v3 tag and attribute names (all indices 1..N < 128 so
// every common SVG/SMIL tag and attribute name encodes as a single byte without
// introducing string-table aliasing amplification).
var v3DictTags = []string{
	"svg", "g", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
	"use", "defs", "clipPath", "mask", "marker", "linearGradient", "radialGradient",
	"stop", "style", "title", "desc",
	"animate", "set", "animateTransform", "animateColor", "animateMotion", "mpath", "discard",
}

var v3DictAttrs = []string{
	"id", "class", "style", "xmlns", "viewBox", "preserveAspectRatio",
	"fill", "fill-opacity", "fill-rule",
	"stroke", "stroke-width", "stroke-opacity", "stroke-linecap", "stroke-linejoin",
	"stroke-miterlimit", "stroke-dasharray", "stroke-dashoffset", "stroke-linegap", "stroke-leadlinecap",
	"opacity", "color", "display", "visibility",
	"transform", "transform-origin", "transform-box",
	"clip-path", "clip-rule", "clipPathUnits",
	"mask", "maskUnits", "maskContentUnits",
	"marker", "marker-start", "marker-mid", "marker-end",
	"refX", "refY", "markerWidth", "markerHeight", "orient", "markerUnits",
	"x", "y", "width", "height", "rx", "ry", "cx", "cy", "r",
	"x1", "y1", "x2", "y2", "points", "d", "pathLength", "href",
	"offset", "stop-color", "stop-opacity",
	"gradientUnits", "gradientTransform", "spreadMethod", "fx", "fy",
	"attributeName", "attributeType", "from", "to", "by", "values",
	"dur", "begin", "end", "repeatCount", "repeatDur", "calcMode",
	"keyTimes", "keySplines", "additive", "accumulate", "type", "restart",
	"min", "max", "path", "rotate",
}

var v3DictSpaces = []string{
	"http://www.w3.org/1999/xlink",
	"http://www.w3.org/XML/1998/namespace",
	"xmlns",
}

// v3AttrNamespaced is the uvarint tag in appendAttrs/r.attrs marking an attribute
// with a non-empty xml.Name.Space (followed by dict-coded Space, dict-coded Local, Value).
// Keeping it at len(v3DictAttrs)+1 (< 128) keeps all unprefixed attribute indices
// unchanged and zero-overhead.
const v3AttrNamespaced = uint64(90)

var (
	v3TagIndex   = makeDictIndex(v3DictTags)
	v3AttrIndex  = makeDictIndex(v3DictAttrs)
	v3SpaceIndex = makeDictIndex(v3DictSpaces)
)

func init() {
	if v3AttrNamespaced != uint64(len(v3DictAttrs)+1) {
		panic("svgx: v3AttrNamespaced out of sync with v3DictAttrs")
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func makeDictIndex(entries []string) map[string]uint64 {
	m := make(map[string]uint64, len(entries))
	for i, s := range entries {
		m[s] = uint64(i + 1)
	}
	return m
}

// canUseLegacyBinary reports whether s can be losslessly represented in the
// compact v1 or v2 flat-path binary form.
func (s *svgIcon) canUseLegacyBinary() (byte, bool) {
	if s.scene != nil {
		if s.Animated() || s.needsSceneForStatic() {
			return 0, false
		}
		if len(s.scene.idOrder) > 0 || len(s.scene.rawStyles) > 0 || len(s.scene.rawSMIL) > 0 {
			return 0, false
		}
		if len(s.Grads) > 0 || len(s.scene.clips) > 0 || len(s.scene.markers) > 0 {
			return 0, false
		}
	}
	version := byte(binaryVersionV1)
	for i := range s.SVGPaths {
		p := &s.SVGPaths[i]
		if p.clip != nil || p.markers != [3]string{} || p.fillerColor.grad != nil || p.linerColor.grad != nil {
			return 0, false
		}
		if p.fillerColor.current {
			version = binaryVersionV2
		} else if p.fillerColor.color != nil {
			if _, ok := p.fillerColor.color.(color.NRGBA); !ok {
				return 0, false
			}
		}
		if p.linerColor.current {
			version = binaryVersionV2
		} else if p.linerColor.color != nil {
			if _, ok := p.linerColor.color.(color.NRGBA); !ok {
				return 0, false
			}
		}
		if p.linerColor.current || p.linerColor.color != nil {
			if _, ok := funcIndex(binaryCaps, p.LineCap); !ok {
				return 0, false
			}
			if _, ok := funcIndex(binaryCaps, p.LeadLineCap); !ok {
				return 0, false
			}
			if _, ok := funcIndex(binaryGaps, p.LineGap); !ok {
				return 0, false
			}
			if p.LineJoin > rasterx.Round {
				return 0, false
			}
		}
	}
	if s.usesCurrentColor && version < binaryVersionV2 {
		return 0, false
	}
	return version, true
}

// AppendBinary appends the icon's binary form to b.
func (s *svgIcon) AppendBinary(b []byte) ([]byte, error) {
	if version, ok := s.canUseLegacyBinary(); ok {
		return s.appendBinaryLegacy(b, version)
	}
	if s.scene != nil {
		return s.appendBinaryV3(b)
	}
	return nil, ErrNoBinaryForm
}

func (s *svgIcon) appendBinaryLegacy(b []byte, version byte) ([]byte, error) {
	b = append(b, version)
	for _, v := range []float64{s.ViewBox.X, s.ViewBox.Y, s.ViewBox.W, s.ViewBox.H} {
		b = appendFloat(b, v)
	}
	b = binary.AppendUvarint(b, uint64(len(s.SVGPaths)))
	for i := range s.SVGPaths {
		p := &s.SVGPaths[i]
		var flags byte
		fill, okFill := p.fillerColor.color.(color.NRGBA)
		line, okLine := p.linerColor.color.(color.NRGBA)
		if p.fillerColor.current {
			flags |= binaryFillCurrent
		} else if p.fillerColor.color != nil {
			if !okFill {
				return nil, ErrNoBinaryForm
			}
			flags |= binaryFill
		}
		if p.linerColor.current {
			flags |= binaryLineCurrent
		} else if p.linerColor.color != nil {
			if !okLine {
				return nil, ErrNoBinaryForm
			}
			flags |= binaryLine
		}
		if p.UseNonZeroWinding {
			flags |= binaryNonZero
		}
		if p.m != rasterx.Identity {
			flags |= binaryMatrix
		}
		if i > 0 && sameStyle(p, &s.SVGPaths[i-1]) {
			b = append(b, binarySame)
			b = appendPath(b, p.Path)
			continue
		}
		b = append(b, flags)
		if flags&binaryFill != 0 {
			b = append(b, fill.R, fill.G, fill.B, fill.A)
			b = appendFloat(b, p.FillOpacity)
		} else if flags&binaryFillCurrent != 0 {
			b = appendFloat(b, p.FillOpacity)
		}
		if flags&(binaryLine|binaryLineCurrent) != 0 {
			lineCap, ok1 := funcIndex(binaryCaps, p.LineCap)
			lead, ok2 := funcIndex(binaryCaps, p.LeadLineCap)
			gap, ok3 := funcIndex(binaryGaps, p.LineGap)
			if !ok1 || !ok2 || !ok3 || p.LineJoin > rasterx.Round {
				return nil, ErrNoBinaryForm
			}
			if flags&binaryLine != 0 {
				b = append(b, line.R, line.G, line.B, line.A)
			}
			b = append(b, lineCap, lead, gap, byte(p.LineJoin))
			for _, v := range []float64{p.LineOpacity, p.LineWidth, p.MiterLimit, p.DashOffset} {
				b = appendFloat(b, v)
			}
			b = binary.AppendUvarint(b, uint64(len(p.Dash)))
			for _, v := range p.Dash {
				b = appendFloat(b, v)
			}
		}
		if flags&binaryMatrix != 0 {
			m := p.m
			for _, v := range []float64{m.A, m.B, m.C, m.D, m.E, m.F} {
				b = appendFloat(b, v)
			}
		}
		b = appendPath(b, p.Path)
	}
	return b, nil
}

func (s *svgIcon) appendBinaryV3(b []byte) ([]byte, error) {
	sc := s.scene
	if sc == nil {
		return nil, ErrNoBinaryForm
	}

	var gradKeys []string
	if len(s.Grads) > 0 {
		gradKeys = make([]string, 0, len(s.Grads))
		for k, g := range s.Grads {
			if k != "" && g != nil {
				gradKeys = append(gradKeys, k)
			}
		}
		slices.Sort(gradKeys)
	}

	var styles []string
	for _, css := range sc.rawStyles {
		if css != "" {
			styles = append(styles, css)
		}
	}

	var smils []smilRecord
	for _, sr := range sc.rawSMIL {
		if svganim.IsSMILTag(sr.tag) && sr.parent >= -1 && int(sr.parent) < len(sc.elems) {
			smils = append(smils, sr)
		}
	}

	var flags byte
	if len(gradKeys) > 0 {
		flags |= v3FlagHasGrads
	}
	if len(styles) > 0 {
		flags |= v3FlagHasStyles
	}
	if len(smils) > 0 {
		flags |= v3FlagHasSMIL
	}

	if !isFinite(s.ViewBox.X) || !isFinite(s.ViewBox.Y) || !isFinite(s.ViewBox.W) || !isFinite(s.ViewBox.H) {
		return nil, ErrNoBinaryForm
	}

	b = append(b, binaryVersionV3, flags)
	for _, v := range []float64{s.ViewBox.X, s.ViewBox.Y, s.ViewBox.W, s.ViewBox.H} {
		b = appendFloat(b, v)
	}

	// 1. Gradients (sorted by id for canonical deterministic round-trip).
	if len(gradKeys) > 0 {
		b = binary.AppendUvarint(b, uint64(len(gradKeys)))
		for _, id := range gradKeys {
			g := s.Grads[id]
			if g.Spread > rasterx.RepeatSpread || g.Units > rasterx.UserSpaceOnUse {
				return nil, ErrNoBinaryForm
			}
			nPts := 4
			if g.IsRadial {
				nPts = 5
			}
			for j := range nPts {
				if !isFinite(g.Points[j]) {
					return nil, ErrNoBinaryForm
				}
			}
			hasMatrix := g.Matrix != rasterx.Identity
			if hasMatrix {
				m := g.Matrix
				if !isFinite(m.A) || !isFinite(m.B) || !isFinite(m.C) || !isFinite(m.D) || !isFinite(m.E) || !isFinite(m.F) {
					return nil, ErrNoBinaryForm
				}
			}
			hasBounds := g.Bounds != s.ViewBox
			if hasBounds {
				if !isFinite(g.Bounds.X) || !isFinite(g.Bounds.Y) || !isFinite(g.Bounds.W) || !isFinite(g.Bounds.H) {
					return nil, ErrNoBinaryForm
				}
			}
			b = appendStr(b, id)
			var gflags byte
			if g.IsRadial {
				gflags |= v3GradRadial
			}
			gflags |= byte(g.Spread) << v3GradSpreadShf
			if g.Units == rasterx.UserSpaceOnUse {
				gflags |= v3GradUserSpace
			}
			if hasMatrix {
				gflags |= v3GradHasMatrix
			}
			if hasBounds {
				gflags |= v3GradHasBounds
			}
			b = append(b, gflags)
			for j := range nPts {
				b = appendFloat(b, g.Points[j])
			}
			if hasMatrix {
				m := g.Matrix
				for _, v := range []float64{m.A, m.B, m.C, m.D, m.E, m.F} {
					b = appendFloat(b, v)
				}
			}
			if hasBounds {
				for _, v := range []float64{g.Bounds.X, g.Bounds.Y, g.Bounds.W, g.Bounds.H} {
					b = appendFloat(b, v)
				}
			}
			b = binary.AppendUvarint(b, uint64(len(g.Stops)))
			prevOff := 0.0
			for j, stop := range g.Stops {
				if !isFinite(stop.Offset) || !isFinite(stop.Opacity) {
					return nil, ErrNoBinaryForm
				}
				switch {
				case stop.StopColor == nil:
					b = append(b, v3StopColorNil)
				case stop.StopColor == currentColorMark:
					b = append(b, v3StopColorCurrentColor)
				default:
					c := toNRGBA(stop.StopColor)
					b = append(b, v3StopColorNRGBA, c.R, c.G, c.B, c.A)
				}
				off := max(0, min(stop.Offset, 1))
				if j > 0 && off < prevOff {
					off = prevOff
				}
				prevOff = off
				b = appendFloat(b, off)
				b = appendFloat(b, stop.Opacity)
			}
		}
	}

	// 2. Elements in strict pre-order (parent == -1 or 0 <= parent < i).
	b = binary.AppendUvarint(b, uint64(len(sc.elems)))
	for i := range sc.elems {
		e := &sc.elems[i]
		if e.tag == "" || e.parent < -1 || int(e.parent) >= i {
			return nil, ErrNoBinaryForm
		}
		var eflags byte
		var validAttrs []xml.Attr
		if len(e.attrs) > 0 {
			for _, a := range e.attrs {
				if a.Name.Local != "" {
					validAttrs = append(validAttrs, a)
				}
			}
			if len(validAttrs) > 0 {
				eflags |= v3ElemHasAttrs
			}
		}
		if e.tag == "path" && len(e.path) > 0 {
			eflags |= v3ElemHasPath
		}
		b = append(b, eflags)
		b = appendDictStr(b, v3TagIndex, e.tag)
		b = binary.AppendUvarint(b, uint64(e.parent+1))
		if eflags&v3ElemHasAttrs != 0 {
			b = appendAttrs(b, validAttrs)
		}
		if eflags&v3ElemHasPath != 0 {
			b = appendPath(b, e.path)
		}
	}

	// 3. Stylesheet blocks.
	if len(styles) > 0 {
		b = binary.AppendUvarint(b, uint64(len(styles)))
		for _, css := range styles {
			b = appendStr(b, css)
		}
	}

	// 4. SMIL animation records.
	if len(smils) > 0 {
		b = binary.AppendUvarint(b, uint64(len(smils)))
		for _, sr := range smils {
			var sflags byte
			if sr.inDefs {
				sflags |= v3SMILInDefs
			}
			var validAttrs []xml.Attr
			if len(sr.attrs) > 0 {
				for _, a := range sr.attrs {
					if a.Name.Local != "" {
						validAttrs = append(validAttrs, a)
					}
				}
				if len(validAttrs) > 0 {
					sflags |= v3SMILHasAttrs
				}
			}
			b = append(b, sflags)
			b = appendDictStr(b, v3TagIndex, sr.tag)
			b = binary.AppendUvarint(b, uint64(sr.parent+1))
			if sflags&v3SMILHasAttrs != 0 {
				b = appendAttrs(b, validAttrs)
			}
		}
	}

	return b, nil
}

func appendStr(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func appendDictStr(b []byte, idx map[string]uint64, s string) []byte {
	if i, ok := idx[s]; ok {
		return binary.AppendUvarint(b, i)
	}
	b = append(b, 0)
	return appendStr(b, s)
}

func appendAttrs(b []byte, attrs []xml.Attr) []byte {
	b = binary.AppendUvarint(b, uint64(len(attrs)))
	for _, a := range attrs {
		if a.Name.Space != "" {
			b = binary.AppendUvarint(b, v3AttrNamespaced)
			b = appendDictStr(b, v3SpaceIndex, a.Name.Space)
		}
		b = appendDictStr(b, v3AttrIndex, a.Name.Local)
		b = appendStr(b, a.Value)
	}
	return b
}

func appendPath(b []byte, p rasterx.Path) []byte {
	b = binary.AppendUvarint(b, uint64(len(p)))
	for _, v := range p {
		b = binary.AppendVarint(b, int64(v))
	}
	return b
}

// sameStyle reports whether a and b, both with a binary form, are painted,
// stroked and transformed alike.
func sameStyle(a, b *svgPath) bool {
	capOf := func(f rasterx.CapFunc) byte { i, _ := funcIndex(binaryCaps, f); return i }
	gapOf := func(f rasterx.GapFunc) byte { i, _ := funcIndex(binaryGaps, f); return i }
	return a.fillerColor == b.fillerColor && a.linerColor == b.linerColor &&
		a.FillOpacity == b.FillOpacity && a.LineOpacity == b.LineOpacity &&
		a.LineWidth == b.LineWidth && a.DashOffset == b.DashOffset && a.MiterLimit == b.MiterLimit &&
		slices.Equal(a.Dash, b.Dash) && a.UseNonZeroWinding == b.UseNonZeroWinding &&
		capOf(a.LineCap) == capOf(b.LineCap) && capOf(a.LeadLineCap) == capOf(b.LeadLineCap) &&
		gapOf(a.LineGap) == gapOf(b.LineGap) && a.LineJoin == b.LineJoin && a.m == b.m
}

// appendFloat appends v in four bytes where a float32 holds it exactly,
// which the numbers an icon is written with mostly are, and in eight
// otherwise, after a byte saying which.
func appendFloat(b []byte, v float64) []byte {
	if f := float32(v); float64(f) == v {
		return binary.LittleEndian.AppendUint32(append(b, 4), math.Float32bits(f))
	}
	return binary.LittleEndian.AppendUint64(append(b, 8), math.Float64bits(v))
}

var errBinary = errors.New("svgx: not an icon's binary form")

// binaryReader reads a binary form, remembering the first thing wrong.
type binaryReader struct {
	b   []byte
	err error
}

func (r *binaryReader) fail() { r.err, r.b = errBinary, nil }

func (r *binaryReader) byte() byte {
	if len(r.b) < 1 {
		r.fail()
		return 0
	}
	v := r.b[0]
	r.b = r.b[1:]
	return v
}

func (r *binaryReader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *binaryReader) float() float64 {
	switch n := r.byte(); {
	case n == 4 && len(r.b) >= 4:
		v := math.Float32frombits(binary.LittleEndian.Uint32(r.b))
		r.b = r.b[4:]
		return float64(v)
	case n == 8 && len(r.b) >= 8:
		v := math.Float64frombits(binary.LittleEndian.Uint64(r.b))
		r.b = r.b[8:]
		return v
	}
	r.fail()
	return 0
}

// countFor reads a length of records each at least minItemBytes bytes long.
func (r *binaryReader) countFor(minItemBytes int) int {
	v, n := binary.Uvarint(r.b)
	if n <= 0 || v > uint64(len(r.b)-n)/uint64(minItemBytes) {
		r.fail()
		return 0
	}
	r.b = r.b[n:]
	return int(v)
}

func (r *binaryReader) str() string {
	n := r.countFor(1)
	if r.err != nil {
		return ""
	}
	if n == 0 {
		return ""
	}
	s := string(r.b[:n])
	r.b = r.b[n:]
	return s
}

func (r *binaryReader) dictStr(dict []string) string {
	idx := r.uvarint()
	if r.err != nil {
		return ""
	}
	if idx == 0 {
		return r.str()
	}
	if idx > uint64(len(dict)) {
		r.fail()
		return ""
	}
	return dict[idx-1]
}

func (r *binaryReader) attrs() []xml.Attr {
	n := r.countFor(2)
	if r.err != nil || n == 0 {
		r.fail()
		return nil
	}
	out := make([]xml.Attr, n)
	for i := range out {
		idx := r.uvarint()
		if r.err != nil {
			return nil
		}
		var space, local string
		switch {
		case idx == v3AttrNamespaced:
			space = r.dictStr(v3DictSpaces)
			if r.err != nil || space == "" {
				r.fail()
				return nil
			}
			local = r.dictStr(v3DictAttrs)
		case idx == 0:
			local = r.str()
		case idx <= uint64(len(v3DictAttrs)):
			local = v3DictAttrs[idx-1]
		default:
			r.fail()
			return nil
		}
		if r.err != nil || local == "" {
			r.fail()
			return nil
		}
		val := r.str()
		if r.err != nil {
			return nil
		}
		out[i] = xml.Attr{Name: xml.Name{Space: space, Local: local}, Value: val}
	}
	return out
}

func (r *binaryReader) color() color.NRGBA {
	return color.NRGBA{R: r.byte(), G: r.byte(), B: r.byte(), A: r.byte()}
}

func (r *binaryReader) path() rasterx.Path {
	p := make(rasterx.Path, r.countFor(1))
	for j := range p {
		v, n := binary.Varint(r.b)
		if n <= 0 || v < math.MinInt32 || v > math.MaxInt32 {
			r.fail()
			return nil
		}
		r.b = r.b[n:]
		p[j] = fixed.Int26_6(v)
	}
	return p
}

// readBinary is the icon that AppendBinary wrote as data.
func readBinary(data []byte) (*svgIcon, error) {
	r := &binaryReader{b: data}
	v := r.byte()
	if r.err != nil {
		return nil, errBinary
	}
	switch {
	case v == 0:
		return nil, errBinary
	case v > binaryVersionV3:
		return nil, fmt.Errorf("svgx: an icon's binary form of version %d, newer than this reads", v)
	case v == binaryVersionV3:
		return readBinaryV3(r)
	default:
		return readBinaryLegacy(r, v)
	}
}

func readBinaryLegacy(r *binaryReader, v byte) (*svgIcon, error) {
	knownFlags := byte(binaryKnownFlagsV1)
	if v >= binaryVersionV2 {
		knownFlags = binaryKnownFlagsV2
	}
	s := &svgIcon{Transform: rasterx.Identity}
	s.ViewBox.X, s.ViewBox.Y, s.ViewBox.W, s.ViewBox.H = r.float(), r.float(), r.float(), r.float()
	s.SVGPaths = make([]svgPath, r.countFor(2))
	for i := range s.SVGPaths {
		p := &s.SVGPaths[i]
		p.pathStyle = defaultStyle
		p.fillerColor = paint{}
		flags := r.byte()
		if flags&^knownFlags != 0 {
			return nil, errBinary
		}
		if flags&binarySame != 0 {
			if i == 0 || flags != binarySame {
				return nil, errBinary
			}
			p.pathStyle = s.SVGPaths[i-1].pathStyle
			if p.Path = r.path(); r.err != nil || !validPath(p.Path) {
				return nil, errBinary
			}
			continue
		}
		if (flags&binaryFill != 0 && flags&binaryFillCurrent != 0) ||
			(flags&binaryLine != 0 && flags&binaryLineCurrent != 0) {
			return nil, errBinary
		}
		p.UseNonZeroWinding = flags&binaryNonZero != 0
		if flags&binaryFill != 0 {
			p.fillerColor = paint{color: r.color()}
			p.FillOpacity = r.float()
		} else if flags&binaryFillCurrent != 0 {
			p.fillerColor = paint{current: true}
			p.FillOpacity = r.float()
			s.usesCurrentColor = true
		}
		if flags&(binaryLine|binaryLineCurrent) != 0 {
			if flags&binaryLine != 0 {
				p.linerColor = paint{color: r.color()}
			} else {
				p.linerColor = paint{current: true}
				s.usesCurrentColor = true
			}
			lineCap, lead, gap, join := r.byte(), r.byte(), r.byte(), r.byte()
			if int(lineCap) >= len(binaryCaps) || int(lead) >= len(binaryCaps) || int(gap) >= len(binaryGaps) || rasterx.JoinMode(join) > rasterx.Round {
				r.fail()
				break
			}
			p.LineCap, p.LeadLineCap, p.LineGap, p.LineJoin = binaryCaps[lineCap], binaryCaps[lead], binaryGaps[gap], rasterx.JoinMode(join)
			p.LineOpacity, p.LineWidth, p.MiterLimit, p.DashOffset = r.float(), r.float(), r.float(), r.float()
			if n := r.countFor(5); n > 0 {
				p.Dash = make([]float64, n)
				for j := range p.Dash {
					p.Dash[j] = r.float()
				}
			}
		}
		if flags&binaryMatrix != 0 {
			p.m = rasterx.Matrix2D{A: r.float(), B: r.float(), C: r.float(), D: r.float(), E: r.float(), F: r.float()}
		}
		p.Path = r.path()
		if r.err != nil || !validPath(p.Path) {
			return nil, errBinary
		}
	}
	if r.err != nil || len(r.b) != 0 {
		return nil, errBinary
	}
	return s, nil
}

func readBinaryV3(r *binaryReader) (*svgIcon, error) {
	flags := r.byte()
	if r.err != nil || flags&^v3KnownFlags != 0 {
		return nil, errBinary
	}

	icon := &svgIcon{Transform: rasterx.Identity}
	icon.ViewBox.X, icon.ViewBox.Y, icon.ViewBox.W, icon.ViewBox.H = r.float(), r.float(), r.float(), r.float()
	if r.err != nil || !isFinite(icon.ViewBox.X) || !isFinite(icon.ViewBox.Y) || !isFinite(icon.ViewBox.W) || !isFinite(icon.ViewBox.H) {
		return nil, errBinary
	}

	// 1. Gradients.
	if flags&v3FlagHasGrads != 0 {
		nGrads := r.countFor(24)
		if r.err != nil || nGrads == 0 {
			return nil, errBinary
		}
		icon.Grads = make(map[string]*rasterx.Gradient, nGrads)
		var prevID string
		for i := range nGrads {
			id := r.str()
			if r.err != nil || id == "" || (i > 0 && id <= prevID) {
				return nil, errBinary
			}
			prevID = id
			gflags := r.byte()
			if r.err != nil || gflags&^v3GradKnownFlags != 0 {
				return nil, errBinary
			}
			spread := rasterx.SpreadMethod((gflags >> v3GradSpreadShf) & 3)
			if spread > rasterx.RepeatSpread {
				return nil, errBinary
			}
			units := rasterx.ObjectBoundingBox
			if gflags&v3GradUserSpace != 0 {
				units = rasterx.UserSpaceOnUse
			}
			g := &rasterx.Gradient{
				IsRadial: gflags&v3GradRadial != 0,
				Spread:   spread,
				Units:    units,
				Bounds:   icon.ViewBox,
				Matrix:   rasterx.Identity,
			}
			nPts := 4
			if g.IsRadial {
				nPts = 5
			}
			for j := range nPts {
				g.Points[j] = r.float()
				if r.err != nil || !isFinite(g.Points[j]) {
					return nil, errBinary
				}
			}
			if gflags&v3GradHasMatrix != 0 {
				g.Matrix = rasterx.Matrix2D{
					A: r.float(), B: r.float(), C: r.float(),
					D: r.float(), E: r.float(), F: r.float(),
				}
				m := g.Matrix
				if r.err != nil || !isFinite(m.A) || !isFinite(m.B) || !isFinite(m.C) || !isFinite(m.D) || !isFinite(m.E) || !isFinite(m.F) {
					return nil, errBinary
				}
			}
			if gflags&v3GradHasBounds != 0 {
				g.Bounds.X, g.Bounds.Y, g.Bounds.W, g.Bounds.H = r.float(), r.float(), r.float(), r.float()
				if r.err != nil || !isFinite(g.Bounds.X) || !isFinite(g.Bounds.Y) || !isFinite(g.Bounds.W) || !isFinite(g.Bounds.H) {
					return nil, errBinary
				}
			}
			nStops := r.countFor(11)
			if r.err != nil {
				return nil, errBinary
			}
			if nStops > 0 {
				g.Stops = make([]rasterx.GradStop, nStops)
				prevOff := 0.0
				for j := range g.Stops {
					var sc color.Color
					switch r.byte() {
					case v3StopColorNil:
						sc = nil
					case v3StopColorCurrentColor:
						sc = currentColorMark
						icon.gradHasCurrentColor = true
						icon.usesCurrentColor = true
					case v3StopColorNRGBA:
						sc = r.color()
					default:
						return nil, errBinary
					}
					off := r.float()
					op := r.float()
					if r.err != nil || !isFinite(off) || off < 0 || off > 1 || (j > 0 && off < prevOff) || !isFinite(op) {
						return nil, errBinary
					}
					prevOff = off
					g.Stops[j] = rasterx.GradStop{
						StopColor: sc,
						Offset:    off,
						Opacity:   op,
					}
				}
			}
			icon.Grads[id] = g
		}
	}

	// 2. Elements in strict pre-order with O(1) acyclicity & nesting-depth checks.
	nElems := r.countFor(3)
	if r.err != nil {
		return nil, errBinary
	}

	sb := newSceneBuilder(icon)
	if nElems > 0 {
		sb.sc.elems = make([]element, 0, nElems)
	}
	depths := make([]uint16, nElems)
	for i := range nElems {
		eflags := r.byte()
		if r.err != nil || eflags&^v3ElemKnownFlags != 0 {
			return nil, errBinary
		}
		tag := r.dictStr(v3DictTags)
		if r.err != nil || tag == "" {
			return nil, errBinary
		}
		parentPlusOne := r.uvarint()
		if r.err != nil || parentPlusOne > uint64(i) {
			return nil, errBinary
		}
		parent := svganim.ElemID(parentPlusOne) - 1
		var depth uint16
		if parent < 0 {
			depth = 1
		} else {
			depth = depths[parent] + 1
		}
		if int(depth) > maxNestingDepth {
			return nil, ErrNestingDepth
		}
		depths[i] = depth

		var attrs []xml.Attr
		if eflags&v3ElemHasAttrs != 0 {
			attrs = r.attrs()
			if r.err != nil {
				return nil, errBinary
			}
		}

		var precompiledPath rasterx.Path
		if eflags&v3ElemHasPath != 0 {
			if tag != "path" {
				return nil, errBinary
			}
			precompiledPath = r.path()
			if r.err != nil || len(precompiledPath) == 0 || !validPath(precompiledPath) {
				return nil, errBinary
			}
		}

		sb.appendElement(tag, attrs, parent, precompiledPath)
	}

	// 3. Stylesheet blocks.
	var rawStyles []string
	if flags&v3FlagHasStyles != 0 {
		nStyles := r.countFor(2)
		if r.err != nil || nStyles == 0 {
			return nil, errBinary
		}
		rawStyles = make([]string, nStyles)
		for i := range rawStyles {
			css := r.str()
			if r.err != nil || css == "" {
				return nil, errBinary
			}
			rawStyles[i] = css
		}
	}

	// 4. SMIL animation records.
	var rawSMIL []smilRecord
	if flags&v3FlagHasSMIL != 0 {
		nSMIL := r.countFor(3)
		if r.err != nil || nSMIL == 0 {
			return nil, errBinary
		}
		rawSMIL = make([]smilRecord, nSMIL)
		for i := range rawSMIL {
			sflags := r.byte()
			if r.err != nil || sflags&^v3SMILKnownFlags != 0 {
				return nil, errBinary
			}
			tag := r.dictStr(v3DictTags)
			if r.err != nil || !svganim.IsSMILTag(tag) {
				return nil, errBinary
			}
			parentPlusOne := r.uvarint()
			if r.err != nil || parentPlusOne > uint64(nElems) {
				return nil, errBinary
			}
			var attrs []xml.Attr
			if sflags&v3SMILHasAttrs != 0 {
				attrs = r.attrs()
				if r.err != nil {
					return nil, errBinary
				}
			}
			rawSMIL[i] = smilRecord{
				tag:    tag,
				attrs:  attrs,
				parent: svganim.ElemID(parentPlusOne) - 1,
				inDefs: sflags&v3SMILInDefs != 0,
			}
		}
	}

	if r.err != nil || len(r.b) != 0 {
		return nil, errBinary
	}

	// Replay stylesheets and SMIL into svganim without XML parsing.
	var animBuilder svganim.Builder
	if len(rawStyles) > 0 || len(rawSMIL) > 0 {
		animBuilder = svganim.NewBuilder()
		for _, css := range rawStyles {
			animBuilder.Stylesheet(css)
			sb.addStylesheet(css)
		}
		for _, sr := range rawSMIL {
			se := xml.StartElement{Name: xml.Name{Local: sr.tag}, Attr: sr.attrs}
			animBuilder.SMILElement(se, sr.parent, sr.inDefs)
			sb.addSMIL(se, sr.parent, sr.inDefs)
		}
	}

	icon.scene = sb.finish(animBuilder, false)
	icon.scene.hasStaticSceneOnly = true
	if err := icon.scene.validateLimits(); err != nil {
		return nil, err
	}
	return icon, nil
}

// validPath reports whether p is commands each with the points it takes,
// which drawing a path relies on.
func validPath(p rasterx.Path) bool {
	for i := 0; i < len(p); {
		switch rasterx.PathCommand(p[i]) {
		case rasterx.PathMoveTo, rasterx.PathLineTo:
			i += 3
		case rasterx.PathQuadTo:
			i += 5
		case rasterx.PathCubicTo:
			i += 7
		case rasterx.PathClose:
			i++
		default:
			return false
		}
		if i > len(p) {
			return false
		}
	}
	return true
}
