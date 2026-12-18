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
// the other. Between them the stub packs the arguments and makes the
// call through sn_foreign_call, which runs it on the scheduler's stack
// from a task's small stack: the package's C, and every library it
// calls, is code the analysis of a task's stack does not read, and no
// small stack runs it.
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
		name := lower.AnnouncedName(fn)
		put(&out, "\nstruct ", name, "_call {\n")
		for i, p := range sig.Params() {
			put(&out, "    ", cType(p.Type()), " ", names[i], ";\n")
		}

		if result != "void" {
			put(&out, "    ", result, " result;\n")
		} else if len(names) == 0 {
			put(&out, "    char unused;\n")
		}

		fields := make([]string, len(names))
		for i, n := range names {
			fields[i] = "call->" + n
		}

		call := lower.FuncName(fn) + "(" + strings.Join(fields, ", ") + ")"
		put(&out, "};\n\nstatic void *", name, "_run(void *arg) {\n    struct ", name, "_call *call = arg;\n")
		if result == "void" {
			put(&out, "    ", call, ";\n")
		} else {
			put(&out, "    call->result = ", call, ";\n")
		}

		put(&out, "    return 0;\n}\n")
		put(&out, "\n__attribute__((noinline)) ", result, " ", name, "(", list, ") {\n    struct ", name, "_call call;\n")
		for _, n := range names {
			put(&out, "    call.", n, " = ", n, ";\n")
		}

		put(&out, "    sn_block_begin();\n    sn_foreign_call(", name, "_run, &call);\n    sn_block_end();\n")
		if result != "void" {
			put(&out, "    return call.result;\n")
		}

		put(&out, "}\n")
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
