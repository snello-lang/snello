// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The math package's functions, each the system's math library's, and
// the predeclared min and max of floats.

#include "internal.h"

#include <math.h>

// sn_f64_min and sn_f64_max are the predeclared min and max on floats:
// NaN when either is NaN, and -0 below +0.
double sn_f64_min(double a, double b) {
    if (a != a || b != b) {
        return a != a ? a : b;
    }

    if (a == b) {
        return signbit(a) ? a : b;
    }

    return a < b ? a : b;
}

double sn_f64_max(double a, double b) {
    if (a != a || b != b) {
        return a != a ? a : b;
    }

    if (a == b) {
        return signbit(a) ? b : a;
    }

    return a > b ? a : b;
}

// The functions of package math, each one call of the math library's.
// A build that optimizes the program and the runtime as one unit
// writes the library's in its place, and the compiler knows the square
// root and the four roundings as instructions where the processor has
// them.
double sn_math_Sqrt(double x) { return sqrt(x); }
double sn_math_Cbrt(double x) { return cbrt(x); }
double sn_math_Floor(double x) { return floor(x); }
double sn_math_Ceil(double x) { return ceil(x); }
double sn_math_Trunc(double x) { return trunc(x); }
double sn_math_Round(double x) { return round(x); }
double sn_math_Mod(double x, double y) { return fmod(x, y); }
double sn_math_Pow(double x, double y) { return pow(x, y); }
double sn_math_Exp(double x) { return exp(x); }
double sn_math_Log(double x) { return log(x); }
double sn_math_Log2(double x) { return log2(x); }
double sn_math_Log10(double x) { return log10(x); }
double sn_math_Sin(double x) { return sin(x); }
double sn_math_Cos(double x) { return cos(x); }
double sn_math_Tan(double x) { return tan(x); }
double sn_math_Asin(double x) { return asin(x); }
double sn_math_Acos(double x) { return acos(x); }
double sn_math_Atan(double x) { return atan(x); }
double sn_math_Atan2(double y, double x) { return atan2(y, x); }
double sn_math_Sinh(double x) { return sinh(x); }
double sn_math_Cosh(double x) { return cosh(x); }
double sn_math_Tanh(double x) { return tanh(x); }
double sn_math_Hypot(double p, double q) { return hypot(p, q); }
double sn_math_Copysign(double x, double sign) { return copysign(x, sign); }
double sn_math_Remainder(double x, double y) { return remainder(x, y); }
double sn_math_FMA(double x, double y, double z) { return fma(x, y, z); }
double sn_math_Expm1(double x) { return expm1(x); }
double sn_math_Log1p(double x) { return log1p(x); }
double sn_math_Exp2(double x) { return exp2(x); }
double sn_math_Acosh(double x) { return acosh(x); }
double sn_math_Nextafter(double x, double y) { return nextafter(x, y); }

// sn_math_frexp and sn_math_ldexp are the library's frexp and ldexp,
// whose exponent is an int: the package holds Ldexp's within an int
// before the call and gives frexp no zero, infinity or NaN.
double sn_math_frexp(double x, int64_t *exp) {
    int e;
    double frac = frexp(x, &e);
    *exp = e;
    return frac;
}

double sn_math_ldexp(double frac, int64_t exp) { return ldexp(frac, (int)exp); }

// The bits of a float and back, under the library's names, for a value
// of one of them; a call is written in place.
uint64_t sn_math_Float64bits(double x) { return sn_f64_bits(x); }
double sn_math_Float64frombits(uint64_t b) { return sn_f64_from_bits(b); }
uint32_t sn_math_Float32bits(float x) { return sn_f32_bits(x); }
float sn_math_Float32frombits(uint32_t b) { return sn_f32_from_bits(b); }

// sn_math__bits_mul64 is the 128-bit product of x and y, the high half
// returned and the low half stored: the header's, under the library's
// name.
uint64_t sn_math__bits_mul64(uint64_t x, uint64_t y, uint64_t *lo) { return sn_bits_Mul64(x, y, lo); }

