// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"strings"
	"testing"
)

// decodeAmd64 reads one listing of objdump's on x86-64.
func decodeAmd64(t *testing.T, listing string) *Image {
	t.Helper()
	img := &Image{arch: amd64, os: linux, functions: map[string]*function{}}
	img.read([]byte(listing), [2]uint64{})
	return img
}

func TestAmd64Frame(t *testing.T) {
	img := decodeAmd64(t, `0000000000401126 <run>:
  401126:	push   %rbp
  401127:	mov    %rsp,%rbp
  40112a:	push   %rbx
  40112b:	sub    $0x28,%rsp
  40112f:	and    $0xfffffffffffffff0,%rsp
  401133:	lea    -0x18(%rsp),%rsp
  401138:	add    $0x28,%rsp
  40113c:	lea    -0x8(%rbp),%rsp
  401140:	pop    %rbx
  401141:	mov    %rbp,%rsp
  401144:	leave
  401145:	ret
`)
	if f := img.functions["run"]; f.frame != 8+8+0x28+15+0x18 || f.unknown != "" || f.setsSP {
		t.Fatalf("got %+v", f)
	}
}

// TestAmd64LLVM reads the frame of TestAmd64Frame and calls as LLVM's
// objdump, a Mac's, prints them: a size suffix on every operation, a
// space after each comma, a signed mask and 0x before an address, to
// the same reading GNU objdump's text gives.
func TestAmd64LLVM(t *testing.T) {
	img := decodeAmd64(t, `0000000000401126 <run>:
  401126:      	pushq	%rbp
  401127:      	movq	%rsp, %rbp
  40112a:      	pushq	%rbx
  40112b:      	subq	$0x28, %rsp
  40112f:      	andq	$-0x10, %rsp
  401133:      	leaq	-0x18(%rsp), %rsp
  401138:      	callq	0x401030 <malloc@plt>
  40113d:      	callq	0x401200 <leaf>
  401142:      	callq	*%rax
  401144:      	addq	$0x28, %rsp
  401148:      	leaq	-0x8(%rbp), %rsp
  40114c:      	popq	%rbx
  40114d:      	movq	%rbp, %rsp
  401150:      	leave
  401151:      	retq

0000000000401200 <leaf>:
  401200:      	retq
`)
	f := img.functions["run"]
	if f.frame != 8+8+0x28+15+0x18 || f.unknown != "" || f.setsSP {
		t.Fatalf("got %+v", f)
	}

	if got := kinds(f); got != "lib:malloc leaf *" {
		t.Fatalf("calls %q", got)
	}
}

// TestAmd64Otool reads otool's x86-64 listing: a call of a library's
// function through its stub, whose note follows "##", and the call that
// reaches a thread-local variable through the descriptor lea loads,
// which is the system's accessor, not a call through a pointer.
func TestAmd64Otool(t *testing.T) {
	img := &Image{arch: amd64, os: darwin, functions: map[string]*function{}, tlvNames: map[string]bool{"_current": true}}
	img.read([]byte(`_run:
0000000100005550	pushq	%rax
0000000100005551	leaq	_current(%rip), %rdi
0000000100005558	callq	*(%rdi)
000000010000555a	leaq	_other(%rip), %rdi
0000000100005561	callq	*(%rdi)
0000000100005563	callq	0x10000b92c                     ## symbol stub for: _abort
0000000100005568	popq	%rcx
0000000100005569	retq
`), [2]uint64{})
	if got := kinds(img.functions["_run"]); got != "tlv * lib:_abort" {
		t.Fatalf("got %q", got)
	}
}

func TestAmd64Calls(t *testing.T) {
	img := decodeAmd64(t, `0000000000401126 <run>:
  401126:	callq  401030 <malloc@plt>
  40112b:	call   401200 <leaf>
  401130:	call   *%rax
  401132:	call   *0x2eb0(%rip)        # 403ff0 <free@GLIBC_2.2.5>
  401138:	je     401140 <run+0x1a>
  40113a:	jmp    401200 <leaf>
  401140:	jmpq   *0x2eb2(%rip)        # 403ff8 <malloc@GLIBC_2.2.5>

0000000000401200 <leaf>:
  401200:	ret
`)
	if got := kinds(img.functions["run"]); got != "lib:malloc leaf * lib:free leaf lib:malloc" {
		t.Fatalf("got %q", got)
	}
}

// TestAmd64RelaxedCall counts a call the linker rewrote from one
// through the table of imports into a direct one, which keeps its
// length by a prefix: the function called is on the caller's path.
func TestAmd64RelaxedCall(t *testing.T) {
	img := decodeAmd64(t, `0000000000401000 <run>:
  401000:	push   %rbx
  401001:	addr32 call 402000 <deep>
  401007:	pop    %rbx
  401008:	ret

0000000000402000 <deep>:
  402000:	sub    $0x1000,%rsp
  402007:	add    $0x1000,%rsp
  40200e:	ret
`)
	if got := kinds(img.functions["run"]); got != "deep" {
		t.Fatalf("got calls %q, want deep", got)
	}

	if b := img.Bound("run", "run", 0, Options{}); !b.Known() || b.Bytes < 8+0x1000 {
		t.Fatalf("got %+v, want deep's frame under run's", b)
	}
}

