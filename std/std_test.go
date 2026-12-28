// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package std_test

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/snello-lang/snello/compiler/importer"
	"github.com/snello-lang/snello/compiler/llvm"
	"github.com/snello-lang/snello/compiler/lower"
	"github.com/snello-lang/snello/compiler/native"
	"github.com/snello-lang/snello/compiler/parser"
	"github.com/snello-lang/snello/compiler/platform"
	"github.com/snello-lang/snello/compiler/stack"
	"github.com/snello-lang/snello/compiler/testrun"
	"github.com/snello-lang/snello/compiler/types"
	"github.com/snello-lang/snello/internal/testproc"
	"github.com/snello-lang/snello/std"
)

// A cryptoCase is a line of cryptoProbe's input and its answer.
type cryptoCase struct{ line, want string }

// A processor is one a program is run on, emulated: its name to qemu, and
// the kinds of cryptoProbe's lines it has the instructions for.
type processor struct {
	name  string
	kinds []string
}

// answerer is a Snello program that reads a question a line, the
// letter of a function of the library and its input's bytes in
// hexadecimal, and answers each with one line: what the function
// returned, or why it returned an error. The fuzz tests below ask it
// what the library makes of an input and hold the answer to Go's own
// for the same input, so that the library is exercised as a program
// reaches it, through the compiler, with the runtime's checks compiled
// in.
const answerer = `package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
)

// A Chunks hands out its bytes in pieces of the sizes it is given, in
// turn, a size of zero counting as one, and one a call when it is
// given none.
struct Chunks impl io.Reader {
	data  []byte
	at    int
	sizes []byte
	turn  int
}

func (c mut Chunks) Read(buf mut []byte) Result<int, io.Error> {
	size := 1
	if len(c.sizes) > 0 {
		size = max(int(c.sizes[c.turn%len(c.sizes)]), 1)
		c.turn++
	}

	n := min(size, len(buf), len(c.data)-c.at)
	for i := 0; i < n; i++ {
		buf[i] = c.data[c.at+i]
	}

	c.at += n
	return Ok(n)
}

// scanned scans the input of a question with a line Scanner, or a word
// Scanner when words says so: two bytes of the limit, zero for the
// default, a byte of the count of read sizes, the sizes, then the data.
// It answers with every line or word in hexadecimal between brackets,
// then end, or the error that ended the scan.
func scanned(raw ref []byte, words bool) string {
	limit := int(raw[0])<<8 | int(raw[1])
	k := int(raw[2])
	var src = Chunks{data: raw[3+k:].Clone(), at: 0, sizes: raw[3:3+k].Clone(), turn: 0}
	sc := if words { bufio.Words(mut src) } else { bufio.NewScanner(mut src) }
	if limit > 0 {
		sc.Buffer(limit)
	}

	var out strings.Builder
	for sc.Scan() {
		out.WriteString(fmt.Sprintf("[%x]", sc.Bytes()))
	}

	match sc.Err() {
		Some(e) => out.WriteString(" " + e.Error()),
		None => out.WriteString(" end"),
	}

	return out.String()
}

// buffered runs the operations of a question on a bytes.Buffer, each a
// byte of the operation and a byte of its argument, a write taking the
// bytes after them, and answers with what each returned and the length
// after it, then the bytes left.
func buffered(raw ref []byte) string {
	var b bytes.Buffer
	var out strings.Builder
	i := 0
	for i+1 < len(raw) {
		op := int(raw[i]) % 14
		arg := raw[i+1]
		i += 2
		if op <= 1 {
			k := min(int(arg)%8, len(raw)-i)
			if op == 0 {
				s := string(raw[i:i+k])
				b.WriteString(ref s)
			} else {
				_ = b.Write(raw[i:i+k])
			}

			i += k
		} else if op == 2 {
			b.WriteByte(arg)
		} else if op == 3 {
			v := int(arg) << 8
			if i < len(raw) {
				v = v | int(raw[i])
				i++
			}

			b.WriteRune(rune(v*18 - 300))
		} else if op == 4 {
			p := make([]byte, int(arg)%9)
			n := b.Read(mut p) ?? 0
			out.WriteString(fmt.Sprintf("r%x", p[0:n]))
		} else if op == 5 {
			out.WriteString(fmt.Sprintf("n%x", b.Next(int(arg)%9)))
		} else if op == 6 {
			match b.ReadByte() {
				Some(c) => out.WriteString(fmt.Sprintf("b%d", c)),
				None => out.WriteString("b-"),
			}
		} else if op == 7 {
			match b.ReadRune() {
				Some((r, n)) => out.WriteString(fmt.Sprintf("u%d/%d", r, n)),
				None => out.WriteString("u-"),
			}
		} else if op == 8 {
			out.WriteString(fmt.Sprintf("B%t", b.UnreadByte()))
		} else if op == 9 {
			out.WriteString(fmt.Sprintf("U%t", b.UnreadRune()))
		} else if op == 10 {
			match b.ReadBytes(arg) {
				Some(l) => out.WriteString(fmt.Sprintf("l%x", l)),
				None => out.WriteString("l-"),
			}
		} else if op == 11 {
			match b.ReadString(arg) {
				Some(l) => out.WriteString(fmt.Sprintf("s%x", l)),
				None => out.WriteString("s-"),
			}
		} else if op == 12 {
			b.Truncate(int(arg) - 3)
		} else if arg%4 == 0 {
			b.Reset()
		} else {
			b.Grow(int(arg))
		}

		out.WriteString(fmt.Sprintf(":%d ", b.Len()))
	}

	out.WriteString(fmt.Sprintf("=%x/%x", b.Bytes(), b.String()))
	return out.String()
}

// reads runs the operations of a question on a bufio.Reader over a
// Chunks: a byte of the count of read sizes, the sizes, two bytes of
// the length of the operations, the operations, each a byte of the
// operation and a byte of its argument, then the data. It answers with
// what each operation returned.
func reads(raw ref []byte) Result<string, io.Error> {
	k := int(raw[0])
	at := 3 + k
	end := at + (int(raw[1+k])<<8 | int(raw[2+k]))
	var src = Chunks{data: raw[end:].Clone(), at: 0, sizes: raw[1:1+k].Clone(), turn: 0}
	r := bufio.NewReader(mut src)
	var out strings.Builder
	for at+1 < end {
		op := int(raw[at]) % 9
		arg := int(raw[at+1])
		at += 2
		if op == 0 || op == 8 {
			n := arg%7 + 1
			if op == 0 {
				n = if arg < 200 { arg % 41 } else { 4096 + (arg-200)*40 }
			}

			p := make([]byte, n)
			got := r.Read(mut p)?
			out.WriteString(fmt.Sprintf("r%x ", p[0:got]))
		} else if op == 1 {
			match r.ReadByte()? {
				Some(c) => out.WriteString(fmt.Sprintf("b%d ", c)),
				None => out.WriteString("b- "),
			}
		} else if op == 2 {
			match r.ReadRune()? {
				Some((c, n)) => out.WriteString(fmt.Sprintf("u%d/%d ", c, n)),
				None => out.WriteString("u- "),
			}
		} else if op == 3 {
			out.WriteString(fmt.Sprintf("B%t ", r.UnreadByte()))
		} else if op == 4 {
			out.WriteString(fmt.Sprintf("U%t ", r.UnreadRune()))
		} else if op == 5 {
			match r.ReadBytes(byte(arg))? {
				Some(l) => out.WriteString(fmt.Sprintf("l%x ", l)),
				None => out.WriteString("l- "),
			}
		} else if op == 6 {
			match r.ReadString(byte(arg))? {
				Some(l) => out.WriteString(fmt.Sprintf("s%x ", l)),
				None => out.WriteString("s- "),
			}
		} else {
			n := if arg < 200 { arg % 50 } else if arg < 240 { 4096 - (arg-200)*5 } else { 239 - arg }
			match r.Peek(n) {
				Ok(p) => out.WriteString(fmt.Sprintf("p%x ", p)),
				Err(_) => out.WriteString("p! "),
			}
		}
	}

	return Ok(out.String())
}

// queued runs a Buffer as a queue behind a backlog of 8 MiB that fills
// its slice, a record read and one written a hundred thousand times,
// and answers with what it holds at the end.
func queued() int {
	b := bytes.NewBuffer(make([]byte, 1<<23))
	for i := 0; i < 100000; i++ {
		_ = b.Next(16)
		b.WriteString("0123456789abcdef")
	}

	return b.Len()
}

// pathed answers with what each function of package path makes of a
// path, in hexadecimal: Clean, Dir, Base, Ext, the two parts of Split,
// IsAbs, and the Join of its two halves.
func pathed(p ref string) string {
	dir, file := path.Split(p)
	half := p.Len() / 2
	return fmt.Sprintf("%x %x %x %x %x %x %t %x", path.Clean(p), path.Dir(p), path.Base(p), path.Ext(p), dir, file, path.IsAbs(p), path.Join(p[0:half], p[half:]))
}

func nibble(c u8) u8 {
	if c <= '9' {
		return c - '0'
	}

	return c - 'a' + 10
}

func reason(e ref strconv.Error) string {
	if e.Kind() == strconv.Range {
		return "range"
	}

	return "syntax"
}

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	sc.Buffer(1 << 20)
	for sc.Scan() {
		line := sc.Bytes()
		raw := []byte{}
		for i := 1; i+1 < len(line); i += 2 {
			raw.Push(nibble(line[i])<<4 | nibble(line[i+1]))
		}

		s := string(raw)
		if line[0] == 'f' {
			wide := match strconv.ParseFloat(ref s) {
				Ok(v) => fmt.Sprint(v),
				Err(e) => reason(ref e),
			}
			narrow := match strconv.ParseFloat32(ref s) {
				Ok(v) => fmt.Sprint(v),
				Err(e) => reason(ref e),
			}
			fmt.Println(wide, narrow)
		} else if line[0] == 'i' {
			ten := match strconv.Atoi(ref s) {
				Ok(v) => fmt.Sprint(v),
				Err(e) => reason(ref e),
			}
			any := match strconv.ParseInt(ref s, 0) {
				Ok(v) => fmt.Sprint(v),
				Err(e) => reason(ref e),
			}
			fmt.Println(ten, any)
		} else if line[0] == 'l' || line[0] == 'w' {
			fmt.Println(scanned(ref raw, line[0] == 'w'))
		} else if line[0] == 'b' {
			fmt.Println(buffered(ref raw))
		} else if line[0] == 'r' {
			match reads(ref raw) {
				Ok(answer) => fmt.Println(answer),
				Err(e) => fmt.Println("error:", e),
			}
		} else if line[0] == 'p' {
			fmt.Println(pathed(ref s))
		} else if line[0] == 'k' { // the queue's: q is Unquote's, which is every letter no branch names
			fmt.Println(queued())
		} else {
			match strconv.Unquote(ref s) {
				Ok(text) => fmt.Printf("ok %x\n", text),
				Err(e) => fmt.Println(reason(ref e)),
			}
		}
	}
}
`

// askLimit is how long the answerer has to answer one question: a
// question no input of the fuzz tests takes a second over, so that a
// function of the library that never returns is a failure with the
// input that made it hang, not a fuzzer that stops.
const askLimit = 20 * time.Second

// normProbe answers each line of its input, a mode and code points in
// hexadecimal, through unicode/norm: norm, the string in the four forms;
// self, each code point given that is not in one of the forms, with the
// form's number; agree, the forms in which IsNormalString disagrees with
// normalizing and comparing, for the whole string; agreeEach, the same
// for each code point alone; marks, the length of NFC of a letter and
// the given count of two marks of different classes, alternating.
const normProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/norm"
)

// show writes the runes of s as code points in hexadecimal, a space
// between two.
func show(s ref string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 {
			b.WriteString(" ")
		}

		b.WriteString(fmt.Sprintf("%04X", r))
	}

	return b.String()
}

func main() {
	forms := []norm.Form{norm.NFC, norm.NFD, norm.NFKC, norm.NFKD}
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	sc.Buffer(1 << 20)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		if len(words) == 0 {
			continue
		}

		rs := []rune{}
		for i := 1; i < len(words); i++ {
			rs.Push(rune(strconv.ParseUint(words[i], 16) ?? 0))
		}

		s := string(rs)
		mode := words[0]
		match {
			mode == "norm" => {
				var b strings.Builder
				for f, form := range ref forms {
					if f > 0 {
						b.WriteString(";")
					}

					b.WriteString(show(ref norm.String(*form, ref s)))
				}

				fmt.Println(b.String())
			},
			mode == "self" => {
				for _, r := range rs {
					one := string([]rune{r})
					for f, form := range ref forms {
						if !norm.IsNormalString(*form, ref one) {
							fmt.Printf("%04X %d\n", r, f)
						}
					}
				}
			},
			mode == "agree" => {
				var b strings.Builder
				for f, form := range ref forms {
					if norm.IsNormalString(*form, ref s) != (norm.String(*form, ref s) == s) {
						b.WriteString(fmt.Sprintf("%d ", f))
					}
				}

				fmt.Println(b.String())
			},
			mode == "agreeEach" => {
				for _, r := range rs {
					one := string([]rune{r})
					for f, form := range ref forms {
						if norm.IsNormalString(*form, ref one) != (norm.String(*form, ref one) == one) {
							fmt.Printf("%04X %d\n", r, f)
						}
					}
				}
			},
			mode == "marks" => {
				marks := []rune{'a'}
				for i := 0; i < int(rs[0]); i++ {
					marks.Push(if i%2 == 0 { rune(0x0316) } else { rune(0x0301) })
				}

				fmt.Println(norm.String(norm.NFC, ref string(marks)).Len())
			},
			_ => {},
		}
	}
}
`

// foldProbe answers each line of its input, fold, a count k and code
// points in hexadecimal, with 1 when strings.EqualIgnoreCase holds the
// first k runes equal to the rest, and 0 when it does not.
const foldProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		if len(words) < 2 {
			continue
		}

		k := int(strconv.ParseUint(words[1], 16) ?? 0)
		a := []rune{}
		b := []rune{}
		for i := 2; i < len(words); i++ {
			r := rune(strconv.ParseUint(words[i], 16) ?? 0)
			if i-2 < k {
				a.Push(r)
			} else {
				b.Push(r)
			}
		}

		fmt.Println(if strings.EqualIgnoreCase(ref string(a), ref string(b)) { 1 } else { 0 })
	}
}
`

// titleProbe answers each line of its input, title and code points in
// hexadecimal, with strings.ToTitle of the string they make, as code
// points.
const titleProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		rs := []rune{}
		for i := 1; i < len(words); i++ {
			rs.Push(rune(strconv.ParseUint(words[i], 16) ?? 0))
		}

		var b strings.Builder
		for i, r := range strings.ToTitle(ref string(rs)) {
			if i > 0 {
				b.WriteString(" ")
			}

			b.WriteString(fmt.Sprintf("%04X", r))
		}

		fmt.Println(b.String())
	}
}
`

// segmentProbe answers each line of its input, grapheme, word or
// sentence and code points in hexadecimal, with the byte offsets of the
// boundaries of that kind in the string they make, 0 first; and spaces
// or closes with how many sentences "x." and 200,000 spaces, or closing
// marks, make.
const segmentProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode/segment"
)

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	sc.Buffer(1 << 20)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		if len(words) == 0 {
			continue
		}

		mode := words[0]
		if mode == "spaces" || mode == "closes" {
			fill := if mode == "spaces" { " " } else { ")" }
			text := "x." + (strings.Repeat(fill, 200000) ?? "")
			fmt.Println(segment.Count(segment.Sentence, ref text))
			continue
		}

		kind := match {
			mode == "grapheme" => segment.Grapheme,
			mode == "word" => segment.Word,
			_ => segment.Sentence,
		}

		rs := []rune{}
		for i := 1; i < len(words); i++ {
			rs.Push(rune(strconv.ParseUint(words[i], 16) ?? 0))
		}

		s := string(rs)
		var b strings.Builder
		b.WriteString("0")
		at := 0
		for {
			end := segment.Next(kind, ref s, at) ?? break
			b.WriteString(" ")
			b.WriteString(strconv.Itoa(end))
			at = end
		}

		fmt.Println(b.String())
	}
}
`

// formatProbe answers each line of its input, a float's bits in
// hexadecimal, a precision and a form, s the shortest text of an f64, h
// that of an f32 and f the fixed form, with FormatFloat's text, then
// AppendFloat's after a p, as they write the number.
const formatProbe = `package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		u := strconv.ParseUint(words[0], 16) ?? 0
		prec := strconv.Atoi(words[1]) ?? 0
		b := []byte("p")
		var out strings.Builder
		match {
			words[2] == "h" => {
				f := math.Float32frombits(u32(u))
				strconv.AppendFloat32(mut b, f, -1)
				out.WriteString(strconv.FormatFloat32(f, -1))
			},
			words[2] == "s" => {
				f := math.Float64frombits(u64(u))
				strconv.AppendFloat(mut b, f, -1)
				out.WriteString(strconv.FormatFloat(f, -1))
			},
			_ => {
				f := math.Float64frombits(u64(u))
				strconv.AppendFloat(mut b, f, prec)
				out.WriteString(strconv.FormatFloat(f, prec))
			},
		}

		out.WriteString(" ")
		out.WriteString(string(b))
		fmt.Println(out.String())
	}
}
`

