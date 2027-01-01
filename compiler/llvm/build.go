// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/snello-lang/snello/compiler/ast"
	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/token"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/types"
)

// packagesDir is the directory of a build's packages' modules and,
// with the cache off, their objects; a package's entry, its object and
// its declarations, is kept in native.PackagesDir of this compiler's own
// directory of Snello's cache. packagesCacheKey names the entries' keys,
// a change to what they hold or how they are made, and packageObject,
// packageExports and packageRefs name an entry's three files, its
// object, its declarations and the packages its object names.
// newEntryPattern names an entry being made.
// exportCacheKey names the keys of the packages' export data, kept
// beside, each a file ending in exportSuffix, after its size in
// exportSizeWidth bytes.
const (
	packagesDir      = "packages"
	packagesCacheKey = "snello package 2"
	packageObject    = "object.o"
	packageExports   = "exports"
	packageRefs      = "refs"
	newEntryPattern  = native.NewEntry + "*"
	exportCacheKey   = "snello export 2"
	exportSuffix     = ".export"
	exportSizeWidth  = 8

	// functionSections and dataSections give each function and datum of
	// an ELF or COFF object a section of its own, which the link may
	// leave out alone.
	functionSections = "-ffunction-sections"
	dataSections     = "-fdata-sections"
)

// Flags are the options clang is given for the module: the standard
// optimization pipeline, which is what the backend is for, but the
// vectorizer's interleaved accesses, which clang 19 miscompiles for an
// index that wraps (native.InterleavedOff). A release
// build adds link-time optimization: the module and the runtime are
// compiled by clang to IR and optimized together when linked, so the
// runtime's hot functions are inlined into the program. A debug build
// links the module with the runtime compiled by the C compiler under
// compiler/native's flags; the program's own functions in it are marked
// to be left unoptimized (optnone).
//
// DebugFlags keep a debug build's trace of a panic exact through the
// standard library's code, which is optimized around the program's:
// the merging of the tails and of the common code of two paths, which
// would fold two panics into one call of no line, is off; so is the
// outlining of code shared by several places into a function of its
// own, which a trace could show at one of them only, and the analysis
// that finds a function's cold code, a panic's path first of all, to
// split it off into a function of its own, which a trace would show as
// the function twice; and a call a function ends in stays a call and
// not a jump, so that the function keeps its frame in the trace.
var (
	Flags      = []string{"-O2", "-mllvm", native.InterleavedOff}
	DebugFlags = []string{"-mllvm", "-enable-tail-merge=false", "-mllvm", "-simplifycfg-sink-common=false", "-mllvm", "-simplifycfg-hoist-common=false", "-mno-outline", "-mllvm", "-hot-cold-static-analysis=false", "-fno-optimize-sibling-calls"}
)

// testHookBeforeLink, when set, runs before a build links, for a test
// to remove an entry of the cache the build has looked up, as the
// cache's trimmer of another build would.
var testHookBeforeLink func()

// A Program is a checked program as a build takes it: the main
// package's files and their syntax, what the checker recorded for every
// package, and the packages it loads, each after the ones it imports;
// and StdDir, the directory the standard library was read from when not
// the compiler's own copy, a checkout's std/.
type Program struct {
	Files     []*token.File
	Syntax    []*ast.File
	Info      *types.Info
	Libraries []lower.Library
	StdDir    string
}

// An exportCache is the standard packages' export data kept under dir for
// the target.
type exportCache struct {
	dir    string
	target platform.Target
}

// A packageSet is the standard packages a build loads: the object of
// each, by its path, what they define and name (Named), the packages to
// compile first, each into its object, and those the build links, which
// the program's module names.
type packageSet struct {
	objects map[string]string
	named   *Named
	pending []pendingPackage
	links   []string
}

