// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"strings"
	"testing"
)

// tlvRange is the descriptor section of the arm64 fixtures.
var tlvRange = [2]uint64{0x10000c1b8, 0x10000c200}

// decodeArm64 reads one macOS listing of functions.
func decodeArm64(t *testing.T, listing string) *Image {
	t.Helper()
	img := &Image{arch: arm64, os: darwin, functions: map[string]*function{}}
	img.read([]byte(listing), tlvRange)
	return img
}

func kinds(f *function) string {
	var out []string
	for _, c := range f.calls {
		switch c.kind {
		case direct:
			out = append(out, c.target)
		case library:
			out = append(out, "lib:"+c.target)
		case pointer:
			out = append(out, "*")
		case threadLocal:
			out = append(out, "tlv")
		}
	}

	return strings.Join(out, " ")
}

func TestArm64Frame(t *testing.T) {
	img := decodeArm64(t, `_run:
0000000100000010	stp	x29, x30, [sp, #-0x10]!
0000000100000014	sub	sp, sp, #0x1, lsl #12
0000000100000018	sub	sp, sp, #0x30
000000010000001c	str	x19, [sp, #-16]!
0000000100000020	stp	x20, x21, [sp, #0x20]
0000000100000024	add	sp, sp, #0x30
0000000100000028	mov	sp, x29
000000010000002c	ldp	x29, x30, [sp], #0x10
0000000100000030	ret
`)
	if f := img.functions["_run"]; f.frame != 0x10+0x1000+0x30+16 || f.unknown != "" || f.setsSP {
		t.Fatalf("got %+v", f)
	}
}

// TestArm64Realign reads the frame of a function that realigns its stack
// pointer for an aligned local, as the compiler writes one: a copy of
// the pointer less the frame, masked down to the alignment and set back,
// which uses the frame and less than the alignment more.
func TestArm64Realign(t *testing.T) {
	img := decodeArm64(t, `_run:
0000000100000010	stp	x29, x30, [sp, #-0x10]!
0000000100000014	mov	x29, sp
0000000100000018	sub	x9, sp, #0x90
000000010000001c	and	sp, x9, #0xffffffffffffff80
0000000100000020	str	x19, [sp, #0x20]
0000000100000024	mov	sp, x29
0000000100000028	ldp	x29, x30, [sp], #0x10
000000010000002c	ret
`)
	if f := img.functions["_run"]; f.frame != 0x10+0x90+0x7f || f.unknown != "" || f.setsSP {
		t.Fatalf("got %+v", f)
	}
}

// TestArm64RealignShifted reads a realigned frame above 4095 bytes,
// whose copy of the stack pointer takes a shifted immediate.
func TestArm64RealignShifted(t *testing.T) {
	img := decodeArm64(t, `_run:
0000000100000010	stp	x29, x30, [sp, #-0x10]!
0000000100000014	mov	x29, sp
0000000100000018	sub	x9, sp, #0x1, lsl #12
000000010000001c	and	sp, x9, #0xffffffffffffffc0
0000000100000020	mov	sp, x29
0000000100000024	ldp	x29, x30, [sp], #0x10
0000000100000028	ret
`)
	if f := img.functions["_run"]; f.frame != 0x10+0x1000+0x3f || f.unknown != "" || f.setsSP {
		t.Fatalf("got %+v", f)
	}
}

// TestArm64RealignUnknown reads a realignment from a register the
// analysis did not see set from the stack pointer, and one whose copy
// was written over before the mask: each a frame it cannot know.
func TestArm64RealignUnknown(t *testing.T) {
	for _, src := range []string{`_run:
0000000100000010	stp	x29, x30, [sp, #-0x10]!
0000000100000014	and	sp, x9, #0xffffffffffffffc0
0000000100000018	ldp	x29, x30, [sp], #0x10
000000010000001c	ret
`, `_run:
0000000100000010	stp	x29, x30, [sp, #-0x10]!
0000000100000014	sub	x9, sp, #0x90
0000000100000018	mov	x9, x19
000000010000001c	and	sp, x9, #0xffffffffffffffc0
0000000100000020	ldp	x29, x30, [sp], #0x10
0000000100000024	ret
`} {
		img := decodeArm64(t, src)
		if f := img.functions["_run"]; f.unknown == "" {
			t.Errorf("a realignment from a value counted as known: %+v", f)
		}
	}
}