// intProbe answers each line of its input, an integer in hexadecimal and
// a base, with the number in that base as FormatUint writes it, as
// FormatInt writes its negation, and as AppendInt and AppendUint write
// both after a prefix, for TestFormatInt.
const intProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	for sc.Scan() {
		line := string(sc.Bytes())
		words := line.Fields()
		u := strconv.ParseUint(words[0], 16) ?? 0
		base := strconv.Atoi(words[1]) ?? 10
		b := []byte("p")
		strconv.AppendUint(mut b, u, base)
		strconv.AppendInt(mut b, 0-int(u), base)
		var out strings.Builder
		out.WriteString(strconv.FormatUint(u, base) ?? "")
		out.WriteString(" ")
		out.WriteString(strconv.FormatInt(0-int(u), base) ?? "")
		out.WriteString(" ")
		out.WriteString(string(b))
		fmt.Println(out.String())
	}
}
`

// floatProbe answers each line of its input with what ParseFloat and
// ParseFloat32 make of it: 0 and the bits in hexadecimal, or 1 for a
// text that is no number and 2 for one past the largest float, and no
// bits.
const floatProbe = `package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"strconv"
)

func code(e ref strconv.Error) int {
	return if e.Kind() == strconv.Range { 2 } else { 1 }
}

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	sc.Buffer(1 << 20)
	for sc.Scan() {
		s := string(sc.Bytes())
		wide, wideBits := match strconv.ParseFloat(ref s) {
			Ok(v) => (0, math.Float64bits(v)),
			Err(e) => (code(ref e), u64(0)),
		}
		narrow, narrowBits := match strconv.ParseFloat32(ref s) {
			Ok(v) => (0, math.Float32bits(v)),
			Err(e) => (code(ref e), u32(0)),
		}
		fmt.Printf("%d %016x %d %08x\n", wide, wideBits, narrow, narrowBits)
	}
}
`

// cryptoProbe is AES, AES-GCM, SHA-256, SHA-512 and SHA3-256 written with
// package simd's instructions, and the checksums of hash/crc32. It
// answers each line of its input, whose first word is one of the kinds
// below and whose others are in hexadecimal, with what Go's function of
// the kind gives; or says that the processor has no instructions for it.
// aes takes a key and a block, and gives the block encrypted and
// decrypted; gcm a key, a nonce and a text, and gives the text sealed;
// the hashes take a message; and crc32 one too, and gives its checksum by
// each polynomial, which it has on any processor.
const cryptoProbe = `package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"math/bits"
	"os"
	"simd"
	"strings"
)

// blockSize is how many bytes a block of AES is, wordSize how many a word
// of the key schedule is, and the others the bytes each hash takes in at
// once.
const blockSize = 16
const wordSize = 4
const block256 = 64
const block512 = 128
const blockSHA3 = 136

// none answers a line whose instructions the processor lacks.
const none = "` + noInstructions + `"

// hash256Start, hash256Constants, hash512Start and hash512Constants are
// the state each hash begins with and the constants of its rounds, FIPS
// 180-4 sections 4.2 and 5.3.
var hash256Start = [8]u32{0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19}
var hash256Constants = [64]u32{
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}
var hash512Start = [8]u64{
	0x6a09e667f3bcc908, 0xbb67ae8584caa73b, 0x3c6ef372fe94f82b, 0xa54ff53a5f1d36f1,
	0x510e527fade682d1, 0x9b05688c2b3e6c1f, 0x1f83d9abfb41bd6b, 0x5be0cd19137e2179,
}
var hash512Constants = [80]u64{
	0x428a2f98d728ae22, 0x7137449123ef65cd, 0xb5c0fbcfec4d3b2f, 0xe9b5dba58189dbbc,
	0x3956c25bf348b538, 0x59f111f1b605d019, 0x923f82a4af194f9b, 0xab1c5ed5da6d8118,
	0xd807aa98a3030242, 0x12835b0145706fbe, 0x243185be4ee4b28c, 0x550c7dc3d5ffb4e2,
	0x72be5d74f27b896f, 0x80deb1fe3b1696b1, 0x9bdc06a725c71235, 0xc19bf174cf692694,
	0xe49b69c19ef14ad2, 0xefbe4786384f25e3, 0x0fc19dc68b8cd5b5, 0x240ca1cc77ac9c65,
	0x2de92c6f592b0275, 0x4a7484aa6ea6e483, 0x5cb0a9dcbd41fbd4, 0x76f988da831153b5,
	0x983e5152ee66dfab, 0xa831c66d2db43210, 0xb00327c898fb213f, 0xbf597fc7beef0ee4,
	0xc6e00bf33da88fc2, 0xd5a79147930aa725, 0x06ca6351e003826f, 0x142929670a0e6e70,
	0x27b70a8546d22ffc, 0x2e1b21385c26c926, 0x4d2c6dfc5ac42aed, 0x53380d139d95b3df,
	0x650a73548baf63de, 0x766a0abb3c77b2a8, 0x81c2c92e47edaee6, 0x92722c851482353b,
	0xa2bfe8a14cf10364, 0xa81a664bbc423001, 0xc24b8b70d0f89791, 0xc76c51a30654be30,
	0xd192e819d6ef5218, 0xd69906245565a910, 0xf40e35855771202a, 0x106aa07032bbd1b8,
	0x19a4c116b8d2d0c8, 0x1e376c085141ab53, 0x2748774cdf8eeb99, 0x34b0bcb5e19b48a8,
	0x391c0cb3c5c95a63, 0x4ed8aa4ae3418acb, 0x5b9cca4f7763e373, 0x682e6ff3d6b2b8a3,
	0x748f82ee5defb2fc, 0x78a5636f43172f60, 0x84c87814a1f0ab72, 0x8cc702081a6439ec,
	0x90befffa23631e28, 0xa4506cebde82bde9, 0xbef9a3f7b2c67915, 0xc67178f2e372532b,
	0xca273eceea26619c, 0xd186b8c721c0c207, 0xeada7dd6cde0eb1e, 0xf57d4f7fee6ed178,
	0x06f067aa72176fba, 0x0a637dc5a2c898a6, 0x113f9804bef90dae, 0x1b710b35131c471b,
	0x28db77f523047d84, 0x32caab7b40c72493, 0x3c9ebe0a15c9bebc, 0x431d67c49c100d4c,
	0x4cc5d4becb3e42b6, 0x597f299cfc657e2a, 0x5fcb6fab3ad6faec, 0x6c44198c4a475817,
}

// keccakRotations are how far SHA-3's permutation turns each lane,
// keccakPlaces where it puts it, and keccakRounds the constants of its
// rounds, FIPS 202 section 3.2.
var keccakRotations = [24]int{1, 3, 6, 10, 15, 21, 28, 36, 45, 55, 2, 14, 27, 41, 56, 8, 25, 43, 62, 18, 39, 61, 20, 44}
var keccakPlaces = [24]int{10, 7, 11, 17, 18, 3, 5, 16, 8, 21, 24, 4, 15, 23, 19, 13, 12, 2, 20, 14, 22, 9, 6, 1}
var keccakRounds = [24]u64{
	0x0000000000000001, 0x0000000000008082, 0x800000000000808a, 0x8000000080008000,
	0x000000000000808b, 0x0000000080000001, 0x8000000080008081, 0x8000000000008009,
	0x000000000000008a, 0x0000000000000088, 0x0000000080008009, 0x000000008000000a,
	0x000000008000808b, 0x800000000000008b, 0x8000000000008089, 0x8000000000008003,
	0x8000000000008002, 0x8000000000000080, 0x000000000000800a, 0x800000008000000a,
	0x8000000080008081, 0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
}

// A cipher is AES with the keys of its rounds, encryption's in order and
// decryption's from the last to the first.
struct cipher {
	aes     simd.AES
	encrypt []simd.Vector<u8, 16>
	decrypt []simd.Vector<u8, 16>
}

// seal returns the block encrypted.
func (c ref cipher) seal(block simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	last := len(c.encrypt) - 1
	var state = block.Xor(c.encrypt[0])
	for round := 1; round < last; round++ {
		state = c.aes.EncryptRound(state, c.encrypt[round])
	}

	return c.aes.EncryptLastRound(state, c.encrypt[last])
}

// open returns the block decrypted.
func (c ref cipher) open(block simd.Vector<u8, 16>) simd.Vector<u8, 16> {
	last := len(c.decrypt) - 1
	var state = block.Xor(c.decrypt[0])
	for round := 1; round < last; round++ {
		state = c.aes.DecryptRound(state, c.decrypt[round])
	}

	return c.aes.DecryptLastRound(state, c.decrypt[last])
}

// newCipher makes the round keys from key, FIPS 197 section 5.2, the
// bytes of a word substituted by the last round of encryption.
func newCipher(aes simd.AES, key ref []u8) cipher {
	keyWords := len(key) / wordSize
	var words = []u32{}
	for i := 0; i < keyWords; i++ {
		words.Push(u32(key[4*i]) | u32(key[4*i+1])<<8 | u32(key[4*i+2])<<16 | u32(key[4*i+3])<<24)
	}

	var constant u32 = 1
	for i := keyWords; i < 4*(keyWords+7); i++ {
		var word = words[i-1]
		if i%keyWords == 0 {
			word = bits.RotateLeft32(substituted(aes, word), -8) ^ constant
			constant = u32(double(u8(constant)))
		} else if keyWords > 6 && i%keyWords == 4 {
			word = substituted(aes, word)
		}

		words.Push(words[i-keyWords] ^ word)
	}

	var encrypt = []simd.Vector<u8, 16>{}
	for i := 0; i < len(words); i += 4 {
		encrypt.Push(simd.Vector<u32, 4>.FromArray([4]u32{words[i], words[i+1], words[i+2], words[i+3]}).As<u8, 16>())
	}

	var decrypt = []simd.Vector<u8, 16>{}
	last := len(encrypt) - 1
	for i := last; i >= 0; i-- {
		decrypt.Push(if i == 0 || i == last { encrypt[i] } else { aes.InverseMixColumns(encrypt[i]) })
	}

	return cipher{aes: aes, encrypt: encrypt, decrypt: decrypt}
}

// substituted returns the word with each byte through the S-box.
func substituted(aes simd.AES, word u32) u32 {
	columns := simd.Vector<u32, 4>.Splat(word).As<u8, 16>()
	return aes.EncryptLastRound(columns, simd.Vector<u8, 16>.Splat(0)).As<u32, 4>()[0]
}

// double returns a times x in AES's field.
func double(a u8) u8 {
	return a<<1 ^ (a>>7)*0x1b
}

// gcm returns the text sealed under c and nonce, NIST SP 800-38D, with no
// other data: a block at a time, the tag at the end.
func gcm(c ref cipher, carryless simd.CarrylessMultiply, nonce ref []u8, text ref []u8) []u8 {
	empty := simd.Vector<u8, 16>.Splat(0)
	hashKey := reversed(c.seal(empty))
	carry := hashKey[1] >> 63
	key := simd.Vector<u64, 2>.FromArray([2]u64{hashKey[0]<<1 ^ carry, hashKey[1]<<1 ^ hashKey[0]>>63 ^ carry*0xc200000000000000})
	var counter = [16]u8{}
	for i, b := range nonce {
		counter[i] = b
	}

	counter[15] = 1
	mask := c.seal(simd.Vector<u8, 16>.FromArray(counter))
	var hash = simd.Vector<u64, 2>.Splat(0)
	var out = []u8{}
	for start := 0; start < len(text); start += blockSize {
		count := start/blockSize + 2
		counter[14] = u8(count >> 8)
		counter[15] = u8(count)
		stream := c.seal(simd.Vector<u8, 16>.FromArray(counter)).ToArray()
		var sealed = [16]u8{}
		for i := start; i < min(start+blockSize, len(text)); i++ {
			sealed[i-start] = text[i] ^ stream[i-start]
			out.Push(sealed[i-start])
		}

		hash = product(carryless, hash.Xor(reversed(simd.Vector<u8, 16>.FromArray(sealed))), key)
	}

	hash = product(carryless, hash.Xor(simd.Vector<u64, 2>.FromArray([2]u64{u64(len(text)) * 8, 0})), key)
	tag := reversed(hash.As<u8, 16>()).As<u8, 16>().Xor(mask).ToArray()
	out.Extend(ref tag[:])
	return out
}

// product returns a times b in GHASH's field.
func product(carryless simd.CarrylessMultiply, a simd.Vector<u64, 2>, b simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	middle := carryless.LowHigh(a, b).Xor(carryless.LowHigh(b, a))
	return reduce(carryless, carryless.Low(a, b), middle, carryless.High(a, b))
}

// reduce returns the product of the three parts in the hash's field.
func reduce(carryless simd.CarrylessMultiply, low simd.Vector<u64, 2>, middle simd.Vector<u64, 2>, high simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	polynomial := simd.Vector<u64, 2>.FromArray([2]u64{1, 0xc200000000000000})
	zero := simd.Vector<u64, 2>.Splat(0)
	up, _ := zero.Interleave(middle)
	_, down := middle.Interleave(zero)
	first := low.Xor(up)
	second := turned(first).Xor(carryless.LowHigh(first, polynomial))
	return turned(second).Xor(carryless.LowHigh(second, polynomial)).Xor(high).Xor(down)
}

// reversed returns the bytes of b in the other order, as two words, which
// is the form the hash multiplies in.
func reversed(b simd.Vector<u8, 16>) simd.Vector<u64, 2> {
	return b.Shuffle(simd.Vector<u8, 16>.FromArray([16]u8{15, 14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0})).As<u64, 2>()
}

// turned returns the two words of v the other way round.
func turned(v simd.Vector<u64, 2>) simd.Vector<u64, 2> {
	return v.As<u8, 16>().Shuffle(simd.Vector<u8, 16>.FromArray([16]u8{8, 9, 10, 11, 12, 13, 14, 15, 0, 1, 2, 3, 4, 5, 6, 7})).As<u64, 2>()
}

// padded returns the message with a one bit, zeros and its length in bits
// in the last size bytes, to a whole number of blocks.
func padded(message ref []u8, block int, size int) []u8 {
	var out = []u8{}
	out.Extend(message)
	out.Push(0x80)
	for (len(out)+size)%block != 0 {
		out.Push(0)
	}

	length := u64(len(message)) * 8
	for i := size - 1; i >= 0; i-- {
		out.Push(if i < 8 { u8(length >> u64(8*i)) } else { 0 })
	}

	return out
}

// sum256 returns the SHA-256 of message.
func sum256(sha simd.SHA256, message ref []u8) []u8 {
	order := simd.Vector<u8, 16>.FromArray([16]u8{3, 2, 1, 0, 7, 6, 5, 4, 11, 10, 9, 8, 15, 14, 13, 12})
	data := padded(message, block256, 8)
	var state = simd.SHA256State.FromArray(hash256Start)
	for start := 0; start < len(data); start += block256 {
		before := state
		var w = []simd.Vector<u32, 4>{}
		for i := 0; i < 16; i++ {
			w.Push(if i < 4 {
				(simd.Vector<u8, 16>.Load(ref data, start+16*i) ?? break).Shuffle(order).As<u32, 4>()
			} else {
				sha.Schedule(w[i-4], w[i-3], w[i-2], w[i-1])
			})
			state = sha.FourRounds(state, w[i]+(simd.Vector<u32, 4>.Load(ref hash256Constants[:], 4*i) ?? break))
		}

		state = state + before
	}

	var digest = []u8{}
	for _, word := range state.ToArray() {
		for shift := 24; shift >= 0; shift -= 8 {
			digest.Push(u8(word >> u32(shift)))
		}
	}

	return digest
}

// sum512 returns the SHA-512 of message.
func sum512(sha simd.SHA512, message ref []u8) []u8 {
	order := simd.Vector<u8, 16>.FromArray([16]u8{7, 6, 5, 4, 3, 2, 1, 0, 15, 14, 13, 12, 11, 10, 9, 8})
	data := padded(message, block512, 16)
	var state = simd.SHA512State.FromArray(hash512Start)
	for start := 0; start < len(data); start += block512 {
		before := state
		var w = []simd.Vector<u64, 2>{}
		for i := 0; i < 40; i++ {
			w.Push(if i < 8 {
				(simd.Vector<u8, 16>.Load(ref data, start+16*i) ?? break).Shuffle(order).As<u64, 2>()
			} else {
				sha.Schedule(w[i-8], w[i-7], w[i-4], w[i-3], w[i-1])
			})
			state = sha.TwoRounds(state, w[i]+(simd.Vector<u64, 2>.Load(ref hash512Constants[:], 2*i) ?? break))
		}

		state = state + before
	}

	var digest = []u8{}
	for _, word := range state.ToArray() {
		for shift := 56; shift >= 0; shift -= 8 {
			digest.Push(u8(word >> u64(shift)))
		}
	}

	return digest
}

