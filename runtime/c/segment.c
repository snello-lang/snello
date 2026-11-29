// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The runtime's half of unicode/segment: the properties of Unicode's
// data the package reads, each function one lookup in unicode.c's
// tables. The rules of annex 29, for grapheme clusters, words and
// sentences, are the package's, in Snello.

#include "internal.h"

int64_t sn_unicode__segment_graphemeBreak(int32_t r) { return sn_uc_gcb(r); }

int64_t sn_unicode__segment_indicConjunctBreak(int32_t r) { return sn_uc_incb(r); }

bool sn_unicode__segment_isExtendedPictographic(int32_t r) { return sn_uc_extpict(r); }

int64_t sn_unicode__segment_wordBreak(int32_t r) { return sn_uc_wb(r); }

int64_t sn_unicode__segment_sentenceBreak(int32_t r) { return sn_uc_sb(r); }
