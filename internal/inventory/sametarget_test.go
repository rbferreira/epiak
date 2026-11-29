// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import "testing"

// Spec 088: a stored secret follows only an address that is the stored one. Anything doubtful is
// a different address. For a URL the address is the endpoint, as saving has it (spec 082, US3):
// another path, query or fragment on the same scheme, host and port is the same place.
func TestSameTarget(t *testing.T) {
	http := func(u string) Check { return Check{Type: TypeHTTP, Params: Params{URL: u}} }
	tcp := func(a string, p int) Check { return Check{Type: TypeTCP, Params: Params{Address: a, Port: p}} }
	for name, c := range map[string]struct {
		a, b Check
		same bool
	}{
		"the same URL":               {http("https://web1.example.com/health"), http("https://web1.example.com/health"), true},
		"the host in another case":   {http("https://web1.example.com/health"), http("https://WEB1.Example.COM/health"), true},
		"the scheme in another case": {http("https://web1.example.com/"), http("HTTPS://web1.example.com/"), true},
		"an explicit default port":   {http("https://web1.example.com/"), http("https://web1.example.com:443/"), true},
		"an explicit http port":      {http("http://web1.example.com/"), http("http://web1.example.com:80/"), true},
		"another port":               {http("https://web1.example.com/"), http("https://web1.example.com:8443/"), false},
		"another scheme":             {http("https://web1.example.com/"), http("http://web1.example.com/"), false},
		"http on 443 is not https":   {http("https://web1.example.com/"), http("http://web1.example.com:443/"), false},
		"another path":               {http("https://web1.example.com/a"), http("https://web1.example.com/b"), true},
		"the path's case":            {http("https://web1.example.com/a"), http("https://web1.example.com/A"), true},
		"another query":              {http("https://web1.example.com/?a=1"), http("https://web1.example.com/?a=2"), true},
		"a trailing dot":             {http("https://web1.example.com/"), http("https://web1.example.com./"), false},
		"a trailing dot, both":       {http("https://web1.example.com./"), http("https://web1.example.com./"), false},
		"credentials":                {http("https://web1.example.com/"), http("https://u:p@web1.example.com/"), false},
		"credentials, both":          {http("https://u:p@web1.example.com/"), http("https://u:p@web1.example.com/"), false},
		"a subdomain":                {http("https://example.com/"), http("https://evil.example.com/"), false},
		"a host that looks alike":    {http("https://web1.example.com/"), http("https://web1.example.com.evil.test/"), false},
		"not a URL":                  {http("::"), http("::"), false},
		"no host":                    {http("https:///x"), http("https:///x"), false},
		"another scheme entirely":    {http("ftp://web1.example.com/"), http("ftp://web1.example.com/"), false},
		"a fragment":                 {http("https://web1.example.com/#a"), http("https://web1.example.com/#b"), true},
		"http and https, port 80":    {http("http://web1.example.com:80/"), http("https://web1.example.com:80/"), false},
		"another type":               {http("https://web1.example.com/"), Check{Type: TypeSpeed, Params: Params{URL: "https://web1.example.com/"}}, false},
		"tcp, the same":              {tcp("192.0.2.10", 22), tcp("192.0.2.10", 22), true},
		"tcp, another port":          {tcp("192.0.2.10", 22), tcp("192.0.2.10", 23), false},
		"tcp, another address":       {tcp("192.0.2.10", 22), tcp("192.0.2.11", 22), false},
		"tcp, another case":          {tcp("Web1.example.com", 22), tcp("web1.example.com", 22), true},
		"tcp, no address at all":     {tcp("", 22), tcp("", 22), false},
		"tcp against tls":            {tcp("192.0.2.10", 443), Check{Type: TypeTLS, Params: Params{Address: "192.0.2.10", Port: 443}}, false},
		"dns, the same":              {Check{Type: TypeDNS, Params: Params{Name: "example.com", Server: "192.0.2.53:53"}}, Check{Type: TypeDNS, Params: Params{Name: "EXAMPLE.com", Server: "192.0.2.53:53"}}, true},
		"dns, another server":        {Check{Type: TypeDNS, Params: Params{Name: "example.com", Server: "192.0.2.53:53"}}, Check{Type: TypeDNS, Params: Params{Name: "example.com", Server: "192.0.2.54:53"}}, false},
		"ping, the same":             {Check{Type: TypePing, Params: Params{Address: "192.0.2.1"}}, Check{Type: TypePing, Params: Params{Address: "192.0.2.1"}}, true},
		"an unknown type":            {Check{Type: "x"}, Check{Type: "x"}, false},
	} {
		if got := sameTarget(c.a, c.b); got != c.same {
			t.Errorf("%s: sameTarget = %v, want %v", name, got, c.same)
		}
	}
}
