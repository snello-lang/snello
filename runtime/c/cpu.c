// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The processor's features the library chooses its paths by, read once
// at start-up, before any task runs, and never written after: on
// x86-64, SSE4.2's crc32 instruction and carry-less multiplication with
// SSE4.1, by cpuid; on arm64 the CRC instructions, from the kernel's
// capability bits on Linux, IsProcessorFeaturePresent on Windows, and
// on macOS always, every Apple processor having them.

#include "internal.h"

#if defined(__x86_64__)
#include <cpuid.h>
#elif defined(__linux__)
#include <sys/auxv.h>
#endif

static bool crc_instructions;   // arm64's CRC instructions, or SSE4.2's crc32
static bool carryless_multiply; // x86-64's PCLMULQDQ, with SSE4.1

void sn_cpu_init(void) {
#if defined(__x86_64__)
    unsigned int eax = 0;
    unsigned int ebx = 0;
    unsigned int ecx = 0;
    unsigned int edx = 0;
    if (__get_cpuid(1, &eax, &ebx, &ecx, &edx)) {
        crc_instructions = (ecx & bit_SSE4_2) != 0;
        carryless_multiply = (ecx & bit_PCLMUL) != 0 && (ecx & bit_SSE4_1) != 0;
    }
#elif defined(__APPLE__)
    crc_instructions = true;
#elif defined(_WIN32)
    crc_instructions = IsProcessorFeaturePresent(PF_ARM_V8_CRC32_INSTRUCTIONS_AVAILABLE) != 0;
#else
    crc_instructions = (getauxval(AT_HWCAP) & HWCAP_CRC32) != 0;
#endif
}

// sn_hash__crc32_hasInstructions reports whether the processor has the
// CRC instructions hash/crc32 computes a checksum by: arm64's, for both
// polynomials, or SSE4.2's, for Castagnoli's.
bool sn_hash__crc32_hasInstructions(void) { return crc_instructions; }

// sn_hash__crc32_hasCarrylessMultiply reports whether the processor has
// the carry-less multiplication hash/crc32 folds an IEEE checksum by,
// with SSE4.1, which only x86-64 is asked for.
bool sn_hash__crc32_hasCarrylessMultiply(void) { return carryless_multiply; }
