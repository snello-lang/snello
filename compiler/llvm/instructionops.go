// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/platform"
)

// The IR types the instructions work on: sixteen bytes as two lanes of 64
// bits or four of 32, and the two mixes of a pair of the first, one lane
// from each.
const (
	lanes64IR = "<2 x i64>"
	lanes32IR = "<4 x i32>"

	// joinedLanes is the shuffle that takes the second lane of one vector
	// of two and the first of another.
	joinedLanes = "<2 x i32> <i32 1, i32 2>"
)

// An operation writes the instructions that stand for a function of the
// library without a body, on args, with a result of the IR type result.
type operation func(e *Emitter, args []value, result string) value

// operations are the operations of the proofs, by the function that
// stands for each: the processor's instructions the program has only by
// a proof.
var operations = map[string]operation{
	"simd.aesEncryptRound":      aesRound("aesenc", "aese", "aesmc"),
	"simd.aesEncryptLastRound":  aesRound("aesenclast", "aese", ""),
	"simd.aesDecryptRound":      aesRound("aesdec", "aesd", "aesimc"),
	"simd.aesDecryptLastRound":  aesRound("aesdeclast", "aesd", ""),
	"simd.aesInverseMixColumns": inverseMixColumns,
	"simd.carrylessLow":         carryless(0, 0),
	"simd.carrylessHigh":        carryless(1, 1),
	"simd.carrylessLowHigh":     carryless(0, 1),
	"simd.sha256FourRounds":     sha256FourRounds,
	"simd.sha256Schedule":       sha256Schedule,
	"simd.sha512TwoRounds":      sha512TwoRounds,
	"simd.sha512Schedule":       sha512Schedule,

	"hash/crc32.ieeeStep64":       crcStep("crc32", 64),
	"hash/crc32.ieeeStep32":       crcStep("crc32", 32),
	"hash/crc32.ieeeStep16":       crcStep("crc32", 16),
	"hash/crc32.ieeeStep8":        crcStep("crc32", 8),
	"hash/crc32.castagnoliStep64": crcStep("crc32c", 64),
	"hash/crc32.castagnoliStep32": crcStep("crc32c", 32),
	"hash/crc32.castagnoliStep16": crcStep("crc32c", 16),
	"hash/crc32.castagnoliStep8":  crcStep("crc32c", 8),
}

// crcLetters are the letters arm64 names a CRC instruction's width by.
var crcLetters = map[int]string{64: "x", 32: "w", 16: "h", 8: "b"}

// instructionCall writes the call x of the function key, an operation of
// a proof, as its instructions.
func (e *Emitter) instructionCall(x *ast.CallExpr, key string) value {
	return operations[key](e, e.operands(x.Args, e.paramTypes(x)), e.irType(e.typeOf(x), x.Pos()))
}

// onARM reports whether the module is for arm64, whose instructions
// differ from x86-64's.
func (e *Emitter) onARM() bool {
	return hostArch(e.cfg.Arch) == platform.ARM64
}

// aesRound returns the operation of a round of AES, on a state and a
// key. The two processors split a round differently. x86-64 has it as
// one instruction, amd64, which adds the round's key last, as the
// function does. arm64 has two, the one that adds a key, moves the rows
// and substitutes the bytes, substitute, and the one that mixes the
// columns, mix, which a last round lacks; and it adds the key first. So
// it is given a key of zeros and the round's own is added after it, which
// LLVM joins to the next round's instruction in place of the zeros.
func aesRound(amd64, substitute, mix string) operation {
	return func(e *Emitter, args []value, _ string) value {
		if !e.onARM() {
			return e.as(e.intrinsic("llvm.x86.aesni."+amd64, lanes64IR, e.as(args[0], lanes64IR), e.as(args[1], lanes64IR)), bytesIR)
		}

		state := e.intrinsic("llvm.aarch64.crypto."+substitute, bytesIR, args[0], value{bytesIR, "zeroinitializer"})
		if mix != "" {
			state = e.intrinsic("llvm.aarch64.crypto."+mix, bytesIR, state)
		}

		return e.op("xor "+state.typed()+", "+args[1].s, bytesIR)
	}
}

