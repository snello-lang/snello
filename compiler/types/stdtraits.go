// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import "github.com/snello-lang/snello/compiler/token"

// The binary operators a declared type can define, each through a
// standard trait with one method: a + b is a.Add(b). The method takes
// both operands by value, so a non-Copy operand moves into it, and
// returns Self. The right operand's type is Self unless the trait is
// listed with an argument, Mul<f64>. Unary minus is Neg, with no other
// operand. The comparisons are not operators here: == is Eq and the
// orderings go through Cmp.
var operators = [...]struct {
	op    token.Kind
	trait *Trait
	name  string
}{
	{token.ADD, AddTrait, "Add"},
	{token.SUB, SubTrait, "Sub"},
	{token.MUL, MulTrait, "Mul"},
	{token.QUO, DivTrait, "Div"},
	{token.REM, RemTrait, "Rem"},
}

// The standard traits have two kinds of implementors. The predeclared
// types implement them by structure: every number is Copy, Eq, Ord,
// Hash and Clone, a string all but Copy, and a composite of the
// predeclared kinds, a tuple, an array, an option, a slice, is what its
// parts are; a type declared over a predeclared one, type ID int, is
// what it is. A struct or enum implements one by listing it after impl,
// as it does any trait, and then either writes the trait's method or
// has it derived from its fields: Eq, Cmp, Hash and Clone can be written
// field by field whenever every field implements the trait, so a type
// that lists the trait and declares no method gets that one. Copy has
// no method and is the same check; a type with a Drop method is never
// Copy. Error's two are derived apart: Error() is the value as %v
// prints it, so every field must be printable, and Source() is None.
// An enum of comparable payloads is Eq and Hash by structure, as it
// has always compared with ==; a struct is only by listing them, as ==
// on a struct has always gone through a method. A map key must have
// both.

// pendingKey is a map key question asked before the declarations were
// resolved, answered by resolvePending.
type pendingKey struct {
	key Type
	pos token.Pos
}

// operatorOf returns the trait and method an operator calls on a value
// of a declared type: Add and "Add" for a binary +, Neg and "Neg" for
// a unary -; nil for an operator no trait defines.
func operatorOf(op token.Kind, unary bool) (*Trait, string) {
	if unary {
		if op == token.SUB {
			return NegTrait, "Neg"
		}

		return nil, ""
	}

	for _, o := range operators {
		if o.op == op {
			return o.trait, o.name
		}
	}

	return nil, ""
}

// binaryOperator reports whether tr is one of the binary operator
// traits, which take the other operand's type as an argument.
func binaryOperator(tr *Trait) bool {
	for _, o := range operators {
		if o.trait == tr {
			return true
		}
	}

	return false
}

// origin returns the bare operator trait an instance was made from, or
// t itself.
func (t *Trait) origin() *Trait {
	if t.orig != nil {
		return t.orig
	}

	return t
}

// operatorInstance returns the operator trait t with rhs as the type of the
// other operand, Mul<f64>: a trait of its own with the one method over
// rhs, made once per argument type in this check so that identity
// stays a pointer comparison. The receiver variable is the bare trait's
// own, shared on purpose: nothing changes a Var once made.
func (c *Checker) operatorInstance(t *Trait, rhs Type) *Trait {
	for _, inst := range c.instances {
		if inst.orig == t && Identical(inst.rhs, rhs) {
			return inst
		}
	}

	inst := newOperatorInstance(t, rhs)
	c.instances = append(c.instances, inst)
	return inst
}

// newOperatorInstance makes the operator trait t with rhs, the type of
// the other operand, in place of Self in its one method's parameter.
func newOperatorInstance(t *Trait, rhs Type) *Trait {
	want := t.required[0]
	sig := want.typ.(*Signature)
	inst := &Trait{obj: t.obj, self: t.self, standard: true, orig: t, rhs: rhs}
	inst.required = []*Func{NewFunc(token.NoPos, want.name, NewSignature(sig.recv, []*Var{NewVar(token.NoPos, "o", rhs)}, sig.results))}
	return inst
}

