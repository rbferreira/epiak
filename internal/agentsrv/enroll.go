// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/agentca"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/db"
)

// IssueToken creates a single-use enrollment token for host, valid for one hour (FR-001). Only
// its hash is stored; the token is returned once, to be put in the install command.
func (s *Service) IssueToken(ctx context.Context, host, by string) (token string, expires time.Time, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, fmt.Errorf("agentsrv: token: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	now := s.cfg.Clock.Now()
	expires = now.Add(agentproto.TokenLifetime)
	err = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO enrollment_tokens (hash, host_id, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?)`, hashToken(token), id, by, db.FormatTime(now), db.FormatTime(expires))
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// PruneTokens deletes expired tokens, used or not.
func (s *Service) PruneTokens(ctx context.Context) error {
	return s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM enrollment_tokens WHERE expires_at < ?`, db.FormatTime(s.cfg.Clock.Now()))
		return err
	})
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func hostID(ctx context.Context, q querier, host string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, host).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoHost
	}
	return id, err
}

// errRefused ends an enrollment with the one answer given for an unknown, used or expired token.
var errRefused = errors.New("enrollment refused")

// refusalEvery is the least time between two audited refused enrollments from one source address
// (spec 033): a source guessing tokens writes one entry a minute, not one per guess.
const refusalEvery = time.Minute

// refusals remembers when each source address last had a refusal audited.
type refusals struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// allow reports whether a refusal from source at now is audited, and remembers it when it is. Entries
// older than refusalEvery are dropped whenever the map is touched, so it holds only the sources of
// the last minute.
func (r *refusals) allow(source string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, t := range r.last {
		if now.Sub(t) >= refusalEvery {
			delete(r.last, k)
		}
	}
	if _, ok := r.last[source]; ok {
		return false
	}
	r.last[source] = now
	return true
}

