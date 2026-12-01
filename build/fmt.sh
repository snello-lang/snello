#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Formats the sources in place: the Snello files with snello fmt, the
# compiler make build wrote, but the parser's refused programs, which
# do not parse by design; the Go files with gofmt; the C runtime, its
# headers and the C the examples bind with clang-format under the
# repository's .clang-format; and the Python, the debuggers' script,
# with black, under its own defaults. Run before every commit; CI's
# gofmt check holds the Go files to it, and make check the Snello
# files. The files are found by name, not asked of git, since the
# repository is mounted into the image under another owner. unicode.c
# is written by mkunicode.go and keeps its generator's layout.
set -eu
find . -name '*.snello' -not -path './.git/*' -not -path './bin/*' -not -path './compiler/parser/testdata/errors/*' -exec bin/snello fmt {} +
gofmt -w $(find . -name '*.go' -not -path './bin/*' -not -path './.git/*')
clang-format -i $(find runtime examples \( -name '*.c' -o -name '*.h' \) -not -name unicode.c)
black --quiet $(find . -name '*.py' -not -path './bin/*' -not -path './.git/*')
