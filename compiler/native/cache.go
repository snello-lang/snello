// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/toolchain"
	"github.com/snello-lang/snello/compiler/version"
	"github.com/snello-lang/snello/runtime"
)

// The runtime is compiled once for each compiler and set of flags and
// kept in a cache, as Go keeps its build cache and Zig its compiler_rt:
// a build then compiles only the program and links the runtime's
// objects. An entry is a directory named by its key, a hash of all
// that the objects depend on: the runtime's sources and headers, the
// compiler, identified by its path, size, time and version, and the
// flags. The system headers the runtime includes are recorded in the
// entry's manifest with their size and time when it is made, as the
// compiler's dependency files list them, and a build that finds one
// changed makes the entry anew, as ccache's direct mode and Make do.
//
// An entry is compiled in a directory of its own and renamed into
// place, so that a build sees an entry whole or not at all; of two
// builds that make one at once, the second to rename keeps the first's
// and drops its own. Builds of one process that miss the same key wait
// for the first. An entry's time is renewed when a build uses it, and
// the cache's one trimmer removes it once it is unused, as it does
// every kind of entry.

// CacheEnv names the cache's directory, and CacheOff is the value
// that keeps none.
const (
	CacheEnv = "SNELLO_CACHE"
	CacheOff = "off"
)

// A compiler's version is kept in compilerDir in the cache under a hash
// of what identifies the compiler, so that a build asks a compiler for
// it once and not every time: 12 ms of each build. The version is kept
// only for a driver that is itself the compiler it runs, as its -###
// says, clang's, or one of Apple's launchers below; any other, ccache's
// or a script that picks a compiler by an environment variable, may run
// another compiler with its own file and that compiler's unchanged, so
// its record is launcherRecord and each build asks the version, without
// asking -### again. gcc's driver runs gccCompiler, a file of its own,
// and is asked each build, as a launcher in front of gcc is. Apple's compilers in
// /usr/bin, appleShims, are launchers of the clang of the developer
// directory chosen by developerDirEnv or by xcodeSelectLink, whichever
// toolchain toolchainsEnv names, with the SDK sdkRootEnv names, so the
// launcher's own file never changes when Xcode does: a launcher is
// identified by the compilers it may start, those of appleCompilers
// under the developer directory, or under each of appleDeveloperDirs
// when none is chosen.
const (
	compilerDir     = KindCompiler
	appleShims      = "/usr/bin/"
	developerDirEnv = "DEVELOPER_DIR"
	xcodeSelectLink = "/var/db/xcode_select_link"
	toolchainsEnv   = "TOOLCHAINS"
	sdkRootEnv      = "SDKROOT"
	gccCompiler     = "cc1"
	launcherRecord  = "a launcher: the version is asked each build\n"
)

const (
	cacheVersion = "snello runtime cache 1" // a change to what an entry holds or how its key is made
	manifestName = "manifest"
)

var (
	appleCompilers     = []string{"Toolchains/XcodeDefault.xctoolchain/usr/bin/clang", "usr/bin/clang"}
	appleDeveloperDirs = []string{"/Applications/Xcode.app/Contents/Developer", "/Library/Developer/CommandLineTools"}
)

var (
	fillsMu sync.Mutex
	fills   = make(map[string]*runtimeFill)
)

// testHookBeforeRename, when set, runs before a made entry is renamed
// into place, for a test to make the entry first, as another build
// would; testHookBeforeCompile runs before the files of work are
// compiled, for a test to remove them, as another compiler's look would.
var (
	testHookBeforeRename  func(work, entry string)
	testHookBeforeCompile func(work string)
)

// compilerEnvVars are the environment variables a C compiler reads that
// change what it compiles: where it looks for headers, and on Apple
// systems which SDK it compiles against and for which release.
var compilerEnvVars = []string{"CPATH", "C_INCLUDE_PATH", "SDKROOT", "MACOSX_DEPLOYMENT_TARGET"}

var (
	runtimeSumOnce sync.Once
	runtimeSumVal  []byte
)

var compilerIDs sync.Map // the version of each compiler, by its path, size and time

