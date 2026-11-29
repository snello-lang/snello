// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Numbers as text: integers by two digits a step in base ten and a
// digit a step in any other, floats in their shortest form by Ryū and
// to a precision by Ryū's fixed form, or from every digit of the float
// past seventeen, laid out as %e, %f and %g lay them out, bytes in
// hexadecimal, and the width and precision fmt pads and cuts to, with
// spaces or with zeros. No float is written by the C library, whose
// printf writes the point the program's locale names.

#include "internal.h"

#include <float.h>
#include <math.h>
#include <string.h>

sn_string sn_int_to_string(int64_t v) {
    return v < 0 ? sn_format_int(0 - (uint64_t)v, true) : sn_format_int((uint64_t)v, false);
}

sn_string sn_uint_to_string(uint64_t v) { return sn_format_int(v, false); }

// digits_of writes u in a base from 2 to 36 ending at end, the end of
// a buffer of at least 65 bytes, 64 binary digits and a sign, after a
// minus sign when neg says so, and returns where the text begins: a
// power of two by shifts, any other base by dividing, and ten by two
// digits a step. The digits past nine are letters, capitals when upper
// says so.
static char *digits_of(uint64_t u, int64_t base, bool neg, bool upper, char *end) {
    char *p = end;
    if (base == 10) {
        p = sn_format_uint(u, end);
    } else {
        const char *digits = upper ? "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ" : "0123456789abcdefghijklmnopqrstuvwxyz";
        uint64_t b = (uint64_t)base;
        if ((b & (b - 1)) == 0) {
            int shift = (int)sn_bits_TrailingZeros64(b);
            for (; u >= b; u >>= shift) {
                *--p = digits[u & (b - 1)];
            }
        } else {
            while (u >= b) {
                uint64_t q = u / b;
                *--p = digits[u - q * b];
                u = q;
            }
        }

        *--p = digits[u];
    }

    if (neg) {
        *--p = '-';
    }

    return p;
}

// in_base makes the string of u in a base from 2 to 36, after a minus
// sign when neg says so; 0 to 99 in base ten are views of a table.
static sn_string in_base(uint64_t u, int64_t base, bool neg, bool upper) {
    if (base == 10) {
        return sn_format_int(u, neg);
    }

    char buf[65];
    char *end = buf + sizeof buf, *p = digits_of(u, base, neg, upper, end);
    size_t n = (size_t)(end - p);
    uint8_t *q = sn_alloc(n);
    memcpy(q, p, n);
    return SN_OWNED(q, (int64_t)n);
}

// sn_strconv_appendBits writes u in a base from 2 to 36, after a minus
// sign when neg says so, after the bytes of b: the digits made in a
// buffer on the stack and copied once, nothing allocated but the room
// b may need.
void sn_strconv_appendBits(sn_slice_u8 *b, uint64_t u, int64_t base, bool neg) {
    char buf[65];
    char *end = buf + sizeof buf, *p = digits_of(u, base, neg, false, end);
    sn_strings_appendString(b, SN_STR((const uint8_t *)p, end - p));
}

// sn_int_base and sn_uint_base print an integer as %x, %X, %o and %b
// do, in base 16, 8 or 2: a negative number as a minus sign and its
// magnitude, -ff.
sn_string sn_int_base(int64_t v, int64_t base, bool upper) {
    return v < 0 ? in_base(0 - (uint64_t)v, base, true, upper) : in_base((uint64_t)v, base, false, upper);
}

sn_string sn_uint_base(uint64_t v, int64_t base, bool upper) { return in_base(v, base, false, upper); }

// sn_strconv_formatBits is strconv's FormatInt and FormatUint, which
// have checked the base: u in it, in small letters, negated when neg
// says so.
sn_string sn_strconv_formatBits(uint64_t u, int64_t base, bool neg) { return in_base(u, base, neg, false); }

// sn_char prints r as %c does: the character it is, and U+FFFD for a
// value that is no character, past U+10FFFF or a surrogate.
sn_string sn_char(int64_t r) {
    if (r < 0 || r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF)) {
        r = 0xFFFD;
    }

    return sn_string_from_rune((int32_t)r);
}

// sn_hex prints the bytes of s as %x and %X print a string: two
// hexadecimal digits a byte. s is dropped when the caller owned it.
sn_string sn_hex(sn_string s, bool upper, bool owned) {
    sn_check_string(s);
    const char *digits = upper ? "0123456789ABCDEF" : "0123456789abcdef";
    sn_string out = SN_STR("", 0);
    if (s.len > 0) {
        uint8_t *p = sn_alloc((size_t)s.len * 2);
        for (int64_t i = 0; i < s.len; i++) {
            p[2 * i] = (uint8_t)digits[s.ptr[i] >> 4];
            p[2 * i + 1] = (uint8_t)digits[s.ptr[i] & 15];
        }

        out = SN_OWNED(p, s.len * 2);
    }

    if (owned) {
        sn_string_free(s);
    }

    return out;
}

// sn_hex_bytes is sn_hex for a []u8, which it leaves to its owner.
sn_string sn_hex_bytes(sn_slice b, bool upper) { return sn_hex((sn_string){ b.ptr, b.len, 0 }, upper, false); }

// The most digits a verb asks of a float, after its point or in all:
// the largest precision a format takes, which the checker holds every
// format to. The functions the verbs call hold their precision to it
// as well, so that their memory rests on no check but their own.
enum { MOST_DIGITS = 1000000 };

