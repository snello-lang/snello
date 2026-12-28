// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
)

// instructionsProgram holds an AES in every way a function may, and in
// the ways that prove nothing. The names of the functions compiled for
// the instructions begin with with, the others' with without.
const instructionsProgram = `package main

import (
	"fmt"
	"os"
	"simd"
)

struct cipher { aes simd.AES; keys [11]simd.Vector<u8, 16> }

struct session { sealing cipher; count int }

struct perhaps { aes simd.AES? }

struct wrapped<T: Copy> { held T }

struct lent { aes ref simd.AES }

struct chain { next ref chain; aes simd.AES }

struct left { other ref right }

struct right { other ref left; aes simd.AES }

struct bare { depth int; next ref bare }

func (c ref cipher) withReceiver(data mut []u8) {
	for at := 0; at+16 <= len(data); at += 16 {
		var state = (simd.Vector<u8, 16>.Load(data, at) ?? return).Xor(c.keys[0])
		for round := 1; round < 10; round++ {
			state = c.aes.EncryptRound(state, c.keys[round])
		}

		_ = c.aes.EncryptLastRound(state, c.keys[10]).Store(mut data, at)
	}
}

func withParameter(aes simd.AES, s simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	return aes.InverseMixColumns(aes.DecryptLastRound(s, s))
}

func withBorrow(aes ref simd.AES, s simd.Vector<u8, 16>) simd.Vector<u8, 16> { return aes.DecryptRound(s, s) }

func withNested(s ref session, state simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	return s.sealing.aes.EncryptRound(state, s.sealing.keys[s.count])
}

func withInstance<T: Copy>(held T, state simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	_ = held
	return state
}

func withInstanceField<T: Copy>(w ref wrapped<T>, state simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	_ = w.held
	return state
}

func withLent(l lent, s simd.Vector<u8, 16>) simd.Vector<u8, 16> { return l.aes.EncryptRound(s, s) }

func withChain(c ref chain, s simd.Vector<u8, 16>) simd.Vector<u8, 16> { return c.next.aes.EncryptRound(s, s) }

func withMutual(l ref left, s simd.Vector<u8, 16>) simd.Vector<u8, 16> { return l.other.aes.EncryptRound(s, s) }

func withoutChain(b ref bare) int { return b.next.depth }

func withFailure(aes simd.AES, s simd.Vector<u8, 16>) Result<int, string> {
	if s[0] == 0 {
		return Err(fmt.Sprintf("%d", aes.EncryptRound(s, s)[0]))
	}

	return Ok(1)
}

func withoutHolding(s simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	aes := simd.AES.Detect() ?? return s
	return aes.EncryptRound(s, s)
}

func withoutOption(p ref perhaps, s simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	aes := p.aes ?? return s
	return aes.EncryptRound(s, s)
}

func withoutSlice(several ref []simd.AES, s simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	return several[len(several)-1].EncryptRound(s, s)
}

func main() {
	var data = make([]u8, 64)
	data[0] = u8(len(os.Args))
	aes := simd.AES.Detect() ?? return
	c := cipher{aes: aes, keys: make([11]simd.Vector<u8, 16>, simd.Vector<u8, 16>.Splat(data[0]))}
	c.withReceiver(mut data)
	s := simd.Vector<u8, 16>.Load(data, 0) ?? return
	captured := func(state simd.Vector<u8, 16>) simd.Vector<u8, 16> { return aes.EncryptRound(state, state) }
	fmt.Println(withParameter(aes, s)[0], withBorrow(ref aes, s)[1], withInstance(aes, s)[2], withInstance(1, s)[2], captured(s)[3], withFailure(aes, s).IsOk())
	fmt.Println(withoutHolding(s)[0], withoutOption(ref perhaps{aes: Some(aes)}, s)[1], withoutSlice(ref []simd.AES{aes}, s)[2])
	fmt.Println(withNested(ref session{sealing: c, count: 2}, s)[4])
	fmt.Println(withInstanceField(ref wrapped<simd.AES>{held: aes}, s)[5], withInstanceField(ref wrapped<int>{held: 1}, s)[5], withLent(lent{aes: ref aes}, s)[6])

	chains := []chain{} // no value of these can be made, since each borrows one made before it
	for i := 0; i < len(chains); i++ {
		fmt.Println(withChain(ref chains[i], s)[7])
	}

	lefts := []left{}
	for i := 0; i < len(lefts); i++ {
		fmt.Println(withMutual(ref lefts[i], s)[7])
	}

	bares := []bare{}
	for i := 0; i < len(bares); i++ {
		fmt.Println(withoutChain(ref bares[i]))
	}
}
`

