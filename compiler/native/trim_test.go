// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/version"
)

// own is the directory of this version of Snello under a cache's root, as
// a testEntry's path begins.
const own = version.Current + "/"

// A testEntry is an entry a test puts in a cache: its path under the root,
// with a separator at its end for a directory, how long before the
// test's time it was last used, and the bytes it holds.
type testEntry struct {
	path string
	age  time.Duration
	size int
}

// fillCache makes the entries under root, each last used its age before
// now: a file of its size, or a directory holding one file of it.
func fillCache(t *testing.T, root string, now time.Time, entries []testEntry) {
	t.Helper()
	for _, e := range entries {
		path := filepath.Join(root, filepath.FromSlash(e.path))
		file := path
		if e.path[len(e.path)-1] == '/' {
			file = filepath.Join(path, "object.o")
		}

		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(file, make([]byte, e.size), 0o644); err != nil {
			t.Fatal(err)
		}

		then := now.Add(-e.age)
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
	}
}

// left returns what the cache at root holds, each path under it with
// / between its elements: the entries of each kind's directory, a
// version's and the root's, a directory left empty by its name and a /,
// and the root's own files.
func left(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	var list func(dir string, kinds bool)
	list = func(dir string, kinds bool) {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			t.Fatal(err)
		}

		if dir != "" && len(entries) == 0 {
			paths = append(paths, dir)
		}

		for _, e := range entries {
			if name := dir + e.Name(); e.IsDir() && kinds {
				list(name+"/", isVersion(e.Name()))
			} else {
				paths = append(paths, name)
			}
		}
	}

	list("", true)
	sort.Strings(paths)
	return paths
}

// madeBy makes the directory of the build of Snello whose executable is
// at path, as it is now, under the cache at root, and returns the
// directory's path under root, with / between its elements.
func madeBy(t *testing.T, root, path string, now time.Time) string {
	t.Helper()
	stamp, err := fileStamp(path)
	if err != nil {
		t.Fatal(err)
	}

	self := path + "\n" + stamp
	dir := own + KindBuilds + "/" + buildName(self)
	record := filepath.Join(root, filepath.FromSlash(dir), buildRecord)
	KeepFile(record, []byte(self))
	then := now.Add(-2 * leftoverAge)
	if err := os.Chtimes(record, then, then); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestRenew checks that a use renews an entry's time when it is more
// than an hour old, a file's and a directory's, leaves a newer one as
// it is, so that an entry used every second is written once an hour,
// and reports an entry that is not there.
func TestRenew(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second)
	fillCache(t, root, now, []testEntry{
		{own + "table/old", 2 * time.Hour, 1},
		{own + "table/recent", 30 * time.Minute, 1},
		{own + "runtime/old/", 2 * time.Hour, 1},
	})

	for name, want := range map[string]time.Time{
		own + "table/old":    now,
		own + "table/recent": now.Add(-30 * time.Minute),
		own + "runtime/old":  now,
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if !renew(path, now) {
			t.Errorf("%s: a use found no entry", name)
		}

		if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(want) {
			t.Errorf("%s: after a use its time is %v, want %v (%v)", name, fi.ModTime(), want, err)
		}
	}

	if renew(filepath.Join(root, version.Current, "table", "gone"), now) {
		t.Error("a use found an entry that is not there")
	}
}

