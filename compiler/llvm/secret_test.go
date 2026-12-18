// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/internal/backendtest"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/types"
)

// The program TestSecretsLeaveMemory runs: it makes a key from a number,
// holds it and works on it in one way after another, and counts the
// pieces of it left in its own memory, which its package memory reads
// whole, the heap, every thread's stack and every task's, and in the
// registers of the threads its tasks run on. A piece is eight bytes,
// what one general register holds, of the key's second half, since the
// first bytes of a freed block are written over by the allocator's list.
var secretFiles = map[string]string{
	"snello.mod": "module secrets\n\nsnello 0.1.0\n",
	"memory/memory.snello": `package memory

// Pieces returns how many pieces of the key made from seed the
// program's memory holds.
func Pieces(seed int) int

// Hold leaves pieces of the key in every vector register a call may
// change, and Registers counts those the calling thread's hold.
func Hold(seed int)
func Registers(seed int) int

// Begin starts a time of milliseconds, and Over reports whether it is.
func Begin(milliseconds int)
func Over() bool

// Preemptions returns how many times a task was taken off its thread.
func Preemptions() int
`,
	"memory/memory.c": `#define _GNU_SOURCE
#include "memory.snello.h"
#include <fcntl.h>
#include <stdatomic.h>
#include <stdio.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

enum { piece = 8, block_bytes = 1 << 16, vectors = 24 };

// What a piece is kept as while it is looked for, so that the search
// does not find its own.
static const uint64_t mask = 0x5c5c5c5c5c5c5c5c;

static unsigned char at(int64_t seed, int i) { return (unsigned char)((seed * 31 + i * 37 + 11) ^ (i << 3)); }

// unmasked returns word without the mask, through an empty piece of
// assembly, so that the comparison after it cannot be turned into one with
// the key itself, which the compiler would then keep in a register or on the
// stack, where the search would find it.
static uint64_t unmasked(uint64_t word) {
    word ^= mask;
    __asm__("" : "+r"(word));
    return word;
}

// masked is piece half, 0 or 1, of the key's second half, under the mask.
static uint64_t masked(int64_t seed, int half) {
    unsigned char bytes[piece];
    uint64_t word;
    for (int i = 0; i < piece; i++) {
        bytes[i] = at(seed, 16 + half * piece + i) ^ 0x5c;
    }

    memcpy(&word, bytes, piece);
    return word;
}

int64_t snm_memory_Pieces(int64_t seed) {
    static unsigned char block[block_bytes], zeros[block_bytes];
    const uint64_t first = masked(seed, 0), second = masked(seed, 1);
    FILE *maps = fopen("/proc/self/maps", "r");
    int memory = open("/proc/self/mem", O_RDONLY);
    char line[512];
    int64_t found = 0;
    while (fgets(line, sizeof line, maps)) {
        unsigned long low, high;
        char access[8];
        if (sscanf(line, "%lx-%lx %7s", &low, &high, access) != 3 || access[0] != 'r' || access[1] != 'w') {
            continue;
        }

        if (high - low > 1ul << 28) {
            high = low + (1ul << 24); // the allocator's reservation, whose first blocks are the program's
        }

        for (unsigned long a = low; a < high; a += block_bytes - piece) {
            unsigned long own = (unsigned long)block;
            if (own < a + 2 * block_bytes && own + 2 * block_bytes > a) {
                continue;
            }

            size_t want = high - a < block_bytes ? high - a : block_bytes;
            ssize_t got = pread(memory, block, want, (off_t)a);
            if (got < piece || memcmp(block, zeros, (size_t)got) == 0) {
                continue;
            }

            for (ssize_t i = 0; i + piece <= got; i++) {
                uint64_t word;
                memcpy(&word, block + i, piece);
                word = unmasked(word);
                found += word == first || word == second;
            }
        }
    }

    fclose(maps);
    close(memory);
    memset(block, 0, sizeof block);
    return found;
}

// load fills the vector registers a call may change from what it is
// given, and store writes them there.
void load(const uint64_t *from);
void store(uint64_t *to);
#if defined(__aarch64__)
__asm__(
    ".text\n.globl load\n.type load, %function\nload:\n"
    "ldp q0, q1, [x0, #0]\n"
    "ldp q2, q3, [x0, #32]\n"
    "ldp q4, q5, [x0, #64]\n"
    "ldp q6, q7, [x0, #96]\n"
    "ldp q16, q17, [x0, #128]\n"
    "ldp q18, q19, [x0, #160]\n"
    "ldp q20, q21, [x0, #192]\n"
    "ldp q22, q23, [x0, #224]\n"
    "ldp q24, q25, [x0, #256]\n"
    "ldp q26, q27, [x0, #288]\n"
    "ldp q28, q29, [x0, #320]\n"
    "ldp q30, q31, [x0, #352]\n"
    "ret\n"
    ".globl store\n.type store, %function\nstore:\n"
    "stp q0, q1, [x0, #0]\n"
    "stp q2, q3, [x0, #32]\n"
    "stp q4, q5, [x0, #64]\n"
    "stp q6, q7, [x0, #96]\n"
    "stp q16, q17, [x0, #128]\n"
    "stp q18, q19, [x0, #160]\n"
    "stp q20, q21, [x0, #192]\n"
    "stp q22, q23, [x0, #224]\n"
    "stp q24, q25, [x0, #256]\n"
    "stp q26, q27, [x0, #288]\n"
    "stp q28, q29, [x0, #320]\n"
    "stp q30, q31, [x0, #352]\n"
    "ret\n");
#else
__asm__(
    ".text\n.globl load\n.type load, @function\nload:\n"
    "movups 0(%rdi), %xmm0\n"
    "movups 16(%rdi), %xmm1\n"
    "movups 32(%rdi), %xmm2\n"
    "movups 48(%rdi), %xmm3\n"
    "movups 64(%rdi), %xmm4\n"
    "movups 80(%rdi), %xmm5\n"
    "movups 96(%rdi), %xmm6\n"
    "movups 112(%rdi), %xmm7\n"
    "movups 128(%rdi), %xmm8\n"
    "movups 144(%rdi), %xmm9\n"
    "movups 160(%rdi), %xmm10\n"
    "movups 176(%rdi), %xmm11\n"
    "movups 192(%rdi), %xmm12\n"
    "movups 208(%rdi), %xmm13\n"
    "movups 224(%rdi), %xmm14\n"
    "movups 240(%rdi), %xmm15\n"
    "ret\n"
    ".globl store\n.type store, @function\nstore:\n"
    "movups %xmm0, 0(%rdi)\n"
    "movups %xmm1, 16(%rdi)\n"
    "movups %xmm2, 32(%rdi)\n"
    "movups %xmm3, 48(%rdi)\n"
    "movups %xmm4, 64(%rdi)\n"
    "movups %xmm5, 80(%rdi)\n"
    "movups %xmm6, 96(%rdi)\n"
    "movups %xmm7, 112(%rdi)\n"
    "movups %xmm8, 128(%rdi)\n"
    "movups %xmm9, 144(%rdi)\n"
    "movups %xmm10, 160(%rdi)\n"
    "movups %xmm11, 176(%rdi)\n"
    "movups %xmm12, 192(%rdi)\n"
    "movups %xmm13, 208(%rdi)\n"
    "movups %xmm14, 224(%rdi)\n"
    "movups %xmm15, 240(%rdi)\n"
    "ret\n");
#endif

void snm_memory_Hold(int64_t seed) {
    uint64_t words[2 * vectors] __attribute__((aligned(16)));
    for (int i = 0; i < 2 * vectors; i++) {
        words[i] = masked(seed, i & 1) ^ mask;
    }

    load(words);
}

int64_t snm_memory_Registers(int64_t seed) {
    uint64_t words[2 * vectors] __attribute__((aligned(16))) = { 0 };
    store(words);
    int64_t found = 0;
    for (int i = 0; i < 2 * vectors; i++) {
        uint64_t word = unmasked(words[i]);
        found += word == masked(seed, 0) || word == masked(seed, 1);
    }

    return found;
}

static _Atomic int64_t until; // nanoseconds of the system's clock
static int64_t now(void) {
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return t.tv_sec * 1000000000ll + t.tv_nsec;
}

void snm_memory_Begin(int64_t milliseconds) { atomic_store(&until, now() + milliseconds * 1000000); }

bool snm_memory_Over(void) { return now() >= atomic_load(&until); }

int64_t sn_sched_preempted(void); // the runtime's, which it keeps for its own tests

int64_t snm_memory_Preemptions(void) { return sn_sched_preempted(); }
`,
	"main.snello": `package main

import (
	"crypto/secret"
	"encoding/binary"
	"fmt"
	"simd"
	"task"
	"time"

	"memory"
)

// at is byte i of the key made from seed.
func at(seed int, i int) byte {
	return byte((seed*31 + i*37 + 11) ^ (i << 3))
}

// fill writes the key made from seed into bytes.
func fill(seed int, bytes mut []byte) {
	for i := 0; i < len(bytes); i++ {
		bytes[i] = at(seed, i)
	}
}

// deep works on a copy of the key in each of n frames.
func deep(seed int, n int) int {
	var key = [32]byte{}
	fill(seed, mut key[:])
	if n > 0 {
		return deep(seed, n-1) + int(key[n%32])
	}

	return int(key[0]) + memory.Pieces(seed)
}

// step is called and not written into its caller, which keeps its values
// in the registers a call preserves.
func step(n u64) u64 {
	return if n > 1 { step(n/2) + n } else { 1 }
}

// turn computes for rounds with the key's halves in vector registers,
// and then with its words in those a call preserves.
func turn(seed int, rounds int) int {
	var key = [32]byte{}
	fill(seed, mut key[:])
	third := binary.LittleEndian.Uint64(ref key[16:]) ?? 0
	fourth := binary.LittleEndian.Uint64(ref key[24:]) ?? 0
	low := simd.Vector<u8, 16>.Load(ref key[:], 0) ?? return 0
	high := simd.Vector<u8, 16>.Load(ref key[:], 16) ?? return 0
	secret.Zeroize(mut key[:])
	var sum = low
	for i := 0; i < rounds; i++ {
		sum = sum.Add(high).Xor(low)
	}

	var total = u64(sum.ReduceMax())
	for i := 0; i < rounds/8; i++ {
		total = (total ^ third) + step(u64(i&3)+1) + fourth
	}

	return int(total >> 60)
}

// grown is the key in a slice that grew while it was filled.
func grown(seed int) int {
	var key = []byte{}
	for i := 0; i < 32; i++ {
		key.Push(at(seed, i))
	}

	for i := 0; i < 200; i++ {
		key.Push(0)
	}

	total := int(key[5])
	secret.Zeroize(mut key)
	return total
}

// carried and carriedFar are tasks given the key by value, in arguments
// the task's record has room for and in more than it has.
func carried(key [32]byte, out chan<- int) {
	out <- int(key[9])
}

func carriedFar(key [32]byte, rest [128]int, out chan<- int) {
	out <- int(key[9]) + rest[3]
}

// copied computes with the key's words in registers while the C library
// copies a large block, where a task is not taken off its thread however
// often it is asked.
func copied(seed int) int {
	var key = [32]byte{}
	fill(seed, mut key[:])
	third := binary.LittleEndian.Uint64(ref key[16:]) ?? 0
	fourth := binary.LittleEndian.Uint64(ref key[24:]) ?? 0
	var from = make([]byte, 1 << 20)
	var to = make([]byte, 1 << 20)
	var total = u64(1)
	for !memory.Over() {
		for i := 0; i < 64; i++ {
			from[i] = byte(total)
			total += u64(to.Copy(ref from))
			total = (total ^ third)*3 + fourth
		}
	}

	return int(total >> 63)
}

// waits has eight tasks leave the key in their registers and wait, in Do
// or not, and returns how many pieces of it tasks that never had it find
// in theirs, while those wait and once they have ended.
func waits(seed int, in bool) int {
	results := make(chan int, 64)
	ended := make(chan int, 8)
	var found = 0
	for round := 0; round < 10; round++ {
		for i := 0; i < 8; i++ {
			spawn func(out chan<- int) {
				if in {
					secret.Do(func() {
						memory.Hold(seed)
						time.Sleep(2 * time.Millisecond)
						memory.Hold(seed)
					})
				} else {
					memory.Hold(seed)
					time.Sleep(2 * time.Millisecond)
					memory.Hold(seed)
				}

				out <- 0
			}(ended.Clone())
		}

		for half := 0; half < 2; half++ {
			for i := 0; i < 64; i++ {
				spawn func(out chan<- int) { out <- memory.Registers(seed) }(results.Clone())
			}

			for i := 0; i < 64; i++ {
				found += <-results ?? 0
			}

			if half == 0 {
				for i := 0; i < 8; i++ {
					_ = <-ended
				}
			}
		}
	}

	return found
}

// boxed moves the key in its Box, into a slice, and reads it there.
func boxed(seed int) int {
	var key = secret.New<u8, 32>()
	fill(seed, mut key.ExposeMut()[:])
	held := Some(key)
	moved := []secret.Box<u8, 32>?{held}
	return match ref moved[0] {
		Some(k) => int(k.Expose()[7]),
		None => 0,
	}
}

// wiped works on a copy of the key and wipes it.
func wiped(seed int) int {
	var key = [32]byte{}
	fill(seed, mut key[:])
	total := int(key[seed%32]) + memory.Pieces(seed)
	secret.Zeroize(mut key[:])
	return total
}

// gone waits until no piece of the key is left, for a while: a task's
// stack is erased once it has ended, which another may see it do first.
func gone(seed int) {
	for i := 0; i < 100 && memory.Pieces(seed) > 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
}

// tell prints how many pieces of the key are left after the way called
// name, whose result used is, so that the work is done.
func tell(seed int, name ref string, used int) {
	fmt.Println(name, memory.Pieces(seed), if used == -1 { "!" } else { "" })
}

func main() {
	tell(1, "grown", grown(1))
	tell(2, "deep", deep(2, 100))
	tell(3, "Box", boxed(3))
	tell(4, "Zeroize", wiped(4))
	tell(5, "Do", secret.Do(func() int { return deep(5, 100) }))

	handle := spawn func() int {
		return secret.Do(func() int { return deep(6, 60) })
	}()
	tell(6, "Do in a task", handle.Join() ?? 0)

	results := make(chan int, 1)
	secret.Do(func() {
		spawn func(out chan<- int) { out <- deep(7, 60) }(results.Clone())
	})
	used := <-results ?? 0
	gone(7)
	tell(7, "a task spawned in Do", used)

	secret.Do(func() {
		var key = [32]byte{}
		fill(10, mut key[:])
		spawn carried(key, results.Clone())
		_ = <-results
		fill(11, mut key[:])
		spawn carriedFar(key, [128]int{}, results.Clone())
		_ = <-results
	})
	gone(10)
	gone(11)
	tell(10, "arguments", 0)
	tell(11, "many arguments", 0)

	failed := spawn func(missing int?) int {
		return secret.Do(func() int { return deep(8, 60) + missing.Expect("no key") })
	}(None)
	ended := failed.Join().IsErr()
	gone(8)
	tell(8, "a panic in Do", if ended { 0 } else { -1 })

	memory.Begin(400)
	var group = task.NewGroup()
	for i := 0; i < 32; i++ { // more than the machine's cores, so that each is taken off its thread again and again
		group.Add(spawn func() {
			_ = secret.Do(func() int {
				var total = 0
				for !memory.Over() {
					total += turn(9, 1000000)
				}

				return total
			})
		}())
	}

	_ = group.Wait()
	tell(9, "Do, preempted", 0)
	fmt.Println("preemptions", memory.Preemptions())

	memory.Begin(400)
	var copies = task.NewGroup()
	for i := 0; i < 24; i++ {
		copies.Add(spawn func() { _ = secret.Do(func() int { return copied(12) }) }())
	}

	_ = copies.Wait()
	tell(12, "Do, in the C library", 0)

	fmt.Println("registers, no Do", waits(13, false))
	fmt.Println("registers", waits(14, true))
}
`,
}

