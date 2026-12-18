// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The functions the compiler calls for a copy, a fill or a comparison
// whose size it does not know, memcpy, memmove, memset, memcmp and bcmp,
// supplied by the runtime so that no code of the C library's runs on a
// task's small stack, and compiled with the program, to native code, so
// that the analysis of a task's stack reads them as it reads the
// program's own. With them the functions over a text that ends in a
// zero byte the runtime's own files call, strlen, strchr, memchr and
// strcmp, and on macOS the fills the compiler calls there, bzero and
// memset_pattern16. None calls anything.
//
// Most calls are small, so a size up to 128 bytes is done by a few
// blocks of 16 bytes or less, one at each end, overlapping where the
// size is not a whole number of blocks, with no loop; every block is
// loaded before any is stored, which makes the small sizes memmove's as
// well. A larger size is done 64 bytes a step, the destination aligned
// to 16 so that no store is split across cache lines, after the first
// block and before the last 64 bytes, which are written unaligned. A
// comparison of up to 64 bytes tests words with no loop, a longer one
// 64 bytes a step with one vector, and either looks for the first
// difference only in the block that has one. The shape is the one
// "automemcpy" (Chatelet et al., ISMM 2021) measured on real sizes.
//
// A text is read a word of 8 bytes at a step, at multiples of 8: such a
// word lies within one page, so the bytes of it past the text's end are
// in memory the text is in, and the first zero byte of a word is found
// with a subtraction and two masks, with no look at each byte.

#include <stddef.h>
#include <stdint.h>

// SN_NO_CALLS keeps the compiler from making a call of one of these
// functions out of the loop of its own body, which would call itself.
#if defined(__clang__)
#define SN_NO_CALLS __attribute__((no_builtin))
#else
#define SN_NO_CALLS __attribute__((optimize("no-tree-loop-distribute-patterns")))
#endif

// SN_EVERY_BYTE is a word with a one in each of its bytes: times a
// byte, it is that byte in each. SN_TOP_BITS is the top bit of each
// byte of a word.
#define SN_EVERY_BYTE UINT64_C(0x0101010101010101)
#define SN_TOP_BITS   UINT64_C(0x8080808080808080)

// A block is loaded and stored as one register of its width: block16 at
// any address, aligned16 at a multiple of 16; lanes16 is a block read as
// two words, for a comparison.
typedef uint8_t block16 __attribute__((vector_size(16), aligned(1)));
typedef uint8_t aligned16 __attribute__((vector_size(16)));
typedef uint64_t lanes16 __attribute__((vector_size(16), aligned(1)));
typedef uint64_t block8 __attribute__((aligned(1)));
typedef uint32_t block4 __attribute__((aligned(1)));

void *memcpy(void *restrict to, const void *restrict from, size_t n);
void *memmove(void *to, const void *from, size_t n);
void *memset(void *to, int value, size_t n);
int memcmp(const void *a, const void *b, size_t n);
int bcmp(const void *a, const void *b, size_t n);
size_t strlen(const char *text);
char *strchr(const char *text, int value);
void *memchr(const void *from, int value, size_t n);
int strcmp(const char *a, const char *b);
#if defined(__APPLE__)
void bzero(void *to, size_t n);
void memset_pattern16(void *to, const void *pattern, size_t n);
#if defined(__x86_64__)
void __bzero(void *to, size_t n);
#endif
#endif

static inline block16 load16(const uint8_t *p) { return *(const block16 *)p; }
static inline void store16(uint8_t *p, block16 v) { *(block16 *)p = v; }

