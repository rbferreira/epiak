// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/store"
)

// ErrOffline means the host's agent has no open stream, so a request cannot reach it.
var ErrOffline = errors.New("agentsrv: the agent is not connected")

// stream is one agent's open request stream.
type stream struct {
	host        string
	source      string // the address it came from, without the port
	send        chan agentproto.Request
	done        chan struct{}
	uninstall   bool // the agent announced it understands TypeUninstall (spec 059)
	scan        bool // the agent announced it understands TypeScan (spec 070)
	scanExclude bool // and that it reads ScanJob.Exclude (spec 106)
	probe       bool // the agent announced it understands TypeProbe (spec 092)
	// policy is what the agent's host allows, as reported on this stream (spec 092); nil until it
	// reports, and guarded by the service's mutex.
	policy *agentproto.ProbePolicy
	// collectors the agent can run (spec 081); nil for an agent from before it announced them
	collectors []string
}

// stream holds the response open and writes the hello, then each request sent to the host
// (contracts/agent-protocol.md). A new stream of the same host replaces the old one, except
// an update's trial, which only gets the hello.
func (s *Service) stream(w http.ResponseWriter, r *http.Request, host string) {
	version, arch := r.Header.Get(agentproto.HeaderVersion), r.Header.Get(agentproto.HeaderArch)
	accepted := agentproto.Compatible(s.cfg.Version, version)
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	hello := agentproto.Hello{Type: agentproto.TypeHello, ServerVersion: s.cfg.Version, Accepted: accepted}
	if !accepted {
		_ = enc.Encode(hello)
		// The agent tries again every minute: one entry for each version it is refused on (#706).
		s.mu.Lock()
		again := s.refusedAs[host] == version
		if s.refusedAs == nil {
			s.refusedAs = map[string]string{}
		}
		s.refusedAs[host] = version
		s.mu.Unlock()
		if !again {
			s.record(r.Context(), r, host, "agent.version_refused", map[string]any{"version": version, "server": s.cfg.Version})
		}
		return
	}
	if r.Header.Get(agentproto.HeaderTrial) != "" {
		// An update's trial only asks whether the server accepts this build. The binary is not in
		// place yet, so the update is not done and the running agent keeps its stream; the new
		// binary's own connection after the swap is the success.
		if err := enc.Encode(hello); err == nil {
			_ = rc.Flush()
		}
		return
	}
	// Registered before the hello: once the agent reads it, the server already counts it as
	// connected on its version.
	st := &stream{host: host, source: sourceOf(r.RemoteAddr), send: make(chan agentproto.Request, 16), done: make(chan struct{}),
		uninstall: hasFeature(r.Header, agentproto.FeatureUninstall), scan: hasFeature(r.Header, agentproto.FeatureScan), scanExclude: hasFeature(r.Header, agentproto.FeatureScanExclude),
		probe:      hasFeature(r.Header, agentproto.FeatureProbe),
		collectors: agentproto.ParseCollectors(r.Header.Get(agentproto.HeaderCollectors))}
	clash := ""
	s.mu.Lock()
	if old := s.streams[host]; old != nil {
		close(old.done)
		// Another address still connected as this host: a cloned machine holding the same key, each
		// copy cutting the other's stream, or a host that changed address (#702).
		if now := s.cfg.Clock.Now(); old.source != st.source && now.Sub(s.clashAt[host]) >= time.Hour {
			if s.clashAt == nil {
				s.clashAt = map[string]time.Time{}
			}
			s.clashAt[host], clash = now, old.source
		}
	}
	s.streams[host] = st
	delete(s.leftAt, host) // the agent is back: its next notice is another shutdown (#699)
	delete(s.refusedAs, host)
	s.mu.Unlock()
	if clash != "" {
		s.cfg.Log.WarnContext(r.Context(), "an agent connected as a host whose stream was open from another address: two machines may hold its key",
			"host", host, "address", st.source, "other_address", clash)
	}
	defer s.dropStream(st)
	s.touch(host, func(l *liveness) { l.version, l.arch = version, arch })
	s.setCanScan(r.Context(), host, st.scan)
	s.setCanProbe(r.Context(), host, st.probe)
	s.connectedAs(r.Context(), host, version)
	if err := enc.Encode(hello); err != nil {
		return
	}
	_ = rc.Flush()
	// The host's package follows the hello (spec 005, research R4): an agent that restarted, or a
	// server that did, agree again on what is collected.
	if req, ok := s.packageRequest(r.Context(), host, st.collectors); ok {
		if s.sendOn(st, req) != nil {
			return // the stream is stuck or was replaced; the agent will connect again
		}
	}
	s.cfg.Log.InfoContext(r.Context(), "agent connected", "host", host, "version", version, "arch", arch)
	if s.cfg.Returned != nil {
		s.cfg.Returned(host, s.cfg.Clock.Now())
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-st.done:
			return
		case req := <-st.send:
			if err := enc.Encode(req); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func (s *Service) dropStream(st *stream) {
	s.mu.Lock()
	if s.streams[st.host] == st {
		delete(s.streams, st.host)
		s.cfg.Log.Info("agent disconnected", "host", st.host)
	}
	s.mu.Unlock()
}

// ConnectedCount is how many agents have an open stream now.
func (s *Service) ConnectedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams)
}

