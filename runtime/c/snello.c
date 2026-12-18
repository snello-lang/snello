// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The runtime's core: the start and the end of a program, its panics
// and the messages of its bounds checks, and what more than one of the
// runtime's files uses, declared in internal.h: a slice's growth, a
// rune's UTF-8, an integer's decimal digits, a write of every byte to a
// descriptor, a random number per thread, and the queues a task waits
// on for a channel or a lock. Each part of the library's runtime has a
// file of its own: slice.c, sort.c, string.c, map.c, os.c, print.c,
// math.c, time.c, chan.c and sync.c.

#include "internal.h"

#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>

#if defined(_WIN32)
#include <io.h>
#include <shellapi.h>
#pragma comment(lib, "shell32")         // CommandLineToArgvW's
#pragma comment(lib, "synchronization") // WaitOnAddress's
#else
#include <sys/resource.h>
#include <unistd.h>
#endif

#if defined(_WIN32)
#elif defined(__APPLE__)
#include <os/os_sync_wait_on_address.h>
#if !defined(__MAC_OS_X_VERSION_MIN_REQUIRED) || __MAC_OS_X_VERSION_MIN_REQUIRED < 140400
#error "the queue lock sleeps through os_sync_wait_on_address, which needs macOS 14.4 or later"
#endif
#else
#include <linux/futex.h>
#include <sys/syscall.h>
#endif

// A contender for a queue lock spins lock_spins rounds of lock_round_ns
// each, then yields its processor lock_yields times, trying the lock
// after each, before it sleeps. A round is a few microseconds, the time
// a holder takes when its critical section reaches into another core's
// cache, a waiter's frame or a task's record: measured with eight tasks
// sending to one channel on an M1, whose spin hint takes under a
// nanosecond, rounds of thirty hints had every contender yield or sleep
// and the program run in 470 ms, and rounds of four thousand, about
// three microseconds, had them spin through and it run in 310 ms. A
// round is that time and not a count of hints, since a hint's cost
// differs fifty times over between processors: Intel's pause takes up
// to 140 cycles since Skylake, where four thousand made a round of 180
// microseconds and a contended take a millisecond. A round reads the
// clock once in lock_clock_hints hints, few enough that a round of the
// costliest hints passes its time by under a microsecond.
enum { lock_spins = 4, lock_round_ns = 3000, lock_yields = 1, lock_clock_hints = 16 };

sn_slice sn_os_Args = { 0 };

// The allocator is alloc.c's; a release build has nothing to check at
// the end, and debug.c has the report of a debug build.
#ifndef SN_DEBUG
SN_HELD int sn_finish(void) {
    sn_string_drop(&sn_task_places()[SN_PLACE_PARTS]); // the main task's, which no scheduler teardown frees
    sn_signals_finish();                               // a program a signal cancelled ends by it, its drops run
    return 0;
}
#endif

void sn_release(void **p) {
    sn_free(*p);
    *p = NULL;
    SN_POISON(*p);
}

_Noreturn void sn_exit(int code) {
    fflush(stdout);
    exit(code);
}

_Noreturn void sn_bounds(int64_t i, int64_t len) {
    sn_panic_numbers("index out of range [%lld] with length %lld", i, len);
}

// sn_slot_empty ends the program at b[i] of a buffer.Buffer whose slot i is
// in range and holds nothing, as sn_bounds ends it at an index past the
// end: the container's own invariant is broken.
_Noreturn void sn_slot_empty(int64_t i, int64_t len) {
    sn_panic_numbers("index [%lld] names an empty slot of %lld", i, len);
}

// sn_slice_grow makes room for at least need elements, doubling as Snello's
// Push amortizes to constant time. A slice laid out in a caller's frame,
// SN_CALLER, always moves to a buffer of its own, of at least its length,
// and the frame's is not freed. A need below zero, which is a length and
// a count that passed the largest int, or above the elements a block's
// size can count, ends the program, as make does for such a capacity:
// the block would be smaller than the capacity says, and writes past it
// would follow. The doubling stops at that same most.
void sn_slice_grow(sn_slice *s, int64_t need, size_t size) {
    sn_check_slice(s);
    int64_t most = size == 0 ? INT64_MAX : (int64_t)((size_t)PTRDIFF_MAX / size);
    if (need < 0 || need > most) {
        sn_panic(SN_STR("growslice: cap out of range", 27));
    }

    bool framed = s->cap == SN_CALLER;
    if (need <= s->cap && !framed) {
        return;
    }

    int64_t have = framed ? s->len : s->cap;
    int64_t cap = have < 4 ? 4 : (have > most / 2 ? most : have * 2);
    if (cap < need) {
        cap = need;
    }

    void *p = sn_alloc((size_t)cap * size);
    if (s->len > 0) {
        memcpy(p, s->ptr, (size_t)s->len * size);
    }

    if (!framed) {
        sn_free(s->ptr);
    }

    s->ptr = p;
    s->cap = cap;
}

