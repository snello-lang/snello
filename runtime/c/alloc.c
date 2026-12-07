// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The allocator under sn_alloc and sn_free. A small block is rounded
// up to one of a few size classes and carved from a span, 64 KB of
// blocks of one class. Each thread keeps a list of free blocks per
// class, so that an allocation and a free on one thread take no lock;
// the threads' lists meet in a central list per class, which a thread
// refills from and gives back to in batches. A span is cut into blocks
// a batch at a time, as they are asked for, so that its pages are the
// program's only once a block of them is: cut whole, a span was 64 KB
// resident for the first block of its class, and a program that
// allocated a few hundred bytes in three classes held 192 KB. The spans
// are taken from one reservation of address space made before main, so
// a pointer inside it is a small block whose class is one table read
// away, and a free needs neither a size nor a header. A block larger
// than the largest class, or asked for once the reservation is used up,
// is the system's, and goes back to the system.
//
// A task may move to another thread when it parks, and nothing here
// parks, so each call reads its thread's lists once and is done with
// them before the task can move. A block freed on a thread other than
// the one that made it joins the freeing thread's list.
// Spans are never given back to the system: a program's footprint is
// the most it ever held of each class.

#define _DEFAULT_SOURCE // glibc's mmap flags under -std=c11
#define _DARWIN_C_SOURCE

#include "internal.h"

#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#if !defined(_WIN32)
#include <sys/mman.h>
#include <sys/resource.h>
#endif

enum {
    span_shift = 16, // a span is 64 KB
    span_size = 1 << span_shift,
    largest = 1024, // the largest small block
    nclass = 20,
};

// The classes are the multiples of 16 up to 128, then four to each
// doubling, so that rounding up loses less than a fifth of a block.
static const uint16_t class_size[nclass] = {
    16, 32, 48, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 640, 768, 896, 1024,
};

// class_of is the class of a size, indexed by the size in sixteens,
// rounded up: the first class at least that large. It and the batches
// are constants, so that an allocation is right before anything has
// run, a constructor of the runtime's own included.
static const uint8_t class_of[largest / 16 + 1] = {
    0,  0,  1,  2,  3,  4,  5,  6,  7, // 0 to 128
    8,  8,  9,  9,  10, 10, 11, 11,    // to 256
    12, 12, 12, 12, 13, 13, 13, 13,    // to 384
    14, 14, 14, 14, 15, 15, 15, 15,    // to 512
    16, 16, 16, 16, 16, 16, 16, 16,    // to 640
    17, 17, 17, 17, 17, 17, 17, 17,    // to 768
    18, 18, 18, 18, 18, 18, 18, 18,    // to 896
    19, 19, 19, 19, 19, 19, 19, 19,    // to 1024
};

// batch is how many blocks of each class a thread takes from or gives
// to the central list at once: 8 KB's worth, and never fewer than
// eight. A thread's list gives a batch back once it holds two.
static const int32_t batch[nclass] = {
    512, 256, 170, 128, 102, 85, 73, 64, 51, 42, 36, 32, 25, 21, 18, 16, 12, 10, 9, 8,
};

static uint8_t *base;       // the reservation
static size_t reserved;     // its size; zero if none could be made
static _Atomic size_t used; // what the spans have taken of it
static uint8_t *span_class; // the class of each span, by its number

// The blocks and the bytes sn_alloc has given out are counted for a
// benchmark's allocations per operation, by each thread in counts of
// its own, and added up when they are asked for. One pair of counts for
// every thread would be one line of memory every processor writes at
// each allocation, and passes to the next: tasks allocating on eight
// processors then ran seventeen times slower than on counts of their
// own. A thread's counts are a line to themselves, written by that
// thread alone and read by any, and outlive the thread, whose
// allocations stay counted.
typedef struct counts {
    _Atomic int64_t blocks, bytes;
    struct counts *next;
    _Atomic bool retired; // its thread ended: the next thread to start counts on it
} counts;

static _Atomic(counts *) threads; // every thread's counts, newest first
static counts shared;             // the counts of a thread that could be given none

