// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
)

// The details of the errors about names: one that is not defined or is
// declared twice, a field or method that a type does not have, a call with
// the wrong number of arguments, and an import that failed.

// sureLength is how long the name of a field or a method is for a fix to
// write it: one letter makes Set of Get, and changes a value that was read.
const sureLength = 4

// foreignNames maps names that are not part of Snello to the Snello name
// with the same meaning.
var foreignNames = map[string]string{
	"null": "None", "nullptr": "None", "undefined": "None", "error": "Error", "boolean": "bool", "String": "string", "str": "string",
	"float": "f64", "double": "f64", "float32": "f32", "float64": "f64", "integer": "int", "int8": "i8", "int16": "i16", "int32": "i32", "int64": "i64",
	"uint": "u64", "uint8": "u8", "uint16": "u16", "uint32": "u32", "uint64": "u64",
}

// A pathLister is an Importer that can list the import paths of the
// standard library.
type pathLister interface {
	StdPaths() []string // the path of every standard package
}

// ImportEdits returns the edits that add an import of the path p to file,
// whose syntax is f: in the order of the paths in its import block, as a
// line among several imports that stand alone, as a block made of the one
// import there is, or as a first import. A new line goes after the line of
// the import before it, so that a comment beside an import, or above it,
// stays with it. It returns nil when the package clause shares its line with
// a declaration or ends the file, and when the import block is not closed.
func ImportEdits(f *ast.File, file *token.File, p string) []scanner.Edit {
	quoted := strconv.Quote(p)
	specs, following := f.Imports, token.NoPos // following is the first thing after the imports
	if len(f.Decls) > 0 {
		following = f.Decls[0].Pos()
	}

	if i := slices.IndexFunc(specs, func(s *ast.ImportSpec) bool { return s.Lparen.IsValid() }); i >= 0 {
		block := specs[i].Lparen
		return importInto(slices.DeleteFunc(slices.Clone(specs), func(s *ast.ImportSpec) bool { return s.Lparen != block }), file, quoted)
	}

	if len(specs) == 0 { // on a line of its own after the package clause and its comment
		line, ok := lineAfter(file, f.Name.NamePos, following)
		if !ok {
			return nil
		}

		return []scanner.Edit{{Pos: line, New: "\nimport " + quoted + "\n"}}
	}

	if len(specs) == 1 {
		return blockOf(specs[0], file, quoted, following)
	}

	before := 0 // the import that the new one goes after: the first, when it comes before them all
	for i, spec := range specs {
		if sortsBefore(spec, quoted) {
			before = i
		}
	}

	if before+1 < len(specs) {
		following = specs[before+1].Import
	}

	return []scanner.Edit{addedAfter(specs[before], file, "import "+quoted, following)}
}

// blockOf returns the edits that make an import block of spec, which stands
// alone, and of the quoted path. following is what comes after spec.
func blockOf(spec *ast.ImportSpec, file *token.File, quoted string, following token.Pos) []scanner.Edit {
	old, at := importText(spec), file.Position(spec.Pos())
	line, ok := lineAfter(file, spec.Pos(), following)
	first := sortsBefore(spec, quoted)
	switch {
	case ok && first:
		return []scanner.Edit{{Pos: at, Old: old, New: "(\n\t" + old}, {Pos: line, New: "\t" + quoted + "\n)\n"}}
	case ok:
		return []scanner.Edit{{Pos: at, Old: old, New: "(\n\t" + quoted + "\n\t" + old}, {Pos: line, New: ")\n"}}
	case first:
		return []scanner.Edit{{Pos: at, Old: old, New: "(\n\t" + old + "\n\t" + quoted + "\n)"}}
	}

	return []scanner.Edit{{Pos: at, Old: old, New: "(\n\t" + quoted + "\n\t" + old + "\n)"}}
}

// importInto returns the edits that add the quoted path to the import block
// that holds specs, in the order of their paths. It returns nil when the
// block is not closed.
func importInto(specs []*ast.ImportSpec, file *token.File, quoted string) []scanner.Edit {
	if !specs[0].Rparen.IsValid() {
		return nil
	}

	after := slices.IndexFunc(specs, func(s *ast.ImportSpec) bool { return !sortsBefore(s, quoted) })
	switch after {
	case 0:
		if line, ok := lineAfter(file, specs[0].Lparen, specs[0].Pos()); ok {
			return []scanner.Edit{{Pos: line, New: indentOf(file, specs[0]) + quoted + "\n"}}
		}

		return []scanner.Edit{{Pos: file.Position(specs[0].Pos()), New: quoted + "; "}}
	case -1:
		return []scanner.Edit{addedAfter(specs[len(specs)-1], file, quoted, specs[0].Rparen)}
	}

	return []scanner.Edit{addedAfter(specs[after-1], file, quoted, specs[after].Pos())}
}

