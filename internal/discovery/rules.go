// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// RuleLabel is the label a host made by a rule carries: the name of the rule.
const RuleLabel = "discovered_by"

// Bounds of a rule.
const (
	maxRulePorts  = 20
	maxRuleLabels = 20
	maxLabelText  = 256
	maxRuleVendor = 100
)

// Rule is written by an administrator: a match on range, open ports and vendor, and an action, which
// is to create the host with a package and labels. At least one criterion is needed.
type Rule struct {
	ID      int64             `json:"id"`
	Name    string            `json:"name"`
	RangeID *int64            `json:"range_id"`
	Range   string            `json:"range,omitempty"` // the range's name; on input, the way configuration names it
	Ports   []int             `json:"ports"`           // every one must be open
	Vendor  string            `json:"vendor"`          // a word the vendor contains, in any case
	Package string            `json:"package"`         // a host package, or empty for none
	Labels  map[string]string `json:"labels"`
	Enabled bool              `json:"enabled"`
	Version int64             `json:"version"`
	Hosts   int               `json:"hosts"` // how many devices it made hosts of
}

// Matches says whether the rule fits a device: its range, all its ports, its vendor.
func (r Rule) Matches(d Device) bool {
	if !r.Enabled {
		return false
	}
	if r.RangeID != nil && (d.RangeID == nil || *d.RangeID != *r.RangeID) {
		return false
	}
	for _, p := range r.Ports {
		if !slices.Contains(d.Ports, p) {
			return false
		}
	}
	if r.Vendor != "" && !strings.Contains(strings.ToLower(d.Vendor), strings.ToLower(r.Vendor)) {
		return false
	}
	return true
}

// validateRule checks and normalizes a rule.
func validateRule(r *Rule) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 100 {
		return &FieldError{Field: "name", Code: "discovery_invalid_name", Params: map[string]any{"max": 100}}
	}
	r.Vendor = strings.TrimSpace(r.Vendor)
	if len([]rune(r.Vendor)) > maxRuleVendor {
		return &FieldError{Field: "vendor", Code: "discovery_invalid_text", Params: map[string]any{"max": maxRuleVendor}}
	}
	if len(r.Ports) > maxRulePorts {
		return &FieldError{Field: "ports", Code: "discovery_too_many_ports", Params: map[string]any{"max": maxRulePorts}}
	}
	seen := map[int]bool{}
	ports := []int{}
	for _, p := range r.Ports {
		if p < 1 || p > 65535 {
			return &FieldError{Field: "ports", Code: "out_of_range", Params: map[string]any{"min": 1, "max": 65535}}
		}
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	sort.Ints(ports)
	r.Ports = ports
	if r.RangeID == nil && r.Range == "" && len(r.Ports) == 0 && r.Vendor == "" {
		return &FieldError{Field: "ports", Code: "discovery_rule_empty"}
	}
	if len(r.Labels) > maxRuleLabels {
		return &FieldError{Field: "labels", Code: "discovery_too_many_labels", Params: map[string]any{"max": maxRuleLabels}}
	}
	labels := map[string]string{}
	for k, v := range r.Labels {
		if code := inventory.ValidLabelKey(k); code != "" {
			return &FieldError{Field: "labels", Code: code, Params: map[string]any{"name": k}}
		}
		if v == "" || len(v) > maxLabelText {
			return &FieldError{Field: "labels", Code: "invalid_label_value", Params: map[string]any{"max": maxLabelText}}
		}
		labels[k] = v
	}
	r.Labels = labels
	r.Package = strings.TrimSpace(r.Package)
	if r.Package == "none" {
		r.Package = ""
	}
	return nil
}

func ruleConflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: discovery_rules.name") {
		return ErrNameTaken
	}
	return err
}

