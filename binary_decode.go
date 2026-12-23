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
	"strings"

	"golang.org/x/image/math/fixed"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

var errBinary = errors.New("svgx: not a document's binary form")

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

func (r *binaryReader) attrs(dictAttrs []string, attrNS uint64) []xml.Attr {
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
		case idx == attrNS:
			space = r.dictStr(v3DictSpaces)
			if r.err != nil || space == "" {
				r.fail()
				return nil
			}
			local = r.dictStr(dictAttrs)
		case idx == 0:
			local = r.str()
		case idx <= uint64(len(dictAttrs)):
			local = dictAttrs[idx-1]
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

// readBinary is the document that AppendBinary wrote as data.
func readBinary(data []byte) (*Document, error) {
	r := &binaryReader{b: data}
	v := r.byte()
	if r.err != nil {
		return nil, errBinary
	}
	switch {
	case v == 0:
		return nil, errBinary
	case v > binaryVersionV4:
		return nil, fmt.Errorf("svgx: a document's binary form of version %d, newer than this reads", v)
	case v == binaryVersionV4:
		return readBinaryScene(r, v4DictTags, v4DictAttrs, v4AttrNamespaced)
	case v == binaryVersionV3:
		return readBinaryScene(r, v3DictTags, v3DictAttrs, v3AttrNamespaced)
	default:
		return readBinaryCompact(r, v)
	}
}

func readBinaryCompact(r *binaryReader, v byte) (*Document, error) {
	knownFlags := byte(binaryKnownFlagsV1)
	if v >= binaryVersionV2 {
		knownFlags = binaryKnownFlagsV2
	}
	s := &Document{static: new(staticCache), limits: defaultLimits()}
	s.viewBox.X, s.viewBox.Y, s.viewBox.W, s.viewBox.H = r.float(), r.float(), r.float(), r.float()
	s.paths = make([]svgPath, r.countFor(2))
	for i := range s.paths {
		p := &s.paths[i]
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
			p.pathStyle = s.paths[i-1].pathStyle
			if p.path = r.path(); r.err != nil || !validPath(p.path) {
				return nil, errBinary
			}
			continue
		}
		if (flags&binaryFill != 0 && flags&binaryFillCurrent != 0) ||
			(flags&binaryLine != 0 && flags&binaryLineCurrent != 0) {
			return nil, errBinary
		}
		p.useNonZeroWinding = flags&binaryNonZero != 0
		if flags&binaryFill != 0 {
			p.fillerColor = paint{color: r.color()}
			p.fillOpacity = r.float()
		} else if flags&binaryFillCurrent != 0 {
			p.fillerColor = paint{current: true}
			p.fillOpacity = r.float()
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
			p.lineCap, p.leadLineCap, p.lineGap, p.lineJoin = binaryCaps[lineCap], binaryCaps[lead], binaryGaps[gap], rasterx.JoinMode(join)
			p.lineOpacity, p.lineWidth, p.miterLimit, p.dashOffset = r.float(), r.float(), r.float(), r.float()
			if n := r.countFor(5); n > 0 {
				p.dash = make([]float64, n)
				for j := range p.dash {
					p.dash[j] = r.float()
				}
			}
		}
		if flags&binaryMatrix != 0 {
			p.m = rasterx.Matrix2D{A: r.float(), B: r.float(), C: r.float(), D: r.float(), E: r.float(), F: r.float()}
		}
		p.path = r.path()
		if r.err != nil || !validPath(p.path) {
			return nil, errBinary
		}
	}
	if r.err != nil || len(r.b) != 0 {
		return nil, errBinary
	}
	return s, nil
}

