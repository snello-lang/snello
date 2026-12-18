// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package toolchain checks what a build needs from the system it runs
// on: clang, which reads the IR the LLVM backend writes, a link with
// link-time optimization, which a release build links with, and a C
// compiler, which a debug build compiles and links with; and
// says, for each thing missing, the command that installs it on that
// system. Each check tries the thing, as a build would use it, rather
// than read a version number, since vendors number their clang each
// their own way. The backend finds its compilers through it, reports
// one that cannot be started or cannot run as its errors say, and the
// driver's doctor runs every check.
package toolchain

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/snello-lang/snello/compiler/platform"
)

const (
	// The compilers a build runs, by the names it looks for them under
	// on the path, unless the environment variables CLANG and CC name
	// others, as every build tool reads them; pathEnv is the path, and
	// commandName the snello command, whose directory the path should
	// hold.
	clangName   = "clang"
	ccName      = "cc"
	ClangEnv    = "CLANG"
	CCEnv       = "CC"
	pathEnv     = "PATH"
	commandName = "snello"

	// gitName is the git a build runs to fetch a module required by
	// version, and gitNeed why the doctor checks it, which a build
	// needs for nothing else.
	gitName = "git"
	gitNeed = "a build needs it only to fetch a module a require line names by version"

	// gitDownloads is git's own page of downloads, which names the
	// command that installs it on every system and distribution, kept
	// current by git's project rather than by a table of Snello's.
	gitDownloads = "https://git-scm.com/downloads"

	// MinClang is the oldest clang that reads the IR the LLVM backend
	// writes, whose pointers are opaque, ptr; irProbe is a module of
	// that IR, which the clang check compiles.
	MinClang = 15
	irProbe  = "define ptr @snello_probe(ptr %p) {\n  ret ptr %p\n}\n"

	// cProbe is a program of C, which the C compiler check compiles and
	// the link check links with link-time optimization; libraryProbe one
	// that uses the C library, its header and a function of it, which
	// the check of Windows' Build Tools builds; and the probes' files,
	// written into a directory of their own.
	cProbe       = "int main(void) { return 0; }\n"
	libraryProbe = "#include <stdio.h>\nint main(void) { return puts(\"\") < 0; }\n"
	irFile       = "probe.ll"
	cFile        = "probe.c"
	libraryFile  = "library.c"
	irObject     = "probe-ir.o"
	cObject      = "probe-c.o"
	binaryFile   = "probe"
	probeDir     = "snello-doctor"
	probeMode    = 0o644

	// The flags the probes run the compilers with, as a build runs them;
	// irLanguage makes a compiler read the probe as IR, which one that
	// reads no IR refuses rather than pass the file to its linker.
	versionFlag  = "--version"
	compileFlag  = "-c"
	outputFlag   = "-o"
	optimizeFlag = "-O2"
	// ThinLTO is the link-time optimization a release build asks of
	// clang: each module optimized apart, with the functions it inlines
	// imported from the others, so that a module no edit changed is
	// optimized once and kept, the runtime's among them; FullLTO is
	// link-time optimization over every module as one, for gcc, which
	// reads no ThinLTO, and a link of another LLVM than clang's.
	ThinLTO = "-flto=thin"
	FullLTO = "-flto"

	languageFlag = "-x"
	irLanguage   = "ir"
	useLLD       = "-fuse-ld=lld" // LLVM's linker, which a link for Windows takes: Microsoft's reads no object of clang's link-time optimization

	// The systems whose install command a fix names, by runtime.GOOS
	// and by the ID and ID_LIKE of os-release, which a Linux system
	// describes itself in.
	darwin  = "darwin"
	linux   = "linux"
	windows = "windows"
	debian  = "debian"
	ubuntu  = "ubuntu"
	fedora  = "fedora"
	arch    = "arch"
	alpine  = "alpine"

	// buildTools is what a build on Windows needs beside clang: the SDK
	// and the C runtime Visual Studio's Build Tools install, which clang
	// finds by itself; buildToolsCheck names its check.
	buildTools      = "Visual Studio's Build Tools with the C++ workload"
	llvmPathNote    = `, then add C:\Program Files\LLVM\bin to your Path and open a new window`
	buildToolsCheck = "Visual Studio's Build Tools"

	// The keys of os-release a system is named by, and its release, and
	// what may quote a value; lineEnd ends a line a compiler prints.
	idKey      = "ID="
	idLikeKey  = "ID_LIKE="
	versionKey = "VERSION_ID="
	quotes     = `"'`
	lineEnd    = "\n"

	// The C library a Linux build compiles against, read by preprocessing
	// libcProbe, a header every C library has, with preprocessFlags,
	// which list the macros it defines, each on a line of defineWord, its
	// name and its value: glibc's headers give its version by glibcMajor
	// and glibcMinor, and musl's give none, which the doctor names by
	// the target clang builds for, as machineFlag asks it. libcCheck
	// names the doctor's check, and supported the distributions whose
	// glibc is the oldest supported or newer, for the fix of an older
	// one.
	libcProbe   = "#include <stdio.h>\n"
	glibcMajor  = "__GLIBC__"
	glibcMinor  = "__GLIBC_MINOR__"
	defineWord  = "#define"
	machineFlag = "-dumpmachine"
	libcCheck   = "C library"
	supported   = "Ubuntu 22.04, Debian 12, Red Hat Enterprise Linux 9, Amazon Linux 2023 or newer"

	// Why a compiler cannot be used, as MissingError says it: it is on
	// no directory of the path, it is found only through a relative
	// directory of the path, which a build does not run from, or it is
	// there and fails to run; reasonStart opens what follows a reason.
	notFound    = "not found"
	foundByDot  = "found only through a relative directory of PATH, which a build does not run from"
	failsToRun  = "cannot run"
	reasonStart = ": "
)

