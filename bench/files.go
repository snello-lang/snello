// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build ignore

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const fileBytes = 4096
const requests = 20000

func serve(conn net.Conn, path string) {
	request := []byte{0}
	for {
		got, _ := conn.Read(request)
		if got == 0 {
			return
		}

		data, _ := os.ReadFile(path)
		conn.Write(data)
	}
}

func listen(listener net.Listener, path string) {
	for {
		c, err := listener.Accept()
		if err != nil {
			return
		}

		go serve(c, path)
	}
}

func client(addr string, each int) int {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return 0
	}

	request := []byte{1}
	reply := make([]byte, fileBytes)
	received := 0
	for i := 0; i < each; i++ {
		conn.Write(request)
		got := 0
		for got < fileBytes {
			n, _ := conn.Read(reply[got:])
			if n == 0 {
				return received
			}

			got += n
		}

		received += got
	}

	return received
}

func run(addr string, conns int) (time.Duration, int64) {
	var wg sync.WaitGroup
	var total atomic.Int64
	start := time.Now()
	for i := 0; i < conns; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			total.Add(int64(client(addr, requests/conns)))
		}()
	}

	wg.Wait()
	return time.Since(start), total.Load()
}

func main() {
	data := make([]byte, fileBytes)
	for i := range data {
		data[i] = byte(i % 251)
	}

	path := filepath.Join(os.TempDir(), "go-bench-files.dat")
	os.WriteFile(path, data, 0o644)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}

	go listen(listener, path)
	timings := []string{}
	for _, conns := range []int{1, 16, 64} {
		took, bytes := run(listener.Addr().String(), conns)
		fmt.Println(conns, "connections:", bytes/fileBytes, "files of", fileBytes, "bytes")
		timings = append(timings, fmt.Sprint(conns, " conns ", (took/requests).Nanoseconds(), " ns/op"))
	}

	os.Remove(path)
	fmt.Println(timings[0], timings[1], timings[2])
}
