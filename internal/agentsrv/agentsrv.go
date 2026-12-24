// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentsrv is the server side of the agent protocol (spec 003,
// contracts/agent-protocol.md): enrollment tokens, enroll and renew, the request stream, the
// heartbeat, metrics by remote-write and the agent's results, all on the server's own HTTPS port
// with mutual TLS (research R2).
package agentsrv

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/store"
)

// Request body limits.
const (
	maxSmallBody = 64 << 10 // enroll, renew, heartbeat
	maxWriteBody = 8 << 20  // one remote-write batch
	maxResults   = 1 << 20
)

// What one results body may carry, by kind. The body size (maxResults) bounds the bytes, not the
// rows: a thousand tiny gaps or actions would each cost a write. The agent never sends more than a
// few of each in one report, so these are far above honest use and exist to bound a hostile one.
const (
	maxResultGaps    = 100
	maxResultChecks  = 500
	maxResultActions = 100
	maxResultFiles   = 500
)

// Writer stores remote-write batches; *store.Store is one.
type Writer interface {
	IngestRemoteWrite(ctx context.Context, compressed []byte, limit int, identity ...string) (store.WriteResult, error)
}

// Config is what the service needs from the rest of the server.
type Config struct {
	DB      *db.DB
	CA      *agentca.CA
	Audit   *audit.Log
	Clock   clock.Clock
	Log     *slog.Logger
	Version string // the server's version, which its agents should run
	Writer  Writer
	// SeriesLimit is the per-host series limit, the same default as scrape targets (research R9).
	SeriesLimit func(context.Context) int
	// Registerer receives the agents' metrics; nil keeps them unregistered.
	Registerer prometheus.Registerer
	// Report tells the incident engine an agent's liveness (research R11).
	Report func(key string, failing bool, reason string, at time.Time)
	// Changed asks for a change of the set of agents to be applied to the running parts: an
	// enrollment adds the agent's object to the incident engine. It may return before the change is
	// applied.
	Changed func(ctx context.Context)
	// Inventory holds the local checks; Checks records their results (research R12).
	Inventory *inventory.Store
	Checks    Recorder
	// Binaries gives the checksum sent with an update; AutoUpdate is the agent_auto_update
	// setting (research R14, FR-019).
	Binaries   Binaries
	AutoUpdate func(context.Context) bool
	// PackageFor is what the host's agent runs and keeps (spec 005); nil sends no package, and
	// agents keep their fixed set.
	PackageFor func(ctx context.Context, host string) (agentproto.Package, error)
	// AfterAction is called, off the agent's request, when an action of host's finishes having run
	// (done or timed out), so the server can check whether it fixed anything (spec 045). Nil: no check.
	AfterAction func(ctx context.Context, host string, run Run)
	// Traffic takes the outbound connections a host's agent reports (spec 064); nil drops them.
	Traffic func(host string, conns []agentproto.Connection)
	// Identity takes the identifiers a host's agent reports (spec 069); nil drops them.
	Identity func(ctx context.Context, host string, id agentproto.Identity)
	// ContainersSaved is told a host's container list was stored (spec 081, part 2), to build the
	// containers from it; nil: the list is only kept.
	ContainersSaved func(ctx context.Context, host string)
	// Listeners and Firewall take the lists a host's agent reports (spec 087, part 2); nil drops
	// them. An error is answered as a failure, so the agent keeps the list and sends it again.
	Listeners func(ctx context.Context, host string, r *agentproto.ListenerReport) error
	Firewall  func(ctx context.Context, host string, r *agentproto.FirewallReport) error
	// Services takes the host's list of services (spec 118); nil drops it. An error is answered as
	// a failure, as Listeners' is.
	Services func(ctx context.Context, host string, r *agentproto.ServiceReport) error
	// Leaving is told, once per notice, that host's agent said its machine is shutting down (spec
	// 116): kind is an agentproto Leave kind, at the server's time of the notice. It is called after
	// the notice is recorded as an event of the host. Nil: nothing is told.
	Leaving func(host, kind string, at time.Time)
	// Returned is told each time host's agent connects or sends a heartbeat without a notice (spec
	// 116): the engine decides whether that ends a restart window. Nil: nothing is told.
	Returned func(host string, at time.Time)
}