// rhsOf returns the type of the other operand of the operator trait tr
// for the implementing type self: the argument written, or self when
// the trait is listed bare, since Mul is Mul<Self>.
func rhsOf(tr *Trait, self Type) Type {
	if tr.rhs != nil {
		return tr.rhs
	}

	return self
}

// listsOperator reports whether the declared type n lists the operator
// trait tr with the same other operand: Mul<V> listed on V is Mul, and
// Mul listed on V is Mul<V>.
func listsOperator(n *Named, tr *Trait) bool {
	if tr.standard && binaryOperator(tr.origin()) {
		for _, listed := range n.Origin().impls {
			if listed != nil && listed.origin() == tr.origin() && Identical(rhsOf(listed, n), rhsOf(tr, n)) {
				return true
			}
		}
	}

	return false
}

// OperatorMethod returns the method an operator calls on a value of
// type t: the operator trait's method when a declared type lists the
// trait, with any other operand, or a type parameter is bounded by it;
// nil otherwise, and for the numbers and strings, whose operators are
// built in. The backend writes the call against it.
func OperatorMethod(t Type, op token.Kind, unary bool) *Func {
	switch t := t.(type) {
	case *Named:
		if tr, name := operatorOf(op, unary); tr != nil {
			for _, listed := range t.Origin().impls {
				if listed != nil && listed.origin() == tr {
					return t.Method(name)
				}
			}
		}
	case *TypeParam:
		if tr, name := operatorOf(op, unary); tr != nil {
			for _, b := range t.bounds {
				if b != nil && b.origin() == tr {
					return t.boundMethod(name)
				}
			}
		}
	}

	return nil
}

// standardImplements answers whether t implements the standard trait
// by structure, and whether that is the whole answer: a declared type
// listing the trait is decided by its impl list, like any trait.
func standardImplements(t Type, trait *Trait) (ok, decided bool) {
	switch trait.origin() {
	case CopyTrait:
		return IsCopy(t), true
	case SendTrait:
		return IsSend(t), true
	case WordTrait:
		return isWord(t), true
	case EqTrait:
		return comparable(t), true
	case HashTrait:
		return hashable(t), true
	case OrdTrait:
		return ordered(t), true
	case CloneTrait:
		return cloneable(t), true
	case AddTrait, SubTrait, MulTrait, DivTrait, RemTrait, NegTrait:
		if b, ok := t.(*Basic); ok {
			return basicOperator(b, trait), true
		}
	}

	return false, false // Drop, and a declared type for Error or an operator: by the impl list
}

// basicOperator reports whether the number or string b has the operator
// trait: a number has every operator with its own type on the right, a
// string has +.
func basicOperator(b *Basic, trait *Trait) bool {
	if trait.rhs != nil && !Identical(trait.rhs, b) {
		return false
	}

	return b.info&IsNumeric != 0 || b.kind == String && trait.origin() == AddTrait
}

// IsStringer reports whether fmt prints a value of type t with its
// String method, as Go's fmt prints a fmt.Stringer: a declared type
// that lists fmt's Stringer trait after impl, or a trait refining it, a
// type parameter bounded by one, or a trait value of one.
func IsStringer(t Type) bool {
	return listsFmtTrait(t, "Stringer")
}

// IsFormatter reports whether fmt prints a value of type t through its
// Format method, given the verb and a fmt.State: a declared type that
// lists fmt's Formatter trait after impl, or a trait refining it, a
// type parameter bounded by one, or a trait value of one. Format is
// called ahead of String or Error, whichever else the type lists.
func IsFormatter(t Type) bool {
	return listsFmtTrait(t, "Formatter")
}

