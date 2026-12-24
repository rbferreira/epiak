// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// liveness is what the last contacts of an agent said. It is kept in memory and written to the
// database once a minute: a write per heartbeat of 500 agents would be 33 synchronous writes a
// second (ADR-0011).
type liveness struct {
	lastSeen      time.Time
	version, arch string
	skewMS        int64
	buffer        string
	dirty         bool
	// Spec 005: the known services the agent last reported, and its answer to its package.
	services []string
	pkg      *agentproto.PackageResult
	// Spec 045: the diagnostics the agent said it can run; empty for an agent that predates them.
	diagnostics []string
}

// touch records a contact from host, with fn adding what the contact said. An agent reported
// failing is reported recovered at once, not at the next liveness check: after a reboot the
// agent connects within seconds, and its host's recovery must find it recovered already, or the
// engine re-confirms the silent agent and opens an incident for it (lab, quickstart section 3).
func (s *Service) touch(host string, fn func(*liveness)) {
	s.mu.Lock()
	l := s.contact[host]
	if l == nil {
		l = &liveness{}
		s.contact[host] = l
	}
	now := s.cfg.Clock.Now()
	l.lastSeen = now
	fn(l)
	l.dirty = true
	recovered := s.reported[host]
	if recovered {
		s.reported[host] = false
	}
	s.mu.Unlock()
	if recovered && s.cfg.Report != nil {
		s.reportIfCurrent(host, false, "", now)
	}
}

// flush writes the contacts since the last flush.
func (s *Service) flush(ctx context.Context) {
	s.mu.Lock()
	pending := map[string]liveness{}
	for host, l := range s.contact {
		if l.dirty {
			pending[host] = *l
			l.dirty = false
		}
	}
	s.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		for host, l := range pending {
			_, err := tx.ExecContext(ctx, `UPDATE agents SET last_seen_at = ?, version = IIF(? = '', version, ?),
				clock_skew_ms = ?, buffer_state = IIF(? = '', buffer_state, ?)
				WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`,
				db.FormatTime(l.lastSeen), l.version, l.version, l.skewMS, l.buffer, l.buffer, host)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "saving agent contacts failed", "err", err)
		// Kept for the next flush, not forgotten.
		s.mu.Lock()
		for host := range pending {
			if l := s.contact[host]; l != nil {
				l.dirty = true
			}
		}
		s.mu.Unlock()
	}
}

// FileState is a file of the host's actions.d as last reported.
type FileState struct {
	Path   string `json:"path"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty" i18n:"coded"`
}

// Gap is data an agent had to drop.
type Gap struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Samples int64     `json:"samples"`
}

// Agent is the view of an enrolled agent (contracts/rest-api.yaml).
type Agent struct {
	Host                 string      `json:"host"`
	Version              string      `json:"version"`
	Behind               bool        `json:"behind"`
	Arch                 string      `json:"arch"`
	Connected            bool        `json:"connected"`
	CanUninstall         bool        `json:"can_uninstall"` // connected and new enough to be asked to uninstall (spec 059)
	EnrolledAt           time.Time   `json:"enrolled_at"`
	LastSeenAt           *time.Time  `json:"last_seen_at"`
	CertificateExpiresAt time.Time   `json:"certificate_expires_at"`
	ClockSkewMS          int64       `json:"clock_skew_ms"`
	Buffer               string      `json:"buffer"`
	Files                []FileState `json:"files"`
	Gaps                 []Gap       `json:"gaps"`
	Update               *string     `json:"update" i18n:"coded"` // the state; after "failed: " a coded reason
	// Spec 005: the known services running, and whether the agent applied its package (nil:
	// no answer since the server started; an agent older than this version never answers).
	Services []string                  `json:"services"`
	Package  *agentproto.PackageResult `json:"package"`
	// Spec 045: the diagnostics the agent can run. Empty for an agent that predates them, or that
	// has not said since the server started.
	Diagnostics []string `json:"diagnostics"`
}

// Get returns the host's agent: ErrNoHost or ErrNoAgent when there is none.
func (s *Service) Get(ctx context.Context, host string) (Agent, error) {
	if _, err := hostID(ctx, s.cfg.DB.Read(), host); err != nil {
		return Agent{}, err
	}
	as, err := s.list(ctx, host)
	if err != nil {
		return Agent{}, err
	}
	if len(as) == 0 {
		return Agent{}, ErrNoAgent
	}
	gaps, err := s.gaps(ctx, host)
	if err != nil {
		return Agent{}, err
	}
	as[0].Gaps = gaps
	return as[0], nil
}

