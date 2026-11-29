// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"bytes"
	"strings"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/types"
)

// Header writes the header the compiler gives a package that binds C:
// the runtime's header, and the prototype of every bound function under
// its derived symbol, from the Snello signature. The package's C
// includes it, so the C compiler checks each definition against its
// declaration.
func Header(b lower.Binding) []byte {
	var out bytes.Buffer
	put(&out, "// Written by the Snello compiler for package ", b.Path, ": the C side defines these under these names. Do not edit.\n\n#include \"snello.h\"\n\n")
	for _, fn := range b.Funcs {
		sig := fn.Type().(*types.Signature)
		put(&out, resultType(sig), " ", lower.FuncName(fn), "(", params(sig.Params()), ");\n")
	}

	return out.Bytes()
}

// params writes the parameters of a prototype, each its type and the
// name the Snello signature gives it, which the package's C reads its
// declaration by.
func params(params []*types.Var) string {
	if len(params) == 0 {
		return "void"
	}

	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = cType(p.Type())
		if p.Name() != "" {
			parts[i] += " " + lower.Ident(p.Name())
		}
	}

	return strings.Join(parts, ", ")
}

// resultType writes the C type a function returns, void for none.
func resultType(sig *types.Signature) string {
	if sig.Results() == types.Unit {
		return "void"
	}

	return cType(sig.Results())
}

// cType writes the C type of a type that crosses to C, as the checker's
// binding rule lets one: a number or a bool by value; a view of a
// string, sn_string; a view of bytes, sn_slice_u8, or a buffer to
// fill, a pointer to one; and an out-parameter of a number or a bool, a
// pointer to it. The runtime's header defines each. The checker refuses
// a binding with any other type, so none reaches here.
func cType(t types.Type) string {
	if r, ok := t.(*types.Ref); ok {
		pointer := ""
		if r.Mut() {
			pointer = " *"
		}

		if b, ok := r.Elem().(*types.Basic); ok && b.Kind() != types.String {
			return lower.BasicName(b) + pointer
		}

		if _, ok := r.Elem().(*types.Slice); ok {
			return "sn_slice_u8" + pointer
		}

		return "sn_string"
	}

	return lower.BasicName(t.(*types.Basic))
}

// put writes the parts of one piece of generated C, each on its own.
func put(b interface{ WriteString(string) (int, error) }, parts ...string) {
	for _, p := range parts {
		b.WriteString(p)
	}
}