// selfID identifies the running compiler: the path of its executable
// after its links, and, after a line's end, the file's size and time,
// which a compiler installed or rebuilt in place changes. The code the
// compiler writes and the standard library it embeds are its own, so
// that what it made of them, kept under this, is never taken for another
// compiler's.
var selfID = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}

	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}

	stamp, err := fileStamp(path)
	if err != nil {
		return "", err
	}

	return path + "\n" + stamp, nil
})

// A runtimeFill is one making of an entry, which the builds of this
// process that miss the same key wait for.
type runtimeFill struct {
	done   chan struct{}
	objs   []string
	output []byte
	err    error
}

// A cacheError is a failure of the cache itself, a directory that
// cannot be made or a dependency file that cannot be read, as against
// the compiler failing to compile the runtime: a build meeting one
// compiles the runtime beside the program, as before the cache.
type cacheError struct{ err error }

// CacheDir returns the directory Snello keeps what it need not make
// twice in: SNELLO_CACHE when it names one, else snello/ in the user's
// cache directory. SNELLO_CACHE=off, or no cache directory at all,
// turns the cache off.
func CacheDir() (string, bool) {
	dir := os.Getenv(CacheEnv)
	switch dir {
	case CacheOff:
		return "", false
	case "":
		user, err := os.UserCacheDir()
		if err != nil {
			return "", false
		}

		dir = filepath.Join(user, "snello")
	}

	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // a relative SNELLO_CACHE would move with the working directory
	}

	return dir, true
}

// VersionDir returns the directory of the cache that holds what this
// version of Snello keeps, a directory for each kind of entry, named
// after the version, and whether there is one: none with the cache off.
func VersionDir() (string, bool) {
	root, ok := CacheDir()
	if !ok {
		return "", false
	}

	return filepath.Join(root, version.Current), true
}

// cacheRoot returns the directory the runtime's entries are kept in,
// runtime/ in this version's directory of the cache; with the cache off,
// every build compiles the runtime.
func cacheRoot() (string, bool) {
	dir, ok := VersionDir()
	if !ok {
		return "", false
	}

	return filepath.Join(dir, KindRuntime), true
}

func (e cacheError) Error() string { return "runtime cache: " + e.err.Error() }
func (e cacheError) Unwrap() error { return e.err }

// RuntimeObjects returns the objects of the runtime's files compiled by
// cc with args for the target t, and the compiler's output when it
// ran: from the cache, or made into it; with the cache off, the files
// are written into dir and compiled there. A runtime that is to be
// compiled is first held to the C library it is compiled against, as
// checkCLibrary says, so that a build the cache answers runs no
// compiler for it.
func RuntimeObjects(dir, cc string, t platform.Target, args []string) (objs []string, output []byte, err error) {
	root, ok := cacheRoot()
	if !ok {
		return compileRuntime(dir, cc, t, args)
	}

	key, err := runtimeKey(cc, args)
	if err != nil {
		return compileRuntime(dir, cc, t, args) // no such compiler: the build reports it as it always has
	}

	entry := filepath.Join(root, key)
	if objs, ok := lookup(entry); ok {
		return objs, nil, nil
	}

	fillsMu.Lock()
	f := fills[key]
	if f == nil {
		f = &runtimeFill{done: make(chan struct{})}
		fills[key] = f
		fillsMu.Unlock()
		f.objs, f.output, f.err = fill(root, entry, cc, t, args)
		close(f.done)
		fillsMu.Lock()
		delete(fills, key)
		fillsMu.Unlock()
	} else {
		fillsMu.Unlock()
		<-f.done
	}

	var ce cacheError
	if errors.As(f.err, &ce) {
		return compileRuntime(dir, cc, t, args) // the cache cannot be used: the build goes on without it
	}

	return f.objs, f.output, f.err
}

// compileRuntime writes the runtime's files into dir and compiles them
// there for t, as a build did before the cache.
func compileRuntime(dir, cc string, t platform.Target, args []string) ([]string, []byte, error) {
	if err := checkCLibrary(cc, t); err != nil {
		return nil, nil, err
	}

	if err := writeRuntime(dir); err != nil {
		return nil, nil, err
	}

	return Objects(cc, args, runtime.Paths(dir))
}