// sn_math__bits_div64 divides the 128-bit number hi:lo by y, the
// quotient returned and the remainder stored; the library checked that
// y is not zero and that hi is below y, so the quotient fits. A
// processor with the instruction divides at once; without one, y is
// shifted up to its top bit and the dividend split into 32-bit halves,
// each quotient digit estimated by one 64-by-32 division and corrected
// at most twice, Knuth's algorithm D at base 2^32.
uint64_t sn_math__bits_div64(uint64_t hi, uint64_t lo, uint64_t y, uint64_t *rem) {
    if (hi == 0) {
        *rem = lo % y;
        return lo / y;
    }

#if defined(__x86_64__)
    uint64_t q, r;
    __asm__("divq %4" : "=a"(q), "=d"(r) : "a"(lo), "d"(hi), "rm"(y));
    *rem = r;
    return q;
#else
    const uint64_t two32 = (uint64_t)1 << 32, mask32 = two32 - 1;
    int s = __builtin_clzll(y);
    y <<= s;
    uint64_t yn1 = y >> 32, yn0 = y & mask32;
    uint64_t un32 = s == 0 ? hi : hi << s | lo >> (64 - s);
    uint64_t un10 = lo << s;
    uint64_t un1 = un10 >> 32, un0 = un10 & mask32;
    uint64_t q1 = un32 / yn1, rhat = un32 - q1 * yn1;
    while (q1 >= two32 || q1 * yn0 > two32 * rhat + un1) {
        q1--;
        rhat += yn1;
        if (rhat >= two32) {
            break;
        }
    }

    uint64_t un21 = un32 * two32 + un1 - q1 * y;
    uint64_t q0 = un21 / yn1;
    rhat = un21 - q0 * yn1;
    while (q0 >= two32 || q0 * yn0 > two32 * rhat + un0) {
        q0--;
        rhat += yn1;
        if (rhat >= two32) {
            break;
        }
    }

    *rem = (un21 * two32 + un0 - q0 * y) >> s;
    return q1 * two32 + q0;
#endif
}

// The functions of math/bits under the library's names, each the
// header's: a call the program writes is the instruction, written in
// its place, and these are what a value of one of them calls.
#define SN_BITS_NAMED(S, W, T)                                                                                         \
    int64_t sn_math__bits_LeadingZeros##S(T x) { return sn_bits_LeadingZeros##W(x); }                                  \
    int64_t sn_math__bits_TrailingZeros##S(T x) { return sn_bits_TrailingZeros##W(x); }                                \
    int64_t sn_math__bits_OnesCount##S(T x) { return sn_bits_OnesCount##W(x); }                                        \
    int64_t sn_math__bits_Len##S(T x) { return sn_bits_Len##W(x); }                                                    \
    T sn_math__bits_Reverse##S(T x) { return sn_bits_Reverse##W(x); }                                                  \
    T sn_math__bits_RotateLeft##S(T x, int64_t k) { return sn_bits_RotateLeft##W(x, k); }

SN_BITS_NAMED(, 64, uint64_t)
SN_BITS_NAMED(8, 8, uint8_t)
SN_BITS_NAMED(16, 16, uint16_t)
SN_BITS_NAMED(32, 32, uint32_t)
SN_BITS_NAMED(64, 64, uint64_t)

uint64_t sn_math__bits_ReverseBytes(uint64_t x) { return sn_bits_ReverseBytes64(x); }
uint16_t sn_math__bits_ReverseBytes16(uint16_t x) { return sn_bits_ReverseBytes16(x); }
uint32_t sn_math__bits_ReverseBytes32(uint32_t x) { return sn_bits_ReverseBytes32(x); }
uint64_t sn_math__bits_ReverseBytes64(uint64_t x) { return sn_bits_ReverseBytes64(x); }
