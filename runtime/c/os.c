// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Files and directories, and the reads and writes of the io and os
// packages, with the reasons of their errors.

#include "internal.h"

#include <errno.h>
#include <limits.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#if !defined(_WIN32)
#include <dirent.h>
#include <fcntl.h>
#include <sys/stat.h>
#include <unistd.h>
#endif

#if defined(__APPLE__)
#include <mach-o/dyld.h> // _NSGetExecutablePath, for sn_os_executable
#endif

// sn_os_Cores is os.Cores: the processors the program may run on, the
// count the scheduler starts a worker per.
SN_HELD int64_t sn_os_Cores(void) { return sn_cores(); }

// A mapping is one of the files os.MapFile mapped and has not unmapped,
// which a fault on a mapped page is looked up in: where it is, how long,
// and the path it was mapped by. The records are a list each of which is
// made once and never freed, base zero while it is free for the next
// mapping, so that a fault's handler walks the list with no lock and
// never meets a record freed under it. name is read and changed under
// mappings_lock alone, away from the handler.
typedef struct mapping {
    _Atomic uintptr_t base;
    _Atomic size_t len;
    sn_string name;
    struct mapping *next; // set before the record is published, and never changed after
} mapping;

static mapping *_Atomic mappings;
static sn_mutex mappings_lock = SN_MUTEX_INIT;

SN_HELD void sn_mappings_lock(void) { sn_mutex_lock(&mappings_lock); }

SN_HELD void sn_mappings_unlock(void) { sn_mutex_unlock(&mappings_lock); }

SN_HELD void sn_mapping_add(uintptr_t base, size_t len, sn_string name) {
    sn_mutex_lock(&mappings_lock);
    mapping *m = atomic_load(&mappings);
    while (m != NULL && atomic_load(&m->base) != 0) {
        m = m->next;
    }

    if (m == NULL) {
        m = sn_c_calloc(1, sizeof *m); // kept for the program's life, as the handler may read it: the C library's,
                                       // which no check at the end counts
        if (m == NULL) {
            sn_panic(SN_STR("out of memory", 13));
        }

        m->next = atomic_load(&mappings);
        atomic_store(&mappings, m);
    }

    m->name = sn_string_clone(name);
    atomic_store(&m->len, len);
    atomic_store(&m->base, base); // last: the handler takes the record as a mapping from here
    sn_mutex_unlock(&mappings_lock);
}

SN_HELD void sn_mapping_remove(uintptr_t base) {
    sn_mutex_lock(&mappings_lock);
    for (mapping *m = atomic_load(&mappings); m != NULL; m = m->next) {
        if (atomic_load(&m->base) == base) {
            atomic_store(&m->base, 0);
            sn_string_drop(&m->name);
            break;
        }
    }

    sn_mutex_unlock(&mappings_lock);
}

SN_HELD bool sn_mapping_has(uintptr_t at) {
    for (mapping *m = atomic_load(&mappings); m != NULL; m = m->next) {
        uintptr_t base = atomic_load(&m->base);
        if (base != 0 && at >= base && at - base < atomic_load(&m->len)) {
            return true;
        }
    }

    return false;
}

// A fault is where a read of a mapped page faulted, at, and where the
// reading instruction stopped, pc in the frame fp.
typedef struct {
    uintptr_t at, pc, fp;
} fault;

// mapping_end ends the program for the fault *arg, on the task's
// guarded stack, as an index past a slice's end does: with the trace
// from the function that read, and a message naming the file and the
// byte. A file cut short by another program after it was mapped
// has no byte there any more, which no Result can report and the
// program's view of it promised; a byte the system could not read from
// its device is the other cause, told apart by the file's size now.
SN_HELD_STATIC static void *mapping_end(void *arg) {
    const fault *f = arg;
    uintptr_t at = f->at;
    sn_string name = SN_STR("", 0);
    uint64_t byte = 0;
    sn_mutex_lock(&mappings_lock);
    for (mapping *m = atomic_load(&mappings); m != NULL; m = m->next) {
        uintptr_t base = atomic_load(&m->base);
        if (base != 0 && at >= base && at - base < atomic_load(&m->len)) {
            name = sn_string_clone(m->name);
            byte = at - base;
            break;
        }
    }

    sn_mutex_unlock(&mappings_lock);
    static const char file[] = "the file ";
    static const char cut[] = " was cut short while mapped: byte ";
    static const char past[] = " is past its end";
    static const char unread[] = " could not be read while mapped: byte ";
    bool cut_short = sn_mapping_past_end(name, byte);
    char digits[24];
    char *end = digits + sizeof digits, *number = sn_format_uint(byte, end);
    size_t middle = cut_short ? sizeof cut - 1 : sizeof unread - 1;
    size_t size =
        sizeof file - 1 + (size_t)name.len + middle + (size_t)(end - number) + (cut_short ? sizeof past - 1 : 0);
    uint8_t *text = sn_alloc(size), *p = text;
    sn_memcpy(p, file, sizeof file - 1);
    p += sizeof file - 1;
    sn_memcpy(p, name.ptr, (size_t)name.len);
    p += name.len;
    sn_memcpy(p, cut_short ? cut : unread, middle);
    p += middle;
    sn_memcpy(p, number, (size_t)(end - number));
    p += end - number;
    if (cut_short) {
        sn_memcpy(p, past, sizeof past - 1);
    }

    sn_string_drop(&name);
    sn_panic_at(SN_OWNED(text, (int64_t)size), f->pc, (void *)f->fp);
}

// sn_mapping_fault is where a fault on a mapped page lands, called as
// its handler has the faulting thread call it, on a stack with the room
// for this frame, sn_fault_call's. The panic and the work before it run
// on the task's guarded stack, which is the task's own for as long as it
// runs, as a cold call's, so that a drop the panic runs may park the
// task and nothing of them counts against a stack whose bound the
// compiler proved: moved there, or in place where the fault was on it
// already, in a cold region, whose frames a move would begin over.
SN_HELD _Noreturn void sn_mapping_fault(uintptr_t at, uintptr_t pc, uintptr_t fp) {
    fault f = { at, pc, fp };
    if (sn_on_guarded_stack()) {
        (void)mapping_end(&f);
    }

    sn_guarded_stack_take(); // here, where the landing is, so that the cold call finds it
    (void)sn_cold_call(mapping_end, &f);
    __builtin_unreachable(); // mapping_end panics
}

#if !defined(_WIN32) // the paths, the opens and the reads of Linux and macOS; os_windows.c has Windows'
// cpath copies a Snello string into a C string for the system calls. A
// string holding a zero byte cannot be a path: the system would stop
// reading at the zero and open another file than the one named, so it
// is refused as an invalid argument.
SN_HELD_STATIC static char *cpath(sn_string s) {
    sn_check_string(s);
    if (sn_memchr(s.ptr, 0, (size_t)s.len) != NULL) {
        errno = EINVAL;
        return NULL;
    }

    char *p = sn_alloc((size_t)s.len + 1);
    sn_memcpy(p, s.ptr, (size_t)s.len);
    p[s.len] = '\0';
    return p;
}

// sysopen opens a path with flags, or fails with errno set. The file is
// closed on exec, as every file is opened, so that no program the
// process starts inherits it. An open a signal interrupts, as one of a
// FIFO may be, is asked again.
SN_HELD_STATIC static int sysopen(sn_string path, int flags) {
    char *p = cpath(path);
    if (p == NULL) {
        return -1;
    }

    int fd;
    do {
        fd = open(p, flags | O_CLOEXEC, 0666);
    } while (fd < 0 && errno == EINTR);
    sn_free(p);
    return fd;
}

// sysread reads at most len bytes, asking again when a signal
// interrupts the call, and returns what read returns, with errno set
// on a failure.
SN_HELD_STATIC static ssize_t sysread(int fd, void *p, size_t len) {
    ssize_t n;
    do {
        n = read(fd, p, len < SN_IO_MAX ? len : SN_IO_MAX);
    } while (n < 0 && errno == EINTR);
    return n;
}
#endif

