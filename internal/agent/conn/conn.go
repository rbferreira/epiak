// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package conn is the agent's side of the protocol (spec 003, contracts/agent-protocol.md):
// enrollment, one outbound mutual-TLS connection to the server's port carrying the request
// stream, heartbeats, metrics and results, reconnection with backoff, and certificate renewal.
// The agent never listens on any port (FR-006).
package conn

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Config sets up a Client.
type Config struct {
	ServerURL string // https://host:port of the server, from the install command
	StateDir  string // key, certificate and CA
	Version   string
	Arch      string
	Log       *slog.Logger
	// Trial marks every request as an update's trial: the server answers the hello and counts
	// nothing, as the binary is not in place yet.
	Trial bool
	// Status gives the buffer's state for the heartbeat; nil reports "ok".
	Status func() (state string, bytes int64)
	// Services lists the known services running, sent with the first heartbeat and hourly (spec
	// 005); nil sends none.
	Services func() []string
	// Identity gives the machine's identifiers (spec 069), sent with the services; nil sends none.
	Identity func() *agentproto.Identity
	// Collectors are the collectors this agent runs, announced on every request (spec 081) so the
	// server sends no package naming another; empty sends no announcement.
	Collectors []string
	// HeartbeatInterval and MaxBackoff default to the protocol's values; tests shorten them.
	HeartbeatInterval time.Duration
	MaxBackoff        time.Duration
}

// Handler receives what the server sends.
type Handler interface {
	// Connected is called each time the stream opens and the server accepts the agent.
	Connected()
	// Request is called for each request on the stream, in order.
	Request(agentproto.Request)
}

// Client holds the connection to the server.
type Client struct {
	cfg  Config
	base string // scheme://host:port
	id   atomic.Pointer[identity]
	// tr carries every request. A renewal puts a new one in its place: a connection keeps the
	// certificate of its handshake for as long as it lives, and the heartbeats keep one busy.
	tr atomic.Pointer[http.Transport]

	renewMu sync.Mutex
	cancel  atomic.Pointer[context.CancelFunc] // ends the current stream
	// servicesDue sends the services with the next heartbeat: after each accepted stream, since
	// the server keeps them in memory and a restarted server knows none (found 2026-10-26).
	servicesDue atomic.Bool
}

// Errors of Write.
var (
	// ErrRejected means the server refused the batch for good (malformed, over the series limit):
	// sending it again cannot help.
	ErrRejected = errors.New("conn: the server refused the batch")
	// ErrUnavailable means the batch did not reach the storage: keep it and try again later.
	ErrUnavailable = errors.New("conn: the server is unavailable")
)

// Open loads the agent's identity from the state directory.
func Open(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("conn: server URL %q: must be https://host[:port]", cfg.ServerURL)
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = agentproto.HeartbeatInterval
	}
	if cfg.MaxBackoff == 0 {
		cfg.MaxBackoff = agentproto.MaxBackoff
	}
	id, err := loadIdentity(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	c := &Client{cfg: cfg, base: "https://" + u.Host}
	c.id.Store(id)
	c.tr.Store(c.transport(id))
	return c, nil
}

// transport is a new transport that trusts id's CA and presents the current certificate.
func (c *Client) transport(id *identity) *http.Transport {
	return &http.Transport{
		ForceAttemptHTTP2: true,
		// The server writes nothing on an idle stream, so a path that drops packets without a reset
		// (a firewall that lost the flow's state, a black-holed route) would be noticed only when
		// TCP gives up its retries, some 15 minutes on. A connection silent for 30 s is pinged, and
		// closed when no answer comes within 15 s; the heartbeats' answers keep a healthy one busy.
		HTTP2: &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second},
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: agentproto.ServerName, // the agent CA's server certificate (research R4)
			RootCAs:    id.roots,
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				cur := c.id.Load()
				return &cur.pair, nil
			},
		},
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
}

// do sends req through the current transport.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	return (&http.Client{Transport: c.tr.Load()}).Do(req)
}

// Host is the host name in the agent's certificate.
func (c *Client) Host() string { return c.id.Load().leaf.Subject.CommonName }

