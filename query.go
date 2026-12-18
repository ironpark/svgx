// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"iter"
	"math"
	"slices"
	"time"

	"github.com/ironpark/svgx/internal/svganim"
)

// Rect is an axis-aligned rectangle in document or local user space.
type Rect struct {
	X, Y, W, H float64
}

// Timeline summarizes the timing structure of an animated SVG document.
type Timeline struct {
	// End is the maximum end time over all finite animation tracks (0 if none).
	End time.Duration
	// Infinite reports whether at least one track repeats indefinitely.
	Infinite bool
	// LoopStart is the time from which the picture repeats periodically, valid when Loop > 0.
	LoopStart time.Duration
	// Loop is the periodic cycle length (LCM of indefinite tracks, alternate counts 2×dur),
	// or 0 if no finite periodic loop exists or the LCM exceeds 60s.
	Loop time.Duration
	// Span is the smallest duration by which every track has completed at least one
	// iteration and every finite track has ended (0 if not animated).
	Span time.Duration
}

// Node is an opaque, comparable handle to a named element in a Document
// (not to an individual <use> instance). The zero value is invalid.
type Node struct {
	d *Document
	i int32
}

// Valid reports whether n refers to an element in a Document.
func (n Node) Valid() bool {
	return n.d != nil && n.d.scene != nil && n.i >= 0 && int(n.i) < len(n.d.scene.elems)
}

// ID returns the element's id attribute, or "" if invalid.
func (n Node) ID() string {
	if !n.Valid() {
		return ""
	}
	return n.d.scene.elems[n.i].id
}

// Tag returns the element's XML tag name, or "" if invalid.
func (n Node) Tag() string {
	if !n.Valid() {
		return ""
	}
	return n.d.scene.elems[n.i].tag
}

// LocalBounds returns the element's static fill bounding box in its own local
// user space (for groups, the union of its children's fill boxes).
func (n Node) LocalBounds() (Rect, bool) {
	if !n.Valid() {
		return Rect{}, false
	}
	r, ok := n.d.scene.elemLocalBounds(svganim.ElemID(n.i))
	return Rect(r), ok
}

// animSet returns d's animations, or nil if it has none.
func (d *Document) animSet() *svganim.AnimSet {
	if d == nil || d.scene == nil {
		return nil
	}
	return d.scene.animSet
}

// Animated reports whether d contains any SMIL or CSS animations.
func (d *Document) Animated() bool {
	as := d.animSet()
	return as != nil && as.Animated()
}

// Timeline returns the document's summarized animation timeline.
func (d *Document) Timeline() Timeline {
	as := d.animSet()
	if as == nil {
		return Timeline{}
	}
	return Timeline(as.Timeline())
}

// Diagnostic records a non-fatal warning emitted for an unsupported or
// malformed CSS or SMIL construct encountered while parsing a Document.
type Diagnostic struct {
	// NodeID is the ID of the element associated with the diagnostic, or empty
	// when the diagnostic applies to the stylesheet or document as a whole.
	NodeID string
	// Message describes the unsupported or malformed construct.
	Message string
}

// Diagnostics returns non-fatal warnings emitted while parsing CSS stylesheets
// or SMIL animations in d as a fresh slice.
func (d *Document) Diagnostics() []Diagnostic {
	if d == nil || d.scene == nil || len(d.scene.diags) == 0 {
		return nil
	}
	sc := d.scene
	out := make([]Diagnostic, len(sc.diags))
	for i, dg := range sc.diags {
		var id string
		if dg.Elem >= 0 && int(dg.Elem) < len(sc.elems) {
			id = sc.elems[dg.Elem].id
		}
		out[i] = Diagnostic{NodeID: id, Message: dg.Message}
	}
	return out
}

// UsesCurrentColor reports whether d references the SVG currentColor keyword.
func (d *Document) UsesCurrentColor() bool {
	return d != nil && d.usesCurrentColor
}

// Node returns a handle to the first element in document order with the given id.
func (d *Document) Node(id string) (Node, bool) {
	if d == nil || d.scene == nil || id == "" {
		return Node{}, false
	}
	ids := d.scene.byID[id]
	if len(ids) == 0 {
		return Node{}, false
	}
	return Node{d: d, i: int32(ids[0])}, true
}

// NodeIDs returns the unique element IDs in document order as a fresh slice.
func (d *Document) NodeIDs() []string {
	if d == nil || d.scene == nil || len(d.scene.idOrder) == 0 {
		return nil
	}
	return slices.Clone(d.scene.idOrder)
}

// Nodes returns an iterator over the document's named elements, in the order
// of NodeIDs, without allocating.
func (d *Document) Nodes() iter.Seq[Node] {
	return func(yield func(Node) bool) {
		if d == nil || d.scene == nil {
			return
		}
		for _, id := range d.scene.idOrder {
			if n, ok := d.Node(id); ok && !yield(n) {
				return
			}
		}
	}
}

// Bounds returns the bounding box of the element with id in document user space
// evaluated at opts, as Draw would draw it. It returns (Rect{}, false) if
// id is not rendered or if evaluation exceeds the nesting or expansion limit.
func (d *Document) Bounds(id string, opts *DrawOptions) (Rect, bool) {
	if d == nil || d.scene == nil || id == "" || len(d.scene.byID[id]) == 0 {
		return Rect{}, false
	}
	eo := makeEvalOptions(opts)
	fr := framePool.Get().(*frame)
	defer func() {
		fr.reset()
		framePool.Put(fr)
	}()
	if err := d.scene.evaluate(fr, &eo); err != nil {
		return Rect{}, false
	}

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	found := false

	for i := range fr.items {
		it := &fr.items[i]
		if it.kind != itemShape || it.isMarker {
			continue
		}
		ancs := fr.ancPool[it.ancStart : it.ancStart+it.ancLen]
		matched := false
		for _, aeid := range ancs {
			if d.scene.elems[aeid].id == id {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		x0, y0, x1, y1, ok := pathBoundsTransformed(it.path, it.world)
		if ok {
			minX = min(minX, x0)
			minY = min(minY, y0)
			maxX = max(maxX, x1)
			maxY = max(maxY, y1)
			found = true
		}
	}
	if !found {
		return Rect{}, false
	}
	return Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
}

// NextChange returns the next timestamp strictly greater than t where a discrete,
// delayed, or stepped animation changes state. Returns (0, false) for continuous
// or settled timelines.
func (d *Document) NextChange(t time.Duration) (time.Duration, bool) {
	as := d.animSet()
	if as == nil {
		return 0, false
	}
	nextSec, ok := as.NextChange(t.Seconds())
	if !ok || math.IsNaN(nextSec) || math.IsInf(nextSec, 0) {
		return 0, false
	}
	ns := math.Ceil(nextSec * float64(time.Second))
	if ns >= float64(math.MaxInt64) {
		if t >= time.Duration(math.MaxInt64) {
			return 0, false
		}
		return time.Duration(math.MaxInt64), true
	}
	dur := time.Duration(ns)
	if dur <= t {
		if t >= time.Duration(math.MaxInt64) {
			return 0, false
		}
		dur = t + 1
	}
	return dur, true
}
