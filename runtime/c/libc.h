// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The C library as the runtime calls it: on Linux and macOS the C
// library, and on Windows the system's libraries and Microsoft's C
// runtime, which a Windows program links in. No code of
// the C library runs on a task's small stack, whose size is proved from
// the code the build compiled and no other: every function of the
// library the runtime calls has a function here, sn_c_ and its name,
// that makes the call where it is called when the stack is no small
// stack, and on the scheduler's stack otherwise (libc.c). This header
// includes every header of the system the runtime needs, declares those
// functions, and then gives each library function's name to its
// sn_c_ function, so that a file of the runtime writes malloc or read as
// it always did and calls the runtime's own.
//
// The names are function-like macros, which a declaration in a header
// of the system included after them would be rewritten by: so every
// such header is included here, before them, and a file of the runtime
// includes internal.h, which includes this header, before anything
// else. A name that is not a call, the address of a function passed on
// or a field of a structure, is left as it is. A function the runtime
// does not call has no name here: a file that came to call one would
// call the C library itself, and the analysis of a task's stack gives a
// task that reaches such a call no bound.
//
// What is not a call stays the C library's: environ, stdout and stderr
// are data. The functions over memory and over a text that memory.c
// defines, memcpy, memset, strlen and the others, are the runtime's
// own, read by the analysis as the program's code is, and have no
// function here. On Windows stdout and stderr are calls of the C
// runtime, and go through its function here like any other.
#ifndef SN_LIBC_H
#define SN_LIBC_H

#if !defined(_WIN32)

#include <arpa/inet.h>
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <math.h>
#include <net/if.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <poll.h>
#include <pthread.h>
#include <sched.h>
#include <signal.h>
#include <spawn.h>
#include <stdarg.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/random.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/ucontext.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#if defined(__APPLE__)
#include <mach-o/dyld.h>
#include <mach-o/getsect.h>
#include <mach-o/ldsyms.h>
#include <os/os_sync_wait_on_address.h>
#include <sys/event.h>
#include <sys/sysctl.h>
#else
#include <link.h>
#include <linux/futex.h>
#include <sys/auxv.h>
#include <sys/epoll.h>
#include <sys/eventfd.h>
#include <sys/inotify.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <sys/timerfd.h>
#endif

// The functions a call of the C library takes: a thread's, a signal's
// handler, and on Linux what is called for each image of the program.
typedef void *(*sn_libc_thread_main)(void *argument);
typedef void (*sn_libc_signal_handler)(int number);
#if defined(__linux__)
typedef int (*sn_libc_image_visitor)(struct dl_phdr_info *image, size_t size, void *argument);
#endif

// The system's blocks of memory.
void *sn_c_malloc(size_t size);
void *sn_c_calloc(size_t count, size_t size);
void *sn_c_realloc(void *block, size_t size);
void sn_c_free(void *block);
void *sn_c_aligned_alloc(size_t alignment, size_t size);
int sn_c_posix_memalign(void **block, size_t alignment, size_t size);
void *sn_c_mmap(void *start, size_t size, int protection, int flags, int file, off_t offset);
int sn_c_munmap(void *start, size_t size);
int sn_c_mprotect(void *start, size_t size, int protection);
int sn_c_madvise(void *start, size_t size, int advice);
int sn_c_mincore(void *start, size_t size, void *held);

// The process: its end, its identity, its limits and its image.
_Noreturn void sn_c_exit(int status);
_Noreturn void sn_c__exit(int status);
_Noreturn void sn_c_abort(void);
pid_t sn_c_getpid(void);
pid_t sn_c_getppid(void);
uid_t sn_c_getuid(void);
gid_t sn_c_getgid(void);
int sn_c_getrlimit(int resource, struct rlimit *limit);
int sn_c_setrlimit(int resource, const struct rlimit *limit);
long sn_c_sysconf(int name);
int sn_c_gethostname(char *name, size_t room);
#if defined(__APPLE__)
uint8_t *sn_c_getsectiondata(const struct mach_header_64 *image, const char *segment, const char *section,
                             unsigned long *size);
int sn_c__NSGetExecutablePath(char *path, uint32_t *room);
int sn_c_sysctlbyname(const char *name, void *value, size_t *size, void *set, size_t set_size);
#else
unsigned long sn_c_getauxval(unsigned long kind);
int sn_c_prctl(unsigned long option, unsigned long second, unsigned long third, unsigned long fourth,
               unsigned long fifth);
long sn_c_syscall(long number, long first, long second, long third, long fourth, long fifth, long sixth);
int sn_c_dl_iterate_phdr(sn_libc_image_visitor visit, void *argument);
#endif

// The threads, their locks and conditions, and the wait on a word.
int sn_c_pthread_create(pthread_t *thread, const pthread_attr_t *attributes, sn_libc_thread_main entry, void *argument);
pthread_t sn_c_pthread_self(void);
int sn_c_pthread_attr_init(pthread_attr_t *attributes);
int sn_c_pthread_attr_destroy(pthread_attr_t *attributes);
int sn_c_pthread_attr_setdetachstate(pthread_attr_t *attributes, int state);
int sn_c_pthread_attr_setstacksize(pthread_attr_t *attributes, size_t size);
int sn_c_pthread_mutex_init(pthread_mutex_t *mutex, const pthread_mutexattr_t *attributes);
int sn_c_pthread_mutex_lock(pthread_mutex_t *mutex);
int sn_c_pthread_mutex_unlock(pthread_mutex_t *mutex);
int sn_c_pthread_cond_init(pthread_cond_t *condition, const pthread_condattr_t *attributes);
int sn_c_pthread_cond_signal(pthread_cond_t *condition);
int sn_c_pthread_cond_broadcast(pthread_cond_t *condition);
int sn_c_pthread_cond_wait(pthread_cond_t *condition, pthread_mutex_t *mutex);
int sn_c_pthread_cond_timedwait(pthread_cond_t *condition, pthread_mutex_t *mutex, const struct timespec *until);
int sn_c_pthread_condattr_init(pthread_condattr_t *attributes);
int sn_c_pthread_condattr_destroy(pthread_condattr_t *attributes);
int sn_c_sched_yield(void);
#if defined(__APPLE__)
int sn_c_pthread_cond_timedwait_relative_np(pthread_cond_t *condition, pthread_mutex_t *mutex,
                                            const struct timespec *span);
void *sn_c_pthread_get_stackaddr_np(pthread_t thread);
size_t sn_c_pthread_get_stacksize_np(pthread_t thread);
int sn_c_os_sync_wait_on_address(void *word, uint64_t value, size_t size, os_sync_wait_on_address_flags_t flags);
int sn_c_os_sync_wake_by_address_any(void *word, size_t size, os_sync_wake_by_address_flags_t flags);
#else
int sn_c_pthread_condattr_setclock(pthread_condattr_t *attributes, clockid_t which);
int sn_c_sched_getaffinity(pid_t process, size_t size, cpu_set_t *processors);
int sn_c_cpu_count(const cpu_set_t *processors);
#endif

// The signals.
sn_libc_signal_handler sn_c_signal(int number, sn_libc_signal_handler handler);
int sn_c_sigaction(int number, const struct sigaction *action, struct sigaction *before);
int sn_c_sigaltstack(const stack_t *stack, stack_t *before);
int sn_c_sigemptyset(sigset_t *signals);
int sn_c_sigaddset(sigset_t *signals, int number);
int sn_c_pthread_sigmask(int how, const sigset_t *signals, sigset_t *before);
int sn_c_pthread_kill(pthread_t thread, int number);
int sn_c_sigwait(const sigset_t *signals, int *number);
int sn_c_raise(int number);
int sn_c_kill(pid_t process, int number);

// The programs a program starts, and their pipes.
int sn_c_posix_spawn(pid_t *process, const char *path, const posix_spawn_file_actions_t *actions,
                     const posix_spawnattr_t *attributes, char *const *arguments, char *const *environment);
int sn_c_posix_spawn_file_actions_init(posix_spawn_file_actions_t *actions);
int sn_c_posix_spawn_file_actions_destroy(posix_spawn_file_actions_t *actions);
int sn_c_posix_spawn_file_actions_adddup2(posix_spawn_file_actions_t *actions, int file, int as);
int sn_c_posix_spawn_file_actions_addopen(posix_spawn_file_actions_t *actions, int as, const char *path, int flags,
                                          mode_t mode);
