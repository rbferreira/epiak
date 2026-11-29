// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command extism is a test fixture: a module that imports Extism's host interface, as one built
// with an Extism kit does.
package main

//go:wasmimport extism:host/env input_length
func inputLength() uint64

//go:wasmexport run
func run() int32 { return int32(inputLength()) }

func main() {}