// A key held in a Box, wiped by Zeroize or worked on in Do is nowhere in
// the program's memory once the program is done with it: not in the
// heap, not on a stack, the scheduler's and the signals' among them, not
// where the runtime kept a task's registers, and not in those of a
// thread its task left. One in a slice that grew, and one worked on with
// no Do, are left there, which shows that the search finds them.
func TestSecretsLeaveMemory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a program reads its own memory through a file on Linux alone")
	}

	dir := t.TempDir()
	writeFiles(t, dir, secretFiles)
	for _, debug := range []bool{false, true} {
		out, stderr, code, err := backendtest.Run(buildDir(t, dir, debug), dir, 0)
		if err != nil || code != 0 {
			t.Fatalf("debug %t: exit %d, %v\n%s%s", debug, code, err, out, stderr)
		}

		left := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			fields := strings.Fields(line)
			left[strings.Join(fields[:len(fields)-1], " ")] = fields[len(fields)-1]
		}

		if len(left) != 15 {
			t.Fatalf("debug %t: the program told of %d ways: %s", debug, len(left), out)
		}

		for way, pieces := range left {
			control := way == "deep" || way == "grown" || way == "registers, no Do" || way == "preemptions"
			if debug && way == "grown" {
				continue // a debug build writes over a block as it is freed
			}

			if control != (pieces != "0") {
				t.Errorf("debug %t: %s left %s pieces", debug, way, pieces)
			}
		}
	}
}

