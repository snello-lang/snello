// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package llvm

import (
	"os"
	"os/exec"
	"strings"
	"sync"
)

// VerifyEnv names the variable that, set to VerifyOn, has LLVM's
// verifier check every module clang compiles from the backend's IR, the
// program's and each standard package's, in both builds. A module that
// breaks the IR's rules, a value used where its definition does not
// dominate or a call that does not match its callee's type, is then an
// error naming the instruction, in place of an object compiled from it.
// The suite's builds set it; a user's build does not, and pays nothing
// for it. A clang built without its assertions, as most clangs a system
// ships are, may leave the verifier out unless verifyFlag asks for it;
// one that checks what it reads anyway is checked once more, and one too
// old to know the flag builds without it. verifyModule is the module
// that asks clang whether it knows the flag.
const (
	VerifyEnv    = "SNELLO_VERIFY_IR"
	VerifyOn     = "1"
	verifyFlag   = "-fverify-intermediate-code"
	verifyModule = "define void @snello_verify() {\n  ret void\n}\n"
)

// verifiers holds this process's answers of knowsVerify, by clang.
var verifiers sync.Map

// A verifyAnswer is whether one clang knows verifyFlag, asked once.
type verifyAnswer struct {
	once  sync.Once
	knows bool
}

// verifyFlags returns the flags that have cc verify a module from IR:
// verifyFlag when VerifyEnv asks for it and cc knows it, none otherwise.
func verifyFlags(cc string) []string {
	if os.Getenv(VerifyEnv) != VerifyOn || !knowsVerify(cc) {
		return nil
	}

	return []string{verifyFlag}
}

// knowsVerify reports whether cc compiles a module with verifyFlag,
// asked once in a process for each clang.
func knowsVerify(cc string) bool {
	v, _ := verifiers.LoadOrStore(cc, &verifyAnswer{})
	a := v.(*verifyAnswer)
	a.once.Do(func() {
		cmd := exec.Command(cc, "-x", "ir", verifyFlag, "-c", "-o", "-", "-") // the object to standard output, which goes nowhere
		cmd.Stdin = strings.NewReader(verifyModule)
		a.knows = cmd.Run() == nil
	})

	return a.knows
}