// listsFmtTrait reports whether t lists, is bounded by or is the trait
// of fmt's named name, or one refining it.
func listsFmtTrait(t Type, name string) bool {
	switch t := t.(type) {
	case *Named:
		for _, tr := range t.Origin().impls {
			if tr != nil && refinesFmtTrait(tr, name) {
				return true
			}
		}
	case *TypeParam:
		for _, b := range t.bounds {
			if b != nil && refinesFmtTrait(b, name) {
				return true
			}
		}
	case *Trait:
		return refinesFmtTrait(t, name)
	}

	return false
}

// refinesFmtTrait reports whether t is fmt's trait of the given name,
// Stringer or Formatter, or refines it. The traits are declared by the
// library, so each is known by its name and package, not as a
// predeclared trait.
func refinesFmtTrait(t *Trait, name string) bool {
	if t.obj != nil && t.obj.name == name && t.obj.pkg != nil && t.obj.pkg.path == "fmt" {
		return true
	}

	for _, r := range t.refines {
		if r != nil && refinesFmtTrait(r, name) {
			return true
		}
	}

	return false
}

// PrintsAsText reports whether fmt prints a value of type t through a
// method of its own, String or Error, rather than by what it holds:
// the verbs that print text, %v, %s, %q, %x and %X, print what the
// method returns, as Go's fmt does for the verbs a string takes, and
// every other verb prints the value itself.
func PrintsAsText(t Type) bool {
	return IsStringer(t) || isErrorType(t)
}

// isErrorType reports whether a value of type t prints as its message:
// a declared type implementing Error, a type parameter bounded by it,
// or a trait value of a trait refining it.
func isErrorType(t Type) bool {
	switch t := t.(type) {
	case *Named:
		return t.Implements(ErrorTrait)
	case *TypeParam:
		return t.HasBound(ErrorTrait)
	case *Trait:
		return t.Refines(ErrorTrait)
	}

	return false
}

// ordered reports whether a value of type t has Cmp: numbers and
// strings do, a declared type that lists Ord, and a type declared over
// an ordered one.
func ordered(t Type) bool {
	switch u := t.(type) {
	case *Basic:
		return u.info&(IsNumeric|IsString) != 0
	case *Named:
		return u.Implements(OrdTrait) || !composite(u) && ordered(u.Underlying())
	}

	return false
}

// cloneable reports whether a value of type t has Clone: every
// predeclared type and composite of them does, with the owned memory
// copied, except a borrow, which has nothing of its own to copy; a
// channel handle clones to another handle on the same channel, and a
// function value copies, as it is Copy. A declared type does when it
// lists Clone, or is declared over a type that clones.
func cloneable(t Type) bool {
	switch u := t.(type) {
	case *Basic:
		return u.kind != Invalid && u.kind != Any && u.kind != Never
	case *Chan, *Signature:
		return true
	case *Pointer:
		return cloneable(u.elem)
	case *Slice:
		return cloneable(u.elem)
	case *Array:
		return cloneable(u.elem)
	case *Option:
		return cloneable(u.elem)
	case *Result:
		return cloneable(u.val) && cloneable(u.err)
	case *Map:
		return cloneable(u.key) && cloneable(u.value)
	case *Tuple:
		for _, e := range u.elems {
			if !cloneable(e) {
				return false
			}
		}

		return true
	case *Named:
		return u.Implements(CloneTrait) || !composite(u) && cloneable(u.Underlying())
	}

	return false
}

// offersClone reports whether a message that refuses to move a value of
// type t may offer its Clone in place of the value: a type that lists
// NoCopy, declared over one that clones, has a Clone it did not ask for,
// and is offered only one it lists.
func offersClone(t Type) bool {
	if n, ok := t.(*Named); ok && n.Implements(NoCopyTrait) && !n.Implements(CloneTrait) {
		return false
	}

	return cloneable(t)
}

// composite reports whether the declared type is a struct or an enum,
// the declarations that can list traits; any other declared type is
// what its underlying type is.
func composite(n *Named) bool {
	switch n.Underlying().(type) {
	case *Struct, *Enum:
		return true
	}

	return false
}

