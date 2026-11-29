// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package secrets seals the small secrets Epiak stores (exporter passwords, the backup password)
// with a key file kept apart from the database, so a copied database alone reveals nothing
// (Principle VI; research R9).
package secrets

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"golang.org/x/crypto/chacha20poly1305"
)

// KeySize is the length of the key file.
const KeySize = chacha20poly1305.KeySize

// version is the first byte of sealed data, so the format can change later.
const version byte = 1

// ErrInvalid is returned by Open when the data was not sealed with this key and associated data,
// or was altered.
var ErrInvalid = errors.New("secrets: invalid or tampered data")

// Sealer seals and opens small secrets with XChaCha20-Poly1305.
type Sealer struct {
	key []byte
}

// LoadOrCreate reads the key at path, or creates it with KeySize random bytes and mode 0600 when
// it does not exist (the directory must exist). It refuses a key file of the wrong size and, on
// Unix, one that group or others can read or write.
func LoadOrCreate(path string) (*Sealer, error) {
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
		if errors.Is(err, fs.ErrExist) {
			// Another process created it between our read and our create: use theirs.
			key, err = readKey(path)
		}
	}
	if err != nil {
		return nil, err
	}
	return &Sealer{key: key}, nil
}

func readKey(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: key file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if err := checkPermissions(f); err != nil {
		return nil, err
	}
	key, err := io.ReadAll(io.LimitReader(f, KeySize+1))
	if err != nil {
		return nil, fmt.Errorf("secrets: key file: %w", err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("secrets: key file %s has %d bytes, want %d", path, len(key), KeySize)
	}
	return key, nil
}

// createKey writes a new random key. O_EXCL makes two processes starting together unable to both
// create it.
func createKey(path string) ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("secrets: new key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("secrets: create key file: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("secrets: write key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("secrets: write key file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("secrets: write key file: %w", err)
	}
	return key, nil
}

// Seal encrypts plaintext. ad (associated data, such as the database row the secret belongs to)
// is authenticated but not stored: Open must be given the same ad, so a sealed value copied to
// another row does not open there. Layout: version byte, 24-byte random nonce, ciphertext and tag.
func (s *Sealer) Seal(plaintext, ad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	out := make([]byte, 1+aead.NonceSize(), 1+aead.NonceSize()+len(plaintext)+aead.Overhead())
	out[0] = version
	if _, err := rand.Read(out[1:]); err != nil {
		return nil, fmt.Errorf("secrets: nonce: %w", err)
	}
	return aead.Seal(out, out[1:], plaintext, ad), nil
}

// Open reverses Seal. Any mismatch returns ErrInvalid, never a partial result.
func (s *Sealer) Open(sealed, ad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	if len(sealed) < 1+aead.NonceSize()+aead.Overhead() || sealed[0] != version {
		return nil, ErrInvalid
	}
	nonce := sealed[1 : 1+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, sealed[1+aead.NonceSize():], ad)
	if err != nil {
		return nil, ErrInvalid
	}
	return plain, nil
}
