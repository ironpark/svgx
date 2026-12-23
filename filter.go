// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"image/color"
	"math"
	"strings"

	"github.com/ironpark/svgx/internal/fx"
	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

// An element with a filter is drawn as a group, apart, and what the filter
// makes of that picture is put in its place; see render_filter.go. A filter
// is here a list of primitives, read from a <filter> or standing for one of
// CSS's filter functions.

// filterFunc is one of the functions of a filter property: a reference to a
// <filter>, or one made of the primitives CSS defines it by.
type filterFunc struct {
	id   string // of the <filter>, for a url()
	spec *filterSpec
}

// filterSpec is a filter ready to be applied.
type filterSpec struct {
	css        bool // a CSS function's: it has no region
	units      unitKind
	primUnits  unitKind
	x, y, w, h maskLength
	vw, vh     float64
	prims      []filterPrim
}

// filterPrim is a primitive. Its lengths are in the units of the filter's
// primitiveUnits.
type filterPrim struct {
	op         string // the element's name without its "fe"
	in, in2    string
	result     string
	linear     bool // color-interpolation-filters: linearRGB
	x, y, w, h maskLength
	hasX, hasY bool
	hasW, hasH bool
	a, b       float64 // its two numbers, mostly one for each axis
	mode       rasterx.BlendMode
	operator   string
	k          [4]float64
	matrix     [20]float64
	transfer   [4]func(float64) float64
	inputs     []string // of a merge
	color      color.NRGBA
	current    bool // the color is currentColor
	alpha      float64
	chX, chY   int
	turbulence fx.Turbulence
	noise      *fx.Noise
	kernel     fx.Kernel
	light      fx.Light
	img        *imageData
	aspect     preserveAspectRatio
}

const (
	// maxFilterPrims bounds the primitives of a filter, each of which goes
	// over the whole picture.
	maxFilterPrims = 128
	// maxKernel bounds the cells of a feConvolveMatrix.
	maxKernel = 1024
	// maxOctaves bounds a feTurbulence's, beyond which none shows.
	maxOctaves = 10
)

// compileFilters reads the document's filters, and gives each element that
// names one its filter.
func (sc *scene) compileFilters() {
	for i := range sc.elems {
		if e := &sc.elems[i]; e.tag == "filter" && e.id != "" {
			if sc.filters == nil {
				sc.filters = make(map[string]*filterSpec, 4)
			}
			if _, ok := sc.filters[e.id]; !ok {
				sc.filters[e.id] = sc.parseFilter(svganim.ElemID(i))
			}
		}
	}
	for i := range sc.elems {
		sc.linkFilters(sc.elems[i].spec)
	}
}

// linkFilters resolves the references of sp's filter. One to a filter there
// is none of is as if it were not there.
func (sc *scene) linkFilters(sp *stylePatch) {
	if sp == nil || sp.bits&pbFilter == 0 {
		return
	}
	fs := make([]filterFunc, 0, len(sp.extra.filter))
	for _, f := range sp.extra.filter {
		if f.id != "" {
			f.spec = sc.filters[f.id]
		}
		if f.spec != nil {
			fs = append(fs, f)
		}
	}
	sp.extra.filter = fs
	if len(fs) == 0 {
		sp.bits &^= pbFilter
	}
}

// property is the value eid itself has for a property that is no part of a
// stylePatch.
func (sc *scene) property(eid svganim.ElemID, name string) (string, bool) {
	val, found := "", false
	set := func(v string) {
		if svganim.ContainsVar(v) {
			r, ok := sc.stylesheet.ResolveVar(eid, v)
			if !ok {
				return
			}
			v = r
		}
		val, found = strings.TrimSpace(v), true
	}
	style := ""
	for _, a := range sc.elems[eid].attrs {
		if a.Name.Local == name {
			set(a.Value)
		} else if a.Name.Local == "style" {
			style = a.Value
		}
	}
	if sc.stylesheet != nil {
		for _, d := range sc.stylesheet.DeclsFor(sc, eid) {
			if strings.EqualFold(d.Name, name) {
				set(d.Value)
			}
		}
	}
	if style != "" {
		for _, d := range parseInlineDecls(style) {
			if strings.EqualFold(strings.TrimSpace(d.Name), name) {
				set(d.Value)
			}
		}
	}
	return val, found
}