// precision holds a precision to what is written: none below zero and
// MOST_DIGITS at most.
static int precision(int64_t prec) { return prec < 0 ? 0 : prec > MOST_DIGITS ? MOST_DIGITS : (int)prec; }

// A decimal is the digits of a positive finite number, without
// trailing zeros, and where the point goes among them: 0.25 is "25"
// with the point at 0, 120 is "12" with the point at 3. A float prints
// from one, laid out around its digits as %e, %f and %g lay them out.
typedef struct {
    char *d;        // the digits: small, or a block from sn_alloc when there are more than it holds
    int nd;         // how many
    int dp;         // the point's place
    char small[32]; // room for the digits of any Ryū form, which has at most eighteen, so no short form allocates
} decimal;

// decimal_digits points d at room for nd digits: its own when they fit,
// a block otherwise, which decimal_free gives back.
static void decimal_digits(decimal *d, int nd) {
    d->nd = nd;
    d->d = nd < (int)sizeof d->small ? d->small : sn_alloc((size_t)nd + 1);
}

static void decimal_free(decimal *d) {
    if (d->d != d->small) {
        sn_free(d->d);
    }
}

// Shortest digits are Ryū's (Ulf Adams, 2018): the number's interval of
// values that read back as it, scaled by a power of ten to an integer,
// and the fewest digits inside it, with the correctly rounded one when
// several are. One 128-bit multiply per bound and no division by
// anything but constants, where reading candidates back with strtod
// costs a dozen library calls a number. sn_pow10 is mkpow10.go's table.
extern const uint64_t sn_pow10[696][2];

typedef struct {
    char buf[32];
    char *d; // into buf
    int nd;
    int dp;
} ryu_dec;

static int mul_log2_log10(int x) { return (x * 78913) >> 18; }  // floor(x * log10(2))
static int mul_log10_log2(int x) { return (x * 108853) >> 15; } // floor(x * log2(10))

// ryu_digits32 writes the digits of a number below 1e9 from the bounds
// of its interval, central rounded up when cup says so, ending at
// endindex.
static void ryu_digits32(ryu_dec *d, uint32_t lower, uint32_t central, uint32_t upper, bool c0, bool cup,
                         int endindex) {
    if (upper == 0) {
        d->dp = endindex + 1;
        return;
    }

    int trimmed = 0;
    uint32_t next = 0; // the last digit trimmed, for rounding
    while (upper > 0) {
        uint32_t l = (lower + 9) / 10, c = central / 10, cdigit = central % 10, u = upper / 10;
        if (l > u) {
            break; // trimming more would leave the interval
        }

        if (l == c + 1 && c < u) {
            c++;
            cdigit = 0;
            cup = false;
        }

        trimmed++;
        c0 = c0 && next == 0;
        next = cdigit;
        lower = l;
        central = c;
        upper = u;
    }

    if (trimmed > 0) {
        cup = next > 5 || (next == 5 && !c0) || (next == 5 && c0 && (central & 1) == 1);
    }

    if (central < upper && cup) {
        central++;
    }

    endindex -= trimmed;
    uint32_t v = central;
    int n = endindex;
    while (n > d->nd) {
        uint32_t two = v % 100;
        v /= 100;
        d->d[n] = (char)('0' + two % 10);
        d->d[n - 1] = (char)('0' + two / 10);
        n -= 2;
    }

    if (n == d->nd) {
        d->d[n] = (char)('0' + v);
    }

    d->nd = endindex + 1;
    d->dp = d->nd + trimmed;
}

// ryu_digits writes the shortest digits in [lower, upper] nearest to
// central, a number below 2^64, nine digits at a time.
static void ryu_digits(ryu_dec *d, uint64_t lower, uint64_t central, uint64_t upper, bool c0, bool cup) {
    uint32_t lhi = (uint32_t)(lower / 1000000000), llo = (uint32_t)(lower % 1000000000);
    uint32_t chi = (uint32_t)(central / 1000000000), clo = (uint32_t)(central % 1000000000);
    uint32_t uhi = (uint32_t)(upper / 1000000000), ulo = (uint32_t)(upper % 1000000000);
    if (uhi == 0) {
        ryu_digits32(d, llo, clo, ulo, c0, cup, 8);
    } else if (lhi < uhi) {
        if (llo != 0) {
            lhi++;
        }

        c0 = c0 && clo == 0;
        cup = clo > 500000000 || (clo == 500000000 && cup);
        ryu_digits32(d, lhi, chi, uhi, c0, cup, 8);
        d->dp += 9;
    } else {
        d->nd = 0;
        int n = 9;
        for (uint32_t v = chi; v > 0; v /= 10) {
            d->d[--n] = (char)('0' + v % 10);
        }

        d->d += n;
        d->nd = 9 - n;
        ryu_digits32(d, llo, clo, ulo, c0, cup, d->nd + 8);
    }

    while (d->nd > 0 && d->d[d->nd - 1] == '0') {
        d->nd--;
    }

    while (d->nd > 0 && d->d[0] == '0') {
        d->nd--;
        d->dp--;
        d->d++;
    }
}