// derivable reports whether a type listing the standard trait without
// its methods gets them from its fields, or, for Error, from its
// printed form.
func derivable(tr *Trait) bool {
	switch tr {
	case CopyTrait, EqTrait, OrdTrait, HashTrait, CloneTrait, ErrorTrait:
		return true
	}

	return false
}

// deriveListed gives the declared type n the methods of the standard
// trait listed, and of the traits it refines, that n did not declare,
// written from its fields; the first refused derivation is reported,
// once, since the refined traits' derivations fail on the same field.
func (c *Checker) deriveListed(n *Named, listed *Trait, pos token.Pos) {
	refused := ""
	for tr := range listed.lineage() {
		msg := deriveMethod(n, listed, tr)
		if refused == "" {
			refused = msg
		}
	}

	if refused != "" {
		c.errorf(pos, refused)
	}

	if listed.origin() == HashTrait {
		eq, hash := n.Method("Eq"), n.Method("Hash")
		if eq != nil && hash != nil && eq.derived != hash.derived { // equal values must hash alike, which the compiler promises only for the pair it wrote
			c.errorf(pos, n.obj.name+" writes one of Eq and Hash and derives the other: write both or neither, since equal values must hash alike")
		}
	}
}

// deriveMethod gives the declared type n the methods of the standard
// trait tr it listed, or reached through listed, without declaring
// them: written from the fields, when every field implements the
// trait, or for Error from the printed form. It returns the message
// refusing the derivation, at the first field that does not implement
// the trait, or "". The methods are added either way, so that a refused
// derivation is reported once, not again as a missing method. A type
// that wrote a method keeps it, checked as any method is.
func deriveMethod(n *Named, listed, tr *Trait) string {
	if !derivable(tr) {
		return ""
	}

	derived := false
	for _, want := range tr.required { // one method, or Error's two
		if n.Method(want.name) != nil {
			continue
		}

		fn := substFunc(want, map[*TypeParam]Type{tr.self: n})
		fn.derived = true
		n.AddMethod(fn)
		derived = true
	}

	if tr != CopyTrait && !derived {
		return ""
	}

	reason := ""
	switch {
	case tr == ErrorTrait && n.Method("Error").derived:
		reason = unprintable(n) // the message is the printed form; a derived Source alone asks nothing of the fields
	case tr == ErrorTrait:
	case tr == CopyTrait:
		reason = notCopy(n)
	default:
		reason = undeserved(n, tr)
	}

	if reason == "" {
		return ""
	}

	if tr != listed {
		reason += ", required by " + listed.obj.name
	}

	return n.obj.name + " does not implement " + tr.obj.name + ": " + reason + "; " + derivedAdvice(n, tr)
}

// derivedAdvice says what to do about the trait tr, which the compiler
// cannot write for n. A type keeps a method it writes itself, so the
// method is written by hand; Copy has none, and is left out. Eq and Hash
// are written together by a type that lists both, since equal values must
// hash alike.
func derivedAdvice(n *Named, tr *Trait) string {
	switch {
	case tr == CopyTrait:
		return "leave Copy out"
	case tr == ErrorTrait:
		return "write Error(), or keep that value out of the error"
	case (tr == EqTrait || tr == HashTrait) && n.Implements(EqTrait) && n.Implements(HashTrait):
		return "write the methods of Eq and Hash by hand, or give the field another type"
	}

	return "write the method of " + tr.obj.name + " by hand, or give the field another type"
}

// notCopy returns why the declared type n is not Copy: the trait it
// lists that keeps it from being, or its first part that is not Copy, or
// "" when it is.
func notCopy(n *Named) string {
	switch {
	case n.Implements(DropTrait):
		return "it implements Drop"
	case n.Implements(NoCopyTrait):
		return "it implements NoCopy"
	}

	return undeserved(n, CopyTrait)
}