// wipeProgram wipes an array on the stack, whose zeros nothing reads.
const wipeProgram = `package main
import (
	"crypto/secret"
	"fmt"
	"os"
)
func plain(from ref []u64) u64 {
	var key = [4]u64{from[0], from[1], from[2], from[3]}
	total := key[from[0]&3] + 1
	for i := 0; i < 4; i++ {
		key[i] = 0
	}
	return total
}
func wiped(from ref []u64) u64 {
	var key = [4]u64{from[0], from[1], from[2], from[3]}
	total := key[from[0]&3] + 1
	secret.Zeroize(mut key[:])
	return total
}
func main() {
	n := u64(len(os.Args))
	from := []u64{n, n + 2, n + 3, n + 4}
	fmt.Println(plain(ref from), wiped(ref from))
}
`

// Zeros on their way to the array: arm64's zero register stored, alone or
// in a pair, a zero stored by x86-64, or a vector register cleared, which
// neither function has another use for. A store may go through any register,
// since clang 15 keeps Zeroize's loop, which writes through the slice's
// pointer.
var zeroStored = regexp.MustCompile(`(?m)^\s+(?:st(?:r|p|ur)\s+xzr, .*\[|movi.*#0|movq\s+\$0, .*\(%|xorps|pxor).*$`)