func TestArm64Calls(t *testing.T) {
	img := decodeArm64(t, `_run:
0000000100000010	bl	_leaf
0000000100000014	bl	0x100000100 ; symbol stub for: _malloc
0000000100000018	cbz	x0, 0x100000024
000000010000001c	blr	x8
0000000100000020	b	_tail
0000000100000024	b	0x100000100 ; symbol stub for: _free
_leaf:
0000000100000030	ret
_tail:
0000000100000040	b	0x100000030
`)
	if got := kinds(img.functions["_run"]); got != "_leaf lib:_malloc * _tail lib:_free" {
		t.Fatalf("_run calls %q", got)
	}

	if got := kinds(img.functions["_tail"]); got != "_leaf" {
		t.Fatalf("a branch to another function's first address is a tail call: %q", got)
	}
}

// TestArm64WholeLoop decodes a function that is one branch to its own
// entry, a task computing without end: a loop, with a frame of 0, not a
// recursion.
func TestArm64WholeLoop(t *testing.T) {
	img := decodeArm64(t, `_spin:
0000000100000010	b	_spin
`)
	if f := img.functions["_spin"]; f.frame != 0 || f.unknown != "" || kinds(f) != "" {
		t.Fatalf("got %+v", f)
	}
}

// TestArm64NeverReturns ends a path at a call of a function with no
// return, no jump out of its code and an end of its own, and goes on
// past a call of one that returns, jumps through a register or to
// another function, or ends in a call: the room made before the call
// is on a cycle only where the call may come back.
func TestArm64NeverReturns(t *testing.T) {
	for end, want := range map[string]string{
		"b	400704 <stop+0x4>": "",
		"ret":                 "a stack decrement in a loop in run",
		"br	x16":              "a stack decrement in a loop in run",
		"b	400800 <other>":    "a stack decrement in a loop in run",
		"bl	400700 <stop>":    "a stack decrement in a loop in run",
	} {
		img := &Image{arch: arm64, os: linux, functions: map[string]*function{}}
		img.read([]byte(`0000000000400600 <run>:
  400600:	stp	x29, x30, [sp, #-48]!
  400604:	cbz	x0, 400618 <run+0x18>
  400608:	sub	sp, sp, #32
  40060c:	bl	400700 <stop>
  400610:	nop
  400614:	b	400604 <run+0x4>
  400618:	ret

0000000000400700 <stop>:
  400700:	nop
  400704:	`+end+`
`), [2]uint64{})
		if f := img.functions["run"]; f.unknown != want {
			t.Errorf("stop ends in %q: got %q, want %q", end, f.unknown, want)
		}
	}
}

// TestArm64RunsOn has a function whose branch goes to the padding after
// its end, and on into the function that follows, which returns: it has
// a way back to its caller, so the room made before a call of it is on
// a cycle.
func TestArm64RunsOn(t *testing.T) {
	img := &Image{arch: arm64, os: linux, functions: map[string]*function{}}
	img.read([]byte(`0000000000400600 <run>:
  400600:	stp	x29, x30, [sp, #-48]!
  400604:	cbz	x0, 400618 <run+0x18>
  400608:	sub	sp, sp, #32
  40060c:	bl	400700 <stop>
  400610:	nop
  400614:	b	400604 <run+0x4>
  400618:	ret

0000000000400700 <stop>:
  400700:	cbz	x0, 400708 <stop+0x8>
  400704:	b	400700 <stop>
  400708:	nop

000000000040070c <tail>:
  40070c:	ret
`), [2]uint64{})
	if f := img.functions["run"]; f.unknown != "a stack decrement in a loop in run" {
		t.Fatalf("got %q: stop runs on into tail, which returns", f.unknown)
	}
}

func TestArm64Linux(t *testing.T) {
	img := &Image{arch: arm64, os: linux, functions: map[string]*function{}}
	img.read([]byte(`0000000000400600 <run>:
  400600:	stp	x29, x30, [sp, #-48]!
  400604:	bl	400480 <malloc@plt>
  400608:	cbz	x0, 400614 <run+0x14>
  40060c:	bl	400700 <leaf>
  400610:	b	400700 <leaf>
  400614:	tbnz	w0, #3, 400600 <run>
  400618:	ret

0000000000400700 <leaf>:
  400700:	ret
`), [2]uint64{})
	f := img.functions["run"]
	if f.frame != 48 || kinds(f) != "lib:malloc leaf leaf" || f.unknown != "a stack decrement in a loop in run" {
		t.Fatalf("got frame %d, calls %q, %q: a branch back to the entry runs the prologue again, a loop with a decrement", f.frame, kinds(f), f.unknown)
	}
}