// Service serves the agent routes and knows which agents are connected.
type Service struct {
	cfg Config

	// repMu orders the reports of liveness to the engine: the one reported last must be the state
	// in reported, so each is made holding it, after checking that state again under mu.
	repMu   sync.Mutex
	mu      sync.Mutex
	streams map[string]*stream   // host -> its open stream
	contact map[string]*liveness // host -> what the last contacts said, flushed to the database
	leftAt  map[string]time.Time // host -> its last notice of a shutdown taken (spec 116)
	clashAt map[string]time.Time // host -> when two addresses holding its stream were last logged
	// refusedAs is the version a host's agent was last refused on, audited once (#706).
	refusedAs map[string]string

	dropped  *prometheus.CounterVec
	started  time.Time       // silence is counted from here for agents not heard from since
	reported map[string]bool // host -> the liveness last reported: failing or not
	refused  refusals        // when each source last had a refused enrolment audited (spec 033)

	uninstalls map[string]*uninstallRequest // host -> its open uninstall request (spec 059)
	scans      map[string]*scanWait         // host -> the scan the server waits for (spec 070)
	probeWaits map[int64]probeWait          // run -> the agent's answer it waits for (spec 092)
}

// New returns a Service. Call Run for the periodic work.
func New(cfg Config) *Service {
	s := &Service{cfg: cfg, streams: map[string]*stream{}, contact: map[string]*liveness{}, uninstalls: map[string]*uninstallRequest{}, scans: map[string]*scanWait{},
		probeWaits: map[int64]probeWait{},
		started:    cfg.Clock.Now(), reported: map[string]bool{}, refused: refusals{last: map[string]time.Time{}},
		dropped: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "epiak_agent_dropped_samples_total",
			Help: "Samples of an agent that never reached the storage: dropped from its buffer, or refused as too old or too new.",
		}, []string{"host"})}
	if cfg.Registerer != nil {
		cfg.Registerer.MustRegister(s.dropped, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "epiak_agents_connected",
			Help: "Agents with an open stream to this server.",
		}, func() float64 { return float64(s.ConnectedCount()) }))
	}
	return s
}

// Listening tells the service that agents can reach it from at: the silence of the agents not heard
// from since is counted from then, not from New, so a long start is no agent's silence (#663).
func (s *Service) Listening(at time.Time) {
	s.mu.Lock()
	s.started = at
	s.mu.Unlock()
}

// TLSConfig extends the listener's configuration for agents: the agent CA's server certificate
// for agentproto.ServerName, client certificates asked for but not required (browsers and API
// clients have none), and a handshake that fails for a certificate that is no longer the host's
// current one (FR-021). certificate answers every other server name.
func (s *Service) TLSConfig(base *tls.Config, certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)) *tls.Config {
	c := base.Clone()
	c.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello.ServerName == agentproto.ServerName {
			return s.cfg.CA.ServerCertificate(), nil
		}
		return certificate(hello)
	}
	c.ClientAuth = tls.VerifyClientCertIfGiven
	c.ClientCAs = s.cfg.CA.Pool()
	c.Time = s.cfg.Clock.Now
	c.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return nil
		}
		_, err := s.cfg.CA.Identify(cs.PeerCertificates[0])
		return err
	}
	c.NextProtos = []string{"h2", "http/1.1"}
	return c
}

// Register adds the agent routes.
func (s *Service) Register(handle func(pattern string, h http.Handler)) {
	handle("POST "+agentproto.PathEnroll, http.HandlerFunc(s.enroll))
	handle("POST "+agentproto.PathRenew, s.mtls(s.renew))
	handle("GET "+agentproto.PathStream, s.mtls(s.stream))
	handle("POST "+agentproto.PathHeartbeat, s.mtls(s.heartbeat))
	handle("POST "+agentproto.PathWrite, s.mtls(s.write))
	handle("POST "+agentproto.PathResults, s.mtls(s.results))
}

type agentHandler func(w http.ResponseWriter, r *http.Request, host string)

