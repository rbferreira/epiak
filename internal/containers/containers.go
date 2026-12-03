// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package containers keeps the containers of the hosts whose agents read a container engine
// (spec 081, part 2; ADR-0019): one row per host and name, built from the lists the agents send,
// the engine objects the incident engine watches, and their timeline entries.
package containers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Errors for the API layer.
var (
	ErrNotFound = errors.New("containers: not found")
	ErrPresent  = errors.New("containers: the agent still lists it")
)

// States beyond the engine's: gone from a complete list, and absent from one that left some out.
const (
	StateGone    = "gone"
	StateUnknown = "unknown"
)

// Keep is how long a gone container, and a host whose engine is no longer seen, are kept.
const Keep = 30 * 24 * time.Hour

// Container is one container as the API serves it. Labels, ids and the image digest stay out.
type Container struct {
	Host             string                     `json:"host"`
	Name             string                     `json:"name"`
	EngineName       string                     `json:"engine_name,omitempty"`
	Image            string                     `json:"image"`
	ComposeProject   string                     `json:"compose_project,omitempty"`
	ComposeService   string                     `json:"compose_service,omitempty"`
	Coolify          string                     `json:"coolify,omitempty"`           // the linked Coolify resource's host
	CoolifyComponent string                     `json:"coolify_component,omitempty"` // component inside a multi-container Coolify resource
	State            string                     `json:"state"`
	Health           string                     `json:"health,omitempty"`
	StartedAt        *time.Time                 `json:"started_at,omitempty"`
	FinishedAt       *time.Time                 `json:"finished_at,omitempty"`
	ExitCode         *int                       `json:"exit_code,omitempty"`
	ExitRequested    *bool                      `json:"exit_requested,omitempty"`
	OOMKilled        bool                       `json:"oom_killed,omitempty"`
	RestartCount     int                        `json:"restart_count"`
	Ports            []agentproto.ContainerPort `json:"ports,omitempty"`
	Expected         bool                       `json:"expected"`
	Incident         *int64                     `json:"incident,omitempty"`
	FirstSeen        time.Time                  `json:"first_seen"`
	LastSeen         time.Time                  `json:"last_seen"`
	GoneAt           *time.Time                 `json:"gone_at,omitempty"`
}

// Key is the engine object of the container.
func (c Container) Key() string { return Key(c.Host, c.Name) }

// Key is the engine object of a host's container.
func Key(host, name string) string { return "container:" + host + "/" + name }

// EngineKey is the engine object of a host's container engine.
func EngineKey(host string) string { return "docker:" + host }

// Running says whether a state counts as running in the lists' views.
func Running(state string) bool {
	return state == "running" || state == "restarting" || state == "paused"
}

// Attention says whether a container needs someone, its incident aside: unhealthy, down after an
// exit nobody asked for, or expected and gone.
func (c Container) Attention() bool {
	switch {
	case c.Health == "unhealthy":
		return true
	case c.State == StateGone:
		return c.Expected
	case (c.State == "exited" || c.State == "dead") && c.ExitRequested != nil && !*c.ExitRequested:
		return c.ExitCode == nil || *c.ExitCode != 0 || c.OOMKilled
	}
	return false
}

// Engine is what the agent last said of a host's container engine.
type Engine struct {
	State      string     `json:"state"` // ok, unreachable, unknown, none
	Kind       string     `json:"kind,omitempty"`
	Version    string     `json:"version,omitempty"`
	CgroupV2   bool       `json:"cgroup_v2"`
	Omitted    int        `json:"omitted"`
	ReportedAt *time.Time `json:"reported_at,omitempty"`
}

// Engine states in the API.
const (
	EngineOK          = "ok"
	EngineUnreachable = "unreachable"
	EngineUnknown     = "unknown" // the agent has not said for a while: no engine any more, or the host is silent
	EngineNone        = "none"    // the agent never reported an engine
)

// engineFresh is how long the last word on the engine stands: past it, its state is unknown.
const engineFresh = 5 * time.Minute

// Store reads and writes the containers.
type Store struct {
	DB    *db.DB
	Clock clock.Clock
}

