// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runtime

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/snello-lang/snello/internal/testproc"
)

// cpuProbe prints a line for each set of instructions the library asks
// for, its name and whether the processor has it.
const cpuProbe = `#include "internal.h"
#include "probe.h"
#include <stdio.h>
int main(int argc, char **argv) {
    sn_init(argc, argv);
    printf("crc32 %d\n", sn_hash__crc32_hasInstructions());
    printf("aes %d\n", sn_simd_hasAES());
    printf("carryless %d\n", sn_simd_hasCarrylessMultiply());
    printf("sha256 %d\n", sn_simd_hasSHA256());
    printf("sha512 %d\n", sn_simd_hasSHA512());
    printf("sha3 %d\n", sn_simd_hasSHA3());
    return sn_finish();
}
`

// featureNames are, for each system and processor whose system lists the
// processor's features, the names it gives those of each set cpuProbe
// prints. A set with no names is one the processor's kind never has.
var featureNames = map[string]map[string][]string{
	"linux/arm64": {
		"crc32": {"crc32"}, "aes": {"aes", "pmull"}, "carryless": {"aes", "pmull"},
		"sha256": {"sha1", "sha2"}, "sha512": {"sha3", "sha512"}, "sha3": {"sha3", "sha512"},
	},
	"linux/amd64": {"crc32": {"sse4_2"}, "aes": {"aes"}, "carryless": {"pclmulqdq"}, "sha256": {"sha_ni"}},
	"darwin/arm64": {
		"crc32": {"FEAT_CRC32"}, "aes": {"FEAT_AES", "FEAT_PMULL"}, "carryless": {"FEAT_AES", "FEAT_PMULL"},
		"sha256": {"FEAT_SHA1", "FEAT_SHA256"}, "sha512": {"FEAT_SHA3", "FEAT_SHA512"}, "sha3": {"FEAT_SHA3", "FEAT_SHA512"},
	},
	"darwin/amd64": {"crc32": {"SSE4.2"}, "aes": {"AES"}, "carryless": {"PCLMULQDQ"}, "sha256": {"SHA"}},
}

// windowsSets are the sets every processor Windows 11 runs on has.
// Windows gives a program no list of a processor's features to hold the
// others to.
var windowsSets = map[string][]string{
	"arm64": {"crc32", "aes", "carryless", "sha256"},
	"amd64": {"crc32", "aes", "carryless"},
}

// TestProcessorFeatures holds what the runtime says of the processor to
// what the system lists. A set the runtime failed to see would cost a
// program its speed and nothing else, so no other test would notice.
func TestProcessorFeatures(t *testing.T) {
	out, err := testproc.Command(buildProbe(t, filepath.Join(t.TempDir(), "build"), cpuProbe)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	sets, listed := featureNames[runtime.GOOS+"/"+runtime.GOARCH], processorFeatures(t)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		set, answer, _ := strings.Cut(strings.TrimSpace(line), " ")
		has := answer == "1"
		if runtime.GOOS == "windows" {
			if !has && slices.Contains(windowsSets[runtime.GOARCH], set) {
				t.Errorf("%s: the runtime finds no instructions, and every processor Windows 11 runs on has them", set)
			}

			continue
		}

		names := sets[set]
		want := len(names) > 0 && !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(listed, name) })
		if has != want {
			t.Errorf("%s: the runtime says %v, and the system's list, by %q, %v", set, has, names, want)
		}
	}
}

// processorFeatures returns the names of the processor's features as the
// system lists them, or none on Windows, which does not.
func processorFeatures(t *testing.T) []string {
	t.Helper()
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/arm64", "linux/amd64":
		info, err := os.ReadFile("/proc/cpuinfo")
		if err != nil {
			t.Fatal(err)
		}

		for _, line := range strings.Split(string(info), "\n") {
			if name, features, ok := strings.Cut(line, ":"); ok && slices.Contains([]string{"Features", "flags"}, strings.TrimSpace(name)) {
				return strings.Fields(features)
			}
		}

		t.Fatal("/proc/cpuinfo lists no features")
	case "darwin/arm64": // a line a feature, hw.optional.arm.FEAT_AES: 1
		var features []string
		for _, line := range strings.Split(systemControl(t, "hw.optional.arm"), "\n") {
			if name, ok := strings.CutSuffix(line, ": 1"); ok {
				features = append(features, name[strings.LastIndex(name, ".")+1:])
			}
		}

		return features
	case "darwin/amd64":
		return strings.Fields(systemControl(t, "machdep.cpu"))
	}

	return nil
}

// systemControl returns what macOS's sysctl prints of the names under
// name.
func systemControl(t *testing.T, name string) string {
	t.Helper()
	out, err := testproc.Command("sysctl", name).Output()
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}