// The six targets a program is built for.
var instructionTargets = []platform.Target{
	{OS: platform.Darwin, Arch: platform.ARM64}, {OS: platform.Darwin, Arch: platform.AMD64},
	{OS: platform.Linux, Arch: platform.ARM64}, {OS: platform.Linux, Arch: platform.AMD64},
	{OS: platform.Windows, Arch: platform.ARM64}, {OS: platform.Windows, Arch: platform.AMD64},
}

// The definition of a function in a module, its name and its group; the
// label a function begins with in assembly; an instruction of AES; and a
// call of a method of an AES, which one left in place of the instruction
// would be.
var (
	definedIn      = regexp.MustCompile(`(?m)^define .*?@"?([\w$.]+)"?\(.*\).*? (#\d+) .*\{$`)
	functionLabel  = regexp.MustCompile(`^"?_?(sn_[\w$.]+|main)"?:`)
	aesInstruction = regexp.MustCompile(`^\s+(aes[ed]|aesi?mc|aes(enc|dec)(last)?|aesimc)(\.16b)?\s`)
	aesMethodCall  = regexp.MustCompile(`call .*@"?sn_simd_AES_(Encrypt|Decrypt|Inverse)`)
)

// A function is compiled for the instructions of a proof it holds, in a
// parameter, its receiver, a borrow, a struct within a struct or one that
// borrows it, a struct that borrows its own type among them, an
// instance's type or a field of it, or a capture, and so is the cold part
// of one; one that holds an option or a slice of proofs, or asks for
// itself, is compiled for the target alone. In the first, no round is a
// call; in the second, each is.
func TestInstructionGroups(t *testing.T) {
	for _, target := range instructionTargets {
		for _, debug := range []bool{false, true} {
			module, err := emitSimd(t, instructionsProgram, target, debug)
			if err != nil {
				t.Fatalf("%s: %v", target, err)
			}

			seen := map[bool]int{}
			for _, d := range definedIn.FindAllStringSubmatchIndex(string(module), -1) {
				name, group := string(module[d[2]:d[3]]), string(module[d[4]:d[5]])
				var want bool
				switch {
				case strings.Contains(name, "withInstance"):
					want = strings.Contains(name, "AES")
				case strings.Contains(name, "without"):
				case strings.HasPrefix(name, lower.ColdMovedPrefix), strings.HasPrefix(name, lower.ColdPrefix): // the calls of a cold part, which run no round
					continue
				case strings.Contains(name, "with"), strings.Contains(name, "main$func1"):
					want = true
				default:
					continue
				}

				seen[want]++
				if got := group != funcAttrs[1:]; got != want {
					t.Errorf("%s, debug %v: %s is compiled for the instructions: %v, want %v", target, debug, name, got, want)
				}

				body, _, _ := strings.Cut(string(module[d[1]:]), "\n}\n")
				if called := aesMethodCall.MatchString(body); called && want {
					t.Errorf("%s, debug %v: %s calls a round, which is not written in place", target, debug, name)
				}
			}

			if seen[true] < 12 || seen[false] < 6 {
				t.Errorf("%s, debug %v: the program's functions are not all found: %v", target, debug, seen)
			}
		}
	}
}

// Every instruction of AES lies in a function compiled for it, once the
// module is optimized and functions are written into their callers, so
// that a program reaches none before the processor was asked. On macOS
// on arm64 every function is compiled for them, since every processor of
// that target has them. The loop of a cipher has its rounds in place,
// with no call.
func TestInstructionsStayApart(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	for _, target := range instructionTargets {
		for _, debug := range []bool{false, true} {
			t.Run(target.String()+map[bool]string{true: "/debug"}[debug], func(t *testing.T) {
				t.Parallel()
				module, err := emitSimd(t, instructionsProgram, target, debug)
				if err != nil {
					t.Fatal(err)
				}

				compiled := map[string]bool{}
				for _, d := range definedIn.FindAllStringSubmatch(string(module), -1) {
					compiled[d[1]] = d[2] != funcAttrs[1:]
				}

				within, rounds := "", map[string]int{}
				for _, line := range strings.Split(instructionsAssembly(t, module, target, debug), "\n") {
					if l := functionLabel.FindStringSubmatch(line); l != nil {
						within = l[1]
					}

					if !aesInstruction.MatchString(line) {
						continue
					}

					rounds[within]++
					if !compiled[within] && (target.OS != platform.Darwin || target.Arch != platform.ARM64) {
						t.Errorf("%s runs %s and is not compiled for it", within, strings.TrimSpace(line))
					}
				}

				everywhere := target == platform.Target{OS: platform.Darwin, Arch: platform.ARM64} // and so the loop is written into main
				found := everywhere && rounds["main"] >= 2
				for name, n := range rounds {
					found = found || strings.Contains(name, "withReceiver") && n >= 2
				}

				if !found {
					t.Errorf("the loop of a cipher has no rounds in place: %v", rounds)
				}
			})
		}
	}
}