// sourceOf is the address of a request without its port, which changes with every connection.
func sourceOf(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

// enroll exchanges a token and a certificate request for a certificate (research R3). The token
// is marked used in the same transaction that records the certificate, so of two concurrent
// enrollments with one token only one succeeds.
func (s *Service) enroll(w http.ResponseWriter, r *http.Request) {
	var req agentproto.EnrollRequest
	if !decode(w, r, maxSmallBody, &req) {
		return
	}
	if !slices.Contains(agentproto.Arches, req.Arch) {
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
		return
	}
	ctx := r.Context()
	now := s.cfg.Clock.Now()
	var host string
	var issued agentca.Issued
	spend := func(tx *sql.Tx) error {
		hostID, name, err := usableToken(ctx, tx, req.Token, now)
		if err != nil {
			return err
		}
		host = name
		if issued, err = s.cfg.CA.Sign([]byte(req.CSR), host); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE enrollment_tokens SET used_at = ? WHERE hash = ? AND used_at IS NULL`,
			db.FormatTime(now), hashToken(req.Token))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errRefused
		}
		// A new enrollment of an enrolled host replaces its credential (repair); its history stays.
		_, err = tx.ExecContext(ctx, `INSERT INTO agents (host_id, cert_serial, cert_not_after, version, arch, enrolled_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (host_id) DO UPDATE SET cert_serial = excluded.cert_serial, cert_not_after = excluded.cert_not_after,
				version = excluded.version, arch = excluded.arch, enrolled_at = excluded.enrolled_at, update_state = NULL,
				prev_cert_serial = NULL`,
			hostID, issued.Serial, db.FormatTime(issued.NotAfter), req.Version, req.Arch, db.FormatTime(now))
		return err
	}
	// An unknown, used or expired token is refused on a read: guesses do not take the one write
	// connection from the incident engine (#704). spend checks it again, for two uses at once.
	_, _, err := usableToken(ctx, s.cfg.DB.Read(), req.Token, now)
	if err == nil {
		err = s.cfg.DB.Write(ctx, spend)
	}
	switch {
	case errors.Is(err, errRefused):
		if s.refused.allow(sourceOf(r.RemoteAddr), now) {
			s.record(ctx, r, "", "agent.enroll_refused", nil)
		}
		refuse(w, http.StatusUnauthorized, agentproto.CodeEnrollmentRefused)
		return
	case errors.Is(err, agentca.ErrBadRequest):
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
		return
	case err != nil:
		s.cfg.Log.ErrorContext(ctx, "agent enrollment failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := s.cfg.CA.Refresh(ctx); err != nil {
		s.cfg.Log.ErrorContext(ctx, "agent registry refresh failed", "err", err)
	}
	s.closeStream(host) // a repaired host's old agent, if still connected, is now refused
	// The enrollment is the agent's first contact: its silence counts from here, not from the
	// server's start, or a host slow to finish installing would be reported not reporting.
	s.touch(host, func(l *liveness) { l.version, l.arch = req.Version, req.Arch })
	if s.cfg.Changed != nil {
		s.cfg.Changed(context.WithoutCancel(ctx))
	}
	s.record(ctx, r, host, "agent.enroll", map[string]any{"version": req.Version, "arch": req.Arch})
	writeJSON(w, http.StatusOK, s.answer(host, issued))
}

// usableToken is the host of a token neither used nor expired, or errRefused.
func usableToken(ctx context.Context, q querier, token string, now time.Time) (hostID int64, host string, err error) {
	var expires string
	var used sql.NullString
	err = q.QueryRowContext(ctx, `SELECT t.host_id, t.expires_at, t.used_at, h.name FROM enrollment_tokens t
		JOIN hosts h ON h.id = t.host_id WHERE t.hash = ?`, hashToken(token)).Scan(&hostID, &expires, &used, &host)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errRefused
	}
	if err != nil {
		return 0, "", err
	}
	exp, err := db.ParseTime(expires)
	if err != nil {
		return 0, "", err
	}
	if used.Valid || !now.Before(exp) {
		return 0, "", errRefused
	}
	return hostID, host, nil
}

// renew issues a new certificate for the host of the current one (research R3). The certificate
// it replaces keeps working until the new one is first used: if the answer is lost, the agent
// still holds only the old one (and may renew again with it).
func (s *Service) renew(w http.ResponseWriter, r *http.Request, host string) {
	var req agentproto.RenewRequest
	if !decode(w, r, maxSmallBody, &req) {
		return
	}
	issued, err := s.cfg.CA.Sign([]byte(req.CSR), host)
	if err != nil {
		refuse(w, http.StatusBadRequest, agentproto.CodeBadRequest)
		return
	}
	ctx := r.Context()
	old := agentca.SerialOf(r.TLS.PeerCertificates[0].SerialNumber)
	err = s.cfg.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE agents SET prev_cert_serial = ?, cert_serial = ?, cert_not_after = ?
			WHERE cert_serial = ? OR prev_cert_serial = ?`,
			old, issued.Serial, db.FormatTime(issued.NotAfter), old, old)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errRefused // the host was removed or repaired meanwhile
		}
		return nil
	})
	if errors.Is(err, errRefused) {
		refuse(w, http.StatusUnauthorized, agentproto.CodeCertificateRefused)
		return
	}
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "agent renewal failed", "host", host, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := s.cfg.CA.Refresh(ctx); err != nil {
		s.cfg.Log.ErrorContext(ctx, "agent registry refresh failed", "err", err)
	}
	writeJSON(w, http.StatusOK, s.answer(host, issued))
}

func (s *Service) answer(host string, is agentca.Issued) agentproto.Certificate {
	return agentproto.Certificate{
		Certificate: is.PEM, CA: string(s.cfg.CA.CertPEM()), Host: host,
		RenewAfter: is.NotAfter.Add(-agentproto.CertLifetime + agentproto.RenewAfter),
	}
}

// record writes an audit entry for something an agent did. The actor is the host's agent.
func (s *Service) record(ctx context.Context, r *http.Request, host, action string, detail map[string]any) {
	if s.cfg.Audit == nil {
		return
	}
	name := "agent"
	object := ""
	if host != "" {
		name, object = "agent:"+host, "host:"+host
	}
	err := s.cfg.Audit.Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: name, Action: action,
		Object: object, Detail: detail, Source: r.RemoteAddr})
	if err != nil {
		s.cfg.Log.ErrorContext(ctx, "audit record failed", "action", action, "err", err)
	}
}