// addedAfter returns the edit that writes text after spec: on the line after
// its own, or after a semicolon when following, what comes next in the file,
// shares its line.
func addedAfter(spec *ast.ImportSpec, file *token.File, text string, following token.Pos) scanner.Edit {
	if line, ok := lineAfter(file, spec.Pos(), following); ok {
		return scanner.Edit{Pos: line, New: indentOf(file, spec) + text + "\n"}
	}

	old := importText(spec)
	return scanner.Edit{Pos: file.Position(spec.Pos()), Old: old, New: old + "; " + text}
}

// lineAfter returns the start of the line after the one of pos, and false
// when there is none or when following, unless it is NoPos, is on the line
// of pos too.
func lineAfter(file *token.File, pos, following token.Pos) (token.Position, bool) {
	line, lines := file.Position(pos).Line, file.Lines()
	if line >= len(lines) || following.IsValid() && file.Position(following).Line == line {
		return token.Position{}, false
	}

	return file.Position(file.Pos(lines[line])), true
}

// indentOf returns the spaces or the tab before spec, when it begins its
// line.
func indentOf(file *token.File, spec *ast.ImportSpec) string {
	switch {
	case !spec.Lparen.IsValid():
		return ""
	case file.Position(spec.Pos()).Column == 2 || file.Position(spec.Lparen).Line == file.Position(spec.Pos()).Line:
		return "\t"
	}

	return strings.Repeat(" ", file.Position(spec.Pos()).Column-1)
}

// sortsBefore reports whether the path of spec comes before the quoted path,
// whichever quotes spec is written in.
func sortsBefore(spec *ast.ImportSpec, quoted string) bool {
	return strings.Trim(spec.Path.Value, "`\"") < strings.Trim(quoted, "`\"")
}

// importText returns the text of an import: its path, after its name when it
// has one.
func importText(spec *ast.ImportSpec) string {
	if spec.Name == nil {
		return spec.Path.Value
	}

	return spec.Name.Name + " " + spec.Path.Value
}

// undefined reports that name is not defined. msg is the one-line message,
// and names are the names that could have been meant. The fixes replace
// name with a similar one, import the standard package of that name, or
// declare the variable. When the same message was already reported in this
// declaration, the new error is marked Told.
func (c *Checker) undefined(name *ast.Ident, msg string, names []string) {
	d := &scanner.Detail{Head: name.Name + " is not defined here", Of: name.Name}
	if first := c.toldOf(name, msg); first != nil { // what corrects the first use corrects this one
		for i := range first.Detail.Fixes {
			if f := &first.Detail.Fixes[i]; f.Renames != "" {
				f.Edits = append(f.Edits, c.rewrite(name, f.Renames))
			}
		}

		d.Told = true
		c.errorDetail(name.Pos(), msg, d)
		return
	}

	var outer ast.Node
	if path := c.around(name); len(path) > 1 {
		outer = path[len(path)-2]
	}

	near := nearest(name.Name, names)
	if sel, ok := outer.(*ast.SelectorExpr); ok && sel.Sel == name {
		d.Head = exprText(sel.X) + " has no " + name.Name
		d.Advice = "snello doc " + exprText(sel.X) + " lists what it has"
		d.Fixes = c.meant(d, name, near)
		c.errorDetail(name.Pos(), msg, d)
		return
	}

	meant := foreignNames[name.Name]
	switch {
	case meant != "":
		d.Head = "there is no " + name.Name + ": it is " + meant + " here"
	case c.recv != nil && (name.Name == "self" || name.Name == "this"):
		d.Head, meant = "a method's receiver has the name the method gives it, "+c.recv.name, c.recv.name
	default:
		meant = near
	}

	d.Fixes = c.meant(d, name, meant)
	if meant == "" {
		d.Write = missingForm(outer, name)
	}

	switch outer := outer.(type) {
	case *ast.SelectorExpr:
		c.tellImport(d, name)
	case *ast.NamedType:
		if outer.Pkg == name {
			c.tellImport(d, name)
		}
	case *ast.AssignStmt:
		if outer.Tok == token.ASSIGN && len(outer.Lhs) == 1 && outer.Lhs[0] == ast.Expr(name) {
			d.Head, d.Write = name.Name+" does not exist yet", ""
			d.Label = "= gives a new value to a variable there is"
			d.Fixes = append(d.Fixes, scanner.Fix{Say: "declare it here", Edits: []scanner.Edit{{Pos: c.position(outer.TokPos), Old: token.ASSIGN.String(), New: token.DEFINE.String()}}})
		}
	}

	c.errorDetail(name.Pos(), msg, d)
}

