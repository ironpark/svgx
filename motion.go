// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"errors"
	"fmt"
	"image/draw"
	"math"
	"time"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// A Motion splits a document's picture into layers for a compositor to
// show and move without the document being drawn again: an element whose
// transform or opacity is animated becomes a group layer, which moves,
// turns, scales and fades as a whole, and the picture around such
// elements becomes content layers, each drawn once. What changes in other
// ways, a fill, a path or a dash, becomes a content layer of frames, drawn
// at each moment of its loop for the compositor to show in turn.
//
// The layers are in paint order, each after the group it is in. A content
// layer draws what of its group, or of the document, lies between the
// groups in it, so groups and content interleave as the document paints
// them.
type Motion struct {
	d        *Document
	from     time.Duration
	movers   []bool           // by element: it is a group layer
	flips    []bool           // by element: its group holds a content layer of frames
	runAfter []int            // by group: the run of its owner's content that follows it
	layerOf  []int32          // by element: the index of its group layer, or -1
	owner    []svganim.ElemID // per layer: the group it is, or the group or document (-1) its content is of
	layers   []MotionLayer
}

// MotionLayer is a layer of a Motion.
type MotionLayer struct {
	// Group is the element a group layer moves, and is invalid for a
	// content layer.
	Group Node
	// Parent is the index of the group layer this one is in, or -1 for the
	// document.
	Parent int
	// Run, for a content layer, counts the group layers in its parent
	// before it.
	Run int
	// Frames is set for a content layer that changes with time, which is
	// drawn at each moment it is to be shown.
	Frames bool
}

// MotionState is how a group layer stands at a moment: Transform maps its
// element's user space into its parent's, the parent group's user space
// or the document's, and Opacity is its own.
type MotionState struct {
	Transform Matrix
	Opacity   float64
}

// motionProps are the properties a group layer carries.
var motionProps = func() (m svganim.PropMask) {
	m.Set(svganim.PropTransform)
	m.Set(svganim.PropTransformOrigin)
	m.Set(svganim.PropTransformBox)
	m.Set(svganim.PropOpacity)
	return m
}()

const ovMotion = ovTranslate | ovRotate | ovScale | ovSkew | ovPivot | ovMatrix | ovOpacity

// Motion returns d's picture split into layers, for document times from
// on. An element whose transform or opacity is animated after from, or
// moved or faded by overrides, is a group layer. An element animated in
// any other way is a group layer holding a content layer of frames, and
// so is what a group cannot be carried out of: a <use> of something
// animated, and a clipped, masked or translucent ancestor of a group. An
// animation of what the document's tree does not draw itself, a gradient
// or a clip path, makes the whole picture one content layer of frames.
func (d *Document) Motion(from time.Duration, overrides Overrides) (*Motion, error) {
	if d == nil || d.scene == nil {
		return nil, errors.New("svgx: Motion of an empty document")
	}
	sc := d.scene
	t := from.Seconds()
	n := len(sc.elems)
	m := &Motion{d: d, from: from, movers: make([]bool, n), flips: make([]bool, n), runAfter: make([]int, n)}
	changing := make([]bool, n)
	whole, layered := false, false
	for i := range sc.elems {
		eid := svganim.ElemID(i)
		e := &sc.elems[i]
		mask := sc.animSet.AnimatedProps(eid)
		changing[i] = mask.Any() && !sc.animSet.Settled(eid, mask, t)
		var other svganim.PropMask
		for w := range mask {
			other[w] = mask[w] &^ motionProps[w]
		}
		flips := other.Any() && !sc.animSet.Settled(eid, other, t)
		moves := mask.Any() && !sc.animSet.Settled(eid, motionProps, t)
		if o, ok := overrides[e.id]; ok && e.id != "" && o.mask&ovMotion != 0 {
			moves = true
		}
		if (flips || moves) && !sc.rendersUnderRoot(eid) {
			whole = true
		}
		m.flips[i], m.movers[i] = flips, moves
		layered = layered || flips || moves
	}
	if layered && !whole {
		// Layers cannot be blended with those below them.
		for i := range sc.elems {
			if sp := sc.elems[i].spec; sp != nil && sp.bits&pbBlend != 0 && sp.extra.blend != rasterx.BlendNormal && sc.rendersUnderRoot(svganim.ElemID(i)) {
				whole = true
			}
		}
	}
	if whole {
		clear(m.movers)
		clear(m.flips)
		m.layers = []MotionLayer{{Parent: -1, Frames: true}}
		m.owner = []svganim.ElemID{-1}
		return m, nil
	}
	m.flipUses(changing)
	m.flipWhatHoldsGroups()
	m.collect(-1, sc.roots)
	m.layerOf = make([]int32, n)
	for i := range m.layerOf {
		m.layerOf[i] = -1
	}
	for i, l := range m.layers {
		if l.Group.Valid() {
			m.layerOf[l.Group.i] = int32(i)
		}
	}
	return m, nil
}

