// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentca

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/pem"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

type env struct {
	db     *db.DB
	sealer *secrets.Sealer
	clock  *clock.Fake
	ca     *CA
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: d, sealer: sealer, clock: clock.NewFake(time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC))}
	if e.ca, err = Open(ctx, d, sealer, e.clock); err != nil {
		t.Fatal(err)
	}
	return e
}

// csr makes a host key and a certificate request whose subject tries to claim another host.
func csr(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "someone-else"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func leafOf(t *testing.T, is Issued) *x509.Certificate {
	t.Helper()
	c, err := parseCert([]byte(is.PEM))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// record stores is as host's current certificate, as enrollment does, and refreshes the registry.
func (e *env) record(t *testing.T, host string, is Issued) {
	t.Helper()
	err := e.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO hosts (name, address, created_at, updated_at) VALUES (?, '192.0.2.10', 'x', 'x')`, host); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO agents (host_id, cert_serial, cert_not_after, arch, enrolled_at)
			VALUES ((SELECT id FROM hosts WHERE name = ?), ?, ?, 'amd64', 'x')
			ON CONFLICT (host_id) DO UPDATE SET cert_serial = excluded.cert_serial`, host, is.Serial, db.FormatTime(is.NotAfter))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ca.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCreatesOnceAndKeepsTheCA(t *testing.T) {
	e := newEnv(t)
	again, err := Open(ctx, e.db, e.sealer, e.clock)
	if err != nil {
		t.Fatal(err)
	}
	if string(again.CertPEM()) != string(e.ca.CertPEM()) {
		t.Error("reopening created a new CA")
	}
	if !e.ca.cert.IsCA || e.ca.cert.NotAfter.Sub(e.clock.Now()) < 19*365*24*time.Hour {
		t.Errorf("CA: IsCA %v, until %v", e.ca.cert.IsCA, e.ca.cert.NotAfter)
	}
	var sealed []byte
	if err := e.db.Read().QueryRow(`SELECT key FROM agent_ca`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := x509.ParsePKCS8PrivateKey(sealed); err == nil {
		t.Error("the CA key is stored in clear")
	}
	other, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "other.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, e.db, other, e.clock); err == nil {
		t.Error("opened the CA with another secrets key")
	}
}

func TestServerCertificate(t *testing.T) {
	e := newEnv(t)
	leaf := e.ca.ServerCertificate().Leaf
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: agentproto.ServerName, Roots: e.ca.Pool(), CurrentTime: e.clock.Now()}); err != nil {
		t.Errorf("server certificate does not verify for %s: %v", agentproto.ServerName, err)
	}
	if renewed, err := e.ca.RenewServerIfDue(ctx); err != nil || renewed {
		t.Errorf("renewed a new certificate: %v %v", renewed, err)
	}
	e.clock.Advance(245 * 24 * time.Hour) // past two thirds of a year
	if renewed, err := e.ca.RenewServerIfDue(ctx); err != nil || !renewed {
		t.Fatalf("not renewed at two thirds: %v %v", renewed, err)
	}
	next := e.ca.ServerCertificate().Leaf
	if next.SerialNumber.Cmp(leaf.SerialNumber) == 0 || !next.NotAfter.After(leaf.NotAfter) {
		t.Error("renewal kept the old certificate")
	}
	again, err := Open(ctx, e.db, e.sealer, e.clock)
	if err != nil {
		t.Fatal(err)
	}
	if again.ServerCertificate().Leaf.SerialNumber.Cmp(next.SerialNumber) != 0 {
		t.Error("the renewed certificate was not stored")
	}
}

func TestSignTakesTheHostFromTheCaller(t *testing.T) {
	e := newEnv(t)
	is, err := e.ca.Sign(csr(t), "web1")
	if err != nil {
		t.Fatal(err)
	}
	leaf := leafOf(t, is)
	if leaf.Subject.CommonName != "web1" {
		t.Errorf("subject %q: the request's subject leaked into the certificate", leaf.Subject.CommonName)
	}
	if got := leaf.NotAfter.Sub(e.clock.Now()); got != agentproto.CertLifetime {
		t.Errorf("lifetime %v", got)
	}
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("key usage %v", leaf.ExtKeyUsage)
	}
}

