// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
)

// A release build optimizes each module apart under ThinLTO, the
// runtime's files and the program's module, and keeps what it made of
// each in a cache, so that a build after an edit optimizes and compiles
// again only the modules the edit changed, the program's, and takes the
// runtime's from the cache. With macOS's linker and GNU's the first
// link does it, with the link-time optimizer's own cache. With LLVM's
// linkers, whose cache leaves the optimizer's objects empty, and for
// COFF writes none of them, the build does it itself, as a distributed
// build does: a link that writes ThinLTO's index alone, which says what
// each module imports, then each module compiled to native code apart,
// in parallel, kept in Snello's own cache under a key of the compiler,
// the flags, the module and its index; the final link joins them.

const (
	// ltoCacheDir is the link-time optimizer's cache, in Snello's cache
	// directory; an entry unused for trimAfter is removed, looked for at
	// most once every renewAfter, as the runtime's entries are.
	ltoCacheDir = "lto"

	// importLimit is the most IR instructions a function of one module
	// may have for ThinLTO to import it into another, where the inliner
	// may write it into its callers: the size of the largest runtime
	// function a program's loops call, the map's lookup, 173, which the
	// optimizer's own limit, 100, left out, so that a map lookup in a
	// loop stayed a call.
	importLimit = "-import-instr-limit=200"

	// thinDir holds the indexes of the index link, in the build's
	// directory, under the path of each module; thinIndex ends an
	// index's name; thinList is the list the index link writes of the
	// objects it expects, which the build does not read; thinKey names
	// the cache's keys, a change to what they hold or how they are made.
	thinDir   = "thin"
	thinIndex = ".thinlto.bc"
	thinList  = "thin.list"
	thinKey   = "snello thin 1"

	// clangVersion and appleClang are what clang's version says: LLVM's
	// clang its version after clangVersion, Apple's appleClang first.
	clangVersion = "clang version "
	appleClang   = "Apple clang"

	// trimThinMark is the file whose time says when the cache of
	// ThinLTO's objects was last looked over for entries to remove;
	// thinNew begins the name of an entry being made, and thinKeyBytes
	// is the length of an entry's key, hexadecimal.
	trimThinMark = "trimmed"
	thinNew      = "new-"
	thinKeyBytes = 32

	// linkerVersion asks clang's linker to say what it is; the answer
	// names GNU's linker, gnuLinkerName, or LLVM's, lldMark.
	linkerVersion = "-Wl,--version"
	gnuLinkerName = "GNU "
	lldMark       = "LLD"
)

// sections has each compile of ThinLTO's run apart put every function
// and datum in a section of its own, as the linkers' own compiles do,
// so that the final link leaves out what nothing reaches.
var sections = []string{"-ffunction-sections", "-fdata-sections"}

// linkers holds this process's answers of askLinker, by clang and
// target.
var linkers sync.Map

// A linkerKind is the linker a first link runs, as far as the options
// of its cache differ.
type linkerKind int

const (
	unknownLinker linkerKind = iota // links without the cache
	appleLinker                     // macOS's
	gnuLinker                       // GNU's, ld or gold, through LLVM's plugin
	elfLLD                          // LLVM's, for ELF
	coffLLD                         // LLVM's, for COFF, lld-link
)

// A linkerAnswer is what askLinker found of a clang and a target, which
// the builds of this process that ask it wait for: the kind of linker,
// and whether the linker is of the LLVM clang is, which a distributed
// build needs, since the index the linker writes is read by clang.
type linkerAnswer struct {
	once    sync.Once
	kind    linkerKind
	oneLLVM bool
}

// ltoCacheFlags returns the options that give the first link the
// link-time optimizer's cache, made if it is not there; none when the
// cache is off or cannot be made, or the linker is not one that keeps
// the optimizer's objects whole with its cache on, which then links as
// without the cache: LLVM's linker for ELF writes those objects empty
// once its cache is on. A path goes to the linker whole, after
// -Xlinker, so that a comma in it splits nothing.
func ltoCacheFlags(cc string, t platform.Target) []string {
	root, ok := CacheDir()
	if !ok {
		return nil
	}

	dir := filepath.Join(root, ltoCacheDir)
	after := strconv.FormatInt(int64(trimAfter.Seconds()), 10)
	every := strconv.FormatInt(int64(renewAfter.Seconds()), 10)
	var flags []string
	switch linkerOf(cc, t) {
	case appleLinker:
		flags = []string{linkerArg, "-cache_path_lto", linkerArg, dir, linkerArg, "-prune_after_lto", linkerArg, after, linkerArg, "-prune_interval_lto", linkerArg, every}
	case gnuLinker:
		flags = []string{linkerArg, "-plugin-opt=cache-dir=" + dir, linkerArg, "-plugin-opt=cache-policy=prune_after=" + after + "s:prune_interval=" + every + "s"}
	default:
		return nil
	}

	if os.MkdirAll(dir, 0o755) != nil {
		return nil
	}

	return flags
}

