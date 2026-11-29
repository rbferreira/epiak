// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package proxmox reads Proxmox VE clusters through their API with a read-only token (spec 005,
// research R9 and R10): the nodes, guests and storage pools as series named as the community
// exporter names them, the last backup of each guest, and the inventory that follows the cluster.
package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/version"
)

// maxBody bounds an API answer; the largest, a cluster's resources, is about 0.4 KiB per guest.
const maxBody = 16 << 20

// Errors a cluster's first contact can end with; their text after "proxmox: " is the API's code.
var (
	ErrUnreachable  = errors.New("proxmox: cluster_unreachable")
	ErrTokenRefused = errors.New("proxmox: token_refused")
	ErrNotReadOnly  = errors.New("proxmox: token_not_read_only")
)

// TLSUnknownError is a certificate that is neither pinned nor signed by the given authority. The
// administrator confirms Fingerprint, and the cluster is saved with it pinned.
type TLSUnknownError struct{ Fingerprint string }

func (e *TLSUnknownError) Error() string { return "proxmox: tls_unknown: " + e.Fingerprint }

// Conn is what reaching a cluster takes.
type Conn struct {
	URL         string // https://192.0.2.10:8006
	TokenID     string // epiak@pve!monitor
	Secret      string
	Fingerprint string // SHA-256 of the certificate, or
	CAPEM       string // an authority that signs it
}

// Client calls one cluster's API.
type Client struct {
	base string // …/api2/json
	auth string
	http *http.Client
}

// NewClient returns a client for c. Without a fingerprint or an authority, every call fails with
// a TLSUnknownError carrying the certificate's fingerprint.
func NewClient(c Conn) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(c.URL, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("proxmox: url %q: https://address:8006", c.URL)
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	switch {
	case c.CAPEM != "":
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CAPEM)) {
			return nil, fmt.Errorf("proxmox: invalid CA")
		}
		tc.RootCAs = pool
	default:
		// Proxmox ships a self-signed certificate: the one seen at first contact is pinned, as the
		// agent's install pins Epiak's (spec 003). A certificate the system's authorities vouch for,
		// for the host the URL names, is accepted as any HTTPS client would: a pin would break at
		// every renewal of a public certificate (#257).
		want := NormalizeFingerprint(c.Fingerprint)
		host := u.Hostname()
		tc.InsecureSkipVerify = true
		tc.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return &TLSUnknownError{}
			}
			got := Fingerprint(raw[0])
			if want != "" && NormalizeFingerprint(got) == want {
				return nil
			}
			if publiclyValid(raw, host) {
				return nil
			}
			return &TLSUnknownError{Fingerprint: got}
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	tr.Proxy = nil // a cluster is on the local network
	return &Client{
		base: u.String() + "/api2/json",
		auth: "PVEAPIToken=" + c.TokenID + "=" + c.Secret,
		http: &http.Client{Transport: tr, Timeout: 20 * time.Second},
	}, nil
}

// publicRoots are the authorities publiclyValid trusts; nil is the system's (tests set their own).
var publicRoots *x509.CertPool

// publiclyValid reports whether the chain in raw is valid for host under the system's authorities.
func publiclyValid(raw [][]byte, host string) bool {
	leaf, err := x509.ParseCertificate(raw[0])
	if err != nil {
		return false
	}
	inter := x509.NewCertPool()
	for _, r := range raw[1:] {
		if c, err := x509.ParseCertificate(r); err == nil {
			inter.AddCert(c)
		}
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter, Roots: publicRoots})
	return err == nil
}

// Fingerprint is a certificate's SHA-256 as Proxmox shows it: upper-case hex pairs and colons.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(sum))
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// NormalizeFingerprint keeps the hex digits of a fingerprint, lower-case; "" when it is not one.
func NormalizeFingerprint(s string) string {
	h := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(s)))
	if b, err := hex.DecodeString(h); err != nil || len(b) != sha256.Size {
		return ""
	}
	return h
}

// HTTPError is an answer other than 200.
type HTTPError struct {
	Path   string
	Status int
}

func (e *HTTPError) Error() string { return fmt.Sprintf("proxmox: %s: HTTP %d", e.Path, e.Status) }

// get reads path's "data" into out.
func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	resp, err := c.http.Do(req)
	if err != nil {
		var tlsErr *TLSUnknownError
		if errors.As(err, &tlsErr) {
			return tlsErr
		}
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrTokenRefused
	}
	if resp.StatusCode != http.StatusOK {
		return &HTTPError{Path: path, Status: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if len(body) > maxBody {
		return fmt.Errorf("proxmox: %s: answer larger than %d MiB", path, maxBody>>20)
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("proxmox: %s: %w", path, err)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("proxmox: %s: %w", path, err)
	}
	return nil
}

// Check makes the first contact: the cluster answers, the token is accepted, and it can only read.
// Every privilege of the built-in PVEAuditor role ends in ".Audit"; anything else could change the
// cluster, and Epiak refuses a token that can (Principle VI).
func (c *Client) Check(ctx context.Context) (Version, error) {
	var v Version
	if err := c.get(ctx, "/version", &v); err != nil {
		return v, err
	}
	var perms map[string]map[string]int
	if err := c.get(ctx, "/access/permissions", &perms); err != nil {
		return v, err
	}
	for _, privs := range perms {
		for p, granted := range privs {
			if granted != 0 && !strings.HasSuffix(p, ".Audit") {
				return v, ErrNotReadOnly
			}
		}
	}
	return v, nil
}
