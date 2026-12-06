// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

#define _POSIX_C_SOURCE 200809L
#define _DARWIN_C_SOURCE

#include "internal.h"

// Locks: one object serves the sync package's Mutex, RwLock and
// WaitGroup. The library holds a lock as an int, as it holds a file
// descriptor: the
// handle is the lock's address, never 0, since a handle comes only
// from the function that makes its lock.
//
// The lock held alone is a futex mutex: one word, 0 when free, and
// when held the address of a frame on the stack of the task that holds
// it, with lock_contended set when a task may be waiting. Taking a free
// lock is one compare-and-swap of 0 for the taker's frame, and giving
// it back one compare-and-swap of the frame for 0, with no other memory
// touched. A task finding it held spins a little, since a lock is
// usually held briefly, and then parks until the word is no longer
// marked, and giving back a marked lock wakes one of those that wait,
// or hands it to one, as below. The holder is known from
// the word, set by the same compare-and-swap that takes the lock, which
// the deadlock check below reads: no read of the thread is added to the
// fast path. It is mostly not fair: a task arriving as the lock is
// given back may take it ahead of one that waited, which keeps the lock
// busy instead of idle while a woken task is switched in. A woken task
// beaten to it goes back to the head of the queue and sets lock_handoff
// in the word: the next unlock hands the word to it, once, instead of
// letting any task take it. A waiter is thus beaten at most once after
// a wake, and the word changes hands without a race only when a waiter
// has lost one, so that a task holding the lock again and again between
// short sections keeps it without a switch otherwise.
//
// An RwLock adds a reader count over that: readers count themselves in
// with one atomic add, and a writer, once it holds the word, subtracts
// max_readers from the count, so that readers after it wait, and waits
// for the readers already in to leave, which the last of them signals.
// A writer waiting so holds back the readers that come after it, so
// that a stream of readers cannot keep a writer out for ever; a reader
// therefore must not take the lock again while it holds it. The waits
// are semaphores over the lock's queues.
typedef struct {
    _Atomic int64_t count; // units free
    _Atomic int64_t nwait; // tasks in, or on their way into, the queue
    sn_waitq q;
} semaphore;

typedef struct {
    _Atomic uintptr_t state;   // the futex mutex's word: 0, or the holder's frame and its marks
    bool rw;                   // an RwLock's, which counts readers
    _Atomic int64_t readers;   // readers in, less max_readers while a writer holds the word
    _Atomic int64_t departing; // readers a writer waits for
    sn_qlock mu;               // over the queues and the count
    sn_waitq lockq;            // tasks waiting for the word to be given back
    semaphore reading;         // readers waiting for a writer
    semaphore writing;         // the writer waiting for the readers before it
    int64_t count;             // the wait group's
    sn_waitq groupq;           // tasks waiting for the count to reach zero
} sn_lock;

static const int64_t max_readers = (int64_t)1 << 30;

// The marks of a held lock's word, in the low bits a frame's address
// leaves free, since both processors' calling conventions keep the
// stack, and the frame address with it, 16-byte aligned:
// lock_contended, a task may be waiting, and lock_handoff, a woken
// waiter was beaten to the lock and waits at the queue's head for the
// next unlock to hand it the word.
static const uintptr_t lock_contended = 2;
static const uintptr_t lock_handoff = 4;
static const uintptr_t lock_marks = lock_contended | lock_handoff;

// The slot locks a sync.Atomic of a lock form takes, by its address: how
// many, as a power of two, the shift that keeps that many bits of the
// hashed address, the golden ratio's word the address is spread by, and
// the table, whose locks are made on first use.
enum { slot_bits = 10, slot_locks = 1 << slot_bits, slot_shift = 64 - slot_bits };
static const uint64_t slot_spread = 0x9E3779B97F4A7C15ull;
static _Atomic(sn_lock *) slot_lock[slot_locks];

// What park_while found: the word handed to the task, the task woken to
// try again, or the word given back before it parked.
enum { park_handed, park_woken, park_none };

// The panic of a task waiting for a lock it holds through another
// handle.
static const char held_already[] = "deadlock: the task waits for a lock it holds";

