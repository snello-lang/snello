// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package importer

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/snello-lang/snello/compiler/version"
)

const (
	// SourceExt ends the name of every Snello source file, TestSuffix
	// the name of a package of tests outside the package it tests, and
	// TestFileSuffix the name of a test file.
	SourceExt = ".snello"

	TestSuffix     = "_test"
	TestFileSuffix = TestSuffix + SourceExt

	// hiddenPrefix and ignoredPrefix begin the name of a file that is no
	// file of a package, an editor's lock or a tool's own, which every
	// listing of a package's directory passes over.
	hiddenPrefix  = "."
	ignoredPrefix = "_"

	// testingPackage and expectPackage are the packages only test
	// files import.
	testingPackage = "testing"
	expectPackage  = "expect"

	// ModFile is the name of the module file, and modFileMode the
	// permissions WriteModFile gives one: read by all, written by its
	// owner.
	ModFile     = "snello.mod"
	modFileMode = 0o644

	// The directives of a module file: the module's name, the version
	// of Snello the module is written for, a dependency, a system
	// library.
	moduleDirective  = "module"
	versionDirective = "snello"
	requireDirective = "require"
	linkDirective    = "link"

	// The words of each directive's line, its name among them: module
	// NAME, snello VERSION, require NAME DIR or require NAME URL
	// VERSION, link NAME.
	moduleFields         = 2
	versionFields        = 2
	requireFields        = 3
	requireVersionFields = 4
	linkFields           = 2

	// lineEnd ends a line of a module file, fieldSeparator parts the
	// words of a line WriteModFile writes, and commentStart begins a
	// comment that runs to the end of its line.
	lineEnd        = "\n"
	fieldSeparator = " "
	commentStart   = "//"

	// pathSeparator joins the elements of an import path, whatever
	// the system's separator is.
	pathSeparator = "/"

	// flagStart begins a linker flag and filePathChars are the
	// separators of a file's path, which a link line's library name
	// holds neither of.
	flagStart     = "-"
	filePathChars = "/\\"

	// The schemes of a repository's URL; buildMetadataStart begins a
	// version's build metadata, which a require line does not take,
	// since it orders nothing and two versions differing by it would
	// be selected by the order a build met them in.
	httpsScheme        = "https"
	sshScheme          = "ssh"
	fileScheme         = "file"
	buildMetadataStart = "+"

	// currentDir and parentDir are the elements of a relative path,
	// and importPathChars the characters an element of an import path
	// may hold, which keeps ~ for the importer's own ids.
	currentDir      = "."
	parentDir       = ".."
	importPathChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-_"
)

// A Module is a directory tree of packages, marked by a file snello.mod
// at its root: the directory holding the file, its name, the version of
// Snello it is written for, and its require lines, each naming a
// dependency and the directory on disk that holds it. The name, which
// its module line gives, names the package at the root; every other
// package of the module is named by its directory under the root, and a
// dependency by the name its require line gives.
type Module struct {
	Dir      string
	Name     string // the name its module line gives, which names the package at its root, or "" for a required directory with no module file
	Version  string // the version of Snello the module is written for, as its snello line writes it, or "" for a file with no line, read as written for version.First
	Requires []Require
	Links    []string // the system libraries its link lines name, -lNAME at the link of a program that imports a package of the module

	selection *selection // the program's module's choice of a version of each repository it reaches, which Resolve makes
}

// A Require is one require line: the name a program imports the
// dependency by, the first element of every import path into it, and
// the directory holding it, made absolute. A dependency by version has
// its repository's URL and the version beside, and its directory is
// the module cache's copy of the version the program selects, which
// Resolve gives it.
type Require struct {
	Name    string
	Dir     string
	URL     string
	Version string
}

// repositorySchemes are the schemes a require line by version names
// its repository with, those git fetches from: a host's for https and
// ssh, and fileScheme for a repository on the machine's own disk.
var repositorySchemes = []string{httpsScheme, sshScheme, fileScheme}

// standard holds the first element of every standard package's path,
// which no require line and no directory of a module may take.
var standard = func() map[string]bool {
	names := make(map[string]bool)
	for _, p := range Paths() {
		first, _, _ := strings.Cut(p, pathSeparator)
		names[first] = true
	}

	return names
}()

