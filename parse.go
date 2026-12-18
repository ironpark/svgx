// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2017 The oksvg Authors
// SPDX-FileCopyrightText: 2026 The Ebitengine Authors

package svgx

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// parseDocument reads an SVG document. The scene builder keeps its elements
// as they are, for the evaluator to resolve; the parser beside it reads what
// the scene takes ready made, the gradients and the viewBox, and refuses the
// document for what it cannot draw: an element it does not know where one is
// drawn, or a style value it cannot read anywhere.
func parseDocument(stream io.Reader, lim limits) (*Document, error) {
	doc := &Document{static: new(staticCache), limits: lim, grads: make(map[string]*rasterx.Gradient)}
	p := &parser{doc: doc}
	sb := newSceneBuilder(doc)
	animBuilder := svganim.NewBuilder()
	var smilDepth int
	var textDepth int
	var cssText strings.Builder
	decoder := xml.NewDecoder(stream)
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
			case "text", "tspan":
				textDepth++
			}
		case xml.EndElement:
			p.depth--
			if smilDepth > 0 {
				smilDepth--
				continue
			}
			sb.endElement(se)
			switch se.Name.Local {
			case "text", "tspan":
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
			if smilDepth == 0 {
				if p.inStyle {
					cssText.Write(se)
				} else if textDepth > 0 {
					sb.addTextData(string(se))
				}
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