#ifdef SN_DEBUG
// The panic of a cycle of tasks each waiting for a lock the next holds,
// which the checking build finds.
static const char cycle_of_locks[] =
    "deadlock: the task waits for a lock held by a task that waits, through a chain of "
    "tasks waiting for locks, for a lock this task holds";

// A lock wait the cycle check walks: a task parked on a lock's word,
// listed while it waits, its record on its own stack.
typedef struct lock_wait {
    sn_task *t;
    sn_lock *l;
    struct lock_wait *prev;
    struct lock_wait *next;
} lock_wait;

// The tasks parked on a lock's word, under waits_mu, and how many.
static sn_qlock waits_mu;
static lock_wait *lock_waits;
static int64_t nlock_waits;
#endif

SN_HELD_STATIC static sn_lock *new_lock(bool rw) {
    sn_lock *l = sn_alloc(sizeof *l);
    memset(l, 0, sizeof *l);
    l->rw = rw;
    sn_qlock_init(&l->mu);
    return l;
}

// The lock's memory is sn_alloc's, so a debug build reports a lock
// that nothing freed.
SN_HELD int64_t sn_sync_newLock(void) { return (int64_t)(intptr_t)new_lock(false); }

SN_HELD int64_t sn_sync_newRwLock(void) { return (int64_t)(intptr_t)new_lock(true); }

// sn_sync_freeLock frees the lock. The Mutex, RwLock or WaitGroup
// counter that frees its lock owns it, the last handle in a WaitGroup's
// case, so no task holds or waits on it by then.
SN_HELD void sn_sync_freeLock(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    sn_qlock_free(&l->mu);
    sn_free(l);
}

// A deadlock of locks is found as it forms. A task about to park on a
// lock it holds itself, taken again through another handle, finds its
// own frame in the lock's word and panics, in every build, at no cost
// to a lock taken or waited for otherwise. In the checking build a task
// about to park on a lock's word also lists itself, with the lock, and
// follows the chain: the
// lock's holder, by the stack that holds the frame in its word; the
// lock that holder is listed as waiting for; its holder; and so on. A
// chain that comes back to the task is a cycle no task of it can leave,
// since each holds what the next waits for, and the task panics instead
// of parking for ever; a chain that reaches a lock whose holder is not
// listed ends, since that holder runs and will give the lock back.
// The holder's word changes only by the compare-and-swap that takes the
// lock or by an unlock handing it to a waiter, so a chain never names a
// task that no longer holds its lock, and a listed task woken for its
// lock tries it again and parks again while its holder holds it. A
// task handed the word is still listed on that lock until it runs, so
// the chain may find it waiting for the lock it holds: that ends the
// chain, since the task runs and gives the lock back, and is never a
// cycle through another task. A cycle found is a deadlock. The list's
// lock, taken on every park, slowed a lock four tasks contend for by
// two fifths, so the cycle check is the checking build's alone.
#ifdef SN_DEBUG

// holder_of returns the listed wait of the task whose stack holds the
// frame address a, or NULL when the task holding it is not parked on a
// lock.
SN_HELD_STATIC static lock_wait *holder_of(uintptr_t a) {
    for (lock_wait *w = lock_waits; w != NULL; w = w->next) {
        if (sn_task_stack_holds(w->t, a)) {
            return w;
        }
    }

    return NULL;
}

// cycle_from follows the chain of holders from me's lock, under
// waits_mu, and returns how many locks it took to come back to me, 0
// when it does not.
SN_HELD_STATIC static int64_t cycle_from(const lock_wait *me) {
    const sn_lock *l = me->l;
    for (int64_t steps = 1; steps <= nlock_waits; steps++) {
        uintptr_t holder = atomic_load(&l->state) & ~lock_marks;
        if (holder == 0) {
            return 0;
        }

        if (sn_task_stack_holds(me->t, holder)) {
            return steps;
        }

        const lock_wait *next = holder_of(holder);
        if (next == NULL || next->l == l) { // a holder that runs, or one handed the lock it is listed on
            return 0;
        }

        l = next->l;
    }

    return 0;
}

