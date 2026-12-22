// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package portwatch keeps what a host's agent says it listens on and what its firewall is, and what
// the server observes about those ports (spec 087, part 2): which ones another machine can connect
// to, and which an administrator accepted. It turns that into host events, and into the series the
// rules "new port reachable" and "firewall protection reduced" read.
//
// Reachability is observed, never inferred: one TCP connect from the server to the host's own
// address, only for hosts Epiak already monitors, bounded and rare (see Watcher).
package portwatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

// Windows of the rules. A listener is "new" for NewFor after it first appeared; a firewall that
// lost rules, or a file, counts as reduced for ReducedFor; one that changed otherwise is
// information for ChangedFor.
const (
	NewFor     = 7 * 24 * time.Hour
	ReducedFor = 24 * time.Hour
	ChangedFor = time.Hour
	// GoneFor is how long a listener missing from its host's reports is kept. One that comes back
	// within it is the same listener: its first sighting, baseline and acceptance stay, and nothing
	// is said, so a service that rebinds its port is not a new port each time.
	GoneFor = 24 * time.Hour
	// GoneQuiet is how long a missing listener still alerts: a rebind within it changes nothing
	// (no recovery and reopening), and a port really closed recovers once it has passed. One that
	// comes back later is connected to again before it can alert again.
	GoneQuiet = 15 * time.Minute
)

// Errors for the API layer.
var (
	ErrNoHost = errors.New("portwatch: no such host")
	ErrNoPort = errors.New("portwatch: the host does not listen on that port")
)

// Reachability values of a listener.
const (
	Untested = "untested"
	Yes      = "yes"
	No       = "no"
	Unknown  = "unknown"
)

// Scopes of a listener: where it accepts connections from.
const (
	ScopeLoopback = "loopback"
	ScopeAny      = "any"
	ScopeSpecific = "specific"
)

// Reasons a firewall is reduced.
const (
	ReasonServiceStopped = "service_stopped"
	ReasonRulesRemoved   = "rules_removed"
	ReasonFileGone       = "file_gone"
)

// EventSink stores the host events the server raises, in the transaction that changed the tables
// they tell about: an event raised once, when a row is inserted, must not be lost when the
// transaction has committed and the event has not.
type EventSink interface {
	RecordEventsTx(ctx context.Context, tx *sql.Tx, host string, evs []agentproto.HostEvent) error
}

// Store keeps the tables of spec 087, part 2.
type Store struct {
	DB     *db.DB
	Clock  clock.Clock
	Events EventSink
	Log    *slog.Logger
	// Wake is told, without waiting, that something the Watcher acts on changed: a new listener to
	// connect to, an accepted port. Nil: nobody listens.
	Wake func()
}

func (s *Store) wake() {
	if s.Wake != nil {
		s.Wake()
	}
}

// Listener is one row of a host's listening sockets, with what the server knows of it.
type Listener struct {
	Proto       string     `json:"proto"`
	Addr        string     `json:"addr"`
	Port        int        `json:"port"`
	Scope       string     `json:"scope"`
	Process     string     `json:"process,omitempty"`
	Ephemeral   bool       `json:"ephemeral,omitempty"`
	FirstSeen   time.Time  `json:"first_seen"`
	LastSeen    time.Time  `json:"last_seen"`
	Reachable   string     `json:"reachable"`
	ReachableAt *time.Time `json:"reachable_at,omitempty"`
	Accepted    bool       `json:"accepted"`
	// New: it appeared after the host's baseline, within NewFor, and nobody accepted it.
	New bool `json:"new"`
	// Exposed: new, TCP and reachable from the server: what the rule alerts on.
	Exposed bool `json:"exposed"`
	// Baseline is part of the host's first report.
	Baseline bool `json:"baseline,omitempty"`
	// GoneAt: the host's reports have not had it since then. It is kept for GoneFor, so a service
	// that rebinds its port is not a new port each time it comes back, and alerts for GoneQuiet.
	GoneAt *time.Time `json:"gone_at,omitempty"`
}