// sumSHA3 returns the SHA3-256 of message, hashed in both lanes at once.
func sumSHA3(sha simd.SHA3, message ref []u8) []u8 {
	var data = []u8{}
	data.Extend(message)
	data.Push(0x06)
	for len(data)%blockSHA3 != 0 {
		data.Push(0)
	}

	data[len(data)-1] |= 0x80
	var state = []simd.Vector<u64, 2>{}
	for i := 0; i < 25; i++ {
		state.Push(simd.Vector<u64, 2>.Splat(0))
	}

	for start := 0; start < len(data); start += blockSHA3 {
		for i := 0; i < blockSHA3/8; i++ {
			var word u64 = 0
			for j := 7; j >= 0; j-- {
				word = word<<8 | u64(data[start+8*i+j])
			}

			state[i] = state[i].Xor(simd.Vector<u64, 2>.Splat(word))
		}

		permute(sha, mut state)
	}

	var digest = []u8{}
	for i := 0; i < 32; i++ {
		digest.Push(u8(state[i/8][i/8%2] >> u64(8*(i%8))))
	}

	return digest
}

// permute runs the permutation of SHA-3 on two states, one to a lane.
func permute(sha simd.SHA3, state mut []simd.Vector<u64, 2>) {
	_ = sha // the function is compiled for the instructions
	for _, constant := range keccakRounds {
		var parity = []simd.Vector<u64, 2>{}
		for x := 0; x < 5; x++ {
			parity.Push(state[x].Xor(state[x+5]).Xor(state[x+10]).Xor(state[x+15]).Xor(state[x+20]))
		}

		for x := 0; x < 5; x++ {
			change := parity[(x+4)%5].Xor(parity[(x+1)%5].RotateLeft(1))
			for y := 0; y < 25; y += 5 {
				state[x+y] = state[x+y].Xor(change)
			}
		}

		var moving = state[1]
		for i, place := range keccakPlaces {
			next := state[place]
			state[place] = moving.RotateLeft(keccakRotations[i])
			moving = next
		}

		for y := 0; y < 25; y += 5 {
			row := []simd.Vector<u64, 2>{state[y], state[y+1], state[y+2], state[y+3], state[y+4]}
			for x := 0; x < 5; x++ {
				state[y+x] = row[x].Xor(row[(x+2)%5].AndNot(row[(x+1)%5]))
			}
		}

		state[0] = state[0].Xor(simd.Vector<u64, 2>.Splat(constant))
	}
}

// bytesOf returns the bytes text writes in hexadecimal.
func bytesOf(text ref string) []u8 {
	return hex.DecodeString(text) ?? []u8{}
}

// answerAES answers aes KEY BLOCK, and answerGCM gcm KEY NONCE TEXT.
func answerAES(aes simd.AES, key ref []u8, text ref []u8) string {
	made := newCipher(aes, key)
	block := simd.Vector<u8, 16>.Load(text, 0) ?? simd.Vector<u8, 16>.Splat(0)
	sealed := made.seal(block).ToArray()
	opened := made.open(block).ToArray()
	return hex.EncodeToString(ref sealed[:]) + " " + hex.EncodeToString(ref opened[:])
}

func answerGCM(aes simd.AES, carryless simd.CarrylessMultiply, key ref []u8, nonce ref []u8, text ref []u8) string {
	made := newCipher(aes, key)
	return hex.EncodeToString(ref gcm(ref made, carryless, nonce, text))
}

// answer returns the answer to the line of the words.
func answer(words ref []ref string) string {
	message := bytesOf(words[len(words)-1])
	return match words[0] {
		"aes" => match simd.AES.Detect() {
			Some(aes) => answerAES(aes, ref bytesOf(words[1]), ref message),
			None => none,
		},
		"gcm" => match (simd.AES.Detect(), simd.CarrylessMultiply.Detect()) {
			(Some(aes), Some(carryless)) => answerGCM(aes, carryless, ref bytesOf(words[1]), ref bytesOf(words[2]), ref message),
			_ => none,
		},
		"sha256" => match simd.SHA256.Detect() {
			Some(sha) => hex.EncodeToString(ref sum256(sha, ref message)),
			None => none,
		},
		"sha512" => match simd.SHA512.Detect() {
			Some(sha) => hex.EncodeToString(ref sum512(sha, ref message)),
			None => none,
		},
		"sha3" => match simd.SHA3.Detect() {
			Some(sha) => hex.EncodeToString(ref sumSHA3(sha, ref message)),
			None => none,
		},
		"crc32" => fmt.Sprintf("%08x %08x", crc32.ChecksumIEEE(ref message), crc32.Checksum(ref message, crc32.Castagnoli)),
		_ => "unknown",
	}
}

func main() {
	in := os.Stdin()
	sc := bufio.NewScanner(mut in)
	for sc.Scan() {
		line := string(sc.Bytes())
		fmt.Println(answer(ref strings.Fields(ref line)))
	}
}
`

// noInstructions is what cryptoProbe answers a line whose instructions the
// processor lacks.
const noInstructions = "none"

// hiddenCapabilities answers a program's question of the processor with
// the bits of HIDDEN, which the build of it names, cleared.
const hiddenCapabilities = `#define _GNU_SOURCE
#include <dlfcn.h>
#include <sys/auxv.h>
unsigned long getauxval(unsigned long kind) {
    unsigned long (*real)(unsigned long) = (unsigned long (*)(unsigned long))dlsym(RTLD_NEXT, "getauxval");
    unsigned long value = real(kind);
    return kind == AT_HWCAP ? value & ~(HIDDEN) : value;
}
`

// rangeProbe answers each line of its input: c NAME with the ranges
// CategoryRanges gives, s NAME with ScriptRanges', each LOW-HIGH in
// hexadecimal or none, and fold with every code point SimpleFold moves,
// FROM:TO.
const rangeProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
	"unicode"
)

func printRanges(found ([]unicode.Range)?) {
	match found {
		Some(ranges) => {
			for _, each := range ranges {
				fmt.Printf("%04X-%04X ", int(each.Low), int(each.High))
			}

			fmt.Println()
		},
		None => fmt.Println("none"),
	}
}

func main() {
	in := os.Stdin()
	scanner := bufio.NewScanner(mut in)
	for scanner.Scan() {
		line := string(scanner.Bytes())
		match {
			line == "fold" => {
				for r := rune(0); r <= unicode.MaxRune; r++ {
					if unicode.SimpleFold(r) != r {
						fmt.Printf("%04X:%04X ", int(r), int(unicode.SimpleFold(r)))
					}
				}

				fmt.Println()
			},
			line.HasPrefix("c ") => printRanges(unicode.CategoryRanges(ref line[2:])),
			_ => printRanges(unicode.ScriptRanges(ref line[2:])),
		}
	}
}
`

// zoneProbe prints the machine's zone as Local reads it, its name, what
// %Q writes for it, and the time of a winter and a summer instant there.
const zoneProbe = `package main

import (
	"fmt"
	"time"
)

func main() {
	local := time.Local()
	fmt.Println(local.Name())
	fmt.Println(time.Unix(1767355200, 0).In(ref local).Format("%Q"))
	fmt.Println(time.Unix(1767355200, 0).In(ref local).Format("%H:%M %z"))
	fmt.Println(time.Unix(1782993600, 0).In(ref local).Format("%H:%M %z"))
}
`

// seedProbe prints the hash of one key under a Seed it draws.
const seedProbe = `package main

import (
	"fmt"
	"hash/maphash"
)

func main() {
	fmt.Println(maphash.String(maphash.MakeSeed(), "key"))
}
`

// terminalProbe prints what the standard output says of its terminal,
// or with arguments reads them as a command line and leaves by
// cli.Error.Exit, whose help and messages follow the terminal.
const terminalProbe = `package main

import (
	"cli"
	"fmt"
	"os"
)

struct Options @cli.Help("Look through every file under a directory for the lines that match a pattern.") {
	Depth int @cli.Help("how many directories down to look, counting the one given as the first")
}

func main() {
	if len(os.Args) > 1 {
		match cli.Parse<Options>(ref os.Args) {
			Ok(_) => {},
			Err(e) => e.Exit(),
		}
	}

	out := os.Stdout()
	size := match out.TerminalSize() {
		Some((columns, rows)) => fmt.Sprintf("%dx%d", columns, rows),
		None => "none",
	}

	fmt.Println(out.IsTerminal(), size, out.HasColors())
}
`

// lockProbe opens the file its first argument names and, given hold,
// takes its exclusive lock, says so, and holds it until its standard
// input ends; given anything else, it prints what TryLock says.
const lockProbe = `package main

import (
	"fmt"
	"os"
)

func main() {
	f := match os.OpenFile(ref os.Args[1], os.O_RDWR | os.O_CREATE, 0o644) {
		Ok(f) => f,
		Err(e) => {
			fmt.Println(e)
			os.Exit(1)
		},
	}

	if os.Args[2] != "hold" {
		match f.TryLock() {
			Ok(held) => fmt.Println(held),
			Err(e) => fmt.Println(e),
		}

		return
	}

	match f.Lock() {
		Ok(_) => fmt.Println("held"),
		Err(e) => {
			fmt.Println(e)
			return
		},
	}

	buf := make([]byte, 64)
	for (os.Stdin().Read(mut buf) ?? 0) > 0 {
	}
}
`

// mapProbe maps the file its first argument names, says so, waits for a
// line on its standard input, and prints the mapping's last byte, which
// the file may no longer hold by then: read by main, or with a second
// argument by a task it spawns, on the task's small stack.
const mapProbe = `package main

import (
	"bufio"
	"fmt"
	"os"
)

func main() {
	m := match os.MapFile(ref os.Args[1]) {
		Ok(m) => m,
		Err(e) => {
			fmt.Println(e)
			return
		},
	}

	fmt.Println("mapped", m.Len())
	in := os.Stdin()
	r := bufio.NewReader(mut in)
	_ = r.ReadString('\n')
	if len(os.Args) > 2 {
		done := make(chan bool)
		spawn readLast(m, done.Clone())
		_ = <-done
		return
	}

	fmt.Println("last", m.Bytes()[m.Len()-1])
}

func readLast(m os.MappedFile, done chan<- bool) {
	fmt.Println("last", m.Bytes()[m.Len()-1])
	done <- true
}
`

// TestPackages runs the standard library's own tests, written in
// Snello in each package's _test.snello files, through the runner
// snello test uses, under the library's privileges; every package with
// a test file must pass.
func TestPackages(t *testing.T) {
	var paths []string
	fs.WalkDir(std.Sources, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(name, "_test.snello") && !slices.Contains(paths, path.Dir(name)) {
			paths = append(paths, path.Dir(name)) // once, however many test files the package has
		}

		return nil
	})

	sort.Strings(paths)
	if len(paths) == 0 {
		t.Fatal("no standard package has a test file")
	}

	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			plan, err := testrun.PlanStd(p)
			if err != nil {
				t.Fatal(err)
			}

			bin, err := plan.Build(t.TempDir(), false)
			if err != nil {
				t.Fatal(err)
			}

			var out bytes.Buffer
			cmd := testproc.Command(bin, "-v")
			cmd.Dir = p // the package's directory, so that testdata/ is beside it, as snello test std/NAME runs it
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Run(); err != nil || !strings.Contains(out.String(), "\nok  \t"+p+"\t") {
				t.Errorf("%s: %v\n%s", p, err, out.String())
			}
		})
	}
}

// A maphash Seed is new on every run: a program that hashes one key
// under a Seed it draws prints another hash each time it runs, so a
// hash cannot be computed ahead of a run by someone who chooses keys.
func TestMaphashSeedPerRun(t *testing.T) {
	bin := buildProgram(t, t.TempDir(), "seeded", seedProbe, false)
	var hashes []string

	for range 2 {
		out, err := testproc.Command(bin).Output()
		if err != nil {
			t.Fatal(err)
		}

		hashes = append(hashes, string(out))
	}

	if hashes[0] == hashes[1] {
		t.Errorf("two runs hashed the key alike: %q", hashes[0])
	}
}

// A File says whether it is a terminal, its size and whether it shows
// colours: a pipe is no terminal, and a pseudo-terminal, which script
// runs the program under, is one of the size stty gives it, in colour
// unless NO_COLOR or TERM=dumb says otherwise. cli's help and messages
// are wrapped to that size, the headings bold and the program's name
// before a mistake red. Windows has no script, and its pipe alone is
// held here; its console is held by the os package's own tests.
func TestTerminal(t *testing.T) {
	bin := buildProgram(t, t.TempDir(), "terminal", terminalProbe, false)
	out, err := testproc.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}

	if got := string(out); got != "false none false\n" {
		t.Errorf("on a pipe: %q", got)
	}

	if runtime.GOOS == "windows" {
		return
	}

	if _, err := exec.LookPath("script"); err != nil { // Alpine's image has none, its util-linux not installed
		t.Skip("no script command to run the program under a pseudo-terminal")
	}

	cases := []struct {
		env  []string
		line string // run after stty sets the size to 50 columns and 20 rows
		want []string
	}{
		{nil, "", []string{"true 50x20 true"}},
		{[]string{"NO_COLOR=1"}, "", []string{"true 50x20 false"}},
		{[]string{"NO_COLOR="}, "", []string{"true 50x20 true"}},
		{[]string{"TERM=dumb"}, "", []string{"true 50x20 false"}},
		{nil, " --help", []string{
			"Look through every file under a directory for the\nlines that match a pattern.\n",
			"\x1b[1mUsage:\x1b[0m terminal [OPTIONS]\n\n\x1b[1mOptions:\x1b[0m\n",
			"      --depth <DEPTH>\n          how many directories down to look,\n          counting the one given as the first\n",
		}},
		{[]string{"NO_COLOR=1"}, " --help", []string{"Usage: terminal [OPTIONS]\n\nOptions:\n"}},
		{nil, " --dpth 1", []string{"\x1b[1;31mterminal:\x1b[0m unknown flag --dpth: did you mean\n--depth?\nRun 'terminal --help' for usage.\n"}},
	}

	for _, c := range cases {
		line := "stty cols 50 rows 20; " + bin + c.line
		cmd := testproc.Command("script", "-qec", line, "/dev/null")
		if runtime.GOOS == "darwin" {
			cmd = testproc.Command("script", "-q", "/dev/null", "sh", "-c", line)
		}

		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool {
			return strings.HasPrefix(v, "NO_COLOR=") || strings.HasPrefix(v, "TERM=")
		}), append([]string{"TERM=xterm"}, c.env...)...)
		out, err := cmd.CombinedOutput()
		if err != nil && len(out) == 0 { // a mistake ends the program with status 2, having written; script failing writes nothing
			t.Fatalf("%v %q: script: %v", c.env, c.line, err)
		}

		got := strings.ReplaceAll(string(out), "\r\n", "\n")
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%v %q: want %q in %q", c.env, c.line, want, got)
			}
		}
	}
}

// A file's lock keeps out another program: while one process holds it,
// another's TryLock is refused, and once the holder ends, the lock is
// free.
func TestLockAcrossProcesses(t *testing.T) {
	dir := t.TempDir()
	bin := buildProgram(t, dir, "locker", lockProbe, false)
	file := filepath.Join(dir, "lock")
	holder := testproc.Command(bin, file, "hold")
	in, err := holder.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	out, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}

	said, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || said != "held\n" {
		t.Fatalf("the holder said %q, %v", said, err)
	}

	try := func() string {
		got, err := testproc.Command(bin, file, "try").Output()
		if err != nil {
			t.Fatal(err)
		}

		return strings.TrimSpace(string(got))
	}

	if got := try(); got != "false" {
		t.Errorf("TryLock while another process holds the lock: %s", got)
	}

	in.Close()
	if err := holder.Wait(); err != nil {
		t.Fatal(err)
	}

	if got := try(); got != "true" {
		t.Errorf("TryLock once the holder ended: %s", got)
	}
}

