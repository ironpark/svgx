// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"image/color"
	"math"
	reflectlite "reflect" // the package has a function named reflect
	"slices"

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
//   - v4: v3 with extended static dictionaries covering <pattern>, <text>,
//     <tspan>, <symbol>, #text, and typography/pattern attributes.
//
// The first byte is the version. A newer reader reads every older version;
// an older reader refuses a newer one.
const (
	binaryVersionV1 = 1
	binaryVersionV2 = 2
	binaryVersionV3 = 3
	binaryVersionV4 = 4
)

// ErrNoBinaryForm is returned by MarshalBinary and AppendBinary when a
// document holds something the binary form cannot represent, such as a
// non-finite number or a paint the encoder does not know.
var ErrNoBinaryForm = errors.New("svgx: document has no binary form")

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
	// which most of a document's paths are, so none of that follows.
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

// v4 extends v3's static dictionaries with pattern, text, symbol, and typography
// tokens while remaining strictly < 128 per entry so each token encodes as one byte.
var v4DictTags = append(slices.Clone(v3DictTags),
	"pattern", "text", "tspan", "symbol", "#text",
)

var v4DictAttrs = append(slices.Clone(v3DictAttrs),
	"patternUnits", "patternContentUnits", "patternTransform",
	"font-size", "font-family", "font-weight", "font-style",
	"text-anchor", "dominant-baseline", "alignment-baseline",
	"text-decoration", "letter-spacing", "textLength", "lengthAdjust",
	"dx", "dy", "white-space", "space", "v",
)

// v3AttrNamespaced / v4AttrNamespaced are the uvarint tags in appendAttrs / r.attrs
// marking an attribute with a non-empty xml.Name.Space.
const (
	v3AttrNamespaced = uint64(90)
	v4AttrNamespaced = uint64(109)
)

var (
	v3TagIndex   = makeDictIndex(v3DictTags)
	v3AttrIndex  = makeDictIndex(v3DictAttrs)
	v4TagIndex   = makeDictIndex(v4DictTags)
	v4AttrIndex  = makeDictIndex(v4DictAttrs)
	v3SpaceIndex = makeDictIndex(v3DictSpaces)
)

