// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The calls into the C library, every one the runtime makes: on Linux
// and macOS the C library's, and on Windows the system's libraries' and
// Microsoft's C runtime's, which a Windows program links in. No other
// file of the runtime calls a function of the library by its own name
// (libc.h). No code of the library runs on a task's small stack, so
// each function the runtime calls has three here. sn_in_place_ and its name makes the call where it is called: it
// is reached only where the stack is no small stack, and the analysis
// of a task's stack counts it at its own frame and reads no further.
// A function local to this file makes the same call from the operands
// packed in a structure, and stores what it returns there: what a move
// to the scheduler's stack runs. And sn_c_ and its name, which the
// runtime's files call, looks at the stack it is on: off a small stack
// it calls the first, and on one it packs its operands and moves the
// call to the scheduler's stack, below the frames of the scheduler that
// switched to the task, which is stopped until the task switches back.
//
// The library neither parks nor runs a task's code, so a call moved
// there returns before the task leaves it. errno is the thread's, on
// either stack, and the runtime reads it through the word the runner
// keeps (internal.h, sn_errno_place).

#define SN_LIBC_OWN // the names below are the C library's own

#include "internal.h"

// SN_LIBC_RESULT defines the three functions of a library function
// that returns a value: its result's type and name, its parameters and
// the arguments that pass them on, the fields that hold them in the
// packed call, the expression that fills those fields, and the
// arguments read back out of them. SN_LIBC_VOID is the same for a
// function that returns nothing, and SN_LIBC_ENDING for one that ends
// the program and does not return.
#define SN_LIBC_RESULT(result, name, parameters, arguments, fields, packing, unpacked)                                 \
    SN_HELD result sn_in_place_##name parameters {                                                                     \
        SN_IN_PLACE_CHECK();                                                                                           \
        return name arguments;                                                                                         \
    }                                                                                                                  \
                                                                                                                       \
    struct moved_##name {                                                                                              \
        fields result out;                                                                                             \
    };                                                                                                                 \
                                                                                                                       \
    SN_HELD void *sn_moved_c_##name(void *packed) {                                                                    \
        struct moved_##name *call = packed;                                                                            \
        call->out = name unpacked;                                                                                     \
        return NULL;                                                                                                   \
    }                                                                                                                  \
                                                                                                                       \
    SN_HELD result sn_c_##name parameters {                                                                            \
        struct moved_##name call;                                                                                      \
        packing;                                                                                                       \
        if (!sn_moved_if_small(sn_moved_c_##name, &call)) {                                                            \
            return sn_in_place_##name arguments;                                                                       \
        }                                                                                                              \
                                                                                                                       \
        return call.out;                                                                                               \
    }

#define SN_LIBC_VOID(name, parameters, arguments, fields, packing, unpacked)                                           \
    SN_HELD void sn_in_place_##name parameters {                                                                       \
        SN_IN_PLACE_CHECK();                                                                                           \
        name arguments;                                                                                                \
    }                                                                                                                  \
                                                                                                                       \
    struct moved_##name {                                                                                              \
        fields                                                                                                         \
    };                                                                                                                 \
                                                                                                                       \
    SN_HELD void *sn_moved_c_##name(void *packed) {                                                                    \
        struct moved_##name *call = packed;                                                                            \
        name unpacked;                                                                                                 \
        return NULL;                                                                                                   \
    }                                                                                                                  \
                                                                                                                       \
    SN_HELD void sn_c_##name parameters {                                                                              \
        struct moved_##name call;                                                                                      \
        packing;                                                                                                       \
        if (!sn_moved_if_small(sn_moved_c_##name, &call)) {                                                            \
            sn_in_place_##name arguments;                                                                              \
        }                                                                                                              \
    }

#define SN_LIBC_ENDING(name, parameters, arguments, fields, packing, unpacked)                                         \
    SN_HELD _Noreturn void sn_in_place_##name parameters {                                                             \
        SN_IN_PLACE_CHECK();                                                                                           \
        name arguments;                                                                                                \
    }                                                                                                                  \
                                                                                                                       \
    struct moved_##name {                                                                                              \
        fields int unused;                                                                                             \
    };                                                                                                                 \
                                                                                                                       \
    SN_HELD void *sn_moved_c_##name(void *packed) {                                                                    \
        struct moved_##name *call = packed;                                                                            \
        (void)call;                                                                                                    \
        name unpacked;                                                                                                 \
    }                                                                                                                  \
                                                                                                                       \
    SN_HELD _Noreturn void sn_c_##name parameters {                                                                    \
        struct moved_##name call;                                                                                      \
        packing;                                                                                                       \
        (void)sn_moved_if_small(sn_moved_c_##name, &call);                                                             \
        sn_in_place_##name arguments;                                                                                  \
    }

// The fields of a packed call of one to eleven arguments, each given as
// its type, and the expression that fills them from the parameters.
#define SN_LIBC_FIELDS1(First)                               First first;
#define SN_LIBC_FIELDS2(First, Second)                       SN_LIBC_FIELDS1(First) Second second;
#define SN_LIBC_FIELDS3(First, Second, Third)                SN_LIBC_FIELDS2(First, Second) Third third;
#define SN_LIBC_FIELDS4(First, Second, Third, Fourth)        SN_LIBC_FIELDS3(First, Second, Third) Fourth fourth;
#define SN_LIBC_FIELDS5(First, Second, Third, Fourth, Fifth) SN_LIBC_FIELDS4(First, Second, Third, Fourth) Fifth fifth;
#define SN_LIBC_FIELDS6(First, Second, Third, Fourth, Fifth, Sixth)                                                    \
    SN_LIBC_FIELDS5(First, Second, Third, Fourth, Fifth) Sixth sixth;
#define SN_LIBC_FIELDS7(First, Second, Third, Fourth, Fifth, Sixth, Seventh)                                           \
    SN_LIBC_FIELDS6(First, Second, Third, Fourth, Fifth, Sixth) Seventh seventh;
#define SN_LIBC_FIELDS8(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth)                                   \
    SN_LIBC_FIELDS7(First, Second, Third, Fourth, Fifth, Sixth, Seventh) Eighth eighth;
#define SN_LIBC_FIELDS9(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth)                            \
    SN_LIBC_FIELDS8(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth) Ninth ninth;
#define SN_LIBC_FIELDS10(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth)                    \
    SN_LIBC_FIELDS9(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth) Tenth tenth;
#define SN_LIBC_FIELDS11(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth, Eleventh)          \
    SN_LIBC_FIELDS10(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth) Eleventh eleventh;

