// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/types"
)

// verb writes %+v as a call of the chain function of the argument's
// type: the struct with a written Source, the type over int, and the
// trait value.
func TestVerbPlus(t *testing.T) {
	body := irFunction(t, emitError(t), "sn_main")
	for _, want := range []string{"call %sn_string @sn_chain_Wrapped(ptr", "call %sn_string @sn_chain_Code(ptr", "call %sn_string @sn_chain_Error(ptr"} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks the call %s for its %%+v:\n%s", want, body)
		}
	}
}

// bitCalls calls a function of math/bits of each kind and keeps one as
// a value.
const bitCalls = `package main
import (
	"fmt"
	"math"
	"math/bits"
)
func main() {
	var a u8 = 1
	var c u32 = 1
	var d u64 = 1
	f := bits.OnesCount64
	g := math.Float64bits
	fmt.Println(bits.LeadingZeros8(a), bits.TrailingZeros64(d), bits.OnesCount64(d), bits.Len8(a), bits.RotateLeft8(a, -1), bits.Reverse64(d), f(d))
	fmt.Println(bits.ReverseBytes32(c), math.Float64bits(1.5), math.Float32frombits(c), g(2.5))
	sum, carry := bits.Add64(d, d, 0)
	hi, lo := bits.Mul64(d, d)
	diff, borrow := bits.Sub64(d, d, 0)
	add := bits.Add64
	fmt.Println(sum, carry, hi, lo, diff, borrow, add(d, d, 1))
}
`

// A call of a function of math/bits is LLVM's intrinsic on the width,
// zero no poison for the two that count zeros, and never a call of the
// library's; a value of one is the library's function.
func TestBitOps(t *testing.T) {
	body := irFunction(t, emitSource(t, bitCalls), "sn_main")
	for _, want := range []string{
		"call i8 @llvm.ctlz.i8(i8 %", ", i1 false)", "call i64 @llvm.cttz.i64(", "call i64 @llvm.ctpop.i64(",
		"call i8 @llvm.fshl.i8(", "call i64 @llvm.bitreverse.i64(", "sub i64 8, ",
		"call i32 @llvm.bswap.i32(", "bitcast double ", " to i64", "bitcast i32 ", " to float",
		"call { i64, i1 } @llvm.uadd.with.overflow.i64(", "call { i64, i1 } @llvm.usub.with.overflow.i64(", "mul i128 ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks %s:\n%s", want, body)
		}
	}

	if strings.Contains(body, "call i64 @sn_math__bits_") || strings.Contains(body, "call i8 @sn_math__bits_") || strings.Contains(body, "call i64 @sn_math_Float") {
		t.Errorf("main calls the library's function where the intrinsic belongs:\n%s", body)
	}

	if !strings.Contains(body, "sn_math__bits_OnesCount64") {
		t.Errorf("main lacks the library's function for the value of OnesCount64:\n%s", body)
	}
}

// floatCalls calls math's square root and its three roundings, and
// takes one of them as a value.
const floatCalls = `package main
import (
	"fmt"
	"math"
	"os"
)
func apply(f func(f64) f64, x f64) f64 { return f(x) }
func main() {
	x := f64(len(os.Args)) + 0.5
	fmt.Println(math.Sqrt(x), math.Floor(x), math.Ceil(x), math.Trunc(x), apply(math.Floor, x))
}
`

// A call of math's square root or of one of its roundings is LLVM's
// intrinsic for the operation, never a call of the library's function;
// a value of one is the library's function.
func TestFloatInstructions(t *testing.T) {
	body := irFunction(t, emitSource(t, floatCalls), "sn_main")
	for _, want := range []string{"call double @llvm.sqrt.f64(", "call double @llvm.floor.f64(", "call double @llvm.ceil.f64(", "call double @llvm.trunc.f64("} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks %s:\n%s", want, body)
		}
	}

	for _, call := range []string{"call double @sn_math_Sqrt(", "call double @sn_math_Floor(", "call double @sn_math_Ceil(", "call double @sn_math_Trunc("} {
		if strings.Contains(body, call) {
			t.Errorf("main calls the library's function where the intrinsic belongs, %s:\n%s", call, body)
		}
	}

	if !strings.Contains(body, "sn_math_Floor") {
		t.Errorf("main lacks the library's function for the value of Floor:\n%s", body)
	}
}

// verbCalls prints with each verb past %v, %d, %s, %q, %f and %t, with
// the zero flag where it pads and where it does not, with %g and %x on
// types that print as their String, and with Fprint.
const verbCalls = `package main
import (
	"fmt"
	"os"
)
type Heat f64 impl fmt.Stringer
func (h ref Heat) String() string { return "hot" }
type Tag string impl fmt.Stringer
func (t ref Tag) String() string { return "TAG" }
func main() {
	var n i8 = -5
	var u u8 = 200
	bs := []u8{1, 255}
	s := "hi"
	heat := Heat(1.5)
	tag := Tag("ab")
	fmt.Printf("%x %X %o %b %c %.4x\n", n, u, n, u, u, n)
	fmt.Printf("%x %X\n", s, bs)
	fmt.Printf("%e %.2e %g %.3g\n", 2.5, 2.5, f32(2.5), 2.5)
	fmt.Printf("%05d %-05d %06.3d %08.3f %5d\n", n, n, n, 2.5, n)
	fmt.Printf("%g %x\n", heat, tag)
	fmt.Fprint(mut os.Stdout(), n, s)
}
`

