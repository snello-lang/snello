// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"fmt"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/platform"
)

// The attribute groups of the loops of hash/crc32, each the module's
// group with the feature of the instructions it runs: arm64's CRC
// instructions, SSE4.2's crc32 and x86-64's carry-less multiplication
// with SSE4.1's extract. The emitter writes each group a loop of the
// module refers to, holding a mark and the feature, and Targeted fills
// it with the target's attributes and the feature added to them
// (target.go).
const (
	crcGroup       = " #1"
	sse42Group     = " #2"
	carrylessGroup = " #3"
	featureMark    = "\"snello-features\""

	// The constants of the IEEE checksum's folding by carry-less
	// multiplication, the Linux kernel's, which spare the byte reversal
	// of Intel's paper: the pair that folds a lane 64 bytes on, the pair
	// that folds it 16 bytes on, the last fold to 32 bits, and Barrett's
	// reduction's quotient and polynomial; and the low 32 bits of a word.
	foldBy64Low  = 0x154442bd4
	foldBy64High = 0x1c6e41596
	foldBy16Low  = 0x1751997d0
	foldBy16High = 0x0ccaa009e
	foldTo32     = 0x163cd6124
	barrettLow   = 0x1db710641
	barrettHigh  = 0x1f7011641
	lowWords     = 0xffffffff
)

// crcGroups names, for each feature a loop is compiled for, its group
// and the feature as the target's features list writes it.
var crcGroups = map[string]string{
	crcGroup:       "+crc",
	sse42Group:     "+sse4.2,+crc32", // the crc32 instruction is a feature of its own beside SSE4.2, as clang's -msse4.2 names both
	carrylessGroup: "+pclmul,+sse4.1",
}

// crcCall writes a call of a loop of hash/crc32, written once in the
// module as a function of its own, compiled for the instructions it
// runs, so that the code around the call, compiled for the target
// alone, runs on any processor of it: hash/crc32 calls a loop only
// after the runtime found the instructions. A slice is passed as its
// address and length.
func (e *Emitter) crcCall(x *ast.CallExpr, key string) value {
	name := strings.TrimPrefix(key, "hash/crc32.")
	fn := "sn_crc32_" + name
	arch := hostArch(e.cfg.Arch)
	params, group, result, ok := crcLoop(name, arch)
	if !ok {
		e.unsupported(x.Pos(), key+" on "+arch)
		return unit
	}

	if !e.state[fn] {
		e.state[fn] = true
		e.features[group] = crcGroups[group]
		link := e.helperLinkage()
		put(&e.helpers, "define ", link, result, " @", fn, "(", params, ")", group, e.section, e.group(fn, link, false), " {\n")
		e.helpers.WriteString(crcBody(name, arch))
		e.helpers.WriteString("}\n\n")
		for _, d := range crcIntrinsics(name, arch) {
			e.declare(d[0], d[1])
		}
	}

	args := e.operands(x.Args, e.paramTypes(x))
	var list []string
	for _, a := range args {
		if a.typ == "%sn_slice" {
			list = append(list, "ptr "+e.extract(a, 0, "ptr").s, "i64 "+e.extract(a, 1, "i64").s)
			continue
		}

		list = append(list, a.typed())
	}

	if result == "{ i32, i32, i32 }" {
		out := e.op("call "+result+" @"+fn+"("+strings.Join(list, ", ")+")", result)
		tuple := e.irType(e.typeOf(x), x.Pos())
		built := value{tuple, "zeroinitializer"}
		for i := range 3 {
			built = e.insert(built, e.extract(out, i, "i32"), i)
		}

		return built
	}

	return e.op("call "+result+" @"+fn+"("+strings.Join(list, ", ")+")", result)
}

// crcLoop returns the parameters of the loop name for the processor
// arch, its attribute group and its result type, or false for a loop
// the processor has no instructions for.
func crcLoop(name, arch string) (params, group, result string, ok bool) {
	const (
		oneChainParams = "i32 %crc, ptr %p, i64 %n"
		threeParams    = "i32 %a, i32 %b, i32 %c, ptr %p, i64 %n, i64 %length"
		threeResults   = "{ i32, i32, i32 }"
	)

	switch {
	case arch == platform.ARM64 && (name == "ieeeInstructions" || name == "castagnoliInstructions"):
		return oneChainParams, crcGroup, "i32", true
	case arch == platform.AMD64 && name == "castagnoliInstructions":
		return oneChainParams, sse42Group, "i32", true
	case arch == platform.ARM64 && (name == "ieeeThree" || name == "castagnoliThree"):
		return threeParams, crcGroup, threeResults, true
	case arch == platform.AMD64 && name == "castagnoliThree":
		return threeParams, sse42Group, threeResults, true
	case arch == platform.AMD64 && name == "ieeeFolding":
		return oneChainParams, carrylessGroup, "i32", true
	}

	return "", "", "", false
}

