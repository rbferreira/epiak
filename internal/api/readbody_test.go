// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/server"
)

type leavingBody struct{}

func (leavingBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// An upload that is too large is told so; one that broke off is not.
func TestReadBodyTellsTooLargeFromBrokenOff(t *testing.T) {
	big := httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", 100)))
	big.Body = http.MaxBytesReader(httptest.NewRecorder(), big.Body, 10)
	var e *server.Error
	if _, err := readBody(big); !errors.As(err, &e) || e.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %v", err)
	}
	gone := httptest.NewRequest("POST", "/", leavingBody{})
	if _, err := readBody(gone); err == nil || errors.As(err, &e) {
		t.Errorf("a body that broke off: %v", err)
	}
}