// Run keeps the stream open until ctx ends, reconnecting with backoff, sends heartbeats, and
// renews the certificate when due.
func (c *Client) Run(ctx context.Context, h Handler) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); c.heartbeats(ctx) }()
	backoff := time.Second
	for ctx.Err() == nil {
		c.renewIfDue(ctx)
		start := time.Now()
		sctx, cancel := context.WithCancel(ctx)
		c.cancel.Store(&cancel)
		err := c.stream(sctx, h)
		cancel()
		if ctx.Err() != nil {
			break
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second // the stream was up for a while: start over
		}
		c.cfg.Log.Warn("connection to the server lost; reconnecting", "err", err, "in", backoff.Round(time.Millisecond))
		select {
		case <-ctx.Done():
		case <-time.After(jitter(backoff)):
		}
		backoff = min(backoff*2, c.cfg.MaxBackoff)
	}
	wg.Wait()
	c.tr.Load().CloseIdleConnections()
}

// jitter spreads reconnections of many agents after a server restart: 50% to 100% of d.
func jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(mrand.Int64N(int64(d/2)+1))
}

// errVersionRefused ends the stream when the server does not accept this agent's version.
var errVersionRefused = errors.New("the server does not accept this agent's version")

func (c *Client) stream(ctx context.Context, h Handler) error {
	req, err := c.request(ctx, "GET", agentproto.PathStream, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return refusal(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	if !sc.Scan() {
		return fmt.Errorf("stream closed before the hello: %w", sc.Err())
	}
	var hello agentproto.Hello
	if err := json.Unmarshal(sc.Bytes(), &hello); err != nil || hello.Type != agentproto.TypeHello {
		return fmt.Errorf("stream: no hello: %s", sc.Bytes())
	}
	if !hello.Accepted {
		advice := "update the agent"
		if !agentproto.Older(c.cfg.Version, hello.ServerVersion) {
			advice = "the agent is newer than the server: update the server, or install the agent it offers"
		}
		return fmt.Errorf("%w (server %s, agent %s); %s", errVersionRefused, hello.ServerVersion, c.cfg.Version, advice)
	}
	c.cfg.Log.Info("connected", "server_version", hello.ServerVersion, "host", c.Host())
	c.servicesDue.Store(true)
	h.Connected()
	for sc.Scan() {
		var r agentproto.Request
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			c.cfg.Log.Warn("ignoring a request that is not valid JSON", "err", err)
			continue
		}
		h.Request(r)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

// refusal turns a non-success answer into an error naming the server's code.
func refusal(resp *http.Response) error {
	var e agentproto.Error
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	_ = json.Unmarshal(raw, &e)
	if e.Code == agentproto.CodeCertificateRefused {
		return errors.New("the server refused this agent's certificate: the host was removed or the agent was installed again elsewhere")
	}
	return fmt.Errorf("server answered %d %s", resp.StatusCode, e.Code)
}

func (c *Client) request(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set(agentproto.HeaderVersion, c.cfg.Version)
	req.Header.Set(agentproto.HeaderArch, c.cfg.Arch)
	// Specs 059, 070, 092: what this agent understands. Probe says the agent can run a check for the
	// server; whether its host allows it is in the policy it reports.
	req.Header.Set(agentproto.HeaderFeatures, agentproto.FeatureUninstall+","+agentproto.FeatureScan+","+agentproto.FeatureScanExclude+","+agentproto.FeatureProbe)
	if len(c.cfg.Collectors) > 0 {
		req.Header.Set(agentproto.HeaderCollectors, strings.Join(c.cfg.Collectors, ","))
	}
	if c.cfg.Trial {
		req.Header.Set(agentproto.HeaderTrial, "1")
	}
	return req, nil
}

// post sends body and returns the status, or an error when no answer came.
func (c *Client) post(ctx context.Context, path, contentType string, body []byte, extra ...string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := c.request(ctx, "POST", path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	for i := 0; i+1 < len(extra); i += 2 {
		req.Header.Set(extra[i], extra[i+1])
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	return resp, nil
}

func (c *Client) heartbeats(ctx context.Context) {
	t := time.NewTicker(c.cfg.HeartbeatInterval)
	defer t.Stop()
	for i := 0; ; i++ {
		hourly := i > 0 && time.Duration(i)*c.cfg.HeartbeatInterval%time.Hour < c.cfg.HeartbeatInterval
		if hourly {
			c.renewIfDue(ctx) // a stream can stay open for longer than a certificate lives
		}
		state, n := agentproto.BufferOK, int64(0)
		if c.cfg.Status != nil {
			state, n = c.cfg.Status()
		}
		hb := agentproto.Heartbeat{Version: c.cfg.Version, Time: time.Now(), Buffer: state, BufferedBytes: n}
		if due := c.servicesDue.Swap(false); (i == 0 || hourly || due) && c.cfg.Services != nil {
			hb.Services = c.cfg.Services()
			hb.Diagnostics = agentproto.DiagnosticNames()
			if c.cfg.Identity != nil {
				hb.Identity = c.cfg.Identity()
			}
		}
		body, _ := json.Marshal(hb)
		if resp, err := c.post(ctx, agentproto.PathHeartbeat, "application/json", body); err == nil {
			_ = resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Leave sends one last heartbeat saying the machine is shutting down, with the kind (an agentproto
// Leave kind; spec 116). It goes through the heartbeat's path and has only ctx to wait on: the
// caller gives it the little time a shutdown allows.
func (c *Client) Leave(ctx context.Context, kind string) error {
	hb := agentproto.Heartbeat{Version: c.cfg.Version, Time: time.Now(), Leaving: &agentproto.Leaving{Kind: kind}}
	body, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	resp, err := c.post(ctx, agentproto.PathHeartbeat, "application/json", body)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%w: %w", ErrUnavailable, refusal(resp))
	}
	return nil
}

// Write sends one remote-write batch (contracts/agent-protocol.md, write).
func (c *Client) Write(ctx context.Context, batch []byte) error {
	resp, err := c.post(ctx, agentproto.PathWrite, "application/x-protobuf", batch,
		"Content-Encoding", "snappy", "X-Prometheus-Remote-Write-Version", "0.1.0")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode/100 == 2:
		return nil
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %w", ErrRejected, refusal(resp))
	default:
		return fmt.Errorf("%w: %w", ErrUnavailable, refusal(resp))
	}
}

// Check opens the stream once and reports whether the server accepted this agent: the trial of
// an update (research R14).
func (c *Client) Check(ctx context.Context) error {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &probe{cancel: cancel}
	err := c.stream(sctx, p)
	if p.accepted.Load() {
		return nil
	}
	if err == nil {
		err = errors.New("the stream ended before the hello")
	}
	return err
}

// probe ends the stream at the hello.
type probe struct {
	cancel   context.CancelFunc
	accepted atomic.Bool
}

func (p *probe) Connected()                 { p.accepted.Store(true); p.cancel() }
func (p *probe) Request(agentproto.Request) {}

// Download writes the agent binary of this host's architecture to w.
func (c *Client) Download(ctx context.Context, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := c.request(ctx, "GET", agentproto.PathDownload+"linux-"+c.cfg.Arch, nil)
	if err != nil {
		return err
	}
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return refusal(resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// Results sends what the agent reports besides metrics.
func (c *Client) Results(ctx context.Context, res agentproto.Results) error {
	body, err := json.Marshal(res)
	if err != nil {
		return err
	}
	resp, err := c.post(ctx, agentproto.PathResults, "application/json", body)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%w: %w", ErrUnavailable, refusal(resp))
	}
	return nil
}

// renewIfDue asks for a new certificate once its renewal time has come (research R3): two
// thirds into its lifetime, which leaves a month of retries before it expires.
func (c *Client) renewIfDue(ctx context.Context) {
	c.renewMu.Lock()
	defer c.renewMu.Unlock()
	leaf := c.id.Load().leaf
	due := leaf.NotAfter.Add(-(agentproto.CertLifetime - agentproto.RenewAfter))
	if time.Now().Before(due) {
		return
	}
	if err := c.renew(ctx); err != nil {
		c.cfg.Log.Warn("renewing the agent's certificate failed; will try again", "expires", leaf.NotAfter, "err", err)
		return
	}
	c.cfg.Log.Info("renewed the agent's certificate", "expires", c.id.Load().leaf.NotAfter)
}

func (c *Client) renew(ctx context.Context) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := newCSR(key)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(agentproto.RenewRequest{CSR: csr})
	resp, err := c.post(ctx, agentproto.PathRenew, "application/json", body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return refusal(resp)
	}
	var cert agentproto.Certificate
	if err := json.NewDecoder(resp.Body).Decode(&cert); err != nil {
		return err
	}
	if err := saveIdentity(c.cfg.StateDir, key, cert); err != nil {
		return err
	}
	id, err := loadIdentity(c.cfg.StateDir)
	if err != nil {
		return err
	}
	c.id.Store(id)
	// The server accepts the old certificate until the new one is first used, and a connection
	// made with it would keep it until it expires: the stream ends, and the next requests go
	// through a new transport, which handshakes with the new certificate. The old one's
	// connections take no new request and close once idle.
	old := c.tr.Swap(c.transport(id))
	if cancel := c.cancel.Load(); cancel != nil {
		(*cancel)()
	}
	old.CloseIdleConnections()
	return nil
}