// sn_io_reason is the text of an error number, the runtime's own where
// it words the number and the system's otherwise, with its first letter
// in lower case; the library puts the operation and the path in front.
SN_HELD sn_string sn_io_reason(int64_t code) {
    const char *reason = sn_errno_text((int)code); // the runtime's own wording, the same whatever the C library's
    if (reason == NULL) {
        reason = sn_c_strerror((int)code);
    }
    sn_string r = SN_STR(reason, (int64_t)strlen(reason));
    uint8_t *p = sn_alloc((size_t)r.len);
    sn_memcpy(p, r.ptr, (size_t)r.len);
    if (r.len > 0 && p[0] >= 'A' && p[0] <= 'Z') {
        p[0] = (uint8_t)(p[0] + ('a' - 'A'));
    }

    return SN_OWNED(p, r.len);
}

// sn_io_kindOf sorts an error number as io.Kind does: 1 for a missing
// file, 2 for a permission refused, 3 for a file that exists, 4 for a
// connection refused, 5 for one reset, 6 for one timed out, 7 for a
// pipe whose reader is gone, 8 for a call the task's cancel ended, 9
// for a call or an operation the system does not have, 0 for the
// rest.
SN_HELD int64_t sn_io_kindOf(int64_t code) {
    switch ((int)code) {
    case ENOENT:
        return 1;
    case EACCES:
    case EPERM:
        return 2;
    case EEXIST:
        return 3;
    case ECONNREFUSED:
        return 4;
    case ECONNRESET:
    case ECONNABORTED:
        return 5;
    case ETIMEDOUT:
        return 6;
    case EPIPE:
        return 7;
    case ECANCELED:
        return 8;
    case ENOSYS:
    case ENOTSUP:
#if EOPNOTSUPP != ENOTSUP // one number on Linux, two on macOS and Windows
    case EOPNOTSUPP:
#endif
        return 9;
    }

    return 0;
}

#if !defined(_WIN32) // the files and the removals of Linux and macOS; os_windows.c has Windows'
// read_whole reads the named file whole, into one block of the size the
// file says it has and one byte more, so that the read finding the end
// needs no room, and 512 bytes for a file that says nothing, a pipe or
// a file of /proc, which grows by doubling. On a failure, inRead says
// which call failed, 0 for the open and 1 for a read, so that the error
// names it.
//
// sn_os_readToString is os.ReadToString: the string owns that block,
// with no copy.
SN_HELD_STATIC static int64_t read_whole(sn_string path, sn_slice *buf, int64_t *inRead) {
    *inRead = 0;
    int fd = sysopen(path, O_RDONLY);
    if (fd < 0) {
        return errno;
    }

    int64_t size = 0;
    struct stat st;
    if (fstat(fd, &st) == 0 && S_ISREG(st.st_mode) && st.st_size > 0) {
        size = (int64_t)st.st_size;
    }

    sn_slice_grow(buf, size < 512 ? 512 : size + 1, 1);
    for (;;) {
        if (buf->len == buf->cap) {
            sn_slice_grow(buf, buf->len + 1, 1);
        }

        ssize_t n = sysread(fd, (char *)buf->ptr + buf->len, (size_t)(buf->cap - buf->len));
        if (n < 0) {
            int code = errno;
            close(fd);
            sn_slice_free(buf);
            *inRead = 1;
            return code;
        }

        if (n == 0) {
            break;
        }

        buf->len += n;
    }

    close(fd);
    return 0;
}

SN_HELD int64_t sn_os_readToString(sn_string path, sn_string *out, int64_t *inRead) {
    SN_BLOCKING;
    sn_slice buf = { 0 };
    int64_t code = read_whole(path, &buf, inRead);
    if (code != 0) {
        return code;
    }

    sn_string_drop(out);
    *out = (sn_string){ buf.ptr, buf.len, buf.cap };
    return 0;
}

// sn_os_readFile is os.ReadFile: the same read, into bytes the slice
// owns.
SN_HELD int64_t sn_os_readFile(sn_string path, sn_slice_u8 *out, int64_t *inRead) {
    SN_BLOCKING;
    sn_slice buf = { 0 };
    int64_t code = read_whole(path, &buf, inRead);
    if (code != 0) {
        return code;
    }

    sn_slice_free((sn_slice *)out);
    *out = (sn_slice_u8){ buf.ptr, buf.len, buf.cap };
    return 0;
}

SN_HELD int64_t sn_os_open(sn_string path, int64_t *fd) {
    SN_BLOCKING;
    int f = sysopen(path, O_RDONLY);
    if (f < 0) {
        return errno;
    }

    *fd = f;
    return 0;
}

SN_HELD int64_t sn_os_create(sn_string path, int64_t *fd) {
    SN_BLOCKING;
    int f = sysopen(path, O_RDWR | O_CREAT |
                              O_TRUNC); // read-write: a stat of a write-only file costs the kernel more on macOS
    if (f < 0) {
        return errno;
    }

    *fd = f;
    return 0;
}

// failed_at records, for a removal that failed, the entry it failed on
// and the call that failed, keeping errno.
SN_HELD_STATIC static int failed_at(const char *path, const char *op, sn_string *failed, sn_string *what) {
    int code = errno;
    sn_string_drop(failed);
    *failed = sn_string_clone(SN_STR(path, (int64_t)strlen(path)));
    sn_string_drop(what);
    *what = SN_STR(op, (int64_t)strlen(op));
    errno = code;
    return -1;
}

// A removal walks the tree by open directories: every call is
// relative to an open directory, so a path longer than the system
// allows is no obstacle, and the walk keeps a level per directory it
// is inside of, a few words each, on a slice of its own rather than
// the task's stack, which a tree a few thousand deep would outgrow. A
// level is an open directory, how long the path of the entry in hand
// is up to it, and whether a pass over its entries has handled any.
typedef struct {
    DIR *d;
    int64_t len;
    bool seen;
} level;

// remove_entry removes the entry name of the directory fd, which path
// names in full for the error, or opens it and pushes it on levels when
// it is a directory whose entries must go first; len is how long path
// is. unlinkat is tried first, since most entries are files, and only
// its refusal makes the directory question worth a stat; an entry that
// is already gone was removed by someone else, which is what was asked.
SN_HELD_STATIC static int remove_entry(int fd, const char *name, const char *path, int64_t len, sn_slice *levels,
                                       sn_string *failed, sn_string *op) {
    if (unlinkat(fd, name, 0) == 0 || errno == ENOENT) {
        return 0;
    }

    int code = errno;
    if (code != EISDIR && code != EPERM && code != EACCES) {
        return failed_at(path, "unlinkat", failed, op);
    }

    struct stat st;
    if (fstatat(fd, name, &st, AT_SYMLINK_NOFOLLOW) != 0) {
        return errno == ENOENT ? 0 : failed_at(path, "fstatat", failed, op);
    }

    if (!S_ISDIR(st.st_mode)) {
        errno = code;
        return failed_at(path, "unlinkat", failed, op);
    }

    int sub = openat(fd, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC, 0);
    if (sub < 0) {
        return errno == ENOENT ? 0 : failed_at(path, "openfdat", failed, op);
    }

    DIR *d = fdopendir(sub);
    if (d == NULL) {
        code = errno;
        close(sub);
        errno = code;
        return failed_at(path, "openfdat", failed, op);
    }

    level l = { d, len, false };
    sn_slice_push(levels, &l, sizeof l);
    return 0;
}

// remove_top removes the directory at the top of levels, emptied by the
// passes over it, from the level below, or from the working directory
// for the tree's root; path names it in full, and name is its name in
// that directory. A directory still not empty after a pass that removed
// something is read again, since a directory read while its entries go
// may skip some; one that stays full after a
// pass that found nothing is the failure it reports.
SN_HELD_STATIC static int remove_top(sn_slice *levels, char *path, sn_string *failed, sn_string *op) {
    level *top = &((level *)levels->ptr)[levels->len - 1];
    level *below = levels->len > 1 ? top - 1 : NULL;
    path[top->len] = '\0';
    int fd = below != NULL ? dirfd(below->d) : AT_FDCWD;
    const char *name = below != NULL ? path + below->len + 1 : path;
    if (unlinkat(fd, name, AT_REMOVEDIR) == 0 || errno == ENOENT) {
        closedir(top->d);
        levels->len--;
        return 0;
    }

    if ((errno == ENOTEMPTY || errno == EEXIST) && top->seen) {
        top->seen = false;
        rewinddir(top->d);
        return 0;
    }

    return failed_at(path, "unlinkat", failed, op);
}