// A verb is a call of strconv's or fmt's text function for it: an
// integer in a base as its magnitude after a sign, widened by its own
// signedness; the bytes of a string and of a []u8 in hexadecimal; a
// float with an exponent, six digits unless the format gives a
// precision; and %g without one as the shortest text of the float, of
// its own width, never a String method's. %x of a type that prints as
// its String is the bytes of what String returns. The zero flag pads
// with padZero, but not under the minus flag or on an integer with a
// precision, and Fprint writes its text with the writer's Write.
func TestVerbs(t *testing.T) {
	body := irFunction(t, emitSource(t, verbCalls), "sn_main")
	call := func(name string) string { return "call %sn_string @sn_" + types.TextPackage(name) + "_" + name + "(" }
	for _, want := range []string{
		"sext i8 %", "zext i8 %", ", i64 16, i1 false)", ", i64 16, i1 true)", ", i64 8, i1 false)", ", i64 2, i1 false)",
		call(types.TextHex), "fpext float ", "@sn_sn_os_File_Write(",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("main lacks %s:\n%s", want, body)
		}
	}

	for name, last := range map[string][]string{ // each call's precision or digits, its last argument
		types.TextE: {", i64 6)", ", i64 2)"}, types.TextG: {", i64 3)"}, types.TextFixed: {", i64 3)"}, types.TextDigits: {", i64 4)", ", i64 3)"},
		types.TextFloat: {", i1 true)", ", i1 false)"}, // the f32 then the f64
	} {
		var got []string
		for _, line := range strings.Split(body, "\n") {
			line, _, _ = strings.Cut(line, ", !dbg") // the location after the call
			if i := strings.LastIndex(line, ", i"); i >= 0 && strings.Contains(line, call(name)) {
				got = append(got, line[i:])
			}
		}

		if strings.Join(got, " ") != strings.Join(last, " ") {
			t.Errorf("the calls of %s end in %q, want %q:\n%s", name, got, last, body)
		}
	}

	for name, want := range map[string]int{
		types.TextIntBase: 3, types.TextUintBase: 2, types.TextChar: 1, types.TextDigits: 2, types.TextHex: 3, types.TextE: 2, types.TextG: 1,
		types.TextPadZero: 2, types.TextPad: 3, types.TextFloat: 2,
	} {
		if n := strings.Count(body, call(name)); n != want {
			t.Errorf("main calls %s %d times, want %d:\n%s", name, n, want, body)
		}
	}

	if n := strings.Count(body, "_String("); n != 1 || !strings.Contains(body, "call %sn_string @sn__3Tag_String(") {
		t.Errorf("main calls a String method %d times, want once, for the %%x of the tag and not for the %%g of the heat:\n%s", n, body)
	}
}

// TestSlotWords holds slotWords to the runtime's SN_SLOT_WORDS: the
// backend writes a header word's place from the first, the runtime
// lays the header out from the second, and a difference would read or
// write a slot as a word.
func TestSlotWords(t *testing.T) {
	header, err := os.ReadFile("../../runtime/c/snello.h")
	if err != nil {
		t.Fatal(err)
	}

	m := regexp.MustCompile(`#define\s+SN_SLOT_WORDS\s+(\d+)`).FindSubmatch(header) // spaced as a formatter lays it out
	if m == nil {
		t.Fatal("runtime/c/snello.h does not define SN_SLOT_WORDS")
	}

	words, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}

	if words != slotWords {
		t.Errorf("slotWords is %d, the runtime's SN_SLOT_WORDS is %d", slotWords, words)
	}
}

// TestBufferNatives writes buffer's natives: the allocation with the
// count of words before the slots, which the buffer's bits need, the
// view of a run of slots, the two ends of b[i], and the count of slots a
// buffer's bytes reach, counting a byte a slot for its bits.
func TestBufferNatives(t *testing.T) {
	const src = "package main\nimport (\n\t\"buffer\"\n\t\"fmt\"\n)\nfunc main() {\n\tb := buffer.New<int>(5) ?? return\n\t_ = b.Insert(1, 7)\n\tfmt.Println(b[1], b.Slice(1, 1))\n}\n"
	module, err := emit(t, "buffer", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"@sn_alloc_slots(i64", "@sn_bounds(", "@sn_slot_empty(", "insertvalue %sn_slice", ", " + strconv.FormatInt((math.MaxInt64-slotHeaderMost)/9, 10)} {
		if !bytes.Contains(module, []byte(want)) {
			t.Errorf("no %s in the module of a program over a buffer", want)
		}
	}
}

// rawFits is written as a comparison with the largest count of the
// element type's size the address space holds, after the block's
// header: a slice's elements have none, a deque's slots the words of
// the header before them.
func TestRawFits(t *testing.T) {
	const src = "package main\nimport (\n\t\"deque\"\n\t\"fmt\"\n\t\"slices\"\n)\nfunc main() {\n\tfmt.Println(slices.Repeat(ref []int{1}, 3) ?? []int{}, (deque.WithCapacity<int>(5) ?? deque.New<int>()).Cap())\n}\n"
	module, err := emit(t, "fits", src, Config{})
	if err != nil {
		t.Fatal(err)
	}

	for _, limit := range []int64{math.MaxInt64 / 8, (math.MaxInt64 - slotHeaderMost) / 8} {
		if !bytes.Contains(module, []byte(", "+strconv.FormatInt(limit, 10))) {
			t.Errorf("no comparison with %d, the count of eight-byte elements the address space holds", limit)
		}
	}
}
