// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"strings"

	"github.com/ironpark/svgx/internal/svganim"
)

func parseInlineDecls(raw string) []svganim.Decl {
	if decls := svganim.ParseDecls(raw); decls != nil {
		return decls
	}
	cleaned := stripCSSComments(raw)
	var out []svganim.Decl
	for decl := range strings.SplitSeq(cleaned, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		v, imp := stripImportant(strings.TrimSpace(v))
		out = append(out, svganim.Decl{Name: k, Value: v, Important: imp})
	}
	return out
}

func stripImportant(v string) (string, bool) {
	lv := strings.ToLower(strings.TrimSpace(v))
	if strings.HasSuffix(lv, "!important") {
		rest := strings.TrimSpace(v[:len(v)-len("!important")])
		return rest, true
	}
	// Handle whitespace between '!' and 'important', e.g. "! important".
	if idx := strings.LastIndexByte(v, '!'); idx >= 0 {
		if strings.EqualFold(strings.TrimSpace(v[idx+1:]), "important") {
			return strings.TrimSpace(v[:idx]), true
		}
	}
	return v, false
}

// parseBraceAwareClasses extracts simple `.class` rules from CSS text while
// safely skipping comments (/* ... */) and nested at-rules (@keyframes, @media, etc.).
// It preserves declaration order and reports whether any non-simple-class rules were seen.
func parseBraceAwareClasses(data string) (map[string][]svganim.Decl, bool) {
	cleaned := stripCSSComments(data)
	res := map[string][]svganim.Decl{}
	hasAdvanced := false

	i := 0
	n := len(cleaned)
	for i < n {
		// Skip whitespace
		for i < n && (cleaned[i] == ' ' || cleaned[i] == '\t' || cleaned[i] == '\n' || cleaned[i] == '\r') {
			i++
		}
		if i >= n {
			break
		}
		// At-rule (@keyframes, @media, @import, etc.)
		if cleaned[i] == '@' {
			// Scan until ';' or matching '{ ... }'
			for _, name := range [3]string{"@media", "@supports", "@layer"} {
				hasAdvanced = hasAdvanced || len(cleaned)-i >= len(name) && strings.EqualFold(cleaned[i:i+len(name)], name)
			}
			for i < n && cleaned[i] != '{' && cleaned[i] != ';' {
				i++
			}
			if i < n && cleaned[i] == ';' {
				i++
				continue
			}
			if i < n && cleaned[i] == '{' {
				depth := 1
				i++
				for i < n && depth > 0 {
					if cleaned[i] == '{' {
						depth++
					} else if cleaned[i] == '}' {
						depth--
					}
					i++
				}
			}
			continue
		}
		// Regular rule: selector { declarations }
		selStart := i
		inQuote := byte(0)
		for i < n {
			ch := cleaned[i]
			if inQuote != 0 {
				if ch == '\\' && i+1 < n {
					i += 2
					continue
				}
				if ch == inQuote {
					inQuote = 0
				}
				i++
				continue
			}
			if ch == '"' || ch == '\'' {
				inQuote = ch
				i++
				continue
			}
			if ch == '{' || ch == '}' {
				break
			}
			i++
		}
		if i >= n || cleaned[i] != '{' {
			break
		}
		selStr := strings.TrimSpace(cleaned[selStart:i])
		i++ // skip '{'
		bodyStart := i
		depth := 1
		for i < n && depth > 0 {
			if cleaned[i] == '{' {
				depth++
			} else if cleaned[i] == '}' {
				depth--
			}
			if depth > 0 {
				i++
			}
		}
		bodyStr := cleaned[bodyStart:i]
		if i < n && cleaned[i] == '}' {
			i++
		}

		// Check whether any selector is a pure single ".class" before parsing
		// declarations; complex selectors never populate the fallback map.
		var simpleClasses [4]string
		nSimple := 0
		var extraClasses []string
		for sel := range strings.SplitSeq(selStr, ",") {
			sel = strings.TrimSpace(sel)
			if sel == "" {
				continue
			}
			if strings.HasPrefix(sel, ".") && !strings.ContainsAny(sel[1:], " .#>:+~[()") {
				cls := sel[1:]
				if nSimple < len(simpleClasses) {
					simpleClasses[nSimple] = cls
					nSimple++
				} else {
					extraClasses = append(extraClasses, cls)
				}
			} else {
				hasAdvanced = true
			}
		}
		if nSimple == 0 {
			continue
		}

		var decls []svganim.Decl
		for rawDecl := range strings.SplitSeq(bodyStr, ";") {
			rawDecl = strings.TrimSpace(rawDecl)
			if rawDecl == "" {
				continue
			}
			k, v, ok := strings.Cut(rawDecl, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v, imp := stripImportant(strings.TrimSpace(v))
			if imp {
				hasAdvanced = true
			}
			decls = append(decls, svganim.Decl{Name: k, Value: v, Important: imp})
		}
		if len(decls) == 0 {
			continue
		}

		for j := range nSimple {
			cls := simpleClasses[j]
			res[cls] = append(res[cls], decls...)
		}
		for _, cls := range extraClasses {
			res[cls] = append(res[cls], decls...)
		}
	}
	return res, hasAdvanced
}

func stripCSSComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 2
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