// checkCLibrary returns a *toolchain.OldGlibcError when the runtime of
// a build for t would be compiled by cc against a glibc older than the
// oldest Snello supports, whose headers it may not compile against and
// which no supported distribution has, and nil otherwise: on
// Linux, the target's own, a sysroot's when t names one, as the
// runtime's compile reads them.
func checkCLibrary(cc string, t platform.Target) error {
	if t.OS != platform.Linux {
		return nil
	}

	return toolchain.CheckGlibc(cc, TargetFlags(cc, t))
}

// writeRuntime writes the runtime's sources and headers into dir.
func writeRuntime(dir string) error {
	for name, data := range runtime.Files() {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}

	return nil
}

// WriteHeaders writes the runtime's headers into dir, which a
// package's C includes.
func WriteHeaders(dir string) error {
	for name, data := range runtime.Files() {
		if !strings.HasSuffix(name, ".h") {
			continue
		}

		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}

	return nil
}

// runtimeObjectPaths returns the paths of the runtime's objects in the
// entry or directory dir, in the order the runtime lists its files.
func runtimeObjectPaths(dir string) []string {
	paths := runtime.Paths(dir)
	for i, p := range paths {
		paths[i] = strings.TrimSuffix(p, ".c") + ".o"
	}

	return paths
}

// runtimeKey returns the key of the entry for the runtime compiled by
// cc with args.
func runtimeKey(cc string, args []string) (string, error) {
	id, err := CompilerID(cc)
	if err != nil {
		return "", err
	}

	return keyOf(runtimeSum(), id, args, compilerEnv()), nil
}

// compilerEnv returns the values of the variables the compiler reads,
// each named, for the key.
func compilerEnv() []string {
	env := make([]string, len(compilerEnvVars))
	for i, name := range compilerEnvVars {
		env[i] = name + "=" + os.Getenv(name)
	}

	return env
}

// keyOf makes a key of the hash of the runtime's files, the compiler's
// identity, the flags and the compiler's environment.
func keyOf(sum []byte, compiler string, args, env []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%x\n%s\n", cacheVersion, sum, compiler)
	for _, a := range args {
		fmt.Fprintf(h, "%s\x00", a)
	}

	h.Write([]byte{'\n'})
	for _, e := range env {
		fmt.Fprintf(h, "%s\x00", e)
	}

	return hex.EncodeToString(h.Sum(nil))[:32]
}

// runtimeSum returns the hash of the runtime's sources and headers, by
// name, made once.
func runtimeSum() []byte {
	runtimeSumOnce.Do(func() {
		files := runtime.Files()
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}

		sort.Strings(names)
		h := sha256.New()
		for _, name := range names {
			fmt.Fprintf(h, "%s %d\n", name, len(files[name]))
			h.Write(files[name])
		}

		runtimeSumVal = h.Sum(nil)
	})

	return runtimeSumVal
}

// IsGCC reports whether the compiler cc is gcc, by what it says its
// version is: gcc's flags are gcc's alone.
func IsGCC(cc string) bool {
	id, err := CompilerID(cc)
	return err == nil && !strings.Contains(strings.ToLower(id), "clang")
}

// CompilerID identifies the compiler cc: the path it resolves to, the
// file's size and time, which a compiler rebuilt in place changes, those
// of the compilers an Apple launcher may start, and what it says its
// version is, asked once per compiler and kept in the cache. A compiler
// that cannot be found or does not run is a *toolchain.MissingError,
// which says why and how to install one.
func CompilerID(cc string) (string, error) {
	path, err := exec.LookPath(cc)
	if err != nil {
		return "", toolchain.Require(cc, toolchain.EnvOf(cc))
	}

	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	stamp, known, err := compilerStamp(path)
	if err != nil {
		return "", err
	}

	if v, ok := compilerIDs.Load(stamp); ok {
		return v.(string), nil
	}

	kept, launcher := "", false
	if record, ok := cacheRecord(compilerDir, stamp); ok && known {
		kept = record
		if data, err := os.ReadFile(kept); err == nil {
			UseEntry(kept)
			if launcher = string(data) == launcherRecord; !launcher {
				id := stamp + "\n" + string(data)
				compilerIDs.Store(stamp, id)
				return id, nil
			}
		}
	}

	version, err := exec.Command(path, "--version").Output()
	if err != nil {
		var stderr []byte
		if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
			stderr = exit.Stderr
		}

		return "", toolchain.Unusable(cc, toolchain.EnvOf(cc), stderr, err) // a compiler that is there and does not run, as the launcher of one not installed
	}

	if kept != "" && !launcher {
		record := []byte(launcherRecord)
		if isAppleShim(path) || runsItself(path) {
			record = version
		}

		KeepFile(kept, record)
	}

	id := stamp + "\n" + string(version)
	compilerIDs.Store(stamp, id)
	return id, nil
}

