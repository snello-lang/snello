// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"bytes"
	"strconv"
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

// Announcers writes the stubs through which the program calls each
// function the package binds, lower.AnnouncedName's, in C beside the
// header, so that the C compiler passes their arguments as the bound
// function takes them: each announces the call to the scheduler,
// sn_block_begin and sn_block_end around it, since a C function may wait
// in the system for as long as it likes, and is written into no caller,
// so that the two are never further apart than the stub. The package's
// C is compiled apart from the program and outside the code a
// preemption lands in, so the task stays on its thread from the one to
// the other.
func Announcers(b lower.Binding) []byte {
	var out bytes.Buffer
	put(&out, "// Written by the Snello compiler for package ", b.Path, ": each function the package binds, called through a stub that announces the call. Do not edit.\n\n#include \"", b.Header, "\"\n")
	for _, fn := range b.Funcs {
		sig := fn.Type().(*types.Signature)
		names := make([]string, len(sig.Params()))
		parts := make([]string, len(sig.Params()))
		for i, p := range sig.Params() {
			names[i] = "a" + strconv.Itoa(i)
			parts[i] = cType(p.Type()) + " " + names[i]
		}

		list := "void"
		if len(parts) > 0 {
			list = strings.Join(parts, ", ")
		}

		result := resultType(sig)
		put(&out, "\n__attribute__((noinline)) ", result, " ", lower.AnnouncedName(fn), "(", list, ") {\n    sn_block_begin();\n")
		call := lower.FuncName(fn) + "(" + strings.Join(names, ", ") + ")"
		if result == "void" {
			put(&out, "    ", call, ";\n    sn_block_end();\n}\n")
			continue
		}

		put(&out, "    ", result, " result = ", call, ";\n    sn_block_end();\n    return result;\n}\n")
	}

	return out.Bytes()
}

// AnnouncersFile names the file Announcers is written to, beside the
// header, whose name no file a package brings has.
func AnnouncersFile(b lower.Binding) string {
	return strings.TrimSuffix(b.Header, ".h") + ".announced.c"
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
