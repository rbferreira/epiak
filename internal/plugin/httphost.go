// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

// The host function epiak.http and epiak.log (ADR-0017). Written for Epiak over wazero's own API,
// not adapted from another project's code.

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
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tetratelabs/wazero/api"

	"github.com/rbferreira/epiak/internal/version"
)

// maxRedirects bounds the redirects one request follows.
const maxRedirects = 5

// maxRequestBytes bounds the JSON request a plugin hands to epiak.http.
const maxRequestBytes = 8 << 20

// httpRequest and httpAnswer are the JSON of epiak.http (docs/plugins/epiak.plugin.v1.schema.json).
type httpRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

type httpAnswer struct {
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
	Error   *CallError        `json:"error,omitempty" i18n:"external"`
}

// Codes of the errors epiak.http answers with.
const (
	HTTPRefusedHost   = "host_not_approved"
	HTTPBadRequest    = "bad_request"
	HTTPTooLarge      = "response_too_large"
	HTTPUnreachable   = "unreachable"
	HTTPTLSUnverified = "tls_unverified"
)

// CanonicalHost returns host:port of a URL with the port made explicit (443 for https, 80 for
// http) and the host lower-cased: the form hosts are approved in. "" when u is not an http(s) URL.
func CanonicalHost(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Hostname() == "" {
		return ""
	}
	port := p.Port()
	if port == "" {
		port = "80"
		if p.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(strings.ToLower(p.Hostname()), port)
}

// NormalizeApproved canonicalizes an approved-host entry typed by an administrator: host,
// host:port or a URL. "" when it is not one.
func NormalizeApproved(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		return CanonicalHost(s)
	}
	return CanonicalHost("https://" + s)
}

// NormalizeFingerprint keeps the hex digits of a SHA-256 certificate fingerprint, lower-case; ""
// when it is not one.
func NormalizeFingerprint(s string) string {
	h := strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(s)))
	if b, err := hex.DecodeString(h); err != nil || len(b) != sha256.Size {
		return ""
	}
	return h
}

func (s *callState) approved(canonical string) bool {
	return canonical != "" && slices.Contains(s.env.Approved, canonical)
}

func (s *callState) client() *http.Client {
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(s.env.Fingerprints) > 0 {
		want := s.env.Fingerprints
		tc.InsecureSkipVerify = true // the pin replaces the chain check, as the Proxmox VE reader does
		tc.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			sum := sha256.Sum256(raw[0])
			got := hex.EncodeToString(sum[:])
			if !slices.Contains(want, got) {
				return fmt.Errorf("the certificate (%s) is not the pinned one", got)
			}
			return nil
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tc
	tr.Proxy = nil // a plugin reaches the hosts the administrator approved, directly
	tr.DisableKeepAlives = true
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("more than %d redirects", maxRedirects)
			}
			if !s.approved(CanonicalHost(req.URL.String())) {
				s.refuse(req.URL.Host + " (redirect)")
				return fmt.Errorf("redirect to %s, which is not approved", req.URL.Host)
			}
			return nil
		},
	}
}

func (s *callState) refuse(what string) {
	s.mu.Lock()
	s.refused = append(s.refused, what)
	s.mu.Unlock()
}