// rendersUnderRoot reports whether eid is drawn through the document's own
// tree, not only through a <use>, a clip path, a mask or a marker.
func (sc *scene) rendersUnderRoot(eid svganim.ElemID) bool {
	for a := eid; a >= 0; a = sc.elems[a].parent {
		if sc.elems[a].kind != kindRendered {
			return false
		}
	}
	return true
}

// flipUses makes frames of a <use> whose target changes: it draws the
// target anew, where its groups would not move it.
func (m *Motion) flipUses(changing []bool) {
	sc := m.d.scene
	for i := range sc.elems {
		g := sc.elems[i].getGeom()
		if g.kind != geomUse || g.bad || len(g.href) < 2 || g.href[0] != '#' || !sc.rendersUnderRoot(svganim.ElemID(i)) {
			continue
		}
		for _, target := range sc.byID[g.href[1:]] {
			if m.holds(changing, target, 0) {
				m.flips[i] = true
			}
		}
	}
}

func (m *Motion) holds(set []bool, eid svganim.ElemID, depth int) bool {
	if depth > m.d.limits.depth || set[eid] {
		return true
	}
	for _, c := range m.d.scene.elems[eid].children {
		if m.holds(set, c, depth+1) {
			return true
		}
	}
	return false
}

// flipWhatHoldsGroups makes frames of an ancestor of a layer, up to the
// group enclosing it, that clips or masks it, or short of that group is
// translucent around it: what the ancestor does would not move with the
// layer. (The enclosing group's opacity is its layer's, which the layers
// in it take.) A layer within frames is drawn in them, and is no layer of
// its own.
func (m *Motion) flipWhatHoldsGroups() {
	sc := m.d.scene
	for changed := true; changed; {
		changed = false
		for i := range sc.elems {
			if !m.movers[i] && !m.flips[i] {
				continue
			}
			for a := sc.elems[i].parent; a >= 0; a = sc.elems[a].parent {
				sp := sc.elems[a].spec
				clips := sp != nil && sp.bits&(pbClipPath|pbClipPathInherit|pbMask|pbMaskInherit|pbFilter|pbBlend|pbIsolate) != 0 ||
					sc.elems[a].tag == "svg" && sc.elems[a].parent >= 0 && !sc.elems[a].overflows()
				translucent := sp != nil && sp.bits&pbOpacity != 0 && sp.opacity < 1 && !m.movers[a]
				if (clips || translucent) && !m.flips[a] {
					m.flips[a] = true
					changed = true
				}
				if m.movers[a] || m.flips[a] {
					break
				}
			}
		}
	}
	for i := range sc.elems {
		for a := sc.elems[i].parent; a >= 0; a = sc.elems[a].parent {
			if m.flips[a] {
				m.movers[i], m.flips[i] = false, false
				break
			}
		}
	}
	for i, f := range m.flips {
		if f {
			m.movers[i] = true
		}
	}
}

// collect appends the layers of owner, a group or the document (-1), whose
// children are kids: content runs between the groups in them, each group
// followed by its own.
func (m *Motion) collect(owner svganim.ElemID, kids []svganim.ElemID) {
	parent := len(m.layers) - 1
	if owner < 0 {
		parent = -1
	}
	run := 0
	m.addContent(owner, parent, run)
	var walk func(ids []svganim.ElemID)
	walk = func(ids []svganim.ElemID) {
		for _, id := range ids {
			e := &m.d.scene.elems[id]
			if e.kind != kindRendered {
				continue
			}
			if m.movers[id] {
				m.layers = append(m.layers, MotionLayer{Group: Node{d: m.d, i: int32(id)}, Parent: parent})
				m.owner = append(m.owner, id)
				if m.flips[id] {
					m.layers = append(m.layers, MotionLayer{Parent: len(m.layers) - 1, Frames: true})
					m.owner = append(m.owner, id)
				} else {
					m.collect(id, e.children)
				}
				run++
				m.runAfter[id] = run
				m.addContent(owner, parent, run)
				continue
			}
			walk(e.children)
		}
	}
	walk(kids)
}

