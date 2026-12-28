// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"io/fs"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/std"
)

// operationsProgram runs each operation of each proof but AES's, which
// instructionsProgram runs, in a function named for it.
const operationsProgram = `package main

import (
	"fmt"
	"os"
	"simd"
)

func productLow(by simd.CarrylessMultiply, a simd.Vector<u64, 2>) simd.Vector<u64, 2> { return by.Low(a, a.RotateLeft(3)) }

func productHigh(by simd.CarrylessMultiply, a simd.Vector<u64, 2>) simd.Vector<u64, 2> { return by.High(a, a.RotateLeft(3)) }

func productLowHigh(by simd.CarrylessMultiply, a simd.Vector<u64, 2>) simd.Vector<u64, 2> { return by.LowHigh(a, a.RotateLeft(3)) }

func rounds256(sha simd.SHA256, state simd.SHA256State, words simd.Vector<u32, 4>) simd.SHA256State { return sha.FourRounds(state, words) }

func schedule256(sha simd.SHA256, w simd.Vector<u32, 4>) simd.Vector<u32, 4> { return sha.Schedule(w, w.RotateLeft(1), w.RotateLeft(2), w.RotateLeft(3)) }

func rounds512(sha simd.SHA512, state simd.SHA512State, words simd.Vector<u64, 2>) simd.SHA512State { return sha.TwoRounds(state, words) }

func schedule512(sha simd.SHA512, w simd.Vector<u64, 2>) simd.Vector<u64, 2> { return sha.Schedule(w, w.RotateLeft(1), w.RotateLeft(2), w.RotateLeft(3), w.RotateLeft(4)) }

func threeWay(sha simd.SHA3, a, b, c simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	_ = sha
	return a.Xor(b).Xor(c)
}

func rotatedByOne(sha simd.SHA3, a, b simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	_ = sha
	return a.Xor(b.RotateLeft(1))
}

func thenRotated(sha simd.SHA3, a, b simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	_ = sha
	return a.Xor(b).RotateLeft(44)
}

func bitClear(sha simd.SHA3, a, b, c simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	_ = sha
	return a.Xor(b.AndNot(c))
}

func sum(words [8]u32) u32 {
	var total u32 = 0
	for i, w := range words {
		total ^= w * u32(i+1)
	}

	return total
}

func main() {
	var data = []u64{}
	for i := 0; i < 8; i++ {
		data.Push(u64(len(os.Args[0])) * u64(i*i+3))
	}

	a := simd.Vector<u64, 2>.Load(ref data, 0) ?? return
	b := simd.Vector<u64, 2>.Load(ref data, 2) ?? return
	c := simd.Vector<u64, 2>.Load(ref data, 4) ?? return
	w := a.As<u32, 4>()
	if by := simd.CarrylessMultiply.Detect() {
		fmt.Println(productLow(by, a).ReduceSum(), productHigh(by, a).ReduceSum(), productLowHigh(by, a).ReduceSum())
	}

	if sha := simd.SHA256.Detect() {
		fmt.Println(sum(rounds256(sha, simd.SHA256State.FromArray([8]u32{1, 2, 3, 4, 5, 6, 7, 8}), w).ToArray()), schedule256(sha, w).ReduceSum())
	}

	if sha := simd.SHA512.Detect() {
		words := rounds512(sha, simd.SHA512State.FromArray([8]u64{1, 2, 3, 4, 5, 6, 7, 8}), a).ToArray()
		fmt.Println(words[0]^words[1]*3^words[4]*5^words[5], schedule512(sha, a).ReduceSum())
	}

	if sha := simd.SHA3.Detect() {
		fmt.Println(threeWay(sha, a, b, c).ReduceSum(), rotatedByOne(sha, a, b).ReduceSum(), thenRotated(sha, b, c).ReduceSum(), bitClear(sha, c, a, b).ReduceSum())
	}
}
`

// operationInstructions are the instructions each function of
// operationsProgram is, on each processor, as assembly writes them: none
// where the processor lacks them, and names with a bar between where a
// debug build and a release build choose different ones.
var operationInstructions = []struct {
	function string
	arm64    []string
	amd64    []string
}{
	{"productLow", []string{"pmull"}, []string{"pclmul"}},
	{"productHigh", []string{"pmull2"}, []string{"pclmul"}},
	{"productLowHigh", []string{"pmull|pmull2"}, []string{"pclmul"}},
	{"rounds256", []string{"sha256h", "sha256h2"}, []string{"sha256rnds2"}},
	{"schedule256", []string{"sha256su0", "sha256su1"}, []string{"sha256msg1", "sha256msg2"}},
	{"rounds512", []string{"sha512h", "sha512h2"}, nil},
	{"schedule512", []string{"sha512su0", "sha512su1"}, nil},
	{"threeWay", []string{"eor3"}, nil},
	{"rotatedByOne", []string{"rax1"}, nil},
	{"thenRotated", []string{"xar"}, nil},
	{"bitClear", []string{"bcax"}, nil},
}

// crcProgram computes both checksums, which reaches every loop of
// hash/crc32 the target has.
const crcProgram = "package main\nimport (\n\t\"fmt\"\n\t\"hash/crc32\"\n)\nfunc main() {\n\tdata := make([]byte, 5000)\n\tfmt.Println(crc32.ChecksumIEEE(ref data), crc32.Checksum(ref data, crc32.Castagnoli))\n}\n"

