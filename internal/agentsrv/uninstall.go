// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Uninstall errors. The API words them (internal/api/agent_uninstall.go).
var (
	// ErrTooOld means the host's agent is connected but does not announce the uninstall feature, so
	// it cannot be asked (spec 059, FR-001).
	ErrTooOld = errors.New("agentsrv: the agent cannot be asked to uninstall itself")
	// ErrNoAnswer means the agent did not answer in time. Nothing is revoked yet; a late answer
	// still revokes (FR-007).
	ErrNoAnswer = errors.New("agentsrv: the agent did not answer")
	// ErrUninstallFailed means the agent answered that it could not remove itself. Nothing is
	// revoked; the agent keeps running. The reason is wrapped.
	ErrUninstallFailed = errors.New("agentsrv: the agent could not uninstall itself")
)

// uninstallWait is how long a request waits for the agent's answer, on the service's clock: a test
// with a fake clock moves it instead of waiting.
const uninstallWait = 60 * time.Second

// uninstallKeep is how long a request stays answerable. A server restart forgets it (FR-006).
const uninstallKeep = time.Hour

// uninstallRequest is the one uninstall the server waits for from a host's agent. Callers that
// come while it is open wait for the same answer instead of asking again.
type uninstallRequest struct {
	id      int64
	sent    time.Time
	settled chan struct{} // closed once the answer is settled: revoked, or the failure is known
	result  agentproto.UninstallResult
}

// hasFeature reports whether the request announces feature.
func hasFeature(h http.Header, feature string) bool {
	for _, f := range strings.Split(h.Get(agentproto.HeaderFeatures), ",") {
		if strings.TrimSpace(f) == feature {
			return true
		}
	}
	return false
}

// CanUninstall reports whether the host's agent is connected and can be asked to uninstall itself.
func (s *Service) CanUninstall(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canUninstall(host)
}

// canUninstall is CanUninstall for a caller holding s.mu.
func (s *Service) canUninstall(host string) bool {
	st := s.streams[host]
	return st != nil && st.uninstall
}

// Uninstall asks the host's agent to remove itself over its open connection and waits for its
// answer. It returns nil once the agent answered done and its certificate is revoked. The caller
// records the request in the audit log, with who asked and the outcome.
func (s *Service) Uninstall(ctx context.Context, host string) error {
	if _, err := hostID(ctx, s.cfg.DB.Read(), host); err != nil {
		return err
	}
	if err := s.requireAgent(ctx, host); err != nil {
		return err
	}
	s.mu.Lock()
	st := s.streams[host]
	if st == nil {
		s.mu.Unlock()
		return ErrOffline
	}
	if !st.uninstall {
		s.mu.Unlock()
		return ErrTooOld
	}
	req := s.openUninstall(host)
	if req == nil {
		id := s.cfg.Clock.Now().UnixNano()
		req = &uninstallRequest{id: id, sent: s.cfg.Clock.Now(), settled: make(chan struct{})}
		s.uninstalls[host] = req
		s.mu.Unlock()
		if err := s.Send(host, agentproto.Request{Type: agentproto.TypeUninstall, UninstallID: id}); err != nil {
			s.mu.Lock()
			if s.uninstalls[host] == req {
				delete(s.uninstalls, host)
			}
			s.mu.Unlock()
			return err
		}
	} else {
		s.mu.Unlock()
	}
	select {
	case <-req.settled:
		return uninstallOutcome(req.result)
	case <-s.cfg.Clock.After(uninstallWait):
		return ErrNoAnswer
	case <-ctx.Done():
		return ctx.Err()
	}
}

// openUninstall returns the host's request still open, or nil. The caller holds s.mu.
func (s *Service) openUninstall(host string) *uninstallRequest {
	req := s.uninstalls[host]
	if req == nil {
		return nil
	}
	if s.cfg.Clock.Now().Sub(req.sent) > uninstallKeep {
		delete(s.uninstalls, host)
		return nil
	}
	return req
}

func uninstallOutcome(r agentproto.UninstallResult) error {
	switch r.State {
	case agentproto.UninstallDone:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUninstallFailed, r.Error)
	}
}

// requireAgent returns ErrNoAgent when the host has no enrolled agent.
func (s *Service) requireAgent(ctx context.Context, host string) error {
	var n int
	if err := s.cfg.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM agents a JOIN hosts h ON h.id = a.host_id WHERE h.name = ?`, host).Scan(&n); err != nil {
		return fmt.Errorf("agentsrv: uninstall: %w", err)
	}
	if n == 0 {
		return ErrNoAgent
	}
	return nil
}

// recordUninstall takes the agent's answer to an uninstall request. Only an answer to the open
// request of this host is taken (FR-006). done revokes the agent's certificate, and the waiting
// request is released once that is done.
func (s *Service) recordUninstall(ctx context.Context, host string, r *agentproto.UninstallResult) {
	if r == nil || (r.State != agentproto.UninstallDone && r.State != agentproto.UninstallFailed) {
		return
	}
	s.mu.Lock()
	req := s.openUninstall(host)
	if req == nil || req.id != r.UninstallID {
		s.mu.Unlock()
		return
	}
	delete(s.uninstalls, host) // claimed: a second answer finds nothing
	s.mu.Unlock()
	res := *r
	if r.State == agentproto.UninstallDone {
		if err := s.revoke(ctx, host); err != nil {
			s.cfg.Log.ErrorContext(ctx, "revoking the agent after its uninstall failed", "host", host, "err", err)
			res = agentproto.UninstallResult{UninstallID: r.UninstallID, State: agentproto.UninstallFailed, Error: "revoke failed"}
		} else {
			s.audit(ctx, "agent.uninstalled", host, map[string]any{"request": r.UninstallID})
		}
	}
	s.mu.Lock()
	req.result = res
	s.mu.Unlock()
	close(req.settled)
}

// RevokeOnly revokes the host's agent certificate now, without asking the agent anything (spec 059,
// FR-008). The host keeps its history; its agent, if still installed, is refused from then on.
func (s *Service) RevokeOnly(ctx context.Context, host string) error {
	if _, err := hostID(ctx, s.cfg.DB.Read(), host); err != nil {
		return err
	}
	if err := s.requireAgent(ctx, host); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.uninstalls, host) // an answer that comes later finds no request
	s.mu.Unlock()
	return s.revoke(ctx, host)
}

// revoke deletes the host's enrolment, with what its files defined on the server, and ends the
// agent's connection: the same as removing the host's agent, which keeps the host itself (FR-005).
func (s *Service) revoke(ctx context.Context, host string) error {
	err := s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM agents WHERE host_id = ?`, id); err != nil {
			return err
		}
		if err := s.syncActions(ctx, tx, host, nil); err != nil {
			return err
		}
		_, err = s.syncLocal(ctx, tx, host, nil)
		return err
	})
	if err != nil {
		return fmt.Errorf("agentsrv: revoke: %w", err)
	}
	if err := s.Reconcile(ctx); err != nil {
		return fmt.Errorf("agentsrv: revoke: %w", err)
	}
	if s.cfg.Changed != nil {
		s.cfg.Changed(context.WithoutCancel(ctx))
	}
	return nil
}
