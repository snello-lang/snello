// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The erasing under crypto/secret's Do: a stretch of a stack no frame is
// in, far below the running one, by the way the system has for it; and
// sn_crypto__secret_sweep, which erases the rest, up to its caller's
// frame, and the registers a call may change. Which stretch, and when,
// is the scheduler's to say, which owns the tasks' stacks (sched.c).

#define _DEFAULT_SOURCE // glibc's madvise and mincore under -std=c11
#define _DARWIN_C_SOURCE

#include "internal.h"

#include <stdio.h>
#include <string.h>
#if !defined(_WIN32)
#include <sys/mman.h>
#endif

#if !defined(_WIN32)
enum { look_pages = 64 }; // the pages the system is asked of at once

// erase_held writes zeros over the pages from low to high, whole pages
// of one mapping, that hold anything: those in memory and those the
// system moved out of it. A page it holds neither way is zeros already,
// and is left untouched, so that erasing takes no memory.
static void erase_held(uintptr_t low, uintptr_t high) {
    size_t page = sn_page_size();
#if defined(__APPLE__)
    char held[look_pages];
#else
    unsigned char held[look_pages];
#endif
    while (low < high) {
        size_t n = (high - low) / page;
        if (n > look_pages) {
            n = look_pages;
        }

        bool told = mincore((void *)low, n * page, held) == 0;
        for (size_t i = 0; i < n; i++) {
            if (!told || held[i] != 0) { // any flag: in memory, or on macOS moved out of it
                memset((void *)(low + i * page), 0, page);
            }
        }

        low += n * page;
    }
}
#endif

// sn_secret_erase erases a stretch of a stack, from low to high, where no
// frame is. On Linux its whole pages are first given back, which are
// zeros when they are next touched, so that a deep stack is erased
// without being written. That is advice, which is refused for a page
// locked in memory and which a system may answer it took without
// following it, so its answer is not relied on: the system is asked next
// which pages are still held, and those are written. After advice that
// was followed there are none. On macOS, whose advice promises no
// zeros, the pages that hold anything are written. On Windows a task's
// stack is written whole, and the caller names no more of the main
// thread's than it has touched.
void sn_secret_erase(uintptr_t low, uintptr_t high) {
    if (low >= high) {
        return;
    }

#if defined(_WIN32)
    memset((void *)low, 0, high - low);
#else
    size_t page = sn_page_size();
    uintptr_t first = (low + page - 1) & ~(uintptr_t)(page - 1), last = high & ~(uintptr_t)(page - 1);
    if (first >= last) {
        memset((void *)low, 0, high - low);
        return;
    }

    memset((void *)low, 0, first - low);
    memset((void *)last, 0, high - last);
#if defined(__linux__)
    (void)madvise((void *)first, last - first, MADV_DONTNEED);
#endif
    erase_held(first, last);
#endif
}

#if defined(__linux__)
// The main thread's stack as the system first told of it: where its
// mapping began, zero until it has been asked, and whether it may have
// grown down since, which it does only where nothing is mapped below.
static uintptr_t main_began;
static bool main_grows;

// The least that is unmapped below a stack that grows, pages the system
// keeps free for that: an emulator, whose stack is of a fixed size, may
// map something directly below it.
enum { stack_gap = 256 };

// main_ask reads the program's mappings for the one that holds the
// address within, the main thread's stack, and the end of the one below
// it. It leaves main_began as it is where the system does not tell, in a
// place with no /proc.
static void main_ask(uintptr_t within) {
    FILE *maps = fopen("/proc/self/maps", "re");
    if (maps == NULL) {
        return;
    }

    char line[256];
    uintptr_t below = 0;
    bool starts = true; // a line longer than the room comes in pieces, whose first alone has the addresses
    while (fgets(line, sizeof line, maps) != NULL) {
        unsigned long low, high;
        if (starts && sscanf(line, "%lx-%lx", &low, &high) == 2) {
            if (within >= low && within < high) {
                main_began = low;
                main_grows = low - below >= stack_gap * sn_page_size();
                break;
            }

            below = high;
        }

        starts = strchr(line, '\n') != NULL;
    }

    fclose(maps);
}

// sn_secret_main_low returns the least address of the main thread's stack
// that the system has mapped, below from, an address in it. The system is
// asked for its mapping once, and the pages it has grown by since are
// found below that, one after another; what is below the stack is never
// taken for it. It is zero where the system does not tell.
uintptr_t sn_secret_main_low(uintptr_t from) {
    if (main_began == 0) {
        main_ask(from);
    }

    size_t page = sn_page_size();

    unsigned char held;
    while (main_grows && mincore((void *)(main_began - page), page, &held) == 0) {
        main_began -= page;
    }

    return main_began;
}
#endif

