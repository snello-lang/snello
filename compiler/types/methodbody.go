// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"errors"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The functions of the package builtin that are the bodies of predeclared
// methods, written in Snello in std/builtin, by the name each has there:
// the searches of a string's bytes and of a byte slice's, and what is
// made of them, the counts, the splits and the replacements. builtin
// imports simd, math/bits and unicode/utf8, and no package of those
// three, nor one they import, may call these methods. BuiltinPath is
// the package the bodies are in, and BuiltinDoc its file that documents
// the predeclared names, which is never compiled; the package's other
// files are, and a program's import of it is refused.
const (
	BodyStringIndexByte     = "stringIndexByte"     // a string's IndexByte
	BodyStringLastIndexByte = "stringLastIndexByte" // a string's LastIndexByte
	BodyStringIndex         = "stringIndex"         // a string's Index, and the search of its SplitOnce
	BodyStringLastIndex     = "stringLastIndex"     // a string's LastIndex
	BodyStringContains      = "stringContains"      // a string's Contains
	BodyStringCount         = "stringCount"         // a string's Count
	BodyStringReplace       = "stringReplace"       // a string's Replace, and ReplaceAll with every occurrence
	BodyStringSplit         = "stringSplit"         // a string's Split
	BodyStringSplitN        = "stringSplitN"        // a string's SplitN, SplitAfter and SplitAfterN
	BodyIndexByte           = "indexByte"           // a byte slice's Index of one element
	BodyFind                = "find"                // a byte slice's Find, and the search of its SplitOnce
	BodyFindLast            = "findLast"            // a byte slice's FindLast
	BodyCount               = "count"               // a byte slice's Count
	BodySplit               = "split"               // a byte slice's Split
	BodySplitN              = "splitN"              // a byte slice's SplitN, SplitAfter and SplitAfterN

	BuiltinPath = "builtin"
	BuiltinDoc  = "builtin.snello"

	// elementIndex is the one method of a slice of any element that has a
	// body when the element is a byte, so that a slice of a type
	// parameter may call it in an instance.
	elementIndex = "Index"
)

// stringBodies and byteBodies are the bodies of a string's methods and of
// a byte slice's, by the method's name.
var (
	stringBodies = map[string]string{
		"IndexByte":     BodyStringIndexByte,
		"LastIndexByte": BodyStringLastIndexByte,
		"Index":         BodyStringIndex,
		"LastIndex":     BodyStringLastIndex,
		"Contains":      BodyStringContains,
		"Count":         BodyStringCount,
		"Replace":       BodyStringReplace,
		"ReplaceAll":    BodyStringReplace,
		"Split":         BodyStringSplit,
		"SplitN":        BodyStringSplitN,
		"SplitAfter":    BodyStringSplitN,
		"SplitAfterN":   BodyStringSplitN,
		"SplitOnce":     BodyStringIndex, // the offset, which the backend makes the two views of
	}
	byteBodies = map[string]string{
		elementIndex:  BodyIndexByte,
		"Find":        BodyFind,
		"FindLast":    BodyFindLast,
		"Count":       BodyCount,
		"Split":       BodySplit,
		"SplitN":      BodySplitN,
		"SplitAfter":  BodySplitN,
		"SplitAfterN": BodySplitN,
		"SplitOnce":   BodyFind, // the offset, which the backend makes the two views of
	}
)

// BodyOf is the function of builtin a call of the predeclared method name
// on a value of type recv calls, or "" for one the backend writes itself
// and for a recv that is no value's type.
func BodyOf(recv Type, name string) string {
	if recv == nil {
		return ""
	}

	switch t := pointee(recv).Underlying().(type) {
	case *Basic:
		if t.kind == String {
			return stringBodies[name]
		}
	case *Slice:
		if ByteEqual(t.elem) {
			return byteBodies[name]
		}
	}

	return ""
}

// ByteEqual reports whether two values of the element type t are equal
// when their one byte is: u8 and i8, and a type declared over one that
// writes no Eq of its own. A borrow of a byte is an address, and is not.
func ByteEqual(t Type) bool {
	if n, ok := t.(*Named); ok {
		if fn := n.Method("Eq"); fn != nil && !fn.Derived() {
			return false
		}
	}

	b, ok := t.Underlying().(*Basic)
	return ok && (b.kind == Uint8 || b.kind == Int8)
}

// BodySite calls need with each function of builtin the call x makes the
// code a backend writes call: the body of the predeclared method it
// calls, and for Index on a slice of a type parameter the byte search,
// which the instance of a byte calls. A method, a field or a package's
// member the program declares is no predeclared method, and needs none.
func BodySite(info *Info, x *ast.CallExpr, need func(name string)) {
	sel, ok := unparen(x.Fun).(*ast.SelectorExpr)
	if !ok || info.Uses[sel.Sel] != nil {
		return
	}

	recv := info.Types[sel.X]
	if name := BodyOf(recv, sel.Sel.Name); name != "" {
		need(name)
	} else if byteInInstance(recv, sel.Sel.Name) {
		need(BodyIndexByte)
	}
}

// byteInInstance reports whether the predeclared method name, called on
// a value of type recv, has a body only in some instance of the function
// it is in: Index on a slice whose element holds a type parameter, T or
// a type declared over it, Wrap<T>, which a byte may stand for.
func byteInInstance(recv Type, name string) bool {
	if recv == nil || name != elementIndex {
		return false
	}

	sl, ok := pointee(recv).Underlying().(*Slice)
	if !ok {
		return false
	}

	return holdsTypeParam(sl.elem)
}

// loadBodies loads the package builtin, whose functions are the bodies
// of the predeclared methods a call at pos names, once a check, as a
// spawn loads task: a program that calls none reads nothing of it.
// builtin itself loads nothing, nor does a check without an importer;
// an importer without the package, a test's, is passed over.
func (c *Checker) loadBodies(pos token.Pos) {
	if c.bodiesLoaded || c.conf.Importer == nil || c.pkg.path == BuiltinPath {
		return
	}

	c.bodiesLoaded = true
	if _, err := c.conf.Importer.Import(BuiltinPath); err != nil && !errors.Is(err, ErrNoPackage) {
		c.errorf(pos, err.Error())
	}
}
