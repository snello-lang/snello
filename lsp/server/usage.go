// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package server

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/std"
)

// stdStamp is the stamp of a file of the compiler's own copy of the
// standard library, which never changes while the server runs.
const stdStamp = "std"

// exportedName is a name any package may use, to ask which packages may
// name what a file declares.
const exportedName = "X"

// blankName is the name that declares nothing.
const blankName = "_"

// A symbolKey names a declaration a lens is over, in terms an edit above
// it does not change: the file it is in, by the name a check gives it,
// and its name there, Rect.Area for a method and Shape.Area for a
// trait's.
type symbolKey struct {
	file, name string
}

// declaredKind says what a declaration is.
type declaredKind int

const (
	declaredFunction declaredKind = iota
	declaredMethod
	declaredType
	declaredTrait
	declaredTraitMethod
	declaredValue // a constant or a variable
)

// A declared is a declaration of a file: its name, as a symbolKey has
// it, its kind, and the stretch of its own name, as offsets.
type declared struct {
	name       string
	kind       declaredKind
	start, end int
}

// A fileFacts is what the count of references reads of a file, kept
// until its text changes: the names among its tokens, the paths it
// imports, and what it declares, in order and by the offset of each
// name.
type fileFacts struct {
	stamp    string
	names    map[string]bool
	imports  []string
	declared []declared
	byOffset map[int]int // an index into declared
}

// A usage is what the checks of one package say of the declarations it
// uses, kept until a file of the package changes or one it imports is
// saved: how many names refer to each, the types and methods that
// implement each trait and each trait's method, and the traits that
// refine each trait.
type usage struct {
	stamp        string
	references   map[symbolKey]int
	implementors map[symbolKey][]symbolKey
	refiners     map[symbolKey][]symbolKey
}

// An imports is the packages of the workspace's modules, and by a
// package's directory those that import it.
type imports struct {
	packages   []string
	importedBy map[string][]string
}

// factsOf returns the facts of the file a check names name, read again
// only when its text changed; nil for a file that does not read.
func (s *Server) factsOf(name string) *fileFacts {
	stamp, read := stdStamp, std.Sources.ReadFile
	if filepath.IsAbs(name) {
		stamp, read = s.stampOf(name), s.read
	}

	if f := s.facts[name]; f != nil && f.stamp == stamp && stamp != "" {
		return f
	}

	src, err := read(name)
	if err != nil {
		return nil
	}

	f := &fileFacts{stamp: stamp, names: namesIn(name, src), imports: importsOf(name, src), declared: declarations(name, src), byOffset: make(map[int]int)}
	for i, d := range f.declared {
		f.byOffset[d.start] = i
	}

	s.facts[name] = f
	return f
}

// symbolOf returns the symbolKey of the object of key, and what declares
// it; false for one no lens is over, a local or a field.
func (s *Server) symbolOf(key objectKey) (symbolKey, declared, bool) {
	if strings.HasPrefix(key.file, languageFile) {
		return symbolKey{}, declared{}, false
	}

	f := s.factsOf(key.file)
	if f == nil {
		return symbolKey{}, declared{}, false
	}

	i, ok := f.byOffset[key.offset]
	if !ok {
		return symbolKey{}, declared{}, false
	}

	return symbolKey{key.file, f.declared[i].name}, f.declared[i], true
}

// declaredAs returns the declaration of key, as its file has it now.
func (s *Server) declaredAs(key symbolKey) (declared, bool) {
	f := s.factsOf(key.file)
	if f == nil {
		return declared{}, false
	}

	i := slices.IndexFunc(f.declared, func(d declared) bool { return d.name == key.name })
	if i < 0 {
		return declared{}, false
	}

	return f.declared[i], true
}

// usageOf returns the usage of the package in dir, or nil when it has to
// be checked: it never was, or a file of it changed since.
func (s *Server) usageOf(dir string) *usage {
	if u := s.usages[dir]; u != nil && u.stamp == s.packageStamp(dir) {
		return u
	}

	return nil
}

// countUsage keeps the usage of the package in dir, from a check of it
// for every platform its files differ for. While a file of it does not
// parse, what the files name is not known, and the counts of the last
// check that knew are kept, so that they do not fall to nothing as a
// line is typed.
func (s *Server) countUsage(dir string) {
	views, whole := s.usageViews(dir)
	if last := s.usages[dir]; !whole && last != nil {
		last.stamp = s.packageStamp(dir)
		return
	}

	u := &usage{
		stamp:        s.packageStamp(dir),
		references:   make(map[symbolKey]int),
		implementors: make(map[symbolKey][]symbolKey),
		refiners:     make(map[symbolKey][]symbolKey),
	}

	seen := make(map[use]bool)
	for _, v := range views {
		s.countView(u, v, seen)
	}

	s.usages[dir] = u
}

