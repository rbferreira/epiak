// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A client that sends a byte now and then must be cut on the sign-in routes too, which are public
// and have a small limit of their own (spec 082, E12): the server answers while the body is still
// unfinished.
func TestSlowBodyOnSignInIsCut(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = old })
	e := newEnv(t, newPassword)
	for _, path := range []string{"/auth/login", "/auth/login/second-factor"} {
		conn, err := tls.Dial("tcp", e.ts.Listener.Addr().String(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // a test server
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(conn, "POST %s%s HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 4096\r\n\r\n{\"user", Prefix, path) // the rest never comes
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Errorf("%s: a body that never finished held the request open: %v", path, err)
		} else {
			if !strings.HasPrefix(res.Status, "4") {
				t.Errorf("%s: %s", path, res.Status)
			}
			_ = res.Body.Close()
		}
		_ = conn.Close()
	}
}
