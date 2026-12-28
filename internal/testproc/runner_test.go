// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package testproc

import (
	"os/exec"
	"slices"
	"testing"

	"github.com/snello-lang/snello/compiler/platform"
)

// TestRunner wants no command for a system this one runs no program of,
// and for the other Linux processor qemu's, with the directory it is
// told to read the target's system files from.
func TestRunner(t *testing.T) {
	host := platform.Host()
	for _, target := range platform.Targets() {
		if got := Runner(target); target.OS != host.OS && got != nil {
			t.Errorf("Runner(%s) on %s = %v, want none", target, host, got)
		}
	}

	if host.OS != platform.Linux {
		return
	}

	target := platform.Target{OS: platform.Linux, Arch: platform.AMD64}
	qemu, err := exec.LookPath("qemu-x86_64")
	if err != nil {
		t.Skip("no qemu-x86_64")
	}

	t.Setenv(target.SysrootVariable(), "/sysroot")
	if got, want := Runner(target), []string{qemu, "-L", "/sysroot"}; !slices.Equal(got, want) {
		t.Errorf("Runner(%s) = %v, want %v", target, got, want)
	}
}
