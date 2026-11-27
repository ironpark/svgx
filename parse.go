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

// parseDocument reads the Icon from the given io.Reader.
// This only supports a sub-set of SVG, but
// is enough to draw many icons. It fails on an element or a path command
// it does not handle.
func parseDocument(stream io.Reader, lim limits) (*Document, error) {
	doc := &Document{static: new(staticCache), limits: lim, defs: make(map[string][]definition), grads: make(map[string]*rasterx.Gradient),
		clips: map[string]*captured{}, markers: map[string]*captured{}}
	cursor := &parser{styleStack: []pathStyle{defaultStyle}, doc: doc}
	sb := newSceneBuilder(doc)
	animBuilder := svganim.NewBuilder()
	var smilDepth int
	var classInfo strings.Builder
	decoder := xml.NewDecoder(stream)
	for {
		t, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return doc, err
		}
		// Inspect the type of the XML token
		switch se := t.(type) {
		case xml.StartElement:
			cursor.depth++
			if cursor.depth > lim.depth {
				return doc, ErrNestingDepth
			}
			// B1 fix: intercept SMIL elements BEFORE pushStyle and before defs/capture,
			// so attributes like fill="freeze" never collide with SVG paint fill.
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

			// Tee token to scene builder (keeps elements open until EndElement: B2).
			eid := sb.startElement(se)

			if cursor.legacyAbandoned {
				// Legacy expansion hit the expansion limit before the full stylesheet
				// was resolved; keep only document metadata, stylesheets, gradients,
				// and unsupported-element validation so the scene validator decides.
				switch se.Name.Local {
				case "style":
					cursor.inDefsStyle = true
				case "linearGradient":
					if err = linearGradientF(cursor, se.Attr); err != nil {
						return doc, err
					}
				case "radialGradient":
					if err = radialGradientF(cursor, se.Attr); err != nil {
						return doc, err
					}
				case "stop":
					if err = stopF(cursor, se.Attr); err != nil {
						return doc, err
					}
				case "svg":
					if err = svgF(cursor, se.Attr); err != nil {
						return doc, err
					}
				default:
					if sb.sc.elems[eid].kind == kindRendered {
						if _, ok := drawFuncs[se.Name.Local]; !ok {
							return doc, errors.New("Cannot process svg element " + se.Name.Local)
						}
					}
				}
				continue
			}

			abandonLegacy := func() {
				cursor.legacyAbandoned = true
				doc.paths = nil
				cursor.Path = cursor.Path[:0]
				cursor.compiledClips = nil
				cursor.compiledClipUses = nil
				cursor.defStack = nil
			}

			// Inside <defs> or a captured <clipPath>/<mask>/<marker>, elements are stored
			// for later expansion (which runs pushStyle), so avoid parsing style attributes
			// prematurely (and keep styleStack balanced for EndElement).
			if cursor.inDefs || cursor.capture != nil {
				cursor.styleStack = append(cursor.styleStack, cursor.styleStack[len(cursor.styleStack)-1])
			} else {
				err = cursor.pushStyle(se.Attr)
				if err != nil {
					if errors.Is(err, ErrExpansionLimit) {
						abandonLegacy()
						continue
					}
					return doc, err
				}
			}
			err = cursor.readStartElement(se)
			if err != nil {
				if errors.Is(err, ErrExpansionLimit) {
					abandonLegacy()
					continue
				}
				return doc, err
			}
		case xml.EndElement:
			cursor.depth--
			if smilDepth > 0 {
				smilDepth--
				continue
			}
			sb.endElement(se)
			if !cursor.legacyAbandoned {
				// pop style
				cursor.styleStack = cursor.styleStack[:len(cursor.styleStack)-1]
				if cursor.endCapture(se) {
					continue
				}
			}
			if se.Name.Local == "style" && cursor.inDefsStyle {
				cssText := classInfo.String()
				classInfo.Reset()
				cursor.inDefsStyle = false
				animBuilder.Stylesheet(cssText)
				sb.addStylesheet(cssText)
				if !cursor.legacyAbandoned {
					declsByClass, _ := parseBraceAwareClasses(cssText)
					if len(declsByClass) > 0 {
						if doc.classes == nil {
							doc.classes = make(map[string][]svganim.Decl, len(declsByClass))
						}
						for cls, decls := range declsByClass {
							doc.classes[cls] = append(doc.classes[cls], decls...)
						}
					}
				}
				continue
			}
			if se.Name.Local == "radialGradient" || se.Name.Local == "linearGradient" {
				cursor.inGrad = false
				continue
			}
			if !cursor.legacyAbandoned && cursor.inDefs && !cursor.inGrad {
				if se.Name.Local == "defs" && cursor.defsDepth == 0 {
					cursor.defStack = cursor.defStack[:0]
					cursor.inDefs = false
					continue
				}
				if cursor.defsDepth > 0 {
					cursor.defsDepth--
					if se.Name.Local == "g" {
						for i := range cursor.defStack {
							cursor.defStack[i].defs = append(cursor.defStack[i].defs, definition{tag: "endg"})
						}
					}
					for len(cursor.defStack) > 0 && cursor.defStack[len(cursor.defStack)-1].depth == cursor.defsDepth {
						top := cursor.defStack[len(cursor.defStack)-1]
						cursor.defStack = cursor.defStack[:len(cursor.defStack)-1]
						cursor.doc.defs[top.id] = top.defs
					}
				}
			}
		case xml.CharData:
			if cursor.inDefsStyle && smilDepth == 0 {
				classInfo.Write(se)
			}
		}
	}
	doc.scene = sb.finish(animBuilder, cursor.sawUnresolvedUse)
	if cursor.legacyAbandoned {
		doc.paths = nil
		doc.scene.hasStaticSceneOnly = true
	}
	if err := doc.scene.validateLimits(); err != nil {
		return doc, err
	}
	return doc, nil
}