#define SN_LIBC_PACK0  (void)0
#define SN_LIBC_PACK1  call.first = first
#define SN_LIBC_PACK2  SN_LIBC_PACK1, call.second = second
#define SN_LIBC_PACK3  SN_LIBC_PACK2, call.third = third
#define SN_LIBC_PACK4  SN_LIBC_PACK3, call.fourth = fourth
#define SN_LIBC_PACK5  SN_LIBC_PACK4, call.fifth = fifth
#define SN_LIBC_PACK6  SN_LIBC_PACK5, call.sixth = sixth
#define SN_LIBC_PACK7  SN_LIBC_PACK6, call.seventh = seventh
#define SN_LIBC_PACK8  SN_LIBC_PACK7, call.eighth = eighth
#define SN_LIBC_PACK9  SN_LIBC_PACK8, call.ninth = ninth
#define SN_LIBC_PACK10 SN_LIBC_PACK9, call.tenth = tenth
#define SN_LIBC_PACK11 SN_LIBC_PACK10, call.eleventh = eleventh

// The functions by how many arguments they take, each argument given
// as its type: SN_LIBC_RESULT0 to SN_LIBC_RESULT11 for a function that
// returns a value, SN_LIBC_VOID1 and SN_LIBC_VOID2 for one that returns
// nothing, SN_LIBC_ENDING0 and SN_LIBC_ENDING1 for one that ends the
// program.
#define SN_LIBC_RESULT0(result, name) SN_LIBC_RESULT(result, name, (void), (), , SN_LIBC_PACK0, ())

#define SN_LIBC_RESULT1(result, name, First)                                                                           \
    SN_LIBC_RESULT(result, name, (First first), (first), SN_LIBC_FIELDS1(First), SN_LIBC_PACK1, (call->first))

#define SN_LIBC_RESULT2(result, name, First, Second)                                                                   \
    SN_LIBC_RESULT(result, name, (First first, Second second), (first, second), SN_LIBC_FIELDS2(First, Second),        \
                   SN_LIBC_PACK2, (call->first, call->second))

#define SN_LIBC_RESULT3(result, name, First, Second, Third)                                                            \
    SN_LIBC_RESULT(result, name, (First first, Second second, Third third), (first, second, third),                    \
                   SN_LIBC_FIELDS3(First, Second, Third), SN_LIBC_PACK3, (call->first, call->second, call->third))

#define SN_LIBC_RESULT4(result, name, First, Second, Third, Fourth)                                                    \
    SN_LIBC_RESULT(result, name, (First first, Second second, Third third, Fourth fourth),                             \
                   (first, second, third, fourth), SN_LIBC_FIELDS4(First, Second, Third, Fourth), SN_LIBC_PACK4,       \
                   (call->first, call->second, call->third, call->fourth))

#define SN_LIBC_RESULT5(result, name, First, Second, Third, Fourth, Fifth)                                             \
    SN_LIBC_RESULT(result, name, (First first, Second second, Third third, Fourth fourth, Fifth fifth),                \
                   (first, second, third, fourth, fifth), SN_LIBC_FIELDS5(First, Second, Third, Fourth, Fifth),        \
                   SN_LIBC_PACK5, (call->first, call->second, call->third, call->fourth, call->fifth))

#define SN_LIBC_RESULT6(result, name, First, Second, Third, Fourth, Fifth, Sixth)                                      \
    SN_LIBC_RESULT(result, name, (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth),   \
                   (first, second, third, fourth, fifth, sixth),                                                       \
                   SN_LIBC_FIELDS6(First, Second, Third, Fourth, Fifth, Sixth), SN_LIBC_PACK6,                         \
                   (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth))

#define SN_LIBC_RESULT7(result, name, First, Second, Third, Fourth, Fifth, Sixth, Seventh)                             \
    SN_LIBC_RESULT(                                                                                                    \
        result, name,                                                                                                  \
        (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth, Seventh seventh),           \
        (first, second, third, fourth, fifth, sixth, seventh),                                                         \
        SN_LIBC_FIELDS7(First, Second, Third, Fourth, Fifth, Sixth, Seventh), SN_LIBC_PACK7,                           \
        (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth, call->seventh))

#define SN_LIBC_RESULT8(result, name, First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth)                     \
    SN_LIBC_RESULT(                                                                                                    \
        result, name,                                                                                                  \
        (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth, Seventh seventh,            \
         Eighth eighth),                                                                                               \
        (first, second, third, fourth, fifth, sixth, seventh, eighth),                                                 \
        SN_LIBC_FIELDS8(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth), SN_LIBC_PACK8,                   \
        (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth, call->seventh, call->eighth))

#define SN_LIBC_RESULT9(result, name, First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth)              \
    SN_LIBC_RESULT(result, name,                                                                                       \
                   (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth, Seventh seventh, \
                    Eighth eighth, Ninth ninth),                                                                       \
                   (first, second, third, fourth, fifth, sixth, seventh, eighth, ninth),                               \
                   SN_LIBC_FIELDS9(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth), SN_LIBC_PACK9, \
                   (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth, call->seventh,     \
                    call->eighth, call->ninth))

#define SN_LIBC_RESULT10(result, name, First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth)      \
    SN_LIBC_RESULT(result, name,                                                                                       \
                   (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth, Seventh seventh, \
                    Eighth eighth, Ninth ninth, Tenth tenth),                                                          \
                   (first, second, third, fourth, fifth, sixth, seventh, eighth, ninth, tenth),                        \
                   SN_LIBC_FIELDS10(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth),        \
                   SN_LIBC_PACK10,                                                                                     \
                   (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth, call->seventh,     \
                    call->eighth, call->ninth, call->tenth))

#define SN_LIBC_RESULT11(result, name, First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth,      \
                         Eleventh)                                                                                     \
    SN_LIBC_RESULT(                                                                                                    \
        result, name,                                                                                                  \
        (First first, Second second, Third third, Fourth fourth, Fifth fifth, Sixth sixth, Seventh seventh,            \
         Eighth eighth, Ninth ninth, Tenth tenth, Eleventh eleventh),                                                  \
        (first, second, third, fourth, fifth, sixth, seventh, eighth, ninth, tenth, eleventh),                         \
        SN_LIBC_FIELDS11(First, Second, Third, Fourth, Fifth, Sixth, Seventh, Eighth, Ninth, Tenth, Eleventh),         \
        SN_LIBC_PACK11,                                                                                                \
        (call->first, call->second, call->third, call->fourth, call->fifth, call->sixth, call->seventh, call->eighth,  \
         call->ninth, call->tenth, call->eleventh))

#define SN_LIBC_VOID1(name, First)                                                                                     \
    SN_LIBC_VOID(name, (First first), (first), SN_LIBC_FIELDS1(First), SN_LIBC_PACK1, (call->first))

#define SN_LIBC_VOID2(name, First, Second)                                                                             \
    SN_LIBC_VOID(name, (First first, Second second), (first, second), SN_LIBC_FIELDS2(First, Second), SN_LIBC_PACK2,   \
                 (call->first, call->second))

#define SN_LIBC_ENDING0(name) SN_LIBC_ENDING(name, (void), (), , SN_LIBC_PACK0, ())

#define SN_LIBC_ENDING1(name, First)                                                                                   \
    SN_LIBC_ENDING(name, (First first), (first), SN_LIBC_FIELDS1(First), SN_LIBC_PACK1, (call->first))

