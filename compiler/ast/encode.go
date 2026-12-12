// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ast

import (
	"errors"
	"reflect"

	"github.com/snello-lang/snello/compiler/token"
)

// Syntax written to bytes, for the bodies a package's export data
// carries, which decode.go reads back: every node a tree holds, each
// written in full the first time it is met and named by its number
// after, so that a node two trees share, a selector the checker wrote
// over a field of a body, reads back as one node. The walk is the one
// Clone and Inspect take, field by field, so a node type added to this
// package is written as soon as it is listed in nodeTypes.

const (
	// A reference to a node: none, one written in full after it, or the
	// number of one written before, from nodeFirst on.
	nodeNone  = 0
	nodeNew   = 1
	nodeFirst = 2
)

// nodeTypes lists every node type, a type an interface field may hold;
// a node is written as its index here. A test checks that every type of
// this package with a Pos method is listed.
var nodeTypes = [...]reflect.Type{
	reflect.TypeFor[*File](), reflect.TypeFor[*ImportSpec](), reflect.TypeFor[*Ident](), reflect.TypeFor[*BasicLit](),
	reflect.TypeFor[*Field](), reflect.TypeFor[*Param](), reflect.TypeFor[*TypeParam](), reflect.TypeFor[*FuncDecl](),
	reflect.TypeFor[*TypeDecl](), reflect.TypeFor[*TraitDecl](), reflect.TypeFor[*VarDecl](), reflect.TypeFor[*NamedType](),
	reflect.TypeFor[*SelfType](), reflect.TypeFor[*PointerType](), reflect.TypeFor[*OptionType](), reflect.TypeFor[*RefType](),
	reflect.TypeFor[*SliceType](), reflect.TypeFor[*ArrayType](), reflect.TypeFor[*MapType](), reflect.TypeFor[*ChanType](),
	reflect.TypeFor[*FuncType](), reflect.TypeFor[*TupleType](), reflect.TypeFor[*StructType](), reflect.TypeFor[*EnumType](),
	reflect.TypeFor[*Variant](), reflect.TypeFor[*BadStmt](), reflect.TypeFor[*BlockStmt](), reflect.TypeFor[*DeclStmt](),
	reflect.TypeFor[*EmptyStmt](), reflect.TypeFor[*ExprStmt](), reflect.TypeFor[*SendStmt](), reflect.TypeFor[*IncDecStmt](),
	reflect.TypeFor[*AssignStmt](), reflect.TypeFor[*SpawnStmt](), reflect.TypeFor[*DeferStmt](), reflect.TypeFor[*ReturnStmt](),
	reflect.TypeFor[*BranchStmt](), reflect.TypeFor[*IfStmt](), reflect.TypeFor[*IfBindStmt](), reflect.TypeFor[*ForStmt](),
	reflect.TypeFor[*RangeStmt](), reflect.TypeFor[*SelectStmt](), reflect.TypeFor[*CommClause](), reflect.TypeFor[*BadExpr](),
	reflect.TypeFor[*ParenExpr](), reflect.TypeFor[*TupleExpr](), reflect.TypeFor[*SelectorExpr](), reflect.TypeFor[*IndexExpr](),
	reflect.TypeFor[*SliceExpr](), reflect.TypeFor[*CallExpr](), reflect.TypeFor[*UnaryExpr](), reflect.TypeFor[*BinaryExpr](),
	reflect.TypeFor[*SpawnExpr](), reflect.TypeFor[*CoalesceExpr](), reflect.TypeFor[*TypeExpr](), reflect.TypeFor[*TryExpr](),
	reflect.TypeFor[*CompositeLit](), reflect.TypeFor[*KeyValueExpr](), reflect.TypeFor[*PartExpr](), reflect.TypeFor[*PartsElt](),
	reflect.TypeFor[*FuncLit](), reflect.TypeFor[*IfExpr](), reflect.TypeFor[*MatchExpr](), reflect.TypeFor[*MatchArm](),
	reflect.TypeFor[*WildcardPat](), reflect.TypeFor[*TypePat](), reflect.TypeFor[*PartsPat](), reflect.TypeFor[*IdentPat](),
	reflect.TypeFor[*LitPat](), reflect.TypeFor[*RangePat](), reflect.TypeFor[*TuplePat](), reflect.TypeFor[*VariantPat](),
	reflect.TypeFor[*OrPat](), reflect.TypeFor[*CommentGroup](), reflect.TypeFor[*LengthArg](),
}