// undeserved returns why the fields of n do not give it the standard
// trait tr: the first field whose type does not implement it, or "".
func undeserved(n *Named, tr *Trait) string {
	switch u := n.Underlying().(type) {
	case *Struct:
		for _, f := range u.fields {
			if !implements(f.typ, tr) {
				return "field " + f.name + " has type " + f.typ.String() + ", which is not " + tr.obj.name
			}
		}
	case *Enum:
		for _, v := range u.variants {
			for _, f := range v.fields {
				if !implements(f.typ, tr) {
					return "variant " + v.name + " has a field of type " + f.typ.String() + ", which is not " + tr.obj.name
				}
			}
		}
	}

	return ""
}

// unprintable returns why the derived Error() of n cannot print it:
// the first field whose type fmt does not print, or "".
func unprintable(n *Named) string {
	switch u := n.Underlying().(type) {
	case *Struct:
		for _, f := range u.fields {
			if !printable(f.typ, nil) {
				return "field " + f.name + " has type " + f.typ.String() + ", which cannot be printed"
			}
		}
	case *Enum:
		for _, v := range u.variants {
			for _, f := range v.fields {
				if !printable(f.typ, nil) {
					return "variant " + v.name + " has a field of type " + f.typ.String() + ", which cannot be printed"
				}
			}
		}
	}

	return ""
}

// printable reports whether fmt prints a value of type t: anything but
// a function, a channel, or a trait value of a trait that is none of
// Error, fmt.Stringer and fmt.Formatter, looking through composites and
// declared types; seen cuts a type that holds itself through a
// pointer. A type
// parameter is printable here: the declaration is checked once, not
// its instances, so an instance over a function or a channel is
// refused by the backend when it prints, not by the checker.
func printable(t Type, seen map[*Named]bool) bool {
	switch u := t.(type) {
	case *Signature, *Chan:
		return false
	case *Trait:
		return u.Refines(ErrorTrait) || IsStringer(u) || IsFormatter(u)
	case *Pointer:
		return printable(u.elem, seen)
	case *Ref:
		return printable(u.elem, seen)
	case *Option:
		return printable(u.elem, seen)
	case *Slice:
		return printable(u.elem, seen)
	case *Array:
		return printable(u.elem, seen)
	case *Result:
		return printable(u.val, seen) && printable(u.err, seen)
	case *Map:
		return printable(u.key, seen) && printable(u.value, seen)
	case *Tuple:
		for _, e := range u.elems {
			if !printable(e, seen) {
				return false
			}
		}
	case *Named:
		if seen[u] || u.Implements(ErrorTrait) || IsStringer(u) || IsFormatter(u) {
			return true
		}

		if seen == nil {
			seen = make(map[*Named]bool)
		}

		seen[u] = true
		return printable(u.Underlying(), seen)
	case *Struct:
		for _, f := range u.fields {
			if !printable(f.typ, seen) {
				return false
			}
		}
	case *Enum:
		for _, v := range u.variants {
			for _, f := range v.fields {
				if !printable(f.typ, seen) {
					return false
				}
			}
		}
	}

	return true
}

// keyable reports whether a value of type key may be a map key: it
// must implement Hash, and so Eq, which every comparable predeclared
// type does by structure; a trait value never is one, whatever its
// trait refines, since the map could not call its Hash. Before the
// declarations are resolved the question waits, since an enum's
// payloads are not known yet.
func (c *Checker) keyable(key Type, pos token.Pos) bool {
	if !c.declared {
		c.pendingKeys = append(c.pendingKeys, pendingKey{key, pos})
		return true
	}

	if _, isTrait := key.(*Trait); isTrait {
		c.errorf(pos, key.String()+" cannot be a map key: a trait value cannot be one")
		return false
	}

	if implements(key, HashTrait) {
		return true
	}

	c.errorDetail(pos, key.String()+" cannot be a map key: it does not implement Hash", c.unlistedDetail(key, HashTrait, aType(key)+" cannot be a map's key: it has no Hash, which finds a key"))
	return false
}
