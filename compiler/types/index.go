// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"fmt"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/token"
)

// The index operator traits give a struct or an enum the index
// expression: Index and IndexMut as a place, c[k] the element their
// methods lend, and Lookup and LookupMut as an option, c[k] what Get
// and GetMut lend (design note 00).

// indexArgs is what an index trait written with the wrong count of type
// arguments, or none, is told after its name.
const indexArgs = " takes two type arguments, the key's type and the element's"

// isIndexTrait reports whether tr is the declaration of one of the four
// index traits.
func isIndexTrait(tr *Trait) bool {
	switch tr {
	case IndexTrait, IndexMutTrait, LookupTrait, LookupMutTrait:
		return true
	}

	return false
}

// indexTraitIn returns the first index trait listed reaches, itself or
// one it refines, or nil.
func indexTraitIn(listed *Trait) *Trait {
	for t := range listed.lineage() {
		if t != nil && isIndexTrait(t.origin()) {
			return t
		}
	}

	return nil
}

// checkIndexArgs refuses an instance of IndexMut or LookupMut whose
// element is a borrow, as the mut V its method lends would be a mut of
// a borrow, which is no type; pos is the element's argument.
func (c *Checker) checkIndexArgs(tr *Trait, targs []Type, pos token.Pos) bool {
	if (tr == IndexMutTrait || tr == LookupMutTrait) && isBorrow(targs[1]) {
		c.errorf(pos, "cannot write mut of a borrow type: "+tr.obj.name+" lends mut "+targs[1].String()+"; write the type it borrows")
		return false
	}

	return true
}

// checkIndexForms refuses a list that gives both forms of the index
// expression, a place through Index and an option through Lookup,
// listed or refined: c[k] would mean two things. who and verb name what
// lists them for the message, and it reports whether it refused.
func (c *Checker) checkIndexForms(listed []*Trait, pos token.Pos, who, verb string) bool {
	var place, option bool
	for _, l := range listed {
		if l == nil {
			continue
		}

		for t := range l.lineage() {
			if t == nil {
				continue
			}

			switch t.origin() {
			case IndexTrait:
				place = true
			case LookupTrait:
				option = true
			}
		}
	}

	if place && option {
		c.errorf(pos, who+" "+verb+" Index and Lookup: a type is indexed as a place or as an option, not both; keep the place form when every key has an element, and the option form when a key may have none")
		return true
	}

	return false
}

// An indexCall is c[k] through an index trait as the checker found it:
// the call of the read method it was checked as, and what its uses
// decided.
type indexCall struct {
	call        *ast.CallExpr // c.Index(k) or c.Get(k), with the key checked as its argument
	read, write *Func         // the methods; write is nil when the type implements only the read trait
	container   Type          // the type of c, for the messages
	option      bool          // the option form: c[k] is what Get lends, not a place
	constant    bool          // c is a constant, which the write method's mut receiver cannot be
	mut         bool          // a use changes the element or lends it mut, which the write method serves
}

// indexMethods returns the methods c[k] calls on a c of type t, the
// read one and the write one, nil when t implements only the read
// trait, and whether t is indexed as an option; read is nil when t
// implements neither form. A type parameter has them from its bounds,
// a trait value from its trait.
func indexMethods(t Type) (read, write *Func, option bool) {
	implements := func(decl *Trait) bool {
		switch t := t.(type) {
		case *Named:
			return t.ImplementsDecl(decl)
		case *TypeParam:
			for _, b := range t.bounds {
				if b != nil && b.RefinesDecl(decl) {
					return true
				}
			}
		case *Trait:
			return t.RefinesDecl(decl)
		}

		return false
	}

	method := func(name string) *Func {
		switch t := t.(type) {
		case *Named:
			return t.Method(name)
		case *TypeParam:
			return t.boundMethod(name)
		case *Trait:
			fn, _ := t.valueMethod(name)
			return fn
		}

		return nil
	}

	writeTrait, readName, writeName := IndexMutTrait, "Index", "IndexMut"
	if !implements(IndexTrait) {
		if !implements(LookupTrait) {
			return nil, nil, false
		}

		writeTrait, readName, writeName, option = LookupMutTrait, "Get", "GetMut", true
	}

	read = method(readName)
	if implements(writeTrait) {
		write = method(writeName)
	}

	return read, write, option
}

