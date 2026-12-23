// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"encoding/xml"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

type elemKind uint8

const (
	kindRendered elemKind = iota
	kindDefs
	kindClipContent
	kindMaskContent
	kindMarkerContent
	kindPatternContent
	kindGradient
	kindSymbol
	kindNonRendered
)

type elemLazy struct {
	lensOnce   sync.Once
	lens       *lengthTable
	vertsOnce  sync.Once
	verts      []vertex
	boundsOnce sync.Once
	boundsDone atomic.Bool
	localBox   svganim.Rect
	hasBounds  bool
	fineOnce   sync.Once
	fine       rasterx.Path // see finePath
	fineLens   *lengthTable
	textOnce   sync.Once
	textKey    textCacheKey
	textPath   rasterx.Path
}

type element struct {
	id       string
	tag      string
	classes  []string
	children []svganim.ElemID
	attrs    []xml.Attr
	path     rasterx.Path
	pathLen  float64 // SVG pathLength attribute; <= 0 means unset
	geom     *geometry
	spec     *stylePatch
	lazy     atomic.Pointer[elemLazy]
	parent   svganim.ElemID
	kind     elemKind
	hasVar   bool // true if any attr, matching CSS decl, or inline style uses var()
}

func (e *element) getLazy() *elemLazy {
	if lz := e.lazy.Load(); lz != nil {
		return lz
	}
	lz := &elemLazy{}
	if e.lazy.CompareAndSwap(nil, lz) {
		return lz
	}
	return e.lazy.Load()
}

func (e *element) getLengthTable() *lengthTable {
	lz := e.getLazy()
	lz.lensOnce.Do(func() {
		lz.lens = buildLengthTable(e.path)
	})
	return lz.lens
}

func (e *element) getVertices() []vertex {
	lz := e.getLazy()
	lz.vertsOnce.Do(func() {
		lz.verts = vertices(e.path)
	})
	return lz.verts
}

func (e *element) getGeom() geometry {
	if e.geom == nil {
		return geometry{}
	}
	return *e.geom
}

func (e *element) isDisplayNone() bool {
	return e.spec != nil && e.spec.bits&pbDisplay != 0 && e.spec.displayNone
}

type smilRecord struct {
	tag    string
	attrs  []xml.Attr
	parent svganim.ElemID
	inDefs bool
}

// viewport is the size of the viewport eid's children stand in.
func (sc *scene) viewport(eid svganim.ElemID) (w, h float64) {
	if v, ok := sc.inner[eid]; ok {
		return v[0], v[1]
	}
	if eid < 0 || int(eid) >= len(sc.lens) || (sc.elems[eid].parent < 0 && sc.elems[eid].tag == "svg") {
		return sc.doc.viewBox.W, sc.doc.viewBox.H
	}
	return sc.lens[eid].vw, sc.lens[eid].vh
}

type scene struct {
	doc          *Document
	elems        []element
	roots        []svganim.ElemID
	byID         map[string][]svganim.ElemID
	idOrder      []string
	clips        map[string]svganim.ElemID
	clipSpecs    map[svganim.ElemID]parsedClipPath
	maskSpecs    map[svganim.ElemID]parsedMask
	markers      map[string]svganim.ElemID
	markerSpecs  map[svganim.ElemID]parsedMarker
	patterns     map[string]svganim.ElemID
	patternSpecs map[svganim.ElemID]parsedPattern
	grads        map[string]*rasterx.Gradient
	animSet      *svganim.AnimSet
	stylesheet   *svganim.Stylesheet
	diags        []svganim.Diag
	gradHasVar   map[string]bool // gradient IDs whose <stop> uses var() or inherits one that does

	// Raw stylesheet blocks and SMIL records retained for binary v3 serialization
	// (nil / 0 allocs when absent).
	rawStyles []string
	rawSMIL   []smilRecord

	// Memoized compiled paths for animated `d` keyframes (guarded by pathCacheMu).
	pathCacheMu    sync.RWMutex
	pathCache      map[string]rasterx.Path
	pathCacheBytes int

	filters map[string]*filterSpec
	images  map[svganim.ElemID]*imageData // by <image> or <feImage>
	// usesContext is set where a paint is context-fill or context-stroke.
	usesContext bool

	// lens is, by element, what its relative lengths are measured by.
	lens []lengthCtx
	// inner is the viewport of an element's children, where it is another
	// than its own: that of a nested <svg>, a <symbol>, and the like.
	inner map[svganim.ElemID][2]float64

	usesCurrentColor    bool
	gradHasCurrentColor bool
	hasStaticSceneOnly  bool
}

