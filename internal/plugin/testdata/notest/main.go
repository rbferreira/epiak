// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command notest is a test fixture: a plugin written against the interface by hand, with no `test`
// export, answering fixed JSON.
package main

import "unsafe"

var keep = map[uint32][]byte{}

func ptr(b []byte) uint32 { return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(b)))) }

func pack(s string) uint64 {
	b := []byte(s)
	keep[ptr(b)] = b
	return uint64(ptr(b))<<32 | uint64(len(b))
}

//go:wasmexport epiak_abi
func abi() int32 { return 1 }

//go:wasmexport epiak_alloc
func alloc(n uint32) uint32 {
	b := make([]byte, n+1)
	keep[ptr(b)] = b
	return ptr(b)
}

//go:wasmexport describe
func describe() uint64 {
	return pack(`{"abi":"epiak.plugin/v1","name":"notest","version":"1","title":"No test","settings":[],"hosts":[]}`)
}

//go:wasmexport discover
func discover(p, n uint32) uint64 {
	return pack(`{"objects":[{"id":"a","kind":"node","name":"a","state":"up"}]}`)
}

func main() {}
