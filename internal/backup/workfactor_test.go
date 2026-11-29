// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package backup

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestRestoreRefusesACostlyWorkFactor (spec 082, E13): a file whose scrypt cost is above age's own
// default is refused as damaged before any key is derived, so it cannot exhaust the memory of a
// small machine.
func TestRestoreRefusesACostlyWorkFactor(t *testing.T) {
	b64 := base64.RawStdEncoding.EncodeToString
	header := "age-encryption.org/v1\n" +
		"-> scrypt " + b64(make([]byte, 16)) + " 22\n" +
		b64(make([]byte, 32)) + "\n" +
		"--- " + b64(make([]byte, 32)) + "\n"
	start := time.Now()
	_, err := unpack(strings.NewReader(header+strings.Repeat("\x00", 64)), "any-password-at-all", t.TempDir(), 1)
	if !errors.Is(err, ErrDamaged) {
		t.Fatalf("work factor 22: %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("refusing took %v: the key was derived", took)
	}
}
