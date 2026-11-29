// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
)

// recordingGuard sends every connection to one real address and records what it was asked for,
// refusing the names in refuse.
type recordingGuard struct {
	to     string // the address every allowed dial reaches
	refuse map[string]bool

	mu    sync.Mutex
	asked []string
}

func (g *recordingGuard) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	g.mu.Lock()
	g.asked = append(g.asked, address)
	g.mu.Unlock()
	host, _, _ := net.SplitHostPort(address)
	if g.refuse[host] {
		return nil, &RefusedError{Code: "probe_out_of_scope"}
	}
	var d net.Dialer
	return d.DialContext(ctx, network, g.to)
}

func (g *recordingGuard) Addr(_ context.Context, host string) (net.IP, error) {
	g.mu.Lock()
	g.asked = append(g.asked, host)
	g.mu.Unlock()
	if g.refuse[host] {
		return nil, &RefusedError{Code: "probe_refused_address"}
	}
	return net.ParseIP("127.0.0.1"), nil
}

func guarded(t *testing.T, kind string, p checkparams.Params, o Options) Result {
	t.Helper()
	pr, err := NewWith(kind, p, "", time.Now, o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return pr.Run(ctx)
}

func TestGuardCarriesEveryConnection(t *testing.T) {
	var hits int
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) { hits++; _, _ = w.Write([]byte("healthy")) })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://elsewhere.example.test/ok", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	to := srv.Listener.Addr().String()

	g := &recordingGuard{to: to, refuse: map[string]bool{"elsewhere.example.test": true}}
	o := Options{Guard: g, MaxRedirects: 3}

	// A name the guard allows reaches the address the guard chose, not the name's own.
	r := guarded(t, checkparams.TypeHTTP, checkparams.Params{URL: "http://site.example.test/ok", Method: "GET", ExpectedStatus: "200-299"}, o)
	if !r.Up || hits != 1 {
		t.Fatalf("allowed: %+v, hits %d", r, hits)
	}
	// A redirect to a refused host is refused by the guard: no connection is made there.
	r = guarded(t, checkparams.TypeHTTP, checkparams.Params{URL: "http://site.example.test/away", Method: "GET", ExpectedStatus: "200-299"}, o)
	if r.Up || r.Reason != "@probe_out_of_scope" || hits != 1 {
		t.Errorf("redirect out of scope: %+v, hits %d", r, hits)
	}
	// Redirects stop at the cap.
	g.mu.Lock()
	g.asked = nil
	g.mu.Unlock()
	r = guarded(t, checkparams.TypeHTTP, checkparams.Params{URL: "http://site.example.test/loop", Method: "GET", ExpectedStatus: "200-299"}, o)
	if r.Up || len(g.asked) != 4 {
		t.Errorf("redirect loop: %+v, %d connections", r, len(g.asked))
	}

	// TCP and TLS dial through the guard; a refused host makes no connection.
	r = guarded(t, checkparams.TypeTCP, checkparams.Params{Address: "db.example.test", Port: 5432}, o)
	if !r.Up {
		t.Errorf("tcp: %+v", r)
	}
	r = guarded(t, checkparams.TypeTCP, checkparams.Params{Address: "elsewhere.example.test", Port: 5432}, o)
	if r.Up || r.Reason != "@probe_out_of_scope" {
		t.Errorf("tcp refused: %+v", r)
	}
	if last := g.asked[len(g.asked)-1]; last != "elsewhere.example.test:5432" {
		t.Errorf("the guard was asked for %q", last)
	}

	// A speed test is never run under a guard.
	if _, err := NewWith(checkparams.TypeSpeed, checkparams.Params{}, "", time.Now, o); err == nil {
		t.Error("a guarded speed test was built")
	}
}

func TestGuardedTLSInfersTheServerName(t *testing.T) {
	now := time.Now()
	cert, caPEM := certFor(t, now.Add(60*24*time.Hour))
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	g := &recordingGuard{to: srv.Listener.Addr().String()}
	// The certificate is for 127.0.0.1: the name inferred from the address verifies it.
	r := guarded(t, checkparams.TypeTLS, checkparams.Params{Address: "127.0.0.1", Port: port, AlertDays: 14, TLSCAPEM: caPEM}, Options{Guard: g})
	if !r.Up || r.NotAfter.IsZero() {
		t.Fatalf("tls: %+v", r)
	}
	if g.asked[0] != fmt.Sprintf("127.0.0.1:%d", port) {
		t.Errorf("asked %v", g.asked)
	}
}