// sn_os_removeAll removes a tree; a path that is not there is nothing to
// remove, not a failure. On a failure, failed and op name the entry it
// failed on and the call, rather than the path asked for. The walk is
// depth first over the levels above, with the full path of the entry
// in hand kept in full, the path asked for and then a slash and a name
// per level.
SN_HELD int64_t sn_os_removeAll(sn_string path, sn_string *failed, sn_string *op) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        int code = errno;
        sn_string_drop(failed);
        *failed = sn_string_clone(path);
        sn_string_drop(op);
        *op = SN_STR("RemoveAll", 9);
        return code;
    }

    sn_slice levels = { 0 };
    sn_slice full = { 0 };
    sn_strings_appendString((sn_slice_u8 *)&full, SN_STR(p, (int64_t)strlen(p) + 1)); // with its zero byte
    int rc = remove_entry(AT_FDCWD, p, p, (int64_t)strlen(p), &levels, failed, op);
    while (rc == 0 && levels.len > 0) {
        level *top = &((level *)levels.ptr)[levels.len - 1];
        errno = 0;
        struct dirent *ent = readdir(top->d);
        if (ent == NULL) {
            if (errno != 0) {
                ((char *)full.ptr)[top->len] = '\0';
                rc = failed_at(full.ptr, "readdirent", failed, op);
                break;
            }

            rc = remove_top(&levels, full.ptr, failed, op);
            continue;
        }

        if (strcmp(ent->d_name, ".") == 0 || strcmp(ent->d_name, "..") == 0) {
            continue;
        }

        top->seen = true;
        full.len = top->len;
        sn_strings_appendString((sn_slice_u8 *)&full, SN_STR("/", 1));
        sn_strings_appendString((sn_slice_u8 *)&full, SN_STR(ent->d_name, (int64_t)strlen(ent->d_name) + 1));
        rc = remove_entry(dirfd(top->d), ent->d_name, full.ptr, full.len - 1, &levels, failed, op);
    }

    int code = errno;
    for (int64_t i = 0; i < levels.len; i++) {
        closedir(((level *)levels.ptr)[i].d);
    }

    sn_slice_free(&levels);
    sn_slice_free(&full);
    sn_free(p);
    return rc == 0 ? 0 : code;
}

// sn_os_remove removes a file or an empty directory: unlink first,
// then rmdir, and when both fail the error of the one that fits, which
// rmdir's ENOTDIR on a file says.
SN_HELD int64_t sn_os_remove(sn_string path) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int code = 0;
    if (unlink(p) != 0) {
        int first = errno;
        if (rmdir(p) != 0) {
            code = errno == ENOTDIR ? first : errno;
        }
    }

    sn_free(p);
    return code;
}

SN_HELD int64_t sn_os_closeFile(int64_t fd) {
#if !defined(_WIN32)
    sn_net_file_forget((int)fd); // off the poller first, since a copy of it would keep it registered
#endif
    SN_BLOCKING;
    return close((int)fd) == 0 ? 0 : errno;
}

SN_HELD int64_t sn_os_syncFile(int64_t fd) {
    SN_BLOCKING;
    return fsync((int)fd) == 0 ? 0 : errno;
}

// sn_os_seek moves the file's position as lseek does, whence one of
// SEEK_SET, SEEK_CUR and SEEK_END, which io.SeekFrom's variants are in
// order, and stores the new position counted from the start. A position
// past what an off_t holds, a Start of more than 2^63 - 1 bytes, is an
// invalid argument, as the system says of one before the start. The
// offset goes to lseek whole, so off_t must hold every int64_t.
_Static_assert(sizeof(off_t) == sizeof(int64_t), "off_t is not 64 bits");

SN_HELD int64_t sn_os_seek(int64_t fd, int64_t whence, int64_t off, uint64_t *at) {
    SN_BLOCKING;
    static const int whences[] = { SEEK_SET, SEEK_CUR, SEEK_END };
    if (whence < 0 || whence > 2) {
        return EINVAL;
    }

    off_t got = lseek((int)fd, (off_t)off, whences[whence]);
    if (got < 0) {
        return errno;
    }

    *at = (uint64_t)got;
    return 0;
}
#endif

#if !defined(_WIN32) // the modes, the directories and the host of Linux and macOS; os_windows.c has Windows'
// mode_from_sys is the os.FileMode of a file the system reports the mode
// of.
SN_HELD_STATIC static uint32_t mode_from_sys(mode_t m) {
    uint32_t mode = (uint32_t)(m & 0777);
    switch (m & S_IFMT) {
    case S_IFBLK:
        mode |= SN_MODE_DEVICE;
        break;
    case S_IFCHR:
        mode |= SN_MODE_DEVICE | SN_MODE_CHAR;
        break;
    case S_IFDIR:
        mode |= SN_MODE_DIR;
        break;
    case S_IFIFO:
        mode |= SN_MODE_PIPE;
        break;
    case S_IFLNK:
        mode |= SN_MODE_SYMLINK;
        break;
    case S_IFREG:
        break;
    case S_IFSOCK:
        mode |= SN_MODE_SOCKET;
        break;
    default:
        mode |= SN_MODE_IRREGULAR;
    }

    if (m & S_ISGID) {
        mode |= SN_MODE_SETGID;
    }

    if (m & S_ISUID) {
        mode |= SN_MODE_SETUID;
    }

    if (m & S_ISVTX) {
        mode |= SN_MODE_STICKY;
    }

    return mode;
}

// mode_to_sys is the mode the system takes for an os.FileMode a file or a
// directory is made with.
SN_HELD_STATIC static mode_t mode_to_sys(uint32_t perm) {
    mode_t m = (mode_t)(perm & 0777);
    if (perm & SN_MODE_SETUID) {
        m |= S_ISUID;
    }

    if (perm & SN_MODE_SETGID) {
        m |= S_ISGID;
    }

    if (perm & SN_MODE_STICKY) {
        m |= S_ISVTX;
    }

    return m;
}

// set_sticky gives a new file or directory its sticky bit where the
// system drops it from the mode a file is made with, Darwin and the
// BSDs, after the make.
SN_HELD_STATIC static int set_sticky(const char *p) {
#if defined(__APPLE__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__OpenBSD__) || defined(__DragonFly__)
    struct stat st;
    if (stat(p, &st) != 0 || chmod(p, (st.st_mode & 07777) | S_ISVTX) != 0) {
        return errno;
    }
#else
    (void)p;
#endif
    return 0;
}

// sn_os_stat is os.Stat when follow is set and os.Lstat when it is not:
// the size, the os.FileMode, the time of the last change in seconds and
// nanoseconds since 1970, and the device and file numbers that say
// whether two paths name one file.
SN_HELD int64_t sn_os_stat(sn_string path, bool follow, int64_t *size, uint32_t *mode, int64_t *sec, int64_t *nsec,
                           uint64_t *dev, uint64_t *ino) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    struct stat st;
    int r;
    do {
        r = follow ? stat(p, &st) : lstat(p, &st);
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    sn_free(p);
    if (code != 0) {
        return code;
    }

    *size = (int64_t)st.st_size;
    *mode = mode_from_sys(st.st_mode);
#if defined(__APPLE__)
    *sec = (int64_t)st.st_mtimespec.tv_sec;
    *nsec = (int64_t)st.st_mtimespec.tv_nsec;
#else
    *sec = (int64_t)st.st_mtim.tv_sec;
    *nsec = (int64_t)st.st_mtim.tv_nsec;
#endif
    *dev = (uint64_t)st.st_dev;
    *ino = (uint64_t)st.st_ino;
    return 0;
}

// sn_os_mkdir is os.Mkdir.
SN_HELD int64_t sn_os_mkdir(sn_string path, uint32_t perm) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int r;
    do {
        r = mkdir(p, mode_to_sys(perm));
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    if (code == 0 && (perm & SN_MODE_STICKY) != 0) {
        code = set_sticky(p);
        if (code != 0) {
            (void)rmdir(p);
        }
    }

    sn_free(p);
    return code;
}

