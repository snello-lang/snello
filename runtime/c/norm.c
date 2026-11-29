// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The runtime's half of unicode/norm: the tables of Unicode's data the
// package reads, each function one lookup in unicode.c's. The forms,
// the decomposition, the canonical order, the composition and the quick
// check are the package's, in Snello.

#include "internal.h"

int64_t sn_unicode__norm_combiningClass(int32_t r) { return sn_uc_ccc(r); }

int32_t sn_unicode__norm_composition(int32_t a, int32_t b) { return sn_uc_compose(a, b); }

int64_t sn_unicode__norm_mapping(int32_t r, bool compat, int64_t *at) { return sn_uc_mapping(r, compat, at); }

int32_t sn_unicode__norm_mapped(int64_t at) { return sn_uc_mapped(at); }

int64_t sn_unicode__norm_quickCheck(int32_t r) { return sn_uc_quick(r); }