// nodeIndex is each node type's index in nodeTypes.
var nodeIndex = func() map[reflect.Type]uint64 {
	m := make(map[reflect.Type]uint64, len(nodeTypes))
	for i, t := range nodeTypes {
		m[t] = uint64(i)
	}

	return m
}()

// An Encoder is where a NodeWriter writes: numbers, strings and
// positions, in an encoding of the caller's.
type Encoder interface {
	Uint(x uint64)
	Int(x int64)
	String(s string)
	Pos(p token.Pos)
}

// A NodeWriter writes nodes to an Encoder, numbering each the first
// time it is met: the numbers are those a NodeReader gives the nodes it
// reads, so that a table keyed by node can be written by number.
type NodeWriter struct {
	enc     Encoder
	numbers map[Node]uint64
	nodes   []Node // by number
	err     error
}

// NewNodeWriter returns a writer to enc.
func NewNodeWriter(enc Encoder) *NodeWriter {
	return &NodeWriter{enc: enc, numbers: make(map[Node]uint64)}
}

// Node writes n, in full the first time and by its number after.
func (w *NodeWriter) Node(n Node) {
	if n == nil || reflect.ValueOf(n).IsNil() {
		w.enc.Uint(nodeNone)
		return
	}

	if i, ok := w.numbers[n]; ok {
		w.enc.Uint(i + nodeFirst)
		return
	}

	v := reflect.ValueOf(n)
	index, ok := nodeIndex[v.Type()]
	if !ok {
		w.err = errors.New("syntax: " + v.Type().String() + " is not listed in nodeTypes")
		w.enc.Uint(nodeNone)
		return
	}

	w.numbers[n] = uint64(len(w.nodes))
	w.nodes = append(w.nodes, n)
	w.enc.Uint(nodeNew)
	w.enc.Uint(index)
	w.value(v.Elem())
}

// Err returns the first node the writer could not write, a type
// nodeTypes does not list, or nil.
func (w *NodeWriter) Err() error { return w.err }

// Count returns the number of nodes written.
func (w *NodeWriter) Count() int { return len(w.nodes) }

// Numbered returns the node written under number i.
func (w *NodeWriter) Numbered(i int) Node { return w.nodes[i] }

// Number returns the number n was written under, and whether it was.
func (w *NodeWriter) Number(n Node) (uint64, bool) {
	i, ok := w.numbers[n]
	return i, ok
}

// value writes what v holds, field by field and element by element.
func (w *NodeWriter) value(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.Type().Implements(nodeType) {
			w.Node(v.Interface().(Node))
			return
		}

		if v.IsNil() {
			w.enc.Uint(0)
			return
		}

		w.enc.Uint(1)
		w.value(v.Elem())
	case reflect.Interface:
		if v.IsNil() {
			w.enc.Uint(nodeNone)
			return
		}

		w.Node(v.Interface().(Node))
	case reflect.Struct:
		for i := range v.NumField() {
			w.value(v.Field(i))
		}
	case reflect.Slice:
		if v.IsNil() {
			w.enc.Uint(0)
			return
		}

		w.enc.Uint(uint64(v.Len()) + 1)
		for i := range v.Len() {
			w.value(v.Index(i))
		}
	case reflect.String:
		w.enc.String(v.String())
	case reflect.Bool:
		if v.Bool() {
			w.enc.Uint(1)
		} else {
			w.enc.Uint(0)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == posType {
			w.enc.Pos(token.Pos(v.Int()))
			return
		}

		w.enc.Int(v.Int())
	case reflect.Map:
		w.enc.Uint(uint64(v.Len())) // none in a body; a reader refuses any
	}
}
