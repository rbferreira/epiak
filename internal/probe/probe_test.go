// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/rbferreira/epiak/internal/checkparams"
)

// check is what a probe is built from.
type check struct {
	Type   string
	Params checkparams.Params
}

func run(t *testing.T, c check, secret string, now time.Time) Result {
	t.Helper()
	p, err := New(c.Type, c.Params, secret, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return p.Run(ctx)
}

func TestTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	c := check{Type: checkparams.TypeTCP, Params: checkparams.Params{Address: "127.0.0.1", Port: port}}
	if r := run(t, c, "", time.Now()); !r.Up || r.Reason != "" {
		t.Errorf("open port: %+v", r)
	}
	_ = ln.Close()
	if r := run(t, c, "", time.Now()); r.Up || r.Reason != "@refused" {
		t.Errorf("closed port: %+v", r)
	}
}

func TestPing(t *testing.T) {
	r := run(t, check{Type: checkparams.TypePing, Params: checkparams.Params{Address: "127.0.0.1"}}, "", time.Now())
	// Either the system allows ping to this user, or the reason says how to allow it.
	if !r.Up && r.Reason != "@ping_not_allowed" {
		t.Errorf("ping localhost: %+v", r)
	}
	t.Logf("ping localhost: up=%v %s %s", r.Up, r.Latency, r.Reason)
}

// Spec 080: a value inside a JSON answer, together with the status and the text expectations.
func TestHTTPJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			_, _ = w.Write([]byte(`{"status":"degraded","queue":{"depth":120},"items":[{"state":"up"}],"build.number":"7"}`))
		case "/html":
			_, _ = w.Write([]byte("<html>maintenance</html>"))
		case "/down":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer srv.Close()
	yes := true
	base := checkparams.Params{Method: "GET", ExpectedStatus: "200-299", ContentMatch: "contains", FollowRedirects: &yes, AuthKind: "none"}
	for name, tc := range map[string]struct {
		mutate func(*checkparams.Params)
		up     bool
		reason string
	}{
		"exists":  {func(p *checkparams.Params) { p.URL = srv.URL + "/api"; p.JSONPath = "queue.depth" }, true, ""},
		"missing": {func(p *checkparams.Params) { p.URL = srv.URL + "/api"; p.JSONPath = "queue.age" }, false, "@http_json_missing|queue.age"},
		"equals": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "status"
			p.JSONOp = "equals"
			p.JSONValue = "degraded"
		}, true, ""},
		"mismatch": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "status"
			p.JSONOp = "equals"
			p.JSONValue = "ok"
		}, false, "@http_json_equals|status|ok|degraded"},
		"not equals": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "status"
			p.JSONOp = "not_equals"
			p.JSONValue = "ok"
		}, true, ""},
		"not equals no": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "status"
			p.JSONOp = "not_equals"
			p.JSONValue = "degraded"
		}, false, "@http_json_not_equals|status|degraded|degraded"},
		"contains": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "status"
			p.JSONOp = "contains"
			p.JSONValue = "grad"
		}, true, ""},
		"less": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "queue.depth"
			p.JSONOp = "less_than"
			p.JSONValue = "100"
		}, false, "@http_json_less_than|queue.depth|100|120"},
		"less ok": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "queue.depth"
			p.JSONOp = "less_than"
			p.JSONValue = "500"
		}, true, ""},
		"greater": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "queue.depth"
			p.JSONOp = "greater_than"
			p.JSONValue = "100"
		}, true, ""},
		"greater no": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "queue.depth"
			p.JSONOp = "greater_than"
			p.JSONValue = "200"
		}, false, "@http_json_greater_than|queue.depth|200|120"},
		"index": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = "items[0].state"
			p.JSONOp = "equals"
			p.JSONValue = "up"
		}, true, ""},
		"quoted key": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.JSONPath = `"build.number"`
			p.JSONOp = "equals"
			p.JSONValue = "7"
		}, true, ""},
		"not json": {func(p *checkparams.Params) { p.URL = srv.URL + "/html"; p.JSONPath = "status" }, false, "@http_json_invalid"},
		// The status is checked first, then the text, then the JSON: all must hold.
		"status first": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/down"
			p.JSONPath = "status"
			p.JSONOp = "equals"
			p.JSONValue = "ok"
		}, false, "@http_status|503|200-299"},
		"text first": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.ExpectedContent = "absent"
			p.JSONPath = "status"
			p.JSONOp = "equals"
			p.JSONValue = "nope"
		}, false, "@http_content|absent"},
		"all hold": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/api"
			p.ExpectedContent = "degraded"
			p.JSONPath = "queue.depth"
			p.JSONOp = "greater_than"
			p.JSONValue = "1"
		}, true, ""},
	} {
		p := base
		tc.mutate(&p)
		r := run(t, check{Type: checkparams.TypeHTTP, Params: p}, "", time.Now())
		if r.Up != tc.up || r.Reason != tc.reason {
			t.Errorf("%s: %+v, want up=%v %q", name, r, tc.up, tc.reason)
		}
	}
}

func TestHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.Header.Get("X-Test") != "1" || string(body) != "ping" || r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte("status: healthy, version 3"))
		case "/moved":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	yes, no := true, false
	base := checkparams.Params{Method: "POST", Headers: map[string]string{"X-Test": "1"}, Body: "ping",
		ExpectedStatus: "200-299", ContentMatch: "contains", FollowRedirects: &yes, AuthKind: "bearer"}
	for name, tc := range map[string]struct {
		mutate func(*checkparams.Params)
		up     bool
		reason string
	}{
		"ok": {func(p *checkparams.Params) { p.URL = srv.URL + "/ok"; p.ExpectedContent = "healthy" }, true, ""},
		"regex": {func(p *checkparams.Params) {
			p.URL = srv.URL + "/ok"
			p.ContentMatch = "regex"
			p.ExpectedContent = `version \d+`
		}, true, ""},
		"content":     {func(p *checkparams.Params) { p.URL = srv.URL + "/ok"; p.ExpectedContent = "degraded" }, false, "@http_content|degraded"},
		"status":      {func(p *checkparams.Params) { p.URL = srv.URL + "/down" }, false, "@http_status|503|200-299"},
		"status list": {func(p *checkparams.Params) { p.URL = srv.URL + "/down"; p.ExpectedStatus = "200,503" }, true, ""},
		"no redirect": {func(p *checkparams.Params) { p.URL = srv.URL + "/moved"; p.FollowRedirects = &no }, false, "@http_status|302|200-299"},
		"redirect":    {func(p *checkparams.Params) { p.URL = srv.URL + "/moved"; p.Method = "GET" }, false, "@http_status|400|200-299"},
		"unreachable": {func(p *checkparams.Params) { p.URL = "http://127.0.0.1:1/" }, false, "@refused"},
	} {
		p := base
		tc.mutate(&p)
		r := run(t, check{Type: checkparams.TypeHTTP, Params: p}, "tok", time.Now())
		if r.Up != tc.up || !strings.Contains(r.Reason, tc.reason) {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// certFor makes a CA and a certificate for 127.0.0.1 expiring at notAfter.
func certFor(t *testing.T, notAfter time.Time) (tls.Certificate, string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(1000 * 24 * time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ = x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
}

func TestTLS(t *testing.T) {
	now := time.Now()
	cert, caPEM := certFor(t, now.Add(20*24*time.Hour))
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	c := check{Type: checkparams.TypeTLS, Params: checkparams.Params{Address: "127.0.0.1", Port: port,
		NoticeDays: 30, AlertDays: 14, TLSCAPEM: caPEM}}
	// 20 days left: inside the notice period, outside the alert period.
	if r := run(t, c, "", now); !r.Up || !r.NoticeDue || r.NotAfter.IsZero() {
		t.Errorf("20 days: %+v", r)
	}
	// Seen 10 days later, 10 days are left: inside the alert period.
	if r := run(t, c, "", now.Add(10*24*time.Hour)); r.Up || !strings.HasPrefix(r.Reason, "@tls_expires|9|") && !strings.HasPrefix(r.Reason, "@tls_expires|10|") {
		t.Errorf("10 days: %+v", r)
	}
	if r := run(t, c, "", now.Add(21*24*time.Hour)); r.Up || !strings.HasPrefix(r.Reason, "@tls_expired|") {
		t.Errorf("expired: %+v", r)
	}
	// Without the CA the chain does not verify.
	c.Params.TLSCAPEM = ""
	if r := run(t, c, "", now); r.Up || !strings.HasPrefix(r.Reason, "@tls_invalid|") {
		t.Errorf("unknown CA: %+v", r)
	}
	c.Params.TLSSkipVerify = true
	if r := run(t, c, "", now); !r.Up {
		t.Errorf("skip verify: %+v", r)
	}
}

// fakeDNS answers A queries for test.example. with 192.0.2.5, and MX with mail.example.
func fakeDNS(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true})
			b.EnableCompression()
			_ = b.StartQuestions()
			_ = b.Question(q)
			_ = b.StartAnswers()
			rh := dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60}
			if q.Name.String() == "test.example." {
				switch q.Type {
				case dnsmessage.TypeA:
					_ = b.AResource(rh, dnsmessage.AResource{A: [4]byte{192, 0, 2, 5}})
				case dnsmessage.TypeMX:
					_ = b.MXResource(rh, dnsmessage.MXResource{Pref: 10, MX: dnsmessage.MustNewName("mail.example.")})
				}
			}
			msg, _ := b.Finish()
			_, _ = pc.WriteTo(msg, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func TestDNS(t *testing.T) {
	server := fakeDNS(t)
	for name, tc := range map[string]struct {
		p      checkparams.Params
		up     bool
		reason string
	}{
		"A":       {checkparams.Params{Name: "test.example", RecordType: "A", Expected: "192.0.2.5"}, true, ""},
		"A wrong": {checkparams.Params{Name: "test.example", RecordType: "A", Expected: "192.0.2.6"}, false, "@dns_answer|192.0.2.5|192.0.2.6"},
		"MX":      {checkparams.Params{Name: "test.example", RecordType: "MX", Expected: "Mail.Example."}, true, ""},
		"missing": {checkparams.Params{Name: "nothing.example", RecordType: "A"}, false, "nothing.example"},
	} {
		tc.p.Server = server
		r := run(t, check{Type: checkparams.TypeDNS, Params: tc.p}, "", time.Now())
		if r.Up != tc.up || !strings.Contains(r.Reason, tc.reason) {
			t.Errorf("%s: %+v", name, r)
		}
	}
}