// preprocessFlags preprocess a program read from standard input as C,
// and list the macros it defines in place of its text.
var preprocessFlags = []string{"-E", "-dM", languageFlag, "c", "-"}

// MinGlibc is the oldest glibc Snello supports: the oldest of the Linux
// distributions whose makers still give them security fixes, Red Hat
// Enterprise Linux 9's and Amazon Linux 2023's.
var MinGlibc = GlibcVersion{Major: 2, Minor: 34}

// osReleaseFiles are where a Linux system describes itself, in the
// order os-release(5) says to read them: the second only when the first
// does not exist.
var osReleaseFiles = []string{"/etc/os-release", "/usr/lib/os-release"}

// installs are the commands that install clang, which brings a C
// compiler with it, on each system the fixes name: on Alpine with gcc,
// whose libgcc_s clang links against there, and the kernel's headers,
// which its C library's do not bring.
var installs = map[string]string{
	darwin:  "xcode-select --install",
	windows: "winget install LLVM.LLVM",
	debian:  "sudo apt install clang",
	ubuntu:  "sudo apt install clang",
	fedora:  "sudo dnf install clang",
	arch:    "sudo pacman -S clang",
	alpine:  "sudo apk add clang gcc linux-headers",
}

// clangPackages are the packages of a clang new enough on the releases
// whose package named clang is older than MinClang, by the ID and
// VERSION_ID of os-release: each installs clang under its version's
// name, which CLANG and CC then name, and no cc.
var clangPackages = map[string]string{
	debian + " 12":    "clang-19",
	ubuntu + " 22.04": "clang-15",
}

// A Check is one thing a build needs: what is checked, whether it
// passed, what was found or what failed, how to fix it when it did, and
// whether a build fails without it, or only something beside the build.
type Check struct {
	Name   string
	OK     bool
	Detail string
	Fix    string
	Needed bool
}

// A MissingError is a compiler a build runs that it cannot use: Name,
// which the variable Env may name instead, is not found, or is found and
// fails to run, which Reason then says, in the compiler's words when it
// gave any. It says how to install a compiler here.
type MissingError struct {
	Name, Env, Reason string
}

// Error says which compiler cannot be used, why, and what to do: for
// example, clang not found: install it with xcode-select --install, or
// set CLANG.
func (e *MissingError) Error() string {
	return e.what() + reasonStart + InstallFix(e.Env)
}

// A GlibcVersion is a version of glibc, as its headers give it.
type GlibcVersion struct {
	Major, Minor int
}

// String returns the version as glibc numbers it: 2.34.
func (v GlibcVersion) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor)
}

// Before reports whether v is older than o.
func (v GlibcVersion) Before(o GlibcVersion) bool {
	return v.Major < o.Major || v.Major == o.Major && v.Minor < o.Minor
}

// An OldGlibcError is a build against a glibc older than MinGlibc, which
// no supported distribution has: the runtime's headers may not compile
// against it, so a program built against it is refused before its
// runtime is compiled.
type OldGlibcError struct {
	Version GlibcVersion
}