// crcIntrinsics returns the declarations of the intrinsics the loop
// name calls on the processor arch, each with its name.
func crcIntrinsics(name, arch string) [][2]string {
	if arch == platform.ARM64 {
		c := ""
		if name == "castagnoliInstructions" || name == "castagnoliThree" {
			c = "c"
		}

		var out [][2]string
		for _, w := range []string{"x", "w", "h", "b"} {
			n := "llvm.aarch64.crc32" + c + w
			param := "i32"
			if w == "x" {
				param = "i64"
			}

			out = append(out, [2]string{n, "declare i32 @" + n + "(i32, " + param + ")"})
		}

		return out
	}

	if name == "ieeeFolding" {
		return [][2]string{{"llvm.x86.pclmulqdq", "declare <2 x i64> @llvm.x86.pclmulqdq(<2 x i64>, <2 x i64>, i8)"}}
	}

	return [][2]string{
		{"llvm.x86.sse42.crc32.64.64", "declare i64 @llvm.x86.sse42.crc32.64.64(i64, i64)"},
		{"llvm.x86.sse42.crc32.32.32", "declare i32 @llvm.x86.sse42.crc32.32.32(i32, i32)"},
		{"llvm.x86.sse42.crc32.32.16", "declare i32 @llvm.x86.sse42.crc32.32.16(i32, i16)"},
		{"llvm.x86.sse42.crc32.32.8", "declare i32 @llvm.x86.sse42.crc32.32.8(i32, i8)"},
	}
}

// crcBody returns the body of the loop name for the processor arch.
func crcBody(name, arch string) string {
	switch name {
	case "ieeeThree":
		return threeChains(arch, false)
	case "castagnoliThree":
		return threeChains(arch, true)
	case "ieeeFolding":
		return folding()
	}

	return oneChain(arch, name == "castagnoliInstructions")
}

// oneChain is one chain of the CRC instructions over n bytes from p,
// the CRC uninverted in and out: sixteen bytes a pass by two
// instructions on eight bytes each, then eight, four, two and one by
// the instruction of each width, as the length's bits say.
func oneChain(arch string, castagnoli bool) string {
	var b strings.Builder
	b.WriteString("entry:\n  br label %loop\nloop:\n")
	b.WriteString("  %c0 = phi i32 [ %crc, %entry ], [ %c2, %body ]\n  %p0 = phi ptr [ %p, %entry ], [ %p2, %body ]\n  %n0 = phi i64 [ %n, %entry ], [ %n2, %body ]\n")
	b.WriteString("  %more = icmp uge i64 %n0, 16\n  br i1 %more, label %body, label %tail8\nbody:\n")
	b.WriteString("  %w0 = load i64, ptr %p0, align 1\n  %p1 = getelementptr i8, ptr %p0, i64 8\n  %w1 = load i64, ptr %p1, align 1\n")
	crcStep(&b, arch, castagnoli, 64, "%c1", "%c0", "%w0")
	crcStep(&b, arch, castagnoli, 64, "%c2", "%c1", "%w1")
	b.WriteString("  %p2 = getelementptr i8, ptr %p0, i64 16\n  %n2 = sub i64 %n0, 16\n  br label %loop\n")

	prev, prevCRC, prevPtr := "loop", "%c0", "%p0"
	for _, width := range []int{64, 32, 16, 8} {
		bytes := width / 8
		label := fmt.Sprintf("tail%d", bytes)
		next := fmt.Sprintf("tail%d", bytes/2)
		if bytes == 1 {
			next = "done"
		}

		fmt.Fprintf(&b, "%s:\n", label)
		crc, ptr := "%c0", "%p0"
		if bytes != 8 {
			crc, ptr = fmt.Sprintf("%%in%d", bytes), fmt.Sprintf("%%at%d", bytes)
			fmt.Fprintf(&b, "  %s = phi i32 [ %s, %%%s ], [ %%out%d, %%do%d ]\n", crc, prevCRC, prev, bytes*2, bytes*2)
			fmt.Fprintf(&b, "  %s = phi ptr [ %s, %%%s ], [ %%after%d, %%do%d ]\n", ptr, prevPtr, prev, bytes*2, bytes*2)
		}

		fmt.Fprintf(&b, "  %%has%d = and i64 %%n0, %d\n  %%take%d = icmp ne i64 %%has%d, 0\n  br i1 %%take%d, label %%do%d, label %%%s\n", bytes, bytes, bytes, bytes, bytes, bytes, next)
		fmt.Fprintf(&b, "do%d:\n  %%word%d = load i%d, ptr %s, align 1\n", bytes, bytes, width, ptr)
		crcStep(&b, arch, castagnoli, width, fmt.Sprintf("%%out%d", bytes), crc, fmt.Sprintf("%%word%d", bytes))

		fmt.Fprintf(&b, "  %%after%d = getelementptr i8, ptr %s, i64 %d\n  br label %%%s\n", bytes, ptr, bytes, next)
		prev, prevCRC, prevPtr = label, crc, ptr
	}

	b.WriteString("done:\n  %result = phi i32 [ %in1, %tail1 ], [ %out1, %do1 ]\n  ret i32 %result\n")
	return b.String()
}

