#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Runs a command inside the image build/Dockerfile describes, with the
# repository mounted at /src, as the user running it so that what the
# command writes under the repository, bin/snello, is the user's own
# on a Linux host as on a Mac, with the Go caches and Snello's, which
# keeps the compiled runtime, in directories under the user's cache so
# that a second run builds only what changed and CI can keep them
# between runs: Snello's is the one a Linux host's own builds use, and
# the Go caches are beside it in snello-dev, never inside it, since
# Snello's cache is trimmed as Snello's alone and holds nothing another
# program keeps; and the compilers named as every
# build tool reads them; with NATIVE=1 set, runs the command on the
# host instead; Go is told not to stamp binaries with the repository's
# version control state, which git refuses to read from a mount whose
# owner it does not trust, so a binary built here carries no commit
# and snello version leaves the commit out. The
# Makefile's targets go through it, and so do CI's Linux jobs for the
# Go suite and the benchmarks, which are not the Makefile's business:
# it runs Snello.
set -eu
if [ -n "${NATIVE:-}" ]; then
    exec "$@"
fi

caches="${XDG_CACHE_HOME:-$HOME/.cache}"
cache="$caches/snello"
go_caches="$caches/snello-dev"
mkdir -p "$cache" "$go_caches"

# The Go caches were once inside Snello's. One still there is moved
# beside it, where none is yet, so that Snello's cache holds nothing of
# another program's and is trimmed.
for name in go-build go-mod; do
    if [ -d "$cache/$name" ] && [ ! -e "$go_caches/$name" ]; then
        mv "$cache/$name" "$go_caches/$name"
    fi
done

mkdir -p "$go_caches/go-build" "$go_caches/go-mod"
exec docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)":/src -v "$go_caches/go-build":/go-build -v "$go_caches/go-mod":/go-mod -v "$cache":/snello-cache -w /src -e HOME=/tmp -e GOCACHE=/go-build -e GOMODCACHE=/go-mod -e SNELLO_CACHE=/snello-cache -e GOFLAGS=-buildvcs=false -e CC=clang -e CLANG=clang snello-dev "$@"