// FindModule returns the module of the nearest snello.mod in dir or
// in a directory above it, the nearest first, or nil when
// there is none. An error is a module file that does not read, or a
// directory of the root that a standard package's name would shadow.
func FindModule(dir string) (*Module, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}

	for {
		name := filepath.Join(dir, ModFile)
		if src, err := os.ReadFile(name); err == nil {
			m, err := ParseModFile(name, src)
			if err != nil {
				return nil, err
			}

			if err := m.checkShadows(); err != nil {
				return nil, err
			}

			return m, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil
		}

		dir = parent
	}
}

// ParseModFile reads a module file, named for its errors, whose
// directory is the module's root. The file holds module, snello,
// require and link directives, one a line, with // comments. Its
// module line, which it must hold once, names the module and the
// package at its root, and no require line may take that name. A
// snello line names the version of Snello the module is written for, a
// SemVer version, and a module written for a later version than this
// compiler is refused before any other line is read, since a later
// release may have written a line this compiler does not know, and what
// to say then is that the compiler is too old. Any other word that
// begins a line is an unknown directive.
func ParseModFile(name string, src []byte) (*Module, error) {
	lines := strings.Split(string(src), lineEnd)
	if err := checkLater(name, lines); err != nil {
		return nil, err
	}

	m := &Module{Dir: filepath.Dir(name)}
	requiredAt := make(map[string]string) // each required name's line, for a refusal that comes after the file is read
	for i, line := range lines {
		fields := directive(line)
		if len(fields) == 0 {
			continue
		}

		at := lineAt(name, i)
		switch fields[0] {
		case moduleDirective:
			if m.Name != "" {
				return nil, errors.New(at + "a second module line")
			}

			if len(fields) != moduleFields {
				return nil, errors.New(at + "module needs one name, module NAME")
			}

			if err := checkModuleName(fields[1]); err != nil {
				return nil, errors.New(at + err.Error())
			}

			m.Name = fields[1]
		case versionDirective:
			if m.Version != "" {
				return nil, errors.New(at + "a second snello line")
			}

			if len(fields) != versionFields {
				return nil, errors.New(at + "snello needs one version, snello " + version.First)
			}

			if err := checkVersion(fields[1]); err != nil {
				return nil, errors.New(at + err.Error())
			}

			m.Version = fields[1]
		case requireDirective:
			if len(fields) != requireFields && len(fields) != requireVersionFields {
				return nil, errors.New(at + "require needs a name and a directory, or a name, a repository's URL and a version")
			}

			if err := checkRequireName(fields[1]); err != nil {
				return nil, errors.New(at + err.Error())
			}

			for _, r := range m.Requires {
				if r.Name == fields[1] {
					return nil, errors.New(at + "a second require of " + fields[1])
				}
			}

			if len(fields) == requireVersionFields {
				if err := checkRepository(fields[2]); err != nil {
					return nil, errors.New(at + err.Error())
				}

				if err := checkTagVersion(fields[3]); err != nil {
					return nil, errors.New(at + err.Error())
				}

				m.Requires = append(m.Requires, Require{Name: fields[1], URL: fields[2], Version: fields[3]})
				requiredAt[fields[1]] = at
				continue
			}

			dir := fields[2]
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(m.Dir, dir)
			}

			m.Requires = append(m.Requires, Require{Name: fields[1], Dir: dir})
			requiredAt[fields[1]] = at
		case linkDirective:
			if len(fields) != linkFields {
				return nil, errors.New(at + "link needs a library name")
			}

			if strings.HasPrefix(fields[1], flagStart) || strings.ContainsAny(fields[1], filePathChars) {
				return nil, errors.New(at + "link names a library the system's linker finds, as -l does, not a flag or a path")
			}

			if !slices.Contains(m.Links, fields[1]) {
				m.Links = append(m.Links, fields[1])
			}
		default:
			return nil, errors.New(at + "unknown directive " + strconv.Quote(fields[0]))
		}
	}

	if m.Name == "" {
		return nil, errors.New(name + ": no module line: name the module, module NAME, as snello init writes it")
	}

	if at, ok := requiredAt[m.Name]; ok {
		return nil, errors.New(at + "require " + m.Name + ": the module's own name, which names its root")
	}

	return m, nil
}

// ModuleWarning returns what a command says, before it loads the
// program in dir, of the module the program is in when its file has no
// snello line, which is read as written for the first release: the
// file's path, the version it is read as and the line to add, so that
// the module's author adds it. It returns "" for a module whose file
// has the line, a program in no module, and a module file that does not
// read, which the load reports. It reads the module file.
func ModuleWarning(dir string) string {
	m, err := FindModule(dir)
	if err != nil || m == nil || m.Version != "" {
		return ""
	}

	return "warning: " + filepath.Join(m.Dir, ModFile) + " has no snello line: it is read as snello " + version.First + ", the first release; add the line \"snello " + version.First + "\""
}