// A file cut short by another program while it is mapped ends the
// mapping program at its next read past the new end, with a message
// naming the file and the byte, whether main read it or a task on its
// small stack, where the ending runs on stacks of its own; Windows
// refuses to cut short a mapped file, and the read finds the byte.
func TestMapCutShort(t *testing.T) {
	dir := t.TempDir()
	bin := buildProgram(t, dir, "mapper", mapProbe, true) // a debug build, whose checks see a write past a task's stack
	bounds, err := stack.Table(bin)
	if err != nil {
		t.Fatal(err)
	}

	for task, bound := range bounds { // on Windows a program that maps a file keeps its tasks on guarded stacks
		guarded := bound == lower.Unbounded
		if runtime.GOOS == "windows" && !guarded || runtime.GOOS != "windows" && stack.Readable(runtime.GOOS, runtime.GOARCH) && guarded {
			t.Errorf("%s: bound %d on %s", task, bound, runtime.GOOS)
		}
	}
	for _, c := range []struct {
		reader string // what reads, main or a spawned task
		args   []string
		line   string // the line of the read the trace names
	}{
		{"main", nil, "main at mapper.snello:29"},
		{"a spawned task", []string{"spawned"}, "readLast at mapper.snello:33"},
	} {
		file := filepath.Join(dir, "data")
		const size = 1 << 16 // more than a page on every system
		if err := os.WriteFile(file, bytes.Repeat([]byte{7}, size), 0o644); err != nil {
			t.Fatal(err)
		}

		cmd := testproc.Command(bin, append([]string{file}, c.args...)...)
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}

		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}

		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}

		r := bufio.NewReader(out)
		said, err := r.ReadString('\n')
		if err != nil || said != fmt.Sprintf("mapped %d\n", size) {
			t.Fatalf("%s: the mapper said %q, %v", c.reader, said, err)
		}

		cut := os.Truncate(file, 0)
		in.Write([]byte("\n"))
		rest, _ := io.ReadAll(r)
		waited := cmd.Wait()
		if runtime.GOOS == "windows" {
			if cut == nil {
				t.Errorf("%s: Windows cut short a mapped file", c.reader)
			}

			if waited != nil || string(rest) != "last 7\n" {
				t.Errorf("%s: the mapper said %q, %v; %s", c.reader, rest, waited, stderr.String())
			}

			continue
		}

		if cut != nil {
			t.Fatal(cut)
		}

		want := fmt.Sprintf("the file %s was cut short while mapped: byte %d is past its end", file, size-1)
		if waited == nil || len(rest) != 0 || !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: want the program ended with %q; it said %q, %v, %s", c.reader, want, rest, waited, stderr.String())
		}

		if !strings.Contains(stderr.String(), c.line) {
			t.Errorf("%s: the trace does not name the line that read, %s: %s", c.reader, c.line, stderr.String())
		}
	}
}

// The answerer, built and started once for the process and asked one
// question at a time.
var asked struct {
	sync.Mutex
	dir string
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

// ask gives the answerer one input of the function a letter names and
// returns its answer. The answerer dying is a failure of the input that
// killed it, and the next question starts another.
func ask(t *testing.T, letter byte, input string) string {
	t.Helper()
	asked.Lock()
	defer asked.Unlock()
	if asked.cmd == nil {
		if asked.dir == "" {
			dir, err := os.MkdirTemp("", "snello-answerer")
			if err != nil {
				t.Fatal(err)
			}

			asked.dir = dir
			buildProgram(t, dir, "answerer", answerer, true)
		}

		cmd := testproc.Command(filepath.Join(asked.dir, "answerer"))
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}

		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}

		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}

		asked.cmd, asked.in, asked.out = cmd, in, bufio.NewReader(out)
	}

	type reply struct {
		answer string
		err    error
	}

	done := make(chan reply, 1)
	go func() {
		_, err := fmt.Fprintf(asked.in, "%c%x\n", letter, input)
		var answer string
		if err == nil {
			answer, err = asked.out.ReadString('\n')
		}

		done <- reply{answer, err}
	}()

	var r reply
	select {
	case r = <-done:
	case <-time.After(askLimit):
		asked.cmd.Process.Kill()
		r = <-done // the pipes close with the process
		r.err = fmt.Errorf("no answer in %v", askLimit)
	}

	if r.err != nil {
		asked.in.Close()
		state := asked.cmd.Wait()
		asked.cmd = nil
		t.Fatalf("the answerer stopped on %c of %.300q: %v, %v", letter, input, r.err, state)
	}

	return strings.TrimSuffix(r.answer, "\n")
}

// buildProgram compiles the program src into dir as name, a debug
// build, with the runtime's checks, when debug says so, and returns the
// binary's path.
func buildProgram(t *testing.T, dir, name, src string, debug bool) string {
	t.Helper()
	f, file, err := parser.ParseFile(name+".snello", []byte(src))
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp := importer.NewImporter(info)
	if _, err := (&types.Config{Importer: imp}).Check("", file, f, info); err != nil {
		t.Fatal(err)
	}

	libs := lower.Libraries(imp.Packages())

	module, err := llvm.Emit(llvm.Config{Debug: debug}, file, f, info, libs...)
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := llvm.Build(dir, name, module, platform.Host(), debug, lower.Bindings(info, libs)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return bin
}

// buildProgramFor is buildProgram for target, the host or another.
func buildProgramFor(t *testing.T, target platform.Target, dir, name, src string, debug bool) string {
	t.Helper()
	source := filepath.Join(dir, name+".snello")
	if err := os.WriteFile(source, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	info := &types.Info{}
	imp, prog, err := importer.LoadProgramFrom(importer.Load{Names: []string{source}, Target: target}, info)
	if err != nil {
		t.Fatal(err)
	}

	libs := lower.Libraries(imp.Packages())
	module, err := llvm.EmitFiles(llvm.Config{Debug: debug, Arch: target.Arch, OS: target.OS}, prog.Files, prog.Syntax, info, libs...)
	if err != nil {
		t.Fatal(err)
	}

	bin, out, err := llvm.Build(dir, name, module, target, debug, lower.Bindings(info, libs)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	return bin
}

// reasonOf is the answerer's word for an error of Go's strconv.
func reasonOf(err error) string {
	if e, ok := err.(*strconv.NumError); ok && e.Err == strconv.ErrRange {
		return "range"
	}

	return "syntax"
}

// short keeps a fuzz input to what one line of the answerer's scanner
// holds twice over, in hexadecimal.
func short(s string) bool { return len(s) <= 1<<18 }

// FuzzParseFloat holds ParseFloat and ParseFloat32 to Go's strconv on
// any text: the same texts are numbers, and each reads as the same
// float, told by the shortest text that reads back as it.
func FuzzParseFloat(f *testing.F) {
	for _, s := range []string{
		"", "0", "-0", "+1", "1.5", "-2e3", "1e400", "1e-400", ".5", "5.", ".", "e1", "1e", "1e+", "1_000.5", "1__0", "_1", "1_", "0x1p-2", "0X1.8p1", "0x1", "0x_1p0", "0x1p",
		"inf", "+Infinity", "-INF", "infinit", "nan", "NaN", "+nan", "nan(1)", " 1", "1 ", "1.5x", "0b1", "1e1_0", "1e_10",
		"9007199254740993", "9007199254740993.00000000000000000001", "1.00000017881393432617187499", "16777217", "3.4028236e38", "1e39", "1e-46",
		"2.2250738585072011e-308", "2.2250738585072012e-308", "1.7976931348623158e308", "1.7976931348623159e308", "4.9e-324", "2.4703282292062327e-324", "2.4703282292062328e-324",
		"0.1000000000000000055511151231257827021181583404541015625", "179769313486231580793728971405303415079934132710037826936173778980444968292764750946649017977587207096330286416692887910946555547851940402630657488671505820681908902000708383676273854845817711531764475730270069855571366959622842914819860834936475292719074168444365510704342711559699508093042880177904174497791.9999999999999999999999999999999999999999999999999999999999999999999999",
		"0x1.fffffffffffff7fffp1023", "0x1.fffffffffffff8p1023", "0x0.0000000000001p-1022", "0x1p-1075", "0x1.00000000000008p0", "0x1.000001p0",
	} {
		f.Add(s)
	}

	f.Add("9007199254740993." + strings.Repeat("0", 830) + "1") // a tie, and a digit past the eight hundredth

	f.Fuzz(func(t *testing.T, s string) {
		if !short(s) {
			return
		}

		wide, narrow := "", ""
		if v, err := strconv.ParseFloat(s, 64); err != nil {
			wide = reasonOf(err)
		} else {
			wide = strconv.FormatFloat(v, 'g', -1, 64)
		}

		if v, err := strconv.ParseFloat(s, 32); err != nil {
			narrow = reasonOf(err)
		} else {
			narrow = strconv.FormatFloat(v, 'g', -1, 32)
		}

		if got, want := ask(t, 'f', s), wide+" "+narrow; got != want {
			t.Errorf("ParseFloat and ParseFloat32 of %q: got %s, want %s", s, got, want)
		}
	})
}

// chunks hands out its bytes in pieces of the sizes it is given, in
// turn, as the answerer's Chunks does.
type chunks struct {
	data, sizes []byte
	turn        int
}

func (c *chunks) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}

	size := 1
	if len(c.sizes) > 0 {
		size = max(int(c.sizes[c.turn%len(c.sizes)]), 1)
		c.turn++
	}

	n := copy(p[:min(size, len(p))], c.data)
	c.data = c.data[n:]
	return n, nil
}

// goScanned is what Go's bufio.Scanner makes of the data, read in the
// pieces the sizes give, with lines or with ScanWords, the limit set by
// Buffer when it is not zero: every token in hexadecimal between
// brackets, then end or the error that ended the scan.
func goScanned(data, sizes []byte, limit int, words bool) string {
	sc := bufio.NewScanner(&chunks{data: data, sizes: sizes})
	if words {
		sc.Split(bufio.ScanWords)
	}

	if limit > 0 {
		sc.Buffer(nil, limit)
	}

	var b strings.Builder
	for sc.Scan() {
		fmt.Fprintf(&b, "[%x]", sc.Bytes())
	}

	if err := sc.Err(); err != nil {
		b.WriteString(" ")
		b.WriteString(err.Error())
	} else {
		b.WriteString(" end")
	}

	return b.String()
}

// FuzzScanner holds bufio's Scanner, by lines and by words, to Go's
// bufio.Scanner on any input read in any pieces, down to a byte a
// read, under any limit: the same lines and words come out in the same
// order, so no byte is lost or read twice, a line or word past the
// limit ends the scan with "token too long" where Go's does, and none
// is handed out past it.
func FuzzScanner(f *testing.F) {
	type seed struct {
		data, sizes string
		limit       uint16
		words       bool
	}

	for _, s := range []seed{
		{"one\ntwo\n\nthree", "", 0, false},
		{"a\r\nb\rc\r", "\x01", 0, false},
		{"exactly8", "\x03\x05", 8, false},
		{"exactly8\n", "", 8, false},
		{"exactly8\n", "", 9, false},
		{strings.Repeat("x", 5000) + "\nshort", "\xff", 4096, false},
		{strings.Repeat("y", 70000), "\x10", 0, false},
		{"\n\n\n", "", 1, false},
		{"  one two\tthree\u3000four\n\n five\xffsix  ", "\x01", 0, true},
		{"\u0085\u00a0\u1680\u2000\u200a\u2028\u2029\u202f\u205f\u3000x", "\x02", 0, true},
		{strings.Repeat(" ", 10000) + "end", "\x07", 16, true},
		{"word" + strings.Repeat("z", 20), "", 10, true},
		{"\xe3\x80", "\x01", 0, true},
	} {
		f.Add([]byte(s.data), []byte(s.sizes), s.limit, s.words)
	}

	f.Fuzz(func(t *testing.T, data, sizes []byte, limit uint16, words bool) {
		small := len(sizes) == 0 // the reads that hand out a few bytes each
		for _, s := range sizes {
			small = small || s < 64
		}

		// Go's ScanWords decodes a word again from its start after every
		// read, so a long input read in small pieces takes the reference
		// seconds; such an input is kept short.
		if len(data) > 1<<17 || len(sizes) > 255 || (small && len(data) > 1<<13) {
			return
		}

		payload := append([]byte{byte(limit >> 8), byte(limit), byte(len(sizes))}, sizes...)
		payload = append(payload, data...)
		letter := byte('l')
		if words {
			letter = 'w'
		}

		if got, want := ask(t, letter, string(payload)), goScanned(data, sizes, int(limit), words); got != want {
			t.Errorf("the Scanner of %q, words %t, read in pieces of %v, limit %d:\ngot  %.300s\nwant %.300s", data, words, sizes, limit, got, want)
		}
	})
}

// goBuffered is what Go's bytes.Buffer makes of the operations the
// answerer's buffered runs, in the same words. Go's Buffer puts a byte
// back in two places where Snello's refuses, which stale marks: after a
// Grow, where Go steps back into bytes the Grow may have dropped, and
// after a line read that found nothing, where Go steps back over a byte
// an earlier call read.
func goBuffered(raw []byte) string {
	var b bytes.Buffer
	var out strings.Builder
	stale := false
	for i := 0; i+1 < len(raw); {
		op, arg := int(raw[i])%14, raw[i+1]
		i += 2
		was := stale
		stale = false
		switch op {
		case 0, 1:
			k := min(int(arg)%8, len(raw)-i)
			if op == 0 {
				b.WriteString(string(raw[i : i+k]))
			} else {
				b.Write(raw[i : i+k])
			}

			i += k
		case 2:
			b.WriteByte(arg)
		case 3:
			v := int(arg) << 8
			if i < len(raw) {
				v |= int(raw[i])
				i++
			}

			b.WriteRune(rune(v*18 - 300))
		case 4:
			p := make([]byte, int(arg)%9)
			n, _ := b.Read(p)
			fmt.Fprintf(&out, "r%x", p[:n])
		case 5:
			fmt.Fprintf(&out, "n%x", b.Next(int(arg)%9))
		case 6:
			if c, err := b.ReadByte(); err == nil {
				fmt.Fprintf(&out, "b%d", c)
			} else {
				out.WriteString("b-")
			}
		case 7:
			if r, n, err := b.ReadRune(); err == nil {
				fmt.Fprintf(&out, "u%d/%d", r, n)
			} else {
				out.WriteString("u-")
			}
		case 8, 9:
			put := false
			if was {
				stale = true
			} else if op == 8 {
				put = b.UnreadByte() == nil
			} else {
				put = b.UnreadRune() == nil
			}

			fmt.Fprintf(&out, "%c%t", "BU"[op-8], put)
		case 10, 11:
			if line, _ := b.ReadBytes(arg); len(line) > 0 {
				fmt.Fprintf(&out, "%c%x", "ls"[op-10], line)
			} else {
				fmt.Fprintf(&out, "%c-", "ls"[op-10])
				stale = true
			}
		case 12:
			if n := int(arg) - 3; n <= 0 {
				b.Reset()
			} else {
				b.Truncate(min(n, b.Len()))
			}
		default:
			if arg%4 == 0 {
				b.Reset()
			} else {
				b.Grow(int(arg))
				stale = true
			}
		}

		fmt.Fprintf(&out, ":%d ", b.Len())
	}

	fmt.Fprintf(&out, "=%x/%x", b.Bytes(), b.String())
	return out.String()
}

// FuzzBuffer holds bytes.Buffer to Go's on any sequence of its
// operations: every write, read, unread, Truncate, Reset and Grow gives
// what Go's gives and leaves the bytes Go's leaves, so no sequence
// loses a byte, reads one twice or puts back one that was not read.
func FuzzBuffer(f *testing.F) {
	for _, s := range []string{
		"\x00\x05hello\x04\x03\x08\x00\x08\x00\x06\x00",
		"\x00\x02ab\x06\x00\x06\x00\x0d\x0a\x08\x00\x00\x01x",                  // an unread after a Grow of an emptied Buffer
		"\x00\x06h\xc3\xa9llo\x06\x00\x07\x00\x0d\xff\x09\x00\x08\x00",         // and after one that moves the bytes
		"\x01\x07a\nb\nc\nd\x0a\x0a\x0b\x0a\x0b\x7a\x0a\x0a\x08\x00",           // lines, and an unread after one that found nothing
		"\x03\x0c\x00\x03\xf0\x00\x03\x00\x00\x07\x00\x09\x00\x07\x00\x07\x00", // a surrogate, a value past the last code point, one below zero
		"\x00\x07abcdefg\x05\x03\x0c\x05\x0c\x00\x0c\xff\x0d\x00",
	} {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 1<<12 {
			return
		}

		if got, want := ask(t, 'b', string(ops)), goBuffered(ops); got != want {
			t.Errorf("the Buffer of %q:\ngot  %.600s\nwant %.600s", ops, got, want)
		}
	})
}

