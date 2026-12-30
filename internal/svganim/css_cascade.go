// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"cmp"
	"slices"
	"strings"
)

// buildIndex partitions every selector by its rightmost simple selector
// (ID, class, exact attribute, tag, attribute, or universal) so DeclsFor tests only candidate rules.
func (ss *stylesheetImpl) buildIndex() {
	if ss.indexed {
		return
	}
	ss.indexed = true
	var attrIdx map[string]int
	getAttrBucket := func(name string) *attrBucket {
		if attrIdx == nil {
			attrIdx = make(map[string]int)
		}
		if pos, ok := attrIdx[name]; ok {
			return &ss.byAttr[pos]
		}
		pos := len(ss.byAttr)
		ss.byAttr = append(ss.byAttr, attrBucket{name: name})
		attrIdx[name] = pos
		return &ss.byAttr[pos]
	}

	pushRef := func(m *map[string]int32, key string, ref selectorRef) {
		if *m == nil {
			*m = make(map[string]int32)
		}
		head := (*m)[key]
		ss.refNodes = append(ss.refNodes, refNode{ruleIdx: ref.ruleIdx, selIdx: ref.selIdx, next: head})
		(*m)[key] = int32(len(ss.refNodes))
	}
	if len(ss.rules) > 0 {
		ss.refNodes = make([]refNode, 0, len(ss.rules))
	}

	for ri := range ss.rules {
		sels := ss.rules[ri].selectors
		for si := range sels {
			parts := sels[si].parts
			if len(parts) == 0 {
				continue
			}
			rc := parts[len(parts)-1].comp
			ref := selectorRef{ruleIdx: int32(ri), selIdx: int32(si)}

			// Check for an exact attribute matcher to index with O(1) value lookup.
			exactIdx := -1
			for ai, a := range rc.attrs {
				if a.op == attrExact {
					if exactIdx < 0 || (rc.attrs[exactIdx].fold && !a.fold) {
						exactIdx = ai
						if !a.fold {
							break
						}
					}
				}
			}

			switch {
			case rc.id != "":
				pushRef(&ss.byID, rc.id, ref)
			case len(rc.classes) > 0:
				pushRef(&ss.byClass, rc.classes[0], ref)
			case exactIdx >= 0:
				a := rc.attrs[exactIdx]
				b := getAttrBucket(a.name)
				if a.fold {
					if b.exactFold == nil {
						b.exactFold = make(map[string][]selectorRef)
					}
					key := asciiLowerString(a.val)
					b.exactFold[key] = append(b.exactFold[key], ref)
				} else {
					if b.exact == nil {
						b.exact = make(map[string][]selectorRef)
					}
					b.exact[a.val] = append(b.exact[a.val], ref)
				}
			case rc.tag != "":
				pushRef(&ss.byTag, asciiLowerString(rc.tag), ref)
			case len(rc.attrs) > 0:
				b := getAttrBucket(rc.attrs[0].name)
				b.other = append(b.other, ref)
			default:
				ss.universal = append(ss.universal, ref)
			}
		}
	}
}