int sn_c_posix_spawn_file_actions_addchdir_np(posix_spawn_file_actions_t *actions, const char *directory);
int sn_c_posix_spawnattr_init(posix_spawnattr_t *attributes);
int sn_c_posix_spawnattr_destroy(posix_spawnattr_t *attributes);
int sn_c_posix_spawnattr_setflags(posix_spawnattr_t *attributes, short flags);
int sn_c_posix_spawnattr_setsigdefault(posix_spawnattr_t *attributes, const sigset_t *signals);
int sn_c_posix_spawnattr_setsigmask(posix_spawnattr_t *attributes, const sigset_t *signals);
pid_t sn_c_waitpid(pid_t process, int *status, int options);
int sn_c_waitid(idtype_t kind, id_t process, siginfo_t *status, int options);
int sn_c_pipe(int *ends);
#if defined(__APPLE__)
int sn_c_posix_spawn_file_actions_addinherit_np(posix_spawn_file_actions_t *actions, int file);
#else
int sn_c_pipe2(int *ends, int flags);
#endif

// The clocks, the sleeps and the pollers.
int sn_c_clock_gettime(clockid_t which, struct timespec *reading);
int sn_c_nanosleep(const struct timespec *span, struct timespec *left);
int sn_c_poll(struct pollfd *files, nfds_t count, int milliseconds);
#if defined(__APPLE__)
uint64_t sn_c_clock_gettime_nsec_np(clockid_t which);
int sn_c_kqueue(void);
int sn_c_kevent(int queue, const struct kevent *changes, int change_count, struct kevent *events, int event_room,
                const struct timespec *span);
#else
int sn_c_timerfd_create(int which, int flags);
int sn_c_timerfd_settime(int timer, int flags, const struct itimerspec *value, struct itimerspec *before);
int sn_c_eventfd(unsigned int count, int flags);
int sn_c_epoll_create1(int flags);
int sn_c_epoll_ctl(int poller, int operation, int file, struct epoll_event *event);
int sn_c_epoll_wait(int poller, struct epoll_event *events, int room, int milliseconds);
int sn_c_inotify_init1(int flags);
int sn_c_inotify_add_watch(int watch, const char *path, uint32_t mask);
#endif

// The files and the directories. An open takes its mode always, fcntl
// one argument, an integer, and ioctl one, a pointer.
int sn_c_open(const char *path, int flags, mode_t mode);
int sn_c_openat(int directory, const char *path, int flags, mode_t mode);
int sn_c_close(int file);
ssize_t sn_c_read(int file, void *bytes, size_t count);
ssize_t sn_c_write(int file, const void *bytes, size_t count);
ssize_t sn_c_pread(int file, void *bytes, size_t count, off_t offset);
ssize_t sn_c_pwrite(int file, const void *bytes, size_t count, off_t offset);
off_t sn_c_lseek(int file, off_t offset, int from);
int sn_c_fsync(int file);
int sn_c_ftruncate(int file, off_t size);
int sn_c_truncate(const char *path, off_t size);
int sn_c_fstat(int file, struct stat *facts);
int sn_c_stat(const char *path, struct stat *facts);
int sn_c_lstat(const char *path, struct stat *facts);
int sn_c_fstatat(int directory, const char *path, struct stat *facts, int flags);
int sn_c_chmod(const char *path, mode_t mode);
int sn_c_mkdir(const char *path, mode_t mode);
int sn_c_rmdir(const char *path);
int sn_c_unlink(const char *path);
int sn_c_unlinkat(int directory, const char *path, int flags);
int sn_c_rename(const char *from, const char *to);
int sn_c_link(const char *from, const char *to);
int sn_c_symlink(const char *target, const char *path);
ssize_t sn_c_readlink(const char *path, char *target, size_t room);
char *sn_c_getcwd(char *path, size_t room);
int sn_c_chdir(const char *path);
int sn_c_utimensat(int directory, const char *path, const struct timespec *times, int flags);
DIR *sn_c_fdopendir(int file);
struct dirent *sn_c_readdir(DIR *directory);
void sn_c_rewinddir(DIR *directory);
int sn_c_closedir(DIR *directory);
int sn_c_dirfd(DIR *directory);
int sn_c_dup2(int file, int as);
int sn_c_isatty(int file);
int sn_c_ioctl(int file, unsigned long request, void *argument);
int sn_c_flock(int file, int operation);
int sn_c_fcntl(int file, int command, long argument);
char *sn_c_realpath(const char *path, char *resolved);

// The streams, a number's text and an error's. The formatted calls take
// their arguments as the C library's take them.
int sn_c_fflush(FILE *stream);
int sn_c_fputs(const char *text, FILE *stream);
int sn_c_fputc(int byte, FILE *stream);
size_t sn_c_fwrite(const void *bytes, size_t size, size_t count, FILE *stream);
void sn_c_flockfile(FILE *stream);
void sn_c_funlockfile(FILE *stream);
int sn_c_fprintf(FILE *stream, const char *format, ...) __attribute__((format(printf, 2, 3)));
int sn_c_snprintf(char *text, size_t room, const char *format, ...) __attribute__((format(printf, 3, 4)));
unsigned long sn_c_strtoul(const char *text, char **end, int base);
char *sn_c_strerror(int code);
FILE *sn_c_fopen(const char *path, const char *mode);
int sn_c_fclose(FILE *stream);
char *sn_c_fgets(char *line, int room, FILE *stream);
int sn_c_fscanf(FILE *stream, const char *format, ...) __attribute__((format(scanf, 2, 3)));
int sn_c_sscanf(const char *text, const char *format, ...) __attribute__((format(scanf, 2, 3)));

// The system's random bytes.
int sn_c_getentropy(void *bytes, size_t count);
#if defined(__APPLE__)
void sn_c_arc4random_buf(void *bytes, size_t count);
#else
ssize_t sn_c_getrandom(void *bytes, size_t count, unsigned int flags);
#endif

// The sockets, the addresses and the names they look up.
int sn_c_socket(int family, int kind, int protocol);
int sn_c_bind(int endpoint, const struct sockaddr *address, socklen_t size);
int sn_c_listen(int endpoint, int backlog);
int sn_c_accept(int endpoint, struct sockaddr *address, socklen_t *size);
int sn_c_connect(int endpoint, const struct sockaddr *address, socklen_t size);
int sn_c_shutdown(int endpoint, int how);
int sn_c_getsockname(int endpoint, struct sockaddr *address, socklen_t *size);
int sn_c_getpeername(int endpoint, struct sockaddr *address, socklen_t *size);
int sn_c_getsockopt(int endpoint, int level, int option, void *value, socklen_t *size);
int sn_c_setsockopt(int endpoint, int level, int option, const void *value, socklen_t size);
ssize_t sn_c_send(int endpoint, const void *bytes, size_t count, int flags);
ssize_t sn_c_sendto(int endpoint, const void *bytes, size_t count, int flags, const struct sockaddr *address,
                    socklen_t size);
ssize_t sn_c_recvfrom(int endpoint, void *bytes, size_t count, int flags, struct sockaddr *address, socklen_t *size);
int sn_c_getaddrinfo(const char *host, const char *service, const struct addrinfo *hints, struct addrinfo **found);
void sn_c_freeaddrinfo(struct addrinfo *found);
const char *sn_c_gai_strerror(int code);
const char *sn_c_inet_ntop(int family, const void *address, char *text, socklen_t room);
int sn_c_inet_pton(int family, const char *text, void *address);
char *sn_c_if_indextoname(unsigned int number, char *name);
unsigned int sn_c_if_nametoindex(const char *name);
#if defined(__linux__)
int sn_c_accept4(int endpoint, struct sockaddr *address, socklen_t *size, int flags);
#endif

// The halves of a call the runtime makes itself where it knows the
// stack is no small stack, a clock read inside a move it made already:
// the call, in place, with no look at the stack.
int sn_in_place_clock_gettime(clockid_t which, struct timespec *reading);
#if defined(__APPLE__)
uint64_t sn_in_place_clock_gettime_nsec_np(clockid_t which);
#endif

// libc.c, which makes the calls, keeps the C library's own names.
#if !defined(SN_LIBC_OWN)

// errno is the running task's, wherever it is read: the word the
// thread that runs the task keeps it in, found from the stack
// (internal.h, sn_errno_place).
#undef errno
#define errno (*sn_errno_place())

// The byte orders of an address and a port are swaps of bytes on the
// processors the runtime is built for, written where they are used,
// where some C libraries have a function.
#undef htons
#undef ntohs
#undef htonl
#undef ntohl
#define htons(value) ((uint16_t)__builtin_bswap16((uint16_t)(value)))
#define ntohs(value) ((uint16_t)__builtin_bswap16((uint16_t)(value)))
#define htonl(value) ((uint32_t)__builtin_bswap32((uint32_t)(value)))
#define ntohl(value) ((uint32_t)__builtin_bswap32((uint32_t)(value)))

