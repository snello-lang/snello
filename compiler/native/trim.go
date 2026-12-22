// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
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
// A build that uses an entry renews its time, at most once every
// renewAfter (UseEntry). One trimmer keeps the whole root, and no kind
// trims by a rule of its own: at most once every trimEvery, by the time
// of trimMark under the root, it removes every entry of every kind's
// directory unused for trimAfter, the kinds an earlier compiler wrote
// and this one does not among them, what a build that stopped left
// being made or set aside leftoverAge ago, and a kind's directory left
// empty; and past cacheBound it removes the entries least recently used
// until the cache is under it, but none a build may still hold, made
// or used within heldAge. A build that finds an entry gone makes it
// again.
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
// The link-time optimizer's own files in the lto kind, each begun
// linkerPrefix, are the linker's: it is given the same age and the same
// interval (ltoCacheFlags) and removes them by the use it records, so
// the trimmer leaves their age to it. They count toward the bound, by
// the time they were written, the only time every system keeps. They
// are in a directory begun ltoOptionsPrefix, one for each set of the
// options a link gives LLVM, which the trimmer looks into as into the
// kind's own and removes once it is empty.

// The kinds of entry: the runtime's objects, the link-time optimizer's
// objects, the standard packages' objects and export data, the
// compilers' version records, the sizes of the traces' tables, the
// targets' attributes, the debuggers' support and the language server's
// copies of the standard library; and kindLibrary, which an earlier
// compiler wrote and this one does not.
const (
	KindRuntime  = "runtime"
	KindLTO      = "lto"
	KindPackages = "packages"
	KindCompiler = "compiler"
	KindTable    = "table"
	KindTarget   = "target"
	KindDebug    = "debug"
	KindStd      = "std"
	kindLibrary  = "library"

	trimAfter   = 5 * 24 * time.Hour       // an entry unused this long is removed
	renewAfter  = time.Hour                // how stale an entry's time may be before a use renews it
	trimEvery   = 24 * time.Hour           // how long after a look over the cache the next one comes
	leftoverAge = time.Hour                // an entry being made, or set aside as stale, this old was left by a build that stopped
	heldAge     = renewAfter + leftoverAge // an entry's time may be renewAfter behind its last use, and a build may hold it leftoverAge more
	cacheBound  = int64(5) << 30           // the bytes the cache may hold after a look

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

	// ltoOptionsPrefix begins the name of a directory of the lto kind
	// that holds the link-time optimizer's files for one set of the
	// options a link gives LLVM (ltoCacheName).
	ltoOptionsPrefix = "options-"
)

// cacheKinds are the directories a root of Snello's holds: the ones the
// trimmer looks into, and by which a root without its tag is known.
var cacheKinds = []string{KindRuntime, KindLTO, KindPackages, KindCompiler, KindTable, KindTarget, KindDebug, KindStd, kindLibrary}

// trimLooks holds when this process last had each root looked over, so
// that a process of many builds reads the root's mark once.
var trimLooks sync.Map

// A trimmer looks over the cache at root as the protocol says, at the
// time now, holding it to bound bytes.
type trimmer struct {
	root  string
	now   time.Time
	bound int64
}

// run looks the cache over when the last look is trimEvery old. A root
// that is not Snello's alone is left as it is, with not so much as the
// mark written into it; in one that is, the mark is written before the
// work, so that the builds beside this one do not look too.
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

		entries := t.trimKind(filepath.Join(t.root, kind.Name()), kind.Name())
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

// due reports whether the last look is trimEvery old, or was never
// made; a mark of a time to come, left by a clock since set back, is
// taken as old.
func (t trimmer) due() bool {
	fi, err := os.Stat(filepath.Join(t.root, trimMark))
	if err != nil {
		return true
	}

	age := t.now.Sub(fi.ModTime())
	return age < 0 || age >= trimEvery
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

// trimKind removes from the kind's directory dir what the age rules
// remove, and the directory when nothing is left in it, and returns the
// entries kept.
func (t trimmer) trimKind(dir, kind string) []cacheEntry {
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
		if kind == KindLTO && info.IsDir() && strings.HasPrefix(name, ltoOptionsPrefix) { // the optimizer's files for one set of options, each its own entry
			kept = append(kept, t.trimKind(filepath.Join(dir, name), kind)...)
			continue
		}

		entry := cacheEntry{path: filepath.Join(dir, name), used: info.ModTime(), dir: info.IsDir()}
		age := t.now.Sub(entry.used)
		if leftover(name) && age > leftoverAge || age > trimAfter && !linkerOwned(kind, name) {
			if t.remove(entry) {
				continue
			}
		}

		entry.size = sizeOf(entry.path, info)
		kept = append(kept, entry)
	}

	if len(kept) == 0 {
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

// TrimCache has the cache looked over when its last look is a day old:
// a build calls it once it has linked, and pays one read of the root's
// mark the first time in its process, and nothing after.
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

	trimmer{root: root, now: now, bound: cacheBound}.run()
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

// linkerOwned reports whether the entry name of kind is one the
// link-time optimizer keeps for itself, whose age is the linker's to
// judge.
func linkerOwned(kind, name string) bool {
	return kind == KindLTO && strings.HasPrefix(name, linkerPrefix)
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