// inherited is property's value on eid or on the closest ancestor with one.
func (sc *scene) inherited(eid svganim.ElemID, name string) string {
	for a := eid; a >= 0; a = sc.elems[a].parent {
		if v, ok := sc.property(a, name); ok && !strings.EqualFold(v, "inherit") {
			return v
		}
	}
	return ""
}

func parseUnits(v string, def unitKind) unitKind {
	switch strings.TrimSpace(v) {
	case "userSpaceOnUse":
		return unitsUserSpaceOnUse
	case "objectBoundingBox":
		return unitsObjectBoundingBox
	}
	return def
}

func (sc *scene) parseFilter(eid svganim.ElemID) *filterSpec {
	// A filter may take its primitives, and what it does not say itself,
	// from another.
	var chain []svganim.ElemID
	for at := eid; len(chain) < 8; {
		chain = append(chain, at)
		href := elemHref(&sc.elems[at])
		if !strings.HasPrefix(href, "#") {
			break
		}
		next := svganim.ElemID(-1)
		for _, c := range sc.byID[href[1:]] {
			if sc.elems[c].tag == "filter" {
				next = c
				break
			}
		}
		if next < 0 {
			break
		}
		at = next
	}
	f := &filterSpec{
		units: unitsObjectBoundingBox, primUnits: unitsUserSpaceOnUse,
		x: maskLength{val: -10, isPct: true}, y: maskLength{val: -10, isPct: true},
		w: maskLength{val: 120, isPct: true}, h: maskLength{val: 120, isPct: true},
		vw: sc.lens[eid].vw, vh: sc.lens[eid].vh,
	}
	for i := len(chain) - 1; i >= 0; i-- {
		e := &sc.elems[chain[i]]
		for _, a := range e.attrs {
			switch a.Name.Local {
			case "filterUnits":
				f.units = parseUnits(a.Value, f.units)
			case "primitiveUnits":
				f.primUnits = parseUnits(a.Value, f.primUnits)
			}
		}
		setBox(sc.elems[chain[i]].attrsBox(), &f.x, &f.y, &f.w, &f.h)
		var prims []filterPrim
		for _, cid := range e.children {
			if op, ok := strings.CutPrefix(sc.elems[cid].tag, "fe"); ok && len(prims) < maxFilterPrims {
				prims = append(prims, sc.parsePrim(cid, op))
			}
		}
		if len(prims) > 0 {
			f.prims = prims
		}
	}
	return f
}

// attrsBox are the x, y, width and height of e, as far as it has them.
func (e *element) attrsBox() (box [4]*maskLength) {
	for _, a := range e.attrs {
		for i, n := range [4]string{"x", "y", "width", "height"} {
			if a.Name.Local == n {
				if l, ok := parseMaskLength(a.Value); ok {
					box[i] = &l
				}
			}
		}
	}
	return box
}

func setBox(box [4]*maskLength, to ...*maskLength) {
	for i, l := range box {
		if l != nil {
			*to[i] = *l
		}
	}
}

