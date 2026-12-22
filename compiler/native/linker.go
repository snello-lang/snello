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
	// directory: the linker removes its own files there unused for
	// trimAfter, looking at most once every trimEvery, as the cache's
	// trimmer does every other entry.
	ltoCacheDir = KindLTO

	// importLimit is the most IR instructions a function of one module
	// may have for ThinLTO to import it into another, where the inliner
	// may write it into its callers: the size of the largest runtime
	// function a program's loops call, the map's lookup, 173, which the
	// optimizer's own limit, 100, left out, so that a map lookup in a
	// loop stayed a call.
	importLimit = "-import-instr-limit=200"

	// InterleavedOff turns off the loop vectorizer's interleaved
	// accesses, which group loads of one array at a constant stride
	// into one wide load and a shuffle, in every compile and link-time
	// optimization of a build. clang 19 groups a load whose index wraps,
	// alphabet[(i*7) & 63], as if it did not: the wide load of 112 bytes
	// reads past the 64 the array has, and the shuffle picks bytes from
	// past it, so that a release build read memory no bounds check
	// allowed. The same loop in C, compiled by clang 19.1.7 at -O2 for
	// arm64, writes the wrong bytes, and right ones with this option
	// alone; every other vectorization stays on.
	InterleavedOff = "-enable-interleaved-mem-accesses=false"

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

	// thinKeyBytes is the length of the key of an entry of ThinLTO's
	// objects, hexadecimal.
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

// ltoLLVMOptions are the options ThinLTO's link gives LLVM (ltoOptions),
// which also name the link-time optimizer's cache (ltoCacheFlags).
var ltoLLVMOptions = []string{importLimit, InterleavedOff}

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
// -Xlinker, so that a comma in it splits nothing. The linker is given
// the rules the cache's trimmer keeps every other entry by: it removes
// its files unused for trimAfter, looking at most once every trimEvery;
// and GNU's, whose policy takes a size in bytes, holds them under
// cacheBound by its own record of their use, which macOS's linker has
// no option for, so that there the trimmer's bound alone holds them.
func ltoCacheFlags(cc string, t platform.Target) []string {
	root, ok := CacheDir()
	if !ok {
		return nil
	}

	dir := filepath.Join(root, ltoCacheDir, ltoCacheName(ltoLLVMOptions))
	after := strconv.FormatInt(int64(trimAfter.Seconds()), 10)
	every := strconv.FormatInt(int64(trimEvery.Seconds()), 10)
	var flags []string
	switch linkerOf(cc, t) {
	case appleLinker:
		flags = []string{linkerArg, "-cache_path_lto", linkerArg, dir, linkerArg, "-prune_after_lto", linkerArg, after, linkerArg, "-prune_interval_lto", linkerArg, every}
	case gnuLinker:
		flags = []string{linkerArg, "-plugin-opt=cache-dir=" + dir, linkerArg, "-plugin-opt=cache-policy=prune_after=" + after + "s:prune_interval=" + every + "s:cache_size_bytes=" + strconv.FormatInt(cacheBound, 10)}
	default:
		return nil
	}

	if os.MkdirAll(dir, 0o755) != nil {
		return nil
	}

	return flags
}

// ltoCacheName names the link-time optimizer's cache, a directory in
// the cache's directory for it, by the options a link gives LLVM, which
// LLVM's key for an object leaves out: an object optimized under other
// options is never taken for one under these. The trimmer looks into a
// directory of this name and treats each file there as the linker's
// own (trimKind), so a cache of options no longer given goes file by
// file, oldest first, as the cache's bound asks.
func ltoCacheName(options []string) string {
	sum := sha256.Sum256([]byte(strings.Join(options, "\n")))
	return ltoOptionsPrefix + hex.EncodeToString(sum[:8])
}

// ltoOptions returns the options ThinLTO's link gives LLVM, in each
// linker's words: the import limit, importLimit, and the interleaved
// accesses turned off, InterleavedOff.
func ltoOptions(cc string, t platform.Target) []string {
	return llvmLinkOptions(cc, t, ltoLLVMOptions)
}

// llvmLinkOptions returns the LLVM options given in each linker's
// words, for the link-time optimizer the link runs.
func llvmLinkOptions(cc string, t platform.Target, options []string) []string {
	return linkOptionsFor(linkerOf(cc, t), t.OS, options)
}

// linkOptionsFor writes the LLVM options for a linker of the kind kind
// on the system system. A linker not recognised, mold among them, is
// given the form the link already gives it on its system: the plugin's
// options where the link passes it -plugin-opt (Link), macOS's and
// lld-link's own on theirs.
func linkOptionsFor(kind linkerKind, system string, options []string) []string {
	if kind == unknownLinker {
		switch system {
		case platform.Darwin:
			kind = appleLinker
		case platform.Windows:
			kind = coffLLD
		default:
			kind = gnuLinker
		}
	}

	var flags []string
	for _, option := range options {
		switch kind {
		case appleLinker:
			flags = append(flags, linkerArg, "-mllvm", linkerArg, option)
		case gnuLinker, elfLLD:
			flags = append(flags, linkerArg, "-plugin-opt="+option)
		case coffLLD:
			flags = append(flags, linkerArg, "/mllvm:"+option)
		}
	}

	return flags
}

// backendFlags are the options of ThinLTO's compile of one module the
// build runs itself: the release's, the target's, the line tables and
// a section for each function and datum, which the final link drops
// when nothing reaches it, and the vectorizer's interleaved accesses
// turned off (InterleavedOff), since this compile is where the module
// is optimized.
func backendFlags(cc string, t platform.Target) []string {
	flags := append(append(append(append([]string{}, Release...), TargetFlags(cc, t)...), lineTableFlags(t)...), sections...)
	return append(flags, "-mllvm", InterleavedOff)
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
	cmd = append(append(append(cmd, LinkFlags(t, bindings)...), SystemLinkFlags(t)...), ltoOptions(cc, t)...)
	output, err := exec.Command(cc, append(cmd, indexFlags(cc, t, root, index)...)...).CombinedOutput()
	if err != nil {
		return nil, output, err
	}

	id, err := CompilerID(cc)
	if err != nil {
		return nil, output, err
	}

	flags := backendFlags(cc, t)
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

	f, err := os.CreateTemp(cache, newObject+"*.o") // a name no other build of any process has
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

	return entry, o, nil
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
// dir, the directory the link made for them and gave it, one for each
// module, in the order of their names: every file of the directory,
// which no other link writes into.
func ltoObjects(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	objs := make([]string, len(entries))
	for i, e := range entries {
		objs[i] = filepath.Join(dir, e.Name())
	}

	if len(objs) == 0 {
		return nil, fmt.Errorf("the link-time optimizer wrote no object into %s", dir)
	}

	slices.Sort(objs)
	return objs, nil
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
