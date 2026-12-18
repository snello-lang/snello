# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# A Debian or Ubuntu release as a developer has it, the one BASE names:
# bare, with nothing to build with, and with clang, the one package a
# build needs, which brings cc with it and links with link-time
# optimization as it comes; on a release whose package named clang is
# older than the oldest Snello reads, the package CLANG names, a newer
# clang under its version's name, which CLANG and CC then name.
ARG BASE=debian:13
FROM ${BASE} AS bare
COPY snello /usr/local/bin/snello
COPY check.sh /usr/local/bin/snello-check
COPY tests /usr/local/lib/snello-tests

FROM bare AS clang
ARG CLANG=clang
RUN apt-get update \
    && apt-get install -y --no-install-recommends ${CLANG} \
    && rm -rf /var/lib/apt/lists/*