// unlisted takes the wait w out of the list.
SN_HELD_STATIC static void unlisted(lock_wait *w) {
    sn_qlock_take(&waits_mu);
    if (w->prev != NULL) {
        w->prev->next = w->next;
    } else {
        lock_waits = w->next;
    }

    if (w->next != NULL) {
        w->next->prev = w->prev;
    }

    nlock_waits--;
    sn_qlock_give(&waits_mu);
}

// listed puts the wait w in the list and panics if it closes a cycle.
SN_HELD_STATIC static void listed(lock_wait *w) {
    sn_qlock_take(&waits_mu);
    w->prev = NULL;
    w->next = lock_waits;
    if (lock_waits != NULL) {
        lock_waits->prev = w;
    }

    lock_waits = w;
    nlock_waits++;
    int64_t locks = cycle_from(w);
    sn_qlock_give(&waits_mu);
    if (locks == 0) {
        return;
    }

    unlisted(w);
    if (locks == 1) {
        sn_panic(SN_STR(held_already, (int64_t)sizeof held_already - 1));
    }

    sn_panic(SN_STR(cycle_of_locks, (int64_t)sizeof cycle_of_locks - 1));
}
#endif

// park_while parks the task while the word is marked, as a futex wait
// does: the word is read under the queue's lock, which a waker takes
// too, so a wake cannot fall between the read and the park. A task that
// holds the lock itself panics instead; in the checking build it is
// listed for the cycle check while it may park. A task parking again,
// woken and beaten to the lock by one that never waited, goes back to
// the queue's head, so that the wait it has done is not lost behind
// every task that came after it, and sets lock_handoff for the next
// unlock to hand it the word; one finding the mark set by another
// beaten waiter, which is at the head, goes right behind it. The waiter carries the task's frame, for
// that unlock to write into the word, and its success says whether the
// word was handed to the task as it woke, which then holds the lock.
// It returns park_handed, park_woken, or park_none when the word was
// given back before the task parked.
SN_HELD_STATIC static int park_while(sn_lock *l, uintptr_t me, bool again) {
    sn_task *t = sn_self();
#ifdef SN_DEBUG
    lock_wait wait = { t, l, NULL, NULL };
    listed(&wait);
#else
    if (sn_task_stack_holds(t, atomic_load(&l->state) & ~lock_marks)) {
        sn_panic(SN_STR(held_already, (int64_t)sizeof held_already - 1));
    }
#endif
    sn_qlock_take(&l->mu);
    uintptr_t s = atomic_load(&l->state);
    bool marked = false;
    for (;;) {
        if ((s & lock_contended) == 0) { // given back, or taken unmarked: the task tries again
            sn_qlock_give(&l->mu);
#ifdef SN_DEBUG
            unlisted(&wait);
#endif
            return park_none;
        }

        if (!again || (s & lock_handoff) != 0) {
            break;
        }

        if (atomic_compare_exchange_weak(&l->state, &s, s | lock_handoff)) { // a word given back fails it
            marked = true;
            break;
        }
    }

    sn_wait_state ws = { 0 };
    sn_waiter w = { t, (void *)me, &ws, 0, false, false, NULL, NULL };
    if (marked) {
        sn_enqueue_after(&l->lockq, NULL, &w); // at the head: the next unlock hands the word to this task
    } else if (again) {
        sn_enqueue_after(&l->lockq, l->lockq.head, &w); // behind the beaten waiter whose mark is set
    } else {
        sn_enqueue(&l->lockq, &w);
    }

    sn_qlock_give(&l->mu);
    sn_await_wait(&ws);
#ifdef SN_DEBUG
    unlisted(&wait);
#endif
    return w.success ? park_handed : park_woken;
}

// sync_spin waits a little for a lock held by a running task and not
// marked, and returns the word as it last read it.
SN_HELD_STATIC static uintptr_t sync_spin(sn_lock *l) {
    uintptr_t s = atomic_load_explicit(&l->state, memory_order_relaxed);
    for (int i = 0; i < 100 && s != 0 && (s & lock_contended) == 0; i++) {
        sn_spin_hint();
        s = atomic_load_explicit(&l->state, memory_order_relaxed);
    }

    return s;
}

