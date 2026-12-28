// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
)

// The instructions a processor may lack, and the functions compiled for
// them. Package simd has a type for each set of instructions, a proof,
// whose value exists only where the processor was asked and has them
// (std/simd/aes.snello). A function that holds a proof, in a parameter,
// its receiver or a variable it captures, runs only where there is one,
// so it is compiled for the proof's instructions, in an attribute group
// that adds their feature to the target's; and there a method of the
// proof is written in place of its call, as the instructions it is.
//
// No function is marked to be inlined always for it. LLVM obeys that
// mark though the caller is compiled for fewer instructions, and would
// write one the processor may lack into a function that runs on any.
// Without the mark it writes a function only into callers compiled for
// every feature the function is.
const (
	aesInstructions instructionSet = 1 << iota

	// lanesIR is the IR type x86-64's AES intrinsics take the sixteen
	// bytes of a state or a key as.
	lanesIR = "<2 x i64>"
)

// proofs are the types of package simd whose value says the processor
// has a set of instructions, in the order their features are written.
var proofs = []proof{
	{"AES", aesInstructions, "aes", "+aes", "+aes"},
}

// instructionGroups is the number before the first group of a set of
// instructions: the group of the set s is numbered instructionGroups + s,
// past the module's own, 0, and the groups of hash/crc32's loops, which
// are numbered from 1 (crc.go).
var instructionGroups = len(crcGroups)

// aesOps are the instructions of AES, by the function of package simd
// that stands for each.
var aesOps = map[string]aesOp{
	"aesEncryptRound":      {amd64: "aesenc", substitute: "aese", mix: "aesmc"},
	"aesEncryptLastRound":  {amd64: "aesenclast", substitute: "aese"},
	"aesDecryptRound":      {amd64: "aesdec", substitute: "aesd", mix: "aesimc"},
	"aesDecryptLastRound":  {amd64: "aesdeclast", substitute: "aesd"},
	"aesInverseMixColumns": {amd64: "aesimc", mix: "aesimc"},
}

// An aesOp is an instruction of AES as each processor has it: x86-64's
// one; and arm64's two, the one that adds a key, moves the rows and
// substitutes the bytes, and the one that mixes the columns, either
// empty when the operation has no such step.
type aesOp struct {
	amd64      string
	substitute string
	mix        string
}

// An instructionSet is a set of instructions a processor may lack, a
// bit for each proof's.
type instructionSet uint8

// A proof is what the backend knows of a type of package simd that says
// the processor has a set of instructions: its name; the set; the prefix
// of the package's functions without a body that are its methods'
// instructions, aesEncryptRound the method EncryptRound's; and the
// feature the instructions are to LLVM on x86-64 and on arm64.
type proof struct {
	name   string
	set    instructionSet
	prefix string
	amd64  string
	arm64  string
}

// proofOf returns the proof the named type n is, if it is one.
func proofOf(n *types.Named) (proof, bool) {
	obj := n.Obj()
	if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != types.SimdPath {
		return proof{}, false
	}

	for _, p := range proofs {
		if p.name == obj.Name() {
			return p, true
		}
	}

	return proof{}, false
}

// proven returns the instructions a function that holds a value of each
// of vars is compiled for: those of a proof, of a borrow of one, and of
// a struct with either among its fields, at any depth. An option, a slice,
// a map and an enum may hold no value, so what they hold says nothing.
func (e *Emitter) proven(vars []*types.Var) instructionSet {
	var set instructionSet
	for _, v := range vars {
		set |= e.proves(v.Type())
	}

	return set
}

// provenBy returns the instructions the variables a closure captures
// prove, as proven does of a function's parameters.
func (e *Emitter) provenBy(captured []types.Capture) instructionSet {
	var set instructionSet
	for _, c := range captured {
		set |= e.proves(c.Var.Type())
	}

	return set
}

// proves returns the instructions a value of type t proves.
func (e *Emitter) proves(t types.Type) instructionSet {
	e.walked = e.walked[:0]
	return e.provenWithin(t)
}

