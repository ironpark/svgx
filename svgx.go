// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

// Package svgx parses and rasterizes SVG documents on the CPU.
//
// It supports a rich subset of SVG 1.1 along with SMIL and CSS animations,
// CSS stylesheets, currentColor, clipPath, mask, marker, programmatic node
// overrides (including stroke path trimming), deterministic cross-architecture
// rasterization, and a compact versioned binary cache format.
package svgx

import (
	"encoding"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ironpark/svgx/internal/rasterx"
	"github.com/ironpark/svgx/internal/svganim"
)

const (
	// DefaultMaxNestingDepth is the nesting limit Parse applies: the deepest
	// allowed chain of XML elements and <use>/<clipPath>/<mask>/<marker>
	// expansion.
	DefaultMaxNestingDepth = 256
	// DefaultMaxExpandedElements is the expansion budget Parse applies: the
	// most elements that <use>, <clipPath>, <mask>, and <marker> expansion may
	// produce in a document or in one frame.
	DefaultMaxExpandedElements = 65536
)

var (
	// ErrNestingDepth is returned by Parse and Draw when element nesting or
	// <use> chaining exceeds the document's nesting limit.
	ErrNestingDepth = errors.New("svgx: element nesting depth limit exceeded")
	// ErrExpansionLimit is returned by Parse and Draw when amplified elements
	// produced by <use>, <clipPath>, <mask>, or <marker> expansion exceed the
	// document's expansion budget. Work proportional to direct source size,
	// target pixel area, or CSS matching is not covered by this limit.
	ErrExpansionLimit = errors.New("svgx: expanded element limit exceeded")
)

// limits are the untrusted-input bounds a Document was parsed with. They hold
// at parse time and again on every evaluation, since animation can change
// what a <use> or marker expands to.
type limits struct {
	depth    int
	expanded int
}

func defaultLimits() limits {
	return limits{depth: DefaultMaxNestingDepth, expanded: DefaultMaxExpandedElements}
}

// ParseOptions configures ParseWithOptions. The zero value is what Parse uses.
type ParseOptions struct {
	// MaxNestingDepth bounds element nesting and <use>/<clipPath>/<mask>/<marker>
	// chaining, at parse time and on every draw. Zero means
	// DefaultMaxNestingDepth.
	MaxNestingDepth int
	// MaxExpandedElements bounds the elements that <use>, <clipPath>, <mask>,
	// and <marker> expansion may produce, at parse time and on every draw.
	// Zero means DefaultMaxExpandedElements.
	MaxExpandedElements int
}

func (o *ParseOptions) limits() limits {
	lim := defaultLimits()
	if o == nil {
		return lim
	}
	if o.MaxNestingDepth > 0 {
		lim.depth = o.MaxNestingDepth
	}
	if o.MaxExpandedElements > 0 {
		lim.expanded = o.MaxExpandedElements
	}
	return lim
}

// Document is a parsed SVG document. It is immutable once parsed: its methods
// can be called concurrently from multiple goroutines. The zero value is an
// empty document that draws nothing.
type Document struct {
	limits  limits
	viewBox struct{ X, Y, W, H float64 }
	grads   map[string]*rasterx.Gradient
	defs    map[string][]definition
	paths   []svgPath
	clips   map[string]*captured // clipPath and mask elements, by id
	markers map[string]*captured // marker elements, by id
	classes map[string][]svganim.Decl

	scene               *scene
	static              *staticCache
	usesCurrentColor    bool
	gradHasCurrentColor bool
}

var (
	_ encoding.BinaryMarshaler   = (*Document)(nil)
	_ encoding.BinaryUnmarshaler = (*Document)(nil)
	_ encoding.BinaryAppender    = (*Document)(nil)
)

// Parse reads an SVG document from r with the default limits. It fails on
// elements or path commands it cannot draw rather than silently dropping them.
func Parse(r io.Reader) (*Document, error) {
	return ParseWithOptions(r, nil)
}

// ParseWithOptions is Parse with opts; a nil opts is the same as Parse.
func ParseWithOptions(r io.Reader, opts *ParseOptions) (*Document, error) {
	d, err := parseDocument(r, opts.limits())
	if err != nil {
		return nil, wrapErr(err)
	}
	return d, nil
}

// wrapErr marks err as coming from this package. Sentinel errors and errors
// that already carry the package prefix pass through unchanged, so errors.Is
// and == both keep working on ErrNestingDepth and the like.
func wrapErr(err error) error {
	if err == nil || strings.HasPrefix(err.Error(), "svgx: ") {
		return err
	}
	return fmt.Errorf("svgx: %w", err)
}

// ViewBox returns the document's user-space viewBox rectangle.
func (d *Document) ViewBox() Rect {
	if d == nil {
		return Rect{}
	}
	return Rect(d.viewBox)
}

// FitMatrix returns the matrix that maps the document's viewBox into a
// width-by-height pixel rectangle at the origin, scaled uniformly and
// centered, as preserveAspectRatio="xMidYMid meet" does. It is the identity
// for a document without a viewBox or for a non-positive size.
func (d *Document) FitMatrix(width, height float64) Matrix {
	vb := d.ViewBox()
	var m Matrix
	if !(vb.W > 0 && vb.H > 0 && width > 0 && height > 0) {
		return m
	}
	s := min(width/vb.W, height/vb.H)
	m.Translate(-vb.X, -vb.Y)
	m.Scale(s, s)
	m.Translate((width-vb.W*s)/2, (height-vb.H*s)/2)
	return m
}