// goReads is what Go's bufio.Reader makes of the operations the
// answerer's reads runs, over the same data in the same pieces, in the
// same words. An UnreadRune that does not come straight after a
// ReadRune is refused without asking Go: its documentation says it
// fails there, and its implementation lets a few through, after a Peek
// refused for its count and after some reads that gave nothing.
func goReads(data, sizes, ops []byte) string {
	r := bufio.NewReaderSize(&chunks{data: data, sizes: sizes}, 4096)
	var out strings.Builder
	last := -1
	for i := 0; i+1 < len(ops); i += 2 {
		op, arg := int(ops[i])%9, int(ops[i+1])
		before := last
		last = op
		switch op {
		case 0, 8:
			n := arg%7 + 1
			if op == 0 {
				n = arg % 41
				if arg >= 200 {
					n = 4096 + (arg-200)*40
				}
			}

			p := make([]byte, n)
			got, _ := r.Read(p)
			fmt.Fprintf(&out, "r%x ", p[:got])
		case 1:
			if c, err := r.ReadByte(); err == nil {
				fmt.Fprintf(&out, "b%d ", c)
			} else {
				out.WriteString("b- ")
			}
		case 2:
			if c, n, err := r.ReadRune(); err == nil {
				fmt.Fprintf(&out, "u%d/%d ", c, n)
			} else {
				out.WriteString("u- ")
			}
		case 3:
			fmt.Fprintf(&out, "B%t ", r.UnreadByte() == nil)
		case 4:
			fmt.Fprintf(&out, "U%t ", before == 2 && r.UnreadRune() == nil)
		case 5, 6:
			if line, _ := r.ReadBytes(byte(arg)); len(line) > 0 {
				fmt.Fprintf(&out, "%c%x ", "ls"[op-5], line)
			} else {
				fmt.Fprintf(&out, "%c- ", "ls"[op-5])
			}
		default:
			n := 239 - arg
			if arg < 200 {
				n = arg % 50
			} else if arg < 240 {
				n = 4096 - (arg-200)*5
			}

			if p, err := r.Peek(n); err == nil || err == io.EOF {
				fmt.Fprintf(&out, "p%x ", p)
			} else {
				out.WriteString("p! ")
			}
		}
	}

	return out.String()
}

// FuzzReader holds bufio's Reader to Go's on any sequence of its reads,
// peeks and unreads over any input read in any pieces: each gives the
// bytes Go's gives, a Peek reads none, UnreadByte puts a byte back
// where Go's does and nowhere else, and UnreadRune a rune only straight
// after the ReadRune that read it.
func FuzzReader(f *testing.F) {
	type seed struct{ data, sizes, ops string }
	long := strings.Repeat("0123456789", 500) // a line past the buffer's 4096 bytes
	for _, s := range []seed{
		{"abc\ndef", "", "\x01\x00\x03\x00\x03\x00\x06\x0a\x03\x00\x00\x02\x02\x00\x04\x00\x03\x00"},
		{"x", "\x01", "\x01\x00\x01\x00\x03\x00\x01\x00\x00\x05\x06\x0a\x03\x00\x01\x00"},         // an unread after reads that gave nothing
		{"\xc3\xa9!", "\x01", "\x02\x00\x07\xf0\x04\x00\x02\x00\x01\x00\x01\x00\x04\x00\x03\x00"}, // a Peek refused for its count, then the unreads
		{long + "\n" + long, "\xff\x07", "\x07\xc8\x05\x0a\x03\x00\x00\xd2\x03\x00\x06\x39\x02\x00\x04\x00\x07\x0a"},
		{"\xe4\xb8\x96\xe4\xb8", "\x02\x01", "\x02\x00\x02\x00\x04\x00\x02\x00\x02\x00\x03\x00\x01\x00"},
		{"\xc3\xa9ab", "", "\x02\x00\x08\x00\x04\x00\x01\x00\x02\x00\x02\x00\x03\x00\x01\x00"}, // a rune, a Read, the unreads; then a ReadRune at the end
		{"\xe4", "0", "802010"}, // a rune cut short at the end, a line read that finds nothing, then UnreadRune, which Go lets through
	} {
		f.Add([]byte(s.data), []byte(s.sizes), []byte(s.ops))
	}

	f.Fuzz(func(t *testing.T, data, sizes, ops []byte) {
		if len(data) > 1<<15 || len(sizes) > 255 || len(ops) > 1<<10 {
			return
		}

		payload := append([]byte{byte(len(sizes))}, sizes...)
		payload = append(payload, byte(len(ops)>>8), byte(len(ops)))
		payload = append(append(payload, ops...), data...)
		if got, want := ask(t, 'r', string(payload)), goReads(data, sizes, ops); got != want {
			t.Errorf("the Reader of %q, read in pieces of %v, asked %q:\ngot  %.600s\nwant %.600s", data, sizes, ops, got, want)
		}
	})
}

// FuzzPath holds package path to Go's on any string, a path or not:
// Clean, Dir, Base, Ext, Split, IsAbs and Join each give what Go's
// gives, byte for byte.
func FuzzPath(f *testing.F) {
	for _, s := range []string{
		"", ".", "..", "/", "//", "a", "a/", "/a", "a/b/c.txt", "a//b/./c/../d/", "../../a", "/../a", "a/..", "a/../..",
		"./a", "..a/b", "a/b/..", "/a/b/../../..", "a.b/c", "a/b.c/", ".hidden", "x/.y.tar.gz", "/usr/local//lib/./snello/../snello/std/path.snello/",
		"\x00/\xff/..", "a/./../b", "...", ".../.", "a/.../b",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, p string) {
		if len(p) > 1<<12 {
			return
		}

		dir, file := path.Split(p)
		half := len(p) / 2
		want := fmt.Sprintf("%x %x %x %x %x %x %t %x", path.Clean(p), path.Dir(p), path.Base(p), path.Ext(p), dir, file, path.IsAbs(p), path.Join(p[:half], p[half:]))
		if got := ask(t, 'p', p); got != want {
			t.Errorf("the path %q:\ngot  %s\nwant %s", p, got, want)
		}
	})
}

// TestBufferQueue holds a bytes.Buffer used as a queue to a cost that
// does not grow with what it holds: a record read and a record written,
// a hundred thousand times, behind a backlog of 8 MiB that fills the
// slice. A Buffer that moved the backlog to make room for each record
// would move 800 GB.
func TestBufferQueue(t *testing.T) {
	ask(t, 'i', "0") // the answerer, built and started
	start := time.Now()
	if got := ask(t, 'k', ""); got != "8388608" {
		t.Errorf("the queue holds %s bytes at the end, want 8388608", got)
	}

	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("100,000 records through a queue of 8 MiB took %v; a Buffer that moves only what it must takes milliseconds", took)
	}
}

// wellFormed reports whether s is an integer in the syntax ParseInt
// reads with the base read from the text, whatever its size: Go's big
// integers read the same syntax and hold any.
func wellFormed(s string) bool {
	_, ok := new(big.Int).SetString(s, 0)
	return ok
}

// FuzzAtoi holds Atoi, and ParseInt with the base read from the text,
// to Go's strconv on any text, but for text that is no number and
// starts with digits past the largest integer: Go reports the range
// as soon as the digits pass it, and Snello the syntax, the range
// being a number's.
func FuzzAtoi(f *testing.F) {
	for _, s := range []string{
		"", "0", "-0", "+0", "42", "-7", "+", "-", "4x", " 1", "1 ", "1_0", "9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
		"99999999999999999999999999", "9270000000000000000A", "99999999999999999999999999x", "0x1F", "0X_1f", "0x", "0b101", "0b2", "0o17", "0755", "08", "1_000", "1__0", "_1", "1_", "-0x8000000000000000", "0x8000000000000000", "0_7", "00", "0x_",
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		if !short(s) {
			return
		}

		ten, any := "", ""
		if v, err := strconv.Atoi(s); err != nil {
			ten = reasonOf(err)
			if strings.Trim(strings.TrimLeft(s, "+-"), "0123456789") != "" || len(s)-len(strings.TrimLeft(s, "+-")) > 1 {
				ten = "syntax"
			}
		} else {
			ten = strconv.Itoa(v)
		}

		if v, err := strconv.ParseInt(s, 0, 64); err != nil {
			any = reasonOf(err)
			if !wellFormed(s) {
				any = "syntax"
			}
		} else {
			any = strconv.FormatInt(v, 10)
		}

		if got, want := ask(t, 'i', s), ten+" "+any; got != want {
			t.Errorf("Atoi and ParseInt of %q: got %s, want %s", s, got, want)
		}
	})
}

// FuzzUnquote holds Unquote to Go's strconv on any text, but for the
// empty character literal, which Go takes for the empty string and
// Snello refuses, as its own scanner does.
func FuzzUnquote(f *testing.F) {
	for _, s := range []string{
		"", `"`, `""`, `"a"`, `"a\tb\n"`, `"\u00e9\U0001F642\x41\101"`, `"\q"`, `"\x4"`, `"\ud800"`, `"\U00110000"`, `"\400"`, `"\'"`, `"\""`, "\"a\nb\"", "\"\xff\"", `"a"b"`, `"a`, `a"`,
		"`raw`", "`a\rb`", "`a`b`", "`", "``", `'x'`, `'\''`, `'\"'`, `'"'`, `''`, `'ab'`, `'\n'`, "'\xff'", "'é'", `'\u00e9'`, `'`, `x`,
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		if !short(s) {
			return
		}

		want := "syntax"
		if text, err := strconv.Unquote(s); err == nil && s != "''" {
			want = "ok " + hex.EncodeToString([]byte(text))
		}

		if got := ask(t, 'q', s); got != want {
			t.Errorf("Unquote of %q: got %s, want %s", s, got, want)
		}
	})
}

// TestUnquoteCorpus holds Unquote to Go's strconv.Unquote on literals of
// the three kinds, well formed and not, made from pieces that meet
// every rule of the syntax and changed a byte at a time, the one text
// they differ on being the empty character literal, which Go takes for
// the empty string. The fuzz test above explores from its seeds; this
// corpus is the same on every run.
func TestUnquoteCorpus(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	pieces := []string{
		"a", "b", "\\", "\"", "'", "`", "\n", "\r", "\t", "x", "u", "U", "0", "1", "7", "8", "f", "F", "g", "\x80", "\xff", "é", "日", "\U0001F600", "\xed\xa0\x80",
		`\n`, `\x41`, `\u00e9`, `\U0001F600`, `\377`, `\400`, `\ud800`, `\U00110000`, `\'`, `\"`, " ", "\x00", "\x7f",
	}
	texts := []string{"", `"`, `""`, "''", "``", "`", "'", `"a`, `a"`, `"a"b"`, "`a`b`", "'ab'", "'\xff'", "\"\xff\"", `'\''`, `'"'`, `"'"`}
	for range 4000 {
		s := ""
		for range r.IntN(8) {
			s += pieces[r.IntN(len(pieces))]
		}

		switch r.IntN(6) {
		case 0:
			s = strconv.Quote(s)
		case 1:
			s = "\"" + s + "\""
		case 2:
			s = "'" + s + "'"
		case 3:
			s = "`" + s + "`"
		case 4:
			s = strconv.QuoteRune(rune(r.IntN(0x11000)))
		}

		texts = append(texts, s)
		if b := []byte(s); len(b) > 0 && r.IntN(3) == 0 {
			b[r.IntN(len(b))] = byte(r.IntN(256))
			texts = append(texts, string(b))
		}
	}

	bad := 0
	for _, s := range texts {
		if !short(s) {
			continue
		}

		want := "syntax"
		if text, err := strconv.Unquote(s); err == nil && s != "''" {
			want = "ok " + hex.EncodeToString([]byte(text))
		}

		if got := ask(t, 'q', s); got != want {
			if bad++; bad <= 10 {
				t.Errorf("Unquote of %q: got %s, want %s", s, got, want)
			}
		}
	}
}

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("cc"); err != nil {
		os.Stderr.WriteString("skipping std tests: no C compiler on the PATH\n")
		os.Exit(0)
	}

	os.Setenv(llvm.VerifyEnv, llvm.VerifyOn) // every module the tests build checked by LLVM's verifier, in this process and in the commands it runs
	code := m.Run()
	if asked.cmd != nil {
		asked.in.Close()
		asked.cmd.Wait()
	}

	if asked.dir != "" {
		os.RemoveAll(asked.dir)
	}

	os.Exit(code)
}

// ucd holds the files of Unicode's data the conformance tests read.
var ucd = filepath.Join("..", "resources", "ucd", "18.0.0")

// normAnswers builds normProbe and returns its answers to input, a line
// each.
func normAnswers(t *testing.T, input string) []string {
	t.Helper()
	return answers(t, buildProgram(t, t.TempDir(), "norm", normProbe, false), input)
}

// answers runs the binary bin on input, under the command runner when
// one is given, and returns what it printed, a line each.
func answers(t *testing.T, bin, input string, runner ...string) []string {
	t.Helper()
	command := append(slices.Clone(runner), bin)
	cmd := testproc.Command(command[0], command[1:]...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the probe: %v", err)
	}

	text := strings.TrimSuffix(string(out), "\n")
	if text == "" {
		return nil
	}

	return strings.Split(text, "\n")
}

// codes reads a sequence of hexadecimal code points.
func codes(t *testing.T, s string) []rune {
	t.Helper()
	var out []rune
	for f := range strings.FieldsSeq(s) {
		n, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			t.Fatalf("bad code point %q", f)
		}

		out = append(out, rune(n))
	}

	return out
}

// hexText writes runes as the probe reads and writes them.
func hexText(rs []rune) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("%04X", r)
	}

	return strings.Join(parts, " ")
}

// TestNormalization checks the four forms against every line of
// NormalizationTest.txt, with the columns its header prescribes: for
// c1 to c5, NFC gives c2 of the first three and c4 of the last two,
// NFD c3 and c5, NFKC c4 and NFKD c5; and checks that every code point
// the file's Part 1 does not list is in every form already.
func TestNormalization(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(ucd, "NormalizationTest.txt"))
	if err != nil {
		t.Fatal(err)
	}

	var input strings.Builder
	var cases [][5][]rune
	listed := map[rune]bool{}
	part := ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "@Part") {
			part = strings.Fields(line)[0]
			continue
		}

		line, _, _ = strings.Cut(line, "#")
		f := strings.Split(line, ";")
		if len(f) < 6 {
			continue
		}

		var c [5][]rune
		for i := range c {
			c[i] = codes(t, f[i])
		}

		if part == "@Part1" {
			listed[c[0][0]] = true
		}

		cases = append(cases, c)
		for i := range c {
			fmt.Fprintf(&input, "norm %s\n", hexText(c[i]))
		}
	}

	var rest []rune
	for r := rune(0); r <= 0x10FFFF; r++ {
		if !listed[r] && (r < 0xD800 || r > 0xDFFF) {
			rest = append(rest, r)
		}
	}

	for i := 0; i < len(rest); i += 200 {
		fmt.Fprintf(&input, "self %s\n", hexText(rest[i:min(i+200, len(rest))]))
	}

	got := normAnswers(t, input.String())
	if len(got) < 5*len(cases) {
		t.Fatalf("the probe answered %d lines for %d cases", len(got), 5*len(cases))
	}

	forms := []string{"NFC", "NFD", "NFKC", "NFKD"}
	failures := 0
	for k, c := range cases {
		for col := 0; col < 5; col++ {
			want := [4][]rune{c[1], c[2], c[3], c[4]} // NFC, NFD, NFKC, NFKD of c1, c2, c3
			if col >= 3 {
				want = [4][]rune{c[3], c[4], c[3], c[4]}
			}

			parts := strings.Split(got[5*k+col], ";")
			for f := range forms {
				if parts[f] != hexText(want[f]) {
					failures++
					if failures <= 10 {
						t.Errorf("%s(%s), column %d: got %s, want %s", forms[f], hexText(c[col]), col+1, parts[f], hexText(want[f]))
					}
				}
			}
		}
	}

	forms4 := []string{"NFC", "NFD", "NFKC", "NFKD"}
	for _, line := range got[5*len(cases):] {
		failures++
		if failures <= 20 {
			code, form, _ := strings.Cut(line, " ")
			f, _ := strconv.Atoi(form)
			t.Errorf("U+%s, which Part 1 does not list, is not in %s", code, forms4[min(max(f, 0), 3)])
		}
	}

	if failures > 0 {
		t.Fatalf("%d failures", failures)
	}
}

// TestQuickCheck checks that IsNormalString, which answers from the
// quick-check values and goes on to normalize only for their maybe,
// agrees with normalizing and comparing: for every code point alone and
// for every string of NormalizationTest.txt, in all four forms.
func TestQuickCheck(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(ucd, "NormalizationTest.txt"))
	if err != nil {
		t.Fatal(err)
	}

	var input strings.Builder
	cases := 0
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Split(line, ";")
		if len(f) < 6 {
			continue
		}

		for i := 0; i < 5; i++ {
			fmt.Fprintf(&input, "agree %s\n", hexText(codes(t, f[i])))
			cases++
		}
	}

	var all []rune
	for r := rune(0); r <= 0x10FFFF; r++ {
		if r < 0xD800 || r > 0xDFFF {
			all = append(all, r)
		}
	}

	for i := 0; i < len(all); i += 200 {
		fmt.Fprintf(&input, "agreeEach %s\n", hexText(all[i:min(i+200, len(all))]))
	}

	got := normAnswers(t, input.String())
	failures := 0
	for i, line := range got {
		if i < cases && strings.TrimSpace(line) == "" {
			continue
		}

		failures++
		if failures <= 10 {
			t.Errorf("the quick check disagrees with normalizing: line %d: %q", i+1, line)
		}
	}

	if failures > 0 {
		t.Fatalf("%d disagreements", failures)
	}
}