// readMode returns the mode a read of e, whose operand has mode m,
// lends with. An element an index trait lends, or a part of one, is
// typed mut, since a use may change it through the write method; a
// match, an if that binds, ?? and ? only read it, through the read
// method, which lends ref, so they lend ref. A change is written mut
// e, which lends through the write method.
func (c *Checker) readMode(e ast.Expr, m mode) mode {
	if m != mutBorrowed {
		return m
	}

	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			if _, ok := c.indexed[x]; ok {
				return borrowed
			}

			e = x.X
		default:
			return m
		}
	}
}

// traitIndex checks c[k] where c, whose operand is x, has a type that
// implements an index trait: as the call of the read method, the key
// its argument, giving the element, a place reached through the borrow
// the method lends, or the option form's borrow. It reports false for a
// type that implements neither form.
func (c *Checker) traitIndex(e *ast.IndexExpr, x operand) (operand, bool) {
	base, m := deref(x)
	read, write, option := indexMethods(base)
	if read == nil {
		return operand{}, false
	}

	sel := &ast.SelectorExpr{X: e.X, Sel: &ast.Ident{Name: read.name}} // no position: no file spells the method's name here
	call := &ast.CallExpr{Fun: sel, Lparen: e.Lbrack, Args: []ast.Expr{e.Index}, Indexed: true}
	sig := read.typ.(*Signature)
	c.args(call, sig)
	c.passBorrows(call, read, sig)
	c.recordHideEdge(call, read, sig)
	if n, ok := receiverBase(sig.recv.typ).(*Named); ok && n.orig != nil {
		c.recordCall(n.orig.tparams, n.targs, e.Lbrack, n.obj.name) // the method is an instance's, made per type argument
	}

	if c.indexed == nil {
		c.indexed = make(map[*ast.IndexExpr]*indexCall)
	}

	c.indexed[e] = &indexCall{call: call, read: read, write: write, container: base, option: option, constant: c.unchangeable(e.X, x)}
	if option {
		return operand{value, sig.results, nil, nil}, true
	}

	mode := mutBorrowed // the write method's, should a use change the element; a use that only reads it calls the read one
	switch m {
	case borrowed:
		mode = borrowed
	case value: // the element of a value the expression makes, or of a constant, is no place, as a slice's is
		mode = value
	}

	lent, ok := sig.results.(*Ref)
	if !ok {
		return invalidOperand, true // the implementation is refused for it where it is declared
	}

	return operand{mode, lent.elem, nil, nil}, true
}

// indexWrite marks each c[k] through an index trait in the place e,
// which a use changes or lends mut, to call the write method: the
// place's own index, and those it is reached through up to a borrow,
// through which a place changes without its holder changing. It
// reports false after refusing a type that implements only the read
// trait, or one indexed as an option, whose c[k] is no place; refused
// says what the use could not do, a format the message fills with the
// text of named, the expression the use names.
func (c *Checker) indexWrite(e ast.Expr, refused string, named ast.Expr) bool {
	for {
		switch x := unparen(e).(type) {
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			if ix := c.indexed[x]; ix != nil {
				switch {
				case ix.option:
					c.errorf(x.Pos(), fmt.Sprintf(refused, exprText(named))+": "+ix.container.String()+" lends an option; write if v := mut "+exprText(x)+" { *v = x }")
					return false
				case ix.write == nil:
					c.errorf(x.Pos(), fmt.Sprintf(refused, exprText(named))+": "+ix.container.String()+" implements "+indexTraitName(ix, false)+" and not "+indexTraitName(ix, true)+"; "+c.indexWriteAdvice(ix))
					return false
				case ix.constant:
					c.errorf(x.Pos(), ix.write.name+" lends its receiver mut, which "+needsPlace(x.X))
					return false
				}

				ix.mut = true
			}

			e = x.X
		case *ast.UnaryExpr:
			if x.Op != token.MUL { // *p: what an owned pointer holds changes with its holder, which a borrow stops below
				return true
			}

			e = x.X
		default:
			return true
		}

		if isBorrow(c.info.Types[e]) {
			return true
		}
	}
}

// optionPlace refuses e as a place an assignment writes when it is c[k]
// indexed as an option, which is the borrow Get lends and no place, and
// reports whether it did, before the assignment's types are compared;
// refused says what the use could not do, a format filled with e's text.
func (c *Checker) optionPlace(e ast.Expr, refused string) bool {
	return c.optionIndex(e) != nil && !c.indexWrite(e, refused, e)
}