func init() {
	if v3AttrNamespaced != uint64(len(v3DictAttrs)+1) {
		panic("svgx: v3AttrNamespaced out of sync with v3DictAttrs")
	}
	if v4AttrNamespaced != uint64(len(v4DictAttrs)+1) {
		panic("svgx: v4AttrNamespaced out of sync with v4DictAttrs")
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

// flatPaths returns the document as the flat list of styled paths the compact
// binary form holds, and whether it is one: a static picture of plain shapes,
// with nothing in it a later draw could name or change.
func (s *Document) flatPaths() ([]svgPath, bool) {
	if s.scene == nil {
		return s.paths, true // read from the compact form, or the zero Document
	}
	if s.Animated() || s.needsSceneForStatic() {
		return nil, false
	}
	if len(s.scene.idOrder) > 0 || len(s.scene.rawStyles) > 0 || len(s.scene.rawSMIL) > 0 {
		return nil, false
	}
	if len(s.grads) > 0 || len(s.scene.clips) > 0 || len(s.scene.markers) > 0 {
		return nil, false
	}
	fr, err := s.staticFrame()
	if err != nil || fr == nil || len(fr.groups) > 0 || len(fr.scopes) > 0 {
		return nil, false
	}
	paths := make([]svgPath, len(fr.items))
	for i := range fr.items {
		it := &fr.items[i]
		if it.kind != itemShape || !it.visible || it.isMarker || it.trim != (trimSpec{}) || it.style.fine != 0 {
			return nil, false
		}
		paths[i] = svgPath{pathStyle: it.style, path: it.path}
		paths[i].color = nil // the frame's stand-in for the draw call's color
	}
	return paths, true
}

// compactBinaryVersion reports which compact form holds paths, v1 or v2, if
// either does.
func (s *Document) compactBinaryVersion(paths []svgPath) (byte, bool) {
	version := byte(binaryVersionV1)
	for i := range paths {
		p := &paths[i]
		if p.markers != [3]string{} || p.fillerColor.grad != nil || p.linerColor.grad != nil {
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
			if _, ok := funcIndex(binaryCaps, p.lineCap); !ok {
				return 0, false
			}
			if _, ok := funcIndex(binaryCaps, p.leadLineCap); !ok {
				return 0, false
			}
			if _, ok := funcIndex(binaryGaps, p.lineGap); !ok {
				return 0, false
			}
			if p.lineJoin > rasterx.Round {
				return 0, false
			}
		}
	}
	if s.usesCurrentColor && version < binaryVersionV2 {
		return 0, false
	}
	return version, true
}

// AppendBinary appends d's binary form (see MarshalBinary) to b and returns
// the extended slice. It implements encoding.BinaryAppender.
func (s *Document) AppendBinary(b []byte) ([]byte, error) {
	if s == nil {
		s = &Document{}
	}
	if paths, ok := s.flatPaths(); ok {
		if version, ok := s.compactBinaryVersion(paths); ok {
			return appendBinaryCompact(b, version, s.viewBox, paths)
		}
	}
	if s.scene != nil {
		return s.appendBinaryV3(b)
	}
	return nil, ErrNoBinaryForm
}

func appendBinaryCompact(b []byte, version byte, viewBox Rect, paths []svgPath) ([]byte, error) {
	b = append(b, version)
	for _, v := range []float64{viewBox.X, viewBox.Y, viewBox.W, viewBox.H} {
		b = appendFloat(b, v)
	}
	b = binary.AppendUvarint(b, uint64(len(paths)))
	for i := range paths {
		p := &paths[i]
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
		if p.useNonZeroWinding {
			flags |= binaryNonZero
		}
		if p.m != rasterx.Identity {
			flags |= binaryMatrix
		}
		if i > 0 && sameStyle(p, &paths[i-1]) {
			b = append(b, binarySame)
			b = appendPath(b, p.path)
			continue
		}
		b = append(b, flags)
		if flags&binaryFill != 0 {
			b = append(b, fill.R, fill.G, fill.B, fill.A)
			b = appendFloat(b, p.fillOpacity)
		} else if flags&binaryFillCurrent != 0 {
			b = appendFloat(b, p.fillOpacity)
		}
		if flags&(binaryLine|binaryLineCurrent) != 0 {
			lineCap, ok1 := funcIndex(binaryCaps, p.lineCap)
			lead, ok2 := funcIndex(binaryCaps, p.leadLineCap)
			gap, ok3 := funcIndex(binaryGaps, p.lineGap)
			if !ok1 || !ok2 || !ok3 || p.lineJoin > rasterx.Round {
				return nil, ErrNoBinaryForm
			}
			if flags&binaryLine != 0 {
				b = append(b, line.R, line.G, line.B, line.A)
			}
			b = append(b, lineCap, lead, gap, byte(p.lineJoin))
			for _, v := range []float64{p.lineOpacity, p.lineWidth, p.miterLimit, p.dashOffset} {
				b = appendFloat(b, v)
			}
			b = binary.AppendUvarint(b, uint64(len(p.dash)))
			for _, v := range p.dash {
				b = appendFloat(b, v)
			}
		}
		if flags&binaryMatrix != 0 {
			m := p.m
			for _, v := range []float64{m.A, m.B, m.C, m.D, m.E, m.F} {
				b = appendFloat(b, v)
			}
		}
		b = appendPath(b, p.path)
	}
	return b, nil
}

func (s *Document) appendBinaryV3(b []byte) ([]byte, error) {
	sc := s.scene
	if sc == nil {
		return nil, ErrNoBinaryForm
	}

	var gradKeys []string
	if len(s.grads) > 0 {
		gradKeys = make([]string, 0, len(s.grads))
		for k, g := range s.grads {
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

	if !isFinite(s.viewBox.X) || !isFinite(s.viewBox.Y) || !isFinite(s.viewBox.W) || !isFinite(s.viewBox.H) {
		return nil, ErrNoBinaryForm
	}

	// Emit v4 only when the document uses tags/attrs in the extended v4 dictionary,
	// preserving v3 wire compatibility for all older documents.
	ver := byte(binaryVersionV3)
	tagIdx := v3TagIndex
	attrIdx := v3AttrIndex
	attrNS := v3AttrNamespaced
	needsV4 := false
	for i := range sc.elems {
		e := &sc.elems[i]
		if _, inV3 := v3TagIndex[e.tag]; !inV3 {
			if _, inV4 := v4TagIndex[e.tag]; inV4 {
				needsV4 = true
				break
			}
		}
		for _, a := range e.attrs {
			if _, inV3 := v3AttrIndex[a.Name.Local]; !inV3 {
				if _, inV4 := v4AttrIndex[a.Name.Local]; inV4 {
					needsV4 = true
					break
				}
			}
		}
		if needsV4 {
			break
		}
	}
	if !needsV4 {
		for _, sr := range smils {
			for _, a := range sr.attrs {
				if _, inV3 := v3AttrIndex[a.Name.Local]; !inV3 {
					if _, inV4 := v4AttrIndex[a.Name.Local]; inV4 {
						needsV4 = true
						break
					}
				}
			}
			if needsV4 {
				break
			}
		}
	}
	if needsV4 {
		ver = binaryVersionV4
		tagIdx = v4TagIndex
		attrIdx = v4AttrIndex
		attrNS = v4AttrNamespaced
	}

	b = append(b, ver, flags)
	for _, v := range []float64{s.viewBox.X, s.viewBox.Y, s.viewBox.W, s.viewBox.H} {
		b = appendFloat(b, v)
	}

	// 1. Gradients (sorted by id for canonical deterministic round-trip).
	if len(gradKeys) > 0 {
		b = binary.AppendUvarint(b, uint64(len(gradKeys)))
		for _, id := range gradKeys {
			g := s.grads[id]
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
			hasBounds := Rect(g.Bounds) != s.viewBox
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
		b = appendDictStr(b, tagIdx, e.tag)
		b = binary.AppendUvarint(b, uint64(e.parent+1))
		if eflags&v3ElemHasAttrs != 0 {
			b = appendAttrsWithDict(b, validAttrs, attrIdx, attrNS)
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
			b = appendDictStr(b, tagIdx, sr.tag)
			b = binary.AppendUvarint(b, uint64(sr.parent+1))
			if sflags&v3SMILHasAttrs != 0 {
				b = appendAttrsWithDict(b, validAttrs, attrIdx, attrNS)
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

func appendAttrsWithDict(b []byte, attrs []xml.Attr, attrIdx map[string]uint64, attrNS uint64) []byte {
	b = binary.AppendUvarint(b, uint64(len(attrs)))
	for _, a := range attrs {
		if a.Name.Space != "" {
			b = binary.AppendUvarint(b, attrNS)
			b = appendDictStr(b, v3SpaceIndex, a.Name.Space)
		}
		b = appendDictStr(b, attrIdx, a.Name.Local)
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
		a.fillOpacity == b.fillOpacity && a.lineOpacity == b.lineOpacity &&
		a.lineWidth == b.lineWidth && a.dashOffset == b.dashOffset && a.miterLimit == b.miterLimit &&
		slices.Equal(a.dash, b.dash) && a.useNonZeroWinding == b.useNonZeroWinding &&
		capOf(a.lineCap) == capOf(b.lineCap) && capOf(a.leadLineCap) == capOf(b.leadLineCap) &&
		gapOf(a.lineGap) == gapOf(b.lineGap) && a.lineJoin == b.lineJoin && a.m == b.m
}

// appendFloat appends v in four bytes where a float32 holds it exactly,
// which the numbers a document is written with mostly are, and in eight
// otherwise, after a byte saying which.
func appendFloat(b []byte, v float64) []byte {
	if f := float32(v); float64(f) == v {
		return binary.LittleEndian.AppendUint32(append(b, 4), math.Float32bits(f))
	}
	return binary.LittleEndian.AppendUint64(append(b, 8), math.Float64bits(v))
}
