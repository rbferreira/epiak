// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package tlscert gives Epiak a TLS certificate from the first start (FR-001a): a self-signed one
// generated on the spot, or one the administrator installs, swapped in without a restart.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// File names inside the TLS directory.
const (
	CertFile = "cert.pem"
	KeyFile  = "key.pem"
)

// ErrInvalid wraps every reason a certificate and key pair is refused (unparsable, mismatched,
// not valid now), so callers can tell a bad upload from a disk error.
var ErrInvalid = errors.New("tlscert: invalid certificate or key")

// selfSignedValidity stays under the 825-day limit browsers accept for leaf certificates.
const selfSignedValidity = 825 * 24 * time.Hour

// Info describes the certificate in use, for the start log and the /tls endpoint.
type Info struct {
	Subject      string    `json:"subject"`
	DNSNames     []string  `json:"dns_names"`
	NotAfter     time.Time `json:"not_after"`
	SelfSigned   bool      `json:"self_signed"`
	Fingerprint  string    `json:"fingerprint_sha256"` // of the certificate, hex with colons
	PublicKeyPin string    `json:"public_key_pin"`     // sha256//<base64 of the SPKI hash>, for curl --pinnedpubkey
}

// Store serves the current certificate and swaps it when a new valid pair is installed.
type Store struct {
	dir  string
	mu   sync.RWMutex
	cert *tls.Certificate
	info Info
}

// Open loads the pair in dir, or generates a self-signed one for hosts when there is none.
// hosts are the names and addresses the certificate should cover. A pair that is out of date is
// served all the same, and Valid says so: refusing it would stop all monitoring at a restart. The
// self-signed one is Epiak's own, and is made again once it has expired.
func Open(dir string, hosts []string, now time.Time) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("tlscert: %w", err)
	}
	s := &Store{dir: dir}
	finishInstall(dir)
	certPEM, err := os.ReadFile(filepath.Join(dir, CertFile))
	if errors.Is(err, os.ErrNotExist) {
		certPEM, keyPEM, err := SelfSigned(hosts, now)
		if err != nil {
			return nil, err
		}
		if err := s.Install(certPEM, keyPEM, now); err != nil {
			return nil, err
		}
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tlscert: %w", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, KeyFile))
	if err != nil {
		return nil, fmt.Errorf("tlscert: %w", err)
	}
	cert, info, err := load(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if info.SelfSigned && now.After(info.NotAfter) {
		certPEM, keyPEM, err := SelfSigned(hosts, now)
		if err != nil {
			return nil, err
		}
		if err := s.Install(certPEM, keyPEM, now); err != nil {
			return nil, err
		}
		return s, nil
	}
	s.cert, s.info = cert, info
	return s, nil
}

// Valid says whether the pair in use is valid at now, with ErrInvalid when it is not: Open serves
// one out of date rather than not start.
func (s *Store) Valid(now time.Time) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return current(s.cert.Leaf, now)
}

// Install validates a PEM certificate and key, writes them to the directory and starts serving
// them. An invalid, expired or mismatched pair is refused and the current one stays in use. Both
// are written beside the files first: a crash between the two renames leaves the new key with the
// new certificate waiting, which the next Open puts in place (finishInstall).
func (s *Store) Install(certPEM, keyPEM []byte, now time.Time) error {
	if _, _, err := parse(certPEM, keyPEM, now); err != nil {
		return err
	}
	certPath, keyPath := filepath.Join(s.dir, CertFile), filepath.Join(s.dir, KeyFile)
	if err := os.WriteFile(certPath+".tmp", certPEM, 0o644); err != nil {
		return fmt.Errorf("tlscert: %w", err)
	}
	if err := writeAtomic(keyPath, keyPEM, 0o600); err != nil {
		return err
	}
	if err := os.Rename(certPath+".tmp", certPath); err != nil {
		return fmt.Errorf("tlscert: %w", err)
	}
	return s.set(certPEM, keyPEM, now)
}