// View is a host's listeners.
type View struct {
	// HasReport is false until the agent has sent a list.
	HasReport  bool       `json:"has_report"`
	ReceivedAt *time.Time `json:"received_at,omitempty"`
	Listeners  []Listener `json:"listeners"`
}

// scope classifies a bound address.
func scope(a netip.Addr) string {
	switch {
	case a.IsLoopback():
		return ScopeLoopback
	case a.IsUnspecified():
		return ScopeAny
	}
	return ScopeSpecific
}

// cleanProcess reduces an owner's command name, which any process chooses, to what is safe to
// store and show, at most 32 bytes.
func cleanProcess(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 32 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("._:+@/-", r):
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

type key struct {
	proto, addr string
	port        int
}

func hostID(ctx context.Context, tx *sql.Tx, host string) (int64, error) {
	id, _, err := hostRow(ctx, tx, host)
	return id, err
}

// hostRow is a host's id and the address Epiak has for it.
func hostRow(ctx context.Context, tx *sql.Tx, host string) (int64, string, error) {
	var id int64
	var addr string
	err := tx.QueryRowContext(ctx, `SELECT id, address FROM hosts WHERE name = ?`, host).Scan(&id, &addr)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNoHost
	}
	return id, addr, err
}

// SaveListeners takes a host's complete list. The first list of a host is a silent baseline: its
// listeners are never "new". Later, a listener that appears is recorded as a port_opened event,
// except loopback and ephemeral ones, which are recorded in the table and say nothing. One that is
// missing from a list is kept for GoneFor: back within it, it is the same listener and nothing is
// said; still missing at its end, it is deleted and recorded as port_closed (expireGone). A list of
// a version this server does not know is ignored.
func (s *Store) SaveListeners(ctx context.Context, host string, r *agentproto.ListenerReport) error {
	if r == nil || r.Version != agentproto.PortReportVersion {
		return nil
	}
	now := s.Clock.Now()
	nowS := db.FormatTime(now)
	reported := map[key]agentproto.Listener{}
	var order []key
	for _, l := range r.Listeners {
		a, err := netip.ParseAddr(l.Addr)
		if err != nil || l.Port < 1 || l.Port > 65535 || (l.Proto != agentproto.ProtoTCP && l.Proto != agentproto.ProtoUDP) {
			continue
		}
		if len(reported) == agentproto.MaxListeners {
			break
		}
		l.Addr, l.Process = a.Unmap().WithZone("").String(), cleanProcess(l.Process)
		k := key{l.Proto, l.Addr, l.Port}
		if _, dup := reported[k]; !dup {
			order = append(order, k)
		}
		reported[k] = l
	}
	var evs []agentproto.HostEvent
	var fresh bool
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		evs, fresh = nil, false // the closure runs once, but must not carry anything over if it ever ran again
		id, hostAddr, err := hostRow(ctx, tx, host)
		if err != nil {
			return err
		}
		var first bool
		var seen string
		switch err := tx.QueryRowContext(ctx, `SELECT first_report_at FROM host_ports_state WHERE host_id = ?`, id).Scan(&seen); {
		case errors.Is(err, sql.ErrNoRows):
			first = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_ports_state (host_id, first_report_at, received_at) VALUES (?, ?, ?)`, id, nowS, nowS); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE host_ports_state SET received_at = ? WHERE host_id = ?`, nowS, id); err != nil {
				return err
			}
		}
		if evs, err = expireGone(ctx, tx, id, now); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, proto, addr, port, scope, ephemeral, reachable, gone_at FROM host_listeners WHERE host_id = ?`, id)
		if err != nil {
			return err
		}
		type old struct {
			id    int64
			scope string
			eph   bool
			reach string
			gone  bool
			quiet bool // gone for GoneQuiet or more: its last answer is too old to alert on
		}
		existing := map[key]old{}
		for rows.Next() {
			var o old
			var k key
			var gone sql.NullString
			if err := rows.Scan(&o.id, &k.proto, &k.addr, &k.port, &o.scope, &o.eph, &o.reach, &gone); err != nil {
				_ = rows.Close()
				return err
			}
			if gone.Valid {
				t, err := db.ParseTime(gone.String)
				if err != nil {
					_ = rows.Close()
					return err
				}
				o.gone, o.quiet = true, now.Sub(t) >= GoneQuiet
			}
			existing[k] = o
		}
		if err := rows.Close(); err != nil {
			return err
		}
		// A port bound on several addresses (0.0.0.0 and ::) opens once. One missing for less than
		// GoneFor is still there for this.
		portsBefore := map[string]bool{}
		for k, o := range existing {
			if o.scope != ScopeLoopback {
				portsBefore[k.proto+fmt.Sprint(k.port)] = true
			}
		}
		announced := map[string]bool{}
		for _, k := range order {
			l := reported[k]
			sc := scope(netip.MustParseAddr(k.addr))
			want := reachClass(k.proto, sc, k.addr, l.Ephemeral, hostAddr)
			if o, ok := existing[k]; ok {
				// Back, or still there: the same listener. What a connect can say of it may have
				// changed (an ephemeral port that is not any more, the host's address).
				reach, forget := o.reach, false
				switch {
				case want == Unknown && reach != Unknown:
					reach, forget = Unknown, true
				case want == Untested && (reach == Unknown || o.quiet && reach != Untested):
					// Or back after it stopped alerting: connect again before it can alert again.
					reach, forget = Untested, true
					fresh = true
				}
				if _, err := tx.ExecContext(ctx, `UPDATE host_listeners SET last_seen = ?, process = CASE WHEN ? = '' THEN process ELSE ? END,
					ephemeral = ?, scope = ?, gone_at = NULL, reachable = ?, reachable_at = CASE WHEN ? THEN NULL ELSE reachable_at END,
					recheck = CASE WHEN ? THEN 0 ELSE recheck END WHERE id = ?`,
					nowS, l.Process, l.Process, l.Ephemeral, sc, reach, forget, forget, o.id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_listeners (host_id, proto, addr, port, scope, process, ephemeral, baseline,
				first_seen, last_seen, reachable) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, k.proto, k.addr, k.port, sc, l.Process, l.Ephemeral, first, nowS, nowS, want); err != nil {
				return err
			}
			if want == Untested {
				fresh = true
			}
			if pk := k.proto + fmt.Sprint(k.port); !first && sc != ScopeLoopback && !l.Ephemeral && !portsBefore[pk] && !announced[pk] {
				announced[pk] = true
				evs = append(evs, portEvent(agentproto.EventPortOpened, now, k, sc, l.Process))
			}
		}
		for k, o := range existing {
			if _, still := reported[k]; still || o.gone {
				continue
			}
			// Loopback and ephemeral listeners never say anything: nothing to wait for.
			q, args := `UPDATE host_listeners SET gone_at = ? WHERE id = ?`, []any{nowS, o.id}
			if o.scope == ScopeLoopback || o.eph {
				q, args = `DELETE FROM host_listeners WHERE id = ?`, []any{o.id}
			}
			if _, err := tx.ExecContext(ctx, q, args...); err != nil {
				return err
			}
		}
		// A host whose listeners keep changing does not grow the table without end: past
		// MaxListeners missing ones, the oldest go at once.
		if _, err = tx.ExecContext(ctx, `DELETE FROM host_listeners WHERE id IN (SELECT id FROM host_listeners
			WHERE host_id = ? AND gone_at IS NOT NULL ORDER BY gone_at DESC, id DESC LIMIT -1 OFFSET ?)`, id, agentproto.MaxListeners); err != nil {
			return err
		}
		return s.record(ctx, tx, host, evs)
	})
	if err != nil {
		return err
	}
	if fresh {
		s.wake()
	}
	return nil
}

func (s *Store) record(ctx context.Context, tx *sql.Tx, host string, evs []agentproto.HostEvent) error {
	if len(evs) == 0 || s.Events == nil {
		return nil
	}
	slices.SortFunc(evs, func(a, b agentproto.HostEvent) int { return strings.Compare(a.Key, b.Key) })
	return s.Events.RecordEventsTx(ctx, tx, host, evs)
}

// expireGone deletes a host's listeners missing for GoneFor or more, and returns a port_closed for
// each port (other than loopback) that has nothing left, dated when it went.
func expireGone(ctx context.Context, tx *sql.Tx, hostID int64, now time.Time) ([]agentproto.HostEvent, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, proto, addr, port, scope, gone_at FROM host_listeners
		WHERE host_id = ? AND gone_at IS NOT NULL AND gone_at <= ? ORDER BY gone_at, id`, hostID, db.FormatTime(now.Add(-GoneFor)))
	if err != nil {
		return nil, err
	}
	type gone struct {
		id    int64
		k     key
		scope string
		at    time.Time
	}
	var all []gone
	for rows.Next() {
		var g gone
		var at string
		if err := rows.Scan(&g.id, &g.k.proto, &g.k.addr, &g.k.port, &g.scope, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if g.at, err = db.ParseTime(at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		all = append(all, g)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, g := range all {
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_listeners WHERE id = ?`, g.id); err != nil {
			return nil, err
		}
	}
	var evs []agentproto.HostEvent
	said := map[string]bool{}
	for _, g := range all {
		pk := g.k.proto + fmt.Sprint(g.k.port)
		if g.scope == ScopeLoopback || said[pk] {
			continue
		}
		said[pk] = true
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_listeners WHERE host_id = ? AND proto = ? AND port = ? AND scope != 'loopback'`,
			hostID, g.k.proto, g.k.port).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			evs = append(evs, portEvent(agentproto.EventPortClosed, g.at, g.k, g.scope, ""))
		}
	}
	return evs, nil
}

