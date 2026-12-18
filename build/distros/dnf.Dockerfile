# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# A release of Fedora, Red Hat Enterprise Linux or Amazon Linux as a
# developer has it, the one BASE names, Red Hat's by its Universal Base
# Image: bare, with nothing to build with, and with clang, the one
# package a build needs, which brings gcc as cc and links with
# link-time optimization as it comes.
ARG BASE=fedora:latest
FROM ${BASE} AS bare
COPY snello /usr/local/bin/snello
COPY check.sh /usr/local/bin/snello-check
COPY tests /usr/local/lib/snello-tests

FROM bare AS clang
RUN dnf install -y clang && dnf clean all