// usageViews returns the views a package's usage is counted from, one
// check for each platform its files differ for, and whether every file
// is typed in them: the host's is the one the last round of checks left
// of a package with an open document, and any other is made here.
func (s *Server) usageViews(dir string) ([]*view, bool) {
	var all []*view
	whole := true
	for _, t := range targetsOf(dir) {
		if t == platform.Host() {
			if views := s.keptViews(dir); views != nil {
				all = append(all, views...)
				continue
			}
		}

		_, views := s.checks(dir, nil, t, importer.Place{})
		for _, v := range views {
			own := ownFiles(dir, v)
			for _, f := range own {
				whole = whole && v.typed(f)
			}

			v.trim(own)
			all = append(all, v)
		}
	}

	return all, whole && len(all) > 0
}

// keptViews returns the views the last round of checks left of the files
// of dir the host's build and its tests take, each once; nil when a file
// has none, or one of another text, as a file that does not parse has.
func (s *Server) keptViews(dir string) []*view {
	var views []*view
	for _, path := range hostFiles(dir) {
		v := s.views[path]
		if v == nil || !v.typed(v.byPath[path]) {
			return nil
		}

		src, err := s.read(path)
		if err != nil {
			return nil
		}

		if checked, err := v.source(v.byPath[path].Name()); err != nil || !bytes.Equal(checked, src) {
			return nil
		}

		if !slices.Contains(views, v) {
			views = append(views, v)
		}
	}

	return views
}

// countView adds the names of one check to a usage, each once: a name is
// counted as textDocument/references lists it, its declaration left out.
func (s *Server) countView(u *usage, v *view, seen map[use]bool) {
	v.each(func(id *ast.Ident, o types.Object, decl bool) {
		key, ok := v.keyOf(o)
		if !ok {
			return
		}

		file := v.fileOf(id.NamePos)
		start := file.Offset(id.NamePos)
		if decl && key.offset == start && key.file == file.Name() {
			s.countTraits(u, v, o)
			return
		}

		at := use{path: file.Name(), start: start, key: key}
		if seen[at] {
			return
		}

		seen[at] = true
		if symbol, _, ok := s.symbolOf(key); ok {
			u.references[symbol]++
		}
	})
}

// countTraits records the traits the type o declares implements, and its
// methods that answer theirs; or those the trait it declares refines.
func (s *Server) countTraits(u *usage, v *view, o types.Object) {
	tn, ok := o.(*types.TypeName)
	if !ok {
		return
	}

	self, _, ok := s.objectSymbol(v, tn)
	if !ok {
		return
	}

	switch t := tn.Type().(type) {
	case *types.Trait:
		for _, r := range t.Refined() {
			if key, _, ok := s.objectSymbol(v, r.Obj()); ok {
				add(u.refiners, key, self)
			}
		}
	case *types.Named:
		for _, listed := range t.Impls() {
			for _, tr := range append([]*types.Trait{listed}, listed.Refined()...) {
				key, _, ok := s.objectSymbol(v, tr.Obj())
				if !ok {
					continue
				}

				add(u.implementors, key, self)
				for _, m := range tr.OwnMethods() {
					s.countMethod(u, v, m, t.Method(m.Name()))
				}
			}
		}
	}
}

// countMethod records that a type answers the trait's method m with own,
// when own is another declaration than m, whose body is a default.
func (s *Server) countMethod(u *usage, v *view, m, own *types.Func) {
	if own == nil {
		return
	}

	of, _, ok := s.objectSymbol(v, m)
	by, _, found := s.objectSymbol(v, own)
	if ok && found && of != by {
		add(u.implementors, of, by)
	}
}

// objectSymbol returns the symbolKey of an object of a view.
func (s *Server) objectSymbol(v *view, o types.Object) (symbolKey, declared, bool) {
	key, ok := v.keyOf(o)
	if !ok {
		return symbolKey{}, declared{}, false
	}

	return s.symbolOf(key)
}

// packageStamp names the text of every file of the package in dir, for
// any platform, read once for the messages handled together.
func (s *Server) packageStamp(dir string) string {
	if stamp, ok := s.stamps[dir]; ok {
		return stamp
	}

	var b strings.Builder
	for _, path := range importer.PackageFiles(dir) {
		b.WriteString(path)
		b.WriteByte(newline)
		b.WriteString(s.stampOf(path))
		b.WriteByte(newline)
	}

	s.stamps[dir] = b.String()
	return s.stamps[dir]
}

// packagesNaming returns the packages whose files have the declaration
// of key among their names, of those that can name it, sorted.
func (s *Server) packagesNaming(key symbolKey) []string {
	name := lastName(key.name)
	if s.imported == nil {
		s.imported = s.importsNow()
	}

	dirs := searchedIn(s.imported.packages, s.imported.importedBy, objectKey{file: key.file}, name, "")
	if ast.IsExported(name) {
		for path := range s.byPath { // one that imports it since it was last saved
			if dir := filepath.Dir(path); !slices.Contains(dirs, dir) {
				if _, copied := stdCopyOf(dir); !copied {
					dirs = append(dirs, dir)
				}
			}
		}
	}

	dirs = slices.DeleteFunc(dirs, func(dir string) bool {
		return !slices.ContainsFunc(importer.PackageFiles(dir), func(path string) bool {
			f := s.factsOf(path)
			return f != nil && f.names[name]
		})
	})

	slices.Sort(dirs)
	return dirs
}