// mutex_lock takes the word for the task whose frame is at me.
SN_HELD_STATIC static void mutex_lock(sn_lock *l, uintptr_t me) {
    uintptr_t s = 0;
    if (atomic_compare_exchange_strong_explicit(&l->state, &s, me, memory_order_acquire, memory_order_relaxed)) {
        return;
    }

    s = sync_spin(l);
    if (s == 0 &&
        atomic_compare_exchange_strong_explicit(&l->state, &s, me, memory_order_acquire, memory_order_relaxed)) {
        return;
    }

    bool woken = false;
    for (;;) {
        if (s == 0) { // marked when taken this way: a task may be waiting still
            if (atomic_compare_exchange_weak_explicit(&l->state, &s, me | lock_contended, memory_order_acquire,
                                                      memory_order_relaxed)) {
                return;
            }

            continue;
        }

        if ((s & lock_contended) == 0 &&
            !atomic_compare_exchange_weak_explicit(&l->state, &s, s | lock_contended, memory_order_relaxed,
                                                   memory_order_relaxed)) {
            continue;
        }

        int parked = park_while(l, me, woken);
        if (parked == park_handed) {
            return; // the word was handed over: the lock is the task's
        }

        woken = woken || parked == park_woken; // a task that never parked is not a beaten waiter
        s = sync_spin(l);
    }
}

// mutex_unlock gives the word back. A word not marked for a handoff
// goes back with one compare-and-swap, before the queue's lock is
// taken, as with no mark at all, and then, when a task may be waiting,
// the first waiter is woken to take it, or race a task that never
// waited. A word marked for a handoff goes, under the queue's lock, to
// the first waiter, the beaten one, which holds the lock as it wakes,
// the word marked contended again only while others wait; the task
// then steps aside, so that the waiter runs at once instead of holding
// the lock unused until this task's turn ends.
SN_HELD_STATIC static void mutex_unlock(sn_lock *l) {
    uintptr_t held = atomic_load_explicit(&l->state, memory_order_relaxed);
    while ((held & lock_handoff) == 0) {
        if (atomic_compare_exchange_weak_explicit(&l->state, &held, 0, memory_order_release, memory_order_relaxed)) {
            if ((held & lock_contended) != 0) {
                sn_qlock_take(&l->mu);
                sn_waiter *w = sn_dequeue(&l->lockq);
                sn_task *woken = w != NULL ? sn_finish_wait(w, false) : NULL;
                sn_qlock_give(&l->mu);
                sn_queue_claimed(woken); // with the queue's lock let go: queuing may wake a thread
            }

            return;
        }
    }

    sn_qlock_take(&l->mu);
    sn_waiter *w = sn_dequeue(&l->lockq);
    if (w == NULL) { // no waiter left to hand it to
        atomic_store_explicit(&l->state, 0, memory_order_release);
        sn_qlock_give(&l->mu);
        return;
    }

    uintptr_t next = (uintptr_t)w->elem | (l->lockq.head != NULL ? lock_contended : 0);
    atomic_store_explicit(&l->state, next, memory_order_release);
    sn_task *woken = sn_finish_wait(w, true);
    sn_qlock_give(&l->mu);
    sn_wake_and_step_aside(woken);
}

// A semaphore counts free units: a release adds a unit and
// wakes a waiter, which takes the unit if no other task did first, and
// waits again if one did. nwait lets a release with no one waiting skip
// the queue's lock: a waiter counts itself before it looks at the
// units, and a release adds its unit before it looks at nwait, so one
// of the two sees the other.
SN_HELD_STATIC static bool sema_try(semaphore *s) {
    int64_t c = atomic_load(&s->count);
    while (c > 0) {
        if (atomic_compare_exchange_weak(&s->count, &c, c - 1)) {
            return true;
        }
    }

    return false;
}

SN_HELD_STATIC static void sema_acquire(sn_lock *l, semaphore *s) {
    if (sema_try(s)) {
        return;
    }

    sn_qlock_take(&l->mu);
    atomic_fetch_add(&s->nwait, 1);
    while (!sema_try(s)) {
        sn_wait_state ws = { 0 };
        sn_waiter me = { sn_self(), NULL, &ws, 0, false, false, NULL, NULL };
        sn_enqueue(&s->q, &me);
        sn_qlock_give(&l->mu);
        sn_await_wait(&ws);
        sn_qlock_take(&l->mu);
    }

    atomic_fetch_sub(&s->nwait, 1);
    sn_qlock_give(&l->mu);
}