// meant returns the fix that writes with in place of name, and asks about
// it in the advice of d. When nothing in the declaration has that name, it
// writes with at every use there. Otherwise some uses may be of a parameter
// or a variable, so only the ones that the checker finds undefined are
// added, as it meets them. It returns nil when with is "", for a name that
// resembles no other.
func (c *Checker) meant(d *scanner.Detail, name *ast.Ident, with string) []scanner.Fix {
	if with == "" {
		return nil
	}

	d.Advice = "did you mean " + with + "?"
	edits := []scanner.Edit{c.rewrite(name, with)}
	if d := c.declarationAt(name); d != nil && !declares(d, name.Name) {
		for _, id := range bareUses(d, name.Name) {
			edits = append(edits, c.rewrite(id, with))
		}
	}

	return []scanner.Fix{{Say: "write " + with, Edits: edits, Renames: with}}
}

// toldOf returns the error that already reported msg in the top-level
// declaration that contains name, or nil.
func (c *Checker) toldOf(name *ast.Ident, msg string) *scanner.Error {
	own := c.declarationAt(name)
	if own == nil {
		return nil
	}

	i := slices.IndexFunc(c.errors, func(e *scanner.Error) bool {
		return e.Msg == msg && e.Detail != nil && !e.Detail.Told && c.contains(own, e.Pos)
	})

	if i < 0 {
		return nil
	}

	return c.errors[i]
}

// tellImport adds to d a fix that imports the standard package called
// name, for each one that exists.
func (c *Checker) tellImport(d *scanner.Detail, name *ast.Ident) {
	lister, ok := c.conf.Importer.(pathLister)
	if !ok {
		return
	}

	for _, p := range lister.StdPaths() {
		if path.Base(p) != name.Name {
			continue
		}

		d.Head, d.Label = name.Name+" is not imported", "a package of the standard library"
		d.Advice, d.Write = "import "+strconv.Quote(p), ""
		d.Fixes = append([]scanner.Fix{{Say: "import it", Edits: c.importing(name, p)}}, d.Fixes...)
	}
}

// importing returns the edits that add an import of the path p to the file
// that contains name.
func (c *Checker) importing(name *ast.Ident, p string) []scanner.Edit {
	for i, file := range c.files {
		if file.Holds(name.NamePos) {
			return ImportEdits(c.syntax[i], file, p)
		}
	}

	return nil
}

// memberDetail returns the detail of sel, a field or method that the type
// t does not have. x is the expression it was asked of, or nil when it was
// asked of the type itself.
func (c *Checker) memberDetail(x ast.Expr, sel *ast.Ident, t Type) *scanner.Detail {
	d := &scanner.Detail{Head: aType(pointee(t)) + " has no " + sel.Name, Of: sel.Name}
	var names []string
	switch u := pointee(t).(type) {
	case *Named:
		names = membersOf(u)
		if td := c.typeDeclared(u); td != nil {
			d.Marks = []scanner.Mark{c.markOf(td.Name.NamePos, u.obj.name+" is declared here")}
		}
	case *TypeParam:
		d.Head = "a " + u.String() + " may be any type, and not every one has " + sel.Name
		if len(u.bounds) > 0 {
			d.Head = "no bound of " + u.String() + " has " + sel.Name
		}

		d.Advice = "bound " + u.String() + " by a trait that declares " + sel.Name
	case *Option:
		d.Head = "this may be None, and an option has no " + sel.Name
		d.Advice = "take the value out first, with if value := ... { }, match or ??"
		d.Fixes = c.whenPresent(x)
		return d
	case *Result:
		d.Head = "this may be an Err, and a Result has no " + sel.Name
		d.Advice = "take the value out first, with ?, or with match"
		if x != nil {
			d.Fixes = []scanner.Fix{{Say: "pass the error on to the caller", Edits: []scanner.Edit{c.rewrite(x, writtenAs(x)+"?")}}}
		}

		return d
	}

	if near := nearest(sel.Name, names); near != "" {
		d.Advice = "did you mean " + near + "?"
		if len(near) >= sureLength {
			d.Fixes = []scanner.Fix{{Say: "write " + near, Edits: []scanner.Edit{c.rewrite(sel, near)}}}
		}
	}

	return d
}

