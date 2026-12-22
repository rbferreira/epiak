// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 060: routing rules and on-call schedules. A rule says which channels an incident reaches
// by severity and label; the first rule that matches decides. The channels are chosen once, when
// the incident first notifies, and kept for the rest of its messages (incident_routes).

// Limits keep the document a person can read.
const (
	maxRules     = 100
	maxSchedules = 50
	maxMembers   = 50
)

var routingSeverities = []string{"critical", "high", "medium", "info"}

// Rule sends the incidents that match it to channels and to whoever is on call. Empty Severities
// match any; every label must be on the object (an empty value: the label exists).
type Rule struct {
	Severities []string          `json:"severities" yaml:"severities,omitempty"`
	Labels     map[string]string `json:"labels" yaml:"labels,omitempty"`
	Channels   []string          `json:"channels" yaml:"channels,omitempty"` // by name
	OnCall     []string          `json:"on_call" yaml:"on_call,omitempty"`   // schedules, by name
}

// Member is one person of a rotation: an Epiak user, when there is one, and the channels that reach
// them.
type Member struct {
	User     string   `json:"user,omitempty" yaml:"user,omitempty"`
	Channels []string `json:"channels" yaml:"channels"` // by name
}

// Label is how a member is shown: the user, else the first channel.
func (m Member) Label() string {
	if m.User != "" {
		return m.User
	}
	if len(m.Channels) > 0 {
		return m.Channels[0]
	}
	return ""
}

// Schedule is a weekly rotation: the members in turn, one per week, handing over at Handover on
// Weekday in Timezone.
type Schedule struct {
	Name     string   `json:"name" yaml:"-"`
	Timezone string   `json:"timezone" yaml:"timezone"`
	Weekday  int      `json:"weekday" yaml:"weekday"` // 0 Sunday to 6
	Handover string   `json:"handover" yaml:"handover"`
	StartsOn string   `json:"starts_on" yaml:"starts_on"`
	Members  []Member `json:"members" yaml:"members"`
}

// Routing is the whole configuration, replaced at once.
type Routing struct {
	Rules     []Rule     `json:"rules" yaml:"rules"`
	Schedules []Schedule `json:"schedules" yaml:"schedules"`
}

// OnCallNow says who is on call in one schedule, and who is next.
type OnCallNow struct {
	Schedule string     `json:"schedule"`
	Now      *ShiftView `json:"now"`
	Next     *ShiftView `json:"next"`
}

// ShiftView is a shift with its member, for the screen.
type ShiftView struct {
	Member Member    `json:"member"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
}

type storedMember struct {
	User     string  `json:"user"`
	Channels []int64 `json:"channels"`
}

type storedRule struct {
	severities []string
	labels     map[string]string
	channels   []int64
	schedules  []int64
}

type storedSchedule struct {
	id      int64
	name    string
	rot     rotation
	members []storedMember
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func fieldErr(field, code string, kv ...any) error {
	var p map[string]any
	if len(kv) > 0 {
		p = map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			p[kv[i].(string)] = kv[i+1]
		}
	}
	return &FieldError{Field: field, Code: code, Params: p}
}

func channelNames(ctx context.Context, q rowQuerier) (byName map[string]int64, byID map[int64]string, err error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM channels`)
	if err != nil {
		return nil, nil, fmt.Errorf("notify: channels: %w", err)
	}
	defer func() { _ = rows.Close() }()
	byName, byID = map[string]int64{}, map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, nil, err
		}
		byName[name], byID[id] = id, name
	}
	return byName, byID, rows.Err()
}

func loadSchedules(ctx context.Context, q rowQuerier) ([]storedSchedule, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, timezone, weekday, handover, starts_on, members FROM oncall_schedules ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("notify: schedules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []storedSchedule
	for rows.Next() {
		var s storedSchedule
		var members string
		if err := rows.Scan(&s.id, &s.name, &s.rot.Timezone, &s.rot.Weekday, &s.rot.Handover, &s.rot.StartsOn, &members); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(members), &s.members); err != nil {
			return nil, fmt.Errorf("notify: schedule %s: %w", s.name, err)
		}
		s.rot.Size = len(s.members)
		out = append(out, s)
	}
	return out, rows.Err()
}