// A pendingPackage is a package's module to compile: its source, the
// object to compile it into, and, when the cache is on, the entry it is
// kept as, made in a directory of its own beside it with the
// declarations, exports, and the packages it names, refs, and renamed
// into place.
type pendingPackage struct {
	path, src, obj, entry string
	exports, refs         []byte
}

// Compiler returns the compiler that turns the module into an object:
// clang, the one compiler that reads IR, named through CLANG when it
// is set.
func Compiler() string {
	return toolchain.Clang()
}

// Build writes the module and the runtime into dir, with the C side of
// every package that binds C, compiles the module to an object with
// clang, links it with the runtime and that C compiled by the C
// compiler, and returns the path of the binary named name, name.exe
// for Windows, with the bound of each task's stack the analysis of the
// linked binary proves written into it. The compilers' output comes
// back with any error. A debug build compiles the runtime's checks in.
// The module is emitted for the target t, which the runtime and the
// link are then built for.
func Build(dir, name string, module []byte, t platform.Target, debug bool, bindings ...lower.Binding) (bin string, output []byte, err error) {
	if err := requireCompilers(debug); err != nil {
		return "", nil, err
	}

	bin, output, err = build(dir, name, module, nil, t, debug, bindings)
	if entryGone(err) {
		return build(dir, name, module, nil, t, debug, bindings)
	}

	return bin, output, err
}

// BuildProgram is Build for a checked program: its own module, written
// by EmitProgram, linked with the object of each standard package it
// loads, every function of the package, which the link leaves out
// where nothing reaches it. A package's object and its declarations are
// kept in Snello's cache under the compiler, clang, the flags, the
// target and the size of a function value's box, the one thing of the
// program's a package's code depends on (EmitPackages): a build finds
// them there and neither writes nor compiles the package, and one that
// does not writes every package the program loads and compiles those
// missing, beside the program's module and the runtime. An error in
// the program's code comes back as an *Error. An entry of the cache
// removed between the build's look for it and the link's read of it,
// by the cache's trimmer or as stale by another build, is made again:
// the build is run once more, and finds it gone at its look.
func BuildProgram(dir, name string, prog Program, t platform.Target, debug bool, bindings ...lower.Binding) (bin string, output []byte, err error) {
	if err := requireCompilers(debug); err != nil {
		return "", nil, err
	}

	bin, output, err = buildProgram(dir, name, prog, t, debug, bindings)
	if entryGone(err) {
		return buildProgram(dir, name, prog, t, debug, bindings)
	}

	return bin, output, err
}

// buildProgram is BuildProgram once the compilers are known to be
// there.
func buildProgram(dir, name string, prog Program, t platform.Target, debug bool, bindings []lower.Binding) (bin string, output []byte, err error) {
	cfg := Config{Debug: debug, Arch: t.Arch, OS: t.OS}
	args := compileArgs(t, debug)
	found := map[int]*packageSet{}
	var set *packageSet
	lazy := true // the packages' entries read as the program's module names them, until one is missing
	exports := func(words int) (*Named, int, error) {
		if found[words] == nil && lazy {
			found[words], _ = lazyPackages(args, words, prog)
		}

		if found[words] == nil {
			s, need, err := findPackages(dir, cfg, args, words, prog)
			if err != nil || need > words {
				return nil, need, err
			}

			found[words] = s
		}

		set = found[words]
		return set.named, 0, nil
	}

	module, linked, err := EmitProgram(cfg, prog.Files, prog.Syntax, prog.Info, exports, prog.Libraries...)
	if err == nil && set != nil && set.named.Missing() { // a package the program names has no entry: every package's module is written, and the program's again
		lazy, set = false, nil
		clear(found)
		module, linked, err = EmitProgram(cfg, prog.Files, prog.Syntax, prog.Info, exports, prog.Libraries...)
	}

	if damage := damagedExports(prog.Libraries, t); damage != nil {
		return "", nil, damage
	}

	if err != nil {
		return "", nil, err
	}

	if set != nil {
		set.links = linked
	}

	return build(dir, name, module, set, t, debug, bindings)
}