// Error says which glibc it is, in one line: glibc 2.31 is older than
// 2.34, the oldest Snello supports.
func (e *OldGlibcError) Error() string {
	return "glibc " + e.Version.String() + " is older than " + MinGlibc.String() + ", the oldest Snello supports"
}

// Clang returns the clang a build runs: the one CLANG names, else clang
// on the path.
func Clang() string {
	return compiler(ClangEnv, clangName)
}

// CC returns the C compiler a build runs: the one CC names, else cc on
// the path, and clang on Windows, which has no cc and builds with clang
// alone.
func CC() string {
	if runtime.GOOS == windows {
		return compiler(CCEnv, clangName)
	}

	return compiler(CCEnv, ccName)
}

// EnvOf returns the variable that names the compiler a build runs as
// name: CLANG for clang's, else CC.
func EnvOf(name string) string {
	if name == Clang() {
		return ClangEnv
	}

	return CCEnv
}

// Require returns nil when the compiler name, which the variable env may
// name instead, can be started, and else the *MissingError a build
// reports in place of the system's error. It looks the compiler up on
// the path once.
func Require(name, env string) error {
	if _, err := exec.LookPath(name); err != nil {
		e := &MissingError{Name: name, Env: env}
		if errors.Is(err, exec.ErrDot) {
			e.Reason = foundByDot
		}

		return e
	}

	return nil
}

// Unusable returns the *MissingError for the compiler name, which the
// variable env may name instead, that was found and failed to run, err
// the failure and output what it printed: the first line of its words,
// which say why, such as that a system's compiler is not installed
// behind the command that starts it, or the failure when it said none.
func Unusable(name, env string, output []byte, err error) error {
	return &MissingError{Name: name, Env: env, Reason: failsToRun + " (" + said(output, err) + ")"}
}

// Install returns the command that installs clang on the system the
// compiler runs on, or what to do where it knows none. It reads
// os-release on Linux.
func Install() string {
	return installFor(system())
}

// InstallFix returns the fix for a compiler a build cannot use: the
// command that installs clang here, which brings a C compiler, with
// what installing it leaves undone, or env, which names another
// compiler.
func InstallFix(env string) string {
	return "install it with " + Install() + afterInstall() + ", or set " + env
}

// GitInstall says how git is installed, the same on every system: by
// the command git's own page names for it.
func GitInstall() string {
	return "the command git's page names for your system, " + gitDownloads
}

// Glibc returns the version of glibc whose headers the compiler cc
// compiles against with flags, and false when they are another C
// library's, musl's among them; the error says why cc could not
// preprocess a header of the C library.
func Glibc(cc string, flags []string) (GlibcVersion, bool, error) {
	cmd := exec.Command(cc, append(append([]string{}, flags...), preprocessFlags...)...)
	cmd.Stdin = strings.NewReader(libcProbe)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return GlibcVersion{}, false, errors.New(said(exit.Stderr, err))
		}

		return GlibcVersion{}, false, err
	}

	major, minor := -1, -1
	for _, line := range strings.Split(string(out), lineEnd) {
		fields := strings.Fields(line) // #define, the name, the value
		if len(fields) != 3 || fields[0] != defineWord {
			continue
		}

		n, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}

		switch fields[1] {
		case glibcMajor:
			major = n
		case glibcMinor:
			minor = n
		}
	}

	if major < 0 || minor < 0 {
		return GlibcVersion{}, false, nil
	}

	return GlibcVersion{Major: major, Minor: minor}, true, nil
}

// CheckGlibc returns an *OldGlibcError when the compiler cc compiles
// with flags against a glibc older than MinGlibc, and nil otherwise:
// another C library is not glibc, and a compiler that cannot preprocess
// leaves the compile it was asked for to say why.
func CheckGlibc(cc string, flags []string) error {
	version, isGlibc, err := Glibc(cc, flags)
	if err == nil && isGlibc && version.Before(MinGlibc) {
		return &OldGlibcError{Version: version}
	}

	return nil
}

