# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# The Snello commands, each run inside the image build/Dockerfile
# describes unless NATIVE=1 is given, so that a green run on a laptop
# and a green job in CI mean the same thing: make build, the compiler
# into bin/snello, the one Go command here since the compiler is
# written in Go; make install, the same built for this machine, natively
# and never in the image, into ~/.local/bin or SNELLO_INSTALL, run after
# every change to Snello; both then run the compiler once, which removes
# what the one it replaced left in the cache; make test, snello test
# over the library's and the examples' packages, which make test-std and
# make test-examples run apart; make check, snello check over the
# examples and snello fmt -l over the Snello files; make fmt, snello
# fmt over the Snello files, gofmt over the Go files and clang-format
# over the C, run before every commit; make doc, what snello doc prints,
# each form and flag once, and make doc-serve, the pages in a browser
# at http://localhost:6060/ until stopped; make release-prepare
# VERSION=X.Y.Z, the version into compiler/version/version.go, its
# changelog into changelogs/ and its line into CHANGELOG.md, for the
# pull request that prepares a release, and make release-dry-run, the six archives built into dist/
# and this machine's smoke-tested, as the release workflow does on a
# tag, publishing nothing: both run release/'s own scripts natively and
# never in the image; make shell, the container
# with the repository mounted; make distros, a developer's first five minutes
# and the runtime's calls into the C library on each supported Linux
# distribution, in images of its own, on the host's Docker; make outside,
# the Snello code of other repositories built and tested with this tree's
# compiler and with main's, natively, and what differs listed.
# The Go suite and the benchmarks are go test's, run by CI through
# build/run.sh.

IMAGE := snello-dev
# A binary's suffix: .exe on Windows, where make runs under Git's Bash.
EXE := $(if $(filter Windows_NT,$(OS)),.exe,)
GO_VERSION := $(shell awk '/^go /{print $$2}' go.mod)
RUN := sh build/run.sh

ifdef NATIVE
NEEDS :=
else
NEEDS := image
endif

.PHONY: image build install test test-std test-examples check doc doc-serve fmt release-prepare release-dry-run shell distros outside clean

image:
	docker build --build-arg GO_VERSION=$(GO_VERSION) -t $(IMAGE) build

build: $(NEEDS)
	$(RUN) go build -o bin/snello$(EXE) ./cmd/snello
	$(RUN) bin/snello$(EXE) version

install:
	go build -o "$${SNELLO_INSTALL:-$$HOME/.local/bin}/snello$(EXE)" ./cmd/snello
	"$${SNELLO_INSTALL:-$$HOME/.local/bin}/snello$(EXE)" version

test: test-std test-examples

test-std: build
	$(RUN) sh build/test-std.sh

test-examples: build
	$(RUN) sh build/test-examples.sh

check: build
	$(RUN) sh build/check.sh

doc: build
	$(RUN) sh build/doc.sh

# In the image the server listens on every address of the container,
# which Docker publishes on the host's loopback address alone, so that
# the browser on this machine reaches it and no other machine does;
# natively it listens on the loopback address.
doc-serve: build
ifdef NATIVE
	bin/snello$(EXE) doc -http
else
	docker run --rm -it --user "$$(id -u):$$(id -g)" -p 127.0.0.1:6060:6060 -v "$(CURDIR)":/src -w /src -e HOME=/tmp $(IMAGE) bin/snello doc -http=:6060
endif

fmt: build
	$(RUN) sh build/fmt.sh

release-prepare:
	sh release/prepare.sh "$(VERSION)"

release-dry-run:
	sh release/dry-run.sh

shell: image
	docker run --rm -it --user "$$(id -u):$$(id -g)" -v "$(CURDIR)":/src -w /src -e HOME=/tmp -e CC=clang -e CLANG=clang $(IMAGE) bash

distros:
	sh build/distros.sh

outside:
	sh build/outside.sh

clean:
	rm -rf bin