// importsNow returns the workspace's packages and who imports each, as
// importGraph does, from the facts of their files.
func (s *Server) importsNow() *imports {
	packages, importedBy := s.graphFrom(func(path string) []string {
		if f := s.factsOf(path); f != nil {
			return f.imports
		}

		return nil
	})

	return &imports{packages, importedBy}
}

// outdate forgets the usage of every package that imports the one the
// file at path is in, directly or through another, since what a name of
// theirs refers to may have changed with it. It is asked as a file is
// saved and not as it is typed in, so that a count of another package's
// is the one of the last save.
func (s *Server) outdate(path string) {
	if path == "" {
		return
	}

	if s.imported == nil {
		s.imported = s.importsNow()
	}

	own := filepath.Dir(path)
	for _, dir := range searchedIn(s.imported.packages, s.imported.importedBy, objectKey{file: path}, exportedName, "") {
		if dir != own {
			delete(s.usages, dir)
		}
	}

	s.imported, s.libraries = nil, nil
}

// referencesTo returns how many names refer to the declaration of key,
// or the first package that has to be checked to know.
func (s *Server) referencesTo(key symbolKey) (count int, unchecked string) {
	for _, dir := range s.packagesNaming(key) {
		u := s.usageOf(dir)
		if u == nil {
			return 0, dir
		}

		count += u.references[key]
	}

	return count, ""
}

// implementorsOf returns the types that implement the trait of key, or
// the methods that answer the trait's method of key, in order, or the
// first package that has to be checked to know. A type that lists a
// trait refining it implements it too, and its package need not name it.
func (s *Server) implementorsOf(key symbolKey) (found []symbolKey, unchecked string) {
	name, _, _ := strings.Cut(key.name, memberSeparator)
	traits := []symbolKey{{key.file, name}}
	var dirs []string
	for i := 0; i < len(traits); i++ {
		for _, dir := range s.packagesNaming(traits[i]) {
			u := s.usageOf(dir)
			if u == nil {
				return nil, dir
			}

			for _, r := range u.refiners[traits[i]] {
				if !slices.Contains(traits, r) {
					traits = append(traits, r)
				}
			}

			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
				for _, by := range u.implementors[key] {
					if !slices.Contains(found, by) {
						found = append(found, by)
					}
				}
			}
		}
	}

	slices.SortFunc(found, compareSymbols)
	return found, ""
}

// compareSymbols orders symbols by file and then by name.
func compareSymbols(a, b symbolKey) int {
	if c := strings.Compare(a.file, b.file); c != 0 {
		return c
	}

	return strings.Compare(a.name, b.name)
}

// add adds v to the list of m under k, once.
func add(m map[symbolKey][]symbolKey, k, v symbolKey) {
	if !slices.Contains(m[k], v) {
		m[k] = append(m[k], v)
	}
}

// lastName returns the name a declaration is used by, Area of Rect.Area.
func lastName(name string) string {
	return name[strings.LastIndex(name, memberSeparator)+1:]
}

// namesIn returns the names among the tokens of src, the text of the
// file named path.
func namesIn(path string, src []byte) map[string]bool {
	names := make(map[string]bool)
	file := token.NewFile(path, len(src))
	var sc scanner.Scanner
	sc.Init(file, src, func(token.Position, string) {})
	for {
		_, tok, lit := sc.Scan()
		switch tok {
		case token.EOF:
			return names
		case token.IDENT:
			names[lit] = true
		}
	}
}

// declarations returns the functions, the types, the traits, the
// constants and the variables the file named path declares, src its
// text, with the methods and the functions of each type, in order, read
// from its syntax alone. The blank name declares nothing to refer to.
func declarations(path string, src []byte) []declared {
	file := token.NewFile(path, len(src))
	f, _ := parser.Parse(file, src)
	if f == nil {
		return nil
	}

	var found []declared
	add := func(owner string, name *ast.Ident, kind declaredKind) {
		if name == nil || name.Name == "" || name.Name == blankName {
			return
		}

		label := name.Name
		if owner != "" {
			label = owner + memberSeparator + label
		}

		at := file.Offset(name.NamePos)
		found = append(found, declared{label, kind, at, at + len(name.Name)})
	}

	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			kind := declaredFunction
			owner := ownerName(d)
			if owner != "" {
				kind = declaredMethod
			}

			add(owner, d.Name, kind)
		case *ast.TypeDecl:
			add("", d.Name, declaredType)
		case *ast.TraitDecl:
			add("", d.Name, declaredTrait)
			if d.Name != nil {
				for _, m := range d.Methods {
					add(d.Name.Name, m.Name, declaredTraitMethod)
				}
			}
		case *ast.VarDecl:
			for _, name := range d.Names {
				add("", name, declaredValue)
			}
		}
	}

	return found
}
