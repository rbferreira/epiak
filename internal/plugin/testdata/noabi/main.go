// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command noabi is a test fixture: a reactor module with no epiak_abi export.
package main

//go:wasmexport describe
func describe() uint64 { return 0 }

func main() {}