// move_small moves n bytes, n at most 128, by blocks at each end, every
// one loaded before any is stored.
static inline void move_small(uint8_t *d, const uint8_t *s, size_t n) {
    if (n <= 16) {
        if (n >= 8) {
            uint64_t a = *(const block8 *)s, b = *(const block8 *)(s + n - 8);
            *(block8 *)d = a;
            *(block8 *)(d + n - 8) = b;
        } else if (n >= 4) {
            uint32_t a = *(const block4 *)s, b = *(const block4 *)(s + n - 4);
            *(block4 *)d = a;
            *(block4 *)(d + n - 4) = b;
        } else if (n > 0) { // 1 to 3: the first, the middle and the last byte
            uint8_t a = s[0], b = s[n / 2], c = s[n - 1];
            d[0] = a;
            d[n / 2] = b;
            d[n - 1] = c;
        }

        return;
    }

    if (n <= 32) {
        block16 a = load16(s), b = load16(s + n - 16);
        store16(d, a);
        store16(d + n - 16, b);
        return;
    }

    if (n <= 64) {
        block16 a = load16(s), b = load16(s + 16), c = load16(s + n - 32), e = load16(s + n - 16);
        store16(d, a);
        store16(d + 16, b);
        store16(d + n - 32, c);
        store16(d + n - 16, e);
        return;
    }

    block16 a = load16(s), b = load16(s + 16), c = load16(s + 32), e = load16(s + 48);
    block16 f = load16(s + n - 64), g = load16(s + n - 48), h = load16(s + n - 32), k = load16(s + n - 16);
    store16(d, a);
    store16(d + 16, b);
    store16(d + 32, c);
    store16(d + 48, e);
    store16(d + n - 64, f);
    store16(d + n - 48, g);
    store16(d + n - 32, h);
    store16(d + n - 16, k);
}

// move_forward moves n bytes, n over 128, from the low end up: right for
// any two stretches but one whose destination starts inside its source.
// The first 16 bytes and the last 64 are loaded before any store and
// stored after the loop, since a destination a few bytes below its
// source has the loop read what those stores would have written.
static inline void move_forward(uint8_t *d, const uint8_t *s, size_t n) {
    block16 head = load16(s);
    block16 t0 = load16(s + n - 64), t1 = load16(s + n - 48), t2 = load16(s + n - 32), t3 = load16(s + n - 16);
    size_t at = 16 - ((uintptr_t)d & 15); // the first multiple of 16 past d, the head covering what is before it
    for (; at + 64 < n; at += 64) {
        block16 a = load16(s + at), b = load16(s + at + 16), c = load16(s + at + 32), e = load16(s + at + 48);
        *(aligned16 *)(d + at) = a;
        *(aligned16 *)(d + at + 16) = b;
        *(aligned16 *)(d + at + 32) = c;
        *(aligned16 *)(d + at + 48) = e;
    }

    store16(d + n - 64, t0);
    store16(d + n - 48, t1);
    store16(d + n - 32, t2);
    store16(d + n - 16, t3);
    store16(d, head);
}

// move_backward moves n bytes, n over 128, from the high end down: right
// for a destination that starts inside its source. The last 16 bytes and
// the first 64 are loaded before any store and stored after the loop,
// as move_forward's ends are, the other way round.
static inline void move_backward(uint8_t *d, const uint8_t *s, size_t n) {
    block16 tail = load16(s + n - 16);
    block16 h0 = load16(s), h1 = load16(s + 16), h2 = load16(s + 32), h3 = load16(s + 48);
    size_t cut = (uintptr_t)(d + n) & 15;
    size_t at = n - (cut == 0 ? 16 : cut); // the last multiple of 16 before the end, the tail covering what is after it
    while (at > 64) {
        at -= 64;
        block16 a = load16(s + at), b = load16(s + at + 16), c = load16(s + at + 32), e = load16(s + at + 48);
        *(aligned16 *)(d + at + 48) = e;
        *(aligned16 *)(d + at + 32) = c;
        *(aligned16 *)(d + at + 16) = b;
        *(aligned16 *)(d + at) = a;
    }

    store16(d, h0);
    store16(d + 16, h1);
    store16(d + 32, h2);
    store16(d + 48, h3);
    store16(d + n - 16, tail);
}