func loadRules(ctx context.Context, q rowQuerier) ([]storedRule, error) {
	rows, err := q.QueryContext(ctx, `SELECT severities, labels, channels, schedules FROM routing_rules ORDER BY position`)
	if err != nil {
		return nil, fmt.Errorf("notify: rules: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []storedRule
	for rows.Next() {
		var r storedRule
		var sev, lbl, ch, sc string
		if err := rows.Scan(&sev, &lbl, &ch, &sc); err != nil {
			return nil, err
		}
		for _, x := range []struct {
			text string
			to   any
		}{{sev, &r.severities}, {lbl, &r.labels}, {ch, &r.channels}, {sc, &r.schedules}} {
			if err := json.Unmarshal([]byte(x.text), x.to); err != nil {
				return nil, fmt.Errorf("notify: rule: %w", err)
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Routing returns the rules and the schedules, with channels and schedules by name. A channel that
// has been deleted drops out.
func (s *Store) Routing(ctx context.Context) (Routing, error) { return routing(ctx, s.db.Read()) }

// Revision is what a save is based on: a number that changes whenever the rules or the schedules do,
// kept nowhere (the routing has no version of its own). It stays under 2^52, so a browser holds it.
func (r Routing) Revision() int64 {
	raw, _ := json.Marshal(r)
	h := fnv.New64a()
	_, _ = h.Write(raw)
	return int64(h.Sum64() >> 12)
}

func routing(ctx context.Context, q rowQuerier) (Routing, error) {
	_, byID, err := channelNames(ctx, q)
	if err != nil {
		return Routing{}, err
	}
	scheds, err := loadSchedules(ctx, q)
	if err != nil {
		return Routing{}, err
	}
	rules, err := loadRules(ctx, q)
	if err != nil {
		return Routing{}, err
	}
	names := func(ids []int64) []string {
		out := []string{}
		for _, id := range ids {
			if n, ok := byID[id]; ok {
				out = append(out, n)
			}
		}
		return out
	}
	schedName := map[int64]string{}
	out := Routing{Rules: []Rule{}, Schedules: []Schedule{}}
	for _, sc := range scheds {
		schedName[sc.id] = sc.name
		v := Schedule{Name: sc.name, Timezone: sc.rot.Timezone, Weekday: sc.rot.Weekday, Handover: sc.rot.Handover,
			StartsOn: sc.rot.StartsOn, Members: []Member{}}
		for _, m := range sc.members {
			v.Members = append(v.Members, Member{User: m.User, Channels: names(m.Channels)})
		}
		out.Schedules = append(out.Schedules, v)
	}
	for _, r := range rules {
		v := Rule{Severities: r.severities, Labels: r.labels, Channels: names(r.channels), OnCall: []string{}}
		if v.Severities == nil {
			v.Severities = []string{}
		}
		if v.Labels == nil {
			v.Labels = map[string]string{}
		}
		for _, id := range r.schedules {
			if n, ok := schedName[id]; ok {
				v.OnCall = append(v.OnCall, n)
			}
		}
		out.Rules = append(out.Rules, v)
	}
	return out, nil
}

// OnCall says, for every schedule, who is on call now and who is next.
func (s *Store) OnCall(ctx context.Context) ([]OnCallNow, error) {
	r, err := s.Routing(ctx)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := []OnCallNow{}
	for _, sc := range r.Schedules {
		o := OnCallNow{Schedule: sc.Name}
		view := func(sh Shift) *ShiftView {
			return &ShiftView{Member: sc.Members[sh.Member], Start: sh.Start, End: sh.End}
		}
		if sh, ok := sc.At(now); ok {
			o.Now = view(sh)
		}
		if sh, ok := sc.Next(now); ok {
			o.Next = view(sh)
		}
		out = append(out, o)
	}
	return out, nil
}

// SetRouting validates and stores the routing, and returns it as stored (the default start day of a
// schedule filled in).
func (s *Store) SetRouting(ctx context.Context, in Routing) (Routing, error) {
	err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.SetRoutingTx(ctx, tx, in) })
	if err != nil {
		return Routing{}, err
	}
	return s.Routing(ctx)
}

// SetRoutingIf is SetRouting when the routing still has the revision the caller read, and
// ErrVersionConflict when someone saved in between.
func (s *Store) SetRoutingIf(ctx context.Context, in Routing, revision int64) (Routing, error) {
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		cur, err := routing(ctx, tx)
		if err != nil {
			return err
		}
		if cur.Revision() != revision {
			return ErrVersionConflict
		}
		return s.SetRoutingTx(ctx, tx, in)
	})
	if err != nil {
		return Routing{}, err
	}
	return s.Routing(ctx)
}

// SetRoutingTx is SetRouting inside a transaction, for the import.
func (s *Store) SetRoutingTx(ctx context.Context, tx *sql.Tx, in Routing) error {
	byName, _, err := channelNames(ctx, tx)
	if err != nil {
		return err
	}
	users, err := userNames(ctx, tx)
	if err != nil {
		return err
	}
	if len(in.Rules) > maxRules {
		return fieldErr("rules", "routing_too_many", "max", maxRules)
	}
	if len(in.Schedules) > maxSchedules {
		return fieldErr("schedules", "routing_too_many", "max", maxSchedules)
	}
	now := s.clock.Now()
	type prepared struct {
		name string
		sc   Schedule
		raw  []storedMember
	}
	var scheds []prepared
	taken := map[string]bool{}
	for i, sc := range in.Schedules {
		f := fmt.Sprintf("schedules[%d]", i)
		if !namePattern.MatchString(sc.Name) {
			return fieldErr(f+".name", "invalid_name")
		}
		if taken[sc.Name] {
			return fieldErr(f+".name", "name_taken")
		}
		taken[sc.Name] = true
		if sc.Timezone == "" {
			return fieldErr(f+".timezone", "invalid_timezone")
		}
		loc, err := time.LoadLocation(sc.Timezone)
		if err != nil {
			return fieldErr(f+".timezone", "invalid_timezone")
		}
		if sc.Weekday < 0 || sc.Weekday > 6 {
			return fieldErr(f+".weekday", "invalid_weekday")
		}
		hh, mm, ok := parseHandover(sc.Handover)
		if !ok {
			return fieldErr(f+".handover", "invalid_handover")
		}
		if sc.StartsOn == "" {
			sc.StartsOn = latestHandover(loc, sc.Weekday, hh, mm, now).Format(dateLayout)
		} else if _, err := time.Parse(dateLayout, sc.StartsOn); err != nil || !datePattern.MatchString(sc.StartsOn) {
			return fieldErr(f+".starts_on", "invalid_date")
		}
		if len(sc.Members) == 0 {
			return fieldErr(f+".members", "schedule_no_members")
		}
		if len(sc.Members) > maxMembers {
			return fieldErr(f+".members", "routing_too_many", "max", maxMembers)
		}
		var raw []storedMember
		for j, m := range sc.Members {
			mf := fmt.Sprintf("%s.members[%d]", f, j)
			if m.User != "" && !users[m.User] {
				return fieldErr(mf+".user", "unknown_user", "name", m.User)
			}
			ids, err := channelIDs(mf+".channels", m.Channels, byName)
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				return fieldErr(mf+".channels", "member_no_channels")
			}
			raw = append(raw, storedMember{User: m.User, Channels: ids})
		}
		scheds = append(scheds, prepared{sc.Name, sc, raw})
	}
	for i, r := range in.Rules {
		f := fmt.Sprintf("rules[%d]", i)
		for _, sev := range r.Severities {
			if !slices.Contains(routingSeverities, sev) {
				return fieldErr(f+".severities", "invalid_severity", "name", sev)
			}
		}
		for k := range r.Labels {
			if k == "" || len(k) > 63 || strings.ContainsAny(k, "= \t\n") {
				return fieldErr(f+".labels", "invalid_label_name", "name", k)
			}
		}
		if _, err := channelIDs(f+".channels", r.Channels, byName); err != nil {
			return err
		}
		for _, n := range r.OnCall {
			if !taken[n] {
				return fieldErr(f+".on_call", "unknown_schedule", "name", n)
			}
		}
		if len(r.Channels)+len(r.OnCall) == 0 {
			return fieldErr(f, "rule_no_target")
		}
	}

	stamp := db.FormatTime(now)
	ids := map[string]int64{}
	for _, p := range scheds {
		members, _ := json.Marshal(p.raw)
		if _, err := tx.ExecContext(ctx, `INSERT INTO oncall_schedules (name, timezone, weekday, handover, starts_on, members, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET timezone = excluded.timezone, weekday = excluded.weekday, handover = excluded.handover,
				starts_on = excluded.starts_on, members = excluded.members, updated_at = excluded.updated_at`,
			p.name, p.sc.Timezone, p.sc.Weekday, p.sc.Handover, p.sc.StartsOn, string(members), stamp, stamp); err != nil {
			return fmt.Errorf("notify: schedule %s: %w", p.name, err)
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM oncall_schedules WHERE name = ?`, p.name).Scan(&id); err != nil {
			return err
		}
		ids[p.name] = id
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM routing_rules`); err != nil {
		return err
	}
	if len(scheds) == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM oncall_schedules`); err != nil {
			return err
		}
	} else {
		args := make([]any, len(scheds))
		for i, p := range scheds {
			args[i] = p.name
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM oncall_schedules WHERE name NOT IN (`+placeholders(len(args))+`)`, args...); err != nil {
			return err
		}
	}
	for i, r := range in.Rules {
		chans, _ := channelIDs("", r.Channels, byName)
		var scs []int64
		for _, n := range r.OnCall {
			scs = append(scs, ids[n])
		}
		sev, _ := json.Marshal(nonNil(r.Severities))
		lbl, _ := json.Marshal(nonNilMap(r.Labels))
		ch, _ := json.Marshal(nonNil(chans))
		sc, _ := json.Marshal(nonNil(scs))
		if _, err := tx.ExecContext(ctx, `INSERT INTO routing_rules (position, severities, labels, channels, schedules) VALUES (?, ?, ?, ?, ?)`,
			i, string(sev), string(lbl), string(ch), string(sc)); err != nil {
			return fmt.Errorf("notify: rule %d: %w", i, err)
		}
	}
	return nil
}

