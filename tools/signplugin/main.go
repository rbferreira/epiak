// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command signplugin signs a plugin module with an Ed25519 private key given by path and writes
// the detached signature next to it (name.wasm.sig), as Epiak expects (ADR-0017, spec 067):
//
//	go run ./tools/signplugin -key private.key name.wasm
//
// The key file is PKCS #8 PEM, or 32 or 64 bytes, raw or base64. The project's key is not in the
// repository.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/rbferreira/epiak/internal/pluginsign"
)

func main() {
	keyPath := flag.String("key", "", "path of the Ed25519 private key file")
	out := flag.String("o", "", "signature file to write (default: the module's path + .sig)")
	flag.Parse()
	if *keyPath == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: signplugin -key private.key [-o name.wasm.sig] name.wasm")
		os.Exit(2)
	}
	if err := run(*keyPath, flag.Arg(0), *out); err != nil {
		fmt.Fprintln(os.Stderr, "signplugin:", err)
		os.Exit(1)
	}
}

func run(keyPath, module, out string) error {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	priv, err := pluginsign.ParsePrivateKey(raw)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(module)
	if err != nil {
		return err
	}
	if out == "" {
		out = module + pluginsign.SignatureSuffix
	}
	if err := os.WriteFile(out, pluginsign.Sign(priv, b), 0o644); err != nil {
		return err
	}
	fmt.Println("wrote", out)
	return nil
}