// TestTrimHourly checks the look over the cache: it removes the entries
// of every kind unused for five days, those of an earlier compiler's
// kinds unused for two hours, and what a build that stopped left being
// made or set aside an hour ago, keeps the rest, removes a directory it
// emptied, and gives the root Snello's tag and the mark of
// the look; within an hour of the mark nothing is looked over, and an
// hour after it the cache is looked over again.
func TestTrimHourly(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second)
	fillCache(t, root, now, []testEntry{
		{own + "runtime/fresh/", time.Minute, 10},
		{own + "runtime/old/", 6 * 24 * time.Hour, 10},
		{own + "runtime/tmp-recent/", time.Minute, 10},
		{own + "runtime/tmp-abandoned/", 2 * time.Hour, 10},
		{own + "runtime/used.stale-1/", 2 * time.Hour, 10},
		{own + "runtime/used.stale-recent/", time.Minute, 10},
		{"packages/0123.export", 6 * 24 * time.Hour, 10},
		{"packages/4567.export", heldAge - time.Minute, 10},
		{"packages/89ab/", heldAge + time.Minute, 10},
		{own + "compiler/recent", 4 * 24 * time.Hour, 10},
		{own + "compiler/old", 6 * 24 * time.Hour, 10},
		{own + "table/old", 6 * 24 * time.Hour, 10},
		{own + "target/old", 6 * 24 * time.Hour, 10},
		{own + "debug/old/", 6 * 24 * time.Hour, 10},
		{own + "std/src/", 6 * 24 * time.Hour, 10},
		{"lto/0123456789abcdef0123456789abcdef.o", 6 * 24 * time.Hour, 10},
		{"lto/new-1234.o", 2 * time.Hour, 10},
		{"lto/new-5678.o", time.Minute, 10},
	})

	trimmer{root: root, now: now, bound: cacheBound}.run()
	want := []string{own + "compiler/recent", own + "runtime/fresh", own + "runtime/tmp-recent", own + "runtime/used.stale-recent", cacheTag, "lto/new-5678.o", "packages/4567.export", trimMark}
	if got := left(t, root); !slices.Equal(got, want) {
		t.Fatalf("the look left\n%v, want\n%v", got, want)
	}

	if text, err := os.ReadFile(filepath.Join(root, cacheTag)); err != nil || string(text) != cacheTagText {
		t.Errorf("the root's tag is %q, %v", text, err)
	}

	fillCache(t, root, now, []testEntry{{own + "table/older", 6 * 24 * time.Hour, 10}})
	trimmer{root: root, now: now.Add(trimEvery - time.Minute), bound: cacheBound}.run()
	if got := left(t, root); !slices.Contains(got, own+"table/older") {
		t.Errorf("the cache was looked over twice within an hour: %v", got)
	}

	trimmer{root: root, now: now.Add(trimEvery), bound: cacheBound}.run()
	if got := left(t, root); slices.Contains(got, own+"table/older") || slices.Contains(got, own+"table/") {
		t.Errorf("an hour after the look, the cache was not looked over: %v", got)
	}
}

// TestTrimKinds checks that the look keeps the kinds' directories of a
// root that is Snello's and no other: a kind an earlier compiler wrote
// and this one does not loses what was unused for two hours, the
// linker's own files among it, and goes when nothing is left in it; a
// directory of any other name, which another program put in the root
// after it was tagged, is left as it is whatever its age, the cache far past its bound included; and so
// is a kind's name that is a link to a directory elsewhere.
func TestTrimKinds(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second)
	fillCache(t, root, now, []testEntry{
		{"library/old/", 6 * 24 * time.Hour, 10},
		{"library/older", 30 * 24 * time.Hour, 10},
		{"lto/llvmcache-0638E3F50310D0F5", heldAge + time.Minute, 10},
		{"lto/options-95935f8ad5f648b7/", heldAge + time.Minute, 10},
		{own + "runtime/fresh/", time.Minute, 10},
	})

	trimmer{root: root, now: now, bound: cacheBound}.run()
	if got, want := left(t, root), []string{own + "runtime/fresh", cacheTag, trimMark}; !slices.Equal(got, want) {
		t.Fatalf("the look left %v, want %v", got, want)
	}

	elsewhere := t.TempDir()
	fillCache(t, elsewhere, now, []testEntry{{"kept/old", 6 * 24 * time.Hour, 10}})
	linked := true
	if err := os.Symlink(filepath.Join(elsewhere, "kept"), filepath.Join(root, version.Current, KindTable)); err != nil {
		linked = false // a system that gives the test no links
	}

	fillCache(t, root, now, []testEntry{
		{"go-build/old", 6 * 24 * time.Hour, 10},
		{"go-build/fresh", time.Minute, 10},
		{"notes/todo.txt", 30 * 24 * time.Hour, 10},
		{"Debug/mine/", 30 * 24 * time.Hour, 10}, // a kind's name to a file system that folds case
	})

	foreign := []string{cacheTag, "Debug/mine", "go-build/fresh", "go-build/old", "notes/todo.txt", trimMark}
	if linked {
		foreign = []string{own + KindTable, cacheTag, "Debug/mine", "go-build/fresh", "go-build/old", "notes/todo.txt", trimMark}
	}

	for _, c := range []struct {
		bound int64
		kinds []string // what is left of the kinds' own entries
	}{
		{cacheBound, []string{own + "runtime/fresh"}},
		{1, nil}, // past the bound the kinds' entries go, and nothing else
	} {
		now = now.Add(trimEvery)
		trimmer{root: root, now: now, bound: c.bound}.run()
		want := append(slices.Clone(foreign), c.kinds...)
		sort.Strings(want)
		if got := left(t, root); !slices.Equal(got, want) {
			t.Errorf("with another program's directories and a bound of %d, the look left\n%v, want\n%v", c.bound, got, want)
		}
	}

	if _, err := os.Stat(filepath.Join(elsewhere, "kept", "old")); err != nil {
		t.Errorf("the look removed a file through a link: %v", err)
	}
}

