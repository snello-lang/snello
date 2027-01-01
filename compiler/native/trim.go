// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Snello's cache is one store under one protocol, which every kind of
// entry follows. A kind is a directory under the cache's root, and an
// entry a file or a directory in it, named by a key of everything that
// decides it, written under a name of its own and renamed into place,
// and never changed after: a build sees an entry whole or not at all,
// and takes no lock.
//
// What one build of Snello made and no other can use, the standard
// packages' entries and the link-time optimizer's, is kept apart, in a
// directory of KindBuilds of that build's own (BuildDir), whose record
// names the compiler's executable with its size and time. An executable
// that was replaced, by an upgrade or a rebuild, or removed, as a test's
// is once it ran, leaves a directory no build reads again, and the
// trimmer removes it whole, whatever its age.
//
// A build that uses an entry renews its time, at most once every
// renewAfter (UseEntry). One trimmer keeps the whole root, and no kind
// trims by a rule of its own: at most once every trimEvery, by the time
// of trimMark under the root, and at the first link of a compiler new to
// the cache, it removes the directory of every build of Snello that is
// gone, every entry of every kind's directory unused for trimAfter, what
// the kinds only an earlier compiler wrote hold (earlierKinds) once no
// build may hold it, what a build that stopped left being made or set
// aside leftoverAge ago, and a kind's directory left empty; and past
// cacheBound it removes the entries least recently used until the cache
// is under it, but none a build may still hold, made or used within
// heldAge. A build that finds an entry gone makes it again.
//
// The trimmer removes nothing Snello did not write, by two rules. It
// keeps only a root that is Snello's, which it knows by cacheTag, a file
// of the form backup programs read to leave a cache out, with Snello's
// own line. A root without it is given it when it holds nothing but the
// kinds' directories and the trimmer's own files, as a root a build
// filled does; a root that holds anything else, a directory named by
// mistake or shared with other programs, is never trimmed. And in a
// root that is Snello's it looks into the kinds' directories alone: a
// directory of any other name, which another program put there after
// the root was tagged, is left as it is, whatever its age.
//
// The link-time optimizer's own files in a build's LTODir, each begun
// linkerPrefix, are the linker's while that build is in use: it is given
// the same age and the same interval (ltoCacheFlags) and removes them by
// the use it records, so the trimmer leaves their age to it, and judges
// it only once no link of that build does. They count toward the bound, by
// the time they were written, the only time every system keeps.

// The kinds of entry: the runtime's objects, what each build of Snello
// made for itself, the compilers' version records, the sizes of the
// traces' tables, the targets' attributes, the debuggers' support and
// the language server's copies of the standard library. PackagesDir and
// LTODir are the two directories of a build of Snello's own, the
// standard packages' objects and export data and the link-time
// optimizer's objects; an earlier compiler wrote both under the root, as
// it did kindLibrary.
const (
	KindRuntime  = "runtime"
	KindBuilds   = "builds"
	KindCompiler = "compiler"
	KindTable    = "table"
	KindTarget   = "target"
	KindDebug    = "debug"
	KindStd      = "std"
	PackagesDir  = "packages"
	LTODir       = "lto"
	kindLibrary  = "library"

	trimAfter   = 5 * 24 * time.Hour       // an entry unused this long is removed
	renewAfter  = time.Hour                // how stale an entry's time may be before a use renews it
	trimEvery   = time.Hour                // how long after a look over the cache the next one comes
	leftoverAge = time.Hour                // an entry being made, or set aside as stale, this old was left by a build that stopped
	heldAge     = renewAfter + leftoverAge // an entry's time may be renewAfter behind its last use, and a build may hold it leftoverAge more
	cacheBound  = int64(50) << 20          // the bytes the cache may hold after a look

	// trimMark is the file under the root whose time says when the
	// cache was last looked over; cacheTag is the file that says the
	// root is Snello's cache: it begins with cacheTagSignature, as
	// every cache directory's tag does, and holds cacheTagOwner, the
	// line that says whose it is, by which a tag of Snello's is known
	// whatever else a later compiler writes in it; cacheTagText is what
	// this compiler writes.
	trimMark          = "trimmed"
	cacheTag          = "CACHEDIR.TAG"
	cacheTagSignature = "Signature: 8a477f597d28d172789f06886806bc55\n"
	cacheTagOwner     = "# This file is a cache directory tag created by Snello.\n"
	cacheTagText      = cacheTagSignature + cacheTagOwner + "# For information about cache directory tags, see https://bford.info/cachedir/\n"

	// NewEntry and newObject begin the name of an entry being made, and
	// staleEntry is in the name of one set aside; linkerPrefix begins
	// the name of a file the link-time optimizer keeps for itself.
	NewEntry     = "tmp-"
	newObject    = "new-"
	staleEntry   = ".stale-"
	linkerPrefix = "llvmcache-"

	// buildRecord is the file of a build's directory that says which
	// build of Snello it is of, as selfID does.
	buildRecord = "snello"

	// buildNameBytes is how many bytes of its hash name a build's
	// directory, in hexadecimal.
	buildNameBytes = 16
)

