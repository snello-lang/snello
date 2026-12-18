#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Runs inside an image build/distros.sh makes of a distribution, as
# check.sh bare or check.sh clang. With clang, the one package a build
# needs, a developer's first five minutes pass: snello doctor, then a
# module snello new starts, run, run for a debugger, and tested; the
# runtime built with the distribution's own C library makes no call into
# it but through its layer, as TestRuntimeCallsMoved walks it, and,
# where the image holds the backend's tests, the tests of crypto/secret
# pass with its clang. With
# nothing to build with, snello doctor fails and names the install
# command FIX names for the distribution, and build, run and test say
# that line and nothing else.
set -eu
mode=$1
tests=/usr/local/lib/snello-tests
cd "$(mktemp -d)"
fail() {
    echo "$*" >&2
    exit 1
}
case $mode in
clang)
    snello doctor
    snello new hello
    cd hello
    said=$(snello run .)
    [ "$said" = "Hello, Snello!" ] || fail "snello run printed: $said"
    said=$(snello run -debug .)
    [ "$said" = "Hello, Snello!" ] || fail "snello run -debug printed: $said"
    snello test .
    (cd "$tests/stack" && ./stack.test -test.run '^TestRuntimeCallsMoved$' -test.v)
    if [ -x "$tests/llvm/llvm.test" ]; then
        (cd "$tests/llvm" && ./llvm.test -test.run '^(TestSecretsLeaveMemory|TestZeroizeIsWritten)$')
    fi
    ;;
bare)
    if said=$(snello doctor); then
        fail "snello doctor passed with nothing to build with"
    fi
    case $said in
    *"install it with $FIX, or set CLANG"*) ;;
    *) fail "snello doctor said: $said" ;;
    esac
    snello new hello
    cd hello
    for command in build run test; do
        if said=$(snello "$command" . 2>&1); then
            fail "snello $command passed with nothing to build with"
        fi
        [ "$said" = "clang not found: install it with $FIX, or set CLANG" ] ||
            fail "snello $command said: $said"
    done
    ;;
*)
    echo "usage: check.sh bare|clang" >&2
    exit 2
    ;;
esac
echo "$mode: ok"
