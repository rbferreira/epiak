// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentca is Epiak's certificate authority for agents (spec 003, research R3 and R4): it
// signs each agent's certificate request at enrollment and renewal, issues the server certificate
// agents connect to under agentproto.ServerName, and tells which host a client certificate
// belongs to, refusing any certificate that is not the one currently recorded for its host.
package agentca

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

const (
	caLifetime     = 20 * 365 * 24 * time.Hour
	serverLifetime = 365 * 24 * time.Hour
	// backdate makes a new certificate valid an hour before it was made, so a host whose clock is
	// a little behind still accepts it.
	backdate = time.Hour
)

// Associated data binding each sealed key to its column.
var (
	keyAD       = []byte("agent_ca/key")
	serverKeyAD = []byte("agent_ca/server_key")
)

// Errors of Identify. A caller answers all of them the same way (certificate_refused); they are
// distinct for the log and the tests.
var (
	ErrNoCertificate = errors.New("agentca: no client certificate")
	ErrUnknownCA     = errors.New("agentca: certificate not issued by the agent CA")
	ErrExpired       = errors.New("agentca: certificate expired or not yet valid")
	ErrNotCurrent    = errors.New("agentca: certificate is not the host's current one")
)

// ErrBadRequest means a certificate request was malformed, badly signed or had the wrong key.
var ErrBadRequest = errors.New("agentca: invalid certificate request")

// CA holds the agent CA and the server certificate, and the registry of current serials.
type CA struct {
	db     *db.DB
	sealer *secrets.Sealer
	clock  clock.Clock

	cert    *x509.Certificate
	certPEM []byte
	key     *ecdsa.PrivateKey
	pool    *x509.CertPool

	// refreshMu holds a whole Refresh, its read and its swap: the last to start is the last to
	// install what it read (#701).
	refreshMu sync.Mutex

	mu       sync.RWMutex
	server   *tls.Certificate
	bySerial map[string]string // serial (hex) -> host name
	// prevSerial maps the serial a renewal replaced to its host. It is accepted until the host
	// first uses its new certificate: an agent that never received the renewal's answer still holds
	// only the old one. hasPrev says which hosts are in that window.
	prevSerial map[string]string
	hasPrev    map[string]bool
	// oldNames maps a host to the names it had before it was renamed (spec 036): a certificate
	// keeps the common name it was issued with, so it is still the host's under any of them.
	oldNames map[string]map[string]bool
}

// Open loads the agent CA, creating it at first start (research R3), and loads the serial
// registry.
func Open(ctx context.Context, d *db.DB, sealer *secrets.Sealer, clk clock.Clock) (*CA, error) {
	c := &CA{db: d, sealer: sealer, clock: clk}
	var certPEM, serverPEM string
	var sealedKey, sealedServerKey []byte
	err := d.Write(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT cert, key, server_cert, server_key FROM agent_ca WHERE id = 1`).
			Scan(&certPEM, &sealedKey, &serverPEM, &sealedServerKey)
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return c.create(ctx, tx, &certPEM, &sealedKey, &serverPEM, &sealedServerKey)
	})
	if err != nil {
		return nil, fmt.Errorf("agentca: open: %w", err)
	}
	if err := c.load(certPEM, sealedKey); err != nil {
		return nil, err
	}
	if err := c.setServer(serverPEM, sealedServerKey); err != nil {
		return nil, err
	}
	if err := c.Refresh(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// create makes the CA and the first server certificate and stores them.
func (c *CA) create(ctx context.Context, tx *sql.Tx, certPEM *string, sealedKey *[]byte, serverPEM *string, sealedServerKey *[]byte) error {
	now := c.clock.Now()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := newSerial()
	if err != nil {
		return err
	}
	id := SerialOf(serial)
	if len(id) > 8 {
		id = id[:8]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Epiak agent CA " + id, Organization: []string{"Epiak"}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(caLifetime),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	*certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	if *sealedKey, err = c.sealKey(key, keyAD); err != nil {
		return err
	}
	if err := c.load(*certPEM, *sealedKey); err != nil {
		return err
	}
	srvPEM, srvKey, notAfter, err := c.issueServer(now)
	if err != nil {
		return err
	}
	*serverPEM = srvPEM
	*sealedServerKey = srvKey
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_ca (id, cert, key, server_cert, server_key, server_not_after, created_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)`, *certPEM, *sealedKey, srvPEM, srvKey, db.FormatTime(notAfter), db.FormatTime(now))
	return err
}

// load parses the CA certificate and opens its key.
func (c *CA) load(certPEM string, sealedKey []byte) error {
	cert, err := parseCert([]byte(certPEM))
	if err != nil {
		return fmt.Errorf("agentca: stored CA: %w", err)
	}
	raw, err := c.sealer.Open(sealedKey, keyAD)
	if err != nil {
		return fmt.Errorf("agentca: stored CA key: %w", err)
	}
	k, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return fmt.Errorf("agentca: stored CA key: %w", err)
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return errors.New("agentca: stored CA key is not ECDSA")
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	c.cert, c.certPEM, c.key, c.pool = cert, []byte(certPEM), key, pool
	return nil
}