// perform makes the request a plugin asked for, or says why not.
func (s *callState) perform(ctx context.Context, req httpRequest) httpAnswer {
	fail := func(code, format string, args ...any) httpAnswer {
		return httpAnswer{Error: &CallError{Code: code, Message: fmt.Sprintf(format, args...)}}
	}
	u, err := url.Parse(req.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return fail(HTTPBadRequest, "%q is not an http or https URL without credentials", req.URL)
	}
	method := strings.ToUpper(req.Method)
	if method == "" {
		method = http.MethodGet
	}
	if !slices.Contains([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, method) {
		return fail(HTTPBadRequest, "method %q is not allowed", req.Method)
	}
	if canonical := CanonicalHost(req.URL); !s.approved(canonical) {
		s.refuse(canonical)
		return fail(HTTPRefusedHost, "%s is not a host the administrator approved for this plugin", u.Host)
	}
	var body io.Reader
	if len(req.Body) > 0 {
		body = strings.NewReader(string(req.Body))
	}
	hreq, err := http.NewRequestWithContext(ctx, method, req.URL, body)
	if err != nil {
		return fail(HTTPBadRequest, "%v", err)
	}
	hreq.Header.Set("User-Agent", "Epiak/"+version.Version+" plugin/"+s.name)
	for k, v := range req.Headers {
		switch strings.ToLower(k) {
		case "host", "connection", "content-length", "transfer-encoding", "upgrade", "te":
			continue
		}
		hreq.Header.Set(k, v)
	}
	resp, err := s.client().Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return fail(HTTPUnreachable, "the call's time limit ended the request")
		}
		code := HTTPUnreachable
		if strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "tls:") {
			code = HTTPTLSUnverified
		}
		return fail(code, "%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, s.cap+1))
	if err != nil {
		return fail(HTTPUnreachable, "reading the answer: %v", err)
	}
	if int64(len(data)) > s.cap {
		s.fail(ErrTooLarge)
		return fail(HTTPTooLarge, "the answer is over the cap of %d MiB", s.cap>>20)
	}
	ans := httpAnswer{Status: resp.StatusCode, Body: data, Headers: map[string]string{}}
	for k := range resp.Header {
		ans.Headers[strings.ToLower(k)] = strings.Join(resp.Header.Values(k), ", ")
	}
	return ans
}

// hostHTTP is epiak.http(ptr, len) -> ptr<<32|len: it reads a JSON request from the module's
// memory and writes the JSON answer back into memory the module allocated for it (epiak_alloc).
func hostHTTP(ctx context.Context, mod api.Module, stack []uint64) {
	st, _ := ctx.Value(stateKey{}).(*callState)
	ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1])
	stack[0] = 0
	if st == nil {
		return
	}
	var ans httpAnswer
	raw, ok := mod.Memory().Read(ptr, n)
	var req httpRequest
	switch {
	case !ok || n > maxRequestBytes:
		ans = httpAnswer{Error: &CallError{Code: HTTPBadRequest, Message: "the request is outside the module's memory or too large"}}
	case json.Unmarshal(raw, &req) != nil:
		ans = httpAnswer{Error: &CallError{Code: HTTPBadRequest, Message: "the request is not the JSON of epiak.http"}}
	default:
		ans = st.perform(ctx, req)
	}
	out, err := json.Marshal(ans)
	if err != nil {
		return
	}
	alloc := mod.ExportedFunction("epiak_alloc")
	if alloc == nil {
		return
	}
	res, err := alloc.Call(ctx, uint64(len(out)))
	if err != nil || len(res) != 1 || !mod.Memory().Write(uint32(res[0]), out) {
		return
	}
	stack[0] = res[0]<<32 | uint64(len(out))
}

// hostLog is epiak.log(level, ptr, len): a line into the call's output, which is capped.
func hostLog(ctx context.Context, mod api.Module, stack []uint64) {
	st, _ := ctx.Value(stateKey{}).(*callState)
	if st == nil {
		return
	}
	level, ptr, n := api.DecodeU32(stack[0]), api.DecodeU32(stack[1]), api.DecodeU32(stack[2])
	if n > 4096 {
		n = 4096
	}
	raw, ok := mod.Memory().Read(ptr, n)
	if !ok {
		return
	}
	name := "info"
	switch level {
	case 0:
		name = "debug"
	case 2:
		name = "warn"
	case 3:
		name = "error"
	}
	_, _ = fmt.Fprintf(st.out, "[%s] %s\n", name, strings.TrimRight(string(raw), "\n"))
}

// Timeout is how long the longest call of a plugin may take.
func (l Limits) Timeout() time.Duration { return time.Duration(l.TimeoutS) * time.Second }
