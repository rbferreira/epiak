// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"testing"
)

// TestSourcesAreCurrent: internal/actions/sources.json is what the sources say now.
func TestSourcesAreCurrent(t *testing.T) {
	out, err := collect("../..")
	if err != nil {
		t.Fatal(err)
	}
	var now bytes.Buffer
	if err := write(&now, out); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile("../../internal/actions/sources.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(kept, []byte("\r\n"), []byte("\n")), now.Bytes()) {
		t.Error("a route changed: run `go run ./tools/actioncatalog > internal/actions/sources.json`, then look at written.json")
	}
}