// The formatted calls take a list of arguments, which a packed call
// carries by its address: each is the C library's function over a
// list, named for the function over arguments the runtime calls.
static inline __attribute__((format(printf, 2, 0))) int list_fprintf(FILE *stream, const char *format,
                                                                     va_list *arguments) {
    return vfprintf(stream, format, *arguments);
}

static inline __attribute__((format(printf, 3, 0))) int list_snprintf(char *text, size_t room, const char *format,
                                                                      va_list *arguments) {
    return vsnprintf(text, room, format, *arguments);
}

#if !defined(_WIN32)
static inline __attribute__((format(scanf, 2, 0))) int list_fscanf(FILE *stream, const char *format,
                                                                   va_list *arguments) {
    return vfscanf(stream, format, *arguments);
}

static inline __attribute__((format(scanf, 2, 0))) int list_sscanf(const char *text, const char *format,
                                                                   va_list *arguments) {
    return vsscanf(text, format, *arguments);
}
#else
static inline int list_swprintf(wchar_t *text, size_t room, const wchar_t *format, va_list *arguments) {
    return vswprintf(text, room, format, *arguments);
}
#endif

#if defined(__linux__)
// cpu_count is how many processors a set holds, which the C library's
// header writes as a macro over a function of its own.
static inline int cpu_count(const cpu_set_t *processors) { return CPU_COUNT(processors); }
#endif

// sn_in_place_errno returns where the C library keeps the calling
// thread's errno, which a runner reads once, as it starts.
SN_HELD int *sn_in_place_errno(void) { return &errno; }

#if !defined(_WIN32)

// The system's blocks of memory.
SN_LIBC_RESULT1(void *, malloc, size_t)
SN_LIBC_RESULT2(void *, calloc, size_t, size_t)
SN_LIBC_RESULT2(void *, realloc, void *, size_t)
SN_LIBC_VOID1(free, void *)
SN_LIBC_RESULT2(void *, aligned_alloc, size_t, size_t)
SN_LIBC_RESULT3(int, posix_memalign, void **, size_t, size_t)
SN_LIBC_RESULT6(void *, mmap, void *, size_t, int, int, int, off_t)
SN_LIBC_RESULT2(int, munmap, void *, size_t)
SN_LIBC_RESULT3(int, mprotect, void *, size_t, int)
SN_LIBC_RESULT3(int, madvise, void *, size_t, int)
SN_LIBC_RESULT3(int, mincore, void *, size_t, void *)

// The process: its end, its identity, its limits and its image. A
// system call by number takes six arguments always.
SN_LIBC_ENDING1(exit, int)
SN_LIBC_ENDING1(_exit, int)
SN_LIBC_ENDING0(abort)
SN_LIBC_RESULT0(pid_t, getpid)
SN_LIBC_RESULT0(pid_t, getppid)
SN_LIBC_RESULT0(uid_t, getuid)
SN_LIBC_RESULT0(gid_t, getgid)
SN_LIBC_RESULT2(int, getrlimit, int, struct rlimit *)
SN_LIBC_RESULT2(int, setrlimit, int, const struct rlimit *)
SN_LIBC_RESULT1(long, sysconf, int)
SN_LIBC_RESULT2(int, gethostname, char *, size_t)
#if defined(__APPLE__)
SN_LIBC_RESULT4(uint8_t *, getsectiondata, const struct mach_header_64 *, const char *, const char *, unsigned long *)
SN_LIBC_RESULT2(int, _NSGetExecutablePath, char *, uint32_t *)
SN_LIBC_RESULT5(int, sysctlbyname, const char *, void *, size_t *, void *, size_t)
#else
SN_LIBC_RESULT1(unsigned long, getauxval, unsigned long)
SN_LIBC_RESULT5(int, prctl, unsigned long, unsigned long, unsigned long, unsigned long, unsigned long)
SN_LIBC_RESULT7(long, syscall, long, long, long, long, long, long, long)
SN_LIBC_RESULT2(int, dl_iterate_phdr, sn_libc_image_visitor, void *)
#endif

// The threads, their locks and conditions, and the wait on a word.
SN_LIBC_RESULT4(int, pthread_create, pthread_t *, const pthread_attr_t *, sn_libc_thread_main, void *)
SN_LIBC_RESULT0(pthread_t, pthread_self)
SN_LIBC_RESULT1(int, pthread_attr_init, pthread_attr_t *)
SN_LIBC_RESULT1(int, pthread_attr_destroy, pthread_attr_t *)
SN_LIBC_RESULT2(int, pthread_attr_setdetachstate, pthread_attr_t *, int)
SN_LIBC_RESULT2(int, pthread_attr_setstacksize, pthread_attr_t *, size_t)
SN_LIBC_RESULT2(int, pthread_mutex_init, pthread_mutex_t *, const pthread_mutexattr_t *)
SN_LIBC_RESULT1(int, pthread_mutex_lock, pthread_mutex_t *)
SN_LIBC_RESULT1(int, pthread_mutex_unlock, pthread_mutex_t *)
SN_LIBC_RESULT2(int, pthread_cond_init, pthread_cond_t *, const pthread_condattr_t *)
SN_LIBC_RESULT1(int, pthread_cond_signal, pthread_cond_t *)
SN_LIBC_RESULT1(int, pthread_cond_broadcast, pthread_cond_t *)
SN_LIBC_RESULT2(int, pthread_cond_wait, pthread_cond_t *, pthread_mutex_t *)
SN_LIBC_RESULT3(int, pthread_cond_timedwait, pthread_cond_t *, pthread_mutex_t *, const struct timespec *)
SN_LIBC_RESULT1(int, pthread_condattr_init, pthread_condattr_t *)
SN_LIBC_RESULT1(int, pthread_condattr_destroy, pthread_condattr_t *)
SN_LIBC_RESULT0(int, sched_yield)
#if defined(__APPLE__)
SN_LIBC_RESULT3(int, pthread_cond_timedwait_relative_np, pthread_cond_t *, pthread_mutex_t *, const struct timespec *)
SN_LIBC_RESULT1(void *, pthread_get_stackaddr_np, pthread_t)
SN_LIBC_RESULT1(size_t, pthread_get_stacksize_np, pthread_t)
SN_LIBC_RESULT4(int, os_sync_wait_on_address, void *, uint64_t, size_t, os_sync_wait_on_address_flags_t)
SN_LIBC_RESULT3(int, os_sync_wake_by_address_any, void *, size_t, os_sync_wake_by_address_flags_t)
#else
SN_LIBC_RESULT2(int, pthread_condattr_setclock, pthread_condattr_t *, clockid_t)
SN_LIBC_RESULT3(int, sched_getaffinity, pid_t, size_t, cpu_set_t *)
SN_LIBC_RESULT1(int, cpu_count, const cpu_set_t *)
#endif

