// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// What the runtime's files share and a package's C does not see: the
// helpers snello.c defines for the others, and the types and the lock of
// the queues a task waits on, which chan.c and sync.c both use. The
// names begin with sn_, as snello.h's do, since a function here is
// external and meets the program's names and the system's when linked.
// A file of the runtime includes this header first, before any header
// of the system: libc.h, which it includes, gives the C library's
// functions the runtime's own names, and a header of the system read
// after it would have its declarations rewritten.
#ifndef SN_INTERNAL_H
#define SN_INTERNAL_H

// Every file of the runtime asks the system's headers for one set of
// declarations, the widest, on Linux and macOS: a C library that
// declares only what a file asks for would otherwise give each file a
// set of its own, and libc.h declares for them all.
#if !defined(_WIN32)
#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#ifndef _DARWIN_C_SOURCE
#define _DARWIN_C_SOURCE
#endif
#endif

#include "libc.h"
#include "snello.h"
#include "system.h"

// SN_ASSUME states a fact of the code that clang's static analyzer
// cannot see for itself, for the analyzer to take as true; every build
// compiles it to nothing. Each use says why the fact holds.
#if defined(__clang_analyzer__)
#define SN_ASSUME(fact)                                                                                                \
    do {                                                                                                               \
        if (!(fact)) {                                                                                                 \
            __builtin_unreachable();                                                                                   \
        }                                                                                                              \
    } while (0)
#else
#define SN_ASSUME(fact) ((void)0)
#endif

// sn_memcpy, sn_memmove, sn_memset, sn_memcmp and sn_memchr are the C
// library's functions over memory for a length that may be zero: C11
// asks their pointers to be valid even then, and the C library declares
// them never null, which the optimizer may rely on, while the pointer of
// an empty string or slice is NULL. Given no bytes, each does nothing,
// as the function would have. sn_memchr gives a const pointer, as a C
// library that keeps the qualifier of what it searches declares memchr
// to. The runtime's files call the functions through these alone;
// memory.c defines the functions themselves.
static inline void *sn_memcpy(void *restrict to, const void *restrict from, size_t n) {
    return n == 0 ? to : memcpy(to, from, n);
}

static inline void *sn_memmove(void *to, const void *from, size_t n) { return n == 0 ? to : memmove(to, from, n); }

static inline void *sn_memset(void *to, int value, size_t n) { return n == 0 ? to : memset(to, value, n); }

static inline int sn_memcmp(const void *a, const void *b, size_t n) { return n == 0 ? 0 : memcmp(a, b, n); }

static inline const void *sn_memchr(const void *from, int value, size_t n) {
    return n == 0 ? NULL : memchr(from, value, n);
}

// SN_HELD marks a function of the runtime that holds a lock, reads the
// thread's own state, or switches: it is written into no caller and
// into a text section of its own, sn_held, so that it is never part of
// the code a task may be interrupted in, the program's own (snello.h,
// SN_OPEN_CODE). The runtime as it is compiled is outside that code,
// every function of it; an optimizing link writes the functions a
// program calls into the program's own, where a task may be taken off
// its worker in the middle of one and resumed on another thread, and a
// function that is marked is never among them, so the task holds
// nothing of the thread it left (sched.c).
// SN_HELD_STATIC marks a static function of a file whose functions are
// held: it goes in the section too when the compiler keeps it a
// function of its own rather than writing it into its callers, so that
// no path of a held function runs outside the section. An ELF section
// of either kind is named with a dot before it: a linker's optimizer
// keeps every function of a section whose name a C program could
// write, since the linker gives such a section marks a program may
// name, and a function written into its callers would stay in the
// program beside them.
// A held function that code outside the section reaches is external,
// never static: ThinLTO imports into the program no function that
// calls a static function placed in a section of its own, so a static
// one would keep its unheld caller a call too (sn_guard_at's
// sn_guard_room).
#if defined(__APPLE__)
#define SN_HELD_STATIC __attribute__((section("__TEXT,__sn_held,regular,pure_instructions")))
#elif defined(_WIN32)
#define SN_HELD_STATIC __attribute__((section(".text$sn_held_m")))
#else
#define SN_HELD_STATIC __attribute__((section(".sn_held")))
#endif
#define SN_HELD __attribute__((noinline)) SN_HELD_STATIC

// SN_BLOCKING, the first line of a function of the held section that may
// wait in a call of the system, announces the wait to the scheduler:
// sn_block_begin there, and sn_block_end as the function returns,
// whichever return it takes, after its value is made. The function
// parks nowhere, so its task stays on its thread from the one to the
// other; a function that calls another that announces is counted once.
static inline void sn_block_cleanup(int *unused) {
    (void)unused;
    sn_block_end();
}

#define SN_BLOCKING __attribute__((cleanup(sn_block_cleanup), unused)) int sn_blocking_ = (sn_block_begin(), 0)

#include <stdatomic.h>

// SN_CACHE_LINE is the widest cache line of the processors the runtime
// runs on, Apple's arm64 cores', which data written by one thread and
// read by others is aligned to so that it shares a line with nothing
// else.
#define SN_CACHE_LINE 128

// The most one read or write asks of the system: Darwin refuses a
// count past INT_MAX, so a larger buffer is read or written in turns.
#define SN_IO_MAX ((size_t)1 << 30)

// A handoff is how a wake reaches a task from a thread that holds no
// lock the task takes after its wait: a timer that fires, the poller's
// thread, a resolver's. Such a waker finds the task in a word and takes
// it out, and the task may then go on without parking, after a wake
// kept from an earlier wait or a look at a flag the waker set first,
// end, and be freed, while the waker has yet to wake it. So the waker
// wakes through the handoff, which says waking before the wake reads
// the task and woken once nothing of the task is read but to queue a
// task claimed, which is runnable and running nowhere and cannot be
// freed; and a task a waker took out leaves its wait only once the
// handoff says woken, parking while it is open and spinning the few
// instructions it says waking. A handoff starts open, and the task
// opens it again before it next puts itself where a waker finds it.
typedef _Atomic int sn_handoff;
enum { SN_HANDOFF_OPEN = 0, SN_HANDOFF_WAKING = 1, SN_HANDOFF_WOKEN = 2 };

// A task waiting on a channel is a waiter on the channel's queue of
// senders or of receivers: the task, and the value it sends or the
// place it receives into. An operation that finds a waiter does its
// half for it, copying the value straight from the sender or into the
// receiver, and wakes that one task, which has nothing left to do; a
// close wakes every waiter, each to learn it got nothing. A select
// waits on all its channels at once, one waiter a case, and the first
// operation to take one of them takes the select: the waiters share a
// state the taking operation claims with one compare-and-swap, and a
// waiter of a select already taken is dropped when another operation
// meets it. Waiters live in the frame of the wait; the operation that
// takes one writes everything it has to say into it and then wakes its
// task through the wait's handoff, which says woken only once the waker
// has claimed the task and reads nothing of it any more, so the woken
// task's frame may end as soon as the handoff says woken, and the waker
// never reaches a task that has ended.
typedef struct {
    _Atomic int claimed; // 0 until an operation takes the wait
    sn_handoff done;     // open until that operation is done with the waiter and its task
    int fired;           // the case it took, for a select
} sn_wait_state;

typedef struct sn_waiter {
    sn_task *t;
    void *elem; // the value sent, or the place to receive into; a lock's waiter's frame
    sn_wait_state *ws;
    int index;    // the case, for a select
    bool success; // a value moved, or a lock's word handed over; false when a close woke the waiter
    bool queued;
    struct sn_waiter *prev;
    struct sn_waiter *next;
} sn_waiter;

typedef struct {
    sn_waiter *head;
    sn_waiter *tail;
} sn_waitq;

