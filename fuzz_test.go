// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ironpark/svgx"
)

const (
	fuzzMaxRawBytes = 32 * 1024
	fuzzMaxBinBytes = 32 * 1024
)

func fuzzFillSentinel(dst *image.RGBA) {
	for i := 0; i < len(dst.Pix); i += 4 {
		dst.Pix[i] = 0x5a
		dst.Pix[i+1] = 0xa5
		dst.Pix[i+2] = 0x3c
		dst.Pix[i+3] = 0xc3
	}
}

func fuzzIsSentinel(dst *image.RGBA) bool {
	for i := 0; i < len(dst.Pix); i += 4 {
		if dst.Pix[i] != 0x5a || dst.Pix[i+1] != 0xa5 || dst.Pix[i+2] != 0x3c || dst.Pix[i+3] != 0xc3 {
			return false
		}
	}
	return true
}

func fuzzCheckLimitUntouched(t *testing.T, label string, err error, dst *image.RGBA) {
	t.Helper()
	if errors.Is(err, svgx.ErrNestingDepth) || errors.Is(err, svgx.ErrExpansionLimit) {
		if !fuzzIsSentinel(dst) {
			t.Fatalf("%s returned %v but modified dst pixels", label, err)
		}
	}
}

func fuzzFloatEq(a, b float64) bool {
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}