// The signals.
SN_LIBC_RESULT2(sn_libc_signal_handler, signal, int, sn_libc_signal_handler)
SN_LIBC_RESULT3(int, sigaction, int, const struct sigaction *, struct sigaction *)
SN_LIBC_RESULT2(int, sigaltstack, const stack_t *, stack_t *)
SN_LIBC_RESULT1(int, sigemptyset, sigset_t *)
SN_LIBC_RESULT2(int, sigaddset, sigset_t *, int)
SN_LIBC_RESULT3(int, pthread_sigmask, int, const sigset_t *, sigset_t *)
SN_LIBC_RESULT2(int, pthread_kill, pthread_t, int)
SN_LIBC_RESULT2(int, sigwait, const sigset_t *, int *)
SN_LIBC_RESULT1(int, raise, int)
SN_LIBC_RESULT2(int, kill, pid_t, int)

// The programs a program starts, and their pipes.
SN_LIBC_RESULT6(int, posix_spawn, pid_t *, const char *, const posix_spawn_file_actions_t *, const posix_spawnattr_t *,
                char *const *, char *const *)
SN_LIBC_RESULT1(int, posix_spawn_file_actions_init, posix_spawn_file_actions_t *)
SN_LIBC_RESULT1(int, posix_spawn_file_actions_destroy, posix_spawn_file_actions_t *)
SN_LIBC_RESULT3(int, posix_spawn_file_actions_adddup2, posix_spawn_file_actions_t *, int, int)
SN_LIBC_RESULT5(int, posix_spawn_file_actions_addopen, posix_spawn_file_actions_t *, int, const char *, int, mode_t)
#if defined(__APPLE__)
// The call with the np suffix is the one macOS 14.4, the floor, has; the
// SDK of a later macOS marks it deprecated for the one without, which
// that floor lacks.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
#endif
SN_LIBC_RESULT2(int, posix_spawn_file_actions_addchdir_np, posix_spawn_file_actions_t *, const char *)
#if defined(__APPLE__)
#pragma clang diagnostic pop
#endif
SN_LIBC_RESULT1(int, posix_spawnattr_init, posix_spawnattr_t *)
SN_LIBC_RESULT1(int, posix_spawnattr_destroy, posix_spawnattr_t *)
SN_LIBC_RESULT2(int, posix_spawnattr_setflags, posix_spawnattr_t *, short)
SN_LIBC_RESULT2(int, posix_spawnattr_setsigdefault, posix_spawnattr_t *, const sigset_t *)
SN_LIBC_RESULT2(int, posix_spawnattr_setsigmask, posix_spawnattr_t *, const sigset_t *)
SN_LIBC_RESULT3(pid_t, waitpid, pid_t, int *, int)
SN_LIBC_RESULT4(int, waitid, idtype_t, id_t, siginfo_t *, int)
SN_LIBC_RESULT1(int, pipe, int *)
#if defined(__APPLE__)
SN_LIBC_RESULT2(int, posix_spawn_file_actions_addinherit_np, posix_spawn_file_actions_t *, int)
#else
SN_LIBC_RESULT2(int, pipe2, int *, int)
#endif

// The clocks, the sleeps and the pollers.
SN_LIBC_RESULT2(int, clock_gettime, clockid_t, struct timespec *)
SN_LIBC_RESULT2(int, nanosleep, const struct timespec *, struct timespec *)
SN_LIBC_RESULT3(int, poll, struct pollfd *, nfds_t, int)
#if defined(__APPLE__)
SN_LIBC_RESULT1(uint64_t, clock_gettime_nsec_np, clockid_t)
SN_LIBC_RESULT0(int, kqueue)
SN_LIBC_RESULT6(int, kevent, int, const struct kevent *, int, struct kevent *, int, const struct timespec *)
#else
SN_LIBC_RESULT2(int, timerfd_create, int, int)
SN_LIBC_RESULT4(int, timerfd_settime, int, int, const struct itimerspec *, struct itimerspec *)
SN_LIBC_RESULT2(int, eventfd, unsigned int, int)
SN_LIBC_RESULT1(int, epoll_create1, int)
SN_LIBC_RESULT4(int, epoll_ctl, int, int, int, struct epoll_event *)
SN_LIBC_RESULT4(int, epoll_wait, int, struct epoll_event *, int, int)
SN_LIBC_RESULT1(int, inotify_init1, int)
SN_LIBC_RESULT3(int, inotify_add_watch, int, const char *, uint32_t)
#endif

// The files and the directories. An open takes its mode always, fcntl
// one argument, an integer, and ioctl one, a pointer.
SN_LIBC_RESULT3(int, open, const char *, int, mode_t)
SN_LIBC_RESULT4(int, openat, int, const char *, int, mode_t)
SN_LIBC_RESULT1(int, close, int)
SN_LIBC_RESULT3(ssize_t, read, int, void *, size_t)
SN_LIBC_RESULT3(ssize_t, write, int, const void *, size_t)
SN_LIBC_RESULT4(ssize_t, pread, int, void *, size_t, off_t)
SN_LIBC_RESULT4(ssize_t, pwrite, int, const void *, size_t, off_t)
SN_LIBC_RESULT3(off_t, lseek, int, off_t, int)
SN_LIBC_RESULT1(int, fsync, int)
SN_LIBC_RESULT2(int, ftruncate, int, off_t)
SN_LIBC_RESULT2(int, truncate, const char *, off_t)
SN_LIBC_RESULT2(int, fstat, int, struct stat *)
SN_LIBC_RESULT2(int, stat, const char *, struct stat *)
SN_LIBC_RESULT2(int, lstat, const char *, struct stat *)
SN_LIBC_RESULT4(int, fstatat, int, const char *, struct stat *, int)
SN_LIBC_RESULT2(int, chmod, const char *, mode_t)
SN_LIBC_RESULT2(int, mkdir, const char *, mode_t)
SN_LIBC_RESULT1(int, rmdir, const char *)
SN_LIBC_RESULT1(int, unlink, const char *)
SN_LIBC_RESULT3(int, unlinkat, int, const char *, int)
SN_LIBC_RESULT2(int, rename, const char *, const char *)
SN_LIBC_RESULT2(int, link, const char *, const char *)
SN_LIBC_RESULT2(int, symlink, const char *, const char *)
SN_LIBC_RESULT3(ssize_t, readlink, const char *, char *, size_t)
SN_LIBC_RESULT2(char *, getcwd, char *, size_t)
SN_LIBC_RESULT1(int, chdir, const char *)
SN_LIBC_RESULT4(int, utimensat, int, const char *, const struct timespec *, int)
SN_LIBC_RESULT1(DIR *, fdopendir, int)
SN_LIBC_RESULT1(struct dirent *, readdir, DIR *)
SN_LIBC_VOID1(rewinddir, DIR *)
SN_LIBC_RESULT1(int, closedir, DIR *)
SN_LIBC_RESULT1(int, dirfd, DIR *)
SN_LIBC_RESULT2(int, dup2, int, int)
SN_LIBC_RESULT1(int, isatty, int)
SN_LIBC_RESULT3(int, ioctl, int, unsigned long, void *)
SN_LIBC_RESULT2(int, flock, int, int)
SN_LIBC_RESULT3(int, fcntl, int, int, long)
SN_LIBC_RESULT2(char *, realpath, const char *, char *)