// importFlags returns the options that give ThinLTO's link the import
// limit, importLimit, in each linker's words.
func importFlags(cc string, t platform.Target) []string {
	switch linkerOf(cc, t) {
	case appleLinker:
		return []string{linkerArg, "-mllvm", linkerArg, importLimit}
	case gnuLinker, elfLLD:
		return []string{linkerArg, "-plugin-opt=" + importLimit}
	case coffLLD:
		return []string{linkerArg, "/mllvm:" + importLimit}
	}

	return nil
}

// distributed reports whether a release build for t runs ThinLTO's
// compiles itself: with LLVM's linkers, of the LLVM cc is.
func distributed(cc string, t platform.Target) bool {
	k := linkerOf(cc, t)
	return (k == elfLLD || k == coffLLD) && oneLLVM(cc, t)
}

// indexFlags returns the options that have the link for t write
// ThinLTO's index alone, each module's under dir at its path with root
// taken off, and link nothing.
func indexFlags(cc string, t platform.Target, root, dir string) []string {
	list := filepath.Join(dir, thinList)
	replace := root + ";" + dir + string(filepath.Separator)
	if linkerOf(cc, t) == coffLLD {
		return []string{linkerArg, "/thinlto-index-only:" + list, linkerArg, "/thinlto-prefix-replace:" + replace}
	}

	return []string{linkerArg, "--thinlto-index-only=" + list, linkerArg, "--thinlto-prefix-replace=" + replace}
}

// thinBackends runs ThinLTO for the objects of a release link with
// args: the index link, then each object of IR compiled to native code
// apart, as many at once as there are processors, or taken from the
// cache. It returns objs with each object of IR replaced, in its place,
// by its native object, and the others as they are, so that the final
// link reads them in the index link's order, with the compilers'
// output. An object the index link wrote no index for is native already.
func thinBackends(cc string, t platform.Target, dir string, args, objs []string, bindings []lower.Binding) ([]string, []byte, error) {
	root := commonDir(objs)
	index := filepath.Join(dir, thinDir)
	if err := os.MkdirAll(index, 0o755); err != nil {
		return nil, nil, err
	}

	cmd := append(append(append([]string{}, args...), outputFlag, filepath.Join(dir, firstLink)), objs...)
	cmd = append(append(append(cmd, LinkFlags(t, bindings)...), SystemLinkFlags(t)...), importFlags(cc, t)...)
	output, err := exec.Command(cc, append(cmd, indexFlags(cc, t, root, index)...)...).CombinedOutput()
	if err != nil {
		return nil, output, err
	}

	id, err := CompilerID(cc)
	if err != nil {
		return nil, output, err
	}

	flags := append(append(append(append([]string{}, Release...), TargetFlags(cc, t)...), lineTableFlags(t)...), sections...) // a section for each function and datum, which the final link drops when nothing reaches it
	natives := make([]string, len(objs))
	outs := make([][]byte, len(objs))
	errs := make([]error, len(objs))
	slots := make(chan struct{}, goruntime.NumCPU())
	var wg sync.WaitGroup
	native := map[string]bool{}
	for _, obj := range nativeObjects(dir, objs, bindings) {
		native[obj] = true
	}

	for i, obj := range objs {
		natives[i] = obj
		summary := filepath.Join(index, strings.TrimPrefix(obj, root)) + thinIndex
		if _, err := os.Stat(summary); err != nil {
			if native[obj] {
				continue
			}

			return nil, output, fmt.Errorf("the index link wrote no index for %s, an object of IR", obj)
		}

		wg.Add(1)
		go func(i int, obj, summary string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			natives[i], outs[i], errs[i] = thinBackend(cc, id, flags, obj, summary, filepath.Join(index, strconv.Itoa(i)+".o"))
		}(i, obj, summary)
	}

	wg.Wait()
	for i := range objs {
		output = append(output, outs[i]...)
		if errs[i] != nil {
			return nil, output, errs[i]
		}
	}

	return natives, output, nil
}