func nonNil[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func channelIDs(field string, names []string, byName map[string]int64) ([]int64, error) {
	var ids []int64
	for _, n := range names {
		id, ok := byName[n]
		if !ok {
			return nil, fieldErr(field, "unknown_channel", "name", n)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func userNames(ctx context.Context, q rowQuerier) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT username FROM users`)
	if err != nil {
		return nil, fmt.Errorf("notify: users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// rootLabels are the labels of what an incident's root belongs to: its host, or the target. name is
// the root's name, which says the host of a package's limit ("@code|host|..."). A root that has no
// labels (or is not one of those) matches only rules without labels.
func rootLabels(ctx context.Context, q rowQuerier, root, name string) map[string]string {
	kind, rest, _ := strings.Cut(strings.TrimSuffix(strings.TrimSuffix(root, "/blips"), "/notice"), ":")
	const ofHost = `SELECT labels FROM hosts WHERE name = ?`
	var row *sql.Row
	switch kind {
	case "host", "agent", "docker":
		row = q.QueryRowContext(ctx, ofHost, rest)
	case "container": // "container:<host>/<name>"
		host, _, _ := strings.Cut(rest, "/")
		row = q.QueryRowContext(ctx, ofHost, host)
	case "threshold":
		if !strings.HasPrefix(name, "@") || codedPart(name, 0) == "" {
			return nil
		}
		row = q.QueryRowContext(ctx, ofHost, codedPart(name, 0))
	case "check":
		row = q.QueryRowContext(ctx, `SELECT h.labels FROM checks c JOIN hosts h ON h.id = c.host_id WHERE c.id = ?`, rest)
	case "target":
		row = q.QueryRowContext(ctx, `SELECT labels FROM targets WHERE name = ?`, rest)
	default:
		return nil
	}
	var text string
	if err := row.Scan(&text); err != nil {
		return nil
	}
	var out map[string]string
	_ = json.Unmarshal([]byte(text), &out)
	return out
}

func (r storedRule) matches(severity string, labels map[string]string) bool {
	if len(r.severities) > 0 && !slices.Contains(r.severities, severity) {
		return false
	}
	for k, want := range r.labels {
		got, ok := labels[k]
		if !ok || (want != "" && got != want) {
			return false
		}
	}
	return true
}

// routeFilter says which channels a message of an incident goes to, as a SQL clause on the channels
// table ("" means every enabled channel) and its arguments. The first message of an incident
// evaluates the rules and keeps the answer; the next ones read it back. A host restart message has
// no incident, and routes as the opening of its first host's own incident would (spec 116, FR-019).
func (s *Service) routeFilter(ctx context.Context, tx *sql.Tx, p payload, incidentID int64) (string, []any, error) {
	if incidentID == 0 {
		if p.Restart == nil || len(p.Restart.Hosts) == 0 {
			return "", nil, nil // Epiak's own started, stopping and settling messages reach everyone
		}
		everyone, ids, why, err := s.evaluateFor(ctx, tx, "host:"+p.Restart.Hosts[0].Name, "", inventory.Critical)
		if err != nil {
			return "", nil, err
		}
		return s.channelFilter(ctx, tx, 0, everyone, ids, why)
	}
	everyone, ids, known, err := storedRoute(ctx, tx, incidentID)
	if err != nil {
		return "", nil, err
	}
	why := ""
	if !known {
		if p.Incident == nil {
			everyone = true
		} else {
			everyone, ids, why, err = s.evaluateFor(ctx, tx, p.Incident.Root, p.Incident.RootName, p.Incident.Severity)
			if err != nil {
				return "", nil, err
			}
		}
		body, _ := json.Marshal(nonNil(ids))
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_routes (incident_id, everyone, channels) VALUES (?, ?, ?)`,
			incidentID, everyone, string(body)); err != nil {
			return "", nil, fmt.Errorf("notify: route: %w", err)
		}
	}
	return s.channelFilter(ctx, tx, incidentID, everyone, ids, why)
}

func (s *Service) channelFilter(ctx context.Context, tx *sql.Tx, incidentID int64, everyone bool, ids []int64, why string) (string, []any, error) {
	if everyone {
		if why != "" {
			s.logFallback(incidentID, why)
		}
		return "", nil, nil
	}
	// The chosen channels that can be sent to now; none: fall back, never nowhere.
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var live int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM channels WHERE enabled = 1 AND id IN (`+placeholders(len(ids))+`)`, args...).Scan(&live); err != nil {
		return "", nil, err
	}
	if live == 0 {
		s.logFallback(incidentID, "none of the routed channels is enabled")
		return "", nil, nil
	}
	return ` AND id IN (` + placeholders(len(ids)) + `)`, args, nil
}

func (s *Service) logFallback(incidentID int64, why string) {
	if s.Log != nil {
		s.Log.Warn("notify: routing falls back to every channel", "incident", incidentID, "why", why)
	}
}

func storedRoute(ctx context.Context, tx *sql.Tx, incidentID int64) (everyone bool, ids []int64, known bool, err error) {
	var body string
	err = tx.QueryRowContext(ctx, `SELECT everyone, channels FROM incident_routes WHERE incident_id = ?`, incidentID).Scan(&everyone, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, false, nil
	}
	if err != nil {
		return false, nil, false, fmt.Errorf("notify: route: %w", err)
	}
	_ = json.Unmarshal([]byte(body), &ids)
	return everyone, ids, true, nil
}

// evaluateFor applies the rules to an object root (and its name) and severity. everyone is true when there are no
// rules (today's behaviour) or when the answer would be nobody; why says the latter.
func (s *Service) evaluateFor(ctx context.Context, tx *sql.Tx, root, name, severity string) (everyone bool, ids []int64, why string, err error) {
	rules, err := loadRules(ctx, tx)
	if err != nil {
		return false, nil, "", err
	}
	if len(rules) == 0 {
		return true, nil, "", nil
	}
	labels := rootLabels(ctx, tx, root, name)
	scheds, err := loadSchedules(ctx, tx)
	if err != nil {
		return false, nil, "", err
	}
	for _, r := range rules {
		if !r.matches(severity, labels) {
			continue
		}
		ids = slices.Clone(r.channels)
		for _, sid := range r.schedules {
			for _, sc := range scheds {
				if sc.id != sid {
					continue
				}
				if sh, ok := sc.rot.At(s.Clock.Now()); ok {
					for _, c := range sc.members[sh.Member].Channels {
						if !slices.Contains(ids, c) {
							ids = append(ids, c)
						}
					}
				}
			}
		}
		if len(ids) == 0 {
			return true, nil, "the matching rule has nobody to notify", nil
		}
		return false, ids, "", nil
	}
	return true, nil, "no routing rule matches", nil
}