const columns = `h.name, c.name, c.engine_name, c.image, c.compose_project, c.compose_service, c.state, c.health,
	c.started_at, c.finished_at, c.exit_code, c.exit_requested, c.oom_killed, c.restart_count, c.ports, c.expected,
	c.first_seen, c.last_seen, c.gone_at,
	IFNULL((SELECT l.name FROM hosts l WHERE c.coolify_uuid != '' AND l.coolify_id = c.coolify_kind || '/' || c.coolify_uuid
		ORDER BY l.id LIMIT 1), ''),
	(SELECT COUNT(*) FROM containers s WHERE c.coolify_uuid != '' AND s.host_id = c.host_id
		AND s.coolify_kind = c.coolify_kind AND s.coolify_uuid = c.coolify_uuid),
	(SELECT COUNT(*) FROM containers s WHERE c.coolify_uuid != '' AND c.compose_service != '' AND s.host_id = c.host_id
		AND s.coolify_kind = c.coolify_kind AND s.coolify_uuid = c.coolify_uuid AND s.compose_service = c.compose_service)`

func scan(row interface{ Scan(...any) error }) (Container, error) {
	var c Container
	var started, finished, gone sql.NullString
	var exit, requested sql.NullInt64
	var ports string
	var resourceCount, sameServiceCount int
	err := row.Scan(&c.Host, &c.Name, &c.EngineName, &c.Image, &c.ComposeProject, &c.ComposeService, &c.State, &c.Health,
		&started, &finished, &exit, &requested, &c.OOMKilled, &c.RestartCount, &ports, &c.Expected,
		(*timeText)(&c.FirstSeen), (*timeText)(&c.LastSeen), &gone, &c.Coolify, &resourceCount, &sameServiceCount)
	if err != nil {
		return c, err
	}
	c.CoolifyComponent = coolifyComponent(c.Coolify, c.ComposeService, c.Name, resourceCount, sameServiceCount)
	c.StartedAt, c.FinishedAt, c.GoneAt = parsed(started), parsed(finished), parsed(gone)
	if exit.Valid {
		v := int(exit.Int64)
		c.ExitCode = &v
	}
	if requested.Valid {
		v := requested.Int64 != 0
		c.ExitRequested = &v
	}
	_ = json.Unmarshal([]byte(ports), &c.Ports)
	return c, nil
}

// coolifyComponent names a container's component inside a Coolify resource that has more than one
// container on the host (spec 098): empty when unlinked or single-container; the Compose service
// when unique inside the resource; "<service> (<name>)" when scaled replicas share a Compose
// service; or the raw name when no Compose service is set.
func coolifyComponent(coolify, composeService, name string, resourceCount, sameServiceCount int) string {
	if coolify == "" || resourceCount <= 1 {
		return ""
	}
	svc := strings.TrimSpace(composeService)
	raw := strings.TrimSpace(name)
	switch {
	case svc != "" && sameServiceCount > 1 && raw != "" && raw != svc:
		return svc + " (" + raw + ")"
	case svc != "":
		return svc
	default:
		return raw
	}
}

// Title is the name a person knows a container by (spec 098, spec 099): its Coolify resource, with
// its component when the resource runs several containers on the host; otherwise its own name.
func (c Container) Title() string {
	coolify := strings.TrimSpace(c.Coolify)
	if coolify == "" {
		return c.Name
	}
	if comp := strings.TrimSpace(c.CoolifyComponent); comp != "" {
		return coolify + " (" + comp + ")" // in a sentence: "o contêiner n8n (db) em docker1"
	}
	return coolify
}

// Titles maps "host/name" to the title of every container whose title is not its own name: the
// containers of a Coolify resource. Messages name a container by it (spec 099).
func (s *Store) Titles(ctx context.Context) (map[string]string, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+columns+` FROM containers c JOIN hosts h ON h.id = c.host_id
		WHERE c.coolify_uuid != ''`)
	if err != nil {
		return nil, fmt.Errorf("containers: titles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		if t := c.Title(); t != c.Name {
			out[c.Host+"/"+c.Name] = t
		}
	}
	return out, rows.Err()
}

