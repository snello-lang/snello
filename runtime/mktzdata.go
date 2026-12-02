// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore

// Mktzdata writes ../std/time/tzdata_windows.snello, the copy of the
// IANA time zone database package time reads on Windows, which keeps
// none of its own, and the table that names the zone of each of the
// registry's zones Windows keeps its clock in.
//
// It reads the copies under ../resources, which resources/update.sh
// writes from the releases it pins: the database's zones, compiled by
// the release's zic into resources/tzdata/VERSION, whose version its
// +VERSION gives, and CLDR's windowsZones.xml in
// resources/cldr/RELEASE. Each zone's file is written as its 64-bit
// body and footer, the part a reader of version 2 or later reads,
// behind a version 1 header that counts nothing, and once however many
// names link to it, in base64. The table is each of the registry's
// zones' mapping for the territory 001.
//
//	go run mktzdata.go
//	go run mktzdata.go -zoneinfo /usr/share/zoneinfo -cldr windowsZones.xml -cldr-release release-49 -o /tmp/tzdata_windows.snello
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The TZif header: its length, where its version byte is, where its
// six counts begin, the bytes of one and of all six; the bytes of a 32-bit and a 64-bit
// transition time, of a local time type and of a leap second's
// correction; CLDR's territory of the world; and how many names and
// file indexes the written file holds a line.
const (
	headerLen         = 44
	versionAt         = 4
	countsAt          = 20
	countLen          = 4
	countsLen         = 24
	time32            = 4
	time64            = 8
	typeLen           = 6
	leapCorrectionLen = 4
	worldwide         = "001"
	namesWidth        = 4
	indexesWidth      = 16
)

// The files of a zoneinfo directory that are no zone, and the trees of
// it that hold the same zones again, in POSIX and in leap-second time.
var (
	notZones = map[string]bool{"+VERSION": true, "localtime": true, "posixrules": true, "Factory": true, "SECURITY": true, "leapseconds": true, "tzdata.zi": true}
	skipped  = map[string]bool{"posix": true, "right": true}
	version  = regexp.MustCompile(`(?m)^# version (\S+)$`)
)

func main() {
	zoneinfo := flag.String("zoneinfo", "", "the directory of TZif files to read; the one under ../resources/tzdata when not given")
	cldr := flag.String("cldr", "", "CLDR's windowsZones.xml; the one under ../resources/cldr when not given")
	release := flag.String("cldr-release", "", "the CLDR release windowsZones.xml is from; the name of its directory under ../resources/cldr when not given")
	out := flag.String("o", "../std/time/tzdata_windows.snello", "the file to write")
	flag.Parse()
	if *zoneinfo == "" {
		*zoneinfo = only(filepath.Join("..", "resources", "tzdata"))
	}

	if *cldr == "" {
		dir := only(filepath.Join("..", "resources", "cldr"))
		*cldr = filepath.Join(dir, "windowsZones.xml")
		*release = filepath.Base(dir)
	}

	names, files, fileOf, tzVersion := readDatabase(*zoneinfo)
	windows := readWindowsZones(*cldr)
	var buffer bytes.Buffer
	write(&buffer, names, files, fileOf, tzVersion, windows, *release)
	if err := os.WriteFile(*out, buffer.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

// only returns the one directory under dir, the release resources/
// holds of a kind.
func only(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Fatal(err)
	}

	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}

	if len(dirs) != 1 {
		log.Fatalf("mktzdata: %s holds %d releases, where resources/update.sh leaves one", dir, len(dirs))
	}

	return filepath.Join(dir, dirs[0])
}

// readDatabase returns the names of the zones under dir, sorted without
// regard to case as package time searches them, each distinct zone's
// file trimmed to its 64-bit part, the file of each name, and the
// database's version.
func readDatabase(dir string) ([]string, []string, []int, string) {
	dir, err := filepath.EvalSymlinks(dir) // macOS links /usr/share/zoneinfo to where the database is
	if err != nil {
		log.Fatal(err)
	}

	byContent := map[[32]byte]int{}
	var names []string
	var files []string
	ofName := map[string]int{}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipped[rel] {
				return filepath.SkipDir
			}

			return nil
		}

		if notZones[rel] || strings.HasSuffix(rel, ".tab") || strings.HasSuffix(rel, ".list") {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		if !bytes.HasPrefix(data, []byte("TZif")) {
			return nil
		}

		trimmed := trim(rel, data)
		sum := sha256.Sum256(trimmed)
		at, seen := byContent[sum]
		if !seen {
			at = len(files)
			byContent[sum] = at
			files = append(files, base64.StdEncoding.EncodeToString(trimmed))
		}

		names = append(names, rel)
		ofName[rel] = at
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	fileOf := make([]int, len(names))
	for i, name := range names {
		fileOf[i] = ofName[name]
	}

	return names, files, fileOf, databaseVersion(dir)
}

