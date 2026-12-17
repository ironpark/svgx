// Copyright 2026 The ggfx Authors
// SPDX-License-Identifier: Apache-2.0

package svganim

import (
	"slices"
	"testing"
)

// Transform lists evaluated into a scratch are those evaluated without
// one, and a list returned before stays as it was while the scratch grows
// with later evaluations.
func TestEvalTransformIntoScratch(t *testing.T) {
	sc := &fakeScene{}
	root := sc.add("svg", "", nil, -1, nil)
	var els []ElemID
	b := NewBuilder()
	add := func(attrs ...string) {
		e := sc.add("g", "", nil, root, nil)
		els = append(els, e)
		b.SMILElement(smilStart("animateTransform", append([]string{"attributeName", "transform"}, attrs...)...), e, false)
	}
	add("type", "rotate", "values", "0 5 5;90 5 5;0 5 5", "dur", "2s", "repeatCount", "indefinite")
	add("type", "translate", "from", "0 0", "to", "8 -4", "dur", "1s", "repeatCount", "indefinite", "additive", "sum")
	add("type", "scale", "from", "1", "by", "1", "dur", "1s", "repeatCount", "3", "accumulate", "sum", "fill", "freeze")
	add("type", "skewX", "values", "0;30", "dur", "1s", "repeatCount", "indefinite", "additive", "sum")
	add("type", "rotate", "values", "0;45", "dur", "1s", "repeatCount", "indefinite", "additive", "sum")
	// A list matched by nothing interpolates through matrices.
	b.SMILElement(smilStart("animateTransform", "attributeName", "transform", "type", "translate",
		"values", "0 0;10 10", "dur", "1s", "repeatCount", "indefinite"), els[3], false)
	as, _, _ := b.Compile(sc)

	base := Value{Kind: ValTransformList, Xf: []TransformFn{{Op: TfTranslate, Args: [6]float64{3, 4}, N: 2}}}
	baseCopy := slices.Clone(base.Xf)
	var scratch []TransformFn
	type kept struct {
		v, want Value
	}
	var all []kept
	for _, e := range els {
		for _, at := range []float64{0, 0.13, 0.5, 0.77, 1.4, 2.6, 4} {
			want, wok := as.Eval(e, PropTransform, at, base, nil)
			got, gok := as.Eval(e, PropTransform, at, base, &EvalCtx{Scratch: &scratch})
			if wok != gok || !slices.Equal(got.Xf, want.Xf) {
				t.Fatalf("elem %d at %g: into scratch %+v (%v), without %+v (%v)", e, at, got.Xf, gok, want.Xf, wok)
			}
			all = append(all, kept{got, want})
		}
	}
	if len(scratch) == 0 {
		t.Fatal("nothing went to the scratch: nothing is tested")
	}
	for i, k := range all {
		if !slices.Equal(k.v.Xf, k.want.Xf) {
			t.Fatalf("result %d changed as the scratch grew: %+v, want %+v", i, k.v.Xf, k.want.Xf)
		}
	}
	if !slices.Equal(base.Xf, baseCopy) {
		t.Fatalf("the base changed: %+v", base.Xf)
	}
}
