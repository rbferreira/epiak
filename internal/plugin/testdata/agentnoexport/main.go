// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command agentnoexport is a test fixture: a module whose describe says it provides an agent but
// that has no agent_turn export, written against the interface by hand.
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
	return pack(`{"abi":"epiak.plugin/v1","name":"agentnoexport","version":"1","title":"No agent turn","settings":[],"hosts":[],"provides":"agent","agent":{"name":"Talker","suggestions":{}}}`)
}

//go:wasmexport discover
func discover(p, n uint32) uint64 {
	return pack(`{"objects":[]}`)
}

func main() {}