// CertPEM is the CA certificate, which agents receive at enrollment and trust from then on.
func (c *CA) CertPEM() []byte { return c.certPEM }

// Pool holds the CA certificate alone, for tls.Config.ClientCAs.
func (c *CA) Pool() *x509.CertPool { return c.pool }

// ServerCertificate is the certificate for agentproto.ServerName.
func (c *CA) ServerCertificate() *tls.Certificate {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.server
}

// issueServer makes a server certificate for agentproto.ServerName and returns it with its key
// sealed.
func (c *CA) issueServer(now time.Time) (certPEM string, sealedKey []byte, notAfter time.Time, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, time.Time{}, err
	}
	serial, err := newSerial()
	if err != nil {
		return "", nil, time.Time{}, err
	}
	notAfter = now.Add(serverLifetime)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: agentproto.ServerName},
		DNSNames:     []string{agentproto.ServerName},
		NotBefore:    now.Add(-backdate),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return "", nil, time.Time{}, err
	}
	sealed, err := c.sealKey(key, serverKeyAD)
	if err != nil {
		return "", nil, time.Time{}, err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), sealed, notAfter, nil
}

// setServer installs a stored server certificate.
func (c *CA) setServer(certPEM string, sealedKey []byte) error {
	leaf, err := parseCert([]byte(certPEM))
	if err != nil {
		return fmt.Errorf("agentca: stored server certificate: %w", err)
	}
	raw, err := c.sealer.Open(sealedKey, serverKeyAD)
	if err != nil {
		return fmt.Errorf("agentca: stored server key: %w", err)
	}
	k, err := x509.ParsePKCS8PrivateKey(raw)
	if err != nil {
		return fmt.Errorf("agentca: stored server key: %w", err)
	}
	key, ok := k.(crypto.Signer)
	if !ok {
		return errors.New("agentca: stored server key cannot sign")
	}
	cert := &tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}
	c.mu.Lock()
	c.server = cert
	c.mu.Unlock()
	return nil
}

