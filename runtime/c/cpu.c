// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The processor's features the library chooses its paths by, read once
// at start-up, before any task runs, and never written after: on
// x86-64, SSE4.2's crc32 instruction, carry-less multiplication with
// SSE4.1 and the AES instructions, by cpuid; on arm64 the CRC
// instructions, the AES instructions and the timing bit (FEAT_DIT),
// from the kernel's capability bits on Linux, and on macOS always,
// every Apple processor it runs on having them. On Windows
// IsProcessorFeaturePresent answers for the instructions, and nothing
// documented answers for the timing bit, which is taken to be missing.

#include "internal.h"

#if defined(__x86_64__)
#include <cpuid.h>
#elif defined(__linux__)
#include <sys/auxv.h>
#endif

static bool crc_instructions;    // arm64's CRC instructions, or SSE4.2's crc32
static bool carryless_multiply;  // PCLMULQDQ with SSE4.1, or arm64's FEAT_PMULL with FEAT_AES
static bool aes_instructions;    // AES-NI, or arm64's FEAT_AES with FEAT_PMULL
static bool sha256_instructions; // the SHA extensions, or arm64's FEAT_SHA256 with FEAT_SHA1
static bool sha3_instructions;   // arm64's FEAT_SHA512 with FEAT_SHA3
bool sn_cpu_timing_bit;          // arm64's DIT, which a program may set
// x86-64's wider registers, which the system saves and a program may
// use. The secrets' sweep reads them in assembly, by name: marked used,
// so that a compiler optimizing the whole program at the link, which
// sees no C that reads them from another file, keeps them under these
// names.
__attribute__((used)) bool sn_cpu_avx, sn_cpu_avx512;

void sn_cpu_init(void) {
#if defined(__x86_64__)
    unsigned int eax = 0;
    unsigned int ebx = 0;
    unsigned int ecx = 0;
    unsigned int edx = 0;
    if (__get_cpuid(1, &eax, &ebx, &ecx, &edx)) {
        crc_instructions = (ecx & bit_SSE4_2) != 0;
        carryless_multiply = (ecx & bit_PCLMUL) != 0 && (ecx & bit_SSE4_1) != 0;
        aes_instructions = (ecx & bit_AES) != 0;
        unsigned int more = 0; // the features of leaf 7
        unsigned int ignored = 0;
        if (__get_cpuid_count(7, 0, &ignored, &more, &ignored, &ignored)) {
            sha256_instructions = (more & (1U << 29)) != 0; // SHA, which not every compiler's header names
        }

        if ((ecx & bit_OSXSAVE) != 0 && (ecx & bit_AVX) != 0) {
            unsigned int low = 0, high = 0;
            __asm__ volatile("xgetbv" : "=a"(low), "=d"(high) : "c"(0)); // the registers the system saves
            sn_cpu_avx = (low & 6) == 6;                                 // the 128- and the 256-bit ones
            if (sn_cpu_avx && (low & 0xe0) == 0xe0) {
                sn_cpu_avx512 = (more & bit_AVX512F) != 0;
            }
        }
    }
#elif defined(__APPLE__)
    crc_instructions = true;
    aes_instructions = true;
    carryless_multiply = true;
    sha256_instructions = true;
    sha3_instructions = true;
    sn_cpu_timing_bit = true;
#elif defined(_WIN32)
    crc_instructions = IsProcessorFeaturePresent(PF_ARM_V8_CRC32_INSTRUCTIONS_AVAILABLE) != 0;
    aes_instructions = IsProcessorFeaturePresent(PF_ARM_V8_CRYPTO_INSTRUCTIONS_AVAILABLE) !=
                       0; // AES, PMULL, SHA-1 and SHA-256, all or none
    carryless_multiply = aes_instructions;
    sha256_instructions = aes_instructions;
    sha3_instructions =
        IsProcessorFeaturePresent(64) != 0 &&
        IsProcessorFeaturePresent(65) != 0; // PF_ARM_SHA3 and PF_ARM_SHA512, which older headers do not name
#else
    unsigned long capabilities = getauxval(AT_HWCAP);
    crc_instructions = (capabilities & HWCAP_CRC32) != 0;
    aes_instructions =
        (capabilities & HWCAP_AES) != 0 && (capabilities & HWCAP_PMULL) != 0; // the compiler's +aes is both
    carryless_multiply = aes_instructions;
    sha256_instructions =
        (capabilities & HWCAP_SHA2) != 0 && (capabilities & HWCAP_SHA1) != 0; // the compiler's +sha2 is both
    sha3_instructions =
        (capabilities & (1UL << 17)) != 0 &&
        (capabilities & (1UL << 21)) !=
            0; // HWCAP_SHA3 and HWCAP_SHA512, the compiler's +sha3 is both, and older headers name neither
    sn_cpu_timing_bit = (capabilities & (1UL << 24)) != 0; // HWCAP_DIT, which older headers do not name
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

// sn_simd_hasAES reports whether the processor has the AES instructions
// a function that takes a simd.AES is compiled for: AES-NI, or arm64's,
// with the carry-less multiplication the compiler counts among them.
bool sn_simd_hasAES(void) { return aes_instructions; }

// sn_simd_hasCarrylessMultiply reports whether the processor has the
// carry-less multiplication a function that takes a
// simd.CarrylessMultiply is compiled for, with arm64's AES instructions,
// which the compiler counts with it.
bool sn_simd_hasCarrylessMultiply(void) { return carryless_multiply; }

// sn_simd_hasSHA256 reports whether the processor has the SHA-256
// instructions a function that takes a simd.SHA256 is compiled for, with
// SHA-1's, which the compiler counts with them.
bool sn_simd_hasSHA256(void) { return sha256_instructions; }

// sn_simd_hasSHA512 and sn_simd_hasSHA3 report whether the processor has
// the instructions a function that takes a simd.SHA512 or a simd.SHA3 is
// compiled for, which the compiler counts as one set: arm64's alone.
bool sn_simd_hasSHA512(void) { return sha3_instructions; }
bool sn_simd_hasSHA3(void) { return sha3_instructions; }
