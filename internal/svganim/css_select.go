// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"slices"
	"strconv"
	"strings"
)

type pseudoKind uint8

const (
	pseudoNth   pseudoKind = iota // the element is the a*n+b-th
	pseudoOnly                    // it is alone
	pseudoEmpty                   // it has nothing in it
	pseudoLink                    // it is a link
	pseudoIs                      // it matches one of sels
	pseudoNot                     // it matches none of them
	pseudoNever                   // what no picture is, as :hover
)

// pseudoClass is a pseudo-class other than :root.
type pseudoClass struct {
	kind   pseudoKind
	ofType bool // counting the elements of its type alone
	last   bool // counting from the end
	a, b   int
	sels   []compoundSelector
}

// neverPseudos are the states that only a page someone uses can be in.
var neverPseudos = map[string]bool{
	"hover": true, "focus": true, "active": true, "visited": true, "target": true,
	"focus-within": true, "focus-visible": true, "checked": true, "disabled": true,
}

const (
	maxPseudoNesting = 4
	// maxSiblingSelectors bounds the selectors with + or ~, which are each
	// matched against the whole document ahead.
	maxSiblingSelectors = 256
)

// parsePseudo parses the pseudo-class whose name begins at s[i], after the
// colon, and returns where it ends.
func parsePseudo(s string, i, depth int) (p pseudoClass, spec specificity, next int, ok bool) {
	name, i, ok := parseCSSIdent(s, i)
	if !ok {
		return p, spec, 0, false
	}
	name = strings.ToLower(name)
	arg, hasArg := "", false
	if i < len(s) && s[i] == '(' {
		end := matchingParen(s, i)
		if end < 0 {
			return p, spec, 0, false
		}
		arg, hasArg = strings.TrimSpace(s[i+1:end]), true
		i = end + 1
	}
	spec.class = 1
	if hasArg {
		switch name {
		case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
			p.ofType = strings.HasSuffix(name, "of-type")
			p.last = strings.HasPrefix(name, "nth-last")
			p.a, p.b, ok = parseNth(arg)
			return p, spec, i, ok
		case "is", "where", "matches", "-webkit-any", "not":
			p.kind = pseudoIs
			if name == "not" {
				p.kind = pseudoNot
			}
			if depth >= maxPseudoNesting {
				return p, spec, 0, false
			}
			spec = specificity{}
			for _, part := range splitTopLevelComma(arg) {
				part = strings.TrimSpace(part)
				c, n, ok := parseCompoundSelector(part, depth+1)
				if !ok || n != len(part) {
					if name == "not" {
						return p, spec, 0, false
					}
					continue // a list that forgives
				}
				p.sels = append(p.sels, c)
				if cs := c.specificity(); name != "where" && spec.less(cs) {
					spec = cs
				}
			}
			return p, spec, i, len(p.sels) > 0
		}
		return p, spec, 0, false
	}
	switch name {
	case "first-child", "last-child", "first-of-type", "last-of-type":
		p.b = 1
		p.ofType = strings.HasSuffix(name, "of-type")
		p.last = strings.HasPrefix(name, "last")
	case "only-child", "only-of-type":
		p.kind, p.ofType = pseudoOnly, name == "only-of-type"
	case "empty":
		p.kind = pseudoEmpty
	case "link", "any-link":
		p.kind = pseudoLink
	default:
		p.kind = pseudoNever
		return p, spec, i, neverPseudos[name]
	}
	return p, spec, i, true
}

// matchingParen is the index of the parenthesis closing that at s[open], or
// -1.
func matchingParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipCSSString(s, i) - 1
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// parseNth parses the an+b notation.
func parseNth(s string) (a, b int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	num := func(s string) (int, bool) {
		v, err := strconv.Atoi(s)
		return v, err == nil && v > -1<<30 && v < 1<<30
	}
	before, after, hasN := strings.Cut(s, "n")
	if !hasN {
		b, ok = num(s)
		return 0, b, ok
	}
	switch before {
	case "", "+":
		a = 1
	case "-":
		a = -1
	default:
		if a, ok = num(before); !ok {
			return 0, 0, false
		}
	}
	after = strings.TrimSpace(after)
	if after == "" {
		return a, 0, true
	}
	if after[0] != '+' && after[0] != '-' {
		return 0, 0, false
	}
	b, ok = num(after[:1] + strings.TrimSpace(after[1:]))
	return a, b, ok
}

