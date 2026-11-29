// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package pluginsign signs and verifies plugin modules (ADR-0017, spec 067): a detached Ed25519
// signature over the module's bytes, kept next to it as name.wasm.sig. It has no dependency on the
// WebAssembly runtime, so tools/signplugin stays small.
package pluginsign

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// SignatureSuffix is appended to a module's file name for its signature file.
const SignatureSuffix = ".sig"

// ParseSignature reads a signature file: the 64 raw bytes, or one line of base64.
func ParseSignature(b []byte) ([]byte, error) {
	if len(b) == ed25519.SignatureSize {
		return b, nil
	}
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(dec) != ed25519.SignatureSize {
		return nil, errors.New("a signature is 64 bytes, raw or as one line of base64")
	}
	return dec, nil
}

// Verify reports whether sig is a valid signature of module by the project key embedded in the
// binary (officialkey.go). With no key embedded, nothing is official.
func Verify(module, sig []byte) bool {
	pub, err := OfficialKey()
	if err != nil || pub == nil {
		return false
	}
	return VerifyWith(pub, module, sig)
}

// VerifyWith reports whether sig is a valid signature of module by pub.
func VerifyWith(pub ed25519.PublicKey, module, sig []byte) bool {
	raw, err := ParseSignature(sig)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(pub, module, raw)
}

// Sign returns the signature of module, as one line of base64 and a newline.
func Sign(priv ed25519.PrivateKey, module []byte) []byte {
	return []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, module)) + "\n")
}

// ParsePrivateKey reads a private key file: PKCS #8 PEM, or the 64 bytes of the key or the 32 of
// its seed, raw or as base64.
func ParsePrivateKey(b []byte) (ed25519.PrivateKey, error) {
	if blk, _ := pem.Decode(b); blk != nil {
		k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
		if err != nil {
			return nil, fmt.Errorf("private key: %w", err)
		}
		priv, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New("private key: not an Ed25519 key")
		}
		return priv, nil
	}
	// Raw bytes first, untouched: a binary key may begin or end with a byte that looks like
	// whitespace, so trimming is only for the base64 form (no base64 text is 32 or 64 bytes long
	// for a key of those sizes, so the two cannot be confused).
	raw := b
	if len(raw) != ed25519.SeedSize && len(raw) != ed25519.PrivateKeySize {
		text := bytes.TrimSpace(b)
		if dec, err := base64.StdEncoding.DecodeString(string(text)); err == nil && (len(dec) == ed25519.SeedSize || len(dec) == ed25519.PrivateKeySize) {
			raw = dec
		}
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	}
	return nil, errors.New("private key: expected PKCS #8 PEM, or 32 or 64 bytes (raw or base64)")
}

// ParsePublicKey reads a public key given as base64 of its 32 bytes.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(dec) != ed25519.PublicKeySize {
		return nil, errors.New("a public key is the base64 of 32 bytes")
	}
	return ed25519.PublicKey(dec), nil
}