// RenewServerIfDue replaces the server certificate once two thirds of its lifetime have passed.
// The server calls it daily. Agents trust the CA, so a new server certificate changes nothing for
// them.
func (c *CA) RenewServerIfDue(ctx context.Context) (bool, error) {
	now := c.clock.Now()
	leaf := c.ServerCertificate().Leaf
	if now.Before(leaf.NotBefore.Add(leaf.NotAfter.Sub(leaf.NotBefore) * 2 / 3)) {
		return false, nil
	}
	certPEM, sealed, notAfter, err := c.issueServer(now)
	if err != nil {
		return false, fmt.Errorf("agentca: renew server certificate: %w", err)
	}
	err = c.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agent_ca SET server_cert = ?, server_key = ?, server_not_after = ? WHERE id = 1`,
			certPEM, sealed, db.FormatTime(notAfter))
		return err
	})
	if err != nil {
		return false, fmt.Errorf("agentca: renew server certificate: %w", err)
	}
	return true, c.setServer(certPEM, sealed)
}

// Issued is a signed client certificate.
type Issued struct {
	PEM      string
	Serial   string // hex, as the agents table stores it
	NotAfter time.Time
}

// Sign issues a client certificate for host from a PEM certificate request (research R3). The
// request must carry an ECDSA P-256 key and a valid signature; its subject is ignored, since the
// host comes from the enrollment token or the current certificate, never from the request.
func (c *CA) Sign(csrPEM []byte, host string) (Issued, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return Issued{}, fmt.Errorf("%w: not a PEM certificate request", ErrBadRequest)
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return Issued{}, fmt.Errorf("%w: %w", ErrBadRequest, err)
	}
	if err := csr.CheckSignature(); err != nil {
		return Issued{}, fmt.Errorf("%w: %w", ErrBadRequest, err)
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return Issued{}, fmt.Errorf("%w: the key must be ECDSA P-256", ErrBadRequest)
	}
	serial, err := newSerial()
	if err != nil {
		return Issued{}, err
	}
	now := c.clock.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-backdate),
		NotAfter:     now.Add(agentproto.CertLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, pub, c.key)
	if err != nil {
		return Issued{}, fmt.Errorf("agentca: sign: %w", err)
	}
	return Issued{
		PEM:      string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Serial:   SerialOf(serial),
		NotAfter: tmpl.NotAfter,
	}, nil
}

// Refresh reloads the registry of current serials from the agents table. Call it after any change
// to that table: an enrollment, a renewal, a removed host (FR-021).
func (c *CA) Refresh(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	rows, err := c.db.Read().QueryContext(ctx, `SELECT a.cert_serial, a.prev_cert_serial, h.name FROM agents a JOIN hosts h ON h.id = a.host_id`)
	if err != nil {
		return fmt.Errorf("agentca: registry: %w", err)
	}
	defer func() { _ = rows.Close() }()
	m, prev, has := map[string]string{}, map[string]string{}, map[string]bool{}
	old2, err := c.loadOldNames(ctx)
	if err != nil {
		return err
	}
	for rows.Next() {
		var serial, host string
		var old sql.NullString
		if err := rows.Scan(&serial, &old, &host); err != nil {
			return fmt.Errorf("agentca: registry: %w", err)
		}
		m[serial] = host
		if old.Valid && old.String != "" {
			prev[old.String], has[host] = host, true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("agentca: registry: %w", err)
	}
	afterRegistryRead()
	c.mu.Lock()
	c.bySerial, c.prevSerial, c.hasPrev, c.oldNames = m, prev, has, old2
	c.mu.Unlock()
	return nil
}

// afterRegistryRead runs in Refresh between reading the table and installing what it read; the
// test of their order replaces it.
var afterRegistryRead = func() {}

// loadOldNames reads the names enrolled hosts had before they were renamed.
func (c *CA) loadOldNames(ctx context.Context) (map[string]map[string]bool, error) {
	rows, err := c.db.Read().QueryContext(ctx, `SELECT h.name, l.alias FROM host_aliases l JOIN hosts h ON h.id = l.host_id
		WHERE h.id IN (SELECT host_id FROM agents)`)
	if err != nil {
		return nil, fmt.Errorf("agentca: old names: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]bool{}
	for rows.Next() {
		var host, alias string
		if err := rows.Scan(&host, &alias); err != nil {
			return nil, fmt.Errorf("agentca: old names: %w", err)
		}
		if out[host] == nil {
			out[host] = map[string]bool{}
		}
		out[host][alias] = true
	}
	return out, rows.Err()
}

// namedFor reports whether a certificate whose common name is cn may be the host's: the host's own
// name, or one it had before a rename. The caller holds c.mu.
func (c *CA) namedFor(host, cn string) bool { return host == cn || c.oldNames[host][cn] }

// Identify returns the host a client certificate belongs to. The certificate must chain to the
// agent CA, be valid now, be meant for client authentication, and be the host's current one.
func (c *CA) Identify(leaf *x509.Certificate) (string, error) {
	if leaf == nil {
		return "", ErrNoCertificate
	}
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots:       c.pool,
		CurrentTime: c.clock.Now(),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	var invalid x509.CertificateInvalidError
	switch {
	case err == nil:
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "", ErrExpired
	default:
		return "", fmt.Errorf("%w: %w", ErrUnknownCA, err)
	}
	return c.Current(leaf)
}

// Current returns the host of a client certificate whose chain a TLS handshake has already
// verified against the agent CA, checking only what can change while a connection stays open: the
// certificate's expiry, and that it is still the host's current one. Verifying the chain again on
// every request was a sixth of the server's CPU with 500 agents on a Raspberry Pi.
func (c *CA) Current(leaf *x509.Certificate) (string, error) {
	if leaf == nil {
		return "", ErrNoCertificate
	}
	if c.clock.Now().After(leaf.NotAfter) {
		return "", ErrExpired
	}
	serial := SerialOf(leaf.SerialNumber)
	c.mu.RLock()
	host, ok := c.bySerial[serial]
	cn := leaf.Subject.CommonName
	if ok && c.hasPrev[host] && c.namedFor(host, cn) {
		// The new certificate is in use: the one it replaced is no longer needed.
		c.mu.RUnlock()
		c.endRenewal(host, serial)
		return host, nil
	}
	previous, wasPrevious := c.prevSerial[serial]
	if !ok && wasPrevious {
		host, ok = previous, true
	}
	named := ok && c.namedFor(host, cn)
	c.mu.RUnlock()
	if !named {
		return "", ErrNotCurrent
	}
	return host, nil
}

// endRenewal forgets the previous certificate of host, whose current serial is serial. A failure
// leaves it accepted until the next request; it is never refused wrongly.
func (c *CA) endRenewal(host, serial string) {
	ctx := context.Background()
	err := c.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET prev_cert_serial = NULL
			WHERE cert_serial = ? AND host_id = (SELECT id FROM hosts WHERE name = ?)`, serial, host)
		return err
	})
	if err == nil {
		err = c.Refresh(ctx)
	}
	_ = err
}

// SerialOf is the stored form of a certificate serial.
func SerialOf(n *big.Int) string { return hex.EncodeToString(n.Bytes()) }

func (c *CA) sealKey(key *ecdsa.PrivateKey, ad []byte) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return c.sealer.Seal(der, ad)
}

func newSerial() (*big.Int, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("agentca: serial: %w", err)
	}
	return n.Add(n, big.NewInt(1)), nil // never zero
}

func parseCert(p []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(p)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("not a PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}
