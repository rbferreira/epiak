// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginsign

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
)

func TestSignVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader) // a throwaway key; the project has none
	if err != nil {
		t.Fatal(err)
	}
	module := []byte("\x00asm module bytes")
	sig := Sign(priv, module)
	if !VerifyWith(pub, module, sig) {
		t.Fatal("a signature made by the key does not verify")
	}
	raw, _ := ParseSignature(sig)
	if !VerifyWith(pub, module, raw) {
		t.Fatal("the raw form does not verify")
	}
	if VerifyWith(pub, append([]byte("x"), module...), sig) {
		t.Fatal("a changed module verifies")
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if VerifyWith(other, module, sig) {
		t.Fatal("another key verifies")
	}
	if VerifyWith(pub, module, []byte("not a signature")) {
		t.Fatal("garbage verifies")
	}
}

func TestNoEmbeddedKeyMeansNothingIsOfficial(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	module := []byte("m")
	if Verify(module, Sign(priv, module)) {
		t.Fatal("a module is official with no project key embedded")
	}
}

func TestParsePrivateKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	forms := map[string][]byte{
		"pem":         pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		"raw64":       priv,
		"raw32":       priv.Seed(),
		"base64-64":   []byte(base64.StdEncoding.EncodeToString(priv) + "\n"),
		"base64-seed": []byte(base64.StdEncoding.EncodeToString(priv.Seed())),
	}
	for name, b := range forms {
		got, err := ParsePrivateKey(b)
		if err != nil || !got.Equal(priv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A raw key whose bytes begin and end with whitespace values is read as it is (this failed
	// about one run in ten when the reader trimmed before looking at the length).
	seed := make([]byte, ed25519.SeedSize)
	copy(seed, priv.Seed())
	seed[0], seed[len(seed)-1] = ' ', '\n'
	want := ed25519.NewKeyFromSeed(seed)
	if got, err := ParsePrivateKey(seed); err != nil || !got.Equal(want) {
		t.Errorf("raw seed with whitespace bytes: %v", err)
	}
	full := []byte(want)
	if got, err := ParsePrivateKey(full); err != nil || !got.Equal(want) {
		t.Errorf("raw key with whitespace bytes: %v", err)
	}
	if _, err := ParsePrivateKey([]byte("short")); err == nil {
		t.Error("garbage parsed")
	}
}
