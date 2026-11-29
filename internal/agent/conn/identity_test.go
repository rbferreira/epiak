// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package conn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// issue makes a CA and a certificate of it for a new key.
func issue(t *testing.T, serial int64) (*ecdsa.PrivateKey, agentproto.Certificate) {
	t.Helper()
	return issueAt(t, serial, time.Now().Add(-time.Hour))
}

// issueAt is issue with the certificate valid from notBefore.
func issueAt(t *testing.T, serial int64, notBefore time.Time) (*ecdsa.PrivateKey, agentproto.Certificate) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "web1"},
		NotBefore: notBefore, NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return key, agentproto.Certificate{
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		CA:          string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		Host:        "web1",
	}
}

// legacyWrite stores an identity the way the previous release did: three files.
func legacyWrite(t *testing.T, dir string, key *ecdsa.PrivateKey, cert agentproto.Certificate) {
	t.Helper()
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	for name, data := range map[string][]byte{
		keyFile:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
		certFile: []byte(cert.Certificate),
		caFile:   []byte(cert.CA),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIdentityLayouts(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadIdentity(dir); err == nil {
		t.Error("an empty directory loaded")
	}
	// An identity written by the previous release loads.
	key, cert := issue(t, 10)
	legacyWrite(t, dir, key, cert)
	id, err := loadIdentity(dir)
	if err != nil || id.leaf.SerialNumber.Int64() != 10 {
		t.Fatalf("previous layout: %v", err)
	}
	// A new write wins over it, and the three files still follow it.
	key2, cert2 := issue(t, 11)
	if err := saveIdentity(dir, key2, cert2); err != nil {
		t.Fatal(err)
	}
	if id, err = loadIdentity(dir); err != nil || id.leaf.SerialNumber.Int64() != 11 {
		t.Fatalf("new layout: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, bundleFile)); err != nil {
		t.Fatal(err)
	}
	if id, err = loadIdentity(dir); err != nil || id.leaf.SerialNumber.Int64() != 11 {
		t.Fatalf("the three files after a save: %v", err)
	}
}

// After a rollback to the release that writes only the three files, a renewal there leaves the
// bundle behind; on the way back up the newer certificate must win, or the agent presents a serial
// the server no longer accepts.
func TestIdentityNewerCertificateWinsAfterARollback(t *testing.T) {
	dir := t.TempDir()
	key, cert := issueAt(t, 20, time.Now().Add(-2*time.Hour))
	if err := saveIdentity(dir, key, cert); err != nil {
		t.Fatal(err)
	}
	key2, cert2 := issueAt(t, 21, time.Now().Add(-time.Hour))
	legacyWrite(t, dir, key2, cert2) // the earlier release renews
	id, err := loadIdentity(dir)
	if err != nil || id.leaf.SerialNumber.Int64() != 21 {
		t.Fatalf("after a rollback and a renewal: serial %v, %v; want 21", id, err)
	}
}

// TestSaveIdentityInterrupted fails each file system call of a renewal's save in turn, and checks
// that what is on disk still loads, whole and matching: the old identity or the new one.
func TestSaveIdentityInterrupted(t *testing.T) {
	oldWrite, oldRename := writeTemp, renameFile
	t.Cleanup(func() { writeTemp, renameFile = oldWrite, oldRename })
	errCrash := errors.New("crash")

	// First count the calls of an uninterrupted save.
	count := 0
	writeTemp = func(p string, d []byte, m os.FileMode) error { count++; return oldWrite(p, d, m) }
	renameFile = func(a, b string) error { count++; return oldRename(a, b) }
	key2, cert2 := issue(t, 21)
	if err := saveIdentity(t.TempDir(), key2, cert2); err != nil {
		t.Fatal(err)
	}
	total := count

	for _, layout := range []string{"legacy", "bundle"} {
		for failAt := 1; failAt <= total; failAt++ {
			dir := t.TempDir()
			keyOld, certOld := issue(t, 20)
			writeTemp, renameFile = oldWrite, oldRename
			if layout == "legacy" {
				legacyWrite(t, dir, keyOld, certOld)
			} else if err := saveIdentity(dir, keyOld, certOld); err != nil {
				t.Fatal(err)
			}
			n := 0
			writeTemp = func(p string, d []byte, m os.FileMode) error {
				if n++; n == failAt {
					return errCrash
				}
				return oldWrite(p, d, m)
			}
			renameFile = func(a, b string) error {
				if n++; n == failAt {
					return errCrash
				}
				return oldRename(a, b)
			}
			keyNew, certNew := issue(t, 21)
			if err := saveIdentity(dir, keyNew, certNew); !errors.Is(err, errCrash) {
				t.Fatalf("%s, step %d: %v", layout, failAt, err)
			}
			writeTemp, renameFile = oldWrite, oldRename
			id, err := loadIdentity(dir)
			if err != nil {
				t.Fatalf("%s, step %d: the identity does not load: %v", layout, failAt, err)
			}
			if s := id.leaf.SerialNumber.Int64(); s != 20 && s != 21 {
				t.Errorf("%s, step %d: serial %d", layout, failAt, s)
			}
		}
	}
}