// TestTrimOwned checks how a root is known as Snello's: a root holding
// the kinds and the mark of an earlier look alone is given the tag and
// looked over, a mark of a time to come, which a clock since set back
// left, counting as old; a tag of Snello's holding lines this compiler
// does not write is Snello's still; and a root tagged as another
// program's cache, with the signature every such tag has, is not.
func TestTrimOwned(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	root := t.TempDir()
	fillCache(t, root, now, []testEntry{
		{trimMark, -time.Hour, 0},
		{own + "table/old", 6 * 24 * time.Hour, 10},
	})

	trimmer{root: root, now: now, bound: cacheBound}.run()
	if got, want := left(t, root), []string{cacheTag, trimMark}; !slices.Equal(got, want) {
		t.Errorf("with a mark of a time to come and no tag, the look left %v, want %v", got, want)
	}

	root = t.TempDir()
	fillCache(t, root, now, []testEntry{{own + "table/old", 6 * 24 * time.Hour, 10}})
	later := cacheTagSignature + "# a line of a later compiler's\n" + cacheTagOwner
	if err := os.WriteFile(filepath.Join(root, cacheTag), []byte(later), 0o644); err != nil {
		t.Fatal(err)
	}

	trimmer{root: root, now: now, bound: cacheBound}.run()
	if got, want := left(t, root), []string{cacheTag, trimMark}; !slices.Equal(got, want) {
		t.Errorf("with a later compiler's tag, the look left %v, want %v", got, want)
	}

	root = t.TempDir()
	fillCache(t, root, now, []testEntry{{own + "table/old", 6 * 24 * time.Hour, 10}})
	other := cacheTagSignature + "# This file is a cache directory tag created by another program.\n"
	if err := os.WriteFile(filepath.Join(root, cacheTag), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}

	trimmer{root: root, now: now, bound: 1}.run()
	if got, want := left(t, root), []string{own + "table/old", cacheTag}; !slices.Equal(got, want) {
		t.Errorf("with another program's cache tag, the look left %v, want %v", got, want)
	}
}

// TestTrimEntries checks the rules an entry is judged by: a name of
// the link-time optimizer's own is the linker's in a build's directory
// for it alone, and an entry of a kind so named goes at five days; an entry
// that is a link is removed as a link, what it names left; an entry
// dated ahead of the look is kept; and a directory that cannot be
// renamed aside is left whole, for the next look.
func TestTrimEntries(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second).Add(6 * 24 * time.Hour) // the look's time, six days on, so that the link made below is that old
	fillCache(t, root, now, []testEntry{
		{own + "runtime/llvmcache-0638E3F50310D0F5", 6 * 24 * time.Hour, 10},
		{own + "table/ahead", -6 * 24 * time.Hour, 10},
		{"packages/held/", 6 * 24 * time.Hour, 10},
	})

	elsewhere := t.TempDir()
	fillCache(t, elsewhere, now, []testEntry{{"kept/old", 6 * 24 * time.Hour, 10}})
	link := filepath.Join(root, version.Current, KindDebug, "link")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}

	want := []string{own + "table/ahead", cacheTag, trimMark}
	if err := os.Symlink(filepath.Join(elsewhere, "kept"), link); err != nil {
		want = []string{own + "debug/", own + "table/ahead", cacheTag, trimMark} // a system that gives the test no links
	}

	packages := filepath.Join(root, PackagesDir)
	locked := os.Chmod(packages, 0o555) == nil && os.Rename(filepath.Join(packages, "held"), filepath.Join(packages, "moved")) != nil
	if locked {
		want = append(want, "packages/held")
		sort.Strings(want)
	} else { // a user or a system no mode stops: the directory as it was, since a system that takes the mode for a mark of its own then refuses to remove the directory once it is empty
		os.Rename(filepath.Join(packages, "moved"), filepath.Join(packages, "held"))
		os.Chmod(packages, 0o755)
	}

	trimmer{root: root, now: now, bound: cacheBound}.run()
	os.Chmod(packages, 0o755)
	if got := left(t, root); !slices.Equal(got, want) {
		t.Errorf("the look left\n%v, want\n%v", got, want)
	}

	if _, err := os.Stat(filepath.Join(elsewhere, "kept", "old")); err != nil {
		t.Errorf("the look removed a file through a link: %v", err)
	}

	if _, err := os.Stat(filepath.Join(packages, "held", "object.o")); locked && err != nil {
		t.Errorf("a directory that could not be renamed aside is not whole: %v", err)
	}
}