// mult64_pow10 is m times 10^q in 32 significant bits, for a float32;
// exact says whether no bit was lost.
static uint32_t mult64_pow10(uint32_t m, int *e2, int q, bool *exact) {
    if (q == 0) {
        *exact = true;
        *e2 -= 6;
        return m << 6;
    }

    uint64_t pow = sn_pow10[q + 348][1];
    if (q < 0) {
        pow += 1; // an inverse power is rounded up
    }

    __uint128_t r = (__uint128_t)m * pow;
    uint64_t hi = (uint64_t)(r >> 64), lo = (uint64_t)r;
    *e2 += mul_log10_log2(q) - 63 + 57;
    *exact = (lo << 7) == 0;
    return (uint32_t)(hi << 7 | lo >> 57);
}

// mult128_pow10 is m times 10^q in 64 significant bits, for a double.
static uint64_t mult128_pow10(uint64_t m, int *e2, int q, bool *exact) {
    if (q == 0) { // 10^0 is 2^127 in the table's terms
        *exact = true;
        *e2 -= 8;
        return m << 8;
    }

    uint64_t p0 = sn_pow10[q + 348][0], p1 = sn_pow10[q + 348][1];
    if (q < 0) {
        p0 += 1;
    }

    // The 192-bit product's bits from 119 up: m is below 2^56, so 64 of
    // them hold it.
    *e2 += mul_log10_log2(q) - 127 + 119;
    __uint128_t l = (__uint128_t)m * p0, h = (__uint128_t)m * p1;
    uint64_t l1 = (uint64_t)(l >> 64), l0 = (uint64_t)l, h1 = (uint64_t)(h >> 64), h0 = (uint64_t)h;
    uint64_t mid = l1 + h0;
    h1 += mid < l1;
    *exact = (mid << 9) == 0 && l0 == 0;
    return h1 << 9 | mid >> 55;
}

static bool divisible_by_pow5(uint64_t m, int k) {
    if (m == 0) {
        return true;
    }

    for (int i = 0; i < k; i++) {
        if (m % 5 != 0) {
            return false;
        }

        m /= 5;
    }

    return true;
}

// ryu_shortest writes the shortest digits of mant*2^exp that read back
// as it, a float32 when f32 says so.
static void ryu_shortest(ryu_dec *d, uint64_t mant, int exp, bool f32) {
    int mantbits = f32 ? 23 : 52, bias = f32 ? -127 : -1023;
    d->d = d->buf;
    d->nd = 0;
    d->dp = 0;
    if (mant == 0) {
        return;
    }

    if (exp <= 0 && __builtin_ctzll(mant) >= -exp) { // an integer: no neighbour is closer
        mant >>= -exp;
        ryu_digits(d, mant, mant, mant, true, false);
        return;
    }

    uint64_t ml, mc, mu;
    int e2;
    if (mant != (uint64_t)1 << mantbits || exp == bias + 1 - mantbits) {
        ml = 2 * mant - 1;
        mc = 2 * mant;
        mu = 2 * mant + 1;
        e2 = exp - 1;
    } else { // the bottom of a binade: the interval below is half as wide
        ml = 4 * mant - 1;
        mc = 4 * mant;
        mu = 4 * mant + 2;
        e2 = exp - 2;
    }

    if (e2 == 0) {
        ryu_digits(d, ml, mc, mu, true, false);
        return;
    }

    int q = mul_log2_log10(-e2) + 1;
    uint64_t dl, dc, du;
    bool dl0, dc0, du0;
    int el = e2, ec = e2, eu = e2;
    if (f32) {
        dl = mult64_pow10((uint32_t)ml, &el, q, &dl0);
        dc = mult64_pow10((uint32_t)mc, &ec, q, &dc0);
        du = mult64_pow10((uint32_t)mu, &eu, q, &du0);
    } else {
        dl = mult128_pow10(ml, &el, q, &dl0);
        dc = mult128_pow10(mc, &ec, q, &dc0);
        du = mult128_pow10(mu, &eu, q, &du0);
    }

    e2 = eu;
    if (q > 55) { // a large power of ten is never exact
        dl0 = dc0 = du0 = false;
    }

    if (q < 0 && q >= -24) { // a division by a power of ten may be
        dl0 = dl0 || divisible_by_pow5(ml, -q);
        dc0 = dc0 || divisible_by_pow5(mc, -q);
        du0 = du0 || divisible_by_pow5(mu, -q);
    }

    unsigned extra = (unsigned)-e2;
    uint64_t mask = ((uint64_t)1 << extra) - 1, half = (uint64_t)1 << (extra - 1);
    uint64_t fracl = dl & mask, fracc = dc & mask, fracu = du & mask;
    dl >>= extra;
    dc >>= extra;
    du >>= extra;
    bool uok = !du0 || fracu > 0;
    if (du0 && fracu == 0) {
        uok = (mant & 1) == 0; // the upper bound reads back as the number only when its mantissa is even
    }

    if (!uok) {
        du--;
    }

    bool cup = dc0 ? (fracc > half || (fracc == half && (dc & 1) == 1)) : (fracc >> (extra - 1)) == 1;
    bool lok = dl0 && fracl == 0 && (mant & 1) == 0;
    if (!lok) {
        dl++;
    }

    ryu_digits(d, dl, dc, du, dc0 && fracc == 0, cup);
    d->dp -= q;
}

static void ryu_fixed(ryu_dec *d, uint64_t mant, int exp, int prec);