// sn_crypto__secret_sweep writes zeros from the address it is given, a
// multiple of eight, up to the stack pointer, below which its caller has
// no frame, and then clears the registers a call may change, the general
// and the vector ones. It has no frame
// of its own. A signal that comes meanwhile leaves its frame below the
// stack pointer and is done with it before this goes on, so what is
// written over is never in use.
//
// The registers a call keeps hold its caller's values, put back by every
// function that changed them. Of the vector registers arm64 has a call
// keep the low halves of v8 to v15, so their high halves are cleared;
// Windows on x86-64 has one keep xmm6 to xmm15, whose high halves
// vzeroupper clears. Where the processor has the wider registers, which
// the C library's copies use, they are cleared too: vzeroall and
// vzeroupper clear the 512 bits of the first sixteen, and the masks,
// where a comparison's result lies, are cleared with the others. Those
// left as they are hold no data the compiler or the C library puts
// there: x86-64's old floating-point ones, and arm64's predicates, which
// hold the lengths and the comparisons of the C library's copies. On
// Windows the four words above the return address are the called
// function's to use, and so are cleared.
// clang-format off
#if defined(__aarch64__)
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_crypto__secret_sweep) "\n" SN_TYPE(sn_crypto__secret_sweep)
    ".p2align 2\n" SN_SYM(sn_crypto__secret_sweep) ":\n"
    "  movi v0.2d, #0\n"
    "  mov x1, sp\n"
    "  sub x2, x1, #64\n"
    "1:\n"
    "  cmp x0, x2\n"
    "  b.hi 2f\n"
    "  stp q0, q0, [x0]\n"
    "  stp q0, q0, [x0, #32]\n"
    "  add x0, x0, #64\n"
    "  b 1b\n"
    "2:\n"
    "  cmp x0, x1\n"
    "  b.hs 3f\n"
    "  str xzr, [x0], #8\n"
    "  b 2b\n"
    "3:\n"
    "  movi v1.2d, #0\n"
    "  movi v2.2d, #0\n"
    "  movi v3.2d, #0\n"
    "  movi v4.2d, #0\n"
    "  movi v5.2d, #0\n"
    "  movi v6.2d, #0\n"
    "  movi v7.2d, #0\n"
    "  mov v8.d[1], xzr\n"
    "  mov v9.d[1], xzr\n"
    "  mov v10.d[1], xzr\n"
    "  mov v11.d[1], xzr\n"
    "  mov v12.d[1], xzr\n"
    "  mov v13.d[1], xzr\n"
    "  mov v14.d[1], xzr\n"
    "  mov v15.d[1], xzr\n"
    "  movi v16.2d, #0\n"
    "  movi v17.2d, #0\n"
    "  movi v18.2d, #0\n"
    "  movi v19.2d, #0\n"
    "  movi v20.2d, #0\n"
    "  movi v21.2d, #0\n"
    "  movi v22.2d, #0\n"
    "  movi v23.2d, #0\n"
    "  movi v24.2d, #0\n"
    "  movi v25.2d, #0\n"
    "  movi v26.2d, #0\n"
    "  movi v27.2d, #0\n"
    "  movi v28.2d, #0\n"
    "  movi v29.2d, #0\n"
    "  movi v30.2d, #0\n"
    "  movi v31.2d, #0\n"
    "  mov x0, xzr\n"
    "  mov x1, xzr\n"
    "  mov x2, xzr\n"
    "  mov x3, xzr\n"
    "  mov x4, xzr\n"
    "  mov x5, xzr\n"
    "  mov x6, xzr\n"
    "  mov x7, xzr\n"
    "  mov x8, xzr\n"
    "  mov x9, xzr\n"
    "  mov x10, xzr\n"
    "  mov x11, xzr\n"
    "  mov x12, xzr\n"
    "  mov x13, xzr\n"
    "  mov x14, xzr\n"
    "  mov x15, xzr\n"
    "  mov x16, xzr\n"
    "  mov x17, xzr\n"
    "  ret\n");
