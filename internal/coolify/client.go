// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package coolify reads Coolify instances through their API with a read-only token (spec 012): the
// servers Coolify deploys to and the applications, services and standalone databases on them, as
// hosts of the inventory, series named coolify_*, and their state. It is built as spec 005's
// Proxmox VE reader is, and it only ever sends GET requests.
package coolify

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

// maxBody bounds an API answer. /api/v1/resources carries every resource's whole configuration
// (about 80 KiB each); it is decoded as a stream, so this bounds the read, not the memory.
const maxBody = 64 << 20

// Errors an instance's first contact can end with; their text after "coolify: " is the code.
var (
	ErrUnreachable  = errors.New("coolify: instance_unreachable")
	ErrTokenRefused = errors.New("coolify: token_refused")
	errTooLarge     = errors.New("coolify: answer too large")
)

// TLSUnknownError is a certificate that is neither pinned nor signed by a root or the given
// authority. The administrator confirms Fingerprint, and the instance is saved with it pinned.
type TLSUnknownError struct{ Fingerprint string }

func (e *TLSUnknownError) Error() string { return "coolify: tls_unknown: " + e.Fingerprint }

// Conn is what reaching an instance takes.
type Conn struct {
	URL         string // https://coolify.example.com or http://192.0.2.10:8000
	Token       string // an API token with the read permission
	Fingerprint string // SHA-256 of the certificate, or
	CAPEM       string // an authority that signs it
}

// Client calls one instance's API. It has no method that sends anything but GET.
type Client struct {
	base string // scheme://host[:port]
	auth string
	http *http.Client
}

// NewClient returns a client for c. An https certificate that the system trusts, or the
// authority signs, or the fingerprint pins, is accepted; any other fails every call with a
// TLSUnknownError carrying its fingerprint.
func NewClient(c Conn) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(c.URL, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("coolify: url %q: https://address or http://address:8000", c.URL)
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	switch {
	case c.CAPEM != "":
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CAPEM)) {
			return nil, fmt.Errorf("coolify: invalid CA")
		}
		tc.RootCAs = pool
	case NormalizeFingerprint(c.Fingerprint) != "":
		want := NormalizeFingerprint(c.Fingerprint)
		tc.InsecureSkipVerify = true
		tc.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return &TLSUnknownError{}
			}
			if got := Fingerprint(raw[0]); NormalizeFingerprint(got) != want {
				return &TLSUnknownError{Fingerprint: got}
			}
			return nil
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	tr.Proxy = nil // an instance is on the local network
	return &Client{
		base: u.String(),
		auth: "Bearer " + c.Token,
		http: &http.Client{Transport: tr, Timeout: 30 * time.Second},
	}, nil
}

// Fingerprint is a certificate's SHA-256 in upper-case hex pairs and colons.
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

func (e *HTTPError) Error() string { return fmt.Sprintf("coolify: %s: HTTP %d", e.Path, e.Status) }

// open sends the one request this client ever makes, a GET, and returns the answer to read.
func (c *Client) open(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	resp, err := c.http.Do(req)
	if err != nil {
		var tlsErr *TLSUnknownError
		var verr *tls.CertificateVerificationError
		switch {
		case errors.As(err, &tlsErr):
			return nil, tlsErr
		case errors.As(err, &verr) && len(verr.UnverifiedCertificates) > 0:
			return nil, &TLSUnknownError{Fingerprint: Fingerprint(verr.UnverifiedCertificates[0].Raw)}
		}
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_ = resp.Body.Close()
		return nil, ErrTokenRefused
	case resp.StatusCode != http.StatusOK:
		_ = resp.Body.Close()
		return nil, &HTTPError{Path: path, Status: resp.StatusCode}
	}
	return resp, nil
}

// limited fails, rather than truncating silently, once more than maxBody bytes are read.
type limited struct {
	r io.Reader
	n int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errTooLarge
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// text reads path's body as plain text, at most 4 KiB of it.
func (c *Client) text(ctx context.Context, path string) (string, error) {
	resp, err := c.open(ctx, path)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return strings.Trim(strings.TrimSpace(string(b)), `"`), nil
}

// list reads path, a JSON array, one entry at a time, so an answer the size of
// /api/v1/resources is never held whole. each gets an entry's raw JSON, valid only during the
// call.
func (c *Client) list(ctx context.Context, path string, each func(json.RawMessage)) error {
	resp, err := c.open(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	dec := json.NewDecoder(&limited{r: resp.Body, n: maxBody})
	fail := func(err error) error {
		if errors.Is(err, errTooLarge) {
			return fmt.Errorf("coolify: %s: answer larger than %d MiB", path, maxBody>>20)
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return err
		}
		var se *json.SyntaxError
		if errors.As(err, &se) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return fmt.Errorf("coolify: %s: not a list", path)
		}
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	tok, err := dec.Token()
	if err != nil {
		return fail(err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return fmt.Errorf("coolify: %s: not a list", path)
	}
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return fail(err)
		}
		each(raw)
	}
	if _, err := dec.Token(); err != nil {
		return fail(err)
	}
	return nil
}

// Check makes the first contact: the instance answers and the token is accepted for reading. A
// Coolify token cannot be asked what it may do, so unlike a Proxmox VE token it is not refused for
// being able to write: the client sends only GET whatever the token may do.
func (c *Client) Check(ctx context.Context) (string, error) {
	v, err := c.text(ctx, "/api/v1/version")
	if err != nil {
		return "", err
	}
	// /version needs only a valid token; the servers need the read ability.
	if err := c.list(ctx, "/api/v1/servers", func(json.RawMessage) {}); err != nil {
		return v, err
	}
	return v, nil
}