// BuildDir returns the directory of the cache that holds what this build
// of Snello made for itself alone, PackagesDir and LTODir, and whether
// there is one: none with the cache off, or when the compiler cannot say
// what it is. It is named by a hash of selfID (buildName), and its
// record, written at the first call that finds none, holds selfID itself,
// by which the trimmer knows when the executable is gone (buildGone).
func BuildDir() (string, bool) {
	dir, self, ok := buildPath()
	if !ok {
		return "", false
	}

	record := filepath.Join(dir, buildRecord)
	if _, err := os.Stat(record); err != nil {
		KeepFile(record, []byte(self))
	}

	return dir, true
}

// buildPath returns the path BuildDir gives, made or not, and selfID.
func buildPath() (dir, self string, ok bool) {
	root, ok := VersionDir()
	self, err := selfID()
	if !ok || err != nil {
		return "", "", false
	}

	return filepath.Join(root, KindBuilds, buildName(self)), self, true
}

// buildName names the directory of the build of Snello self, as selfID
// identifies it.
func buildName(self string) string {
	sum := sha256.Sum256([]byte(self))
	return hex.EncodeToString(sum[:buildNameBytes])
}

// KeepFile writes data to path whole, through a file of its own renamed
// into place, so that a reader sees all of it or none; a cache that
// cannot be written is passed over, what it would keep made again by
// the next build.
func KeepFile(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}

	f, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return
	}

	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Rename(f.Name(), path) != nil {
		os.Remove(f.Name())
	}
}

// compilerStamp is what identifies the compiler at path, without asking
// it: its size and time, and for an Apple launcher those of every
// compiler it may start and what chooses among them; known says whether
// the stamp changes whenever the compiler does, so that the version
// kept for it can be trusted, which an Apple launcher whose compilers
// are not found leaves unsaid.
func compilerStamp(path string) (string, bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", false, err
	}

	stamp := path + " " + stampOf(fi)
	if !isAppleShim(path) {
		return stamp, true, nil
	}

	dirs := appleDeveloperDirs
	if dir := os.Getenv(developerDirEnv); dir != "" {
		dirs = []string{dir}
	} else if dir, err := os.Readlink(xcodeSelectLink); err == nil {
		dirs = []string{dir}
	}

	var b strings.Builder
	b.WriteString(stamp)
	for _, env := range []string{toolchainsEnv, sdkRootEnv} { // what chooses among the compilers, each as name="value"
		b.WriteByte(' ')
		b.WriteString(env)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(os.Getenv(env)))
	}
	found := false
	for _, dir := range dirs {
		for _, rel := range appleCompilers {
			compiler := filepath.Join(dir, rel)
			if st, err := fileStamp(compiler); err == nil {
				b.WriteByte(' ')
				b.WriteString(compiler)
				b.WriteByte(' ')
				b.WriteString(st)
				found = true
			}
		}
	}

	return b.String(), found, nil
}

// runsItself reports whether the driver at path is the compiler it runs
// for C, the same file after its links, as its -### says without
// running it, and so whether its own stamp changes whenever that
// compiler does; a launcher, ccache's or a script that picks a compiler
// by an environment variable, is not, nor a driver whose -### says no
// compiler.
func runsItself(path string) bool {
	driven, ok := drivenCompiler(path)
	if !ok {
		return false
	}

	a, err := os.Stat(path)
	if err != nil {
		return false
	}

	b, err := os.Stat(driven)
	return err == nil && os.SameFile(a, b)
}

// isAppleShim reports whether path is one of Apple's launchers in
// /usr/bin, whose stamp names the compilers it may start and what
// chooses among them (compilerStamp).
func isAppleShim(path string) bool {
	return strings.HasPrefix(path, appleShims) && platform.Host().OS == platform.Darwin
}