#elif defined(__x86_64__)
// FROM is the register the address comes in.
#if defined(_WIN32)
#define FROM "%rcx"
#else
#define FROM "%rdi"
#endif
__asm__(
    SN_HELD_SECTION "\n"
    ".globl " SN_SYM(sn_crypto__secret_sweep) "\n" SN_TYPE(sn_crypto__secret_sweep) SN_SYM(sn_crypto__secret_sweep) ":\n"
    "  pxor %xmm0, %xmm0\n"
    "  leaq -64(%rsp), %rax\n"
    "1:\n"
    "  cmpq %rax, " FROM "\n"
    "  ja 2f\n"
    "  movups %xmm0, (" FROM ")\n"
    "  movups %xmm0, 16(" FROM ")\n"
    "  movups %xmm0, 32(" FROM ")\n"
    "  movups %xmm0, 48(" FROM ")\n"
    "  addq $64, " FROM "\n"
    "  jmp 1b\n"
    "2:\n"
    "  cmpq %rsp, " FROM "\n"
    "  jae 3f\n"
    "  movq $0, (" FROM ")\n"
    "  addq $8, " FROM "\n"
    "  jmp 2b\n"
    "3:\n"
#if defined(_WIN32)
    "  movups %xmm0, 8(%rsp)\n"
    "  movups %xmm0, 24(%rsp)\n"
#endif
    "  pxor %xmm1, %xmm1\n"
    "  pxor %xmm2, %xmm2\n"
    "  pxor %xmm3, %xmm3\n"
    "  pxor %xmm4, %xmm4\n"
    "  pxor %xmm5, %xmm5\n"
#if !defined(_WIN32)
    "  pxor %xmm6, %xmm6\n"
    "  pxor %xmm7, %xmm7\n"
    "  pxor %xmm8, %xmm8\n"
    "  pxor %xmm9, %xmm9\n"
    "  pxor %xmm10, %xmm10\n"
    "  pxor %xmm11, %xmm11\n"
    "  pxor %xmm12, %xmm12\n"
    "  pxor %xmm13, %xmm13\n"
    "  pxor %xmm14, %xmm14\n"
    "  pxor %xmm15, %xmm15\n"
#endif
    "  cmpb $0, " SN_SYM(sn_cpu_avx) "(%rip)\n"
    "  je 4f\n"
#if defined(_WIN32)
    "  vzeroupper\n"
#else
    "  vzeroall\n"
#endif
    "4:\n"
    "  cmpb $0, " SN_SYM(sn_cpu_avx512) "(%rip)\n"
    "  je 5f\n"
    "  vpxorq %zmm16, %zmm16, %zmm16\n"
    "  vpxorq %zmm17, %zmm17, %zmm17\n"
    "  vpxorq %zmm18, %zmm18, %zmm18\n"
    "  vpxorq %zmm19, %zmm19, %zmm19\n"
    "  vpxorq %zmm20, %zmm20, %zmm20\n"
    "  vpxorq %zmm21, %zmm21, %zmm21\n"
    "  vpxorq %zmm22, %zmm22, %zmm22\n"
    "  vpxorq %zmm23, %zmm23, %zmm23\n"
    "  vpxorq %zmm24, %zmm24, %zmm24\n"
    "  vpxorq %zmm25, %zmm25, %zmm25\n"
    "  vpxorq %zmm26, %zmm26, %zmm26\n"
    "  vpxorq %zmm27, %zmm27, %zmm27\n"
    "  vpxorq %zmm28, %zmm28, %zmm28\n"
    "  vpxorq %zmm29, %zmm29, %zmm29\n"
    "  vpxorq %zmm30, %zmm30, %zmm30\n"
    "  vpxorq %zmm31, %zmm31, %zmm31\n"
    "  kxorw %k0, %k0, %k0\n"
    "  kxorw %k1, %k1, %k1\n"
    "  kxorw %k2, %k2, %k2\n"
    "  kxorw %k3, %k3, %k3\n"
    "  kxorw %k4, %k4, %k4\n"
    "  kxorw %k5, %k5, %k5\n"
    "  kxorw %k6, %k6, %k6\n"
    "  kxorw %k7, %k7, %k7\n"
    "5:\n"
    "  xorl %eax, %eax\n"
    "  xorl %ecx, %ecx\n"
    "  xorl %edx, %edx\n"
#if !defined(_WIN32)
    "  xorl %esi, %esi\n"
    "  xorl %edi, %edi\n"
#endif
    "  xorl %r8d, %r8d\n"
    "  xorl %r9d, %r9d\n"
    "  xorl %r10d, %r10d\n"
    "  xorl %r11d, %r11d\n"
    "  ret\n");
#endif
// clang-format on