// TestSizeOf checks what an entry counts for toward the bound: a file
// its bytes, and a directory those of every file under it.
func TestSizeOf(t *testing.T) {
	root := t.TempDir()
	fillCache(t, root, time.Now(), []testEntry{
		{"entry/one", 0, 100},
		{"entry/inner/two", 0, 200},
	})

	for name, want := range map[string]int64{"entry": 300, filepath.Join("entry", "one"): 100} {
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}

		if got := sizeOf(path, info); got != want {
			t.Errorf("%s counts for %d bytes, want %d", name, got, want)
		}
	}
}

// TestTrimForeignRoot checks that the look removes nothing from a root
// that is not Snello's alone, and writes nothing into it: one that holds
// another program's directory beside the kinds', one that holds a file
// of the user's, and one tagged as another program's cache. A kind's
// name is no sign: a directory named runtime there is not Snello's.
func TestTrimForeignRoot(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	old := []testEntry{
		{own + "runtime/old/", 6 * 24 * time.Hour, 10},
		{"packages/old.export", 6 * 24 * time.Hour, 10},
	}

	for name, foreign := range map[string]testEntry{
		"another program's directory": {"go-build/old", 6 * 24 * time.Hour, 10},
		"a file of the user's":        {"notes.txt", 6 * 24 * time.Hour, 10},
		"another program's tag":       {cacheTag, time.Minute, 10},
	} {
		root := t.TempDir()
		fillCache(t, root, now, append([]testEntry{foreign}, old...))
		want := left(t, root)
		trimmer{root: root, now: now, bound: 1}.run()
		if got := left(t, root); !slices.Equal(got, want) {
			t.Errorf("%s: the look left %v, want %v", name, got, want)
		}

		if text, _ := os.ReadFile(filepath.Join(root, cacheTag)); string(text) == cacheTagText {
			t.Errorf("%s: the root was tagged as Snello's", name)
		}
	}
}

// TestTrimBound checks the bound: a cache past it loses the entries
// least recently used, of whatever kind, until it is under it, a
// directory counting for the files it holds, and one under it loses
// none. The link-time optimizer's own files count toward the bound by
// the time they were written. An entry a build still running may hold, its
// time within an hour of renewal and an hour of a build, stays whatever
// the bound.
func TestTrimBound(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second)
	running, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	build := madeBy(t, root, running, now)
	entries := []testEntry{
		{build + "/lto/llvmcache-0638E3F50310D0F5", 6 * 24 * time.Hour, 300},
		{own + "runtime/first/", 4 * time.Hour, 300},
		{own + "target/second", 3 * time.Hour, 300},
		{build + "/packages/0123.export", 2 * time.Hour, 300},
		{own + "table/third", time.Hour, 300},
	}

	linkers := func() bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(entries[0].path)))
		return err == nil
	}

	fillCache(t, root, now, entries)
	trimmer{root: root, now: now, bound: 1500}.run()
	want := []string{build, own + "runtime/first", own + "table/third", own + "target/second", cacheTag, trimMark}
	if got := left(t, root); !slices.Equal(got, want) || !linkers() {
		t.Fatalf("under the bound, the look left\n%v, want\n%v", got, want)
	}

	trimmer{root: root, now: now.Add(trimEvery), bound: 700}.run()
	want = []string{build, own + "table/third", cacheTag, trimMark}
	if got := left(t, root); !slices.Equal(got, want) || linkers() {
		t.Errorf("past the bound, the look left\n%v, want\n%v", got, want)
	}

	later := now.Add(2 * trimEvery)
	fillCache(t, root, later, []testEntry{
		{own + "runtime/tmp-making/", time.Minute, 300},
		{own + "runtime/used/", 30 * time.Minute, 300},
		{own + "table/held", heldAge - time.Minute, 300},
		{own + "table/free", heldAge + time.Minute, 300},
	})

	trimmer{root: root, now: later, bound: 1}.run()
	want = []string{build, own + "runtime/tmp-making", own + "runtime/used", own + "table/held", cacheTag, trimMark}
	if got := left(t, root); !slices.Equal(got, want) {
		t.Errorf("far past the bound, the look left\n%v, want what a build may still hold\n%v", got, want)
	}
}