// specificity is that of the compound selector.
func (c *compoundSelector) specificity() specificity {
	s := c.pseudoSpec
	if c.id != "" {
		s.id++
	}
	s.class += len(c.classes) + len(c.attrs)
	if c.root {
		s.class++
	}
	if c.tag != "" {
		s.typ++
	}
	return s
}

// never reports whether c matches nothing.
func (c *compoundSelector) never() bool {
	return slices.ContainsFunc(c.pseudos, func(p pseudoClass) bool { return p.kind == pseudoNever })
}

// siblingPos is where an element stands among its siblings, and among those
// of its type, from 1, and how many there are.
type siblingPos struct {
	at, of         int32
	typeAt, typeOf int32
	children       int32
}

// matchPseudo reports whether e matches p. A document without any of the
// selectors that count has no positions.
func (ss *stylesheetImpl) matchPseudo(p *pseudoClass, sv SceneView, e ElemID) bool {
	switch p.kind {
	case pseudoIs, pseudoNot:
		any := false
		for i := range p.sels {
			if ss.matchCompound(&p.sels[i], sv, e) {
				any = true
				break
			}
		}
		return any == (p.kind == pseudoIs)
	case pseudoLink:
		_, ok := lookupAttr(sv, e, "href")
		return ok && sv.Tag(e) == "a"
	case pseudoNever:
		return false
	}
	if int(e) >= len(ss.positions) {
		return false
	}
	pos := &ss.positions[e]
	if p.kind == pseudoEmpty {
		return pos.children == 0
	}
	at, of := int(pos.at), int(pos.of)
	if p.ofType {
		at, of = int(pos.typeAt), int(pos.typeOf)
	}
	if at == 0 {
		return false
	}
	if p.kind == pseudoOnly {
		return of == 1
	}
	if p.last {
		at = of - at + 1
	}
	if p.a == 0 {
		return at == p.b
	}
	n := at - p.b
	return n%p.a == 0 && n/p.a >= 0
}

// prepare finds what matching ss's selectors in sv's document needs to know
// ahead: where each element stands among its siblings, and what each selector
// that looks at siblings matches.
func (ss *stylesheetImpl) prepare(sv SceneView, diags *[]Diag) {
	if sv == nil {
		return
	}
	counts, sibling := false, 0
	for _, r := range ss.rules {
		for _, s := range r.selectors {
			for _, p := range s.parts {
				counts = counts || len(p.comp.pseudos) > 0
			}
			if s.sibling {
				sibling++
			}
		}
	}
	if counts {
		ss.positions = siblingPositions(sv)
	}
	if sibling == 0 {
		return
	}
	n := sv.Elems()
	m := siblingMatcher{match: make([]uint64, n), anc: make([]uint64, n), prev: make([]uint64, n+1), before: make([]uint64, n+1)}
	done := 0
	for ri := range ss.rules {
		sels := ss.rules[ri].selectors
		for si := range sels {
			if !sels[si].sibling {
				continue
			}
			if done++; done > maxSiblingSelectors {
				if diags != nil {
					*diags = append(*diags, Diag{Elem: -1, Message: "too many CSS selectors with sibling combinators"})
				}
				return
			}
			sels[si].hits = m.run(ss, sels[si].parts, sv)
		}
	}
}

func siblingPositions(sv SceneView) []siblingPos {
	n := sv.Elems()
	pos := make([]siblingPos, n)
	type typeKey struct {
		parent ElemID
		tag    string
	}
	types := make(map[typeKey]int32)
	top := int32(0)
	for i := range n {
		e := ElemID(i)
		p, tag := sv.Parent(e), sv.Tag(e)
		if p >= 0 {
			pos[p].children++
		}
		if tag == "#text" {
			continue
		}
		k := typeKey{p, tag}
		types[k]++
		pos[i].typeAt = types[k]
		if p >= 0 {
			// Until the end, a parent's typeOf and of count its children.
			pos[p].of++
			pos[i].at = pos[p].of
		} else {
			top++
			pos[i].at = top
		}
	}
	elems := make([]int32, n)
	for i := range pos {
		elems[i] = pos[i].of
	}
	for i := range n {
		e := ElemID(i)
		p := sv.Parent(e)
		if p >= 0 {
			pos[i].of = elems[p]
		} else {
			pos[i].of = top
		}
		pos[i].typeOf = types[typeKey{p, sv.Tag(e)}]
	}
	return pos
}

