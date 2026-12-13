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

// A Motion splits a document's picture into layers that move, turn, scale
// and fade as wholes, for a compositor to move without drawing the
// document again: an element whose transform or opacity is animated
// becomes a group layer, and the picture around such elements becomes
// content layers, each drawn once.
//
// The layers are in paint order, each after the group it is in. A content
// layer draws what of its group, or of the document, lies between the
// groups in it, so groups and content interleave as the document paints
// them.
type Motion struct {
	d        *Document
	from     time.Duration
	movers   []bool
	runAfter []int            // by group: the run of its owner's content that follows it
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
}

// MotionState is how a group layer stands at a moment: Transform maps its
// element's user space into its parent's, the parent group's user space
// or the document's, and Opacity is its own.
type MotionState struct {
	Transform Matrix
	Opacity   float64
}

// ErrNotMovable is wrapped by the error Motion returns for a document whose
// animations cannot all be carried by layers that only move, turn, scale
// and fade.
var ErrNotMovable = errors.New("svgx: animation not movable as layers")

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
// on: every animation still running then must move, turn, scale or fade an
// element as a whole, and the elements overrides move or fade become group
// layers as well. The error wraps ErrNotMovable when an animation changes
// anything else, such as a fill, a path or a dash, or moves an element in a
// way its layer cannot carry: through a <use>, or within an ancestor that
// is clipped, masked or translucent.
func (d *Document) Motion(from time.Duration, overrides Overrides) (*Motion, error) {
	if d == nil || d.scene == nil {
		return nil, fmt.Errorf("%w: no scene", ErrNotMovable)
	}
	sc := d.scene
	t := from.Seconds()
	m := &Motion{d: d, from: from, movers: make([]bool, len(sc.elems)), runAfter: make([]int, len(sc.elems))}
	for i := range sc.elems {
		eid := svganim.ElemID(i)
		e := &sc.elems[i]
		mask := sc.animSet.AnimatedProps(eid)
		var other svganim.PropMask
		for w := range mask {
			other[w] = mask[w] &^ motionProps[w]
		}
		if other.Any() && !sc.animSet.Settled(eid, other, t) {
			return nil, fmt.Errorf("%w: <%s id=%q> animates more than its transform and opacity", ErrNotMovable, e.tag, e.id)
		}
		moves := mask.Any() && !sc.animSet.Settled(eid, motionProps, t)
		if o, ok := overrides[e.id]; ok && e.id != "" && o.mask&ovMotion != 0 {
			moves = true
		}
		if !moves {
			continue
		}
		if e.kind != kindRendered || !sc.rendersUnderRoot(eid) {
			return nil, fmt.Errorf("%w: <%s id=%q> moves outside the rendered tree", ErrNotMovable, e.tag, e.id)
		}
		m.movers[i] = true
	}
	if err := m.checkUses(); err != nil {
		return nil, err
	}
	for i, moves := range m.movers {
		if moves {
			if err := m.checkAncestors(svganim.ElemID(i)); err != nil {
				return nil, err
			}
		}
	}
	m.collect(-1, sc.roots)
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

// checkUses refuses a <use> whose target holds a group: every instance
// would have to move with it.
func (m *Motion) checkUses() error {
	sc := m.d.scene
	for i := range sc.elems {
		g := sc.elems[i].getGeom()
		if g.kind != geomUse || g.bad || len(g.href) < 2 || g.href[0] != '#' {
			continue
		}
		for _, target := range sc.byID[g.href[1:]] {
			if m.holdsMover(target, 0) {
				return fmt.Errorf("%w: <use> of %q, which moves", ErrNotMovable, g.href[1:])
			}
		}
	}
	return nil
}

func (m *Motion) holdsMover(eid svganim.ElemID, depth int) bool {
	if depth > m.d.limits.depth {
		return true
	}
	if m.movers[eid] {
		return true
	}
	for _, c := range m.d.scene.elems[eid].children {
		if m.holdsMover(c, depth+1) {
			return true
		}
	}
	return false
}

// checkAncestors refuses a group within an ancestor, up to the group
// enclosing it, that is clipped or masked, or short of it translucent:
// what the ancestor does to it would not move with it. (The enclosing
// group's opacity is its layer's, which the layers in it take.)
func (m *Motion) checkAncestors(eid svganim.ElemID) error {
	sc := m.d.scene
	for a := sc.elems[eid].parent; a >= 0; a = sc.elems[a].parent {
		e := &sc.elems[a]
		sp := e.spec
		if sp == nil {
			if m.movers[a] {
				break
			}
			continue
		}
		if sp.bits&(pbClipPath|pbClipPathInherit|pbMask|pbMaskInherit) != 0 {
			return fmt.Errorf("%w: <%s id=%q> clips or masks a group that moves", ErrNotMovable, e.tag, e.id)
		}
		if m.movers[a] {
			break
		}
		if sp.bits&pbOpacity != 0 && sp.opacity < 1 {
			return fmt.Errorf("%w: <%s id=%q> is translucent around a group that moves", ErrNotMovable, e.tag, e.id)
		}
	}
	return nil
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
				m.collect(id, e.children)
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
	for i := range out {
		out[i].Opacity = 1
	}
	eo := makeEvalOptions(opts)
	eo.animate = true
	probe := motionProbe{movers: m.movers, at: make(map[svganim.ElemID]MotionState, len(m.layers))}
	eo.probe = &probe
	fr := framePool.Get().(*frame)
	err := m.d.scene.evaluate(fr, &eo)
	fr.reset()
	framePool.Put(fr)
	if err != nil {
		return out, wrapErr(err)
	}
	for i, l := range m.layers {
		if l.Group.Valid() {
			if s, ok := probe.at[svganim.ElemID(l.Group.i)]; ok {
				out[i] = s
			} else {
				out[i].Opacity = 0 // not drawn at this time
			}
		}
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
	p.evalOpts.layer = m.selectLayer(i)
	fr := framePool.Get().(*frame)
	err := m.d.scene.evaluate(fr, &p.evalOpts)
	if err == nil {
		renderFrame(p, fr, 1, mat.toRasterx(), nil)
	}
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
	eo.layer = m.selectLayer(i)
	fr := framePool.Get().(*frame)
	defer func() {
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

func (m *Motion) selectLayer(i int) *layerSelect {
	owner := m.owner[i]
	ls := &layerSelect{movers: m.movers, runAfter: m.runAfter, owner: owner, run: m.layers[i].Run}
	if owner >= 0 {
		ls.onPath = make(map[svganim.ElemID]bool)
		for a := owner; a >= 0; a = m.d.scene.elems[a].parent {
			ls.onPath[a] = true
		}
	} else {
		ls.inside = 1
	}
	return ls
}

// layerSelect has an evaluation emit only what one content layer draws:
// what of its owner's subtree lies in its run, with the owner's own
// transform and opacity left to the layer.
type layerSelect struct {
	movers   []bool
	runAfter []int // by group: the run of its owner's content that follows it
	owner    svganim.ElemID
	run      int
	onPath   map[svganim.ElemID]bool // the owner and its ancestors

	inside int // how deep in the owner's subtree the evaluation is
	cur    int // groups passed in the owner's subtree
	sink   []drawItem
}

// motionProbe has an evaluation record each group's transform, relative
// to the group enclosing it, and opacity.
type motionProbe struct {
	movers []bool
	at     map[svganim.ElemID]MotionState
}

// enter decides, for element eid about to be evaluated, whether it is
// skipped, and where its items go; leave undoes what enter did.
func (ls *layerSelect) enter(ev *evaluator, eid svganim.ElemID) (skip, isOwner bool, restore func()) {
	if ev.inClip || ev.inMarker {
		return false, false, nil
	}
	if ls.inside == 0 {
		switch {
		case eid == ls.owner:
			isOwner = true
		case ls.onPath[eid]:
		default:
			return true, false, nil
		}
	} else if ls.movers[eid] {
		ls.cur = ls.runAfter[eid]
		return true, false, nil
	}
	saved := ev.destItems
	if isOwner {
		ls.inside++
	} else if ls.inside > 0 {
		ls.inside++
	}
	if ls.inside == 0 || ls.cur != ls.run {
		ev.destItems = &ls.sink
	} else {
		ev.destItems = &ev.fr.items
	}
	return false, isOwner, func() {
		ev.destItems = saved
		if ls.inside > 0 {
			ls.inside--
		}
	}
}

func (s MotionState) String() string {
	return fmt.Sprintf("%v opacity %g", s.Transform, s.Opacity)
}

func matrixFromRasterx(m rasterx.Matrix2D) Matrix {
	return NewMatrix(m.A, m.C, m.B, m.D, m.E, m.F)
}
