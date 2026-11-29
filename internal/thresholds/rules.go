// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package thresholds

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/rbferreira/epiak/internal/inventory"
)

// ErrNameTaken means another rule has the name.
var ErrNameTaken = errors.New("thresholds: rule name already in use")

// Rule is an alert rule a user writes in PromQL (spec 062): the expression returns the series in
// breach, and the evaluator treats a series present as crossed and one absent as recovered.
type Rule struct {
	ID       int64             `json:"id"`
	Name     string            `json:"name"`
	Expr     string            `json:"expr"`
	ForS     int64             `json:"for_s"`
	Severity string            `json:"severity"`
	Labels   map[string]string `json:"labels"`
	Enabled  bool              `json:"enabled"`
	Version  int64             `json:"version"`
}

const (
	maxRuleLabels = 10
	maxRuleExpr   = 2000
	maxRuleName   = 100
)

var labelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,49}$`)

// Validate checks the fields that need no query; the expression itself is checked by the caller
// against the query engine.
func (r *Rule) Validate() error {
	r.Name, r.Expr = strings.TrimSpace(r.Name), strings.TrimSpace(r.Expr)
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	switch {
	case r.Name == "" || len([]rune(r.Name)) > maxRuleName || strings.ContainsAny(r.Name, "\n\r|@"):
		return fmt.Errorf("%w: name", ErrInvalid)
	case r.Expr == "" || len(r.Expr) > maxRuleExpr:
		return fmt.Errorf("%w: expression", ErrInvalid)
	case r.ForS < 0 || r.ForS > 86400:
		return fmt.Errorf("%w: for_s", ErrInvalid)
	case !inventory.ValidSeverity(r.Severity):
		return fmt.Errorf("%w: severity", ErrInvalid)
	case len(r.Labels) > maxRuleLabels:
		return fmt.Errorf("%w: labels", ErrInvalid)
	}
	for k, v := range r.Labels {
		if !labelName.MatchString(k) || len([]rune(v)) > 100 || strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("%w: label %q", ErrInvalid, k)
		}
	}
	return nil
}

// asThreshold is the rule as the evaluator's loop sees it: ">" with no margin, which the loop
// bends to "present means crossed" because of the rule marker.
func (r Rule) asThreshold() Threshold {
	return Threshold{ID: r.ID, Name: r.Name, Expr: r.Expr, Op: ">", ForS: r.ForS, Severity: r.Severity,
		Enabled: r.Enabled, Version: r.Version, rule: &r}
}

const ruleColumns = `id, name, expr, for_s, severity, labels, enabled, version`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var labels string
	if err := row.Scan(&r.ID, &r.Name, &r.Expr, &r.ForS, &r.Severity, &labels, &r.Enabled, &r.Version); err != nil {
		return r, err
	}
	r.Labels = map[string]string{}
	if err := json.Unmarshal([]byte(labels), &r.Labels); err != nil {
		return r, fmt.Errorf("thresholds: rule %d labels: %w", r.ID, err)
	}
	return r, nil
}

func encodeLabels(l map[string]string) string {
	b, _ := json.Marshal(l) // a map of strings always encodes
	return string(b)
}

// Rules returns every rule by name.
func (s *Store) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+ruleColumns+` FROM alert_rules ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("thresholds: rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Rule returns one rule.
func (s *Store) Rule(ctx context.Context, id int64) (Rule, error) {
	return s.rule(ctx, s.db.Read(), id)
}

func (s *Store) rule(ctx context.Context, q querier, id int64) (Rule, error) {
	r, err := scanRule(q.QueryRowContext(ctx, `SELECT `+ruleColumns+` FROM alert_rules WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, ErrNotFound
	}
	return r, err
}

func nameTaken(ctx context.Context, tx *sql.Tx, name string, except int64) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM alert_rules WHERE name = ? AND id <> ?`, name, except).Scan(&n)
	return n > 0, err
}

// CreateRule stores a new rule.
func (s *Store) CreateRule(ctx context.Context, r Rule) (Rule, error) {
	if err := r.Validate(); err != nil {
		return Rule{}, err
	}
	var id int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		if taken, err := nameTaken(ctx, tx, r.Name, 0); err != nil {
			return err
		} else if taken {
			return ErrNameTaken
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO alert_rules (name, expr, for_s, severity, labels, enabled)
			VALUES (?, ?, ?, ?, ?, ?)`, r.Name, r.Expr, r.ForS, r.Severity, encodeLabels(r.Labels), r.Enabled)
		if err != nil {
			return fmt.Errorf("thresholds: create rule: %w", err)
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Rule{}, err
	}
	return s.Rule(ctx, id)
}

// UpdateRule replaces a rule's fields if its version is still r.Version.
func (s *Store) UpdateRule(ctx context.Context, r Rule) (Rule, error) {
	if err := r.Validate(); err != nil {
		return Rule{}, err
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.updateRule(ctx, tx, r) }); err != nil {
		return Rule{}, err
	}
	return s.Rule(ctx, r.ID)
}

func (s *Store) updateRule(ctx context.Context, tx *sql.Tx, r Rule) error {
	if taken, err := nameTaken(ctx, tx, r.Name, r.ID); err != nil {
		return err
	} else if taken {
		return ErrNameTaken
	}
	res, err := tx.ExecContext(ctx, `UPDATE alert_rules SET name = ?, expr = ?, for_s = ?, severity = ?, labels = ?,
		enabled = ?, version = version + 1 WHERE id = ? AND version = ?`,
		r.Name, r.Expr, r.ForS, r.Severity, encodeLabels(r.Labels), r.Enabled, r.ID, r.Version)
	if err != nil {
		return fmt.Errorf("thresholds: update rule: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.rule(ctx, tx, r.ID); err != nil {
			return err
		}
		return ErrVersionConflict
	}
	return nil
}

// DeleteRule removes a rule; the evaluator closes its incidents on its next pass.
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM alert_rules WHERE id = ?`, id)
		if err != nil {
			return fmt.Errorf("thresholds: delete rule: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// PutRuleTx makes the rule named r.Name r, creating it when new, inside the caller's transaction
// (an import, whose difference was already checked).
func (s *Store) PutRuleTx(ctx context.Context, tx *sql.Tx, r Rule) error {
	if err := r.Validate(); err != nil {
		return err
	}
	var id, version int64
	err := tx.QueryRowContext(ctx, `SELECT id, version FROM alert_rules WHERE name = ?`, r.Name).Scan(&id, &version)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO alert_rules (name, expr, for_s, severity, labels, enabled)
			VALUES (?, ?, ?, ?, ?, ?)`, r.Name, r.Expr, r.ForS, r.Severity, encodeLabels(r.Labels), r.Enabled)
		return err
	}
	if err != nil {
		return err
	}
	r.ID, r.Version = id, version
	return s.updateRule(ctx, tx, r)
}

// DropRuleTx removes the rule named name inside the caller's transaction.
func (s *Store) DropRuleTx(ctx context.Context, tx *sql.Tx, name string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM alert_rules WHERE name = ?`, name)
	return err
}

// ruleKey is the object key of one series of a rule: "threshold:r<id>/…", so the incident
// engine's handling of thresholds' series (persistence, resuming) applies.
func ruleKey(id int64, labels map[string]string) string {
	return keyOf(fmt.Sprintf("threshold:r%d", id), labels)
}

// ruleName names the object of one series of a rule: the rule's name, the host or instance, the
// series' other labels, then the rule's own labels.
func ruleName(r *Rule, labels map[string]string, host string) string {
	parts := []string{r.Name}
	switch {
	case host != "":
		parts = append(parts, host)
	case labels["instance"] != "":
		parts = append(parts, labels["instance"])
	}
	var extra []string
	for k, v := range labels {
		if k != "__name__" && k != "job" && k != "instance" && k != "host" {
			extra = append(extra, k+"="+v)
		}
	}
	sort.Strings(extra)
	var own []string
	for k, v := range r.Labels {
		own = append(own, k+"="+v)
	}
	sort.Strings(own)
	return strings.Join(append(append(parts, extra...), own...), " · ")
}
