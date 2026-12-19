// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
)

// undominated is a module that breaks the IR's rules: %y uses %x before
// the instruction that defines it, which does not dominate the use.
// dominated is the same function written as the rules ask. dominance is
// what the verifier says of the first.
const (
	undominated = "define i32 @f(i32 %a) {\nentry:\n  br label %next\nnext:\n  %y = add i32 %x, 1\n  %x = add i32 %a, 1\n  ret i32 %y\n}\n"
	dominated   = "define i32 @f(i32 %a) {\nentry:\n  %x = add i32 %a, 1\n  ret i32 %x\n}\n"
	dominance   = "Instruction does not dominate all uses!"
)

// TestVerifyRefusesMalformedModule compiles a module that breaks the
// IR's rules and the same function written well, with the arguments a
// build gives clang when VerifyEnv asks for the verifier, in both
// builds: the first is refused with the verifier's message naming the
// fault, the second compiles. Whether this clang refuses the first
// without the flag too is logged: a clang built without its assertions
// may compile it into something, which is what the flag is for.
func TestVerifyRefusesMalformedModule(t *testing.T) {
	t.Setenv(VerifyEnv, VerifyOn)
	if !knowsVerify(Compiler()) {
		t.Skip(Compiler() + " does not know " + verifyFlag)
	}

	dir := t.TempDir()
	for _, debug := range []bool{false, true} {
		args := compileArgs(platform.Host(), debug)
		if !slices.Contains(args, verifyFlag) {
			t.Fatalf("debug=%v: the arguments %q do not ask for the verifier", debug, args)
		}

		if alone := compileModule(t, dir, "alone.ll", undominated, slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == verifyFlag })); alone.err == nil {
			t.Logf("debug=%v: %s compiles the malformed module without %s", debug, Compiler(), verifyFlag)
		}

		bad := compileModule(t, dir, "bad.ll", undominated, args)
		if bad.err == nil || !strings.Contains(bad.output, dominance) {
			t.Errorf("debug=%v: the module with a use its definition does not dominate: %v, %s; want refused with %q", debug, bad.err, bad.output, dominance)
		}

		if good := compileModule(t, dir, "good.ll", dominated, args); good.err != nil {
			t.Errorf("debug=%v: the well-formed module: %v, %s", debug, good.err, good.output)
		}
	}
}

// TestVerifyOffUnlessAsked checks that a build leaves the verifier out
// when VerifyEnv is unset or says anything but VerifyOn, as a user's
// build does.
func TestVerifyOffUnlessAsked(t *testing.T) {
	for _, value := range []string{"", "0", "yes"} {
		t.Setenv(VerifyEnv, value)
		for _, debug := range []bool{false, true} {
			if args := compileArgs(platform.Host(), debug); slices.Contains(args, verifyFlag) {
				t.Errorf("%s=%q debug=%v: the arguments %q ask for the verifier", VerifyEnv, value, debug, args)
			}
		}
	}
}

// TestKnowsVerifyOfMissingCompiler checks that a clang that cannot be
// run is taken not to know the flag, so that a build goes on without
// it and fails, if it does, on the compiler itself.
func TestKnowsVerifyOfMissingCompiler(t *testing.T) {
	if knowsVerify(filepath.Join(t.TempDir(), "no-clang")) {
		t.Error("a compiler that does not exist knows " + verifyFlag)
	}
}

// A compiled is what clang said and returned when it compiled a module.
type compiled struct {
	output string
	err    error
}

// compileModule writes module into dir as name and compiles it with
// clang and args to an object beside it.
func compileModule(t *testing.T, dir, name, module string, args []string) compiled {
	t.Helper()
	src := filepath.Join(dir, name)
	if err := os.WriteFile(src, []byte(module), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(Compiler(), append(append([]string{}, args...), "-c", "-o", src+".o", src)...).CombinedOutput()
	return compiled{output: string(out), err: err}
}