SN_NO_CALLS void *memcpy(void *restrict to, const void *restrict from, size_t n) {
    if (n <= 128) {
        move_small(to, from, n);
    } else {
        move_forward(to, from, n);
    }

    return to;
}

SN_NO_CALLS void *memmove(void *to, const void *from, size_t n) {
    uint8_t *d = to;
    const uint8_t *s = from;
    if (n <= 128) {
        move_small(d, s, n);
    } else if ((uintptr_t)d - (uintptr_t)s >= n) { // the destination does not start inside the source
        move_forward(d, s, n);
    } else {
        move_backward(d, s, n);
    }

    return to;
}

// fill_bytes writes byte into each of the n bytes at d: the body of
// memset, and on macOS of bzero, written into each.
static inline __attribute__((always_inline)) void fill_bytes(uint8_t *d, uint8_t byte, size_t n) {
    if (n < 16) {
        uint64_t word = SN_EVERY_BYTE * byte;
        if (n >= 8) {
            *(block8 *)d = word;
            *(block8 *)(d + n - 8) = word;
        } else if (n >= 4) {
            *(block4 *)d = (uint32_t)word;
            *(block4 *)(d + n - 4) = (uint32_t)word;
        } else if (n > 0) {
            d[0] = byte;
            d[n / 2] = byte;
            d[n - 1] = byte;
        }

        return;
    }

    block16 v = { byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte, byte };
    if (n <= 64) {
        store16(d, v);
        store16(d + n - 16, v);
        if (n > 32) {
            store16(d + 16, v);
            store16(d + n - 32, v);
        }

        return;
    }

    store16(d, v);
    for (size_t at = 16 - ((uintptr_t)d & 15); at + 64 < n; at += 64) {
        *(aligned16 *)(d + at) = v;
        *(aligned16 *)(d + at + 16) = v;
        *(aligned16 *)(d + at + 32) = v;
        *(aligned16 *)(d + at + 48) = v;
    }

    store16(d + n - 64, v);
    store16(d + n - 48, v);
    store16(d + n - 32, v);
    store16(d + n - 16, v);
}

SN_NO_CALLS void *memset(void *to, int value, size_t n) {
    fill_bytes(to, (uint8_t)value, n);
    return to;
}

#if defined(__APPLE__)
// On macOS the compiler writes a fill of zeros whose size it does not
// know as a call of bzero, and on x86-64 of __bzero.
SN_NO_CALLS void bzero(void *to, size_t n) { fill_bytes(to, 0, n); }

#if defined(__x86_64__)
SN_NO_CALLS void __bzero(void *to, size_t n) { fill_bytes(to, 0, n); }
#endif

// memset_pattern16 fills n bytes with the 16 bytes at pattern over and
// over, the last copy cut short: the compiler writes a loop that stores
// one value of 16 bytes, or a smaller one that repeats in 16, as a call
// of it on macOS.
SN_NO_CALLS void memset_pattern16(void *to, const void *pattern, size_t n) {
    uint8_t *d = to;
    block16 v = load16(pattern);
    size_t at = 0;
    for (; at + 16 <= n; at += 16) {
        store16(d + at, v);
    }

    const uint8_t *p = pattern;
    for (size_t i = 0; at + i < n; i++) {
        d[at + i] = p[i];
    }
}
#endif

// order returns the order of the first bytes that differ in two words
// read from memory, below zero where a's is smaller: in the byte order
// of the processors Snello runs on the first byte in memory is the
// least significant, so the words are compared reversed.
static inline int order(uint64_t a, uint64_t b) { return __builtin_bswap64(a) < __builtin_bswap64(b) ? -1 : 1; }

// word reads the 8 bytes at p.
static inline uint64_t word(const uint8_t *p) { return *(const block8 *)p; }

