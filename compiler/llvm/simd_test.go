// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
)

// simdProgram calls every operation of package simd, for every lane type,
// on values known only when it runs, so that no operation is folded
// away before the module reaches the processor's instructions.
const simdProgram = `package main

import (
	"fmt"
	"os"
	"simd"
)

func every<T: Copy + Add, N: int>(seed T) {
	a := simd.Vector<T, N>.Splat(seed)
	b := a + a
	c := (a*b - a).Min(b).Max(a)
	m := c.Equal(b).Or(c.Less(a)).And(c.GreaterEqual(a).Not()).Xor(c.NotEqual(a))
	d := m.Select(a.And(b).Or(c).Xor(a).AndNot(b).Not(), -c)
	low, high := d.Interleave(c)
	evens, odds := low.Deinterleave(high)
	fmt.Println(d.ReduceSum(), d.ReduceMin(), d.ReduceMax(), m.ToBits(), m.FirstSet() ?? -1, m.LastSet() ?? -1, m.Count(), m.Any(), m.All(), d == c, d.ToArray()[0], evens == d, odds == c)
}

func integers<T: Copy + Add, N: int>(seed T, count int) {
	a := simd.Vector<T, N>.Splat(seed)
	fmt.Println(a.ShiftLeft(count).ShiftRight(count).ReduceSum(), a.LessEqual(a).All(), a.Greater(a).Any())
}

func narrow<T: Copy + Add, N: int>(seed T) {
	a := simd.Vector<T, N>.Splat(seed)
	fmt.Println(a.AddSaturated(a).SubSaturated(a).ReduceMax())
}

func main() {
	n := len(os.Args)
	data := make([]u8, 40)
	simd.Prefetch(data, n)
	block := simd.Vector<u8, 16>.Load(data, n) ?? return
	_ = block.Store(mut data, n+1)
	every<u8, 16>(u8(n))
	every<i8, 16>(i8(n))
	every<u16, 8>(u16(n))
	every<i16, 8>(i16(n))
	every<u32, 4>(u32(n))
	every<i32, 4>(i32(n))
	every<u64, 2>(u64(n))
	every<i64, 2>(i64(n))
	every<f32, 4>(f32(n))
	every<f64, 2>(f64(n))
	every<u8, 8>(u8(n))
	every<i16, 4>(i16(n))
	every<u32, 2>(u32(n))
	every<f32, 2>(f32(n))
	integers<u8, 16>(u8(n), n)
	integers<i8, 8>(i8(n), n)
	integers<i16, 8>(i16(n), n)
	integers<u32, 4>(u32(n), n)
	integers<i64, 2>(i64(n), n)
	narrow<u8, 16>(u8(n))
	narrow<i8, 16>(i8(n))
	narrow<u16, 8>(u16(n))
	narrow<i16, 8>(i16(n))
	fmt.Println(simd.Vector<i32, 4>.Splat(i32(n)).As<u8, 16>()[3], simd.Vector<f32, 2>.Splat(f32(n)).As<u8, 8>()[3])
	f := simd.Vector<f64, 2>.Splat(f64(n))
	fmt.Println((f / f)[0], block[n%16], data[3], block.Shuffle(simd.Vector<u8, 16>.Splat(u8(n))).ReduceSum(), simd.Vector<f32, 4>.FromArray([4]f32{1.0, 2.0, 3.0, f32(n)}).ToArray()[3])
}
`