func TestSignRefusesBadRequests(t *testing.T) {
	e := newEnv(t)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, rsaKey)
	rsaCSR := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
	good := csr(t)
	block, _ := pem.Decode(good)
	block.Bytes[len(block.Bytes)-3] ^= 0xff // break the signature
	tampered := pem.EncodeToMemory(block)
	for name, in := range map[string][]byte{
		"garbage":  []byte("not pem"),
		"rsa key":  rsaCSR,
		"tampered": tampered,
		"cert":     e.ca.CertPEM(),
	} {
		if _, err := e.ca.Sign(in, "web1"); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: %v, want ErrBadRequest", name, err)
		}
	}
}

func TestIdentify(t *testing.T) {
	e := newEnv(t)
	current, err := e.ca.Sign(csr(t), "web1")
	if err != nil {
		t.Fatal(err)
	}
	e.record(t, "web1", current)
	if host, err := e.ca.Identify(leafOf(t, current)); err != nil || host != "web1" {
		t.Fatalf("current certificate: %q %v", host, err)
	}

	t.Run("no certificate", func(t *testing.T) {
		if _, err := e.ca.Identify(nil); !errors.Is(err, ErrNoCertificate) {
			t.Error(err)
		}
	})
	t.Run("unknown serial", func(t *testing.T) {
		never, _ := e.ca.Sign(csr(t), "web1") // signed but never recorded
		if _, err := e.ca.Identify(leafOf(t, never)); !errors.Is(err, ErrNotCurrent) {
			t.Error(err)
		}
	})
	t.Run("wrong CA", func(t *testing.T) {
		other := newEnv(t)
		foreign, _ := other.ca.Sign(csr(t), "web1")
		if _, err := e.ca.Identify(leafOf(t, foreign)); !errors.Is(err, ErrUnknownCA) {
			t.Error(err)
		}
	})
	t.Run("replaced", func(t *testing.T) {
		next, _ := e.ca.Sign(csr(t), "web1")
		e.record(t, "web1", next) // a new install command for the same host
		if _, err := e.ca.Identify(leafOf(t, current)); !errors.Is(err, ErrNotCurrent) {
			t.Errorf("old certificate after replacement: %v", err)
		}
		if host, err := e.ca.Identify(leafOf(t, next)); err != nil || host != "web1" {
			t.Errorf("new certificate: %q %v", host, err)
		}
		current = next
	})
	t.Run("revoked", func(t *testing.T) {
		err := e.db.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`DELETE FROM hosts WHERE name = 'web1'`)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.ca.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ca.Identify(leafOf(t, current)); !errors.Is(err, ErrNotCurrent) {
			t.Errorf("certificate of a removed host: %v", err)
		}
	})
}

// TestIdentifyChecksTheSubject: a serial recorded for one host does not let a certificate naming
// another host through.
func TestIdentifyChecksTheSubject(t *testing.T) {
	e := newEnv(t)
	is, _ := e.ca.Sign(csr(t), "web2")
	e.record(t, "web1", is)
	if _, err := e.ca.Identify(leafOf(t, is)); !errors.Is(err, ErrNotCurrent) {
		t.Error(err)
	}
}

func TestIdentifyExpired(t *testing.T) {
	e := newEnv(t)
	is, _ := e.ca.Sign(csr(t), "web1")
	e.record(t, "web1", is)
	e.clock.Advance(agentproto.CertLifetime + time.Minute)
	if _, err := e.ca.Identify(leafOf(t, is)); !errors.Is(err, ErrExpired) {
		t.Error(err)
	}
}