// thinBackend compiles the module obj of IR to native code with its
// index summary, into out, or takes it from Snello's cache, under a key
// of the compiler id, the flags, the module and its index, which says
// what the module imports and exports and where the modules it imports
// from are: a module that imports from the program's, which is in a
// directory of its own each build, is compiled again with it. A module
// made anew is written into the cache beside its entry and renamed into
// place, so that a build sees it whole or not at all; with the cache off
// or not writable, it is compiled into out.
func thinBackend(cc, id string, flags []string, obj, summary, out string) (string, []byte, error) {
	compile := func(to string) ([]byte, error) {
		return exec.Command(cc, append(append([]string{}, flags...), "-x", "ir", "-c", outputFlag, to, obj, "-fthinlto-index="+summary)...).CombinedOutput()
	}

	root, ok := CacheDir()
	if !ok {
		o, err := compile(out)
		return out, o, err
	}

	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%q\n", thinKey, id, flags)
	for _, f := range []string{obj, summary} {
		data, err := os.ReadFile(f)
		if err != nil {
			return "", nil, err
		}

		fmt.Fprintf(h, "%d\n", len(data))
		h.Write(data)
	}

	cache := filepath.Join(root, ltoCacheDir)
	entry := filepath.Join(cache, hex.EncodeToString(h.Sum(nil))[:thinKeyBytes]+".o")
	if UseEntry(entry) {
		return entry, nil, nil
	}

	if os.MkdirAll(cache, 0o755) != nil {
		o, err := compile(out)
		return out, o, err
	}

	f, err := os.CreateTemp(cache, thinNew+"*.o") // a name no other build of any process has
	if err != nil {
		o, err := compile(out)
		return out, o, err
	}

	tmp := f.Name()
	f.Close()
	o, err := compile(tmp)
	if err != nil {
		os.Remove(tmp)
		return "", o, err
	}

	if os.Rename(tmp, entry) != nil {
		os.Remove(tmp)
		if _, err := os.Stat(entry); err == nil { // another build made it, and holds it open
			return entry, o, nil
		}

		o, err := compile(out)
		return out, o, err
	}

	TrimEntries(cache)
	return entry, o, nil
}

// UseEntry reports whether the cache's object entry is there, and
// renews its time when it is, at most once every renewAfter, so that
// TrimEntries keeps what builds use.
func UseEntry(entry string) bool {
	fi, err := os.Stat(entry)
	if err != nil {
		return false
	}

	if time.Since(fi.ModTime()) > renewAfter {
		now := time.Now()
		os.Chtimes(entry, now, now)
	}

	return true
}

