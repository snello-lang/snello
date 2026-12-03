#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# snello check over every example program that has its expected
# output beside it, which is the examples suite's own rule for a
# program that is finished; one without is pending on a library it
# waits for. Then the examples of several packages, and the
# programs the backend's tests share. Last, every .snello file of the
# repository is held to snello fmt's layout, but the parser's refused
# programs, which do not parse by design: a file that would change is
# listed, and make fmt lays it out. The compiler is bin/snello, which
# make build wrote.
set -eu
for file in examples/*/*.snello; do
    if [ -e "${file%.snello}.out" ]; then
        bin/snello check "$file"
    fi
done

for dir in examples/packaged examples/bound examples/geometry examples/geometry/polygon; do
    bin/snello check "$dir"
done

for file in compiler/internal/backendtest/testdata/*.snello; do
    bin/snello check "$file"
done

if ! find . -name '*.snello' -not -path './.git/*' -not -path './bin/*' -not -path './compiler/parser/testdata/errors/*' -exec bin/snello fmt -l {} +; then
    echo "these files are not in snello fmt's layout: make fmt lays them out" >&2
    exit 1
fi
