// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// signedProgram is a C program with a byte of data to patch, which it
// prints.
const signedProgram = "#include <stdio.h>\nchar mark[] = \"SNELLO-MARK-A\";\nint main(void) { puts(mark); return 0; }\n"

// resign makes a patched macOS binary valid again: a byte of an arm64
// binary's data changed, codesign refuses it until its pages are hashed
// again, and then accepts it, and on an arm64 Mac it runs and prints the
// patched byte; a binary that is no Mach-O, one cut short, one whose
// code directory names a page of no size, or an x86-64 binary, which
// its linker does not sign and macOS runs unsigned, is refused and left
// as it was.
func TestResign(t *testing.T) {
	if runtime.GOOS != string(darwin) {
		t.Skip("macOS signs its binaries")
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "p.c")
	if err := os.WriteFile(src, []byte(signedProgram), 0o644); err != nil {
		t.Fatal(err)
	}

	built := map[string][]byte{}
	for _, arch := range []string{"arm64", "x86_64"} {
		bin := filepath.Join(dir, "p-"+arch)
		if out, err := exec.Command("clang", "-arch", arch, "-O1", "-o", bin, src).CombinedOutput(); err != nil {
			t.Skipf("no clang to build for %s with: %v\n%s", arch, err, out)
		}

		data, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}

		built[arch] = data
	}

	data := built["arm64"]
	at := bytes.Index(data, []byte("SNELLO-MARK-A\x00"))
	if at < 0 {
		t.Fatal("the program's mark is not in its binary")
	}

	data[at+len("SNELLO-MARK-")] = 'B'
	patched := filepath.Join(dir, "patched")
	if err := os.WriteFile(patched, data, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := exec.Command("codesign", "-v", patched).Run(); err == nil {
		t.Fatal("codesign accepts a binary patched after it was signed; the test proves nothing")
	}

	if !resign(data) {
		t.Fatal("resign refused the linker's signature")
	}

	if err := os.WriteFile(patched, data, 0o755); err != nil {
		t.Fatal(err)
	}

	if out, err := exec.Command("codesign", "-v", patched).CombinedOutput(); err != nil {
		t.Fatalf("codesign refuses the binary resign signed again: %v\n%s", err, out)
	}

	if runtime.GOARCH == "arm64" {
		if out, err := exec.Command(patched).Output(); err != nil || string(out) != "SNELLO-MARK-B\n" {
			t.Errorf("the binary signed again prints %q, %v, want the patched mark", out, err)
		}
	}

	wild := append([]byte{}, data...) // a code directory whose page would be no size, which would divide by zero
	cd := bytes.Index(wild, []byte{0xfa, 0xde, 0x0c, 0x02})
	if cd < 0 {
		t.Fatal("the binary has no code directory")
	}

	wild[cd+cdPageShift] = 64
	for name, data := range map[string][]byte{"no Mach-O": []byte("#!/bin/sh\n"), "cut short": append([]byte{}, data[:64]...), "empty": nil, "a page of no size": wild, "x86-64, unsigned": built["x86_64"]} {
		before := append([]byte{}, data...)
		if resign(data) {
			t.Errorf("%s: resign signed it", name)
		}

		if !bytes.Equal(before, data) {
			t.Errorf("%s: resign changed what it refused", name)
		}
	}
}