// sn_qlock is the lock over the queues of a channel or of a lock. It is
// held for a few instructions, by tasks on every worker at once when
// many send to one channel, and never across a park, so the thread that
// takes it is the one that gives it back. It is one word of three
// states: free, held, and held with contenders perhaps asleep on it. A
// contender that finds it held spins for it, a few rounds of pauses and
// one yield of its processor, while no one sleeps on it, and otherwise
// marks it slept on and sleeps on the word through the system's wait on
// an address, a futex; a holder giving a lock marked slept on back
// wakes one sleeper, and the sleeper that takes the lock marks it slept
// on again, since others may sleep behind it. The system's own locks
// were measured against it: they put every contender but one to sleep
// at once and hand the lock off through the kernel, which eight tasks
// sending to one channel spent three times the program's run in. This
// is the futex mutex the lock of the sync package is built from too.
enum { SN_LOCK_FREE = 0, SN_LOCK_HELD = 1, SN_LOCK_SLEPT_ON = 2 };

typedef struct {
    _Atomic uint32_t state;
} sn_qlock;

static inline void sn_qlock_init(sn_qlock *l) { atomic_init(&l->state, SN_LOCK_FREE); }

static inline void sn_qlock_free(sn_qlock *l) { (void)l; }

// sn_qlock_contended takes a lock found held, and sn_qlock_wake wakes a
// sleeper of a lock given back; snello.c's. sn_word_wait sleeps the
// thread while the word holds v, and sn_word_wake wakes one thread
// asleep on the word: what the lock and an idle worker sleep through.
void sn_qlock_contended(sn_qlock *l);
void sn_qlock_wake(sn_qlock *l);
void sn_word_wait(_Atomic uint32_t *w, uint32_t v);
void sn_word_wake(_Atomic uint32_t *w);

static inline void sn_qlock_take(sn_qlock *l) {
    uint32_t free = SN_LOCK_FREE;
    if (!atomic_compare_exchange_strong_explicit(&l->state, &free, SN_LOCK_HELD, memory_order_acquire,
                                                 memory_order_relaxed)) {
        sn_qlock_contended(l);
    }
}

static inline void sn_qlock_give(sn_qlock *l) {
    if (atomic_exchange_explicit(&l->state, SN_LOCK_FREE, memory_order_release) == SN_LOCK_SLEPT_ON) {
        sn_qlock_wake(l);
    }
}

// An sn_event is the park the sync package's waits are built on, one
// in each task's record, since a task waits in one place at a time:
// the task parks on it until another sets it, a set with no task parked
// kept for the task about to park. A kept set ends the task's next wait
// at once, whatever it waits for, so a wait the package takes back
// after a set it did not consume takes that set itself, as the queue's
// withdraw does. The event is in the record its task may end and free
// once woken, so a waker gives its lock back before it finishes the
// wake. The queue of waiters, its order and what a wake means are the
// package's, in Snello (sync.c).
typedef struct {
    sn_qlock mu;
    bool set;   // a wake the task has not taken yet
    sn_waitq q; // the task, while parked on it
} sn_event;

// sn_task_event returns the event of the task t; sched.c's.
sn_event *sn_task_event(sn_task *t);

// sn_task_stack_holds reports whether the address a is on a stack of
// the task t, its own or the one a panic moved it to, or for the main
// task the main thread's; sched.c's, for the deadlock check of sync.c.
bool sn_task_stack_holds(sn_task *t, uintptr_t a);

// sn_main_stack sets the main thread's stack's top, and its least
// address where the system says it as the program starts, 0 where it
// is worked out when needed; snello.c's sn_init calls it.
void sn_main_stack(uintptr_t low, uintptr_t top);

// An sn_once is a setup run once, the first time sn_once_call is called
// on it, the other callers sleeping on its word until it has run. It is
// the runtime's own, on the wait on a word, rather than the system's
// once, which calls the setup through a pointer: sn_once_call is a
// macro, so that it calls f by name where it is written, whatever the
// optimization, a call the stack analysis follows into f from a task's
// code. Its word goes from new to running, to waited on once a caller
// sleeps, and to done. A setup that panics leaves its once running and
// its other callers asleep, as a system's once leaves them; the
// runtime's setups panic only when the memory runs out.
enum { SN_ONCE_NEW = 0, SN_ONCE_RUNNING = 1, SN_ONCE_WAITED = 2, SN_ONCE_DONE = 3 };

typedef struct {
    _Atomic uint32_t state;
} sn_once;

#define SN_ONCE_INIT { SN_ONCE_NEW }

// sn_once_begin claims the setup for the caller, or sleeps until it has
// run; sn_once_end marks it run, waking the sleepers; snello.c's.
bool sn_once_begin(sn_once *o);
void sn_once_end(sn_once *o);

#define sn_once_call(o, f)                                                                                             \
    do {                                                                                                               \
        if (atomic_load_explicit(&(o)->state, memory_order_acquire) != SN_ONCE_DONE && sn_once_begin(o)) {             \
            f();                                                                                                       \
            sn_once_end(o);                                                                                            \
        }                                                                                                              \
    } while (0)

// sn_spin_hint tells the core a loop is waiting on memory.
static inline void sn_spin_hint(void) {
#if defined(__aarch64__)
    __asm__ volatile("yield");
#elif defined(__x86_64__)
    __asm__ volatile("pause");
#endif
}

#ifdef SN_DEBUG
void sn_rand_key(const uint8_t seed[32]);
extern bool sn_rand_no_system;
#endif

// sn_digit_pairs is 00 to 99, two digits each, one after another: what
// a number is written from two digits at a time.
extern const char sn_digit_pairs[201];

// sn_slice_grow makes room in s for at least need elements of size
// bytes, doubling, as Push amortizes to constant time.
void sn_slice_grow(sn_slice *s, int64_t need, size_t size);

// sn_copy_piece copies the n bytes at src to dst, which do not overlap:
// a piece of at most sixteen bytes, as the pieces a text is built from
// are, by two loads and two stores that overlap each other, since a
// call of memcpy costs more than copying a short piece does; a longer
// piece by memcpy.
static inline void sn_copy_piece(uint8_t *dst, const uint8_t *src, size_t n) {
    if (n > 16) {
        sn_memcpy(dst, src, n);
    } else if (n >= 8) {
        uint64_t head, tail;
        sn_memcpy(&head, src, 8);
        sn_memcpy(&tail, src + n - 8, 8);
        sn_memcpy(dst, &head, 8);
        sn_memcpy(dst + n - 8, &tail, 8);
    } else if (n >= 4) {
        uint32_t head, tail;
        sn_memcpy(&head, src, 4);
        sn_memcpy(&tail, src + n - 4, 4);
        sn_memcpy(dst, &head, 4);
        sn_memcpy(dst + n - 4, &tail, 4);
    } else {
        for (size_t i = 0; i < n; i++) {
            dst[i] = src[i];
        }
    }
}

// sn_format_uint writes u's decimal digits ending at end and returns
// where they begin.
char *sn_format_uint(uint64_t u, char *end);

// sn_fault_call makes the context a fault's handler was given, a
// ucontext_t on Linux and macOS and a CONTEXT on Windows, call
// fn(arg, pc, fp) when it goes on, pc and fp where the fault stopped,
// for a trace from there. On Linux and macOS the call is on the
// scheduler's stack where the fault is on a task's small stack, whose
// bound the compiler proved for the task's own code alone, as a call
// into the C library is moved there, and in place below the red zone
// anywhere else; it reports false, the context left as it was, when
// there is no scheduler's stack to land on. On Windows the call is in
// place, every task of a program that maps a file having a guarded
// stack, and on x64 fp is the fault's registers as sn_setjmp_regs keeps
// a thread's, which its trace is unwound from (sched.c).
typedef void (*sn_fault_landing)(uintptr_t arg, uintptr_t pc, uintptr_t fp);
bool sn_fault_call(void *context, sn_fault_landing fn, uintptr_t arg);