// The streams, a number's text and an error's.
SN_LIBC_RESULT1(int, fflush, FILE *)
SN_LIBC_RESULT2(int, fputs, const char *, FILE *)
SN_LIBC_RESULT2(int, fputc, int, FILE *)
SN_LIBC_RESULT4(size_t, fwrite, const void *, size_t, size_t, FILE *)
SN_LIBC_VOID1(flockfile, FILE *)
SN_LIBC_VOID1(funlockfile, FILE *)
SN_LIBC_RESULT3(int, list_fprintf, FILE *, const char *, va_list *)
SN_LIBC_RESULT4(int, list_snprintf, char *, size_t, const char *, va_list *)
SN_LIBC_RESULT3(unsigned long, strtoul, const char *, char **, int)
SN_LIBC_RESULT1(char *, strerror, int)
SN_LIBC_RESULT2(FILE *, fopen, const char *, const char *)
SN_LIBC_RESULT1(int, fclose, FILE *)
SN_LIBC_RESULT3(char *, fgets, char *, int, FILE *)
SN_LIBC_RESULT3(int, list_fscanf, FILE *, const char *, va_list *)
SN_LIBC_RESULT3(int, list_sscanf, const char *, const char *, va_list *)

// The system's random bytes.
SN_LIBC_RESULT2(int, getentropy, void *, size_t)
#if defined(__APPLE__)
SN_LIBC_VOID2(arc4random_buf, void *, size_t)
#else
SN_LIBC_RESULT3(ssize_t, getrandom, void *, size_t, unsigned int)
#endif

// The sockets, the addresses and the names they look up.
SN_LIBC_RESULT3(int, socket, int, int, int)
SN_LIBC_RESULT3(int, bind, int, const struct sockaddr *, socklen_t)
SN_LIBC_RESULT2(int, listen, int, int)
SN_LIBC_RESULT3(int, accept, int, struct sockaddr *, socklen_t *)
SN_LIBC_RESULT3(int, connect, int, const struct sockaddr *, socklen_t)
SN_LIBC_RESULT2(int, shutdown, int, int)
SN_LIBC_RESULT3(int, getsockname, int, struct sockaddr *, socklen_t *)
SN_LIBC_RESULT3(int, getpeername, int, struct sockaddr *, socklen_t *)
SN_LIBC_RESULT5(int, getsockopt, int, int, int, void *, socklen_t *)
SN_LIBC_RESULT5(int, setsockopt, int, int, int, const void *, socklen_t)
SN_LIBC_RESULT4(ssize_t, send, int, const void *, size_t, int)
SN_LIBC_RESULT6(ssize_t, sendto, int, const void *, size_t, int, const struct sockaddr *, socklen_t)
SN_LIBC_RESULT6(ssize_t, recvfrom, int, void *, size_t, int, struct sockaddr *, socklen_t *)
SN_LIBC_RESULT4(int, getaddrinfo, const char *, const char *, const struct addrinfo *, struct addrinfo **)
SN_LIBC_VOID1(freeaddrinfo, struct addrinfo *)
SN_LIBC_RESULT1(const char *, gai_strerror, int)
SN_LIBC_RESULT4(const char *, inet_ntop, int, const void *, char *, socklen_t)
SN_LIBC_RESULT3(int, inet_pton, int, const char *, void *)
SN_LIBC_RESULT2(char *, if_indextoname, unsigned int, char *)
SN_LIBC_RESULT1(unsigned int, if_nametoindex, const char *)
#if defined(__linux__)
SN_LIBC_RESULT4(int, accept4, int, struct sockaddr *, socklen_t *, int)
#endif

#else

// The libraries the functions below come from, beside the system's own
// and the C runtime, which every program links.
#pragma comment(lib, "iphlpapi")
#pragma comment(lib, "ntdll")
#pragma comment(lib, "shell32")
#pragma comment(lib, "synchronization")
#pragma comment(lib, "ws2_32")

// The system's blocks of memory: the C runtime's heap, the process's heap
// and the pages of the address space.
SN_LIBC_RESULT1(void *, malloc, size_t)
SN_LIBC_RESULT2(void *, calloc, size_t, size_t)
SN_LIBC_RESULT2(void *, realloc, void *, size_t)
SN_LIBC_VOID1(free, void *)
SN_LIBC_RESULT2(void *, _aligned_malloc, size_t, size_t)
SN_LIBC_VOID1(_aligned_free, void *)
SN_LIBC_RESULT0(HANDLE, GetProcessHeap)
SN_LIBC_RESULT3(LPVOID, HeapAlloc, HANDLE, DWORD, SIZE_T)
SN_LIBC_RESULT3(BOOL, HeapFree, HANDLE, DWORD, LPVOID)
SN_LIBC_RESULT1(HLOCAL, LocalFree, HLOCAL)
SN_LIBC_RESULT4(LPVOID, VirtualAlloc, LPVOID, SIZE_T, DWORD, DWORD)
SN_LIBC_RESULT3(BOOL, VirtualFree, LPVOID, SIZE_T, DWORD)
SN_LIBC_RESULT3(SIZE_T, VirtualQuery, LPCVOID, PMEMORY_BASIC_INFORMATION, SIZE_T)

// The process: its end, its identity, its image and the libraries it
// loads, its command line and environment, the processors it runs on,
// the system's list of processes, and the console's control events,
// which are Windows' signals.
SN_LIBC_ENDING1(exit, int)
SN_LIBC_ENDING0(abort)
SN_LIBC_ENDING1(ExitProcess, UINT)
SN_LIBC_RESULT0(HANDLE, GetCurrentProcess)
SN_LIBC_RESULT0(DWORD, GetCurrentProcessId)
SN_LIBC_RESULT1(HMODULE, GetModuleHandleW, LPCWSTR)
SN_LIBC_RESULT3(DWORD, GetModuleFileNameW, HMODULE, LPWSTR, DWORD)
SN_LIBC_RESULT3(HMODULE, LoadLibraryExW, LPCWSTR, HANDLE, DWORD)
SN_LIBC_RESULT2(FARPROC, GetProcAddress, HMODULE, LPCSTR)
SN_LIBC_RESULT0(LPWSTR, GetCommandLineW)
SN_LIBC_RESULT2(LPWSTR *, CommandLineToArgvW, LPCWSTR, int *)
SN_LIBC_RESULT0(LPWCH, GetEnvironmentStringsW)
SN_LIBC_RESULT1(BOOL, FreeEnvironmentStringsW, LPWCH)
SN_LIBC_RESULT2(BOOL, SetEnvironmentVariableW, LPCWSTR, LPCWSTR)
SN_LIBC_RESULT3(BOOL, GetComputerNameExW, COMPUTER_NAME_FORMAT, LPWSTR, LPDWORD)
SN_LIBC_VOID1(GetSystemInfo, LPSYSTEM_INFO)
SN_LIBC_RESULT1(DWORD, GetActiveProcessorCount, WORD)
SN_LIBC_RESULT3(BOOL, GetProcessAffinityMask, HANDLE, PDWORD_PTR, PDWORD_PTR)
SN_LIBC_RESULT2(HANDLE, CreateToolhelp32Snapshot, DWORD, DWORD)
SN_LIBC_RESULT2(BOOL, Process32FirstW, HANDLE, LPPROCESSENTRY32W)
SN_LIBC_RESULT2(BOOL, Process32NextW, HANDLE, LPPROCESSENTRY32W)
SN_LIBC_RESULT2(BOOL, SetConsoleCtrlHandler, PHANDLER_ROUTINE, BOOL)
#if defined(__aarch64__)
SN_LIBC_RESULT1(BOOL, IsProcessorFeaturePresent, DWORD)
#endif

