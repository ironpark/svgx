# svgx

`svgx` is a pure-Go CPU SVG parser, animation evaluator, and deterministic 2D rasterizer that draws into standard library images (`*image.RGBA` directly, any other `draw.Image` through a copy).

It combines a hardened, heavily extended SVG engine (originally forked from `srwiley/oksvg` and `srwiley/rasterx`, with SMIL/CSS animation support and public API originated in [ggfx](https://github.com/ironpark/ggfx)) into a single standalone module with only `golang.org/x/image` as an external dependency and no cgo or GPU requirement.

## Features

- **Pure Go, minimal dependencies**: only depends on `golang.org/x/image` (no cgo, no GPU).
- **SVG 1.1 and parts of SVG 2**: paths (including compact arc flags), basic shapes (`rect`, `circle`, `ellipse`, `line`, `polyline`, `polygon`), `<text>` / `<tspan>` / `<textPath>` (glyph outlines with CSS font styling, custom `FontSet` registration and optional OS-fallback disabling, `italic`/`oblique`, `text-anchor`, `dominant-baseline`/`alignment-baseline`, `text-decoration`, `letter-spacing`, `word-spacing`, `text-transform`, `baseline-shift`, `writing-mode`, `textLength`/`lengthAdjust`, `x`/`y`/`dx`/`dy`/`rotate` lists, `xml:space="preserve"`/`white-space`), groups, `<a>`, `<switch>`, `<defs>`, nested `<svg>`, `<symbol>`, forward-referenced `<use>`, `preserveAspectRatio` (on `<svg>`, `<symbol>`, `<pattern>`, `<marker>`), transforms, linear and radial gradients (`objectBoundingBox` and `userSpaceOnUse`, pad/reflect/repeat spread, `href`/`xlink:href` template inheritance, `<stop style>` and CSS rules with `var()`), `<pattern>` paint servers (`userSpaceOnUse` and `objectBoundingBox`, `patternTransform`, `viewBox`, `href` inheritance, bilinear sampling under rotation/scaling), isolated group opacity and group masks, `fill-rule` / `clip-rule`, geometric-union and nested `<clipPath>` / `<mask>` (`objectBoundingBox` and `userSpaceOnUse`, explicit `<mask>` regions, `inherit`), `<marker>`, inline styles, CSS stylesheets (including `:root`, CSS custom properties / `var()`, and attribute selectors `[attr]`, `=`, `~=`, `|=`, `^=`, `$=`, `*=`, `i`/`s` flags, sibling combinators `+` and `~`, `:nth-child()` and its kin, `:is()`, `:where()`, `:not()`, `@media`, `@supports`, `@layer`), and non-fatal `Document.Diagnostics()`.
- **Filters and compositing**: `<filter>` with every SVG 1.1 primitive and `feDropShadow` (`feImage` from data URIs only), CSS filter functions (`blur()`, `drop-shadow()`, `hue-rotate()`, ...), `mix-blend-mode`, `isolation`, `mask-type`, and CSS shapes in `clip-path` (`circle()`, `ellipse()`, `inset()`, `rect()`, `xywh()`, `polygon()`, `path()`).
- **Images**: `<image>` with an embedded PNG, JPEG or GIF (`data:` URI), `preserveAspectRatio` and `image-rendering`.
- **CSS values**: absolute and relative lengths (`px`, `pt`, `pc`, `in`, `cm`, `mm`, `q`, `em`, `rem`, `ex`, `ch`, `vw`, `vh`, `%`) and `calc()`, `min()`, `max()`, `clamp()`; geometry properties (`x`, `r`, `d`, ...); `translate`, `rotate`, `scale`; `paint-order`, `vector-effect: non-scaling-stroke`, `context-fill` / `context-stroke`; `inherit`, `initial`, `unset`, `revert`; colors in `rgb()`, `hsl()`, `hwb()`, `lab()`, `lch()`, `oklab()`, `oklch()`, `color()` and `color-mix()`.
- **SMIL & CSS animations**: `<animate>`, `<animateTransform>`, `<animateMotion>`, `<set>`, CSS `@keyframes`, CSS `linear()` easing, `%`/`em`/`rem` units in animated `stroke-dasharray`, animated `href` / `xlink:href` on `<use>`, animated `<marker>` references and placement attributes (`refX`, `refY`, `markerWidth`, `markerHeight`, `orient`, `markerUnits`, `viewBox`), and timeline queries (`Animated`, `Timeline`, `NextChange`).
- **Programmatic overrides**: override transforms (`Translate`, `Rotate`, `Scale`, `Skew`, `Pivot`, `Matrix`), paint (`Fill`, `Stroke`, `Color`, `currentColor`), opacity, visibility, stroke dashes, normalized arc-length stroke trimming (`Trim`), and `<text>` content (`Text`) by element ID, plus runtime CSS custom property overrides via `DrawOptions.Vars`, without mutating the parsed `Document`.
- **Concurrency & pooling**: `*Document` is immutable and goroutine-safe (`Draw`); stateful `*Renderer` reuses scratch buffers for per-frame rendering.
- **Binary document cache**: `Document.MarshalBinary` / `UnmarshalBinary` encodes parsed documents into a compact versioned binary format to skip XML parsing at startup (v1/v2 compact path encoding for static plain-color / `currentColor` icons; v3/v4 full-document encoding covering gradients, clips, masks, markers, isolated groups, forward `<use>`, CSS stylesheets, named nodes, SMIL/CSS animations, and extended v4 dictionaries for `<pattern>`, `<text>`, `<tspan>`, `<symbol>`, and typography attributes; backwards compatible with v1/v2/v3).
- **Cross-architecture deterministic output**: avoids fused multiply-add (FMA) drift across `amd64`, `arm64`, and `wasm` so pixel output is bit-for-bit identical everywhere.
- **Untrusted input hardening**: enforces nesting depth (`ErrNestingDepth`), expansion budgets (`ErrExpansionLimit`), and bounded dash generation with duty-cycle fallback. The limits default to `DefaultMaxNestingDepth` / `DefaultMaxExpandedElements` and can be set per document with `ParseWithOptions`. `Draw` returns a limit error without modifying the destination image.

## Installation

```sh
go get github.com/ironpark/svgx
```

### SIMD acceleration (optional)

On Go 1.27+ with `amd64` (AVX2) or `arm64` (NEON), building with `GOEXPERIMENT=simd` enables bit-exact SIMD rasterization kernels (~2.1–2.2× faster on large solid and gradient fills on ARM64 NEON):

```sh
GOEXPERIMENT=simd go build ./...
```

## Usage

### Static rendering

```go
doc, err := svgx.Parse(r)
if err != nil {
	return err
}

dst := image.NewRGBA(image.Rect(0, 0, 128, 128))

// FitMatrix maps the viewBox into 128×128, scaled uniformly and centered.
// A nil *DrawOptions draws the document at time zero.
if err := doc.Draw(dst, doc.FitMatrix(128, 128), nil); err != nil {
	return err // ErrNestingDepth or ErrExpansionLimit; dst is untouched
}
```

`Matrix` converts to and from `f64.Aff3` (`golang.org/x/image/math/f64`) with `Matrix.Aff3` and `MatrixFromAff3`.

### Animations, `currentColor`, and node overrides

```go
rend := doc.NewRenderer()
defer rend.Release()

opts := &svgx.DrawOptions{
	Time:         250 * time.Millisecond,
	CurrentColor: color.NRGBA{R: 0x20, G: 0x60, B: 0xff, A: 0xff},
	Overrides: svgx.Overrides{
		"spinner": svgx.NodeOverride{}.
			Pivot(svgx.PivotBox(0.5, 0.5)).
			Rotate(math.Pi / 4).
			Trim(0, 0.75, 0),
	},
}

if err := rend.Draw(dst, m, opts); err != nil {
	return err
}
```

Set `DrawOptions.Static` to draw the document's base rendering with its animations ignored; `CurrentColor` and `Overrides` still apply.

### Untrusted input

```go
doc, err := svgx.ParseWithOptions(r, &svgx.ParseOptions{
	MaxNestingDepth:     64,
	MaxExpandedElements: 4096,
	ColorScheme:         svgx.ColorSchemeDark,
	ReducedMotion:       false,
})
```

The limits hold at parse time and again on every `Draw`, since animation can change what a `<use>` or marker expands to.

### Binary serialization

```go
// Encodes static plain-color / currentColor icons as compact v1/v2, and full
// documents (gradients, clips, masks, markers, groups, CSS, animations) as v3.
data, err := doc.MarshalBinary() // or doc.AppendBinary(buf)
if err != nil {
	return err
}

var restored svgx.Document
if err := restored.UnmarshalBinary(data); err != nil { // reads v1, v2, and v3
	return err
}
```

## Unsupported SVG features

`Parse` fails on what it cannot draw rather than silently omitting it:

- an element it does not know, where elements are drawn (one inside `<defs>` or a `<clipPath>`, `<mask>` or `<marker>` is passed over);
- a style value it cannot read (`fill="notacolor"`, `opacity="abc"`, `transform="bogus(1)"`), on any element it knows, whether that element is drawn or only kept in `<defs>`;
- a `fill` or `stroke` naming a paint server the document does not have. One defined further down the document is found;
- an `<image>` outside the document, or in a format it cannot read. Nothing is ever loaded from a file or the network.

What SVG says is not drawn is passed over: `<title>`, `<metadata>`, `<script>`, elements of other namespaces such as an editor's, and the children `<switch>` does not take. A reference to a missing filter, clip path or mask is ignored, as browsers do.

Malformed path data (`d="..."`) is parsed gracefully up to the invalid segment rather than failing `Parse`.

Notable unsupported features include:

- `<foreignObject>` (but in a `<switch>` with something else to draw), scripts, and interaction (`:hover`)
- SVG images in an `<image>`, and `<feImage>` of an element
- `BackgroundImage`, `FillPaint` and `StrokePaint` as filter inputs, which are clear
- media queries of the size of the screen, which never match
- bidirectional text and shaping (ligatures, Arabic, Indic scripts)

A path's coordinates are kept in 64ths of a user unit; where units are large on the picture, as in a `viewBox` of `0 0 1 1`, shapes are made finer. Text is not, so give it a font size of more than a few units.

## License

Licensed under the Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE.md](NOTICE.md) for third-party attributions (`srwiley/oksvg`, `srwiley/rasterx`, Go, `golang.org/x/image`, and Ebitengine/ggfx).
