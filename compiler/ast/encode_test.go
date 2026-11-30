// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ast

import (
	goast "go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/token"
)

// TestNodeTypesListed checks that nodeTypes lists every type of this
// package with a Pos method, so that no node a body holds goes
// unwritten.
func TestNodeTypesListed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	var want []string
	fset := gotoken.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		f, err := goparser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, d := range f.Decls {
			fd, ok := d.(*goast.FuncDecl)
			if !ok || fd.Name.Name != "Pos" || fd.Recv == nil {
				continue
			}

			if star, ok := fd.Recv.List[0].Type.(*goast.StarExpr); ok {
				want = append(want, star.X.(*goast.Ident).Name)
			}
		}
	}

	var have []string
	for _, nt := range nodeTypes {
		have = append(have, nt.Elem().Name())
	}

	slices.Sort(want)
	slices.Sort(have)
	if !slices.Equal(want, have) {
		t.Errorf("nodeTypes lists\n  %v\nthe types with a Pos method are\n  %v", have, want)
	}
}

// TestNodesRoundTrip checks that a tree of many kinds of node reads
// back as written, and that a node met twice reads back as one node.
// The library's declarations are read back whole by the export data's
// test, which parses them.
func TestNodesRoundTrip(t *testing.T) {
	shared := &Ident{NamePos: 3, Name: "x"}
	fn := &FuncDecl{
		Name:       &Ident{NamePos: 1, Name: "f"},
		TypeParams: []*TypeParam{{Name: &Ident{NamePos: 2, Name: "T"}}},
		Body: &BlockStmt{Lbrace: 4, List: []Stmt{
			&ExprStmt{X: &BinaryExpr{X: shared, OpPos: 5, Op: token.ADD, Y: shared}},
			&ReturnStmt{Return: 6, Results: []Expr{&BasicLit{ValuePos: 7, Kind: token.STRING, Value: `"a"`}}},
			&IfStmt{If: 8, Cond: &Ident{NamePos: 9, Name: "ok"}, Body: &BlockStmt{Lbrace: 10}},
		}},
	}

	tp := &tape{}
	w := NewNodeWriter(tp)
	w.Node(fn)
	if w.Err() != nil {
		t.Fatal(w.Err())
	}

	r := NewNodeReader(&tapeReader{items: tp.items})
	got := r.Node()
	if r.Err() != nil {
		t.Fatal(r.Err())
	}

	if !reflect.DeepEqual(got, Node(fn)) {
		t.Fatalf("read back changed:\n%#v", got)
	}

	sum := got.(*FuncDecl).Body.List[0].(*ExprStmt).X.(*BinaryExpr)
	if sum.X != sum.Y {
		t.Error("a node met twice read back as two")
	}

	if n, ok := w.Number(shared); !ok || r.Numbered(n) != sum.X {
		t.Error("a node's number names another node read back")
	}
}

// A tape is an Encoder over a list, for the tests.
type tape struct{ items []any }

func (t *tape) Uint(x uint64)   { t.items = append(t.items, x) }
func (t *tape) Int(x int64)     { t.items = append(t.items, x) }
func (t *tape) String(s string) { t.items = append(t.items, s) }
func (t *tape) Pos(p token.Pos) { t.items = append(t.items, p) }
