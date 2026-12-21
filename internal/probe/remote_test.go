// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
)

// listenOn starts an HTTP server on a loopback address of its own, so a test can tell two servers
// apart by their address.
func listenOn(t *testing.T, ip string, h http.Handler) *httptest.Server {
	t.Helper()
	ln, err := net.Listen("tcp", ip+":0")
	if err != nil {
		t.Skipf("cannot listen on %s: %v", ip, err)
	}
	srv := httptest.NewUnstartedServer(h)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// TestRemote (spec 116, FR-030): a tcp, http or tls probe says the address its run connected to,
// which is where the check lands. It is the first connection of the run, an IP without its port,
// and empty when the run connected to nothing.
func TestRemote(t *testing.T) {
	now := time.Now()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })

	t.Run("tcp", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		c := check{Type: checkparams.TypeTCP, Params: checkparams.Params{Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}}
		if r := run(t, c, "", now); !r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("open port: up=%v remote=%q", r.Up, r.Remote)
		}
		_ = ln.Close()
		if r := run(t, c, "", now); r.Up || r.Remote != "" {
			t.Errorf("closed port, nothing was reached: up=%v remote=%q", r.Up, r.Remote)
		}
	})

	t.Run("http", func(t *testing.T) {
		srv := listenOn(t, "127.0.0.1", ok)
		c := check{Type: checkparams.TypeHTTP, Params: checkparams.Params{URL: srv.URL, ExpectedStatus: "200-299"}}
		if r := run(t, c, "", now); !r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("by address: up=%v remote=%q reason=%q", r.Up, r.Remote, r.Reason)
		}
		// By name: the address the name resolved to and the run reached, never the name.
		c.Params.URL = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
		if r := run(t, c, "", now); r.Remote != "127.0.0.1" && r.Remote != "::1" {
			t.Errorf("by name: up=%v remote=%q reason=%q", r.Up, r.Remote, r.Reason)
		}
	})

	t.Run("http, a failing answer still landed", func(t *testing.T) {
		srv := listenOn(t, "127.0.0.1", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
		c := check{Type: checkparams.TypeHTTP, Params: checkparams.Params{URL: srv.URL, ExpectedStatus: "200-299"}}
		if r := run(t, c, "", now); r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("status 500: up=%v remote=%q", r.Up, r.Remote)
		}
	})

	t.Run("http, a redirect to another address does not change where the check lands", func(t *testing.T) {
		second := listenOn(t, "127.0.0.2", ok)
		first := listenOn(t, "127.0.0.1", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, second.URL, http.StatusFound)
		}))
		c := check{Type: checkparams.TypeHTTP, Params: checkparams.Params{URL: first.URL, ExpectedStatus: "200-299"}}
		if r := run(t, c, "", now); !r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("redirected: up=%v remote=%q reason=%q", r.Up, r.Remote, r.Reason)
		}
	})

	t.Run("http, nothing listens", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		url := "http://" + ln.Addr().String()
		_ = ln.Close()
		if r := run(t, check{Type: checkparams.TypeHTTP, Params: checkparams.Params{URL: url, ExpectedStatus: "200-299"}}, "", now); r.Up || r.Remote != "" {
			t.Errorf("refused: up=%v remote=%q", r.Up, r.Remote)
		}
	})

	t.Run("tls", func(t *testing.T) {
		cert, caPEM := certFor(t, now.Add(90*24*time.Hour))
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		srv.StartTLS()
		defer srv.Close()
		c := check{Type: checkparams.TypeTLS, Params: checkparams.Params{Address: "127.0.0.1", Port: srv.Listener.Addr().(*net.TCPAddr).Port,
			NoticeDays: 30, AlertDays: 14, TLSCAPEM: caPEM}}
		if r := run(t, c, "", now); !r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("verified: up=%v remote=%q reason=%q", r.Up, r.Remote, r.Reason)
		}
		// The connection was made and the certificate refused: the check still landed there.
		c.Params.TLSCAPEM = ""
		if r := run(t, c, "", now); r.Up || r.Remote != "127.0.0.1" {
			t.Errorf("unknown CA: up=%v remote=%q reason=%q", r.Up, r.Remote, r.Reason)
		}
	})

	t.Run("a prober is reused: each run says its own", func(t *testing.T) {
		srv := listenOn(t, "127.0.0.1", ok)
		p, err := New(checkparams.TypeHTTP, checkparams.Params{URL: srv.URL, ExpectedStatus: "200-299"}, "", func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		if r := p.Run(t.Context()); r.Remote != "127.0.0.1" {
			t.Fatalf("first run: remote=%q", r.Remote)
		}
		srv.Close()
		if r := p.Run(t.Context()); r.Up || r.Remote != "" {
			t.Errorf("second run, the server is gone: up=%v remote=%q", r.Up, r.Remote)
		}
	})

	t.Run("kinds that land nowhere", func(t *testing.T) {
		c := check{Type: checkparams.TypeDNS, Params: checkparams.Params{Name: "test.example", RecordType: "A", Server: fakeDNS(t)}}
		if r := run(t, c, "", now); r.Remote != "" {
			t.Errorf("dns: remote=%q", r.Remote)
		}
	})
}
