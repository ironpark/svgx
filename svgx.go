// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

// Package svgx parses and rasterizes SVG documents on the CPU into *image.RGBA.
//
// It supports a rich subset of SVG 1.1 along with SMIL and CSS animations,
// CSS stylesheets, currentColor, clipPath, mask, marker, programmatic node
// overrides (including stroke path trimming), deterministic cross-architecture
// rasterization, and a compact binary cache format for static plain-color icons.
package svgx

import (
	"errors"
	"fmt"
	"image"
	"io"
	"sync"
)

// Document is a parsed SVG document. Its methods can be called concurrently
// from multiple goroutines.
type Document struct {
	icon *svgIcon
}

// Parse reads an SVG document from r. It fails on elements or path commands
// it cannot draw rather than silently dropping them.
func Parse(r io.Reader) (*Document, error) {
	icon, err := readIconStream(r)
	if err != nil {
		if errors.Is(err, ErrNestingDepth) || errors.Is(err, ErrExpansionLimit) {
			return nil, err
		}
		return nil, fmt.Errorf("svgx: %w", err)
	}
	return &Document{icon: icon}, nil
}

// MarshalBinary encodes a parsed document into a compact, versioned binary
// form that can be restored with UnmarshalBinary without re-parsing XML.
// It supports static documents made of shapes painted in plain colors or
// currentColor; documents with gradients, clip paths, masks, markers, or
// animations return ErrNoBinaryForm.
func (d *Document) MarshalBinary() ([]byte, error) {
	var icon *svgIcon
	if d != nil {
		icon = d.icon
	}
	if icon == nil {
		icon = &svgIcon{}
	}
	b, err := icon.AppendBinary(nil)
	if err != nil {
		if errors.Is(err, ErrNoBinaryForm) {
			return nil, err
		}
		return nil, fmt.Errorf("svgx: %w", err)
	}
	return b, nil
}

// UnmarshalBinary restores a Document previously encoded by MarshalBinary.
func (d *Document) UnmarshalBinary(data []byte) error {
	icon, err := readBinary(data)
	if err != nil {
		return err
	}
	d.icon = icon
	return nil
}

// ViewBox returns the document's user-space viewBox rectangle.
func (d *Document) ViewBox() (x, y, width, height float64) {
	if d == nil || d.icon == nil {
		return 0, 0, 0, 0
	}
	b := d.icon.ViewBox
	return b.X, b.Y, b.W, b.H
}

// Draw draws the document's static base rendering onto dst, with m mapping
// document user space to dst pixels. It discards any draw-time limit error;
// use DrawErr to observe ErrNestingDepth or ErrExpansionLimit.
func (d *Document) Draw(dst *image.RGBA, m Matrix) {
	_ = d.DrawErr(dst, m)
}

// DrawErr draws the document's static base rendering onto dst, with m mapping
// document user space to dst pixels. If evaluation exceeds the nesting or
// expansion limit (returning ErrNestingDepth or ErrExpansionLimit), dst is
// left untouched, Bounds reports false for that state, and subsequent
// under-budget frames render normally.
func (d *Document) DrawErr(dst *image.RGBA, m Matrix) error {
	if d == nil || d.icon == nil || dst == nil {
		return nil
	}
	b := dst.Bounds()
	if b.Empty() {
		return nil
	}
	p := getPainter()
	p.Scanner.Dest, p.Scanner.Targ = dst, b
	p.Dasher.SetBounds(b.Dx(), b.Dy())
	err := d.icon.DrawTransformedErr(p, 1, m.toRasterx())
	// Release dst and any retained masks before returning the painter to the pool.
	p.Release()
	putPainter(p)
	if err != nil {
		if errors.Is(err, ErrNestingDepth) || errors.Is(err, ErrExpansionLimit) {
			return err
		}
		return fmt.Errorf("svgx: %w", err)
	}
	return nil
}

var painterPool = sync.Pool{
	New: func() any {
		return newPainter(0, 0, nil, image.Rectangle{})
	},
}

func getPainter() *painter {
	return painterPool.Get().(*painter)
}

func putPainter(p *painter) {
	painterPool.Put(p)
}
