# svgx

`svgx` is a pure-Go CPU SVG parser, animation evaluator, and deterministic 2D rasterizer that draws into standard library `*image.RGBA` images.

It combines a hardened, heavily extended SVG engine (originally forked from `srwiley/oksvg` and `srwiley/rasterx`, with SMIL/CSS animation support and public API originated in [ggfx](https://github.com/ironpark/ggfx)) into a single standalone module with only `golang.org/x/image` as an external dependency and no cgo or GPU requirement.

## Features

- **Pure Go, minimal dependencies**: only depends on `golang.org/x/image` (no cgo, no GPU).
- **SVG 1.1 subset**: paths, basic shapes (`rect`, `circle`, `ellipse`, `line`, `polyline`, `polygon`), groups, `<defs>`, `<use>`, transforms, linear and radial gradients (`objectBoundingBox` and `userSpaceOnUse`, pad/reflect/repeat spread), opacity, `fill-rule` / `clip-rule`, `<clipPath>`, `<mask>`, `<marker>`, inline styles, and CSS stylesheets.
- **SMIL & CSS animations**: `<animate>`, `<animateTransform>`, `<animateMotion>`, `<set>`, CSS `@keyframes`, and timeline queries (`Animated`, `Timeline`, `NextChange`).
- **Programmatic overrides**: override transforms (`Translate`, `Rotate`, `Scale`, `Skew`, `Pivot`, `Matrix`), paint (`Fill`, `Stroke`, `Color`, `currentColor`), opacity, visibility, stroke dashes, and normalized arc-length stroke trimming (`Trim`) by element ID without mutating the parsed `Document`.
- **Concurrency & pooling**: `*Document` is immutable and goroutine-safe (`Draw` / `DrawWith`); stateful `*Renderer` reuses scratch buffers for per-frame rendering.
- **Binary icon cache**: `Document.MarshalBinary` / `UnmarshalBinary` encodes static plain-color / `currentColor` icons into a compact versioned binary format to skip XML parsing at startup.
- **Cross-architecture deterministic output**: avoids fused multiply-add (FMA) drift across `amd64`, `arm64`, and `wasm` so pixel output is bit-for-bit identical everywhere.
- **Untrusted input hardening**: enforces nesting depth (`ErrNestingDepth`), expansion budgets (`ErrExpansionLimit`), and bounded dash generation with duty-cycle fallback. Use `DrawErr`, `DrawWithErr`, or `Renderer.DrawErr` to observe draw-time limit errors without modifying the destination image.

## Installation

```sh
go get github.com/ironpark/svgx
```

## Usage

### Static rendering

```go
doc, err := svgx.Parse(r)
if err != nil {
	return err
}

_, _, w, h := doc.ViewBox()
dst := image.NewRGBA(image.Rect(0, 0, 128, 128))

var m svgx.Matrix
m.Scale(128/w, 128/h)
doc.Draw(dst, m)
```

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

rend.Draw(dst, m, opts)
```

### Binary serialization (static plain-color icons)

```go
data, err := doc.MarshalBinary() // returns ErrNoBinaryForm for gradients, clips, masks, markers, or animations
if err != nil {
	return err
}

var restored svgx.Document
if err := restored.UnmarshalBinary(data); err != nil {
	return err
}
```

## Unsupported SVG features

`Parse` fails on elements or path commands it cannot draw rather than silently omitting them. Notable unsupported features include:

- `<filter>`, `<pattern>`, `<image>`, `<symbol>`, `<text>`, `<foreignObject>`, `<switch>`, `<script>`, `<a>`
- Gradient templating via `href` / `xlink:href` on `<linearGradient>` / `<radialGradient>`
- `clipPathUnits="objectBoundingBox"` and `maskUnits="objectBoundingBox"`
- CSS custom properties / `var()` and `preserveAspectRatio`

## License

Licensed under the Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE.md](NOTICE.md) for third-party attributions (`srwiley/oksvg`, `srwiley/rasterx`, Go, `golang.org/x/image`, and Ebitengine/ggfx).