// TestTrimKeepsUsed checks that an entry a build used after the look
// read its time is not removed: the look takes it for one in use.
func TestTrimKeepsUsed(t *testing.T) {
	root := t.TempDir()
	now := time.Now().Truncate(time.Second)
	fillCache(t, root, now, []testEntry{{own + "runtime/entry/", 6 * 24 * time.Hour, 10}})
	path := filepath.Join(root, version.Current, "runtime", "entry")
	read := cacheEntry{path: path, used: now.Add(-6 * 24 * time.Hour), dir: true}
	if !renew(path, now) {
		t.Fatal("a use found no entry")
	}

	if (trimmer{root: root, now: now, bound: cacheBound}).remove(read) {
		t.Error("the look removed an entry used since it read its time")
	}

	if _, err := os.Stat(filepath.Join(path, "object.o")); err != nil {
		t.Errorf("the entry is not whole: %v", err)
	}
}

// TestTrimCache checks the look a build asks for: it reads the root
// SNELLO_CACHE names, once for a process within an hour, and does
// nothing with the cache off.
func TestTrimCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	now := time.Now()
	fillCache(t, root, now, []testEntry{{own + "table/old", 6 * 24 * time.Hour, 10}})
	TrimCache()
	if got, want := left(t, root), []string{cacheTag, trimMark}; !slices.Equal(got, want) {
		t.Fatalf("the look left %v, want %v", got, want)
	}

	if err := os.Remove(filepath.Join(root, trimMark)); err != nil {
		t.Fatal(err)
	}

	fillCache(t, root, now, []testEntry{{own + "table/old", 6 * 24 * time.Hour, 10}})
	TrimCache()
	if got := left(t, root); !slices.Contains(got, own+"table/old") {
		t.Errorf("the process looked the root over twice within an hour: %v", got)
	}

	t.Setenv(CacheEnv, CacheOff)
	TrimCache() // nothing to look over
}

