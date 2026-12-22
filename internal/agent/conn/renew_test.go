// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package conn

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// testCA is an agent CA that signs the server's certificate and the agent's.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(100 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &testCA{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// sign makes a certificate for pub: the server's when server, else an agent's, valid for 90 days.
func (ca *testCA) sign(t *testing.T, pub any, serial int64, server bool) string {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "web1"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(agentproto.CertLifetime),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if server {
		tmpl.DNSNames, tmpl.ExtKeyUsage = []string{agentproto.ServerName}, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, pub, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

type nopHandler struct{}

func (nopHandler) Connected()                 {}
func (nopHandler) Request(agentproto.Request) {}

// A renewal while the stream is open is used from the next stream on. The connection the stream
// ran on still carries the old certificate, and the heartbeats keep it busy, so it would otherwise
// live on until the old certificate expires and the server refuses every request on it.
func TestRenewalIsUsedByTheNextStream(t *testing.T) {
	ca := newTestCA(t)
	serverKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	serverPair, err := tls.X509KeyPair([]byte(ca.sign(t, &serverKey.PublicKey, 100, true)), pemKey(t, serverKey))
	if err != nil {
		t.Fatal(err)
	}
	streams := make(chan int64, 8) // the serial each stream was opened with
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case agentproto.PathStream:
			streams <- r.TLS.PeerCertificates[0].SerialNumber.Int64()
			_ = json.NewEncoder(w).Encode(agentproto.Hello{Type: agentproto.TypeHello, Accepted: true})
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case agentproto.PathRenew:
			var req agentproto.RenewRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			block, _ := pem.Decode([]byte(req.CSR))
			csr, err := x509.ParseCertificateRequest(block.Bytes)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(agentproto.Certificate{Certificate: ca.sign(t, csr.PublicKey, 2, false), CA: ca.pem, Host: "web1"})
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{serverPair}, ClientAuth: tls.RequireAnyClientCert}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err := saveIdentity(dir, key, agentproto.Certificate{Certificate: ca.sign(t, &key.PublicKey, 1, false), CA: ca.pem, Host: "web1"}); err != nil {
		t.Fatal(err)
	}
	c, err := Open(Config{ServerURL: srv.URL, StateDir: dir, Version: "0.9.0", Arch: "amd64",
		Log: slog.New(slog.DiscardHandler), HeartbeatInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx, nopHandler{}) }()
	defer func() { cancel(); <-done }()
	next := func() int64 {
		t.Helper()
		select {
		case s := <-streams:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("no stream")
			return 0
		}
	}
	if s := next(); s != 1 {
		t.Fatalf("first stream with serial %d", s)
	}
	if err := c.renew(ctx); err != nil {
		t.Fatal(err)
	}
	if s := next(); s != 2 {
		t.Errorf("the stream after the renewal was opened with serial %d, want the new certificate's", s)
	}
}

func pemKey(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
}