// ExpireGone ends, on every host, the listeners missing for GoneFor: the Watcher calls it every
// minute, so a port closes a day after it went even when its host reports nothing more.
func (s *Store) ExpireGone(ctx context.Context) error {
	cut := db.FormatTime(s.Clock.Now().Add(-GoneFor))
	var n int
	err := s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM host_listeners WHERE gone_at IS NOT NULL AND gone_at <= ?`, cut).Scan(&n)
	if err != nil || n == 0 {
		return err
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT h.id, h.name FROM host_listeners l JOIN hosts h ON h.id = l.host_id
			WHERE l.gone_at IS NOT NULL AND l.gone_at <= ?`, cut)
		if err != nil {
			return err
		}
		type hr struct {
			id   int64
			name string
		}
		var hosts []hr
		for rows.Next() {
			var h hr
			if err := rows.Scan(&h.id, &h.name); err != nil {
				_ = rows.Close()
				return err
			}
			hosts = append(hosts, h)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, h := range hosts {
			evs, err := expireGone(ctx, tx, h.id, s.Clock.Now())
			if err != nil {
				return err
			}
			if err := s.record(ctx, tx, h.name, evs); err != nil {
				return err
			}
		}
		return nil
	})
}

// reachClass is what the server's connect can say of a listener: Untested when one connect to the
// host's address speaks for it, Unknown when it cannot (loopback, UDP, an ephemeral port, or a
// specific address other than the host's).
func reachClass(proto, sc, addr string, eph bool, hostAddr string) string {
	if sc == ScopeLoopback || proto != agentproto.ProtoTCP || eph || !speaksFor(hostAddr, sc, addr) {
		return Unknown
	}
	return Untested
}