// inverseMixColumns writes InvMixColumns alone, on a key.
func inverseMixColumns(e *Emitter, args []value, _ string) value {
	if !e.onARM() {
		return e.as(e.intrinsic("llvm.x86.aesni.aesimc", lanes64IR, e.as(args[0], lanes64IR)), bytesIR)
	}

	return e.intrinsic("llvm.aarch64.crypto.aesimc", bytesIR, args[0])
}

// carryless returns the operation of a multiplication with no carries of
// lane a of the first vector and lane b of the second.
func carryless(a, b int) operation {
	return func(e *Emitter, args []value, _ string) value {
		if !e.onARM() {
			lanes := value{"i8", strconv.Itoa(a | b<<4)} // the lane of each, in the low bit of each half of a byte
			return e.intrinsic("llvm.x86.pclmulqdq", lanes64IR, args[0], args[1], lanes)
		}

		product := e.intrinsic("llvm.aarch64.neon.pmull64", bytesIR, e.lane(args[0], a), e.lane(args[1], b))
		return e.as(product, lanes64IR)
	}
}

// sha256FourRounds writes four rounds of SHA-256, on a state and four
// words with their constants added. arm64 gives each half of the state by
// an instruction of its own over the four. x86-64 has one that does two
// rounds and gives the half that held c, d, g and h, the other half being
// what this one was, so that two of them do four.
//
// Both of arm64's read the state as it was, and each writes over a half of
// it, so one half is copied. The copy is of the first, for the second
// instruction to read, and the first is written in place: the rounds wait
// on it, and take a tenth longer when it is the copy that is written, as
// LLVM would have it. The empty assembly is a copy LLVM cannot tell from
// another value, and so cannot undo.
func sha256FourRounds(e *Emitter, args []value, result string) value {
	first, second := e.extract(args[0], 0, lanes32IR), e.extract(args[0], 1, lanes32IR)
	if e.onARM() {
		before := e.op("call "+lanes32IR+" asm \"\", \"=w,0\"("+first.typed()+")", lanes32IR)
		one := e.intrinsic("llvm.aarch64.crypto.sha256h", lanes32IR, first, second, args[1])
		other := e.intrinsic("llvm.aarch64.crypto.sha256h2", lanes32IR, second, before, args[1])
		return e.structOf(result, one, other)
	}

	later := e.op("shufflevector "+args[1].typed()+", "+lanes32IR+" poison, <4 x i32> <i32 2, i32 3, i32 poison, i32 poison>", lanes32IR)
	second = e.intrinsic("llvm.x86.sha256rnds2", lanes32IR, second, first, args[1])
	first = e.intrinsic("llvm.x86.sha256rnds2", lanes32IR, first, second, later)
	return e.structOf(result, first, second)
}

// sha256Schedule writes the next four words of SHA-256's schedule from
// the sixteen before them, in two instructions; x86-64's leave to the
// program the sum of the words seven before each, the last three of the
// third vector and the first of the fourth.
func sha256Schedule(e *Emitter, args []value, _ string) value {
	if e.onARM() {
		begun := e.intrinsic("llvm.aarch64.crypto.sha256su0", lanes32IR, args[0], args[1])
		return e.intrinsic("llvm.aarch64.crypto.sha256su1", lanes32IR, begun, args[2], args[3])
	}

	begun := e.intrinsic("llvm.x86.sha256msg1", lanes32IR, args[0], args[1])
	seven := e.op("shufflevector "+args[2].typed()+", "+args[3].typed()+", <4 x i32> <i32 1, i32 2, i32 3, i32 4>", lanes32IR)
	begun = e.op("add "+begun.typed()+", "+seven.s, lanes32IR)
	return e.intrinsic("llvm.x86.sha256msg2", lanes32IR, begun, args[3])
}