// The names some systems' headers give as macros of their own.
#undef sigemptyset
#undef sigaddset
#undef CPU_COUNT

#define malloc(...)         sn_c_malloc(__VA_ARGS__)
#define calloc(...)         sn_c_calloc(__VA_ARGS__)
#define realloc(...)        sn_c_realloc(__VA_ARGS__)
#define free(...)           sn_c_free(__VA_ARGS__)
#define aligned_alloc(...)  sn_c_aligned_alloc(__VA_ARGS__)
#define posix_memalign(...) sn_c_posix_memalign(__VA_ARGS__)
#define mmap(...)           sn_c_mmap(__VA_ARGS__)
#define munmap(...)         sn_c_munmap(__VA_ARGS__)
#define mprotect(...)       sn_c_mprotect(__VA_ARGS__)
#define madvise(...)        sn_c_madvise(__VA_ARGS__)
#define mincore(...)        sn_c_mincore(__VA_ARGS__)

#define exit(...)                 sn_c_exit(__VA_ARGS__)
#define _exit(...)                sn_c__exit(__VA_ARGS__)
#define abort(...)                sn_c_abort(__VA_ARGS__)
#define getpid(...)               sn_c_getpid(__VA_ARGS__)
#define getppid(...)              sn_c_getppid(__VA_ARGS__)
#define getuid(...)               sn_c_getuid(__VA_ARGS__)
#define getgid(...)               sn_c_getgid(__VA_ARGS__)
#define getrlimit(...)            sn_c_getrlimit(__VA_ARGS__)
#define setrlimit(...)            sn_c_setrlimit(__VA_ARGS__)
#define sysconf(...)              sn_c_sysconf(__VA_ARGS__)
#define gethostname(...)          sn_c_gethostname(__VA_ARGS__)
#define getsectiondata(...)       sn_c_getsectiondata(__VA_ARGS__)
#define _NSGetExecutablePath(...) sn_c__NSGetExecutablePath(__VA_ARGS__)
#define sysctlbyname(...)         sn_c_sysctlbyname(__VA_ARGS__)
#define getauxval(...)            sn_c_getauxval(__VA_ARGS__)
#define prctl(...)                sn_c_prctl(__VA_ARGS__)
#define syscall(...)              sn_c_syscall(__VA_ARGS__)
#define dl_iterate_phdr(...)      sn_c_dl_iterate_phdr(__VA_ARGS__)

#define pthread_create(...)                     sn_c_pthread_create(__VA_ARGS__)
#define pthread_self(...)                       sn_c_pthread_self(__VA_ARGS__)
#define pthread_attr_init(...)                  sn_c_pthread_attr_init(__VA_ARGS__)
#define pthread_attr_destroy(...)               sn_c_pthread_attr_destroy(__VA_ARGS__)
#define pthread_attr_setdetachstate(...)        sn_c_pthread_attr_setdetachstate(__VA_ARGS__)
#define pthread_attr_setstacksize(...)          sn_c_pthread_attr_setstacksize(__VA_ARGS__)
#define pthread_mutex_init(...)                 sn_c_pthread_mutex_init(__VA_ARGS__)
#define pthread_mutex_lock(...)                 sn_c_pthread_mutex_lock(__VA_ARGS__)
#define pthread_mutex_unlock(...)               sn_c_pthread_mutex_unlock(__VA_ARGS__)
#define pthread_cond_init(...)                  sn_c_pthread_cond_init(__VA_ARGS__)
#define pthread_cond_signal(...)                sn_c_pthread_cond_signal(__VA_ARGS__)
#define pthread_cond_broadcast(...)             sn_c_pthread_cond_broadcast(__VA_ARGS__)
#define pthread_cond_wait(...)                  sn_c_pthread_cond_wait(__VA_ARGS__)
#define pthread_cond_timedwait(...)             sn_c_pthread_cond_timedwait(__VA_ARGS__)
#define pthread_condattr_init(...)              sn_c_pthread_condattr_init(__VA_ARGS__)
#define pthread_condattr_destroy(...)           sn_c_pthread_condattr_destroy(__VA_ARGS__)
#define sched_yield(...)                        sn_c_sched_yield(__VA_ARGS__)
#define pthread_cond_timedwait_relative_np(...) sn_c_pthread_cond_timedwait_relative_np(__VA_ARGS__)
#define pthread_get_stackaddr_np(...)           sn_c_pthread_get_stackaddr_np(__VA_ARGS__)
#define pthread_get_stacksize_np(...)           sn_c_pthread_get_stacksize_np(__VA_ARGS__)
#define os_sync_wait_on_address(...)            sn_c_os_sync_wait_on_address(__VA_ARGS__)
#define os_sync_wake_by_address_any(...)        sn_c_os_sync_wake_by_address_any(__VA_ARGS__)
#define pthread_condattr_setclock(...)          sn_c_pthread_condattr_setclock(__VA_ARGS__)
#define sched_getaffinity(...)                  sn_c_sched_getaffinity(__VA_ARGS__)
#define CPU_COUNT(...)                          sn_c_cpu_count(__VA_ARGS__)

#define signal(...)          sn_c_signal(__VA_ARGS__)
#define sigaction(...)       sn_c_sigaction(__VA_ARGS__)
#define sigaltstack(...)     sn_c_sigaltstack(__VA_ARGS__)
#define sigemptyset(...)     sn_c_sigemptyset(__VA_ARGS__)
#define sigaddset(...)       sn_c_sigaddset(__VA_ARGS__)
#define pthread_sigmask(...) sn_c_pthread_sigmask(__VA_ARGS__)
#define pthread_kill(...)    sn_c_pthread_kill(__VA_ARGS__)
#define sigwait(...)         sn_c_sigwait(__VA_ARGS__)
#define raise(...)           sn_c_raise(__VA_ARGS__)
#define kill(...)            sn_c_kill(__VA_ARGS__)

#define posix_spawn(...)                            sn_c_posix_spawn(__VA_ARGS__)
#define posix_spawn_file_actions_init(...)          sn_c_posix_spawn_file_actions_init(__VA_ARGS__)
#define posix_spawn_file_actions_destroy(...)       sn_c_posix_spawn_file_actions_destroy(__VA_ARGS__)
#define posix_spawn_file_actions_adddup2(...)       sn_c_posix_spawn_file_actions_adddup2(__VA_ARGS__)
#define posix_spawn_file_actions_addopen(...)       sn_c_posix_spawn_file_actions_addopen(__VA_ARGS__)
#define posix_spawn_file_actions_addchdir_np(...)   sn_c_posix_spawn_file_actions_addchdir_np(__VA_ARGS__)
#define posix_spawnattr_init(...)                   sn_c_posix_spawnattr_init(__VA_ARGS__)
#define posix_spawnattr_destroy(...)                sn_c_posix_spawnattr_destroy(__VA_ARGS__)
#define posix_spawnattr_setflags(...)               sn_c_posix_spawnattr_setflags(__VA_ARGS__)
#define posix_spawnattr_setsigdefault(...)          sn_c_posix_spawnattr_setsigdefault(__VA_ARGS__)
#define posix_spawnattr_setsigmask(...)             sn_c_posix_spawnattr_setsigmask(__VA_ARGS__)
#define waitpid(...)                                sn_c_waitpid(__VA_ARGS__)
#define waitid(...)                                 sn_c_waitid(__VA_ARGS__)
#define pipe(...)                                   sn_c_pipe(__VA_ARGS__)
#define posix_spawn_file_actions_addinherit_np(...) sn_c_posix_spawn_file_actions_addinherit_np(__VA_ARGS__)
#define pipe2(...)                                  sn_c_pipe2(__VA_ARGS__)

#define clock_gettime(...)         sn_c_clock_gettime(__VA_ARGS__)
#define nanosleep(...)             sn_c_nanosleep(__VA_ARGS__)
#define poll(...)                  sn_c_poll(__VA_ARGS__)
#define clock_gettime_nsec_np(...) sn_c_clock_gettime_nsec_np(__VA_ARGS__)
#define kqueue(...)                sn_c_kqueue(__VA_ARGS__)
#define kevent(...)                sn_c_kevent(__VA_ARGS__)
#define timerfd_create(...)        sn_c_timerfd_create(__VA_ARGS__)
#define timerfd_settime(...)       sn_c_timerfd_settime(__VA_ARGS__)
#define eventfd(...)               sn_c_eventfd(__VA_ARGS__)
#define epoll_create1(...)         sn_c_epoll_create1(__VA_ARGS__)
#define epoll_ctl(...)             sn_c_epoll_ctl(__VA_ARGS__)
#define epoll_wait(...)            sn_c_epoll_wait(__VA_ARGS__)
#define inotify_init1(...)         sn_c_inotify_init1(__VA_ARGS__)
#define inotify_add_watch(...)     sn_c_inotify_add_watch(__VA_ARGS__)

