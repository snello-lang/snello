// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The clocks, and time.Sleep.

#include "internal.h"

#include <time.h>

#if defined(_WIN32)

// Windows counts the wall clock in ticks of 100 nanoseconds since the
// start of 1601, filetime_epoch ticks before the start of 1970.
enum { filetime_tick_ns = 100, filetime_ticks_per_s = 10000000 };
#define FILETIME_EPOCH UINT64_C(116444736000000000)

// mono_frequency is the counter's ticks a second, read once.
static _Atomic int64_t mono_frequency;

// wall reads the wall clock into seconds and nanoseconds since 1970.
static void wall(int64_t *sec, int64_t *nsec) {
    FILETIME ft;
    GetSystemTimePreciseAsFileTime(&ft);
    uint64_t t = ((uint64_t)ft.dwHighDateTime << 32 | ft.dwLowDateTime) - FILETIME_EPOCH;
    *sec = (int64_t)(t / filetime_ticks_per_s);
    *nsec = (int64_t)(t % filetime_ticks_per_s) * filetime_tick_ns;
}

// mono_read reads the processor's performance counter, which the
// system never sets back, as nanoseconds plus one.
static int64_t mono_read(void) {
    int64_t f = atomic_load_explicit(&mono_frequency, memory_order_relaxed);
    if (f == 0) {
        LARGE_INTEGER q;
        QueryPerformanceFrequency(&q);
        f = q.QuadPart;
        atomic_store_explicit(&mono_frequency, f, memory_order_relaxed);
    }

    LARGE_INTEGER c;
    QueryPerformanceCounter(&c);
    return c.QuadPart / f * sn_ns_per_s + c.QuadPart % f * sn_ns_per_s / f + 1;
}

#else

// wall and mono_read are reached only where the stack is no small
// stack, in place or inside a move the caller made for the whole read,
// so each calls the C library's clock in place, with no look at the
// stack (libc.h).

// wall reads the wall clock into seconds and nanoseconds since 1970 in
// UTC.
static void wall(int64_t *sec, int64_t *nsec) {
    struct timespec ts;
    sn_in_place_clock_gettime(CLOCK_REALTIME, &ts);
    *sec = (int64_t)ts.tv_sec;
    *nsec = ts.tv_nsec;
}

// mono_read reads the monotonic clock, which the system never sets
// back: nanoseconds since a moment of its own, plus one, so that a
// reading is never 0, which a Time without one holds.
static int64_t mono_read(void) {
#if defined(__APPLE__)
    // Darwin's CLOCK_MONOTONIC is built from the boot time and the time
    // of day, at several times the cost; this one is the processor's
    // counter, which stands still while the machine sleeps, as Linux's
    // CLOCK_MONOTONIC does.
    return (int64_t)sn_in_place_clock_gettime_nsec_np(CLOCK_UPTIME_RAW) + 1;
#else
    struct timespec ts;
    sn_in_place_clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec + 1;
#endif
}

#endif

// The clocks are read on the scheduler's stack when a task's small stack
// asks, one move for a whole read, the wall clock's and the monotonic
// one's together: no code of the C library runs on a small stack
// (internal.h, sn_on_scheduler_stack). A clock_reading is what a read
// gives back there.
typedef struct {
    int64_t sec, nsec, mono;
} clock_reading;

SN_HELD_STATIC static void *read_wall(void *arg) {
    clock_reading *r = arg;
    wall(&r->sec, &r->nsec);
    return NULL;
}

SN_HELD_STATIC static void *read_mono(void *arg) {
    clock_reading *r = arg;
    r->mono = mono_read();
    return NULL;
}

SN_HELD_STATIC static void *read_both(void *arg) {
    clock_reading *r = arg;
    wall(&r->sec, &r->nsec);
    r->mono = mono_read();
    return NULL;
}

// sn_time_now reads the system's clock: nanoseconds since the start of
// 1970 in UTC.
int64_t sn_time_now(void) {
    clock_reading r;
    sn_on_scheduler_stack(read_wall, &r);
    return r.sec * sn_ns_per_s + r.nsec;
}

int64_t sn_time_mono_here(void) { return mono_read(); }

// sn_in_place_mono and sn_moved_mono read the monotonic clock in place
// and on the scheduler's stack, as the C library's calls are made
// (libc.c), for a caller that looked at its stack once: a contended
// lock reads the clock as it spins, on every switch of tasks that hand
// values over.
SN_HELD int64_t sn_in_place_mono(void) {
    SN_IN_PLACE_CHECK();
    return mono_read();
}

SN_HELD int64_t sn_moved_mono(void) {
    clock_reading r;
    sn_moved_call(read_mono, &r);
    return r.mono;
}

// sn_time_mono reads the monotonic clock: nanoseconds plus one.
int64_t sn_time_mono(void) { return sn_time_mono_on(!sn_on_small_stack()); }

// sn_time_clock is package time's clock: the wall clock's seconds and
// nanoseconds, and the monotonic clock's reading.
void sn_time_clock(int64_t *sec, int64_t *nsec, int64_t *mono) {
    clock_reading r;
    sn_on_scheduler_stack(read_both, &r);
    *sec = r.sec;
    *nsec = r.nsec;
    *mono = r.mono;
}

// sn_time_read is a Time of now, for the timer to put in a channel.
sn_time sn_time_read(void) {
    sn_time t;
    sn_time_clock(&t.sec, &t.nsec, &t.mono);
    return t;
}

// sn_time_Sleep parks the task for d nanoseconds; the worker runs
// others meanwhile.
void sn_time_Sleep(int64_t d) { sn_sleep(d); }

// The zones' natives: package time reads the zone database's files and
// the local zone's settings through os's own calls, one call each, as
// time cannot import os, which imports it.
SN_HELD int64_t sn_time_openFile(sn_string path, int64_t *fd) { return sn_os_open(path, fd); }
SN_HELD int64_t sn_time_readFile(int64_t fd, sn_slice_u8 *buf, int64_t *n) { return sn_os_read(fd, buf, n); }
SN_HELD int64_t sn_time_closeFile(int64_t fd) { return sn_os_closeFile(fd); }
SN_HELD int64_t sn_time_readLink(sn_string path, sn_string *out) { return sn_os_readlink(path, out); }
SN_HELD int64_t sn_time_readDir(sn_string path, sn_slice_u8 *out, sn_string *op) {
    return sn_os_readDir(path, out, op);
}
SN_HELD bool sn_time_lookupEnv(sn_string key, sn_string *value) { return sn_os_lookupEnv(key, value); }

#if defined(_WIN32)
// sn_time_windowsZoneKey fills key, 256 bytes, with the name of the
// registry's zone the system keeps its clock in, Romance Standard
// Time, in UTF-16 little-endian padded with zeros; false when the
// system gives none or key is short.
SN_HELD bool sn_time_windowsZoneKey(sn_slice_u8 *key) {
    DYNAMIC_TIME_ZONE_INFORMATION info;
    if (key->len < (int64_t)sizeof info.TimeZoneKeyName ||
        GetDynamicTimeZoneInformation(&info) == TIME_ZONE_ID_INVALID) {
        return false;
    }

    sn_memcpy(key->ptr, info.TimeZoneKeyName, sizeof info.TimeZoneKeyName);
    return true;
}
#endif
