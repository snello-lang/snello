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
// The lock held alone is a futex mutex: one word, 0 when free, 1 when
// held, 2 when held and a task may be waiting. Taking a free lock is
// one compare-and-swap and giving it back one exchange, with no other
// memory touched; a task finding it held spins a little, since a lock
// is usually held briefly, and then parks until the word is no longer
// 2, and giving back a lock at 2 wakes one of those that wait. It is
// not fair: a task arriving as the lock is given back may take it
// ahead of one that waited, which keeps the lock busy instead of idle
// while a woken task is switched in.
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
    _Atomic int32_t state;     // the futex mutex's word
    bool rw;                   // an RwLock's, which counts readers
    _Atomic int64_t readers;   // readers in, less max_readers while a writer holds the word
    _Atomic int64_t departing; // readers a writer waits for
    sn_qlock mu;               // over the queues and the count
    sn_waitq lockq;            // tasks waiting for the word to leave 2
    semaphore reading;         // readers waiting for a writer
    semaphore writing;         // the writer waiting for the readers before it
    int64_t count;             // the wait group's
    sn_waitq groupq;           // tasks waiting for the count to reach zero
} sn_lock;

static const int64_t max_readers = (int64_t)1 << 30;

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

// park_while parks the task while the word is 2, as a futex wait does:
// the word is read under the queue's lock, which a waker takes too, so
// a wake cannot fall between the read and the park.
SN_HELD_STATIC static void park_while(sn_lock *l) {
    sn_qlock_take(&l->mu);
    if (atomic_load(&l->state) != 2) {
        sn_qlock_give(&l->mu);
        return;
    }

    sn_wait_state ws = { 0 };
    sn_waiter me = { sn_self(), NULL, &ws, 0, false, false, NULL, NULL };
    sn_enqueue(&l->lockq, &me);
    sn_qlock_give(&l->mu);
    sn_await_wait(&ws);
}

SN_HELD_STATIC static void wake_one(sn_lock *l) {
    sn_qlock_take(&l->mu);
    sn_waiter *w = sn_dequeue(&l->lockq);
    sn_task *woken = w != NULL ? sn_finish_wait(w, true) : NULL;
    sn_qlock_give(&l->mu);
    sn_queue_claimed(woken); // with the lock let go: queuing may wake a thread
}

// sync_spin waits a little for a lock held by a running task, and returns
// the word as it last read it.
SN_HELD_STATIC static int32_t sync_spin(sn_lock *l) {
    int32_t s = atomic_load_explicit(&l->state, memory_order_relaxed);
    for (int i = 0; i < 100 && s == 1; i++) {
        sn_spin_hint();
        s = atomic_load_explicit(&l->state, memory_order_relaxed);
    }

    return s;
}

SN_HELD_STATIC static void mutex_lock(sn_lock *l) {
    int32_t s = 0;
    if (atomic_compare_exchange_strong_explicit(&l->state, &s, 1, memory_order_acquire, memory_order_relaxed)) {
        return;
    }

    s = sync_spin(l);
    if (s == 0 &&
        atomic_compare_exchange_strong_explicit(&l->state, &s, 1, memory_order_acquire, memory_order_relaxed)) {
        return;
    }

    for (;;) {
        // Marked 2 when taken this way: a task may be waiting still.
        if (s != 2 && atomic_exchange_explicit(&l->state, 2, memory_order_acquire) == 0) {
            return;
        }

        park_while(l);
        s = sync_spin(l);
    }
}