func readBinaryScene(r *binaryReader, dictTags, dictAttrs []string, attrNS uint64) (*Document, error) {
	flags := r.byte()
	if r.err != nil || flags&^v3KnownFlags != 0 {
		return nil, errBinary
	}

	doc := &Document{static: new(staticCache), limits: defaultLimits()}
	doc.viewBox.X, doc.viewBox.Y, doc.viewBox.W, doc.viewBox.H = r.float(), r.float(), r.float(), r.float()
	if r.err != nil || !isFinite(doc.viewBox.X) || !isFinite(doc.viewBox.Y) || !isFinite(doc.viewBox.W) || !isFinite(doc.viewBox.H) {
		return nil, errBinary
	}

	// 1. Gradients.
	if flags&v3FlagHasGrads != 0 {
		nGrads := r.countFor(24)
		if r.err != nil || nGrads == 0 {
			return nil, errBinary
		}
		doc.grads = make(map[string]*rasterx.Gradient, nGrads)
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
				Bounds:   rasterx.Rect(doc.viewBox),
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
						doc.gradHasCurrentColor = true
						doc.usesCurrentColor = true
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
			doc.grads[id] = g
		}
	}

	// 2. Elements in strict pre-order with O(1) acyclicity & nesting-depth checks.
	nElems := r.countFor(3)
	if r.err != nil {
		return nil, errBinary
	}

	sb := newSceneBuilder(doc)
	if nElems > 0 {
		sb.sc.elems = make([]element, 0, nElems)
	}
	depths := make([]uint16, nElems)
	for i := range nElems {
		eflags := r.byte()
		if r.err != nil || eflags&^v3ElemKnownFlags != 0 {
			return nil, errBinary
		}
		tag := r.dictStr(dictTags)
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
		if int(depth) > DefaultMaxNestingDepth {
			return nil, ErrNestingDepth
		}
		depths[i] = depth

		var attrs []xml.Attr
		if eflags&v3ElemHasAttrs != 0 {
			attrs = r.attrs(dictAttrs, attrNS)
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
		if sb.imageErr != nil {
			return nil, sb.imageErr
		}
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
			tag := r.dictStr(dictTags)
			if r.err != nil || !svganim.IsSMILTag(tag) {
				return nil, errBinary
			}
			parentPlusOne := r.uvarint()
			if r.err != nil || parentPlusOne > uint64(nElems) {
				return nil, errBinary
			}
			var attrs []xml.Attr
			if sflags&v3SMILHasAttrs != 0 {
				attrs = r.attrs(dictAttrs, attrNS)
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
	// Also run svganim when any element uses inline custom properties / var().
	needAnimBuilder := len(rawStyles) > 0 || len(rawSMIL) > 0
	if !needAnimBuilder {
		for i := range sb.sc.elems {
			if st, ok := sb.sc.RawAttr(svganim.ElemID(i), "style"); ok && (strings.Contains(st, "--") || svganim.ContainsVar(st)) {
				needAnimBuilder = true
				break
			}
		}
	}
	var animBuilder svganim.Builder
	if needAnimBuilder {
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

	doc.scene = sb.finish(animBuilder)
	doc.scene.hasStaticSceneOnly = true
	if err := doc.scene.validateLimits(); err != nil {
		return nil, err
	}
	return doc, nil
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

// MarshalBinary encodes a parsed document into a compact, versioned binary
// form that UnmarshalBinary restores without re-parsing XML. Static documents
// painted in plain colors or currentColor use a compact path-list encoding;
// everything else (gradients, clip paths, masks, markers, stylesheets, and
// animations) uses the full-document encoding. ErrNoBinaryForm is returned
// only for a document holding values the form cannot represent.
func (d *Document) MarshalBinary() ([]byte, error) {
	return d.AppendBinary(nil)
}

// UnmarshalBinary restores a Document previously encoded by MarshalBinary or
// AppendBinary, replacing whatever d held. The restored document has the
// default limits. On error d is unchanged.
func (d *Document) UnmarshalBinary(data []byte) error {
	restored, err := readBinary(data)
	if err != nil {
		return wrapErr(err)
	}
	*d = *restored
	if d.scene != nil {
		d.scene.doc = d
	}
	return nil
}
