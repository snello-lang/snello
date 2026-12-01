// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/types"
)

// crcProgram computes both checksums, which reaches every loop of
// hash/crc32 the target has.
const crcProgram = "package main\nimport (\n\t\"fmt\"\n\t\"hash/crc32\"\n)\nfunc main() {\n\tdata := make([]byte, 5000)\n\tfmt.Println(crc32.ChecksumIEEE(ref data), crc32.Checksum(ref data, crc32.Castagnoli))\n}\n"

// emitFor emits src, a program of one file, for target, its files and
// the standard library's chosen for that platform, as a build for it
// chooses them.
func emitFor(t *testing.T, src string, target platform.Target) []byte {
	t.Helper()
	f, file, err := parser.ParseFile("crc.snello", []byte(src))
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

// The loops of hash/crc32 are written for each processor with the
// instructions it has, each in a group of its own that names the
// instructions' feature: arm64's CRC instructions for one chain and
// three of both polynomials; SSE4.2's for Castagnoli's on x86-64, its
// crc32 instruction among the features, and carry-less multiplication
// for the IEEE polynomial's folding. Filled with the target's
// attributes, every group keeps them and adds its feature, and clang
// compiles the module for the target, which it refuses where an
// instruction's feature is missing.
func TestCRCLoops(t *testing.T) {
	for _, c := range []struct {
		target platform.Target
		loops  map[string]string // each loop's group
	}{
		{platform.Target{OS: platform.Darwin, Arch: platform.ARM64}, map[string]string{"ieeeThree": crcGroup, "castagnoliThree": crcGroup, "ieeeInstructions": crcGroup, "castagnoliInstructions": crcGroup}},
		{platform.Target{OS: platform.Windows, Arch: platform.ARM64}, map[string]string{"ieeeThree": crcGroup, "castagnoliInstructions": crcGroup}},
		{platform.Target{OS: platform.Linux, Arch: platform.AMD64}, map[string]string{"castagnoliThree": sse42Group, "castagnoliInstructions": sse42Group, "ieeeFolding": carrylessGroup}},
		{platform.Target{OS: platform.Windows, Arch: platform.AMD64}, map[string]string{"castagnoliThree": sse42Group, "ieeeFolding": carrylessGroup}},
	} {
		module := emitFor(t, crcProgram, c.target)
		for loop, group := range c.loops {
			head := []byte("@sn_crc32_" + loop + "(")
			at := bytes.Index(module, head)
			if at < 0 {
				t.Errorf("%s: %s is not written", c.target, loop)
				continue
			}

			line, _, _ := bytes.Cut(module[at:], []byte("\n"))
			if !bytes.Contains(line, []byte(")"+group+" ")) {
				t.Errorf("%s: %s is not in group%s: %s", c.target, loop, group, line)
			}
		}

		if _, err := exec.LookPath(Compiler()); err != nil {
			continue
		}

		filled, err := Targeted(module)
		if err != nil {
			t.Fatal(err)
		}

		if bytes.Contains(filled, []byte(featureMark)) || bytes.Contains(filled, []byte(`"snello-target"="unset"`)) {
			t.Errorf("%s: a group is left unfilled", c.target)
		}

		for group, feature := range crcGroups {
			if line := groupLine(filled, group); line != "" && !strings.Contains(line, `"target-features"="`+feature+",") {
				t.Errorf("%s: group%s does not add %s to the target's features: %s", c.target, group, feature, line)
			}
		}

		dir := t.TempDir()
		ir := filepath.Join(dir, "crc.ll")
		if err := os.WriteFile(ir, filled, 0o644); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command(Compiler(), "--target="+c.target.Triple(), "-Wno-override-module", "-O2", "-c", "-x", "ir", ir, "-o", ir+".o").CombinedOutput(); err != nil {
			t.Errorf("%s: clang refuses the loops: %v\n%s", c.target, err, out)
		}
	}
}

// groupLine returns the line of the module that defines the attribute
// group, or nothing where the module uses no loop of it.
func groupLine(module []byte, group string) string {
	at := bytes.Index(module, []byte("attributes"+group+" = { "))
	if at < 0 {
		return ""
	}

	line, _, _ := bytes.Cut(module[at:], []byte("\n"))
	return string(line)
}
