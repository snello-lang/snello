#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Builds and tests the Snello code written outside this repository with
# two compilers, the working tree's and that of BASE, main when not
# given, and lists every program whose result differs. Before a release,
# which is cut from main, BASE is the tag of the release before it. The
# code is that of the x libraries, Larder and the site's examples, each
# cloned at its main:
# - every package of x and Larder is checked, and then its tests are run
#   and a program is built;
# - each program of x's examples is run and held to its expected.txt;
# - both repositories are held to snello fmt's layout;
# - the site's examples are held to their rules by the site's own
#   script, scripts/examples.mjs, which needs node and npm.
# A program that fails with both compilers is named and not held against
# the branch, whose doing it is not. The script ends with status 1 when one
# fails with the working tree's compiler alone, and with 2 when the site's
# script breaks down with BASE's, since nothing of the site is compared
# then.
#
# It runs on this machine, with its Go and clang. X, LARDER and SITE name
# other places to clone from, file:///a/directory among them. What it
# makes, the clones and a cache for each compiler, is in one directory,
# removed at the end; the modules Larder requires and npm's packages go
# to the caches they always do. A command is stopped after ten minutes,
# and a process of it that holds more than 2 GB is killed, so that a fault
# of the compiler fails one program and does not take the machine's
# memory. An interrupt ends the script once the command it runs has ended.
set -eu
export LC_ALL=C # one order of names for sort and comm