// exact_digits fills a with every digit of v, positive and finite: its
// mantissa times the power of two of its exponent, worked out in
// decimal, the way a float is written when a multiplication does not
// give the digits asked for. Nothing here is the C library's, whose
// printf writes the point the program's locale names.
static void exact_digits(sn_decimal *a, double v) {
    uint64_t bits;
    memcpy(&bits, &v, 8);
    int exp = (int)(bits >> 52) & 0x7FF;
    uint64_t mant = bits & (((uint64_t)1 << 52) - 1);
    if (exp == 0) {
        exp++;
    } else {
        mant |= (uint64_t)1 << 52;
    }

    sn_decimal_assign(a, mant);
    sn_decimal_shift(a, exp - 1023 - 52);
}

// decimal_of fills d with v's digits, v positive and finite: with prec
// at zero the fewest that read back as v, as a float32 when f32 says v
// is one, by Ryū; with prec above zero v rounded to prec significant
// digits, by Ryū's fixed form up to seventeen and from every digit of
// v past them.
static void decimal_of(double v, int prec, bool f32, decimal *d) {
    if (prec == 0) {
        ryu_dec r;
        if (f32) {
            float f = (float)v;
            uint32_t bits;
            memcpy(&bits, &f, 4);
            int exp = (int)(bits >> 23) & 0xFF;
            uint64_t mant = bits & 0x7FFFFF;
            if (exp == 0) {
                exp++;
            } else {
                mant |= (uint64_t)1 << 23;
            }

            ryu_shortest(&r, mant, exp - 127 - 23, true);
        } else {
            uint64_t bits;
            memcpy(&bits, &v, 8);
            int exp = (int)(bits >> 52) & 0x7FF;
            uint64_t mant = bits & (((uint64_t)1 << 52) - 1);
            if (exp == 0) {
                exp++;
            } else {
                mant |= (uint64_t)1 << 52;
            }

            ryu_shortest(&r, mant, exp - 1023 - 52, false);
        }

        decimal_digits(d, r.nd);
        memcpy(d->d, r.d, (size_t)r.nd);
        d->dp = r.dp;
        return;
    }

    if (prec <= 17) { // Ryū's fixed digits, as %e and %g with a precision take them
        uint64_t bits;
        memcpy(&bits, &v, 8);
        int exp = (int)(bits >> 52) & 0x7FF;
        uint64_t mant = bits & (((uint64_t)1 << 52) - 1);
        if (exp == 0) {
            exp++;
        } else {
            mant |= (uint64_t)1 << 52;
        }

        ryu_dec r;
        ryu_fixed(&r, mant, exp - 1023 - 52, prec);
        decimal_digits(d, r.nd);
        memcpy(d->d, r.d, (size_t)r.nd);
        d->dp = r.dp;
        return;
    }

    sn_decimal a;
    exact_digits(&a, v);
    sn_decimal_round(&a, prec);
    decimal_digits(d, a.nd);
    memcpy(d->d, a.d, (size_t)a.nd);
    d->dp = (int)a.dp;
}

// The text being built: a block from sn_alloc and how much of it is
// written.
typedef struct {
    char *p;
    int64_t n;
} out_text;

static void out_byte(out_text *o, char c) { o->p[o->n++] = c; }

// put_e writes d as %e does, with prec digits after the point.
static void put_e(out_text *o, const decimal *d, int prec) {
    out_byte(o, d->d[0]);
    if (prec > 0) {
        out_byte(o, '.');
        for (int i = 1; i <= prec; i++) {
            out_byte(o, i < d->nd ? d->d[i] : '0');
        }
    }

    int exp = d->dp - 1;
    out_byte(o, 'e');
    out_byte(o, exp < 0 ? '-' : '+');
    exp = exp < 0 ? -exp : exp;
    if (exp >= 100) { // two digits at least, and a double's exponent has three at most
        out_byte(o, (char)('0' + exp / 100));
        exp %= 100;
    }

    out_byte(o, (char)('0' + exp / 10));
    out_byte(o, (char)('0' + exp % 10));
}

// put_f writes d as %f does, with prec digits after the point.
static void put_f(out_text *o, const decimal *d, int prec) {
    if (d->dp > 0) {
        for (int i = 0; i < d->dp; i++) {
            out_byte(o, i < d->nd ? d->d[i] : '0');
        }
    } else {
        out_byte(o, '0');
    }

    if (prec > 0) {
        out_byte(o, '.');
        for (int i = 0; i < prec; i++) {
            int j = d->dp + i;
            out_byte(o, j >= 0 && j < d->nd ? d->d[j] : '0');
        }
    }
}

// special writes the text of a float with no digits, an infinity or
// NaN, spelled +Inf, -Inf and NaN, or reports that v has digits.
static bool special(double v, sn_string *s) {
    if (v != v) {
        *s = SN_STR("NaN", 3);
    } else if (v > DBL_MAX) {
        *s = SN_STR("+Inf", 4);
    } else if (v < -DBL_MAX) {
        *s = SN_STR("-Inf", 4);
    } else {
        return false;
    }

    return true;
}

// SHORT_TEXT is room on the stack for a float's short texts, written
// there and copied once: the shortest form, a sign, 17 digits, a point
// and an exponent of four, and a fixed form of at most 17 digits, with
// room to spare.
enum { SHORT_TEXT = 64 };