// TestTrimBuilds checks what the look keeps of the builds of Snello: the
// directory of one whose executable was replaced, or removed, goes
// whole, whatever its age, and one set aside by a look that stopped,
// its record gone or not. That of one still there loses what was unused
// for five days, the linker's own files only once the compiler is not
// used, and stays with its record when it holds nothing else, as the
// empty directory a link was just given does. One with no record is
// judged by its entries' age, and stays when it holds anything else; a
// directory not named by its record, which Snello did not write, stays;
// and nothing is removed through a link.
func TestTrimBuilds(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	builds := make(map[string]string)
	for _, name := range []string{"kept", "replaced", "removed", "aside", "idle", "unused", "starting", "linked"} {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}

		builds[name] = madeBy(t, root, path, now)
		if name == "replaced" || name == "removed" || name == "aside" || name == "kept" {
			fillCache(t, root, now, []testEntry{{builds[name] + "/packages/fresh/", time.Minute, 10}})
		}
	}

	if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(builds["starting"]), LTODir), 0o755); err != nil {
		t.Fatal(err)
	}

	elsewhere := t.TempDir()
	fillCache(t, elsewhere, now, []testEntry{{"mine/old.o", 30 * 24 * time.Hour, 10}})
	linked := filepath.Join(root, filepath.FromSlash(builds["linked"]))
	os.Symlink(filepath.Join(elsewhere, "mine"), filepath.Join(linked, LTODir)) // a system that gives the test no links has nothing to follow

	kept := builds["kept"]
	fillCache(t, root, now, []testEntry{
		{kept + "/packages/old.export", 6 * 24 * time.Hour, 10},
		{kept + "/lto/0123.o", 6 * 24 * time.Hour, 10},
		{kept + "/lto/llvmcache-01", 6 * 24 * time.Hour, 10},
		{builds["unused"] + "/packages/old/", 6 * 24 * time.Hour, 10},
		{builds["unused"] + "/lto/llvmcache-01", 6 * 24 * time.Hour, 10},
		{own + "builds/" + buildName("unrecorded") + "/packages/old/", 6 * 24 * time.Hour, 10},
		{own + "builds/" + buildName("artifact") + "/program", 30 * 24 * time.Hour, 10},
		{own + "builds/" + buildName("halfway") + staleEntry + "1/packages/fresh/", time.Minute, 10},
		{own + "builds/" + buildName("another") + "/snello", 30 * 24 * time.Hour, 10},
		{own + "builds/v1/snello", 30 * 24 * time.Hour, 10},
		{own + "builds/v1/packages/mine", 30 * 24 * time.Hour, 10},
	})

	if err := os.WriteFile(filepath.Join(bin, "replaced"), []byte("a newer version"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(bin, "removed")); err != nil {
		t.Fatal(err)
	}

	aside := filepath.Join(root, filepath.FromSlash(builds["aside"]))
	if err := os.Rename(aside, aside+staleEntry+"1"); err != nil {
		t.Fatal(err)
	}

	hours := now.Add(-2 * leftoverAge)
	for _, build := range []string{builds["idle"], builds["unused"], own + "builds/" + buildName("unrecorded"), own + "builds/" + buildName("artifact")} { // last written into hours ago
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(build)), hours, hours); err != nil {
			t.Fatal(err)
		}
	}

	trimmer{root: root, now: now, bound: cacheBound}.run()
	want := []string{own + "builds/" + buildName("another"), own + "builds/" + buildName("artifact"), own + "builds/v1", cacheTag, kept, builds["idle"], builds["unused"], builds["starting"], builds["linked"], trimMark}
	sort.Strings(want)
	if got := left(t, root); !slices.Equal(got, want) {
		t.Errorf("the look left\n%v, want\n%v", got, want)
	}

	for path, want := range map[string]bool{
		kept + "/packages/fresh":                             true,
		kept + "/packages/old.export":                        false,
		kept + "/lto/0123.o":                                 false,
		kept + "/lto/llvmcache-01":                           true,
		builds["starting"] + "/lto":                          true,
		own + "builds/v1/snello":                             true,
		own + "builds/" + buildName("artifact") + "/program": true,
		own + "builds/v1/packages/mine":                      true,
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); (err == nil) != want {
			t.Errorf("after the look %s is there: %v, want %v", path, err == nil, want)
		}
	}

	if _, err := os.Stat(filepath.Join(elsewhere, "mine", "old.o")); err != nil {
		t.Errorf("the look removed a file through a link: %v", err)
	}
}

