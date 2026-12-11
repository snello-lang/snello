// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Slices: making one, pushing, popping, inserting, removing, reversing,
// cloning and cutting; growing is snello.c's and sorting sort.c's.

#include "internal.h"

#include <stdio.h>
#include <string.h>

void sn_slice_own(const sn_slice *s, const char *what) {
    if (s->cap == SN_VIEW) {
        sn_panic_text("%s on a sub-slice: it lends the elements of its slice and cannot change its length", what);
    }
}

int64_t sn_slice_cap(const sn_slice *s) { return s->cap == SN_VIEW || s->cap == SN_CALLER ? s->len : s->cap; }

// sn_slice_unframe gives a slice laid out in a caller's frame a buffer
// of its own, for a function that keeps the slice past its call: its
// elements are copied as they are, since they are the function's.
void sn_slice_unframe(sn_slice *s, size_t size) {
    if (s->cap == SN_CALLER) {
        sn_slice_grow(s, s->len, size);
    }
}

void sn_slice_free(sn_slice *s) {
    sn_check_slice(s);
    sn_slice_own(s, "replacing");
    if (s->cap != SN_CALLER) { // a caller's frame holds it
        sn_free(s->ptr);
    }

    s->ptr = NULL;
    s->len = 0;
    s->cap = 0;
    SN_POISON(*s);
}

// sn_slice_bounds stops the program for the slice expression [lo:hi]
// on n elements, the high bound first.
_Noreturn void sn_slice_bounds(int64_t lo, int64_t hi, int64_t n) {
    if (hi < 0 || hi > n) {
        sn_panic_numbers("slice bounds out of range [:%lld] with length %lld", hi, n);
    }

    if (lo < 0) {
        sn_panic_numbers("slice bounds out of range [%lld:]", lo, 0);
    }

    sn_panic_numbers("slice bounds out of range [%lld:%lld]", lo, hi);
}

// sn_alloc_elems is a block of n elements of size bytes, uninitialized,
// for a buffer a library keeps outside a slice: a count whose bytes no
// address reaches is out of memory, as make's capacity is, since the
// product would wrap to a small block.
void *sn_alloc_elems(int64_t n, size_t size) {
    if (n < 0 || (size != 0 && (uint64_t)n > (uint64_t)PTRDIFF_MAX / size)) {
        sn_panic(SN_STR("out of memory: no buffer holds that many elements", 49));
    }

    return sn_alloc((size_t)n * size);
}

// sn_alloc_slots is a block of n slots of size bytes with words words of
// the holder's own before them, zero at first, which a btree's node keeps
// its count and its other blocks in, and a buffer.Buffer its count and the
// bit of each slot: the address returned is the first slot's, and the
// words lie before it, sn_slot_word(p, i) the i-th; sn_free_slots frees
// the block by that address. The header keeps the slots aligned as the
// allocator aligns a block.
void *sn_alloc_slots(int64_t n, size_t size, size_t align, int64_t words) {
    uint64_t room = (uint64_t)PTRDIFF_MAX - SN_CACHE_LINE;
    if (n < 0 || words < 0 || (uint64_t)words > room / sizeof(int64_t) / 2 ||
        (size != 0 && (uint64_t)n > (room - (uint64_t)(words + 1) * sizeof(int64_t)) / size)) {
        sn_panic(SN_STR("out of memory: no buffer holds that many elements", 49));
    }

    // The header, the holder's words and the word after them, rounded to
    // the elements' alignment, so that the first slot is aligned: the
    // block's size is then a multiple of the alignment too, which aligns
    // the block itself.
    size_t alignment = align > SN_MAX_ALIGN ? align : SN_MAX_ALIGN;
    size_t header = (size_t)(words + 1) * sizeof(int64_t);
    size_t head = (header + alignment - 1) / alignment * alignment;
    char *block = sn_alloc(head + (size_t)n * size);
    memset(block, 0, head);
    char *slots = block + head;
    memcpy(slots - sizeof head, &head, sizeof head);
#ifdef SN_DEBUG
    if (((uintptr_t)slots & (align - 1)) != 0) {
        sn_panic(SN_STR("a block of slots was not aligned for its elements", 49));
    }
#endif
    return slots;
}

void sn_free_slots(void *p) {
    if (p == NULL) {
        return; // no block, as sn_free takes none
    }

    size_t head;
    memcpy(&head, (char *)p - sizeof head, sizeof head);
    sn_free((char *)p - head);
}

void sn_slice_make(sn_slice *out, int64_t len, int64_t cap, size_t size) {
    if (len < 0) {
        sn_panic(SN_STR("makeslice: len out of range", 27));
    }

    if (cap < len ||
        (size != 0 &&
         (uint64_t)cap >
             (uint64_t)PTRDIFF_MAX /
                 size)) { // a capacity whose bytes no address reaches: the product would wrap to a small block
        sn_panic(SN_STR("makeslice: cap out of range", 27));
    }

    out->ptr = sn_alloc((size_t)cap * size);
    memset(out->ptr, 0, (size_t)cap * size);
    out->len = len;
    out->cap = cap;
}