// speaksFor says whether one connect to the host's address tells about a listener bound on addr
// with scope sc: a wildcard bind that takes the address's family (an IPv4 connect reaches a "::"
// bind too, Linux being dual-stack by default), or that very address. A host known by a DNS name
// speaks only for wildcard binds: which address the name gives is not known here.
func speaksFor(hostAddr, sc, addr string) bool {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	t, err := netip.ParseAddr(hostAddr)
	if err != nil {
		return sc == ScopeAny
	}
	t = t.Unmap().WithZone("")
	switch sc {
	case ScopeAny:
		return t.Is4() || a.Is6()
	case ScopeSpecific:
		return a.Unmap() == t
	}
	return false
}

func portEvent(kind string, at time.Time, k key, sc, process string) agentproto.HostEvent {
	d := map[string]string{"proto": k.proto, "port": fmt.Sprint(k.port), "addr": k.addr, "scope": sc}
	if process != "" {
		d["process"] = process
	}
	return agentproto.HostEvent{Key: fmt.Sprintf("%s:%s:%s:%d:%d", kind, k.proto, k.addr, k.port, at.Unix()), At: at, Kind: kind, Detail: d}
}

// Ports is a host's listeners with what the server knows of each. A host whose agent never
// reported a list has none, and HasReport says so.
func (s *Store) Ports(ctx context.Context, host string) (View, error) {
	v := View{Listeners: []Listener{}}
	var id int64
	var recv string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT h.id, COALESCE(p.received_at, '') FROM hosts h
		LEFT JOIN host_ports_state p ON p.host_id = h.id WHERE h.name = ?`, host).Scan(&id, &recv)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNoHost
	}
	if err != nil {
		return v, err
	}
	if recv != "" {
		t, err := db.ParseTime(recv)
		if err != nil {
			return v, err
		}
		v.HasReport, v.ReceivedAt = true, &t
	}
	now := s.Clock.Now()
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT l.proto, l.addr, l.port, l.scope, l.process, l.ephemeral, l.baseline, l.first_seen, l.last_seen,
		l.reachable, l.reachable_at, a.host_id IS NOT NULL, l.gone_at FROM host_listeners l
		LEFT JOIN host_accepted_ports a ON a.host_id = l.host_id AND a.proto = l.proto AND a.port = l.port
		WHERE l.host_id = ? ORDER BY l.proto, l.port, l.addr`, id)
	if err != nil {
		return v, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l Listener
		var first, last string
		var at, gone sql.NullString
		if err := rows.Scan(&l.Proto, &l.Addr, &l.Port, &l.Scope, &l.Process, &l.Ephemeral, &l.Baseline, &first, &last, &l.Reachable, &at, &l.Accepted, &gone); err != nil {
			return v, err
		}
		if gone.Valid {
			t, err := db.ParseTime(gone.String)
			if err != nil {
				return v, err
			}
			l.GoneAt = &t
		}
		if l.FirstSeen, err = db.ParseTime(first); err != nil {
			return v, err
		}
		if l.LastSeen, err = db.ParseTime(last); err != nil {
			return v, err
		}
		if at.Valid {
			t, err := db.ParseTime(at.String)
			if err != nil {
				return v, err
			}
			l.ReachableAt = &t
		}
		l.New = !l.Baseline && !l.Accepted && !l.Ephemeral && l.Scope != ScopeLoopback && now.Sub(l.FirstSeen) < NewFor
		l.Exposed = l.New && l.Proto == agentproto.ProtoTCP && l.Reachable == Yes && (l.GoneAt == nil || now.Sub(*l.GoneAt) < GoneQuiet)
		v.Listeners = append(v.Listeners, l)
	}
	return v, rows.Err()
}