// sn_os_rename is the system's rename, which os.Rename calls once it
// has refused a rename onto a directory.
SN_HELD int64_t sn_os_rename(sn_string from, sn_string to) {
    SN_BLOCKING;
    char *f = cpath(from);
    if (f == NULL) {
        return errno;
    }

    char *t = cpath(to);
    if (t == NULL) {
        sn_free(f);
        return EINVAL;
    }

    int r;
    do {
        r = rename(f, t);
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    sn_free(f);
    sn_free(t);
    return code;
}

// sn_os_chdir is os.Chdir.
SN_HELD int64_t sn_os_chdir(sn_string path) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int code = chdir(p) == 0 ? 0 : errno;
    sn_free(p);
    return code;
}

// sn_os_getcwd asks the system for the current directory, in a block
// that doubles while the path does not fit.
SN_HELD int64_t sn_os_getcwd(sn_string *out) {
    SN_BLOCKING;
    size_t cap = 1024;
    for (;;) {
        char *p = sn_alloc(cap);
        if (getcwd(p, cap) != NULL) {
            sn_string_drop(out);
            *out = sn_string_clone(SN_STR(p, (int64_t)strlen(p)));
            sn_free(p);
            return 0;
        }

        int code = errno;
        sn_free(p);
        if (code != ERANGE) {
            return code;
        }

        cap *= 2;
    }
}

// sn_os_openFile is os.OpenFile. A flag the package does not name, or
// both of O_WRONLY and O_RDWR, is an invalid argument.
SN_HELD int64_t sn_os_openFile(sn_string path, int64_t flag, uint32_t perm, int64_t *fd) {
    SN_BLOCKING;
    const int64_t known = SN_O_WRONLY | SN_O_RDWR | SN_O_APPEND | SN_O_CREATE | SN_O_EXCL | SN_O_SYNC | SN_O_TRUNC;
    if ((flag & ~known) != 0 || (flag & 3) == 3) {
        return EINVAL;
    }

    int flags = (flag & 3) == SN_O_WRONLY ? O_WRONLY : (flag & 3) == SN_O_RDWR ? O_RDWR : O_RDONLY;
    flags |= (flag & SN_O_APPEND) != 0 ? O_APPEND : 0;
    flags |= (flag & SN_O_CREATE) != 0 ? O_CREAT : 0;
    flags |= (flag & SN_O_EXCL) != 0 ? O_EXCL : 0;
    flags |= (flag & SN_O_SYNC) != 0 ? O_SYNC : 0;
    flags |= (flag & SN_O_TRUNC) != 0 ? O_TRUNC : 0;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    // The sticky bit of a file this call makes is set after it, where
    // the system drops it.
    struct stat st;
    bool sticky = (flag & SN_O_CREATE) != 0 && (perm & SN_MODE_STICKY) != 0 && stat(p, &st) != 0 && errno == ENOENT;
    int f;
    do {
        f = open(p, flags | O_CLOEXEC, mode_to_sys(perm));
    } while (f < 0 && errno == EINTR);
    int code = f < 0 ? errno : 0;
    if (code == 0 && sticky) {
        (void)set_sticky(p);
    }

    sn_free(p);
    if (code != 0) {
        return code;
    }

    *fd = f;
    return 0;
}

// sn_os_readDir reads the names in a directory into out, each as the
// four bytes of its os.FileMode, the bits of its kind alone, lowest
// first, then its name and a zero byte, which no name holds. The kind
// is the one the directory gives, and the file's own, by lstat, where
// the directory gives none; a name removed between the two is left
// out.
// On a failure op names the call that failed: open, or the read of the
// directory, readdirent on Linux and readdir on Darwin.
SN_HELD int64_t sn_os_readDir(sn_string path, sn_slice_u8 *out, sn_string *op) {
    SN_BLOCKING;
#if defined(__APPLE__)
    const sn_string read_op = SN_STR("readdir", 7);
#else
    const sn_string read_op = SN_STR("readdirent", 10);
#endif
    sn_string_drop(op);
    *op = SN_STR("open", 4);
    int fd = sysopen(path, O_RDONLY | O_DIRECTORY);
    if (fd < 0) {
        return errno;
    }

    DIR *d = fdopendir(fd);
    if (d == NULL) {
        int code = errno;
        close(fd);
        return code;
    }

    sn_slice *buf = (sn_slice *)out;
    buf->len = 0;
    for (;;) {
        errno = 0;
        struct dirent *e = readdir(d);
        if (e == NULL) {
            if (errno != 0) {
                int code = errno;
                closedir(d);
                *op = read_op;
                return code;
            }

            break;
        }

        const char *name = e->d_name;
        if (name[0] == '.' && (name[1] == '\0' || (name[1] == '.' && name[2] == '\0'))) {
            continue;
        }

        uint32_t type; // the os.FileMode bits of the entry's kind
        switch (e->d_type) {
        case DT_REG:
            type = 0;
            break;
        case DT_DIR:
            type = SN_MODE_DIR;
            break;
        case DT_LNK:
            type = SN_MODE_SYMLINK;
            break;
        case DT_FIFO:
            type = SN_MODE_PIPE;
            break;
        case DT_SOCK:
            type = SN_MODE_SOCKET;
            break;
        case DT_CHR:
            type = SN_MODE_DEVICE | SN_MODE_CHAR;
            break;
        case DT_BLK:
            type = SN_MODE_DEVICE;
            break;
        default: {
            struct stat st;
            if (fstatat(fd, name, &st, AT_SYMLINK_NOFOLLOW) != 0) {
                if (errno == ENOENT) {
                    continue;
                }

                int code = errno;
                closedir(d);
                *op = read_op;
                return code;
            }

            type = mode_from_sys(st.st_mode) & SN_MODE_TYPE;
        }
        }

        int64_t n = (int64_t)strlen(name);
        if (buf->cap - buf->len < n + 5) {
            sn_slice_grow(buf, buf->len + n + 5, 1);
        }

        uint8_t *at = (uint8_t *)buf->ptr + buf->len;
        at[0] = (uint8_t)type;
        at[1] = (uint8_t)(type >> 8);
        at[2] = (uint8_t)(type >> 16);
        at[3] = (uint8_t)(type >> 24);
        sn_memcpy(at + 4, name, (size_t)n + 1);
        buf->len += n + 5;
    }

    closedir(d);
    return 0;
}

// sn_os_Getpid is os.Getpid.
SN_HELD int64_t sn_os_Getpid(void) { return (int64_t)getpid(); }

// sn_os_hostname is os.Hostname: the name the system gives the machine.
SN_HELD int64_t sn_os_hostname(sn_string *out) {
    char name[256];
    if (gethostname(name, sizeof name) != 0) {
        return errno;
    }

    name[sizeof name - 1] = '\0';
    sn_string_drop(out);
    *out = sn_string_clone(SN_STR(name, (int64_t)strlen(name)));
    return 0;
}

// sn_os_chmod is os.Chmod: the permission bits and the setuid, setgid
// and sticky bits of mode, the bits of the file's kind left out.
SN_HELD int64_t sn_os_chmod(sn_string path, uint32_t mode) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int r;
    do {
        r = chmod(p, mode_to_sys(mode));
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    sn_free(p);
    return code;
}

// sn_os_chtimes is os.Chtimes: the time last read and the time last
// changed, each set when its flag says so and left as it is otherwise.
SN_HELD int64_t sn_os_chtimes(sn_string path, bool setAccess, int64_t asec, int64_t ansec, bool setChange, int64_t msec,
                              int64_t mnsec) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    struct timespec times[2];
    times[0].tv_sec = setAccess ? (time_t)asec : 0;
    times[0].tv_nsec = setAccess ? (long)ansec : UTIME_OMIT;
    times[1].tv_sec = setChange ? (time_t)msec : 0;
    times[1].tv_nsec = setChange ? (long)mnsec : UTIME_OMIT;
    int r;
    do {
        r = utimensat(AT_FDCWD, p, times, 0);
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    sn_free(p);
    return code;
}

// sn_os_truncate is os.Truncate, and sn_os_ftruncate File.Truncate: the
// file's size set, a shorter file cut and a longer one filled with
// zeros.
SN_HELD int64_t sn_os_truncate(sn_string path, int64_t size) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int r;
    do {
        r = truncate(p, (off_t)size);
    } while (r != 0 && errno == EINTR);
    int code = r == 0 ? 0 : errno;
    sn_free(p);
    return code;
}

