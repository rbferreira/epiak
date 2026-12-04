// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package heartbeat is the external heartbeat, a dead man's switch (spec 046, issue #69): while it
// is on, Epiak GETs an address the administrator chose every interval, as long as its engine loop
// runs. A service outside Epiak alerts when the pings stop, which is the one failure Epiak cannot
// report itself. A failing address is shown and logged; it never opens an incident.
package heartbeat

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/settings"
)

// tick is how often the loop reads the settings and asks whether a ping is due.
const tick = 5 * time.Second

// timeout bounds one ping.
const timeout = 10 * time.Second

// drainLimit caps how much of an answer is read and dropped.
const drainLimit = 4 << 10

// Result is the outcome of one ping. Error never carries the address: a ping address is itself a
// secret for most services, so only the scheme and host are logged.
type Result struct {
	At     time.Time
	OK     bool
	Status int // HTTP status when the server answered, 0 otherwise
	Error  string
}

// Status is what the screen shows: whether the heartbeat is on, whether an address is saved, and
// the last ping since the process started.
type Status struct {
	Enabled    bool       `json:"enabled"`
	Configured bool       `json:"configured"`
	LastAt     *time.Time `json:"last_at"`
	LastOK     *bool      `json:"last_ok"`
	LastStatus *int       `json:"last_status"`
	LastError  string     `json:"last_error" i18n:"external"` // text from the network, not worded by Epiak
}

// Sender pings the saved address. It has no reference to the incident engine: a failure cannot
// open or change an incident (spec 046, FR-003).
type Sender struct {
	Store *settings.Store
	// Current gives the settings kept in memory, so a tick every few seconds reads (and decrypts)
	// nothing (#386); nil reads them from Store.
	Current func() settings.Settings
	Alive   func(now time.Time) bool // the engine loop is running (incident.Engine.Alive)
	Clock   clock.Clock
	Log     *slog.Logger
	Client  *http.Client // nil: a client with the 10 s timeout

	mu     sync.Mutex
	sentAt time.Time // when the last ping started; zero until the first
	last   *Result
}

// Run ticks until ctx ends, pinging when one is due.
func (s *Sender) Run(ctx context.Context) {
	t := s.Clock.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C():
			s.Tick(ctx)
		}
	}
}

// Tick pings if the heartbeat is on, the address is saved, the interval has passed since the last
// ping, and the engine is alive. When the engine is not alive nothing is sent: the silence is the
// signal the external service waits for.
func (s *Sender) Tick(ctx context.Context) {
	var cur settings.Settings
	if s.Current != nil {
		cur = s.Current()
	} else {
		var err error
		if cur, err = s.Store.Get(ctx); err != nil {
			s.Log.Error("heartbeat: reading the settings failed", "err", err)
			return
		}
	}
	if !cur.HeartbeatEnabled || cur.HeartbeatURL == "" {
		return
	}
	now := s.Clock.Now()
	s.mu.Lock()
	due := s.sentAt.IsZero() || now.Sub(s.sentAt) >= time.Duration(cur.HeartbeatIntervalS)*time.Second
	s.mu.Unlock()
	if !due || !s.Alive(now) {
		return
	}
	s.Send(ctx, cur.HeartbeatURL)
}

// Send pings rawURL once and records the result. It is what the test button calls, whether or
// not the heartbeat is on.
func (s *Sender) Send(ctx context.Context, rawURL string) Result {
	now := s.Clock.Now()
	res := Result{At: now}
	host := hostOf(rawURL)
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		res.Error = "the address is not valid"
	} else {
		req.Header.Set("User-Agent", "Epiak")
		resp, err := client.Do(req)
		switch {
		case err != nil:
			res.Error = reason(err)
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, drainLimit))
			_ = resp.Body.Close()
			res.Status = resp.StatusCode
			res.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
			if !res.OK {
				res.Error = "HTTP " + http.StatusText(resp.StatusCode)
			}
		}
	}
	s.mu.Lock()
	s.sentAt = now
	s.last = &res
	s.mu.Unlock()
	if res.OK {
		s.Log.Info("heartbeat sent", "host", host, "status", res.Status)
	} else {
		s.Log.Warn("heartbeat failed", "host", host, "status", res.Status, "reason", res.Error)
	}
	return res
}

// Status reads the settings and the last ping.
func (s *Sender) Status(ctx context.Context) (Status, error) {
	cur, err := s.Store.Get(ctx)
	if err != nil {
		return Status{}, err
	}
	st := Status{Enabled: cur.HeartbeatEnabled, Configured: cur.HeartbeatURL != ""}
	s.mu.Lock()
	last := s.last
	s.mu.Unlock()
	if last != nil {
		at, ok := last.At, last.OK
		st.LastAt, st.LastOK, st.LastError = &at, &ok, last.Error
		if last.Status != 0 {
			code := last.Status
			st.LastStatus = &code
		}
	}
	return st, nil
}

// reason is a short text for a failed ping, without the address the client wraps around it.
func reason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}

// hostOf is the scheme and host of an address, for the log; "" when it does not parse.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