func TestGuardedPingAsksTheGuard(t *testing.T) {
	g := &recordingGuard{refuse: map[string]bool{"169.254.169.254": true}}
	r := guarded(t, checkparams.TypePing, checkparams.Params{Address: "169.254.169.254"}, Options{Guard: g})
	if r.Up || r.Reason != "@probe_refused_address" {
		t.Errorf("ping: %+v", r)
	}
}

func TestGuardedHTTPReadsNoUnwantedBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 1<<16)))
	}))
	defer srv.Close()
	g := &recordingGuard{to: srv.Listener.Addr().String()}
	p, err := NewWith(checkparams.TypeHTTP, checkparams.Params{URL: "http://site.example.test/", Method: "GET", ExpectedStatus: "200"}, "", time.Now,
		Options{Guard: g, MaxContent: 10})
	if err != nil {
		t.Fatal(err)
	}
	if h := p.(*httpProber); !h.skipBody || h.max != 10 {
		t.Errorf("bounds: skip %v, max %d", h.skipBody, h.max)
	}
	if r := p.Run(context.Background()); !r.Up {
		t.Errorf("run: %+v", r)
	}
	// Content searched past the bound is not found: only MaxContent bytes are read.
	p, _ = NewWith(checkparams.TypeHTTP, checkparams.Params{URL: "http://site.example.test/", Method: "GET", ExpectedStatus: "200",
		ExpectedContent: strings.Repeat("x", 11)}, "", time.Now, Options{Guard: g, MaxContent: 10})
	if r := p.Run(context.Background()); r.Up {
		t.Errorf("content past the bound was found: %+v", r)
	}
}

// An agent's run follows the same redirect policy as the server's checks (spec 088, spec 092): the
// secret goes only to the endpoint it was typed for, and the guard's cap still holds.
func TestGuardedRedirectKeepsTheSecretHome(t *testing.T) {
	var mu sync.Mutex
	auth := map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://site.example.test/same", http.StatusFound)
	})
	mux.HandleFunc("/same", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth["same"] = r.Header.Get("Authorization")
		mu.Unlock()
		http.Redirect(w, r, "http://other.example.test/away", http.StatusFound)
	})
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auth["away"] = r.Header.Get("Authorization")
		mu.Unlock()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	g := &recordingGuard{to: srv.Listener.Addr().String()}
	p := checkparams.Params{URL: "http://site.example.test/start", Method: "GET", ExpectedStatus: "200-299", AuthKind: "bearer"}
	pr, err := NewWith(checkparams.TypeHTTP, p, "tok", time.Now, Options{Guard: g, MaxRedirects: 3})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if r := pr.Run(ctx); !r.Up {
		t.Fatalf("run: %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if auth["same"] != "Bearer tok" || auth["away"] != "" {
		t.Errorf("Authorization on the same endpoint %q, on another %q", auth["same"], auth["away"])
	}
}

// A header the check carries itself (no secret) follows the same rule on an agent's run: a hop to
// another endpoint loses it. A server's run keeps today's behaviour, where only a secret is held.
func TestRedirectDropsCredentialHeadersOfTheCheck(t *testing.T) {
	for name, guarded := range map[string]bool{"agent run": true, "server run": false} {
		var mu sync.Mutex
		got := map[string]string{}
		record := func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			got["auth"], got["cookie"], got["other"] = r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("X-Other")
			mu.Unlock()
		}
		away := httptest.NewServer(http.HandlerFunc(record))
		target := away.URL + "/away" // another port of the same host
		if guarded {
			target = "http://site.example.test:81/away" // the guard sends it all to the one server
		}
		start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/away" {
				record(w, r)
				return
			}
			http.Redirect(w, r, target, http.StatusFound)
		}))
		p := checkparams.Params{URL: "http://site.example.test/start", Method: "GET", ExpectedStatus: "200-299",
			Headers: map[string]string{"Authorization": "Bearer abc", "Cookie": "s=1", "X-Other": "1"}}
		o := Options{}
		if guarded {
			o = Options{Guard: &recordingGuard{to: start.Listener.Addr().String()}, MaxRedirects: 3}
		} else {
			p.URL = start.URL + "/start"
		}
		pr, err := NewWith(checkparams.TypeHTTP, p, "", time.Now, o)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		r := pr.Run(ctx)
		cancel()
		start.Close()
		away.Close()
		mu.Lock()
		if !r.Up && !guarded {
			t.Errorf("%s: %+v", name, r)
		}
		if guarded && (got["auth"] != "" || got["cookie"] != "" || got["other"] != "1") {
			t.Errorf("%s: auth %q cookie %q other %q", name, got["auth"], got["cookie"], got["other"])
		}
		if !guarded && got["auth"] != "Bearer abc" {
			t.Errorf("%s: auth %q, the server's behaviour changed", name, got["auth"])
		}
		mu.Unlock()
	}
}