// TestTrimVersions checks what the look keeps of the versions of Snello.
// One whose every executable is gone loses all it kept, however lately it
// was used, and its directory, but not a file another program put there.
// One with an executable still installed keeps what five days keep, as
// this version does, and so does one that names no executable. A name
// that is no version's, and a link named as one, are left.
func TestTrimVersions(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	now := time.Now().Truncate(time.Second)
	record := func(version, name string) {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}

		made := filepath.Join(root, filepath.FromSlash(madeBy(t, root, path, now)))
		dir := filepath.Join(root, version, KindBuilds, filepath.Base(made))
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.Rename(made, dir); err != nil {
			t.Fatal(err)
		}

		fillCache(t, dir, now, []testEntry{{"packages/fmt/", time.Minute, 10}})
	}

	record("0.0.1", "replaced")
	record("0.0.2", "removed")
	record("0.0.3", "installed")
	record("0.0.3", "rebuilt")
	record("0.2.0-rc.1", "later")
	fillCache(t, root, now, []testEntry{
		{"0.0.1/runtime/fresh/", time.Minute, 10},
		{"0.0.1/table/ahead", -time.Hour, 10},
		{"0.0.2/std/src/", time.Minute, 10},
		{"0.0.2/notes/mine", time.Minute, 10},
		{"0.0.3/runtime/fresh/", time.Minute, 10},
		{"0.0.3/runtime/old/", 6 * 24 * time.Hour, 10},
		{"0.0.4/runtime/fresh/", time.Minute, 10},
		{"0.0.5/runtime/old/", 6 * 24 * time.Hour, 10},
		{"0.2.0-rc.1/table/fresh", time.Minute, 10},
		{"v9/runtime/old/", 6 * 24 * time.Hour, 10},
		{own + "runtime/fresh/", time.Minute, 10},
		{own + "runtime/old/", 6 * 24 * time.Hour, 10},
	})

	hours := now.Add(-2 * leftoverAge)
	if err := os.Chtimes(filepath.Join(root, "0.0.4"), hours, hours); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, cacheTag), []byte(cacheTagText), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(bin, "replaced"), []byte("the version after"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"removed", "rebuilt"} {
		if err := os.Remove(filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}

	elsewhere := t.TempDir()
	fillCache(t, elsewhere, now, []testEntry{{"runtime/mine/", 6 * 24 * time.Hour, 10}})
	os.Symlink(elsewhere, filepath.Join(root, "0.0.6")) // a system that gives the test no links has nothing to follow

	trimmer{root: root, now: now, bound: cacheBound}.run()
	for path, want := range map[string]bool{
		"0.0.1":                  false,
		"0.0.2/std":              false,
		"0.0.2/builds":           false,
		"0.0.2/notes/mine":       true,
		"0.0.3/runtime/fresh":    true,
		"0.0.3/runtime/old":      false,
		"0.0.4/runtime/fresh":    true,
		"0.0.5":                  false,
		"0.2.0-rc.1/table/fresh": true,
		"v9/runtime/old":         true,
		own + "runtime/fresh":    true,
		own + "runtime/old":      false,
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); (err == nil) != want {
			t.Errorf("after the look %s is there: %v, want %v", path, err == nil, want)
		}
	}

	if builds, _ := os.ReadDir(filepath.Join(root, "0.0.3", KindBuilds)); len(builds) != 1 {
		t.Errorf("the look left %d builds of a version with one installed, want that one", len(builds))
	}

	if _, err := os.Stat(filepath.Join(elsewhere, "runtime", "mine")); err != nil {
		t.Errorf("the look removed a file through a link: %v", err)
	}
}

// TestTrimOwnedVersions checks that a root with no tag is Snello's when
// its versions' directories hold kinds alone, and is not when one holds
// anything else: a directory of another program's releases, say.
func TestTrimOwnedVersions(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for entry, want := range map[string]bool{"0.0.1/runtime/old/": true, "0.0.1/assets/old/": false, "0.0.1/notes.txt": false} {
		root := t.TempDir()
		fillCache(t, root, now, []testEntry{{entry, 6 * 24 * time.Hour, 10}})
		if got, tagged := (trimmer{root: root, now: now}).owned(); got != want || tagged {
			t.Errorf("a root holding %s is Snello's: %v, want %v, and tagged: %v", entry, got, want, tagged)
		}
	}
}

