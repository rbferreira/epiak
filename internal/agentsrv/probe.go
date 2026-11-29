// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// probeError is an error of Probe with the reason code a vantage shows for it.
type probeError struct{ code, text string }

func (e *probeError) Error() string { return "agentsrv: " + e.text }

// Code is the reason code, without the "@".
func (e *probeError) Code() string { return e.code }

// Errors of Probe besides ErrOffline. Each makes the agent's vantage unknown for the round, never
// failing; Code says which reason to show.
var (
	ErrProbeUnsupported error = &probeError{"probe_agent_too_old", "the agent cannot run checks for the server"}
	ErrSecretRefused    error = &probeError{"probe_secret_not_allowed", "the agent's host does not accept the check's secret"}
)

// probeWait is a run the server waits for: only the agent it was sent to may answer it, and only
// for the check it was sent for.
type probeWait struct {
	host   string
	check  int64
	answer chan agentproto.ProbeResult
}

// Probe sends one run of a check to host's agent and waits for its answer, until ctx ends (spec
// 092). A job with a secret is sent only when the policy this agent reported on its current stream
// accepts secrets: otherwise it is not sent at all, and ErrSecretRefused says why.
func (s *Service) Probe(ctx context.Context, host string, job agentproto.ProbeJob) (agentproto.ProbeResult, error) {
	s.mu.Lock()
	st := s.streams[host]
	switch {
	case st == nil:
		s.mu.Unlock()
		return agentproto.ProbeResult{}, ErrOffline
	case !st.probe:
		s.mu.Unlock()
		return agentproto.ProbeResult{}, ErrProbeUnsupported
	case job.Secret != "" && (st.policy == nil || st.policy.State != agentproto.PolicyOn || !st.policy.Allow.Secrets):
		s.mu.Unlock()
		return agentproto.ProbeResult{}, ErrSecretRefused
	}
	w := probeWait{host: host, check: job.Check, answer: make(chan agentproto.ProbeResult, 1)}
	s.probeWaits[job.ID] = w
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.probeWaits, job.ID)
		s.mu.Unlock()
	}()
	if err := s.sendOn(st, agentproto.Request{Type: agentproto.TypeProbe, Probe: &job}); err != nil {
		return agentproto.ProbeResult{}, err
	}
	select {
	case r := <-w.answer:
		return r, nil
	case <-st.done:
		select { // an agent that answers and disconnects at once has answered
		case r := <-w.answer:
			return r, nil
		default:
		}
		return agentproto.ProbeResult{}, ErrOffline
	case <-ctx.Done():
		return agentproto.ProbeResult{}, ctx.Err()
	}
}

// CanProbe reports whether host's agent is connected and announced it can run checks.
func (s *Service) CanProbe(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.streams[host]
	return st != nil && st.probe
}

// recordProbes hands each result to the run waiting for it, when that run was sent to this host;
// anything else (a late answer, another agent's run) is dropped.
func (s *Service) recordProbes(host string, rs []agentproto.ProbeResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rs {
		w, ok := s.probeWaits[r.ID]
		if !ok || w.host != host || w.check != r.Check {
			continue
		}
		r.Reason = clip(r.Reason, maxReason)
		select {
		case w.answer <- r:
		default:
		}
	}
}

// Bounds of a stored policy: what the agent sends is the agent's to write.
const (
	maxPolicyTarget = 253
	maxPolicyReason = 300
)

// boundPolicy keeps of a report what a policy can hold.
func boundPolicy(p agentproto.ProbePolicy) agentproto.ProbePolicy {
	switch p.State {
	case agentproto.PolicyOn, agentproto.PolicyOff, agentproto.PolicyIgnored:
	default:
		p.State = agentproto.PolicyIgnored
	}
	p.Reason, p.Path = clip(p.Reason, maxPolicyReason), clip(p.Path, maxPolicyTarget)
	if len(p.Targets) > agentproto.ProbeMaxTargets {
		p.Targets = p.Targets[:agentproto.ProbeMaxTargets]
	}
	for i := range p.Targets {
		p.Targets[i] = clip(p.Targets[i], maxPolicyTarget)
	}
	if len(p.Ports) > agentproto.ProbeMaxTargets {
		p.Ports = p.Ports[:agentproto.ProbeMaxTargets]
	}
	if len(p.Kinds) > 8 {
		p.Kinds = p.Kinds[:8]
	}
	p.Kinds = slices.DeleteFunc(p.Kinds, func(k string) bool { return len(k) > 8 })
	p.RunsPerMinute = min(max(p.RunsPerMinute, 0), agentproto.ProbeMaxRunsPerMinute)
	return p
}

// saveProbePolicy keeps what host's file allows, on the stream for the runs and in the database for
// the screens.
func (s *Service) saveProbePolicy(ctx context.Context, host string, p agentproto.ProbePolicy) {
	p = boundPolicy(p)
	s.mu.Lock()
	if st := s.streams[host]; st != nil {
		st.policy = &p
	}
	s.mu.Unlock()
	raw, _ := json.Marshal(p)
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET probe_policy = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?)`, string(raw), host)
		return err
	})
	if err != nil {
		s.cfg.Log.WarnContext(ctx, "storing what the agent's host allows failed", "host", host, "err", err)
	}
}

// setCanProbe remembers whether host's agent announced it can run checks, so that the check editor
// knows it while the agent is offline. Written when the agent connects.
func (s *Service) setCanProbe(ctx context.Context, host string, can bool) {
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE agents SET can_probe = ? WHERE host_id = (SELECT id FROM hosts WHERE name = ?) AND can_probe <> ?`, can, host, can)
		return err
	})
	if err != nil {
		s.cfg.Log.WarnContext(ctx, "remembering that the agent can run checks failed", "host", host, "err", err)
	}
}