// unknownFieldDetail returns the detail of key, which a literal of the
// struct t sets and t does not declare.
func (c *Checker) unknownFieldDetail(key *ast.Ident, t Type) *scanner.Detail {
	d := c.memberDetail(nil, key, t)
	d.Head = t.String() + " has no field " + key.Name
	return d
}

// countDetail returns the detail of the call e, whose number of arguments
// differs from the number sig takes. It marks the parameters that receive
// nothing, or the first argument too many.
func (c *Checker) countDetail(e *ast.CallExpr, sig *Signature) *scanner.Detail {
	who, fn := c.called(e)
	have, want := len(e.Args), sig.fixed()
	given := strconv.Itoa(have) + " are given"
	switch have {
	case 0:
		given = "none is given"
	case 1:
		given = "1 is given"
	}

	d := &scanner.Detail{Head: who + " takes " + plural(want, "argument") + ", and " + given}
	if want == 0 {
		d.Head = who + " takes no argument, and " + given
	}

	var decl *ast.FuncDecl
	if fn != nil {
		decl = c.declarationOf(fn)
	}

	if have > want {
		d.Marks = []scanner.Mark{c.markOn(e.Args[want], "one too many")}
		if decl != nil {
			d.Marks = append(d.Marks, c.markOf(decl.Name.NamePos, who+" is declared here"))
		}

		d.Advice = "give " + who + " " + plural(want, "argument")
		return d
	}

	var rest []string
	for i := have; i < want; i++ {
		rest = append(rest, "...")
		if decl == nil || i >= len(decl.Params) || decl.Params[i].Name == nil {
			continue
		}

		d.Marks = append(d.Marks, c.markParameter(decl.Params[i], decl.Params[i].Name.Name+" is given nothing"))
	}

	var args []string
	for _, a := range e.Args {
		args = append(args, named(a))
	}

	d.Write = exprText(e.Fun) + "(" + strings.Join(append(args, rest...), ", ") + ")"
	return d
}

// redeclaredDetail returns the detail of name, declared again in a scope
// where old already has that name.
func (c *Checker) redeclaredDetail(name *ast.Ident, old Object) *scanner.Detail {
	d := &scanner.Detail{Head: name.Name + " is declared twice", Of: name.Name, Label: "declared again here", Advice: "give one of them another name"}
	if old.Pos().IsValid() {
		d.Marks = []scanner.Mark{c.markOf(old.Pos(), "first declared here")}
	}

	return d
}

// noNewDetail returns the detail of s, a := whose names are all declared
// already.
func (c *Checker) noNewDetail(s *ast.AssignStmt) *scanner.Detail {
	d := &scanner.Detail{Head: ":= makes a variable, and every name on its left exists already", Of: token.DEFINE.String()}
	for _, lhs := range s.Lhs {
		id, ok := lhs.(*ast.Ident)
		if !ok {
			continue
		}

		if v := c.scope.Lookup(id.Name); v != nil && v.Pos().IsValid() {
			d.Marks = append(d.Marks, c.markOf(v.Pos(), "made here"))
		}
	}

	d.Fixes = []scanner.Fix{{Say: "give it a new value", Edits: []scanner.Edit{{Pos: c.position(s.TokPos), Old: token.DEFINE.String(), New: token.ASSIGN.String()}}}}
	return d
}

// variantOfDetail returns the detail of e, a name that the type t does not
// have. When it is a variant of t, as in Level.Low, the fix writes the
// variant alone.
func (c *Checker) variantOfDetail(e *ast.SelectorExpr, t Type) *scanner.Detail {
	en, ok := t.Underlying().(*Enum)
	if !ok {
		return c.memberDetail(nil, e.Sel, t)
	}

	for _, v := range en.variants {
		if v.name == e.Sel.Name {
			name := variantText(e, v)
			d := &scanner.Detail{Head: "a variant is written without its enum, " + name, Of: v.name, Label: "a variant of " + t.String(), Advice: "write " + name}
			if d.Fixes = c.asVariant(e, v); d.Fixes == nil {
				d.Advice += ", where nothing else has the same name"
			}

			return d
		}
	}

	d := c.memberDetail(nil, e.Sel, t)
	var names []string
	for _, v := range en.variants {
		names = append(names, v.name)
	}

	if near := nearest(e.Sel.Name, names); near != "" {
		d.Advice = "did you mean " + near + "?"
		d.Fixes = c.asVariant(e, en.variants[slices.Index(names, near)])
	}

	return d
}

