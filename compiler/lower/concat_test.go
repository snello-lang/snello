// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package lower

import (
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/types"
)

// TestAddends flattens each chain of string additions to its operands
// in the order written, parentheses looked through, and gives nil for
// an addition of numbers.
func TestAddends(t *testing.T) {
	f, info := checkSource(t, `package main
func main() {
	a := "a"
	b := "b"
	_ = a + (b + "c") + a
	_ = (a + b)
	_ = 1 + (2 + 3)
}`)
	typeOf := func(x ast.Expr) types.Type { return info.Types[x] }
	var chains [][]string
	numbers := 0
	ast.Inspect(f, func(n ast.Node) bool {
		x, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}

		parts := Addends(x, typeOf)
		if parts == nil {
			numbers++
			return false
		}

		var names []string
		for _, p := range parts {
			switch p := p.(type) {
			case *ast.Ident:
				names = append(names, p.Name)
			case *ast.BasicLit:
				names = append(names, p.Value)
			default:
				t.Errorf("addend %T, want a name or a literal", p)
			}
		}

		chains = append(chains, names)
		return false // the chain's inner additions are its own
	})

	want := [][]string{{"a", "b", `"c"`, "a"}, {"a", "b"}}
	if !slices.EqualFunc(chains, want, slices.Equal[[]string]) {
		t.Errorf("chains %q, want %q", chains, want)
	}

	if numbers != 1 {
		t.Errorf("%d additions gave nil, want one, the addition of numbers", numbers)
	}
}
