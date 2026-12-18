#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Checks the first five minutes of a developer on each supported Linux
# distribution, the releases their makers still give security fixes
# to: builds snello for Linux, once for each processor, with the
# analysis's test of the runtime's calls and crypto/secret's, and for each
# distribution an image with nothing to build with and one with clang,
# from the Dockerfile of its package manager under build/distros, and
# runs build/distros/check.sh in each, which also holds the messages of
# build, run and test to the distribution's install command and, with
# clang, the runtime to its one way into the C library.
# A release whose package named clang is too old installs a newer one
# under its version's name, which CLANG and CC name, as snello doctor
# says there; Ubuntu 22.04's, clang 15, the oldest Snello reads, runs
# the tests of crypto/secret. Arch publishes no arm64 image, so it runs
# as amd64, under emulation on an arm64 machine. DISTROS names fewer,
# as DISTROS="debian-13 fedora". The images, snello-distro-*, are kept,
# so that the next run builds only what changed; docker image rm
# removes them. It needs Docker and Go on the host. Under CI, where a
# build that fails or hangs is read from the log alone, each image's
# build prints what it does.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
host=$(go env GOARCH)
# build_image builds an image: quietly on a developer's machine, and
# under CI printing each step, so that a build that fails or hangs is
# read from the job's log.
build_image() {
    if [ -n "${CI:-}" ]; then
        docker build --progress=plain "$@"
    else
        docker build -q "$@" >/dev/null
    fi
}
# build_tools builds into $work/$1 snello and the analysis's test of the
# runtime's calls for the processor $1, and with $2 yes the backend's
# tests too, each once.
build_tools() {
    if [ ! -d "$work/$1" ]; then
        mkdir -p "$work/$1/tests/stack" "$work/$1/tests/llvm"
        (
            cd "$root"
            export CGO_ENABLED=0 GOOS=linux GOARCH=$1
            go build -o "$work/$1/snello" ./cmd/snello
            go test -c -o "$work/$1/tests/stack/stack.test" ./compiler/stack
        )
    fi
    if [ "$2" = yes ] && [ ! -f "$work/$1/llvm.test" ]; then
        (cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$1 go test -c -o "$work/$1/llvm.test" ./compiler/llvm)
    fi
}
for distro in ${DISTROS:-debian-12 debian-13 ubuntu-22.04 ubuntu-24.04 ubuntu-26.04 fedora rhel-9 rhel-10 amazonlinux-2023 arch alpine}; do
    goarch=$host clang=clang secrets=no
    case $distro in
    debian-12) file=apt base=debian:12 clang=clang-19 ;;
    debian-13) file=apt base=debian:13 ;;
    ubuntu-22.04) file=apt base=ubuntu:22.04 clang=clang-15 secrets=yes ;;
    ubuntu-24.04 | ubuntu-26.04) file=apt base=ubuntu:${distro#ubuntu-} ;;
    fedora) file=dnf base=fedora:latest ;;
    rhel-9 | rhel-10) file=dnf base=registry.access.redhat.com/ubi${distro#rhel-}/ubi:latest ;;
    amazonlinux-2023) file=dnf base=amazonlinux:2023 ;;
    arch) file=arch base= goarch=amd64 ;;
    alpine) file=alpine base= ;;
    *)
        echo "build/distros.sh: no distribution $distro" >&2
        exit 2
        ;;
    esac
    package=
    case $file in
    apt) fix="sudo apt install $clang" package="CLANG=$clang" ;;
    dnf) fix="sudo dnf install clang" ;;
    arch) fix="sudo pacman -S clang" ;;
    alpine) fix="sudo apk add clang gcc linux-headers" ;;
    esac
    set --
    if [ "$clang" != clang ]; then
        fix="$fix, then set CLANG and CC to $clang"
        set -- -e "CLANG=$clang" -e "CC=$clang"
    fi
    build_tools "$goarch" $secrets
    context=$work/$distro
    rm -rf "$context" && mkdir -p "$context"
    cp "$work/$goarch/snello" "$root/build/distros/check.sh" "$context/"
    cp -R "$work/$goarch/tests" "$context/tests"
    if [ $secrets = yes ]; then
        cp "$work/$goarch/llvm.test" "$context/tests/llvm/"
    fi
    for target in bare clang; do
        image=snello-distro-$distro-$target
        echo "== $distro, $target"
        build_image --platform "linux/$goarch" --target "$target" ${base:+--build-arg "BASE=$base"} ${package:+--build-arg "$package"} -f "$root/build/distros/$file.Dockerfile" -t "$image" "$context"
        if [ $target = clang ]; then
            docker run --rm --platform "linux/$goarch" -e FIX="$fix" "$@" "$image" snello-check "$target"
        else
            docker run --rm --platform "linux/$goarch" -e FIX="$fix" "$image" snello-check "$target"
        fi
    done
done