func (sc *scene) parsePrim(eid svganim.ElemID, op string) filterPrim {
	e := &sc.elems[eid]
	attr := func(name string) string {
		for _, a := range e.attrs {
			if a.Name.Local == name {
				return strings.TrimSpace(a.Value)
			}
		}
		return ""
	}
	nums := func(name string) []float64 {
		var pp pathParser
		if pp.readPoints(attr(name)) != nil {
			return nil
		}
		return pp.points
	}
	num := func(name string, def float64) float64 {
		if n := nums(name); len(n) > 0 && isFinite(n[0]) {
			return n[0]
		}
		return def
	}
	pair := func(name string, def float64) (a, b float64) {
		n := nums(name)
		switch len(n) {
		case 0:
			return def, def
		case 1:
			return n[0], n[0]
		}
		return n[0], n[1]
	}
	p := filterPrim{
		op: op, in: attr("in"), in2: attr("in2"), result: attr("result"), alpha: 1,
		linear: !strings.EqualFold(sc.inherited(eid, "color-interpolation-filters"), "sRGB"),
	}
	box := e.attrsBox()
	p.hasX, p.hasY, p.hasW, p.hasH = box[0] != nil, box[1] != nil, box[2] != nil, box[3] != nil
	setBox(box, &p.x, &p.y, &p.w, &p.h)
	readColor := func(name string, def color.NRGBA) {
		p.color = def
		v, _ := sc.property(eid, name)
		if strings.EqualFold(v, "currentcolor") {
			p.current = true
		} else if c, err := parseColorFlexible(v); err == nil && c != nil {
			p.color = toNRGBA(c)
		}
	}
	readFlood := func() {
		readColor("flood-color", color.NRGBA{A: 0xff})
		if v, ok := sc.property(eid, "flood-opacity"); ok {
			if a, err := parseOpacityVal(v); err == nil {
				p.alpha = max(0, min(a, 1))
			}
		}
	}
	switch op {
	case "GaussianBlur":
		p.a, p.b = pair("stdDeviation", 0)
	case "Offset":
		p.a, p.b = num("dx", 0), num("dy", 0)
	case "Flood":
		readFlood()
	case "DropShadow":
		readFlood()
		p.k[0], p.k[1] = num("dx", 2), num("dy", 2)
		p.a, p.b = pair("stdDeviation", 2)
	case "Blend":
		p.mode, _ = rasterx.ParseBlendMode(attr("mode"))
	case "ColorMatrix":
		p.matrix = colorMatrix(attr("type"), nums("values"))
	case "Composite":
		p.operator = attr("operator")
		p.k = [4]float64{num("k1", 0), num("k2", 0), num("k3", 0), num("k4", 0)}
	case "Merge":
		for _, cid := range e.children {
			if c := &sc.elems[cid]; c.tag == "feMergeNode" && len(p.inputs) < maxFilterPrims {
				in := ""
				for _, a := range c.attrs {
					if a.Name.Local == "in" {
						in = strings.TrimSpace(a.Value)
					}
				}
				p.inputs = append(p.inputs, in)
			}
		}
	case "ComponentTransfer":
		for _, cid := range e.children {
			c := &sc.elems[cid]
			if i := strings.Index("RGBA", strings.TrimPrefix(c.tag, "feFunc")); i >= 0 && len(c.tag) == len("feFuncR") {
				p.transfer[i] = parseTransfer(c)
			}
		}
	case "Morphology":
		p.operator = attr("operator")
		p.a, p.b = pair("radius", 0)
	case "DisplacementMap":
		p.a = num("scale", 0)
		channel := func(v string) int {
			if i := strings.Index("RGBA", v); i >= 0 && len(v) == 1 {
				return i
			}
			return 3
		}
		p.chX, p.chY = channel(attr("xChannelSelector")), channel(attr("yChannelSelector"))
	case "Turbulence":
		t := &p.turbulence
		t.FreqX, t.FreqY = pair("baseFrequency", 0)
		t.Octaves = int(max(0, min(num("numOctaves", 1), maxOctaves)))
		t.Fractal = attr("type") == "fractalNoise"
		t.Stitch = attr("stitchTiles") == "stitch"
		p.noise = fx.NewNoise(int64(max(-1e9, min(math.Trunc(num("seed", 0)), 1e9))))
	case "ConvolveMatrix":
		p.kernel = parseKernel(attr, nums, num)
	case "DiffuseLighting", "SpecularLighting":
		readColor("lighting-color", whiteNRGBA)
		l := &p.light
		l.Specular = op == "SpecularLighting"
		l.Surface = num("surfaceScale", 1)
		l.K = num("diffuseConstant", 1)
		if l.Specular {
			l.K = num("specularConstant", 1)
		}
		l.Exponent = max(1, min(num("specularExponent", 1), 128))
		for _, cid := range e.children {
			if sc.parseLight(l, &sc.elems[cid]) {
				break
			}
		}
	case "Image":
		p.img = sc.images[eid]
		p.aspect, _ = parsePreserveAspectRatio(attr("preserveAspectRatio"))
	}
	return p
}