#define open(...)      sn_c_open(__VA_ARGS__)
#define openat(...)    sn_c_openat(__VA_ARGS__)
#define close(...)     sn_c_close(__VA_ARGS__)
#define read(...)      sn_c_read(__VA_ARGS__)
#define write(...)     sn_c_write(__VA_ARGS__)
#define pread(...)     sn_c_pread(__VA_ARGS__)
#define pwrite(...)    sn_c_pwrite(__VA_ARGS__)
#define lseek(...)     sn_c_lseek(__VA_ARGS__)
#define fsync(...)     sn_c_fsync(__VA_ARGS__)
#define ftruncate(...) sn_c_ftruncate(__VA_ARGS__)
#define truncate(...)  sn_c_truncate(__VA_ARGS__)
#define fstat(...)     sn_c_fstat(__VA_ARGS__)
#define stat(...)      sn_c_stat(__VA_ARGS__)
#define lstat(...)     sn_c_lstat(__VA_ARGS__)
#define fstatat(...)   sn_c_fstatat(__VA_ARGS__)
#define chmod(...)     sn_c_chmod(__VA_ARGS__)
#define mkdir(...)     sn_c_mkdir(__VA_ARGS__)
#define rmdir(...)     sn_c_rmdir(__VA_ARGS__)
#define unlink(...)    sn_c_unlink(__VA_ARGS__)
#define unlinkat(...)  sn_c_unlinkat(__VA_ARGS__)
#define rename(...)    sn_c_rename(__VA_ARGS__)
#define link(...)      sn_c_link(__VA_ARGS__)
#define symlink(...)   sn_c_symlink(__VA_ARGS__)
#define readlink(...)  sn_c_readlink(__VA_ARGS__)
#define getcwd(...)    sn_c_getcwd(__VA_ARGS__)
#define chdir(...)     sn_c_chdir(__VA_ARGS__)
#define utimensat(...) sn_c_utimensat(__VA_ARGS__)
#define fdopendir(...) sn_c_fdopendir(__VA_ARGS__)
#define readdir(...)   sn_c_readdir(__VA_ARGS__)
#define rewinddir(...) sn_c_rewinddir(__VA_ARGS__)
#define closedir(...)  sn_c_closedir(__VA_ARGS__)
#define dirfd(...)     sn_c_dirfd(__VA_ARGS__)
#define dup2(...)      sn_c_dup2(__VA_ARGS__)
#define isatty(...)    sn_c_isatty(__VA_ARGS__)
#define ioctl(...)     sn_c_ioctl(__VA_ARGS__)
#define flock(...)     sn_c_flock(__VA_ARGS__)
#define fcntl(...)     sn_c_fcntl(__VA_ARGS__)
#define realpath(...)  sn_c_realpath(__VA_ARGS__)

#define fflush(...)      sn_c_fflush(__VA_ARGS__)
#define fputs(...)       sn_c_fputs(__VA_ARGS__)
#define fputc(...)       sn_c_fputc(__VA_ARGS__)
#define fwrite(...)      sn_c_fwrite(__VA_ARGS__)
#define flockfile(...)   sn_c_flockfile(__VA_ARGS__)
#define funlockfile(...) sn_c_funlockfile(__VA_ARGS__)
#define fprintf(...)     sn_c_fprintf(__VA_ARGS__)
#define snprintf(...)    sn_c_snprintf(__VA_ARGS__)
#define strtoul(...)     sn_c_strtoul(__VA_ARGS__)
#define strerror(...)    sn_c_strerror(__VA_ARGS__)
#define fopen(...)       sn_c_fopen(__VA_ARGS__)
#define fclose(...)      sn_c_fclose(__VA_ARGS__)
#define fgets(...)       sn_c_fgets(__VA_ARGS__)
#define fscanf(...)      sn_c_fscanf(__VA_ARGS__)
#define sscanf(...)      sn_c_sscanf(__VA_ARGS__)

#define getentropy(...)     sn_c_getentropy(__VA_ARGS__)
#define arc4random_buf(...) sn_c_arc4random_buf(__VA_ARGS__)
#define getrandom(...)      sn_c_getrandom(__VA_ARGS__)

#define socket(...)         sn_c_socket(__VA_ARGS__)
#define bind(...)           sn_c_bind(__VA_ARGS__)
#define listen(...)         sn_c_listen(__VA_ARGS__)
#define accept(...)         sn_c_accept(__VA_ARGS__)
#define connect(...)        sn_c_connect(__VA_ARGS__)
#define shutdown(...)       sn_c_shutdown(__VA_ARGS__)
#define getsockname(...)    sn_c_getsockname(__VA_ARGS__)
#define getpeername(...)    sn_c_getpeername(__VA_ARGS__)
#define getsockopt(...)     sn_c_getsockopt(__VA_ARGS__)
#define setsockopt(...)     sn_c_setsockopt(__VA_ARGS__)
#define send(...)           sn_c_send(__VA_ARGS__)
#define sendto(...)         sn_c_sendto(__VA_ARGS__)
#define recvfrom(...)       sn_c_recvfrom(__VA_ARGS__)
#define getaddrinfo(...)    sn_c_getaddrinfo(__VA_ARGS__)
#define freeaddrinfo(...)   sn_c_freeaddrinfo(__VA_ARGS__)
#define gai_strerror(...)   sn_c_gai_strerror(__VA_ARGS__)
#define inet_ntop(...)      sn_c_inet_ntop(__VA_ARGS__)
#define inet_pton(...)      sn_c_inet_pton(__VA_ARGS__)
#define if_indextoname(...) sn_c_if_indextoname(__VA_ARGS__)
#define if_nametoindex(...) sn_c_if_nametoindex(__VA_ARGS__)
#define accept4(...)        sn_c_accept4(__VA_ARGS__)

#endif

#else

// On Windows the headers of the system's libraries and of the C runtime,
// the sockets' first, and windows.h asked for its lean set, which leaves
// out the sockets' older header that winsock2.h conflicts with.
#define WIN32_LEAN_AND_MEAN
#include <winsock2.h>

#include <ws2tcpip.h>

#include <iphlpapi.h>
#include <mswsock.h>
#include <shellapi.h>
#include <tlhelp32.h>
#include <windows.h>
#include <winioctl.h>
#include <winternl.h>

#include <errno.h>
#include <fcntl.h>
#include <io.h>
#include <limits.h>
#include <malloc.h>
#include <math.h>
#include <signal.h>
#include <stdarg.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <wchar.h>

// Each function is declared with the types of its parameters as the
// system's or the C runtime's own declaration gives them. A function of
// the system is called by the system's convention, which its own
// declaration carries; the sn_c_ functions are plain C functions.

// The system's blocks of memory.
void *sn_c_malloc(size_t);
void *sn_c_calloc(size_t, size_t);
void *sn_c_realloc(void *, size_t);
void sn_c_free(void *);
void *sn_c__aligned_malloc(size_t, size_t);
void sn_c__aligned_free(void *);
HANDLE sn_c_GetProcessHeap(void);
LPVOID sn_c_HeapAlloc(HANDLE, DWORD, SIZE_T);
BOOL sn_c_HeapFree(HANDLE, DWORD, LPVOID);
HLOCAL sn_c_LocalFree(HLOCAL);
LPVOID sn_c_VirtualAlloc(LPVOID, SIZE_T, DWORD, DWORD);
BOOL sn_c_VirtualFree(LPVOID, SIZE_T, DWORD);
SIZE_T sn_c_VirtualQuery(LPCVOID, PMEMORY_BASIC_INFORMATION, SIZE_T);

