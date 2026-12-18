// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package native

import (
	"strings"
	"testing"
)

// TestHeader writes the header of the bound example's package and
// checks the prototype of each form that crosses: a number, a view of
// a string and of bytes, a buffer, an out-parameter and a bool.
func TestHeader(t *testing.T) {
	_, tally := boundBindings(t)
	header := string(Header(tally))
	for _, want := range []string{
		"#include \"snello.h\"",
		"sn_int snm_tally_open(sn_int start);",
		"sn_int snm_tally_Live(void);",
		"sn_int snm_tally_add(sn_int handle, sn_int n);",
		"void snm_tally_release(sn_int handle);",
		"sn_int snm_tally_Sum(sn_slice_u8 xs);",
		"sn_int snm_tally_Fill(sn_slice_u8 * buf, uint8_t b);",
		"bool snm_tally_Parse(sn_string s, sn_int * n);",
	} {
		if !strings.Contains(header, want) {
			t.Errorf("header lacks %q:\n%s", want, header)
		}
	}
}

// TestAnnouncers writes the stubs of the bound example's package: each
// includes the header, announces the call around it, makes it off a
// task's small stack through sn_foreign_call, keeps a result and passes
// every argument, a function of none and one of no result among them,
// and is written into no caller.
func TestAnnouncers(t *testing.T) {
	_, tally := boundBindings(t)
	stubs := string(Announcers(tally))
	for _, want := range []string{
		"#include \"tally.snello.h\"",
		"struct sn_announced_snm_tally_add_call {\n    sn_int a0;\n    sn_int a1;\n    sn_int result;\n};",
		"static void *sn_announced_snm_tally_add_run(void *arg) {\n    struct sn_announced_snm_tally_add_call *call = arg;\n    call->result = snm_tally_add(call->a0, call->a1);\n    return 0;\n}",
		"__attribute__((noinline)) sn_int sn_announced_snm_tally_add(sn_int a0, sn_int a1) {\n    struct sn_announced_snm_tally_add_call call;\n    call.a0 = a0;\n    call.a1 = a1;\n    sn_block_begin();\n    sn_foreign_call(sn_announced_snm_tally_add_run, &call);\n    sn_block_end();\n    return call.result;\n}",
		"__attribute__((noinline)) sn_int sn_announced_snm_tally_Live(void) {",
		"    call->result = snm_tally_Live();\n",
		"__attribute__((noinline)) void sn_announced_snm_tally_release(sn_int a0) {\n    struct sn_announced_snm_tally_release_call call;\n    call.a0 = a0;\n    sn_block_begin();\n    sn_foreign_call(sn_announced_snm_tally_release_run, &call);\n    sn_block_end();\n}",
		"bool sn_announced_snm_tally_Parse(sn_string a0, sn_int * a1) {",
	} {
		if !strings.Contains(stubs, want) {
			t.Errorf("stubs lack %q:\n%s", want, stubs)
		}
	}

	if got := AnnouncersFile(tally); got != "tally.snello.announced.c" {
		t.Errorf("the stubs' file is %q, want tally.snello.announced.c", got)
	}
}