// Checks runs every check, in the order the doctor prints them: clang,
// on Windows the SDK and the C runtime Visual Studio's Build Tools
// install, a link with link-time optimization, the C compiler, on Linux
// the C library, git, which a build needs only for a module required by
// version, and whether running snello by name runs self, the command
// running, which only that needs. It runs the compilers on small
// programs it writes into a temporary directory, which it removes; a
// directory it cannot make is the one check it reports.
func Checks(self string) []Check {
	dir, err := os.MkdirTemp("", probeDir)
	if err != nil {
		return []Check{{Name: "a temporary directory", Detail: err.Error(), Fix: "set TMPDIR to a directory that can be written", Needed: true}}
	}

	defer os.RemoveAll(dir)
	clang := checkClang(dir)
	checks := []Check{clang}
	if runtime.GOOS == windows {
		checks = append(checks, checkBuildTools(dir, clang.OK))
	}

	checks = append(checks, checkLTO(dir, clang.OK), checkCC(dir))
	if runtime.GOOS == linux {
		checks = append(checks, checkCLibrary())
	}

	return append(checks, checkGit(), checkPath(self))
}

// what says which compiler e is about and why it cannot be used: the
// variable that names it when one does, and the reason, not found when
// e has none.
func (e *MissingError) what() string {
	reason := notFound
	if e.Reason != "" {
		reason = e.Reason
	}

	if os.Getenv(e.Env) != "" {
		return e.Env + " names " + e.Name + ", " + reason
	}

	return e.Name + " " + reason
}

// compiler returns the compiler env names, else name.
func compiler(env, name string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}

	return name
}

// checkClang finds clang, asks its version, and compiles a module of
// the IR the backend writes with it, in dir, as IR whatever the file's
// name: a clang older than MinClang, which cannot, is named with its
// version.
func checkClang(dir string) Check {
	c := Check{Name: "clang", Needed: true}
	clang := Clang()
	version, err := usable(clang, ClangEnv)
	if err != nil {
		c.Detail, c.Fix = failure(err), InstallFix(ClangEnv)
		return c
	}

	src, obj := filepath.Join(dir, irFile), filepath.Join(dir, irObject)
	if err := os.WriteFile(src, []byte(irProbe), probeMode); err != nil {
		c.Detail = err.Error()
		return c
	}

	if out, err := exec.Command(clang, languageFlag, irLanguage, compileFlag, outputFlag, obj, src).CombinedOutput(); err != nil || !exists(obj) {
		c.Detail = version + " cannot read the IR Snello writes, which needs clang " + strconv.Itoa(MinClang) + " or later" + reasonStart + said(out, err)
		c.Fix = "install a newer clang with " + Install() + afterInstall() + ", or set " + ClangEnv + " to one"
		return c
	}

	c.OK, c.Detail = true, version
	return c
}

// checkBuildTools builds a program that uses the C library with clang,
// in dir, as a build on Windows compiles against the SDK's headers and
// links against the C runtime and the system's libraries, which
// Visual Studio's Build Tools install and clang finds by itself: what
// clang says when it cannot names the part that is missing, a header or
// a library. A build that reads them from the sysroot the host's
// variable names needs no Build Tools, and none are looked for.
func checkBuildTools(dir string, haveClang bool) Check {
	c := Check{Name: buildToolsCheck, Needed: true}
	host := platform.Host()
	if sysroot := host.Sysroot(); sysroot != "" {
		c.OK, c.Detail = true, "a build reads the SDK and the C runtime from "+sysroot+", which "+host.SysrootVariable()+" names"
		return c
	}

	if !haveClang {
		c.Detail, c.Fix = "not tried without clang", "install clang first"
		return c
	}

	src := filepath.Join(dir, libraryFile)
	if err := os.WriteFile(src, []byte(libraryProbe), probeMode); err != nil {
		c.Detail = err.Error()
		return c
	}

	if out, err := exec.Command(Clang(), useLLD, outputFlag, filepath.Join(dir, binaryFile), src).CombinedOutput(); err != nil {
		c.Detail = "clang cannot build a program of C against the SDK and the C runtime" + reasonStart + said(out, err)
		c.Fix = "install " + buildTools + " and the Windows SDK it offers, which clang finds by itself"
		return c
	}

	c.OK, c.Detail = true, "clang finds the SDK and the C runtime"
	return c
}

// checkLTO links a program with link-time optimization, as a release
// build links, in dir, when clang is there to link it.
func checkLTO(dir string, haveClang bool) Check {
	c := Check{Name: "link-time optimization", Needed: true}
	if !haveClang {
		c.Detail, c.Fix = "not tried without clang", "install clang first"
		return c
	}

	src := filepath.Join(dir, cFile)
	if err := os.WriteFile(src, []byte(cProbe), probeMode); err != nil {
		c.Detail = err.Error()
		return c
	}

	args := []string{optimizeFlag, ThinLTO, outputFlag, filepath.Join(dir, binaryFile), src}
	fix := "install the linker clang links with, which " + Install() + " brings"
	if runtime.GOOS == windows {
		args = append(args, useLLD)
		fix = "install " + buildTools + ", whose libraries clang links against, and LLVM's lld-link, which " + Install() + " brings"
	}

	if out, err := exec.Command(Clang(), args...).CombinedOutput(); err != nil {
		c.Detail = "clang cannot link with " + ThinLTO + reasonStart + said(out, err)
		c.Fix = fix
		return c
	}

	c.OK, c.Detail = true, "clang links with "+ThinLTO
	return c
}