// provenWithin is proves for t, a part of the type being walked. A
// struct is walked once, however many parts reach it, since one may
// borrow its own type and the walk would not end; what it proves is
// counted where it was first met. A type parameter is looked up as it is
// met, rather than the whole type written again with the instance's
// arguments for each function.
func (e *Emitter) provenWithin(t types.Type) instructionSet {
	switch t := t.(type) {
	case *types.Ref:
		return e.provenWithin(t.Elem())
	case *types.TypeParam:
		if arg := e.sub(t); arg != types.Type(t) {
			return e.provenWithin(arg)
		}
	case *types.Named:
		if p, ok := proofOf(t); ok {
			return p.set
		}

		s, ok := t.Underlying().(*types.Struct)
		if !ok || slices.Contains(e.walked, t) {
			return 0
		}

		e.walked = append(e.walked, t)
		var set instructionSet
		for i := range s.NumFields() {
			set |= e.provenWithin(s.Field(i).Type())
		}

		return set
	}

	return 0
}

// instructionAttrs returns the reference to the attribute group of a
// function compiled for set, the module's own for none, and notes that
// the module needs the group.
func (e *Emitter) instructionAttrs(set instructionSet) string {
	features := set.features(hostArch(e.cfg.Arch))
	if features == "" {
		return funcAttrs
	}

	group := " #" + strconv.Itoa(instructionGroups+int(set))
	e.features[group] = features
	return group
}

// features returns the features of LLVM's the instructions of set are
// on the processor arch, as the target's features list writes them.
func (set instructionSet) features(arch string) string {
	if set == 0 {
		return ""
	}

	var features []string
	for _, p := range proofs {
		if set&p.set == 0 {
			continue
		}

		if arch == platform.ARM64 {
			features = append(features, p.arm64)
		} else {
			features = append(features, p.amd64)
		}
	}

	return strings.Join(features, ",")
}

// proofCall writes a call of a method of a proof in place, as the
// instructions it is, when the function being written is compiled for
// them; or reports that the call is to be written as any other.
func (e *Emitter) proofCall(x *ast.CallExpr, sel *ast.SelectorExpr, recv *types.Named, sig *types.Signature) (value, bool) {
	p, ok := proofOf(recv)
	if !ok || e.fn.instructions&p.set == 0 {
		return unit, false
	}

	op, ok := aesOps[p.prefix+sel.Sel.Name]
	if !ok {
		return unit, false // a method that is no instruction
	}

	_, values := e.callOperands(sel.X, x.Args, false, sig)
	return e.aesCall(op, values[1:]), true // the proof itself is asked for nothing
}

// aesCall writes the instruction of AES op on args, the state and the
// round's key, or a key alone. The two processors split a round
// differently: x86-64's adds the round's key last, as the function does,
// and arm64's adds a key first. So arm64's is given a key of zeros and
// the round's own is added after it, which LLVM joins to the next
// round's instruction in place of the zeros.
func (e *Emitter) aesCall(op aesOp, args []value) value {
	if hostArch(e.cfg.Arch) != platform.ARM64 {
		return e.op("bitcast "+e.bytesCall("llvm.x86.aesni."+op.amd64, lanesIR, args).typed()+" to "+bytesIR, bytesIR)
	}

	state := args[0]
	if op.substitute != "" {
		state = e.bytesCall("llvm.aarch64.crypto."+op.substitute, bytesIR, []value{state, {bytesIR, "zeroinitializer"}})
	}

	if op.mix != "" {
		state = e.bytesCall("llvm.aarch64.crypto."+op.mix, bytesIR, []value{state})
	}

	if op.substitute == "" {
		return state // no round, and so no key to add
	}

	return e.op("xor "+state.typed()+", "+args[1].s, bytesIR)
}

// bytesCall writes a call of the intrinsic name on vectors of sixteen
// bytes, each given as the IR type of the same width lanes, which the
// intrinsic returns too.
func (e *Emitter) bytesCall(name, lanes string, args []value) value {
	params, given := make([]string, len(args)), make([]string, len(args))
	for i, a := range args {
		if lanes != bytesIR {
			a = e.op("bitcast "+a.typed()+" to "+lanes, lanes)
		}

		params[i], given[i] = lanes, a.typed()
	}

	e.declare(name, "declare "+lanes+" @"+name+"("+strings.Join(params, ", ")+")")
	return e.op("call "+lanes+" @"+name+"("+strings.Join(given, ", ")+")", lanes)
}