// drivenCompiler is the compiler the driver at path runs for C, as its
// -### says without running it: the line of clang's that gives the
// compiler -cc1 after it, or gcc's whose program is cc1. ok is false
// for a driver that says neither, whose version is then not kept.
func drivenCompiler(path string) (string, bool) {
	out, err := exec.Command(path, "-###", "-x", "c", "-c", "-o", os.DevNull, os.DevNull).CombinedOutput()
	if err != nil {
		return "", false
	}

	return parseDriven(string(out))
}

// parseDriven reads the compiler a driver's -### lines name: each line's
// program, quoted, its escapes read, or up to the first space, is the
// compiler when -cc1 follows it or its name is cc1.
func parseDriven(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		program, rest := line, ""
		if strings.HasPrefix(line, `"`) {
			end := strings.Index(line[1:], `" `)
			if end < 0 {
				continue
			}

			unquoted, err := strconv.Unquote(line[:end+2])
			if err != nil {
				continue
			}

			program, rest = unquoted, line[end+3:]
		} else {
			program, rest, _ = strings.Cut(line, " ")
		}

		name := strings.TrimSuffix(filepath.Base(program), ".exe")
		if strings.HasPrefix(rest, `"-cc1"`) || strings.HasPrefix(rest, "-cc1 ") || name == gccCompiler {
			return program, true
		}
	}

	return "", false
}

// cacheRecord is the path of the cache's record of key in its directory
// dir, under the key's hash, or false with the cache off.
func cacheRecord(dir, key string) (string, bool) {
	root, ok := VersionDir()
	if !ok {
		return "", false
	}

	sum := sha256.Sum256([]byte(key))
	return filepath.Join(root, dir, hex.EncodeToString(sum[:])), true
}

// fileStamp is the file at path's size and time, which a compiler
// installed or rebuilt in place changes.
func fileStamp(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}

	return stampOf(fi), nil
}

// stampOf is fi's size and time.
func stampOf(fi os.FileInfo) string {
	return strconv.FormatInt(fi.Size(), 10) + " " + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
}

// lookup returns the objects of the entry, when it is whole and the
// headers it was made from are as they were. An entry whose headers
// changed is set aside, to be made anew.
func lookup(entry string) ([]string, bool) {
	data, err := os.ReadFile(filepath.Join(entry, manifestName))
	if err != nil {
		if _, statErr := os.Stat(entry); statErr == nil {
			SetAside(entry) // a directory with no manifest: left by a removal that stopped, or damaged
		}

		return nil, false
	}

	if !headersUnchanged(data) {
		SetAside(entry)
		return nil, false
	}

	objs := runtimeObjectPaths(entry)
	for _, obj := range objs {
		if _, err := os.Stat(obj); err != nil {
			SetAside(entry)
			return nil, false
		}
	}

	UseEntry(entry)
	return objs, true
}

// headersUnchanged reports whether every header a manifest lists has
// the size and time it had when the entry was made.
func headersUnchanged(manifest []byte) bool {
	for _, line := range strings.Split(string(manifest), "\n") {
		if line == "" || line == cacheVersion {
			continue
		}

		size, rest, ok1 := strings.Cut(line, " ")
		mtime, path, ok2 := strings.Cut(rest, " ")
		if !ok1 || !ok2 {
			return false
		}

		if st, err := fileStamp(path); err != nil || st != line[:len(size)+1+len(mtime)] { // the line's stamp, before its path
			return false
		}
	}

	return true
}

// SetAside renames a stale entry out of the way, so that it can be made
// anew under its name; the trimmer removes it at its next look. A build
// that looked the entry up just before, and has not yet read its
// objects, finds them gone at its link and makes them again
// (EntryGoneError).
func SetAside(entry string) {
	stale := entry + staleEntry + strconv.FormatInt(time.Now().UnixNano(), 36)
	if os.Rename(entry, stale) == nil { // another build may have done it first
		now := time.Now()
		os.Chtimes(stale, now, now) // left an hour from now, by the trimmer's count
	}
}