// siblingMatcher matches a selector against every element, in the order of
// the document, so that each one's answer is made from those of its parent
// and its last sibling. A bit is a part of the selector.
type siblingMatcher struct {
	match, anc   []uint64 // by element: the parts it ends, and it or an ancestor does
	prev, before []uint64 // by parent plus 1: those its last child ends, and any child
}

func (m *siblingMatcher) run(ss *stylesheetImpl, parts []selectorPart, sv SceneView) []uint64 {
	clear(m.prev)
	clear(m.before)
	hits := make([]uint64, (len(m.match)+63)/64)
	for i := range m.match {
		e := ElemID(i)
		p := sv.Parent(e)
		var parent, anc uint64
		if p >= 0 {
			parent, anc = m.match[p], m.anc[p]
		}
		if sv.Tag(e) == "#text" {
			m.match[i], m.anc[i] = 0, anc
			continue
		}
		var got uint64
		for j := range parts {
			from := ^uint64(0)
			switch parts[j].comb {
			case combChild:
				from = parent << 1
			case combDescendant:
				from = anc << 1
			case combNext:
				from = m.prev[p+1] << 1
			case combLater:
				from = m.before[p+1] << 1
			}
			if from>>j&1 != 0 && ss.matchCompound(&parts[j].comp, sv, e) {
				got |= 1 << j
			}
		}
		m.match[i], m.anc[i] = got, anc|got
		m.prev[p+1] = got
		m.before[p+1] |= got
		if got>>(len(parts)-1)&1 != 0 {
			hits[i/64] |= 1 << (i % 64)
		}
	}
	return hits
}

// cssLayers are the cascade layers of the stylesheets, as a tree whose root
// is what is in none.
type cssLayers struct {
	nodes []cssLayer
	rank  []int32
}

type cssLayer struct {
	name     string
	children []int32
}

// open is the layer name, as "a.b", in the layer at. An empty name is a layer
// of its own.
func (l *cssLayers) open(at int32, name string) int32 {
	if len(l.nodes) == 0 {
		l.nodes = append(l.nodes, cssLayer{})
	}
	depth := 0
	for part := range strings.SplitSeq(name, ".") {
		if depth++; depth > maxCSSNestingDepth {
			break
		}
		part = strings.TrimSpace(part)
		next := int32(-1)
		if part != "" {
			for _, c := range l.nodes[at].children {
				if l.nodes[c].name == part {
					next = c
					break
				}
			}
		}
		if next < 0 {
			next = int32(len(l.nodes))
			l.nodes = append(l.nodes, cssLayer{name: part})
			l.nodes[at].children = append(l.nodes[at].children, next)
		}
		at = next
	}
	return at
}

// order ranks the layers: each after those in it, and after its earlier
// siblings.
func (l *cssLayers) order() {
	l.rank = make([]int32, max(1, len(l.nodes)))
	next := int32(0)
	var visit func(i int32)
	visit = func(i int32) {
		for _, c := range l.nodes[i].children {
			visit(c)
		}
		l.rank[i] = next
		next++
	}
	if len(l.nodes) > 0 {
		visit(0)
	}
}

// tri is a truth that may not be known.
type tri uint8

const (
	triFalse tri = iota
	triUnknown
	triTrue
)

