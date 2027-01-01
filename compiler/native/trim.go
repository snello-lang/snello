// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/snello-lang/snello/compiler/version"
)

// Snello's cache is one store under one protocol, which every kind of
// entry follows. Each version of Snello keeps its own in a directory
// under the cache's root named after it, 0.1.1 (VersionDir). A kind is a
// directory under the version's, and an entry a file or a directory in
// it, named by a key of everything that decides it, written under a name
// of its own and renamed into place, and never changed after: a build
// sees an entry whole or not at all, and takes no lock.
//
// What one build of Snello made and no other can use, the standard
// packages' entries and the link-time optimizer's, is kept apart, in a
// directory of KindBuilds of that build's own (BuildDir), whose record
// names the compiler's executable with its size and time. An executable
// that was replaced, by an upgrade or a rebuild, or removed, as a test's
// is once it ran, leaves a directory no build reads again, and the
// trimmer removes it whole, whatever its age. A version no executable is
// left of goes the same way, its directory with all its kinds.
//
// A build that uses an entry renews its time, at most once every
// renewAfter (UseEntry). One trimmer keeps the whole root, and no kind
// trims by a rule of its own: at most once every trimEvery, by the time
// of trimMark under the root, and at the first command a compiler new to
// the cache runs (AdoptCache), it removes the directory of every build
// and of every version of Snello that is gone, every entry of every
// kind's directory unused for trimAfter, what a build that stopped left
// being made or set aside leftoverAge ago, and a directory left empty.
// What a compiler from before the versions' directories left, its kinds
// under the root itself, names no executable: it goes at a new
// compiler's first look at a root already tagged, but for what a build
// was making or had set aside within leftoverAge, and one still
// installed makes it again, which the looks after leave it while it was
// used within heldAge. Past cacheBound it removes the entries least
// recently used until the cache is under it, but none a build may still
// hold, made or used within heldAge. A build that finds an entry gone
// makes it again.
//
// The trimmer removes nothing Snello did not write, by two rules. It
// keeps only a root that is Snello's, which it knows by cacheTag, a file
// of the form backup programs read to leave a cache out, with Snello's
// own line. A root without it is given it when it holds nothing but
// versions' directories of kinds, kinds' directories and the trimmer's
// own files, as a root a build filled does; a root that holds anything
// else, a directory named by mistake or shared with other programs, is
// never trimmed. And in a root that is Snello's it looks into the kinds'
// directories alone, a version's and the root's: a directory of any
// other name, which another program put there after the root was tagged,
// is left as it is, whatever its age.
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
// optimizer's objects; an earlier compiler wrote both beside the kinds,
// as it did kindLibrary.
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

	// atOnce is an age every entry is past, one dated ahead of the look
	// among them: what is given it for the time it may stay goes.
	atOnce = time.Duration(math.MinInt64)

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

