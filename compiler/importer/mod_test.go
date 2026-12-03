// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/scanner"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/compiler/version"
)

// TestModFile reads module files: what a require line gives, a file of
// its module line alone marking the root, the module's name, and the
// message for each kind of bad line.
func TestModFile(t *testing.T) {
	dir := filepath.FromSlash("/m")
	abs, err := filepath.Abs(filepath.FromSlash("/abs/other")) // with the volume an absolute path has on Windows
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		src      string
		requires []Require
		err      string
	}{
		{"", nil, ""},
		{"// the app\n\nrequire dep ../dep // a library beside it\nrequire other " + abs + "\n", []Require{{Name: "dep", Dir: filepath.Join(dir, "..", "dep")}, {Name: "other", Dir: abs}}, ""},
		{"module app\n", nil, ""},
		{"module app // the name\nrequire dep ../dep\n", []Require{{Name: "dep", Dir: filepath.Join(dir, "..", "dep")}}, ""},
		{"module example.com/app\n", nil, `snello.mod:1: a module's name is one element, and "example.com/app" has a /: it names the module's root`},
		{"module\n", nil, "snello.mod:1: module needs one name, module NAME"},
		{"module a b\n", nil, "snello.mod:1: module needs one name, module NAME"},
		{"module a\nmodule b\n", nil, "snello.mod:2: a second module line"},
		{"module strings\n", nil, "snello.mod:1: strings is a standard package"},
		{"module ./a\n", nil, `snello.mod:1: malformed import path "./a": a relative path; name the package by its directory under the module`},
		{"module my~app\n", nil, `snello.mod:1: malformed import path "my~app": invalid character '~'`},
		{"module geo_test\n", nil, `snello.mod:1: a module's name does not end in _test, which names a package's external tests, and "geo_test" does`},
		{"module app\nrequire app ../app\n", nil, "snello.mod:2: require app: the module's own name, which names its root"},
		{"require app https://example.com/app 0.1.0\nmodule app\n", nil, "snello.mod:1: require app: the module's own name, which names its root"},
		{"require dep\n", nil, "snello.mod:1: require needs a name and a directory, or a name, a repository's URL and a version"},
		{"require re https://example.com/re 0.2.0 // a comment after a URL\n", []Require{{Name: "re", URL: "https://example.com/re", Version: "0.2.0"}}, ""},
		{"require dep ../dep// no space before the comment, which is part of the word\n", nil, "snello.mod:1: require needs a name and a directory, or a name, a repository's URL and a version"},
		{"require re example.com/re 0.2.0\n", nil, `snello.mod:1: a repository is named by its URL, https://host/path, and "example.com/re" has no scheme git fetches from: https, ssh or file`},
		{"require re https:// 0.2.0\n", nil, `snello.mod:1: a repository is named by its URL, https://host/path, and "https://" names no host`},
		{"require re https://example.com/re v0.2.0\n", nil, `snello.mod:1: malformed version "v0.2.0": a version is MAJOR.MINOR.PATCH, with no build metadata, and names the tag vMAJOR.MINOR.PATCH`},
		{"require re https://example.com/re 0.2.0+build\n", nil, `snello.mod:1: malformed version "0.2.0+build": a version is MAJOR.MINOR.PATCH, with no build metadata, and names the tag vMAJOR.MINOR.PATCH`},
		{"require re https://../../escaped/x 0.2.0\n", nil, `has an empty, . or .. element in its path`},
		{"require re https://Example.com/re 0.2.0\n", nil, `has a host in upper case: write it in lower case`},
		{"require re https://example.com/re/ 0.2.0\n", nil, `ends with /: write it without`},
		{"require re https://user:secret@example.com/re 0.2.0\n", nil, `carries a password, which snello.lock would show: let git's credentials hold it`},
		{"require re https://example.com/r\u00e9 0.2.0\n", nil, `holds a space, a control character or a character outside ASCII`},
		{"require re file://host/srv/re 0.2.0\n", nil, `names no absolute path: file:///path`},
		{"require re ssh://git@example.com/re 0.2.0\n", []Require{{Name: "re", URL: "ssh://git@example.com/re", Version: "0.2.0"}}, ""},
		{"require re file:///srv/re 0.2.0\n", []Require{{Name: "re", URL: "file:///srv/re", Version: "0.2.0"}}, ""},
		{"require re https://example.com/re 0.2.0 extra\n", nil, "snello.mod:1: require needs a name and a directory, or a name, a repository's URL and a version"},
		{"require strings ../s\n", nil, "snello.mod:1: strings is a standard package"},
		{"require net/http ../h\n", nil, `snello.mod:1: a required name is one element, and "net/http" has a /: the rest of a path names a directory under the dependency`},
		{"require dep/ ../dep\n", nil, `snello.mod:1: malformed import path "dep/": empty path element`},
		{"require dep ../a\nrequire dep ../b\n", nil, "snello.mod:2: a second require of dep"},
		{"exclude dep\n", nil, `snello.mod:1: unknown directive "exclude"`},
		{"link m\nlink sqlite3\nlink m\n", nil, ""},
		{"link\n", nil, "snello.mod:1: link needs a library name"},
		{"link -lm\n", nil, "snello.mod:1: link names a library the system's linker finds, as -l does, not a flag or a path"},
		{"link /usr/lib/libm.a\n", nil, "snello.mod:1: link names a library the system's linker finds, as -l does, not a flag or a path"},
	}
	for _, tt := range tests {
		m, err := ParseModFile(filepath.Join(dir, ModFile), []byte(named(tt.src)))
		if tt.err != "" {
			if err == nil || !strings.HasSuffix(err.Error(), tt.err) {
				t.Errorf("%q: got %v, want an error ending in %q", tt.src, err, tt.err)
			}

			continue
		}

		if err != nil {
			t.Errorf("%q: %v", tt.src, err)
			continue
		}

		if want := moduleNameOf(named(tt.src)); m.Name != want {
			t.Errorf("%q: named %q, want %q", tt.src, m.Name, want)
		}

		if m.Dir != dir || !slices.Equal(m.Requires, tt.requires) {
			t.Errorf("%q: got %+v, want dir %s and requires %+v", tt.src, m, dir, tt.requires)
			continue
		}

		if strings.HasPrefix(tt.src, "link m") && (len(m.Links) != 2 || m.Links[0] != "m" || m.Links[1] != "sqlite3") {
			t.Errorf("%q: links %v, want m and sqlite3 once each", tt.src, m.Links)
		}

		for i, r := range tt.requires {
			if m.Requires[i] != r {
				t.Errorf("%q: require %d = %+v, want %+v", tt.src, i, m.Requires[i], r)
			}
		}
	}
}