void sn_slice_push(sn_slice *s, const void *v, size_t size) {
    sn_slice_own(s, "Push");
    sn_slice_grow(s, s->len + 1, size);
    memcpy((char *)s->ptr + (size_t)s->len * size, v, size);
    s->len++;
}

bool sn_slice_pop(sn_slice *s, void *out, size_t size) {
    sn_check_slice(s);
    sn_slice_own(s, "Pop");
    if (s->len == 0) {
        return false;
    }

    s->len--;
    memcpy(out, (char *)s->ptr + (size_t)s->len * size, size);
    return true;
}

void sn_slice_insert(sn_slice *s, int64_t i, const void *v, size_t size) {
    sn_check_slice(s);
    sn_slice_own(s, "Insert");
    if ((uint64_t)i > (uint64_t)s->len) {
        sn_slice_bounds(i, s->len, s->len); // reported as the slice [i:len]: [7:3]
    }

    sn_slice_grow(s, s->len + 1, size);
    char *at = (char *)s->ptr + (size_t)i * size;
    memmove(at + size, at, (size_t)(s->len - i) * size);
    memcpy(at, v, size);
    s->len++;
}

void sn_slice_remove(sn_slice *s, int64_t i, void *out, size_t size) {
    sn_slice_own(s, "Remove");
    sn_index(i, s->len);
    char *at = (char *)s->ptr + (size_t)i * size;
    memcpy(out, at, size);
    memmove(at, at + size, (size_t)(s->len - i - 1) * size);
    s->len--;
}

// exchange swaps the size bytes at a and b through a buffer on the
// stack, a piece at a time, so an element of any size fits.
static void exchange(char *a, char *b, size_t size) {
    char tmp[256];
    for (size_t done = 0; done < size; done += sizeof tmp) {
        size_t n = size - done < sizeof tmp ? size - done : sizeof tmp;
        memcpy(tmp, a + done, n);
        memcpy(a + done, b + done, n);
        memcpy(b + done, tmp, n);
    }
}

// reverse_core reverses the n elements at p; inlined into a copy for
// each common size, a swap is two loads and two stores.
static inline __attribute__((always_inline)) void reverse_core(char *p, int64_t n, size_t size) {
    char *lo = p, *hi = p + (size_t)(n - 1) * size;
    char tmp[size];
    for (; lo < hi; lo += size, hi -= size) {
        memcpy(tmp, lo, size);
        memcpy(lo, hi, size);
        memcpy(hi, tmp, size);
    }
}

// sn_slice_reserve makes room in s for at least need elements of size
// bytes, growing as Push does, after asking that s own its buffer, as
// every operation that changes a slice's length asks, naming what.
void sn_slice_reserve(sn_slice *s, int64_t need, size_t size, const char *what) {
    sn_slice_own(s, what);
    sn_slice_grow(s, need, size);
}

// sn_slice_index_byte returns the position of the first element of
// one byte equal to c among n at p, or -1, by memchr.
int64_t sn_slice_index_byte(const void *p, int64_t n, uint8_t c) {
    if (n <= 0) {
        return -1;
    }

    const uint8_t *at = memchr(p, c, (size_t)n);
    return at == NULL ? -1 : at - (const uint8_t *)p;
}

void sn_slice_reverse(sn_slice *s, size_t size) {
    sn_check_slice(s);
    if (s->len < 2 || size == 0) {
        return;
    }

    switch (size) {
    case 1:
        reverse_core(s->ptr, s->len, 1);
        break;
    case 4:
        reverse_core(s->ptr, s->len, 4);
        break;
    case 8:
        reverse_core(s->ptr, s->len, 8);
        break;
    case 16:
        reverse_core(s->ptr, s->len, 16);
        break;
    case 24:
        reverse_core(s->ptr, s->len, 24);
        break;
    default:
        if (size > 256) { // a large element a piece at a time, through a buffer on the stack
            char *lo = s->ptr, *hi = (char *)s->ptr + (size_t)(s->len - 1) * size;
            for (; lo < hi; lo += size, hi -= size) {
                exchange(lo, hi, size);
            }
        } else {
            reverse_core(s->ptr, s->len, size);
        }
    }
}

void sn_slice_clone(const sn_slice *s, sn_slice *out, size_t size) {
    sn_check_slice(s);
    out->ptr = sn_alloc((size_t)s->len * size);
    memcpy(out->ptr, s->ptr, (size_t)s->len * size);
    out->len = s->len;
    out->cap = s->len;
}

void sn_slice_sub(const sn_slice *s, int64_t lo, int64_t hi, sn_slice *out, size_t size) {
    sn_check_slice(s);
    if (lo < 0 || hi < lo || hi > s->len) {
        sn_slice_bounds(lo, hi, s->len);
    }

    out->ptr = (char *)s->ptr + (size_t)lo * size;
    out->len = hi - lo;
    out->cap = SN_VIEW;
}