// A free block's first word links it to the next on its list.
typedef struct cache {
    void *head[nclass];
    int32_t count[nclass];
    counts *counts;
} cache;

static _Thread_local cache local;

// A class's central list, and what its newest span has left to cut:
// the blocks from uncut up to end, which no list holds yet and no page
// of which is the program's until they are cut.
typedef struct central {
    sn_mutex mu;
    void *head;
    uint8_t *uncut, *end;
} central;

static central centrals[nclass];

// The alignment a block of a size is given, and the system's allocator
// for a block the reservation does not serve, below with heap_alloc.
static size_t alignment_of(size_t n);
static void *system_alloc(size_t n, size_t align);

// reserve runs before main, while the program has one thread. It asks
// for 64 GB of address space and settles for less, down to 1 GB; the
// pages are the system's to commit as they are touched. A limit on the
// address space, ulimit -v, counts the reservation whole, so under one
// it asks for no more than a quarter of the limit and leaves the rest
// to the tasks' stacks and the system's allocator; under a limit below
// 4 GB it makes none. Without a reservation every block is the system's.
#if defined(_WIN32)
__attribute__((constructor)) static void reserve(void) {
    for (int i = 0; i < nclass; i++) {
        sn_mutex_init(&centrals[i].mu);
    }

    for (size_t size = (size_t)1 << 36; size >= (size_t)1 << 30; size >>= 1) {
        void *p = VirtualAlloc(NULL, size, MEM_RESERVE, PAGE_NOACCESS); // committed span by span, as carve takes them
        if (p == NULL) {
            continue;
        }

        void *t = VirtualAlloc(NULL, size >> span_shift, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
        if (t == NULL) {
            VirtualFree(p, 0, MEM_RELEASE);
            continue;
        }

        base = p;
        span_class = t;
        reserved = size;
        return;
    }
}
#else
__attribute__((constructor)) static void reserve(void) {
    for (int i = 0; i < nclass; i++) {
        sn_mutex_init(&centrals[i].mu);
    }

    size_t most = (size_t)1 << 36;
    struct rlimit lim;
    if (getrlimit(RLIMIT_AS, &lim) == 0 && lim.rlim_cur != RLIM_INFINITY) {
        while (most > (size_t)lim.rlim_cur / 4) {
            most >>= 1;
        }
    }

    int flags = MAP_PRIVATE | MAP_ANONYMOUS;
#ifdef MAP_NORESERVE
    flags |= MAP_NORESERVE;
#endif
    for (size_t size = most; size >= (size_t)1 << 30; size >>= 1) {
        void *p = mmap(NULL, size, PROT_READ | PROT_WRITE, flags, -1, 0);
        if (p == MAP_FAILED) {
            continue;
        }

        void *t = mmap(NULL, size >> span_shift, PROT_READ | PROT_WRITE, flags, -1, 0);
        if (t == MAP_FAILED) {
            munmap(p, size);
            continue;
        }

        base = p;
        span_class = t;
        reserved = size;
        return;
    }
}
#endif

// carve takes the next blocks of class c's newest span, a batch of them
// or what the span has left, and returns the first with their count in
// n; it takes a new span when the newest has none left, and gives
// nothing when the reservation is used up. The blocks are the
// caller's alone and not yet linked: chain makes a list of them once the
// class's lock, which the caller holds here, is let go, so that the
// lock is held for the taking alone and threads that grow one class at
// once do not wait on each other's writes.
SN_HELD_STATIC static void *carve(central *z, int c, int32_t *n) {
    size_t size = class_size[c];
    if (z->uncut == z->end) {
        if (atomic_load(&used) >=
            reserved) { // used up: nothing is added, so that a count asked for without end never wraps
            return NULL;
        }

        size_t at = atomic_fetch_add(&used, (size_t)span_size);
        if (at >= reserved) {
            return NULL;
        }

        uint8_t *s = base + at;
#if defined(_WIN32)
        if (VirtualAlloc(s, span_size, MEM_COMMIT, PAGE_READWRITE) ==
            NULL) { // the reservation's pages are the system's to back only once committed
            return NULL;
        }
#endif
        span_class[at >> span_shift] = (uint8_t)c;
        z->uncut = s;
        z->end = s + (span_size / size) * size;
    }

    uint8_t *first = z->uncut;
    size_t left = (size_t)(z->end - first) / size;
    int32_t m = left < (size_t)batch[c] ? (int32_t)left : batch[c];
    z->uncut = first + (size_t)m * size;
    *n = m;
    return first;
}

// chain makes a list of the n blocks of class c from first on, which
// carve took, each block's first word the next block and the last's
// NULL: the write that makes their pages the program's.
SN_HELD_STATIC static void chain(uint8_t *first, int c, int32_t n) {
    size_t size = class_size[c];
    for (int32_t i = 0; i < n - 1; i++) {
        *(void **)(first + (size_t)i * size) = first + (size_t)(i + 1) * size;
    }

    *(void **)(first + (size_t)(n - 1) * size) = NULL;
}

// refill gives the thread's empty list for class c a batch from the
// central list, or the next batch cut from the class's newest span when
// that is empty, and returns one block of it. The central list is
// walked under its lock, a batch's length of pointers, which costs
// nothing on one thread; whether it costs under contention is the
// contention benchmark's to say.
SN_HELD_STATIC static void *refill(cache *k, int c) {
    central *z = &centrals[c];
    int32_t want = batch[c];
    int32_t n = 0;
    sn_mutex_lock(&z->mu);
    void *first = z->head;
    void *last = NULL;
    for (void *p = first; p != NULL && n < want; p = *(void **)p) {
        last = p;
        n++;
    }

    if (n > 0) {
        z->head = *(void **)last;
        *(void **)last = NULL;
    }

    bool cut = n == 0; // nothing on the central list: the next blocks of the span, taken under the lock
    if (cut) {
        first = carve(z, c, &n);
    }

    sn_mutex_unlock(&z->mu);
    if (first == NULL) {
        return system_alloc(
            class_size[c],
            alignment_of(class_size[c])); // on the scheduler's stack when a task's small stack asked for the block
    }

    if (cut) {
        chain(first, c, n);
    }

    k->head[c] = *(void **)first;
    k->count[c] = n - 1;
    return first;
}

// refill_call is a refill for sn_on_scheduler_stack: the thread's cache
// and the class.
typedef struct {
    cache *k;
    int c;
} refill_call;

// refill_off_stack runs refill for sn_on_scheduler_stack, on the
// scheduler's stack when a task's small stack asks for a block, so that
// the allocator's slow path, its lock and its block of the system's,
// never counts against a task's stack.
SN_HELD_STATIC static void *refill_off_stack(void *arg) {
    refill_call *r = arg;
    return refill(r->k, r->c);
}

// give_back moves a batch from the thread's list for class c, grown past
// twice a batch, to the central list.
SN_HELD_STATIC static void give_back(cache *k, int c) {
    int32_t m = batch[c];
    void *first = k->head[c];
    void *last = first;
    for (int32_t i = 1; i < m; i++) {
        last = *(void **)last;
    }

    k->head[c] = *(void **)last;
    k->count[c] -= m;
    central *z = &centrals[c];
    sn_mutex_lock(&z->mu);
    *(void **)last = z->head;
    z->head = first;
    sn_mutex_unlock(&z->mu);
}

// A task may resume on another thread after any switch, and a compiler
// may work out the address of a thread's own variable once in a
// function and keep it across a call: a task into whose function the
// allocator was written would then take from, give to and count in the
// cache of the thread it left, while that thread used it, and the lists
// of free blocks would be torn. So the thread's cache is read only in
// the functions marked ENTRY, which the compiler may not write into
// their callers: each reads it afresh, and none parks a task. The
// helpers below them, marked HELPER, read it too, and are written into
// an ENTRY function and nowhere else, always: left to the inliner, one
// with two ENTRY callers was kept a function of its own, and every
// allocation paid a call and a second read of the thread's cache, which
// made a program that allocates on every core a tenth slower on Darwin.
// An ENTRY is in the runtime's held section besides, so that a task is
// never taken off its thread between its reading of the cache and its
// writing (internal.h, SN_HELD).
#define ENTRY  SN_HELD
#define HELPER static inline __attribute__((always_inline))

// HOT aligns sn_alloc and sn_free, the hottest functions of a program,
// to 64 bytes, so that their speed never depends on the size of the
// runtime's code before them: 132 bytes less of it moved sn_alloc off a
// 64-byte boundary and made a program that builds and frees trees 8%
// slower on an Apple M1, with the same instructions.
#define HOT __attribute__((aligned(64)))

// alignment_of is the alignment a block of n bytes is given: the largest
// power of two that divides n, from sixteen, the least any class gives,
// up to a cache line. A struct with an Align attribute has a size that
// is a multiple of its alignment, so every block holding values of one,
// a slice's elements, a box, a pointer's, is aligned without being told,
// through no change to what the sites ask for; a block of any other
// size is aligned as it always was. Within the classes the promise costs
// nothing: every class from 128 up is a multiple of 32, every multiple
// of 128 up to 1024 is a class, and the sizes below 128 are classes to
// the sixteen, so the class a size is given is a multiple of the size's
// alignment already, which TestAlignedClasses holds; the reservation is
// page-aligned with its blocks carved at the class's stride, so every
// block of such a class is aligned. Only a block of the system's reads
// the alignment, to ask the system's aligned allocation for it.
static size_t alignment_of(size_t n) {
    size_t low = n & (~n + 1); // the lowest bit set: the largest power of two dividing n
    if (n == 0 || low < 16) {
        return 16;
    }

    return low > SN_CACHE_LINE ? SN_CACHE_LINE : low;
}

ENTRY size_t sn_alloc_alignment(size_t n) { return alignment_of(n); }

// system_alloc and system_free are the system's allocator for a block
// the reservation does not serve, larger than the classes or asked for
// when the reservation is absent or used up, at the alignment the block
// is given. Windows frees a block of its aligned allocation with a free
// of its own, so there every block of the system's is taken aligned and
// given back the same way.
static void *system_alloc(size_t n, size_t align) {
#if defined(_WIN32)
    return sn_c_aligned_malloc(align, n);
#else
    return align > 16 ? sn_c_aligned_malloc(align, n) : sn_c_malloc(n);
#endif
}

static void system_free(void *p) {
#if defined(_WIN32)
    sn_c_aligned_free(p);
#else
    sn_c_free(p);
#endif
}

HELPER void *heap_alloc(size_t n) {
    if (n > largest) {
        return system_alloc(n, alignment_of(n));
    }

    int c = class_of[(n + 15) >> 4]; // a multiple of the size's alignment already, as alignment_of says
    cache *k = &local;
    void *p = k->head[c];
    if (p == NULL) {
        return sn_on_scheduler_stack(SN_ROOM_NONE, refill_off_stack, &(refill_call){ k, c });
    }

    k->head[c] = *(void **)p;
    k->count[c]--;
    return p;
}

HELPER void heap_free(void *p) {
    uintptr_t off = (uintptr_t)p - (uintptr_t)base;
    if (off >= reserved) { // the system's block, or NULL
        system_free(p);
        return;
    }

    int c = span_class[off >> span_shift];
    cache *k = &local;
    *(void **)p = k->head[c];
    k->head[c] = p;
    if (++k->count[c] > 2 * batch[c]) {
        give_back(k, c);
    }
}

ENTRY void *sn_heap_alloc(size_t n) { return heap_alloc(n); }

ENTRY void sn_heap_free(void *p) { heap_free(p); }

// enlist gives the thread its counts: the line of a thread that ended,
// which the counts go on in, so that threads that come and go keep the
// list as long as the most that ran at once; or a line of memory of
// their own from the system, 128 bytes since the widest line of a
// processor Snello runs on is that, added to the list every thread's
// are on.
SN_HELD_STATIC static __attribute__((noinline, cold)) counts *enlist(cache *k) {
    for (counts *c = atomic_load(&threads); c != NULL; c = c->next) { // an ended thread's line, counted on still
        bool was = true;
        if (atomic_load(&c->retired) && atomic_compare_exchange_strong(&c->retired, &was, false)) {
            return k->counts = c;
        }
    }

    void *line = NULL;
#if defined(_WIN32)
    if ((line = sn_aligned_alloc(128, 128)) ==
        NULL) { // the Universal CRT has no posix_memalign; the line is never freed
        return k->counts = &shared;
    }
#else
    if (posix_memalign(&line, 128, 128) != 0) {
        return k->counts = &shared;
    }
#endif

    counts *c = memset(line, 0, 128);
    c->next = atomic_load(&threads);
    while (!atomic_compare_exchange_weak(&threads, &c->next, c)) {
    }

    return k->counts = c;
}

// enlist_off_stack is enlist for sn_on_scheduler_stack, which takes the
// line from the C library on the scheduler's stack when a task's small
// stack asks for it.
SN_HELD_STATIC static void *enlist_off_stack(void *k) { return enlist(k); }

// note counts a block of n bytes given out, in the thread's own counts:
// a load and a store of each, with no lock on the line, since no other
// thread writes it.
HELPER void note(size_t n) {
    cache *k = &local;
    counts *c = k->counts;
    if (c == NULL) {
        c = sn_on_scheduler_stack(SN_ROOM_NONE, enlist_off_stack, k);
    }

    if (c == &shared) {
        atomic_fetch_add_explicit(&c->blocks, 1, memory_order_relaxed);
        atomic_fetch_add_explicit(&c->bytes, (int64_t)n, memory_order_relaxed);
        return;
    }

    atomic_store_explicit(&c->blocks, atomic_load_explicit(&c->blocks, memory_order_relaxed) + 1, memory_order_relaxed);
    atomic_store_explicit(&c->bytes, atomic_load_explicit(&c->bytes, memory_order_relaxed) + (int64_t)n,
                          memory_order_relaxed);
}

ENTRY void sn_alloc_note(size_t n) { note(n); }

// sn_alloc_lines is how many lines of counts the threads have, those
// of threads that ended among them, for a test.
SN_HELD int64_t sn_alloc_lines(void) {
    int64_t n = 0;
    for (counts *c = atomic_load(&threads); c != NULL; c = c->next) {
        n++;
    }

    return n;
}

// sn_alloc_counts adds up the blocks and the bytes every thread has
// been given.
void sn_alloc_counts(int64_t *blocks, int64_t *bytes) {
    *blocks = atomic_load_explicit(&shared.blocks, memory_order_relaxed);
    *bytes = atomic_load_explicit(&shared.bytes, memory_order_relaxed);
    for (counts *c = atomic_load(&threads); c != NULL; c = c->next) {
        *blocks += atomic_load_explicit(&c->blocks, memory_order_relaxed);
        *bytes += atomic_load_explicit(&c->bytes, memory_order_relaxed);
    }
}

// sn_alloc_thread_end gives the blocks of the ending thread's cache back
// to the central lists, so that none is lost with the thread: a runner
// that ends after it was left idle. A debug build's allocator keeps no
// cache, and its lists are empty.
ENTRY void sn_alloc_thread_end(void) {
    cache *k = &local;
    if (k->counts != NULL && k->counts != &shared) {
        atomic_store(&k->counts->retired, true);
        k->counts = NULL;
    }

    for (int c = 0; c < nclass; c++) {
        int32_t n = k->count[c];
        if (n == 0) {
            continue;
        }

        void *first = k->head[c];
        void *last = first;
        for (int32_t i = 1; i < n; i++) {
            last = *(void **)last;
        }

        k->head[c] = NULL;
        k->count[c] = 0;
        central *z = &centrals[c];
        sn_mutex_lock(&z->mu);
        *(void **)last = z->head;
        z->head = first;
        sn_mutex_unlock(&z->mu);
    }
}

// The allocator of a release build; debug.c has the poisoning one of a
// debug build, over the same heap and with the same counts.
#ifndef SN_DEBUG
ENTRY HOT void *sn_alloc(size_t n) {
    void *p = heap_alloc(n);
    if (p == NULL) {
        sn_panic(SN_STR("out of memory", 13));
    }

    note(n);
    return p;
}

ENTRY HOT void sn_free(void *p) { heap_free(p); }
#endif