// optionIndex returns the c[k] through an index trait that e is when it
// is indexed as an option, or nil.
func (c *Checker) optionIndex(e ast.Expr) *indexCall {
	if x, ok := unparen(e).(*ast.IndexExpr); ok {
		if ix := c.indexed[x]; ix != nil && ix.option {
			return ix
		}
	}

	return nil
}

// indexTraitName names the read or the write trait of c[k]'s form.
func indexTraitName(ix *indexCall, write bool) string {
	switch {
	case ix.option && write:
		return "LookupMut"
	case ix.option:
		return "Lookup"
	case write:
		return "IndexMut"
	}

	return "Index"
}

// indexWriteAdvice says what to do about a type indexed through its read
// trait alone, where a use writes: a type the package declares lists the
// write trait, a type parameter is bounded by it, and for any other type,
// which the program cannot change, another is used.
func (c *Checker) indexWriteAdvice(ix *indexCall) string {
	read, write := indexTraitName(ix, false), indexTraitName(ix, true)
	switch t := pointee(ix.container).(type) {
	case *TypeParam:
		return "bound " + t.String() + " by " + write
	case *Named:
		if t.obj.pkg == c.pkg {
			return "list " + write + ", which refines " + read + ", and write its method"
		}
	}

	return "use a type that implements " + write
}

// lendIndex checks ref c[k] and mut c[k] where c[k] is indexed as an
// option: the borrow is the option the method lends, ref c[k] what Get
// lends and mut c[k] what GetMut lends, which changes c; take and
// replace, which need a place, are refused.
func (c *Checker) lendIndex(e *ast.UnaryExpr, ix *indexCall, x operand, forBuiltin bool) operand {
	text := exprText(e.X)
	container := ix.call.Fun.(*ast.SelectorExpr).X
	switch {
	case e.Op == token.REF:
		return x
	case forBuiltin:
		c.errorf(e.X.Pos(), "cannot lend "+text+" as a place: "+ix.container.String()+" lends an option; write if v := mut "+text+" { ... }")
		return invalidOperand
	case ix.write == nil:
		c.errorf(e.X.Pos(), "cannot borrow "+text+" as mut: "+ix.container.String()+" implements Lookup and not LookupMut; "+c.indexWriteAdvice(ix))
		return invalidOperand
	case ix.constant:
		c.errorf(e.X.Pos(), ix.write.name+" lends its receiver mut, which "+needsPlace(container))
		return invalidOperand
	case !c.indexWrite(container, "cannot borrow %s as mut", e.X):
		return invalidOperand
	}

	ix.mut = true
	return operand{value, ix.write.typ.(*Signature).results, nil, nil}
}

// rewriteIndexes replaces each c[k] under n checked through an index
// trait with the call of the method its uses chose, *c.Index(k) or
// *c.IndexMut(k) for a place and c.Get(k) or c.GetMut(k) for an option,
// before the move and borrow passes, so that they and the backend see
// the call and the borrow it lends.
func (c *Checker) rewriteIndexes(n ast.Node) {
	ast.Rewrite(n, func(x ast.Expr) ast.Expr {
		if u, ok := x.(*ast.UnaryExpr); ok && (u.Op == token.REF || u.Op == token.MUT) {
			if call, ok := ast.Unparen(u.X).(*ast.CallExpr); ok && call.Indexed { // ref c[k] or mut c[k] of the option form, rewritten below: the call's result is the borrow
				return call
			}
		}

		e, ok := x.(*ast.IndexExpr)
		if !ok {
			return x
		}

		ix := c.indexed[e]
		if ix == nil {
			return x
		}

		fn := ix.read
		if ix.mut {
			fn = ix.write
		}

		sig := fn.typ.(*Signature)
		sel := ix.call.Fun.(*ast.SelectorExpr)
		sel.X, ix.call.Args[0] = e.X, e.Index // as rewritten under e
		sel.Sel.Name = fn.name
		c.recordUse(sel.Sel, fn)
		c.recordType(sel, sig)
		c.recordType(ix.call, sig.results)
		if ix.option {
			return ix.call
		}

		star := &ast.UnaryExpr{OpPos: e.Pos(), Op: token.MUL, X: ix.call}
		c.recordType(star, c.info.Types[e])
		return star
	})
}