const (
	maxPathCacheEntries = 256
	maxPathCacheBytes   = 4 << 20 // 4 MiB retained ceiling
)

// compiledPath returns the compiled rasterx.Path for SVG path data d,
// memoizing results across frames for discrete `d` animations under both
// entry-count and retained-byte limits (clearing on full so later keys cache).
func (sc *scene) compiledPath(d string) rasterx.Path {
	if d == "" {
		return nil
	}
	sc.pathCacheMu.RLock()
	p, ok := sc.pathCache[d]
	sc.pathCacheMu.RUnlock()
	if ok {
		return p
	}
	var pc pathParser
	_ = pc.compilePath(d)
	var compiled rasterx.Path
	if len(pc.Path) > 0 {
		compiled = slices.Clone(pc.Path)
	}
	entryBytes := len(d) + len(compiled)*4
	if entryBytes <= maxPathCacheBytes {
		sc.pathCacheMu.Lock()
		if sc.pathCache == nil {
			sc.pathCache = make(map[string]rasterx.Path, 4)
		}
		if len(sc.pathCache) >= maxPathCacheEntries || sc.pathCacheBytes+entryBytes > maxPathCacheBytes {
			clear(sc.pathCache)
			sc.pathCacheBytes = 0
		}
		if _, exists := sc.pathCache[d]; !exists {
			sc.pathCache[d] = compiled
			sc.pathCacheBytes += entryBytes
		}
		sc.pathCacheMu.Unlock()
	}
	return compiled
}

// Implement svganim.SceneView on *scene.

func (sc *scene) Elems() int { return len(sc.elems) }

func (sc *scene) Tag(e svganim.ElemID) string {
	if e < 0 || int(e) >= len(sc.elems) {
		return ""
	}
	return sc.elems[e].tag
}

func (sc *scene) ID(e svganim.ElemID) string {
	if e < 0 || int(e) >= len(sc.elems) {
		return ""
	}
	return sc.elems[e].id
}

func (sc *scene) Classes(e svganim.ElemID) []string {
	if e < 0 || int(e) >= len(sc.elems) {
		return nil
	}
	return sc.elems[e].classes
}

func (sc *scene) Parent(e svganim.ElemID) svganim.ElemID {
	if e < 0 || int(e) >= len(sc.elems) {
		return -1
	}
	return sc.elems[e].parent
}

func (sc *scene) ByID(id string) []svganim.ElemID {
	return sc.byID[id]
}

func (sc *scene) RawAttr(e svganim.ElemID, name string) (string, bool) {
	if e < 0 || int(e) >= len(sc.elems) {
		return "", false
	}
	attrs := sc.elems[e].attrs
	if strings.EqualFold(name, "xlink:href") {
		// Prefer namespaced xlink:href, falling back to unprefixed href.
		for _, a := range attrs {
			if a.Name.Local == "href" && a.Name.Space != "" {
				return a.Value, true
			}
		}
		for _, a := range attrs {
			if a.Name.Local == "href" {
				return a.Value, true
			}
		}
		return "", false
	}
	if name == "href" {
		// SVG 2: unprefixed href takes precedence over xlink:href.
		for _, a := range attrs {
			if a.Name.Local == "href" && a.Name.Space == "" {
				return a.Value, true
			}
		}
		for _, a := range attrs {
			if a.Name.Local == "href" {
				return a.Value, true
			}
		}
		return "", false
	}
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}