// The process: its end, its identity, its image and the libraries it
// loads, its command line and environment, the processors, the
// system's list of processes, and the console's control events.
_Noreturn void sn_c_exit(int);
_Noreturn void sn_c_abort(void);
_Noreturn void sn_c_ExitProcess(UINT);
HANDLE sn_c_GetCurrentProcess(void);
DWORD sn_c_GetCurrentProcessId(void);
HMODULE sn_c_GetModuleHandleW(LPCWSTR);
DWORD sn_c_GetModuleFileNameW(HMODULE, LPWSTR, DWORD);
HMODULE sn_c_LoadLibraryExW(LPCWSTR, HANDLE, DWORD);
FARPROC sn_c_GetProcAddress(HMODULE, LPCSTR);
LPWSTR sn_c_GetCommandLineW(void);
LPWSTR *sn_c_CommandLineToArgvW(LPCWSTR, int *);
LPWCH sn_c_GetEnvironmentStringsW(void);
BOOL sn_c_FreeEnvironmentStringsW(LPWCH);
BOOL sn_c_SetEnvironmentVariableW(LPCWSTR, LPCWSTR);
BOOL sn_c_GetComputerNameExW(COMPUTER_NAME_FORMAT, LPWSTR, LPDWORD);
void sn_c_GetSystemInfo(LPSYSTEM_INFO);
DWORD sn_c_GetActiveProcessorCount(WORD);
BOOL sn_c_GetProcessAffinityMask(HANDLE, PDWORD_PTR, PDWORD_PTR);
HANDLE sn_c_CreateToolhelp32Snapshot(DWORD, DWORD);
BOOL sn_c_Process32FirstW(HANDLE, LPPROCESSENTRY32W);
BOOL sn_c_Process32NextW(HANDLE, LPPROCESSENTRY32W);
BOOL sn_c_SetConsoleCtrlHandler(PHANDLER_ROUTINE, BOOL);
#if defined(__aarch64__)
BOOL sn_c_IsProcessorFeaturePresent(DWORD);
#endif

// The threads, their locks and conditions, the waits on a word and on
// an event, and a thread's registers.
HANDLE sn_c_CreateThread(LPSECURITY_ATTRIBUTES, SIZE_T, LPTHREAD_START_ROUTINE, LPVOID, DWORD, LPDWORD);
HANDLE sn_c_GetCurrentThread(void);
void sn_c_GetCurrentThreadStackLimits(PULONG_PTR, PULONG_PTR);
BOOL sn_c_SwitchToThread(void);
void sn_c_Sleep(DWORD);
DWORD sn_c_SuspendThread(HANDLE);
DWORD sn_c_ResumeThread(HANDLE);
void sn_c_InitializeSRWLock(PSRWLOCK);
void sn_c_AcquireSRWLockExclusive(PSRWLOCK);
void sn_c_ReleaseSRWLockExclusive(PSRWLOCK);
void sn_c_InitializeConditionVariable(PCONDITION_VARIABLE);
BOOL sn_c_SleepConditionVariableSRW(PCONDITION_VARIABLE, PSRWLOCK, DWORD, ULONG);
void sn_c_WakeConditionVariable(PCONDITION_VARIABLE);
void sn_c_WakeAllConditionVariable(PCONDITION_VARIABLE);
BOOL sn_c_WaitOnAddress(volatile void *, PVOID, SIZE_T, DWORD);
void sn_c_WakeByAddressSingle(PVOID);
HANDLE sn_c_CreateEventW(LPSECURITY_ATTRIBUTES, BOOL, BOOL, LPCWSTR);
BOOL sn_c_SetEvent(HANDLE);
DWORD sn_c_WaitForSingleObject(HANDLE, DWORD);
BOOL sn_c_GetThreadContext(HANDLE, LPCONTEXT);
BOOL sn_c_SetThreadContext(HANDLE, const CONTEXT *);
BOOL sn_c_InitializeContext(PVOID, DWORD, PCONTEXT *, PDWORD);
BOOL sn_c_CopyContext(PCONTEXT, DWORD, PCONTEXT);
void sn_c_RtlRestoreContext(PCONTEXT, struct _EXCEPTION_RECORD *);
#if defined(__x86_64__)
DWORD64 sn_c_GetEnabledXStateFeatures(void);
BOOL sn_c_SetXStateFeaturesMask(PCONTEXT, DWORD64);
PRUNTIME_FUNCTION sn_c_RtlLookupFunctionEntry(DWORD64, PDWORD64, PUNWIND_HISTORY_TABLE);
PEXCEPTION_ROUTINE sn_c_RtlVirtualUnwind(DWORD, DWORD64, DWORD64, PRUNTIME_FUNCTION, PCONTEXT, PVOID *, PDWORD64,
                                         PKNONVOLATILE_CONTEXT_POINTERS);
#endif

// The clocks, the timers and the completion port.
BOOL sn_c_QueryPerformanceCounter(LARGE_INTEGER *);
BOOL sn_c_QueryPerformanceFrequency(LARGE_INTEGER *);
void sn_c_GetSystemTimePreciseAsFileTime(LPFILETIME);
ULONGLONG sn_c_GetTickCount64(void);
DWORD sn_c_GetDynamicTimeZoneInformation(PDYNAMIC_TIME_ZONE_INFORMATION);
HANDLE sn_c_CreateWaitableTimerExW(LPSECURITY_ATTRIBUTES, LPCWSTR, DWORD, DWORD);
BOOL sn_c_SetWaitableTimer(HANDLE, const LARGE_INTEGER *, LONG, PTIMERAPCROUTINE, LPVOID, BOOL);
BOOL sn_c_CancelWaitableTimer(HANDLE);
HANDLE sn_c_CreateIoCompletionPort(HANDLE, HANDLE, ULONG_PTR, DWORD);
BOOL sn_c_GetQueuedCompletionStatusEx(HANDLE, LPOVERLAPPED_ENTRY, ULONG, PULONG, DWORD, BOOL);
BOOL sn_c_PostQueuedCompletionStatus(HANDLE, DWORD, ULONG_PTR, LPOVERLAPPED);
BOOL sn_c_SetFileCompletionNotificationModes(HANDLE, UCHAR);
BOOL sn_c_CancelIoEx(HANDLE, LPOVERLAPPED);
BOOL sn_c_GetOverlappedResult(HANDLE, LPOVERLAPPED, LPDWORD, BOOL);

// The errors: the thread's last error and an error's text.
DWORD sn_c_GetLastError(void);
void sn_c_SetLastError(DWORD);
int sn_c_WSAGetLastError(void);
void sn_c_WSASetLastError(int);
DWORD sn_c_FormatMessageW(DWORD, LPCVOID, DWORD, DWORD, LPWSTR, DWORD, va_list *);
ULONG sn_c_RtlNtStatusToDosError(NTSTATUS);
char *sn_c_strerror(int);

// The programs a program starts, their handles and pipes.
BOOL sn_c_CreateProcessW(LPCWSTR, LPWSTR, LPSECURITY_ATTRIBUTES, LPSECURITY_ATTRIBUTES, BOOL, DWORD, LPVOID, LPCWSTR,
                         LPSTARTUPINFOW, LPPROCESS_INFORMATION);
BOOL sn_c_InitializeProcThreadAttributeList(LPPROC_THREAD_ATTRIBUTE_LIST, DWORD, DWORD, PSIZE_T);
BOOL sn_c_UpdateProcThreadAttribute(LPPROC_THREAD_ATTRIBUTE_LIST, DWORD, DWORD_PTR, PVOID, SIZE_T, PVOID, PSIZE_T);
void sn_c_DeleteProcThreadAttributeList(LPPROC_THREAD_ATTRIBUTE_LIST);
BOOL sn_c_GetExitCodeProcess(HANDLE, LPDWORD);
BOOL sn_c_TerminateProcess(HANDLE, UINT);
BOOL sn_c_DuplicateHandle(HANDLE, HANDLE, HANDLE, LPHANDLE, DWORD, BOOL, DWORD);
HANDLE sn_c_CreateNamedPipeW(LPCWSTR, DWORD, DWORD, DWORD, DWORD, DWORD, DWORD, LPSECURITY_ATTRIBUTES);
HANDLE sn_c_GetStdHandle(DWORD);
BOOL sn_c_SetStdHandle(DWORD, HANDLE);

// The files, the directories and the console, and the C runtime's
// descriptors over handles.
HANDLE sn_c_CreateFileW(LPCWSTR, DWORD, DWORD, LPSECURITY_ATTRIBUTES, DWORD, DWORD, HANDLE);
BOOL sn_c_CloseHandle(HANDLE);
BOOL sn_c_ReadFile(HANDLE, LPVOID, DWORD, LPDWORD, LPOVERLAPPED);
BOOL sn_c_WriteFile(HANDLE, LPCVOID, DWORD, LPDWORD, LPOVERLAPPED);
DWORD sn_c_GetFileType(HANDLE);
BOOL sn_c_GetFileSizeEx(HANDLE, PLARGE_INTEGER);
BOOL sn_c_SetFilePointerEx(HANDLE, LARGE_INTEGER, PLARGE_INTEGER, DWORD);
DWORD sn_c_GetFileAttributesW(LPCWSTR);
BOOL sn_c_SetFileAttributesW(LPCWSTR, DWORD);
BOOL sn_c_GetFileInformationByHandle(HANDLE, LPBY_HANDLE_FILE_INFORMATION);
BOOL sn_c_GetFileInformationByHandleEx(HANDLE, FILE_INFO_BY_HANDLE_CLASS, LPVOID, DWORD);
BOOL sn_c_LockFileEx(HANDLE, DWORD, DWORD, DWORD, DWORD, LPOVERLAPPED);
HANDLE sn_c_CreateFileMappingW(HANDLE, LPSECURITY_ATTRIBUTES, DWORD, DWORD, DWORD, LPCWSTR);
LPVOID sn_c_MapViewOfFile(HANDLE, DWORD, DWORD, DWORD, SIZE_T);
BOOL sn_c_UnmapViewOfFile(LPCVOID);
BOOL sn_c_ReadDirectoryChangesW(HANDLE, LPVOID, DWORD, BOOL, DWORD, LPDWORD, LPOVERLAPPED,
                                LPOVERLAPPED_COMPLETION_ROUTINE);