const ruleSelect = `SELECT r.id, r.name, r.range_id, COALESCE(g.name, ''), r.ports, r.vendor, r.package, r.labels, r.enabled, r.version,
	(SELECT COUNT(*) FROM discovery_devices d WHERE d.rule = r.name)
	FROM discovery_rules r LEFT JOIN discovery_ranges g ON g.id = r.range_id`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var rid sql.NullInt64
	var ports, labels string
	if err := row.Scan(&r.ID, &r.Name, &rid, &r.Range, &ports, &r.Vendor, &r.Package, &labels, &r.Enabled, &r.Version, &r.Hosts); err != nil {
		return Rule{}, err
	}
	if rid.Valid {
		r.RangeID = &rid.Int64
	}
	r.Ports, r.Labels = []int{}, map[string]string{}
	_ = json.Unmarshal([]byte(ports), &r.Ports)
	_ = json.Unmarshal([]byte(labels), &r.Labels)
	return r, nil
}

// ListRules returns the rules by name.
func (s *Store) ListRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.DB.Read().QueryContext(ctx, ruleSelect+` ORDER BY r.name`)
	if err != nil {
		return nil, fmt.Errorf("discovery: rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, fmt.Errorf("discovery: rules: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRule returns one rule.
func (s *Store) GetRule(ctx context.Context, id int64) (Rule, error) {
	r, err := scanRule(s.DB.Read().QueryRowContext(ctx, ruleSelect+` WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, ErrNotFound
	}
	if err != nil {
		return Rule{}, fmt.Errorf("discovery: rule: %w", err)
	}
	return r, nil
}

// rangeIDOf resolves the range a rule names (by name, as configuration does) or checks the id.
func rangeIDOf(ctx context.Context, tx *sql.Tx, r *Rule) (any, error) {
	switch {
	case r.Range != "":
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM discovery_ranges WHERE name = ?`, r.Range).Scan(&id); err != nil {
			return nil, &FieldError{Field: "range", Code: "discovery_range_unknown"}
		}
		return id, nil
	case r.RangeID != nil:
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM discovery_ranges WHERE id = ?`, *r.RangeID).Scan(&one); err != nil {
			return nil, &FieldError{Field: "range_id", Code: "discovery_range_unknown"}
		}
		return *r.RangeID, nil
	}
	return nil, nil
}

// CreateRule stores a rule. It creates nothing by itself: rules act after a scan.
func (s *Store) CreateRule(ctx context.Context, r Rule) (Rule, error) {
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.CreateRuleTx(ctx, tx, r)
		return err
	})
	if err != nil {
		return Rule{}, err
	}
	return s.GetRule(ctx, id)
}

// CreateRuleTx is CreateRule inside the caller's transaction.
func (s *Store) CreateRuleTx(ctx context.Context, tx *sql.Tx, r Rule) (int64, error) {
	if err := validateRule(&r); err != nil {
		return 0, err
	}
	rid, err := rangeIDOf(ctx, tx, &r)
	if err != nil {
		return 0, err
	}
	ports, _ := json.Marshal(r.Ports)
	labels, _ := json.Marshal(r.Labels)
	now := db.FormatTime(s.Clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO discovery_rules (name, range_id, ports, vendor, package, labels, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.Name, rid, string(ports), r.Vendor, r.Package, string(labels), r.Enabled, now, now)
	if err != nil {
		return 0, ruleConflict(fmt.Errorf("discovery: create rule: %w", err))
	}
	return res.LastInsertId()
}

// UpdateRule changes a rule; r.Version is the one the caller read.
func (s *Store) UpdateRule(ctx context.Context, r Rule) (Rule, error) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.UpdateRuleTx(ctx, tx, r) })
	if err != nil {
		return Rule{}, err
	}
	return s.GetRule(ctx, r.ID)
}

// UpdateRuleTx is UpdateRule inside the caller's transaction. Devices keep the name of the rule
// that made their hosts: a renamed rule renames it there too.
func (s *Store) UpdateRuleTx(ctx context.Context, tx *sql.Tx, r Rule) error {
	if err := validateRule(&r); err != nil {
		return err
	}
	rid, err := rangeIDOf(ctx, tx, &r)
	if err != nil {
		return err
	}
	var oldName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM discovery_rules WHERE id = ?`, r.ID).Scan(&oldName); err != nil {
		return ErrNotFound
	}
	ports, _ := json.Marshal(r.Ports)
	labels, _ := json.Marshal(r.Labels)
	res, err := tx.ExecContext(ctx, `UPDATE discovery_rules SET name = ?, range_id = ?, ports = ?, vendor = ?, package = ?, labels = ?, enabled = ?,
		version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		r.Name, rid, string(ports), r.Vendor, r.Package, string(labels), r.Enabled, db.FormatTime(s.Clock.Now()), r.ID, r.Version)
	if err != nil {
		return ruleConflict(fmt.Errorf("discovery: update rule: %w", err))
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	if oldName != r.Name {
		if _, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET rule = ? WHERE rule = ?`, r.Name, oldName); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRule removes a rule. Hosts it made stay, with their label.
func (s *Store) DeleteRule(ctx context.Context, id, version int64) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error { return s.DeleteRuleTx(ctx, tx, id, version) })
}

// DeleteRuleTx is DeleteRule inside the caller's transaction.
func (s *Store) DeleteRuleTx(ctx context.Context, tx *sql.Tx, id, version int64) error {
	var v int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM discovery_rules WHERE id = ?`, id).Scan(&v); err != nil {
		return ErrNotFound
	}
	if v != version {
		return ErrVersionConflict
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM discovery_rules WHERE id = ?`, id)
	return err
}