// The threads, their locks and conditions, the waits on a word and on
// an event, and a thread's registers, which preemption saves and puts
// back and the trace of a panic unwinds.
SN_LIBC_RESULT6(HANDLE, CreateThread, LPSECURITY_ATTRIBUTES, SIZE_T, LPTHREAD_START_ROUTINE, LPVOID, DWORD, LPDWORD)
SN_LIBC_RESULT0(HANDLE, GetCurrentThread)
SN_LIBC_VOID2(GetCurrentThreadStackLimits, PULONG_PTR, PULONG_PTR)
SN_LIBC_RESULT0(BOOL, SwitchToThread)
SN_LIBC_VOID1(Sleep, DWORD)
SN_LIBC_RESULT1(DWORD, SuspendThread, HANDLE)
SN_LIBC_RESULT1(DWORD, ResumeThread, HANDLE)
SN_LIBC_VOID1(InitializeSRWLock, PSRWLOCK)
SN_LIBC_VOID1(AcquireSRWLockExclusive, PSRWLOCK)
SN_LIBC_VOID1(ReleaseSRWLockExclusive, PSRWLOCK)
SN_LIBC_VOID1(InitializeConditionVariable, PCONDITION_VARIABLE)
SN_LIBC_RESULT4(BOOL, SleepConditionVariableSRW, PCONDITION_VARIABLE, PSRWLOCK, DWORD, ULONG)
SN_LIBC_VOID1(WakeConditionVariable, PCONDITION_VARIABLE)
SN_LIBC_VOID1(WakeAllConditionVariable, PCONDITION_VARIABLE)
SN_LIBC_RESULT4(BOOL, WaitOnAddress, volatile void *, PVOID, SIZE_T, DWORD)
SN_LIBC_VOID1(WakeByAddressSingle, PVOID)
SN_LIBC_RESULT4(HANDLE, CreateEventW, LPSECURITY_ATTRIBUTES, BOOL, BOOL, LPCWSTR)
SN_LIBC_RESULT1(BOOL, SetEvent, HANDLE)
SN_LIBC_RESULT2(DWORD, WaitForSingleObject, HANDLE, DWORD)
SN_LIBC_RESULT2(BOOL, GetThreadContext, HANDLE, LPCONTEXT)
SN_LIBC_RESULT2(BOOL, SetThreadContext, HANDLE, const CONTEXT *)
SN_LIBC_RESULT4(BOOL, InitializeContext, PVOID, DWORD, PCONTEXT *, PDWORD)
SN_LIBC_RESULT3(BOOL, CopyContext, PCONTEXT, DWORD, PCONTEXT)
SN_LIBC_VOID2(RtlRestoreContext, PCONTEXT, struct _EXCEPTION_RECORD *)
#if defined(__x86_64__)
SN_LIBC_RESULT0(DWORD64, GetEnabledXStateFeatures)
SN_LIBC_RESULT2(BOOL, SetXStateFeaturesMask, PCONTEXT, DWORD64)
SN_LIBC_RESULT3(PRUNTIME_FUNCTION, RtlLookupFunctionEntry, DWORD64, PDWORD64, PUNWIND_HISTORY_TABLE)
SN_LIBC_RESULT8(PEXCEPTION_ROUTINE, RtlVirtualUnwind, DWORD, DWORD64, DWORD64, PRUNTIME_FUNCTION, PCONTEXT, PVOID *,
                PDWORD64, PKNONVOLATILE_CONTEXT_POINTERS)
#endif

// The clocks, the timers, and the completion port the poller and the
// scheduler wait on, with the operations it completes.
SN_LIBC_RESULT1(BOOL, QueryPerformanceCounter, LARGE_INTEGER *)
SN_LIBC_RESULT1(BOOL, QueryPerformanceFrequency, LARGE_INTEGER *)
SN_LIBC_VOID1(GetSystemTimePreciseAsFileTime, LPFILETIME)
SN_LIBC_RESULT0(ULONGLONG, GetTickCount64)
SN_LIBC_RESULT1(DWORD, GetDynamicTimeZoneInformation, PDYNAMIC_TIME_ZONE_INFORMATION)
SN_LIBC_RESULT4(HANDLE, CreateWaitableTimerExW, LPSECURITY_ATTRIBUTES, LPCWSTR, DWORD, DWORD)
SN_LIBC_RESULT6(BOOL, SetWaitableTimer, HANDLE, const LARGE_INTEGER *, LONG, PTIMERAPCROUTINE, LPVOID, BOOL)
SN_LIBC_RESULT1(BOOL, CancelWaitableTimer, HANDLE)
SN_LIBC_RESULT4(HANDLE, CreateIoCompletionPort, HANDLE, HANDLE, ULONG_PTR, DWORD)
SN_LIBC_RESULT6(BOOL, GetQueuedCompletionStatusEx, HANDLE, LPOVERLAPPED_ENTRY, ULONG, PULONG, DWORD, BOOL)
SN_LIBC_RESULT4(BOOL, PostQueuedCompletionStatus, HANDLE, DWORD, ULONG_PTR, LPOVERLAPPED)
SN_LIBC_RESULT2(BOOL, SetFileCompletionNotificationModes, HANDLE, UCHAR)
SN_LIBC_RESULT2(BOOL, CancelIoEx, HANDLE, LPOVERLAPPED)
SN_LIBC_RESULT4(BOOL, GetOverlappedResult, HANDLE, LPOVERLAPPED, LPDWORD, BOOL)

// The errors: the thread's last error and an error's text.
// The last error is the thread's, as errno is: a call moved to the
// scheduler's stack runs on the thread the task runs on, so the error
// it leaves is read after the move as after a call in place, and a
// task that goes on on another thread, after a blocking call or a
// preemption, has its last error put back there by the scheduler, as
// errno is. WSAGetLastError reads the same word.
SN_LIBC_RESULT0(DWORD, GetLastError)
SN_LIBC_VOID1(SetLastError, DWORD)
SN_LIBC_RESULT0(int, WSAGetLastError)
SN_LIBC_VOID1(WSASetLastError, int)
SN_LIBC_RESULT7(DWORD, FormatMessageW, DWORD, LPCVOID, DWORD, DWORD, LPWSTR, DWORD, va_list *)
SN_LIBC_RESULT1(ULONG, RtlNtStatusToDosError, NTSTATUS)
SN_LIBC_RESULT1(char *, strerror, int)