// differs64 reports whether the 64 bytes at x and y differ, by one
// vector.
static inline int differs64(const uint8_t *x, const uint8_t *y) {
    lanes16 v = (*(const lanes16 *)x ^ *(const lanes16 *)y) |
                (*(const lanes16 *)(x + 16) ^ *(const lanes16 *)(y + 16)) |
                (*(const lanes16 *)(x + 32) ^ *(const lanes16 *)(y + 32)) |
                (*(const lanes16 *)(x + 48) ^ *(const lanes16 *)(y + 48));
    return (v[0] | v[1]) != 0;
}

// first_order returns the order of the first difference in the n bytes
// at x and y, n a multiple of 8, or 0 where they are equal.
static inline int first_order(const uint8_t *x, const uint8_t *y, size_t n) {
    for (size_t i = 0; i < n; i += 8) {
        uint64_t p = word(x + i), q = word(y + i);
        if (p != q) {
            return order(p, q);
        }
    }

    return 0;
}

SN_NO_CALLS int memcmp(const void *a, const void *b, size_t n) {
    const uint8_t *x = a, *y = b;
    if (n < 8) {
        if (n >= 4) {
            uint64_t p = (uint64_t)*(const block4 *)x << 32 | *(const block4 *)(x + n - 4);
            uint64_t q = (uint64_t)*(const block4 *)y << 32 | *(const block4 *)(y + n - 4);
            if (p == q) {
                return 0;
            }

            uint32_t p0 = *(const block4 *)x, q0 = *(const block4 *)y;
            if (p0 != q0) {
                return __builtin_bswap32(p0) < __builtin_bswap32(q0) ? -1 : 1;
            }

            uint32_t p1 = *(const block4 *)(x + n - 4), q1 = *(const block4 *)(y + n - 4);
            return __builtin_bswap32(p1) < __builtin_bswap32(q1) ? -1 : 1;
        }

        for (size_t i = 0; i < n; i++) {
            if (x[i] != y[i]) {
                return x[i] < y[i] ? -1 : 1;
            }
        }

        return 0;
    }

    if (n <= 16) {
        uint64_t p = *(const block8 *)x, q = *(const block8 *)y;
        if (p != q) {
            return order(p, q);
        }

        p = *(const block8 *)(x + n - 8);
        q = *(const block8 *)(y + n - 8);
        return p == q ? 0 : order(p, q);
    }

    if (n <= 32) { // the first 16 bytes and the last 16, overlapping, as words
        if ((word(x) ^ word(y)) | (word(x + 8) ^ word(y + 8)) | (word(x + n - 16) ^ word(y + n - 16)) |
            (word(x + n - 8) ^ word(y + n - 8))) {
            int r = first_order(x, y, 16);
            return r != 0 ? r : first_order(x + n - 16, y + n - 16, 16);
        }

        return 0;
    }

    if (n <= 64) { // the first 32 bytes and the last 32, overlapping
        uint64_t differ = 0;
        for (int i = 0; i < 32; i += 8) {
            differ |= (word(x + i) ^ word(y + i)) | (word(x + n - 32 + i) ^ word(y + n - 32 + i));
        }

        if (differ == 0) {
            return 0;
        }

        int r = first_order(x, y, 32);
        return r != 0 ? r : first_order(x + n - 32, y + n - 32, 32);
    }

    size_t at = 0;
    for (; at + 64 < n; at += 64) {
        if (differs64(x + at, y + at)) {
            return first_order(x + at, y + at, 64);
        }
    }

    at = n - 64; // the last 64 bytes, overlapping the block before, whose bytes were equal
    return differs64(x + at, y + at) ? first_order(x + at, y + at, 64) : 0;
}