// TestModFileUnnamed refuses a module file with no module line, empty
// or not, since a module names itself.
func TestModFileUnnamed(t *testing.T) {
	for _, src := range []string{"", "snello 0.1.0\n", "// the app\nsnello 0.1.0\n\nrequire dep ../dep\n"} {
		if _, err := ParseModFile(filepath.Join("/m", ModFile), []byte(src)); err == nil || !strings.HasSuffix(err.Error(), "snello.mod: no module line: name the module, module NAME, as snello init writes it") {
			t.Errorf("%q: %v", src, err)
		}
	}
}

// named returns the text of a module file with a module line, m, after
// it when it has none of its own, for a test of another directive.
func named(src string) string {
	if moduleNameOf(src) != "" {
		return src
	}

	return src + "\nmodule m\n"
}

// moduleNameOf returns the name the first module line of src gives, or
// "" when it has none.
func moduleNameOf(src string) string {
	for _, line := range strings.Split(src, "\n") {
		if fields := directive(line); len(fields) > 1 && fields[0] == moduleDirective {
			return fields[1]
		}
	}

	return ""
}

// TestFindModule finds the nearest module file above a directory, none
// where there is none, and refuses a module whose directory would
// shadow a standard package or take the module's name.
func TestFindModule(t *testing.T) {
	root := writeTree(t, map[string]string{
		"snello.mod":           "module testmod\n",
		"deep/snello.mod":      "// an inner module\nmodule testmod\n",
		"deep/pkg/x.snello":    "package pkg\n",
		"shallow/pkg/x.snello": "package pkg\n",
	})
	tests := []struct{ dir, root string }{
		{".", root},
		{"shallow/pkg", root},
		{"deep", filepath.Join(root, "deep")},
		{"deep/pkg", filepath.Join(root, "deep")},
	}
	for _, tt := range tests {
		m, err := FindModule(filepath.Join(root, tt.dir))
		if err != nil || m == nil || m.Dir != tt.root {
			t.Errorf("%s: got %+v, %v, want the module at %s", tt.dir, m, err, tt.root)
		}
	}

	if m, err := FindModule(t.TempDir()); m != nil || err != nil {
		t.Errorf("a directory with no module file: got %+v, %v, want none", m, err)
	}

	bad := writeTree(t, map[string]string{"snello.mod": "go 1.22\nmodule testmod\n", "pkg/x.snello": "package pkg\n"})
	if m, err := FindModule(filepath.Join(bad, "pkg")); m != nil || err == nil || !strings.Contains(err.Error(), `unknown directive "go"`) {
		t.Errorf("a module file that does not read: got %+v, %v, want its error", m, err)
	}

	named := writeTree(t, map[string]string{"snello.mod": "module app\n", "app/x.snello": "package app\n"})
	if m, err := FindModule(named); m != nil || err == nil || !strings.Contains(err.Error(), "the directory app has the module's name, which names the module's root; rename one") {
		t.Errorf("a directory with the module's name: got %+v, %v, want its error", m, err)
	}

	if m, err := FindModule(writeTree(t, map[string]string{"snello.mod": "module app\n", "app/notes.txt": ""})); m == nil || err != nil || m.Name != "app" {
		t.Errorf("a directory with the module's name and no source: got %+v, %v, want the module", m, err)
	}

	shadow := writeTree(t, map[string]string{"snello.mod": "module testmod\n", "strings/s.snello": "package strings\n", "docs/notes.txt": ""})
	if m, err := FindModule(shadow); m != nil || err == nil || !strings.Contains(err.Error(), "the directory strings shadows the standard package strings; rename it") {
		t.Errorf("a directory shadowing a standard package: got %+v, %v, want its error", m, err)
	}

	for name, files := range map[string]map[string]string{ // a package on one platform shadows on all; a file no package holds does not
		"for one platform": {"snello.mod": "module testmod\n", "strings/s_linux.snello": "package strings\n"},
		"ignored":          {"snello.mod": "module testmod\n", "strings/.#s.snello": "", "strings/_s.snello": ""},
	} {
		dir := writeTree(t, files)
		m, err := FindModule(dir)
		shadows := err != nil && strings.Contains(err.Error(), "shadows the standard package strings")
		if want := name == "for one platform"; shadows != want || (m == nil) != want {
			t.Errorf("a strings directory of a file %s: got %+v, %v", name, m, err)
		}
	}
}