// StdExports returns where a build for t keeps the standard packages'
// export data, beside their objects in the cache, or nil when the cache
// is off or the compiler cannot say what it is. A package's entry is a
// file in the directory of the compiler's own build, which its copy of
// the library's sources is part of, keyed by the target, which chooses
// the package's files, and by the package's path; it holds the data after
// the data's hash, which a read checks, so that a damaged entry is read
// as missing and made again, never trusted.
func StdExports(t platform.Target) importer.ExportCache {
	build, ok := native.BuildDir()
	if !ok {
		return nil
	}

	return exportCache{dir: filepath.Join(build, native.PackagesDir), target: t}
}

// Load returns the export data kept for the package at path, when its
// entry is there whole, of the size it says: its bytes mapped, read as
// a reader touches them. An entry is put in place whole, by a rename,
// so that its size tells a whole one, as the export data's own checks
// tell a damaged one.
func (c exportCache) Load(path string) ([]byte, bool) {
	entry := c.entry(path)
	data, err := native.MapFile(entry)
	if err != nil || len(data) < exportSizeWidth || binary.LittleEndian.Uint64(data) != uint64(len(data)-exportSizeWidth) {
		return nil, false
	}

	native.UseEntry(entry)
	return data[exportSizeWidth:], true
}

// Store keeps the export data of the package at path, after its size.
func (c exportCache) Store(path string, data []byte) {
	native.KeepFile(c.entry(path), append(binary.LittleEndian.AppendUint64(nil, uint64(len(data))), data...))
}

// Remove removes the export data kept for the package at path.
func (c exportCache) Remove(path string) { os.Remove(c.entry(path)) }

// entry returns the file the package at path is kept in.
func (c exportCache) entry(path string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%s\n", exportCacheKey, c.target, path)
	return filepath.Join(c.dir, hex.EncodeToString(h.Sum(nil))[:32]+exportSuffix)
}

// damagedExports returns an error naming the standard packages among
// libraries whose export data a read found damaged while the program's
// module was written, a generic body read for an instance, and removes
// their entries (importer.RemoveDamaged); nil when there are none.
func damagedExports(libraries []lower.Library, t platform.Target) error {
	pkgs := make([]*types.Package, 0, len(libraries))
	for _, l := range libraries {
		pkgs = append(pkgs, l.Pkg)
	}

	return importer.RemoveDamaged(StdExports(t), pkgs)
}

// checkStd checks the standard packages of paths, and those they use,
// from their files alone, for the target of cfg: the syntax and the
// records a package's module is written from, which a program that read
// them from their export data has none of. A package's module reads
// that package and those it uses alone, whatever program loads it.
func checkStd(cfg Config, paths []string) (*types.Info, []lower.Library, error) {
	info := &types.Info{}
	imp := importer.NewImporter(info)
	if cfg.OS != "" {
		imp.Target = platform.Target{OS: cfg.OS, Arch: cfg.Arch}
	}

	for _, path := range paths {
		if _, err := imp.Import(path); err != nil {
			return nil, nil, err
		}
	}

	return info, lower.Libraries(imp.Packages()), nil
}

// compileArgs are the flags clang compiles a module of a build for t
// with, before its files: the optimization, the target, and a debug
// build's switches, with a section of each function and datum outside
// Mach-O, whose objects part them by symbol, so that the link leaves
// out the functions of a package nothing reaches; or a release build's
// link-time optimization, which leaves them out itself.
func compileArgs(t platform.Target, debug bool) []string {
	args := slices.Concat(Flags, []string{"-target", t.Triple()}, verifyFlags(Compiler())) // the module's triple, so that clang does not override it with the host's
	if debug {
		args = append(args, DebugFlags...)
		if t.OS != platform.Darwin {
			args = append(args, functionSections, dataSections)
		}

		return args
	}

	return append(args, native.LTOFlag(Compiler(), t))
}