// The files os.MapFile mapped and has not unmapped, which a fault on a
// mapped page is looked up in (os.c). sn_mapping_add records the
// mapping of len bytes at base of the file at name, and
// sn_mapping_remove frees the record of the one at base before it is
// unmapped. sn_mapping_has reports whether at is a byte of a live
// mapping: a fault's handler calls it, and it takes no lock and calls
// nothing. sn_mappings_lock and sn_mappings_unlock hold the lock the
// records' names are read under, which a system's file takes to set
// its handler of a fault once.
void sn_mapping_add(uintptr_t base, size_t len, sn_string name);
void sn_mapping_remove(uintptr_t base);
bool sn_mapping_has(uintptr_t at);
void sn_mappings_lock(void);
void sn_mappings_unlock(void);

// sn_mapping_past_end reports whether the file at name holds byte no
// more, by its size now: whether it was cut short (each system's file).
bool sn_mapping_past_end(sn_string name, uint64_t byte);

// sn_mapping_fault ends the program where a read of a mapped page of a
// file faulted, at, with the trace from pc and fp, as sn_fault_call has
// the faulting thread call it (os.c).
_Noreturn void sn_mapping_fault(uintptr_t at, uintptr_t pc, uintptr_t fp);

// sn_write_fd writes every byte of p to fd and returns how many it
// wrote, all of len or fewer with errno saying why.
int64_t sn_write_fd(int fd, const uint8_t *p, int64_t len);
int64_t sn_write_out(int fd, const uint8_t *p, int64_t len); // sn_write_fd, announced

// sn_next_random is the calling thread's next random number.
uint64_t sn_next_random(void);

// sn_cores is the number of processors the program may run on, which
// the scheduler starts a worker per and os.Cores reports. sched.c's.
int64_t sn_cores(void);

// sn_alloc_note counts a block of n bytes that sn_alloc gives out, in a
// release build and a debug build alike, and sn_alloc_counts adds up
// the blocks and the bytes given out so far, for a benchmark's
// allocations per operation. alloc.c's, which keeps the counts by
// thread.
void sn_alloc_note(size_t n);
void sn_alloc_counts(int64_t *blocks, int64_t *bytes);
int64_t sn_alloc_lines(void); // how many lines of counts the threads have, for a test

// sn_task_places returns the running task's slots for the place of a
// test's call: the file and line of a testing.Log, the file, line and
// text of an expect call, and that call's parts, owned. sched.c's,
// filled and read by testing.c, the parts freed with the task.
enum { SN_PLACE_LINE, SN_PLACE_CALL, SN_PLACE_PARTS };
sn_string *sn_task_places(void);

// sn_task_place_hold returns how many calls of a test's helper the
// running task is inside: while one is, the place of a call is the
// outermost helper call's, held. sched.c's, a mark putting it back as
// it was when a panic unwinds to the mark.
int32_t *sn_task_place_hold(void);

// The timers, timer.c's. A deadline is where a timer of the runtime's
// own is kept: the timer, made the first time the deadline is armed and
// kept for every arming after, in a wheel or not as its own level says,
// so that a deadline set again and again, a socket's for each request,
// allocates once; and the wheel it goes in, the index and one of the
// worker's that first armed it, 0 before. sn_deadline_arm calls fire(arg)
// d nanoseconds from now, on whichever thread fires the timer, and
// arming it again moves it; sn_deadline_disarm takes it out, and once
// that returns, fire is not running and will not run, the timer kept;
// sn_deadline_release frees the timer, as what holds the deadline is
// freed. The counted pair arms a timer of a block of its own, armed once
// and freed as it fires or is disarmed, a scope's. A deadline starts as
// all zero.
typedef struct {
    void *timer;
    _Atomic int32_t home;
} sn_deadline;

void sn_deadline_arm(sn_deadline *at, int64_t d, void (*fire)(void *), void *arg);
void sn_deadline_arm_counted(sn_deadline *at, int64_t d, void (*fire)(void *), void *arg);
bool sn_deadline_disarm(sn_deadline *at);
bool sn_deadline_disarm_counted(sn_deadline *at);
void sn_deadline_free(sn_deadline *at);

// sn_deadline_release frees the timer a deadline keeps, disarmed first
// when it is in a wheel, as what holds the deadline is freed: by the one
// task that arms it, a lookup's, or as the program ends, a socket's
// slot's, whose wheel a new socket of the number may have let go. A
// deadline never armed costs a test.
static inline void sn_deadline_release(sn_deadline *at) {
    if (at->timer != NULL) {
        sn_deadline_free(at);
    }
}

// What the scheduler asks of the timers: a wheel per worker made before
// any thread but the first runs, the earliest deadline any wheel holds
// and one wheel's, firing what is due at now, on the calling thread, at
// every wheel or at one worker's, and how many timers have yet to wake
// what they wake.
void sn_timers_start(int64_t nworkers, int64_t most);
void sn_timers_add(void);
int64_t sn_timers_next(void);
int64_t sn_timers_next_of(int64_t worker);
bool sn_timers_fire(int64_t now);
bool sn_timers_fire_own(int64_t worker, int64_t now);
int64_t sn_timers_pending(void);

// What the timers ask of the scheduler, sched.c's: the workers started,
// the index of the current thread's worker, a wake in two halves (a
// parked task claimed, which the claimer alone may then queue, so that
// a timer's lock is held across no queue), a look by the idle workers
// at whether any task can still be woken, and someone to wake for a
// timer started at when, ahead from now: now, or, for a task that parks
// on its own timer, once its worker is on its way to its next task; and
// for a timer far ahead while a worker runs, once it is near.
void sn_sched_start(void);
int64_t sn_worker_index(void);
int64_t sn_sched_workers(void);            // how many workers run tasks, settled before the first task runs
int64_t sn_sched_runners(void);            // how many threads run workers or wait to, for a test
int64_t sn_sched_hurried(void);            // how many times a call put the monitor into its quick looks, for a test
int64_t sn_sched_told(void);               // how many times a worker was woken to keep time for a deadline, for a test
int64_t sn_sched_kept_until(void);         // the time the keeper wakes at, the greatest when none keeps and the least
                                           // while one is being woken, for a test
void sn_sched_set_worker_idle(int64_t ms); // how long a runner waits for a worker before it ends, for a test
void sn_alloc_thread_end(void);            // gives the ending thread's cache of blocks back; see alloc.c
int64_t sn_sched_preempted(void);          // how many times a task was taken off its worker, for a test
int64_t sn_sched_stepped(void);            // how many times a task stepped aside for the task it woke, for a test
int64_t sn_sched_queued(void);             // how many tasks wait on the queues, for a test
int64_t sn_sched_stacks(void);             // how many small stacks were cut from their blocks, for a test
bool sn_wake_claim(sn_task *t);
void sn_wake_queue(sn_task *t);

// sn_wake_and_step_aside queues the task t a claim returned into the
// running task's worker's next slot and has the running task step aside
// for it, as a lock handed to a waiter needs; sched.c's.
void sn_wake_and_step_aside(sn_task *t);

// sn_queue_claimed queues the task a claim returned, once the lock the
// claim was made under is let go, and nothing for NULL, the wake that
// a running task consumes at its park.
static inline void sn_queue_claimed(sn_task *t) {
    if (t != NULL) {
        sn_wake_queue(t);
    }
}
void sn_sched_recheck(void);
void sn_sched_timer_set(int64_t when, int64_t ahead);
void sn_sched_owe(int64_t when);