// checkCC finds the C compiler, asks its version, and compiles a
// program of C with it, in dir, as a debug build compiles, for the
// processor level a build for this machine names.
func checkCC(dir string) Check {
	c := Check{Name: "C compiler", Needed: true}
	cc := CC()
	version, err := usable(cc, CCEnv)
	if err != nil {
		c.Detail, c.Fix = failure(err), InstallFix(CCEnv)
		return c
	}

	src := filepath.Join(dir, cFile)
	if err := os.WriteFile(src, []byte(cProbe), probeMode); err != nil {
		c.Detail = err.Error()
		return c
	}

	if out, err := exec.Command(cc, ccArgs(platform.Host(), filepath.Join(dir, cObject), src)...).CombinedOutput(); err != nil {
		c.Detail = version + " cannot compile C" + reasonStart + said(out, err)
		c.Fix = InstallFix(CCEnv)
		return c
	}

	c.OK, c.Detail = true, version
	return c
}

// ccArgs are the arguments the C compiler check compiles src into
// object with, for a build for t: the processor level t's builds are
// compiled for among them, so that a compiler that does not know the
// level fails the check and not the first build.
func ccArgs(t platform.Target, object, src string) []string {
	args := []string{compileFlag}
	if cpu := t.CPU(); cpu != "" {
		args = append(args, platform.LevelFlag+cpu)
	}

	return append(args, outputFlag, object, src)
}

// checkCLibrary reads the version of glibc from the headers clang
// compiles against, as a build reads it before it compiles the
// runtime: one older than MinGlibc fails, and another C library, which
// it names by the target clang builds for, passes. Any clang that runs
// reads them, one too old for Snello's IR among them, so that a system
// no clang makes supported is told so at once.
func checkCLibrary() Check {
	c := Check{Name: libcCheck, Needed: true}
	if _, err := usable(Clang(), ClangEnv); err != nil {
		c.Detail, c.Fix = "not tried without clang", "install clang first"
		return c
	}

	version, isGlibc, err := Glibc(Clang(), nil)
	switch {
	case err != nil:
		c.Detail, c.Fix = "clang cannot read the C library's headers"+reasonStart+err.Error(), InstallFix(ClangEnv)
	case isGlibc && version.Before(MinGlibc):
		c.Detail = (&OldGlibcError{Version: version}).Error()
		c.Fix = "build on a distribution whose glibc is " + MinGlibc.String() + " or later: " + supported
	case isGlibc:
		c.OK, c.Detail = true, "glibc "+version.String()
	default:
		c.OK, c.Detail = true, "not glibc"
		if out, err := exec.Command(Clang(), machineFlag).Output(); err == nil {
			c.Detail += ", the C library of " + firstOf(string(out))
		}
	}

	return c
}

// checkGit finds git on the path, and asks its version, which a build
// fetching a module by version runs it for: a git not found, or found
// and failing to run, as the stub macOS puts on the path before its
// tools are installed does, is named with the install command.
func checkGit() Check {
	c := Check{Name: gitName, Fix: "install it with " + GitInstall() + "; " + gitNeed}
	if _, err := exec.LookPath(gitName); err != nil {
		c.Detail = gitName + " " + notFound
		return c
	}

	out, err := exec.Command(gitName, versionFlag).CombinedOutput()
	if err != nil {
		c.Detail = gitName + " " + failsToRun + " (" + said(out, err) + ")"
		return c
	}

	c.OK, c.Detail, c.Fix = true, firstOf(string(out)), ""
	return c
}

// checkPath reports whether running snello by name runs self, the
// command running: the first snello on the path is the same file,
// however links lead to it. Only running it by name needs that, and no
// build does.
func checkPath(self string) Check {
	c := Check{Name: "snello on the path"}
	found, err := exec.LookPath(commandName)
	if err == nil && sameFile(found, self) {
		c.OK, c.Detail = true, filepath.Dir(found)
		return c
	}

	c.Detail, c.Fix = filepath.Dir(self)+" is not on the path", "add it to "+pathEnv+" to run snello by name"
	return c
}