// mtls lets a request through only with the current certificate of an enrolled host. The handshake
// verified the chain and refused a stale certificate; this check covers what can change on an open
// connection: the certificate expiring, or the host being removed or repaired (FR-021).
func (s *Service) mtls(next agentHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.VerifiedChains) == 0 {
			refuse(w, http.StatusUnauthorized, agentproto.CodeCertificateRefused)
			return
		}
		host, err := s.cfg.CA.Current(r.TLS.PeerCertificates[0])
		if err != nil {
			s.cfg.Log.WarnContext(r.Context(), "agent certificate refused", "remote", r.RemoteAddr, "err", err)
			refuse(w, http.StatusUnauthorized, agentproto.CodeCertificateRefused)
			return
		}
		next(w, r, host)
	})
}

// Run flushes what agents report to the database every minute until ctx ends, and once more at
// the end. Once a day it deletes expired enrollment tokens and renews the server certificate of
// agentproto.ServerName when due.
func (s *Service) Run(ctx context.Context) {
	t := s.cfg.Clock.NewTicker(time.Minute)
	defer t.Stop()
	daily := func() {
		if err := s.PruneTokens(ctx); err != nil {
			s.cfg.Log.ErrorContext(ctx, "deleting expired enrollment tokens failed", "err", err)
		}
		if renewed, err := s.cfg.CA.RenewServerIfDue(ctx); err != nil {
			s.cfg.Log.ErrorContext(ctx, "renewing the agents' server certificate failed", "err", err)
		} else if renewed {
			s.cfg.Log.InfoContext(ctx, "renewed the agents' server certificate")
		}
	}
	daily()
	live := s.cfg.Clock.NewTicker(livenessEvery)
	defer live.Stop()
	for n := 1; ; {
		select {
		case <-ctx.Done():
			s.flush(context.WithoutCancel(ctx))
			return
		case <-live.C():
			s.checkLiveness(ctx)
		case <-t.C():
			s.flush(ctx)
			s.closeStaleRuns(ctx)
			s.advanceWaves(ctx)
			if n%(24*60) == 0 {
				daily()
			}
			n++
		}
	}
}

// Reconcile reloads the registry of current certificates and ends the streams of hosts that no
// longer have an agent, so removing a host revokes its agent at once (FR-021). The server calls
// it after every configuration change.
func (s *Service) Reconcile(ctx context.Context) error {
	if err := s.cfg.CA.Refresh(ctx); err != nil {
		return err
	}
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT h.name FROM agents a JOIN hosts h ON h.id = a.host_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	enrolled := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return err
		}
		enrolled[h] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for host, st := range s.streams {
		if !enrolled[host] {
			close(st.done)
			delete(s.streams, host)
		}
	}
	for host := range s.contact {
		if !enrolled[host] {
			delete(s.contact, host)
			s.dropped.DeleteLabelValues(host)
		}
	}
	for host := range s.reported {
		if !enrolled[host] {
			delete(s.reported, host)
		}
	}
	return nil
}

// HostRenamed follows a host's rename (spec 036): the registry of certificates is read again, so the
// agent's certificate, which keeps its old common name, is still the host's; what the service knows
// of the agent moves to the new name, so a rename is not a silence; and the open stream, which
// belongs to the old name, is ended: the agent connects again at once, now under the new name.
func (s *Service) HostRenamed(ctx context.Context, from, to string) error {
	if err := s.cfg.CA.Refresh(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.contact[from]; ok {
		s.contact[to] = l
		delete(s.contact, from)
	}
	if r, ok := s.reported[from]; ok {
		s.reported[to] = r
		delete(s.reported, from)
	}
	if u, ok := s.uninstalls[from]; ok {
		s.uninstalls[to] = u
		delete(s.uninstalls, from)
	}
	s.dropped.DeleteLabelValues(from)
	if st := s.streams[from]; st != nil {
		close(st.done)
		delete(s.streams, from)
	}
	return nil
}

func refuse(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, agentproto.Error{Code: code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// decode reads a small JSON body. Unknown fields are ignored: a newer agent may send more.
func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
		return false
	}
	return true
}

// ErrNoAgent means the host has no enrolled agent.
var ErrNoAgent = errors.New("agentsrv: the host has no agent")

// ErrNoHost means the host does not exist.
var ErrNoHost = errors.New("agentsrv: no such host")