func TestAmd64Unknown(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
		setsSP           bool
	}{
		{"dynamic frame", "  401126:\tsub    %rax,%rsp\n", "depends on a value", false},
		{"tail call", "  401126:\tnotrack jmp *%rax\n", "", false}, // a call through a pointer that ends the function, counted as a call
		{"sets sp", "  401126:\tmov    %rdi,%rsp\n", "", true},
		{"probe loop", "  401120:\tnop\n  401126:\tsub    $0x1000,%rsp\n  40112d:\torq    $0x0,(%rsp)\n  401132:\tcmp    %r11,%rsp\n  401135:\tjne    401126 <run+0x6>\n", "in a loop", false},
	} {
		img := decodeAmd64(t, "0000000000401120 <run>:\n"+c.body)
		f := img.functions["run"]
		if c.setsSP != f.setsSP || (c.want != "" && !strings.Contains(f.unknown, c.want)) {
			t.Errorf("%s: got %+v", c.name, f)
		}
	}
}

func TestAmd64Plain(t *testing.T) {
	for _, c := range []struct{ in, op, args string }{
		{"notrack jmp *%rax", "jmp", "*%rax"},
		{"bnd jmp 401000 <x>", "jmp", "401000 <x>"},
		{"addr32 call 401000 <x>", "call", "401000 <x>"},
		{"addr32 \tcallq\t0x401000 <x>", "call", "0x401000 <x>"},
		{"callq 401000 <x>", "call", "401000 <x>"},
		{"pushq %rbp", "push", "%rbp"},
		{"subq $0x38, %rsp", "sub", "$0x38,%rsp"},
		{"rex.W jmp *%rax", "jmp", "*%rax"},
		{"rex64 jmpq *%rax", "jmp", "*%rax"},
		{"rep \tstosq\t%rax, %es:(%rdi)", "stosq", "%rax,%es:(%rdi)"},
		{"lock ", "lock", ""},
	} {
		parts := strings.SplitN(c.in, " ", 2)
		got := amd64Plain(inst{op: parts[0], args: parts[1]})
		if got.op != c.op || got.args != c.args {
			t.Errorf("%q: got %q %q", c.in, got.op, got.args)
		}
	}
}

// TestAmd64Windows reads what a Windows x86-64 binary adds, as LLVM's
// objdump prints it: a frame larger than a page, its size in eax for the
// stack probe's call and taken from the stack pointer after it; a call
// through a slot of the table of imports, and a thunk's jump through
// one; and the frames it cannot count: a size two paths put in eax
// before they meet at the probe's call, and a size not put in eax just
// before the call.
func TestAmd64Windows(t *testing.T) {
	img := &Image{arch: amd64, os: windows, functions: map[string]*function{}}
	img.read([]byte(`0000000140001000 <probed>:
140001000:     	movl	$0x4e40, %eax           # imm = 0x4E40
140001005:     	callq	0x140001060 <__chkstk>
14000100a:     	subq	%rax, %rsp
14000100d:     	callq	*0x666a3(%rip)          # 0x1400679a0 <__imp_GetProcAddress>
140001013:     	addq	$0x4e40, %rsp
14000101a:     	retq

0000000140001020 <merged>:
140001020:     	testl	%ecx, %ecx
140001022:     	je	0x14000102b <merged+0xb>
140001024:     	movl	$0x9c40, %eax
140001029:     	jmp	0x140001030 <merged+0x10>
14000102b:     	movl	$0x4e20, %eax
140001030:     	callq	0x140001060 <__chkstk>
140001035:     	subq	%rax, %rsp
140001038:     	retq

0000000140001040 <apart>:
140001040:     	movl	$0x4e20, %eax
140001045:     	nop
140001046:     	callq	0x140001060 <__chkstk>
14000104b:     	subq	%rax, %rsp
14000104e:     	retq

0000000140001060 <__chkstk>:
140001060:     	retq

0000000140001070 <GetCurrentProcessId>:
140001070:     	jmpq	*0xf2a(%rip)            # 0x140002060 <__imp_GetCurrentProcessId>
`), [2]uint64{})
	if f := img.functions["probed"]; f.frame != 0x4e40 || f.unknown != "" || kinds(f) != "__chkstk lib:GetProcAddress" {
		t.Errorf("probed: %+v, calls %q", f, kinds(f))
	}

	if f := img.functions["merged"]; !strings.Contains(f.unknown, "stack probe") {
		t.Errorf("merged: %+v, want unknown for the branch to the probe", f)
	}

	if f := img.functions["apart"]; !strings.Contains(f.unknown, "depends on a value") {
		t.Errorf("apart: %+v, want unknown for a size not put just before the probe", f)
	}

	if f := img.functions["GetCurrentProcessId"]; kinds(f) != "lib:GetCurrentProcessId" || f.unknown != "" {
		t.Errorf("the thunk: %+v, calls %q", f, kinds(f))
	}
}