// lazyPackages returns the standard packages prog loads for modules with
// boxes of words words as a set that reads nothing yet: the entry of a
// package, its declarations, the packages it names and its object, is
// read when the program's module names one of its symbols, or links a
// package that names it (Lazy), so that a package the program's code
// does not call costs the build no read. False when the cache is off.
func lazyPackages(args []string, words int, prog Program) (*packageSet, bool) {
	root, keyed := packagesRoot(args, words, prog)
	if !keyed {
		return nil, false
	}

	var paths []string
	for _, l := range prog.Libraries {
		if l.Std && !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}

	set := &packageSet{objects: map[string]string{}}
	set.named = Lazy(paths, func(path string) bool { return set.cached(root(path), path) })
	return set, true
}

// findPackages finds the standard packages prog loads for modules with
// boxes of words words: each the cache holds from it, and when it does
// not hold every one, every package the program loads written into dir,
// which the others' declarations need, and those it does not hold to be
// compiled, from the syntax of a check of the standard packages alone
// when the program read them from their export data. It returns the
// larger size a package's code needs, writing nothing, when the
// packages need one.
func findPackages(dir string, cfg Config, args []string, words int, prog Program) (*packageSet, int, error) {
	var paths []string
	for _, l := range prog.Libraries {
		if l.Std && !slices.Contains(paths, l.Path) {
			paths = append(paths, l.Path)
		}
	}

	set := &packageSet{objects: map[string]string{}, named: NamedOf(nil)}
	root, keyed := packagesRoot(args, words, prog)
	whole := keyed
	for _, path := range paths {
		whole = keyed && set.cached(root(path), path) && whole
	}

	if whole {
		return set, 0, nil
	}

	info, libraries, syntax := prog.Info, prog.Libraries, prog.Syntax
	if slices.ContainsFunc(libraries, func(l lower.Library) bool { return l.Std && l.Syntax == nil }) { // read from their export data: their syntax is checked again, for their modules
		var err error
		if info, libraries, err = checkStd(cfg, paths); err != nil {
			return nil, 0, err
		}

		syntax = nil
	}

	packages, err := EmitPackages(cfg, words, prog.Files, syntax, info, libraries...)
	if err != nil {
		return nil, 0, err
	}

	if len(packages) > 0 && packages[0].Words > words {
		return nil, packages[0].Words, nil
	}

	own := filepath.Join(dir, packagesDir)
	if err := os.MkdirAll(own, 0o755); err != nil {
		return nil, 0, err
	}

	for _, p := range packages {
		set.named.add(p.Path, p.Exports, p.Refs)
		if _, ok := set.objects[p.Path]; ok {
			continue
		}

		module, err := Targeted(p.Module)
		if err != nil {
			return nil, 0, err
		}

		src := filepath.Join(own, strings.ReplaceAll(p.Path, "/", ".")+".ll")
		if err := os.WriteFile(src, module, 0o644); err != nil {
			return nil, 0, err
		}

		pending := pendingPackage{path: p.Path, src: src, obj: src + ".o", exports: writeExports(p.Exports), refs: []byte(strings.Join(p.Refs, "\n"))}
		if keyed {
			pending.entry = root(p.Path)
		}

		set.pending = append(set.pending, pending)
	}

	return set, 0, nil
}

// cached takes the package of path from the cache's entry, when there is
// one and it holds the package whole: its object, its declarations and
// the packages it names.
func (s *packageSet) cached(entry, path string) bool {
	if entry == "" {
		return false
	}

	if !entryWhole(entry) {
		if _, err := os.Stat(entry); err == nil { // an entry that lost a file, which is made again in its place
			native.SetAside(entry)
		}

		return false
	}

	data, err := os.ReadFile(filepath.Join(entry, packageExports))
	if err != nil {
		return false
	}

	refs, err := os.ReadFile(filepath.Join(entry, packageRefs))
	if err != nil {
		return false
	}

	obj := filepath.Join(entry, packageObject)
	exports, ok := readExports(data)
	if !ok {
		native.SetAside(entry)
		return false
	}

	native.UseEntry(entry)
	s.named.add(path, exports, strings.Fields(string(refs)))
	s.objects[path] = obj
	return true
}