func TestArm64Unknown(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
		setsSP           bool
	}{
		{"dynamic frame", "0000000100000010\tsub\tsp, sp, x8\n", "depends on a value", false},
		{"tail call", "0000000100000010\tbr\tx8\n", "", false}, // a call through a pointer that ends the function, counted as a call
		{"sets sp", "0000000100000010\tmov\tsp, x1\n", "", true},
		{"probe loop", "000000010000000c\tnop\n0000000100000010\tsub\tsp, sp, #0x1, lsl #12\n0000000100000014\tstr\txzr, [sp]\n0000000100000018\tcmp\tsp, x9\n000000010000001c\tb.ne\t0x100000010\n", "in a loop", false},
		{"nowhere", "0000000100000010\tb\t0x100009000\n", "start of no function", false},
	} {
		f := decodeArm64(t, "_run:\n"+c.body).functions["_run"]
		if c.setsSP != f.setsSP || (c.want != "" && !strings.Contains(f.unknown, c.want)) {
			t.Errorf("%s: got %+v", c.name, f)
		}
	}
}

// TestArm64ThreadLocal tells macOS's accesses of thread-local
// variables, a call through the descriptor's first word, from other
// calls through a register: a descriptor's address known in the block,
// one held on every path into a later block, and one held on a path
// but not another, which is a call through a pointer.
func TestArm64ThreadLocal(t *testing.T) {
	img := decodeArm64(t, `_inblock:
0000000100000010	adrp	x0, 11 ; 0x10000c000
0000000100000014	add	x0, x0, #0x1d0
0000000100000018	ldr	x8, [x0]
000000010000001c	blr	x8
0000000100000020	ret
_held:
0000000100000030	adrp	x21, 11 ; 0x10000c000
0000000100000034	add	x21, x21, #0x1b8
0000000100000038	cbz	x1, 0x100000048
000000010000003c	ldr	x8, [x21]
0000000100000040	mov	x0, x21
0000000100000044	blr	x8
0000000100000048	ldr	x8, [x21]
000000010000004c	blr	x8
0000000100000050	ret
_onepath:
0000000100000060	cbz	x1, 0x10000006c
0000000100000064	adrp	x21, 11 ; 0x10000c000
0000000100000068	add	x21, x21, #0x1b8
000000010000006c	ldr	x8, [x21]
0000000100000070	blr	x8
0000000100000074	ret
_reused:
0000000100000080	adrp	x21, 11 ; 0x10000c000
0000000100000084	add	x21, x21, #0x1b8
0000000100000088	cbz	x1, 0x100000094
000000010000008c	mov	w21, #-0x1
0000000100000090	b	0x100000098
0000000100000094	nop
0000000100000098	ldr	x8, [x21]
000000010000009c	blr	x8
00000001000000a0	ret
_outside:
00000001000000b0	adrp	x0, 3 ; 0x100004000
00000001000000b4	add	x0, x0, #0x9c0
00000001000000b8	ldr	x8, [x0]
00000001000000bc	blr	x8
00000001000000c0	ret
`)
	for name, want := range map[string]string{
		"_inblock": "tlv",
		"_held":    "tlv tlv",
		"_onepath": "*",
		"_reused":  "*",
		"_outside": "*",
	} {
		if got := kinds(img.functions[name]); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestArm64Written(t *testing.T) {
	for _, c := range []struct {
		in   inst
		want []int
	}{
		{inst{op: "mov", args: "x21, x0"}, []int{21}},
		{inst{op: "str", args: "x21, [sp, #8]"}, nil},
		{inst{op: "ldp", args: "x22, x21, [sp, #0x40]"}, []int{22, 21}},
		{inst{op: "ldr", args: "x0, [x1], #8"}, []int{0, 1}},
		{inst{op: "stxr", args: "w9, x8, [x0]"}, []int{9}},
		{inst{op: "cmp", args: "x8, x21"}, nil},
	} {
		got := arm64Written(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%v: got %v, want %v", c.in, got, c.want)
			continue
		}

		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%v: got %v, want %v", c.in, got, c.want)
			}
		}
	}
}