func parseKernel(attr func(string) string, nums func(string) []float64, num func(string, float64) float64) (k fx.Kernel) {
	k.W, k.H = 3, 3
	if o := nums("order"); len(o) > 0 {
		k.W, k.H = int(max(0, min(o[0], maxKernel))), int(max(0, min(o[0], maxKernel)))
		if len(o) > 1 {
			k.H = int(max(0, min(o[1], maxKernel)))
		}
	}
	m := nums("kernelMatrix")
	if k.W*k.H == 0 || k.W*k.H > maxKernel || len(m) != k.W*k.H {
		return fx.Kernel{}
	}
	k.K = append([]float64(nil), m...)
	sum := 0.0
	for _, v := range k.K {
		sum += v
	}
	if sum == 0 {
		sum = 1
	}
	k.Divisor = num("divisor", sum)
	if k.Divisor == 0 {
		k.Divisor = sum
	}
	k.Bias = num("bias", 0)
	k.TargetX = int(num("targetX", float64(k.W/2)))
	k.TargetY = int(num("targetY", float64(k.H/2)))
	if k.TargetX < 0 || k.TargetY < 0 || k.TargetX >= k.W || k.TargetY >= k.H {
		return fx.Kernel{}
	}
	if k.Edge = attr("edgeMode"); k.Edge == "" {
		k.Edge = "duplicate"
	}
	k.PreserveAlpha = attr("preserveAlpha") == "true"
	return k
}

// parseLight reads a light source element into l, its places in user units.
func (sc *scene) parseLight(l *fx.Light, e *element) bool {
	v := map[string]float64{"specularExponent": 1}
	cone := false
	for _, a := range e.attrs {
		if f, err := parseFloat(a.Value, 64); err == nil && isFinite(f) {
			v[a.Name.Local] = f
			cone = cone || a.Name.Local == "limitingConeAngle"
		}
	}
	rad := func(name string) float64 { return v[name] * math.Pi / 180 }
	switch e.tag {
	case "feDistantLight":
		l.Distant = true
		sa, ca := sincos(rad("azimuth"))
		se, ce := sincos(rad("elevation"))
		l.Dir = fx.Vec{ca * ce, sa * ce, se}
	case "feSpotLight":
		l.Spot = true
		l.At = fx.Vec{v["pointsAtX"], v["pointsAtY"], v["pointsAtZ"]}
		l.SpotExp = v["specularExponent"]
		if cone {
			l.ConeLimit = true
			_, l.ConeCos = sincos(math.Abs(rad("limitingConeAngle")))
		}
		fallthrough
	case "fePointLight":
		l.Pos = fx.Vec{v["x"], v["y"], v["z"]}
	default:
		return false
	}
	return true
}