// fill makes the entry: compiles the runtime for t in a directory of
// its own under root, with the compiler writing the headers each file
// read, records those in the manifest, and renames the directory into
// place.
func fill(root, entry, cc string, t platform.Target, args []string) ([]string, []byte, error) {
	if objs, ok := lookup(entry); ok {
		return objs, nil, nil // made by another build of this process since the first look
	}

	if err := checkCLibrary(cc, t); err != nil {
		return nil, nil, err // the build's: it would fail without the cache too
	}

	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, nil, cacheError{err}
	}

	work, err := os.MkdirTemp(root, NewEntry)
	if err != nil {
		return nil, nil, cacheError{err}
	}

	if err := writeRuntime(work); err != nil {
		os.RemoveAll(work)
		return nil, nil, cacheError{err}
	}

	if testHookBeforeCompile != nil {
		testHookBeforeCompile(work)
	}

	_, output, err := Objects(cc, append(append([]string{}, args...), "-MD"), runtime.Paths(work))
	if err != nil && gone(work) {
		return nil, output, cacheError{err} // removed beside the compiler: the cache's, and not the files'
	}

	if err != nil {
		os.RemoveAll(work)
		return nil, output, err // the compiler's: the build would fail without the cache too
	}

	manifest, err := headerManifest(work)
	if err != nil {
		os.RemoveAll(work)
		return nil, output, cacheError{err}
	}

	if err := os.WriteFile(filepath.Join(work, manifestName), manifest, 0o644); err != nil {
		os.RemoveAll(work)
		return nil, output, cacheError{err}
	}

	tidy(work)
	if testHookBeforeRename != nil {
		testHookBeforeRename(work, entry)
	}

	if err := os.Rename(work, entry); err != nil {
		if objs, ok := lookup(entry); ok {
			os.RemoveAll(work) // another build made it first
			return objs, output, nil
		}

		if err := os.Rename(work, entry); err != nil { // lookup set a damaged entry aside; a second failure is the cache's
			os.RemoveAll(work)
			return nil, output, cacheError{err}
		}
	}

	return runtimeObjectPaths(entry), output, nil
}

// headerManifest reads the dependency files the compiler wrote beside
// each object in dir, and returns the manifest of the headers they name
// outside dir, each with its size and time: the system's headers, which
// the key does not hold. The runtime's own are in the key.
func headerManifest(dir string) ([]byte, error) {
	seen := make(map[string]bool)
	var paths []string
	for _, src := range runtime.Paths(dir) {
		data, err := os.ReadFile(strings.TrimSuffix(src, ".c") + ".d")
		if err != nil {
			return nil, err
		}

		for _, dep := range depfilePaths(data) {
			if !filepath.IsAbs(dep) {
				continue // the runtime's own, beside the file
			}

			if rel, err := filepath.Rel(dir, dep); err == nil && !strings.HasPrefix(rel, "..") {
				continue
			}

			if !seen[dep] {
				seen[dep] = true
				paths = append(paths, dep)
			}
		}
	}

	sort.Strings(paths)
	var b bytes.Buffer
	b.WriteString(cacheVersion)
	b.WriteString("\n")
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}

		b.WriteString(stampOf(fi))
		b.WriteByte(' ')
		b.WriteString(p)
		b.WriteByte('\n')
	}

	return b.Bytes(), nil
}

// depfilePaths returns the prerequisites a dependency file in Make's
// form lists, the target before the first colon left out: one path
// after another, separated by white space, a line continued by a
// backslash, and Make's escapes undone, a backslash before a space or
// a #, and a $ doubled.
func depfilePaths(data []byte) []string {
	s := string(data)
	var paths []string
	var cur strings.Builder
	target := true // up to the first unescaped colon
	flush := func() {
		if cur.Len() > 0 && !target {
			paths = append(paths, cur.String())
		}

		cur.Reset()
	}

	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '\\' && i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '#'):
			cur.WriteByte(s[i+1])
			i++
		case ch == '$' && i+1 < len(s) && s[i+1] == '$':
			cur.WriteByte('$')
			i++
		case ch == '\\' && i+1 < len(s) && (s[i+1] == '\n' || s[i+1] == '\r'):
			flush()
			i++
		case ch == ':' && target && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\n' || s[i+1] == '\r' || s[i+1] == '\t'):
			cur.Reset()
			target = false
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			flush()
		default:
			cur.WriteByte(ch)
		}
	}

	flush()
	return paths
}

// tidy removes from a made entry all but the objects and the manifest.
func tidy(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	for _, e := range entries {
		if name := e.Name(); name != manifestName && !strings.HasSuffix(name, ".o") {
			os.Remove(filepath.Join(dir, name))
		}
	}
}