SN_HELD_STATIC static void sema_release(sn_lock *l, semaphore *s) {
    atomic_fetch_add(&s->count, 1);
    if (atomic_load(&s->nwait) == 0) {
        return;
    }

    sn_qlock_take(&l->mu);
    sn_waiter *w = sn_dequeue(&s->q);
    sn_task *woken = w != NULL ? sn_finish_wait(w, true) : NULL;
    sn_qlock_give(&l->mu);
    sn_queue_claimed(woken);
}

// A Mutex's lock and unlock, uncontended, are one compare-and-swap each
// on the lock's word, which read nothing of the thread: they are not
// held, so an optimizing link writes them into the program's code,
// where each was a call. Everything else, a contended
// lock, a wake, an RwLock's readers, is one cold call, held and
// external (internal.h).

// sn_sync_lockSlow takes l the long way: found held, or an RwLock's,
// whose readers a writer holds back and waits for.
SN_HELD __attribute__((cold)) void sn_sync_lockSlow(sn_lock *l) {
    mutex_lock(l, (uintptr_t)__builtin_frame_address(0));
    if (l->rw) { // hold back new readers, and wait for those in to leave
        int64_t r = atomic_fetch_sub(&l->readers, max_readers);
        if (r != 0 && atomic_fetch_add(&l->departing, r) + r != 0) {
            sema_acquire(l, &l->writing);
        }
    }
}

// sn_sync_unlockSlow gives an RwLock back, letting in the readers that
// waited, or gives back or hands over a plain lock a task may wait for.
SN_HELD __attribute__((cold)) void sn_sync_unlockSlow(sn_lock *l) {
    if (!l->rw) {
        mutex_unlock(l);
        return;
    }

    int64_t r = atomic_fetch_add(&l->readers, max_readers) + max_readers;
    for (int64_t i = 0; i < r; i++) {
        sema_release(l, &l->reading);
    }

    mutex_unlock(l);
}

void sn_sync_lock(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    uintptr_t free = 0;
    if (l->rw || !atomic_compare_exchange_strong_explicit(&l->state, &free, (uintptr_t)__builtin_frame_address(0),
                                                          memory_order_acquire, memory_order_relaxed)) {
        sn_sync_lockSlow(l);
    }
}

void sn_sync_unlock(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    uintptr_t held = atomic_load_explicit(&l->state, memory_order_relaxed);
    if (l->rw || (held & lock_contended) != 0 ||
        !atomic_compare_exchange_strong_explicit(&l->state, &held, 0, memory_order_release, memory_order_relaxed)) {
        // an RwLock, or a plain lock a task may wait for, which mutex_unlock gives back or hands over
        sn_sync_unlockSlow(l);
    }
}

// sn_sync_tryWriteSlow takes the RwLock l for writing when no task
// holds it at all, and reports whether it did: it takes the word, and
// then the readers' count from none to a writer's, giving the word back
// when a reader is in. A beaten waiter may have marked the word for a
// handoff meanwhile, and the word given back is then handed to it as
// any unlock hands it, the task stepping aside to its worker's queue:
// a switch, never a wait for a lock.
SN_HELD __attribute__((cold)) bool sn_sync_tryWriteSlow(sn_lock *l) {
    uintptr_t free = 0;
    if (!atomic_compare_exchange_strong_explicit(&l->state, &free, (uintptr_t)__builtin_frame_address(0),
                                                 memory_order_acquire, memory_order_relaxed)) {
        return false;
    }

    int64_t none = 0;
    if (atomic_compare_exchange_strong(&l->readers, &none, -max_readers)) {
        return true;
    }

    mutex_unlock(l);
    return false;
}