// The integers a panic's message and print.c write are written two
// digits a step from a table, from the end of a buffer on the stack.
const char sn_digit_pairs[201] =
    "000102030405060708091011121314151617181920212223242526272829303132333435363738394041424344454647484950515253545556"
    "57585960616263646566676869707172737475767778798081828384858687888990919293949596979899";

char *sn_format_uint(uint64_t u, char *end) {
    while (u >= 100) {
        uint64_t two = (u % 100) * 2;
        u /= 100;
        *--end = sn_digit_pairs[two + 1];
        *--end = sn_digit_pairs[two];
    }

    if (u >= 10) {
        *--end = sn_digit_pairs[u * 2 + 1];
        *--end = sn_digit_pairs[u * 2];
    } else {
        *--end = (char)('0' + u);
    }

    return end;
}

// sn_utf8_decode reads the rune at p, at most n bytes long: a
// sequence that is not valid UTF-8, cut short, overlong or a
// surrogate, reads as the replacement rune U+FFFD, one byte wide.
int sn_utf8_decode(const uint8_t *p, int64_t n, int32_t *r) {
    uint8_t c = p[0];
    if (c < 0x80) {
        *r = c;
        return 1;
    }

    int w;
    int32_t v;
    uint8_t lo = 0x80, hi = 0xBF; // the second byte's range
    if (c >= 0xC2 && c <= 0xDF) {
        w = 2;
        v = c & 0x1F;
    } else if (c >= 0xE0 && c <= 0xEF) {
        w = 3;
        v = c & 0x0F;
        lo = c == 0xE0 ? 0xA0 : 0x80;
        hi = c == 0xED ? 0x9F : 0xBF;
    } else if (c >= 0xF0 && c <= 0xF4) {
        w = 4;
        v = c & 0x07;
        lo = c == 0xF0 ? 0x90 : 0x80;
        hi = c == 0xF4 ? 0x8F : 0xBF;
    } else {
        *r = 0xFFFD;
        return 1;
    }

    if (n < w || p[1] < lo || p[1] > hi) {
        *r = 0xFFFD;
        return 1;
    }

    v = v << 6 | (p[1] & 0x3F);
    for (int i = 2; i < w; i++) {
        if ((p[i] & 0xC0) != 0x80) {
            *r = 0xFFFD;
            return 1;
        }

        v = v << 6 | (p[i] & 0x3F);
    }

    *r = v;
    return w;
}

// sn_utf8_encode writes r as UTF-8 at out and returns its length, and
// writes U+FFFD for a value that is not a code point UTF-8 can hold.
int sn_utf8_encode(int32_t r, uint8_t *out) {
    if (r < 0 || r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF)) {
        r = 0xFFFD; // not a code point UTF-8 can hold
    }

    if (r < 0x80) {
        out[0] = (uint8_t)r;
        return 1;
    }

    if (r < 0x800) {
        out[0] = (uint8_t)(0xC0 | r >> 6);
        out[1] = (uint8_t)(0x80 | (r & 0x3F));
        return 2;
    }

    if (r < 0x10000) {
        out[0] = (uint8_t)(0xE0 | r >> 12);
        out[1] = (uint8_t)(0x80 | (r >> 6 & 0x3F));
        out[2] = (uint8_t)(0x80 | (r & 0x3F));
        return 3;
    }

    out[0] = (uint8_t)(0xF0 | r >> 18);
    out[1] = (uint8_t)(0x80 | (r >> 12 & 0x3F));
    out[2] = (uint8_t)(0x80 | (r >> 6 & 0x3F));
    out[3] = (uint8_t)(0x80 | (r & 0x3F));
    return 4;
}

#if defined(_WIN32)
DWORD WINAPI sn_thread_entry(void *p) {
    sn_thread_start_args a = *(sn_thread_start_args *)p;
    HeapFree(GetProcessHeap(), 0, p);
    a.main(a.arg);
    return 0;
}
#endif