// g_text writes v, finite, as %g does into o, whose buffer holds
// SHORT_TEXT bytes for the shortest form and prec + 340 otherwise:
// shortest, the fewest digits that read back as v, as a float32 when
// f32 says so, or with prec significant digits; an exponent when the
// number's own is below -4 or at least the precision, which is 6 for
// the shortest form, so a million prints as 1e+06 and 123456 as 123456.
static void g_text(out_text *o, double v, int prec, bool f32) {
    bool shortest = prec < 0;
    if (signbit(v)) {
        out_byte(o, '-');
        v = -v;
    }

    if (v == 0) {
        out_byte(o, '0');
        return;
    }

    decimal d;
    decimal_of(v, shortest ? 0 : (prec == 0 ? 1 : prec), f32, &d);
    if (shortest) {
        prec = d.nd;
    } else if (prec == 0) {
        prec = 1;
    }

    int eprec = prec;
    if (eprec > d.nd && d.nd >= d.dp) {
        eprec = d.nd;
    }

    if (shortest) {
        eprec = 6;
    }

    int exp = d.dp - 1;
    if (exp < -4 || exp >= eprec) {
        put_e(o, &d, (prec > d.nd ? d.nd : prec) - 1);
    } else {
        int digits = prec > d.dp ? d.nd : prec;
        put_f(o, &d, digits - d.dp > 0 ? digits - d.dp : 0);
    }

    decimal_free(&d);
}

// owned_text makes the string of the n bytes at p: one allocation of
// their length.
static sn_string owned_text(const char *p, int64_t n) {
    uint8_t *q = sn_alloc((size_t)(n > 0 ? n : 1));
    memcpy(q, p, (size_t)n);
    return SN_OWNED(q, n);
}

// shortest_text writes v in its shortest form into the SHORT_TEXT bytes
// at buf and returns how many it took, an infinity or NaN as special
// spells it.
static int64_t shortest_text(char *buf, double v, bool f32) {
    sn_string s;
    if (special(v, &s)) {
        memcpy(buf, s.ptr, (size_t)s.len);
        return s.len;
    }

    out_text o = { buf, 0 };
    g_text(&o, v, -1, f32);
    return o.n;
}

// format_g writes v as %g does, as g_text says, into a new string.
static sn_string format_g(double v, int prec, bool f32) {
    sn_string s;
    if (special(v, &s)) {
        return s;
    }

    if (prec < 0) {
        char buf[SHORT_TEXT];
        return owned_text(buf, shortest_text(buf, v, f32));
    }

    out_text o = { sn_alloc((size_t)prec + 340), 0 }; // a double's point is never 310 digits from its first
    g_text(&o, v, prec, f32);
    return SN_OWNED(o.p, o.n);
}

// sn_f64_to_string prints v as %v does: the shortest text that reads
// back as v, 15 for 15.0, 1e+06 for a million, +Inf and NaN.
sn_string sn_f64_to_string(double v) { return format_g(v, -1, false); }

// sn_f32_to_string is sn_f64_to_string for an f32: the fewest digits
// that read back as the same f32, so 0.1 prints as 0.1.
sn_string sn_f32_to_string(float v) { return format_g((double)v, -1, true); }

// sn_f64_g prints v with prec significant digits, as %.3v and %.3g do
// on a float.
sn_string sn_f64_g(double v, int64_t prec) { return format_g(v, precision(prec), false); }

// sn_strconv_appendFloat writes v in its shortest form, as an f32 when
// single says so, after the bytes of b: the text made on the stack and
// copied once, nothing allocated but the room b may need.
void sn_strconv_appendFloat(sn_slice_u8 *b, double v, bool single) {
    char buf[SHORT_TEXT];
    int64_t n = shortest_text(buf, v, single);
    sn_strings_appendString(b, SN_STR((const uint8_t *)buf, n));
}

// sn_f64_e prints v as %e does, one digit before the point and
// prec after it, rounded to them, then the exponent in two digits at
// least: 1.234568e+03.
sn_string sn_f64_e(double v, int64_t digits) {
    sn_string s;
    if (special(v, &s)) {
        return s;
    }

    int prec = precision(digits);
    out_text o = { sn_alloc((size_t)prec + 16), 0 }; // a sign, a digit, the point, the e and its sign, three digits
    if (signbit(v)) {
        out_byte(&o, '-');
        v = -v;
    }

    decimal d;
    if (v != 0) {
        decimal_of(v, prec + 1, false, &d);
    } else { // zero's one digit: no power of ten scales it
        decimal_digits(&d, 1);
        d.d[0] = '0';
        d.dp = 1;
    }

    put_e(&o, &d, prec);
    decimal_free(&d);

    return SN_OWNED(o.p, o.n);
}

sn_string sn_bool_to_string(bool v) { return v ? SN_STR("true", 4) : SN_STR("false", 5); }

// Fixed-precision digits are Ryū's too: the number scaled by a power of
// ten to an integer of the digits asked for, with one 128-bit multiply,
// and rounded half to even on the exact value, with what was cut off
// known to be zero or not. %e and %g reach it, and %f takes the same
// path, the number of digits being the number's exact magnitude, read
// from seventeen digits, which tell any two doubles apart, plus the
// digits after the point.
static const uint64_t pow10_u64[19] = {
    1u,
    10u,
    100u,
    1000u,
    10000u,
    100000u,
    1000000u,
    10000000u,
    100000000u,
    1000000000u,
    10000000000u,
    100000000000u,
    1000000000000u,
    10000000000000u,
    100000000000000u,
    1000000000000000u,
    10000000000000000u,
    100000000000000000u,
    1000000000000000000u,
};