// A program makes no proof of its own: each way of making a value of a
// type without being given one is refused, for each proof.
func TestProofsAreNotForged(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"a declaration", "var a simd.AES\n\t_ = a", "has no zero value"},
		{"an empty literal", "a := simd.AES{}\n\t_ = a", "missing field asked"},
		{"a literal", "a := simd.AES{asked: [0]func(){}}\n\t_ = a", "asked of simd.AES is not exported"},
		{"make", "a := make([]simd.AES, 1)\n\t_ = a", "make cannot fill a []simd.AES"},
		{"an array", "a := [1]simd.AES{}\n\t_ = a", "too few elements"},
		{"a missing key", "m := make(map[int]simd.AES)\n\ta := m[1]\n\t_ = a", "cannot read m[1]"},
		{"a conversion", "a := simd.AES(mine{asked: [0]func(){}})\n\t_ = a", "cannot convert mine to simd.AES"},
		{"reflection", "a := build<simd.AES>(other)\n\t_ = a", "is not exported"},
	} {
		for _, p := range proofs {
			if p.path != types.SimdPath {
				continue // a program cannot name it
			}

			forge(t, strings.ReplaceAll(c.name+" of simd.AES", "simd.AES", "simd."+p.name), strings.ReplaceAll(c.body, "simd.AES", "simd."+p.name), strings.ReplaceAll(c.want, "simd.AES", "simd."+p.name))
		}
	}
}

// forge checks a program whose main is body, which makes a proof without
// being given one in the way name says, and wants it refused with want.
func forge(t *testing.T, name, body, want string) {
	t.Helper()
	src := "package main\n\nimport \"simd\"\n\nstruct mine impl Copy { asked [0]func() }\n\n" +
		"func other() {}\n\nfunc build<T>(f func()) T {\n\t_ = f\n\treturn match T {\n\t\tstruct => T{ for f := range fields(T) { [f]: f.default ?? panicked<f.type>() } },\n\t\t_ => refuse(\"no struct\"),\n\t}\n}\n\n" +
		"func panicked<T>() T { return panicked<T>() }\n\nfunc main() {\n\t" + body + "\n}\n"
	f, file, err := parser.ParseFile("forged.snello", []byte(src))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	info := &types.Info{}
	if _, err := (&types.Config{Importer: importer.NewImporter(info)}).Check("", file, f, info); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: got %v, want an error with %q", name, err, want)
	}
}

// features writes a set's features in the proofs' order, and none for
// no set.
func TestInstructionFeatures(t *testing.T) {
	for _, c := range []struct {
		set  instructionSet
		arch string
		want string
	}{
		{0, platform.ARM64, ""},
		{aesInstructions, platform.ARM64, "+aes"},
		{aesInstructions, platform.AMD64, "+aes"},
		{aesInstructions | carrylessInstructions, platform.ARM64, "+aes"},
		{aesInstructions | carrylessInstructions, platform.AMD64, "+aes,+pclmul"},
		{sha256Instructions | sha512Instructions | sha3Instructions, platform.ARM64, "+sha2,+sha3"},
		{sha256Instructions | sha512Instructions, platform.AMD64, "+sha"},
		{sha512Instructions | sha3Instructions, platform.AMD64, ""},
		{ieeeInstructions | castagnoliInstructions, platform.ARM64, "+crc"},
		{ieeeInstructions, platform.AMD64, ""},
		{castagnoliInstructions, platform.AMD64, "+sse4.2,+crc32"},
	} {
		if got := c.set.features(c.arch); got != c.want {
			t.Errorf("features(%d, %s) = %q, want %q", c.set, c.arch, got, c.want)
		}
	}
}

// instructionsAssembly compiles the module for target, as a release
// build optimizes it or as a debug build does, and returns its assembly.
func instructionsAssembly(t *testing.T, module []byte, target platform.Target, debug bool) string {
	t.Helper()
	filled, err := Targeted(module)
	if err != nil {
		t.Fatal(err)
	}

	ir := filepath.Join(t.TempDir(), "instructions.ll")
	if err := os.WriteFile(ir, filled, 0o644); err != nil {
		t.Fatal(err)
	}

	level := "-O2"
	if debug {
		level = "-O0"
	}

	out, err := exec.Command(Compiler(), "--target="+target.Triple(), "-Wno-override-module", level, "-S", "-x", "ir", ir, "-o", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("clang refuses the module: %v\n%s", err, out)
	}

	return string(out)
}

// emitFor emits src, a program of one file, for target, its files and
// the standard library's chosen for that platform, as a build for it
// chooses them.
func emitFor(t *testing.T, src string, target platform.Target) []byte {
	t.Helper()
	f, file, err := parser.ParseFile("probe.snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	imp.Target = target
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	module, err := Emit(Config{OS: target.OS, Arch: target.Arch}, file, f, info, libraries(imp)...)
	if err != nil {
		t.Fatal(err)
	}

	return module
}
