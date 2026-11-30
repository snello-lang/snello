// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ast

import (
	"errors"
	"reflect"

	"github.com/snello-lang/snello/compiler/token"
)

// Syntax read back from the bytes encode.go writes it to: each node made
// and numbered as the writer numbered it, a number met again naming the
// node read under it.

// errSyntax is what a NodeReader gives for bytes no NodeWriter wrote:
// an unknown node type, a number past the nodes read, or a map, which no
// syntax a body holds has.
var errSyntax = errors.New("syntax data damaged")

// A Decoder gives back what an Encoder was given, in the same order;
// past a mistake it gives zeros, and reports the mistake as its own. Len
// is how many items, at most, it has left to give, none past a mistake:
// a list read is never longer, since each element takes one at least.
type Decoder interface {
	Uint() uint64
	Int() int64
	String() string
	Pos() token.Pos
	Len() int
}

// A NodeReader reads the nodes a NodeWriter wrote, numbering them alike.
type NodeReader struct {
	dec   Decoder
	nodes []Node
	err   error
}

// NewNodeReader returns a reader from dec.
func NewNodeReader(dec Decoder) *NodeReader {
	return &NodeReader{dec: dec}
}

// Err returns the first mistake the reader met, or nil.
func (r *NodeReader) Err() error { return r.err }

// Node reads a node, or nil for none or after a mistake.
func (r *NodeReader) Node() Node {
	ref := r.dec.Uint()
	switch {
	case ref == nodeNone || r.err != nil:
		return nil
	case ref >= nodeFirst:
		if ref-nodeFirst >= uint64(len(r.nodes)) {
			r.err = errSyntax
			return nil
		}

		return r.nodes[ref-nodeFirst]
	case ref != nodeNew:
		r.err = errSyntax
		return nil
	}

	index := r.dec.Uint()
	if index >= uint64(len(nodeTypes)) {
		r.err = errSyntax
		return nil
	}

	v := reflect.New(nodeTypes[index].Elem())
	n := v.Interface().(Node)
	r.nodes = append(r.nodes, n)
	r.value(v.Elem())
	return n
}

// Count returns the number of nodes read.
func (r *NodeReader) Count() int { return len(r.nodes) }

// Numbered returns the node read under number i, or nil.
func (r *NodeReader) Numbered(i uint64) Node {
	if i >= uint64(len(r.nodes)) {
		r.err = errSyntax
		return nil
	}

	return r.nodes[i]
}

// value fills v with what the writer wrote of a value of its type. A
// node read into a field of a narrower type than it is, an Expr where a
// Stmt was written, is a mistake.
func (r *NodeReader) value(v reflect.Value) {
	if r.err != nil {
		return
	}

	switch v.Kind() {
	case reflect.Pointer:
		if v.Type().Implements(nodeType) {
			r.set(v, r.Node())
			return
		}

		if r.dec.Uint() == 0 {
			return
		}

		p := reflect.New(v.Type().Elem())
		r.value(p.Elem())
		v.Set(p)
	case reflect.Interface:
		r.set(v, r.Node())
	case reflect.Struct:
		for i := range v.NumField() {
			r.value(v.Field(i))
		}
	case reflect.Slice:
		n := r.dec.Uint()
		if n == 0 {
			return
		}

		if n-1 > uint64(r.dec.Len()) { // more elements than items left, or any past a mistake
			r.err = errSyntax
			return
		}

		s := reflect.MakeSlice(v.Type(), int(n-1), int(n-1))
		for i := 0; i < int(n-1) && r.err == nil; i++ {
			r.value(s.Index(i))
		}

		v.Set(s)
	case reflect.String:
		v.SetString(r.dec.String())
	case reflect.Bool:
		v.SetBool(r.dec.Uint() != 0)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == posType {
			v.SetInt(int64(r.dec.Pos()))
			return
		}

		v.SetInt(r.dec.Int())
	case reflect.Map:
		if r.dec.Uint() != 0 {
			r.err = errSyntax
		}
	}
}

// set puts n into the slot v when its type fits, and records a mistake
// when it does not.
func (r *NodeReader) set(v reflect.Value, n Node) {
	if n == nil {
		return
	}

	nv := reflect.ValueOf(n)
	if !nv.Type().AssignableTo(v.Type()) {
		r.err = errSyntax
		return
	}

	v.Set(nv)
}