// mult128_top is m times 10^q in the top 64 bits of the 192-bit
// product, for an m of 64 bits, its top bit set: bits 128 up, which 64
// bits always hold, and of which at least 62 are significant.
static uint64_t mult128_top(uint64_t m, int *e2, int q, bool *exact) {
    if (q == 0) { // 10^0 is 2^127 in the table's terms
        *exact = (m & 1) == 0;
        *e2 += 1;
        return m >> 1;
    }

    uint64_t p0 = sn_pow10[q + 348][0], p1 = sn_pow10[q + 348][1];
    if (q < 0) {
        p0 += 1;
    }

    *e2 += mul_log10_log2(q) + 1;
    __uint128_t l = (__uint128_t)m * p0, h = (__uint128_t)m * p1;
    uint64_t l1 = (uint64_t)(l >> 64), l0 = (uint64_t)l, h1 = (uint64_t)(h >> 64), h0 = (uint64_t)h;
    uint64_t mid = l1 + h0;
    h1 += mid < l1;
    *exact = mid == 0 && l0 == 0;
    return h1;
}

// format_decimal writes prec digits of m, rounding what is cut off.
// trunc says m is already short of the number.
static void format_decimal(ryu_dec *d, uint64_t m, bool trunc, bool round_up, int prec) {
    uint64_t most = pow10_u64[prec];
    int trimmed = 0;
    while (m >= most) {
        uint64_t b = m % 10;
        m /= 10;
        trimmed++;
        if (b > 5) {
            round_up = true;
        } else if (b < 5) {
            round_up = false;
        } else {
            round_up = trunc || (m & 1) == 1; // a tie goes to the even digit
        }

        if (b != 0) {
            trunc = true;
        }
    }

    if (round_up) {
        m++;
    }

    if (m >= most) { // 999…9 rounded up
        m /= 10;
        trimmed++;
    }

    d->d = d->buf;
    d->nd = prec;
    int n = prec;
    uint64_t v = m;
    while (v >= 100) {
        uint64_t two = v % 100;
        v /= 100;
        n -= 2;
        d->d[n + 1] = (char)('0' + two % 10);
        d->d[n] = (char)('0' + two / 10);
    }

    if (v > 0) {
        d->d[--n] = (char)('0' + v % 10);
    }

    if (v >= 10) {
        d->d[--n] = (char)('0' + v / 10);
    }

    while (d->nd > 0 && d->d[d->nd - 1] == '0') {
        d->nd--;
        trimmed++;
    }

    d->dp = d->nd + trimmed;
}

// ryu_fixed writes the prec significant digits of mant*2^exp, rounded,
// prec from 1 to 18.
static void ryu_fixed(ryu_dec *d, uint64_t mant, int exp, int prec) {
    int b = 64 - __builtin_clzll(mant);
    int e2 = exp;
    if (b < 64) {
        mant <<= 64 - b;
        e2 += b - 64;
    }

    int q = -mul_log2_log10(e2 + 63) + prec - 1;
    bool exact = q <= 55 && q >= 0, d0;
    uint64_t di = mult128_top(mant, &e2, q, &d0);
    if (q < 0 && q >= -22 && divisible_by_pow5(mant, -q)) {
        exact = true;
        d0 = true;
    }

    unsigned extra = (unsigned)-e2;
    uint64_t mask = ((uint64_t)1 << extra) - 1, half = (uint64_t)1 << (extra - 1);
    uint64_t frac = di & mask;
    di >>= extra;
    bool round_up = exact ? (frac > half || (frac == half && !d0) || (frac == half && d0 && (di & 1) == 1))
                          : (frac >> (extra - 1)) == 1;
    if (frac != 0) {
        d0 = false;
    }

    format_decimal(d, di, !d0, round_up, prec);
    d->dp -= q;
}

// pow10_exact holds the powers of ten a double holds exactly, 10^0 to
// 10^22.
static const double pow10_exact[23] = { 1e0,  1e1,  1e2,  1e3,  1e4,  1e5,  1e6,  1e7,  1e8,  1e9,  1e10, 1e11,
                                        1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22 };

// below_pow10 reports whether a, positive, is below 10^k, for k from
// -22 to 22: 1 when it is, 0 when it is not, and -1 when the answer is
// not exact. The power itself decides k at or above zero, since a
// double holds it; below zero a is scaled by the inverse power, 10^-k,
// which a double holds, and since a rounding keeps the order, a product
// on either side of one puts the exact product on the same side; a
// product that is one itself leaves the side unknown, and the digits
// must decide.
static int below_pow10(double a, int k) {
    if (k >= 0) {
        return a < pow10_exact[k];
    }

    double scaled = a * pow10_exact[-k];
    if (scaled == 1.0) {
        return -1;
    }

    return scaled < 1.0;
}