PVOID sn_c_AddVectoredExceptionHandler(ULONG, PVECTORED_EXCEPTION_HANDLER);
BOOL sn_c_UnlockFileEx(HANDLE, DWORD, DWORD, DWORD, LPOVERLAPPED);
BOOL sn_c_SetFileInformationByHandle(HANDLE, FILE_INFO_BY_HANDLE_CLASS, LPVOID, DWORD);
BOOL sn_c_SetFileTime(HANDLE, const FILETIME *, const FILETIME *, const FILETIME *);
BOOL sn_c_DeviceIoControl(HANDLE, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPOVERLAPPED);
BOOL sn_c_CreateDirectoryW(LPCWSTR, LPSECURITY_ATTRIBUTES);
BOOL sn_c_RemoveDirectoryW(LPCWSTR);
BOOL sn_c_DeleteFileW(LPCWSTR);
BOOL sn_c_MoveFileExW(LPCWSTR, LPCWSTR, DWORD);
BOOL sn_c_CreateHardLinkW(LPCWSTR, LPCWSTR, LPSECURITY_ATTRIBUTES);
BOOLEAN sn_c_CreateSymbolicLinkW(LPCWSTR, LPCWSTR, DWORD);
HANDLE sn_c_FindFirstFileExW(LPCWSTR, FINDEX_INFO_LEVELS, LPVOID, FINDEX_SEARCH_OPS, LPVOID, DWORD);
BOOL sn_c_FindNextFileW(HANDLE, LPWIN32_FIND_DATAW);
BOOL sn_c_FindClose(HANDLE);
DWORD sn_c_GetCurrentDirectoryW(DWORD, LPWSTR);
BOOL sn_c_SetCurrentDirectoryW(LPCWSTR);
DWORD sn_c_GetFullPathNameW(LPCWSTR, DWORD, LPWSTR, LPWSTR *);
DWORD sn_c_GetTempPathW(DWORD, LPWSTR);
BOOL sn_c_GetConsoleMode(HANDLE, LPDWORD);
BOOL sn_c_GetConsoleScreenBufferInfo(HANDLE, PCONSOLE_SCREEN_BUFFER_INFO);
BOOL sn_c_ReadConsoleW(HANDLE, LPVOID, DWORD, LPDWORD, PCONSOLE_READCONSOLE_CONTROL);
BOOL sn_c_WriteConsoleW(HANDLE, const void *, DWORD, LPDWORD, LPVOID);
int sn_c__open_osfhandle(intptr_t, int);
intptr_t sn_c__get_osfhandle(int);
int sn_c__close(int);
int sn_c__commit(int);
int sn_c__dup2(int, int);
long long sn_c__lseeki64(int, long long, int);
int sn_c__setmode(int, int);

// The streams, the texts and the conversions between UTF-8 and UTF-16.
// The formatted calls take their arguments as the C runtime's take
// them.
FILE *sn_c___acrt_iob_func(unsigned int);
int sn_c_fflush(FILE *);
int sn_c_fputs(const char *, FILE *);
int sn_c_fputc(int, FILE *);
size_t sn_c_fwrite(const void *, size_t, size_t, FILE *);
void sn_c__lock_file(FILE *);
void sn_c__unlock_file(FILE *);
int sn_c_fprintf(FILE *stream, const char *format, ...) __attribute__((format(printf, 2, 3)));
int sn_c_snprintf(char *text, size_t room, const char *format, ...) __attribute__((format(printf, 3, 4)));
int sn_c_swprintf(wchar_t *text, size_t room, const wchar_t *format, ...);
unsigned long sn_c_strtoul(const char *, char **, int);
size_t sn_c_wcslen(const wchar_t *);
int sn_c_wcsncmp(const wchar_t *, const wchar_t *, size_t);
int sn_c_MultiByteToWideChar(UINT, DWORD, LPCCH, int, LPWSTR, int);
int sn_c_WideCharToMultiByte(UINT, DWORD, LPCWCH, int, LPSTR, int, LPCCH, LPBOOL);

// The sockets, the addresses and the names they look up, and the
// driver the poller watches a socket through.
int sn_c_WSAStartup(WORD, LPWSADATA);
SOCKET sn_c_WSASocketW(int, int, int, LPWSAPROTOCOL_INFOW, GROUP, DWORD);
int sn_c_WSAIoctl(SOCKET, DWORD, LPVOID, DWORD, LPVOID, DWORD, LPDWORD, LPWSAOVERLAPPED,
                  LPWSAOVERLAPPED_COMPLETION_ROUTINE);
int sn_c_closesocket(SOCKET);
int sn_c_ioctlsocket(SOCKET, long, u_long *);
int sn_c_bind(SOCKET, const struct sockaddr *, int);
int sn_c_listen(SOCKET, int);
SOCKET sn_c_accept(SOCKET, struct sockaddr *, int *);
int sn_c_connect(SOCKET, const struct sockaddr *, int);
int sn_c_shutdown(SOCKET, int);
int sn_c_getsockname(SOCKET, struct sockaddr *, int *);
int sn_c_getpeername(SOCKET, struct sockaddr *, int *);
int sn_c_getsockopt(SOCKET, int, int, char *, int *);
int sn_c_setsockopt(SOCKET, int, int, const char *, int);
int sn_c_send(SOCKET, const char *, int, int);
int sn_c_sendto(SOCKET, const char *, int, int, const struct sockaddr *, int);
int sn_c_recv(SOCKET, char *, int, int);
int sn_c_recvfrom(SOCKET, char *, int, int, struct sockaddr *, int *);
INT sn_c_GetAddrInfoW(PCWSTR, PCWSTR, const ADDRINFOW *, PADDRINFOW *);
void sn_c_FreeAddrInfoW(PADDRINFOW);
PCSTR sn_c_inet_ntop(INT, const void *, PSTR, size_t);
INT sn_c_inet_pton(INT, PCSTR, PVOID);
PCHAR sn_c_if_indextoname(NET_IFINDEX, PCHAR);
NET_IFINDEX sn_c_if_nametoindex(PCSTR);
NTSTATUS sn_c_NtCreateFile(PHANDLE, ACCESS_MASK, POBJECT_ATTRIBUTES, PIO_STATUS_BLOCK, PLARGE_INTEGER, ULONG, ULONG,
                           ULONG, ULONG, PVOID, ULONG);
NTSTATUS sn_c_NtDeviceIoControlFile(HANDLE, HANDLE, PIO_APC_ROUTINE, PVOID, PIO_STATUS_BLOCK, ULONG, PVOID, ULONG,
                                    PVOID, ULONG);
void sn_c_RtlInitUnicodeString(PUNICODE_STRING, PCWSTR);

// libc.c, which makes the calls, keeps the system's own names.
#if !defined(SN_LIBC_OWN)

// errno is the running task's, wherever it is read: the word the
// thread that runs the task keeps it in, found from the stack
// (internal.h, sn_errno_place).
#undef errno
#define errno (*sn_errno_place())

// The byte orders of an address and a port are swaps of bytes on the
// processors the runtime is built for, and the sign of a float is its
// top bit, each read where it is used, where the system's libraries
// have a function.
#undef htons
#undef ntohs
#undef htonl
#undef ntohl
#undef signbit
#define htons(value)   ((uint16_t)__builtin_bswap16((uint16_t)(value)))
#define ntohs(value)   ((uint16_t)__builtin_bswap16((uint16_t)(value)))
#define htonl(value)   ((uint32_t)__builtin_bswap32((uint32_t)(value)))
#define ntohl(value)   ((uint32_t)__builtin_bswap32((uint32_t)(value)))
#define signbit(value) __builtin_signbit(value)