// TestNormalizationLinear normalizes a letter and 200,000 marks of two
// classes, alternating, which a naive canonical order sorts in time in
// the square of the run, under a bound the counting sort meets with
// room to spare.
func TestNormalizationLinear(t *testing.T) {
	bin := buildProgram(t, t.TempDir(), "norm", normProbe, false)
	start := time.Now()
	got := answers(t, bin, "marks 30D40\n") // 200,000
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("200,000 marks took %v; a linear algorithm takes milliseconds", took)
	}

	if len(got) != 1 {
		t.Errorf("the probe answered %q, want one length", got)
	}
}

// TestEqualIgnoreCase checks EqualIgnoreCase against CaseFolding.txt's
// full folding, statuses C and F: every rune with an entry equal to its
// folding, and every rune with an upper case in UnicodeData.txt equal to
// it exactly when the two fold alike; and three cases besides: A and b
// are not equal, ss and ß are by the full folding, and ß is not s.
func TestEqualIgnoreCase(t *testing.T) {
	read := func(file string) [][]string {
		data, err := os.ReadFile(filepath.Join(ucd, file))
		if err != nil {
			t.Fatal(err)
		}

		var lines [][]string
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			f := strings.Split(line, ";")
			if len(f) < 3 {
				continue
			}

			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}

			lines = append(lines, f)
		}

		return lines
	}

	full := map[rune][]rune{}
	for _, f := range read("CaseFolding.txt") {
		if f[1] == "C" || f[1] == "F" {
			full[codes(t, f[0])[0]] = codes(t, f[2])
		}
	}

	foldOf := func(r rune) string { // the full folding, C and F: a rune with no entry folds to itself
		if m, ok := full[r]; ok {
			return hexText(m)
		}

		return hexText([]rune{r})
	}

	var folds [][2][]rune
	var equal []bool
	for r, m := range full {
		folds = append(folds, [2][]rune{{r}, m})
		equal = append(equal, true)
	}

	for _, f := range read("UnicodeData.txt") {
		if len(f) > 12 && f[12] != "" && f[2] != "Cs" { // a rune and its upper case are equal when their foldings are, not always: dotless i folds to itself
			r, upper := codes(t, f[0])[0], codes(t, f[12])[0]
			if upper != r {
				folds = append(folds, [2][]rune{{r}, {upper}})
				equal = append(equal, foldOf(r) == foldOf(upper))
			}
		}
	}

	var input strings.Builder
	for _, f := range folds {
		fmt.Fprintf(&input, "fold %X %s %s\n", len(f[0]), hexText(f[0]), hexText(f[1]))
	}

	input.WriteString("fold 1 0041 0062\nfold 2 0073 0073 00DF\nfold 1 00DF 0073\n")
	got := answers(t, buildProgram(t, t.TempDir(), "fold", foldProbe, false), input.String())
	if len(got) != len(folds)+3 {
		t.Fatalf("the probe answered %d lines, want %d", len(got), len(folds)+3)
	}

	failures := 0
	for i, f := range folds {
		if want := map[bool]string{false: "0", true: "1"}[equal[i]]; got[i] != want {
			failures++
			if failures <= 10 {
				t.Errorf("EqualIgnoreCase(%s, %s): got %s, want %s", hexText(f[0]), hexText(f[1]), got[i], want)
			}
		}
	}

	if tail := got[len(folds):]; strings.Join(tail, " ") != "0 1 0" {
		t.Errorf("EqualIgnoreCase of A and b, ss and ß, ß and s: got %v, want 0 1 0", tail)
	}

	if failures > 0 {
		t.Fatalf("%d failures", failures)
	}
}

// TestTitleCase checks ToTitle of every code point UnicodeData.txt lists,
// but a surrogate, alone: a word of one rune, so its title case
// mapping, the one of SpecialCasing.txt that holds in every language,
// else the simple one, the title field, or the upper case one when that
// is empty; and for a rune that starts no word, its lower case, which
// is itself or its title case for every one of them the file lists.
func TestTitleCase(t *testing.T) {
	read := func(file string) [][]string {
		data, err := os.ReadFile(filepath.Join(ucd, file))
		if err != nil {
			t.Fatal(err)
		}

		var lines [][]string
		for _, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			f := strings.Split(line, ";")
			if len(f) < 3 {
				continue
			}

			for i := range f {
				f[i] = strings.TrimSpace(f[i])
			}

			lines = append(lines, f)
		}

		return lines
	}

	special := map[rune][]rune{}
	for _, f := range read("SpecialCasing.txt") {
		if len(f) >= 5 && f[4] == "" {
			special[codes(t, f[0])[0]] = codes(t, f[2])
		}
	}

	var runes []rune
	var wants []string
	var input strings.Builder
	for _, f := range read("UnicodeData.txt") {
		if len(f) < 15 || f[2] == "Cs" || strings.HasSuffix(f[1], "First>") || strings.HasSuffix(f[1], "Last>") {
			continue
		}

		r := codes(t, f[0])[0]
		want := []rune{r}
		if f[14] != "" {
			want = codes(t, f[14])
		} else if f[12] != "" {
			want = codes(t, f[12]) // a title mapping left empty is the upper case one
		}

		if m, ok := special[r]; ok {
			want = m
		}

		runes = append(runes, r)
		wants = append(wants, hexText(want))
		fmt.Fprintf(&input, "title %04X\n", r)
	}

	got := answers(t, buildProgram(t, t.TempDir(), "title", titleProbe, false), input.String())
	if len(got) != len(runes) {
		t.Fatalf("the probe answered %d lines for %d runes", len(got), len(runes))
	}

	failures := 0
	for i, r := range runes {
		if got[i] != wants[i] {
			failures++
			if failures <= 10 {
				t.Errorf("ToTitle of %04X: got %s, want %s", r, got[i], wants[i])
			}
		}
	}

	if failures > 0 {
		t.Fatalf("%d failures", failures)
	}
}

// TestSegmentation checks the boundaries of grapheme clusters, words and
// sentences against every line of GraphemeBreakTest.txt,
// WordBreakTest.txt and SentenceBreakTest.txt: code points with ÷ where
// a boundary is and × where none is.
func TestSegmentation(t *testing.T) {
	bin := buildProgram(t, t.TempDir(), "segment", segmentProbe, false)
	for _, tt := range []struct{ kind, file string }{
		{"grapheme", "GraphemeBreakTest.txt"},
		{"word", "WordBreakTest.txt"},
		{"sentence", "SentenceBreakTest.txt"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(ucd, tt.file))
			if err != nil {
				t.Fatal(err)
			}

			var input strings.Builder
			var wants, texts []string
			for _, line := range strings.Split(string(data), "\n") {
				line, _, _ = strings.Cut(line, "#")
				if strings.TrimSpace(line) == "" {
					continue
				}

				var rs []rune
				offsets := []string{}
				size := 0
				for f := range strings.FieldsSeq(line) {
					switch f {
					case "÷":
						offsets = append(offsets, strconv.Itoa(size))
					case "×":
					default:
						r := codes(t, f)[0]
						rs = append(rs, r)
						size += len(string(r))
					}
				}

				wants = append(wants, strings.Join(offsets, " "))
				texts = append(texts, line)
				fmt.Fprintf(&input, "%s %s\n", tt.kind, hexText(rs))
			}

			got := answers(t, bin, input.String())
			if len(got) != len(wants) {
				t.Fatalf("the probe answered %d lines for %d cases", len(got), len(wants))
			}

			failures := 0
			for i := range wants {
				if got[i] != wants[i] {
					failures++
					if failures <= 10 {
						t.Errorf("%s: got boundaries %s, want %s", strings.TrimSpace(texts[i]), got[i], wants[i])
					}
				}
			}

			if failures > 0 {
				t.Fatalf("%d of %d cases fail", failures, len(wants))
			}
		})
	}
}

// TestSegmentationLinear runs sentence boundaries, whose naive form takes
// time in the square of the input, over 200,000 spaces and over 200,000
// closing marks, where the square would take minutes, under a bound a
// linear algorithm meets with room to spare.
func TestSegmentationLinear(t *testing.T) {
	bin := buildProgram(t, t.TempDir(), "segment", segmentProbe, false)
	for _, mode := range []string{"spaces", "closes"} {
		start := time.Now()
		got := answers(t, bin, mode+"\n")
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: 200,000 runes took %v; a linear algorithm takes milliseconds", mode, took)
		}

		if len(got) != 1 {
			t.Errorf("%s: the probe answered %q, want one count", mode, got)
		}
	}
}

// TestSegmentProperties holds unicode/segment's numbers for the break
// properties to the runtime's: each constant, gcbX, wbX, sbX and incbX,
// the value of SN_GCB_X, SN_WB_X, SN_SB_X and SN_INCB_X in internal.h,
// whose enums number them in order, an underscore in a name dropped.
func TestSegmentProperties(t *testing.T) {
	header, err := os.ReadFile(filepath.Join("..", "runtime", "c", "internal.h"))
	if err != nil {
		t.Fatal(err)
	}

	src, err := os.ReadFile(filepath.Join("unicode", "segment", "segment.snello"))
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]int{}
	for _, block := range regexp.MustCompile(`enum \{([^}]*)\}`).FindAllStringSubmatch(string(header), -1) {
		for i, name := range regexp.MustCompile(`SN_(GCB|WB|SB|INCB)_(\w+)`).FindAllStringSubmatch(block[1], -1) {
			want[strings.ToLower(name[1])+strings.ReplaceAll(name[2], "_", "")] = i
		}
	}

	consts := regexp.MustCompile(`(?m)^const ((?:gcb|wb|sb|incb)[A-Z]\w*) int = (\d+)$`).FindAllStringSubmatch(string(src), -1)
	if len(consts) != len(want) {
		t.Errorf("segment declares %d property constants, the runtime's header %d", len(consts), len(want))
	}

	for _, c := range consts {
		n, _ := strconv.Atoi(c[2])
		if v, ok := want[c[1]]; !ok || v != n {
			t.Errorf("%s is %d in segment, %d (known %v) in the runtime's header", c[1], n, v, ok)
		}
	}
}

// TestParseFloat holds strconv's float readers to Go's strconv on the
// texts of floatTexts, through floatProbe: the same texts are numbers,
// the same are past the largest float, and every other reads as the
// same bits, as a double and as a float.
func TestParseFloat(t *testing.T) {
	code := func(err error) int {
		switch {
		case err == nil:
			return 0
		case err.(*strconv.NumError).Err == strconv.ErrRange:
			return 2
		}

		return 1
	}

	texts := floatTexts()
	got := answers(t, buildProgram(t, t.TempDir(), "float", floatProbe, false), strings.Join(texts, "\n")+"\n")
	if len(got) != len(texts) {
		t.Fatalf("the probe answered %d of %d texts", len(got), len(texts))
	}

	bad := 0
	for i, s := range texts {
		d, errD := strconv.ParseFloat(s, 64)
		f, errF := strconv.ParseFloat(s, 32)
		bd, bf := math.Float64bits(d), math.Float32bits(float32(f))
		switch { // a NaN is the one strconv makes, and a text that does not read gives no bits
		case errD != nil:
			bd = 0
		case d != d:
			bd = 0x7ff8000000000001
		}

		switch {
		case errF != nil:
			bf = 0
		case f != f:
			bf = 0x7fc00000
		}

		if want := fmt.Sprintf("%d %016x %d %08x", code(errD), bd, code(errF), bf); got[i] != want {
			if bad++; bad <= 10 {
				t.Errorf("%.120q: got %s, want %s", s, got[i], want)
			}
		}
	}
}

// floatTexts writes texts for the float readers: the numbers of Go's
// own tests, then for doubles and floats of every magnitude, the
// subnormals among them, the text in the shortest form, with an
// exponent and digits to spare, in hexadecimal and as a fraction; the
// point halfway to the next one written out in full, which a reader
// must round to the even side, with a digit added, taken away and
// changed after it, which it must not, the digit added standing past
// the eight hundredth too, further than the exact reading keeps
// digits; and texts changed a byte at a time, most of them no number.
func floatTexts() []string {
	r := rand.New(rand.NewPCG(1, 2))
	texts := []string{
		"", "0", "-0", "+1", "1.5", "-2e3", "1e400", "-1e400", "1e-400", ".5", "5.", ".", "e1", "1e", "1e+", "1_000.5", "1__0", "_1", "1_", "0x1p-2", "0X1.8p1", "0x1", "0x_1p0", "0x1p", "0x.p1",
		"inf", "+Infinity", "-INF", "infinit", "infinityx", "nan", "NaN", "+nan", "-nan", "nan(1)", " 1", "1 ", "1.5x", "0b1", "1e1_0", "1e_10", "1e99999999999999999999", "1e-99999999999999999999",
		"0.000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001e100", "100000000000000000000000000000000000000000000000000000000000000000000000000000e-70",
		"0x1.fffffffffffff7fffp1023", "0x1.fffffffffffff8p1023", "0x0.0000000000001p-1022", "0x1p-1075", "0x1.00000000000008p0", "0x1.000001p0", "0x1.0000010000000000000001p0", "0x8p-1078",
		"4.9e-324", "2.4703282292062327e-324", "2.4703282292062328e-324", "1.7976931348623158e308", "1.7976931348623159e308", "3.4028235e38", "3.4028236e38", "1.401298464324817e-45", "7e-46",
	}

	for i := 0; i < 12000; i++ {
		var v float64
		switch r.IntN(4) {
		case 0:
			v = math.Float64frombits(r.Uint64())
		case 1:
			v = math.Float64frombits(r.Uint64() & (1<<52 - 1)) // a subnormal
		case 2:
			v = float64(math.Float32frombits(r.Uint32()))
		default:
			v = math.Ldexp(float64(r.Int64N(1<<53)), r.IntN(200)-100)
		}

		if v != v || math.IsInf(v, 0) {
			continue
		}

		texts = append(texts,
			strconv.FormatFloat(v, 'g', -1, 64), strconv.FormatFloat(v, 'e', r.IntN(40), 64), strconv.FormatFloat(v, 'x', -1, 64), strconv.FormatFloat(v, 'x', r.IntN(20), 64),
			strconv.FormatFloat(float64(float32(v)), 'g', -1, 32))
		if a := math.Abs(v); a > 1e-30 && a < 1e30 {
			texts = append(texts, strconv.FormatFloat(v, 'f', r.IntN(40), 64))
		}

		for _, narrow := range []bool{false, true} {
			above := math.Nextafter(v, math.Inf(1))
			if narrow {
				f := float32(v)
				v, above = float64(f), float64(math.Nextafter32(f, float32(math.Inf(1))))
			}

			if math.IsInf(v, 0) || math.IsInf(above, 0) {
				continue
			}

			half := new(big.Float).SetPrec(2200).SetFloat64(v)
			half.Add(half, new(big.Float).SetPrec(2200).SetFloat64(above))
			half.Quo(half, big.NewFloat(2))
			digits, exp, _ := strings.Cut(half.Text('e', 800), "e")
			digits = strings.TrimRight(digits, "0")
			texts = append(texts, digits+"e"+exp, digits+"1e"+exp, digits+strings.Repeat("0", r.IntN(30))+"1e"+exp)
			if i%16 == 0 {
				texts = append(texts, digits+strings.Repeat("0", 830-len(digits))+"1e"+exp)
			}
			if len(digits) > 3 {
				texts = append(texts, digits[:len(digits)-1]+"e"+exp, digits[:2+r.IntN(len(digits)-2)]+"e"+exp)
			}
		}
	}

	const alphabet = "0123456789.eEpPxX_+-infINFnaNtyY bo"
	for i, n := 0, len(texts); i < n; i += 5 {
		b := []byte(texts[i])
		if len(b) == 0 || len(b) > 60 {
			continue
		}

		for range 3 {
			c := append([]byte(nil), b...)
			switch r.IntN(3) {
			case 0:
				c[r.IntN(len(c))] = alphabet[r.IntN(len(alphabet))]
			case 1:
				j := r.IntN(len(c) + 1)
				c = append(c[:j], append([]byte{alphabet[r.IntN(len(alphabet))]}, c[j:]...)...)
			default:
				j := r.IntN(len(c))
				c = append(c[:j], c[j+1:]...)
			}

			texts = append(texts, string(c))
		}
	}

	return texts
}

// The formats TestNumberVerbs prints each value with: an integer as
// the signed and the unsigned type it is, a float, and a float past its
// last digit, to precisions that ask for every digit and more.
var (
	intVerbs   = []string{"%d %x %X %o %b %08d %.5d %-6d|", "%d %x %X %o %b %020d %.25d", "%08x %012o %010b %08X|"}
	uintVerbs  = []string{"%d %x %X %o %b %020d %.25d"}
	floatVerbs = []string{"%e %.0e %.3e %.17e %.24e", "%g %.1g %.5g %.17g", "%f %.0f %.2f %.9f %.20f", "%012.3f %012.3e %v %10.4f %-10.2f|"}
	edgeVerbs  = []string{"%.60f %.400f %.1073f", "%.1074f %.1075f %.1100f", "%.5000f", "%.60e %.400e %.1100e", "%.60g %.400g %.1100g"}
)

