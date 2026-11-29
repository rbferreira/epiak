// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238's default, the one every authenticator app reads; HMAC-SHA1 is not broken
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238, ADR-0020): HMAC-SHA1, 30-second steps, 6 digits, the steps around now accepted.
const (
	totpStep       = 30 * time.Second
	totpDigits     = 6
	totpSkew       = 1  // steps accepted before and after the current one
	totpSecretSize = 20 // bytes: RFC 4226's recommended 160 bits
	totpIssuer     = "Epiak"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret returns a random secret.
func newTOTPSecret() ([]byte, error) {
	b := make([]byte, totpSecretSize)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("auth: totp secret: %w", err)
	}
	return b, nil
}

// totpStepAt is the time step that t falls in.
func totpStepAt(t time.Time) int64 { return t.Unix() / int64(totpStep/time.Second) }

// hotp is RFC 4226's value for one counter, as a zero-padded decimal string.
func hotp(secret []byte, counter int64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter)) //nolint:gosec // steps are positive
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, v%mod)
}

// matchTOTP returns the step, among the ones accepted around now, whose code is code, or 0. Every
// candidate is computed and compared in constant time, so the answer takes as long whatever step
// matched.
func matchTOTP(secret []byte, code string, now time.Time) int64 {
	code = normalizeCode(code)
	if len(code) != totpDigits {
		return 0
	}
	cur := totpStepAt(now)
	var found int64
	for s := cur - totpSkew; s <= cur+totpSkew; s++ {
		if subtle.ConstantTimeCompare([]byte(hotp(secret, s, totpDigits)), []byte(code)) == 1 {
			found = s
		}
	}
	return found
}

// normalizeCode drops the spaces a person or a paste adds ("123 456").
func normalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, strings.TrimSpace(code))
}

// otpauthURI is the link an authenticator app reads (Google's Key Uri Format).
func otpauthURI(username string, secret []byte) string {
	label := url.PathEscape(totpIssuer + ":" + username)
	q := url.Values{}
	q.Set("secret", b32.EncodeToString(secret))
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(totpDigits))
	q.Set("period", fmt.Sprint(int(totpStep/time.Second)))
	return "otpauth://totp/" + label + "?" + q.Encode()
}