// closeStream ends the host's stream, if any.
func (s *Service) closeStream(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.streams[host]; st != nil {
		close(st.done)
		delete(s.streams, host)
	}
}

// CloseAll ends every stream, so the server's shutdown does not wait for them.
func (s *Service) CloseAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for host, st := range s.streams {
		close(st.done)
		delete(s.streams, host)
	}
}

// Connected reports whether the host's agent has an open stream.
func (s *Service) Connected(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[host] != nil
}

// packageRequest is the package request for host, when the server knows its packages, with only
// the collectors its agent knows (spec 081): an agent refuses a package naming one it does not.
func (s *Service) packageRequest(ctx context.Context, host string, known []string) (agentproto.Request, bool) {
	if s.cfg.PackageFor == nil {
		return agentproto.Request{}, false
	}
	p, err := s.cfg.PackageFor(ctx, host)
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "finding the host's package failed", "host", host, "err", err)
		return agentproto.Request{}, false
	}
	p = p.For(known)
	return agentproto.Request{Type: agentproto.TypePackage, Package: &p}, true
}

// SendPackage sends host's package to its agent after a change of the host's package; an agent
// not connected gets it when it connects.
func (s *Service) SendPackage(ctx context.Context, host string) {
	s.mu.Lock()
	st := s.streams[host]
	s.mu.Unlock()
	if st == nil {
		return // it gets its package when it connects
	}
	if req, ok := s.packageRequest(ctx, host, st.collectors); ok {
		// To the stream it was cut for, not to whichever the host has by now: a reconnect meanwhile
		// is an agent that may know other collectors, and it is given its own package at its hello.
		if err := s.sendOn(st, req); err != nil && !errors.Is(err, ErrOffline) {
			s.cfg.Log.WarnContext(ctx, "sending the package failed", "host", host, "err", err)
		}
	}
}

// Send queues a request on the host's stream.
func (s *Service) Send(host string, req agentproto.Request) error {
	s.mu.Lock()
	st := s.streams[host]
	s.mu.Unlock()
	if st == nil {
		return ErrOffline
	}
	return s.sendOn(st, req)
}

// sendOn queues a request on one stream.
func (s *Service) sendOn(st *stream, req agentproto.Request) error {
	select {
	case st.send <- req:
		return nil
	case <-st.done:
		return ErrOffline
	case <-time.After(5 * time.Second):
		return ErrOffline // the stream is stuck; the agent will reconnect
	}
}

