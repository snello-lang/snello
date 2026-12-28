// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package testproc

import (
	"os/exec"

	"github.com/snello-lang/snello/compiler/platform"
)

// Runner returns the command that runs a program built for target
// on this machine, before the program's path, or nil when there is
// none: Rosetta's arch for macOS on Intel from an Apple processor, and
// qemu's user mode for the other Linux processor, given the target's
// system files, from its sysroot or the cross packages' directory.
func Runner(target platform.Target) []string {
	host := platform.Host()
	switch {
	case host.OS == platform.Darwin && target.OS == platform.Darwin && target.Arch == platform.AMD64:
		if exec.Command("arch", "-x86_64", "/usr/bin/true").Run() == nil {
			return []string{"arch", "-x86_64"}
		}
	case host.OS == platform.Linux && target.OS == platform.Linux:
		cpu := map[string]string{platform.AMD64: "x86_64", platform.ARM64: "aarch64"}[target.Arch]
		qemu, err := exec.LookPath("qemu-" + cpu)
		if err != nil {
			return nil
		}

		root := target.Sysroot()
		if root == "" {
			root = "/usr/" + cpu + "-linux-gnu"
		}

		return []string{qemu, "-L", root}
	}

	return nil
}