// crcInstructions are the instructions hash/crc32 runs on each processor:
// the CRC's of each width, both polynomials' on arm64 and Castagnoli's on
// x86-64, whose IEEE checksum is folded by carry-less multiplication.
var crcInstructions = map[string][]string{
	platform.ARM64: {"crc32x", "crc32w", "crc32h", "crc32b", "crc32cx", "crc32cw", "crc32ch", "crc32cb"},
	platform.AMD64: {"crc32q", "crc32l", "crc32w", "crc32b", "pclmul"},
}

// The instruction a line of assembly holds, of those a proof stands for;
// and the declaration, in a package with proofs, of a function that stands
// for one.
var (
	provenInstruction = regexp.MustCompile(`^\s+(pclmul|(?:pmull2?|sha256h2?|sha256su[01]|sha256rnds2|sha256msg[12]|sha512h2?|sha512su[01]|eor3|rax1|xar|bcax|crc32c?[xwhbql])\b)`)
	standsForOne      = regexp.MustCompile(`(?m)^func ((?:aes|carryless|sha256|sha512|ieee|castagnoli)\w+)\(.*[^{]$`)
)

// Each function a package declares without a body for an instruction
// is one the backend writes, and each the backend writes is one the
// lowering leaves to it.
func TestOperationsDeclared(t *testing.T) {
	declared := map[string]bool{}
	for _, path := range []string{types.SimdPath, crcPath} {
		files, err := fs.Glob(std.Sources, path+"/*.snello")
		if err != nil {
			t.Fatal(err)
		}

		for _, name := range files {
			src, err := fs.ReadFile(std.Sources, name)
			if err != nil {
				t.Fatal(err)
			}

			for _, m := range standsForOne.FindAllStringSubmatch(string(src), -1) {
				declared[path+"."+m[1]] = true
			}
		}
	}

	for key := range declared {
		if operations[key] == nil {
			t.Errorf("%s is declared without a body and the backend does not write it", key)
		}
	}

	for key := range operations {
		if !declared[key] {
			t.Errorf("the backend writes %s, which no package declares", key)
		}

		if !lower.InstructionOp(key) {
			t.Errorf("the lowering does not leave %s to the backend", key)
		}
	}
}

// Each operation is the processor's own instructions, in the function
// that holds its proof and in no function compiled for the target alone,
// in a release and in a debug build. On macOS on arm64 every function is
// compiled for them, so there a function may be written into its caller.
func TestOperationsInPlace(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	for _, target := range instructionTargets {
		for _, debug := range []bool{false, true} {
			t.Run(target.String()+map[bool]string{true: "/debug"}[debug], func(t *testing.T) {
				t.Parallel()
				module, err := emitSimd(t, operationsProgram, target, debug)
				if err != nil {
					t.Fatal(err)
				}

				everywhere := target == platform.Target{OS: platform.Darwin, Arch: platform.ARM64}
				found := instructionsRun(t, module, target, debug)
				for _, c := range operationInstructions {
					want := c.amd64
					if target.Arch == platform.ARM64 {
						want = c.arm64
					}

					if debug && len(c.amd64) == 0 && !strings.HasSuffix(c.function, "512") {
						continue // SHA-3's instructions are chosen as a release build optimizes
					}

					for _, instruction := range want {
						if debug && instruction == "pmull2" {
							// A debug build may move the upper halves down
							// and multiply them as the lower ones: which of
							// the two is the compiler's choice there.
							instruction = "pmull2|pmull"
						}

						runs := func(name string) bool {
							return found["sn__"+c.function+" "+name] || everywhere && found[name]
						}

						if !slices.ContainsFunc(strings.Split(instruction, "|"), runs) {
							t.Errorf("%s does not run %s", c.function, instruction)
						}
					}
				}
			})
		}
	}
}

// instructionsRun returns the instructions of proofs the module runs, each
// alone and after the name of the function that runs it, and reports one
// in a function that is compiled for the target alone and may lack it. On
// x86-64 none lacks SSE4.2's CRC instruction, which the level programs are
// built for has.
func instructionsRun(t *testing.T, module []byte, target platform.Target, debug bool) map[string]bool {
	t.Helper()
	compiled := map[string]bool{}
	for _, d := range definedIn.FindAllStringSubmatch(string(module), -1) {
		compiled[d[1]] = d[2] != funcAttrs[1:]
	}

	everywhere := target == platform.Target{OS: platform.Darwin, Arch: platform.ARM64}
	within, found := "", map[string]bool{}
	for _, line := range strings.Split(instructionsAssembly(t, module, target, debug), "\n") {
		if l := functionLabel.FindStringSubmatch(line); l != nil {
			within = l[1]
		}

		instruction := provenInstruction.FindStringSubmatch(line)
		if instruction == nil {
			continue
		}

		found[within+" "+instruction[1]], found[instruction[1]] = true, true
		had := everywhere || target.Arch == platform.AMD64 && strings.HasPrefix(instruction[1], "crc32")
		if !compiled[within] && !had {
			t.Errorf("%s: %s runs %s and is not compiled for it", target, within, strings.TrimSpace(line))
		}
	}

	return found
}

// hash/crc32 runs the processor's instructions of every width, in
// functions compiled for them alone, on every target.
func TestCRCInPlace(t *testing.T) {
	if _, err := exec.LookPath(Compiler()); err != nil {
		t.Skip("no clang")
	}

	for _, target := range instructionTargets {
		found := instructionsRun(t, emitFor(t, crcProgram, target), target, false)
		for _, instruction := range crcInstructions[target.Arch] {
			if !found[instruction] {
				t.Errorf("%s: hash/crc32 does not run %s", target, instruction)
			}
		}
	}
}