// List returns every enrolled agent, by host name.
func (s *Service) List(ctx context.Context) ([]Agent, error) { return s.list(ctx, "") }

func (s *Service) list(ctx context.Context, only string) ([]Agent, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT h.name, a.version, a.arch, a.enrolled_at, a.last_seen_at,
		a.cert_not_after, a.clock_skew_ms, a.buffer_state, a.files, a.update_state
		FROM agents a JOIN hosts h ON h.id = a.host_id WHERE ? = '' OR h.name = ? ORDER BY h.name`, only, only)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Agent{}
	for rows.Next() {
		var a Agent
		var enrolled, notAfter, files string
		var seen, update sql.NullString
		if err := rows.Scan(&a.Host, &a.Version, &a.Arch, &enrolled, &seen, &notAfter, &a.ClockSkewMS, &a.Buffer,
			&files, &update); err != nil {
			return nil, fmt.Errorf("agentsrv: list: %w", err)
		}
		if a.EnrolledAt, err = db.ParseTime(enrolled); err != nil {
			return nil, err
		}
		if a.CertificateExpiresAt, err = db.ParseTime(notAfter); err != nil {
			return nil, err
		}
		if seen.Valid {
			t, err := db.ParseTime(seen.String)
			if err != nil {
				return nil, err
			}
			a.LastSeenAt = &t
		}
		if err := json.Unmarshal([]byte(files), &a.Files); err != nil || a.Files == nil {
			a.Files = []FileState{}
		}
		if update.Valid {
			a.Update = &update.String
		}
		a.Gaps = []Gap{}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("agentsrv: list: %w", err)
	}
	// What the agents said since the last flush is newer than the database.
	s.mu.Lock()
	for i := range out {
		a := &out[i]
		a.Connected = s.streams[a.Host] != nil
		a.CanUninstall = s.canUninstall(a.Host)
		if l := s.contact[a.Host]; l != nil {
			seen := l.lastSeen
			a.LastSeenAt = &seen
			a.ClockSkewMS = l.skewMS
			if l.version != "" {
				a.Version = l.version
			}
			if l.buffer != "" {
				a.Buffer = l.buffer
			}
			a.Services, a.Package = l.services, l.pkg
			a.Diagnostics = l.diagnostics
		}
		if a.Services == nil {
			a.Services = []string{}
		}
		if a.Diagnostics == nil {
			a.Diagnostics = []string{}
		}
		a.Behind = agentproto.Older(a.Version, s.cfg.Version)
	}
	s.mu.Unlock()
	return out, nil
}

// gaps returns the host's last 20 gaps, newest first.
func (s *Service) gaps(ctx context.Context, host string) ([]Gap, error) {
	rows, err := s.cfg.DB.Read().QueryContext(ctx, `SELECT from_at, to_at, samples FROM agent_gaps WHERE host = ?
		ORDER BY id DESC LIMIT 20`, host)
	if err != nil {
		return nil, fmt.Errorf("agentsrv: gaps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Gap{}
	for rows.Next() {
		var g Gap
		var from, to string
		if err := rows.Scan(&from, &to, &g.Samples); err != nil {
			return nil, err
		}
		if g.From, err = db.ParseTime(from); err != nil {
			return nil, err
		}
		if g.To, err = db.ParseTime(to); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// results takes what the agent reports besides metrics. Files and gaps are handled here; local
// checks, actions and updates by the later parts of spec 003.
func (s *Service) results(w http.ResponseWriter, r *http.Request, host string) {
	var res agentproto.Results
	if !decode(w, r, maxResults, &res) {
		return
	}
	s.touch(host, func(*liveness) {})
	ctx := r.Context()
	res.Gaps = validGaps(res.Gaps)
	res.Gaps = res.Gaps[:min(len(res.Gaps), maxResultGaps)]
	res.Checks = res.Checks[:min(len(res.Checks), maxResultChecks)]
	res.Actions = res.Actions[:min(len(res.Actions), maxResultActions)]
	if res.Files != nil {
		res.Files = res.Files[:min(len(res.Files), maxResultFiles)]
	}
	res.Events = agentEvents(res.Events)
	for _, g := range res.Gaps {
		s.dropped.WithLabelValues(host).Add(float64(g.Samples))
	}
	changed, err := s.saveResults(ctx, host, res)
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "saving agent results failed", "host", host, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if changed && s.cfg.Changed != nil {
		s.cfg.Changed(context.WithoutCancel(ctx))
	}
	for _, c := range res.Checks {
		s.recordLocal(ctx, host, c)
	}
	s.recordActions(ctx, host, res.Actions)
	s.recordUpdate(ctx, host, res.Update)
	if len(res.Connections) > 0 && s.cfg.Traffic != nil {
		s.cfg.Traffic(host, withoutServer(res.Connections, r))
	}
	s.recordUninstall(ctx, host, res.Uninstall)
	s.recordScan(host, res)
	s.recordProbes(host, res.Probes) // spec 092
	if res.ProbePolicy != nil {
		s.saveProbePolicy(ctx, host, *res.ProbePolicy)
	}
	// A list or events that could not be stored are answered as a failure once the rest is done, so
	// the agent keeps them pending and sends them again; a 204 would make it forget them.
	failed := false
	if res.Containers != nil {
		if err := s.saveContainers(ctx, host, res.Containers); err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving the agent's container list failed", "host", host, "err", err)
			failed = true
		} else if s.cfg.ContainersSaved != nil {
			s.cfg.ContainersSaved(context.WithoutCancel(ctx), host)
		}
	}
	if len(res.Events) > 0 {
		if err := s.saveEvents(ctx, host, res.Events); err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving the agent's events failed", "host", host, "err", err)
			failed = true
		}
	}
	if res.Listeners != nil && s.cfg.Listeners != nil {
		if err := s.cfg.Listeners(ctx, host, res.Listeners); err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving the agent's listening ports failed", "host", host, "err", err)
			failed = true
		}
	}
	if res.Firewall != nil && s.cfg.Firewall != nil {
		if err := s.cfg.Firewall(ctx, host, res.Firewall); err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving the agent's firewall report failed", "host", host, "err", err)
			failed = true
		}
	}
	if res.Services != nil && s.cfg.Services != nil {
		if err := s.cfg.Services(ctx, host, res.Services); err != nil {
			s.cfg.Log.ErrorContext(ctx, "saving the agent's list of services failed", "host", host, "err", err)
			failed = true
		}
	}
	if res.Package != nil {
		p := *res.Package
		s.touch(host, func(l *liveness) { l.pkg = &p })
		if !p.Applied {
			s.cfg.Log.WarnContext(ctx, "the agent refused its package", "host", host, "package", p.ID, "version", p.Version, "err", p.Error)
		}
	}
	if failed {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validGaps keeps the gaps that describe a real period: a negative count would panic the counter,
// and a gap that ends before it starts is not one.
func validGaps(gs []agentproto.Gap) []agentproto.Gap {
	out := gs[:0]
	for _, g := range gs {
		if g.Samples >= 0 && !g.To.Before(g.From) {
			out = append(out, g)
		}
	}
	return out
}

// saveResults stores the files and gaps; changed says whether the host's local checks changed.
func (s *Service) saveResults(ctx context.Context, host string, res agentproto.Results) (changed bool, err error) {
	if res.Files == nil && len(res.Gaps) == 0 {
		return false, nil
	}
	now := db.FormatTime(s.cfg.Clock.Now())
	err = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		if res.Files != nil {
			files := make([]FileState, 0, len(res.Files))
			for _, f := range res.Files {
				files = append(files, FileState{Path: f.Path, State: f.State, Reason: f.Reason})
			}
			raw, err := json.Marshal(files)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE agents SET files = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`,
				string(raw), host); err != nil {
				return err
			}
			if changed, err = s.syncLocal(ctx, tx, host, res.Files); err != nil {
				return err
			}
			if err := s.syncActions(ctx, tx, host, res.Files); err != nil {
				return err
			}
		}
		for _, g := range res.Gaps {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agent_gaps (host, from_at, to_at, samples, reported_at)
				VALUES (?, ?, ?, ?, ?)`, host, db.FormatTime(g.From), db.FormatTime(g.To), g.Samples, now); err != nil {
				return err
			}
		}
		return nil
	})
	return changed, err
}

// withoutServer drops the connection the agent made to send this very report: reaching Epiak is
// the agent's own work, not a dependency of the host's (#409). The address is the one the agent
// reached, as this end of the connection sees it.
func withoutServer(conns []agentproto.Connection, r *http.Request) []agentproto.Connection {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return conns
	}
	srv, err := netip.ParseAddrPort(la.String())
	if err != nil {
		return conns
	}
	out := conns[:0:0]
	for _, c := range conns {
		if a, err := netip.ParseAddr(c.Remote); err == nil && a.Unmap() == srv.Addr().Unmap() && c.Port == int(srv.Port()) {
			continue
		}
		out = append(out, c)
	}
	return out
}
