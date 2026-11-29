// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package secrets

import "testing"

// TestSameEndpoint (spec 082, US3; spec 088): the one comparison for a stored secret. The same
// scheme, host and port is the same endpoint whatever the path; anything doubtful is not.
func TestSameEndpoint(t *testing.T) {
	for name, c := range map[string]struct {
		a, b string
		same bool
	}{
		"the same URL":             {"https://web1.example.com/health", "https://web1.example.com/health", true},
		"another path and query":   {"https://web1.example.com/health", "https://web1.example.com/ready?full=1", true},
		"the host's case":          {"https://web1.example.com/", "https://WEB1.example.com/", true},
		"the scheme's case":        {"https://web1.example.com/", "HTTPS://web1.example.com/", true},
		"an explicit default port": {"https://web1.example.com/", "https://web1.example.com:443/", true},
		"another port":             {"https://web1.example.com/", "https://web1.example.com:8443/", false},
		"https to http":            {"https://web1.example.com/", "http://web1.example.com/", false},
		"http on 443":              {"https://web1.example.com/", "http://web1.example.com:443/", false},
		"another host":             {"https://web1.example.com/", "https://web2.example.com/", false},
		"a look-alike host":        {"https://web1.example.com/", "https://web1.example.com.evil.test/", false},
		"credentials in one":       {"https://web1.example.com/", "https://u:p@web1.example.com/", false},
		"credentials in both":      {"https://u:p@web1.example.com/", "https://u:p@web1.example.com/", false},
		"a trailing dot":           {"https://web1.example.com./", "https://web1.example.com./", false},
		"not http":                 {"ftp://web1.example.com/", "ftp://web1.example.com/", false},
		"no host":                  {"https:///x", "https:///x", false},
		"not a URL":                {"::", "::", false},
	} {
		if got := SameEndpoint(c.a, c.b); got != c.same {
			t.Errorf("%s: SameEndpoint(%q, %q) = %v, want %v", name, c.a, c.b, got, c.same)
		}
	}
}