// emitSimd emits src for target, returning the module or the error the
// emitter gave.
func emitSimd(t *testing.T, src string, target platform.Target, debug bool) ([]byte, error) {
	t.Helper()
	f, file, err := parser.ParseFile("simd.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	imp.Target = target
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	return Emit(Config{OS: target.OS, Arch: target.Arch, Debug: debug}, file, f, info, libraries(imp)...)
}

// Every operation is written in place as the processor's vector
// instructions, on every target and in both builds: no call of a
// function of the package's without a body is left, a vector is an LLVM
// vector, the shuffle is arm64's tbl there and x86-64's pshufb, which
// the level x86-64 builds are compiled for has, and the package's
// methods are written into their callers. Clang compiles the module for
// each target, which it would refuse for an instruction the target's
// processor lacks.
func TestSimdLowering(t *testing.T) {
	_, noClang := exec.LookPath(Compiler())
	for _, target := range []platform.Target{
		{OS: platform.Darwin, Arch: platform.ARM64}, {OS: platform.Darwin, Arch: platform.AMD64},
		{OS: platform.Linux, Arch: platform.ARM64}, {OS: platform.Linux, Arch: platform.AMD64},
		{OS: platform.Windows, Arch: platform.ARM64}, {OS: platform.Windows, Arch: platform.AMD64},
	} {
		for _, debug := range []bool{false, true} {
			module, err := emitSimd(t, simdProgram, target, debug)
			if err != nil {
				t.Fatalf("%s: %v", target, err)
			}

			for _, unwritten := range []string{"@sn_simd_vector", "@sn_simd_mask", "@sn_simd_prefetch"} {
				if bytes.Contains(module, []byte(unwritten)) {
					t.Errorf("%s: a function of simd is called, not written in place: %s", target, unwritten)
				}
			}

			if !bytes.Contains(module, []byte("<16 x i8>")) || !bytes.Contains(module, []byte("<2 x double>")) {
				t.Errorf("%s: a vector is not an LLVM vector", target)
			}

			if !bytes.Contains(module, []byte("call void @llvm.prefetch.p0(ptr ")) {
				t.Errorf("%s: a prefetch is not LLVM's prefetch", target)
			}

			tbl := bytes.Contains(module, []byte("@llvm.aarch64.neon.tbl1"))
			if (target.Arch == platform.ARM64) != tbl {
				t.Errorf("%s: the shuffle is tbl on arm64 alone: %v", target, tbl)
			}

			pshufb := bytes.Contains(module, []byte("@llvm.x86.ssse3.pshuf.b.128"))
			if (target.Arch == platform.AMD64) != pshufb {
				t.Errorf("%s: the shuffle is pshufb on x86-64 alone: %v", target, pshufb)
			}

			if !inlinedMethods(module) {
				t.Errorf("%s: a method of simd is not written into its caller", target)
			}

			if noClang != nil {
				continue
			}

			filled, err := Targeted(module)
			if err != nil {
				t.Fatal(err)
			}

			ir := filepath.Join(t.TempDir(), "simd.ll")
			if err := os.WriteFile(ir, filled, 0o644); err != nil {
				t.Fatal(err)
			}

			level := "-O2"
			if debug {
				level = "-O0"
			}

			if out, err := exec.Command(Compiler(), "--target="+target.Triple(), "-Wno-override-module", level, "-c", "-x", "ir", ir, "-o", ir+".o").CombinedOutput(); err != nil {
				t.Errorf("%s, debug %v: clang refuses the vectors: %v\n%s", target, debug, err, out)
			}
		}
	}
}

// prefetchProgram prefetches an element of a slice at an index the
// program does not know until it runs.
const prefetchProgram = `package main

import (
	"os"
	"simd"
)

func main() {
	data := make([]u8, 40)
	simd.Prefetch(data, len(os.Args))
}
`

// A prefetch is given an element's address only for an index the slice
// holds: Prefetch's instance compares the index with zero and with the
// slice's length, at >= len(from), before it calls llvm.prefetch.p0, so
// that the address, formed in bounds, is one the slice has. A prefetch
// changes nothing a program can see, so no test of the package can tell
// a check that lets one index too many through; the instance's IR can.
func TestPrefetchChecked(t *testing.T) {
	module, err := emitSimd(t, prefetchProgram, platform.Target{OS: platform.Linux, Arch: platform.ARM64}, true)
	if err != nil {
		t.Fatal(err)
	}

	body, found := "", false
	for _, line := range strings.Split(string(module), "\n") {
		if strings.HasPrefix(line, "define ") && strings.Contains(line, "@sn_simd_Prefetch_u8(") {
			found = true
		}

		if found {
			if line == "}" {
				break
			}

			body += line + "\n"
		}
	}

	if !found {
		t.Fatal("no definition of Prefetch's instance for u8")
	}

	call := strings.Index(body, "call void @llvm.prefetch.p0(ptr ")
	below := strings.Index(body, "icmp slt i64 ")
	past := strings.Index(body, "icmp sge i64 ")
	if call < 0 || below < 0 || below > call || past < 0 || past > call {
		t.Errorf("Prefetch does not compare the index with zero and the length, at >= len(from), before the prefetch:\n%s", body)
	}
}

// inlinedMethods reports whether every definition of a method of simd's
// in the module is marked to be written into its callers.
func inlinedMethods(module []byte) bool {
	found := false
	for _, line := range strings.Split(string(module), "\n") {
		if !strings.HasPrefix(line, "define ") || !strings.Contains(line, "_simd_Vector_") && !strings.Contains(line, "_simd_Mask_") {
			continue
		}

		found = true
		if !strings.Contains(line, "alwaysinline") {
			return false
		}
	}

	return found
}

// A vector's lanes are a fixed number type, and fill 128 bits or 64: any
// other pair is refused where the program is compiled, with what is
// allowed.
func TestSimdShapes(t *testing.T) {
	target := platform.Target{OS: platform.Linux, Arch: platform.ARM64}
	for _, c := range []struct {
		vector string
		says   string
	}{
		{"simd.Vector<u8, 4>", "fill 128 bits or 64, 16 or 8 lanes of u8"},
		{"simd.Vector<f64, 4>", "fill 128 bits or 64, 2 or 1 lanes of f64"},
		{"simd.Vector<bool, 16>", "a vector's lanes are i8, i16, i32, i64, u8, u16, u32, u64, f32 or f64"},
		{"simd.Vector<int, 2>", "a vector's lanes are i8, i16, i32, i64, u8, u16, u32, u64, f32 or f64"},
	} {
		src := "package main\nimport (\n\t\"fmt\"\n\t\"simd\"\n)\nfunc main() {\n\tv := " + c.vector + "{}\n\t_ = v\n\tfmt.Println(1)\n}\n"
		if strings.Contains(c.vector, "bool") || strings.Contains(c.vector, "int,") {
			src = strings.Replace(src, c.vector+"{}", c.vector+".FromArray([16]bool{})", 1)
			if strings.Contains(c.vector, "int,") {
				src = strings.Replace(src, "[16]bool{}", "[2]int{}", 1)
			}
		} else {
			src = strings.Replace(src, c.vector+"{}", c.vector+".Splat(0)", 1)
		}

		_, err := emitSimd(t, src, target, false)
		if err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: want a refusal saying %q, got %v", c.vector, c.says, err)
		}
	}

	for _, c := range []struct { // an aligned vector an instance puts where the checker could not see it, refused as the checker refuses one written there
		name string
		src  string
	}{
		{"a generic function's Result", "func wrap<T: Copy>(v T) Result<T, string> { return Ok(v) }\nfunc main() {\n\tr := wrap<simd.Vector<u8, 16>>(simd.Vector<u8, 16>.Splat(1))\n\t_ = r\n\tfmt.Println(1)\n}\n"},
		{"a generic enum's variant", "enum Held<T: Copy> { One(T); None2 }\nfunc main() {\n\th := One<simd.Vector<u8, 16>>(simd.Vector<u8, 16>.Splat(1))\n\t_ = h\n\tfmt.Println(1)\n}\n"},
	} {
		src := "package main\nimport (\n\t\"fmt\"\n\t\"simd\"\n)\n" + c.src
		_, err := emitSimd(t, src, target, false)
		if err == nil || !strings.Contains(err.Error(), "an aligned struct is not a") || !strings.Contains(err.Error(), "(simd.Vector<u8, 16> is aligned to its 16 bytes)") || strings.Contains(err.Error(), "does not support") {
			t.Errorf("%s: want the checker's refusal of an aligned vector, got %v", c.name, err)
		}
	}
}

