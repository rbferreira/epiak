// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package probe runs one check once: ping, TCP, DNS, HTTP(S), TLS certificate expiry or internet speed (spec 002,
// research R4). It knows nothing about schedules or incidents.
package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
)

// Result is the outcome of one run.
type Result struct {
	Up      bool
	Latency time.Duration
	Reason  string // why it failed; empty when up
	Remote  string // the IP, without its port, of the run's first connection (tcp, http, tls); empty otherwise
	// Args are the parameters of a coded Reason as they were, where one may hold a "|" that the
	// coded text turned into "/" (spec 088: a test's answer carries them exactly). Nil when the
	// reason's own text says it all.
	Args []string

	// HTTP with a JSON expectation only: the value at the path, cut as a reason carries it, even
	// when the expectation holds (spec 088: the editor's Test shows what the path finds).
	// JSONFoundSet says the path found a value, so an empty string is still a value found.
	JSONFound    string
	JSONFoundSet bool

	// Speed only: what the run measured, in bits per second; 0 when it did not get that far.
	DownloadBps float64
	UploadBps   float64

	// TLS only: when the certificate expires, and whether that is inside the notice period.
	NotAfter  time.Time
	NoticeDue bool
}

// Prober runs one configured check. It is safe to reuse between runs, not concurrently.
type Prober interface {
	Run(ctx context.Context) Result
}

// New builds the prober for a check of the given kind. secret is its opened secret; now gives the
// time for TLS expiry. It resolves and connects as the system does: the server's own checks.
func New(kind string, p checkparams.Params, secret string, now func() time.Time) (Prober, error) {
	return NewWith(kind, p, secret, now, Options{})
}

// NewWith is New with the bounds of a probe run on someone else's behalf (Options).
func NewWith(kind string, p checkparams.Params, secret string, now func() time.Time, o Options) (Prober, error) {
	switch kind {
	case checkparams.TypePing:
		return &pinger{address: p.Address, guard: o.Guard}, nil
	case checkparams.TypeTCP:
		return &tcpProber{address: net.JoinHostPort(p.Address, fmt.Sprint(p.Port)), dial: o.dialer()}, nil
	case checkparams.TypeDNS:
		return newDNS(p, o), nil
	case checkparams.TypeHTTP:
		return newHTTP(p, secret, o)
	case checkparams.TypeTLS:
		return newTLS(p, now, o)
	case checkparams.TypeSpeed:
		if o.Guard != nil {
			return nil, errors.New("probe: a speed test is never run under a guard")
		}
		return newSpeed(p)
	}
	return nil, fmt.Errorf("probe: unknown check type %q", kind)
}

// Guard decides where a probe may connect, for a probe run on someone else's behalf: the agent's
// runs for the server (spec 092, ADR-0021). It checks the address a name leads to and connects to
// that same address, so the name cannot move between the check and the connection. An error it
// returns for a destination it refuses should be a *RefusedError.
type Guard interface {
	// Dial connects to address, "host:port", after checking where it leads.
	Dial(ctx context.Context, network, address string) (net.Conn, error)
	// Addr resolves host to the one address a ping may be sent to.
	Addr(ctx context.Context, host string) (net.IP, error)
}

// RefusedError is a destination a Guard would not connect to. Code is a reason code without the
// "@", such as "probe_out_of_scope".
type RefusedError struct{ Code string }

func (e *RefusedError) Error() string { return "probe: refused: " + e.Code }

// Options bound a probe. The zero value is the server's own checks: the system's resolver and
// dialer, the environment's proxy, Go's redirect limit, 1 MiB of a response searched.
type Options struct {
	// Guard, when set, makes every connection through it, ignores the environment's proxy, and
	// refuses a speed test.
	Guard Guard
	// MaxRedirects caps the HTTP redirects followed; 0 is Go's default (10).
	MaxRedirects int
	// MaxContent caps how much of an HTTP response is searched for the expected content; 0 is
	// 1 MiB. A response is read only when the check expects a content.
	MaxContent int64
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

func (o Options) dialer() dialFunc {
	if o.Guard != nil {
		return o.Guard.Dial
	}
	var d net.Dialer
	return d.DialContext
}

// fail builds a failed result with a coded reason.
func fail(start time.Time, reason string) Result {
	return Result{Latency: time.Since(start), Reason: reason}
}

// remoteIP is the address, without its port, that a connection reached: where the check lands. It
// is "" for anything that is not an address, so a name never becomes one.
func remoteIP(a net.Addr) string {
	if ta, ok := a.(*net.TCPAddr); ok && ta != nil {
		return ta.IP.String()
	}
	if a == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(a.String())
	if err != nil || net.ParseIP(host) == nil {
		return ""
	}
	return host
}

// coded writes a reason as notify translates it, "@code|param|…": the words are in the reader's
// language, and what only a system can say (an address, an error) stays a parameter.
func coded(code string, params ...string) string {
	parts := []string{"@" + code}
	for _, p := range params {
		parts = append(parts, strings.ReplaceAll(p, "|", "/"))
	}
	return strings.Join(parts, "|")
}

// reason turns a network error into what a person needs to read, keeping the system's own words
// as a parameter when there is no plainer way to say it.
func reason(err error) string {
	var dns *net.DNSError
	var refused *RefusedError
	switch {
	case errors.As(err, &refused):
		return coded(refused.Code)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return coded("timeout")
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return coded("dns_not_found", dns.Name)
		}
		if dns.IsTimeout {
			return coded("dns_timeout", dns.Name)
		}
		return coded("dns_failed", dns.Name, dns.Err)
	case errors.Is(err, syscall.ECONNREFUSED):
		return coded("refused")
	case errors.Is(err, syscall.ECONNRESET):
		return coded("reset")
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return coded("unreachable")
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return coded("error", op.Err.Error())
	}
	// A failed request's text quotes the whole URL, query included, which may carry a token; the
	// reason becomes an incident's text, shown to viewers and sent out (spec 082, E5).
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return coded("error", ue.Err.Error())
	}
	return coded("error", err.Error())
}

type tcpProber struct {
	address string
	dial    dialFunc
}

func (t *tcpProber) Run(ctx context.Context) Result {
	start := time.Now()
	conn, err := t.dial(ctx, "tcp", t.address)
	if err != nil {
		return fail(start, reason(err))
	}
	lat := time.Since(start)
	remote := remoteIP(conn.RemoteAddr())
	_ = conn.Close()
	return Result{Up: true, Latency: lat, Remote: remote}
}