// compile compiles each package pending with args, at most a processor's
// worth at once, keeping each in the cache when it has an entry, and
// returns the compilers' output.
func (s *packageSet) compile(args []string) ([]byte, error) {
	var mu sync.Mutex
	var output []byte
	var first error
	work := make(chan pendingPackage)
	var wg sync.WaitGroup
	for range min(len(s.pending), runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range work {
				obj, out, err := p.compile(args)
				mu.Lock()
				output = append(output, out...)
				if err != nil && first == nil {
					first = err
				}

				s.objects[p.path] = obj
				mu.Unlock()
			}
		}()
	}

	for _, p := range s.pending {
		work <- p
	}

	close(work)
	wg.Wait()
	return output, first
}

// compile compiles the package's module with args and returns its
// object: its entry's, made in a directory of its own beside it and
// renamed into place, so that a build sees it whole or not at all, or
// another build's that kept it first; or, with no entry or one that
// cannot be made, its own.
func (p pendingPackage) compile(args []string) (string, []byte, error) {
	run := func(obj string) ([]byte, error) {
		return exec.Command(Compiler(), append(append([]string{}, args...), "-c", "-o", obj, p.src)...).CombinedOutput()
	}

	if p.entry == "" {
		out, err := run(p.obj)
		return p.obj, out, err
	}

	cache := filepath.Dir(p.entry)
	if os.MkdirAll(cache, 0o755) != nil {
		out, err := run(p.obj)
		return p.obj, out, err
	}

	tmp, err := os.MkdirTemp(cache, newEntryPattern)
	if err != nil {
		out, err := run(p.obj)
		return p.obj, out, err
	}

	out, err := run(filepath.Join(tmp, packageObject))
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, packageExports), p.exports, 0o644)
	}

	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, packageRefs), p.refs, 0o644)
	}

	if _, statErr := os.Stat(tmp); err != nil && statErr != nil { // the cache's directory was removed beside the compile
		out, err := run(p.obj)
		return p.obj, out, err
	}

	if err != nil {
		os.RemoveAll(tmp)
		return "", out, err
	}

	if os.Rename(tmp, p.entry) != nil {
		if !entryWhole(p.entry) { // an entry that lost a file: set aside, and this one put in its place
			native.SetAside(p.entry)
		}

		if os.Rename(tmp, p.entry) != nil && !entryWhole(p.entry) { // no other build kept it whole: the package's own
			os.RemoveAll(tmp)
			out, err := run(p.obj)
			return p.obj, out, err
		}

		os.RemoveAll(tmp)
	}

	return filepath.Join(p.entry, packageObject), out, nil
}

// entryWhole reports whether the package's entry holds every file a
// build reads of it: its object, its declarations and the packages it
// names.
func entryWhole(entry string) bool {
	for _, name := range []string{packageObject, packageExports, packageRefs} {
		if _, err := os.Stat(filepath.Join(entry, name)); err != nil {
			return false
		}
	}

	return true
}

