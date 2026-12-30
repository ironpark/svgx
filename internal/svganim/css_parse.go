// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type specificity struct {
	id    int
	class int
	typ   int
}

func (a specificity) less(b specificity) bool {
	if a.id != b.id {
		return a.id < b.id
	}
	if a.class != b.class {
		return a.class < b.class
	}
	return a.typ < b.typ
}

type combinator uint8

const (
	combNone       combinator = iota
	combDescendant            // ' '
	combChild                 // '>'
	combNext                  // '+'
	combLater                 // '~'
)

type attrOp uint8

const (
	attrExists    attrOp = iota // [attr]
	attrExact                   // [attr=val]
	attrWord                    // [attr~=val]
	attrDash                    // [attr|=val]
	attrPrefix                  // [attr^=val]
	attrSuffix                  // [attr$=val]
	attrSubstring               // [attr*=val]
)

type attrSelector struct {
	name string
	op   attrOp
	val  string
	fold bool // ASCII case-insensitive ('i' flag)
}

type compoundSelector struct {
	universal bool
	root      bool
	tag       string
	id        string
	classes   []string
	attrs     []attrSelector
	pseudos   []pseudoClass
	// pseudoSpec is the specificity pseudos add.
	pseudoSpec specificity
}

type selectorPart struct {
	comb combinator // combinator between previous part and this part
	comp compoundSelector
}

type cssSelector struct {
	parts []selectorPart
	spec  specificity
	// sibling is set where a part looks at an element's siblings. hits are
	// then the elements matched, a bit each; see siblingMatcher.
	sibling bool
	hits    []uint64
}

type cssRule struct {
	selectors []cssSelector
	decls     []Decl
	order     int
	layer     int32 // index in the stylesheet's layers, 0 for none
}

type rawKeyframeStop struct {
	offset float64 // [0, 1]
	decls  []Decl  // normalized declarations (!important dropped)
}

type cssKeyframesRule struct {
	name  string
	stops []rawKeyframeStop
}

type mediaKind uint8

const (
	mediaReducedMotion mediaKind = iota
	mediaColorScheme
)

type mediaBlock struct {
	kind      mediaKind
	value     string // e.g. "reduce", "no-preference", "dark", "light"
	rules     []cssRule
	keyframes map[string]*cssKeyframesRule
}

type selectorRef struct {
	ruleIdx int32
	selIdx  int32
}

type attrBucket struct {
	name      string
	exact     map[string][]selectorRef
	exactFold map[string][]selectorRef // ASCII-lowercased keys
	other     []selectorRef
}

type refNode struct {
	ruleIdx int32
	selIdx  int32
	next    int32 // 1-based index into stylesheetImpl.refNodes, 0 = end
}

type cssArena struct {
	sels    []cssSelector
	parts   []selectorPart
	decls   []Decl
	classes []string
}

func slabAppend[T any](slab *[]T, start *int, v T) {
	s := *slab
	if len(s) == cap(s) {
		curLen := len(s) - *start
		newCap := min(max(cap(s)*2, 64), 4096)
		if newCap < curLen+1 {
			newCap = curLen*2 + 1
		}
		ns := make([]T, curLen, newCap)
		copy(ns, s[*start:])
		*start = 0
		s = ns
	}
	*slab = append(s, v)
}

type stylesheetImpl struct {
	rules       []cssRule
	keyframes   map[string]*cssKeyframesRule
	mediaBlocks []mediaBlock
	media       MediaEnv
	nextOrder   int
	layers      cssLayers
	layer       int32 // that being parsed
	positions   []siblingPos

	arena cssArena

	indexed   bool
	refNodes  []refNode
	byID      map[string]int32
	byClass   map[string]int32
	byTag     map[string]int32
	byAttr    []attrBucket
	universal []selectorRef

	hasCustomProps bool
	elemVars       []map[string]string
}

func newStylesheetImpl(env MediaEnv) *stylesheetImpl {
	return &stylesheetImpl{
		keyframes: make(map[string]*cssKeyframesRule),
		media:     env,
	}
}

