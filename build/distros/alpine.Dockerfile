# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Alpine's latest release as a developer has it: bare, with nothing to
# build with, and with what a build needs there, clang, gcc, whose
# libgcc_s clang links against on Alpine and which brings musl's
# headers, and the kernel's headers, which musl's do not bring.
FROM alpine:latest AS bare
COPY snello /usr/local/bin/snello
COPY check.sh /usr/local/bin/snello-check
COPY tests /usr/local/lib/snello-tests

FROM bare AS clang
RUN apk add --no-cache clang gcc linux-headers