// WriteModFile starts a module in dir: it writes the module file there,
// holding the module line, the module named name, or after the
// directory when name is empty, and after a blank line the snello line
// of this compiler's version, each directive's group apart as
// SetRequire keeps the require lines, and returns the file's absolute
// path. A name that is no module's, one with a space or a standard
// package's, is refused before anything is written, saying why, and for
// the directory's name that the name may be given instead. A module
// file already in dir is refused and left as it is, a file another
// command or person creates at the same moment included, since the file
// is created only when none exists; so is anything else under the
// file's name, a directory or a link to nothing, which is in its way. A
// file it fails to write is removed. Every command that starts a module
// writes its file through it. It creates and writes one file.
//
//	path, err := importer.WriteModFile(".", "")
func WriteModFile(dir, name string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}

	moduleName := name
	if moduleName == "" {
		moduleName = filepath.Base(dir)
		if err := checkModuleName(moduleName); err != nil {
			return "", errors.New("the directory's name is the module's, and " + err.Error() + ": give the module another name with -name, or rename the directory")
		}
	} else if err := checkModuleName(moduleName); err != nil {
		return "", err
	}

	name = filepath.Join(dir, ModFile)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modFileMode)
	if err != nil {
		// What has the name, whatever the system said of the create: a
		// directory in the way is "is a directory" on Windows, where it
		// is "file exists" elsewhere.
		if info, serr := os.Stat(name); serr == nil {
			if info.Mode().IsRegular() {
				return "", errors.New(name + " already exists: the directory is a module's root")
			}

			return "", errors.New(name + " is in the way: something that is not a module file has its name")
		}

		return "", err
	}

	_, err = f.WriteString(moduleDirective + fieldSeparator + moduleName + lineEnd + lineEnd + versionDirective + fieldSeparator + version.Current + lineEnd)
	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		os.Remove(name) // a file half written is no module file
		return "", err
	}

	return name, nil
}

// Lookup returns the directory the import path names: the root for
// the module's name; the directory at that place under the module's
// root, when there is one spelled as the path spells it; or the
// directory a require line gives for the path's first element, with
// the line. A path under the module's name that no directory answers is
// refused with the path to write, a path both a directory and a require
// line answer is refused as ambiguous, and one none answers gives
// nothing.
func (m *Module) Lookup(path string) (dir string, req *Require, err error) {
	if m.Name != "" && path == m.Name {
		return m.Dir, nil, nil // checkShadows refuses a directory that would answer it too
	}

	own := ""
	if exists(m.Dir, path) {
		own = filepath.Join(m.Dir, filepath.FromSlash(path))
	}

	first, rest, _ := strings.Cut(path, pathSeparator)
	if m.Name != "" && first == m.Name && own == "" {
		return "", nil, errors.New("import " + strconv.Quote(path) + ": in its own module a package is named by its directory under the root, import " + strconv.Quote(rest))
	}

	for i := range m.Requires {
		if m.Requires[i].Name != first {
			continue
		}

		if own != "" {
			return "", nil, errors.New("import " + strconv.Quote(path) + " is both a directory of the module and under the required " + first)
		}

		if m.Requires[i].Dir == "" { // a require by version Resolve has not given its directory
			return "", nil, errors.New("import " + strconv.Quote(path) + ": " + first + " is required by version, and its version was not selected")
		}

		return filepath.Join(m.Requires[i].Dir, filepath.FromSlash(rest)), &m.Requires[i], nil
	}

	return own, nil, nil
}

// CheckRequire says what is wrong with a requirement by version a
// command is about to write into m's file, before anything is fetched:
// the name, which must not be the module's own, which names its root,
// nor be required already by a directory or from another repository,
// since what to do with that line is the user's to say, nor be a
// directory of the module, since an import of it would then name both;
// the repository's URL; and the version, when it is not empty.
func (m *Module) CheckRequire(name, rawURL, v string) error {
	if err := checkRequireName(name); err != nil {
		return err
	}

	if name == m.Name {
		return errors.New("require " + name + ": the module's own name, which names its root")
	}

	for _, r := range m.Requires {
		if r.Name == name && r.URL != rawURL {
			from := r.URL
			if from == "" {
				from = r.Dir
			}

			return errors.New(name + " is required already, from " + from + ": remove it first")
		}
	}

	if exists(m.Dir, name) {
		return errors.New(name + " is a directory of the module, " + filepath.Join(m.Dir, name) + ", which an import of " + name + " names: require it under another name")
	}

	if err := checkRepository(rawURL); err != nil {
		return err
	}

	if v == "" {
		return nil
	}

	return checkTagVersion(v)
}