// cacheKinds are the directories of entries the trimmer looks into, and
// by which a root without its tag is known: those a version's directory
// holds, and the last three, which only a compiler from before the
// versions' directories wrote, all of them then under the root.
var cacheKinds = []string{KindRuntime, KindBuilds, KindCompiler, KindTable, KindTarget, KindDebug, KindStd, LTODir, PackagesDir, kindLibrary}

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
	due, first := t.due()
	if !due {
		return
	}

	owned, tagged := t.owned()
	if !owned || !t.mark() {
		return
	}

	if !tagged {
		KeepFile(filepath.Join(t.root, cacheTag), []byte(cacheTagText))
	}

	listed, err := os.ReadDir(t.root)
	if err != nil {
		return
	}

	earlier := heldAge // what the kinds under the root hold, an earlier compiler's, once no build may hold it
	if first && tagged {
		earlier = atOnce // a root known by its directories' names alone is given the time to be found a mistake
	}

	kept := t.trimKinds(t.root, earlier)
	for _, e := range listed {
		if e.IsDir() && isVersion(e.Name()) { // not a link, whose files may be anyone's
			kept = append(kept, t.trimVersion(e.Name())...)
		}
	}

	var total int64
	for _, e := range kept {
		total += e.size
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
// which is when an upgrade leaves the build it replaced behind, and first
// reports whether this is that build's first look; a mark of a time to come, left
// by a clock since set back, is taken as old.
func (t trimmer) due() (due, first bool) {
	fi, err := os.Stat(filepath.Join(t.root, trimMark))
	if err != nil {
		return true, !t.since.IsZero()
	}

	age := t.now.Sub(fi.ModTime())
	first = fi.ModTime().Before(t.since)
	return first || age < 0 || age >= trimEvery, first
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

// owned reports whether the root is Snello's alone, and whether its tag
// says so: it holds Snello's tag, or nothing but the kinds' directories,
// versions' directories of nothing else, and the trimmer's files.
func (t trimmer) owned() (owned, tagged bool) {
	if text, err := os.ReadFile(filepath.Join(t.root, cacheTag)); err == nil {
		tagged = strings.HasPrefix(string(text), cacheTagSignature) && strings.Contains(string(text), cacheTagOwner)
		return tagged, tagged
	}

	entries, err := os.ReadDir(t.root)
	if err != nil {
		return false, false
	}

	for _, e := range entries {
		if e.IsDir() && (slices.Contains(cacheKinds, e.Name()) || isVersion(e.Name()) && onlyKinds(filepath.Join(t.root, e.Name()))) || !e.IsDir() && e.Name() == trimMark {
			continue
		}

		return false, false
	}

	return true, false
}

// trimVersion looks over the directory of the version of Snello name,
// and returns the entries kept. A version other than this one whose
// every executable is gone loses all its kinds hold, and its directory
// with them unless another program put something there. One that names no
// executable is not known to be a version's: what its kinds hold goes by
// its age.
func (t trimmer) trimVersion(name string) []cacheEntry {
	dir := filepath.Join(t.root, name)
	after := trimAfter
	if recorded, installed := executables(filepath.Join(dir, KindBuilds)); recorded && !installed && name != version.Current {
		after = atOnce
	}

	kept := t.trimKinds(dir, after)
	if len(kept) == 0 {
		os.Remove(dir) // empty, or it stays
	}

	return kept
}

// trimKinds looks into the kinds' directories under dir, a version's or
// the root, removing the entries unused for after, and returns the
// entries kept. The builds of Snello are judged by their executables. A
// kind's directory is found by the name it is listed under, since a file
// system that takes Debug for debug would answer for another program's.
// The builds come last: their records say whether the version is gone,
// which the next look must still find when this one is interrupted.
func (t trimmer) trimKinds(dir string, after time.Duration) []cacheEntry {
	listed, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var kept []cacheEntry
	builds := false
	for _, kind := range listed {
		switch {
		case !kind.IsDir() || !slices.Contains(cacheKinds, kind.Name()): // the trimmer's own files, a link, or what another program put there
		case kind.Name() == KindBuilds:
			builds = true
		default:
			kept = append(kept, t.trimKind(filepath.Join(dir, kind.Name()), after, false)...)
		}
	}

	if builds {
		kept = append(kept, t.trimBuilds(filepath.Join(dir, KindBuilds))...)
	}

	return kept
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

		path := filepath.Join(dir, listed.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			continue // removed by another build since the directory was read, or a link
		}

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
// stays with its record, which says that its version is installed, and
// one with no record goes once it holds nothing, but not one made within
// leftoverAge, which a build may be about to fill.
func (t trimmer) trimBuild(build cacheEntry, recorded bool) []cacheEntry {
	packages := t.trimKind(filepath.Join(build.path, PackagesDir), trimAfter, false)
	inUse := recorded && len(packages) > 0
	kept := append(packages, t.trimKind(filepath.Join(build.path, LTODir), trimAfter, inUse)...)
	if !recorded && len(kept) == 0 && t.now.Sub(build.used) > leftoverAge {
		os.Remove(build.path) // empty, or it stays: nothing says that what it holds is Snello's
	}

	return kept
}

// trimKind removes from the directory dir, a kind's or one of a build's,
// the entries unused for after and what a build that stopped left, an
// entry being made or set aside being left to it for leftoverAge whatever
// after is, and the directory when that empties it, and returns the
// entries kept. An empty directory made within leftoverAge stays, since a
// link may be about to write its first file there. linked says that a
// link still prunes its own files in dir, whose age is then the linker's
// to judge.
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
		name := listed.Name()
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			continue // removed by another build since the directory was read
		}

		entry := cacheEntry{path: path, used: info.ModTime(), dir: info.IsDir()}
		age := t.now.Sub(entry.used)
		old := age > after && !(linked && strings.HasPrefix(name, linkerPrefix))
		if leftover(name) {
			old = age > leftoverAge
		}

		if old && t.remove(entry) {
			continue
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
// directory. The time is asked of the entry itself, as remove asks it
// again, and not taken from the listing of the directory it is in, where
// Windows brings it up to date late: an entry would seem used since.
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

// AdoptCache has the cache looked over at the first command this build
// of Snello runs, whatever the command, so that what the one it replaced
// left is gone as soon as it is installed and run once. Every command
// calls it as it starts, and pays one read of this compiler's record once
// it is written. A root that is not there holds nothing to remove and is
// not made, and one that is not Snello's alone is left as it is.
func AdoptCache() {
	root, on := CacheDir()
	dir, _, ok := buildPath()
	if !on || !ok {
		return
	}

	if _, err := os.Stat(filepath.Join(dir, buildRecord)); err == nil {
		return
	}

	if owned, _ := (trimmer{root: root}).owned(); !owned {
		return
	}

	BuildDir()
	TrimCache()
}

// TrimCache has the cache looked over when a look is due, an hour after
// the last or when a compiler new to the cache has not looked yet: a
// build calls it once it has linked, and pays one read of the root's mark
// and of this compiler's record the first time in its process, and
// nothing after.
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

// isVersion reports whether name is one a version's directory has, a
// version of Snello's.
func isVersion(name string) bool {
	_, ok := version.Parse(name)
	return ok
}

// onlyKinds reports whether the directory dir holds nothing but kinds'
// directories.
func onlyKinds(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return !e.IsDir() || !slices.Contains(cacheKinds, e.Name())
	})
}

// executables reports whether a build of Snello in dir, a KindBuilds
// directory, has a record, and whether the executable of one is there
// still.
func executables(dir string) (recorded, installed bool) {
	builds, err := os.ReadDir(dir)
	if err != nil {
		return false, false
	}

	for _, build := range builds {
		self, err := os.ReadFile(filepath.Join(dir, build.Name(), buildRecord))
		if err != nil || buildName(string(self)) != build.Name() {
			continue // one set aside, one without its record, or not Snello's
		}

		recorded = true
		if !buildGone(string(self)) {
			return true, true
		}
	}

	return recorded, false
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
