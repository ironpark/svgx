// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"bufio"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// parseDocument reads an SVG document. The scene builder keeps its elements
// as they are, for the evaluator to resolve; the parser beside it reads what
// the scene takes ready made, the gradients and the viewBox, and refuses the
// document for what it cannot draw: an element it does not know where one is
// drawn, or a style value it cannot read anywhere.
func parseDocument(stream io.Reader, lim limits, media svganim.MediaEnv) (*Document, error) {
	doc := &Document{static: new(staticCache), limits: lim, grads: make(map[string]*rasterx.Gradient)}
	p := &parser{doc: doc}
	sb := newSceneBuilder(doc)
	animBuilder := svganim.NewBuilderWithMedia(media)
	var smilDepth int
	var textDepth int
	var cssText strings.Builder
	decoder := xml.NewDecoder(stream)
	decoder.CharsetReader = charsetReader
	rootSpace, sawRoot := "", false
	foreign := 0 // how deep in an element of another namespace
	styled := true
	for {
		t, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return doc, err
		}
		switch se := t.(type) {
		case xml.StartElement:
			p.depth++
			if p.depth > lim.depth {
				return doc, ErrNestingDepth
			}
			if !sawRoot {
				rootSpace, sawRoot = se.Name.Space, true
			}
			// What is not SVG, such as an editor's notes, is not drawn, nor
			// is anything in it.
			if foreign > 0 || se.Name.Space != "" && se.Name.Space != svgNamespace && se.Name.Space != rootSpace {
				foreign++
				continue
			}
			se.Attr = ownAttrs(se.Attr)
			// SMIL elements come first, so that an attribute such as
			// fill="freeze" is never read as a paint.
			if smilDepth > 0 {
				smilDepth++
				if svganim.IsSMILTag(se.Name.Local) {
					animBuilder.SMILElement(se, sb.currentElem(), sb.inDefs())
					sb.addSMIL(se, sb.currentElem(), sb.inDefs())
				}
				continue
			}
			if svganim.IsSMILTag(se.Name.Local) {
				smilDepth = 1
				animBuilder.SMILElement(se, sb.currentElem(), sb.inDefs())
				sb.addSMIL(se, sb.currentElem(), sb.inDefs())
				continue
			}

			eid := sb.startElement(se)
			if sb.imageErr != nil {
				return doc, sb.imageErr
			}
			tag := se.Name.Local
			switch {
			case knownTags[tag], tag == "clipPath", tag == "mask", tag == "marker", tag == "pattern", tag == "symbol":
			case sb.sc.elems[eid].kind == kindRendered:
				return doc, errors.New("Cannot process svg element " + tag)
			default:
				// An element this does not draw, where nothing is drawn: in
				// defs, say. Neither it nor its style is anything to refuse.
				continue
			}
			if err := p.checkStyle(se.Attr); err != nil {
				return doc, err
			}
			// What these read wrong, they leave at its default.
			switch tag {
			case "svg":
				_ = svgF(p, se.Attr)
				// Lengths on the root itself are of the viewport it has just made.
				if sb.sc.elems[eid].parent < 0 {
					sb.sc.lens[eid].vw, sb.sc.lens[eid].vh = doc.viewBox.W, doc.viewBox.H
				}
			case "linearGradient":
				_ = linearGradientF(p, se.Attr)
			case "radialGradient":
				_ = radialGradientF(p, se.Attr)
			case "stop":
				_ = stopF(p, se.Attr)
			case "pattern":
				for _, a := range se.Attr {
					if a.Name.Local == "id" && a.Value != "" {
						if p.patterns == nil {
							p.patterns = make(map[string]bool, 4)
						}
						p.patterns[a.Value] = true
						break
					}
				}
			case "style":
				p.inStyle = true
				styled = true
				for _, a := range se.Attr {
					switch a.Name.Local {
					case "type":
						t, _, _ := strings.Cut(a.Value, ";")
						t = strings.ToLower(strings.TrimSpace(t))
						styled = styled && (t == "" || t == "text/css")
					case "media":
						styled = styled && svganim.MediaMatchesEnv(a.Value, media)
					}
				}
			case "text":
				textDepth++
			case "tspan", "textPath", "a":
				if textDepth > 0 {
					textDepth++
				}
			}
		case xml.EndElement:
			p.depth--
			if foreign > 0 {
				foreign--
				continue
			}
			if smilDepth > 0 {
				smilDepth--
				continue
			}
			sb.endElement(se)
			switch se.Name.Local {
			case "text", "tspan", "textPath", "a":
				if textDepth > 0 {
					textDepth--
				}
			case "style":
				if !p.inStyle {
					continue
				}
				p.inStyle = false
				text := cssText.String()
				cssText.Reset()
				if !styled {
					continue
				}
				animBuilder.Stylesheet(text)
				declsByClass, adv := parseBraceAwareClasses(text)
				sb.addStylesheetParsed(text, declsByClass, adv)
				if len(declsByClass) > 0 && p.classes == nil {
					p.classes = make(map[string][]svganim.Decl, len(declsByClass))
				}
				for cls, decls := range declsByClass {
					p.classes[cls] = append(p.classes[cls], decls...)
				}
			case "linearGradient", "radialGradient":
				p.inGrad = false
			}
		case xml.CharData:
			if smilDepth == 0 && foreign == 0 {
				if p.inStyle {
					cssText.Write(se)
				} else if textDepth > 0 {
					sb.addTextData(string(se))
				}
			}
		case xml.Directive:
			if !sawRoot {
				decoder.Entity = parseEntities(string(se))
			}
		}
	}
	if err := p.checkPaints(); err != nil {
		return doc, err
	}
	doc.scene = sb.finish(animBuilder)
	if err := doc.scene.validateLimits(); err != nil {
		return doc, err
	}
	return doc, nil
}

