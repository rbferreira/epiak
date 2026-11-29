// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/rbferreira/epiak/internal/pluginsign"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader) // throwaway
	keyFile, mod := filepath.Join(dir, "k"), filepath.Join(dir, "p.wasm")
	if err := os.WriteFile(keyFile, priv, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mod, []byte("module"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(keyFile, mod, ""); err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(mod + ".sig")
	if err != nil || !pluginsign.VerifyWith(pub, []byte("module"), sig) {
		t.Fatalf("the signature file does not verify: %v", err)
	}
	if err := run(filepath.Join(dir, "missing"), mod, ""); err == nil {
		t.Fatal("a missing key was accepted")
	}
}