// sn_handoff_wake wakes t through h, and sn_handoff_claim is its first
// half, the claim, which reports whether the caller is to queue t;
// sched.c's.
void sn_handoff_wake(sn_handoff *h, sn_task *t);
bool sn_handoff_claim(sn_handoff *h, sn_task *t);

// The sockets' poller, net.c's for the scheduler. No thread is kept for
// it: a worker that runs out of tasks looks at it without waiting, and
// the idle worker that keeps time waits in it too. sn_net_poller makes
// it once, as the scheduler starts, and returns its descriptor, which
// is readable while it holds events, or -1 when it cannot be made.
// sn_net_waiting is how many tasks wait on a socket: no one looks while
// none does. sn_net_poll takes the events the poller holds, at most
// SN_POLL_EVENTS, without waiting, and stores the tasks they made
// runnable in woke, at most twice as many, returning how many, and in
// taken how many tasks it took out of their sockets' words, whose wakes
// the caller counts kept with sn_net_kept once those in woke are queued
// or running.
enum { SN_POLL_EVENTS = 64 };
int sn_net_poller(void);

// The poller for a pipe's end and a child, process.c's: sn_net_watch
// registers a descriptor for the directions in dirs, SN_WATCH_READ,
// SN_WATCH_WRITE or both, and returns the system's error number;
// sn_net_wait_fd parks the running task until the descriptor may be
// ready for the direction, returning 0, or the code of a cancel or a
// deadline as a socket's wait does; sn_net_unwatch forgets a descriptor
// being closed. On macOS and Windows a child's exit readies a record of
// its own, with no descriptor: sn_net_watch_proc makes it, NULL when
// the poller cannot be made, sn_net_wait_proc waits on it, on macOS
// sn_net_ready_proc readies it from the signal thread at a SIGCHLD, as
// the poller readies a socket's, and sn_net_unwatch_proc lets it go,
// kept for the next child, since on Windows an exit's completion may
// still be on its way to a worker.
enum { SN_WATCH_READ = 1, SN_WATCH_WRITE = 2 };
int sn_net_watch(int fd, int dirs);
int sn_net_wait_fd(int fd, bool write);
void sn_net_unwatch(int fd);
#if defined(__APPLE__) || defined(_WIN32)
void *sn_net_watch_proc(int64_t pid);
int sn_net_wait_proc(void *pd);
void sn_net_unwatch_proc(void *pd);
void sn_net_ready_proc(void *pd);
#endif
#if defined(_WIN32)
// A pipe's end on Windows is bound to the port, sn_net_watch_handle,
// and each read or write of it is one overlapped operation, an op
// record whose completion the port posts under SN_KEY_PIPE:
// sn_net_pipe_op makes one, sn_net_pipe_overlapped is its OVERLAPPED
// for the system's call, sn_net_wait_op parks until the completion, or
// returns a cancel's code, after which sn_net_wait_op_done parks until
// the completion comes whatever the scope, since the system holds the
// buffer until then; sn_net_pipe_op_free frees the record.
int sn_net_watch_handle(void *h);
void *sn_net_pipe_op(void);
void *sn_net_pipe_overlapped(void *op);
int sn_net_wait_op(void *op);
void sn_net_wait_op_done(void *op);
void sn_net_pipe_op_free(void *op);
#endif
int64_t sn_net_waiting(void);
int sn_net_poll(sn_task **woke, int *taken);
int64_t sn_os_readExecutable(
    sn_string *out); // os.c, os_windows.c: the path of the program's file, for os.Executable's one read
void sn_net_kept(int64_t taken);
void sn_handoff_wait(sn_handoff *h);

// A panic's trace, trace.c's. SN_TRACE_FRAMES is the most frames a
// walk keeps, and SN_TRACE_LINE_ROOM the most a line of a trace takes,
// a name, " at ", a file, a colon, a line number and a newline, a
// longer one cut. A region of stack is [low, high). sn_trace_fill
// walks the frame pointers from fp, within the regions when any are
// given, into the thread's own buffer and reports how many frames it
// kept, after the pc where a fault stopped when pc is not zero;
// sn_trace_write writes them to the standard error stream, a
// line a frame, under the lock the caller holds, and empties the
// buffer; sn_trace_copy copies the buffer's frames into into, which
// holds SN_TRACE_FRAMES, and reports how many, for a task that keeps
// its panic's trace for a test's runner; sn_trace_each gives the chain
// of each of n walked frames to line; sn_trace_line writes one line.
enum { SN_TRACE_FRAMES = 128, SN_TRACE_LINE_ROOM = 512 };

typedef struct {
    const void *low, *high;
} sn_stack_region;

int sn_trace_fill(uintptr_t pc, void *fp, const sn_stack_region *regions, int n);

#if defined(_WIN32) && defined(__x86_64__)
// sn_trace_unwind fills the thread's buffer with the frames above the
// function whose registers regs holds, as sn_setjmp_regs saved them in
// sn_panic, through the system's unwinder, and reports how many it
// kept: Windows' x64 convention puts a function's frame pointer
// anywhere in its frame, so the chain of saved frame pointers
// sn_trace_fill follows is not there, and the image's unwind data says
// where each frame's return address is. A pc other than zero is where a
// fault stopped, kept first, regs then being the fault's. It runs on the
// panic's stack, which has room for the unwinder, where a task's small
// stack has not.
int sn_trace_unwind(const uint64_t *regs, uintptr_t pc);

// SN_TRACE_REGS is how many words sn_setjmp_regs keeps, and
// sn_trace_fault_regs keeps those of the context c, a fault's, in the
// thread's own words and returns them, for sn_trace_unwind to start
// from where the fault stopped.
enum { SN_TRACE_REGS = 10 };
uint64_t *sn_trace_fault_regs(const CONTEXT *c);
#endif
void sn_trace_write(void);
int sn_trace_copy(uintptr_t *into);
void sn_trace_each(const uintptr_t *walked, int n,
                   void (*line)(void *ctx, const char *name, const char *file, int32_t at), void *ctx);
int sn_trace_line(char *line, size_t room, const char *name, const char *file, int32_t at);
const uintptr_t *sn_task_trace(int *n); // sched.c: the running task's kept frames

// sn_debugger_table is what a debug build publishes, as sn_debugger,
// for a debugger's script to list the program's tasks with
// (snello.py's tasks command, and snello.js's), so that the script
// holds no layout of the runtime's: the address of the list of every
// task whose record is still held, newest first, which the runtime
// links each task onto as it is made and unlinks it from as its
// record is freed; where a task's record holds its link on that list,
// its saved context, its state and the function it runs; where a
// saved context holds the frame pointer and the return address, from
// which its frames are walked, and how far above it the switch's
// caller resumes, the stack pointer a debugger unwinds the caller's
// frame from; the most a task's frames span; and the values of the
// states. The order is the script's.
typedef struct {
    const void *tasks;
    int32_t next, sp, state, run, saved_fp, saved_pc, resumed_sp, stack_room;
    int32_t running, runnable, parking, parked, done, woken;
} sn_debugger_table;

#ifdef SN_DEBUG
extern const sn_debugger_table sn_debugger;
#endif

// sn_chan_drop_untimed, chan.c's for timer.c, takes one handle of a
// channel with no timer in a wheel away, and frees the channel with the
// last: the handle a timer held, once the timer is out of its wheel.
void sn_chan_drop_untimed(sn_chan *c, int dir);

// sn_chan_given finishes the giving up of a handle of direction dir,
// the count having been before: the end of the channel for its kind
// when it was the last, and the freeing when it was the last of all.
// For sn_timer_abandon, which takes the count down under the wheel's
// lock and finishes once it has let the wheel go; chan.c's.
void sn_chan_given(sn_chan *c, int dir, int64_t before);