// parseTransfer reads a feFuncX, nil for the identity.
func parseTransfer(e *element) func(float64) float64 {
	v := map[string]float64{"slope": 1, "amplitude": 1, "exponent": 1}
	kind := ""
	var table []float64
	for _, a := range e.attrs {
		switch a.Name.Local {
		case "type":
			kind = strings.TrimSpace(a.Value)
		case "tableValues":
			var pp pathParser
			if pp.readPoints(a.Value) == nil {
				table = append(table, pp.points...)
			}
		default:
			if f, err := parseFloat(a.Value, 64); err == nil && isFinite(f) {
				v[a.Name.Local] = f
			}
		}
	}
	n := len(table)
	switch kind {
	case "table":
		if n == 0 {
			return nil
		}
		return func(c float64) float64 {
			at := c * float64(n-1)
			i := min(int(at), n-1)
			j := min(i+1, n-1)
			return table[i] + float64((at-float64(i))*(table[j]-table[i]))
		}
	case "discrete":
		if n == 0 {
			return nil
		}
		return func(c float64) float64 { return table[min(int(c*float64(n)), n-1)] }
	case "linear":
		return linearTransfer(v["slope"], v["intercept"])
	case "gamma":
		amp, exp, off := v["amplitude"], v["exponent"], v["offset"]
		return func(c float64) float64 { return float64(amp*math.Pow(c, exp)) + off }
	}
	return nil
}

func linearTransfer(slope, intercept float64) func(float64) float64 {
	return func(c float64) float64 { return float64(slope*c) + intercept }
}

// colorMatrix is the 4 by 5 matrix of a feColorMatrix.
func colorMatrix(kind string, v []float64) [20]float64 {
	m := [20]float64{0: 1, 6: 1, 12: 1, 18: 1}
	switch kind {
	case "", "matrix":
		if len(v) == 20 {
			copy(m[:], v)
		}
	case "saturate":
		s := 1.0
		if len(v) > 0 {
			s = v[0]
		}
		lumRows(&m, 0.213, 0.715, 0.072, func(own, l float64) float64 { return l + float64((own-l)*s) })
	case "hueRotate":
		deg := 0.0
		if len(v) > 0 {
			deg = v[0]
		}
		sin, cos := sincos(deg * math.Pi / 180)
		c := [9]float64{0.787, -0.715, -0.072, -0.213, 0.285, -0.072, -0.213, -0.715, 0.928}
		s := [9]float64{-0.213, -0.715, 0.928, 0.143, 0.140, -0.283, -0.787, 0.715, 0.072}
		l := [3]float64{0.213, 0.715, 0.072}
		for i := range 9 {
			m[i/3*5+i%3] = l[i%3] + float64(cos*c[i]) + float64(sin*s[i])
		}
	case "luminanceToAlpha":
		m = [20]float64{15: 0.2125, 16: 0.7154, 17: 0.0721}
	}
	return m
}

// lumRows sets the color part of m by f, of 1 or 0 for whether a cell is on
// the diagonal, and its column's part of the luminance.
func lumRows(m *[20]float64, r, g, b float64, f func(own, l float64) float64) {
	for i := range 9 {
		own := 0.0
		if i/3 == i%3 {
			own = 1
		}
		m[i/3*5+i%3] = f(own, [3]float64{r, g, b}[i%3])
	}
}

// parseFilterFuncs reads a filter property: none, which is no functions, or
// a list of references and functions.
func parseFilterFuncs(v string, lc lengthCtx) ([]filterFunc, bool) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(v, "none") {
		return nil, true
	}
	var out []filterFunc
	for v != "" {
		open := strings.IndexByte(v, '(')
		if open < 0 || len(out) >= maxFilterPrims {
			return nil, false
		}
		end, depth := -1, 0
		for i := open; i < len(v) && end < 0; i++ {
			switch v[i] {
			case '(':
				depth++
			case ')':
				if depth--; depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			return nil, false
		}
		name, arg := strings.ToLower(strings.TrimSpace(v[:open])), strings.TrimSpace(v[open+1:end])
		if name == "url" {
			id := urlID("url(" + arg + ")")
			if id == "" {
				return nil, false
			}
			out = append(out, filterFunc{id: id})
		} else {
			p, ok := cssFilterPrim(name, arg, lc)
			if !ok {
				return nil, false
			}
			out = append(out, filterFunc{spec: &filterSpec{css: true, prims: []filterPrim{p}}})
		}
		v = strings.TrimSpace(v[end+1:])
	}
	return out, len(out) > 0
}