// cacheKinds are the directories a root of Snello's holds: the ones the
// trimmer looks into, and by which a root without its tag is known.
var cacheKinds = append([]string{KindRuntime, KindBuilds, KindCompiler, KindTable, KindTarget, KindDebug, KindStd}, earlierKinds...)

// earlierKinds are the directories only an earlier compiler wrote under
// the root. This one reads nothing of them, so their entries go at the
// first look that finds no build may hold them, the linker's among them,
// which no link prunes any more.
var earlierKinds = []string{LTODir, PackagesDir, kindLibrary}

// trimLooks holds when this process last had each root looked over, so
// that a process of many builds reads the root's mark once.
var trimLooks sync.Map

// A trimmer looks over the cache at root as the protocol says, at the
// time now, holding it to bound bytes; since is when this build of
// Snello first wrote into the cache, zero when it did not.
type trimmer struct {
	root  string
	now   time.Time
	since time.Time
	bound int64
}

// run looks the cache over when a look is due. A root that is not
// Snello's alone is left as it is, with not so much as the mark written
// into it; in one that is, the mark is written before the work, so that
// the builds beside this one do not look too.
func (t trimmer) run() {
	if !t.due() || !t.owned() || !t.mark() {
		return
	}

	kinds, err := os.ReadDir(t.root)
	if err != nil {
		return
	}

	var kept []cacheEntry
	var total int64
	for _, kind := range kinds {
		if !kind.IsDir() || !slices.Contains(cacheKinds, kind.Name()) {
			continue // the trimmer's own files, a link, or what another program put there
		}

		dir := filepath.Join(t.root, kind.Name())
		var entries []cacheEntry
		switch {
		case kind.Name() == KindBuilds:
			entries = t.trimBuilds(dir)
		case slices.Contains(earlierKinds, kind.Name()):
			entries = t.trimKind(dir, heldAge, false)
		default:
			entries = t.trimKind(dir, trimAfter, false)
		}

		for _, e := range entries {
			total += e.size
		}

		kept = append(kept, entries...)
	}

	if total <= t.bound {
		return
	}

	slices.SortStableFunc(kept, func(a, b cacheEntry) int { return a.used.Compare(b.used) })
	for _, e := range kept {
		if total <= t.bound || t.now.Sub(e.used) < heldAge {
			break // under the bound, or down to what a build still running may hold
		}

		if t.remove(e) || gone(e.path) { // another build's look may have removed it, and the bytes are freed all the same
			total -= e.size
			os.Remove(filepath.Dir(e.path)) // the kind's directory, when this was its last entry
		}
	}
}

// due reports whether the last look is trimEvery old, was never made,
// or was made before this build of Snello first wrote into the cache,
// which is when an upgrade leaves the build it replaced behind; a mark of
// a time to come, left by a clock since set back, is taken as old.
func (t trimmer) due() bool {
	fi, err := os.Stat(filepath.Join(t.root, trimMark))
	if err != nil {
		return true
	}

	age := t.now.Sub(fi.ModTime())
	return age < 0 || age >= trimEvery || fi.ModTime().Before(t.since)
}

