// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build wasip1

package pluginkit

import (
	"encoding/json"
	"unsafe"
)

// The imports of the module "epiak" (ADR-0017).

//go:wasmimport epiak http
func hostHTTP(ptr, n uint32) uint64

//go:wasmimport epiak log
func hostLog(level, ptr, n uint32)

// Memory the host writes into. Go's collector does not move objects, so a pointer given out stays
// valid while the slice is held. Allocations are held until the second export call after them.
var (
	pending map[uint32][]byte
	current map[uint32][]byte
	out     []byte
)

func ptrOf(b []byte) uint32 { return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(b)))) }

// begin starts an exported call: what was allocated for the previous call can go.
func begin() {
	current, pending = pending, map[uint32][]byte{}
}

func take(ptr, n uint32) []byte {
	if b, ok := current[ptr]; ok && int(n) <= len(b) {
		return b[:n]
	}
	if b, ok := pending[ptr]; ok && int(n) <= len(b) {
		return b[:n]
	}
	return nil
}

func result(b []byte) uint64 {
	out = b
	return uint64(ptrOf(b))<<32 | uint64(len(b))
}

//go:wasmexport epiak_abi
func epiakABI() int32 { return 1 }

//go:wasmexport epiak_alloc
func epiakAlloc(size uint32) uint32 {
	if pending == nil {
		pending = map[uint32][]byte{}
	}
	if size == 0 {
		size = 1
	}
	b := make([]byte, size)
	p := ptrOf(b)
	pending[p] = b
	return p
}

//go:wasmexport describe
func epiakDescribe() uint64 {
	begin()
	return result(DescribeJSON())
}

//go:wasmexport test
func epiakTest(ptr, n uint32) uint64 {
	begin()
	return result(TestJSON(take(ptr, n)))
}

//go:wasmexport discover
func epiakDiscover(ptr, n uint32) uint64 {
	begin()
	return result(DiscoverJSON(take(ptr, n)))
}

//go:wasmexport agent_turn
func epiakAgentTurn(ptr, n uint32) uint64 {
	begin()
	return result(AgentTurnJSON(take(ptr, n)))
}

func do(r Request) (Response, error) {
	in, err := json.Marshal(r)
	if err != nil {
		return Response{}, Errorf("encode", "%v", err)
	}
	res := hostHTTP(ptrOf(in), uint32(len(in)))
	ptr := uint32(res >> 32)
	raw := take(ptr, uint32(res))
	if raw == nil {
		return Response{}, Errorf("host", "the host returned no answer")
	}
	var resp Response
	err = json.Unmarshal(raw, &resp)
	// Decoded (the body is a copy): let go of the host's buffer, or a plugin that pages through a big
	// API holds every page until the call ends.
	delete(pending, ptr)
	delete(current, ptr)
	if err != nil {
		return Response{}, Errorf("host", "the host answer is not JSON: %v", err)
	}
	if resp.Error != nil {
		return resp, resp.Error
	}
	return resp, nil
}

func logLine(level int, msg string) {
	b := []byte(msg)
	if len(b) == 0 {
		return
	}
	hostLog(uint32(level), ptrOf(b), uint32(len(b)))
}
