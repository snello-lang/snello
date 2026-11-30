// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ast

import (
	"reflect"
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

// TestNodesDamaged checks that a reader refuses what no writer wrote.
func TestNodesDamaged(t *testing.T) {
	for _, items := range [][]any{
		{uint64(nodeNew), uint64(len(nodeTypes))}, // a node type past the list
		{uint64(nodeFirst)},                       // a number past the nodes read
		{uint64(7)},                               // a reference of no kind
		{uint64(nodeNew), nodeIndexOf[*ExprStmt](), uint64(nodeNew), nodeIndexOf[*FuncDecl]()}, // a declaration where an expression goes
	} {
		r := NewNodeReader(&tapeReader{items: items})
		if n := r.Node(); r.Err() == nil {
			t.Errorf("%v: read %#v, want an error", items, n)
		}
	}
}

func nodeIndexOf[T Node]() uint64 { return nodeIndex[reflect.TypeFor[T]()] }

// A tapeReader is a Decoder over the list a tape wrote.
type tapeReader struct{ items []any }

func pop[T any](t *tapeReader) T {
	var zero T
	if len(t.items) == 0 {
		return zero
	}

	x, _ := t.items[0].(T)
	t.items = t.items[1:]
	return x
}

func (t *tapeReader) Uint() uint64   { return pop[uint64](t) }
func (t *tapeReader) Int() int64     { return pop[int64](t) }
func (t *tapeReader) String() string { return pop[string](t) }
func (t *tapeReader) Pos() token.Pos { return pop[token.Pos](t) }
func (t *tapeReader) Len() int       { return len(t.items) }
