// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argonSlots bounds how many Argon2 computations run at once. Each one takes 19 MiB, and a burst
// of logins (unknown usernames included) would otherwise exhaust the server's memory.
var argonSlots = make(chan struct{}, max(2, runtime.NumCPU()))

// argonWait is how long a caller waits for a slot before it is asked to retry.
const argonWait = time.Second

// acquireArgon takes a slot, or returns a ThrottledError when none frees up within argonWait.
func acquireArgon() error {
	timer := time.NewTimer(argonWait)
	defer timer.Stop()
	select {
	case argonSlots <- struct{}{}:
		return nil
	case <-timer.C:
		return &ThrottledError{RetryAfter: argonWait}
	}
}

// MinPasswordLength is the shortest accepted password, in characters (spec assumption).
const MinPasswordLength = 12

// Argon2id parameters: the OWASP minimum, which keeps a login under 20 MiB of memory so the
// 512 MB profile of ADR-0011 is not at risk (research R10).
const (
	argonMemoryKiB = 19 * 1024
	argonTime      = 2
	argonThreads   = 1
	argonKeyLen    = 32
	argonSaltLen   = 16
)

// tokenPrefix marks Epiak API tokens, so secret scanners and people recognize them.
const tokenPrefix = "epk_"

var errMalformedHash = errors.New("auth: malformed password hash")

// ValidatePassword reports whether pw is acceptable as a new password.
func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	return nil
}

// hashPassword returns an encoded Argon2id hash in the PHC string format.
func hashPassword(pw string) (string, error) {
	if err := acquireArgon(); err != nil {
		return "", err
	}
	defer func() { <-argonSlots }()
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemoryKiB, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// verifyPassword checks pw against an encoded hash, using the parameters stored in the hash so
// that old hashes keep working if the defaults change.
func verifyPassword(pw, encoded string) (bool, error) {
	if err := acquireArgon(); err != nil {
		return false, err
	}
	defer func() { <-argonSlots }()
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errMalformedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errMalformedHash
	}
	var mem, iters uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iters, &threads); err != nil {
		return false, errMalformedHash
	}
	b64 := base64.RawStdEncoding
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errMalformedHash
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, errMalformedHash
	}
	got := argon2.IDKey([]byte(pw), salt, iters, mem, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// randomString returns n random bytes, URL-safe base64 encoded without padding.
func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newToken returns a new API token value, the prefix shown to identify it, and the hash stored.
// 256 random bits make a fast hash safe here, unlike for passwords.
func newToken() (value, prefix string, hash []byte, err error) {
	r, err := randomString(32)
	if err != nil {
		return "", "", nil, err
	}
	value = tokenPrefix + r
	return value, r[:8], hashSecret(value), nil
}

// hashSecret is the stored form of a high-entropy secret (API token, session id).
func hashSecret(v string) []byte {
	sum := sha256.Sum256([]byte(v))
	return sum[:]
}