// packagesRoot returns where the entry of each package of prog is kept
// for modules compiled with args and boxes of words words, by the
// package's path, and whether the cache is on: the entry is in the
// directory of the compiler's own build, which the packages' code and
// its own copy of their sources are part of, and its key is clang's
// build, the flags, which name the target, the box size, and the names
// of the package's own test files, so that
// a package compiled with them, as its internal tests compile it, never
// shares an entry with the package compiled without them, while a
// package keys alike whether a program filled it or not; and for a
// library read from a directory, the
// text of the package's files and of every package it imports, which
// the compiler's build says nothing of.
func packagesRoot(args []string, words int, prog Program) (func(path string) string, bool) {
	build, ok := native.BuildDir()
	clang, err := native.CompilerID(Compiler())
	if !ok || err != nil {
		return nil, false
	}

	cache := filepath.Join(build, native.PackagesDir)
	return func(path string) string {
		h := sha256.New()
		fmt.Fprintf(h, "%s\n%s\n%q\n%d\n%s\n", packagesCacheKey, clang, args, words, path)
		for _, l := range prog.Libraries {
			if l.Path == path && l.File != nil && strings.HasSuffix(l.File.Name(), importer.TestFileSuffix) { // a package no program filled has no files, and is never under test
				fmt.Fprintf(h, "%s\n", l.File.Name())
			}
		}

		if prog.StdDir != "" && !sourcesOf(h, prog.Libraries, path) {
			return "" // a file that cannot be read keys nothing: the package is compiled for the build alone
		}

		return filepath.Join(cache, hex.EncodeToString(h.Sum(nil))[:32])
	}, true
}

// sourcesOf writes into h the name and text of each file of the
// standard package path and of every package it imports, in the order
// libraries lists them, and reports whether every one could be read.
func sourcesOf(h io.Writer, libraries []lower.Library, path string) bool {
	deps := dependencies(libraries, path)
	for _, l := range libraries {
		if !l.Std || !deps[l.Path] {
			continue
		}

		text, err := os.ReadFile(l.File.Name())
		if err != nil {
			return false
		}

		fmt.Fprintf(h, "%s\n%d\n", l.File.Name(), len(text))
		h.Write(text)
	}

	return true
}

// writeExports is a package's declarations as its entry keeps them: a
// line each, the name, a tab and the declaration, in order of name.
func writeExports(exports map[string]string) []byte {
	names := make([]string, 0, len(exports))
	for name := range exports {
		names = append(names, name)
	}

	sort.Strings(names)
	var out bytes.Buffer
	for _, name := range names {
		out.WriteString(name)
		out.WriteByte('\t')
		out.WriteString(exports[name])
		out.WriteByte('\n')
	}

	return out.Bytes()
}

// readExports reads what writeExports wrote, and false for anything
// else, which the build makes again.
func readExports(data []byte) (map[string]string, bool) {
	exports := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}

		name, decl, ok := strings.Cut(line, "\t")
		if !ok || name == "" || decl == "" {
			return nil, false
		}

		exports[name] = decl
	}

	return exports, true
}

