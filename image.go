// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svgx

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // the formats an <image> may be in
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/url"
	"strings"
	"sync"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

const (
	// maxImagePixels bounds the pixels of one embedded image.
	maxImagePixels = 1 << 24
	// maxDocImagePixels bounds those of all of a document's together.
	maxDocImagePixels = 1 << 26
)

var errImageSize = errors.New("svgx: embedded image is too large")

// imageData is a raster image embedded in a document.
type imageData struct {
	pix     *image.RGBA
	nearest bool // image-rendering: pixelated

	once   sync.Once
	levels []*image.RGBA // pix and its halvings
}

// decodeDataURI reads the raster image a data: URI holds. budget is the
// pixels the document may still have.
func decodeDataURI(href string, budget *int) (*imageData, error) {
	rest, ok := strings.CutPrefix(href, "data:")
	if !ok {
		if len(href) > 64 {
			href = href[:64] + "..."
		}
		return nil, fmt.Errorf("svgx: image %q is outside the document, which cannot be loaded", href)
	}
	meta, body, ok := strings.Cut(rest, ",")
	if !ok {
		return nil, errors.New("svgx: malformed data URI in image")
	}
	var data []byte
	var err error
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(meta)), ";base64") {
		if strings.IndexByte(body, '%') >= 0 {
			if body, err = url.PathUnescape(body); err != nil {
				return nil, fmt.Errorf("svgx: image: %w", err)
			}
		}
		body = strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\n', '\r', '=':
				return -1
			}
			return r
		}, body)
		data, err = base64.RawStdEncoding.DecodeString(body)
	} else {
		var s string
		s, err = url.PathUnescape(body)
		data = []byte(s)
	}
	if err != nil {
		return nil, fmt.Errorf("svgx: image: %w", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("svgx: image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImagePixels/cfg.Height || cfg.Width*cfg.Height > *budget {
		return nil, errImageSize
	}
	*budget -= cfg.Width * cfg.Height
	m, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("svgx: image: %w", err)
	}
	pix := image.NewRGBA(image.Rect(0, 0, m.Bounds().Dx(), m.Bounds().Dy()))
	draw.Draw(pix, pix.Rect, m, m.Bounds().Min, draw.Src)
	return &imageData{pix: pix}, nil
}

// loadImage decodes what the <image> or <feImage> eid shows, if anything.
func (b *sceneBuilder) loadImage(eid svganim.ElemID) error {
	sc := b.sc
	href := elemHref(&sc.elems[eid])
	if sc.elems[eid].tag == "feImage" && strings.HasPrefix(href, "#") {
		return errors.New("svgx: feImage of an element is not supported")
	}
	if href == "" || strings.HasPrefix(href, "#") {
		return nil
	}
	if sc.images == nil {
		sc.images = make(map[svganim.ElemID]*imageData, 4)
		b.imageBudget = maxDocImagePixels
	}
	img, err := decodeDataURI(href, &b.imageBudget)
	if err != nil {
		return err
	}
	sc.images[eid] = img
	return nil
}

// fitImages gives each <image> its picture and its place.
func (sc *scene) fitImages() {
	for eid, img := range sc.images {
		e := &sc.elems[eid]
		if e.tag != "image" || e.geom == nil {
			continue
		}
		sc.hasStaticSceneOnly = true
		switch strings.ToLower(sc.inherited(eid, "image-rendering")) {
		case "pixelated", "crisp-edges", "optimizespeed":
			img.nearest = true
		}
		g := *e.geom
		g.img = img
		e.geom = &g
		e.path = nil
		g.buildInto(&e.path)
	}
}

// imageAspect is the preserveAspectRatio among attrs.
func imageAspect(attrs []xml.Attr) (par preserveAspectRatio) {
	for _, a := range attrs {
		if a.Name.Local == "preserveAspectRatio" {
			par, _ = parsePreserveAspectRatio(a.Value)
		}
	}
	return par
}

// imageBox is the box of an <image>: as large as its picture, or in its
// proportions, where it does not say.
func (g *geometry) imageBox() svganim.Rect {
	r := svganim.Rect{X: g.x, Y: g.y, W: g.w, H: g.h}
	if g.img == nil {
		return svganim.Rect{}
	}
	nw, nh := float64(g.img.pix.Rect.Dx()), float64(g.img.pix.Rect.Dy())
	switch {
	case !g.setRx && !g.setRy: // which stand for the width and the height
		r.W, r.H = nw, nh
	case !g.setRx:
		r.W = r.H * nw / nh
	case !g.setRy:
		r.H = r.W * nh / nw
	}
	return r
}

// place puts the image in box: where in box it is seen, and what maps its
// pixels there.
func (d *imageData) place(box svganim.Rect, par preserveAspectRatio) (seen svganim.Rect, m rasterx.Matrix2D, ok bool) {
	size := Rect{W: float64(d.pix.Rect.Dx()), H: float64(d.pix.Rect.Dy())}
	sx, sy, tx, ty, ok := par.params(size, box.W, box.H)
	if !ok {
		return seen, rasterx.Identity, false
	}
	m = rasterx.Identity.Translate(box.X+tx, box.Y+ty).Scale(sx, sy)
	x0, y0 := max(box.X, box.X+tx), max(box.Y, box.Y+ty)
	x1, y1 := min(box.X+box.W, box.X+tx+float64(size.W*sx)), min(box.Y+box.H, box.Y+ty+float64(size.H*sy))
	return svganim.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, m, true
}