// crcStep writes the instruction that takes width bits of data into
// crc, out its result: arm64's CRC instruction of the width, data
// narrower than 32 bits widened to 32 first, or SSE4.2's, whose 64-bit
// form takes and gives the CRC widened to 64 bits.
func crcStep(b *strings.Builder, arch string, castagnoli bool, width int, out, crc, data string) {
	if arch == platform.AMD64 {
		if width == 64 {
			fmt.Fprintf(b, "  %s.in = zext i32 %s to i64\n  %s.out = call i64 @llvm.x86.sse42.crc32.64.64(i64 %s.in, i64 %s)\n  %s = trunc i64 %s.out to i32\n", out, crc, out, out, data, out, out)
			return
		}

		fmt.Fprintf(b, "  %s = call i32 @llvm.x86.sse42.crc32.32.%d(i32 %s, i%d %s)\n", out, width, crc, width, data)
		return
	}

	polynomial := ""
	if castagnoli {
		polynomial = "c"
	}

	letter, dataType := "w", "i32"
	switch width {
	case 64:
		letter, dataType = "x", "i64"
	case 16:
		letter = "h"
	case 8:
		letter = "b"
	}

	if width < 32 {
		fmt.Fprintf(b, "  %s.wide = zext i%d %s to i32\n", out, width, data)
		data = out + ".wide"
	}

	fmt.Fprintf(b, "  %s = call i32 @llvm.aarch64.crc32%s%s(i32 %s, %s %s)\n", out, polynomial, letter, crc, dataType, data)
}