#define malloc(...)          sn_c_malloc(__VA_ARGS__)
#define calloc(...)          sn_c_calloc(__VA_ARGS__)
#define realloc(...)         sn_c_realloc(__VA_ARGS__)
#define free(...)            sn_c_free(__VA_ARGS__)
#define _aligned_malloc(...) sn_c__aligned_malloc(__VA_ARGS__)
#define _aligned_free(...)   sn_c__aligned_free(__VA_ARGS__)
#define GetProcessHeap(...)  sn_c_GetProcessHeap(__VA_ARGS__)
#define HeapAlloc(...)       sn_c_HeapAlloc(__VA_ARGS__)
#define HeapFree(...)        sn_c_HeapFree(__VA_ARGS__)
#define LocalFree(...)       sn_c_LocalFree(__VA_ARGS__)
#define VirtualAlloc(...)    sn_c_VirtualAlloc(__VA_ARGS__)
#define VirtualFree(...)     sn_c_VirtualFree(__VA_ARGS__)
#define VirtualQuery(...)    sn_c_VirtualQuery(__VA_ARGS__)

#define exit(...)                     sn_c_exit(__VA_ARGS__)
#define abort(...)                    sn_c_abort(__VA_ARGS__)
#define ExitProcess(...)              sn_c_ExitProcess(__VA_ARGS__)
#define GetCurrentProcess(...)        sn_c_GetCurrentProcess(__VA_ARGS__)
#define GetCurrentProcessId(...)      sn_c_GetCurrentProcessId(__VA_ARGS__)
#define GetModuleHandleW(...)         sn_c_GetModuleHandleW(__VA_ARGS__)
#define GetModuleFileNameW(...)       sn_c_GetModuleFileNameW(__VA_ARGS__)
#define LoadLibraryExW(...)           sn_c_LoadLibraryExW(__VA_ARGS__)
#define GetProcAddress(...)           sn_c_GetProcAddress(__VA_ARGS__)
#define GetCommandLineW(...)          sn_c_GetCommandLineW(__VA_ARGS__)
#define CommandLineToArgvW(...)       sn_c_CommandLineToArgvW(__VA_ARGS__)
#define GetEnvironmentStringsW(...)   sn_c_GetEnvironmentStringsW(__VA_ARGS__)
#define FreeEnvironmentStringsW(...)  sn_c_FreeEnvironmentStringsW(__VA_ARGS__)
#define SetEnvironmentVariableW(...)  sn_c_SetEnvironmentVariableW(__VA_ARGS__)
#define GetComputerNameExW(...)       sn_c_GetComputerNameExW(__VA_ARGS__)
#define GetSystemInfo(...)            sn_c_GetSystemInfo(__VA_ARGS__)
#define GetActiveProcessorCount(...)  sn_c_GetActiveProcessorCount(__VA_ARGS__)
#define GetProcessAffinityMask(...)   sn_c_GetProcessAffinityMask(__VA_ARGS__)
#define CreateToolhelp32Snapshot(...) sn_c_CreateToolhelp32Snapshot(__VA_ARGS__)
#define Process32FirstW(...)          sn_c_Process32FirstW(__VA_ARGS__)
#define Process32NextW(...)           sn_c_Process32NextW(__VA_ARGS__)
#define SetConsoleCtrlHandler(...)    sn_c_SetConsoleCtrlHandler(__VA_ARGS__)
#if defined(__aarch64__)
#define IsProcessorFeaturePresent(...) sn_c_IsProcessorFeaturePresent(__VA_ARGS__)
#endif

#define CreateThread(...)                sn_c_CreateThread(__VA_ARGS__)
#define GetCurrentThread(...)            sn_c_GetCurrentThread(__VA_ARGS__)
#define GetCurrentThreadStackLimits(...) sn_c_GetCurrentThreadStackLimits(__VA_ARGS__)
#define SwitchToThread(...)              sn_c_SwitchToThread(__VA_ARGS__)
#define Sleep(...)                       sn_c_Sleep(__VA_ARGS__)
#define SuspendThread(...)               sn_c_SuspendThread(__VA_ARGS__)
#define ResumeThread(...)                sn_c_ResumeThread(__VA_ARGS__)
#define InitializeSRWLock(...)           sn_c_InitializeSRWLock(__VA_ARGS__)
#define AcquireSRWLockExclusive(...)     sn_c_AcquireSRWLockExclusive(__VA_ARGS__)
#define ReleaseSRWLockExclusive(...)     sn_c_ReleaseSRWLockExclusive(__VA_ARGS__)
#define InitializeConditionVariable(...) sn_c_InitializeConditionVariable(__VA_ARGS__)
#define SleepConditionVariableSRW(...)   sn_c_SleepConditionVariableSRW(__VA_ARGS__)
#define WakeConditionVariable(...)       sn_c_WakeConditionVariable(__VA_ARGS__)
#define WakeAllConditionVariable(...)    sn_c_WakeAllConditionVariable(__VA_ARGS__)
#define WaitOnAddress(...)               sn_c_WaitOnAddress(__VA_ARGS__)
#define WakeByAddressSingle(...)         sn_c_WakeByAddressSingle(__VA_ARGS__)
#define CreateEventW(...)                sn_c_CreateEventW(__VA_ARGS__)
#define SetEvent(...)                    sn_c_SetEvent(__VA_ARGS__)
#define WaitForSingleObject(...)         sn_c_WaitForSingleObject(__VA_ARGS__)
#define GetThreadContext(...)            sn_c_GetThreadContext(__VA_ARGS__)
#define SetThreadContext(...)            sn_c_SetThreadContext(__VA_ARGS__)
#define InitializeContext(...)           sn_c_InitializeContext(__VA_ARGS__)
#define CopyContext(...)                 sn_c_CopyContext(__VA_ARGS__)
#define RtlRestoreContext(...)           sn_c_RtlRestoreContext(__VA_ARGS__)
#if defined(__x86_64__)
#define GetEnabledXStateFeatures(...) sn_c_GetEnabledXStateFeatures(__VA_ARGS__)
#define SetXStateFeaturesMask(...)    sn_c_SetXStateFeaturesMask(__VA_ARGS__)
#define RtlLookupFunctionEntry(...)   sn_c_RtlLookupFunctionEntry(__VA_ARGS__)
#define RtlVirtualUnwind(...)         sn_c_RtlVirtualUnwind(__VA_ARGS__)
#endif

#define QueryPerformanceCounter(...)            sn_c_QueryPerformanceCounter(__VA_ARGS__)
#define QueryPerformanceFrequency(...)          sn_c_QueryPerformanceFrequency(__VA_ARGS__)
#define GetSystemTimePreciseAsFileTime(...)     sn_c_GetSystemTimePreciseAsFileTime(__VA_ARGS__)
#define GetTickCount64(...)                     sn_c_GetTickCount64(__VA_ARGS__)
#define GetDynamicTimeZoneInformation(...)      sn_c_GetDynamicTimeZoneInformation(__VA_ARGS__)
#define CreateWaitableTimerExW(...)             sn_c_CreateWaitableTimerExW(__VA_ARGS__)
#define SetWaitableTimer(...)                   sn_c_SetWaitableTimer(__VA_ARGS__)
#define CancelWaitableTimer(...)                sn_c_CancelWaitableTimer(__VA_ARGS__)
#define CreateIoCompletionPort(...)             sn_c_CreateIoCompletionPort(__VA_ARGS__)
#define GetQueuedCompletionStatusEx(...)        sn_c_GetQueuedCompletionStatusEx(__VA_ARGS__)
#define PostQueuedCompletionStatus(...)         sn_c_PostQueuedCompletionStatus(__VA_ARGS__)
#define SetFileCompletionNotificationModes(...) sn_c_SetFileCompletionNotificationModes(__VA_ARGS__)
#define CancelIoEx(...)                         sn_c_CancelIoEx(__VA_ARGS__)
#define GetOverlappedResult(...)                sn_c_GetOverlappedResult(__VA_ARGS__)

#define GetLastError(...)          sn_c_GetLastError(__VA_ARGS__)
#define SetLastError(...)          sn_c_SetLastError(__VA_ARGS__)
#define WSAGetLastError(...)       sn_c_WSAGetLastError(__VA_ARGS__)
#define WSASetLastError(...)       sn_c_WSASetLastError(__VA_ARGS__)
#define FormatMessageW(...)        sn_c_FormatMessageW(__VA_ARGS__)
#define RtlNtStatusToDosError(...) sn_c_RtlNtStatusToDosError(__VA_ARGS__)
#define strerror(...)              sn_c_strerror(__VA_ARGS__)