#if defined(_WIN32)
// sn_init reads the program's arguments from the command line as the
// system keeps it, in UTF-16, and converts each to UTF-8, since the C
// library's argv is in the console's code page; it sets the standard
// streams to binary, so that a newline is written as one byte. The
// console's code page, which the program shares with the shell that
// started it, is left as it is: a stream on a console is written as
// its own text (os_windows.c).
void sn_init(int argc, char **argv) {
    (void)argc;
    (void)argv;
    ULONG_PTR low = 0;
    ULONG_PTR high = 0;
    GetCurrentThreadStackLimits(&low, &high); // the main thread's stack, the main task's
    sn_main_stack((uintptr_t)low, (uintptr_t)high);
    sn_hash_init(); // before any map hashes a key
    sn_cpu_init();
    for (int fd = 0; fd <= 2; fd++) {
        (void)_setmode(fd, _O_BINARY);
    }

    int n = 0;
    wchar_t **wide = CommandLineToArgvW(GetCommandLineW(), &n);
    for (int i = 0; wide != NULL && i < n; i++) {
        int size = WideCharToMultiByte(CP_UTF8, 0, wide[i], -1, NULL, 0, NULL, NULL); // with the zero after it
        char *utf8 = size > 0 ? malloc((size_t)size) : NULL; // kept while the program runs, as the C library's argv is
        if (utf8 == NULL || WideCharToMultiByte(CP_UTF8, 0, wide[i], -1, utf8, size, NULL, NULL) != size) {
            sn_panic(SN_STR("cannot read the program's arguments", 35));
        }

        sn_string arg = SN_STR(utf8, (int64_t)size - 1);
        sn_slice_push(&sn_os_Args, &arg, sizeof arg);
    }

    LocalFree(wide);
    sn_signals_start();
}
#else
void sn_init(int argc, char **argv) {
    sn_main_stack(0, (uintptr_t)argv); // the arguments are above every frame of the main thread's stack
    sn_hash_init();                    // before any map hashes a key
    sn_cpu_init();
    // A program started with one of the standard streams closed has
    // its descriptor free, and the first file the program opened would
    // take it: read as stdin, or written by every print. So a closed
    // one is opened on /dev/null first; open takes the lowest free
    // descriptor, which is the closed one.
    for (int fd = 0; fd <= 2; fd++) {
        if (fcntl(fd, F_GETFD, 0) < 0 && errno == EBADF) {
            (void)open("/dev/null", fd == 0 ? O_RDONLY : O_WRONLY, 0);
        }
    }

    // The descriptors a process may hold open are raised to the most
    // the system allows, at start: the soft limit is a default from
    // the days of select, and a removal holds a directory open per
    // level of the tree it walks. Darwin refuses a limit above its
    // OPEN_MAX.
    struct rlimit lim;
    if (getrlimit(RLIMIT_NOFILE, &lim) == 0 && lim.rlim_cur != lim.rlim_max) {
        lim.rlim_cur = lim.rlim_max;
#if defined(__APPLE__)
        if (lim.rlim_cur > OPEN_MAX) {
            lim.rlim_cur = OPEN_MAX;
        }
#endif
        (void)setrlimit(RLIMIT_NOFILE, &lim);
    }

    for (int i = 0; i < argc; i++) {
        sn_string arg = SN_STR(argv[i], (int64_t)strlen(argv[i]));
        sn_slice_push(&sn_os_Args, &arg, sizeof arg);
    }

    sn_signals_start(); // before any thread, which inherits the mask
}
#endif

// sn_write_out is sn_write_fd announced to the scheduler, for the
// writes of a program's output, the prints and the library's; the
// fatal paths and the signal handler call sn_write_fd itself, where no
// lock may be taken.
SN_HELD int64_t sn_write_out(int fd, const uint8_t *p, int64_t len) {
    SN_BLOCKING;
    return sn_write_fd(fd, p, len);
}