// threeChains is three chains of the CRC instructions side by side,
// over the length bytes from p, from p+length and from p+2*length, n
// being 3*length and length a multiple of 24, the CRCs uninverted in
// and out: each round takes 24 bytes from each chain by three
// instructions on eight bytes, and the processor overlaps the three
// chains' instructions, which in one chain wait each on the one before.
func threeChains(arch string, castagnoli bool) string {
	width, start, end := "i32", "", ""
	call := "call i32 @llvm.aarch64.crc32x(i32 %s, i64 %s)"
	if castagnoli && arch == platform.ARM64 {
		call = "call i32 @llvm.aarch64.crc32cx(i32 %s, i64 %s)"
	}

	if arch == platform.AMD64 {
		width = "i64"
		call = "call i64 @llvm.x86.sse42.crc32.64.64(i64 %s, i64 %s)"
		start, end = "zext i32 %s to i64", "trunc i64 %s to i32"
	}

	var b strings.Builder
	b.WriteString("entry:\n  %pb = getelementptr i8, ptr %p, i64 %length\n  %pc = getelementptr i8, ptr %pb, i64 %length\n")
	first := func(v string) string { return "%" + v } // the CRC a chain starts from, widened where the instruction takes 64 bits
	if start != "" {
		first = func(v string) string { return "%" + v + "0" }
		for _, v := range []string{"a", "b", "c"} {
			fmt.Fprintf(&b, "  %%%s0 = %s\n", v, fmt.Sprintf(start, "%"+v))
		}
	}

	b.WriteString("  br label %round\nround:\n")
	for _, v := range []string{"a", "b", "c"} {
		fmt.Fprintf(&b, "  %%r%s = phi %s [ %s, %%entry ], [ %%%s3, %%round ]\n", v, width, first(v), v)
	}

	b.WriteString("  %at = phi i64 [ 0, %entry ], [ %next, %round ]\n")
	for _, chain := range []struct{ name, base string }{{"a", "%p"}, {"b", "%pb"}, {"c", "%pc"}} {
		crc := "%r" + chain.name
		for j := range 3 {
			fmt.Fprintf(&b, "  %%%s.off%d = add i64 %%at, %d\n  %%%s.ptr%d = getelementptr i8, ptr %s, i64 %%%s.off%d\n  %%%s.word%d = load i64, ptr %%%s.ptr%d, align 1\n",
				chain.name, j, 8*j, chain.name, j, chain.base, chain.name, j, chain.name, j, chain.name, j)
			out := fmt.Sprintf("%%%s%d", chain.name, j+1)
			fmt.Fprintf(&b, "  %s = %s\n", out, fmt.Sprintf(call, crc, fmt.Sprintf("%%%s.word%d", chain.name, j)))
			crc = out
		}
	}

	b.WriteString("  %next = add i64 %at, 24\n  %again = icmp ult i64 %next, %length\n  br i1 %again, label %round, label %done\ndone:\n")
	last := func(v string) string { return "%" + v + "3" } // a chain's CRC, narrowed back where it was widened
	if end != "" {
		last = func(v string) string { return "%t" + v }
		for _, v := range []string{"a", "b", "c"} {
			fmt.Fprintf(&b, "  %%t%s = %s\n", v, fmt.Sprintf(end, "%"+v+"3"))
		}
	}

	fmt.Fprintf(&b, "  %%r0 = insertvalue { i32, i32, i32 } undef, i32 %s, 0\n  %%r1 = insertvalue { i32, i32, i32 } %%r0, i32 %s, 1\n  %%r2 = insertvalue { i32, i32, i32 } %%r1, i32 %s, 2\n  ret { i32, i32, i32 } %%r2\n", last("a"), last("b"), last("c"))
	return b.String()
}