// sn_chan_home is where the channel records the wheel its timers go in,
// for timer.c; chan.c's.
_Atomic int32_t *sn_chan_home(sn_chan *c);

// sn_task_waits records that the task t, the running one, waits on
// the channel c in direction dir, or on none for NULL, for the
// deadlock report; sched.c's for chan.c.
void sn_task_waits(sn_task *t, sn_chan *c, int dir);

// sn_chan_report writes, for the deadlock report, what a task waiting
// on c in direction dir waits for: where the channel was made, the
// handles that remain on it and the tasks waiting on it; chan.c's for
// sched.c.
void sn_chan_report(sn_chan *c, int dir);

// The queues of waiters: sn_enqueue adds w at the tail of q,
// sn_enqueue_after right after the waiter at, or at the head for NULL,
// and sn_remove_waiter takes it out
// wherever it is; sn_dequeue takes the
// first waiter whose wait is still open and claims it; sn_finish_wait
// ends a wait sn_dequeue took and claims its task's wake, returning the
// task for the caller to queue with sn_wake_queue once it has let the
// lock go, or NULL when the task consumes the wake at its park;
// sn_await_wait parks until an operation has finished the wait.
void sn_enqueue(sn_waitq *q, sn_waiter *w);
void sn_enqueue_after(sn_waitq *q, sn_waiter *at, sn_waiter *w);
void sn_remove_waiter(sn_waitq *q, sn_waiter *w);
sn_waiter *sn_dequeue(sn_waitq *q);
sn_task *sn_finish_wait(sn_waiter *w, bool success);
void sn_await_wait(sn_wait_state *ws);

// sn_await_cancellable is sn_await_wait for a wait a cancel may end,
// sched.c's: it reports true once an operation has finished the wait,
// and false when the task's scope was cancelled first and the task took
// the wait back with the claim an operation would make, so that no
// operation can take it after; the caller then takes its waiters off
// their queues.
bool sn_await_cancellable(sn_task *t, sn_wait_state *ws);

// sn_handoff_cancellable is sn_handoff_wait for the task t, the running
// one, until its scope is cancelled: false then, while the handoff is
// still open, for the caller to take its wait back; sched.c's.
bool sn_handoff_cancellable(sn_handoff *h, sn_task *t);

// A scope is a region of a program's work cancelled together, with a
// deadline or none: scope.c's. A task is in one scope, or in none,
// which nothing cancels; a scope is under the one it was made in, and a
// task's own scope, made with its handle's channel when it is spawned
// for one, may be under a group's too. A cancel marks a scope and every
// scope under it and wakes their tasks; each wait that a cancel may end
// looks at the state of the task's scope when it wakes before its
// waker came, and takes the wait back. sn_task_scope is where a task
// keeps its scope, sched.c's: the scope and the task's neighbours among
// the scope's tasks.
enum { SN_SCOPE_LIVE = 0, SN_SCOPE_CANCELLED = 1, SN_SCOPE_TIMED_OUT = 2 };

// One side of a scope's place in the lists of the scopes above it:
// among the scopes under the one it was made in, and among the tasks'
// own scopes a group took in.
enum { SN_SCOPE_UNDER_PARENT = 0, SN_SCOPE_UNDER_GROUP = 1, SN_SCOPE_SIDES = 2 };

typedef struct sn_scope sn_scope;

struct sn_scope {
    _Atomic int64_t refs;
    _Atomic int state;                                     // SN_SCOPE_LIVE until a cancel or the deadline
    sn_qlock mu;                                           // over the lists of tasks and of the scopes under it
    sn_scope *_Atomic above[SN_SCOPE_SIDES];               // the group's is set by Add while other adds read it
    sn_scope *prev[SN_SCOPE_SIDES], *next[SN_SCOPE_SIDES]; // its neighbours in the lists of the scopes above
    sn_scope *below[SN_SCOPE_SIDES];                       // the scopes under it, made in it or taken in as a group
    sn_task *tasks;
    sn_scope *pending;      // the next scope a cancel that marked this one has still to walk into
    sn_chan *_Atomic first; // a group's: the handle channel of the first of its tasks to fail
    sn_deadline deadline;
    bool timed;
};

typedef struct {
    sn_scope *_Atomic scope; // written by an Add too, for a task spawned for a handle with no scope of its own yet
    sn_task *prev, *next;    // its place among the scope's tasks, while enlisted
    sn_chan *handle;         // a task spawned for a handle with no scope of its own yet: its handle's channel
    bool enlisted; // it is in the scope's list of tasks, which a cancel wakes: put there at its first wait that
    _Atomic bool enlisting; // set before the root's lock is taken to enlist, read by the group that takes the task
                            // a cancel may end, or by the Add that took it, since a task that never waits needs no wake
} sn_scope_link;

sn_scope_link *sn_task_scope(sn_task *t);

// sn_cancel_state is the state of the scope of the task t, the running
// one, or SN_SCOPE_LIVE in no scope; sn_cancel_wait_state is what a wait
// a cancel may end reads before it parks: it enlists the task in its
// scope first, if it is not yet, under the scope's lock, so that a
// cancel either finds the task in the list and wakes it or marked the
// scope before the task reads it here. Both are sched.c's, which reads
// the task's scope in its own record; sn_scope_enlist_self, scope.c's,
// is the enlisting.
int sn_cancel_state(sn_task *t);
int sn_cancel_wait_state(sn_task *t);
void sn_scope_enlist_self(sn_task *t, sn_scope *s);

// sn_root is the program's own scope, which every scope made in no
// scope is under and every task in no scope is in from its first wait a
// cancel may end; sn_scope_cancel_root cancels it, which an interrupt
// the program did not ask for does. Both scope.c's.
extern sn_scope sn_root;
void sn_scope_cancel_root(void);

// The signals, process.c's: sn_signals_start blocks the caught signals
// and starts the thread that waits for them, as the runtime starts and
// before any other thread, and sn_signals_finish ends a program a
// signal cancelled by that signal, once main has returned.
void sn_signals_start(void);
void sn_signals_finish(void);
#if defined(_WIN32)
// sn_signals_handled counts the console events handled, taken by a
// console read before it reads, and sn_signals_wait_handler waits, for
// a bounded moment, until the count has moved past seen: the handler
// the system runs for an interrupt that cut the read short has then
// done its work, and the read reads the program's state after it.
uint32_t sn_signals_handled(void);
void sn_signals_wait_handler(uint32_t seen);
#endif
// sn_signals_stop lets go of the runtime's end of every channel a Notify
// gave the program, for the debug build's count of what was released.
void sn_signals_stop(void);

// sn_net_timers_free frees the timers the sockets still open keep for
// their deadlines, as the program ends, net.c's.
void sn_net_timers_free(void);

// sn_sync_slotsFree frees the locks of the slot table a sync.Atomic of a
// lock form takes its lock from (sync.c), once no task runs.
void sn_sync_slotsFree(void);

// What the scheduler and the channels ask of the scopes. sn_scope_current
// is the scope the task t, the running one, starts tasks and scopes in:
// its own scope, made now for a task spawned for a handle that has none
// yet. sn_scope_inherit puts a task spawned as a statement in its
// spawner's scope, which the scheduler asks only of a spawner in one or
// spawned for a handle; sn_scope_own gives a task spawned for a handle,
// whose channel is done, its own scope, or the word that makes one when
// it is needed; sn_scope_ends is that task offering its result, ending;
// sn_scope_dropped is its handle channel freed; sn_scope_end takes a task
// that has ended out of its scope; sn_scope_release lets a hold of a
// scope go.
sn_scope *sn_scope_current(sn_task *t);
void sn_scope_inherit(sn_task *child, sn_task *parent);
void sn_scope_own(sn_chan *done, sn_task *child, sn_task *parent);
void sn_scope_ends(sn_chan *done);
void sn_scope_dropped(sn_chan *done);
void sn_scope_end(sn_task *t);
void sn_scope_release(sn_scope *s);

