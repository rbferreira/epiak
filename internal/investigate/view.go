// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package investigate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Proposal is a repair as the API shows it.
type Proposal struct {
	Commands      []ProposalCommand `json:"commands"`
	Expect        string            `json:"expect"`
	Risk          string            `json:"risk"`
	State         string            `json:"state"` // waiting, running, ran, failed, declined, expired, refused
	Refusal       string            `json:"refusal,omitempty"`
	Automatic     bool              `json:"automatic"`
	DecidedBy     string            `json:"decided_by,omitempty"`
	DecidedAt     *time.Time        `json:"decided_at,omitempty"`
	DeclineReason string            `json:"decline_reason,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	ExpiresAt     time.Time         `json:"expires_at"`
}

// Session is a session as the API shows it.
type Session struct {
	ID         int64      `json:"id"`
	IncidentID int64      `json:"incident_id"`
	Host       string     `json:"host"`
	Mode       string     `json:"mode"`
	Trigger    string     `json:"trigger"`
	State      string     `json:"state"` // running, done, failed
	EndReason  string     `json:"end_reason,omitempty"`
	Finding    *Finding   `json:"finding"`
	Model      string     `json:"model,omitempty"`
	TokensIn   int        `json:"tokens_in"`
	TokensOut  int        `json:"tokens_out"`
	Rating     string     `json:"rating,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	Steps      []Step     `json:"steps"`
	Proposal   *Proposal  `json:"proposal"`
	// Outputs says whether the steps carry their outputs (a viewer sees sessions without them).
	Outputs bool `json:"outputs"`
}

// Get returns a session; outputs false leaves the commands' outputs out (FR-006).
func (s *Service) Get(ctx context.Context, id int64, outputs bool) (Session, error) {
	var x Session
	var finding, model, rating, ended, end sql.NullString
	var started string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT id, incident_id, host, mode, trigger, state, end_reason, finding, model, tokens_in,
		tokens_out, rating, started_at, ended_at FROM investigations WHERE id = ?`, id).Scan(&x.ID, &x.IncidentID, &x.Host, &x.Mode,
		&x.Trigger, &x.State, &end, &finding, &model, &x.TokensIn, &x.TokensOut, &rating, &started, &ended)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	x.EndReason, x.Model, x.Rating, x.Outputs = end.String, model.String, rating.String, outputs
	x.StartedAt, _ = db.ParseTime(started)
	if ended.Valid {
		t, _ := db.ParseTime(ended.String)
		x.EndedAt = &t
	}
	if finding.Valid {
		var f Finding
		if json.Unmarshal([]byte(finding.String), &f) == nil {
			x.Finding = &f
		}
	}
	if x.Steps, err = s.steps(ctx, id, outputs); err != nil {
		return Session{}, err
	}
	if x.Proposal, err = s.proposalView(ctx, id); err != nil {
		return Session{}, err
	}
	return x, nil
}

// List returns the sessions of an incident, newest first.
func (s *Service) List(ctx context.Context, incidentID int64, outputs bool) ([]Session, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT id FROM investigations WHERE incident_id = ? ORDER BY id DESC`, incidentID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	out := []Session{}
	for _, id := range ids {
		x, err := s.Get(ctx, id, outputs)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *Service) steps(ctx context.Context, id int64, outputs bool) ([]Step, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT id, phase, command, reason, class, rule, ran, IFNULL(refusal, ''), exit_code,
		IFNULL(output, ''), cut_bytes, duration_ms, at FROM investigation_steps WHERE investigation_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Step{}
	for rows.Next() {
		var st Step
		var exit sql.NullInt64
		var at string
		if err := rows.Scan(&st.ID, &st.Phase, &st.Command, &st.Reason, &st.Class, &st.Rule, &st.Ran, &st.Refusal, &exit, &st.Output,
			&st.Cut, &st.Duration, &at); err != nil {
			return nil, err
		}
		if exit.Valid {
			e := int(exit.Int64)
			st.Exit = &e
		}
		if !outputs {
			st.Output = ""
		}
		st.At, _ = db.ParseTime(at)
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Service) proposalView(ctx context.Context, sessionID int64) (*Proposal, error) {
	var p Proposal
	var raw, created, expires string
	var refusal, decidedBy, decidedAt, reason sql.NullString
	err := s.DB.Read().QueryRowContext(ctx, `SELECT commands, expect, risk, state, refusal, automatic, decided_by, decided_at,
		decline_reason, created_at, expires_at FROM repair_proposals WHERE investigation_id = ?`, sessionID).Scan(&raw, &p.Expect, &p.Risk,
		&p.State, &refusal, &p.Automatic, &decidedBy, &decidedAt, &reason, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &p.Commands); err != nil {
		return nil, err
	}
	p.Refusal, p.DecidedBy, p.DeclineReason = refusal.String, decidedBy.String, reason.String
	p.CreatedAt, _ = db.ParseTime(created)
	p.ExpiresAt, _ = db.ParseTime(expires)
	if decidedAt.Valid {
		t, _ := db.ParseTime(decidedAt.String)
		p.DecidedAt = &t
	}
	if p.State == "waiting" && s.Clock.Now().After(p.ExpiresAt) {
		p.State = "expired"
	}
	return &p, nil
}

// Rate keeps a person's rating of a session's finding (FR-008).
func (s *Service) Rate(ctx context.Context, id int64, verdict, by string) error {
	if verdict != "up" && verdict != "down" {
		return ErrBadRating
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE investigations SET rating = ?, rated_by = ? WHERE id = ? AND finding IS NOT NULL`, verdict, by, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ErrBadRating is a rating other than up or down.
var ErrBadRating = errors.New("investigate: a rating is up or down")