// trim returns a zone file's 64-bit body and footer behind a version 1
// header that counts nothing, which a reader of version 2 and later
// reads as the whole file; a file of version 1 alone is refused, since
// every zone of the database has the 64-bit part.
func trim(name string, data []byte) []byte {
	if len(data) < headerLen || data[versionAt] < '2' {
		log.Fatalf("mktzdata: %s: not a TZif file of version 2 or later", name)
	}

	counts := func(at int) []int {
		counted := make([]int, countsLen/countLen)
		for k := range counted {
			counted[k] = int(binary.BigEndian.Uint32(data[at+countsAt+countLen*k:]))
		}

		return counted
	}

	counted := counts(0) // isut, isstd, leaps, times, types, chars
	isut, isstd, leaps, times, types, chars := counted[0], counted[1], counted[2], counted[3], counted[4], counted[5]
	second := headerLen + times*time32 + times + types*typeLen + chars + leaps*(time32+leapCorrectionLen) + isstd + isut
	var out bytes.Buffer
	out.Write(data[:countsAt])
	out.Write(make([]byte, countsLen))
	out.Write(data[second:])
	return out.Bytes()
}

// databaseVersion returns the version a zoneinfo directory names, from
// its +VERSION or the first lines of its tzdata.zi.
func databaseVersion(dir string) string {
	if v, err := os.ReadFile(filepath.Join(dir, "+VERSION")); err == nil {
		return strings.TrimSpace(string(v))
	}

	if zi, err := os.ReadFile(filepath.Join(dir, "tzdata.zi")); err == nil {
		if m := version.FindSubmatch(zi); m != nil {
			return string(m[1])
		}
	}

	log.Fatalf("mktzdata: %s names no version in +VERSION or tzdata.zi", dir)
	return ""
}

// A windowsZone is CLDR's mapping of a registry's zone, for a
// territory, to the zones of the IANA database it covers, the first
// the territory's own.
type windowsZone struct {
	Other     string `xml:"other,attr"`
	Territory string `xml:"territory,attr"`
	Type      string `xml:"type,attr"`
}

// readWindowsZones returns CLDR's zone for each of the registry's, for
// the territory 001, by the registry's name, sorted.
func readWindowsZones(path string) [][2]string {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}

	var doc struct {
		Zones []windowsZone `xml:"windowsZones>mapTimezones>mapZone"`
	}

	if err := xml.Unmarshal(data, &doc); err != nil {
		log.Fatal(err)
	}

	var pairs [][2]string
	for _, z := range doc.Zones {
		if z.Territory == worldwide {
			pairs = append(pairs, [2]string{z.Other, strings.Fields(z.Type)[0]})
		}
	}

	sort.Slice(pairs, func(i, j int) bool { return pairs[i][0] < pairs[j][0] })
	return pairs
}

// write writes the Snello file.
func write(out *bytes.Buffer, names, files []string, fileOf []int, tzVersion string, windows [][2]string, release string) {
	fmt.Fprintf(out, `// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Code generated by mktzdata.go from the IANA time zone database %s
// and CLDR's windowsZones.xml %s; DO NOT EDIT.

package time

// tzdataVersion is the version of the IANA time zone database the zones
// below are, which is in the public domain.
const tzdataVersion = %q

// tzdataNames are the names of the database's zones, sorted without
// regard to case, and tzdataFileOf the index of each one's file in
// tzdataFiles, where each distinct zone's TZif file is, in base64.
var tzdataNames = []string{
`, tzVersion, release, tzVersion)
	for i := 0; i < len(names); i += namesWidth {
		out.WriteString("\t")
		for k := i; k < min(i+namesWidth, len(names)); k++ {
			fmt.Fprintf(out, "%q,", names[k])
			if k+1 < min(i+namesWidth, len(names)) {
				out.WriteString(" ")
			}
		}

		out.WriteString("\n")
	}

	out.WriteString("}\n\nvar tzdataFileOf = []int{\n")
	for i := 0; i < len(fileOf); i += indexesWidth {
		out.WriteString("\t")
		for k := i; k < min(i+indexesWidth, len(fileOf)); k++ {
			fmt.Fprintf(out, "%d,", fileOf[k])
			if k+1 < min(i+indexesWidth, len(fileOf)) {
				out.WriteString(" ")
			}
		}

		out.WriteString("\n")
	}

	out.WriteString("}\n\nvar tzdataFiles = []string{\n")
	for _, f := range files {
		fmt.Fprintf(out, "\t%q,\n", f)
	}

	out.WriteString("}\n\n// windowsNames are the names of the registry's zones, sorted, and\n// windowsZones the IANA zone CLDR names for each, for the territory\n// 001.\nvar windowsNames = []string{\n")
	for _, p := range windows {
		fmt.Fprintf(out, "\t%q,\n", p[0])
	}

	out.WriteString("}\n\nvar windowsZones = []string{\n")
	for _, p := range windows {
		fmt.Fprintf(out, "\t%q,\n", p[1])
	}

	out.WriteString("}\n")
}