// sn_sync_tryLock takes the lock h when it is free, as sn_sync_lock's
// fast path does, without waiting: one compare-and-swap for a plain
// lock, written into the program's code; an RwLock's is one cold call.
bool sn_sync_tryLock(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    if (l->rw) {
        return sn_sync_tryWriteSlow(l);
    }

    uintptr_t free = 0;
    return atomic_compare_exchange_strong_explicit(&l->state, &free, (uintptr_t)__builtin_frame_address(0),
                                                   memory_order_acquire, memory_order_relaxed);
}

SN_HELD void sn_sync_lockShared(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    if (atomic_fetch_add(&l->readers, 1) + 1 < 0) { // a writer holds the lock or waits for it
        sema_acquire(l, &l->reading);
    }
}

// sn_sync_tryLockShared counts a reader in when no writer holds the
// lock or waits for it, which the count's sign says, and reports
// whether it did; a reader never waits here.
SN_HELD bool sn_sync_tryLockShared(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    int64_t r = atomic_load(&l->readers);
    while (r >= 0) {
        if (atomic_compare_exchange_weak(&l->readers, &r, r + 1)) {
            return true;
        }
    }

    return false;
}

SN_HELD void sn_sync_unlockShared(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    if (atomic_fetch_sub(&l->readers, 1) - 1 < 0 && atomic_fetch_sub(&l->departing, 1) - 1 == 0) {
        sema_release(l, &l->writing); // the last reader a writer waited for
    }
}

// lock_of returns the lock h names, a WaitGroup's counter, which is
// never 0: a WaitGroup comes only from NewWaitGroup.
SN_HELD_STATIC static sn_lock *lock_of(int64_t h) { return (sn_lock *)(intptr_t)h; }

// sn_sync_count adds n to the count and wakes the waiters when it
// reaches zero, and reports whether it did: a count that would go below
// zero, a Done without its Add, or past what an int holds, is left as
// it was.
SN_HELD bool sn_sync_count(int64_t h, int64_t n) {
    sn_lock *l = lock_of(h);
    sn_qlock_take(&l->mu);
    int64_t count;
    if (__builtin_add_overflow(l->count, n, &count) || count < 0) {
        sn_qlock_give(&l->mu);
        return false;
    }

    l->count = count;
    if (l->count == 0) {
        for (sn_waiter *w; (w = sn_dequeue(&l->groupq)) != NULL;) { // under the lock: the count reaches zero once
            sn_queue_claimed(sn_finish_wait(w, true));
        }
    }

    sn_qlock_give(&l->mu);
    return true;
}

SN_HELD void sn_sync_wait(int64_t h) {
    sn_lock *l = lock_of(h);
    sn_qlock_take(&l->mu);
    if (l->count == 0) {
        sn_qlock_give(&l->mu);
        return;
    }

    sn_wait_state ws = { 0 };
    sn_waiter me = { sn_self(), NULL, &ws, 0, false, false, NULL, NULL };
    sn_enqueue(&l->groupq, &me);
    sn_qlock_give(&l->mu);
    sn_await_wait(&ws);
}

// The atomic step below is one instruction on memory the program's
// values own: it holds no lock, reads nothing of the thread and never
// switches, so it is not held, and an optimizing link writes it into the
// program's code, where it was a call. The words of sync.Atomic and
// sync.Counter are written by the compiler into the program as such
// instructions, and need nothing of the runtime but the slot locks below.

// sn_sync_atomicAdd adds d to *n as one step no other task's add can
// interleave with, and returns the new value; the Arc's count is kept
// with it, and the handle that brings it to zero drops the value.
int64_t sn_sync_atomicAdd(int64_t *n, int64_t d) { return __atomic_add_fetch(n, d, __ATOMIC_SEQ_CST); }

// sn_sync_cores is sync.cores, the processors the scheduler starts a
// worker for, which os.Cores is too; sync cannot import os.
SN_HELD int64_t sn_sync_cores(void) { return sn_cores(); }