// TestFixedShuffle holds the interleaving masks to the turns of the
// two vectors, a0 b0 a1 b1 and on, and their undoing to the even and
// the odd lanes, for one lane, two, four and sixteen: a vector of one
// lane gives the first's lane and then the second's.
func TestFixedShuffle(t *testing.T) {
	for _, c := range []struct {
		name  string
		count int
		want  string
	}{
		{"vectorInterleaveLow", 1, "<1 x i32> <i32 0>"},
		{"vectorInterleaveHigh", 1, "<1 x i32> <i32 1>"},
		{"vectorEvens", 1, "<1 x i32> <i32 0>"},
		{"vectorOdds", 1, "<1 x i32> <i32 1>"},
		{"vectorInterleaveLow", 2, "<2 x i32> <i32 0, i32 2>"},
		{"vectorInterleaveHigh", 2, "<2 x i32> <i32 1, i32 3>"},
		{"vectorInterleaveLow", 4, "<4 x i32> <i32 0, i32 4, i32 1, i32 5>"},
		{"vectorInterleaveHigh", 4, "<4 x i32> <i32 2, i32 6, i32 3, i32 7>"},
		{"vectorEvens", 4, "<4 x i32> <i32 0, i32 2, i32 4, i32 6>"},
		{"vectorOdds", 4, "<4 x i32> <i32 1, i32 3, i32 5, i32 7>"},
		{"vectorInterleaveHigh", 16, "<16 x i32> <i32 8, i32 24, i32 9, i32 25, i32 10, i32 26, i32 11, i32 27, i32 12, i32 28, i32 13, i32 29, i32 14, i32 30, i32 15, i32 31>"},
	} {
		if got := fixedShuffle(c.name, c.count); got != c.want {
			t.Errorf("fixedShuffle(%s, %d) = %s, want %s", c.name, c.count, got, c.want)
		}
	}
}