// TestLookup resolves an import path to a directory under the module's
// root or under a require line, the module's name to its root, and
// refuses a path both answer and a path under the module's own name.
func TestLookup(t *testing.T) {
	root := writeTree(t, map[string]string{"shapes/s.snello": "package shapes\n", "a/b/x.snello": "package b\n", "both/x.snello": "package both\n", "note.txt": ""})
	m := &Module{Dir: root, Name: "app", Requires: []Require{{Name: "dep", Dir: "/d"}, {Name: "both", Dir: "/b"}}}
	tests := []struct {
		path     string
		dir      string
		required bool // through a require line
		err      string
	}{
		{"shapes", filepath.Join(root, "shapes"), false, ""},
		{"a/b", filepath.Join(root, "a", "b"), false, ""},
		{"a", filepath.Join(root, "a"), false, ""},
		{"dep", filepath.FromSlash("/d"), true, ""},
		{"dep/greet", filepath.FromSlash("/d/greet"), true, ""},
		{"deposit", "", false, ""},
		{"nosuch", "", false, ""},
		{"note.txt", "", false, ""},
		{"Shapes", "", false, ""}, // spelled as the directory is, or not at all, on every file system
		{"both", "", false, `import "both" is both a directory of the module and under the required both`},
		{"app", root, false, ""},
		{"app/shapes", "", false, `import "app/shapes": in its own module a package is named by its directory under the root, import "shapes"`},
		{"apps", "", false, ""},
	}
	for _, tt := range tests {
		dir, req, err := m.Lookup(tt.path)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("%s: got %v, want %q", tt.path, err, tt.err)
			}

			continue
		}

		if err != nil || dir != tt.dir || (req != nil) != tt.required {
			t.Errorf("%s: got %q, required %v, %v, want %q, required %v", tt.path, dir, req != nil, err, tt.dir, tt.required)
		}
	}
}

// TestPathOf names a directory of the module by its place under the
// root, and the root by the module's name, or by no path when the
// module has none; a directory outside the module has none either.
func TestPathOf(t *testing.T) {
	root := writeTree(t, map[string]string{"a/b/x.snello": "package b\n"})
	named := &Module{Dir: root, Name: "app"}
	unnamed := &Module{Dir: root}
	for _, c := range []struct {
		m    *Module
		dir  string
		path string
		ok   bool
	}{
		{named, filepath.Join(root, "a", "b"), "a/b", true},
		{named, filepath.Join(root, "a", "b", ".."), "a", true},
		{named, root, "app", true},
		{unnamed, root, "", false},
		{unnamed, filepath.Join(root, "a"), "a", true},
		{named, filepath.Dir(root), "", false},
		{named, filepath.Join(filepath.Dir(root), "other"), "", false},
	} {
		if path, ok := c.m.PathOf(c.dir); path != c.path || ok != c.ok {
			t.Errorf("PathOf(%s) in the module named %q = %q, %v, want %q, %v", c.dir, c.m.Name, path, ok, c.path, c.ok)
		}
	}
}

// TestModuleRoot loads the package at a module's root by the module's
// name: in its own module, from a package under it; and in a required
// module, whose root its own package imports by the module's name and a
// program by its require name, which is one package, its one type
// passed from the one import to the other.
func TestModuleRoot(t *testing.T) {
	lib := writeTree(t, map[string]string{
		"snello.mod":          "module lib\n",
		"lib.snello":          "package lib\n\nstruct T { n int }\n\nfunc Make() T { return T{n: 4} }\n\nfunc N(t T) int { return t.n }\n",
		"sub/sub.snello":      "package sub\n\nimport \"lib\"\n\nfunc Make() lib.T { return lib.Make() }\n",
		"../app/snello.mod":   "module app\nrequire renamed ../m\n",
		"../app/own.snello":   "package app\n\nfunc Own() int { return 1 }\n",
		"../app/use/u.snello": "package use\n\nimport \"app\"\n\nfunc N() int { return app.Own() }\n",
	})
	app := filepath.Join(filepath.Dir(lib), "app")
	for _, c := range []struct {
		dir  string
		src  string
		want string
	}{
		{lib, "import \"lib/sub\"\nfunc f() int { return 0 }", `import "lib/sub": in its own module a package is named by its directory under the root, import "sub"`},
		{lib, "import \"sub\"\nimport \"lib\"\nfunc f() int { return lib.N(sub.Make()) }", ""},
		{app, "import \"use\"\nfunc f() int { return use.N() }", ""},
		{app, "import \"renamed\"\nimport \"renamed/sub\"\nfunc f() int { return lib.N(sub.Make()) }", ""}, // the required module's root, by the program's name and by its own inside it: one package, one type, named by its package clause
		{app, "import \"lib\"\nfunc f() {}", "package lib is not in the standard library, in the module's directories or in its require lines"},
	} {
		f, file, err := parser.ParseFile(filepath.Join(c.dir, "main.snello"), []byte("package main\n"+c.src+"\n"))
		if err != nil {
			t.Fatalf("%q: parse error: %v", c.src, err)
		}

		info := &types.Info{}
		imp := NewImporter(info)
		if imp.Module, err = FindModule(c.dir); err != nil {
			t.Fatal(err)
		}

		_, err = (&types.Config{Importer: imp}).Check("", file, f, info)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%q: %v, want %q", c.src, err, c.want)
		}
	}
}

