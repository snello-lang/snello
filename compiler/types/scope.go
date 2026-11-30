// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package types

import (
	"maps"
	"slices"
)

// A Scope maps names to objects and has a parent scope: the universe,
// then the package, then each file, function and block. An imported
// package's scope may be filled the first time it is looked into
// (LazyPackage), and may read each declaration the first time its name
// is looked up, knowing every name it declares (lazyScope).
type Scope struct {
	parent *Scope
	elems  map[string]Object
	lazy   *lazyScope // an imported package's, read as it is looked into
}

// A lazyScope is how an imported package's scope is read: fill reads it
// the first time it is looked into, and find then reads the object of a
// name of names, every name it declares, sorted, the first time the
// name is looked up.
type lazyScope struct {
	fill  func()
	names []string
	find  func(name string) Object
}

// NewScope returns an empty scope inside parent.
func NewScope(parent *Scope) *Scope {
	return &Scope{parent: parent}
}

// Parent returns the enclosing scope, or nil for the universe.
func (s *Scope) Parent() *Scope { return s.parent }

// Lookup returns the object declared in this scope under name, or nil.
func (s *Scope) Lookup(name string) Object {
	s.filled()
	if obj := s.elems[name]; obj != nil || s.lazy == nil || s.lazy.find == nil {
		return obj
	}

	return s.lazy.find(name)
}

// LookupParent finds name in this scope or the nearest enclosing one and
// returns that scope and the object, or nil and nil.
func (s *Scope) LookupParent(name string) (*Scope, Object) {
	for ; s != nil; s = s.parent {
		if obj := s.Lookup(name); obj != nil {
			return s, obj
		}
	}

	return nil, nil
}

// Insert adds obj to the scope under its name and returns nil, or
// returns the object already declared under that name and changes
// nothing, so the caller can report both positions.
func (s *Scope) Insert(obj Object) Object {
	if old := s.Lookup(obj.Name()); old != nil {
		return old
	}

	s.set(obj)
	return nil
}

// Len returns the number of objects declared in this scope.
func (s *Scope) Len() int {
	s.filled()
	if s.lazy != nil && s.lazy.find != nil {
		return len(s.lazy.names)
	}

	return len(s.elems)
}

// Names returns the names this scope declares, sorted.
func (s *Scope) Names() []string {
	s.filled()
	if s.lazy != nil && s.lazy.find != nil {
		return slices.Clone(s.lazy.names)
	}

	return slices.Sorted(maps.Keys(s.elems))
}

// Held returns the names whose objects the scope holds already, sorted,
// reading none: of a package whose declarations are read as they are
// looked up, those something looked up or named, which are all a
// program can reach of it.
func (s *Scope) Held() []string { return slices.Sorted(maps.Keys(s.elems)) }

// Visible returns the objects visible in this scope: its own and those
// of each enclosing scope, the innermost first, each scope's by name,
// and a name an inner scope declares hides an outer one's.
func (s *Scope) Visible() []Object {
	var objs []Object
	seen := make(map[string]bool)
	for ; s != nil; s = s.parent {
		for _, name := range s.Names() {
			if !seen[name] {
				seen[name] = true
				objs = append(objs, s.Lookup(name))
			}
		}
	}

	return objs
}

// filled fills the scope the first time it is looked into, once: fill
// is cleared before it runs, so that what it inserts fills nothing.
func (s *Scope) filled() {
	if s.lazy != nil && s.lazy.fill != nil {
		fill := s.lazy.fill
		s.lazy.fill = nil
		fill()
	}
}

// set puts obj in the scope under its name.
func (s *Scope) set(obj Object) {
	if s.elems == nil {
		s.elems = make(map[string]Object)
	}

	s.elems[obj.Name()] = obj
}