// sn_chan_word is the word of a task's handle channel that says where
// the task's own scope is, and sn_chan_failed its flag that the task
// failed, scope.c's to read and write; chan.c's.
_Atomic uintptr_t *sn_chan_word(sn_chan *c);
_Atomic bool *sn_chan_failed(sn_chan *c);

// Unicode's properties, as mkunicode.go numbers them in unicode.c: the
// general categories, the grapheme, word and sentence break properties
// and Indic_Conjunct_Break. Each list is in the generator's order, and
// the generator stops on a value it does not know.
enum {
    SN_GC_Cn,
    SN_GC_Lu,
    SN_GC_Ll,
    SN_GC_Lt,
    SN_GC_Lm,
    SN_GC_Lo,
    SN_GC_Mn,
    SN_GC_Mc,
    SN_GC_Me,
    SN_GC_Nd,
    SN_GC_Nl,
    SN_GC_No,
    SN_GC_Pc,
    SN_GC_Pd,
    SN_GC_Ps,
    SN_GC_Pe,
    SN_GC_Pi,
    SN_GC_Pf,
    SN_GC_Po,
    SN_GC_Sm,
    SN_GC_Sc,
    SN_GC_Sk,
    SN_GC_So,
    SN_GC_Zs,
    SN_GC_Zl,
    SN_GC_Zp,
    SN_GC_Cc,
    SN_GC_Cf,
    SN_GC_Cs,
    SN_GC_Co,
};

enum {
    SN_GCB_Other,
    SN_GCB_CR,
    SN_GCB_LF,
    SN_GCB_Control,
    SN_GCB_Extend,
    SN_GCB_ZWJ,
    SN_GCB_RI,
    SN_GCB_Prepend,
    SN_GCB_SpacingMark,
    SN_GCB_L,
    SN_GCB_V,
    SN_GCB_T,
    SN_GCB_LV,
    SN_GCB_LVT,
};

enum {
    SN_WB_Other,
    SN_WB_CR,
    SN_WB_LF,
    SN_WB_Newline,
    SN_WB_Extend,
    SN_WB_ZWJ,
    SN_WB_RI,
    SN_WB_Format,
    SN_WB_Katakana,
    SN_WB_Hebrew_Letter,
    SN_WB_ALetter,
    SN_WB_Single_Quote,
    SN_WB_Double_Quote,
    SN_WB_MidNumLet,
    SN_WB_MidLetter,
    SN_WB_MidNum,
    SN_WB_Numeric,
    SN_WB_ExtendNumLet,
    SN_WB_WSegSpace,
};

enum {
    SN_SB_Other,
    SN_SB_CR,
    SN_SB_LF,
    SN_SB_Extend,
    SN_SB_Sep,
    SN_SB_Format,
    SN_SB_Sp,
    SN_SB_Lower,
    SN_SB_Upper,
    SN_SB_OLetter,
    SN_SB_Numeric,
    SN_SB_ATerm,
    SN_SB_SContinue,
    SN_SB_STerm,
    SN_SB_Close,
};

enum { SN_INCB_None, SN_INCB_Linker, SN_INCB_Consonant, SN_INCB_Extend };

// The derived properties sn_uc_derived gives, as bits, and the
// normalization quick-check values sn_uc_quick gives that are not Yes.
enum {
    SN_UC_ALPHABETIC = 1 << 0,
    SN_UC_UPPERCASE = 1 << 1,
    SN_UC_LOWERCASE = 1 << 2,
    SN_UC_XID_START = 1 << 3,
    SN_UC_XID_CONTINUE = 1 << 4,
    SN_UC_EMOJI = 1 << 5,
};

enum {
    SN_QC_NFD_NO = 1 << 0,
    SN_QC_NFC_NO = 1 << 1,
    SN_QC_NFC_MAYBE = 1 << 2,
    SN_QC_NFKD_NO = 1 << 3,
    SN_QC_NFKC_NO = 1 << 4,
    SN_QC_NFKC_MAYBE = 1 << 5,
};

// The kinds of full mapping sn_uc_special reads.
enum { SN_UC_UPPER, SN_UC_LOWER, SN_UC_TITLE, SN_UC_FOLD };

// The tables of ranges sn_uc_range_count and sn_uc_range_at read, by
// the numbers package unicode's categoryTable and scriptTable give
// them.
enum { SN_UC_CATEGORIES, SN_UC_SCRIPTS };

// The lookups of unicode.c the hand-written algorithms read: the
// category and script of a rune, by number, and their names; a full
// mapping of SpecialCasing.txt or CaseFolding.txt into out, returning
// its length, or 0 when the simple mapping holds; the Cased and
// Case_Ignorable properties; the combining class; a decomposition,
// canonical alone unless compat, returning its length and setting out;
// the canonical composition of a pair, or -1; the break properties;
// and the length and an entry of the category and script tables, each
// entry a range of runes of one value, the runes of value 0 left out.
int sn_rune_category(int32_t r);
const char *sn_category_name(int c);
int sn_rune_script(int32_t r);
const char *sn_script_name(int s);
int sn_script_count(void);
const char *sn_script_code(int s);
int sn_uc_derived(int32_t r);
int sn_uc_quick(int32_t r);
int sn_uc_decimal(int32_t r);
bool sn_uc_numeric(int32_t r, int64_t *num, int32_t *den);
int32_t sn_rune_title(int32_t r);
int32_t sn_rune_fold(int32_t r);
int sn_uc_special(int kind, int32_t r, int32_t out[3]);
int sn_uc_special_entry(int kind, int32_t r, int64_t *entry);
int32_t sn_uc_special_rune(int kind, int64_t entry, int64_t i);
bool sn_uc_cased(int32_t r);
bool sn_uc_case_ignorable(int32_t r);
int sn_uc_ccc(int32_t r);
int sn_uc_decomp(int32_t r, bool compat, const int32_t **out);
int sn_uc_mapping(int32_t r, bool compat, int64_t *at);
int32_t sn_uc_mapped(int64_t at);
int32_t sn_uc_compose(int32_t a, int32_t b);
int sn_uc_gcb(int32_t r);
int sn_uc_wb(int32_t r);
int sn_uc_sb(int32_t r);
bool sn_uc_extpict(int32_t r);
int sn_uc_incb(int32_t r);
int64_t sn_uc_range_count(int64_t table);
int64_t sn_uc_range_at(int64_t table, int64_t at, int32_t *lo, int32_t *hi);

// What the net package's runtime calls return beside the system's error
// numbers, net.snello's codes: a host that is not an IP address but a
// name, a deadline or a timeout passed, a name with no address, a
// failure of the resolver's own, whose reason it stores, and a wait the
// task's scope cancelled.
enum {
    SN_NET_NOT_ADDRESS = -1,
    SN_NET_TIMED_OUT = -2,
    SN_NET_NO_SUCH_HOST = -3,
    SN_NET_RESOLVER_FAILED = -4,
    SN_NET_CANCELLED = -5
};

// sn_net_cancelled is the code of a wait the running task's scope ended:
// SN_NET_TIMED_OUT for a deadline that passed, SN_NET_CANCELLED for a
// cancel, and 0 while it has not; net.c's for lookup.c.
int sn_net_cancelled(void);

// sn_net_file_wait waits, parked, for a pipe, a FIFO, a socket or a
// terminal read through os to hold something, and sn_net_file_forget
// takes such a descriptor off the poller before it is closed; net.c's
// for os.c, on Linux and macOS.
int sn_net_file_wait(int fd);
void sn_net_file_forget(int fd);