// condition evaluates one of CSS's conditions, made of tests in parentheses
// with not, and and or. test evaluates what is no such combination.
func condition(s string, test func(string) tri, depth int) tri {
	s = strings.TrimSpace(s)
	if depth > maxCSSNestingDepth || s == "" {
		return triUnknown
	}
	low := strings.ToLower(s)
	if rest, ok := strings.CutPrefix(low, "not"); ok && rest != "" && (isCSSSpace(rest[0]) || rest[0] == '(') {
		return triTrue - condition(s[3:], test, depth+1)
	}
	res, op, i := triUnknown, "", 0
	for first := true; ; first = false {
		// A term: a word, a function or a group.
		start := i
		for i < len(s) && !isCSSSpace(s[i]) && s[i] != '(' {
			i++
		}
		var v tri
		if i < len(s) && s[i] == '(' {
			end := matchingParen(s, i)
			if end < 0 {
				return triUnknown
			}
			inner := strings.TrimSpace(s[i+1 : end])
			if start == i && (strings.HasPrefix(inner, "(") || strings.HasPrefix(strings.ToLower(inner), "not")) {
				v = condition(inner, test, depth+1)
			} else {
				v = test(s[start : end+1])
			}
			i = end + 1
		} else {
			v = test(s[start:i])
		}
		switch {
		case first:
			res = v
		case op == "and":
			res = min(res, v)
		default:
			res = max(res, v)
		}
		for i < len(s) && isCSSSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return res
		}
		next := ""
		for _, w := range [2]string{"and", "or"} {
			if strings.HasPrefix(low[i:], w) {
				next = w
			}
		}
		if next == "" || op != "" && op != next {
			return triUnknown
		}
		op = next
		i += len(op)
		for i < len(s) && isCSSSpace(s[i]) {
			i++
		}
	}
}

// MediaMatches reports whether a media query list is that of the pictures
// this draws: on a screen, light, and with motion. Of what a query says of
// the size or the device, nothing is known, and nothing matches.
func MediaMatches(q string) bool {
	return MediaMatchesEnv(q, MediaEnv{})
}

// MediaMatchesEnv reports whether media query list q matches env.
func MediaMatchesEnv(q string, env MediaEnv) bool {
	if strings.TrimSpace(q) == "" {
		return true
	}
	test := func(s string) tri { return mediaTestEnv(s, env) }
	for _, one := range splitTopLevelComma(q) {
		one = strings.TrimSpace(strings.ToLower(one))
		if rest, ok := strings.CutPrefix(one, "only "); ok {
			one = rest
		}
		// "not screen and (...)" negates it all.
		neg := false
		if rest, ok := strings.CutPrefix(one, "not "); ok && !strings.HasPrefix(strings.TrimSpace(rest), "(") {
			one, neg = rest, true
		}
		v := condition(one, test, 0)
		if neg {
			v = triTrue - v
		}
		if v == triTrue {
			return true
		}
	}
	return false
}

func mediaTestEnv(s string, env MediaEnv) tri {
	is := func(b bool) tri {
		if b {
			return triTrue
		}
		return triFalse
	}
	if !strings.HasPrefix(s, "(") {
		return is(s == "all" || s == "screen")
	}
	feat, val, hasVal := strings.Cut(strings.Trim(s, "()"), ":")
	feat, val = strings.TrimSpace(feat), strings.TrimSpace(val)
	switch feat {
	case "prefers-reduced-motion":
		if env.ReducedMotion {
			return is(!hasVal || val == "reduce")
		}
		return is(hasVal && val == "no-preference")
	case "prefers-contrast", "prefers-reduced-transparency", "prefers-reduced-data":
		return is(hasVal && val == "no-preference")
	case "prefers-color-scheme":
		if env.DarkColorScheme {
			return is(!hasVal || val == "dark")
		}
		return is(!hasVal || val == "light")
	case "scripting", "forced-colors", "inverted-colors", "hover", "any-hover", "pointer", "any-pointer":
		return is(hasVal && val == "none")
	case "color":
		return is(!hasVal)
	}
	return triUnknown
}

// supports evaluates an @supports condition. A declaration in it is taken to
// be supported: one that is not does nothing, where it is used.
func supports(cond string) bool {
	return condition(cond, func(s string) tri {
		low := strings.ToLower(s)
		if arg, ok := strings.CutPrefix(low, "selector("); ok {
			if _, ok := parseSingleSelector(strings.TrimSuffix(arg, ")")); ok {
				return triTrue
			}
			return triFalse
		}
		if strings.HasPrefix(s, "(") && strings.Contains(s, ":") {
			return triTrue
		}
		return triFalse
	}, 0) == triTrue
}