func TestArm64Immediate(t *testing.T) {
	for s, want := range map[string]int64{"#0x40": 0x40, "#64": 64, "#0x1, lsl #12": 0x1000} {
		if got, ok := arm64Immediate(s); !ok || got != want {
			t.Errorf("%s: got %d, %v", s, got, ok)
		}
	}

	if _, ok := arm64Immediate("x8"); ok {
		t.Error("a register read as an immediate")
	}
}

// TestArm64Windows reads what a Windows arm64 binary adds, as LLVM's
// objdump prints it: a frame larger than a page, its size in sixteens
// in x15 for the stack probe's call and taken from the stack pointer
// after it; a call through a slot of the table of imports, its page
// read from adrp's operands and the slot loaded at an offset of it, and
// a thunk's jump through one; and what it cannot count: a register
// written between its load from a slot and the call through it, which
// is a call through a pointer, a size built of two instructions, and a
// branch to the probe's call.
func TestArm64Windows(t *testing.T) {
	img := &Image{arch: arm64, os: windows, functions: map[string]*function{}, slots: map[uint64]string{0x140068220: "CreateWaitableTimerExW", 0x140002060: "GetCurrentProcessId"}}
	img.read([]byte(`0000000140001000 <probed>:
140001000:     	stp	x29, x30, [sp, #-0x10]!
140001004:     	mov	x15, #0x4e2             // =1250
140001008:     	bl	0x1400010c0 <__chkstk>
14000100c:     	sub	sp, sp, x15, lsl #4
140001010:     	adrp	x8, 0x140068000 <__imp_CreateWaitableTimerExW>
140001014:     	ldr	x8, [x8, #0x220]
140001018:     	blr	x8
14000101c:     	ret

0000000140001020 <clobbered>:
140001020:     	adrp	x8, 0x140068000 <__imp_CreateWaitableTimerExW>
140001024:     	ldr	x8, [x8, #0x220]
140001028:     	mov	x8, x1
14000102c:     	blr	x8
140001030:     	ret

0000000140001040 <built>:
140001040:     	mov	x15, #0x4e2             // =1250
140001044:     	movk	x15, #0x1, lsl #16
140001048:     	bl	0x1400010c0 <__chkstk>
14000104c:     	sub	sp, sp, x15, lsl #4
140001050:     	ret

0000000140001060 <merged>:
140001060:     	cbz	x0, 0x14000106c <merged+0xc>
140001064:     	mov	x15, #0x9c4             // =2500
140001068:     	b	0x140001070 <merged+0x10>
14000106c:     	mov	x15, #0x4e2             // =1250
140001070:     	bl	0x1400010c0 <__chkstk>
140001074:     	sub	sp, sp, x15, lsl #4
140001078:     	ret

00000001400010c0 <__chkstk>:
1400010c0:     	ret

00000001400010c4 <GetCurrentProcessId>:
1400010c4:     	adrp	x16, 0x140002000
1400010c8:     	ldr	x16, [x16, #0x60]
1400010cc:     	br	x16
`), [2]uint64{})
	if f := img.functions["probed"]; f.frame != 16+0x4e2*16 || f.unknown != "" || kinds(f) != "__chkstk lib:CreateWaitableTimerExW" {
		t.Errorf("probed: %+v, calls %q", f, kinds(f))
	}

	if f := img.functions["clobbered"]; kinds(f) != "*" {
		t.Errorf("clobbered: calls %q, want a call through a pointer", kinds(f))
	}

	if f := img.functions["built"]; !strings.Contains(f.unknown, "depends on a value") {
		t.Errorf("built: %+v, want unknown for a size of two instructions", f)
	}

	if f := img.functions["merged"]; !strings.Contains(f.unknown, "stack probe") {
		t.Errorf("merged: %+v, want unknown for the branch to the probe", f)
	}

	if f := img.functions["GetCurrentProcessId"]; kinds(f) != "lib:GetCurrentProcessId" || f.unknown != "" {
		t.Errorf("the thunk: %+v, calls %q", f, kinds(f))
	}
}