// timeText scans a stored time.
type timeText time.Time

func (t *timeText) Scan(v any) error {
	s, ok := v.(string)
	if !ok {
		return fmt.Errorf("containers: time %T", v)
	}
	p, err := db.ParseTime(s)
	*t = timeText(p)
	return err
}

func parsed(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t, err := db.ParseTime(s.String)
	if err != nil {
		return nil
	}
	return &t
}

// Filter narrows List.
type Filter struct {
	Host string // "" is every host
	Q    string // matched against the name, engine name, Coolify resource, Compose project/service, image and host, ignoring case
}

// List returns the containers, by host, running first, then by name.
func (s *Store) List(ctx context.Context, f Filter) ([]Container, error) {
	q := `SELECT ` + columns + ` FROM containers c JOIN hosts h ON h.id = c.host_id`
	var args []any
	if f.Host != "" {
		q += ` WHERE h.name = ?`
		args = append(args, f.Host)
	}
	rows, err := s.DB.Read().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("containers: list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Container{}
	words := strings.Fields(strings.ToLower(f.Q))
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, fmt.Errorf("containers: list: %w", err)
		}
		if len(words) > 0 && !matchesQuery(c, words) {
			continue
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b Container) int {
		if a.Host != b.Host {
			return strings.Compare(a.Host, b.Host)
		}
		if ra, rb := Running(a.State), Running(b.State); ra != rb {
			if ra {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// matchesQuery reports whether every lower-cased search word appears in at least one searchable
// field of c: its raw and engine names, Coolify resource name, Compose project and service, image,
// or host.
func matchesQuery(c Container, words []string) bool {
	fields := []string{
		strings.ToLower(c.Name),
		strings.ToLower(c.EngineName),
		strings.ToLower(c.Coolify),
		strings.ToLower(c.CoolifyComponent),
		strings.ToLower(c.ComposeProject),
		strings.ToLower(c.ComposeService),
		strings.ToLower(c.Image),
		strings.ToLower(c.Host),
	}
	for _, w := range words {
		if !slices.ContainsFunc(fields, func(v string) bool { return strings.Contains(v, w) }) {
			return false
		}
	}
	return true
}

// Get returns one container.
func (s *Store) Get(ctx context.Context, host, name string) (Container, error) {
	c, err := scan(s.DB.Read().QueryRowContext(ctx, `SELECT `+columns+` FROM containers c JOIN hosts h ON h.id = c.host_id
		WHERE h.name = ? AND c.name = ?`, host, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Container{}, ErrNotFound
	}
	return c, err
}

// Engine returns what is known of a host's engine.
func (s *Store) Engine(ctx context.Context, host string) (Engine, error) {
	var e Engine
	var applied, seen string
	var up bool
	err := s.DB.Read().QueryRowContext(ctx, `SELECT x.engine, x.engine_version, x.cgroup_v2, x.omitted, x.applied_at, x.seen_at, x.up
		FROM container_hosts x JOIN hosts h ON h.id = x.host_id WHERE h.name = ?`, host).
		Scan(&e.Kind, &e.Version, &e.CgroupV2, &e.Omitted, &applied, &seen, &up)
	if errors.Is(err, sql.ErrNoRows) {
		return Engine{State: EngineNone}, nil
	}
	if err != nil {
		return Engine{}, fmt.Errorf("containers: engine: %w", err)
	}
	if t, err := db.ParseTime(applied); err == nil {
		e.ReportedAt = &t
	}
	t, _ := db.ParseTime(seen)
	switch {
	case s.Clock.Now().Sub(t) > engineFresh:
		e.State = EngineUnknown
	case up:
		e.State = EngineOK
	default:
		e.State = EngineUnreachable
	}
	return e, nil
}

// SetExpected turns a container's expected switch on or off: an expected container that vanishes
// opens an incident (spec 081, FR-023).
func (s *Store) SetExpected(ctx context.Context, host, name string, expected bool) (Container, error) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE containers SET expected = ? WHERE name = ? AND host_id = (SELECT id FROM hosts WHERE name = ?)`,
			expected, name, host)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return Container{}, err
	}
	return s.Get(ctx, host, name)
}

// Forget removes a container that is gone; one the agent still lists is refused.
func (s *Store) Forget(ctx context.Context, host, name string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		var id int64
		var gone sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT c.id, c.gone_at FROM containers c JOIN hosts h ON h.id = c.host_id
			WHERE h.name = ? AND c.name = ?`, host, name).Scan(&id, &gone)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !gone.Valid {
			return ErrPresent
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM containers WHERE id = ?`, id)
		return err
	})
}

// Prune removes the containers gone for Keep, and every container of a host whose engine has not
// been seen for Keep together with the list its agent last sent. keep says which engine objects
// have an open incident: their rows stay.
func (s *Store) Prune(ctx context.Context, keep func(key string) bool) (int64, error) {
	cutoff := db.FormatTime(s.Clock.Now().Add(-Keep))
	var removed int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT c.id, h.name, c.name FROM containers c JOIN hosts h ON h.id = c.host_id
			LEFT JOIN container_hosts x ON x.host_id = c.host_id
			WHERE (c.gone_at IS NOT NULL AND c.gone_at < ?) OR x.seen_at < ?`, cutoff, cutoff)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			var host, name string
			if err := rows.Scan(&id, &host, &name); err != nil {
				_ = rows.Close()
				return err
			}
			if keep == nil || !keep(Key(host, name)) {
				ids = append(ids, id)
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.ExecContext(ctx, `DELETE FROM containers WHERE id = ?`, id); err != nil {
				return err
			}
		}
		removed = int64(len(ids))
		// A host whose engine is long gone, and that has no row left, forgets its engine and list.
		for _, q := range []string{
			`DELETE FROM agent_containers WHERE host_id IN (SELECT host_id FROM container_hosts WHERE seen_at < ?
				AND host_id NOT IN (SELECT host_id FROM containers))`,
			`DELETE FROM container_hosts WHERE seen_at < ? AND host_id NOT IN (SELECT host_id FROM containers)`,
		} {
			if _, err := tx.ExecContext(ctx, q, cutoff); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("containers: prune: %w", err)
	}
	return removed, nil
}

// Omitted is how many containers every host's agent left out at its cap, as last reported.
func (s *Store) Omitted(ctx context.Context) (int, error) {
	var n int
	err := s.DB.Read().QueryRowContext(ctx, `SELECT IFNULL(SUM(omitted), 0) FROM container_hosts`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("containers: omitted: %w", err)
	}
	return n, nil
}

// Event is one timeline entry a container left (FR-026).
type Event struct {
	Host      string            `json:"host"`
	At        time.Time         `json:"at"`
	Kind      string            `json:"kind"`
	Container string            `json:"container"`
	Title     string            `json:"title,omitempty"` // the name a person knows it by, when not its own (spec 099)
	Detail    map[string]string `json:"detail" i18n:"data"`
}

// MaxEvents is how many entries Events returns.
const MaxEvents = 200

// Events returns every host's container entries since a time, latest first.
func (s *Store) Events(ctx context.Context, since time.Time) ([]Event, error) {
	args := []any{db.FormatTime(since)}
	for _, k := range EventKinds {
		args = append(args, k)
	}
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name, e.at, e.kind, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE e.at >= ? AND e.kind IN (`+strings.TrimSuffix(strings.Repeat("?,", len(EventKinds)), ",")+`)
		ORDER BY e.at DESC, e.id DESC LIMIT `+fmt.Sprint(MaxEvents), args...)
	if err != nil {
		return nil, fmt.Errorf("containers: events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		var detail string
		if err := rows.Scan(&e.Host, (*timeText)(&e.At), &e.Kind, &detail); err != nil {
			return nil, fmt.Errorf("containers: events: %w", err)
		}
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		e.Container = e.Detail["container"]
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	titles, err := s.Titles(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Title = titles[out[i].Host+"/"+out[i].Container]
	}
	return out, nil
}
