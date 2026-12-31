// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package thresholds stores the metric thresholds shipped with the monitoring packages and
// evaluates them (spec 002, Story 5; research R7). Users adjust or disable thresholds; they do
// not create them in v1 (clarification of 2026-10-14).
package thresholds

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/hostalias"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("thresholds: not found")
	ErrVersionConflict = errors.New("thresholds: changed by someone else")
	ErrInvalid         = errors.New("thresholds: invalid definition")
)

// Percent is the unit whose margin is in percentage points (ADR-0005).
const Percent = "percent"

// Threshold is a condition on a metric with the values a user can adjust.
type Threshold struct {
	ID       int64    `json:"id"`
	Package  string   `json:"package"`
	Name     string   `json:"name"`
	Expr     string   `json:"expr"`
	Op       string   `json:"op"` // > or <
	Unit     string   `json:"unit"`
	Value    float64  `json:"value"`
	ForS     int64    `json:"for_s"`
	Margin   *float64 `json:"margin"` // nil: the default margin
	Severity string   `json:"severity"`
	Defaults struct {
		Value    float64 `json:"value"`
		ForS     int64   `json:"for_s"`
		Severity string  `json:"severity"`
	} `json:"defaults"`
	Enabled bool  `json:"enabled"`
	Version int64 `json:"version"`

	rule *Rule // set for an alert rule written in PromQL (spec 062), which the loop evaluates as a threshold
}

// EffectiveMargin is the margin past the threshold a value must move back by to close an
// incident: 2 percentage points for percentages, 2% of the threshold otherwise (ADR-0005).
func (t Threshold) EffectiveMargin() float64 {
	if t.Margin != nil {
		return *t.Margin
	}
	if t.Unit == Percent {
		return 2
	}
	return math.Abs(t.Value) * 0.02
}

// Definition is what a monitoring package ships.
type Definition struct {
	Package, Name, Expr, Op, Unit, Severity string
	Value                                   float64
	ForS                                    int64
}

// Store reads and writes thresholds.
type Store struct {
	db    *db.DB
	clock clock.Clock
}

// NewStore returns a Store.
func NewStore(database *db.DB, clk clock.Clock) *Store { return &Store{db: database, clock: clk} }