#define CreateProcessW(...)                    sn_c_CreateProcessW(__VA_ARGS__)
#define InitializeProcThreadAttributeList(...) sn_c_InitializeProcThreadAttributeList(__VA_ARGS__)
#define UpdateProcThreadAttribute(...)         sn_c_UpdateProcThreadAttribute(__VA_ARGS__)
#define DeleteProcThreadAttributeList(...)     sn_c_DeleteProcThreadAttributeList(__VA_ARGS__)
#define GetExitCodeProcess(...)                sn_c_GetExitCodeProcess(__VA_ARGS__)
#define TerminateProcess(...)                  sn_c_TerminateProcess(__VA_ARGS__)
#define DuplicateHandle(...)                   sn_c_DuplicateHandle(__VA_ARGS__)
#define CreateNamedPipeW(...)                  sn_c_CreateNamedPipeW(__VA_ARGS__)
#define GetStdHandle(...)                      sn_c_GetStdHandle(__VA_ARGS__)
#define SetStdHandle(...)                      sn_c_SetStdHandle(__VA_ARGS__)

#define CreateFileW(...)                  sn_c_CreateFileW(__VA_ARGS__)
#define CloseHandle(...)                  sn_c_CloseHandle(__VA_ARGS__)
#define ReadFile(...)                     sn_c_ReadFile(__VA_ARGS__)
#define WriteFile(...)                    sn_c_WriteFile(__VA_ARGS__)
#define GetFileType(...)                  sn_c_GetFileType(__VA_ARGS__)
#define GetFileSizeEx(...)                sn_c_GetFileSizeEx(__VA_ARGS__)
#define SetFilePointerEx(...)             sn_c_SetFilePointerEx(__VA_ARGS__)
#define GetFileAttributesW(...)           sn_c_GetFileAttributesW(__VA_ARGS__)
#define SetFileAttributesW(...)           sn_c_SetFileAttributesW(__VA_ARGS__)
#define GetFileInformationByHandle(...)   sn_c_GetFileInformationByHandle(__VA_ARGS__)
#define GetFileInformationByHandleEx(...) sn_c_GetFileInformationByHandleEx(__VA_ARGS__)
#define LockFileEx(...)                   sn_c_LockFileEx(__VA_ARGS__)
#define CreateFileMappingW(...)           sn_c_CreateFileMappingW(__VA_ARGS__)
#define MapViewOfFile(...)                sn_c_MapViewOfFile(__VA_ARGS__)
#define UnmapViewOfFile(...)              sn_c_UnmapViewOfFile(__VA_ARGS__)
#define ReadDirectoryChangesW(...)        sn_c_ReadDirectoryChangesW(__VA_ARGS__)
#define AddVectoredExceptionHandler(...)  sn_c_AddVectoredExceptionHandler(__VA_ARGS__)
#define UnlockFileEx(...)                 sn_c_UnlockFileEx(__VA_ARGS__)
#define SetFileInformationByHandle(...)   sn_c_SetFileInformationByHandle(__VA_ARGS__)
#define SetFileTime(...)                  sn_c_SetFileTime(__VA_ARGS__)
#define DeviceIoControl(...)              sn_c_DeviceIoControl(__VA_ARGS__)
#define CreateDirectoryW(...)             sn_c_CreateDirectoryW(__VA_ARGS__)
#define RemoveDirectoryW(...)             sn_c_RemoveDirectoryW(__VA_ARGS__)
#define DeleteFileW(...)                  sn_c_DeleteFileW(__VA_ARGS__)
#define MoveFileExW(...)                  sn_c_MoveFileExW(__VA_ARGS__)
#define CreateHardLinkW(...)              sn_c_CreateHardLinkW(__VA_ARGS__)
#define CreateSymbolicLinkW(...)          sn_c_CreateSymbolicLinkW(__VA_ARGS__)
#define FindFirstFileExW(...)             sn_c_FindFirstFileExW(__VA_ARGS__)
#define FindNextFileW(...)                sn_c_FindNextFileW(__VA_ARGS__)
#define FindClose(...)                    sn_c_FindClose(__VA_ARGS__)
#define GetCurrentDirectoryW(...)         sn_c_GetCurrentDirectoryW(__VA_ARGS__)
#define SetCurrentDirectoryW(...)         sn_c_SetCurrentDirectoryW(__VA_ARGS__)
#define GetFullPathNameW(...)             sn_c_GetFullPathNameW(__VA_ARGS__)
#define GetTempPathW(...)                 sn_c_GetTempPathW(__VA_ARGS__)
#define GetConsoleMode(...)               sn_c_GetConsoleMode(__VA_ARGS__)
#define GetConsoleScreenBufferInfo(...)   sn_c_GetConsoleScreenBufferInfo(__VA_ARGS__)
#define ReadConsoleW(...)                 sn_c_ReadConsoleW(__VA_ARGS__)
#define WriteConsoleW(...)                sn_c_WriteConsoleW(__VA_ARGS__)
#define _open_osfhandle(...)              sn_c__open_osfhandle(__VA_ARGS__)
#define _get_osfhandle(...)               sn_c__get_osfhandle(__VA_ARGS__)
#define _close(...)                       sn_c__close(__VA_ARGS__)
#define _commit(...)                      sn_c__commit(__VA_ARGS__)
#define _dup2(...)                        sn_c__dup2(__VA_ARGS__)
#define _lseeki64(...)                    sn_c__lseeki64(__VA_ARGS__)
#define _setmode(...)                     sn_c__setmode(__VA_ARGS__)

#define __acrt_iob_func(...)     sn_c___acrt_iob_func(__VA_ARGS__)
#define fflush(...)              sn_c_fflush(__VA_ARGS__)
#define fputs(...)               sn_c_fputs(__VA_ARGS__)
#define fputc(...)               sn_c_fputc(__VA_ARGS__)
#define fwrite(...)              sn_c_fwrite(__VA_ARGS__)
#define _lock_file(...)          sn_c__lock_file(__VA_ARGS__)
#define _unlock_file(...)        sn_c__unlock_file(__VA_ARGS__)
#define fprintf(...)             sn_c_fprintf(__VA_ARGS__)
#define snprintf(...)            sn_c_snprintf(__VA_ARGS__)
#define swprintf(...)            sn_c_swprintf(__VA_ARGS__)
#define strtoul(...)             sn_c_strtoul(__VA_ARGS__)
#define wcslen(...)              sn_c_wcslen(__VA_ARGS__)
#define wcsncmp(...)             sn_c_wcsncmp(__VA_ARGS__)
#define MultiByteToWideChar(...) sn_c_MultiByteToWideChar(__VA_ARGS__)
#define WideCharToMultiByte(...) sn_c_WideCharToMultiByte(__VA_ARGS__)

#define WSAStartup(...)            sn_c_WSAStartup(__VA_ARGS__)
#define WSASocketW(...)            sn_c_WSASocketW(__VA_ARGS__)
#define WSAIoctl(...)              sn_c_WSAIoctl(__VA_ARGS__)
#define closesocket(...)           sn_c_closesocket(__VA_ARGS__)
#define ioctlsocket(...)           sn_c_ioctlsocket(__VA_ARGS__)
#define bind(...)                  sn_c_bind(__VA_ARGS__)
#define listen(...)                sn_c_listen(__VA_ARGS__)
#define accept(...)                sn_c_accept(__VA_ARGS__)
#define connect(...)               sn_c_connect(__VA_ARGS__)
#define shutdown(...)              sn_c_shutdown(__VA_ARGS__)
#define getsockname(...)           sn_c_getsockname(__VA_ARGS__)
#define getpeername(...)           sn_c_getpeername(__VA_ARGS__)
#define getsockopt(...)            sn_c_getsockopt(__VA_ARGS__)
#define setsockopt(...)            sn_c_setsockopt(__VA_ARGS__)
#define send(...)                  sn_c_send(__VA_ARGS__)
#define sendto(...)                sn_c_sendto(__VA_ARGS__)
#define recv(...)                  sn_c_recv(__VA_ARGS__)
#define recvfrom(...)              sn_c_recvfrom(__VA_ARGS__)
#define GetAddrInfoW(...)          sn_c_GetAddrInfoW(__VA_ARGS__)
#define FreeAddrInfoW(...)         sn_c_FreeAddrInfoW(__VA_ARGS__)
#define inet_ntop(...)             sn_c_inet_ntop(__VA_ARGS__)
#define inet_pton(...)             sn_c_inet_pton(__VA_ARGS__)
#define if_indextoname(...)        sn_c_if_indextoname(__VA_ARGS__)
#define if_nametoindex(...)        sn_c_if_nametoindex(__VA_ARGS__)
#define NtCreateFile(...)          sn_c_NtCreateFile(__VA_ARGS__)
#define NtDeviceIoControlFile(...) sn_c_NtDeviceIoControlFile(__VA_ARGS__)
#define RtlInitUnicodeString(...)  sn_c_RtlInitUnicodeString(__VA_ARGS__)

#endif

#endif

#endif