// exists reports whether the directory path names under root exists
// with each element spelled as the path spells it, read from the
// directory's entries rather than asked of the file system, which on a
// case-insensitive one would answer Shapes for shapes and let one
// directory load twice under two paths.
func exists(root, path string) bool {
	dir := root
	for _, elem := range strings.Split(path, pathSeparator) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}

		found := false
		for _, e := range entries {
			if e.Name() == elem && e.IsDir() {
				found = true
				break
			}
		}

		if !found {
			return false
		}

		dir = filepath.Join(dir, elem)
	}

	return true
}

// PathOf returns the import path that names the package in dir in the
// module: the directory's place under the root, or the module's name
// for the root itself. It reports false for a directory outside the
// module, and for the root of a required directory with no module
// file, which only a require line names.
func (m *Module) PathOf(dir string) (string, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}

	rel, err := filepath.Rel(m.Dir, abs)
	if err != nil || !filepath.IsLocal(rel) && rel != currentDir {
		return "", false
	}

	if rel == currentDir {
		return m.Name, m.Name != ""
	}

	return filepath.ToSlash(rel), true
}

// checkShadows refuses a directory of the root that holds a package
// under a standard package's name, since the standard library answers
// an import first and the directory could never be reached, and one
// under the module's name, which names the root.
func (m *Module) checkShadows() error {
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if !e.IsDir() || !standard[e.Name()] && e.Name() != m.Name {
			continue
		}

		if !holdsSource(filepath.Join(m.Dir, e.Name())) {
			continue
		}

		if e.Name() == m.Name {
			return errors.New(filepath.Join(m.Dir, ModFile) + ": the directory " + e.Name() + " has the module's name, which names the module's root; rename one")
		}

		return errors.New(filepath.Join(m.Dir, ModFile) + ": the directory " + e.Name() + " shadows the standard package " + e.Name() + "; rename it")
	}

	return nil
}

// holdsSource reports whether dir holds a source file of a package,
// for any platform: a directory that would be a package on one is in
// the way of the standard package on all.
func holdsSource(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}

	for _, e := range entries {
		if !e.IsDir() && isSource(e.Name()) && !ignored(e.Name()) {
			return true
		}
	}

	return false
}

// directive returns the words of a line of a module file, its comment
// left out: none for a blank line or a comment alone. A comment begins
// a word, so that the // of a repository's URL is no comment. It
// allocates the list of words.
func directive(line string) []string {
	words := strings.Fields(line)
	for i, w := range words {
		if strings.HasPrefix(w, commentStart) {
			return words[:i]
		}
	}

	return words
}

// checkLater refuses a module written for a later release than this
// compiler, by its snello line, before anything else of the file is
// read; a pre-release of a version compiles the modules written for
// that version, since it is that release in the making, so the
// comparison is against the compiler's version without its pre-release.
func checkLater(name string, lines []string) error {
	current, _ := version.Parse(version.Current) // Current is a SemVer version, which the version package's tests hold it to
	return laterThan(name, lines, current.Core())
}

// laterThan refuses a module file, named for the message, whose
// snello line, the first line that begins with snello, names a later
// version than current, with that line, whatever the file's other
// lines hold. Any other snello line, and a first one that is not a
// version alone, are the strict reading's to report, since no release
// would read the file then. It splits the lines up to the first snello
// line into words.
func laterThan(name string, lines []string, current version.Version) error {
	for i, line := range lines {
		fields := directive(line)
		if len(fields) == 0 || fields[0] != versionDirective {
			continue
		}

		if len(fields) == versionFields {
			if v, ok := version.Parse(fields[1]); ok && v.Compare(current) > 0 {
				return errors.New(lineAt(name, i) + "this module needs snello " + fields[1] + "; this is snello " + version.Current + ": upgrade the compiler")
			}
		}

		return nil
	}

	return nil
}

// lineAt returns the start of a message about the line at index i of
// the module file name: the file and the line's number, from 1.
func lineAt(name string, i int) string {
	return name + ":" + strconv.Itoa(i+1) + ": "
}

// checkVersion says what is wrong with the version a snello line
// names: a spelling Semantic Versioning 2.0 does not have. A later
// version than this compiler's was refused before, by checkLater. It
// allocates the version's pre-release identifiers.
func checkVersion(s string) error {
	if _, ok := version.Parse(s); !ok {
		return errors.New("malformed version " + strconv.Quote(s) + ": a version is MAJOR.MINOR.PATCH, snello " + version.First)
	}

	return nil
}