// stripCSSComments removes /* ... */ comments while respecting quoted strings.
func stripCSSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == '"' || c == '\'' {
			next := skipCSSString(src, i)
			b.WriteString(src[i:next])
			i = next
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// findMatchingBrace starts at src[openIdx] == '{' and returns the index of the matching '}'.
// Respects quoted strings, escapes, and nested braces.
func findMatchingBrace(src string, openIdx int) int {
	n := len(src)
	depth := 0
	for i := openIdx; i < n; {
		c := src[i]
		if c == '\\' && i+1 < n {
			i += 2
			continue
		}
		if c == '"' || c == '\'' {
			i = skipCSSString(src, i)
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return n
}

const maxCSSNestingDepth = 32

// parseCSSInto parses a CSS text block into rules, keyframes, and stored @media blocks.
func (ss *stylesheetImpl) parseCSSInto(raw string, rulesDst *[]cssRule, kfDst map[string]*cssKeyframesRule, diags *[]Diag) {
	src := stripCSSComments(raw)
	ss.parseStrippedCSSInto(src, rulesDst, kfDst, diags, 0)
}

func (ss *stylesheetImpl) parseStrippedCSSInto(src string, rulesDst *[]cssRule, kfDst map[string]*cssKeyframesRule, diags *[]Diag, depth int) {
	if depth > maxCSSNestingDepth {
		if diags != nil {
			*diags = append(*diags, Diag{Elem: -1, Message: "CSS @media nesting depth limit exceeded"})
		}
		return
	}
	n := len(src)
	i := 0

	for i < n {
		// Skip whitespace and stray semicolons/closing braces.
		for i < n && (isCSSSpace(src[i]) || src[i] == ';' || src[i] == '}') {
			i++
		}
		if i >= n {
			break
		}

		// At-rule
		if src[i] == '@' {
			i++
			nameStart := i
			for i < n && !isCSSSpace(src[i]) && src[i] != '{' && src[i] != ';' && src[i] != '(' {
				i++
			}
			atName := strings.ToLower(src[nameStart:i])

			// Scan prelude until '{' or ';' (respecting strings and parens).
			preludeStart := i
			parenDepth := 0
			for i < n {
				c := src[i]
				if c == '"' || c == '\'' {
					i = skipCSSString(src, i)
					continue
				}
				if c == '(' {
					parenDepth++
				} else if c == ')' && parenDepth > 0 {
					parenDepth--
				} else if parenDepth == 0 && (c == '{' || c == ';') {
					break
				}
				i++
			}
			prelude := strings.TrimSpace(src[preludeStart:i])

			if i >= n || src[i] == ';' {
				if i < n {
					i++ // skip ';'
				}
				if atName == "layer" {
					// Names layers ahead, for their order.
					for _, name := range splitTopLevelComma(prelude) {
						if name = strings.TrimSpace(name); name != "" {
							ss.layers.open(ss.layer, name)
						}
					}
				}
				continue
			}

			// Block at-rule: src[i] == '{'
			closeIdx := findMatchingBrace(src, i)
			body := src[i+1 : closeIdx]
			if closeIdx < n {
				i = closeIdx + 1
			} else {
				i = n
			}

			nested := func() {
				if depth >= maxCSSNestingDepth {
					if diags != nil {
						*diags = append(*diags, Diag{Elem: -1, Message: "CSS @media nesting depth limit exceeded"})
					}
					return
				}
				ss.parseStrippedCSSInto(body, rulesDst, kfDst, diags, depth+1)
			}
			switch atName {
			case "supports":
				if supports(prelude) {
					nested()
				}
			case "layer":
				outer := ss.layer
				ss.layer = ss.layers.open(outer, prelude)
				nested()
				ss.layer = outer
			case "keyframes", "-webkit-keyframes":
				kf := parseKeyframesBlock(prelude, body)
				if kf != nil && kf.name != "" {
					kfDst[kf.name] = kf
				}
			case "media":
				if depth >= maxCSSNestingDepth || MediaMatchesEnv(prelude, ss.media) {
					nested()
				} else if kind, val, ok := parseStoredMediaQuery(prelude); ok {
					mb := mediaBlock{
						kind:      kind,
						value:     val,
						keyframes: make(map[string]*cssKeyframesRule),
					}
					ss.parseStrippedCSSInto(body, &mb.rules, mb.keyframes, diags, depth+1)
					ss.mediaBlocks = append(ss.mediaBlocks, mb)
				}
				// Other @media blocks are skipped leniently.
			default:
				// @font-face, etc. skipped leniently.
			}
			continue
		}

		// Qualified style rule: <selector-list> { <declarations> }
		selStart := i
		for i < n && src[i] != '{' && src[i] != '}' {
			if src[i] == '\\' && i+1 < n {
				i += 2
				continue
			}
			if src[i] == '"' || src[i] == '\'' {
				i = skipCSSString(src, i)
				continue
			}
			i++
		}
		if i >= n || src[i] != '{' {
			if i < n {
				i++
			}
			continue
		}
		selText := strings.TrimSpace(src[selStart:i])
		closeIdx := findMatchingBrace(src, i)
		body := src[i+1 : closeIdx]
		if closeIdx < n {
			i = closeIdx + 1
		} else {
			i = n
		}

		sels, selDiags := parseSelectorListInto(selText, &ss.arena)
		*diags = append(*diags, selDiags...)
		if len(sels) == 0 {
			continue
		}
		decls := parseDeclarationsInto(body, &ss.arena)
		if len(decls) == 0 {
			continue
		}
		*rulesDst = append(*rulesDst, cssRule{
			selectors: sels,
			decls:     decls,
			order:     ss.nextOrder,
			layer:     ss.layer,
		})
		ss.nextOrder++
	}
}

func skipCSSString(src string, start int) int {
	n := len(src)
	q := src[start]
	i := start + 1
	for i < n {
		if src[i] == '\\' && i+1 < n {
			if src[i+1] == '\r' && i+2 < n && src[i+2] == '\n' {
				i += 3
				continue
			}
			i += 2
			continue
		}
		if src[i] == q {
			return i + 1
		}
		if src[i] == '\n' || src[i] == '\r' || src[i] == '\f' {
			return i
		}
		i++
	}
	return n
}

func isCSSSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// parseStoredMediaQuery checks for (prefers-reduced-motion...) or (prefers-color-scheme...).
func parseStoredMediaQuery(prelude string) (mediaKind, string, bool) {
	s := strings.TrimSpace(strings.ToLower(prelude))
	// Strip optional leading "screen and " / "all and ".
	if after, ok := strings.CutPrefix(s, "screen"); ok {
		s = strings.TrimSpace(after)
		s = strings.TrimSpace(strings.TrimPrefix(s, "and"))
	} else if after, ok := strings.CutPrefix(s, "all"); ok {
		s = strings.TrimSpace(after)
		s = strings.TrimSpace(strings.TrimPrefix(s, "and"))
	}
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return 0, "", false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	// Reject nested compound conditions with additional parens for now.
	if strings.ContainsAny(inner, "()") {
		return 0, "", false
	}
	feat, val, hasColon := strings.Cut(inner, ":")
	feat = strings.TrimSpace(feat)
	val = strings.TrimSpace(val)
	switch feat {
	case "prefers-reduced-motion":
		if !hasColon {
			val = "reduce"
		}
		if val == "reduce" || val == "no-preference" {
			return mediaReducedMotion, val, true
		}
	case "prefers-color-scheme":
		if val == "dark" || val == "light" {
			return mediaColorScheme, val, true
		}
	}
	return 0, "", false
}

func parseKeyframesBlock(prelude, body string) *cssKeyframesRule {
	name := strings.TrimSpace(prelude)
	if len(name) >= 2 && ((name[0] == '"' && name[len(name)-1] == '"') || (name[0] == '\'' && name[len(name)-1] == '\'')) {
		name = name[1 : len(name)-1]
	}
	if name == "" || strings.EqualFold(name, "none") {
		return nil
	}

	// Bucket stops by 2e-9 intervals (floor(off*5e8)); any stop within 1e-9 of off
	// lies in bucket b-1, b, or b+1, and each bucket holds at most two stops.
	type stopAccum struct {
		offset  float64
		decls   []Decl
		declIdx map[string]int
	}
	var stops []stopAccum
	buckets := make(map[int64][]int)

	n := len(body)
	i := 0
	for i < n {
		for i < n && (isCSSSpace(body[i]) || body[i] == ';' || body[i] == '}') {
			i++
		}
		if i >= n {
			break
		}
		selStart := i
		for i < n && body[i] != '{' && body[i] != '}' {
			if body[i] == '"' || body[i] == '\'' {
				i = skipCSSString(body, i)
				continue
			}
			i++
		}
		if i >= n || body[i] != '{' {
			if i < n {
				i++
			}
			continue
		}
		selText := strings.TrimSpace(body[selStart:i])
		closeIdx := findMatchingBrace(body, i)
		declBody := body[i+1 : closeIdx]
		if closeIdx < n {
			i = closeIdx + 1
		} else {
			i = n
		}

		offsets := parseKeyframeSelectors(selText)
		if len(offsets) == 0 {
			continue
		}
		rawDecls := parseDeclarations(declBody)
		// Spec §3: !important inside @keyframes is ignored.
		// Expand marker shorthand into marker-start/mid/end so longhand overrides work per CSS cascade.
		var filtered []Decl
		for _, d := range rawDecls {
			if d.Important {
				continue
			}
			if d.Name == "marker" {
				filtered = append(filtered,
					Decl{Name: "marker-start", Value: d.Value},
					Decl{Name: "marker-mid", Value: d.Value},
					Decl{Name: "marker-end", Value: d.Value},
				)
				continue
			}
			filtered = append(filtered, d)
		}
		if len(filtered) == 0 {
			continue
		}

		for _, off := range offsets {
			b := int64(math.Floor(off * 5e8))
			matchIdx := -1
			for nb := b - 1; nb <= b+1; nb++ {
				for _, idx := range buckets[nb] {
					if math.Abs(stops[idx].offset-off) < 1e-9 {
						if matchIdx < 0 || idx < matchIdx {
							matchIdx = idx
						}
					}
				}
			}
			if matchIdx >= 0 {
				stops[matchIdx].decls, stops[matchIdx].declIdx = mergeKeyframeDecls(stops[matchIdx].decls, stops[matchIdx].declIdx, filtered)
			} else {
				decls, declIdx := mergeKeyframeDecls(nil, nil, filtered)
				idx := len(stops)
				buckets[b] = append(buckets[b], idx)
				stops = append(stops, stopAccum{offset: off, decls: decls, declIdx: declIdx})
			}
		}
	}

	sort.Slice(stops, func(i, j int) bool {
		return stops[i].offset < stops[j].offset
	})
	out := make([]rawKeyframeStop, len(stops))
	for i, s := range stops {
		out[i] = rawKeyframeStop{offset: s.offset, decls: s.decls}
	}
	return &cssKeyframesRule{name: name, stops: out}
}

func mergeKeyframeDecls(base []Decl, idxMap map[string]int, add []Decl) ([]Decl, map[string]int) {
	if idxMap == nil && len(base)+len(add) > 8 {
		idxMap = make(map[string]int, len(base)+len(add))
		for i, d := range base {
			idxMap[d.Name] = i
		}
	}
	if idxMap != nil {
		for _, d := range add {
			if pos, ok := idxMap[d.Name]; ok {
				base[pos] = d
			} else {
				idxMap[d.Name] = len(base)
				base = append(base, d)
			}
		}
		return base, idxMap
	}
	for _, d := range add {
		replaced := false
		for i := range base {
			if base[i].Name == d.Name {
				base[i] = d
				replaced = true
				break
			}
		}
		if !replaced {
			base = append(base, d)
		}
	}
	return base, nil
}

func parseKeyframeSelectors(selText string) []float64 {
	parts := strings.Split(selText, ",")
	var out []float64
	for _, p := range parts {
		s := strings.ToLower(strings.TrimSpace(p))
		switch s {
		case "from":
			out = append(out, 0)
		case "to":
			out = append(out, 1)
		default:
			if before, ok := strings.CutSuffix(s, "%"); ok {
				v, err := strconv.ParseFloat(strings.TrimSpace(before), 64)
				if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 100 {
					out = append(out, v/100.0)
				}
			}
		}
	}
	return out
}

// parseDeclarations parses a CSS declaration list (body of a rule or inline style="...").
// Respects comments, strings, and parentheses (e.g. url(...), cubic-bezier(...)).
func parseDeclarations(body string) []Decl {
	return parseDeclarationsInto(body, nil)
}

func parseDeclarationsInto(body string, a *cssArena) []Decl {
	if strings.Contains(body, "/*") {
		body = stripCSSComments(body)
	}
	var decls []Decl
	var start int
	if a != nil {
		start = len(a.decls)
	}
	n := len(body)
	i := 0
	for i < n {
		// Split on top-level ';'
		s0 := i
		paren := 0
		for i < n {
			c := body[i]
			if c == '"' || c == '\'' {
				i = skipCSSString(body, i)
				continue
			}
			if c == '(' {
				paren++
			} else if c == ')' && paren > 0 {
				paren--
			} else if c == ';' && paren == 0 {
				break
			}
			i++
		}
		chunk := strings.TrimSpace(body[s0:i])
		if i < n && body[i] == ';' {
			i++
		}
		if chunk == "" {
			continue
		}

		// Find top-level ':'
		colon := -1
		for j := 0; j < len(chunk); j++ {
			c := chunk[j]
			if c == '"' || c == '\'' {
				j = skipCSSString(chunk, j) - 1
				continue
			}
			if c == ':' {
				colon = j
				break
			}
		}
		if colon <= 0 {
			continue
		}
		rawName := strings.TrimSpace(chunk[:colon])
		name := rawName
		if !strings.HasPrefix(name, "--") {
			name = asciiLowerString(name)
		}
		val := strings.TrimSpace(chunk[colon+1:])
		if name == "" || val == "" {
			continue
		}
		val, important := stripImportant(val)
		if val == "" {
			continue
		}
		d := Decl{
			Name:      name,
			Value:     val,
			Important: important,
		}
		if a != nil {
			slabAppend(&a.decls, &start, d)
		} else {
			decls = append(decls, d)
		}
	}
	if a != nil {
		if len(a.decls) == start {
			return nil
		}
		return a.decls[start:len(a.decls):len(a.decls)]
	}
	return decls
}

func stripImportant(val string) (string, bool) {
	// Look for trailing `!` followed by optional whitespace and `important` (case-insensitive).
	bang := strings.LastIndexByte(val, '!')
	if bang < 0 {
		return val, false
	}
	tail := strings.TrimSpace(val[bang+1:])
	if strings.EqualFold(tail, "important") {
		return strings.TrimSpace(val[:bang]), true
	}
	return val, false
}

// parseSelectorList parses comma-separated selectors, skipping unsupported ones leniently.
func parseSelectorList(raw string) ([]cssSelector, []Diag) {
	return parseSelectorListInto(raw, nil)
}

func parseSelectorListInto(raw string, a *cssArena) ([]cssSelector, []Diag) {
	var out []cssSelector
	var diags []Diag
	var start int
	if a != nil {
		start = len(a.sels)
	}
	addOne := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		sel, ok := parseSingleSelectorInto(p, a)
		if !ok {
			diags = append(diags, Diag{Elem: -1, Message: "unsupported CSS selector: " + p})
			return
		}
		if a != nil {
			slabAppend(&a.sels, &start, sel)
		} else {
			out = append(out, sel)
		}
	}
	if strings.IndexByte(raw, ',') < 0 {
		addOne(raw)
	} else {
		for _, p := range splitTopLevelComma(raw) {
			addOne(p)
		}
	}
	if a != nil {
		if len(a.sels) == start {
			return nil, diags
		}
		return a.sels[start:len(a.sels):len(a.sels)], diags
	}
	return out, diags
}

func splitTopLevelComma(s string) []string {
	var out []string
	n := len(s)
	start := 0
	paren := 0
	bracket := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if c == '\\' && i+1 < n {
			i++
			continue
		}
		if c == '"' || c == '\'' {
			i = skipCSSString(s, i) - 1
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ',':
			if paren == 0 && bracket == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func parseSingleSelector(raw string) (cssSelector, bool) {
	return parseSingleSelectorInto(raw, nil)
}

func parseSingleSelectorInto(raw string, a *cssArena) (cssSelector, bool) {
	var parts []selectorPart
	var partStart int
	if a != nil {
		partStart = len(a.parts)
	}
	var spec specificity

	i := 0
	n := len(raw)
	nextComb := combNone
	sibling := false
	partCount := 0

	for i < n {
		// Skip whitespace and check for combinators.
		sawSpace := false
		for i < n && isCSSSpace(raw[i]) {
			sawSpace = true
			i++
		}
		if i >= n {
			break
		}
		if raw[i] == '>' || raw[i] == '+' || raw[i] == '~' {
			if partCount == 0 {
				if a != nil {
					a.parts = a.parts[:partStart]
				}
				return cssSelector{}, false
			}
			switch raw[i] {
			case '>':
				nextComb = combChild
			case '+':
				nextComb = combNext
			case '~':
				nextComb = combLater
			}
			sibling = sibling || nextComb != combChild
			i++
			for i < n && isCSSSpace(raw[i]) {
				i++
			}
			if i >= n {
				if a != nil {
					a.parts = a.parts[:partStart]
				}
				return cssSelector{}, false
			}
		} else if partCount > 0 && nextComb == combNone {
			if !sawSpace {
				if a != nil {
					a.parts = a.parts[:partStart]
				}
				return cssSelector{}, false
			}
			nextComb = combDescendant
		}

		// Parse one compound selector: optional (tag | *) followed by any number of (.class | #id | [attr...]).
		comp, consumed, ok := parseCompoundSelectorInto(raw[i:], 0, a)
		if !ok || consumed == 0 || comp.never() {
			if a != nil {
				a.parts = a.parts[:partStart]
			}
			return cssSelector{}, false
		}
		i += consumed

		cs := comp.specificity()
		spec.id += cs.id
		spec.class += cs.class
		spec.typ += cs.typ
		sp := selectorPart{comb: nextComb, comp: comp}
		if a != nil {
			slabAppend(&a.parts, &partStart, sp)
		} else {
			parts = append(parts, sp)
		}
		partCount++
		nextComb = combNone
	}

	if partCount == 0 || nextComb != combNone {
		if a != nil {
			a.parts = a.parts[:partStart]
		}
		return cssSelector{}, false
	}
	if sibling && partCount > 64 {
		if a != nil {
			a.parts = a.parts[:partStart]
		}
		return cssSelector{}, false
	}
	if a != nil {
		parts = a.parts[partStart:len(a.parts):len(a.parts)]
	}
	return cssSelector{parts: parts, spec: spec, sibling: sibling}, true
}

func parseCompoundSelector(s string, depth int) (compoundSelector, int, bool) {
	return parseCompoundSelectorInto(s, depth, nil)
}

func parseCompoundSelectorInto(s string, depth int, a *cssArena) (compoundSelector, int, bool) {
	var comp compoundSelector
	var clsStart int
	clsCount := 0
	if a != nil {
		clsStart = len(a.classes)
	}
	rollback := func() {
		if a != nil && clsCount > 0 {
			a.classes = a.classes[:clsStart]
		}
	}
	i := 0
	n := len(s)

	// Optional universal '*' or type name at start.
	if i < n && s[i] == '*' {
		comp.universal = true
		i++
	} else if tag, nextI, ok := parseCSSIdent(s, i); ok {
		comp.tag = tag
		i = nextI
	}

	// Zero or more .class, #id, or [attr...] simple selectors.
	for i < n {
		c := s[i]
		if isCSSSpace(c) || c == '>' || c == '+' || c == '~' {
			break
		}
		switch c {
		case '.':
			i++
			cls, nextI, ok := parseSelectorName(s, i)
			if !ok {
				rollback()
				return compoundSelector{}, 0, false
			}
			i = nextI
			if a != nil {
				slabAppend(&a.classes, &clsStart, cls)
			} else {
				comp.classes = append(comp.classes, cls)
			}
			clsCount++
		case '#':
			i++
			id, nextI, ok := parseSelectorName(s, i)
			if !ok {
				rollback()
				return compoundSelector{}, 0, false
			}
			i = nextI
			// If multiple #id in same compound, fail if they conflict; otherwise keep.
			if comp.id != "" && comp.id != id {
				rollback()
				return compoundSelector{}, 0, false
			}
			comp.id = id
		case '[':
			attr, consumed, ok := parseAttrSelector(s[i:])
			if !ok || consumed == 0 {
				rollback()
				return compoundSelector{}, 0, false
			}
			i += consumed
			comp.attrs = append(comp.attrs, attr)
		case ':':
			i++
			if name, nextI, ok := parseCSSIdent(s, i); ok && strings.EqualFold(name, "root") {
				i = nextI
				comp.root = true
				continue
			}
			p, spec, nextI, ok := parsePseudo(s, i, depth)
			if !ok {
				rollback()
				return compoundSelector{}, 0, false
			}
			i = nextI
			comp.pseudos = append(comp.pseudos, p)
			comp.pseudoSpec.id += spec.id
			comp.pseudoSpec.class += spec.class
			comp.pseudoSpec.typ += spec.typ
		default:
			rollback()
			return compoundSelector{}, 0, false
		}
	}

	if a != nil && clsCount > 0 {
		comp.classes = a.classes[clsStart:len(a.classes):len(a.classes)]
	}
	if !comp.universal && !comp.root && comp.tag == "" && comp.id == "" && len(comp.classes) == 0 && len(comp.attrs) == 0 && len(comp.pseudos) == 0 {
		return compoundSelector{}, 0, false
	}
	return comp, i, true
}

// parseAttrSelector parses a CSS Selectors Level 4 attribute selector starting at s[0] == '['.
func parseAttrSelector(s string) (attrSelector, int, bool) {
	n := len(s)
	if n < 3 || s[0] != '[' {
		return attrSelector{}, 0, false
	}
	i := 1
	for i < n && isCSSSpace(s[i]) {
		i++
	}
	if i >= n {
		return attrSelector{}, 0, false
	}

	// Parse attribute name with optional CSS namespace prefix (*|attr, |attr, or xlink|attr).
	var name string
	if s[i] == '*' && i+1 < n && s[i+1] == '|' {
		i += 2
		ident, nextI, ok := parseCSSIdent(s, i)
		if !ok {
			return attrSelector{}, 0, false
		}
		name = ident
		i = nextI
	} else if s[i] == '|' {
		i++
		ident, nextI, ok := parseCSSIdent(s, i)
		if !ok {
			return attrSelector{}, 0, false
		}
		name = ident
		i = nextI
	} else {
		ident, nextI, ok := parseCSSIdent(s, i)
		if !ok {
			return attrSelector{}, 0, false
		}
		i = nextI
		// Namespace prefix: ident|local (must NOT be followed by '=' which is the |= operator).
		if i < n && s[i] == '|' && (i+1 >= n || s[i+1] != '=') {
			if !strings.EqualFold(ident, "xlink") {
				return attrSelector{}, 0, false
			}
			i++
			local, nextI2, ok := parseCSSIdent(s, i)
			if !ok {
				return attrSelector{}, 0, false
			}
			name = "xlink:" + local
			i = nextI2
		} else {
			name = ident
		}
	}

	for i < n && isCSSSpace(s[i]) {
		i++
	}
	if i >= n {
		return attrSelector{}, 0, false
	}

	// Presence selector: [attr]
	if s[i] == ']' {
		return attrSelector{name: name, op: attrExists}, i + 1, true
	}

	// Matcher operator.
	var op attrOp
	switch s[i] {
	case '=':
		op = attrExact
		i++
	case '~':
		if i+1 >= n || s[i+1] != '=' {
			return attrSelector{}, 0, false
		}
		op = attrWord
		i += 2
	case '|':
		if i+1 >= n || s[i+1] != '=' {
			return attrSelector{}, 0, false
		}
		op = attrDash
		i += 2
	case '^':
		if i+1 >= n || s[i+1] != '=' {
			return attrSelector{}, 0, false
		}
		op = attrPrefix
		i += 2
	case '$':
		if i+1 >= n || s[i+1] != '=' {
			return attrSelector{}, 0, false
		}
		op = attrSuffix
		i += 2
	case '*':
		if i+1 >= n || s[i+1] != '=' {
			return attrSelector{}, 0, false
		}
		op = attrSubstring
		i += 2
	default:
		return attrSelector{}, 0, false
	}

	for i < n && isCSSSpace(s[i]) {
		i++
	}
	if i >= n {
		return attrSelector{}, 0, false
	}

	// Attribute value: quoted <string-token> or unquoted <ident-token>.
	var val string
	if s[i] == '"' || s[i] == '\'' {
		v, nextI, ok := parseCSSString(s, i)
		if !ok {
			return attrSelector{}, 0, false
		}
		val = v
		i = nextI
	} else {
		v, nextI, ok := parseCSSIdent(s, i)
		if !ok {
			return attrSelector{}, 0, false
		}
		val = v
		i = nextI
	}

	for i < n && isCSSSpace(s[i]) {
		i++
	}
	if i >= n {
		return attrSelector{}, 0, false
	}

	// Optional case-sensitivity modifier: i / I (ASCII case-insensitive) or s / S (case-sensitive).
	fold := false
	if s[i] != ']' {
		flag, nextI, ok := parseCSSIdent(s, i)
		if !ok || len(flag) != 1 {
			return attrSelector{}, 0, false
		}
		switch flag[0] {
		case 'i', 'I':
			fold = true
		case 's', 'S':
			fold = false
		default:
			return attrSelector{}, 0, false
		}
		i = nextI
		for i < n && isCSSSpace(s[i]) {
			i++
		}
	}

	if i >= n || s[i] != ']' {
		return attrSelector{}, 0, false
	}
	return attrSelector{name: name, op: op, val: val, fold: fold}, i + 1, true
}

func cssHexVal(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func isValidCSSEscape(s string, i int) bool {
	return i < len(s) && s[i] == '\\' && i+1 < len(s) && s[i+1] != '\n' && s[i+1] != '\r' && s[i+1] != '\f'
}

// consumeCSSEscape decodes a CSS escape sequence starting at s[i] == '\\' per CSS Syntax §4.3.7.
func consumeCSSEscape(s string, i int) (rune, int, bool) {
	n := len(s)
	if !isValidCSSEscape(s, i) {
		return 0, i, false
	}
	i++ // skip '\\'
	if d, ok := cssHexVal(s[i]); ok {
		cp := uint32(d)
		i++
		for count := 1; count < 6 && i < n; count++ {
			hd, ok := cssHexVal(s[i])
			if !ok {
				break
			}
			cp = (cp << 4) | uint32(hd)
			i++
		}
		// Optional single trailing CSS whitespace (\r\n counts as one).
		if i < n {
			if s[i] == '\r' && i+1 < n && s[i+1] == '\n' {
				i += 2
			} else if isCSSSpace(s[i]) {
				i++
			}
		}
		if cp == 0 || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) {
			return utf8.RuneError, i, true
		}
		return rune(cp), i, true
	}
	r, sz := utf8.DecodeRuneInString(s[i:])
	return r, i + sz, true
}

func isIdentStartByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

// parseCSSIdent parses a CSS <ident-token> starting at s[start], decoding CSS escapes.
func parseCSSIdent(s string, start int) (string, int, bool) {
	n := len(s)
	if start >= n {
		return "", start, false
	}
	// Verify valid ident start per CSS Syntax §4.3.9.
	switch c := s[start]; {
	case c == '-':
		if start+1 >= n {
			return "", start, false
		}
		c1 := s[start+1]
		if c1 != '-' && !isIdentStartByte(c1) && !isValidCSSEscape(s, start+1) {
			return "", start, false
		}
	case isIdentStartByte(c):
	case c == '\\':
		if !isValidCSSEscape(s, start) {
			return "", start, false
		}
	default:
		return "", start, false
	}

	i := start
	for i < n && isCSSIdentChar(s[i]) {
		i++
	}
	if i >= n || s[i] != '\\' || !isValidCSSEscape(s, i) {
		return s[start:i], i, true
	}

	var b strings.Builder
	b.WriteString(s[start:i])
	for i < n {
		if isCSSIdentChar(s[i]) {
			b.WriteByte(s[i])
			i++
			continue
		}
		if s[i] == '\\' && isValidCSSEscape(s, i) {
			r, nextI, ok := consumeCSSEscape(s, i)
			if !ok {
				return "", start, false
			}
			b.WriteRune(r)
			i = nextI
			continue
		}
		break
	}
	return b.String(), i, true
}

// parseSelectorName parses a .class or #id name (allowing digits as in SVG IDs, plus CSS escapes).
func parseSelectorName(s string, start int) (string, int, bool) {
	n := len(s)
	i := start
	for i < n && isCSSIdentChar(s[i]) {
		i++
	}
	if i < n && s[i] == '\\' && isValidCSSEscape(s, i) {
		var b strings.Builder
		b.WriteString(s[start:i])
		for i < n {
			if isCSSIdentChar(s[i]) {
				b.WriteByte(s[i])
				i++
				continue
			}
			if s[i] == '\\' && isValidCSSEscape(s, i) {
				r, nextI, ok := consumeCSSEscape(s, i)
				if !ok {
					return "", start, false
				}
				b.WriteRune(r)
				i = nextI
				continue
			}
			break
		}
		if b.Len() == 0 {
			return "", start, false
		}
		return b.String(), i, true
	}
	if i == start {
		return "", start, false
	}
	return s[start:i], i, true
}

// parseCSSString parses a quoted CSS string starting at s[start] ('"' or '\”), decoding CSS escapes.
func parseCSSString(s string, start int) (string, int, bool) {
	n := len(s)
	if start >= n || (s[start] != '"' && s[start] != '\'') {
		return "", start, false
	}
	q := s[start]
	i := start + 1
	// Fast path: no escapes and no newlines before closing quote.
	for i < n {
		c := s[i]
		if c == q {
			return s[start+1 : i], i + 1, true
		}
		if c == '\\' {
			break
		}
		if c == '\n' || c == '\r' || c == '\f' {
			return "", start, false
		}
		i++
	}
	if i >= n {
		return "", start, false
	}

	var b strings.Builder
	b.WriteString(s[start+1 : i])
	for i < n {
		c := s[i]
		if c == q {
			return b.String(), i + 1, true
		}
		if c == '\n' || c == '\r' || c == '\f' {
			return "", start, false
		}
		if c == '\\' {
			if i+1 >= n {
				return "", start, false
			}
			// Escaped newline is a line continuation (dropped completely per CSS Syntax §4.3.7).
			if s[i+1] == '\r' && i+2 < n && s[i+2] == '\n' {
				i += 3
				continue
			}
			if s[i+1] == '\n' || s[i+1] == '\r' || s[i+1] == '\f' {
				i += 2
				continue
			}
			r, nextI, ok := consumeCSSEscape(s, i)
			if !ok {
				return "", start, false
			}
			b.WriteRune(r)
			i = nextI
			continue
		}
		b.WriteByte(c)
		i++
	}
	return "", start, false
}

func isCSSIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '-' || b >= 0x80
}

func isCSSIdentChar(b byte) bool {
	return isCSSIdentStart(b) || (b >= '0' && b <= '9')
}

// --- CSS animation shorthand & longhand parsing ---

type cssAnimDeclSet struct {
	names      []string
	durations  []string
	timings    []string
	delays     []string
	iterations []string
	directions []string
	fillModes  []string
	playStates []string
}

func (s *cssAnimDeclSet) applyDecl(d Decl) {
	switch d.Name {
	case "animation", "-webkit-animation":
		items := splitTopLevelComma(d.Value)
		s.names = make([]string, 0, len(items))
		s.durations = make([]string, 0, len(items))
		s.timings = make([]string, 0, len(items))
		s.delays = make([]string, 0, len(items))
		s.iterations = make([]string, 0, len(items))
		s.directions = make([]string, 0, len(items))
		s.fillModes = make([]string, 0, len(items))
		s.playStates = make([]string, 0, len(items))
		for _, item := range items {
			sh := parseAnimationShorthandItem(item)
			s.names = append(s.names, sh.name)
			s.durations = append(s.durations, sh.duration)
			s.timings = append(s.timings, sh.timing)
			s.delays = append(s.delays, sh.delay)
			s.iterations = append(s.iterations, sh.iteration)
			s.directions = append(s.directions, sh.direction)
			s.fillModes = append(s.fillModes, sh.fillMode)
			s.playStates = append(s.playStates, sh.playState)
		}
	case "animation-name", "-webkit-animation-name":
		s.names = splitTrimmedComma(d.Value)
	case "animation-duration", "-webkit-animation-duration":
		s.durations = splitTrimmedComma(d.Value)
	case "animation-timing-function", "-webkit-animation-timing-function":
		s.timings = splitTrimmedComma(d.Value)
	case "animation-delay", "-webkit-animation-delay":
		s.delays = splitTrimmedComma(d.Value)
	case "animation-iteration-count", "-webkit-animation-iteration-count":
		s.iterations = splitTrimmedComma(d.Value)
	case "animation-direction", "-webkit-animation-direction":
		s.directions = splitTrimmedComma(d.Value)
	case "animation-fill-mode", "-webkit-animation-fill-mode":
		s.fillModes = splitTrimmedComma(d.Value)
	case "animation-play-state", "-webkit-animation-play-state":
		s.playStates = splitTrimmedComma(d.Value)
	}
}

func splitTrimmedComma(s string) []string {
	parts := splitTopLevelComma(s)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

type animShorthandItem struct {
	name      string
	duration  string
	timing    string
	delay     string
	iteration string
	direction string
	fillMode  string
	playState string
}

// tokenizeCSSValues splits a value string by whitespace while keeping (...) and quoted strings intact.
func tokenizeCSSValues(s string) []string {
	var out []string
	n := len(s)
	i := 0
	for i < n {
		for i < n && isCSSSpace(s[i]) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		paren := 0
		for i < n {
			c := s[i]
			if c == '"' || c == '\'' {
				i = skipCSSString(s, i)
				continue
			}
			if c == '(' {
				paren++
			} else if c == ')' && paren > 0 {
				paren--
			} else if isCSSSpace(c) && paren == 0 {
				break
			}
			i++
		}
		out = append(out, s[start:i])
	}
	return out
}

func parseAnimationShorthandItem(item string) animShorthandItem {
	res := animShorthandItem{
		name:      "none",
		duration:  "0s",
		timing:    "ease",
		delay:     "0s",
		iteration: "1",
		direction: "normal",
		fillMode:  "none",
		playState: "running",
	}
	tokens := tokenizeCSSValues(strings.TrimSpace(item))
	var (
		hasDur, hasDelay, hasTiming, hasIter, hasDir, hasFill, hasPlay, hasName bool
	)

	for i, tok := range tokens {
		low := strings.ToLower(tok)

		// 1. Time (1st = duration, 2nd = delay). Check strict CSS time (s/ms),
		//    plus SVGO-minified unitless 0 when an iteration-count is already set or appears later.
		//    Note: bare nonzero number is iteration-count, NOT time!
		isTime := isCSSTimeToken(low) || (isUnitlessZeroToken(low) && (hasIter || hasLaterIterToken(tokens[i+1:])))
		if !hasDur && isTime {
			res.duration = tok
			hasDur = true
			continue
		}
		if hasDur && !hasDelay && isTime {
			res.delay = tok
			hasDelay = true
			continue
		}

		// 2. Timing function
		if !hasTiming && isTimingFuncToken(low) {
			res.timing = tok
			hasTiming = true
			continue
		}

		// 3. Iteration count
		if !hasIter && (low == "infinite" || isNonNegNumber(low)) {
			res.iteration = tok
			hasIter = true
			continue
		}

		// 4. Direction
		if !hasDir && (low == "normal" || low == "reverse" || low == "alternate" || low == "alternate-reverse") {
			res.direction = low
			hasDir = true
			continue
		}

		// 5. Fill mode
		if !hasFill && (low == "forwards" || low == "backwards" || low == "both") {
			res.fillMode = low
			hasFill = true
			continue
		}

		// 6. Play state
		if !hasPlay && (low == "running" || low == "paused") {
			res.playState = low
			hasPlay = true
			continue
		}

		// 7. Special case: "none" (can be fill-mode or animation-name)
		if low == "none" {
			if !hasFill {
				res.fillMode = "none"
				hasFill = true
			} else if !hasName {
				res.name = "none"
				hasName = true
			}
			continue
		}

		// 8. Animation name (unquote if string)
		if !hasName {
			name := tok
			if len(name) >= 2 && ((name[0] == '"' && name[len(name)-1] == '"') || (name[0] == '\'' && name[len(name)-1] == '\'')) {
				name = name[1 : len(name)-1]
			}
			res.name = name
			hasName = true
		}
	}
	return res
}

func isCSSTimeToken(low string) bool {
	if isCSSMathFunc(low) {
		_, err := parseCSSTime(low)
		return err == nil
	}
	if strings.HasSuffix(low, "ms") {
		v, err := strconv.ParseFloat(low[:len(low)-2], 64)
		return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	if strings.HasSuffix(low, "s") {
		v, err := strconv.ParseFloat(low[:len(low)-1], 64)
		return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	return false
}

func isUnitlessZeroToken(low string) bool {
	v, err := strconv.ParseFloat(low, 64)
	return err == nil && v == 0
}

func hasLaterIterToken(rest []string) bool {
	for _, t := range rest {
		low := strings.ToLower(t)
		if low == "infinite" || isNonNegNumber(low) {
			return true
		}
	}
	return false
}

func isTimingFuncToken(low string) bool {
	switch low {
	case "linear", "ease", "ease-in", "ease-out", "ease-in-out", "step-start", "step-end":
		return true
	}
	return strings.HasPrefix(low, "cubic-bezier(") ||
		strings.HasPrefix(low, "steps(") ||
		strings.HasPrefix(low, "linear(")
}

func isNonNegNumber(s string) bool {
	if isCSSMathFunc(s) {
		v, err := parseCSSNumber(s)
		return err == nil && v >= 0
	}
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}