// fixed_digits writes v, not zero, with prec digits after the point as
// %f does into the SHORT_TEXT bytes at p and returns how many it took,
// or -1 when the digits needed are more than seventeen or none, which
// are written from every digit of v instead. The place of the point is
// estimated from the binary exponent and the digits made in one pass
// of Ryū's fixed form; where the point found differs from the estimate,
// a comparison with the power of ten tells a rounding that carried,
// whose digits stand, from an estimate one too low, whose digits are
// made again from the place found; where the comparison cannot decide,
// the place after rounding to seventeen digits is found the long way
// and the digits made again from it.
static int64_t fixed_digits(double v, int prec, char *p) {
    bool neg = signbit(v);
    double a = neg ? -v : v;
    uint64_t bits;
    memcpy(&bits, &a, 8);
    int exp = (int)(bits >> 52) & 0x7FF;
    uint64_t mant = bits & (((uint64_t)1 << 52) - 1);
    if (exp == 0) {
        exp++;
    } else {
        mant |= (uint64_t)1 << 52;
    }

    exp -= 1023 + 52;
    // v lies in [2^top, 2^(top+1)), less than a decade wide, so its first
    // digit is at the place of 2^top or one above; mul_log2_log10 is
    // floor(top * log10 2) exactly over a double's exponents, so dp is
    // the digits before the point, or one fewer, never more.
    int top = exp + (64 - __builtin_clzll(mant)) - 1;
    int dp = mul_log2_log10(top) + 1;
    int digits = dp + prec;
    if (digits > 17) {
        return -1;
    }

    ryu_dec d;
    ryu_fixed(&d, mant, exp, digits < 1 ? 1 : digits);
    if (d.dp != dp) { // the rounding carried into a new digit, or the estimate was one too low: a against 10^dp tells them apart
        int below = dp >= -22 && dp <= 22 ? below_pow10(a, dp) : -1;
        bool remake = below == 0; // a low estimate asked for too few digits
        if (below < 0) {
            ryu_fixed(&d, mant, exp, 17); // the place after rounding to seventeen digits, where the first digit lands: d holds that rounding, not the answer
            dp = d.dp;
            remake = true;
        } else {
            dp += !below;
        }

        if (remake) {
            digits = dp + prec;
            if (digits < 1 || digits > 17) {
                return -1;
            }

            ryu_fixed(&d, mant, exp, digits);
        }
    }

    if (d.dp + prec < 1) {
        return -1; // below the last digit asked for: rounded from every digit instead
    }

    int64_t n = 0;
    if (neg) {
        p[n++] = '-';
    }

    if (d.dp > 0) {
        for (int i = 0; i < d.dp; i++) {
            p[n++] = i < d.nd ? d.d[i] : '0';
        }
    } else {
        p[n++] = '0';
    }

    if (prec > 0) {
        p[n++] = '.';
        for (int i = 0; i < prec; i++) {
            int j = d.dp + i;
            p[n++] = j >= 0 && j < d.nd ? d.d[j] : '0';
        }
    }

    return n;
}

// fixed_text writes v with prec digits after the point into the
// SHORT_TEXT bytes at buf, when the text is short: an infinity or NaN
// as special spells it, and at most seventeen digits by fixed_digits;
// it returns how many bytes, or -1 for a text made from every digit.
static int64_t fixed_text(double v, int prec, char *buf) {
    sn_string s;
    if (special(v, &s)) {
        memcpy(buf, s.ptr, (size_t)s.len);
        return s.len;
    }

    return v != 0 && prec <= 17 ? fixed_digits(v, prec, buf) : -1;
}

// fixed_long writes v with prec digits after the point from every digit
// of v, rounded to the place asked for: the text fixed_text does not
// make.
static sn_string fixed_long(double v, int prec) {
    bool neg = signbit(v);
    sn_decimal a = { .nd = 0, .dp = 0 }; // zero has no digits
    if (v != 0) {
        exact_digits(&a, neg ? -v : v);
        sn_decimal_round(&a, a.dp + prec);
    }

    int64_t whole = a.dp > 0 ? a.dp : 1;
    char *p = sn_alloc((size_t)(neg + whole + 1 + prec));
    int64_t n = 0;
    if (neg) {
        p[n++] = '-';
    }

    for (int64_t i = 0; i < whole; i++) {
        p[n++] = i < a.dp && i < a.nd ? (char)a.d[i] : '0';
    }

    if (prec > 0) {
        p[n++] = '.';
        for (int64_t i = 0; i < prec; i++) {
            int64_t at = a.dp + i;
            p[n++] = at >= 0 && at < a.nd ? (char)a.d[at] : '0';
        }
    }

    return SN_OWNED(p, n);
}

// sn_f64_fixed prints v with prec digits after the point, as %.2f
// does, however many that takes, and an infinity or NaN as special
// spells it.
sn_string sn_f64_fixed(double v, int64_t digits) {
    int prec = precision(digits);
    char buf[SHORT_TEXT];
    int64_t n = fixed_text(v, prec, buf);
    return n >= 0 ? owned_text(buf, n) : fixed_long(v, prec);
}

// sn_strconv_formatFixed is strconv's FormatFloat with a precision:
// prec digits after the point, prec not negative, however many that is.
// A double is a whole number times a power of two no smaller than
// 2^-1074, and 2^-k has exactly k digits after its point, so no double
// has a digit that is not zero past the 1074th: the digits are worked
// out to there, every one exact, and zeros make up the rest without any
// arithmetic. A text longer than memory holds is the failure of any
// allocation.
sn_string sn_strconv_formatFixed(double v, int64_t prec) {
    enum { LAST_DIGIT = 1074 };
    if (prec <= LAST_DIGIT) {
        return sn_f64_fixed(v, prec);
    }

    sn_string s = sn_f64_fixed(v, LAST_DIGIT);
    if (s.ptr[s.len - 1] < '0' || s.ptr[s.len - 1] > '9') {
        return s; // an infinity or NaN
    }

    if (prec - LAST_DIGIT > PTRDIFF_MAX - s.len) {
        sn_panic(SN_STR("out of memory", 13));
    }

    int64_t n = s.len + (prec - LAST_DIGIT);
    uint8_t *p = sn_alloc((size_t)n);
    memcpy(p, s.ptr, (size_t)s.len);
    memset(p + s.len, '0', (size_t)(prec - LAST_DIGIT));
    sn_string_free(s);
    return SN_OWNED(p, n);
}