// The zeros Zeroize writes are written on every target, where those of a
// plain loop, which nothing reads, are left out.
func TestZeroizeIsWritten(t *testing.T) {
	for _, target := range everyTarget {
		module := emitFor(t, wipeProgram, target)
		if body := assembly(t, module, target, "wiped"); !zeroStored.MatchString(body) {
			t.Errorf("%s: no zeros are written:\n%s", target, body)
		}

		if body := assembly(t, module, target, "plain"); zeroStored.MatchString(body) {
			t.Errorf("%s: a plain loop's zeros are written, so the check shows nothing:\n%s", target, body)
		}
	}
}

// What a Box does not do does not compile: it is not cloned, compared or
// encoded, and it holds the predeclared integers alone, which are all
// Zeroize wipes.
func TestSecretRefusals(t *testing.T) {
	for _, c := range []struct{ body, says string }{
		{"_ = key.Clone()", "Clone"},
		{"_ = key == other", "=="},
		{"_ = json.Marshal(ref key)", "field integers of secret.Box<u8, 4> is not exported"},
		{"_ = secret.New<bool, 4>()", "crypto/secret holds the predeclared integer types"},
		{"var flags = [2]bool{}\n\tsecret.Zeroize(mut flags[:])", "crypto/secret wipes the predeclared integer types"},
	} {
		src := "package main\nimport (\n\t\"crypto/secret\"\n\t\"encoding/json\"\n)\nfunc main() {\n\tkey, other := secret.New<u8, 4>(), secret.New<u8, 4>()\n\t_ = json.Marshal(key.Expose()[0])\n\t_ = other.Expose()[0]\n\t" + c.body + "\n}\n"
		f, file, err := parser.ParseFile("t.snello", []byte(src))
		if err != nil {
			t.Fatal(err)
		}

		info := &types.Info{}
		if _, err := (&types.Config{Importer: importer.NewImporter(info)}).Check("", file, f, info); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: want a refusal saying %q, got %v", c.body, c.says, err)
		}
	}
}