// TestNumberVerbs prints numbers through a program's fmt.Printf, which
// the compiler lowers to strconv's Snello, as Go's fmt prints them: an
// integer in every base and a width and precision, a float in every
// layout to a precision and a width, the zero flag among them, the
// infinities and NaN, the digits of a float to its last one that is not
// zero and past it, a character, valid or not, and the bytes of a string
// in hexadecimal; the program is built in both builds.
func TestNumberVerbs(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	ints := []uint64{0, 1, 9, 10, 35, 36, 99, 100, 255, 1 << 31, 1<<63 - 1, 1 << 63, 1<<64 - 1}
	for range 300 {
		ints = append(ints, r.Uint64()>>r.IntN(64))
	}

	floats := []float64{0, math.Copysign(0, -1), 1, -1, 0.1, 2.5, 3.5, 9.9996, 0.5, 1.5, 1e21, 1e22, 1e-7, 1e100, 1e-310, 5e-324, math.MaxFloat64, 1.0 / 3, 0.999, 9.5e-10, math.Inf(1), math.Inf(-1), math.NaN()}
	for range 300 {
		floats = append(floats, math.Float64frombits(r.Uint64()), math.Ldexp(r.Float64(), r.IntN(120)-60))
	}

	edges := []float64{5e-324, 1.5, math.MaxFloat64, 1.0 / 3, 0.5, 2.5, 0.999, 9.5e-10, 0, math.Copysign(0, -1), math.Inf(-1), math.NaN()}
	chars := []int64{0x41, 0xE9, 0x1F642, 0x10FFFF, 0x110000, 0xD800, 0xDFFF, 0xD7FF, 0xE000, -1, math.MinInt64, math.MaxInt64, 1<<32 + 0x41}
	texts := []string{"", "hi", "h\u00e9llo", "\x00\xff"}
	texts32 := []float32{0.1, 1e-45, math.MaxFloat32, 16777216, 3.4e-38}
	var src, want strings.Builder
	src.WriteString("package main\n\nimport (\n\t\"fmt\"\n\t\"math\"\n)\n\n")
	table := func(name, typ string, n int, item func(i int) string) {
		fmt.Fprintf(&src, "var %s = [%d]%s{", name, n, typ)
		for i := range n {
			if i > 0 {
				src.WriteString(", ")
			}

			src.WriteString(item(i))
		}

		src.WriteString("}\n")
	}

	table("ints", "u64", len(ints), func(i int) string { return fmt.Sprintf("%#x", ints[i]) })
	table("floats", "u64", len(floats), func(i int) string { return fmt.Sprintf("%#x", math.Float64bits(floats[i])) })
	table("edges", "u64", len(edges), func(i int) string { return fmt.Sprintf("%#x", math.Float64bits(edges[i])) })
	table("chars", "int", len(chars), func(i int) string { return strconv.FormatInt(chars[i], 10) })
	src.WriteString("\nfunc main() {\n\tfor i := 0; i < len(ints); i++ {\n\t\tu := ints[i]\n\t\tn := int(u)\n")
	for _, verb := range intVerbs {
		fmt.Fprintf(&src, "\t\tfmt.Printf(%q, %s)\n", verb+"\n", strings.Repeat("n, ", strings.Count(verb, "%")-1)+"n")
	}

	for _, verb := range uintVerbs {
		fmt.Fprintf(&src, "\t\tfmt.Printf(%q, %s)\n", verb+"\n", strings.Repeat("u, ", strings.Count(verb, "%")-1)+"u")
	}

	src.WriteString("\t}\n\n\tfor i := 0; i < len(floats); i++ {\n\t\tf := math.Float64frombits(floats[i])\n")
	for _, verb := range floatVerbs {
		fmt.Fprintf(&src, "\t\tfmt.Printf(%q, %s)\n", verb+"\n", strings.Repeat("f, ", strings.Count(verb, "%")-1)+"f")
	}

	src.WriteString("\t}\n\n\tfor i := 0; i < len(edges); i++ {\n\t\tf := math.Float64frombits(edges[i])\n")
	for _, verb := range edgeVerbs {
		fmt.Fprintf(&src, "\t\tfmt.Printf(%q, %s)\n", verb+"\n", strings.Repeat("f, ", strings.Count(verb, "%")-1)+"f")
	}

	src.WriteString("\t}\n\n\tfor i := 0; i < len(chars); i++ {\n\t\tfmt.Printf(\"%c|\\n\", chars[i])\n\t}\n\n")
	for _, text := range texts {
		fmt.Fprintf(&src, "\tfmt.Printf(\"%%x %%X %%x\\n\", %s, %s, []byte(%s))\n", strconv.Quote(text), strconv.Quote(text), strconv.Quote(text))
	}

	for _, f := range texts32 {
		fmt.Fprintf(&src, "\tfmt.Println(math.Float32frombits(%#x))\n", math.Float32bits(f))
	}

	src.WriteString("}\n")
	args := func(verb string, v any) []any {
		out := make([]any, strings.Count(verb, "%"))
		for i := range out {
			out[i] = v
		}

		return out
	}

	for _, u := range ints {
		for _, verb := range intVerbs {
			fmt.Fprintf(&want, verb+"\n", args(verb, int64(u))...)
		}

		for _, verb := range uintVerbs {
			fmt.Fprintf(&want, verb+"\n", args(verb, u)...)
		}
	}

	for _, f := range floats {
		for _, verb := range floatVerbs {
			fmt.Fprintf(&want, verb+"\n", args(verb, f)...)
		}
	}

	for _, f := range edges {
		for _, verb := range edgeVerbs {
			fmt.Fprintf(&want, verb+"\n", args(verb, f)...)
		}
	}

	for _, c := range chars {
		ch := rune(0xFFFD)
		if c >= 0 && c <= 0x10FFFF && (c < 0xD800 || c > 0xDFFF) {
			ch = rune(c)
		}

		fmt.Fprintf(&want, "%c|\n", ch)
	}

	for _, text := range texts {
		unquoted, _ := strconv.Unquote(strconv.Quote(text))
		fmt.Fprintf(&want, "%x %X %x\n", unquoted, unquoted, []byte(unquoted))
	}

	for _, f := range texts32 {
		fmt.Fprintln(&want, f)
	}

	wanted := strings.Split(strings.TrimSuffix(want.String(), "\n"), "\n")
	for _, debug := range []bool{false, true} {
		got := answers(t, buildProgram(t, t.TempDir(), "verbs", src.String(), debug), "")
		if len(got) != len(wanted) {
			t.Fatalf("debug %v: the program printed %d lines, want %d", debug, len(got), len(wanted))
		}

		bad := 0
		for i := range wanted {
			if got[i] != wanted[i] {
				if bad++; bad <= 10 {
					t.Errorf("debug %v, line %d: got %.200q, want %.200q", debug, i, got[i], wanted[i])
				}
			}
		}
	}
}

// TestFormatFloat holds strconv's FormatFloat, FormatFloat32 and
// AppendFloat to Go's strconv through formatProbe: the shortest text of
// f64s and f32s of every magnitude, the bottom of a binade, the
// subnormals, the infinities and NaN among them, and the fixed form to
// a precision, past a float's last digit that is not zero and past a
// million digits.
func TestFormatFloat(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	floats := []float64{0, math.Copysign(0, -1), 1, -1, 0.1, 0.3, 2.5, 3.5, 9.9996, 1e21, 1e22, 1e23, 1e-7, 1e-5, 1e6, 123456, 1e100, 1e-310, 5e-324, math.MaxFloat64, math.SmallestNonzeroFloat64, 0x1p-1022, 0x1p52, 0x1p53 + 2, math.Inf(1), math.Inf(-1), math.NaN()}
	for range 3000 {
		floats = append(floats, math.Float64frombits(r.Uint64()), math.Ldexp(r.Float64(), r.IntN(120)-60), float64(r.Int64N(1<<53)))
	}

	f32s := []float32{0, 1, 0.1, 16777216, 1e-45, math.MaxFloat32, math.SmallestNonzeroFloat32, 0x1p-126, float32(math.Inf(1)), float32(math.NaN())}
	for range 3000 {
		f32s = append(f32s, math.Float32frombits(r.Uint32()), float32(math.Ldexp(r.Float64(), r.IntN(60)-30)))
	}

	var lines, want []string
	ask := func(bits uint64, prec int, form, text string) {
		lines = append(lines, strconv.FormatUint(bits, 16)+" "+strconv.Itoa(prec)+" "+form)
		want = append(want, text+" p"+text)
	}

	for _, v := range floats {
		ask(math.Float64bits(v), 0, "s", strconv.FormatFloat(v, 'g', -1, 64))
		prec := r.IntN(25)
		ask(math.Float64bits(v), prec, "f", strconv.FormatFloat(v, 'f', prec, 64))
	}

	for _, v := range f32s {
		ask(uint64(math.Float32bits(v)), 0, "h", strconv.FormatFloat(float64(v), 'g', -1, 32))
	}

	for _, v := range []float64{5e-324, 1.5, math.MaxFloat64, 1.0 / 3, 0.5, 2.5, 0.999, 9.5e-10, math.Inf(-1), math.NaN(), 0, math.Copysign(0, -1)} { // past an f64's last digit
		for _, prec := range []int{0, 1, 9, 16, 17, 18, 60, 400, 1073, 1074, 1075, 1100, 5000, 1000001} {
			ask(math.Float64bits(v), prec, "f", strconv.FormatFloat(v, 'f', prec, 64))
			ask(math.Float64bits(-v), prec, "f", strconv.FormatFloat(-v, 'f', prec, 64))
		}
	}

	got := answers(t, buildProgram(t, t.TempDir(), "floats", formatProbe, false), strings.Join(lines, "\n")+"\n")
	if len(got) != len(want) {
		t.Fatalf("the probe answered %d of %d floats", len(got), len(want))
	}

	bad := 0
	for i := range want {
		if got[i] != want[i] {
			if bad++; bad <= 10 {
				t.Errorf("%s: got %.200q, want %.200q", lines[i], got[i], want[i])
			}
		}
	}
}

// TestFormatInt holds strconv's writing of integers to Go's strconv in
// every base from 2 to 36, through intProbe: the largest u64, the
// smallest int, every power of the base and one below it, and numbers of
// every length, positive and negated, written alone and after a prefix.
func TestFormatInt(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var lines, want []string
	for base := 2; base <= 36; base++ {
		us := []uint64{0, 1, 9, 10, 99, 100, 1<<63 - 1, 1 << 63, 1<<64 - 1}
		for p := uint64(1); p < 1<<63/uint64(base); p *= uint64(base) {
			us = append(us, p, p-1, p*uint64(base)-1)
		}

		for range 40 {
			us = append(us, r.Uint64()>>r.IntN(64))
		}

		for _, u := range us {
			lines = append(lines, strconv.FormatUint(u, 16)+" "+strconv.Itoa(base))
			neg := strconv.FormatInt(-int64(u), base)
			want = append(want, strconv.FormatUint(u, base)+" "+neg+" p"+strconv.FormatUint(u, base)+neg)
		}
	}

	got := answers(t, buildProgram(t, t.TempDir(), "ints", intProbe, false), strings.Join(lines, "\n")+"\n")
	if len(got) != len(want) {
		t.Fatalf("the probe answered %d of %d numbers", len(got), len(want))
	}

	bad := 0
	for i := range want {
		if got[i] != want[i] {
			if bad++; bad <= 10 {
				t.Errorf("%s: got %q, want %q", lines[i], got[i], want[i])
			}
		}
	}
}

// TestCRC32Tables holds the tables mkcrc32.go writes into hash/crc32 to
// the definition, by this repository's Go: each slicing-by-8 table's
// entry the CRC of its byte followed by the table's count of zero
// bytes, and each join table's entry the CRC of its run of zero bytes
// from its byte in its place in a word, all uninverted. The portable
// path a processor without CRC instructions takes, and the joins of
// three chains, read them.
func TestCRC32Tables(t *testing.T) {
	src, err := fs.ReadFile(std.Sources, "hash/crc32/tables.snello")
	if err != nil {
		t.Fatal(err)
	}

	uninverted := func(table *crc32.Table, crc uint32, data []byte) uint32 {
		return ^crc32.Update(^crc, table, data)
	}

	ieee, castagnoli := crc32.MakeTable(crc32.IEEE), crc32.MakeTable(crc32.Castagnoli)
	for _, c := range []struct {
		name  string
		table *crc32.Table
		zeros int // the run of zero bytes of a join, or none for slicing-by-8's tables
	}{
		{"ieeeSlicing", ieee, 0}, {"castagnoliSlicing", castagnoli, 0},
		{"ieeeShortJoin", ieee, 168}, {"ieeeLongJoin", ieee, 1344},
		{"castagnoliShortJoin", castagnoli, 168}, {"castagnoliLongJoin", castagnoli, 1344},
	} {
		body := regexp.MustCompile(`(?s)var ` + c.name + ` = \[\d+\]u32\{(.*?)\n\}`).FindSubmatch(src)
		if body == nil {
			t.Fatalf("%s is not in tables.snello", c.name)
		}

		words := regexp.MustCompile(`0x[0-9a-f]{8}`).FindAll(body[1], -1)
		for at, word := range words {
			got, _ := strconv.ParseUint(string(word[2:]), 16, 32)
			var want uint32
			if c.zeros == 0 {
				want = uninverted(c.table, 0, append([]byte{byte(at % 256)}, make([]byte, at/256)...))
			} else {
				want = uninverted(c.table, uint32(at%256)<<(8*(at/256)), make([]byte, c.zeros))
			}

			if uint32(got) != want {
				t.Fatalf("%s[%d] = %#x, want %#x", c.name, at, got, want)
			}
		}

		want := 1024 // four places of 256 bytes
		if c.zeros == 0 {
			want = 2048 // eight tables of 256 bytes
		}

		if len(words) != want {
			t.Errorf("%s has %d words, want %d", c.name, len(words), want)
		}
	}
}

// kind returns the first word of the case's line.
func (c cryptoCase) kind() string {
	kind, _, _ := strings.Cut(c.line, " ")
	return kind
}