func declsForImpl(s *Stylesheet, sv SceneView, e ElemID) []Decl {
	if s == nil || s.impl == nil || sv == nil || e < 0 {
		return nil
	}
	ss, ok := s.impl.(*stylesheetImpl)
	if !ok || len(ss.rules) == 0 {
		return nil
	}

	type ruleHit struct {
		ruleIdx int32
		spec    specificity
	}
	var hitBuf [8]ruleHit
	hits := hitBuf[:0]
	var hitMap map[int32]int

	record := func(ruleIdx int32, spec specificity) {
		if hitMap != nil {
			if pos, exists := hitMap[ruleIdx]; exists {
				if hits[pos].spec.less(spec) {
					hits[pos].spec = spec
				}
				return
			}
			hitMap[ruleIdx] = len(hits)
			hits = append(hits, ruleHit{ruleIdx: ruleIdx, spec: spec})
			return
		}
		for i := range hits {
			if hits[i].ruleIdx == ruleIdx {
				if hits[i].spec.less(spec) {
					hits[i].spec = spec
				}
				return
			}
		}
		hits = append(hits, ruleHit{ruleIdx: ruleIdx, spec: spec})
		if len(hits) == 16 {
			hitMap = make(map[int32]int, 32)
			for i, h := range hits {
				hitMap[h.ruleIdx] = i
			}
		}
	}

	testRefs := func(refs []selectorRef) {
		for _, ref := range refs {
			sel := ss.rules[ref.ruleIdx].selectors[ref.selIdx]
			if ss.matchSelector(sel, sv, e) {
				record(ref.ruleIdx, sel.spec)
			}
		}
	}
	testChain := func(head int32) {
		for head > 0 {
			node := ss.refNodes[head-1]
			sel := ss.rules[node.ruleIdx].selectors[node.selIdx]
			if ss.matchSelector(sel, sv, e) {
				record(node.ruleIdx, sel.spec)
			}
			head = node.next
		}
	}

	if ss.indexed {
		if len(ss.byID) > 0 {
			if id := sv.ID(e); id != "" {
				if head := ss.byID[id]; head > 0 {
					testChain(head)
				}
			}
		}
		if len(ss.byClass) > 0 {
			elemClasses := sv.Classes(e)
			if len(elemClasses) <= 8 {
				for i, cls := range elemClasses {
					if i > 0 && slices.Contains(elemClasses[:i], cls) {
						continue
					}
					if head := ss.byClass[cls]; head > 0 {
						testChain(head)
					}
				}
			} else {
				seen := make(map[string]struct{}, len(elemClasses))
				for _, cls := range elemClasses {
					if _, dup := seen[cls]; dup {
						continue
					}
					seen[cls] = struct{}{}
					if head := ss.byClass[cls]; head > 0 {
						testChain(head)
					}
				}
			}
		}
		if len(ss.byTag) > 0 {
			if tag := sv.Tag(e); tag != "" {
				if head := ss.byTag[asciiLowerString(tag)]; head > 0 {
					testChain(head)
				}
			}
		}
		if len(ss.byAttr) > 0 {
			for i := range ss.byAttr {
				b := &ss.byAttr[i]
				val, ok := lookupAttr(sv, e, b.name)
				if !ok {
					continue
				}
				if len(b.exact) > 0 {
					if refs := b.exact[val]; len(refs) > 0 {
						testRefs(refs)
					}
				}
				if len(b.exactFold) > 0 {
					if refs := b.exactFold[asciiLowerString(val)]; len(refs) > 0 {
						testRefs(refs)
					}
				}
				if len(b.other) > 0 {
					testRefs(b.other)
				}
			}
		}
		if len(ss.universal) > 0 {
			testRefs(ss.universal)
		}
	} else {
		for ri := range ss.rules {
			rule := &ss.rules[ri]
			for _, sel := range rule.selectors {
				if ss.matchSelector(sel, sv, e) {
					record(int32(ri), sel.spec)
				}
			}
		}
	}

	if len(hits) == 0 {
		return nil
	}

	type matchedDecl struct {
		spec      specificity
		layer     int32
		ruleOrder int
		declOrder int
		decl      Decl
	}

	if len(hits) == 1 {
		decls := ss.rules[hits[0].ruleIdx].decls
		// Single rule matched with no !important reordering needed: return a direct slice copy.
		hasImp := false
		for _, d := range decls {
			if d.Important {
				hasImp = true
				break
			}
		}
		if !hasImp {
			return decls
		}
	}

	var matchedBuf [16]matchedDecl
	matched := matchedBuf[:0]
	for _, h := range hits {
		rule := &ss.rules[h.ruleIdx]
		for di, d := range rule.decls {
			matched = append(matched, matchedDecl{
				spec:      h.spec,
				layer:     ss.layers.rank[rule.layer],
				ruleOrder: rule.order,
				declOrder: di,
				decl:      d,
			})
		}
	}

	// Sort: normal rules before !important, then layer, asc for normal rules and desc for others, specificity asc, ruleOrder asc, declOrder asc.
	slices.SortFunc(matched, func(a, b matchedDecl) int {
		if a.decl.Important != b.decl.Important {
			if !a.decl.Important {
				return -1
			}
			return 1
		}
		if a.layer != b.layer {
			if a.decl.Important {
				return cmp.Compare(b.layer, a.layer)
			}
			return cmp.Compare(a.layer, b.layer)
		}
		if a.spec != b.spec {
			if a.spec.less(b.spec) {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.ruleOrder, b.ruleOrder); c != 0 {
			return c
		}
		return cmp.Compare(a.declOrder, b.declOrder)
	})

	out := make([]Decl, len(matched))
	for i, m := range matched {
		out[i] = m.decl
	}
	return out
}

func (ss *stylesheetImpl) matchSelector(sel cssSelector, sv SceneView, e ElemID) bool {
	if len(sel.parts) == 0 || e < 0 {
		return false
	}
	if sel.sibling {
		return int(e)/64 < len(sel.hits) && sel.hits[e/64]>>(e%64)&1 != 0
	}
	return ss.matchSelectorAt(sel.parts, len(sel.parts)-1, sv, e)
}

func (ss *stylesheetImpl) matchSelectorAt(parts []selectorPart, idx int, sv SceneView, e ElemID) bool {
	if e < 0 {
		return false
	}
	if !ss.matchCompound(&parts[idx].comp, sv, e) {
		return false
	}
	return ss.matchSelectorAncestors(parts, idx, sv, e)
}

func (ss *stylesheetImpl) matchSelectorAncestors(parts []selectorPart, idx int, sv SceneView, e ElemID) bool {
	if idx == 0 {
		return true
	}
	switch parts[idx].comb {
	case combChild:
		p := sv.Parent(e)
		if p < 0 {
			return false
		}
		return ss.matchSelectorAt(parts, idx-1, sv, p)
	case combDescendant:
		// Group the maximal contiguous combChild run parts[k..idx-1] as a single
		// fixed-height ancestor block. Since k == 0 or parts[k].comb == combDescendant,
		// the lowest ancestor where parts[k..idx-1] matches has the largest ancestor
		// chain above it; if matching parts[:k] above that block fails, no higher
		// match can succeed. This bounds matching to O(depth * len(parts)) with zero
		// exponential backtracking on alternating '>' and ' ' combinators.
		k := idx - 1
		for k > 0 && parts[k].comb == combChild {
			k--
		}
		for p := sv.Parent(e); p >= 0; p = sv.Parent(p) {
			cur := p
			matchedRun := true
			for j := idx - 1; j >= k; j-- {
				if cur < 0 || !ss.matchCompound(&parts[j].comp, sv, cur) {
					matchedRun = false
					break
				}
				if j > k {
					cur = sv.Parent(cur)
				}
			}
			if !matchedRun {
				continue
			}
			return ss.matchSelectorAncestors(parts, k, sv, cur)
		}
		return false
	default:
		return false
	}
}

func (ss *stylesheetImpl) matchCompound(c *compoundSelector, sv SceneView, e ElemID) bool {
	if c.root && sv.Parent(e) >= 0 {
		return false
	}
	if c.tag != "" && !strings.EqualFold(sv.Tag(e), c.tag) {
		return false
	}
	if c.id != "" && sv.ID(e) != c.id {
		return false
	}
	if len(c.classes) > 0 {
		elemClasses := sv.Classes(e)
		for _, want := range c.classes {
			if !slices.Contains(elemClasses, want) {
				return false
			}
		}
	}
	for i := range c.pseudos {
		if !ss.matchPseudo(&c.pseudos[i], sv, e) {
			return false
		}
	}
	for _, attr := range c.attrs {
		av, ok := lookupAttr(sv, e, attr.name)
		if !ok || !matchAttr(attr, av) {
			return false
		}
	}
	return true
}

func lookupAttr(sv SceneView, e ElemID, name string) (string, bool) {
	if v, ok := sv.RawAttr(e, name); ok {
		return v, true
	}
	if strings.EqualFold(name, "xlink:href") {
		if v, ok := sv.RawAttr(e, "href"); ok {
			return v, true
		}
	} else if name == "href" {
		if v, ok := sv.RawAttr(e, "xlink:href"); ok {
			return v, true
		}
	} else if name == "id" {
		if id := sv.ID(e); id != "" {
			return id, true
		}
	} else if name == "class" {
		if cls := sv.Classes(e); len(cls) > 0 {
			return strings.Join(cls, " "), true
		}
	}
	return "", false
}

func matchAttr(a attrSelector, av string) bool {
	switch a.op {
	case attrExists:
		return true
	case attrExact:
		if a.fold {
			return asciiEqualFold(av, a.val)
		}
		return av == a.val
	case attrWord:
		if a.val == "" || hasCSSSpace(a.val) {
			return false
		}
		return matchCSSWord(av, a.val, a.fold)
	case attrDash:
		if len(av) < len(a.val) {
			return false
		}
		if len(av) == len(a.val) {
			if a.fold {
				return asciiEqualFold(av, a.val)
			}
			return av == a.val
		}
		if av[len(a.val)] != '-' {
			return false
		}
		if a.fold {
			return asciiEqualFold(av[:len(a.val)], a.val)
		}
		return av[:len(a.val)] == a.val
	case attrPrefix:
		if a.val == "" || len(av) < len(a.val) {
			return false
		}
		if a.fold {
			return asciiEqualFold(av[:len(a.val)], a.val)
		}
		return av[:len(a.val)] == a.val
	case attrSuffix:
		if a.val == "" || len(av) < len(a.val) {
			return false
		}
		tail := av[len(av)-len(a.val):]
		if a.fold {
			return asciiEqualFold(tail, a.val)
		}
		return tail == a.val
	case attrSubstring:
		if a.val == "" || len(av) < len(a.val) {
			return false
		}
		if a.fold {
			return asciiContainsFold(av, a.val)
		}
		return strings.Contains(av, a.val)
	default:
		return false
	}
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func asciiLowerString(s string) string {
	hasUpper := false
	for i := range len(s) {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	buf := make([]byte, len(s))
	for i := range len(s) {
		buf[i] = asciiLowerByte(s[i])
	}
	return string(buf)
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if asciiLowerByte(a[i]) != asciiLowerByte(b[i]) {
			return false
		}
	}
	return true
}

func asciiContainsFold(s, sub string) bool {
	n := len(sub)
	if n == 0 {
		return true
	}
	if n > len(s) {
		return false
	}
	if n > 32 && len(s) > 256 {
		return strings.Contains(asciiLowerString(s), asciiLowerString(sub))
	}
	first := asciiLowerByte(sub[0])
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		if asciiLowerByte(s[i]) == first && asciiEqualFold(s[i:i+n], sub) {
			return true
		}
	}
	return false
}

func hasCSSSpace(s string) bool {
	for i := range len(s) {
		if isCSSSpace(s[i]) {
			return true
		}
	}
	return false
}

func matchCSSWord(av, want string, fold bool) bool {
	n := len(av)
	i := 0
	for i < n {
		for i < n && isCSSSpace(av[i]) {
			i++
		}
		start := i
		for i < n && !isCSSSpace(av[i]) {
			i++
		}
		if i > start {
			tok := av[start:i]
			if fold {
				if asciiEqualFold(tok, want) {
					return true
				}
			} else if tok == want {
				return true
			}
		}
	}
	return false
}

// classDeclsImpl returns legacy single-.class rules for backward-compatible static parsing.
func classDeclsImpl(s *Stylesheet) map[string][]Decl {
	if s == nil || s.impl == nil {
		return nil
	}
	ss, ok := s.impl.(*stylesheetImpl)
	if !ok || len(ss.rules) == 0 {
		return nil
	}

	var out map[string][]Decl
	for _, rule := range ss.rules {
		for _, sel := range rule.selectors {
			if len(sel.parts) != 1 {
				continue
			}
			c := sel.parts[0].comp
			if c.universal || c.tag != "" || c.id != "" || len(c.classes) != 1 || len(c.attrs) != 0 {
				continue
			}
			if out == nil {
				out = make(map[string][]Decl)
			}
			cls := c.classes[0]
			out[cls] = append(out[cls], rule.decls...)
		}
	}
	return out
}