// finishInstall puts in place a certificate an Install wrote but did not rename, when it is the one
// of the key in place: the crash came between the two renames.
func finishInstall(dir string) {
	certPath := filepath.Join(dir, CertFile)
	certPEM, err := os.ReadFile(certPath + ".tmp")
	if err != nil {
		return
	}
	if keyPEM, err := os.ReadFile(filepath.Join(dir, KeyFile)); err == nil {
		if _, _, err := load(certPEM, keyPEM); err == nil {
			_ = os.Rename(certPath+".tmp", certPath)
		}
	}
}

func (s *Store) set(certPEM, keyPEM []byte, now time.Time) error {
	cert, info, err := parse(certPEM, keyPEM, now)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cert, s.info = cert, info
	s.mu.Unlock()
	return nil
}

// GetCertificate is for tls.Config.GetCertificate: every new connection gets the current pair.
func (s *Store) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cert, nil
}

// Info describes the certificate in use.
func (s *Store) Info() Info {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.info
}

// Check validates a certificate and key as Install does, without installing them, and describes
// the certificate (spec 006, research R10): the screen shows what will be served before switching.
func Check(certPEM, keyPEM []byte, now time.Time) (Info, error) {
	_, info, err := parse(certPEM, keyPEM, now)
	return info, err
}

// parse checks that the pair matches, the leaf is currently valid, and returns it with its Info.
func parse(certPEM, keyPEM []byte, now time.Time) (*tls.Certificate, Info, error) {
	pair, info, err := load(certPEM, keyPEM)
	if err != nil {
		return nil, Info{}, err
	}
	if err := current(pair.Leaf, now); err != nil {
		return nil, Info{}, err
	}
	return pair, info, nil
}

// load checks that the pair matches and returns it with its Info, whatever its dates.
func load(certPEM, keyPEM []byte) (*tls.Certificate, Info, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, Info{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, Info{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	pair.Leaf = leaf
	return &pair, describe(leaf), nil
}

// current says whether leaf is valid at now.
func current(leaf *x509.Certificate, now time.Time) error {
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return fmt.Errorf("%w: valid only from %s to %s", ErrInvalid,
			leaf.NotBefore.UTC().Format(time.RFC3339), leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	return nil
}

func describe(leaf *x509.Certificate) Info {
	certSum := sha256.Sum256(leaf.Raw)
	spkiSum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	hexSum := strings.ToUpper(hex.EncodeToString(certSum[:]))
	pairs := make([]string, 0, len(hexSum)/2)
	for i := 0; i < len(hexSum); i += 2 {
		pairs = append(pairs, hexSum[i:i+2])
	}
	return Info{
		Subject:      leaf.Subject.String(),
		DNSNames:     leaf.DNSNames,
		NotAfter:     leaf.NotAfter,
		SelfSigned:   isSelfSigned(leaf),
		Fingerprint:  strings.Join(pairs, ":"),
		PublicKeyPin: "sha256//" + base64.StdEncoding.EncodeToString(spkiSum[:]),
	}
}

// isSelfSigned reports whether leaf is signed by its own key. CheckSignatureFrom cannot be used:
// it requires the parent to be a CA, which a self-signed server certificate is not.
func isSelfSigned(leaf *x509.Certificate) bool {
	return leaf.Issuer.String() == leaf.Subject.String() &&
		leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil
}

// SelfSigned creates an ECDSA P-256 certificate and key covering hosts (names and IP addresses),
// valid from one hour before now, to tolerate small clock differences, for 825 days.
func SelfSigned(hosts []string, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("tlscert: key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, fmt.Errorf("tlscert: serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Epiak self-signed", Organization: []string{"Epiak"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(selfSignedValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("tlscert: certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("tlscert: key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// DefaultHosts returns the names and addresses a self-signed certificate should cover: the
// machine's hostname, localhost, and every non-link-local address of its interfaces.
func DefaultHosts() []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if name, err := os.Hostname(); err == nil && name != "" {
		hosts = append(hosts, name)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return hosts
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() || ipnet.IP.IsLinkLocalUnicast() {
			continue
		}
		hosts = append(hosts, ipnet.IP.String())
	}
	return hosts
}

// writeAtomic writes through a temporary file and a rename, so a crash never leaves half a key.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return fmt.Errorf("tlscert: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("tlscert: %w", err)
	}
	return nil
}