// TestCheckRequire refuses, before anything is fetched, a requirement a
// command is given with a name required already by a directory or from
// another repository, a name a directory of the module holds, a name or
// a URL a module file refuses, and a malformed version, and passes one
// required already from the URL and one with no version.
func TestCheckRequire(t *testing.T) {
	root := writeTree(t, map[string]string{"lib/own.snello": "package lib\n"})
	const url = "https://example.com/re"
	m := &Module{Dir: root, Requires: []Require{{Name: "re", URL: url, Version: "0.1.0"}, {Name: "ext", Dir: "/ext"}, {Name: "other", URL: "https://example.com/other", Version: "0.1.0"}}}
	for _, c := range []struct{ name, url, version, err string }{
		{"re", url, "0.2.0", ""},
		{"ext", url, "", "ext is required already, from /ext: remove it first"},
		{"other", url, "", "other is required already, from https://example.com/other: remove it first"},
		{"fresh", url, "", ""},
		{"lib", url, "", "lib is a directory of the module, " + filepath.Join(root, "lib") + ", which an import of lib names: require it under another name"},
		{"fmt", url, "", "fmt is a standard package"},
		{"fresh", "github.com/x/re", "", `a repository is named by its URL, https://host/path, and "github.com/x/re" has no scheme git fetches from: https, ssh or file`},
		{"fresh", url, "v1.0.0", `malformed version "v1.0.0": a version is MAJOR.MINOR.PATCH, with no build metadata, and names the tag vMAJOR.MINOR.PATCH`},
	} {
		err := m.CheckRequire(c.name, c.url, c.version)
		if c.err == "" && err != nil || c.err != "" && (err == nil || err.Error() != c.err) {
			t.Errorf("CheckRequire(%s, %s, %q) = %v, want %q", c.name, c.url, c.version, err, c.err)
		}
	}
}

