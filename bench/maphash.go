// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore

// Seeded hashing in Go, as maphash.snello does it.

package main

import (
	"fmt"
	"hash/maphash"
	"time"
)

// How many keys and blocks are hashed, a block's size, and the unit of
// the timings, tenths of a nanosecond.
const keyRounds = 20000000
const blockRounds = 2000000
const blockSize = 1024
const tenthsPerNanosecond = 10

func main() {
	seed := maphash.MakeSeed()
	key := []byte("user:042")
	block := make([]byte, blockSize)
	mixed := uint64(0)

	start := time.Now()
	for i := 0; i < keyRounds; i++ {
		key[7] = byte(i)
		mixed ^= maphash.Bytes(seed, key)
	}

	keys := time.Since(start)
	start = time.Now()
	for i := 0; i < blockRounds; i++ {
		block[0] = byte(i)
		mixed ^= maphash.Bytes(seed, block)
	}

	blocks := time.Since(start)
	if mixed == 1 {
		fmt.Println("all hashes folded to one")
	}

	fmt.Println("hashed", keyRounds+blockRounds)
	fmt.Println("key", keys.Nanoseconds()*tenthsPerNanosecond/keyRounds, "block", blocks.Nanoseconds()*tenthsPerNanosecond/blockRounds)
}