SN_NO_CALLS int bcmp(const void *a, const void *b, size_t n) {
    const uint8_t *x = a, *y = b;
    if (n < 8) {
        if (n >= 4) {
            return (*(const block4 *)x != *(const block4 *)y) |
                   (*(const block4 *)(x + n - 4) != *(const block4 *)(y + n - 4));
        }

        uint8_t differ = 0;
        for (size_t i = 0; i < n; i++) {
            differ |= x[i] ^ y[i];
        }

        return differ != 0;
    }

    if (n <= 16) {
        return (*(const block8 *)x != *(const block8 *)y) |
               (*(const block8 *)(x + n - 8) != *(const block8 *)(y + n - 8));
    }

    if (n <= 32) { // the first 16 bytes and the last 16, overlapping
        return ((word(x) ^ word(y)) | (word(x + 8) ^ word(y + 8)) | (word(x + n - 16) ^ word(y + n - 16)) |
                (word(x + n - 8) ^ word(y + n - 8))) != 0;
    }

    if (n <= 64) { // the first 32 bytes and the last 32, overlapping
        uint64_t differ = 0;
        for (int i = 0; i < 32; i += 8) {
            differ |= (word(x + i) ^ word(y + i)) | (word(x + n - 32 + i) ^ word(y + n - 32 + i));
        }

        return differ != 0;
    }

    for (size_t at = 0; at + 64 < n; at += 64) {
        if (differs64(x + at, y + at)) {
            return 1;
        }
    }

    return differs64(x + n - 64, y + n - 64);
}

// zero_bytes marks each byte of w that is zero with its top bit. The
// subtraction's borrow may mark a byte above a zero byte too, so only
// the lowest mark is certain: the first zero byte in memory, in the
// byte order of the processors Snello runs on.
static inline uint64_t zero_bytes(uint64_t w) { return (w - SN_EVERY_BYTE) & ~w & SN_TOP_BITS; }

// first_marked is the index of the byte the lowest mark of found is in.
static inline size_t first_marked(uint64_t found) { return (size_t)__builtin_ctzll(found) >> 3; }

SN_NO_CALLS size_t strlen(const char *text) {
    const uint8_t *s = (const uint8_t *)text, *p = s;
    for (; ((uintptr_t)p & 7) != 0; p++) { // a byte at a time to a multiple of 8
        if (*p == 0) {
            return (size_t)(p - s);
        }
    }

    for (;; p += 8) {
        uint64_t found = zero_bytes(word(p));
        if (found != 0) {
            return (size_t)(p - s) + first_marked(found);
        }
    }
}

SN_NO_CALLS char *strchr(const char *text, int value) {
    const uint8_t *p = (const uint8_t *)text;
    uint8_t byte = (uint8_t)value;
    for (; ((uintptr_t)p & 7) != 0; p++) {
        if (*p == byte) {
            return (char *)p;
        }

        if (*p == 0) {
            return NULL;
        }
    }

    uint64_t wanted = SN_EVERY_BYTE * byte;
    for (;; p += 8) { // the first byte that is the one looked for or the text's end, whichever comes first
        uint64_t w = word(p);
        uint64_t found = zero_bytes(w) | zero_bytes(w ^ wanted);
        if (found != 0) {
            p += first_marked(found);
            return *p == byte ? (char *)p : NULL;
        }
    }
}

SN_NO_CALLS void *memchr(const void *from, int value, size_t n) {
    const uint8_t *p = from;
    uint8_t byte = (uint8_t)value;
    for (; n > 0 && ((uintptr_t)p & 7) != 0; p++, n--) {
        if (*p == byte) {
            return (void *)p;
        }
    }

    uint64_t wanted = SN_EVERY_BYTE * byte;
    for (; n >= 8; p += 8, n -= 8) {
        uint64_t found = zero_bytes(word(p) ^ wanted);
        if (found != 0) {
            return (void *)(p + first_marked(found));
        }
    }

    for (; n > 0; p++, n--) {
        if (*p == byte) {
            return (void *)p;
        }
    }

    return NULL;
}

// strcmp compares a byte at a time: two texts seldom lie alike within a
// word, and the runtime compares short names.
SN_NO_CALLS int strcmp(const char *a, const char *b) {
    const uint8_t *x = (const uint8_t *)a, *y = (const uint8_t *)b;
    while (*x != 0 && *x == *y) {
        x++;
        y++;
    }

    return (int)*x - (int)*y;
}