// mark records the look, and reports whether it could: a root that
// cannot be written is not looked over, since nothing could be removed
// from it either.
func (t trimmer) mark() bool {
	path := filepath.Join(t.root, trimMark)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return false
	}

	return os.Chtimes(path, t.now, t.now) == nil
}

// owned reports whether the root is Snello's alone: it holds Snello's
// tag, or nothing but the kinds' directories and the trimmer's files,
// and is then given the tag.
func (t trimmer) owned() bool {
	tag := filepath.Join(t.root, cacheTag)
	if text, err := os.ReadFile(tag); err == nil {
		return strings.HasPrefix(string(text), cacheTagSignature) && strings.Contains(string(text), cacheTagOwner)
	}

	entries, err := os.ReadDir(t.root)
	if err != nil {
		return false
	}

	for _, e := range entries {
		if e.IsDir() && slices.Contains(cacheKinds, e.Name()) || !e.IsDir() && e.Name() == trimMark {
			continue
		}

		return false
	}

	KeepFile(tag, []byte(cacheTagText))
	return true
}

// trimBuilds looks into each directory of dir, KindBuilds' directory,
// that Snello wrote, and returns the entries kept. One not named as
// buildName names it, or whose record is not the one it is named by, is
// not Snello's, and is left as it is.
func (t trimmer) trimBuilds(dir string) []cacheEntry {
	builds, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var kept []cacheEntry
	for _, listed := range builds {
		name, _, aside := strings.Cut(listed.Name(), staleEntry)
		if sum, err := hex.DecodeString(name); err != nil || len(sum) != buildNameBytes {
			continue
		}

		info, err := listed.Info()
		if err != nil || !info.IsDir() {
			continue // removed by another build since the directory was read, or a link
		}

		path := filepath.Join(dir, listed.Name())
		self, err := os.ReadFile(filepath.Join(path, buildRecord))
		recorded := err == nil
		if recorded && buildName(string(self)) != name {
			continue
		}

		build := cacheEntry{path: path, used: info.ModTime(), dir: true}
		if aside || recorded && buildGone(string(self)) { // one set aside is what a look could not remove whole
			if !t.remove(build) && !gone(path) {
				build.size = sizeOf(path, info) // held open: it counts, and goes at a later look
				kept = append(kept, build)
			}

			continue
		}

		kept = append(kept, t.trimBuild(build, recorded)...)
	}

	os.Remove(dir) // empty, or it stays
	return kept
}

// trimBuild removes from the directory of a build of Snello that is
// there still what was unused for trimAfter, and returns the entries
// kept. The linker's own files are the linker's to judge while the build
// is in use, as what it keeps in PackagesDir says, and go by their age
// once it is not, since no other build's link prunes them. The directory
// goes once it holds no entry, but not one made within leftoverAge, which
// a build may be about to fill.
func (t trimmer) trimBuild(build cacheEntry, recorded bool) []cacheEntry {
	packages := t.trimKind(filepath.Join(build.path, PackagesDir), trimAfter, false)
	inUse := recorded && len(packages) > 0
	kept := append(packages, t.trimKind(filepath.Join(build.path, LTODir), trimAfter, inUse)...)
	if len(kept) > 0 || t.now.Sub(build.used) <= leftoverAge {
		return kept
	}

	if !recorded {
		os.Remove(build.path) // empty, or it stays: nothing says that what it holds is Snello's
		return nil
	}

	if info, err := os.Lstat(build.path); err == nil {
		build.used = info.ModTime() // as the removals above left it
		t.remove(build)
	}

	return nil
}