// cryptoExamples holds a case of each kind that a standard gives: FIPS 197,
// appendix B, whose decryption is Go's; the second of the GCM
// specification's; and the digests of the message abc, which FIPS 180-4
// and FIPS 202 give; and the checksums of the digits 1 to 9, by which the
// two CRCs are told from others, and of the digits many times over, which
// are Go's.
var cryptoExamples = []cryptoCase{
	{"aes 2b7e151628aed2a6abf7158809cf4f3c 3243f6a8885a308d313198a2e0370734", "3925841d02dc09fbdc118597196a0b32 " + openedAES("2b7e151628aed2a6abf7158809cf4f3c", "3243f6a8885a308d313198a2e0370734")},
	{"gcm 00000000000000000000000000000000 000000000000000000000000 00000000000000000000000000000000", "0388dace60b6a392f328c2b971b2fe78ab6e47d42cec13bdf53a67b21257bddf"},
	{"sha256 616263", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"},
	{"sha512 616263", "ddaf35a193617abacc417349ae20413112e6fa4e89a97ea20a9eeee64b55d39a2192992a274fc1a836ba3c23a3feebbd454d4423643ce80e2a9ac94fa54ca49f"},
	{"sha3 616263", "3a985da74fe225b2045c172d6bd390bd855f086e3e9d525b46bfe24511431532"},
	{"crc32 313233343536373839", "cbf43926 e3069283"},
	checksums([]byte(strings.Repeat("123456789", 16))), // long enough for the folding by carry-less multiplication
}

// openedAES returns the block decrypted under key by Go's crypto/aes, all
// in hexadecimal.
func openedAES(key, block string) string {
	keyBytes, _ := hex.DecodeString(key)
	opened, _ := hex.DecodeString(block)
	c, err := aes.NewCipher(keyBytes)
	if err != nil {
		panic(err)
	}

	c.Decrypt(opened, opened)
	return hex.EncodeToString(opened)
}

// cryptoCases returns the standards' examples and random cases answered by
// Go's packages: AES's blocks and GCM's texts under keys of each size, and
// the hashes' messages of every length to several blocks of each.
func cryptoCases(t *testing.T) []cryptoCase {
	t.Helper()
	cases := slices.Clone(cryptoExamples)
	r := rand.NewChaCha8([32]byte{1})
	drawn := func(size int) []byte {
		b := make([]byte, size)
		r.Read(b)
		return b
	}

	for _, size := range []int{16, 24, 32} {
		for i := range 1000 {
			key, block := drawn(size), drawn(aes.BlockSize)
			c, err := aes.NewCipher(key)
			if err != nil {
				t.Fatal(err)
			}

			sealed := make([]byte, aes.BlockSize)
			c.Encrypt(sealed, block)
			cases = append(cases, cryptoCase{fmt.Sprintf("aes %x %x", key, block), fmt.Sprintf("%x %s", sealed, openedAES(hex.EncodeToString(key), hex.EncodeToString(block)))})
			if i >= 200 {
				continue
			}

			g, err := cipher.NewGCM(c)
			if err != nil {
				t.Fatal(err)
			}

			nonce, text := drawn(g.NonceSize()), drawn(i+1)
			cases = append(cases, cryptoCase{fmt.Sprintf("gcm %x %x %x", key, nonce, text), hex.EncodeToString(g.Seal(nil, nonce, text, nil))})
		}
	}

	for size := 1; size <= 400; size++ {
		message := drawn(size)
		short, long, third := sha256.Sum256(message), sha512.Sum512(message), sha3.Sum256(message)
		cases = append(cases,
			cryptoCase{fmt.Sprintf("sha256 %x", message), hex.EncodeToString(short[:])},
			cryptoCase{fmt.Sprintf("sha512 %x", message), hex.EncodeToString(long[:])},
			cryptoCase{fmt.Sprintf("sha3 %x", message), hex.EncodeToString(third[:])},
			checksums(message))
	}

	for _, size := range []int{503, 504, 505, 1021, 4031, 4032, 4600, 16384} { // either side of three chains, short and long
		cases = append(cases, checksums(drawn(size)))
	}

	return cases
}

// checksums returns the case of the message's checksums, Go's hash/crc32
// answering.
func checksums(message []byte) cryptoCase {
	return cryptoCase{
		fmt.Sprintf("crc32 %x", message),
		fmt.Sprintf("%08x %08x", crc32.ChecksumIEEE(message), crc32.Checksum(message, crc32.MakeTable(crc32.Castagnoli))),
	}
}

// answersTo returns what the probe bin answers the cases, run under runner.
func answersTo(t *testing.T, bin string, cases []cryptoCase, runner ...string) []string {
	t.Helper()
	var input strings.Builder
	for _, c := range cases {
		input.WriteString(c.line)
		input.WriteByte('\n')
	}

	got := answers(t, bin, input.String(), runner...)
	if len(got) != len(cases) {
		t.Fatalf("the probe answered %d of %d lines", len(got), len(cases))
	}

	return got
}

// TestCrypto holds AES, AES-GCM, SHA-256, SHA-512 and SHA3-256 written with
// package simd's instructions, and hash/crc32, to Go's packages and to the
// standards' examples, through cryptoProbe, in a release and a debug
// build, for this machine's processor and, where the machine can run its
// programs, for the other, whose instructions differ.
func TestCrypto(t *testing.T) {
	cases := cryptoCases(t)
	host := platform.Host()
	other := platform.Target{OS: host.OS, Arch: map[string]string{platform.ARM64: platform.AMD64, platform.AMD64: platform.ARM64}[host.Arch]}
	for _, target := range []platform.Target{host, other} {
		for _, debug := range []bool{false, true} {
			t.Run(target.String()+map[bool]string{true: "/debug"}[debug], func(t *testing.T) {
				t.Parallel()
				var runner []string
				if target != host {
					runner = testproc.Runner(target)
					if err := native.CheckTarget(llvm.Compiler(), target); err != nil || runner == nil {
						t.Skipf("no program for %s is built and run here: %v", target, err)
					}
				}

				got := answersTo(t, buildProgramFor(t, target, t.TempDir(), "crypto", cryptoProbe, debug), cases, runner...)
				checked, lacking, bad := map[string]int{}, map[string]bool{}, 0
				for i, c := range cases {
					switch got[i] {
					case c.want:
						checked[c.kind()]++
					case noInstructions:
						lacking[c.kind()] = true
					default:
						if bad++; bad <= 10 {
							t.Errorf("%s: got %s, want %s", c.line, got[i], c.want)
						}
					}
				}

				for kind := range lacking {
					if checked[kind] > 0 {
						t.Errorf("%s: the processor has the instructions for some lines and not for others", kind)
					}
				}

				t.Logf("answered as Go: %v; without instructions: %v", checked, lacking)
			})
		}
	}
}

// kindsAnswered runs the probe bin under runner on the examples, and
// returns the kinds the processor has instructions for, each of which it
// must answer rightly.
func kindsAnswered(t *testing.T, bin string, runner ...string) []string {
	t.Helper()
	var kinds []string
	for i, got := range answersTo(t, bin, cryptoExamples, runner...) {
		if got == noInstructions {
			continue
		}

		c := cryptoExamples[i]
		if !slices.Contains(kinds, c.kind()) {
			kinds = append(kinds, c.kind())
		}

		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.line, got, c.want)
		}
	}

	return kinds
}

// TestInstructionsOnAMD64 runs one program built for x86-64 on processors
// with none of the instructions, with AES's alone and with all x86-64 has.
func TestInstructionsOnAMD64(t *testing.T) {
	onProcessors(t, platform.Target{OS: platform.Linux, Arch: platform.AMD64}, []processor{
		{"Nehalem", []string{"crc32"}},
		{"Westmere", []string{"aes", "gcm", "crc32"}},
		{"max", []string{"aes", "gcm", "sha256", "crc32"}},
	})
}

// TestInstructionsOnARM64 runs one program built for arm64 on processors
// without the instructions of SHA-512 and SHA-3 and with all arm64 has.
// Every processor qemu emulates has the others, which
// TestInstructionsHidden takes away.
func TestInstructionsOnARM64(t *testing.T) {
	onProcessors(t, platform.Target{OS: platform.Linux, Arch: platform.ARM64}, []processor{
		{"cortex-a72", []string{"aes", "gcm", "sha256", "crc32"}},
		{"max", []string{"aes", "gcm", "sha256", "sha512", "sha3", "crc32"}},
	})
}

// onProcessors runs cryptoProbe built for target on each of the
// processors, emulated: it takes the other path where the instructions
// are lacking, where one run without asking would stop it.
func onProcessors(t *testing.T, target platform.Target, processors []processor) {
	t.Helper()
	runner := testproc.Runner(target)
	if err := native.CheckTarget(llvm.Compiler(), target); err != nil || runner == nil {
		t.Skipf("no program for %s is built and emulated here: %v", target, err)
	}

	if target == platform.Host() {
		runner = []string{runner[0], "-L", "/"} // the target's system files are the machine's own
	}

	bin := buildProgramFor(t, target, t.TempDir(), "crypto", cryptoProbe, false)
	for _, p := range processors {
		if got := kindsAnswered(t, bin, append(slices.Clone(runner), "-cpu", p.name)...); !slices.Equal(got, p.kinds) {
			t.Errorf("on %s: the program had instructions for %q, want %q", p.name, got, p.kinds)
		}
	}
}

// TestInstructionsHidden tells a program on arm64, whose processors that
// run the tests have the instructions, that the processor lacks one the
// compiler counts among those of a proof, or all of them: it takes the
// other path for want of any. With none hidden it has those the system
// lists.
func TestInstructionsHidden(t *testing.T) {
	target := platform.Target{OS: platform.Linux, Arch: platform.ARM64}
	if target != platform.Host() {
		t.Skipf("needs %s", target)
	}

	bin := buildProgramFor(t, target, t.TempDir(), "crypto", cryptoProbe, false)
	source := filepath.Join(t.TempDir(), "hide.c")
	if err := os.WriteFile(source, []byte(hiddenCapabilities), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		t.Fatal(err)
	}

	_, features, _ := strings.Cut(string(info), "Features")
	features, _, _ = strings.Cut(features, "\n")
	has := func(names ...string) bool {
		return !slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(strings.Fields(features), name) })
	}

	var whole []string
	for _, c := range []struct {
		needs, kinds []string
	}{
		{[]string{"aes", "pmull"}, []string{"aes", "gcm"}},
		{[]string{"sha1", "sha2"}, []string{"sha256"}},
		{[]string{"sha3", "sha512"}, []string{"sha512", "sha3"}},
	} {
		if has(c.needs...) {
			whole = append(whole, c.kinds...)
		}
	}

	whole = append(whole, "crc32") // by the tables for want of the instructions
	if got := kindsAnswered(t, bin); !slices.Equal(got, whole) {
		t.Errorf("the program had instructions for %q, and the system lists those of %q", got, whole)
	}

	for _, c := range []struct {
		hidden  string
		lacking []string
	}{
		{"HWCAP_AES", []string{"aes", "gcm"}},
		{"HWCAP_PMULL", []string{"aes", "gcm"}},
		{"HWCAP_SHA1", []string{"sha256"}},
		{"HWCAP_SHA2", []string{"sha256"}},
		{"HWCAP_SHA3", []string{"sha512", "sha3"}},
		{"HWCAP_SHA512", []string{"sha512", "sha3"}},
		{"HWCAP_CRC32", nil},
		{"HWCAP_AES | HWCAP_PMULL | HWCAP_SHA1 | HWCAP_SHA2 | HWCAP_SHA3 | HWCAP_SHA512 | HWCAP_CRC32", []string{"aes", "gcm", "sha256", "sha512", "sha3"}},
	} {
		hiding := filepath.Join(t.TempDir(), "hide.so")
		if out, err := exec.Command(llvm.Compiler(), "-shared", "-fPIC", "-DHIDDEN="+c.hidden, "-o", hiding, source).CombinedOutput(); err != nil {
			t.Fatalf("building the library that hides %s: %v\n%s", c.hidden, err, out)
		}

		want := slices.DeleteFunc(slices.Clone(whole), func(kind string) bool { return slices.Contains(c.lacking, kind) })
		if got := kindsAnswered(t, bin, "env", "LD_PRELOAD="+hiding); !slices.Equal(got, want) {
			t.Errorf("with %s hidden: the program had instructions for %q, want %q", c.hidden, got, want)
		}
	}
}

// TestLocal runs a program under each form TZ takes and checks the zone
// Local reads: a name, in any case, named as the database spells it; a
// file's path, named Local; a POSIX rule, named by its text; UTC; and
// text that names no zone, which is UTC; none of them stops the
// program. The zones come from the database under resources/.
func TestLocal(t *testing.T) {
	zones, err := filepath.Abs(filepath.Join("..", "resources", "tzdata", "2026f"))
	if err != nil {
		t.Fatal(err)
	}

	newYork := filepath.Join(zones, "America", "New_York")
	const newYorkLocal = "Local\n-0500\n07:00 -0500\n08:00 -0400"
	const utc = "UTC\nUTC\n12:00 +0000\n12:00 +0000"
	cases := []struct{ tz, want string }{
		{"Europe/Paris", "Europe/Paris\nEurope/Paris\n13:00 +0100\n14:00 +0200"},
		{"europe/paris", "Europe/Paris\nEurope/Paris\n13:00 +0100\n14:00 +0200"},
		{":" + newYork, newYorkLocal},
		{"EST5EDT,M3.2.0,M11.1.0", "EST5EDT,M3.2.0,M11.1.0\n-0500\n07:00 -0500\n08:00 -0400"},
		{"UTC", utc},
		{"", utc},
		{"Local", utc},
		{":Local", utc},
		{"No/Such_Zone", utc},
		{"../../etc/passwd", utc},
	}

	if runtime.GOOS == "windows" { // a drive's path with slashes, a verbatim path, \\?\D:\..., and a path rooted on no drive, not absolute
		cases = append(cases,
			struct{ tz, want string }{":" + filepath.ToSlash(newYork), newYorkLocal},
			struct{ tz, want string }{`:\\?\` + newYork, newYorkLocal},
			struct{ tz, want string }{":" + strings.TrimPrefix(newYork, filepath.VolumeName(newYork)), utc})
	}

	bin := buildProgram(t, t.TempDir(), "zone", zoneProbe, false)
	for _, c := range cases {
		cmd := testproc.Command(bin)
		cmd.Env = append(os.Environ(), "TZ="+c.tz, "TZDIR="+zones)
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("TZ=%q: %v", c.tz, err)
			continue
		}

		if got := strings.TrimSuffix(string(out), "\n"); got != c.want {
			t.Errorf("TZ=%q:\n%s\nwant\n%s", c.tz, got, c.want)
		}
	}
}

// TestUnicodeRanges checks CategoryRanges, ScriptRanges and SimpleFold
// against the database's own files under resources/ucd: every name and
// alias PropertyValueAliases.txt gives a general category, a group of
// them or a script, read as Unicode's loose matching reads it, against
// the code points UnicodeData.txt and Scripts.txt give it, all of them;
// and every code point's next in its orbit against CaseFolding.txt's
// simple foldings.
func TestUnicodeRanges(t *testing.T) {
	read := func(name string, each func(fields []string, comment string)) {
		data, err := os.ReadFile(filepath.Join(ucd, name))
		if err != nil {
			t.Fatal(err)
		}

		for _, line := range strings.Split(string(data), "\n") {
			line, comment, _ := strings.Cut(line, "#")
			if strings.TrimSpace(line) == "" {
				continue
			}

			fields := strings.Split(line, ";")
			for i := range fields {
				fields[i] = strings.TrimSpace(fields[i])
			}

			each(fields, comment)
		}
	}

	span := func(text string) (rune, rune) {
		low, high, found := strings.Cut(text, "..")
		first, _ := strconv.ParseUint(low, 16, 32)
		if !found {
			return rune(first), rune(first)
		}

		last, _ := strconv.ParseUint(high, 16, 32)
		return rune(first), rune(last)
	}

	const codePoints = 0x110000
	category := make([]string, codePoints)
	start := rune(-1)
	read("UnicodeData.txt", func(fields []string, _ string) {
		r, _ := span(fields[0])
		switch {
		case strings.HasSuffix(fields[1], ", First>"):
			start = r
		case strings.HasSuffix(fields[1], ", Last>"):
			for c := start; c <= r; c++ {
				category[c] = fields[2]
			}
		default:
			category[r] = fields[2]
		}
	})

	script := make([]string, codePoints)
	read("Scripts.txt", func(fields []string, _ string) {
		low, high := span(fields[0])
		for c := low; c <= high; c++ {
			script[c] = fields[1]
		}
	})

	for c := range category {
		if category[c] == "" {
			category[c] = "Cn"
		}

		if script[c] == "" {
			script[c] = "Unknown"
		}
	}

	expected := func(in func(c int) bool) string {
		var out strings.Builder
		for c := 0; c < codePoints; c++ {
			if !in(c) {
				continue
			}

			end := c
			for end+1 < codePoints && in(end+1) {
				end++
			}

			fmt.Fprintf(&out, "%04X-%04X ", c, end)
			c = end
		}

		return out.String()
	}

	loose := strings.NewReplacer(" ", "", "_", "", "-", "")
	var input strings.Builder
	var want []string
	ask := func(kind string, names []string, in func(c int) bool) {
		ranges := expected(in)
		for _, name := range names {
			fmt.Fprintf(&input, "%s %s\n", kind, name)
			want = append(want, ranges)
			fmt.Fprintf(&input, "%s is%s\n", kind, strings.ToUpper(loose.Replace(name)))
			want = append(want, ranges)
		}
	}

	read("PropertyValueAliases.txt", func(fields []string, comment string) {
		switch {
		case fields[0] == "gc" && strings.TrimSpace(comment) != "":
			members := map[string]bool{}
			for _, member := range strings.Split(comment, "|") {
				members[strings.TrimSpace(member)] = true
			}

			ask("c", fields[1:], func(c int) bool { return members[category[c]] })
		case fields[0] == "gc":
			ask("c", fields[1:], func(c int) bool { return category[c] == fields[1] })
		case fields[0] == "sc":
			ask("s", fields[1:], func(c int) bool { return script[c] == fields[2] })
		}
	})

	for _, name := range []string{"c Greek", "c Lx", "s Lu", "s Klingon", "c ", "s "} {
		fmt.Fprintln(&input, name)
		want = append(want, "none")
	}

	fold := map[rune]rune{}
	read("CaseFolding.txt", func(fields []string, _ string) {
		if fields[1] == "C" || fields[1] == "S" {
			from, _ := span(fields[0])
			to, _ := span(fields[2])
			fold[from] = to
		}
	})

	orbits := map[rune][]rune{}
	for c := rune(0); c < codePoints; c++ {
		target, ok := fold[c]
		if !ok {
			target = c
		}

		orbits[target] = append(orbits[target], c)
	}

	var folds strings.Builder
	for c := rune(0); c < codePoints; c++ {
		target, ok := fold[c]
		if !ok {
			target = c
		}

		if orbit := orbits[target]; len(orbit) > 1 {
			at := slices.Index(orbit, c)
			fmt.Fprintf(&folds, "%04X:%04X ", c, orbit[(at+1)%len(orbit)])
		}
	}

	fmt.Fprintln(&input, "fold")
	want = append(want, folds.String())
	got := answers(t, buildProgram(t, t.TempDir(), "ranges", rangeProbe, false), input.String())
	questions := strings.Split(strings.TrimSuffix(input.String(), "\n"), "\n")
	if len(got) != len(want) {
		t.Fatalf("%d answers to %d questions", len(got), len(want))
	}

	for i := range want {
		if strings.TrimSpace(got[i]) != strings.TrimSpace(want[i]) {
			t.Errorf("%s:\n got %.200s\nwant %.200s", questions[i], got[i], want[i])
		}
	}
}