// Addresses as text, lookup.c's, for the sockets of net.c: an IP
// address read into a socket address with its port, returning the
// address's length, 0 for a host that is not one, and a socket address
// printed with its port or without, as an owned string.
struct sockaddr;
struct sockaddr_storage;
int sn_net_parse(sn_string host, int64_t port, struct sockaddr_storage *addr);
sn_string sn_net_format(const struct sockaddr *addr, bool port);

// sn_errno_text is the text of an error number, the same on every
// system whatever its C library's wording, or NULL for a number it does
// not word; snello.c's.
const char *sn_errno_text(int code);

#if defined(_WIN32)
// On Windows the sockets' polls, the keeper's wake and its deadline all
// come through one completion port, net.c's, each packet with its key:
// sn_net_port is the port, made with the poller; sn_keeper_packet hands
// back to the keeper a packet of its own a worker took from the port
// while looking for the sockets' (sched.c); sn_winsock_start starts
// Winsock once, before the first socket or lookup, and reports whether
// it did.
enum { SN_KEY_POLL = 1, SN_KEY_WAKE = 2, SN_KEY_DEADLINE = 3, SN_KEY_CHILD = 4, SN_KEY_PIPE = 5 };

// The wait completion packets, sched.c's for process_windows.c: a
// packet made and associated with the port for a target handle, posted
// under key with context as its overlapped pointer when the target is
// signalled; and one cancelled and freed.
void *sn_wait_packet_make(void *target, uintptr_t key, void *context);
void sn_wait_packet_free(void *packet);

// sn_os_wide converts a string to UTF-16 in a block of the runtime's,
// NULL for one the system cannot be given; os_windows.c's.
wchar_t *sn_os_wide(sn_string s);
void *sn_net_port(void);
void sn_keeper_packet(uintptr_t key);
bool sn_winsock_start(void);

// sn_errno_of is the error number of a failure Windows reports by its
// own code, the one the same failure has on the other systems, which
// io.Kind and the messages read; os_windows.c's.
int sn_errno_of(unsigned long code);

// sn_os_env_system sets the variable key of the process's environment
// to value, or unsets it for NULL, so that the system's own calls that
// read it, the temporary directory's among them, see what Setenv and
// Unsetenv did; os_windows.c's.
void sn_os_env_system(sn_string key, const sn_string *value);

// A standard stream on a console is read and written as the console's
// own text, UTF-16, converted from and to Snello's UTF-8: sn_console
// reports whether the descriptor is such a stream, and sn_console_write
// writes len bytes to it, returning how many it took, all of them but
// on a failure, with errno set; sn_console_reset forgets what is known
// of a descriptor pointed elsewhere; os_windows.c's.
bool sn_console(int fd);
int64_t sn_console_write(int fd, const uint8_t *p, int64_t len);
void sn_console_reset(int fd);
#endif

// The bits of an os.FileMode: the permissions in the low nine, and a
// bit for each kind of file that is not a regular one.
#define SN_MODE_DIR       (UINT32_C(1) << 31)
#define SN_MODE_SYMLINK   (UINT32_C(1) << 27)
#define SN_MODE_DEVICE    (UINT32_C(1) << 26)
#define SN_MODE_PIPE      (UINT32_C(1) << 25)
#define SN_MODE_SOCKET    (UINT32_C(1) << 24)
#define SN_MODE_SETUID    (UINT32_C(1) << 23)
#define SN_MODE_SETGID    (UINT32_C(1) << 22)
#define SN_MODE_CHAR      (UINT32_C(1) << 21)
#define SN_MODE_STICKY    (UINT32_C(1) << 20)
#define SN_MODE_IRREGULAR (UINT32_C(1) << 19)
#define SN_MODE_TYPE                                                                                                   \
    (SN_MODE_DIR | SN_MODE_SYMLINK | SN_MODE_DEVICE | SN_MODE_PIPE | SN_MODE_SOCKET | SN_MODE_CHAR | SN_MODE_IRREGULAR)

// A task's small stack holds what the task's own code uses, the bound
// the analysis of the linked program proves, so that an idle task keeps
// a page or less. The runtime's slow paths that reach into the C library
// for a large frame, a block of the system's, an error's text, a clock's
// reading, never count against that bound: each is made where it is
// called when the stack has the room it needs below the stack pointer,
// or is no small stack, and on the stack of the scheduler that runs the
// task otherwise, below the frames the scheduler keeps there. The
// scheduler is stopped while its task runs, so its stack is free, and
// the C library neither parks nor runs Snello code, so the task leaves
// it only once the call returns. A call there never panics: a panic
// jumps to a mark on the task's own stack, from that stack, so a slow
// path that fails returns its failure for its caller to panic with.
//
// The small stacks are cut from one reservation of address space, in
// blocks of one size of stack each, every stack at a multiple of its
// size, so that the room below the stack pointer is read from the
// stack pointer alone, with no look at the thread's state: the
// reservation's start and size, and the size of each block's stacks as
// a shift. Without a reservation a block is a mapping of its own, and
// the room is asked of the running task.
enum { SN_SMALL_BLOCK_SHIFT = 20 }; // a block of small stacks is a megabyte

typedef struct {
    uint8_t *low;      // at a multiple of a block
    size_t size;       // of the reservation
    uint8_t *shift_of; // the size of each block's stacks, as a shift, by the block's number
} sn_small_stacks;

extern _Atomic(const sn_small_stacks *)
    sn_small;                           // NULL until the first small stack is cut, and when none could be made
extern _Atomic bool sn_small_scattered; // a block was mapped on its own
size_t sn_stack_room_scattered(uintptr_t sp);

// SN_ROOM_NONE is the room of a call that is made in place only off a
// small stack, and what sn_stack_room gives off one.
#define SN_ROOM_NONE SIZE_MAX

// sn_stack_pointer returns the stack pointer of the function it is
// written in.
static inline uintptr_t sn_stack_pointer(void) {
    uintptr_t sp;
#if defined(__aarch64__)
    __asm__ volatile("mov %0, sp" : "=r"(sp));
#else
    __asm__ volatile("movq %%rsp, %0" : "=r"(sp));
#endif
    return sp;
}

// sn_stack_room returns how much of the small stack the caller is on
// lies below its stack pointer, or SN_ROOM_NONE on no small stack. A
// debug build gives none on a small stack, so that every such call
// moves and the stack holds what the analysis bounded it at, which the
// build checks each task to; it checks the room it read against the
// running task's record first, so that every debug run holds the
// reservation's arithmetic.
#ifdef SN_DEBUG
void sn_stack_room_check(uintptr_t sp, size_t room);
#endif

static inline size_t sn_stack_room(void) {
    uintptr_t sp = sn_stack_pointer();
    const sn_small_stacks *r = atomic_load_explicit(&sn_small, memory_order_acquire);
    if (r != NULL) {
        size_t off = sp - (uintptr_t)r->low;
        if (off < r->size) {
            size_t room = sp & (((uintptr_t)1 << r->shift_of[off >> SN_SMALL_BLOCK_SHIFT]) - 1);
#ifdef SN_DEBUG
            sn_stack_room_check(sp, room);
            return 0;
#else
            return room;
#endif
        }
    }

    if (SN_UNLIKELY(atomic_load_explicit(&sn_small_scattered, memory_order_relaxed))) {
        return sn_stack_room_scattered(sp);
    }

    return SN_ROOM_NONE;
}

// sn_on_small_stack reports whether the caller is on a task's small
// stack, where no code of the C library runs.
static inline bool sn_on_small_stack(void) { return sn_stack_room() != SN_ROOM_NONE; }