// SetAccepted accepts a port of a host, or takes the acceptance back; the screen calls it disabling
// and enabling the port (#418). An accepted port stops alerting and is never connected to, and it
// stays so by protocol and port for good. Only a port the host listens on (or did, less than
// GoneFor ago) can be accepted, one only this machine reaches too: it stays quiet if it later opens
// to other machines. It returns whether anything changed.
func (s *Store) SetAccepted(ctx context.Context, host, proto string, port int, by string, accepted bool) (bool, error) {
	if proto != agentproto.ProtoTCP && proto != agentproto.ProtoUDP || port < 1 || port > 65535 {
		return false, ErrNoPort
	}
	var changed bool
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		if accepted {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_listeners WHERE host_id = ? AND proto = ? AND port = ?`,
				id, proto, port).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return ErrNoPort
			}
			res, err := tx.ExecContext(ctx, `INSERT INTO host_accepted_ports (host_id, proto, port, accepted_by, accepted_at) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (host_id, proto, port) DO NOTHING`, id, proto, port, by, db.FormatTime(s.Clock.Now()))
			if err != nil {
				return err
			}
			n64, _ := res.RowsAffected()
			changed = n64 > 0
			return nil
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM host_accepted_ports WHERE host_id = ? AND proto = ? AND port = ?`, id, proto, port)
		if err != nil {
			return err
		}
		n64, _ := res.RowsAffected()
		changed = n64 > 0
		return nil
	})
	if err == nil && changed {
		s.wake()
	}
	return changed, err
}