// usable returns the version a compiler says it is, the first line of
// its --version, when it can be started and runs, and else the
// *MissingError that says which it cannot.
func usable(name, env string) (string, error) {
	if err := Require(name, env); err != nil {
		return "", err
	}

	out, err := exec.Command(name, versionFlag).CombinedOutput()
	if err != nil {
		return "", Unusable(name, env, out, err)
	}

	return firstOf(string(out)), nil
}

// failure returns what a check says of a compiler it cannot use: which
// it is and why, without the fix, which the check says apart.
func failure(err error) string {
	var e *MissingError
	if errors.As(err, &e) {
		return e.what()
	}

	return err.Error()
}

// said returns the first line a failed command printed, or its failure
// when it printed nothing, a crash among them.
func said(out []byte, err error) string {
	if line := firstOf(string(out)); line != "" {
		return line
	}

	if err != nil {
		return err.Error()
	}

	return ""
}

// exists reports whether path names a file.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// sameFile reports whether a and b name one file.
func sameFile(a, b string) bool {
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}

	fb, err := os.Stat(b)
	return err == nil && os.SameFile(fa, fb)
}

// afterInstall returns what installing clang leaves undone on the
// system the compiler runs on, as afterInstallFor says it.
func afterInstall() string {
	return afterInstallFor(system())
}

// afterInstallFor returns what installing clang leaves undone on the
// system named as installs keys it, of the release version: on
// Windows, where LLVM's installer puts its directory on no Path, to put
// it there, and on a release whose clang is installed under its
// version's name, to name it in CLANG and CC; nothing elsewhere.
func afterInstallFor(system, version string) string {
	if system == windows {
		return llvmPathNote
	}

	if pkg, ok := clangPackages[system+" "+version]; ok {
		return ", then set " + ClangEnv + " and " + CCEnv + " to " + pkg
	}

	return ""
}

// system names the system the compiler runs on as installs keys it:
// darwin, windows, or the Linux distribution os-release names, by its
// ID or by one it is like, with its release when it is named by its
// ID; "" for any other.
func system() (name, version string) {
	if runtime.GOOS == darwin || runtime.GOOS == windows {
		return runtime.GOOS, ""
	}

	if runtime.GOOS != linux {
		return "", ""
	}

	return release(osReleaseFiles)
}

// release returns the distribution the first of files that exists
// names, and its release, as os-release(5) says to read them: a file
// that exists and does not read names none, and the next is not read.
func release(files []string) (name, version string) {
	for _, path := range files {
		f, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return "", ""
		}

		defer f.Close()
		return distribution(f)
	}

	return "", ""
}

// installFor returns the command that installs clang on the system
// named as installs keys it, of the release version, or what to do on
// one it knows none for: on a release whose package named clang is
// older than MinClang, the system's command for the package of a newer
// one.
func installFor(system, version string) string {
	cmd, ok := installs[system]
	if !ok {
		return "your system's package manager, clang " + strconv.Itoa(MinClang) + " or later"
	}

	if pkg, ok := clangPackages[system+" "+version]; ok {
		return strings.TrimSuffix(cmd, clangName) + pkg
	}

	return cmd
}

// distribution returns the distribution an os-release file, read from
// r, names that installs knows: its ID, with its VERSION_ID, else the
// first of its ID_LIKE that installs knows, the closest first, as the
// file lists them, whose release the file does not give.
func distribution(r io.Reader) (name, version string) {
	var id string
	var like []string
	s := bufio.NewScanner(r)
	for s.Scan() {
		line := s.Text()
		switch {
		case strings.HasPrefix(line, idKey):
			id = strings.Trim(strings.TrimPrefix(line, idKey), quotes)
		case strings.HasPrefix(line, idLikeKey):
			like = strings.Fields(strings.Trim(strings.TrimPrefix(line, idLikeKey), quotes))
		case strings.HasPrefix(line, versionKey):
			version = strings.Trim(strings.TrimPrefix(line, versionKey), quotes)
		}
	}

	if s.Err() != nil {
		return "", "" // a file that does not read names no system
	}

	if _, ok := installs[id]; ok {
		return id, version
	}

	for _, d := range like {
		if _, ok := installs[d]; ok {
			return d, ""
		}
	}

	return "", ""
}

// firstOf returns the first line of s, trimmed.
func firstOf(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), lineEnd)
	return line
}