// Timeline returns the timeline of what changes layer i: a group's own
// animations, everything animated in a content layer of frames, and
// nothing for one drawn once.
func (m *Motion) Timeline(i int) Timeline {
	if i < 0 || i >= len(m.layers) {
		return Timeline{}
	}
	l, owner, sc := m.layers[i], m.owner[i], m.d.scene
	switch {
	case l.Group.Valid():
		return Timeline(sc.animSet.TimelineOf(func(e svganim.ElemID) bool { return e == owner }))
	case !l.Frames:
		return Timeline{}
	case owner < 0 || sc.elems[owner].getGeom().kind == geomUse:
		return Timeline(sc.animSet.Timeline())
	}
	return Timeline(sc.animSet.TimelineOf(func(e svganim.ElemID) bool {
		for a := e; a >= 0; a = sc.elems[a].parent {
			if a == owner {
				return true
			}
		}
		return false
	}))
}

func (m *Motion) addContent(owner svganim.ElemID, parent, run int) {
	m.layers = append(m.layers, MotionLayer{Parent: parent, Run: run})
	m.owner = append(m.owner, owner)
}

// From returns the first document time the Motion holds for.
func (m *Motion) From() time.Duration { return m.from }

// Layers returns the Motion's layers, in paint order. The caller must not
// change them.
func (m *Motion) Layers() []MotionLayer { return m.layers }

// At reports how each group layer stands at opts.Time, into out, which it
// returns grown to len(Layers()); a content layer's entry is the identity
// at full opacity. opts.Static is ignored.
func (m *Motion) At(out []MotionState, opts *DrawOptions) ([]MotionState, error) {
	out = append(out[:0], make([]MotionState, len(m.layers))...)
	for i, l := range m.layers {
		if !l.Group.Valid() {
			out[i].Opacity = 1
		}
		// A group keeps opacity 0, as not drawn at this time, unless the
		// evaluation reaches it and records how it stands.
	}
	eo := makeEvalOptions(opts)
	eo.animate = true
	fr := framePool.Get().(*frame)
	fr.probe = motionProbe{movers: m.movers, layerOf: m.layerOf, out: out}
	eo.probe = &fr.probe
	err := m.d.scene.evaluate(fr, &eo)
	fr.probe = motionProbe{}
	fr.reset()
	framePool.Put(fr)
	if err != nil {
		for i := range out {
			out[i] = MotionState{Opacity: 1}
		}
		return out, wrapErr(err)
	}
	return out, nil
}

// Draw draws content layer i over dst, as Document.Draw draws the
// document, with m mapping the user space of the layer's group, or of the
// document, to dst's pixels. It draws nothing for a group layer.
func (m *Motion) Draw(dst draw.Image, i int, mat Matrix, opts *DrawOptions) error {
	if i < 0 || i >= len(m.layers) || m.layers[i].Group.Valid() {
		return nil
	}
	rgba, copied := rgbaTarget(dst)
	if rgba == nil {
		return nil
	}
	b := rgba.Bounds()
	p := painterPool.Get().(*painter)
	p.scanner.Dest, p.scanner.Targ = rgba, b
	p.dasher.SetBounds(b.Dx(), b.Dy())
	p.evalOpts = makeEvalOptions(opts)
	p.evalOpts.animate = true
	fr := framePool.Get().(*frame)
	p.evalOpts.layer = m.selectLayer(fr, i)
	err := m.d.scene.evaluate(fr, &p.evalOpts)
	if err == nil {
		renderFrame(p, fr, 1, mat.toRasterx(), nil)
	}
	fr.releaseLayer()
	fr.reset()
	framePool.Put(fr)
	p.release()
	painterPool.Put(p)
	if err != nil {
		return wrapErr(err)
	}
	if copied {
		draw.Draw(dst, b, rgba, b.Min, draw.Src)
	}
	return nil
}

