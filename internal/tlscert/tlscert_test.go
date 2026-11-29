// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package tlscert

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)

func TestFirstStartGeneratesSelfSigned(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	s, err := Open(dir, []string{"epiak.example.com", "192.0.2.10", "2001:db8::10"}, now)
	if err != nil {
		t.Fatal(err)
	}
	info := s.Info()
	if !info.SelfSigned {
		t.Error("not marked self-signed")
	}
	if !slices.Equal(info.DNSNames, []string{"epiak.example.com"}) {
		t.Errorf("DNS names = %v", info.DNSNames)
	}
	cert, _ := s.GetCertificate(nil)
	var ips []string
	for _, ip := range cert.Leaf.IPAddresses {
		ips = append(ips, ip.String())
	}
	if !slices.Equal(ips, []string{"192.0.2.10", "2001:db8::10"}) {
		t.Errorf("IP addresses = %v", ips)
	}
	if got := info.NotAfter.Sub(now); got != selfSignedValidity {
		t.Errorf("validity = %v", got)
	}
	// The pin is what the agent install command passes to curl --pinnedpubkey (ADR-0008).
	spki := sha256.Sum256(cert.Leaf.RawSubjectPublicKeyInfo)
	if info.PublicKeyPin != "sha256//"+base64.StdEncoding.EncodeToString(spki[:]) {
		t.Errorf("pin = %s", info.PublicKeyPin)
	}
	if parts := strings.Split(info.Fingerprint, ":"); len(parts) != 32 {
		t.Errorf("fingerprint %q is not 32 hex pairs", info.Fingerprint)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, KeyFile))
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("key file mode = %v, err %v", st.Mode().Perm(), err)
		}
	}
}

func TestReopenKeepsTheSameCertificate(t *testing.T) {
	dir := t.TempDir()
	a, err := Open(dir, []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir, []string{"localhost"}, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if a.Info().Fingerprint != b.Info().Fingerprint {
		t.Error("a second start generated a new certificate")
	}
}

func TestInstallSwapsWithoutRestart(t *testing.T) {
	s, err := Open(t.TempDir(), []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	old := s.Info().Fingerprint
	certPEM, keyPEM, err := SelfSigned([]string{"new.example.com"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Install(certPEM, keyPEM, now); err != nil {
		t.Fatal(err)
	}
	if s.Info().Fingerprint == old || !slices.Equal(s.Info().DNSNames, []string{"new.example.com"}) {
		t.Fatalf("certificate not swapped: %+v", s.Info())
	}
}

func TestInvalidPairsAreRefusedAndTheOldOneStays(t *testing.T) {
	s, err := Open(t.TempDir(), []string{"localhost"}, now)
	if err != nil {
		t.Fatal(err)
	}
	old := s.Info().Fingerprint
	certA, _, _ := SelfSigned([]string{"a.example.com"}, now)
	_, keyB, _ := SelfSigned([]string{"b.example.com"}, now)
	expiredCert, expiredKey, _ := SelfSigned([]string{"old.example.com"}, now.Add(-2*selfSignedValidity))
	for name, pair := range map[string][2][]byte{
		"mismatched key": {certA, keyB},
		"expired":        {expiredCert, expiredKey},
		"garbage":        {[]byte("not pem"), []byte("not pem")},
	} {
		if err := s.Install(pair[0], pair[1], now); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
		if s.Info().Fingerprint != old {
			t.Fatalf("%s: the serving certificate changed", name)
		}
	}
}

func TestServesTLS(t *testing.T) {
	s, err := Open(t.TempDir(), []string{"127.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: s.GetCertificate, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_ = c.(*tls.Conn).Handshake()
			_ = c.Close()
		}
	}()
	// Skipping verification is the point: the test inspects which certificate was served.
	conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	served := conn.ConnectionState().PeerCertificates[0]
	want, _ := s.GetCertificate(nil)
	if !served.Equal(want.Leaf) {
		t.Error("served a different certificate")
	}
}

func TestDefaultHostsIncludesLocalhost(t *testing.T) {
	hosts := DefaultHosts()
	if !slices.Contains(hosts, "localhost") || !slices.Contains(hosts, "127.0.0.1") {
		t.Fatalf("hosts = %v", hosts)
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil && ip.IsLinkLocalUnicast() {
			t.Errorf("link-local address %s included", h)
		}
	}
}