// sn_write_fd writes every byte of p, asking again after a short write or
// an interrupted call, and returns how many it wrote: all of len, or
// fewer with errno saying why.
SN_HELD int64_t sn_write_fd(int fd, const uint8_t *p, int64_t len) {
#if defined(_WIN32)
    if (sn_console(fd)) {
        return sn_console_write(fd, p, len);
    }
#endif
    int64_t done = 0;
    while (done < len) {
        size_t want = (size_t)(len - done);
#if defined(_WIN32)
        DWORD wrote = 0; // straight to the descriptor's handle, with no lock of the C library's
        if (!WriteFile((HANDLE)_get_osfhandle(fd), p + done, (DWORD)(want < SN_IO_MAX ? want : SN_IO_MAX), &wrote,
                       NULL)) {
            errno = sn_errno_of(GetLastError());
            return done;
        }

        int64_t n = (int64_t)wrote;
#else
        ssize_t n = write(fd, p + done, want < SN_IO_MAX ? want : SN_IO_MAX);
        if (n < 0 && errno == EPIPE && (fd == 1 || fd == 2)) {
            // The reader of the standard output or error is gone: the
            // program ends by SIGPIPE, as the system would end it were
            // the signal not ignored, so that a program piped into one
            // that stopped reading stops too; a write anywhere else
            // fails with the error.
            fflush(stdout);
            signal(SIGPIPE, SIG_DFL);
            raise(SIGPIPE);
        }
#endif
        if (n < 0) {
            if (errno == EINTR) {
                continue;
            }

            return done;
        }

        done += n;
    }

    return done;
}

// The queues a task waits on for a channel or a lock, whose waiters
// internal.h lays out. sn_enqueue adds w at the tail of q,
// sn_enqueue_after right after the waiter at, or at its head for NULL,
// and sn_remove_waiter takes it out from wherever it is.
SN_HELD void sn_enqueue(sn_waitq *q, sn_waiter *w) {
    w->next = NULL;
    w->prev = q->tail;
    if (q->tail != NULL) {
        q->tail->next = w;
    } else {
        q->head = w;
    }

    q->tail = w;
    w->queued = true;
}

SN_HELD void sn_enqueue_after(sn_waitq *q, sn_waiter *at, sn_waiter *w) {
    w->prev = at;
    w->next = at != NULL ? at->next : q->head;
    if (w->next != NULL) {
        w->next->prev = w;
    } else {
        q->tail = w;
    }

    if (at != NULL) {
        at->next = w;
    } else {
        q->head = w;
    }

    w->queued = true;
}

SN_HELD void sn_remove_waiter(sn_waitq *q, sn_waiter *w) {
    if (!w->queued) {
        return;
    }

    if (w->prev != NULL) {
        w->prev->next = w->next;
    } else {
        q->head = w->next;
    }

    if (w->next != NULL) {
        w->next->prev = w->prev;
    } else {
        q->tail = w->prev;
    }

    w->queued = false;
}

// sn_dequeue takes the first waiter whose wait is still open off the
// queue, and claims its wait; the waiters of selects other operations
// took first are dropped on the way.
SN_HELD sn_waiter *sn_dequeue(sn_waitq *q) {
    for (sn_waiter *w = q->head; w != NULL; w = q->head) {
        sn_remove_waiter(q, w);
        int open = 0;
        if (atomic_compare_exchange_strong(&w->ws->claimed, &open, 1)) {
            return w;
        }
    }

    return NULL;
}

// sn_finish_wait ends a wait sn_dequeue took and claims its task's
// wake, under the lock of the queue the waiter was on, or after it for
// a queue in the woken task's own record, sync.c's event, which the
// task may free once woken: it returns the
// task for the caller to queue with sn_wake_queue once it has let the
// lock go, or NULL when the task is still running and consumes the wake
// at its park. Queuing a task takes its worker's slot and may wake a
// thread, which is too much to hold a lock other threads are after
// across; the task claimed runs nowhere until queued, so the lock is
// not needed for it. The claim goes through the wait's handoff, since
// the woken task takes no lock on its way out: it leaves its wait only
// once the handoff says woken, after the claim has read its state, so
// it cannot end and be freed under the claim.
SN_HELD sn_task *sn_finish_wait(sn_waiter *w, bool success) {
    w->success = success;
    w->ws->fired = w->index;
    sn_task *t = w->t; // read before the claim, after which nothing of the waiter is read
    return sn_handoff_claim(&w->ws->done, t) ? t : NULL;
}

// sn_await_wait parks until an operation has finished the wait: parked
// while the handoff is open, spinning the few instructions of the claim
// while it says waking; a wake kept from an earlier wait costs one more
// park.
SN_HELD void sn_await_wait(sn_wait_state *ws) { sn_handoff_wait(&ws->done); }