// cssFilterPrim is the primitive the CSS filter function name stands for.
func cssFilterPrim(name, arg string, lc lengthCtx) (filterPrim, bool) {
	p := filterPrim{alpha: 1}
	amount := func(limit bool) (float64, bool) {
		if arg == "" {
			return 1, true
		}
		a, err := parseOpacityVal(arg)
		if err != nil || a < 0 {
			return 0, false
		}
		if limit {
			a = min(a, 1)
		}
		return a, true
	}
	transfer := func(f func(float64) float64) {
		p.op = "ComponentTransfer"
		p.transfer = [4]func(float64) float64{f, f, f, nil}
	}
	ok := true
	var a float64
	switch name {
	case "blur":
		p.op = "GaussianBlur"
		if arg != "" {
			r, err := parseLength(arg, lc, axisX)
			if err != nil || !(r >= 0) || !isFinite(r) {
				return p, false
			}
			p.a, p.b = r, r
		}
	case "brightness":
		a, ok = amount(false)
		transfer(linearTransfer(a, 0))
	case "contrast":
		a, ok = amount(false)
		transfer(linearTransfer(a, 0.5-float64(0.5*a)))
	case "invert":
		a, ok = amount(true)
		transfer(linearTransfer(1-2*a, a))
	case "opacity":
		a, ok = amount(true)
		p.op = "ComponentTransfer"
		p.transfer[3] = linearTransfer(a, 0)
	case "saturate":
		a, ok = amount(false)
		p.op, p.matrix = "ColorMatrix", colorMatrix("saturate", []float64{a})
	case "grayscale":
		a, ok = amount(true)
		p.op, p.matrix = "ColorMatrix", colorMatrix("", nil)
		lumRows(&p.matrix, 0.2126, 0.7152, 0.0722, func(own, l float64) float64 { return l + float64((own-l)*(1-a)) })
	case "sepia":
		a, ok = amount(true)
		p.op, p.matrix = "ColorMatrix", colorMatrix("", nil)
		full := [9]float64{0.393, 0.769, 0.189, 0.349, 0.686, 0.168, 0.272, 0.534, 0.131}
		for i, f := range full {
			own := 0.0
			if i/3 == i%3 {
				own = 1
			}
			p.matrix[i/3*5+i%3] = f + float64((own-f)*(1-a))
		}
	case "hue-rotate":
		rad := 0.0
		if arg != "" {
			var err error
			if rad, err = parseAngleRad(arg); err != nil || !isFinite(rad) {
				return p, false
			}
		}
		p.op, p.matrix = "ColorMatrix", colorMatrix("hueRotate", []float64{rad * 180 / math.Pi})
	case "drop-shadow":
		p.op = "DropShadow"
		p.color, p.current = color.NRGBA{A: 0xff}, true
		var lens []float64
		for _, tok := range splitShadow(arg) {
			if l, err := parseLength(tok, lc, axisX); err == nil && isFinite(l) {
				lens = append(lens, l)
			} else if strings.EqualFold(tok, "currentcolor") {
			} else if c, err := parseColorFlexible(tok); err == nil && c != nil {
				p.color, p.current = toNRGBA(c), false
			} else {
				return p, false
			}
		}
		if len(lens) < 2 || len(lens) > 3 {
			return p, false
		}
		p.k[0], p.k[1] = lens[0], lens[1]
		if len(lens) == 3 {
			p.a, p.b = max(0, lens[2]), max(0, lens[2])
		}
	default:
		return p, false
	}
	return p, ok
}

// splitShadow splits a shadow at its spaces, keeping a color function whole.
func splitShadow(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || depth == 0 && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		} else if s[i] == '(' {
			depth++
		} else if s[i] == ')' {
			depth--
		}
	}
	return out
}