// A sync.Atomic<T> of a type no instruction reads and writes whole, a
// lock form, takes a lock of this table at the slot its address
// selects, so that an atomic is exactly its value, allocates nothing and
// holds no lock of its own, as a futex's word has no lock beside it. The
// slot is Fibonacci hashing of the address (Knuth, volume 3, section
// 6.4), the address's low bits above its alignment spread by the golden
// ratio's word and the top bits taken; two atomics whose addresses share
// a slot share its lock, which the table's size bounds. A slot's lock is
// made on first use, by whichever task first comes to it.
SN_HELD_STATIC static sn_lock *lock_at(const void *p) {
    size_t i = (size_t)((((uint64_t)(uintptr_t)p >> 3) * slot_spread) >> slot_shift);
    sn_lock *l = atomic_load_explicit(&slot_lock[i], memory_order_acquire);
    if (l == NULL) {
        sn_lock *made = new_lock(false);
        sn_lock *expected = NULL;
        if (atomic_compare_exchange_strong(&slot_lock[i], &expected, made)) {
            l = made;
        } else {
            sn_qlock_free(&made->mu); // another task made the slot's lock first
            sn_free(made);
            l = expected;
        }
    }

    return l;
}

// sn_sync_slotsFree frees the slot locks made, at the checking build's
// end of the program, once no task runs: they are the runtime's for the
// program's life, and the blocks it then reports are the program's.
void sn_sync_slotsFree(void) {
    for (size_t i = 0; i < slot_locks; i++) {
        sn_lock *l = atomic_exchange(&slot_lock[i], NULL);
        if (l != NULL) {
            sn_qlock_free(&l->mu);
            sn_free(l);
        }
    }
}

// sn_sync_lockAt takes the lock of the slot the address p selects,
// waiting while another task holds it; sn_sync_unlockAt gives it back.
SN_HELD void sn_sync_lockAt(const void *p) { sn_sync_lock((int64_t)(intptr_t)lock_at(p)); }

SN_HELD void sn_sync_unlockAt(const void *p) { sn_sync_unlock((int64_t)(intptr_t)lock_at(p)); }

// An event is the one park the sync package's waits are built on, one
// in each task's record (internal.h): a task parks on its own until
// another task sets it, as a channel of one value would hand a wake
// over, without the channel's ring, its handles and their counts, and
// with nothing allocated or kept by the package: a waiter woken takes
// no lock to give its event back. The queue of waiters, its order and
// what a wake means are the package's, in Snello; this is the
// scheduler's part alone.

// sn_sync_eventSelf returns the running task's event, as the int the
// package holds it by.
SN_HELD int64_t sn_sync_eventSelf(void) { return (int64_t)(intptr_t)sn_task_event(sn_self()); }

// sn_sync_eventSet wakes the task parked on the event, or keeps the
// wake for the task about to park.
SN_HELD void sn_sync_eventSet(int64_t h) {
    sn_event *e = (sn_event *)(intptr_t)h;
    sn_qlock_take(&e->mu);
    sn_waiter *w = sn_dequeue(&e->q);
    if (w == NULL) {
        e->set = true;
    }

    // The event is in the woken task's record, which the task may end
    // and free once the wake is finished: the lock is given back first,
    // and the wake finished after it. The waiter dequeued is claimed, so
    // no operation and no cancel reaches it meanwhile, and its task
    // waits in its wait until the wake is finished.
    sn_qlock_give(&e->mu);
    if (w != NULL) {
        sn_queue_claimed(sn_finish_wait(w, true));
    }
}

// sn_sync_eventWait takes a kept wake, or parks the task until the
// event is set, and reports true; false when the task's scope is
// cancelled first, its wait then taken back, so that no set reaches it
// after.
SN_HELD bool sn_sync_eventWait(int64_t h) {
    sn_event *e = (sn_event *)(intptr_t)h;
    sn_qlock_take(&e->mu);
    if (e->set) {
        e->set = false;
        sn_qlock_give(&e->mu);
        return true;
    }

    sn_task *t = sn_self();
    sn_wait_state ws = { 0 };
    sn_waiter me = { t, NULL, &ws, 0, false, false, NULL, NULL };
    sn_enqueue(&e->q, &me);
    sn_qlock_give(&e->mu);
    if (sn_await_cancellable(t, &ws)) {
        return true;
    }

    sn_qlock_take(&e->mu);
    sn_remove_waiter(&e->q, &me);
    sn_qlock_give(&e->mu);
    return false;
}