// sn_word_wait sleeps while the word holds v, and sn_word_wake wakes
// one thread asleep on it: the system's wait on an address, Linux's
// futex and Darwin's os_sync_wait_on_address, which the kernel keys by
// the address, so a lock or a worker needs no handle of the system's.
#if defined(_WIN32)
SN_HELD void sn_word_wait(_Atomic uint32_t *w, uint32_t v) {
    (void)WaitOnAddress((volatile void *)w, &v, sizeof *w, INFINITE); // a return before a wake reads again
}

SN_HELD void sn_word_wake(_Atomic uint32_t *w) { WakeByAddressSingle((void *)w); }
#elif defined(__APPLE__)
SN_HELD void sn_word_wait(_Atomic uint32_t *w, uint32_t v) {
    (void)os_sync_wait_on_address(w, v, sizeof *w, OS_SYNC_WAIT_ON_ADDRESS_NONE); // a return before a wake reads again
}

SN_HELD void sn_word_wake(_Atomic uint32_t *w) {
    (void)os_sync_wake_by_address_any(w, sizeof *w, OS_SYNC_WAKE_BY_ADDRESS_NONE);
}
#else
SN_HELD void sn_word_wait(_Atomic uint32_t *w, uint32_t v) {
    (void)syscall(SYS_futex, (long)(uintptr_t)w, FUTEX_WAIT_PRIVATE, (long)v, 0, 0, 0);
}

SN_HELD void sn_word_wake(_Atomic uint32_t *w) {
    (void)syscall(SYS_futex, (long)(uintptr_t)w, FUTEX_WAKE_PRIVATE, 1, 0, 0, 0);
}
#endif

// sn_qlock_contended takes a queue lock found held. It spins for the
// lock, sleepers or none, since the holder is a few instructions from
// giving it back and a sleep costs a wake, and then marks the lock
// slept on and sleeps until a give wakes it; a contender that has slept
// takes the lock as slept on, so that the next give wakes the sleepers
// it may have left behind. A contender that stopped spinning as soon as
// another slept was measured: with eight tasks sending on one channel
// every newcomer slept at once and every give woke one. A program on
// one processor has no holder running to spin for, and yields once.
SN_HELD void sn_qlock_contended(sn_qlock *l) {
    int spins = sn_sched_workers() > 1 ? lock_spins : 0; // one worker: no holder runs to spin for
    bool in_place = !sn_on_small_stack();                // read once: the stack the spin reads the clock on is the same
                                                         // throughout
    uint32_t taken = SN_LOCK_HELD;                       // what the lock reads once taken: slept on, after a sleep
    for (;;) {
        uint32_t v = SN_LOCK_HELD;
        for (int round = 0; round < spins + lock_yields; round++) {
            v = atomic_load_explicit(&l->state, memory_order_relaxed);
            while (v == SN_LOCK_FREE) {
                if (atomic_compare_exchange_weak_explicit(&l->state, &v, taken, memory_order_acquire,
                                                          memory_order_relaxed)) {
                    return;
                }
            }

            if (round < spins) {
                int64_t until = sn_time_mono_on(in_place) + lock_round_ns;
                for (unsigned i = 1; i % lock_clock_hints != 0 || sn_time_mono_on(in_place) < until; i++) {
                    sn_spin_hint();
                }
            } else {
                sn_yield();
            }
        }

        v = atomic_load_explicit(&l->state, memory_order_relaxed); // as it is now, not as the last round read it
        if (v != SN_LOCK_SLEPT_ON && // already marked: the write would change nothing on a line others are after
            atomic_exchange_explicit(&l->state, SN_LOCK_SLEPT_ON, memory_order_acquire) == SN_LOCK_FREE) {
            return; // free at the last moment: taken, as slept on, since the sleepers are not known to be gone
        }

        taken = SN_LOCK_SLEPT_ON;
        sn_word_wait(&l->state, SN_LOCK_SLEPT_ON);
    }
}

// sn_qlock_wake wakes one contender asleep on the lock's word, for a
// give that found the lock slept on.
SN_HELD void sn_qlock_wake(sn_qlock *l) { sn_word_wake(&l->state); }