// heartbeat records the agent's clock and buffer (research R16).
func (s *Service) heartbeat(w http.ResponseWriter, r *http.Request, host string) {
	var hb agentproto.Heartbeat
	if !decode(w, r, maxSmallBody, &hb) {
		return
	}
	now := s.cfg.Clock.Now()
	if hb.Identity != nil && s.cfg.Identity != nil {
		s.cfg.Identity(r.Context(), host, *hb.Identity)
	}
	s.touch(host, func(l *liveness) {
		if hb.Version != "" {
			l.version = hb.Version
		}
		if !hb.Time.IsZero() {
			l.skewMS = hb.Time.Sub(now).Milliseconds()
		}
		switch hb.Buffer {
		case agentproto.BufferOK, agentproto.BufferBuffering, agentproto.BufferUnavailable:
			l.buffer = hb.Buffer
		}
		// The report of services and diagnostics comes together; a host that runs none of the known
		// services sends an empty list, which the encoding leaves out, so the diagnostics decide.
		if hb.Services != nil || hb.Diagnostics != nil {
			l.services = hb.Services
			l.diagnostics = hb.Diagnostics // absent from an older agent: it cannot diagnose
		}
	})
	if hb.Leaving != nil {
		s.leaving(r.Context(), host, agentproto.LeaveKind(hb.Leaving.Kind), now)
	} else if s.cfg.Returned != nil {
		// The agent is there: a connection too soon after the notice to be a return leaves the
		// window open, and the next heartbeat ends it (spec 116, FR-015, #643).
		s.cfg.Returned(host, now)
	}
	w.WriteHeader(http.StatusNoContent)
}

// leavingEvery is how often one host's notice of a shutdown is taken.
const leavingEvery = time.Minute

// leaving takes an agent's notice that its machine is shutting down (spec 116): it becomes a fact
// of the host's timeline first, then the incident engine is told. A notice that cannot be stored
// is still passed on.
func (s *Service) leaving(ctx context.Context, host, kind string, now time.Time) {
	// One notice a minute for a host: an agent that repeats it fills neither the host's timeline
	// nor the log, and the engine is asked once.
	s.mu.Lock()
	last, seen := s.leftAt[host]
	if seen && now.Sub(last) < leavingEvery {
		s.mu.Unlock()
		return
	}
	if s.leftAt == nil {
		s.leftAt = map[string]time.Time{}
	}
	s.leftAt[host] = now
	s.mu.Unlock()
	ev := agentproto.HostEvent{Key: "shutdown:" + strconv.FormatInt(now.Unix(), 10), At: now, Kind: agentproto.EventShutdown,
		Detail: map[string]string{"kind": kind}}
	if err := s.saveEvents(ctx, host, []agentproto.HostEvent{ev}); err != nil {
		s.cfg.Log.WarnContext(ctx, "storing an agent's shutdown notice failed", "host", host, "err", err)
	}
	s.cfg.Log.InfoContext(ctx, "agent says its system is shutting down", "host", host, "kind", kind)
	if s.cfg.Leaving != nil {
		s.cfg.Leaving(host, kind, now)
	}
}

// write stores a remote-write batch under the host of the certificate (research R9).
func (s *Service) write(w http.ResponseWriter, r *http.Request, host string) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWriteBody))
	if err != nil {
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
		return
	}
	limit := 0
	if s.cfg.SeriesLimit != nil {
		limit = s.cfg.SeriesLimit(r.Context())
	}
	res, err := s.cfg.Writer.IngestRemoteWrite(r.Context(), body, limit, "job", "node", "instance", host, "host", host)
	s.touch(host, func(*liveness) {})
	if res.Dropped > 0 {
		s.dropped.WithLabelValues(host).Add(float64(res.Dropped))
	}
	switch {
	case errors.Is(err, store.ErrMalformed):
		s.cfg.Log.WarnContext(r.Context(), "malformed agent write", "host", host, "err", err)
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
	case err != nil:
		s.cfg.Log.ErrorContext(r.Context(), "agent write failed", "host", host, "err", err)
		http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
	case res.Limited:
		s.cfg.Log.WarnContext(r.Context(), "agent over its series limit", "host", host, "limit", limit, "kept", res.Series)
		refuse(w, http.StatusTooManyRequests, agentproto.CodeSeriesLimit)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