// Bounds returns the box content layer i paints, in the user space of its
// group or of the document, and false when it paints nothing. Strokes are
// counted by their centre lines, as Document.Bounds counts them.
func (m *Motion) Bounds(i int, opts *DrawOptions) (Rect, bool) {
	if i < 0 || i >= len(m.layers) || m.layers[i].Group.Valid() {
		return Rect{}, false
	}
	eo := makeEvalOptions(opts)
	eo.animate = true
	fr := framePool.Get().(*frame)
	eo.layer = m.selectLayer(fr, i)
	defer func() {
		fr.releaseLayer()
		fr.reset()
		framePool.Put(fr)
	}()
	if err := m.d.scene.evaluate(fr, &eo); err != nil {
		return Rect{}, false
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	found := false
	for k := range fr.items {
		it := &fr.items[k]
		if it.kind == itemGroupBegin && fr.groups[it.scope].filter != nil && !fr.groups[it.scope].filter.empty {
			f := fr.groups[it.scope].filter
			b := f.visualBox()
			for _, c := range [4][2]float64{{b.X, b.Y}, {b.X + b.W, b.Y}, {b.X, b.Y + b.H}, {b.X + b.W, b.Y + b.H}} {
				x, y := f.world.Transform(c[0], c[1])
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
			found = true
			continue
		}
		if it.kind != itemShape {
			continue
		}
		x0, y0, x1, y1, ok := pathBoundsTransformed(it.path, it.world)
		if ok {
			minX, minY = min(minX, x0), min(minY, y0)
			maxX, maxY = max(maxX, x1), max(maxY, y1)
			found = true
		}
	}
	if !found {
		return Rect{}, false
	}
	return Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
}

// selectLayer readies fr's layerSelect to draw content layer i, keeping
// the sink it has grown before; releaseLayer lets it go.
func (m *Motion) selectLayer(fr *frame, i int) *layerSelect {
	owner := m.owner[i]
	ls := &fr.layer
	*ls = layerSelect{movers: m.movers, runAfter: m.runAfter, owner: owner, run: m.layers[i].Run, sink: ls.sink[:0]}
	if owner < 0 {
		ls.inside = 1
	}
	return ls
}

// releaseLayer clears fr's layerSelect of what it drew, keeping the
// storage of its sink.
func (fr *frame) releaseLayer() {
	clear(fr.layer.sink)
	fr.layer = layerSelect{sink: fr.layer.sink[:0]}
}

// layerSelect has an evaluation emit only what one content layer draws:
// what of its owner's subtree lies in its run, with the owner's own
// transform and opacity left to the layer.
type layerSelect struct {
	movers   []bool
	runAfter []int // by group: the run of its owner's content that follows it
	owner    svganim.ElemID
	run      int

	inside int        // how deep in the owner's subtree the evaluation is
	cur    int        // groups passed in the owner's subtree
	sink   []drawItem // what the evaluation draws outside the layer
}

// onPath reports whether eid is an ancestor of the owner.
func (ls *layerSelect) onPath(sc *scene, eid svganim.ElemID) bool {
	for a := sc.elems[ls.owner].parent; a >= 0; a = sc.elems[a].parent {
		if a == eid {
			return true
		}
	}
	return false
}

// motionProbe has an evaluation record each group's transform, relative
// to the group enclosing it, and opacity, into out at the group's layer.
type motionProbe struct {
	movers  []bool
	layerOf []int32 // by element: the index of its group layer in out, or -1
	out     []MotionState
}

// enter decides, for element eid about to be evaluated, whether it is
// skipped, and where its items go; when it reports entered, leave, given
// the items' destination before, undoes what enter did.
func (ls *layerSelect) enter(ev *evaluator, eid svganim.ElemID) (skip, isOwner, entered bool, saved *[]drawItem) {
	if ev.inClip || ev.inMarker || len(ev.patStack) > 0 {
		return false, false, false, nil
	}
	if ls.inside == 0 {
		switch {
		case eid == ls.owner:
			isOwner = true
		case ls.onPath(ev.sc, eid):
		default:
			return true, false, false, nil
		}
	} else if ls.movers[eid] {
		ls.cur = ls.runAfter[eid]
		return true, false, false, nil
	}
	saved = ev.destItems
	if isOwner || ls.inside > 0 {
		ls.inside++
	}
	if ls.inside == 0 || ls.cur != ls.run {
		ev.destItems = &ls.sink
	} else {
		ev.destItems = &ev.fr.items
	}
	return false, isOwner, true, saved
}

func (ls *layerSelect) leave(ev *evaluator, saved *[]drawItem) {
	ev.destItems = saved
	if ls.inside > 0 {
		ls.inside--
	}
}

func (s MotionState) String() string {
	return fmt.Sprintf("%v opacity %g", s.Transform, s.Opacity)
}

func matrixFromRasterx(m rasterx.Matrix2D) Matrix {
	return NewMatrix(m.A, m.C, m.B, m.D, m.E, m.F)
}
