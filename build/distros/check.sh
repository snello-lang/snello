#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Runs inside an image build/distros.sh makes of a distribution, as
# check.sh bare or check.sh clang. With clang, the one package a build
# needs, a developer's first five minutes pass: snello doctor, then a
# module snello new starts, run, run for a debugger, and tested. With
# nothing to build with, snello doctor fails and names the install
# command FIX names for the distribution, and build, run and test say
# that line and nothing else.
set -eu
mode=$1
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