// The programs a program starts, their handles and pipes.
SN_LIBC_RESULT10(BOOL, CreateProcessW, LPCWSTR, LPWSTR, LPSECURITY_ATTRIBUTES, LPSECURITY_ATTRIBUTES, BOOL, DWORD,
                 LPVOID, LPCWSTR, LPSTARTUPINFOW, LPPROCESS_INFORMATION)
SN_LIBC_RESULT4(BOOL, InitializeProcThreadAttributeList, LPPROC_THREAD_ATTRIBUTE_LIST, DWORD, DWORD, PSIZE_T)
SN_LIBC_RESULT7(BOOL, UpdateProcThreadAttribute, LPPROC_THREAD_ATTRIBUTE_LIST, DWORD, DWORD_PTR, PVOID, SIZE_T, PVOID,
                PSIZE_T)
SN_LIBC_VOID1(DeleteProcThreadAttributeList, LPPROC_THREAD_ATTRIBUTE_LIST)
SN_LIBC_RESULT2(BOOL, GetExitCodeProcess, HANDLE, LPDWORD)
SN_LIBC_RESULT2(BOOL, TerminateProcess, HANDLE, UINT)
SN_LIBC_RESULT7(BOOL, DuplicateHandle, HANDLE, HANDLE, HANDLE, LPHANDLE, DWORD, BOOL, DWORD)
SN_LIBC_RESULT8(HANDLE, CreateNamedPipeW, LPCWSTR, DWORD, DWORD, DWORD, DWORD, DWORD, DWORD, LPSECURITY_ATTRIBUTES)
SN_LIBC_RESULT1(HANDLE, GetStdHandle, DWORD)
SN_LIBC_RESULT2(BOOL, SetStdHandle, DWORD, HANDLE)

// The files, the directories and the console, and the C runtime's
// descriptors over handles.
SN_LIBC_RESULT7(HANDLE, CreateFileW, LPCWSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD, HANDLE)
SN_LIBC_RESULT1(BOOL, CloseHandle, HANDLE)
SN_LIBC_RESULT5(BOOL, ReadFile, HANDLE, LPVOID, DWORD, LPDWORD, LPOVERLAPPED)
SN_LIBC_RESULT5(BOOL, WriteFile, HANDLE, LPCVOID, DWORD, LPDWORD, LPOVERLAPPED)
SN_LIBC_RESULT1(DWORD, GetFileType, HANDLE)
SN_LIBC_RESULT2(BOOL, GetFileSizeEx, HANDLE, PLARGE_INTEGER)
SN_LIBC_RESULT4(BOOL, SetFilePointerEx, HANDLE, LARGE_INTEGER, PLARGE_INTEGER, DWORD)
SN_LIBC_RESULT1(DWORD, GetFileAttributesW, LPCWSTR)
SN_LIBC_RESULT2(BOOL, SetFileAttributesW, LPCWSTR, DWORD)
SN_LIBC_RESULT2(BOOL, GetFileInformationByHandle, HANDLE, LPBY_HANDLE_FILE_INFORMATION)
SN_LIBC_RESULT4(BOOL, GetFileInformationByHandleEx, HANDLE, FILE_INFO_BY_HANDLE_CLASS, LPVOID, DWORD)
SN_LIBC_RESULT6(BOOL, LockFileEx, HANDLE, DWORD, DWORD, DWORD, DWORD, LPOVERLAPPED)
SN_LIBC_RESULT6(HANDLE, CreateFileMappingW, HANDLE, LPSECURITY_ATTRIBUTES, DWORD, DWORD, DWORD, LPCWSTR)
SN_LIBC_RESULT5(LPVOID, MapViewOfFile, HANDLE, DWORD, DWORD, DWORD, SIZE_T)
SN_LIBC_RESULT1(BOOL, UnmapViewOfFile, LPCVOID)
SN_LIBC_RESULT8(BOOL, ReadDirectoryChangesW, HANDLE, LPVOID, DWORD, BOOL, DWORD, LPDWORD, LPOVERLAPPED,
                LPOVERLAPPED_COMPLETION_ROUTINE)
SN_LIBC_RESULT2(PVOID, AddVectoredExceptionHandler, ULONG, PVECTORED_EXCEPTION_HANDLER)
SN_LIBC_RESULT5(BOOL, UnlockFileEx, HANDLE, DWORD, DWORD, DWORD, LPOVERLAPPED)
SN_LIBC_RESULT4(BOOL, SetFileInformationByHandle, HANDLE, FILE_INFO_BY_HANDLE_CLASS, LPVOID, DWORD)
SN_LIBC_RESULT4(BOOL, SetFileTime, HANDLE, const FILETIME *, const FILETIME *, const FILETIME *)
SN_LIBC_RESULT8(BOOL, DeviceIoControl, HANDLE, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPOVERLAPPED)
SN_LIBC_RESULT2(BOOL, CreateDirectoryW, LPCWSTR, LPSECURITY_ATTRIBUTES)
SN_LIBC_RESULT1(BOOL, RemoveDirectoryW, LPCWSTR)
SN_LIBC_RESULT1(BOOL, DeleteFileW, LPCWSTR)
SN_LIBC_RESULT3(BOOL, MoveFileExW, LPCWSTR, LPCWSTR, DWORD)
SN_LIBC_RESULT3(BOOL, CreateHardLinkW, LPCWSTR, LPCWSTR, LPSECURITY_ATTRIBUTES)
SN_LIBC_RESULT3(BOOLEAN, CreateSymbolicLinkW, LPCWSTR, LPCWSTR, DWORD)
SN_LIBC_RESULT6(HANDLE, FindFirstFileExW, LPCWSTR, FINDEX_INFO_LEVELS, LPVOID, FINDEX_SEARCH_OPS, LPVOID, DWORD)
SN_LIBC_RESULT2(BOOL, FindNextFileW, HANDLE, LPWIN32_FIND_DATAW)
SN_LIBC_RESULT1(BOOL, FindClose, HANDLE)
SN_LIBC_RESULT2(DWORD, GetCurrentDirectoryW, DWORD, LPWSTR)
SN_LIBC_RESULT1(BOOL, SetCurrentDirectoryW, LPCWSTR)
SN_LIBC_RESULT4(DWORD, GetFullPathNameW, LPCWSTR, DWORD, LPWSTR, LPWSTR *)
SN_LIBC_RESULT2(DWORD, GetTempPathW, DWORD, LPWSTR)
SN_LIBC_RESULT2(BOOL, GetConsoleMode, HANDLE, LPDWORD)
SN_LIBC_RESULT2(BOOL, GetConsoleScreenBufferInfo, HANDLE, PCONSOLE_SCREEN_BUFFER_INFO)
SN_LIBC_RESULT5(BOOL, ReadConsoleW, HANDLE, LPVOID, DWORD, LPDWORD, PCONSOLE_READCONSOLE_CONTROL)
SN_LIBC_RESULT5(BOOL, WriteConsoleW, HANDLE, const void *, DWORD, LPDWORD, LPVOID)
SN_LIBC_RESULT2(int, _open_osfhandle, intptr_t, int)
SN_LIBC_RESULT1(intptr_t, _get_osfhandle, int)
SN_LIBC_RESULT1(int, _close, int)
SN_LIBC_RESULT1(int, _commit, int)
SN_LIBC_RESULT2(int, _dup2, int, int)
SN_LIBC_RESULT3(long long, _lseeki64, int, long long, int)
SN_LIBC_RESULT2(int, _setmode, int, int)