SN_HELD_STATIC static void mutex_unlock(sn_lock *l) {
    if (atomic_exchange_explicit(&l->state, 0, memory_order_release) == 2) {
        wake_one(l);
    }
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

// A Mutex's lock and unlock, uncontended, are one compare-and-swap and
// one exchange on the lock's word, which reads nothing of the
// thread: they are not held, so an optimizing link writes them into the
// program's code, where each was a call. Everything else, a contended
// lock, a wake, an RwLock's readers, is one cold call, held and
// external (internal.h).

// sn_sync_lockSlow takes l the long way: found held, or an RwLock's,
// whose readers a writer holds back and waits for.
SN_HELD __attribute__((cold)) void sn_sync_lockSlow(sn_lock *l) {
    mutex_lock(l);
    if (l->rw) { // hold back new readers, and wait for those in to leave
        int64_t r = atomic_fetch_sub(&l->readers, max_readers);
        if (r != 0 && atomic_fetch_add(&l->departing, r) + r != 0) {
            sema_acquire(l, &l->writing);
        }
    }
}

// sn_sync_unlockSlow gives an RwLock back, letting in the readers that
// waited, or wakes a task waiting for a plain lock given back.
SN_HELD __attribute__((cold)) void sn_sync_unlockSlow(sn_lock *l) {
    if (!l->rw) {
        wake_one(l);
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
    int32_t free = 0;
    if (l->rw ||
        !atomic_compare_exchange_strong_explicit(&l->state, &free, 1, memory_order_acquire, memory_order_relaxed)) {
        sn_sync_lockSlow(l);
    }
}

void sn_sync_unlock(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    if (l->rw || atomic_exchange_explicit(&l->state, 0, memory_order_release) == 2) {
        sn_sync_unlockSlow(l); // an RwLock, or a plain lock given back with a task perhaps waiting
    }
}

SN_HELD void sn_sync_lockShared(int64_t h) {
    sn_lock *l = (sn_lock *)(intptr_t)h;
    if (atomic_fetch_add(&l->readers, 1) + 1 < 0) { // a writer holds the lock or waits for it
        sema_acquire(l, &l->reading);
    }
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

// The atomic steps below are one instruction each on memory the
// program's values own: they hold no lock, read nothing of the thread
// and never switch, so they are not held, and an optimizing link writes
// each into the program's code, where it was a call. The words are
// made and freed by the allocator, which reads the thread's caches, so
// cellNew and cellFree are held.

// sn_sync_atomicAdd adds d to *n as one step no other task's add can
// interleave with, and returns the new value; the Arc's count is kept
// with it, and the handle that brings it to zero drops the value.
int64_t sn_sync_atomicAdd(int64_t *n, int64_t d) { return __atomic_add_fetch(n, d, __ATOMIC_SEQ_CST); }

// The words of sync.Counter: one each on the
// heap, named by its address as a lock is, so that a handle is a plain
// int the package's value holds and every operation is one atomic
// instruction on the word. Sequentially consistent: the cost is a
// fence on arm64, and a program that needs less is a program that
// has measured.
SN_HELD int64_t sn_sync_cellNew(int64_t v) {
    int64_t *p = sn_alloc(sizeof *p);
    __atomic_store_n(p, v, __ATOMIC_SEQ_CST);
    return (int64_t)(intptr_t)p;
}

int64_t sn_sync_cellLoad(int64_t h) { return __atomic_load_n((int64_t *)(intptr_t)h, __ATOMIC_SEQ_CST); }

void sn_sync_cellStore(int64_t h, int64_t v) { __atomic_store_n((int64_t *)(intptr_t)h, v, __ATOMIC_SEQ_CST); }

int64_t sn_sync_cellAdd(int64_t h, int64_t d) {
    return __atomic_add_fetch((int64_t *)(intptr_t)h, d, __ATOMIC_SEQ_CST);
}

bool sn_sync_cellSwap(int64_t h, int64_t old, int64_t v) {
    return __atomic_compare_exchange_n((int64_t *)(intptr_t)h, &old, v, false, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);
}

int64_t sn_sync_cellExchange(int64_t h, int64_t v) {
    return __atomic_exchange_n((int64_t *)(intptr_t)h, v, __ATOMIC_SEQ_CST);
}

SN_HELD void sn_sync_cellFree(int64_t h) { sn_free((void *)(intptr_t)h); }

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
