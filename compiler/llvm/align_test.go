// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/types"
)

// alignSrc holds an aligned struct in every placement the layout
// decides: a local, a package variable, a field of another struct, an
// option, a tuple, a slice's element and a closure's capture.
const alignSrc = `package main

import "sync"

struct Shard @CacheLine { hits sync.Counter }

struct Pair { tag byte; shard Shard }

var global = Shard{hits: sync.NewCounter(0)}

struct Point @Align(64) { x int; y int }

var origin = Point{x: 1, y: 2}

func pair() (Shard, Shard) { return (Shard{hits: sync.NewCounter(7)}, Shard{hits: sync.NewCounter(8)}) }

var left, right = pair()

func count(p ref Pair) int { return p.shard.hits.Load() }

func main() {
	local := Shard{hits: sync.NewCounter(1)}
	pair := Pair{tag: 1, shard: Shard{hits: sync.NewCounter(2)}}
	maybe := Some(Shard{hits: sync.NewCounter(3)})
	both := (Shard{hits: sync.NewCounter(4)}, 5)
	shards := []Shard{Shard{hits: sync.NewCounter(6)}}
	read := func() int { return local.hits.Load() }
	first, second := both
	print(count(ref pair), global.hits.Load(), read(), len(shards), first.hits.Load(), second, origin.x, left.hits.Load(), right.hits.Load())
	match maybe {
		Some(s) => print(s.hits.Load()),
		None => print(0),
	}
}
`

// TestAlign checks the layout an Align attribute gives: the struct's
// size rounded to the alignment with a member of bytes, a struct
// holding it padded before it and taking the alignment, an option and a
// tuple padded the same way, and every slot and global of it aligned.
func TestAlign(t *testing.T) {
	out := emitSource(t, alignSrc)
	for _, want := range []string{
		"%Shard = type { %sn_sync_Counter, %sn_pad_w15 }", "%sn_pad_w15 = type [15 x i64]", "%sn_pad_b7 = type [7 x i8]", // 8 bytes of counter, rounded to the line with words, as named padding types
		"%Pair = type { i8, %sn_pad_b7, %sn_pad_w15, %Shard }", // the shard put at its alignment, the gap bytes then words
		"alloca %Shard, align 128", "alloca %Pair, align 128",  // the locals
		"global %Shard zeroinitializer, align 128",                                // the package variable
		"{ i1, %sn_pad_b7, %sn_pad_w15, %Shard }", "{ %Shard, i64, %sn_pad_w15 }", // the option and the tuple
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the IR lacks %q", want)
		}
	}

	body := irFunction(t, out, "sn__count")
	if !strings.Contains(body, "getelementptr inbounds %Pair, ptr") || !strings.Contains(body, ", i32 0, i32 3") {
		t.Errorf("count does not reach the shard at its member among the padding:\n%s", body)
	}
}

// TestAlignRefused checks the backend's refusal of an aligned struct in a
// place the checker cannot see refused: a generic enum's variant and a
// generic function's Result, each given an aligned struct at an
// instantiation.
func TestAlignRefused(t *testing.T) {
	for _, src := range []string{
		"package main\n\nstruct Shard @Align(64) { n int }\n\nenum Box<T> { Full(t T); Empty }\n\nfunc main() {\n\tvar b Box<Shard> = Full(Shard{n: 1})\n\tmatch b {\n\t\tFull(s) => print(s.n),\n\t\tEmpty => print(0),\n\t}\n}\n",
		"package main\n\nstruct Shard @Align(64) { n int }\n\nfunc wrap<T>(t T) Result<T, int> { return Ok(t) }\n\nfunc main() {\n\tmatch wrap(Shard{n: 1}) {\n\t\tOk(s) => print(s.n),\n\t\tErr(e) => print(e),\n\t}\n}\n",
	} {
		if msg := emitRefusal(t, src); !strings.Contains(msg, "an aligned struct") {
			t.Errorf("the instance was not refused: %q\n%s", msg, src)
		}
	}
}

// emitRefusal checks and emits the program src, which the checker accepts
// and the backend is to refuse, and returns the backend's error text,
// empty when it emitted the program.
func emitRefusal(t *testing.T, src string) string {
	t.Helper()
	f, file, err := parser.ParseFile("t.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	if _, err := Emit(Config{}, file, f, info, libraries(imp)...); err != nil {
		return err.Error()
	}

	return ""
}