// Define creates or updates a package's threshold. An existing one keeps the user's
// adjustments; its expression, comparison, unit and defaults follow the package, and so does a
// value, a duration or a severity that still was the package's: one nobody adjusted.
func (s *Store) Define(ctx context.Context, d Definition) error {
	if d.Package == "" || d.Name == "" || d.Expr == "" || (d.Op != ">" && d.Op != "<") ||
		!inventory.ValidSeverity(d.Severity) || d.ForS < 0 {
		return ErrInvalid
	}
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO thresholds (package, name, expr, op, unit, value, for_s, severity,
			default_value, default_for_s, default_severity) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (package, name) DO UPDATE SET expr = excluded.expr, op = excluded.op, unit = excluded.unit,
			value = CASE WHEN thresholds.value = thresholds.default_value THEN excluded.value ELSE thresholds.value END,
			for_s = CASE WHEN thresholds.for_s = thresholds.default_for_s THEN excluded.for_s ELSE thresholds.for_s END,
			severity = CASE WHEN thresholds.severity = thresholds.default_severity THEN excluded.severity ELSE thresholds.severity END,
			default_value = excluded.default_value, default_for_s = excluded.default_for_s,
			default_severity = excluded.default_severity, version = version + 1`,
			d.Package, d.Name, d.Expr, d.Op, d.Unit, d.Value, d.ForS, d.Severity, d.Value, d.ForS, d.Severity)
		return err
	})
}

// Update stores the adjustable values of t if its version is still t.Version.
func (s *Store) Update(ctx context.Context, t Threshold) (Threshold, error) {
	if !inventory.ValidSeverity(t.Severity) || t.ForS < 0 || t.ForS > 86400 || math.IsNaN(t.Value) || math.IsInf(t.Value, 0) ||
		t.Margin != nil && (*t.Margin < 0 || math.IsNaN(*t.Margin)) {
		return Threshold{}, ErrInvalid
	}
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateTx(ctx, tx, t) }); err != nil {
		return Threshold{}, err
	}
	return s.Get(ctx, t.ID)
}

// UpdateTx is Update inside the caller's transaction, for imports.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, t Threshold) error {
	if !inventory.ValidSeverity(t.Severity) || t.ForS < 0 || t.ForS > 86400 || math.IsNaN(t.Value) || math.IsInf(t.Value, 0) ||
		t.Margin != nil && (*t.Margin < 0 || math.IsNaN(*t.Margin)) {
		return ErrInvalid
	}
	res, err := tx.ExecContext(ctx, `UPDATE thresholds SET value = ?, for_s = ?, margin = ?, severity = ?, enabled = ?,
		version = version + 1 WHERE id = ? AND version = ?`, t.Value, t.ForS, t.Margin, t.Severity, t.Enabled, t.ID, t.Version)
	if err != nil {
		return fmt.Errorf("thresholds: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.get(ctx, tx, t.ID); err != nil {
			return err
		}
		return ErrVersionConflict
	}
	return nil
}

const columns = `id, package, name, expr, op, unit, value, for_s, margin, severity, default_value, default_for_s,
	default_severity, enabled, version`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Get returns one threshold.
func (s *Store) Get(ctx context.Context, id int64) (Threshold, error) {
	return s.get(ctx, s.db.Read(), id)
}

func (s *Store) get(ctx context.Context, q querier, id int64) (Threshold, error) {
	t, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM thresholds WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Threshold{}, ErrNotFound
	}
	return t, err
}

func scan(row interface{ Scan(...any) error }) (Threshold, error) {
	var t Threshold
	var margin sql.NullFloat64
	err := row.Scan(&t.ID, &t.Package, &t.Name, &t.Expr, &t.Op, &t.Unit, &t.Value, &t.ForS, &margin, &t.Severity,
		&t.Defaults.Value, &t.Defaults.ForS, &t.Defaults.Severity, &t.Enabled, &t.Version)
	if margin.Valid {
		t.Margin = &margin.Float64
	}
	return t, err
}

// List returns every threshold, by package and name.
func (s *Store) List(ctx context.Context) ([]Threshold, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM thresholds ORDER BY package, name`)
	if err != nil {
		return nil, fmt.Errorf("thresholds: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Threshold{}
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Engine is the part of the incident engine the evaluator feeds.
type Engine interface {
	Ensure(n inventory.Node)
	Report(key string, failing bool, reason string, at time.Time)
	Forget(ctx context.Context, key, resolution string)
}

// Querier runs an instant query: query.Engine.
type Querier interface {
	Vector(ctx context.Context, expr string, ts time.Time) ([]query.Sample, error)
}

// series is what the evaluator remembers of one series of one threshold.
type series struct {
	pending     time.Time // the condition holds since; zero when it does not
	firing      bool
	lastSeen    time.Time
	endedRounds int               // evaluations in a row the series was a remnant the source answered without (Absence.EndedWhen)
	labels      map[string]string // as last seen; after a restart, only the host its incident names
}

// Absence says what a missing series of a package's threshold means (spec 081, FR-022). The zero
// value is spec 002's: after the threshold's duration, its incident closes as "no data".
type Absence struct {
	// Resolution closes the incident of a series missing for the threshold's duration:
	// incident.NoData when empty, or incident.Recovered (the series ends with its condition) or
	// incident.Removed (the object it measured went away).
	Resolution string
	// HeldWhile is PromQL. While it returns a series of the missing series' host that agrees with
	// it on every label both carry, the missing series is held: its incident neither closes nor
	// changes. A failed query holds too. "epiak_docker_up == 0" (job, instance and host) holds a
	// container's series (host and container) while that host's Docker is down.
	HeldWhile string
	// EndedWhen is PromQL that returns the series the source has stopped sending while it kept
	// reporting: series whose last sample is older than a companion series of the same collection
	// (every push is one request, stored in one commit, so a series of the same push has the same
	// timestamp). Such a series is a remnant of the look-back, never the condition: it opens
	// nothing. EndedProof is PromQL for the companion's own word that the source answered (a failed
	// service is gone only if systemd listed the units); a remnant it holds for closes as recovered
	// once two evaluations in a row said so, so a view that is only half there closes nothing. A
	// failed query ends nothing. Only for a series that exists while its condition holds (spec 099,
	// issue 326); never with an occurrence, which ends by its window.
	EndedWhen, EndedProof string
	// Occurrence is the package's word that the threshold describes something that happened (spec
	// 099): its series' objects are occurrences, and their incidents close as "noted".
	Occurrence bool
}

// containerPrefix starts the key of a container's engine object (internal/containers).
const containerPrefix = "container:"

// Evaluator runs every enabled threshold every Interval.
type Evaluator struct {
	Store    *Store
	Query    Querier
	Range    Ranger // spec 053: the backtest's range queries; nil disables the backtest
	Engine   Engine
	Clock    clock.Clock
	Log      *slog.Logger
	HostOf   func(ctx context.Context) map[string]string // collection target name (job) → host name
	Interval time.Duration
	// Spec 005. PackageOf gives each host's packages, its own and its cluster's (research R1); a
	// package's threshold watches only the series of its hosts. Describe gives the labels that name
	// an object of a package's threshold; nil for a threshold no package ships, which keeps spec
	// 002's names.
	PackageOf func(ctx context.Context) map[string][]string
	Describe  func(pkg, name string) []string
	// Aliases are the names renamed hosts had (spec 036). A series still labelled with an old name
	// is the past of a host and is not evaluated; a series' object key hashes the host's first name,
	// so an open incident continues under the new one.
	Aliases *hostalias.Map
	// Absent says what a missing series of a package's threshold means (spec 081); nil, or the
	// zero Absence, closes it as "no data".
	Absent func(pkg, name string) Absence
	// SourceQuiet says why a host's data stopped arriving ("host_down": it does not answer;
	// "agent_silent": its agent sends nothing), or "" while it answers (spec 099). nil: never.
	SourceQuiet func(host string) string
	// Accepted is asked once a round for who accepted what a series of a package's threshold says
	// as known (spec 121: a kernel fault of one kernel release). Such a series is not watched, and
	// its open incident closes as accepted, naming who. nil, or an error: nothing is accepted.
	Accepted func(ctx context.Context) (func(pkg, name, host string, labels map[string]string) (by string, ok bool), error)
	// Unwatched gives, by host, the services a person left out of monitoring (spec 118): the linux
	// package's unit_failed and task_failed do not watch the series of their unit on that host, and
	// an open incident of one closes as removed. nil: none.
	Unwatched func(ctx context.Context) map[string]map[string]bool

	mu     sync.Mutex
	series map[string]*series // object key → state
}

// Resume takes back, after a restart, the series whose incidents are still open, by key and the
// name their incident has: they start as firing, so a recovered value resolves the same incident, a
// value still past the limit keeps it, and a series that never comes back closes as "no data" or
// as its package says. The labels are not stored; the host a package threshold's name carries
// ("@linux_container_exited|web1|web") is taken back, so a guard on the host (Docker down) still
// holds a series that is missing when the server starts (spec 081, FR-022).
func (ev *Evaluator) Resume(roots map[string]string) {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.series == nil {
		ev.series = map[string]*series{}
	}
	now := ev.Clock.Now()
	for k, name := range roots {
		if ev.series[k] == nil {
			st := &series{firing: true, lastSeen: now}
			if h := hostOfCodedName(name); h != "" {
				st.labels = map[string]string{"host": h}
				// The series is not in the engine until a sample of it comes back, which a series held
				// by its guard (Docker down) may not do for as long as the guard holds. Until then the
				// engine would not know whose it is: the incident would be missing from its host's row
				// (spec 096). The next sample replaces this with the real node.
				ev.Engine.Ensure(inventory.Node{Key: k, Name: name, Parents: []string{"host:" + h},
					Quiet: true, Flapping: true, Reminders: true, Host: h})
			}
			ev.series[k] = st
		}
	}
}

// hostOfCodedName is the host of a package threshold's coded name (codedName), "" for any other.
func hostOfCodedName(name string) string {
	parts := strings.Split(name, "|")
	if !strings.HasPrefix(name, "@") || len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// Key is the object key of one series of a threshold (research R2).
func Key(id int64, labels map[string]string) string {
	return keyOf(fmt.Sprintf("threshold:%d", id), labels)
}

func keyOf(prefix string, labels map[string]string) string {
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, k := range names {
		_, _ = fmt.Fprintf(h, "%s=%s\x00", k, labels[k])
	}
	return prefix + "/" + hex.EncodeToString(h.Sum(nil))[:16]
}

// key is the object key of a series, with its host label at the first name its host had.
func (ev *Evaluator) key(t Threshold, labels map[string]string) string {
	if h := labels["host"]; h != "" && !ev.Aliases.Empty() {
		if first := ev.Aliases.Canonical(h); first != h {
			labels = maps.Clone(labels)
			labels["host"] = first
		}
	}
	if t.rule != nil {
		return ruleKey(t.ID, labels)
	}
	return Key(t.ID, labels)
}

// displayName is the threshold name, the host or instance, and the labels that tell series apart.
func displayName(t Threshold, labels map[string]string, host string) string {
	parts := []string{t.Name}
	switch {
	case host != "":
		parts = append(parts, host)
	case labels["instance"] != "":
		parts = append(parts, labels["instance"])
	}
	var extra []string
	for k, v := range labels {
		if k != "__name__" && k != "job" && k != "instance" {
			extra = append(extra, k+"="+v)
		}
	}
	sort.Strings(extra)
	return strings.Join(append(parts, extra...), " · ")
}

// codedName names an object of a package's threshold so it reads in the reader's language
// (notify renders "@linux_filesystem_used|web1|/var"): the host, then the values of the labels the
// package names. A "|" in a value would split it, so it becomes "/".
func codedName(t Threshold, labels map[string]string, host string, named []string) string {
	parts := []string{"@" + t.Package + "_" + t.Name, host}
	for _, l := range named {
		parts = append(parts, strings.ReplaceAll(labels[l], "|", "/"))
	}
	return strings.Join(parts, "|")
}

// reason is the translatable reason of a crossing (notify renders "@threshold|…").
func reason(t Threshold, v float64) string {
	if t.rule != nil {
		return "@rule_match|" + readable(v)
	}
	return fmt.Sprintf("@threshold|%s|%s|%s|%s|%s_%s", readable(v), t.Unit, t.Op,
		strconv.FormatFloat(t.Value, 'f', -1, 64), t.Package, t.Name)
}

// readable rounds a measured value to what a person reads: 95.4, 3.27, 0.0123, 12345.
func readable(v float64) string {
	a := math.Abs(v)
	decimals := 0
	switch {
	case a == 0 || a >= 100:
	case a >= 10:
		decimals = 1
	case a >= 1:
		decimals = 2
	default:
		decimals = 2 - int(math.Floor(math.Log10(a))) // three significant digits
	}
	return strconv.FormatFloat(v, 'f', decimals, 64)
}

// Run evaluates every Interval until ctx ends.
func (ev *Evaluator) Run(ctx context.Context) {
	if ev.Interval == 0 {
		ev.Interval = 30 * time.Second
	}
	tick := ev.Clock.NewTicker(ev.Interval)
	defer tick.Stop()
	for {
		ev.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C():
		}
	}
}

// Once evaluates every enabled threshold now.
func (ev *Evaluator) Once(ctx context.Context) {
	ts, err := ev.Store.List(ctx)
	if err != nil {
		ev.Log.Error("thresholds: list", "err", err)
		return
	}
	rules, err := ev.Store.Rules(ctx)
	if err != nil {
		ev.Log.Error("thresholds: rules", "err", err)
		return
	}
	for _, r := range rules {
		ts = append(ts, r.asThreshold())
	}
	hosts := map[string]string{}
	if ev.HostOf != nil {
		hosts = ev.HostOf(ctx)
	}
	var pkgOf map[string][]string
	if ev.PackageOf != nil {
		pkgOf = ev.PackageOf(ctx)
	}
	overrides, err := ev.Store.Overrides(ctx)
	if err != nil {
		ev.Log.Error("thresholds: overrides", "err", err)
		overrides = nil // the package's values, until the next pass
	}
	var accepted func(pkg, name, host string, labels map[string]string) (string, bool)
	if ev.Accepted != nil {
		if accepted, err = ev.Accepted(ctx); err != nil {
			ev.Log.Error("thresholds: accepted", "err", err)
			accepted = nil // watched, until the next pass
		}
	}
	var unwatched map[string]map[string]bool
	if ev.Unwatched != nil {
		unwatched = ev.Unwatched(ctx)
	}
	now := ev.Clock.Now()
	ev.mu.Lock()
	defer ev.mu.Unlock()
	if ev.series == nil {
		ev.series = map[string]*series{}
	}
	live := map[string]bool{}
	for _, t := range ts {
		prefix := fmt.Sprintf("threshold:%d/", t.ID)
		if t.rule != nil {
			prefix = fmt.Sprintf("threshold:r%d/", t.ID)
		}
		if !t.Enabled {
			continue
		}
		samples, err := ev.Query.Vector(ctx, t.Expr, now)
		if err != nil {
			ev.Log.Warn("thresholds: evaluating", "threshold", t.Name, "err", err)
			for key := range ev.series { // a failed query is not missing data
				if strings.HasPrefix(key, prefix) {
					live[key] = true
				}
			}
			continue
		}
		var named []string
		if ev.Describe != nil && t.rule == nil {
			named = ev.Describe(t.Package, t.Name)
		}
		var absent Absence
		if ev.Absent != nil && t.rule == nil {
			absent = ev.Absent(t.Package, t.Name)
		}
		if absent.Occurrence {
			absent.EndedWhen, absent.EndedProof = "", ""
		}
		remnant := ev.guard(ctx, absent.EndedWhen, now, false)
		proof := ev.guard(ctx, absent.EndedProof, now, false)
		present := map[string]bool{} // the series the expression still returns, whatever is done with them below
		for _, smp := range samples {
			present[ev.key(t, smp.Labels)] = true
			// An agent's series carry their host; a target's, their job.
			host := smp.Labels["host"]
			if host == "" {
				host = hosts[smp.Labels["job"]]
			}
			if host != "" && ev.Aliases.Current(host) != host {
				continue // the past of a renamed host
			}
			if named != nil && (host == "" || (pkgOf != nil && !slices.Contains(pkgOf[host], t.Package))) {
				continue // a package's threshold watches its own hosts only
			}
			// A service left out of monitoring on its host (spec 118) is not watched, as a limit
			// disabled for the host is not.
			if t.Package == "linux" && (t.Name == "unit_failed" || t.Name == "task_failed") && t.rule == nil && unwatched[host][smp.Labels["unit"]] {
				if key := ev.key(t, smp.Labels); ev.series[key] != nil {
					ev.Engine.Forget(ctx, key, incident.Removed) // its open incident closes now
					delete(ev.series, key)
				}
				continue
			}
			// The host's own values (FR-005); disabled for the host, the series is not watched and
			// an open incident closes below.
			t := t
			if o, ok := overrides[t.ID][host]; ok && host != "" && t.rule == nil {
				if t = o.Apply(t); !t.Enabled {
					if key := ev.key(t, smp.Labels); ev.series[key] != nil {
						ev.Engine.Forget(ctx, key, incident.Removed) // its open incident closes now
						delete(ev.series, key)
					}
					continue
				}
			}
			if accepted != nil && t.rule == nil && host != "" {
				if by, ok := accepted(t.Package, t.Name, host, smp.Labels); ok {
					if key := ev.key(t, smp.Labels); ev.series[key] != nil {
						if f, ok := ev.Engine.(forgetterBy); ok {
							f.ForgetBy(ctx, key, incident.Accepted, by)
						} else {
							ev.Engine.Forget(ctx, key, incident.Accepted)
						}
						delete(ev.series, key)
					}
					continue
				}
			}
			if absent.EndedWhen != "" && remnant(smp.Labels) {
				continue // only the look-back still shows it: the source reported since, without it
			}
			forDur := time.Duration(t.ForS) * time.Second
			key := ev.key(t, smp.Labels)
			live[key] = true
			st := ev.series[key]
			if st == nil {
				st = &series{}
				ev.series[key] = st
			}
			st.lastSeen, st.labels, st.endedRounds = now, smp.Labels, 0
			name := displayName(t, smp.Labels, host)
			if named != nil {
				name = codedName(t, smp.Labels, host, named)
			}
			if t.rule != nil {
				name = ruleName(t.rule, smp.Labels, host)
			}
			node := inventory.Node{Key: key, Name: name, Severity: t.Severity,
				Flapping: true, Reminders: true, Occurrence: absent.Occurrence}
			if host != "" {
				// Held while its host is down; once the host is back, its series may still be the
				// outage's until the next scrape or read, so it crosses for its duration again (T043).
				node.Parents, node.Quiet, node.ReleaseS = []string{"host:" + host}, true, t.ForS
				node.Host = host // a disabled host's series are not watched (spec 020)
				if c := smp.Labels["container"]; c != "" && slices.Contains(named, "container") {
					// A container's series is held by its container, its engine and, when the
					// container belongs to a Coolify resource, that resource (spec 081, FR-022).
					node.Parents = []string{containerPrefix + host + "/" + c, "host:" + host}
				}
			}
			ev.Engine.Ensure(node)
			v := smp.Value
			crossed := v > t.Value
			margin := t.EffectiveMargin()
			recovered := v < t.Value-margin
			if t.Op == "<" {
				crossed, recovered = v < t.Value, v > t.Value+margin
			}
			if t.rule != nil {
				crossed, recovered = true, false // the expression returns the series in breach
			}
			if margin == 0 {
				// No margin, no hysteresis: a condition that is 1 or 0 ("> 0") closes when it is 0
				// again, not when it goes below 0, which it never does.
				recovered = !crossed
			}
			switch {
			case st.firing && recovered:
				st.firing, st.pending = false, time.Time{}
				ev.Engine.Report(key, false, reason(t, v), now) // what came back, for the closing (spec 099)
			case st.firing:
				ev.Engine.Report(key, true, reason(t, v), now)
			case crossed:
				if st.pending.IsZero() {
					st.pending = now
				}
				if now.Sub(st.pending) >= forDur {
					st.firing = true
					ev.Engine.Report(key, true, reason(t, v), now)
				}
			default:
				st.pending = time.Time{}
			}
		}
		// A series that stops receiving data for the threshold's duration closes as "no data",
		// or as the package says (Absence); the missing data is reported by the collection itself.
		held := ev.guard(ctx, absent.HeldWhile, now, true)
		for key, st := range ev.series {
			if !strings.HasPrefix(key, prefix) || live[key] {
				continue
			}
			if t.rule != nil { // the expression no longer returns it: not in breach any more
				ev.Engine.Forget(ctx, key, incident.Recovered)
				delete(ev.series, key)
				continue
			}
			// Gone from the look-back altogether is ended too: a host down longer than the look-back
			// comes back without the series, and the remnant query has nothing left to compare (#429).
			if absent.EndedWhen != "" && (remnant(st.labels) || !present[key]) && proof(st.labels) {
				// The source reported, and could answer, without it. Twice in a row: one evaluation
				// is a view that may be half there, and a service still failing must not close.
				if st.endedRounds++; st.endedRounds >= 2 {
					ev.Engine.Forget(ctx, key, incident.Recovered)
					delete(ev.series, key)
					continue
				}
				live[key] = true
				continue
			}
			st.endedRounds = 0
			if held(st.labels) {
				live[key] = true
				continue
			}
			if now.Sub(st.lastSeen) >= max(time.Duration(t.ForS)*time.Second, ev.Interval) {
				// Silence is not a recovery (spec 099): when the host stopped answering or its agent
				// stopped sending, the problem did not go away, Epiak stopped seeing it. The incident
				// stays open and says so; it closes once the data is back and the condition gone.
				host := st.labels["host"]
				if host == "" {
					host = hosts[st.labels["job"]]
				}
				if why := ev.sourceQuiet(host); why != "" {
					if q, ok := ev.Engine.(dataStopper); ok {
						q.DataStopped(ctx, key, why, st.lastSeen)
					}
					live[key] = true
					continue
				}
				resolution := incident.NoData
				if absent.Resolution != "" {
					resolution = absent.Resolution
				}
				ev.Engine.Forget(ctx, key, resolution)
				delete(ev.series, key)
				continue
			}
			live[key] = true
		}
	}
	// Disabled or removed thresholds close their incidents.
	for key := range ev.series {
		if !live[key] {
			ev.Engine.Forget(ctx, key, incident.Removed)
			delete(ev.series, key)
		}
	}
}

// forgetterBy is the part of the incident engine that closes an incident naming who did it.
type forgetterBy interface {
	ForgetBy(ctx context.Context, key, resolution, by string)
}

// dataStopper is the part of the incident engine that says on an incident that its data stopped.
type dataStopper interface {
	DataStopped(ctx context.Context, key, why string, since time.Time)
}

// sourceQuiet says why a missing series' source went quiet ("host_down", "agent_silent"), or ""
// when it still answers or nobody can tell.
func (ev *Evaluator) sourceQuiet(host string) string {
	if ev.SourceQuiet == nil || host == "" {
		return ""
	}
	return ev.SourceQuiet(host)
}

// guard evaluates an Absence's HeldWhile (or EndedWhen) once and says whether a series with the
// given labels is matched by it. A guard that cannot be evaluated answers onError for every series:
// true for a hold, which must not let go, false for an end, which must not close.
func (ev *Evaluator) guard(ctx context.Context, expr string, now time.Time, onError bool) func(map[string]string) bool {
	if expr == "" {
		return func(map[string]string) bool { return false }
	}
	var (
		done   bool
		failed bool
		sets   []map[string]string
	)
	return func(labels map[string]string) bool {
		if !done {
			done = true
			samples, err := ev.Query.Vector(ctx, expr, now)
			if err != nil {
				ev.Log.Warn("thresholds: evaluating a hold", "expr", expr, "err", err)
				failed = true
			}
			for _, smp := range samples {
				sets = append(sets, smp.Labels)
			}
		}
		if failed {
			return onError
		}
		return slices.ContainsFunc(sets, func(g map[string]string) bool { return holds(g, labels) })
	}
}

// holds says whether one series of a guard holds a missing series: the same host when the guard
// names one, and the same value for every other label both carry. A label only one of them has
// does not count: an aggregated rule ("max by (host, container)") has no job or instance, and a
// series resumed after a restart knows only its host.
func holds(guard, missing map[string]string) bool {
	for k, v := range guard {
		if k == "__name__" {
			continue
		}
		if m, ok := missing[k]; (ok && m != v) || (!ok && k == "host") {
			return false
		}
	}
	return true
}
