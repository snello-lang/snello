// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore

// Cryptography by the processor's instructions in Go, by its standard
// library, as crypto.snello does it.

package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// The lengths timed, how many bytes each is timed over, and the longest
// message checked but for the long one.
var lengths = [3]int{64, 1024, 65536}

const timedBytes = 400000000
const checkedLengths = 300
const longLength = 65536

func main() {
	message := make([]byte, longLength)
	for i := range message {
		message[i] = byte(i * 7 >> 3)
	}

	block, err := aes.NewCipher(message[100:116])
	if err != nil {
		panic(err)
	}

	s, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}

	nonce := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	out := make([]byte, 0, longLength+s.Overhead())
	var digests, sealed []byte
	for i := 0; i <= checkedLengths+1; i++ {
		length := i
		if i > checkedLengths {
			length = longLength
		}

		digest := sha256.Sum256(message[:length])
		digests = append(digests, digest[:]...)
		sealed = append(sealed, s.Seal(out, nonce, message[:length], nil)...)
	}

	allDigests, allSealed := sha256.Sum256(digests), sha256.Sum256(sealed)
	fmt.Println("sha256", hex.EncodeToString(allDigests[:]))
	fmt.Println("gcm", hex.EncodeToString(allSealed[:]))

	var costs [6]int64
	mixed := byte(0)
	for i, length := range lengths {
		count := timedBytes / length
		start := time.Now()
		for n := range count {
			message[0] = byte(n)
			digest := sha256.Sum256(message[:length])
			mixed ^= digest[0]
		}

		costs[i] = time.Since(start).Nanoseconds() / int64(count)
		start = time.Now()
		for n := range count {
			nonce[0] = byte(n)
			mixed ^= s.Seal(out, nonce, message[:length], nil)[length]
		}

		costs[i+3] = time.Since(start).Nanoseconds() / int64(count)
	}

	if mixed == 1 {
		fmt.Println() // keeps the loops' results in use
	}

	fmt.Println("sha short", costs[0], "medium", costs[1], "long", costs[2], "gcm short", costs[3], "medium", costs[4], "long", costs[5])
}