// Applied is a host a rule made.
type Applied struct {
	Rule    string
	Address string
	Host    string
	Package string // the package set on the host, if any
}

// ApplyRules runs the rules over the listed devices: one that nothing monitors, that is neither
// known nor ignored and was never made a host (by hand or by a rule) gets a host from the first rule,
// by name, that matches. The host is made as "Add as host" makes it, with the rule's package and
// labels, and carries the label discovered_by=<rule>. packageOK says whether a package still exists;
// a rule whose package is gone makes the host without it.
func (s *Store) ApplyRules(ctx context.Context, inv *inventory.Store, packageOK func(string) bool) ([]Applied, error) {
	rules, err := s.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	rules = slices.DeleteFunc(rules, func(r Rule) bool { return !r.Enabled })
	if len(rules) == 0 {
		return nil, nil
	}
	devices, err := s.ListDevices(ctx, ShowListed)
	if err != nil {
		return nil, err
	}
	adopted := map[int64]bool{}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT id FROM discovery_devices WHERE adopted = 1`)
	if err != nil {
		return nil, fmt.Errorf("discovery: rules: %w", err)
	}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			adopted[id] = true
		}
	}
	_ = rows.Close()
	// A device that changed address is two rows with one MAC (Fold keeps the one with a host apart):
	// the new row is that host's device, not one more for a rule to make a host of.
	taken := map[string]bool{}
	for _, d := range devices {
		if d.MAC != "" && (d.Host != "" || adopted[d.ID]) {
			taken[d.MAC] = true
		}
	}
	var out []Applied
	var first error
	for _, d := range devices {
		if d.Host != "" || d.State == StateKnown || adopted[d.ID] || taken[d.MAC] {
			continue
		}
		for _, r := range rules {
			if !r.Matches(d) {
				continue
			}
			pkg := r.Package
			if pkg != "" && packageOK != nil && !packageOK(pkg) {
				pkg = ""
			}
			name, err := s.adoptOne(ctx, inv, d, &r, pkg)
			if err != nil {
				if first == nil {
					first = fmt.Errorf("discovery: rule %s: %w", r.Name, err)
				}
				break // the other devices still get theirs
			}
			out = append(out, Applied{Rule: r.Name, Address: d.Address, Host: name, Package: pkg})
			break
		}
	}
	return out, first
}
