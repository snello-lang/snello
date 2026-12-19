// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The debug build's allocator and checks, compiled into every program
// and empty unless SN_DEBUG is defined, which snello build -debug does.
// Every block carries a header saying how large it is and whether it
// is live; a released block is filled with the poison byte and held
// in a quarantine before it goes back to alloc.c's heap, so that a read
// through a stale pointer sees poison instead of whatever the block
// was reused for; and the program fails at its end when blocks are
// still live, which is a drop the compiler forgot.

#include "internal.h"

#ifdef SN_DEBUG

#include <stdatomic.h>
#include <stdio.h>

#define LIVE 0x4C49564500000000ULL
#define DEAD 0x4445414400000000ULL

// A live block's header links it into the list of live blocks, which
// the report at the end walks.
typedef struct block {
    size_t size;
    uint64_t magic;
    struct block *prev, *next;
    size_t pad; // from the block the allocator gave to the program's, this header's bytes rounded to the alignment the
                // program's is given
} block;

static int64_t live_blocks, live_bytes;
static block *first;

// The quarantine holds released blocks in a ring, oldest out first;
// it is bounded in blocks and in bytes so a debug build of a program
// that churns through memory still runs.
enum { ring = 1024, limit = 16 << 20 };

static block *held[ring];
static int next;
static size_t held_bytes;

// One lock covers the list, the counts and the quarantine, which every
// task shares.
static sn_mutex lock = SN_MUTEX_INIT;

// The header, rounded to the block's alignment, adds 48 bytes at the
// least, so a block of 977 bytes and more, within the heap's largest class
// in a release build, is the system's in this one.
SN_HELD void *sn_alloc(size_t n) {
    size_t align =
        sn_alloc_alignment(n); // what the program's block is aligned to: the header before it is rounded to it, so the
                               // allocator's block, which the rule aligns as a whole, hands the alignment on
    size_t pad = (sizeof(block) + align - 1) / align * align;
    char *start = sn_heap_alloc(pad + (n == 0 ? 1 : n));
    if (start == NULL) {
        sn_panic(SN_STR("out of memory", 13));
    }

    block *b = (block *)(start + pad) - 1;
    if (((uintptr_t)(b + 1) & (align - 1)) != 0) {
        sn_panic(SN_STR("the allocator gave a block at an address not aligned to its size's alignment", 76));
    }

    sn_alloc_note(n);
    sn_mutex_lock(&lock);
    b->pad = pad;
    b->size = n;
    b->magic = LIVE;
    b->prev = NULL;
    b->next = first;
    if (first != NULL) {
        first->prev = b;
    }

    first = b;
    live_blocks++;
    live_bytes += (int64_t)n;
    sn_mutex_unlock(&lock);
    return b + 1;
}

// evict gives the block in slot i, if any, back to the heap.
SN_HELD_STATIC static void evict(int i) {
    block *old = held[i];
    if (old != NULL) {
        held_bytes -= old->size;
        sn_heap_free((char *)(old + 1) - old->pad);
        held[i] = NULL;
    }
}

SN_HELD void sn_free(void *p) {
    if (p == NULL) {
        return;
    }

    block *b = (block *)p - 1;
    sn_mutex_lock(&lock);
    if (b->magic == DEAD) {
        sn_panic(SN_STR("a block was released twice", 26));
    }

    if (b->magic != LIVE) {
        sn_panic(SN_STR("a pointer not from the allocator was released", 45));
    }

    b->magic = DEAD;
    if (b->prev != NULL) {
        b->prev->next = b->next;
    } else {
        first = b->next;
    }

    if (b->next != NULL) {
        b->next->prev = b->prev;
    }

    live_blocks--;
    live_bytes -= (int64_t)b->size;
    sn_memset(p, 0xDD, b->size);
    evict(next); // the slot b takes held the oldest block
    held[next] = b;
    held_bytes += b->size;
    next = (next + 1) % ring;
    for (int i = next, n = 0; held_bytes > limit && n < ring; i = (i + 1) % ring, n++) {
        evict(i); // oldest first, until the quarantine is under its limit
    }

    sn_mutex_unlock(&lock);
}

SN_HELD _Noreturn void sn_released(const char *what) { sn_panic_text("a released %s was used", what); }

// sn_check_block panics when p, the start of a block from sn_alloc,
// was released.
SN_HELD void sn_check_block(const void *p, const char *what) {
    if ((uintptr_t)p == (uintptr_t)0xDDDDDDDDDDDDDDDDULL) {
        sn_released(what);
    }

    const block *b = (const block *)p - 1;
    if (b->magic == DEAD) {
        sn_released(what);
    }
}

// sn_deref checks an owned pointer before the program reads through
// it: a null is a pointer whose value moved away, a poisoned one was
// released.
SN_HELD void *sn_deref(const void *p) {
    if (p == NULL) {
        sn_panic(SN_STR("a moved pointer was used", 24));
    }

    sn_check_block(p, "pointer");
    return (void *)p;
}

// check_at_exit is the debug build's end of the program: what a task
// still running leaves unchecked, and else the blocks not released,
// reported; the program's exit code.
SN_HELD_STATIC static int check_at_exit(void) {
    sn_string_drop(&sn_task_places()[SN_PLACE_PARTS]); // the main task's, which no scheduler teardown frees
    for (int64_t i = 0; i < sn_os_Args.len; i++) {     // the program may have stored strings of its own in it
        sn_string_drop(&((sn_string *)sn_os_Args.ptr)[i]);
    }

    sn_slice_free(&sn_os_Args);
    if (!sn_tasks_settled()) { // main's answer, kept: what it did not drop is not a leak
        fflush(stdout);
        fprintf(stderr, "snello: %lld tasks still running at exit; the blocks were not checked\n",
                (long long)sn_tasks_running());
        return 0; // what a running task owns is not a leak
    }

    sn_os_env_free(); // once no task runs: a task ending may still read a lent variable or the program's path

    sn_timers_stop();     // a pending After's channel is the timer's, which ends here
    sn_net_timers_free(); // and a socket's slot keeps a timer of the runtime's for its deadlines
    sn_signals_stop();    // and a Notify's the runtime's, which lets its end go here
    sn_sync_slotsFree();  // the slot locks the program's atomics took are the runtime's for its life

    if (live_blocks == 0) {
        return 0;
    }

    fflush(stdout);
    fprintf(stderr, "snello: %lld blocks (%lld bytes) not released\n", (long long)live_blocks, (long long)live_bytes);
    int64_t panics = sn_panics_contained();
    if (panics > 0) {
        // A contained panic drops the values with a Drop method and runs
        // the deferred calls of the frames it abandons; the plain memory
        // those frames held stays allocated, and is among the blocks.
        fprintf(stderr,
                "  %lld %s contained, by a task's handle or a test's catch; the memory of the frames a panic "
                "abandons is not released\n",
                (long long)panics, panics == 1 ? "panic was" : "panics were");
    }

    for (block *b = first; b != NULL; b = b->next) {
        // Each block's bytes, as text as far as they are printable,
        // which names a leaked string outright.
        fprintf(stderr, "  %zu bytes:", b->size);
        const unsigned char *p = (const unsigned char *)(b + 1);
        for (size_t i = 0; i < b->size && i < 32; i++) {
            fprintf(stderr, p[i] >= 0x20 && p[i] < 0x7f ? " %c" : " %02x", p[i]);
        }

        fputc('\n', stderr);
    }

    return 3;
}

SN_HELD int sn_finish(void) {
    int code = check_at_exit();
    sn_signals_finish(); // a program a signal cancelled ends by it, its drops run and its blocks checked
    return code;
}

#endif