// trimKind removes from the directory dir, a kind's or one of a build's,
// the entries unused for after and what a build that stopped left, and
// the directory when that empties it, and returns the entries kept. An
// empty directory made within leftoverAge stays, since a link may be
// about to write its first file there. linked says that a link still
// prunes its own files in dir, whose age is then the linker's to judge.
func (t trimmer) trimKind(dir string, after time.Duration, linked bool) []cacheEntry {
	made, err := os.Lstat(dir)
	if err != nil || !made.IsDir() {
		return nil // not there, or a link, whose files may be anyone's
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var kept []cacheEntry
	for _, listed := range entries {
		info, err := listed.Info()
		if err != nil {
			continue // removed by another build since the directory was read
		}

		name := listed.Name()
		entry := cacheEntry{path: filepath.Join(dir, name), used: info.ModTime(), dir: info.IsDir()}
		age := t.now.Sub(entry.used)
		if leftover(name) && age > leftoverAge || age > after && !(linked && strings.HasPrefix(name, linkerPrefix)) {
			if t.remove(entry) {
				continue
			}
		}

		entry.size = sizeOf(entry.path, info)
		kept = append(kept, entry)
	}

	if len(kept) == 0 && (len(entries) > 0 || t.now.Sub(made.ModTime()) > leftoverAge) {
		os.Remove(dir) // empty, or it stays
	}

	return kept
}

// remove removes the entry when it is unused since the look read its
// time, and reports whether it did: a directory is renamed out of its
// place first, so that no build finds half of one, and one that cannot
// be renamed, held open or in a directory that cannot be written, is
// left whole for the next look.
func (t trimmer) remove(entry cacheEntry) bool {
	info, err := os.Lstat(entry.path)
	if err != nil || !info.ModTime().Equal(entry.used) {
		return false // gone already, or used by a build since
	}

	if !entry.dir {
		return os.Remove(entry.path) == nil
	}

	path := entry.path
	if !leftover(filepath.Base(path)) {
		path += staleEntry + strconv.FormatInt(t.now.UnixNano(), 36)
		if os.Rename(entry.path, path) != nil {
			return false
		}
	}

	return os.RemoveAll(path) == nil
}

// A cacheEntry is an entry the trimmer kept at its look: its path, the
// time it was last used, the bytes it holds, and whether it is a
// directory.
type cacheEntry struct {
	path string
	used time.Time
	size int64
	dir  bool
}

// UseEntry reports whether the cache's entry at path, a file or a
// directory, is there, and renews its time when it is, at most once
// every renewAfter, so that the trimmer keeps what builds use.
func UseEntry(path string) bool {
	return renew(path, time.Now())
}

// TrimCache has the cache looked over when a look is due, an hour after
// the last or at the first link of a compiler new to the cache: a build
// calls it once it has linked, and pays one read of the root's mark and
// of this compiler's record the first time in its process, and nothing
// after.
func TrimCache() {
	root, ok := CacheDir()
	if !ok {
		return
	}

	now := time.Now()
	if last, looked := trimLooks.LoadOrStore(root, now); looked {
		if now.Sub(last.(time.Time)) < trimEvery {
			return
		}

		trimLooks.Store(root, now)
	}

	var since time.Time
	if dir, _, ok := buildPath(); ok {
		if fi, err := os.Stat(filepath.Join(dir, buildRecord)); err == nil {
			since = fi.ModTime()
		}
	}

	trimmer{root: root, now: now, since: since, bound: cacheBound}.run()
}

// renew is UseEntry at the time now.
func renew(path string, now time.Time) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}

	if now.Sub(fi.ModTime()) > renewAfter {
		os.Chtimes(path, now, now) // a failure only lets the entry be trimmed sooner
	}

	return true
}

// gone reports whether nothing is at path any more.
func gone(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// leftover reports whether name is of an entry being made or set aside,
// which a build that stopped leaves behind.
func leftover(name string) bool {
	return strings.HasPrefix(name, NewEntry) || strings.HasPrefix(name, newObject) || strings.Contains(name, staleEntry)
}

// buildGone reports whether the build of Snello self, as selfID
// identifies it, is gone: the executable it names is not there any more,
// or is another, of another size or time. One there is no right to look
// at is taken to be there still.
func buildGone(self string) bool {
	end := strings.LastIndexByte(self, '\n') // a path may hold a line's end, a stamp does not
	if end < 0 {
		return false
	}

	stamp, err := fileStamp(self[:end])
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}

	return stamp != self[end+1:]
}

// sizeOf returns the bytes the entry at path holds: a file's own, or
// those of every file under a directory.
func sizeOf(path string, info fs.FileInfo) int64 {
	if !info.IsDir() {
		return info.Size()
	}

	var size int64
	filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil // what cannot be read counts for nothing
		}

		if file, err := d.Info(); err == nil {
			size += file.Size()
		}

		return nil
	})

	return size
}
