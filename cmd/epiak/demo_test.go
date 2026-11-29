// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestBrowseAddress(t *testing.T) {
	for _, c := range []struct{ listen, want string }{
		{"127.0.0.1:8080", "127.0.0.1:8080"},
		{":8080", "127.0.0.1:8080"},
		{"0.0.0.0:8080", "127.0.0.1:8080"}, // the demo in a container listens on every interface
		{"[::]:8080", "127.0.0.1:8080"},
		{"[::1]:9090", "[::1]:9090"},
		{"192.0.2.7:8080", "192.0.2.7:8080"},
		{"not an address", "not an address"},
	} {
		if got := browseAddress(c.listen); got != c.want {
			t.Errorf("browseAddress(%q) = %q, want %q", c.listen, got, c.want)
		}
	}
}