// TestOwnPackages checks programs against packages of their own under
// a module: what an import gives, where a path is found, and the
// message for each kind of import that cannot be.
func TestOwnPackages(t *testing.T) {
	dep := writeTree(t, map[string]string{
		"snello.mod":              "require leaf ../leaf\nrequire third ../third\nmodule testmod\n",
		"chain/chain.snello":      "package chain\n\nimport \"third/pkg\"\n\nfunc N() int { return pkg.N() }\n",
		"util/util.snello":        "package util\n\nfunc U() int { return 7 }\n",
		"own/own.snello":          "package own\n\nimport \"util\"\n\nfunc N() int { return util.U() }\n",
		"../third/snello.mod":     "module testmod\n",
		"../third/pkg/pkg.snello": "package pkg\n\nstruct T { n int }\n\nfunc N() int { return 3 }\n\nfunc Make() T { return T{n: 3} }\n",
		"make/make.snello":        "package make\n\nimport \"third/pkg\"\n\nfunc Make() pkg.T { return pkg.Make() }\n",
		"../dia/snello.mod":       "require third ../third\nmodule testmod\n",
		"../dia/via/via.snello":   "package via\n\nimport \"third/pkg\"\n\nfunc Take(t pkg.T) int { return pkg.N() }\n",
		"greet/greet.snello":      "package greet\n\nimport \"leaf\"\n\nfunc Hello() string { return leaf.Word().Clone() + \", hello\" }\n",
		"../leaf/leaf.snello":     "package leaf\n\nfunc Word() string { return \"leaf\" }\n",
		"../bare/bare.snello":     "package bare\n\nfunc N() int { return 1 }\n",
	})
	root := writeTree(t, map[string]string{
		"snello.mod":                 "require dep " + dep + "\nrequire bare " + filepath.Join(dep, "..", "bare") + "\nrequire twin " + filepath.Join(dep, "..", "bare") + "\nrequire dia " + filepath.Join(dep, "..", "dia") + "\nrequire also " + dep + "\n" + "\nmodule testmod\n",
		"twin/t.snello":              "package twin\n",
		"shapes/shapes.snello":       shapesSrc,
		"shapes/area.snello":         areaSrc,
		"util/util.snello":           "package util\n\nimport (\n\t\"shapes\"\n\t\"strings\"\n)\n\nfunc Describe<S: shapes.Shape>(s ref S) string { return strings.ToUpper(s.Name()) }\n\nfunc Own() string { return \"own\" }\n",
		"cycle/a/a.snello":           "package a\n\nimport \"cycle/b\"\n\nfunc A() int { return b.B() }\n",
		"cycle/b/b.snello":           "package b\n\nimport \"cycle/a\"\n\nfunc B() int { return a.A() }\n",
		"cmd/tool/main.snello":       "package main\n\nfunc main() {}\n",
		"empty/.keep":                "",
		"two/a.snello":               "package two\n\nfunc A() int { return b() }\n",
		"two/b.snello":               "package two\n\nfunc b() int { return 2 }\n",
		"mixed/a.snello":             "package mixed\n",
		"mixed/b.snello":             "package other\n",
		"broken/a.snello":            "package broken\n",
		"broken/b.snello":            "package broken\n\nfunc B() int { return c }\n",
		"bodiless/bodiless.snello":   "package bodiless\n\nfunc Sqrt(x f64) f64\n",
		"bound/bound.snello":         "package bound\n\nfunc Open(name ref string, n mut int) int\nfunc Sum(xs ref []byte) int\nfunc Fill(buf mut []byte, b byte) int\nfunc Done(h int, ok mut bool) bool\nfunc Each(a uint, b byte, c f32, d i8, e f64, f u64) u16\n",
		"bound/bound.c":              "// defined by the C side\n",
		"hdronly/h.snello":           "package hdronly\n\nfunc F() int\n",
		"hdronly/h.h":                "",
		"reserved/r.snello":          "package reserved\n\nfunc F() int\n",
		"reserved/r.c":               "",
		"reserved/reserved.snello.h": "",
		"cross1/c.snello":            "package cross1\n\nfunc Bad(m map[string]int)\n",
		"cross1/c.c":                 "",
		"cross2/c.snello":            "package cross2\n\nfunc Bad(s string) int\n",
		"cross2/c.c":                 "",
		"cross3/c.snello":            "package cross3\n\nfunc Bad() []int\n",
		"cross3/c.c":                 "",
		"cross4/c.snello":            "package cross4\n\nstruct Box { s string }\n\nfunc Bad(b *Box)\n",
		"cross4/c.c":                 "",
		"cross5/c.snello":            "package cross5\n\nstruct Box { n int }\n\nfunc (b ref Box) M() int\n",
		"cross5/c.c":                 "",
		"cross6/c.snello":            "package cross6\n\nfunc G<T>(x T)\n",
		"cross6/c.c":                 "",
		"variadic/variadic.snello":   "package variadic\n\nfunc Print(args ...ref any) {}\n",
		"local/local.snello":         "package local\n\nstruct T { l local }\n",
		"foreign/foreign.snello":     "package foreign\n\nimport \"io\"\n\nfunc (e ref io.Error) Twice() string { return e.Error() + e.Error() }\n",
		"a.b/x.snello":               "package x\n\nfunc X() int { return 1 }\n",
		"a_b/x.snello":               "package x\n\nfunc X() int { return 2 }\n",
	})
	tests := []struct {
		src  string
		want []string // one substring per expected error, in position order
	}{
		{"import \"shapes\"\nfunc f() f64 { c := shapes.Circle{Radius: 2}; r := shapes.Rect{W: 1, H: 2}; return shapes.Area(c) + shapes.Area(r) + shapes.Largest(ref c, ref r) }", nil},
		{"import \"shapes\"\nfunc f(k shapes.Kind) int { return match k { Round => 1, shapes.Square => 2 } }", nil},
		{"import \"shapes\"\nstruct Dot impl shapes.Shape {}\nfunc (d ref Dot) Name() string { return \"dot\" }\nfunc (d ref Dot) Area() f64 { return 0 }\nfunc f(d Dot) f64 { return shapes.Area(d) }", nil}, // a trait of another package implemented by the program
		{"import s \"shapes\"\nfunc f() f64 { return s.Area(s.Circle{Radius: 1}) }", nil},
		{"import \"util\"\nimport \"shapes\"\nfunc f() string { c := shapes.Circle{Radius: 1}; return util.Describe(ref c) }", nil},
		{"import \"shapes\"\nfunc f() f64 { return shapes.radius(1) }", []string{"name radius not exported by package shapes"}},
		{"import \"shapes\"\nfunc f() { shapes.Area(1) }", []string{"cannot use int as the type parameter S of shapes.Area: int does not implement Shape"}},
		{"import \"cycle/a\"\nfunc f() int { return a.A() }", []string{"import cycle: cycle/a imports cycle/b imports cycle/a"}},
		{"import \"dep/greet\"\nfunc f() string { return greet.Hello() }", nil},                                                                    // through a require line, and the required module's own require line
		{"import \"bare\"\nfunc f() int { return bare.N() }", nil},                                                                                 // a required directory with no module file of its own
		{"import \"dep/chain\"\nfunc f() int { return chain.N() }", nil},                                                                           // a required module requiring a third, which has a module file of its own
		{"import \"dep/own\"\nimport \"util\"\nfunc f() string { return util.Own() + own.N() }", []string{"mismatched types string and int in +"}}, // the dependency's util and the program's are two packages: own.N is the dependency's int
		{"import \"dep/make\"\nimport \"dia/via\"\nfunc f() int { return via.Take(make.Make()) }", nil},                                            // a diamond: dep and dia each require third, which is one module and pkg.T one type
		{"import \"also/util\"\nimport \"dep/util\"\nfunc f() int { return util.U() }", []string{"util redeclared"}},                               // one module under two require names is one module: the second import is the same package, and the name clashes as any twice-imported package's does
		{"import \"dep/util\"\nimport \"util\"\nfunc f() int { return util.U() }", []string{"util redeclared"}},
		{"import \"twin\"\nfunc f() {}", []string{`import "twin" is both a directory of the module and under the required twin`}},
		{"import \"cmd/tool\"\nfunc f() {}", []string{`import "cmd/tool" is a program, not an importable package`}},
		{"import \"empty\"\nfunc f() {}", []string{"for import empty"}},
		{"import \"nosuch\"\nfunc f() {}", []string{"package nosuch is not in the standard library, in the module's directories or in its require lines"}},
		{"import \"./shapes\"\nfunc f() {}", []string{`malformed import path "./shapes": a relative path; name the package by its directory under the module`}},
		{"import \"two\"\nfunc f() int { return two.A() }", nil}, // a package of two files, one calling into the other
		{"import \"mixed\"\nfunc f() {}", []string{"found packages mixed (a.snello) and other (b.snello) in mixed"}},
		{"import \"broken\"\nfunc f() {}", []string{"b.snello:3:23: undefined: c"}}, // an error in the second file names it
		{"import \"bodiless\"\nfunc f() {}", []string{"package bodiless declares Sqrt without a body and has no .c file beside it to define it"}},
		{"import \"bound\"\nfunc f() int { var n int; var ok bool; h := bound.Open(\"x\", mut n); if bound.Done(h, mut ok) { return 0 }; return n + h + bound.Sum(ref []byte{1}) + int(bound.Each(1, 2, 3, 4, 5, 6)) }", nil}, // a package's binding to C, each crossable form
		{"import \"hdronly\"\nfunc f() {}", []string{"package hdronly declares F without a body and has no .c file beside it to define it"}},
		{"import \"reserved\"\nfunc f() {}", []string{"package reserved: reserved.snello.h is the header the compiler writes for the package; rename it"}},
		{"import \"cross1\"\nfunc f() {}", []string{"cannot cross to C: map[string]int, in parameter m"}},
		{"import \"cross2\"\nfunc f() {}", []string{"cannot cross to C: string, in parameter s"}}, // an owned string: only a view crosses
		{"import \"cross3\"\nfunc f() {}", []string{"cannot cross to C: []int, in the result"}},
		{"import \"cross4\"\nfunc f() {}", []string{"cannot cross to C: *cross4.Box, in parameter b"}}, // a handle is an int the package wraps, never a pointer
		{"import \"cross5\"\nfunc f() {}", []string{"cannot bind a method to C"}},
		{"import \"cross6\"\nfunc f() {}", []string{"cannot bind a generic function to C"}},
		{"import \"variadic\"\nfunc f() {}", []string{"...ref any is the library's printing functions' alone"}},
		{"import \"local\"\nfunc f() {}", []string{"local is a field of the standard library's types that stay in their task; a program does not write it"}},
		{"import \"foreign\"\nfunc f() {}", []string{"cannot define new methods on non-local type io.Error"}},
		{"import \"shapes\"\nfunc (c ref shapes.Circle) Twice() f64 { return c.Radius * 2 }", []string{"cannot define new methods on non-local type shapes.Circle"}},
		{"import \"a.b\"\nimport y \"a_b\"\nfunc f() int { return x.X() + y.X() }", nil}, // two paths sharing a symbol prefix load; the backend refuses them, lower.CheckPrefixes
		{"import \"fmt\"\nfunc f() { fmt.Println(1) }", nil},                             // the standard library still answers first
	}
	for _, tt := range tests {
		f, file, err := parser.ParseFile(filepath.Join(root, "main.snello"), []byte("package main\n"+tt.src+"\n"))
		if err != nil {
			t.Fatalf("%q: parse error: %v", tt.src, err)
		}

		info := &types.Info{}
		imp := NewImporter(info)
		if imp.Module, err = FindModule(root); err != nil {
			t.Fatal(err)
		}

		conf := types.Config{Importer: imp}
		_, err = conf.Check("", file, f, info)
		var got []string
		if list, ok := err.(scanner.ErrorList); ok {
			for _, e := range list {
				got = append(got, e.Error())
			}
		}

		if len(got) == 0 && err != nil {
			got = append(got, err.Error())
		}

		if len(tt.want) > 0 && len(got) == 1 && len(tt.want) > 1 { // one error carrying several lines
			for _, w := range tt.want[1:] {
				if !strings.Contains(got[0], w) {
					t.Errorf("%q: error %q, want it to contain %q", tt.src, got[0], w)
				}
			}

			tt.want = tt.want[:1]
		}

		if len(got) != len(tt.want) {
			t.Errorf("%q: got %d errors %q, want %d %q", tt.src, len(got), got, len(tt.want), tt.want)
			continue
		}

		for i, w := range tt.want {
			if !strings.Contains(got[i], w) {
				t.Errorf("%q: error %d = %q, want it to contain %q", tt.src, i, got[i], w)
			}
		}
	}
}

