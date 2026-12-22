// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package tlscert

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
)

// issued is a pair signed by a CA of its own, as an installed certificate is, valid from..to.
func issued(t *testing.T, from, to time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Example CA"}, NotBefore: from, NotAfter: to,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "epiak.example.com"},
		DNSNames: []string{"epiak.example.com"}, NotBefore: from, NotAfter: to, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

func writePair(t *testing.T, dir string, certPEM, keyPEM []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, CertFile), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, KeyFile), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
}

// #645: an installed certificate nobody renewed is still served after a restart, and the start says
// it is out of date: refusing it stopped all monitoring.
func TestOpenServesAnInstalledCertificateOutOfDate(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := issued(t, now.Add(-100*24*time.Hour), now.Add(-10*24*time.Hour))
	writePair(t, dir, certPEM, keyPEM)
	s, err := Open(dir, []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if s.Info().SelfSigned || !s.Info().NotAfter.Before(now) {
		t.Errorf("not the installed certificate: %+v", s.Info())
	}
	if err := s.Valid(now); !errors.Is(err, ErrInvalid) {
		t.Errorf("Valid: %v, want ErrInvalid", err)
	}
	if c, _ := s.GetCertificate(nil); c == nil {
		t.Error("nothing served")
	}
}

// The self-signed certificate is Epiak's own: out of date, it is made again.
func TestOpenRenewsAnExpiredSelfSigned(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM, err := SelfSigned([]string{"localhost"}, now.Add(-2*selfSignedValidity))
	if err != nil {
		t.Fatal(err)
	}
	writePair(t, dir, certPEM, keyPEM)
	s, err := Open(dir, []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Info().SelfSigned || s.Valid(now) != nil || s.Info().NotAfter.Sub(now) != selfSignedValidity {
		t.Errorf("not renewed: %+v", s.Info())
	}
	again, err := Open(dir, []string{"localhost"}, now.Add(time.Hour))
	if err != nil || again.Info().Fingerprint != s.Info().Fingerprint {
		t.Errorf("the renewed certificate was not stored: %v", err)
	}
}

// A crash between the two writes of Install leaves the new key beside the old certificate, with the
// new certificate written but not in place: the next start finishes the install.
func TestOpenFinishesAnInterruptedInstall(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir, []string{"localhost"}, now); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM := issued(t, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	if err := os.WriteFile(filepath.Join(dir, KeyFile), keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, CertFile+".tmp"), certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := Check(certPEM, keyPEM, now); s.Info().Fingerprint != want.Fingerprint {
		t.Errorf("serving %+v, want the installed one", s.Info())
	}
}