SN_HELD int64_t sn_os_ftruncate(int64_t fd, int64_t size) {
    SN_BLOCKING;
    int r;
    do {
        r = ftruncate((int)fd, (off_t)size);
    } while (r != 0 && errno == EINTR);
    return r == 0 ? 0 : errno;
}

// sn_os_link is os.Link, and sn_os_symlink os.Symlink: a second name for
// a file, and a file holding the text of a path.
SN_HELD int64_t sn_os_link(sn_string from, sn_string to) {
    SN_BLOCKING;
    char *f = cpath(from);
    if (f == NULL) {
        return errno;
    }

    char *t = cpath(to);
    if (t == NULL) {
        sn_free(f);
        return EINVAL;
    }

    int code = link(f, t) == 0 ? 0 : errno;
    sn_free(f);
    sn_free(t);
    return code;
}

SN_HELD int64_t sn_os_symlink(sn_string target, sn_string link) {
    SN_BLOCKING;
    char *t = cpath(target);
    if (t == NULL) {
        return errno;
    }

    char *l = cpath(link);
    if (l == NULL) {
        sn_free(t);
        return EINVAL;
    }

    int code = symlink(t, l) == 0 ? 0 : errno;
    sn_free(t);
    sn_free(l);
    return code;
}

// read_link stores the text of the symbolic link at p, a C path, in
// out: the system says the length only by filling what it is given, so
// the block doubles from 128 bytes while it fills.
SN_HELD_STATIC static int64_t read_link(const char *p, sn_string *out) {
    for (size_t cap = 128;; cap *= 2) {
        char *buf = sn_alloc(cap);
        ssize_t n = readlink(p, buf, cap);
        if (n < 0) {
            int code = errno;
            sn_free(buf);
            return code;
        }

        if ((size_t)n < cap) {
            sn_string_drop(out);
            *out = sn_string_clone(SN_STR(buf, (int64_t)n));
            sn_free(buf);
            return 0;
        }

        sn_free(buf);
    }
}

// sn_os_readlink is os.Readlink.
SN_HELD int64_t sn_os_readlink(sn_string path, sn_string *out) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int64_t code = read_link(p, out);
    sn_free(p);
    return code;
}

// sn_os_readExecutable reads the path of the program's file, once, for
// os.Executable: on Linux the link the system keeps to the program's
// file, and on macOS the path the loader has for it, made absolute and
// resolved, since the loader keeps the path the program was started by.
SN_HELD int64_t sn_os_readExecutable(sn_string *out) {
    SN_BLOCKING;
#if defined(__APPLE__)
    uint32_t size = 0;
    (void)_NSGetExecutablePath(NULL, &size); // asks the length
    char *buf = sn_alloc(size + 1);
    if (_NSGetExecutablePath(buf, &size) != 0) {
        sn_free(buf);
        return EINVAL;
    }

    char *real = realpath(buf, NULL);
    sn_free(buf);
    if (real == NULL) {
        return errno;
    }

    sn_string_drop(out);
    *out = sn_string_clone(SN_STR(real, (int64_t)strlen(real)));
    free(real);
    return 0;
#else
    return read_link("/proc/self/exe", out);
#endif
}

// sn_os_fstat is File.Stat: what sn_os_stat says of a path, of an open
// file.
SN_HELD int64_t sn_os_fstat(int64_t fd, int64_t *size, uint32_t *mode, int64_t *sec, int64_t *nsec, uint64_t *dev,
                            uint64_t *ino) {
    SN_BLOCKING;
    struct stat st;
    int r;
    do {
        r = fstat((int)fd, &st);
    } while (r != 0 && errno == EINTR);
    if (r != 0) {
        return errno;
    }

    *size = (int64_t)st.st_size;
    *mode = mode_from_sys(st.st_mode);
#if defined(__APPLE__)
    *sec = (int64_t)st.st_mtimespec.tv_sec;
    *nsec = (int64_t)st.st_mtimespec.tv_nsec;
#else
    *sec = (int64_t)st.st_mtim.tv_sec;
    *nsec = (int64_t)st.st_mtim.tv_nsec;
#endif
    *dev = (uint64_t)st.st_dev;
    *ino = (uint64_t)st.st_ino;
    return 0;
}

// The ids of the process's parent, user and group; the user's and the
// group's are Unix's alone, and the Windows runtime has neither.
SN_HELD int64_t sn_os_Getppid(void) { return (int64_t)getppid(); }

SN_HELD int64_t sn_os_getuid(void) { return (int64_t)getuid(); }

SN_HELD int64_t sn_os_getgid(void) { return (int64_t)getgid(); }
#endif

// The program's environment is a copy the runtime makes of the one the
// process was started with, the first time it is asked about, and keeps
// under a lock: a read finds a variable through a hash index and
// copies its value out, and a write changes the copy alone. The lock
// is the one sync.RwLock is, which a reader takes with one atomic add.
// The C library's environment is never written, since its setenv
// moves memory that another thread's getenv may be reading, which no
// lock of the runtime's can stop a C library doing.
//
// The variables the process started with are copied into one block that
// lives as long as the program, and each is lent from it, as a literal
// and an argument of the command line are: a string that owns nothing,
// which a read hands out without copying, since nothing frees or
// changes the block. A variable the program set owns its bytes, which a
// later Setenv or Unsetenv frees, so a read copies it out.
static struct {
    int64_t lock; // a sync.RwLock's handle
    sn_once once;
    uint8_t *block; // the variables the process started with, one after another
    sn_string
        *entries; // KEY=VALUE each, lent from block or owning its bytes, and one of no bytes where a variable was unset
    int64_t len, cap;
    int32_t *slots; // the index: an entry's number and one, 0 for a free slot, -1 for one whose variable was unset
    int64_t nslots; // a power of two, at least twice cap: every slot that is not free was an entry's, so half are free
} env = { .once = SN_ONCE_INIT };

#if defined(_WIN32)
// sn_os_environ_utf8 returns the process's environment as UTF-8,
// KEY=VALUE each, in an array ended by NULL, read by os_windows.c from
// the system's wide block; the array and its strings are the caller's,
// from the C library's malloc.
char **sn_os_environ_utf8(void);
#else
extern char **environ;
#endif

#if defined(_WIN32)
// On Windows a variable's name is matched with no regard to case, as the
// system matches it, so the index hashes and compares names with their
// ASCII letters folded to lower case; env_fold folds a name's byte.
static inline uint8_t env_fold(uint8_t c) { return c >= 'A' && c <= 'Z' ? (uint8_t)(c + ('a' - 'A')) : c; }

SN_HELD_STATIC static uint64_t env_hash(const uint8_t *key, int64_t n) {
    uint8_t few[64];
    uint8_t *folded = n <= (int64_t)sizeof few ? few : sn_alloc((size_t)n);
    for (int64_t i = 0; i < n; i++) {
        folded[i] = env_fold(key[i]);
    }

    uint64_t h = sn_hash_bytes(folded, (size_t)n);
    if (folded != few) {
        sn_free(folded);
    }

    return h;
}

SN_HELD_STATIC static bool env_same_key(const uint8_t *a, const uint8_t *b, int64_t n) {
    for (int64_t i = 0; i < n; i++) {
        if (env_fold(a[i]) != env_fold(b[i])) {
            return false;
        }
    }

    return true;
}
#else
// On Linux and macOS a variable's name is its bytes.
static inline uint64_t env_hash(const uint8_t *key, int64_t n) { return sn_hash_bytes(key, (size_t)n); }

static inline bool env_same_key(const uint8_t *a, const uint8_t *b, int64_t n) {
    return sn_memcmp(a, b, (size_t)n) == 0;
}
#endif

// env_key_len is the length of the key of KEY=VALUE, or -1 without an =.
SN_HELD_STATIC static int64_t env_key_len(sn_string kv) {
    const uint8_t *eq = sn_memchr(kv.ptr, '=', (size_t)kv.len);
    return eq == NULL ? -1 : (int64_t)(eq - kv.ptr);
}