// imagePaint is an image as a paint, m mapping its pixels to user space.
type imagePaint struct {
	img *imageData
	m   rasterx.Matrix2D
}

// halvings returns d's levels, each half the one before in both ways, as
// what a much smaller drawing of it is sampled from.
func (d *imageData) halvings() []*image.RGBA {
	d.once.Do(func() {
		d.levels = []*image.RGBA{d.pix}
		for m := d.pix; m.Rect.Dx() > 1 || m.Rect.Dy() > 1; {
			w, h := m.Rect.Dx(), m.Rect.Dy()
			half := image.NewRGBA(image.Rect(0, 0, (w+1)/2, (h+1)/2))
			for y := range half.Rect.Dy() {
				y0, y1 := 2*y, min(2*y+1, h-1)
				for x := range half.Rect.Dx() {
					x0, x1 := 2*x, min(2*x+1, w-1)
					o := half.Pix[half.Stride*y+4*x:]
					for c := range 4 {
						o[c] = uint8((uint32(m.Pix[m.Stride*y0+4*x0+c]) + uint32(m.Pix[m.Stride*y0+4*x1+c]) +
							uint32(m.Pix[m.Stride*y1+4*x0+c]) + uint32(m.Pix[m.Stride*y1+4*x1+c]) + 2) / 4)
					}
				}
			}
			d.levels = append(d.levels, half)
			m = half
		}
	})
	return d.levels
}

// imageSpan draws an image, sampled between its pixels.
type imageSpan struct {
	pix     *image.RGBA
	inv     rasterx.Matrix2D // from the target's pixels to pix's
	op      uint32           // of 0xffff
	nearest bool
}

func (ip *imagePaint) paint(dst *imageSpan, opacity float64, m rasterx.Matrix2D) rasterx.Paint {
	m = m.Mult(ip.m)
	if det := float64(m.A*m.D) - float64(m.B*m.C); !(math.Abs(det) > 1e-12) || !(opacity > 0) {
		return rasterx.Paint{}
	}
	*dst = imageSpan{pix: ip.img.pix, op: uint32(min(opacity, 1)*0xffff + 0.5), nearest: ip.img.nearest}
	if scale := max(math.Hypot(m.A, m.B), math.Hypot(m.C, m.D)); scale < 0.75 && !dst.nearest {
		lv, levels := 0, ip.img.halvings()
		for scale < 0.75 && lv < len(levels)-1 {
			scale *= 2
			lv++
		}
		dst.pix = levels[lv]
		m = m.Scale(float64(ip.img.pix.Rect.Dx())/float64(dst.pix.Rect.Dx()), float64(ip.img.pix.Rect.Dy())/float64(dst.pix.Rect.Dy()))
	}
	dst.inv = m.Invert()
	return rasterx.Paint{Span: dst}
}

// BlendSpan implements rasterx.SpanPainter.
func (s *imageSpan) BlendSpan(pix []uint8, mask []uint16, alphaMask []uint8, x0, y int) {
	w, h := s.pix.Rect.Dx(), s.pix.Rect.Dy()
	src, stride := s.pix.Pix, s.pix.Stride
	for i, ma16 := range mask {
		ma := uint32(ma16)
		if alphaMask != nil {
			ma = ma * uint32(alphaMask[i]) / 255
		}
		if ma == 0 {
			continue
		}
		u, v := s.inv.Transform(float64(x0+i)+0.5, float64(y)+0.5)
		var c [4]uint32 // in 16 bits
		if s.nearest {
			o := stride*clampInt(math.Floor(v), h) + 4*clampInt(math.Floor(u), w)
			for k := range 4 {
				c[k] = uint32(src[o+k]) * 0x101
			}
		} else {
			u, v = u-0.5, v-0.5
			fu, fv := math.Floor(u), math.Floor(v)
			wu, wv := uint32((u-fu)*256), uint32((v-fv)*256)
			xa, xb := 4*clampInt(fu, w), 4*clampInt(fu+1, w)
			ya, yb := stride*clampInt(fv, h), stride*clampInt(fv+1, h)
			for k := range 4 {
				top := uint32(src[ya+xa+k])*(256-wu) + uint32(src[ya+xb+k])*wu
				bot := uint32(src[yb+xa+k])*(256-wu) + uint32(src[yb+xb+k])*wu
				c[k] = uint32((uint64(top*(256-wv)+bot*wv) * 0x101) >> 16)
			}
		}
		if s.op != 0xffff {
			for k := range 4 {
				c[k] = c[k] * s.op / 0xffff
			}
		}
		q := pix[4*i : 4*i+4 : 4*i+4]
		a := 0xffff - c[3]*ma/0xffff
		for k := range 4 {
			q[k] = uint8(uint16((uint32(q[k])*0x101*a+c[k]*ma)/0xffff) >> 8)
		}
	}
}

func clampInt(f float64, n int) int {
	return int(max(0, min(f, float64(n-1))))
}