// sn_once_begin reports true to the caller that claims the setup, which
// runs it and calls sn_once_end; any other caller marks the word waited
// on and sleeps until the setup is done, and reports false. A give of
// the setup wakes one sleeper, and each sleeper woken wakes the next
// before it returns, so every sleeper wakes through the one wake.
SN_HELD bool sn_once_begin(sn_once *o) {
    uint32_t v = SN_ONCE_NEW;
    if (atomic_compare_exchange_strong_explicit(&o->state, &v, SN_ONCE_RUNNING, memory_order_acquire,
                                                memory_order_acquire)) {
        return true;
    }

    bool slept = false;
    while (v != SN_ONCE_DONE) {
        if (v == SN_ONCE_WAITED || atomic_compare_exchange_weak_explicit(&o->state, &v, SN_ONCE_WAITED,
                                                                         memory_order_acquire, memory_order_acquire)) {
            sn_word_wait(&o->state, SN_ONCE_WAITED); // a return before the setup is done reads again
            slept = true;
        }

        v = atomic_load_explicit(&o->state, memory_order_acquire);
    }

    if (slept) {
        sn_word_wake(&o->state); // the next sleeper, which the end's one wake did not reach
    }

    return false;
}

SN_HELD void sn_once_end(sn_once *o) {
    if (atomic_exchange_explicit(&o->state, SN_ONCE_DONE, memory_order_release) == SN_ONCE_WAITED) {
        sn_word_wake(&o->state);
    }
}

// A random number per worker thread: a select's random order of its
// cases, so that a busy channel does not starve the others, and the
// names os.MkdirTemp tries. A small generator, seeded from its address
// and the clock, read through a call of its own so that a select
// resumed on another thread reads that thread's (sched.c says why).
static _Thread_local uint64_t rng;

SN_HELD uint64_t sn_next_random(void) { // never inlined into sn_select, whose task may move threads at its park,
                                        // nor interrupted between its reads of the thread's own
    if (rng == 0) {
        rng = ((uint64_t)(uintptr_t)&rng ^ (uint64_t)sn_time_now()) | 1;
    }

    rng ^= rng << 13;
    rng ^= rng >> 7;
    rng ^= rng << 17;
    return rng;
}

SN_HELD const char *sn_errno_text(int code) {
    switch (code) {
    case ENOENT:
        return "No such file or directory";
    case EACCES:
        return "Permission denied";
    case EPERM:
        return "Operation not permitted";
    case EEXIST:
        return "File exists";
    case ENOTEMPTY:
        return "Directory not empty";
    case ENOTDIR:
        return "Not a directory";
    case EISDIR:
        return "Is a directory";
    case EINVAL:
        return "Invalid argument";
    case ENAMETOOLONG:
        return "File name too long";
    case ENOMEM:
        return "Cannot allocate memory";
    case EMFILE:
        return "Too many open files";
    case ENOSPC:
        return "No space left on device";
    case EXDEV:
        return "Invalid cross-device link";
    case EROFS:
        return "Read-only file system";
    case EPIPE:
        return "Broken pipe";
    case EIO:
        return "Input/output error";
    case EBADF:
        return "Bad file descriptor";
    case ELOOP:
        return "Too many levels of symbolic links";
    case ENOTSUP:
#if EOPNOTSUPP != ENOTSUP // one number on Linux, two elsewhere
    case EOPNOTSUPP:
#endif
        return "Operation not supported";
    case EAGAIN:
#if EWOULDBLOCK != EAGAIN // one number on Linux and macOS, two on Windows
    case EWOULDBLOCK:
#endif
        return "Resource temporarily unavailable";
    case EINTR:
        return "Interrupted system call";
    case EINPROGRESS:
        return "Operation now in progress";
    case EALREADY:
        return "Operation already in progress";
    case EISCONN:
        return "Transport endpoint is already connected";
    case ENOTCONN:
        return "Transport endpoint is not connected";
    case ECONNREFUSED:
        return "Connection refused";
    case ECONNRESET:
        return "Connection reset by peer";
    case ECONNABORTED:
        return "Software caused connection abort";
    case ETIMEDOUT:
        return "Connection timed out";
    case EADDRINUSE:
        return "Address already in use";
    case EADDRNOTAVAIL:
        return "Cannot assign requested address";
    case EAFNOSUPPORT:
        return "Address family not supported by protocol";
    case EPROTONOSUPPORT:
        return "Protocol not supported";
    case ENETUNREACH:
        return "Network is unreachable";
    case EHOSTUNREACH:
        return "No route to host";
    case ENETRESET:
        return "Network dropped connection on reset";
    case ENETDOWN:
        return "Network is down";
    case ENOBUFS:
        return "No buffer space available";
    case ENOTSOCK:
        return "Socket operation on non-socket";
    case EMSGSIZE:
        return "Message too long";
    case ENOPROTOOPT:
        return "Protocol not available";
    }

    return NULL;
}