func fuzzDeepNestingSVG(depth int) []byte {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">`)
	for range depth {
		b.WriteString(`<g>`)
	}
	b.WriteString(`<rect width="5" height="5" fill="#f00"/>`)
	for range depth {
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

func fuzzDeepUseChainSVG(chain int) []byte {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><rect id="u0" width="5" height="5"/>`)
	for i := 1; i <= chain; i++ {
		fmt.Fprintf(&b, `<g id="u%d"><use href="#u%d"/></g>`, i, i-1)
	}
	fmt.Fprintf(&b, `</defs><use href="#u%d"/></svg>`, chain)
	return []byte(b.String())
}

func fuzzQuadraticUseSVG(n int) []byte {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><g id="a">`)
	for range n {
		b.WriteString(`<path d="M0 0L1 1"/>`)
	}
	b.WriteString(`</g></defs>`)
	for range n {
		b.WriteString(`<use href="#a"/>`)
	}
	b.WriteString(`</svg>`)
	return []byte(b.String())
}

func fuzzRawSVGSeeds() [][]byte {
	seeds := [][]byte{
		// Minimal / empty / corrupt raw bytes.
		{},
		{0x00},
		{0xff, 0xfe, 0xfd, 0x80, 0xc0, 0xaf, 0x00, 0x01},
		[]byte(`<`),
		[]byte(`<svg`),
		[]byte(`</svg>`),
		[]byte(`<svg viewBox="0 0 10 10"><path d="M0`),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><g><rect width="1"`),
		// Entity / DOCTYPE / PI / CDATA / comment garbage.
		[]byte(`<!DOCTYPE svg [<!ENTITY a "xxxxxxxx">]><svg viewBox="0 0 10 10">&a;</svg>`),
		[]byte(`<?xml version="1.0" encoding="utf-8"?><!-- unclosed comment <svg/>`),
		[]byte(`<?target pi?><svg viewBox="0 0 10 10"><!-- c --><![CDATA[<rect/>]]><rect width="1" height="1"/></svg>`),
		// Malformed UTF-8 inside attributes and styles.
		[]byte("<svg viewBox=\"0 0 10 10\"><style>.\xff{fill:#f00}</style><rect id=\"\xfe\" width=\"5\" height=\"5\"/></svg>"),
		// Huge numbers, NaN/Inf, tiny dasharrays, extreme transforms.
		[]byte(`<svg viewBox="0 0 1e308 1e308"><rect x="-1e308" y="1e308" width="1e308" height="1e308" rx="1e300" stroke="#000" stroke-width="1e300" stroke-dasharray="1e-9 1e300"/></svg>`),
		[]byte(`<svg viewBox="0 0 10 10"><path d="M-1000000 5H1000000" stroke="#000" stroke-width="2" stroke-dasharray="0.01" stroke-dashoffset="1e12"/></svg>`),
		[]byte(`<svg viewBox="0 0 10 10"><path d="M0 0L1e30 1e30A1e20 1e20 0 1 1 5 5Z" transform="matrix(1e100,0,0,1e100,1e100,1e100)"/></svg>`),
		[]byte(`<svg viewBox="0 0 10 10"><path d="M1 2 CNaN 0 Inf 0 -Inf 0" fill="none" stroke="#000"/></svg>`),
		[]byte(`<svg viewBox="NaN Inf -Inf 0"><rect width="-5" height="NaN" opacity="Inf"/></svg>`),
		// Deep nesting & expansion bombs.
		fuzzDeepNestingSVG(20),
		fuzzDeepNestingSVG(260),
		fuzzDeepUseChainSVG(260),
		fuzzQuadraticUseSVG(300),
		// Cycles in <use>, <clipPath>, <mask>, <marker>, <linearGradient>.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs><g id="u"><use href="#u"/></g><clipPath id="c" clip-path="url(#c)"><rect width="10" height="10"/></clipPath><mask id="m" mask="url(#m)"><rect width="10" height="10" fill="#fff"/></mask><marker id="k" markerWidth="2" markerHeight="2"><path d="M0 0L1 1" marker-end="url(#k)"/></marker><linearGradient id="g" href="#g"><stop offset="0" stop-color="#f00"/></linearGradient></defs><use href="#u"/><rect width="10" height="10" fill="url(#g)" clip-path="url(#c)" mask="url(#m)"/><path d="M0 0L10 10" stroke="#000" marker-end="url(#k)"/></svg>`),
		// Malformed CSS / SMIL / path / transform / color / gradient / clip / mask / marker attributes.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><style>@keyframes k{0%{fill:url(#x)}100%{transform:rotate(999999deg)}} [a^="b" i][c*=][d|=e] > g + rect:not(x){fill:rgb(999,-1,NaN);animation:k 0s infinite alternate;}</style><rect id="r" class="a b" width="5" height="5"/></svg>`),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><rect id="r" width="5" height="5"><animate attributeName="opacity" values="0;1;NaN;Inf" keyTimes="0;0.5;0.5;1" keySplines="0 0 1 1;2 -5 0 9" calcMode="spline" dur="0s" repeatCount="indefinite" begin="-1e20s;r.begin+1s"/><animateTransform attributeName="transform" type="rotate" from="0 5 5" to="360 5 5" dur="1e-9s" repeatCount="indefinite"/></rect></svg>`),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><path d="M1,2a0,0 0 1,0 1,1c1,2,3,4,5,6q1,2,3,4t5,6s1,2,3,4h1v1zM" transform="translate(1) rotate(45 5 5) skewX(89.9999) skewY(-89.9999) scale(0,0)" fill="hsl(720, 200%, -50%)"/></svg>`),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs><linearGradient id="g" x1="NaN" y1="Inf"><stop offset="-5" stop-color="currentColor" stop-opacity="2"/><stop offset="999" stop-color="#f00"/></linearGradient><marker id="k" viewBox="0 0 0 0" markerWidth="0" markerHeight="-1" orient="auto-start-reverse"><circle r="1"/></marker></defs><rect width="10" height="10" fill="url(#g)"/><path d="M1 1L9 9" stroke="#000" marker-mid="url(#k)"/></svg>`),

		// Rich valid SVG seeds covering all features.
		// 1. Plain shapes + strokes + caps + joins + dashes + transforms (v1 binary).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><g id="g1" transform="translate(1 2) rotate(15)"><rect id="r1" x="2" y="2" width="10" height="8" rx="2" fill="#f00" stroke="#00f" stroke-width="1.5" stroke-dasharray="3 1" stroke-dashoffset="0.5"/><path id="p1" d="M2 14Q12 8 22 14T2 20Z" fill="#0f0" fill-rule="evenodd" stroke="#000" stroke-linecap="round" stroke-linejoin="bevel"/></g></svg>`),
		// 2. currentColor fills & strokes (v2 binary).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" color="#08f"><circle id="c1" cx="12" cy="12" r="8" fill="currentColor" fill-opacity="0.7" stroke="currentColor" stroke-width="2"/></svg>`),
		// 3. Linear & radial gradients + currentColor stops + spreadMethod + gradientTransform.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><linearGradient id="lg" x1="0" y1="0" x2="1" y2="1" spreadMethod="reflect" gradientTransform="rotate(20)"><stop offset="0" stop-color="currentColor"/><stop offset="1" stop-color="#00f" stop-opacity="0.5"/></linearGradient><radialGradient id="rg" cx="0.5" cy="0.5" fx="0.3" fy="0.3" r="0.6" spreadMethod="repeat"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#0a0"/></radialGradient></defs><rect id="r1" x="2" y="2" width="16" height="16" fill="url(#lg)"/><circle id="c1" cx="28" cy="28" r="10" fill="url(#rg)"/></svg>`),
		// 4. Multi-shape overlapping clipPath (union), nested clipPath, clipPathUnits, clip-path="inherit".
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><clipPath id="cInner"><circle cx="20" cy="20" r="15"/></clipPath><clipPath id="cOuter" clip-path="url(#cInner)"><rect x="5" y="5" width="20" height="20"/><rect x="15" y="15" width="20" height="20" fill-rule="evenodd"/></clipPath><clipPath id="cOBB" clipPathUnits="objectBoundingBox"><rect x="0.1" y="0.1" width="0.8" height="0.8"/></clipPath></defs><g id="g1" clip-path="url(#cOuter)"><rect id="r1" width="40" height="40" fill="#f00" clip-path="inherit"/></g><rect id="r2" x="5" y="5" width="30" height="30" fill="#00f" clip-path="url(#cOBB)"/></svg>`),
		// 5. Masks: nested mask/clip, mask="inherit", maskUnits, maskContentUnits, explicit region.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><clipPath id="c1"><circle cx="20" cy="20" r="14"/></clipPath><mask id="mInner" x="0" y="0" width="40" height="40" maskUnits="userSpaceOnUse"><rect width="40" height="40" fill="#aaa" clip-path="url(#c1)"/></mask><mask id="mOuter" maskUnits="objectBoundingBox" maskContentUnits="objectBoundingBox" x="-0.1" y="-0.1" width="1.2" height="1.2"><rect x="0" y="0" width="1" height="1" fill="#fff" mask="url(#mInner)"/></mask></defs><g id="g1" mask="url(#mOuter)"><rect id="r1" x="4" y="4" width="32" height="32" fill="#0f0" mask="inherit"/></g></svg>`),
		// 6. Isolated group opacity & nested groups with opacity and mask.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><mask id="gm"><rect width="40" height="40" fill="#ccc"/></mask></defs><g id="outer" opacity="0.5" mask="url(#gm)"><rect x="2" y="2" width="24" height="24" fill="#f00"/><g id="inner" opacity="0.6" transform="translate(8,8)"><circle cx="12" cy="12" r="12" fill="#00f"/></g></g></svg>`),
		// 7. Markers (start/mid/end, orient auto/auto-start-reverse/angle, viewBox, markerUnits).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><marker id="ms" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="4" markerHeight="4" orient="auto-start-reverse"><path d="M0 0L10 5L0 10Z" fill="#f00"/></marker><marker id="mm" markerWidth="3" markerHeight="3" refX="1.5" refY="1.5" markerUnits="userSpaceOnUse" orient="45"><rect width="3" height="3" fill="#0f0"/></marker><marker id="me" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="5" markerHeight="5" orient="auto"><circle cx="5" cy="5" r="4" fill="#00f"/></marker></defs><path id="p1" d="M4 20 L20 6 L36 20 L20 34" fill="none" stroke="#000" stroke-width="2" marker-start="url(#ms)" marker-mid="url(#mm)" marker-end="url(#me)"/></svg>`),
		// 8. Forward <use> & chained <use>.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><use id="u1" href="#late2" x="4" y="4"/><defs><g id="late2"><use href="#late1" x="2" y="2"/></g><rect id="late1" width="12" height="12" fill="#f80"/></defs></svg>`),
		// 9. CSS stylesheets including attribute selectors and @keyframes.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><style>@keyframes pulse{0%{opacity:0.2;fill:#f00}50%{opacity:1;fill:#0f0}100%{opacity:0.2;fill:#00f}} rect[data-k]{stroke:#000} rect[data-k="hit"]{fill:#f00} g > rect[class~="c1"][lang|="en"][data-p^="pre"][data-s$="suf"][data-m*="mid" i]{animation:pulse 2s ease-in-out infinite}</style><g><rect id="r1" class="c0 c1" lang="en-US" data-k="hit" data-p="prefix" data-s="mysuf" data-m="XMidY" x="4" y="4" width="32" height="32"/></g></svg>`),
		// 10. SMIL animations: animate, animateTransform, set, href & marker animations.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><rect id="s1" width="10" height="10" fill="#f00"/><circle id="s2" cx="5" cy="5" r="5" fill="#00f"/><marker id="mk" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="4" markerHeight="4" orient="auto"><circle cx="5" cy="5" r="4" fill="#0a0"/><animate attributeName="refX" from="0" to="10" dur="1s" repeatCount="indefinite"/></marker></defs><g id="grp"><use id="u1" href="#s1" x="5" y="5"><set attributeName="href" to="#s2" begin="0.5s"/><animateTransform attributeName="transform" type="rotate" from="0 10 10" to="360 10 10" dur="2s" repeatCount="indefinite"/></use><path id="p1" d="M2 30L38 30" stroke="#000" stroke-width="2" stroke-dasharray="6 4"><animate attributeName="stroke-dashoffset" from="0" to="20" dur="1s" repeatCount="indefinite"/><set attributeName="marker-end" to="url(#mk)" begin="0.2s"/></path></g></svg>`),
		// 11. SMIL path morphing, paced/spline/discrete calcMode, additive/accumulate, gradient stop animations.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><radialGradient id="rg0" cx="0.5" cy="0.5" fx="2.5" fy="-1.5" r="0"><stop offset="0" stop-color="#f00"><animate attributeName="offset" values="0;0.5;1" calcMode="paced" dur="1s" repeatCount="indefinite"/><animate attributeName="stop-color" values="#f00;#0f0;#00f" dur="1s" repeatCount="indefinite"/></stop><stop offset="1" stop-color="#00f" stop-opacity="0.5"/></radialGradient></defs><path id="pm" d="M2 2 C10 2 10 38 38 38 Q20 10 2 38 Z" fill="url(#rg0)" stroke="#000" stroke-width="3" stroke-linejoin="arc-clip" stroke-linegap="cubic" stroke-linecap="quadratic"><animate attributeName="d" values="M2 2 C10 2 10 38 38 38 Q20 10 2 38 Z;M5 5 C20 0 30 30 35 10 Q10 30 5 5 Z" dur="1.5s" calcMode="spline" keyTimes="0;1" keySplines="0.2 0.8 0.4 1" repeatCount="indefinite"/><animateTransform attributeName="transform" type="scale" values="1 1;2 0.5;1 1" additive="sum" accumulate="sum" dur="1s" repeatCount="3"/></path></svg>`),
		// 12. CSS @keyframes with steps(), cubic-bezier(), alternate-reverse, multi-animation, negative delay.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><style>@keyframes k1{0%,100%{transform:translate(0px,0px) rotate(0deg) scale(1)}50%{transform:translate(10px,-5px) rotate(180deg) scale(1.5,0.5)}} @keyframes k2{from{stroke-dashoffset:0;stroke-dasharray:2 4;opacity:1}to{stroke-dashoffset:20;stroke-dasharray:8 2;opacity:0.1}} #anim{animation:k1 1s steps(4,start) -0.3s infinite alternate-reverse both, k2 0.7s cubic-bezier(0.1,0.9,0.2,1) infinite}</style><path id="anim" d="M5 20 A15 10 45 1 0 35 20 A15 10 45 1 0 5 20 Z" fill="none" stroke="currentColor" stroke-width="2"/></svg>`),
		// 13. Degenerate geometry for trim/arclen/stroker stress (zero-len segments, arcs, sharp cusps, huge miter).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><path id="deg" d="M10 10 L10 10 C10 10 10 10 10 10 Q10 10 10 10 A0 0 0 0 0 10 10 Z M2 20 L38 20.0001 L2 20.0002" fill="none" stroke="#000" stroke-width="5" stroke-linejoin="arc" stroke-miterlimit="1000" stroke-dasharray="0 0 1e-6"/></svg>`),
		// 14. Hidden subtree with deep/quadratic <use> that can trigger draw-time ErrExpansionLimit when unhidden via override.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs><g id="u0"><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/></g><g id="u1"><use href="#u0"/><use href="#u0"/><use href="#u0"/><use href="#u0"/></g><g id="u2"><use href="#u1"/><use href="#u1"/><use href="#u1"/><use href="#u1"/></g><g id="u3"><use href="#u2"/><use href="#u2"/><use href="#u2"/><use href="#u2"/></g><g id="u4"><use href="#u3"/><use href="#u3"/><use href="#u3"/><use href="#u3"/></g><g id="u5"><use href="#u4"/><use href="#u4"/><use href="#u4"/><use href="#u4"/></g><g id="u6"><use href="#u5"/><use href="#u5"/><use href="#u5"/><use href="#u5"/></g><g id="u7"><use href="#u6"/><use href="#u6"/><use href="#u6"/><use href="#u6"/></g><g id="u8"><use href="#u7"/><use href="#u7"/><use href="#u7"/><use href="#u7"/></g></defs><g id="bomb" display="none"><use href="#u8"/></g></svg>`),
		// 15. Phase 2 — Clip union (#1): opposite windings, mixed nonzero/evenodd, touching subpixel edges, per-child clip masks (#2).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><clipPath id="cm1"><circle cx="16" cy="16" r="12"/></clipPath><clipPath id="cm2"><circle cx="24" cy="24" r="12"/></clipPath><clipPath id="cu"><path d="M5 5 H25 V25 H5 Z" fill-rule="nonzero" clip-path="url(#cm1)"/><path d="M10 10 V30 H30 V10 Z M15 15 H25 V25 H15 Z" fill-rule="evenodd" clip-path="url(#cm2)"/><rect x="20.5" y="5" width="14.5" height="30"/><rect x="5" y="5" width="15.5" height="30"/></clipPath></defs><rect id="cuR" width="40" height="40" fill="#e24" clip-path="url(#cu)"/></svg>`),
		// 16. Phase 2 — Nested clipPath/mask + inherit (#2, #3) + OBB units & explicit mask region (#4).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><defs><clipPath id="cObb" clipPathUnits="objectBoundingBox"><circle cx="0.5" cy="0.5" r="0.5"/></clipPath><clipPath id="cChain" clip-path="url(#cObb)"><rect x="4" y="4" width="32" height="32" clip-path="inherit"/></clipPath><mask id="mRegion" maskUnits="objectBoundingBox" maskContentUnits="objectBoundingBox" x="-10%" y="-10%" width="120%" height="120%"><rect x="0" y="0" width="1" height="1" fill="#ccc"/><circle cx="0.5" cy="0.5" r="0.3" fill="#fff" clip-path="url(#cObb)"/></mask><mask id="mUser" maskUnits="userSpaceOnUse" maskContentUnits="userSpaceOnUse" x="2" y="2" width="36" height="36"><rect width="40" height="40" fill="#fff" mask="url(#mRegion)"/></mask></defs><g id="gInh" clip-path="url(#cChain)" mask="url(#mUser)"><rect id="rInh" x="5" y="5" width="30" height="30" fill="#09c" clip-path="inherit" mask="inherit"/><line id="degLine" x1="5" y1="5" x2="35" y2="5" stroke="#000" clip-path="url(#cObb)" mask="url(#mRegion)"/></g></svg>`),
		// 17. Phase 2 — Deeply nested isolated group opacity & group mask (#5) + forward <use> inside defs/clip/mask (#6).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><g id="isoOuter" opacity="0.5" mask="url(#fwdMask)" clip-path="url(#fwdClip)"><use id="fwdU" href="#fwdGrp" opacity="0.7" x="2" y="2"/><g opacity="0.8"><g opacity="0.6"><rect x="4" y="4" width="20" height="20" fill="#f00"/><rect x="12" y="12" width="20" height="20" fill="#00f"/></g></g></g><defs><clipPath id="fwdClip"><use href="#fwdShape"/></clipPath><mask id="fwdMask"><use href="#fwdShape" fill="#ddd"/></mask><g id="fwdGrp"><use href="#fwdShape"/></g><circle id="fwdShape" cx="20" cy="20" r="16" fill="#0a0"/></defs></svg>`),
		// 18. Phase 2 — CSS attribute selectors with escapes, CRLF continuation, namespaces, i/s flags, alternating combinators (#7).
		[]byte("<svg xmlns=\"http://www.w3.org/2000/svg\" xmlns:xlink=\"http://www.w3.org/1999/xlink\" viewBox=\"0 0 40 40\"><style>[*|data-x=\"a\\\r\nb/*not-comment*/\"] { fill: #f00; } [|lang|=\"en\" i][xlink|href^=\"#t\" s] { stroke: #00f; } [data-esc=\"\\31 a\"] { opacity: 0.7; } g[data-a=\"1\"] > g[data-a=\"1\"] g[data-a=\"1\"] > rect[data-k*=\"hit\" i][data-w~=\"tok\"][data-z$=\"end\"] { fill: #0f0; stroke-width: 2; }</style><defs><rect id=\"tgt\" width=\"10\" height=\"10\"/></defs><g data-a=\"1\"><g data-a=\"1\"><g data-a=\"1\"><g data-a=\"1\"><rect id=\"cssR\" data-k=\"xHITy\" data-w=\"a tok b\" data-z=\"theend\" data-esc=\"1a\" data-x=\"ab/*not-comment*/\" x=\"5\" y=\"5\" width=\"20\" height=\"20\"/><use id=\"cssU\" lang=\"EN-us\" xlink:href=\"#tgt\"/></g></g></g></g></svg>"),
		// 19. Phase 2 — Animated href/xlink:href & full <marker> attribute + shorthand animations (#8).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 40 40"><style>@keyframes msh{0%{marker:url(#mk1)}50%{marker:none}100%{marker:url(#mk2)}} #pmk{animation:msh 1s linear infinite}</style><defs><rect id="h1" width="12" height="12" fill="#f00"/><circle id="h2" cx="6" cy="6" r="6" fill="#00f"/><marker id="mk1" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="4" markerHeight="4" orient="auto" markerUnits="strokeWidth"><path d="M0 0L10 5L0 10Z" fill="#f00"/><animate attributeName="refX" values="0%;50%;-5" dur="1s" repeatCount="indefinite"/><animate attributeName="refY" from="-2" to="100%" dur="1s" repeatCount="indefinite"/><animate attributeName="markerWidth" from="0" to="8" dur="1s" repeatCount="indefinite"/><animate attributeName="markerHeight" from="8" to="0" dur="1s" repeatCount="indefinite"/><animate attributeName="orient" values="auto;45deg;0.5turn;auto-start-reverse;1.5rad;100grad" dur="2s" repeatCount="indefinite"/><animate attributeName="markerUnits" values="strokeWidth;userSpaceOnUse" dur="1s" repeatCount="indefinite"/><animate attributeName="viewBox" values="0 0 10 10;-5 -5 20 20;0 0 0 0" dur="1.5s" repeatCount="indefinite"/></marker><marker id="mk2" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="3" markerHeight="3" orient="0"><circle cx="5" cy="5" r="4" fill="#0a0"/></marker></defs><use id="uAnim" href="#h1" xlink:href="#h2" x="4" y="4"><animate attributeName="href" values="#h1;#h2;#missing;#uAnim" dur="2s" repeatCount="indefinite"/><set attributeName="xlink:href" to="#h1" begin="0.5s"/></use><path id="pmk" d="M4 20 L20 8 L36 20" fill="none" stroke="#000" stroke-width="2" marker="url(#mk1)"><animate attributeName="marker-mid" values="url(#mk1);none;inherit;url(#mk2)" dur="1.2s" repeatCount="indefinite"/></path></svg>`),
		// 20. Phase 2 — Isolated group inside <mask> & <marker> + <svg opacity="0.7"> + 3-mask clip union + forward <use> in <marker>.
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40" opacity="0.7"><defs><clipPath id="ca"><rect x="2" y="2" width="16" height="16"/></clipPath><clipPath id="cb"><circle cx="20" cy="20" r="12"/></clipPath><clipPath id="cc"><rect x="30" y="30" width="8" height="8"/></clipPath><clipPath id="c3"><circle cx="15" cy="15" r="10" clip-path="url(#ca)"/><circle cx="15" cy="15" r="10" clip-path="url(#cb)"/><circle cx="15" cy="15" r="10" clip-path="url(#cc)"/></clipPath><mask id="mIso" x="5%" y="5%" width="90%" height="90%"><g opacity="0.5"><rect x="0" y="0" width="30" height="30" fill="#fff"/><circle cx="20" cy="20" r="15" fill="#888"/></g></mask><marker id="mkIso" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="5" markerHeight="5" orient="auto"><g opacity="0.6"><use href="#mkShape"/></g></marker></defs><g id="isoRoot" clip-path="url(#c3)" mask="url(#mIso)"><path id="mp" d="M4 20 L20 10 L36 20" fill="none" stroke="#f00" stroke-width="2" marker-end="url(#mkIso)"/><rect x="0" y="0" width="40" height="40" fill="#00f" opacity="0.8"/></g><defs><circle id="mkShape" cx="5" cy="5" r="4" fill="#0f0"/></defs></svg>`),
		// 21. Phase 2 — Animated href switching into draw-time expansion bomb (tests ErrExpansionLimit leaving dst untouched).
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs><rect id="safe" width="10" height="10" fill="#0f0"/><g id="b0"><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/></g><g id="b1"><use href="#b0"/><use href="#b0"/><use href="#b0"/><use href="#b0"/></g><g id="b2"><use href="#b1"/><use href="#b1"/><use href="#b1"/><use href="#b1"/></g><g id="b3"><use href="#b2"/><use href="#b2"/><use href="#b2"/><use href="#b2"/></g><g id="b4"><use href="#b3"/><use href="#b3"/><use href="#b3"/><use href="#b3"/></g><g id="b5"><use href="#b4"/><use href="#b4"/><use href="#b4"/><use href="#b4"/></g><g id="b6"><use href="#b5"/><use href="#b5"/><use href="#b5"/><use href="#b5"/></g><g id="b7"><use href="#b6"/><use href="#b6"/><use href="#b6"/><use href="#b6"/></g><g id="b8"><use href="#b7"/><use href="#b7"/><use href="#b7"/><use href="#b7"/></g></defs><use id="uBomb" href="#safe"><set attributeName="href" to="#b8" begin="0.4s"/></use></svg>`),
	}

	for _, g := range goldenDocs {
		seeds = append(seeds, []byte(g.src))
	}
	for _, s := range binaryDocs {
		seeds = append(seeds, []byte(s))
	}
	return seeds
}

func fuzzCraftNaNFloat64Binary() []byte {
	// v1 binary with NaN/Inf floats in viewBox, fillOpacity, lineWidth, miterLimit, dash, matrix.
	var b []byte
	b = append(b, 1) // version 1
	appendF8 := func(v float64) {
		b = append(b, 8)
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	}
	appendF8(math.NaN())
	appendF8(math.Inf(1))
	appendF8(math.Inf(-1))
	appendF8(10)
	b = binary.AppendUvarint(b, 1) // 1 path
	// flags: fill|line|nonZero|matrix = 0x0f
	b = append(b, 0x0f)
	b = append(b, 0xff, 0x00, 0x00, 0xff) // fill color
	appendF8(math.NaN())                  // fill opacity
	b = append(b, 0x00, 0x00, 0xff, 0xff) // line color
	b = append(b, 1, 1, 1, 0)             // cap, lead, gap, join
	appendF8(math.Inf(1))                 // line opacity
	appendF8(math.NaN())                  // line width
	appendF8(math.Inf(-1))                // miter limit
	appendF8(math.NaN())                  // dash offset
	b = binary.AppendUvarint(b, 2)        // 2 dash entries
	appendF8(math.NaN())
	appendF8(math.Inf(1))
	// matrix
	appendF8(math.NaN())
	appendF8(math.Inf(1))
	appendF8(math.Inf(-1))
	appendF8(0)
	appendF8(1e308)
	appendF8(-1e308)
	// valid path: MoveTo(0,0) LineTo(maxInt32, minInt32) Close
	b = binary.AppendUvarint(b, 7)
	for _, v := range []int64{0, 0, 0, 1, math.MaxInt32, math.MinInt32, 4} {
		b = binary.AppendVarint(b, v)
	}
	return b
}

func fuzzCraftV3Binaries() [][]byte {
	appendF4 := func(b []byte, v float32) []byte {
		b = append(b, 4)
		return binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	appendF8 := func(b []byte, v float64) []byte {
		b = append(b, 8)
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	}
	appendV3Str := func(b []byte, s string) []byte {
		b = binary.AppendUvarint(b, uint64(len(s)))
		return append(b, s...)
	}
	v3Header := func(flags byte, vx, vy, vw, vh float64) []byte {
		b := []byte{3, flags}
		b = appendF8(b, vx)
		b = appendF8(b, vy)
		b = appendF8(b, vw)
		b = appendF8(b, vh)
		return b
	}

	var out [][]byte

	// 1. Valid v3 with NaN/Inf in gradient points, matrix, bounds + custom/unknown tag + SMIL with parent=-1.
	{
		b := v3Header(0x07, 0, 0, 10, 10) // hasGrads | hasStyles | hasSMIL
		// 1 radial grad with matrix & bounds containing NaN/Inf.
		b = binary.AppendUvarint(b, 1)
		b = appendV3Str(b, "g")
		b = append(b, 0x01|0x10|0x20) // radial | hasMatrix | hasBounds
		b = appendF8(b, math.NaN())
		b = appendF8(b, math.Inf(1))
		b = appendF8(b, math.Inf(-1))
		b = appendF8(b, 0)
		b = appendF8(b, 1e308)
		for range 6 {
			b = appendF8(b, math.NaN())
		}
		b = appendF8(b, math.Inf(-1))
		b = appendF8(b, math.NaN())
		b = appendF8(b, math.Inf(1))
		b = appendF8(b, 0)
		// 2 stops: currentColor & NRGBA.
		b = binary.AppendUvarint(b, 2)
		b = append(b, 1) // currentColor
		b = appendF4(b, 0)
		b = appendF4(b, 1)
		b = append(b, 2, 0xff, 0x00, 0x00, 0xff) // NRGBA
		b = appendF4(b, 1)
		b = appendF4(b, 0.5)
		// 2 elements: <svg>, <rect fill="url(#g)" width="10" height="10"/>.
		b = binary.AppendUvarint(b, 2)
		b = append(b, 0x00, 1, 0) // eflags=0, tag="svg"(1), parent=-1 (0)
		b = append(b, 0x01, 4, 1) // eflags=hasAttrs, tag="rect"(4), parent=0 (1)
		b = binary.AppendUvarint(b, 3)
		b = append(b, 7) // fill
		b = appendV3Str(b, "url(#g)")
		b = append(b, 45) // width
		b = appendV3Str(b, "10")
		b = append(b, 46) // height
		b = appendV3Str(b, "10")
		// 1 stylesheet with garbage/attribute selector.
		b = binary.AppendUvarint(b, 1)
		b = appendV3Str(b, `rect[fill^="url"]{opacity:0.5}`)
		// 1 SMIL record with parent=-1 (parentPlusOne=0).
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x02, 21, 0) // hasAttrs, tag="animate"(21), parent=-1
		b = binary.AppendUvarint(b, 2)
		b = append(b, 68) // attributeName
		b = appendV3Str(b, "opacity")
		b = append(b, 74) // dur
		b = appendV3Str(b, "1s")
		out = append(out, b)
	}

	// 2. Reserved header flags (0x08, 0xff).
	out = append(out, v3Header(0x08, 0, 0, 10, 10))
	out = append(out, v3Header(0xff, 0, 0, 10, 10))

	// 3. Pre-order violation: elem 0 claims parent 0 (parentPlusOne=1 > i=0).
	{
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x00, 1, 1)
		out = append(out, b)
	}

	// 4. Deeply nested v3 element chain (> 256) to verify ErrNestingDepth.
	{
		b := v3Header(0x00, 0, 0, 10, 10)
		const n = 260
		b = binary.AppendUvarint(b, n)
		for i := range n {
			b = append(b, 0x00, 2) // tag="g"(2)
			b = binary.AppendUvarint(b, uint64(i))
		}
		out = append(out, b)
	}

	// 5. v3ElemHasPath on non-path tag ("rect").
	{
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x02, 4, 0) // hasPath on rect
		b = binary.AppendUvarint(b, 3)
		b = binary.AppendVarint(b, 0)
		b = binary.AppendVarint(b, 0)
		b = binary.AppendVarint(b, 0)
		out = append(out, b)
	}

	// 6. v3 custom unknown tag (dict idx 0 + inline string) + arbitrary path.
	{
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 2)
		b = append(b, 0x00, 0)
		b = appendV3Str(b, "unknownTag")
		b = append(b, 0)
		b = append(b, 0x02, 3, 1) // path child with LineTo (no MoveTo)
		b = binary.AppendUvarint(b, 3)
		b = binary.AppendVarint(b, 1) // PathLineTo
		b = binary.AppendVarint(b, 640)
		b = binary.AppendVarint(b, 640)
		out = append(out, b)
	}

	// 7. v3 invalid SMIL parent (> nElems) and non-SMIL tag in SMIL section.
	{
		b := v3Header(0x04, 0, 0, 10, 10) // hasSMIL
		b = binary.AppendUvarint(b, 0)    // 0 elems
		b = binary.AppendUvarint(b, 1)    // 1 smil
		b = append(b, 0x00, 21, 5)        // animate, parentPlusOne=5 > 0
		out = append(out, b)
	}
	{
		b := v3Header(0x04, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 0)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x00, 4, 0) // "rect" is not a SMIL tag
		out = append(out, b)
	}

	// 8. v3 invalid grad flags, invalid spread (3), non-monotonic stops, unsorted grad IDs.
	{
		b := v3Header(0x01, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = appendV3Str(b, "g")
		b = append(b, 3<<1) // spread=3 (invalid)
		for range 4 {
			b = appendF4(b, 0)
		}
		b = binary.AppendUvarint(b, 0)
		b = binary.AppendUvarint(b, 0)
		out = append(out, b)
	}
	{
		b := v3Header(0x01, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = appendV3Str(b, "g")
		b = append(b, 0)
		for range 4 {
			b = appendF4(b, 0)
		}
		b = binary.AppendUvarint(b, 2)
		b = append(b, 0)
		b = appendF4(b, 0.8)
		b = appendF4(b, 1)
		b = append(b, 0)
		b = appendF4(b, 0.2) // non-monotonic
		b = appendF4(b, 1)
		b = binary.AppendUvarint(b, 0)
		out = append(out, b)
	}

	// 9. v3 namespaced attributes: valid xlink:href + custom space, and malformed space/attr indices.
	{
		// Valid v3 with xlink:href (v3AttrNamespaced=90, space=1, local=59 "href") + custom space (0 + "urn:x").
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 2)
		b = append(b, 0x00, 1, 0)  // <svg>
		b = append(b, 0x01, 10, 1) // <use> with attrs
		b = binary.AppendUvarint(b, 2)
		b = append(b, 90, 1, 59) // xlink:href
		b = appendV3Str(b, "#a")
		b = append(b, 90, 0) // custom space
		b = appendV3Str(b, "urn:x")
		b = append(b, 0) // custom local
		b = appendV3Str(b, "k")
		b = appendV3Str(b, "v")
		out = append(out, b)
	}
	{
		// Malformed: v3AttrNamespaced(90) with empty inline space (0, 0).
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x01, 1, 0)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 90, 0, 0, 1, 0)
		out = append(out, b)
	}
	{
		// Malformed: v3AttrNamespaced(90) with out-of-range space dict idx (4).
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x01, 1, 0)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 90, 4, 1, 0)
		out = append(out, b)
	}
	{
		// Malformed: attr dict index out of range (91 > v3AttrNamespaced).
		b := v3Header(0x00, 0, 0, 10, 10)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 0x01, 1, 0)
		b = binary.AppendUvarint(b, 1)
		b = append(b, 91, 0)
		out = append(out, b)
	}

	return out
}

func fuzzCraftedBinarySeeds() [][]byte {
	seeds := [][]byte{
		{},
		{0},
		{1},
		{2},
		{3},
		{4},
		{0xff},
		// Extreme varints & bogus counts after version header.
		{1, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01},
		{2, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0x7f, 0x00},
		{3, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01},
		{3, 0, 0, 0, 0, 0, 0, 0, 0},
		// Corrupted float tags & NaN/Inf payloads.
		fuzzCraftNaNFloat64Binary(),
	}
	seeds = append(seeds, fuzzCraftV3Binaries()...)

	// Generate valid binary seeds from every parseable SVG seed (v1, v2, and v3 when available),
	// plus mutated variants (truncated, trailing byte, corrupted flags, version bumped).
	for _, raw := range fuzzRawSVGSeeds() {
		doc, err := svgx.Parse(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		bin, err := doc.MarshalBinary()
		if err != nil {
			continue
		}
		seeds = append(seeds, bin)
		if len(bin) > 2 {
			seeds = append(seeds, bytes.Clone(bin[:len(bin)/2]))
			seeds = append(seeds, bytes.Clone(bin[:len(bin)-1]))
		}
		seeds = append(seeds, append(bytes.Clone(bin), 0x00))
		bumped := bytes.Clone(bin)
		bumped[0] = 3
		seeds = append(seeds, bumped)
		if len(bin) > 22 {
			badFlags := bytes.Clone(bin)
			badFlags[22] = 0xff
			seeds = append(seeds, badFlags)
		}
	}
	return seeds
}

func fuzzCurrentColor(flags uint16) color.Color {
	switch (flags >> 14) & 3 {
	case 0:
		return nil
	case 1:
		return color.NRGBA{0xff, 0x00, 0x80, 0xff}
	case 2:
		return color.NRGBA{0x10, 0x20, 0x30, 0x80}
	default:
		return color.RGBA{0x00, 0x00, 0x00, 0x00}
	}
}

func fuzzPickPaint(sel uint8) svgx.Paint {
	switch sel & 3 {
	case 0:
		return svgx.NoPaint()
	case 1:
		return svgx.ColorPaint(color.NRGBA{0xcc, 0x44, 0x22, 0xdd})
	case 2:
		return svgx.CurrentColorPaint()
	default:
		return svgx.InheritPaint()
	}
}

func fuzzBuildOverrides(ids []string, ovA, ovB, ovC float64, flags uint16, m svgx.Matrix) svgx.Overrides {
	var ov svgx.NodeOverride
	if flags&(1<<0) != 0 {
		ov = ov.Translate(ovA, ovB)
	}
	if flags&(1<<1) != 0 {
		ov = ov.Rotate(ovC)
	}
	if flags&(1<<2) != 0 {
		ov = ov.Scale(ovA, ovB)
	}
	if flags&(1<<3) != 0 {
		ov = ov.Skew(ovA, ovB)
	}
	if flags&(1<<4) != 0 {
		if flags&(1<<5) != 0 {
			ov = ov.Pivot(svgx.PivotBox(ovA, ovB))
		} else {
			ov = ov.Pivot(svgx.PivotAt(ovA, ovB))
		}
	}
	if flags&(1<<6) != 0 {
		ov = ov.Matrix(m)
	}
	if flags&(1<<7) != 0 {
		ov = ov.Opacity(ovA)
	}
	if flags&(1<<8) != 0 {
		ov = ov.Hidden(flags&1 != 0)
		ov = ov.Visible(flags&2 != 0)
	}
	if flags&(1<<9) != 0 {
		ov = ov.Fill(fuzzPickPaint(uint8(flags >> 1)))
	}
	if flags&(1<<10) != 0 {
		ov = ov.Stroke(fuzzPickPaint(uint8(flags >> 3)))
		ov = ov.StrokeWidth(ovB)
	}
	if flags&(1<<11) != 0 {
		ov = ov.FillOpacity(ovA).StrokeOpacity(ovB).Color(color.NRGBA{0x22, 0xaa, 0x55, 0xcc})
	}
	if flags&(1<<12) != 0 {
		if flags&1 != 0 {
			ov = ov.Dash()
		} else {
			ov = ov.Dash(ovA, ovB, ovC)
		}
		ov = ov.DashOffset(ovC)
	}
	if flags&(1<<13) != 0 {
		ov = ov.Trim(ovA, ovB, ovC)
	}

	if ov.IsZero() {
		return nil
	}
	out := make(svgx.Overrides, 3)
	if len(ids) > 0 {
		out[ids[0]] = ov
		if len(ids) > 1 {
			out[ids[len(ids)-1]] = ov.Trim(ovB, ovC, ovA)
		}
	}
	out["__fuzz_target__"] = ov
	return out
}

func fuzzExerciseDocument(t *testing.T, doc *svgx.Document, allowNoBinaryForm bool) {
	t.Helper()

	vx, vy, vw, vh := doc.ViewBox()
	_ = doc.Animated()
	_ = doc.UsesCurrentColor()
	tl := doc.Timeline()

	// Exercise NextChange across boundary and timeline timestamps.
	nextTimes := []time.Duration{
		-time.Second,
		0,
		time.Millisecond,
		tl.End,
		tl.LoopStart,
		tl.Span,
		time.Duration(math.MaxInt64 / 2),
		time.Duration(math.MaxInt64),
	}
	for _, ts := range nextTimes {
		if next, ok := doc.NextChange(ts); ok && next <= ts {
			t.Fatalf("NextChange(%v) = %v, want strictly > %v", ts, next, ts)
		}
	}

	// Exercise NodeIDs, Node, LocalBounds, Bounds.
	if n, ok := doc.Node(""); ok || n.Valid() || n.ID() != "" || n.Tag() != "" {
		t.Fatalf("Node(\"\") returned unexpected valid node: %+v, ok=%v", n, ok)
	}
	if r, ok := (svgx.Node{}).LocalBounds(); ok || r != (svgx.Rect{}) {
		t.Fatalf("zero Node.LocalBounds() = (%+v, %v), want zero/false", r, ok)
	}
	_, _ = doc.Node("__fuzz_missing__")
	_, _ = doc.Bounds("__fuzz_missing__", nil)

	ids := doc.NodeIDs()
	sampleIDs := ids
	if len(sampleIDs) > 8 {
		sampleIDs = append(append([]string(nil), ids[:6]...), ids[len(ids)-2:]...)
	}
	for _, id := range sampleIDs {
		n, ok := doc.Node(id)
		if !ok || !n.Valid() {
			t.Fatalf("Node(%q) failed even though NodeIDs() returned it", id)
		}
		if gotID := n.ID(); gotID != id {
			t.Fatalf("Node(%q).ID() = %q", id, gotID)
		}
		_ = n.Tag()
		_, _ = n.LocalBounds()
		_, _ = doc.Bounds(id, nil)
	}

	dst := image.NewRGBA(image.Rect(0, 0, 32, 32))
	dstOff := image.NewRGBA(image.Rect(3, 5, 27, 29))

	var mFit svgx.Matrix
	if !math.IsNaN(vx) && !math.IsInf(vx, 0) &&
		!math.IsNaN(vy) && !math.IsInf(vy, 0) &&
		!math.IsNaN(vw) && !math.IsInf(vw, 0) && vw > 1e-6 && vw < 1e9 &&
		!math.IsNaN(vh) && !math.IsInf(vh, 0) && vh > 1e-6 && vh < 1e9 {
		mFit.Translate(-vx, -vy)
		mFit.Scale(32/vw, 32/vh)
	}

	// 1. Static DrawErr.
	fuzzFillSentinel(dst)
	err := doc.DrawErr(dst, mFit)
	fuzzCheckLimitUntouched(t, "DrawErr", err, dst)

	// 2. DrawWithErr at multiple timestamps + CurrentColor + Overrides (including Trim).
	var firstTarget, lastTarget string
	if len(ids) > 0 {
		firstTarget = ids[0]
		lastTarget = ids[len(ids)-1]
	} else {
		firstTarget = "r"
		lastTarget = "r"
	}
	drawOptsList := []*svgx.DrawOptions{
		{
			Time:         0,
			CurrentColor: color.NRGBA{0xee, 0x33, 0x66, 0xff},
		},
		{
			Time:         500 * time.Millisecond,
			CurrentColor: color.NRGBA{0x11, 0x88, 0xcc, 0xaa},
			Overrides: svgx.Overrides{
				firstTarget: svgx.NodeOverride{}.
					Translate(1, -1).
					Rotate(0.25).
					Scale(1.1, 0.9).
					Pivot(svgx.PivotBox(0.5, 0.5)).
					Opacity(0.8).
					Stroke(svgx.CurrentColorPaint()).
					StrokeWidth(1.5).
					Trim(0.1, 0.85, 0.2),
			},
		},
		{
			Time:         time.Duration(math.MaxInt64 / 2),
			CurrentColor: color.NRGBA{0x00, 0x00, 0x00, 0xff},
			Overrides: svgx.Overrides{
				lastTarget: svgx.NodeOverride{}.
					Hidden(false).
					Fill(svgx.ColorPaint(color.NRGBA{0x44, 0x55, 0x66, 0xff})).
					Dash(2, 1).
					DashOffset(0.5).
					Trim(0.25, 0.75, -0.5),
			},
		},
	}
	for i, opts := range drawOptsList {
		if len(sampleIDs) > 0 {
			_, _ = doc.Bounds(sampleIDs[0], opts)
		}
		fuzzFillSentinel(dst)
		err := doc.DrawWithErr(dst, mFit, opts)
		fuzzCheckLimitUntouched(t, fmt.Sprintf("DrawWithErr[%d]", i), err, dst)
	}

	// 3. Renderer.DrawErr across multiple frames, rotated transform, and non-zero destination origin.
	mRot := mFit
	mRot.Rotate(0.3)
	r := doc.NewRenderer()
	defer r.Release()
	fuzzFillSentinel(dst)
	err = r.DrawErr(dst, svgx.Matrix{}, nil)
	fuzzCheckLimitUntouched(t, "Renderer.DrawErr(nil)", err, dst)

	fuzzFillSentinel(dstOff)
	err = r.DrawErr(dstOff, mRot, drawOptsList[1])
	fuzzCheckLimitUntouched(t, "Renderer.DrawErr(off,rot)", err, dstOff)

	fuzzFillSentinel(dst)
	err = r.DrawErr(dst, mFit, drawOptsList[2])
	fuzzCheckLimitUntouched(t, "Renderer.DrawErr(2)", err, dst)
	r.Release()

	// 4. MarshalBinary -> UnmarshalBinary round-trip.
	bin, err := doc.MarshalBinary()
	if err != nil {
		if allowNoBinaryForm && errors.Is(err, svgx.ErrNoBinaryForm) {
			return
		}
		t.Fatalf("MarshalBinary failed: %v", err)
	}
	var round svgx.Document
	if err := round.UnmarshalBinary(bin); err != nil {
		t.Fatalf("UnmarshalBinary failed on MarshalBinary output (%d bytes): %v", len(bin), err)
	}
	rx, ry, rw, rh := round.ViewBox()
	if !fuzzFloatEq(vx, rx) || !fuzzFloatEq(vy, ry) || !fuzzFloatEq(vw, rw) || !fuzzFloatEq(vh, rh) {
		t.Fatalf("round-trip ViewBox mismatch: got (%v,%v,%v,%v), want (%v,%v,%v,%v)", rx, ry, rw, rh, vx, vy, vw, vh)
	}
	fuzzFillSentinel(dst)
	err = round.DrawErr(dst, mFit)
	fuzzCheckLimitUntouched(t, "roundtrip DrawErr", err, dst)

	fuzzFillSentinel(dst)
	err = round.DrawWithErr(dst, mFit, drawOptsList[0])
	fuzzCheckLimitUntouched(t, "roundtrip DrawWithErr", err, dst)

	bin2, err := round.MarshalBinary()
	if err != nil {
		t.Fatalf("re-MarshalBinary failed after round-trip: %v", err)
	}
	var round2 svgx.Document
	if err := round2.UnmarshalBinary(bin2); err != nil {
		t.Fatalf("re-UnmarshalBinary failed (%d bytes): %v", len(bin2), err)
	}
}

// FuzzParseRawBytes feeds completely arbitrary raw bytes into svgx.Parse and
// exercises the full Document, Renderer, Bounds, Animation, Overrides, and
// Binary round-trip surface on every accepted document.
func FuzzParseRawBytes(f *testing.F) {
	for _, seed := range fuzzRawSVGSeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzMaxRawBytes {
			return
		}
		doc, err := svgx.Parse(bytes.NewReader(data))
		if err != nil {
			return
		}
		fuzzExerciseDocument(t, doc, true)
	})
}

// FuzzUnmarshalBinaryCrafted feeds arbitrary and crafted binary payloads into
// Document.UnmarshalBinary (v1, v2, and v3) and verifies that every accepted
// payload safely queries, draws, and re-marshals without panics, hangs, or OOM.
func FuzzUnmarshalBinaryCrafted(f *testing.F) {
	for _, seed := range fuzzCraftedBinarySeeds() {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > fuzzMaxBinBytes {
			return
		}
		var doc svgx.Document
		if err := doc.UnmarshalBinary(data); err != nil {
			return
		}
		fuzzExerciseDocument(t, &doc, false)
	})
}

// FuzzParseAndAnimateRaw fuzzes raw SVG bytes together with extreme timestamps,
// arbitrary transform matrices, and arbitrary NodeOverride parameters.
func FuzzParseAndAnimateRaw(f *testing.F) {
	rawSeeds := fuzzRawSVGSeeds()
	type animVec struct {
		tNs                      int64
		mA, mB, mC, mD, mTX, mTY float64
		ovA, ovB, ovC            float64
		ovFlags                  uint16
	}
	vecs := []animVec{
		{0, 1, 0, 0, 1, 0, 0, 0.1, 0.9, 0.2, 0xffff},
		{math.MinInt64, 2, 0.5, -0.5, 2, -5, 5, -1, 2, 0.5, 0x2fff},
		{-int64(time.Second), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x1555},
		{int64(500 * time.Millisecond), 1e10, 0, 0, 1e10, 1e10, -1e10, 1e10, -1e10, 1e10, 0x3fff},
		{math.MaxInt64 / 2, math.NaN(), math.Inf(1), math.Inf(-1), math.NaN(), math.Inf(1), math.Inf(-1), math.NaN(), math.Inf(1), math.Inf(-1), 0xffff},
		{math.MaxInt64, -1, 1, 1, -1, 16, 16, 0.5, 0.5, -0.25, 0x2881},
	}
	for i, raw := range rawSeeds {
		v := vecs[i%len(vecs)]
		f.Add(raw, v.tNs, v.mA, v.mB, v.mC, v.mD, v.mTX, v.mTY, v.ovA, v.ovB, v.ovC, v.ovFlags)
	}

	f.Fuzz(func(t *testing.T, raw []byte, timeNs int64, mA, mB, mC, mD, mTX, mTY, ovA, ovB, ovC float64, ovFlags uint16) {
		if len(raw) > fuzzMaxRawBytes {
			return
		}
		doc, err := svgx.Parse(bytes.NewReader(raw))
		if err != nil {
			return
		}

		ts := time.Duration(timeNs)
		if next, ok := doc.NextChange(ts); ok && next <= ts {
			t.Fatalf("NextChange(%v) = %v, want strictly > %v", ts, next, ts)
		}

		m := svgx.NewMatrix(mA, mB, mC, mD, mTX, mTY)
		ids := doc.NodeIDs()
		ov := fuzzBuildOverrides(ids, ovA, ovB, ovC, ovFlags, m)
		opts := &svgx.DrawOptions{
			Time:         ts,
			CurrentColor: fuzzCurrentColor(ovFlags),
			Overrides:    ov,
		}

		if len(ids) > 0 {
			_, _ = doc.Bounds(ids[0], opts)
		}
		_, _ = doc.Bounds("__fuzz_target__", opts)

		dst := image.NewRGBA(image.Rect(0, 0, 32, 32))
		fuzzFillSentinel(dst)
		err = doc.DrawWithErr(dst, m, opts)
		fuzzCheckLimitUntouched(t, "FuzzParseAndAnimateRaw DrawWithErr", err, dst)

		r := doc.NewRenderer()
		defer r.Release()

		fuzzFillSentinel(dst)
		err = r.DrawErr(dst, m, opts)
		fuzzCheckLimitUntouched(t, "FuzzParseAndAnimateRaw Renderer.DrawErr(1)", err, dst)

		// Exercise Renderer reuse with a second frame and a clean identity frame.
		var ts2 time.Duration
		if timeNs <= math.MaxInt64-int64(time.Second) {
			ts2 = ts + time.Second
		} else {
			ts2 = 0
		}
		opts2 := &svgx.DrawOptions{
			Time:         ts2,
			CurrentColor: color.NRGBA{0xff, 0xff, 0xff, 0xff},
			Overrides:    ov,
		}
		fuzzFillSentinel(dst)
		err = r.DrawErr(dst, svgx.Matrix{}, opts2)
		fuzzCheckLimitUntouched(t, "FuzzParseAndAnimateRaw Renderer.DrawErr(2)", err, dst)

		fuzzFillSentinel(dst)
		err = r.DrawErr(dst, svgx.Matrix{}, nil)
		fuzzCheckLimitUntouched(t, "FuzzParseAndAnimateRaw Renderer.DrawErr(nil)", err, dst)
	})
}

// TestFuzzRegressions runs all deterministic seed corpora and discovered fuzz
// regressions under normal `go test` execution.
func TestFuzzRegressions(t *testing.T) {
	t.Run("raw-svg-seeds", func(t *testing.T) {
		for i, raw := range fuzzRawSVGSeeds() {
			doc, err := svgx.Parse(bytes.NewReader(raw))
			if err != nil {
				continue
			}
			t.Run(fmt.Sprintf("seed_%d", i), func(t *testing.T) {
				fuzzExerciseDocument(t, doc, true)
			})
		}
	})

	t.Run("crafted-binary-seeds", func(t *testing.T) {
		for i, bin := range fuzzCraftedBinarySeeds() {
			var doc svgx.Document
			if err := doc.UnmarshalBinary(bin); err != nil {
				continue
			}
			t.Run(fmt.Sprintf("bin_%d", i), func(t *testing.T) {
				fuzzExerciseDocument(t, &doc, false)
			})
		}
	})

	t.Run("extreme-animate-matrix-overrides", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><rect id="r" width="10" height="10" fill="currentColor" stroke="#000" stroke-width="2"><animate attributeName="opacity" from="0" to="1" dur="1s" repeatCount="indefinite"/></rect></svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		mats := []svgx.Matrix{
			{},
			svgx.NewMatrix(0, 0, 0, 0, 0, 0),
			svgx.NewMatrix(math.NaN(), 0, 0, math.NaN(), math.Inf(1), math.Inf(-1)),
			svgx.NewMatrix(1e100, 1e100, -1e100, 1e100, 1e100, -1e100),
		}
		times := []time.Duration{
			time.Duration(math.MinInt64),
			-time.Second,
			0,
			time.Duration(math.MaxInt64 / 2),
			time.Duration(math.MaxInt64),
		}
		dst := image.NewRGBA(image.Rect(0, 0, 32, 32))
		r := doc.NewRenderer()
		defer r.Release()
		for _, m := range mats {
			for _, ts := range times {
				opts := &svgx.DrawOptions{
					Time:         ts,
					CurrentColor: color.NRGBA{0xff, 0, 0, 0xff},
					Overrides: svgx.Overrides{
						"r": svgx.NodeOverride{}.
							Translate(math.NaN(), math.Inf(1)).
							Opacity(math.NaN()).
							StrokeWidth(math.Inf(1)).
							Dash(math.NaN(), -1, math.Inf(1)).
							DashOffset(math.Inf(-1)).
							Trim(math.Inf(-1), math.Inf(1), math.NaN()),
					},
				}
				fuzzFillSentinel(dst)
				err := doc.DrawWithErr(dst, m, opts)
				fuzzCheckLimitUntouched(t, "extreme DrawWithErr", err, dst)
				fuzzFillSentinel(dst)
				err = r.DrawErr(dst, m, opts)
				fuzzCheckLimitUntouched(t, "extreme Renderer.DrawErr", err, dst)
			}
		}
	})

	// Regression from Phase 1 FuzzUnmarshalBinaryCrafted (#9):
	// RadCurvature int32 shift-overflow divide-by-zero under large scale on QuadTo with Arc join.
	t.Run("rad-curvature-div-zero-binary", func(t *testing.T) {
		bin := []byte("\x01\x040000\x040000\x040007\x040008\x04\x060000\x01\x00\x01\x00\x040000\x040000\x040000\x040000\x00\r\x0000\x040000\x040100\x00\r\x0000\x06000000\x0200\x060000\x01\x00\x03\x00\x040000\x040000\x040000\x040000\x00\r\x0000\x040000\x040000\x00\r\x0000\x06000000\x0200")
		var doc svgx.Document
		if err := doc.UnmarshalBinary(bin); err != nil {
			t.Fatalf("UnmarshalBinary: %v", err)
		}
		fuzzExerciseDocument(t, &doc, false)
	})

	// Regression from Phase 1 FuzzParseAndAnimateRaw (#10):
	// Stale Dasher.dashPlace on pooled painter when path starts with L without leading M.
	t.Run("dasher-stale-dashplace-no-moveto", func(t *testing.T) {
		// Prime a Renderer's Dasher with a 2-element dasharray so dashPlace advances to 1.
		primeDoc, err := svgx.Parse(strings.NewReader(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M0 0 L10 0" stroke="#000" stroke-width="2" stroke-dasharray="3 5"/></svg>`))
		if err != nil {
			t.Fatalf("Parse prime: %v", err)
		}
		dst := image.NewRGBA(image.Rect(0, 0, 32, 32))
		primeDoc.Draw(dst, svgx.NewMatrix(2, 0, 0, 2, 0, 0))

		// Now draw a path with no leading M and a 1-element dasharray.
		repro := `<svg><g stroke="#262"><path d="L95,24" stroke-dasharray="3 5" stroke-dashArrAY="4" e="" e=""/></g></svg>`
		doc, err := svgx.Parse(strings.NewReader(repro))
		if err != nil {
			t.Fatalf("Parse repro: %v", err)
		}
		m := svgx.NewMatrix(75, 0, 0, 0, 89, 12)
		opts := &svgx.DrawOptions{
			Time: time.Duration(-999999907),
			Overrides: svgx.Overrides{
				"__fuzz_target__": svgx.NodeOverride{}.Translate(0, 0),
			},
		}
		if err := doc.DrawWithErr(dst, m, opts); err != nil {
			t.Fatalf("DrawWithErr: %v", err)
		}
		r := doc.NewRenderer()
		defer r.Release()
		if err := r.DrawErr(dst, m, opts); err != nil {
			t.Fatalf("Renderer.DrawErr: %v", err)
		}
	})

	// Phase 2 regression: animated href switching into expansion bomb must return
	// ErrExpansionLimit and leave dst untouched across DrawWithErr, Renderer.DrawErr,
	// and binary v3 round-trip.
	t.Run("animated-href-expansion-limit-untouched", func(t *testing.T) {
		src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><defs><rect id="safe" width="10" height="10" fill="#0f0"/><g id="b0"><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/><rect width="1" height="1"/></g><g id="b1"><use href="#b0"/><use href="#b0"/><use href="#b0"/><use href="#b0"/></g><g id="b2"><use href="#b1"/><use href="#b1"/><use href="#b1"/><use href="#b1"/></g><g id="b3"><use href="#b2"/><use href="#b2"/><use href="#b2"/><use href="#b2"/></g><g id="b4"><use href="#b3"/><use href="#b3"/><use href="#b3"/><use href="#b3"/></g><g id="b5"><use href="#b4"/><use href="#b4"/><use href="#b4"/><use href="#b4"/></g><g id="b6"><use href="#b5"/><use href="#b5"/><use href="#b5"/><use href="#b5"/></g><g id="b7"><use href="#b6"/><use href="#b6"/><use href="#b6"/><use href="#b6"/></g><g id="b8"><use href="#b7"/><use href="#b7"/><use href="#b7"/><use href="#b7"/></g></defs><use id="uBomb" href="#safe"><set attributeName="href" to="#b8" begin="0.4s"/></use></svg>`
		doc, err := svgx.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		checkDoc := func(label string, d *svgx.Document) {
			t.Helper()
			dst := image.NewRGBA(image.Rect(0, 0, 20, 20))
			optsBomb := &svgx.DrawOptions{Time: 500 * time.Millisecond}
			fuzzFillSentinel(dst)
			if err := d.DrawWithErr(dst, svgx.Matrix{}, optsBomb); !errors.Is(err, svgx.ErrExpansionLimit) {
				t.Fatalf("%s DrawWithErr: got err=%v, want ErrExpansionLimit", label, err)
			}
			fuzzCheckLimitUntouched(t, label+" DrawWithErr", svgx.ErrExpansionLimit, dst)

			r := d.NewRenderer()
			defer r.Release()
			fuzzFillSentinel(dst)
			if err := r.DrawErr(dst, svgx.Matrix{}, optsBomb); !errors.Is(err, svgx.ErrExpansionLimit) {
				t.Fatalf("%s Renderer.DrawErr: got err=%v, want ErrExpansionLimit", label, err)
			}
			fuzzCheckLimitUntouched(t, label+" Renderer.DrawErr", svgx.ErrExpansionLimit, dst)

			// Subsequent under-budget frame on same Renderer must succeed cleanly.
			if err := r.DrawErr(dst, svgx.Matrix{}, &svgx.DrawOptions{Time: 100 * time.Millisecond}); err != nil {
				t.Fatalf("%s Renderer recovery DrawErr: %v", label, err)
			}
		}
		checkDoc("parsed", doc)
		bin, err := doc.MarshalBinary()
		if err != nil {
			t.Fatalf("MarshalBinary: %v", err)
		}
		var round svgx.Document
		if err := round.UnmarshalBinary(bin); err != nil {
			t.Fatalf("UnmarshalBinary: %v", err)
		}
		checkDoc("v3-roundtrip", &round)
	})
}
