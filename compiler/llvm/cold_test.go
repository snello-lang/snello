// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"
)

// coldSrc makes failures: an Err whose argument calls a method on a
// receiver built from a local and a parameter, a panic whose argument
// calls a function, an Err of a variable alone, an Err whose argument
// may leave the statement, and the same calls on the usual path.
const coldSrc = `package main

struct Reason {
	code int
}

func (r Reason) Text() string { return describe(r.code) }

func describe(code int) string { return "code" }

func open(code int) Result<int, string> {
	if code != 0 {
		what := code + 1
		return Err(Reason{code: what + code}.Text())
	}

	return Ok(code)
}

func check(code int) {
	if code < 0 {
		panic(describe(code))
	}
}

func plain(code int) Result<int, int> {
	if code < 0 {
		return Err(code)
	}

	return Ok(code)
}

func leaving(code int) Result<int, string> {
	if code < 0 {
		return Err(describe(open(code)?))
	}

	return Ok(code)
}

func main() {
	_ = describe(1)
	print(open(0), check(1), plain(2), leaving(3))
}
`

// The argument of an Err or a panic that calls a function is a cold
// region: the caller fills a block with the addresses of the variables
// the argument uses and calls the region's function, as plainly as it
// called before; that function reads the room and the need and runs the
// region's body in place, or on the guarded stack through the runtime
// and the moved function; an argument of a variable alone, or one that
// may leave the statement, and a call on the usual path are written as
// they are.
func TestColdRegion(t *testing.T) {
	out := emitSource(t, coldSrc)
	open, check, main := irFunction(t, out, "sn__open"), irFunction(t, out, "sn__check"), irFunction(t, out, "sn_main")
	for name, body := range map[string]string{"open": open, "check": check} {
		if !strings.Contains(body, "call %sn_string @sn_cold$sn__"+name+"$cold1_run(ptr %") || !strings.Contains(body, ") noinline cold") {
			t.Errorf("%s does not call its region's function:\n%s", name, body)
		}

		for _, stray := range []string{"sn_stack_room_read", "sn_cold_call", "sn_body$", "sn_moved$", "_need", "@sn__6Reason_Text(", "@sn__describe("} {
			if strings.Contains(body, stray) {
				t.Errorf("%s holds %q, which is the region's functions' to hold:\n%s", name, stray, body)
			}
		}
	}

	if !strings.Contains(open, "store ptr %s") || strings.Count(open, "getelementptr inbounds { ptr, ptr }") < 2 {
		t.Errorf("open does not fill the block with the addresses of its local and its parameter:\n%s", open)
	}

	if !strings.Contains(main, "call %sn_string @sn__describe(i64 1)") || strings.Contains(main, "sn_cold$") {
		t.Errorf("a call on the usual path is not made as written:\n%s", main)
	}

	for _, name := range []string{"sn__plain", "sn__leaving"} {
		if body := irFunction(t, out, name); strings.Contains(body, "sn_cold$") {
			t.Errorf("%s has a region, though its Err's argument is a variable or may leave:\n%s", name, body)
		}
	}

	run := irFunction(t, out, "sn_cold$sn__open$cold1_run")
	for _, want := range []string{"define internal %sn_string @sn_cold$sn__open$cold1_run(ptr %p) noinline cold", "load volatile i32, ptr @sn_cold$sn__open$cold1_need", "call i64 @sn_stack_room_read()", "icmp uge i64", "call %sn_string @sn_body$sn__open$cold1(ptr %p) noinline cold", "call ptr @sn_cold_call(ptr @sn_moved$sn__open$cold1, ptr %", "ret %sn_string"} {
		if !strings.Contains(run, want) {
			t.Errorf("the region's function lacks %q:\n%s", want, run)
		}
	}

	body := irFunction(t, out, "sn_body$sn__open$cold1")
	for _, want := range []string{"define internal %sn_string @sn_body$sn__open$cold1(ptr %env) noinline cold", "load ptr, ptr %", "call %sn_string @sn__6Reason_Text("} {
		if !strings.Contains(body, want) {
			t.Errorf("the region's body lacks %q:\n%s", want, body)
		}
	}

	moved := irFunction(t, out, "sn_moved$sn__open$cold1")
	for _, want := range []string{"define internal ptr @sn_moved$sn__open$cold1(ptr %p) noinline cold", "call %sn_string @sn_body$sn__open$cold1(ptr %", "ret ptr null"} {
		if !strings.Contains(moved, want) {
			t.Errorf("the region's moved function lacks %q:\n%s", want, moved)
		}
	}

	if !strings.Contains(out, "@sn_cold$sn__open$cold1_need = internal externally_initialized global i32 -1") || !strings.Contains(out, "@llvm.compiler.used = appending global [2 x ptr] [ptr @sn_cold$sn__open$cold1_need, ptr @sn_cold$sn__check$cold1_need]") {
		t.Error("a region's need is not a variable the analysis finds by name")
	}
}