base=${BASE:-main}
seconds=600
grace=10 # seconds a command told to stop has before it is killed
kilobytes=$((2 * 1024 * 1024))

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
watcher=
finish() {
    if [ -n "$watcher" ]; then
        kill "$watcher" 2>/dev/null || true
    fi
    rm -rf "$work"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

for tool in git go clang node npm timeout; do
    if ! command -v "$tool" >/dev/null; then
        echo "build/outside.sh: needs $tool" >&2
        exit 2
    fi
done

# watch kills each process below this script that holds more than its
# share of memory, looking twice a second.
watch() {
    while sleep 0.5; do
        ps -A -o pid=,ppid=,rss= | awk -v top=$$ -v most="$kilobytes" '
            { parent[$1] = $2; held[$1] = $3 }
            END {
                for (pid in held) {
                    if (held[pid] <= most) continue
                    for (up = pid; up in parent && up != top && up > 1; up = parent[up]);
                    if (up == top && pid != top) print pid
                }
            }' | while read -r pid; do
            echo "build/outside.sh: killed process $pid, which held more than $kilobytes KB" >&2
            kill -KILL "$pid" 2>/dev/null || true
        done
    done
}
watch &
watcher=$!

mkdir -p "$work/tmp" "$work/source" "$work/tree" "$work/base"
export TMPDIR="$work/tmp"

git -C "$root" archive "$base" | tar -x -C "$work/source"
(cd "$root" && go build -o "$work/tree/snello" ./cmd/snello)
(cd "$work/source" && go build -buildvcs=false -o "$work/base/snello" ./cmd/snello)
git clone --quiet --depth 1 --branch main "${X:-https://github.com/snello-lang/x}" "$work/x"
git clone --quiet --depth 1 --branch main "${LARDER:-https://github.com/Tochemey/larder}" "$work/larder"
git clone --quiet --depth 1 --branch main "${SITE:-https://github.com/snello-lang/docsite}" "$work/site"
(cd "$work/site" && npm ci --ignore-scripts --omit=optional --no-audit --no-fund --prefer-offline >/dev/null)

# try runs a command, named by what follows in $1, and notes the name
# under the compiler's directory $at, among those that failed when it
# fails, with what it printed in a file of that name.
try() {
    name=$1
    shift
    echo "$name" >>"$at/tried"
    log=$at/logs/$(echo "$name" | tr '/ ' '__')
    if timeout -k "$grace" "$seconds" "$@" >"$log" 2>&1 </dev/null; then
        rm "$log"
        return 0
    fi
    echo "$name" >>"$at/failed"
    return 1
}

# packages prints the directories below this one with a file that find's
# tests in "$@" choose.
packages() {
    find . -name '*.snello' -not -path './.git/*' "$@" -exec dirname {} \; | sort -u
}

# laid_out holds the files below this directory to snello fmt's layout,
# and notes under the name $1 those it would change.
laid_out() {
    echo "$1" >>"$at/tried"
    log=$at/logs/$(echo "$1" | tr '/ ' '__')
    if "$at/snello" fmt -l . >"$log" 2>&1 && [ ! -s "$log" ]; then
        return
    fi
    echo "$1" >>"$at/failed"
}

# repository checks, tests and builds every package of the clone $1,
# first put back as it was cloned. One the checker refuses is not tested
# or built too: it is one difference.
repository() {
    cd "$work/$1"
    git clean -fdxq
    git checkout --quiet .
    packages -name '*_test.snello' >"$work/tested"
    packages -not -name '*_test.snello' -exec grep -q '^package main$' {} \; >"$work/programs"
    for directory in $(packages); do
        package=$1/${directory#./}
        try "$package check" "$at/snello" check "$directory" || continue
        if grep -qxF "$directory" "$work/tested"; then
            try "$package test" "$at/snello" test "$directory" || true
        fi
        if grep -qxF "$directory" "$work/programs"; then
            try "$package build" "$at/snello" build -o "$work/program" "$directory" || true
        fi
    done
    laid_out "$1 fmt"
}

# example is the shell's line that runs the program $2 with the compiler
# $1 and compares what it prints, kept in the file $3. A program that
# prints what it should and then fails has failed.
example='"$1" run "./$2" >"$3" 2>&1 || { status=$?; cat "$3"; exit "$status"; }; diff "$2/expected.txt" "$3"'

# examples runs each program of x's examples.
examples() {
    cd "$work/x/examples"
    for directory in */; do
        directory=${directory%/}
        try "x/examples/$directory run" sh -c "$example" sh "$at/snello" "$directory" "$work/printed" || true
    done
}

# site holds the site's examples to their rules. Its script names each
# block that breaks one by its page and line, at the start of a line. When
# it fails and names none, it broke down itself: with BASE's compiler that
# ends the comparison.
site() {
    cd "$work/site"
    if SNELLO=$at/snello node scripts/examples.mjs src/content/docs >"$at/logs/site" 2>&1; then
        sed -n 's/^examples: \([0-9]*\) programs.*/\1/p' "$at/logs/site" >"$at/site"
        return
    fi
    if ! sed -n 's|^\(src/content/docs/[^ ]*:[0-9]*\): .*|site/\1|p' "$at/logs/site" | grep . >>"$at/failed"; then
        if [ "$compiler" = base ]; then
            cat "$at/logs/site" >&2
            echo "build/outside.sh: the site's script broke down with $base's compiler" >&2
            exit 2
        fi
        echo "site examples" >>"$at/failed"
    fi
}

for compiler in base tree; do
    at=$work/$compiler
    export SNELLO_CACHE="$at/cache"
    mkdir -p "$at/logs"
    : >"$at/failed"
    : >"$at/tried"
    from=$(date +%s)
    case $compiler in
    base) echo "$base, $(git -C "$root" rev-parse --short "$base"):" ;;
    tree) echo "the working tree:" ;;
    esac
    repository x
    examples
    repository larder
    site
    sort -u -o "$at/failed" "$at/failed"
    shown="the site's examples, some breaking their rules"
    if [ -f "$at/site" ]; then
        shown="$(cat "$at/site") of the site's examples"
    fi
    echo "  $(wc -l <"$at/tried" | tr -d ' ') checks, tests, builds and runs, and $shown, in $(($(date +%s) - from)) s"
done
cd "$root"

broken=$(comm -23 "$work/tree/failed" "$work/base/failed")
mended=$(comm -13 "$work/tree/failed" "$work/base/failed")
both=$(comm -12 "$work/tree/failed" "$work/base/failed")
if [ -n "$both" ]; then
    printf 'fail with both compilers:\n%s\n' "$both"
fi
if [ -n "$mended" ]; then
    printf 'fail with %s alone:\n%s\n' "$base" "$mended"
fi
if [ -z "$broken" ]; then
    echo "none fails with the working tree alone"
    exit 0
fi

printf 'fail with the working tree alone:\n%s\n' "$broken"
echo "$broken" | while read -r name; do
    printf '\n== %s\n' "$name"
    case $name in
    site/*) # the block's own part of the log, which ends where the next block's begins
        awk -v block="${name#site/}: " '
            /^src\/content\/docs\/[^ ]*:[0-9]+: / { shown = index($0, block) == 1 }
            shown' "$work/tree/logs/site"
        ;;
    *) tail -n 60 "$work/tree/logs/$(echo "$name" | tr '/ ' '__')" ;;
    esac
done
exit 1