// TrimEntries removes the entries of the cache directory dir, objects
// under a key or being made, unused for trimAfter, looking at most once
// every renewAfter, as the runtime's entries are trimmed; trimThinMark
// keeps the time of the last look.
func TrimEntries(dir string) {
	mark := filepath.Join(dir, trimThinMark)
	if fi, err := os.Stat(mark); err == nil && time.Since(fi.ModTime()) < renewAfter {
		return
	}

	if f, err := os.Create(mark); err == nil {
		f.Close()
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	for _, e := range entries {
		if !thinEntry(e.Name()) {
			continue // the linkers' own cache's, which prunes itself
		}

		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > trimAfter {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// thinEntry reports whether name is one of the build's own entries in
// the cache of ThinLTO's objects, a module's object under its key or one
// being made, as against the linkers' own cache's.
func thinEntry(name string) bool {
	if strings.HasPrefix(name, thinNew) {
		return true
	}

	key, ok := strings.CutSuffix(name, ".o")
	if !ok || len(key) != thinKeyBytes {
		return false
	}

	_, err := hex.DecodeString(key)
	return err == nil
}

// commonDir returns the longest directory, ending in a separator, that
// every path of paths is in: the root of the file system at most.
func commonDir(paths []string) string {
	sep := string(filepath.Separator)
	common := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for common != filepath.Dir(common) && !strings.HasPrefix(p, common+sep) {
			common = filepath.Dir(common)
		}
	}

	if strings.HasSuffix(common, sep) {
		return common
	}

	return common + sep
}

// linkerOf returns the kind of linker cc links for t with.
func linkerOf(cc string, t platform.Target) linkerKind {
	return askLinker(cc, t).kind
}

// oneLLVM reports whether cc and the linker it links for t with are of
// one LLVM: the same major version of LLVM's clang and of LLVM's linker.
// Apple's clang is of no LLVM release, so it is of one LLVM with no lld.
func oneLLVM(cc string, t platform.Target) bool {
	return askLinker(cc, t).oneLLVM
}

// askLinker asks, once in a process for each clang and target, the
// linker cc links for t with to say its version, macOS's aside, whose
// linker is the system's: a Linux host's is the one clang's own
// configuration and the path decide, and LLVM's otherwise, lld-link for
// Windows. AskLinker asks it as the build starts, so that the answer is
// there by the link and is the linker's as it is.
func askLinker(cc string, t platform.Target) *linkerAnswer {
	v, _ := linkers.LoadOrStore(cc+"\x00"+t.String(), &linkerAnswer{})
	a := v.(*linkerAnswer)
	a.once.Do(func() {
		if t.OS == platform.Darwin {
			a.kind = appleLinker
			return
		}

		args := append(append(append([]string{}, TargetFlags(cc, t)...), linkerFlags(cc, t)...), linkerVersion)
		out, _ := exec.Command(cc, args...).CombinedOutput() // a link of nothing, which says the linker's version and fails
		line, _, _ := strings.Cut(string(out), "\n")
		a.kind = linkerSaying(line)
		if t.OS == platform.Windows && a.kind == elfLLD {
			a.kind = coffLLD
		}

		if id, err := CompilerID(cc); err == nil && !strings.Contains(id, appleClang) {
			major := versionMajor(id, clangVersion)
			a.oneLLVM = major != "" && major == versionMajor(line, lldMark+" ")
		}
	})

	return a
}

// versionMajor returns the major version that follows mark in s, the
// digits before its first dot, or "" when s has no mark or no digits
// after it.
func versionMajor(s, mark string) string {
	_, after, ok := strings.Cut(s, mark)
	if !ok {
		return ""
	}

	end := 0
	for end < len(after) && after[end] >= '0' && after[end] <= '9' {
		end++
	}

	return after[:end]
}

// AskLinker asks, apart, which linker cc links for t with, so that a
// build asks it beside its module's compile and its link finds the
// answer made.
func AskLinker(cc string, t platform.Target) {
	go askLinker(cc, t)
}

// linkerSaying returns the kind of ELF linker whose version is line,
// the first its --version prints: LLVM's, GNU's ld or gold, or one not
// known.
func linkerSaying(line string) linkerKind {
	switch {
	case strings.Contains(line, lldMark):
		return elfLLD
	case strings.HasPrefix(line, gnuLinkerName):
		return gnuLinker
	}

	return unknownLinker
}

// ltoObjects returns the objects the first link's optimizer wrote into
// dir, one for each module, in the order of their names: macOS's linker
// writes them into the directory keptObjects names, and LLVM's plugin
// and LLVM's linker for ELF beside the path they are given, that path
// and then the path with each module's number after it.
func ltoObjects(dir string, t platform.Target) ([]string, error) {
	var objs []string
	if t.OS == platform.Darwin {
		entries, err := os.ReadDir(filepath.Join(dir, keptObjects))
		if err != nil {
			return nil, err
		}

		for _, e := range entries {
			objs = append(objs, filepath.Join(dir, keptObjects, e.Name()))
		}
	} else {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}

		for _, e := range entries {
			if n, ok := strings.CutPrefix(e.Name(), keptObjects); ok && (n == "" || isDigits(n)) {
				objs = append(objs, filepath.Join(dir, e.Name()))
			}
		}
	}

	if len(objs) == 0 {
		return nil, fmt.Errorf("the link-time optimizer wrote no object into %s", dir)
	}

	slices.Sort(objs)
	return objs, nil
}

// isDigits reports whether s is decimal digits, one or more.
func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}

	return s != ""
}

// LTOFlag is the link-time optimization a release build for t compiles
// and links with, cc compiling: toolchain.ThinLTO, and full link-time
// optimization for gcc, which reads no ThinLTO, and for Windows with an
// lld-link of another LLVM than clang's, whose ThinLTO keeps no object of
// each module's for the final link and whose index clang cannot read.
func LTOFlag(cc string, t platform.Target) string {
	if IsGCC(cc) || t.OS == platform.Windows && !distributed(cc, t) {
		return toolchain.FullLTO
	}

	return toolchain.ThinLTO
}

// withoutLTO is args with every link-time optimization left out.
func withoutLTO(args []string) []string {
	return without(without(args, toolchain.ThinLTO), toolchain.FullLTO)
}