// shapesSrc is the first file of a package with a function, a struct,
// an enum, a trait and a generic function, for using each across the
// boundary.
const shapesSrc = `package shapes

trait Shape {
	func (s ref Self) Name() string
	func (s ref Self) Area() f64
}

struct Circle impl Shape { Radius f64 }

func (c ref Circle) Name() string { return "circle" }

func (c ref Circle) Area() f64 { return 3.0 * c.Radius * c.Radius }

struct Rect impl Shape { W f64; H f64 }

func (r ref Rect) Name() string { return "rect" }

func (r ref Rect) Area() f64 { return r.W * r.H }

`

// areaSrc is the second file of the package: an enum and the generic
// functions, over the trait and the structs the first file declares.
const areaSrc = `package shapes

enum Kind impl Copy, Clone, Eq { Round; Square }

func Area<S: Shape>(s S) f64 { return s.Area() }

func Largest<A: Shape, B: Shape>(a ref A, b ref B) f64 { return max(a.Area(), b.Area()) }

func radius(r f64) f64 { return r }
`

// writeTree writes the files of a tree under a new temporary directory
// and returns it; a path may climb out of it with .., for a directory
// beside it.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "m")
	for name, src := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return root
}

// TestModFileVersion reads the snello line: the version a module names,
// a SemVer version up to this compiler's, kept as written; and the
// message for each spelling SemVer does not have, a line of no version
// or two, a second line, a later version than this compiler's, which is
// refused before a line this compiler does not know but not before a
// first snello line no release reads, and a go line, which is no
// directive of the file.
func TestModFileVersion(t *testing.T) {
	tests := []struct {
		src     string
		version string
		err     string
	}{
		{"snello 0.1.0\n", "0.1.0", ""},
		{"// the app\nsnello 0.1.0 // the first release\nrequire dep ../dep\n", "0.1.0", ""},
		{"require dep ../dep\nsnello 0.1.0\n", "0.1.0", ""},
		{"snello 0.1.0-rc.1\n", "0.1.0-rc.1", ""},
		{"snello 0.1.0+build.5\n", "0.1.0+build.5", ""},
		{"snello 0.1.0+01\n", "0.1.0+01", ""},
		{"toolchain x\nsnello 9.0.0\n", "", "snello.mod:2: this module needs snello 9.0.0; this is snello " + version.Current + ": upgrade the compiler"},
		{"require dep ../dep v1\nsnello 9.0.0 // a line this compiler does not know comes first\n", "", "snello.mod:2: this module needs snello 9.0.0"},
		{"snello 0.0.9\n", "0.0.9", ""},
		{"", "", ""},
		{"snello 0.1\n", "", `snello.mod:1: malformed version "0.1": a version is MAJOR.MINOR.PATCH, snello 0.1.0`},
		{"snello v0.1.0\n", "", `snello.mod:1: malformed version "v0.1.0": a version is MAJOR.MINOR.PATCH, snello 0.1.0`},
		{"snello 01.2.0\n", "", `snello.mod:1: malformed version "01.2.0"`},
		{"snello 0.1.0.0\n", "", `snello.mod:1: malformed version "0.1.0.0"`},
		{"snello\n", "", "snello.mod:1: snello needs one version, snello 0.1.0"},
		{"snello 0.1.0 extra\n", "", "snello.mod:1: snello needs one version, snello 0.1.0"},
		{"snello 0.1.0\nsnello 0.1.0\n", "", "snello.mod:2: a second snello line"},
		{"snello 0.1.0\nsnello 9.0.0\n", "", "snello.mod:2: a second snello line"},
		{"snello\nsnello 9.0.0\n", "", "snello.mod:1: snello needs one version"},
		{"snello 0.1.0 x\nsnello 9.0.0\n", "", "snello.mod:1: snello needs one version"},
		{"snello 0.3.0\n", "", "snello.mod:1: this module needs snello 0.3.0; this is snello " + version.Current + ": upgrade the compiler"},
		{"snello 0.1.1-rc.1\n", "", "snello.mod:1: this module needs snello 0.1.1-rc.1; this is snello " + version.Current + ": upgrade the compiler"},
		{"snello 99999999999999999999999.0.0\n", "", "snello.mod:1: this module needs snello 99999999999999999999999.0.0"},
		{"go 1.22\n", "", `snello.mod:1: unknown directive "go"`},
	}
	for _, tt := range tests {
		m, err := ParseModFile(filepath.Join("/m", ModFile), []byte(named(tt.src)))
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%q: got %v, want an error with %q", tt.src, err, tt.err)
			}

			continue
		}

		if err != nil || m.Version != tt.version {
			t.Errorf("%q: got %+v, %v, want version %q", tt.src, m, err, tt.version)
		}
	}
}

