// Copyright 2026 The Snello Programming Language. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package stack

import (
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
)

// The parts of a Mach-O binary's code signature resign reads: the load
// command that says where the signature is; the signature, a super blob
// of blobs, each named by its slot; and the code directory among them,
// which holds a hash of each page of the file up to its code limit, at
// fixed offsets from its start, here SHA-256.
const (
	loadCodeSignature  = 0x1d
	superBlobMagic     = 0xfade0cc0
	codeDirectoryMagic = 0xfade0c02
	codeDirectorySlot  = 0
	alternateSlots     = 0x1000 // the first of the slots another code directory may have, of another hash
	alternateSlotCount = 5
	sha256Hash         = 2

	machHeaderBytes = 32 // a 64-bit Mach-O header
	superBlobHeader = 12 // magic, length and count
	blobIndexBytes  = 8  // a slot and its offset

	cdHashOffset = 16 // within the code directory: where the hashes of the pages start
	cdCodeSlots  = 28 // how many pages are hashed
	cdCodeLimit  = 32 // where the hashed bytes end
	cdHashSize   = 36 // the bytes of one hash
	cdHashType   = 37
	cdPageShift  = 39 // a page's size, as a power of two
	cdMinBytes   = 40

	// minPageShift and maxPageShift bound the size of a page a code
	// directory may hash, as a power of two, so that a page is never
	// empty and its size never wraps.
	minPageShift = 1
	maxPageShift = 31
)

// resign hashes again, in data, every page of the macOS binary data
// that its ad-hoc signature, the one its linker wrote, hashes: after a
// patch that changed bytes and moved none, the signature is valid again
// as if the linker had written it over the patched bytes, with no
// program run to sign it. It reports false, changing nothing, for a
// binary whose signature it does not read: none, one past the file, or
// one with a code directory whose hash is not SHA-256.
func resign(data []byte) bool {
	if len(data) < machHeaderBytes || binary.LittleEndian.Uint32(data) != macho.Magic64 {
		return false
	}

	ncmds := binary.LittleEndian.Uint32(data[16:])
	at := uint64(machHeaderBytes)
	var sig, sigEnd uint64
	for range ncmds {
		if at+16 > uint64(len(data)) {
			return false
		}

		cmd, size := binary.LittleEndian.Uint32(data[at:]), binary.LittleEndian.Uint32(data[at+4:])
		if cmd == loadCodeSignature {
			sig = uint64(binary.LittleEndian.Uint32(data[at+8:]))
			sigEnd = sig + uint64(binary.LittleEndian.Uint32(data[at+12:]))
		}

		if size == 0 {
			return false
		}

		at += uint64(size)
	}

	if sig == 0 || sigEnd > uint64(len(data)) || sig+superBlobHeader > sigEnd || binary.BigEndian.Uint32(data[sig:]) != superBlobMagic {
		return false
	}

	var dirs []uint64
	count := uint64(binary.BigEndian.Uint32(data[sig+8:]))
	for i := range count {
		entry := sig + superBlobHeader + i*blobIndexBytes
		if entry+blobIndexBytes > sigEnd {
			return false
		}

		slot := binary.BigEndian.Uint32(data[entry:])
		dir := sig + uint64(binary.BigEndian.Uint32(data[entry+4:]))
		if slot != codeDirectorySlot && (slot < alternateSlots || slot >= alternateSlots+alternateSlotCount) {
			continue
		}

		if dir+cdMinBytes > sigEnd || binary.BigEndian.Uint32(data[dir:]) != codeDirectoryMagic || data[dir+cdHashType] != sha256Hash || data[dir+cdHashSize] != sha256.Size || data[dir+cdPageShift] < minPageShift || data[dir+cdPageShift] > maxPageShift {
			return false
		}

		dirs = append(dirs, dir)
	}

	if len(dirs) == 0 {
		return false
	}

	for _, dir := range dirs { // every check before any write, so that a refusal changes nothing
		limit := uint64(binary.BigEndian.Uint32(data[dir+cdCodeLimit:]))
		slots := uint64(binary.BigEndian.Uint32(data[dir+cdCodeSlots:]))
		hashes := dir + uint64(binary.BigEndian.Uint32(data[dir+cdHashOffset:]))
		page := uint64(1) << data[dir+cdPageShift]
		if limit > sig || hashes+slots*sha256.Size > sigEnd || (limit+page-1)/page != slots {
			return false
		}
	}

	for _, dir := range dirs {
		limit := uint64(binary.BigEndian.Uint32(data[dir+cdCodeLimit:]))
		slots := uint64(binary.BigEndian.Uint32(data[dir+cdCodeSlots:]))
		hashes := dir + uint64(binary.BigEndian.Uint32(data[dir+cdHashOffset:]))
		page := uint64(1) << data[dir+cdPageShift]
		for i := range slots {
			sum := sha256.Sum256(data[i*page : min((i+1)*page, limit)])
			copy(data[hashes+i*sha256.Size:], sum[:])
		}
	}

	return true
}