// FirewallView is what the server keeps of a host's firewall.
type FirewallView struct {
	Report     *agentproto.FirewallReport `json:"report"`
	ReceivedAt time.Time                  `json:"received_at"`
	// Active: a firewall service of the host is running (and ufw's own switch is on). Nil when the
	// report has no service to tell by.
	Active *bool `json:"active"`
	// ProtectedOnce: a firewall service of the host has been seen running.
	ProtectedOnce bool `json:"protected_once"`
	// ChangedAt is the last time any file or service changed.
	ChangedAt *time.Time `json:"changed_at,omitempty"`
	// PlainChangedAt is the last change that was only a change, with nothing to say beyond it: not
	// the firewall starting or stopping, not rules lost.
	PlainChangedAt *time.Time `json:"-"`
	// Reduced are the reasons the protection is reduced now.
	Reduced []string `json:"reduced"`
}

// Protecting says whether the firewall of a report is running, and whether the report can tell: a
// host with no firewall service (or none systemd could report) is not known to be unprotected.
func Protecting(r *agentproto.FirewallReport) (active, known bool) {
	if r == nil || len(r.Services) == 0 {
		return false, false
	}
	for _, s := range r.Services {
		if s.State == agentproto.ServiceActive && (s.Enabled == nil || *s.Enabled) {
			return true, true
		}
	}
	return false, true
}

// Firewall returns a host's firewall, nil when its agent never reported one.
func (s *Store) Firewall(ctx context.Context, host string) (*FirewallView, error) {
	var raw, recv string
	var changed, plain, weak sql.NullString
	var once bool
	var reason string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT f.report, f.received_at, f.changed_at, f.plain_changed_at, f.protected_once, f.weakened_at, f.weakened_reason
		FROM host_firewall f JOIN hosts h ON h.id = f.host_id WHERE h.name = ?`, host).Scan(&raw, &recv, &changed, &plain, &once, &weak, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &FirewallView{ProtectedOnce: once, Reduced: []string{}}
	var rep agentproto.FirewallReport
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		return nil, err
	}
	v.Report = &rep
	if v.ReceivedAt, err = db.ParseTime(recv); err != nil {
		return nil, err
	}
	if changed.Valid {
		t, err := db.ParseTime(changed.String)
		if err != nil {
			return nil, err
		}
		v.ChangedAt = &t
	}
	if plain.Valid {
		t, err := db.ParseTime(plain.String)
		if err != nil {
			return nil, err
		}
		v.PlainChangedAt = &t
	}
	active, known := Protecting(&rep)
	if known {
		v.Active = &active
		if once && !active {
			v.Reduced = append(v.Reduced, ReasonServiceStopped)
		}
	}
	if weak.Valid && reason != "" {
		t, err := db.ParseTime(weak.String)
		if err != nil {
			return nil, err
		}
		if s.Clock.Now().Sub(t) < ReducedFor {
			v.Reduced = append(v.Reduced, reason)
		}
	}
	return v, nil
}