// sha512TwoRounds writes two rounds of SHA-512, on a state of four
// vectors and two words with their constants added. The instructions take
// the words in the other order, and pairs that straddle two vectors of
// the state; the halves then move one place on.
func sha512TwoRounds(e *Emitter, args []value, result string) value {
	if !e.onARM() {
		return e.unreachable(result)
	}

	ab, cd := e.extract(args[0], 0, lanes64IR), e.extract(args[0], 1, lanes64IR)
	ef, gh := e.extract(args[0], 2, lanes64IR), e.extract(args[0], 3, lanes64IR)
	words := e.op("add "+e.straddle(args[1], args[1]).typed()+", "+gh.s, lanes64IR)
	sums := e.intrinsic("llvm.aarch64.crypto.sha512h", lanes64IR, words, e.straddle(ef, gh), e.straddle(cd, ef))
	first := e.intrinsic("llvm.aarch64.crypto.sha512h2", lanes64IR, sums, cd, ab)
	third := e.op("add "+cd.typed()+", "+sums.s, lanes64IR)
	return e.structOf(result, first, ab, third, ef)
}

// sha512Schedule writes the next two words of SHA-512's schedule, from
// the first, second, fifth, sixth and eighth of the vectors before them.
func sha512Schedule(e *Emitter, args []value, result string) value {
	if !e.onARM() {
		return e.unreachable(result)
	}

	begun := e.intrinsic("llvm.aarch64.crypto.sha512su0", lanes64IR, args[0], args[1])
	return e.intrinsic("llvm.aarch64.crypto.sha512su1", lanes64IR, begun, args[4], e.straddle(args[2], args[3]))
}

// crcStep returns the operation that takes width bits into a CRC, which
// is 32 bits, but for the 64-bit form widened to as many, as x86-64's
// takes and gives it. arm64 has an instruction for each of its two
// polynomials, name, whose CRC is always 32 bits, and which takes what is
// narrower than them widened; x86-64 has Castagnoli's alone.
func crcStep(name string, width int) operation {
	return func(e *Emitter, args []value, result string) value {
		crc, data := args[0], args[1]
		if !e.onARM() {
			return e.intrinsic("llvm.x86.sse42.crc32."+strconv.Itoa(max(width, 32))+"."+strconv.Itoa(width), result, crc, data)
		}

		switch {
		case width == 64:
			crc = e.op("trunc "+crc.typed()+" to i32", "i32")
		case width < 32:
			data = e.op("zext "+data.typed()+" to i32", "i32")
		}

		sum := e.intrinsic("llvm.aarch64."+name+crcLetters[width], "i32", crc, data)
		if width == 64 {
			return e.op("zext "+sum.typed()+" to "+result, result)
		}

		return sum
	}
}

// straddle writes the vector of a's second lane and b's first.
func (e *Emitter) straddle(a, b value) value {
	return e.op("shufflevector "+a.typed()+", "+b.typed()+", "+joinedLanes, lanes64IR)
}

// lane writes lane i of the vector v of two 64-bit lanes.
func (e *Emitter) lane(v value, i int) value {
	return e.op("extractelement "+v.typed()+", i64 "+strconv.Itoa(i), "i64")
}

// as writes the vector v read as typ, a vector of as many bits.
func (e *Emitter) as(v value, typ string) value {
	return e.op("bitcast "+v.typed()+" to "+typ, typ)
}

// structOf writes the struct of the IR type typ with the fields.
func (e *Emitter) structOf(typ string, fields ...value) value {
	built := value{typ, "poison"}
	for i, f := range fields {
		built = e.insert(built, f, i)
	}

	return built
}

// unreachable writes an operation the processor has no instructions for,
// where nothing reaches, since its proof is never given: it stops the
// program.
func (e *Emitter) unreachable(result string) value {
	e.declare("llvm.trap", "declare void @llvm.trap()")
	e.inst("call void @llvm.trap()")
	return value{result, "zeroinitializer"}
}

// intrinsic writes a call of LLVM's intrinsic name on args, which gives a
// value of the IR type result.
func (e *Emitter) intrinsic(name, result string, args ...value) value {
	params, given := make([]string, len(args)), make([]string, len(args))
	for i, a := range args {
		params[i], given[i] = a.typ, a.typed()
	}

	e.declare(name, "declare "+result+" @"+name+"("+strings.Join(params, ", ")+")")
	return e.op("call "+result+" @"+name+"("+strings.Join(given, ", ")+")", result)
}