// sn_strconv_appendFixed writes v with prec digits after the point, as
// sn_strconv_formatFixed writes it, after the bytes of b: on the stack
// and copied once for the short texts, through the string for the rest.
void sn_strconv_appendFixed(sn_slice_u8 *b, double v, int64_t prec) {
    char buf[SHORT_TEXT];
    int64_t n = fixed_text(v, precision(prec), buf);
    if (n >= 0) {
        sn_strings_appendString(b, SN_STR((const uint8_t *)buf, n));
        return;
    }

    sn_string s = sn_strconv_formatFixed(v, prec);
    sn_strings_appendString(b, s);
    sn_string_free(s);
}

// sn_int_digits gives the decimal text of an integer, which it takes,
// at least prec digits long, zeros after the sign making up the rest,
// as %.3d does; a precision of zero prints zero as nothing.
sn_string sn_int_digits(sn_string s, int64_t prec) {
    sn_check_string(s);
    int64_t sign = s.len > 0 && s.ptr[0] == '-' ? 1 : 0;
    int64_t digits = s.len - sign;
    if (prec == 0 && digits == 1 && s.ptr[sign] == '0') {
        sn_string_free(s);
        return SN_STR("", 0);
    }

    if (digits >= prec) {
        return s;
    }

    int64_t n = sign + prec;
    char *p = sn_alloc((size_t)n);
    memcpy(p, s.ptr, (size_t)sign);
    memset(p + sign, '0', (size_t)(prec - digits));
    memcpy(p + sign + prec - digits, s.ptr + sign, (size_t)digits);
    sn_string_free(s);
    return SN_OWNED(p, n);
}

// sn_truncate gives the first prec characters of s, a character being
// a UTF-8 sequence, as %.2s does; s is dropped when the caller
// owned it, and the result is owned then too.
sn_string sn_truncate(sn_string s, int64_t prec, bool owned) {
    sn_check_string(s);
    int64_t i = 0;
    for (int64_t chars = 0; i < s.len && chars < prec; chars++) {
        int32_t r;
        i += sn_utf8_decode(s.ptr + i, s.len - i, &r);
    }

    if (!owned) {
        return (sn_string){ s.ptr, i, 0 };
    }

    char *p = sn_alloc((size_t)(i > 0 ? i : 1));
    memcpy(p, s.ptr, (size_t)i);
    sn_string_free(s);
    return SN_OWNED(p, i);
}

// sn_pad widens s to width characters with spaces, before it or after
// it when left says so, as a width in a format does; a character is a
// UTF-8 sequence, counted by its first byte. s is dropped when the
// caller owned it, and the result is owned whatever s was: the emitted
// code frees it, so a string already as wide comes back as it is only
// when it was owned, and as a copy when it was lent, a variable or a
// field whose bytes the caller keeps.
sn_string sn_pad(sn_string s, int64_t width, bool left, bool owned) {
    sn_check_string(s);
    int64_t chars = 0; // runes: an invalid byte is one
    for (int64_t i = 0; i < s.len; chars++) {
        int32_t r;
        i += sn_utf8_decode(s.ptr + i, s.len - i, &r);
    }

    if (chars >= width) {
        return owned ? s : sn_string_clone(s);
    }

    int64_t fill = width - chars;
    uint8_t *p = sn_alloc((size_t)(s.len + fill));
    memset(p, ' ', (size_t)(s.len + fill));
    memcpy(p + (left ? 0 : fill), s.ptr, (size_t)s.len);
    width = s.len + fill;
    if (owned) {
        sn_string_free(s);
    }

    return SN_OWNED(p, width);
}

// sn_pad_zero widens the text of a number to width with zeros after
// its sign, as the 0 flag does: 00042, -0042, 0003.142. An infinity or
// NaN has no digits to follow them and is widened with spaces. s is
// dropped when the caller owned it, and the result is owned, as
// sn_pad's is.
sn_string sn_pad_zero(sn_string s, int64_t width, bool owned) {
    sn_check_string(s);
    int64_t sign = s.len > 0 && (s.ptr[0] == '-' || s.ptr[0] == '+') ? 1 : 0;
    bool inf = s.len == 4 && memcmp(s.ptr + 1, "Inf", 3) == 0, nan = s.len == 3 && memcmp(s.ptr, "NaN", 3) == 0;
    if (inf || nan) {
        return sn_pad(s, width, false, owned);
    }

    if (s.len >= width) {
        return owned ? s : sn_string_clone(s);
    }

    uint8_t *p = sn_alloc((size_t)width);
    memcpy(p, s.ptr, (size_t)sign);
    memset(p + sign, '0', (size_t)(width - s.len));
    memcpy(p + sign + (width - s.len), s.ptr + sign, (size_t)(s.len - sign));
    if (owned) {
        sn_string_free(s);
    }

    return SN_OWNED(p, width);
}

// strconv's reading of a float, in Snello, reads the same table of the
// powers of ten through this.
// sn_strconv_pow10Words is entry i of the table, 10^(i-348)'s mantissa
// in 128 bits: the low word, with the high one written in high; an i
// outside the table gives 0 and writes 0.
uint64_t sn_strconv_pow10Words(int64_t i, uint64_t *high) {
    if (i < 0 || i >= 696) {
        *high = 0;
        return 0;
    }

    *high = sn_pow10[i][1];
    return sn_pow10[i][0];
}
