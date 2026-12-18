// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"strconv"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
)

// The details of the errors about values known to the compiler: a constant
// out of its type's range, an expression that is not constant, an index
// out of range, and an argument that does not match its format. The
// details of the borrows that may not be stored or sent are here too.

const (
	// constantRule is the reason why an expression is not constant.
	constantRule = "a constant is computed as the program is compiled, from numbers, text, true, false and other constants"

	// formatRule is the reason why a format is a literal or a constant.
	formatRule = "the compiler reads the format to check it against what is printed"
)

// unfitDetail returns the detail of a number, written as text, that is out
// of the range of the type t.
func unfitDetail(text string, t Type) *scanner.Detail {
	d := &scanner.Detail{Head: text + " does not fit in " + aType(t), Advice: "use a type that holds more, or another value"}
	if hasInfo(t, IsInteger) {
		least, most := intRange(t)
		d.Head += ", which holds " + least.String() + " to " + most.String()
	}

	return d
}

// fractionDetail returns the detail of a number, written as text, that has
// a fraction and is converted to the integer type t.
func fractionDetail(text string, t Type) *scanner.Detail {
	return &scanner.Detail{Head: text + " has a fraction, and " + aType(t) + " holds none", Advice: "write the whole number, or use an f64"}
}

// inconstantDetail returns the detail of an expression that is not
// constant, used where a constant is required. head is the headline.
func inconstantDetail(head string) *scanner.Detail {
	return &scanner.Detail{Head: head, Why: constantRule, Advice: "write its value, or make what asks for it a variable"}
}

// outsideDetail returns the detail of the index text, which is out of
// range for a value of type base. most is the greatest value allowed: the
// last index, or the length when the index is a bound of a slice
// expression.
func outsideDetail(text string, base Type, most int64) *scanner.Detail {
	d := &scanner.Detail{Head: "there is no index " + text + " in " + aType(base), Why: "an index begins at 0", Advice: "use an index it has"}
	a, ok := pointee(base).Underlying().(*Array)
	switch {
	case !ok:
	case most == a.len: // where a slice of it may end
		d.Head = aType(base) + " cannot be sliced at " + text
		d.Why, d.Advice = "it has "+strconv.FormatInt(most, 10)+" elements, so a slice of it goes from 0 to "+strconv.FormatInt(most, 10), "slice within it"
	default:
		d.Why = "its indexes go from 0 to " + strconv.FormatInt(most, 10)
	}

	return d
}

// formatDetail returns the detail of an argument that does not match its
// verb in a format. msg says which verb it is and what it takes.
func formatDetail(msg string) *scanner.Detail {
	return &scanner.Detail{Head: "the format " + msg, Advice: "write %v, which prints any value"}
}

// borrowingClosureDetail returns the detail of a closure that borrows and
// is used where it would outlive what it borrows. what names the closure
// and what it borrows, and how says what is done with it: stored,
// returned, spawned.
func borrowingClosureDetail(what, how string) *scanner.Detail {
	return &scanner.Detail{
		Head: what + " and cannot be " + how, Why: "it would outlive what it borrows", Advice: "give the closure a copy made before it, or what it needs as a parameter",
	}
}

// unborrowedDetail returns the detail of a borrow used where only an owned
// value is allowed. head is the headline, and why is the reason.
func unborrowedDetail(head, why string) *scanner.Detail {
	return &scanner.Detail{Head: head, Why: why, Advice: "give it the value itself, or a clone"}
}

// dropByHandDetail returns the detail of a program that reaches the Drop
// of x as a method. It shows the statement that drops x now.
func dropByHandDetail(x ast.Expr) *scanner.Detail {
	text := exprText(x)
	return &scanner.Detail{Head: "cannot call Drop by hand", Why: "it runs once, when " + text + " goes", Write: "_ = " + text + "  to drop it now"}
}

// temporaryArrayDetail returns the detail of a slice expression on e, an
// array that no variable holds.
func temporaryArrayDetail(e ast.Expr) *scanner.Detail {
	return &scanner.Detail{
		Head: "an array is sliced where a variable holds it, and none holds " + named(e), Of: writtenAs(e), Label: "dropped when the statement ends", Write: "array := " + writtenAs(e) + "  and slice array",
	}
}

// sharedForm returns a declaration of the package variable v that lets
// every task change it: a counter for an int, and a mutex for any other
// type.
func sharedForm(v *Var) string {
	if Identical(v.typ, Typ[Int]) {
		return "var " + v.name + " = sync.NewCounter(...)"
	}

	return "var " + v.name + " = sync.NewMutex(...)"
}