// TestSimdRefusals holds what package simd refuses by a vector's type to
// the place the program wrote it, before any code is written: a division
// of integer lanes, by the method, by the operator and through a generic
// function bounded by Div, a shift of float lanes, a shuffle of anything
// but sixteen bytes, and a reading of a vector as lanes of another
// width.
func TestSimdRefusals(t *testing.T) {
	target := platform.Target{OS: platform.Linux, Arch: platform.AMD64}
	for _, c := range []struct {
		body string
		says string
	}{
		{"_ = whole.Div(whole)", "t.snello:9:12: simd.Vector.Div<i32, 4>: simd divides float lanes alone"},
		{"_ = whole / whole", "t.snello:9:12: simd.Vector.Div<i32, 4>: simd divides float lanes alone"},
		{"_ = quotient<simd.Vector<i32, 4>>(whole, whole)", "quotient<simd.Vector<i32, 4>>, simd.Vector.Div<i32, 4>: simd divides float lanes alone"},
		{"_ = float.ShiftLeft(1)", "simd.Vector.ShiftLeft<f32, 4>: simd shifts integer lanes alone"},
		{"_ = float.ShiftRight(1)", "simd.Vector.ShiftRight<f32, 4>: simd shifts integer lanes alone"},
		{"_ = simd.Vector<u8, 8>.Splat(1).Shuffle(simd.Vector<u8, 16>.Splat(0))", "t.snello:9:34: simd.Vector.Shuffle<u8, 8>, simd.sixteenBytes<simd.Vector<u8, 8>>: simd shuffles vectors of sixteen bytes"},
		{"_ = whole.Shuffle(simd.Vector<u8, 16>.Splat(0))", "simd.sixteenBytes<simd.Vector<i32, 4>>: simd shuffles vectors of sixteen bytes"},
		{"_ = whole.As<u8, 8>()", "t.snello:9:12: simd.Vector.As<u8, 8, i32, 4>, simd.sameWidth<simd.Vector<i32, 4>, simd.Vector<u8, 8>>: simd reads a vector of 128 bits as lanes that fill 128 bits"},
		{"_ = simd.Vector<u16, 4>.Splat(1).As<u8, 16>()", "simd reads a vector of 64 bits as lanes that fill 64 bits"},
	} {
		src := "package main\nimport (\n\t\"fmt\"\n\t\"simd\"\n)\nfunc quotient<T: Div>(a T, b T) T { return a / b }\nfunc main() {\n\twhole, float := simd.Vector<i32, 4>.Splat(8), simd.Vector<f32, 4>.Splat(8.0)\n\t" + c.body + "\n\tfmt.Println(float / float, whole + whole)\n}\n"
		f, file, err := parser.ParseFile("t.snello", []byte(src))
		if err != nil {
			t.Fatal(err)
		}

		info := &types.Info{}
		imp := importer.NewImporter(info)
		imp.Target = target
		if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: want the checker's refusal saying %q, got %v", c.body, c.says, err)
		}
	}
}

// TestSimdClosureCopies holds a closure's copy of a vector of 128 bits to
// a word's alignment in the box, where a function value's words are
// kept, and to a copy aligned as the vector is for the body: no load or
// store of the vector at the box claims more than a word.
func TestSimdClosureCopies(t *testing.T) {
	out, err := emitSimd(t, `package main
import (
	"fmt"
	"simd"
)
func lane(table simd.Vector<u8, 16>) func(int) int {
	return func(i int) int { return int(table[i]) }
}
func main() { fmt.Println(lane(simd.Vector<u8, 16>.Splat(3))(2)) }
`, platform.Target{OS: platform.Linux, Arch: platform.AMD64}, false)
	if err != nil {
		t.Fatal(err)
	}

	ir := string(out)
	maker, body := irFunction(t, ir, "sn__lane"), irFunction(t, ir, "sn__lane$func1")
	if !strings.Contains(maker, "store <16 x i8> ") || !strings.Contains(body, "load <16 x i8>, ptr ") {
		t.Fatalf("the closure does not copy its vector:\n%s\n%s", maker, body)
	}

	for _, line := range strings.Split(maker, "\n") { // the copy into the box, the one store of the vector that is not into a slot of the function's own
		if strings.Contains(line, "store <16 x i8> ") && strings.Contains(line, "align 16") && !strings.Contains(line, "ptr %s") {
			t.Errorf("the box is written past a word's alignment: %s", strings.TrimSpace(line))
		}
	}

	first := body[strings.Index(body, "load <16 x i8>, ptr "):]
	if first = first[:strings.Index(first, "\n")]; !strings.Contains(first, "align 8") {
		t.Errorf("the body reads its copy from the box past a word's alignment: %s", first)
	}
}
