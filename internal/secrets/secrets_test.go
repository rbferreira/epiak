// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func newSealer(t *testing.T) (*Sealer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret.key")
	s, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestCreateThenLoadOpensTheSameSecrets(t *testing.T) {
	s, path := newSealer(t)
	sealed, err := s.Seal([]byte("exporter-password"), []byte("targets/1"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := again.Open(sealed, []byte("targets/1"))
	if err != nil || string(plain) != "exporter-password" {
		t.Fatalf("open with the reloaded key: %q, %v", plain, err)
	}
}

func TestRoundTrip(t *testing.T) {
	s, _ := newSealer(t)
	for _, size := range []int{0, 5, 64 << 10} {
		plain := bytes.Repeat([]byte{0xA5}, size)
		sealed, err := s.Seal(plain, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.Open(sealed, nil)
		if err != nil || !bytes.Equal(got, plain) {
			t.Errorf("size %d: err %v, equal %v", size, err, bytes.Equal(got, plain))
		}
	}
}

func TestSealsDiffer(t *testing.T) {
	s, _ := newSealer(t)
	a, _ := s.Seal([]byte("same"), nil)
	b, _ := s.Seal([]byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Error("two seals of the same plaintext are equal: the nonce is not random")
	}
}

func TestOpenRejectsEverythingElse(t *testing.T) {
	s, _ := newSealer(t)
	other, _ := newSealer(t)
	ad := []byte("targets/1")
	sealed, err := s.Seal([]byte("secret"), ad)
	if err != nil {
		t.Fatal(err)
	}
	type openCase struct {
		sealer *Sealer
		data   []byte
		ad     []byte
	}
	cases := map[string]openCase{
		"wrong ad":      {s, sealed, []byte("targets/2")},
		"missing ad":    {s, sealed, nil},
		"other key":     {other, sealed, ad},
		"truncated":     {s, sealed[:len(sealed)-1], ad},
		"too short":     {s, sealed[:10], ad},
		"empty":         {s, nil, ad},
		"wrong version": {s, append([]byte{2}, sealed[1:]...), ad},
	}
	for i := range sealed {
		flipped := bytes.Clone(sealed)
		flipped[i] ^= 0x01
		cases["bit flipped at byte "+strconv.Itoa(i)] = openCase{s, flipped, ad}
	}
	for name, tc := range cases {
		got, err := tc.sealer.Open(tc.data, tc.ad)
		if !errors.Is(err, ErrInvalid) || got != nil {
			t.Errorf("%s: got %q, err %v; want ErrInvalid and no data", name, got, err)
		}
	}
}

func TestKeyFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permission bits")
	}
	_, path := newSealer(t)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("created with mode %v, want 0600", st.Mode().Perm())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(path); err == nil {
		t.Error("a key readable by others was accepted")
	}
}

func TestWrongSizeKeyIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	for _, size := range []int{0, KeySize - 1, KeySize + 1} {
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreate(path); err == nil {
			t.Errorf("a %d-byte key was accepted", size)
		}
	}
}

func TestRedactURL(t *testing.T) {
	for raw, want := range map[string]struct {
		url string
		has bool
	}{
		"https://bot:s3cret@hooks.example.com/x?a=1": {"https://hooks.example.com/x?a=1", true},
		"https://tok@pve.example.com:8006":           {"https://pve.example.com:8006", true},
		"https://hooks.example.com/x":                {"https://hooks.example.com/x", false},
		"":                                           {"", false},
	} {
		got, has := RedactURL(raw)
		if got != want.url || has != want.has || HasCredentials(raw) != want.has {
			t.Errorf("%q: %q %v, want %q %v", raw, got, has, want.url, want.has)
		}
	}
}