// folding is the IEEE checksum of n bytes from p, n at least 64 and a
// multiple of 16, the CRC uninverted in and out, by carry-less
// multiplication: four lanes of 16 bytes, the CRC exclusive-ored into
// the first, each folded 64 bytes on by multiplying its halves by the
// fold's constants; the four folded into one, which is folded 16 bytes
// on to the end; and the 128 bits left reduced to 32, by the last fold
// and Barrett's reduction.
func folding() string {
	var b strings.Builder
	clmul := func(out, x, k string, imm int) {
		fmt.Fprintf(&b, "  %s = call <2 x i64> @llvm.x86.pclmulqdq(<2 x i64> %s, <2 x i64> %s, i8 %d)\n", out, x, k, imm)
	}

	fold := func(out, x, k string) { // x's halves each times its constant, the products exclusive-ored
		clmul(out+".lo", x, k, 0x00)
		clmul(out+".hi", x, k, 0x11)
		fmt.Fprintf(&b, "  %s = xor <2 x i64> %s.lo, %s.hi\n", out, out, out)
	}

	pair := func(low, high uint64) string { return fmt.Sprintf("<i64 %d, i64 %d>", low, high) }
	by64, by16, to32 := pair(foldBy64Low, foldBy64High), pair(foldBy16Low, foldBy16High), pair(foldTo32, 0)
	reduction, mask := pair(barrettLow, barrettHigh), pair(lowWords, lowWords)

	b.WriteString("entry:\n  %seed.words = insertelement <4 x i32> zeroinitializer, i32 %crc, i32 0\n  %seed = bitcast <4 x i32> %seed.words to <2 x i64>\n")
	for i := range 4 {
		fmt.Fprintf(&b, "  %%q%d = getelementptr i8, ptr %%p, i64 %d\n  %%l%d = load <2 x i64>, ptr %%q%d, align 1\n", i, 16*i, i, i)
	}

	b.WriteString("  %x1.0 = xor <2 x i64> %l0, %seed\n  %from = getelementptr i8, ptr %p, i64 64\n  %left = sub i64 %n, 64\n  br label %fold64\nfold64:\n")
	for i := 1; i <= 4; i++ {
		start := fmt.Sprintf("%%l%d", i-1)
		if i == 1 {
			start = "%x1.0"
		}

		fmt.Fprintf(&b, "  %%x%d = phi <2 x i64> [ %s, %%entry ], [ %%y%d, %%body64 ]\n", i, start, i)
	}

	b.WriteString("  %s = phi ptr [ %from, %entry ], [ %s.next, %body64 ]\n  %m = phi i64 [ %left, %entry ], [ %m.next, %body64 ]\n")
	b.WriteString("  %more64 = icmp uge i64 %m, 64\n  br i1 %more64, label %body64, label %reduce\nbody64:\n")
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "  %%d%d.at = getelementptr i8, ptr %%s, i64 %d\n  %%d%d = load <2 x i64>, ptr %%d%d.at, align 1\n", i, 16*(i-1), i, i)
		fold(fmt.Sprintf("%%f%d", i), fmt.Sprintf("%%x%d", i), by64)
		fmt.Fprintf(&b, "  %%y%d = xor <2 x i64> %%f%d, %%d%d\n", i, i, i)
	}

	b.WriteString("  %s.next = getelementptr i8, ptr %s, i64 64\n  %m.next = sub i64 %m, 64\n  br label %fold64\nreduce:\n")
	for i, next := range []string{"%x2", "%x3", "%x4"} { // the four lanes folded into one
		from := "%x1"
		if i > 0 {
			from = fmt.Sprintf("%%r%d", i)
		}

		fold(fmt.Sprintf("%%g%d", i+1), from, by16)
		fmt.Fprintf(&b, "  %%r%d = xor <2 x i64> %%g%d, %s\n", i+1, i+1, next)
	}

	b.WriteString("  br label %fold16\nfold16:\n")
	b.WriteString("  %r = phi <2 x i64> [ %r3, %reduce ], [ %r.next, %body16 ]\n  %t = phi ptr [ %s, %reduce ], [ %t.next, %body16 ]\n  %k = phi i64 [ %m, %reduce ], [ %k.next, %body16 ]\n")
	b.WriteString("  %more16 = icmp uge i64 %k, 16\n  br i1 %more16, label %body16, label %finish\nbody16:\n  %e = load <2 x i64>, ptr %t, align 1\n")
	fold("%h", "%r", by16)
	b.WriteString("  %r.next = xor <2 x i64> %h, %e\n  %t.next = getelementptr i8, ptr %t, i64 16\n  %k.next = sub i64 %k, 16\n  br label %fold16\nfinish:\n")
	// The 128 bits to 64: the low half times the fold's high constant,
	// exclusive-ored with the high half moved down.
	clmul("%u0", by16, "%r", 0x01)
	b.WriteString("  %u1 = shufflevector <2 x i64> %r, <2 x i64> zeroinitializer, <2 x i32> <i32 1, i32 2>\n  %u2 = xor <2 x i64> %u1, %u0\n")
	// To 32: the low 32 bits times the last fold, exclusive-ored with the
	// rest moved down four bytes.
	b.WriteString("  %u2.bytes = bitcast <2 x i64> %u2 to <16 x i8>\n")
	b.WriteString("  %u3.bytes = shufflevector <16 x i8> %u2.bytes, <16 x i8> zeroinitializer, <16 x i32> <i32 4, i32 5, i32 6, i32 7, i32 8, i32 9, i32 10, i32 11, i32 12, i32 13, i32 14, i32 15, i32 16, i32 16, i32 16, i32 16>\n")
	fmt.Fprintf(&b, "  %%u3 = bitcast <16 x i8> %%u3.bytes to <2 x i64>\n  %%u4 = and <2 x i64> %%u2, %s\n", mask)
	clmul("%u5", "%u4", to32, 0x00)
	b.WriteString("  %u6 = xor <2 x i64> %u5, %u3\n")
	// Barrett's reduction: the quotient's estimate times the polynomial,
	// exclusive-ored in, leaves the remainder in the second word.
	fmt.Fprintf(&b, "  %%v0 = and <2 x i64> %%u6, %s\n", mask)
	clmul("%v1", "%v0", reduction, 0x10)
	fmt.Fprintf(&b, "  %%v2 = and <2 x i64> %%v1, %s\n", mask)
	clmul("%v3", "%v2", reduction, 0x00)
	b.WriteString("  %v4 = xor <2 x i64> %v3, %u6\n  %v4.words = bitcast <2 x i64> %v4 to <4 x i32>\n  %sum = extractelement <4 x i32> %v4.words, i32 1\n  ret i32 %sum\n")
	return b.String()
}