const (
	svgNamespace   = "http://www.w3.org/2000/svg"
	xlinkNamespace = "http://www.w3.org/1999/xlink"
	xmlNamespace   = "http://www.w3.org/XML/1998/namespace"
)

// svgAttrs are attributes that mean something here, beside the properties
// that svganim knows.
var svgAttrs = map[string]bool{
	"id": true, "class": true, "style": true, "href": true, "transform": true,
	"viewBox": true, "preserveAspectRatio": true, "type": true, "media": true,
	"x": true, "y": true, "width": true, "height": true, "cx": true, "cy": true,
	"r": true, "rx": true, "ry": true, "fx": true, "fy": true, "fr": true,
	"x1": true, "y1": true, "x2": true, "y2": true, "dx": true, "dy": true,
	"d": true, "points": true, "pathLength": true, "offset": true, "rotate": true,
	"textLength": true, "lengthAdjust": true, "startOffset": true, "orient": true,
	"refX": true, "refY": true, "values": true, "in": true, "in2": true, "result": true,
	"fill": true, "stroke": true, "opacity": true, "display": true, "visibility": true,
	"color": true, "filter": true, "mask": true, "overflow": true, "cursor": true,
	"spreadMethod": true, "gradientUnits": true, "gradientTransform": true,
}

// ownAttrs is attrs without those of other namespaces that an editor has
// given a name that means something in SVG, as serif:id is.
func ownAttrs(attrs []xml.Attr) []xml.Attr {
	own := func(a xml.Attr) bool {
		switch a.Name.Space {
		case "", svgNamespace, xlinkNamespace, xmlNamespace, "xlink", "xml", "svg":
			return true
		}
		// A property has a hyphen, but for those above.
		return !svgAttrs[a.Name.Local] && !strings.Contains(a.Name.Local, "-")
	}
	out := attrs[:0]
	for _, a := range attrs {
		if own(a) {
			out = append(out, a)
		}
	}
	return out
}

const (
	maxEntities  = 256
	maxEntityLen = 256
)

// parseEntities reads the general entities a DOCTYPE declares. Their values
// are taken as they are, text without entities of its own, so that they
// cannot grow a document by more than their length.
func parseEntities(directive string) map[string]string {
	if !strings.HasPrefix(directive, "DOCTYPE") {
		return nil
	}
	var out map[string]string
	for len(out) < maxEntities {
		_, rest, ok := strings.Cut(directive, "<!ENTITY")
		if !ok {
			break
		}
		directive = rest
		name, rest, ok := cutSpace(strings.TrimLeft(rest, xmlSpace))
		if !ok || name == "%" {
			continue
		}
		rest = strings.TrimLeft(rest, xmlSpace)
		if rest == "" || rest[0] != '"' && rest[0] != '\'' {
			continue // SYSTEM or PUBLIC: not in the document
		}
		value, after, ok := strings.Cut(rest[1:], rest[:1])
		if !ok {
			break
		}
		directive = after
		if len(value) > maxEntityLen || strings.ContainsAny(value, "&%<") {
			continue
		}
		if out == nil {
			out = make(map[string]string, 4)
		}
		if _, dup := out[name]; !dup {
			out[name] = value
		}
	}
	return out
}

const xmlSpace = " \t\r\n"

func cutSpace(s string) (before, after string, ok bool) {
	i := strings.IndexAny(s, xmlSpace)
	if i <= 0 {
		return "", s, false
	}
	return s[:i], s[i:], true
}

// charsetReader reads the encodings, besides UTF-8, that old SVG files
// declare.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "utf-8", "utf8", "us-ascii", "ascii":
		return input, nil
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1":
		return &latin1Reader{r: bufio.NewReader(input)}, nil
	case "windows-1252", "cp1252":
		return &latin1Reader{r: bufio.NewReader(input), windows: true}, nil
	}
	return nil, errors.New("svgx: unsupported encoding " + charset)
}

// latin1Reader turns ISO 8859-1, or Windows-1252, into UTF-8.
type latin1Reader struct {
	r       *bufio.Reader
	windows bool
}

// windows1252 is what Windows-1252 has where ISO 8859-1 has controls.
var windows1252 = [32]rune{
	0x20ac, 0x81, 0x201a, 0x0192, 0x201e, 0x2026, 0x2020, 0x2021, 0x02c6, 0x2030, 0x0160, 0x2039, 0x0152, 0x8d, 0x017d, 0x8f,
	0x90, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014, 0x02dc, 0x2122, 0x0161, 0x203a, 0x0153, 0x9d, 0x017e, 0x0178,
}

func (l *latin1Reader) Read(p []byte) (n int, err error) {
	if len(p) < utf8.UTFMax {
		// The decoder reads by the buffer; a caller with less room gets a
		// byte at a time only where that is a whole character.
		return 0, io.ErrShortBuffer
	}
	for n+utf8.UTFMax <= len(p) {
		c, err := l.r.ReadByte()
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		r := rune(c)
		if l.windows && c >= 0x80 && c < 0xa0 {
			r = windows1252[c-0x80]
		}
		n += utf8.EncodeRune(p[n:], r)
	}
	return n, nil
}