// env_find returns the slot of key in the index, or the slot to put it
// in when it is not there, with found saying which.
SN_HELD_STATIC static int64_t env_find(const uint8_t *key, int64_t n, bool *found) {
    int64_t mask = env.nslots - 1;
    int64_t at = (int64_t)(env_hash(key, n) & (uint64_t)mask);
    int64_t spare = -1;
    for (;; at = (at + 1) & mask) {
        int32_t slot = env.slots[at];
        if (slot == 0) {
            *found = false;
            return spare >= 0 ? spare : at;
        }

        if (slot < 0) {
            if (spare < 0) {
                spare = at;
            }

            continue;
        }

        sn_string kv = env.entries[slot - 1];
        if (kv.len > n && kv.ptr[n] == '=' && env_same_key(kv.ptr, key, n)) {
            *found = true;
            return at;
        }
    }
}

// env_rebuild builds the index anew over the entries that hold a
// variable, moved together first, with room for as many again when
// they fill more than half of it.
SN_HELD_STATIC static void env_rebuild(void) {
    int64_t live = 0;
    for (int64_t i = 0; i < env.len; i++) {
        if (env.entries[i].len > 0) {
            env.entries[live++] = env.entries[i];
        }
    }

    env.len = live;
    if (live * 2 > env.cap) {
        env.cap *= 2;
        sn_string *more = sn_alloc((size_t)env.cap * sizeof *more);
        sn_memcpy(more, env.entries, (size_t)env.len * sizeof *more);
        sn_free(env.entries);
        env.entries = more;
    }

    int64_t n = 64;
    while (n < env.cap * 2) {
        n *= 2;
    }

    sn_free(env.slots);
    env.slots = sn_alloc((size_t)n * sizeof *env.slots);
    sn_memset(env.slots, 0, (size_t)n * sizeof *env.slots);
    env.nslots = n;
    for (int64_t i = 0; i < env.len; i++) {
        bool found;
        int64_t at = env_find(env.entries[i].ptr, env_key_len(env.entries[i]), &found);
        if (found) { // a second mention of a key: the first stands
            sn_string_drop(&env.entries[i]);
            env.entries[i] = (sn_string){ 0 };
            continue;
        }

        env.slots[at] = (int32_t)(i + 1);
    }
}

// env_copy takes the process's environment, the entries with a key,
// into the block.
SN_HELD static void env_copy(void) {
    env.lock = sn_sync_newRwLock();
#if defined(_WIN32)
    char **vars = sn_os_environ_utf8();
#else
    char **vars = environ;
#endif
    int64_t n = 0, bytes = 0;
    while (vars != NULL && vars[n] != NULL) {
        bytes += (int64_t)strlen(vars[n]);
        n++;
    }

    env.cap = n < 16 ? 16 : n;
    env.entries = sn_alloc((size_t)env.cap * sizeof *env.entries);
    env.block = bytes > 0 ? sn_alloc((size_t)bytes) : NULL;
    uint8_t *at = env.block;
    for (int64_t i = 0; i < n; i++) {
        sn_string kv = SN_STR(vars[i], (int64_t)strlen(vars[i]));
        if (env_key_len(kv) > 0) {
            SN_ASSUME(at != NULL); // a variable with a key has bytes, so the block that holds them all is there
            sn_memcpy(at, kv.ptr, (size_t)kv.len);
            env.entries[env.len++] = SN_STR(at, kv.len);
            at += kv.len;
        }
    }

#if defined(_WIN32)
    for (int64_t i = 0; i < n; i++) {
        free(vars[i]);
    }

    free(vars);
#endif
    env_rebuild();
}

// env_load makes the copy the first time the environment is asked
// about; after, it reads the once's word, done.
static inline void env_load(void) { sn_once_call(&env.once, env_copy); }

// sn_os_lookupEnv is os.LookupEnv: the value of key, copied out, and
// whether the variable is set.
SN_HELD bool sn_os_lookupEnv(sn_string key, sn_string *value) {
    sn_check_string(key);
    env_load();
    if (key.len == 0) {
        return false;
    }

    sn_sync_lockShared(env.lock);
    bool found;
    int64_t at = env_find(key.ptr, key.len, &found);
    if (found) {
        sn_string kv = env.entries[env.slots[at] - 1];
        sn_string v = SN_STR(kv.ptr + key.len + 1, kv.len - key.len - 1);
        sn_string_drop(value);
        *value = kv.cap == 0 ? v : sn_string_clone(v); // lent from the block, or copied from bytes a Setenv may free
    }

    sn_sync_unlockShared(env.lock);
    return found;
}

// sn_os_setenv is os.Setenv: an empty key, one holding an = or a zero
// byte, and a value holding a zero byte are invalid arguments.
SN_HELD int64_t sn_os_setenv(sn_string key, sn_string value) {
    sn_check_string(key);
    sn_check_string(value);
    env_load();
    if (key.len == 0 || sn_memchr(key.ptr, '=', (size_t)key.len) != NULL ||
        sn_memchr(key.ptr, 0, (size_t)key.len) != NULL || sn_memchr(value.ptr, 0, (size_t)value.len) != NULL) {
        return EINVAL;
    }

    sn_string kv = sn_join(sn_join(key, SN_STR("=", 1), 0), value, 1);
    sn_sync_lock(env.lock);
    bool found;
    int64_t at = env_find(key.ptr, key.len, &found);
    if (found) {
        sn_string *old = &env.entries[env.slots[at] - 1];
        sn_string_drop(old);
        *old = kv;
    } else {
        if (env.len == env.cap) { // no room: the unset ones go, and the index is made anew
            env_rebuild();
            at = env_find(key.ptr, key.len, &found);
        }

        env.entries[env.len] = kv;
        env.slots[at] = (int32_t)(++env.len);
    }

    sn_sync_unlock(env.lock);
#if defined(_WIN32)
    sn_os_env_system(key, &value);
#endif
    return 0;
}

// sn_os_Unsetenv is os.Unsetenv.
SN_HELD void sn_os_Unsetenv(sn_string key) {
    sn_check_string(key);
    env_load();
    if (key.len == 0) {
        return;
    }

    sn_sync_lock(env.lock);
    bool found;
    int64_t at = env_find(key.ptr, key.len, &found);
    if (found) {
        sn_string *old = &env.entries[env.slots[at] - 1];
        sn_string_drop(old);
        *old = (sn_string){ 0 };
        env.slots[at] = -1;
    }
#if defined(_WIN32)
    sn_os_env_system(key, NULL);
#endif

    sn_sync_unlock(env.lock);
}

#if !defined(_WIN32) // os_windows.c has Windows'
// sn_os_TempDir is os.TempDir: the directory for temporary files, the
// TMPDIR of the environment, or /tmp when it is unset or empty.
SN_HELD sn_string sn_os_TempDir(void) {
    sn_string dir = { 0 };
    if (!sn_os_lookupEnv(SN_STR("TMPDIR", 6), &dir) || dir.len == 0) {
        sn_string_drop(&dir);
        return SN_STR("/tmp", 4);
    }

    return dir;
}
#endif

// sn_os_environ is os.Environ's: every variable as KEY=VALUE, lent from
// the block or a copy the slice owns, in a slice made once for their
// count, read under the lock so that it is the environment of one
// moment. out is a
// []string that holds nothing, whose layout is every slice's.
SN_HELD void sn_os_environ(void *out) {
    sn_slice *vars = out;
    env_load();
    sn_sync_lockShared(env.lock);
    int64_t n = 0;
    for (int64_t i = 0; i < env.len; i++) {
        n += env.entries[i].len > 0;
    }

    if (n > 0) {
        sn_slice_make(vars, 0, n, sizeof(sn_string));
        sn_string *at = vars->ptr;
        for (int64_t i = 0; i < env.len; i++) {
            if (env.entries[i].len > 0) {
                at[vars->len++] = env.entries[i].cap == 0 ? env.entries[i] : sn_string_clone(env.entries[i]);
            }
        }
    }

    sn_sync_unlockShared(env.lock);
}

// The program's own path, read once: the first call asks the system,
// through the system's own reader, and every call lends the path from
// the block kept, as os.Executable says; a read that failed is kept too,
// as its error number.
static struct {
    sn_once once;
    sn_string path;
    int64_t code;
} executable;

static void read_executable(void) { executable.code = sn_os_readExecutable(&executable.path); }

// sn_os_executable is os.Executable.
SN_HELD int64_t sn_os_executable(sn_string *out) {
    sn_once_call(&executable.once, read_executable);
    if (executable.code != 0) {
        return executable.code;
    }

    sn_string_drop(out);
    *out = SN_STR(executable.path.ptr, executable.path.len); // lent: cap 0, which no drop frees
    return 0;
}