// checkRepository says what is wrong with the repository a require
// line by version names. The URL has a scheme git fetches from, a host
// for https and ssh and an absolute path for file, and is written one
// way, so that one repository is one module: ASCII, a host in lower
// case, no trailing /, no . or .. or empty element in its path, no
// query or fragment, and no password, which the lock file and every
// message would show.
func checkRepository(raw string) error {
	bad := func(why string) error {
		return errors.New("a repository is named by its URL, https://host/path, and " + strconv.Quote(raw) + " " + why)
	}

	for _, c := range raw {
		if c > unicode.MaxASCII || unicode.IsControl(c) || unicode.IsSpace(c) {
			return bad("holds a space, a control character or a character outside ASCII")
		}
	}

	u, err := url.Parse(raw)
	if err != nil || !slices.Contains(repositorySchemes, u.Scheme) {
		return bad("has no scheme git fetches from: https, ssh or file")
	}

	switch {
	case u.Scheme == fileScheme && (u.Host != "" || !strings.HasPrefix(u.Path, pathSeparator)):
		return bad("names no absolute path: file:///path")
	case u.Scheme != fileScheme && u.Host == "":
		return bad("names no host")
	case u.Host != strings.ToLower(u.Host):
		return bad("has a host in upper case: write it in lower case")
	case u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return bad("has a query or a fragment")
	case strings.HasSuffix(raw, pathSeparator):
		return bad("ends with /: write it without")
	}

	if _, set := u.User.Password(); set {
		return bad("carries a password, which snello.lock would show: let git's credentials hold it")
	}

	for _, elem := range strings.Split(strings.TrimPrefix(u.Path, pathSeparator), pathSeparator) {
		if elem == "" || elem == currentDir || elem == parentDir {
			return bad("has an empty, . or .. element in its path")
		}
	}

	return nil
}

// checkTagVersion says what is wrong with the version a require line by
// version names: a SemVer version with no build metadata, which names
// the tag v and the version.
func checkTagVersion(v string) error {
	if _, ok := version.Parse(v); !ok || strings.Contains(v, buildMetadataStart) {
		return errors.New("malformed version " + strconv.Quote(v) + ": a version is MAJOR.MINOR.PATCH, with no build metadata, and names the tag vMAJOR.MINOR.PATCH")
	}

	return nil
}

// checkRequireName says what is wrong with the name a require line
// gives: it is one element, the first of every import path into the
// dependency, since the rest of a path names a directory under it, and
// it must not be a standard package's, which the standard library
// would answer first.
func checkRequireName(name string) error {
	if err := checkImportPath(name); err != nil {
		return err
	}

	if strings.Contains(name, pathSeparator) {
		return errors.New("a required name is one element, and " + strconv.Quote(name) + " has a /: the rest of a path names a directory under the dependency")
	}

	if standard[name] {
		return errors.New(name + " is a standard package")
	}

	return nil
}

// checkModuleName says what is wrong with a module's name: it is one
// element of an import path, as a required name is, not a standard
// package's, which the standard library would answer first, and not
// one ending in _test, which names a package's external tests.
func checkModuleName(name string) error {
	if err := checkImportPath(name); err != nil {
		return err
	}

	if strings.Contains(name, pathSeparator) {
		return errors.New("a module's name is one element, and " + strconv.Quote(name) + " has a /: it names the module's root")
	}

	if standard[name] {
		return errors.New(name + " is a standard package")
	}

	if strings.HasSuffix(name, TestSuffix) {
		return errors.New("a module's name does not end in " + TestSuffix + ", which names a package's external tests, and " + strconv.Quote(name) + " does")
	}

	return nil
}

// checkImportPath says what is wrong with an import path: an element
// that is empty, or that is . or .., or a character outside letters,
// digits, . - and _, which keeps ~ for the importer's own ids.
func checkImportPath(path string) error {
	for _, elem := range strings.Split(path, pathSeparator) {
		switch elem {
		case "":
			return errors.New("malformed import path " + strconv.Quote(path) + ": empty path element")
		case currentDir, parentDir:
			return errors.New("malformed import path " + strconv.Quote(path) + ": a relative path; name the package by its directory under the module")
		}

		for _, c := range elem {
			if !strings.ContainsRune(importPathChars, c) {
				return errors.New("malformed import path " + strconv.Quote(path) + ": invalid character " + strconv.QuoteRune(c))
			}
		}
	}

	return nil
}