// TestModFilePreRelease holds a pre-release of a version to the
// modules written for that version: 0.1.0-alpha.1 compiles snello
// 0.1.0, and any pre-release of 0.1.0, and refuses snello 0.1.1.
func TestModFilePreRelease(t *testing.T) {
	current, _ := version.Parse("0.1.0-alpha.1")
	for line, refused := range map[string]bool{"snello 0.1.0": false, "snello 0.1.0-alpha.1": false, "snello 0.1.0-beta.1": false, "snello 0.0.9": false, "snello 0.1.1": true, "snello 0.2.0-rc.1": true} {
		err := laterThan(filepath.Join("/m", ModFile), []string{line}, current.Core())
		if (err != nil) != refused {
			t.Errorf("a compiler 0.1.0-alpha.1 given %q: %v, want refused %v", line, err, refused)
		}
	}
}

// TestModuleWarning holds the warning for a module file with no snello
// line to the file's path, the version it is read as and the line to
// add; and to nothing for a file with the line, a program in no module,
// and a file that does not read, which the load reports.
func TestModuleWarning(t *testing.T) {
	bare := writeTree(t, map[string]string{"snello.mod": "// no version\nmodule testmod\n", "app/main.snello": "package main\n"})
	want := "warning: " + filepath.Join(bare, ModFile) + ` has no snello line: it is read as snello 0.1.0, the first release; add the line "snello 0.1.0"`
	if got := ModuleWarning(filepath.Join(bare, "app")); got != want {
		t.Errorf("a module with no line warns %q, want %q", got, want)
	}

	for name, files := range map[string]map[string]string{
		"a module with the line": {"snello.mod": "snello 0.1.0\nmodule testmod\n"},
		"a broken module file":   {"snello.mod": "exclude x\nmodule testmod\n"},
		"a later version":        {"snello.mod": "snello 9.0.0\nmodule testmod\n"},
		"no module":              {"main.snello": "package main\n"},
	} {
		if got := ModuleWarning(writeTree(t, files)); got != "" {
			t.Errorf("%s warns %q", name, got)
		}
	}
}