// TestCurrent: the per-request check of a connection whose chain the handshake verified catches
// what changes while it stays open: expiry, replacement, removal, and a subject that is not the
// serial's host.
func TestCurrent(t *testing.T) {
	e := newEnv(t)
	is, _ := e.ca.Sign(csr(t), "web1")
	e.record(t, "web1", is)
	if host, err := e.ca.Current(leafOf(t, is)); err != nil || host != "web1" {
		t.Fatalf("current certificate: %q %v", host, err)
	}
	if _, err := e.ca.Current(nil); !errors.Is(err, ErrNoCertificate) {
		t.Error(err)
	}
	other, _ := e.ca.Sign(csr(t), "web2")
	e.record(t, "web1", other)
	if _, err := e.ca.Current(leafOf(t, is)); !errors.Is(err, ErrNotCurrent) {
		t.Errorf("replaced certificate: %v", err)
	}
	if _, err := e.ca.Current(leafOf(t, other)); !errors.Is(err, ErrNotCurrent) {
		t.Errorf("subject of another host: %v", err)
	}
	next, _ := e.ca.Sign(csr(t), "web1")
	e.record(t, "web1", next)
	e.clock.Advance(agentproto.CertLifetime + time.Minute)
	if _, err := e.ca.Current(leafOf(t, next)); !errors.Is(err, ErrExpired) {
		t.Errorf("expired certificate: %v", err)
	}
}

// TestIdentifyAfterARename (spec 036): a certificate keeps the common name it was issued with, so
// after the host is renamed it is still the host's under the names the host had; it is no one's
// under any other.
func TestIdentifyAfterARename(t *testing.T) {
	e := newEnv(t)
	is, _ := e.ca.Sign(csr(t), "web1")
	e.record(t, "web1", is)
	rename := func(from, to string) {
		t.Helper()
		err := e.db.Write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO host_aliases (alias, host_id, renamed_at) SELECT name, id, 'x' FROM hosts WHERE name = ?`, from); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE hosts SET name = ? WHERE name = ?`, to, from)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.ca.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rename("web1", "web2")
	if host, err := e.ca.Identify(leafOf(t, is)); err != nil || host != "web2" {
		t.Fatalf("after the rename: %q %v, want web2", host, err)
	}
	rename("web2", "web3")
	if host, err := e.ca.Identify(leafOf(t, is)); err != nil || host != "web3" {
		t.Fatalf("after two renames: %q %v, want web3", host, err)
	}
	// A certificate for a name the host never had is refused, even with the host's serial.
	other, _ := e.ca.Sign(csr(t), "db1")
	e.record(t, "web3", other)
	if _, err := e.ca.Identify(leafOf(t, other)); !errors.Is(err, ErrNotCurrent) {
		t.Errorf("a certificate named db1 for web3: %v", err)
	}
}

// TestRefreshesSwapInTheOrderTheyStarted: a refresh that read the table before a renewal cannot
// install its older registry after the refresh that read the renewal, or the renewed agent is
// refused until some later change (#701).
func TestRefreshesSwapInTheOrderTheyStarted(t *testing.T) {
	e := newEnv(t)
	first, _ := e.ca.Sign(csr(t), "web1")
	e.record(t, "web1", first)
	paused, resume := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	afterRegistryRead = func() {
		if calls.Add(1) == 1 {
			close(paused)
			<-resume
		}
	}
	t.Cleanup(func() { afterRegistryRead = func() {} })
	olderDone := make(chan struct{})
	go func() { _ = e.ca.Refresh(ctx); close(olderDone) }()
	<-paused // the older refresh has read the table, with first in it
	next, _ := e.ca.Sign(csr(t), "web1")
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE agents SET cert_serial = ?`, next.Serial)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	newerDone := make(chan struct{})
	go func() { _ = e.ca.Refresh(ctx); close(newerDone) }()
	select {
	case <-newerDone: // unordered, the newer refresh swaps first
	case <-time.After(200 * time.Millisecond):
	}
	close(resume)
	<-olderDone
	<-newerDone
	if host, err := e.ca.Current(leafOf(t, next)); err != nil || host != "web1" {
		t.Errorf("the renewed certificate after both refreshes: %q %v", host, err)
	}
}
