// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"slices"
	"strings"
)

// ContainsVar reports whether s contains a CSS var(...) functional notation
// (ASCII case-insensitive).
func ContainsVar(s string) bool {
	n := len(s)
	for i := 0; i+4 <= n; i++ {
		if (s[i] == 'v' || s[i] == 'V') &&
			(s[i+1] == 'a' || s[i+1] == 'A') &&
			(s[i+2] == 'r' || s[i+2] == 'R') &&
			s[i+3] == '(' {
			return true
		}
	}
	return false
}

func hasCustomPropsImpl(s *Stylesheet) bool {
	if s == nil || s.impl == nil {
		return false
	}
	ss, ok := s.impl.(*stylesheetImpl)
	return ok && ss.hasCustomProps
}

func resolveVarImpl(s *Stylesheet, e ElemID, val string) (string, bool) {
	if !ContainsVar(val) {
		return val, true
	}
	var vars map[string]string
	if s != nil && s.impl != nil {
		if ss, ok := s.impl.(*stylesheetImpl); ok && e >= 0 && int(e) < len(ss.elemVars) {
			vars = ss.elemVars[e]
		}
	}
	return resolveVarDepth(val, vars, nil, 0)
}

func (ss *stylesheetImpl) resolveVar(e ElemID, val string) (string, bool) {
	if !ContainsVar(val) {
		return val, true
	}
	var vars map[string]string
	if ss != nil && e >= 0 && int(e) < len(ss.elemVars) {
		vars = ss.elemVars[e]
	}
	return resolveVarDepth(val, vars, nil, 0)
}

func buildCustomProps(sheet *Stylesheet, ss *stylesheetImpl, sv SceneView) {
	if sv == nil || sv.Elems() == 0 {
		return
	}
	// Quick scan: skip all allocation if no rule or inline style declares a
	// custom property or calls var().
	found := false
	for ri := range ss.rules {
		for _, d := range ss.rules[ri].decls {
			if strings.HasPrefix(d.Name, "--") || ContainsVar(d.Value) {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		for i := range sv.Elems() {
			if st, ok := sv.RawAttr(ElemID(i), "style"); ok {
				if strings.Contains(st, "--") || ContainsVar(st) {
					found = true
					break
				}
			}
		}
	}
	if !found {
		return
	}

	ss.hasCustomProps = true
	n := sv.Elems()
	elemVars := make([]map[string]string, n)
	for i := range n {
		e := ElemID(i)
		var parentVars map[string]string
		if p := sv.Parent(e); p >= 0 && int(p) < i {
			parentVars = elemVars[p]
		}
		decls := collectElementCSSDecls(sheet, sv, e)
		var own map[string]string
		for _, d := range decls {
			if !strings.HasPrefix(d.Name, "--") {
				continue
			}
			if own == nil {
				own = make(map[string]string, len(parentVars)+2)
				for k, v := range parentVars {
					own[k] = v
				}
			}
			own[d.Name] = d.Value
		}
		if own != nil {
			elemVars[i] = own
		} else {
			elemVars[i] = parentVars
		}
	}
	ss.elemVars = elemVars
}

const maxVarResolveDepth = 16

func resolveVarDepth(v string, vars map[string]string, stack []string, depth int) (string, bool) {
	if depth > maxVarResolveDepth {
		return "", false
	}
	if !ContainsVar(v) {
		return v, true
	}
	var b strings.Builder
	b.Grow(len(v))
	i := 0
	n := len(v)
	for i < n {
		c := v[i]
		if c == '"' || c == '\'' {
			next := skipCSSString(v, i)
			b.WriteString(v[i:next])
			i = next
			continue
		}
		if i+4 <= n &&
			(c == 'v' || c == 'V') &&
			(v[i+1] == 'a' || v[i+1] == 'A') &&
			(v[i+2] == 'r' || v[i+2] == 'R') &&
			v[i+3] == '(' {
			start := i + 4
			paren := 1
			j := start
			for j < n && paren > 0 {
				ch := v[j]
				if ch == '"' || ch == '\'' {
					j = skipCSSString(v, j)
					continue
				}
				if ch == '(' {
					paren++
				} else if ch == ')' {
					paren--
					if paren == 0 {
						break
					}
				}
				j++
			}
			if paren != 0 {
				return "", false
			}
			inner := v[start:j]
			name, fallback, hasFallback := splitVarArgs(inner)
			name = strings.TrimSpace(name)
			if !strings.HasPrefix(name, "--") || slices.Contains(stack, name) {
				return "", false
			}
			var repl string
			if rawVal, ok := vars[name]; ok {
				res, ok2 := resolveVarDepth(rawVal, vars, append(stack, name), depth+1)
				if !ok2 {
					return "", false
				}
				repl = res
			} else if hasFallback {
				res, ok2 := resolveVarDepth(strings.TrimSpace(fallback), vars, stack, depth+1)
				if !ok2 {
					return "", false
				}
				repl = res
			} else {
				return "", false
			}
			b.WriteString(repl)
			i = j + 1
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), true
}

func splitVarArgs(inner string) (name, fallback string, hasFallback bool) {
	paren := 0
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c == '"' || c == '\'' {
			i = skipCSSString(inner, i) - 1
			continue
		}
		if c == '(' {
			paren++
		} else if c == ')' && paren > 0 {
			paren--
		} else if c == ',' && paren == 0 {
			return inner[:i], inner[i+1:], true
		}
	}
	return inner, "", false
}