// sn_os_env_free releases the copies the runtime keeps for the
// program's life, the environment and the program's own path, at the
// end of a debug build, which counts every block.
SN_HELD void sn_os_env_free(void) {
    sn_string_drop(&executable.path);
    executable.path = SN_STR("", 0);
    for (int64_t i = 0; i < env.len; i++) {
        sn_string_drop(&env.entries[i]);
    }

    sn_free(env.entries);
    sn_free(env.slots);
    sn_free(env.block);
    env.block = NULL;
    if (env.lock != 0) {
        sn_sync_freeLock(env.lock);
        env.lock = 0;
    }

    env.entries = NULL;
    env.slots = NULL;
    env.len = env.cap = env.nslots = 0;
}

// The standard streams are written as any file is, straight to the
// descriptor with nothing held back: what fmt prints, what is written
// to os.Stdout and os.Stderr, and a panic's message come out in the
// order the program made them, a prompt without a newline shows at
// once, and a write that fails reports the
// failure. fmt builds each call's text whole and writes it at once, so
// two tasks' lines do not interleave.
// sn_os_write writes all of buf to the file and stores how much it
// wrote: all of it, or on a failure, a disk that filled, what went
// before it, which the library's Error carries.
SN_HELD int64_t sn_os_write(int64_t fd, sn_slice_u8 buf, int64_t *n) {
    SN_BLOCKING;
    sn_check_slice((sn_slice *)&buf);
    *n = sn_write_fd((int)fd, buf.ptr, buf.len);
    return *n < buf.len ? errno : 0;
}

SN_HELD int64_t sn_os_writeString(int64_t fd, sn_string s, int64_t *n) {
    SN_BLOCKING;
    sn_check_string(s);
    *n = sn_write_fd((int)fd, s.ptr, s.len);
    return *n < s.len ? errno : 0;
}

#if !defined(_WIN32) // os_windows.c has Windows'
// read_announced is sysread announced to the scheduler, apart from the
// wait before it, which parks: what it read, or the error the read
// failed with, negated, read before the call's end, after which the
// task may be on another thread with another errno.
SN_HELD_STATIC static ssize_t read_announced(int fd, void *p, size_t len) {
    SN_BLOCKING;
    ssize_t got = sysread(fd, p, len);
    return got < 0 ? -(ssize_t)errno : got;
}

// sn_os_read reads what the file holds into buf and stores how much,
// 0 at its end. A pipe, a FIFO, a socket or a terminal, which another
// program fills, is waited for in the poller while it holds nothing,
// with the task parked and its thread free, and a wait the task's scope
// ended is ECANCELED, or ETIMEDOUT for a deadline; the read itself is
// announced, as a read of a regular file is.
SN_HELD int64_t sn_os_read(int64_t fd, sn_slice_u8 *buf, int64_t *n) {
    sn_check_slice((sn_slice *)buf);
    int cut = buf->len > 0 ? sn_net_file_wait((int)fd) : 0;
    if (cut != 0) {
        return cut == SN_NET_TIMED_OUT ? ETIMEDOUT : ECANCELED;
    }

    ssize_t got = read_announced((int)fd, buf->ptr, (size_t)buf->len);
    if (got < 0) {
        return -got;
    }

    *n = got;
    return 0;
}

// sn_os_pread fills buf from the file at the offset off, leaving the
// file's position where it was, and stores how many bytes it read: the
// system is asked as often as it takes to fill buf, each call for at
// most SN_IO_MAX bytes, so the count is short only at the end of the
// file and zero at or past it; a read a signal interrupted is asked
// again.
SN_HELD int64_t sn_os_pread(int64_t fd, sn_slice_u8 *buf, uint64_t off, int64_t *n) {
    SN_BLOCKING;
    sn_check_slice((sn_slice *)buf);
    *n = 0;
    if (off > (uint64_t)INT64_MAX) {
        return 0; // past the end of any file: nothing to read
    }

    while (*n < buf->len) {
        size_t want = (size_t)(buf->len - *n);
        ssize_t got = pread((int)fd, buf->ptr + *n, want < SN_IO_MAX ? want : SN_IO_MAX, (off_t)(off + (uint64_t)*n));
        if (got < 0) {
            if (errno == EINTR) {
                continue;
            }

            return errno;
        }

        if (got == 0) {
            break; // the end of the file
        }

        *n += got;
    }

    return 0;
}

// sn_os_pwrite writes all of buf to the file at the offset off, leaving
// the file's position where it was, asking the system as often as it
// takes, and stores how many bytes it wrote, all of them or those
// before a failure.
SN_HELD int64_t sn_os_pwrite(int64_t fd, sn_slice_u8 buf, uint64_t off, int64_t *n) {
    SN_BLOCKING;
    sn_check_slice((sn_slice *)&buf);
    if (off > (uint64_t)INT64_MAX) {
        return EINVAL;
    }

    *n = 0;
    while (*n < buf.len) {
        size_t want = (size_t)(buf.len - *n);
        ssize_t wrote = pwrite((int)fd, buf.ptr + *n, want < SN_IO_MAX ? want : SN_IO_MAX, (off_t)(off + (uint64_t)*n));
        if (wrote < 0) {
            if (errno == EINTR) {
                continue;
            }

            return errno;
        }

        *n += wrote;
    }

    return 0;
}
// sn_os_isatty is File.IsTerminal on Linux and macOS: whether the
// descriptor fd is a terminal, as isatty says.
SN_HELD bool sn_os_isatty(int64_t fd) { return isatty((int)fd) == 1; }

// sn_os_terminalSize is File.TerminalSize: the terminal's columns and
// rows, as TIOCGWINSZ gives them, and whether fd is a terminal that
// knows its size.
SN_HELD bool sn_os_terminalSize(int64_t fd, int64_t *columns, int64_t *rows) {
    struct winsize size;
    if (ioctl((int)fd, TIOCGWINSZ, &size) != 0) {
        return false;
    }

    *columns = size.ws_col;
    *rows = size.ws_row;
    return true;
}
// sn_os_lock is File.Lock and its kin: flock of the whole file, an
// exclusive lock or a shared one, waiting for it or not, which stores
// in held whether the lock was taken; a lock another holds, when not
// waiting, is held false and no failure.
SN_HELD int64_t sn_os_lock(int64_t fd, bool exclusive, bool wait, bool *held) {
    SN_BLOCKING;
    int operation = (exclusive ? LOCK_EX : LOCK_SH) | (wait ? 0 : LOCK_NB);
    int r;
    do {
        r = flock((int)fd, operation);
    } while (r != 0 && errno == EINTR);
    *held = r == 0;
    return r == 0 || (!wait && errno == EWOULDBLOCK) ? 0 : errno;
}

// sn_os_unlock gives back the file's lock, flock's, as the File that
// holds it is closed.
SN_HELD int64_t sn_os_unlock(int64_t fd) {
    SN_BLOCKING;
    return flock((int)fd, LOCK_UN) == 0 ? 0 : errno;
}

// mapped_before is what handled SIGBUS before the first mapping, which
// a fault at an address of no mapping goes back to: the system's
// default, which ends the program, unless the program set another.
static struct sigaction mapped_before;
static bool mapped_handling; // under mappings_lock

// mapped_bus is SIGBUS's handler once a file is mapped, on the
// thread's signal stack: a read of a mapped page the file no longer
// holds, a fault the system made at an address of a live mapping, is
// made to call sn_mapping_fault. Any other SIGBUS goes where it went
// before the first mapping: to the program's handler of it, when it set
// one, and otherwise to the system's default, which ends the program,
// raised again to reach it. A fault the program had ignored ends it
// too, as the system ends a program that ignores a fault it takes,
// rather than faulting again for ever; a signal sent by another stays
// ignored. A fault is told from a signal sent by its code: on Linux a
// code the kernel made is above zero and a sent one's is not, and on
// macOS a sent one's begins at SI_USER, a positive number.
SN_HELD_STATIC static void mapped_bus(int sig, siginfo_t *info, void *context) {
#if defined(__APPLE__)
    bool fault = info->si_code > 0 && info->si_code < SI_USER; // a sent signal's codes begin at SI_USER, 0x10001
#else
    bool fault = info->si_code > 0; // the kernel's codes; a sent signal's are zero or below
#endif
    if (fault && sn_mapping_has((uintptr_t)info->si_addr) &&
        sn_fault_call(context, sn_mapping_fault, (uintptr_t)info->si_addr)) {
        return;
    }

    if ((mapped_before.sa_flags & SA_SIGINFO) != 0) {
        mapped_before.sa_sigaction(sig, info, context);
        return;
    }

    if (mapped_before.sa_handler == SIG_IGN && !fault) {
        return;
    }

    if (mapped_before.sa_handler != SIG_DFL && mapped_before.sa_handler != SIG_IGN) {
        mapped_before.sa_handler(sig);
        return;
    }

    struct sigaction end;
    sn_memset(&end, 0, sizeof end);
    end.sa_handler = SIG_DFL;
    sigemptyset(&end.sa_mask);
    sigaction(SIGBUS, &end, NULL);
    raise(SIGBUS); // delivered to the default as this returns, before a fault's instruction runs again
}

