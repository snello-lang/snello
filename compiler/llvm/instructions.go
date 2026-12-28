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
// them. The library has a type for each set of instructions, a proof,
// whose value exists only where the processor was asked and has them:
// package simd's for a program to use (std/simd/aes.snello), and
// hash/crc32's own. A function that holds a proof, in a parameter,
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
	carrylessInstructions
	sha256Instructions
	sha512Instructions
	sha3Instructions
	ieeeInstructions
	castagnoliInstructions
)

// crcPath is the import path of the package with proofs of its own, for
// the CRC instructions.
const crcPath = "hash/crc32"

// featureMark names the attribute that holds the features of a group of
// functions compiled for instructions the target may lack, until Targeted
// fills the group with the target's attributes and them (target.go).
const featureMark = "\"snello-features\""

// proofs are the types of the library whose value says the processor has
// a set of instructions, in the order their features are written.
var proofs = []proof{
	{types.SimdPath, "AES", aesInstructions, "aes", "+aes", "+aes"},
	{types.SimdPath, "CarrylessMultiply", carrylessInstructions, "carryless", "+pclmul", "+aes"},
	{types.SimdPath, "SHA256", sha256Instructions, "sha256", "+sha", "+sha2"},
	{types.SimdPath, "SHA512", sha512Instructions, "sha512", "", "+sha3"},
	{types.SimdPath, "SHA3", sha3Instructions, "sha3", "", "+sha3"},
	{crcPath, "ieee", ieeeInstructions, "ieee", "", "+crc"},
	{crcPath, "castagnoli", castagnoliInstructions, "castagnoli", "+sse4.2,+crc32", "+crc"}, // crc32 is a feature of its own beside SSE4.2, as clang's -msse4.2 names both
}

// An instructionSet is a set of instructions a processor may lack, a
// bit for each proof's.
type instructionSet uint8

// A proof is what the backend knows of a type of the library that says
// the processor has a set of instructions: its package's path and its
// name; the set; the prefix of the package's functions without a body
// that are its methods' instructions, aesEncryptRound the method
// EncryptRound's; and the feature the instructions are to LLVM on
// x86-64 and on arm64, or none where the processor has no such
// instructions.
type proof struct {
	path   string
	name   string
	set    instructionSet
	prefix string
	amd64  string
	arm64  string
}

// proofOf returns the proof the named type n is, if it is one.
func proofOf(n *types.Named) (proof, bool) {
	obj := n.Obj()
	if obj == nil || obj.Pkg() == nil {
		return proof{}, false
	}

	for _, p := range proofs {
		if p.name == obj.Name() && p.path == obj.Pkg().Path() {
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
// the module needs the group. The set is the group's number, the module's
// own being 0.
func (e *Emitter) instructionAttrs(set instructionSet) string {
	features := set.features(hostArch(e.cfg.Arch))
	if features == "" {
		return funcAttrs
	}

	group := " #" + strconv.Itoa(int(set))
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

		feature := p.amd64
		if arch == platform.ARM64 {
			feature = p.arm64
		}

		if feature != "" && !slices.Contains(features, feature) { // two sets may be one feature
			features = append(features, feature)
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

	op, ok := operations[p.path+"."+p.prefix+sel.Sel.Name]
	if !ok {
		return unit, false // a method that is no instruction
	}

	_, values := e.callOperands(sel.X, x.Args, false, sig)
	return op(e, values[1:], e.irType(e.typeOf(x), x.Pos())), true // the proof itself is asked for nothing
}