// sn_small_top returns the top of the small stack the caller is on,
// below which its own words are, the task, the runner that runs it and
// where that runner's thread keeps errno, or 0 off a small stack of the
// reservation.
static inline uintptr_t sn_small_top(void) {
    uintptr_t sp = sn_stack_pointer();
    const sn_small_stacks *r = atomic_load_explicit(&sn_small, memory_order_acquire);
    if (r != NULL) {
        size_t off = sp - (uintptr_t)r->low;
        if (off < r->size) {
            return (sp | (((uintptr_t)1 << r->shift_of[off >> SN_SMALL_BLOCK_SHIFT]) - 1)) + 1;
        }
    }

    return 0;
}

// sn_small_place says where the caller is, for a call into the C
// library, with one look at the reservation: the top of its small stack
// there, 1 on a small stack outside the reservation, which exists only
// under a limit on the address space, and 0 on no small stack, where
// the call is made in place.
static inline uintptr_t sn_small_place(void) {
    uintptr_t top = sn_small_top();
    if (top != 0) {
        return top;
    }

    return SN_UNLIKELY(atomic_load_explicit(&sn_small_scattered, memory_order_relaxed)) &&
                   sn_stack_room_scattered(sn_stack_pointer()) != SN_ROOM_NONE
               ? 1
               : 0;
}

// sn_moved_call_at is sn_moved_call for a caller that has looked at its
// place, sn_small_place, and is on a small stack: the stack's words are
// read at the top it found, with no second look.
void *sn_moved_call_at(uintptr_t place, void *(*fn)(void *), void *arg);

// sn_moved_if_small calls fn(arg) on the scheduler's stack and reports
// true when the caller is on a small stack, and does nothing and
// reports false off one, where the caller makes its call in place: one
// look at the stack, shared by every function of the C library's layer,
// so that each of them is its operands packed and two calls.
bool sn_moved_if_small(void *(*fn)(void *), void *arg);

// SN_IN_PLACE_CHECK begins every function named sn_in_place_: a debug
// build ends the program if one is reached from a small stack, where
// the analysis of a task's stack trusts that none is.
#ifdef SN_DEBUG
void sn_in_place_check(void);
#define SN_IN_PLACE_CHECK() sn_in_place_check()
#else
#define SN_IN_PLACE_CHECK() ((void)0)
#endif

// The functions named sn_in_place_ are called only where the stack is no
// small stack, a guarded stack, a thread's own or the scheduler's: the
// analysis counts each at its own frame, as it does a move to another
// stack. sn_moved_call runs a function on the scheduler's stack, from a
// small stack. sn_errno_place is where the running task's errno is, the
// word of the thread that runs it, and sn_in_place_errno the C
// library's own answer for the calling thread. The calls into the C
// library are libc.c's, on every system.
int *sn_errno_place(void);
int *sn_in_place_errno(void);
void *sn_in_place_call(void *(*fn)(void *), void *arg);
void *sn_moved_call(void *(*fn)(void *), void *arg);

// sn_stack_room_read is sn_stack_room for the program's code, which
// reads the room before a call it makes in building a failure, the
// argument of an Err or a panic, and makes the call in place or through
// sn_cold_call, on the task's guarded stack, by what the analysis of the
// linked program wrote the call needs.
size_t sn_stack_room_read(void);
void *sn_cold_call(void *(*fn)(void *), void *arg);

// sn_on_guarded_stack reports whether the caller runs on the running
// task's guarded stack, where a cold call would begin again at the top,
// over the frames below it, and sn_guarded_stack_take takes that stack
// for the task when it has none, in place: for a caller on no small
// stack, a fault's landing, from which a cold call's own taking, a move
// to the scheduler's stack, would begin over the caller (sched.c).
bool sn_on_guarded_stack(void);
void sn_guarded_stack_take(void);

// SN_SYM is a symbol's name as the assembler spells it, and SN_TYPE
// marks one a function, which the ELF symbol table records and the
// Mach-O one does not: the trace of a panic reads the functions by
// their type, since an aarch64 ELF object marks its code and data with
// symbols of no type too.
// SN_HELD_SECTION puts the assembly of sched.c and secret.c in the
// runtime's held section, as SN_HELD does a function: a task is never
// preempted inside a switch, nor while its stack is erased.
#if defined(__APPLE__)
#define SN_HELD_SECTION ".section __TEXT,__sn_held,regular,pure_instructions"
#elif defined(_WIN32)
#define SN_HELD_SECTION ".section .text$sn_held_m,\"xr\""
#elif defined(__aarch64__)
#define SN_HELD_SECTION ".section .sn_held,\"ax\",%progbits"
#else
#define SN_HELD_SECTION ".section .sn_held,\"ax\",@progbits"
#endif

#if defined(__APPLE__)
#define SN_SYM(name)  "_" #name
#define SN_TYPE(name) ""
#elif defined(_WIN32)
#define SN_SYM(name)  #name
#define SN_TYPE(name) ".def " #name "\n.scl 2\n.type 32\n.endef\n" // an external function, in COFF's words
#elif defined(__aarch64__)
#define SN_SYM(name)  #name
#define SN_TYPE(name) ".type " #name ", %function\n"
#else
#define SN_SYM(name)  #name
#define SN_TYPE(name) ".type " #name ", @function\n"
#endif

// sn_secret_erase erases a stretch of a stack, from low to high, that no
// frame is in (secret.c).
void sn_secret_erase(uintptr_t low, uintptr_t high);

#if defined(__linux__)
// sn_secret_main_low returns how far down the main thread's stack is
// mapped, looking from an address in it (secret.c).
uintptr_t sn_secret_main_low(uintptr_t from);
#endif

// sn_on_scheduler_stack calls fn(arg), which calls into the C library,
// on the scheduler's stack from a small stack and in place off one, and
// returns what fn returns.
static inline void *sn_on_scheduler_stack(void *(*fn)(void *), void *arg) {
    uintptr_t place = sn_small_place();
    return place != 0 ? sn_moved_call_at(place, fn, arg) : sn_in_place_call(fn, arg);
}

// sn_time_mono_here reads the monotonic clock as sn_time_mono does,
// where it is called, for the scheduler's own code, which runs on the
// scheduler's stack or a thread's own and never on a task's small one,
// so that a look for work reads it with no look at the stack's room.
int64_t sn_time_mono_here(void);
int64_t sn_in_place_mono(void);
int64_t sn_moved_mono(void);

// sn_time_mono_on reads the monotonic clock in place when the caller
// found itself on no small stack, and on the scheduler's stack
// otherwise: for a loop that reads the clock many times on one stack,
// which looks once.
static inline int64_t sn_time_mono_on(bool in_place) { return in_place ? sn_in_place_mono() : sn_moved_mono(); }

// sn_panic_text and sn_panic_numbers panic as sn_panic does, with the
// message format makes of text, where it holds %s, or of the numbers,
// where it holds %lld, first then second, one of them or both: the
// message is written on the stack the panic moves to, so that no task's
// stack holds the C library's formatting.
_Noreturn void sn_panic_text(const char *format, const char *text) __attribute__((format(printf, 1, 0)));
_Noreturn void sn_panic_numbers(const char *format, int64_t first, int64_t second);

// sn_panic_at panics as sn_panic does, with the trace from pc and the
// frame fp, where a fault stopped, rather than from its own frame.
_Noreturn void sn_panic_at(sn_string msg, uintptr_t pc, void *fp);

// The flags of os.OpenFile, which are Snello's own numbers, the same on
// every system, where the system's own differ from one system to the
// next.
#define SN_O_WRONLY 1
#define SN_O_RDWR   2
#define SN_O_APPEND 8
#define SN_O_CREATE 64
#define SN_O_EXCL   128
#define SN_O_SYNC   256
#define SN_O_TRUNC  512

#endif