SN_HELD bool sn_mapping_past_end(sn_string name, uint64_t byte) {
    char *p = cpath(name);
    if (p == NULL) {
        return false;
    }

    struct stat st;
    bool past = stat(p, &st) == 0 && (uint64_t)st.st_size <= byte;
    sn_free(p);
    return past;
}

// sn_os_mapFile is os.MapFile: mmap of the open file fd, its size bytes
// from its start, for reading, recorded among the mappings by its name
// and stored in out as a view, which the program reads and never frees.
// The first mapping sets SIGBUS's handler. The mapping is shared, which
// for one that is only read means it shows the file as it is: on macOS a
// private one keeps the bytes it was made with, another program's later
// writes and a cut short alike, where Linux shows both, so only a shared
// one reads alike on both.
SN_HELD int64_t sn_os_mapFile(int64_t fd, int64_t size, sn_string name, sn_slice_u8 *out) {
    SN_BLOCKING;
    sn_mutex_lock(&mappings_lock);
    if (!mapped_handling) {
        struct sigaction action;
        sn_memset(&action, 0, sizeof action);
        action.sa_sigaction = mapped_bus;
        action.sa_flags = SA_SIGINFO | SA_ONSTACK;
        sigemptyset(&action.sa_mask);
        mapped_handling = sigaction(SIGBUS, &action, &mapped_before) == 0;
    }

    bool handling = mapped_handling;
    sn_mutex_unlock(&mappings_lock);
    if (!handling) {
        return errno;
    }

    void *p = mmap(NULL, (size_t)size, PROT_READ, MAP_SHARED, (int)fd, 0);
    if (p == MAP_FAILED) {
        return errno;
    }

    sn_mapping_add((uintptr_t)p, (size_t)size, name);
    out->ptr = p;
    out->len = size;
    out->cap = SN_VIEW;
    return 0;
}

// sn_os_unmapFile is MappedFile.Drop: munmap of the mapping data views,
// its record freed first, and data emptied, so that the slice's own drop
// after finds no buffer to free.
SN_HELD int64_t sn_os_unmapFile(sn_slice_u8 *data) {
    SN_BLOCKING;
    sn_mapping_remove((uintptr_t)data->ptr);
    int64_t code = munmap(data->ptr, (size_t)data->len) == 0 ? 0 : errno;
    *data = (sn_slice_u8){ 0 };
    return code;
}
#if defined(__linux__)
// sn_os_inotifyOpen is the first step of os.Watch on Linux:
// inotify_init1 of a watch that does not block, registered with the
// poller for its reads, whose descriptor it stores in fd.
SN_HELD int64_t sn_os_inotifyOpen(int64_t *fd) {
    int w = inotify_init1(IN_NONBLOCK | IN_CLOEXEC);
    if (w < 0) {
        return errno;
    }

    int code = sn_net_watch(w, SN_WATCH_READ);
    if (code != 0) {
        close(w);
        return code;
    }

    *fd = w;
    return 0;
}

// sn_os_inotifyAdd is inotify_add_watch of the directory dir for the
// events of mask on the watch fd, which stores its number in wd.
SN_HELD int64_t sn_os_inotifyAdd(int64_t fd, sn_string dir, uint32_t mask, int64_t *wd) {
    SN_BLOCKING;
    char *p = cpath(dir);
    if (p == NULL) {
        return errno;
    }

    int w = inotify_add_watch((int)fd, p, mask);
    int code = w < 0 ? errno : 0;
    sn_free(p);
    *wd = w;
    return code;
}
#endif

#if defined(__APPLE__)
_Static_assert(sizeof(struct kevent) == 32, "a kevent is not the 32 bytes watch_darwin.snello reads");

// sn_os_kqueueOpen is the first step of os.Watch on macOS: kqueue of a
// queue of its own, registered with the poller for its reads, whose
// descriptor it stores in kq.
SN_HELD int64_t sn_os_kqueueOpen(int64_t *kq) {
    int q = kqueue();
    if (q < 0) {
        return errno;
    }

    int code = sn_net_watch(q, SN_WATCH_READ);
    if (code != 0) {
        close(q);
        return code;
    }

    *kq = q;
    return 0;
}

// sn_os_openEvents opens the file or directory at path for its events
// alone, O_EVTONLY, which keeps no volume from being unmounted, and
// stores its descriptor in fd.
SN_HELD int64_t sn_os_openEvents(sn_string path, int64_t *fd) {
    SN_BLOCKING;
    char *p = cpath(path);
    if (p == NULL) {
        return errno;
    }

    int f = open(p, O_EVTONLY | O_CLOEXEC, 0);
    int code = f < 0 ? errno : 0;
    sn_free(p);
    *fd = f;
    return code;
}

// sn_os_watchVnode is kevent adding the events of flags on the file fd,
// EVFILT_VNODE, to the queue kq, each reported once however often it
// happened before it is read.
SN_HELD int64_t sn_os_watchVnode(int64_t kq, int64_t fd, uint32_t flags) {
    struct kevent ev;
    EV_SET(&ev, (uintptr_t)fd, EVFILT_VNODE, EV_ADD | EV_CLEAR, flags, 0, NULL);
    return kevent((int)kq, &ev, 1, NULL, 0, NULL) == 0 ? 0 : errno;
}

// sn_os_watchRead reads the events the queue kq holds into buf, as the
// records kevent writes, and stores how many bytes in n; a queue with
// none parks the task in the poller until it has, and a wait the task's
// scope ended returns its code.
SN_HELD int64_t sn_os_watchRead(int64_t kq, sn_slice_u8 *buf, int64_t *n) {
    sn_check_slice((sn_slice *)buf);
    *n = 0;
    struct timespec none = { 0, 0 };
    for (;;) {
        int got = kevent((int)kq, NULL, 0, (struct kevent *)(void *)buf->ptr,
                         (int)(buf->len / (int64_t)sizeof(struct kevent)), &none);
        if (got > 0) {
            *n = (int64_t)got * (int64_t)sizeof(struct kevent);
            return 0;
        }

        if (got < 0 && errno != EINTR) {
            return errno;
        }

        if (got == 0) {
            int cut = sn_net_wait_fd((int)kq, false);
            if (cut != 0) {
                return cut;
            }
        }
    }
}
#endif

// sn_os_watchClose takes the watch fd off the poller and closes it.
SN_HELD int64_t sn_os_watchClose(int64_t fd) {
    sn_net_unwatch((int)fd);
    return close((int)fd) == 0 ? 0 : errno;
}

#if defined(__linux__)
// sn_os_watchRead reads what the inotify watch fd holds into buf and
// stores how many bytes in n; a watch with nothing to read parks the task
// in the poller until it has, and a wait the task's scope ended returns
// its code.
SN_HELD int64_t sn_os_watchRead(int64_t fd, sn_slice_u8 *buf, int64_t *n) {
    sn_check_slice((sn_slice *)buf);
    *n = 0;
    for (;;) {
        ssize_t got = read((int)fd, buf->ptr, (size_t)buf->len);
        if (got >= 0) {
            *n = got;
            return 0;
        }

        if (errno == EINTR) {
            continue;
        }

        if (errno != EAGAIN) {
            return errno;
        }

        int cut = sn_net_wait_fd((int)fd, false);
        if (cut != 0) {
            return cut;
        }
    }
}
#endif
#endif