// asVariant returns the fix that writes the variant v in place of e. It
// returns nil where the name alone means something else: a variable, or the
// variant of another enum.
func (c *Checker) asVariant(e *ast.SelectorExpr, v *Variant) []scanner.Fix {
	name := variantText(e, v)
	if name == v.name {
		_, obj := c.scope.LookupParent(name)
		if found, ok := obj.(*Variant); !ok || found != v && (!v.pos.IsValid() || found.pos != v.pos) {
			return nil
		}
	}

	return []scanner.Fix{{Say: "write " + name, Edits: []scanner.Edit{{Pos: c.position(e.X.Pos()), Old: writtenAs(e), New: name}}}}
}

// membersOf returns the names of n's fields and methods.
func membersOf(n *Named) []string {
	var names []string
	if st, ok := n.Underlying().(*Struct); ok {
		for _, f := range st.fields {
			names = append(names, f.name)
		}
	}

	for _, m := range n.methods {
		names = append(names, m.name)
	}

	return names
}

// missingForm returns the declaration that would define name: a function
// when outer calls it, a struct when outer uses it as a type, and a
// variable otherwise. It returns "" when name is a member of a package.
func missingForm(outer ast.Node, name *ast.Ident) string {
	switch outer := outer.(type) {
	case *ast.CallExpr:
		if outer.Fun == ast.Expr(name) {
			return "func " + name.Name + "(...) { ... }"
		}
	case *ast.NamedType:
		return "struct " + name.Name + " { ... }"
	case *ast.SelectorExpr:
		if outer.Sel == name {
			return ""
		}
	}

	return name.Name + " := ..."
}

// importDetail returns the detail of an import that failed with err
// because the package has errors of its own, or nil when it failed for
// another reason. Its Cause holds those errors, which are shown instead of
// this one.
func importDetail(err error) *scanner.Detail {
	var list scanner.ErrorList
	if !errors.As(err, &list) {
		return nil
	}

	head, _, _ := strings.Cut(err.Error(), ":\n")
	return &scanner.Detail{Head: head, Why: list[0].Error(), Advice: "mend the package first", Cause: list}
}

// declares reports whether a parameter, a variable or a pattern in d has
// the given name.
func declares(d ast.Decl, name string) bool {
	found := false
	has := func(e ast.Expr) {
		id, ok := e.(*ast.Ident)
		found = found || ok && id.Name == name
	}

	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Param:
			found = found || n.Name != nil && n.Name.Name == name
		case *ast.TypeParam:
			found = found || n.Name.Name == name
		case *ast.IdentPat:
			found = found || n.Name.Name == name
		case *ast.VarDecl:
			found = found || slices.ContainsFunc(n.Names, func(id *ast.Ident) bool { return id.Name == name })
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, lhs := range n.Lhs {
					has(lhs)
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				has(n.Key)
				has(n.Value)
			}
		case *ast.PartsElt:
			found = found || n.Var.Name == name
		case *ast.PartsPat:
			found = found || n.Var.Name == name
		}

		return !found
	})

	return found
}

// bareUses returns the identifiers in d that have the given name and stand
// alone: not as a member of something, x.name, nor as a field in a literal,
// {name: x}.
func bareUses(d ast.Decl, name string) []*ast.Ident {
	members := make(map[*ast.Ident]bool)
	var uses []*ast.Ident
	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr: // met before its member is
			members[n.Sel] = true
		case *ast.KeyValueExpr:
			if key, ok := n.Key.(*ast.Ident); ok {
				members[key] = true
			}
		case *ast.Ident:
			if n.Name == name && !members[n] {
				uses = append(uses, n)
			}
		}

		return true
	})

	return uses
}

// variantText returns how the variant v is written in place of e: Low for
// Level.Low, and io.NotExist for io.Kind.NotExist.
func variantText(e *ast.SelectorExpr, v *Variant) string {
	if enum, ok := unparen(e.X).(*ast.SelectorExpr); ok {
		return writtenAs(enum.X) + "." + v.name
	}

	return v.name
}
