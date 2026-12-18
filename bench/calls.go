// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore

package main

import (
	"fmt"
	"math"
	"time"
)

const rounds = 20000000
const tenthsPerNanosecond = 10

func clocks(done chan int64) {
	start := time.Now()
	total := 0
	for i := 0; i < rounds; i++ {
		total += time.Now().Nanosecond()
	}

	elapsed := time.Since(start).Nanoseconds()
	if total == -1 {
		fmt.Println("the clock read below zero")
	}

	done <- elapsed
}

func sines(done chan int64) {
	start := time.Now()
	total := 0.0
	for i := 0; i < rounds; i++ {
		total += math.Sin(float64(i%1024) * 0.01)
	}

	elapsed := time.Since(start).Nanoseconds()
	if total == 1.5 {
		fmt.Println("the sines summed to one and a half")
	}

	done <- elapsed
}

func largeSines(done chan int64) {
	start := time.Now()
	total := 0.0
	for i := 0; i < rounds; i++ {
		total += math.Sin(float64(i))
	}

	elapsed := time.Since(start).Nanoseconds()
	if total == 1.5 {
		fmt.Println("the sines summed to one and a half")
	}

	done <- elapsed
}

func main() {
	done := make(chan int64)
	go clocks(done)
	clock := <-done
	go sines(done)
	sine := <-done
	go largeSines(done)
	large := <-done
	fmt.Println("called", 3*rounds)
	fmt.Println("clock", clock*tenthsPerNanosecond/rounds, "sin", sine*tenthsPerNanosecond/rounds, "large", large*tenthsPerNanosecond/rounds)
}