// TestAdoptCache checks the first command of a compiler new to the cache:
// what an earlier version and a compiler from before the versions'
// directories left goes at once, however lately it was used, and the
// next command looks at nothing. A root that is not there is not made,
// one that is not Snello's is left as it is, and nothing is done with the
// cache off.
func TestAdoptCache(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	t.Setenv(CacheEnv, root)
	AdoptCache()
	if _, err := os.Stat(root); err == nil {
		t.Error("a cache that was not there was made")
	}

	now := time.Now()
	old := []testEntry{
		{"runtime/fresh/", time.Minute, 10},
		{"runtime/tmp-making/", time.Minute, 10},
		{"lto/llvmcache-01", time.Minute, 10},
		{"0.0.1/runtime/fresh/", time.Minute, 10},
		{"0.0.1/builds/" + buildName("/gone/snello\n1 1") + "/packages/fmt/", time.Minute, 10},
		{trimMark, time.Minute, 0},
	}
	fillCache(t, root, now, old)
	KeepFile(filepath.Join(root, cacheTag), []byte(cacheTagText))
	KeepFile(filepath.Join(root, "0.0.1", KindBuilds, buildName("/gone/snello\n1 1"), buildRecord), []byte("/gone/snello\n1 1"))
	AdoptCache()
	dir, _, _ := buildPath()
	want := []string{own + KindBuilds + "/" + filepath.Base(dir), cacheTag, "runtime/tmp-making", trimMark}
	if got := left(t, root); !slices.Equal(got, want) {
		t.Fatalf("a new compiler's first command left %v, want %v", got, want)
	}

	trimLooks.Delete(root) // as another process, hours later
	fillCache(t, root, now, []testEntry{{"runtime/old/", 6 * 24 * time.Hour, 10}, {trimMark, 2 * trimEvery, 0}})
	AdoptCache()
	if got := left(t, root); !slices.Contains(got, "runtime/old") {
		t.Errorf("the second command looked the cache over: %v", got)
	}

	untagged := t.TempDir()
	t.Setenv(CacheEnv, untagged)
	fillCache(t, untagged, now, []testEntry{{"packages/mine/", time.Minute, 10}})
	AdoptCache()
	if got := left(t, untagged); !slices.Contains(got, "packages/mine") {
		t.Errorf("a root known by its names alone lost what was just written: %v", got)
	}

	foreign := t.TempDir()
	t.Setenv(CacheEnv, foreign)
	fillCache(t, foreign, now, []testEntry{{"runtime/mine/", time.Minute, 10}, {"notes.txt", time.Minute, 10}})
	AdoptCache()
	if got, want := left(t, foreign), []string{"notes.txt", "runtime/mine"}; !slices.Equal(got, want) {
		t.Errorf("a root that is not Snello's holds %v, want %v", got, want)
	}

	t.Setenv(CacheEnv, CacheOff)
	AdoptCache() // nothing to look over
}

// TestTrimNewBuild checks that the first look of a compiler new to the
// cache does not wait for the hour to pass: what the version it replaced
// left goes at its first look, and the next link looks at nothing.
func TestTrimNewBuild(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	replaced := filepath.Join(t.TempDir(), "snello")
	if err := os.WriteFile(replaced, []byte("0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	older := madeBy(t, root, replaced, now)
	fillCache(t, root, now, []testEntry{
		{older + "/packages/fmt/", time.Minute, 10},
		{trimMark, time.Minute, 0},
	})

	if err := os.WriteFile(replaced, []byte("0.1.0 and more"), 0o755); err != nil {
		t.Fatal(err)
	}

	dir, ok := BuildDir()
	if !ok {
		t.Fatal("BuildDir found no directory")
	}

	TrimCache()
	if got, want := left(t, root), []string{own + KindBuilds + "/" + filepath.Base(dir), cacheTag, trimMark}; !slices.Equal(got, want) {
		t.Fatalf("a new compiler's first look left %v, want %v", got, want)
	}

	record, err := os.Stat(filepath.Join(dir, buildRecord))
	if err != nil {
		t.Fatal(err)
	}

	if due, _ := (trimmer{root: root, now: time.Now(), since: record.ModTime()}).due(); due {
		t.Error("a look is due again right after the first")
	}
}

// TestBuildDir checks the directory of this build of Snello: under the
// cache's root, named by its record, which names the running executable,
// kept by a second call, and none with the cache off.
func TestBuildDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv(CacheEnv, root)
	dir, ok := BuildDir()
	if !ok || filepath.Dir(dir) != filepath.Join(root, version.Current, KindBuilds) {
		t.Fatalf("BuildDir() = %q, %v, want a directory of %s", dir, ok, filepath.Join(root, version.Current, KindBuilds))
	}

	self, err := os.ReadFile(filepath.Join(dir, buildRecord))
	if err != nil || buildName(string(self)) != filepath.Base(dir) || buildGone(string(self)) {
		t.Errorf("the record %q, %v, does not name the running executable", self, err)
	}

	if again, _ := BuildDir(); again != dir {
		t.Errorf("a second call gave %q, want %q", again, dir)
	}

	t.Setenv(CacheEnv, CacheOff)
	if dir, ok := BuildDir(); ok {
		t.Errorf("with the cache off, BuildDir() = %q", dir)
	}
}