// TestWriteModFile starts a module: the file holds the module line,
// the module named after its directory, and after a blank line the
// snello line of this compiler's version, which read back as the module's name and version
// with no warning; a second start in the directory is refused and
// leaves the file as it was, a directory whose name is no module's is
// refused unless a name is given, a name given that is no module's is
// refused, and a directory that does not exist is an error.
func TestWriteModFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	name, err := WriteModFile(dir, "")
	if err != nil || name != filepath.Join(dir, ModFile) {
		t.Fatalf("WriteModFile: %q, %v", name, err)
	}

	src, err := os.ReadFile(name)
	if err != nil || string(src) != "module app\n\nsnello "+version.Current+"\n" {
		t.Errorf("the file holds %q, %v", src, err)
	}

	m, err := ParseModFile(name, src)
	if err != nil || m.Version != version.Current || m.Name != "app" {
		t.Errorf("the file reads back as %+v, %v", m, err)
	}

	if w := ModuleWarning(dir); w != "" {
		t.Errorf("a module started by WriteModFile warns %q", w)
	}

	if err := os.WriteFile(name, []byte("snello 0.1.0\nrequire dep ../dep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteModFile(dir, ""); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a second start: %v", err)
	}

	if src, _ := os.ReadFile(name); string(src) != "snello 0.1.0\nrequire dep ../dep\n" {
		t.Errorf("a refused start changed the file to %q", src)
	}

	if _, err := WriteModFile(filepath.Join(dir, "nosuch"), ""); err == nil {
		t.Error("a directory that does not exist was given a module file")
	}

	if _, err := WriteModFile(name, ""); err == nil {
		t.Error("a file given as the directory was given a module file")
	}

	inTheWay := t.TempDir()
	if err := os.Mkdir(filepath.Join(inTheWay, ModFile), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := WriteModFile(inTheWay, ""); err == nil || !strings.Contains(err.Error(), "is in the way") {
		t.Errorf("a directory named as the module file: %v", err)
	}

	for _, bad := range []string{"my app", "strings"} {
		badDir := filepath.Join(t.TempDir(), bad)
		if err := os.Mkdir(badDir, 0o755); err != nil {
			t.Fatal(err)
		}

		if _, err := WriteModFile(badDir, ""); err == nil || !strings.Contains(err.Error(), "the directory's name is the module's") || !strings.Contains(err.Error(), "give the module another name with -name") {
			t.Errorf("a directory named %q: %v", bad, err)
		}

		if _, err := os.Stat(filepath.Join(badDir, ModFile)); err == nil {
			t.Errorf("a directory named %q was given a module file", bad)
		}

		if _, err := WriteModFile(badDir, "geo"); err != nil {
			t.Errorf("a directory named %q, the module named geo: %v", bad, err)
		}

		if src, _ := os.ReadFile(filepath.Join(badDir, ModFile)); !strings.HasPrefix(string(src), "module geo\n\n") {
			t.Errorf("a directory named %q, the module named geo, holds %q", bad, src)
		}
	}

	for _, bad := range []string{"my app", "net", "geo/x", "geo_test"} {
		if _, err := WriteModFile(t.TempDir(), bad); err == nil || strings.Contains(err.Error(), "directory's name") {
			t.Errorf("a name given, %q: %v", bad, err)
		}
	}

	relative := t.TempDir()
	t.Chdir(relative)
	if name, err := WriteModFile(".", ""); err != nil || name != filepath.Join(relative, ModFile) {
		t.Errorf("WriteModFile(\".\") = %q, %v, want the absolute path", name, err)
	}
}