// The streams, the texts and the conversions between UTF-8 and UTF-16.
SN_LIBC_RESULT1(FILE *, __acrt_iob_func, unsigned int)
SN_LIBC_RESULT1(int, fflush, FILE *)
SN_LIBC_RESULT2(int, fputs, const char *, FILE *)
SN_LIBC_RESULT2(int, fputc, int, FILE *)
SN_LIBC_RESULT4(size_t, fwrite, const void *, size_t, size_t, FILE *)
SN_LIBC_VOID1(_lock_file, FILE *)
SN_LIBC_VOID1(_unlock_file, FILE *)
SN_LIBC_RESULT3(int, list_fprintf, FILE *, const char *, va_list *)
SN_LIBC_RESULT4(int, list_snprintf, char *, size_t, const char *, va_list *)
SN_LIBC_RESULT4(int, list_swprintf, wchar_t *, size_t, const wchar_t *, va_list *)
SN_LIBC_RESULT3(unsigned long, strtoul, const char *, char **, int)
SN_LIBC_RESULT1(size_t, wcslen, const wchar_t *)
SN_LIBC_RESULT3(int, wcsncmp, const wchar_t *, const wchar_t *, size_t)
SN_LIBC_RESULT6(int, MultiByteToWideChar, UINT, DWORD, LPCCH, int, LPWSTR, int)
SN_LIBC_RESULT8(int, WideCharToMultiByte, UINT, DWORD, LPCWCH, int, LPSTR, int, LPCCH, LPBOOL)

// The sockets, the addresses and the names they look up, and the
// driver the poller asks to watch a socket through.
SN_LIBC_RESULT2(int, WSAStartup, WORD, LPWSADATA)
SN_LIBC_RESULT6(SOCKET, WSASocketW, int, int, int, LPWSAPROTOCOL_INFOW, GROUP, DWORD)
SN_LIBC_RESULT9(int, WSAIoctl, SOCKET, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPWSAOVERLAPPED,
                LPWSAOVERLAPPED_COMPLETION_ROUTINE)
SN_LIBC_RESULT1(int, closesocket, SOCKET)
SN_LIBC_RESULT3(int, ioctlsocket, SOCKET, long, u_long *)
SN_LIBC_RESULT3(int, bind, SOCKET, const struct sockaddr *, int)
SN_LIBC_RESULT2(int, listen, SOCKET, int)
SN_LIBC_RESULT3(SOCKET, accept, SOCKET, struct sockaddr *, int *)
SN_LIBC_RESULT3(int, connect, SOCKET, const struct sockaddr *, int)
SN_LIBC_RESULT2(int, shutdown, SOCKET, int)
SN_LIBC_RESULT3(int, getsockname, SOCKET, struct sockaddr *, int *)
SN_LIBC_RESULT3(int, getpeername, SOCKET, struct sockaddr *, int *)
SN_LIBC_RESULT5(int, getsockopt, SOCKET, int, int, char *, int *)
SN_LIBC_RESULT5(int, setsockopt, SOCKET, int, int, const char *, int)
SN_LIBC_RESULT4(int, send, SOCKET, const char *, int, int)
SN_LIBC_RESULT6(int, sendto, SOCKET, const char *, int, int, const struct sockaddr *, int)
SN_LIBC_RESULT4(int, recv, SOCKET, char *, int, int)
SN_LIBC_RESULT6(int, recvfrom, SOCKET, char *, int, int, struct sockaddr *, int *)
SN_LIBC_RESULT4(INT, GetAddrInfoW, PCWSTR, PCWSTR, const ADDRINFOW *, PADDRINFOW *)
SN_LIBC_VOID1(FreeAddrInfoW, PADDRINFOW)
SN_LIBC_RESULT4(PCSTR, inet_ntop, INT, const void *, PSTR, size_t)
SN_LIBC_RESULT3(INT, inet_pton, INT, PCSTR, PVOID)
SN_LIBC_RESULT2(PCHAR, if_indextoname, NET_IFINDEX, PCHAR)
SN_LIBC_RESULT1(NET_IFINDEX, if_nametoindex, PCSTR)
SN_LIBC_RESULT11(NTSTATUS, NtCreateFile, PHANDLE, ACCESS_MASK, POBJECT_ATTRIBUTES, PIO_STATUS_BLOCK, PLARGE_INTEGER,
                 ULONG, ULONG, ULONG, ULONG, PVOID, ULONG)
SN_LIBC_RESULT10(NTSTATUS, NtDeviceIoControlFile, HANDLE, HANDLE, PIO_APC_ROUTINE, PVOID, PIO_STATUS_BLOCK, ULONG,
                 PVOID, ULONG, PVOID, ULONG)
SN_LIBC_VOID2(RtlInitUnicodeString, PUNICODE_STRING, PCWSTR)

#endif

// The formatted calls, each over the list of its arguments.
SN_HELD int sn_c_fprintf(FILE *stream, const char *format, ...) {
    va_list arguments;
    va_start(arguments, format);
    int written = sn_c_list_fprintf(stream, format, &arguments);
    va_end(arguments);
    return written;
}

SN_HELD int sn_c_snprintf(char *text, size_t room, const char *format, ...) {
    va_list arguments;
    va_start(arguments, format);
    int written = sn_c_list_snprintf(text, room, format, &arguments);
    va_end(arguments);
    return written;
}

#if !defined(_WIN32)
SN_HELD int sn_c_fscanf(FILE *stream, const char *format, ...) {
    va_list arguments;
    va_start(arguments, format);
    int matched = sn_c_list_fscanf(stream, format, &arguments);
    va_end(arguments);
    return matched;
}

SN_HELD int sn_c_sscanf(const char *text, const char *format, ...) {
    va_list arguments;
    va_start(arguments, format);
    int matched = sn_c_list_sscanf(text, format, &arguments);
    va_end(arguments);
    return matched;
}
#else
SN_HELD int sn_c_swprintf(wchar_t *text, size_t room, const wchar_t *format, ...) {
    va_list arguments;
    va_start(arguments, format);
    int written = sn_c_list_swprintf(text, room, format, &arguments);
    va_end(arguments);
    return written;
}
#endif