// build compiles the module beside the runtime and the packages of set
// still to compile, nil for none, and links them with the C side of the
// packages that bind C and the objects of set's packages, as Build
// says.
func build(dir, name string, module []byte, set *packageSet, t platform.Target, debug bool, bindings []lower.Binding) (bin string, output []byte, err error) {
	if triple := moduleTriple(module); triple != "" && triple != t.Triple() {
		return "", nil, errors.New("the module is emitted for " + triple + ", and the build is for " + t.String() + ", " + t.Triple())
	}

	module, err = Targeted(module) // every function compiled for the runtime's processor, so that the two are optimized as one
	if err != nil {
		return "", nil, err
	}

	if err := os.WriteFile(filepath.Join(dir, name+".ll"), module, 0o644); err != nil {
		return "", nil, err
	}

	if err := native.WriteHeaders(dir); err != nil { // snello.h, for a package's C; the runtime's sources are compiled once and kept
		return "", nil, err
	}

	bound, err := native.BindingSources(dir, bindings)
	if err != nil {
		return "", nil, err
	}

	obj := filepath.Join(dir, name+".ll.o") // never the object of a runtime file, whatever the program is called
	args := compileArgs(t, debug)
	cc := native.Compiler()
	if !debug {
		cc = Compiler() // the module is clang's IR: clang compiles the runtime to IR beside it and links the two
	}

	if err := native.CheckTarget(cc, t); err != nil {
		return "", nil, err
	}

	if !debug {
		native.AskLinker(cc, t) // beside the module's compile, for the link's cache
	}

	rtargs := native.BuildFlags(cc, t, debug)

	var compiled, pkgCompiled []byte
	var moduleErr, pkgErr error
	done := make(chan struct{})
	go func() { // the module beside the runtime's files
		compiled, moduleErr = exec.Command(Compiler(), append(append([]string{}, args...), "-c", "-o", obj, filepath.Join(dir, name+".ll"))...).CombinedOutput()
		close(done)
	}()

	pkgDone := make(chan struct{})
	go func() { // the packages the cache does not hold, beside them
		defer close(pkgDone)
		if set != nil {
			pkgCompiled, pkgErr = set.compile(args)
		}
	}()

	rt, output, err := native.RuntimeObjects(dir, cc, t, rtargs)
	var objs []string
	if err == nil {
		var boundOutput []byte
		pkgArgs := rtargs // a release build's package C as the runtime is compiled, with no line tables
		if debug {
			pkgArgs = native.BoundDebugFlags(cc, t) // for the debugger
		}

		objs, boundOutput, err = native.BoundObjects(cc, append(append([]string{}, pkgArgs...), "-I", dir), bound) // with snello.h
		output = append(output, boundOutput...)
	}

	<-done
	<-pkgDone
	var oldGlibc *toolchain.OldGlibcError
	if errors.As(err, &oldGlibc) {
		return "", nil, err // the one line, before what the module's compile says, since no compiler fixes it
	}

	output = append(append(compiled, pkgCompiled...), output...)
	if moduleErr != nil {
		return "", output, moduleErr
	}

	if pkgErr != nil {
		return "", output, pkgErr
	}

	if err != nil {
		return "", output, err
	}

	inputs := []string{obj}
	if set != nil {
		linked, err := set.linked()
		if err != nil {
			return "", output, err
		}

		inputs = append(inputs, linked...)
	}

	if testHookBeforeLink != nil {
		testHookBeforeLink()
	}

	bin = filepath.Join(dir, t.Executable(name))
	linked, err := native.Link(cc, t, debug, dir, bin, append(append(inputs, rt...), objs...), bindings)
	return bin, append(output, linked...), err
}

// entryGone reports whether err is a link's that found an object of the
// cache gone, which a build answers by building once more.
func entryGone(err error) bool {
	var gone *native.EntryGoneError
	return errors.As(err, &gone)
}

// linked is the objects of the packages the build links, those the
// program's module names and those they name in turn, in order of path,
// so that a link is given the same inputs in the same order each build:
// a package the program loads and whose code it never calls is not
// read by the link at all.
func (s *packageSet) linked() ([]string, error) {
	objects := make([]string, len(s.links))
	for i, path := range s.links {
		if objects[i] = s.objects[path]; objects[i] == "" { // named by a package's object and not among the packages the program loads
			return nil, errors.New("the build links package " + path + " and has no object of it")
		}
	}

	return objects, nil
}

// moduleTriple reads the target triple the module names, or nothing.
func moduleTriple(module []byte) string {
	const key = "target triple = \""
	i := bytes.Index(module, []byte(key))
	if i < 0 {
		return ""
	}

	rest := module[i+len(key):]
	if j := bytes.IndexByte(rest, '"'); j >= 0 {
		return string(rest[:j])
	}

	return ""
}

// requireCompilers returns the error a build reports for a compiler it
// runs that cannot be found or does not run, which says how to install
// one: clang, and for a debug build the C compiler, which compiles the
// runtime. Each is asked its version once, which the build asks anyway.
func requireCompilers(debug bool) error {
	if _, err := native.CompilerID(Compiler()); err != nil {
		return err
	}

	if debug {
		_, err := native.CompilerID(native.Compiler())
		return err
	}

	return nil
}
