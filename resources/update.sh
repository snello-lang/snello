#!/bin/sh
# Copyright 2026 The Snello Programming Language. All rights reserved.
# Use of this source code is governed by a BSD-style
# license that can be found in the LICENSE file.

# Updates the time zone data under resources/ to the releases pinned
# below, and writes the library's copy of it again: IANA's database,
# its zones compiled by the release's own zic into tzdata/VERSION, and
# CLDR's windowsZones.xml into cldr/RELEASE; then runtime/mktzdata.go
# writes std/time/tzdata_windows.snello from them. A release earlier
# than the one pinned is removed, so each directory holds one. Edit the
# two versions to move to a new release, after reading its notes, run
# the script from anywhere, and commit what it changed; go test
# ./runtime checks the library's copy is what the data gives.
#
# The Unicode Character Database under ucd/ is updated as
# runtime/mkunicode.go says.
#
#	sh resources/update.sh
set -eu

# The releases: IANA's time zone database, https://www.iana.org/time-zones,
# and CLDR's, https://github.com/unicode-org/cldr/releases, which
# resources/README.md says how to hear of.
TZ_VERSION=2026f
CLDR_RELEASE=release-49

resources=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

curl -sSfL -o "$work/tzcode.tar.gz" "https://data.iana.org/time-zones/releases/tzcode$TZ_VERSION.tar.gz"
curl -sSfL -o "$work/tzdata.tar.gz" "https://data.iana.org/time-zones/releases/tzdata$TZ_VERSION.tar.gz"
curl -sSfL -o "$work/windowsZones.xml" "https://raw.githubusercontent.com/unicode-org/cldr/$CLDR_RELEASE/common/supplemental/windowsZones.xml"

cd "$work"
tar -xzf tzcode.tar.gz
tar -xzf tzdata.tar.gz
make -s zic tzdata.zi >/dev/null

rm -rf "$resources/tzdata" "$resources/cldr"
mkdir -p "$resources/tzdata/$TZ_VERSION" "$resources/cldr/$CLDR_RELEASE"
./zic -d "$resources/tzdata/$TZ_VERSION" tzdata.zi
printf '%s\n' "$TZ_VERSION" >"$resources/tzdata/$TZ_VERSION/+VERSION"
cp windowsZones.xml "$resources/cldr/$CLDR_RELEASE/windowsZones.xml"

cd "$resources/../runtime"
go run mktzdata.go
