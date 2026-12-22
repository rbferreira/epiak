// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// One object from several sources (spec 069, ADR-0017, issue #115). A plugin makes a host for each
// object it finds; an agent runs on a host somebody added; the same machine can be both. This file
// compares what each source says a host is, links hosts by itself when name and address agree, and
// otherwise only suggests.

// Sources of identifiers.
const (
	IdentAgent  = "agent"
	IdentPlugin = "plugin"
)

// Identifier kinds the matching treats on its own; any other kind with a dot (proxmox.vmid) is a
// plugin's, and strong inside its scope.
const (
	KindName      = "name"
	KindAddress   = "address"
	KindHostname  = "hostname"
	KindMAC       = "mac"
	KindMachineID = "machine-id"
)

// Limits on what a source may send.
const (
	maxIdentRows  = 64
	maxIdentValue = 253
)

// Ident is one thing a source says about a host.
type Ident struct {
	Kind  string
	Value string
	Scope string // a namespaced kind's cluster; "" otherwise
}

// AgentIdentity is what an agent reports about its machine (spec 069).
type AgentIdentity struct {
	MachineID string
	Hostname  string
	MACs      []string
}

// MatchReason is why two hosts are suggested for one another.
type MatchReason struct {
	Kind  string `json:"kind"` // machine-id, mac, name, address, or a namespaced kind
	Value string `json:"value"`
}

// Suggestion says a plugin object's host (With) may be the same thing as Host. Nothing is linked
// until an administrator confirms.
type Suggestion struct {
	Host    string        `json:"host"` // the host that would keep going
	With    string        `json:"with"` // the host made for the plugin's object, which would join it
	Plugin  string        `json:"plugin"`
	Object  string        `json:"object"`
	Reasons []MatchReason `json:"reasons"`
}

// MatchLink is a plugin object read by a host that has its own sources too, which an undo splits.
type MatchLink struct {
	ID       int64         `json:"id"`
	Host     string        `json:"host"`
	Plugin   string        `json:"plugin"`
	Object   string        `json:"object"`
	Absorbed string        `json:"absorbed"` // the name the object's host had before it joined
	Auto     bool          `json:"auto"`     // linked by itself, on equal name and address
	Reasons  []MatchReason `json:"reasons"`
	At       time.Time     `json:"at"`
}

// MatchList is what the API shows.
type MatchList struct {
	Suggestions []Suggestion `json:"suggestions"`
	Links       []MatchLink  `json:"links"`
}

// Joined is one link the matching made or undid, for the audit log.
type Joined struct {
	Host    string // the host that kept going
	With    string // the host that joined it (or, for an undo, got its own back)
	Plugin  string
	Object  string
	Auto    bool
	Reasons []MatchReason
	// HasCheck says the kept host has a host check, so the sync no longer reports the object's state.
	HasCheck bool
}

type mHost struct {
	id        int64
	name      string
	address   string
	pluginID  sql.NullInt64
	plugin    string
	object    sql.NullString
	created   bool
	hasAgent  bool
	otherLink bool
	hostCheck bool
	idents    []identRow
}

type identRow struct {
	source string
	Ident
}

// absorbable: a host the plugin made for an object, that nothing else reads, may join another host.
func (h *mHost) absorbable() bool {
	return h.pluginID.Valid && h.object.Valid && h.created && !h.hasAgent && !h.otherLink
}

// keeps: a host no plugin reads yet may take a plugin's object.
func (h *mHost) keeps() bool { return !h.pluginID.Valid }

func norm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// normMAC gives a MAC address in lower case with colons; anything that is not one comes back
// trimmed and lower case, and the all-zero and broadcast addresses come back empty.
func normMAC(s string) string {
	s = norm(s)
	if hw, err := net.ParseMAC(s); err == nil {
		s = hw.String()
	}
	if s == "00:00:00:00:00:00" || s == "ff:ff:ff:ff:ff:ff" {
		return ""
	}
	return s
}

func isStrong(kind string) bool {
	return kind == KindMAC || kind == KindMachineID || (strings.Contains(kind, ".") && !strings.HasSuffix(kind, ".cluster"))
}

func strongKey(i Ident) string { return i.Kind + "\x00" + i.Value + "\x00" + i.Scope }

// PluginIdents turns a plugin object's name, addresses and identifiers into what is stored. A
// namespaced identifier is scoped by the same namespace's "cluster" identifier, when it sends one
// (proxmox.vmid inside proxmox.cluster); that one is only a scope, never a match of its own.
func PluginIdents(name string, addresses []string, ids map[string]string) []Ident {
	var out []Ident
	add := func(i Ident) {
		if i.Value == "" || len(i.Value) > maxIdentValue || len(out) >= maxIdentRows {
			return
		}
		out = append(out, i)
	}
	add(Ident{Kind: KindName, Value: norm(name)})
	for _, a := range addresses {
		add(Ident{Kind: KindAddress, Value: norm(a)})
	}
	for k, v := range ids {
		k = norm(k)
		switch {
		case k == KindMAC:
			for _, m := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
				add(Ident{Kind: KindMAC, Value: normMAC(m)})
			}
		case k == KindHostname || k == KindMachineID:
			add(Ident{Kind: k, Value: norm(v)})
		case strings.Contains(k, ".") && !strings.HasSuffix(k, ".cluster"):
			ns, _, _ := strings.Cut(k, ".")
			add(Ident{Kind: k, Value: norm(v), Scope: norm(ids[ns+".cluster"])})
		}
	}
	return out
}

// AgentIdents turns an agent's identity into what is stored.
func AgentIdents(id AgentIdentity) []Ident {
	var out []Ident
	if v := norm(id.MachineID); v != "" && len(v) <= 64 {
		out = append(out, Ident{Kind: KindMachineID, Value: v})
	}
	if v := norm(id.Hostname); v != "" && len(v) <= maxIdentValue {
		out = append(out, Ident{Kind: KindHostname, Value: v})
	}
	for _, m := range id.MACs {
		if m = normMAC(m); m != "" && len(out) < 34 {
			out = append(out, Ident{Kind: KindMAC, Value: m})
		}
	}
	return out
}

// OwnHost is Epiak's own host (spec 111): the host whose agent reports the machine-id of the
// machine Epiak runs on. It is "" when no host's agent reports it, or when more than one does (a
// cloned machine): nothing is guessed. One read.
func (s *Store) OwnHost(ctx context.Context, machineID string) (string, error) {
	v := norm(machineID)
	if v == "" {
		return "", nil
	}
	rows, err := s.db.Read().QueryContext(ctx, `SELECT DISTINCT h.name FROM host_identifiers i JOIN hosts h ON h.id = i.host_id
		WHERE i.source = ? AND i.kind = ? AND i.value = ? LIMIT 2`, IdentAgent, KindMachineID, v)
	if err != nil {
		return "", fmt.Errorf("inventory: own host: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return "", fmt.Errorf("inventory: own host: %w", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil || len(names) != 1 {
		return "", err
	}
	return names[0], nil
}

// SetAgentIdentity stores what a host's agent reports and then looks for hosts that are the same
// machine. It reports what it linked by itself.
func (s *Store) SetAgentIdentity(ctx context.Context, host string, id AgentIdentity) ([]Joined, error) {
	var out []Joined
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var hostID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, host).Scan(&hostID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("inventory: host %s: %w", host, err)
		}
		changed, err := setIdentsTx(ctx, tx, hostID, IdentAgent, AgentIdents(id))
		if err != nil || !changed {
			return err
		}
		out, err = s.reconcileTx(ctx, tx)
		return err
	})
	return out, err
}

// setIdentsTx replaces a host's identifiers of one source, writing only when they differ.
func setIdentsTx(ctx context.Context, tx *sql.Tx, hostID int64, source string, want []Ident) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT kind, value, scope FROM host_identifiers WHERE host_id = ? AND source = ?`, hostID, source)
	if err != nil {
		return false, fmt.Errorf("inventory: identifiers: %w", err)
	}
	have := map[Ident]bool{}
	for rows.Next() {
		var i Ident
		if err := rows.Scan(&i.Kind, &i.Value, &i.Scope); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("inventory: identifiers: %w", err)
		}
		have[i] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, err
	}
	_ = rows.Close()
	set := map[Ident]bool{}
	for _, i := range want {
		set[i] = true
	}
	same := len(set) == len(have)
	for i := range set {
		same = same && have[i]
	}
	if same {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_identifiers WHERE host_id = ? AND source = ?`, hostID, source); err != nil {
		return false, fmt.Errorf("inventory: identifiers: %w", err)
	}
	for i := range set {
		if _, err := tx.ExecContext(ctx, `INSERT INTO host_identifiers (host_id, source, kind, value, scope) VALUES (?, ?, ?, ?, ?)`,
			hostID, source, i.Kind, i.Value, i.Scope); err != nil {
			return false, fmt.Errorf("inventory: identifiers: %w", err)
		}
	}
	return true, nil
}

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadMatchHosts(ctx context.Context, q rowQuerier) ([]*mHost, error) {
	rows, err := q.QueryContext(ctx, `SELECT h.id, h.name, h.address, h.plugin_id, COALESCE(p.name, ''), h.plugin_object, h.plugin_created,
		EXISTS (SELECT 1 FROM agents a WHERE a.host_id = h.id),
		h.proxmox_cluster_id IS NOT NULL OR h.coolify_instance_id IS NOT NULL, h.host_check_id IS NOT NULL
		FROM hosts h LEFT JOIN plugins p ON p.id = h.plugin_id ORDER BY h.name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosts: %w", err)
	}
	byID := map[int64]*mHost{}
	var out []*mHost
	for rows.Next() {
		h := &mHost{}
		if err := rows.Scan(&h.id, &h.name, &h.address, &h.pluginID, &h.plugin, &h.object, &h.created, &h.hasAgent, &h.otherLink, &h.hostCheck); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("inventory: hosts: %w", err)
		}
		byID[h.id] = h
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	ir, err := q.QueryContext(ctx, `SELECT host_id, source, kind, value, scope FROM host_identifiers`)
	if err != nil {
		return nil, fmt.Errorf("inventory: identifiers: %w", err)
	}
	defer func() { _ = ir.Close() }()
	for ir.Next() {
		var id int64
		var r identRow
		if err := ir.Scan(&id, &r.source, &r.Kind, &r.Value, &r.Scope); err != nil {
			return nil, fmt.Errorf("inventory: identifiers: %w", err)
		}
		if h := byID[id]; h != nil {
			h.idents = append(h.idents, r)
		}
	}
	return out, ir.Err()
}

type dismissKey struct {
	host   int64
	plugin int64
	object string
}

func loadDismissed(ctx context.Context, tx rowQuerier) (map[dismissKey]bool, error) {
	return loadPairs(ctx, tx, `state = 'dismissed'`)
}

// loadHeldBack is what the matching does not join by itself: dismissed pairs, and links an
// administrator undid (#279), which are still suggested.
func loadHeldBack(ctx context.Context, tx rowQuerier) (map[dismissKey]bool, error) {
	return loadPairs(ctx, tx, `state IN ('dismissed', 'undone')`)
}

func loadPairs(ctx context.Context, tx rowQuerier, where string) (map[dismissKey]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT host_id, plugin_id, plugin_object FROM host_matches WHERE `+where)
	if err != nil {
		return nil, fmt.Errorf("inventory: dismissed matches: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[dismissKey]bool{}
	for rows.Next() {
		var k dismissKey
		if err := rows.Scan(&k.host, &k.plugin, &k.object); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// pair is a host to join and the host that would keep going, with how they match.
type pair struct {
	keep, join *mHost
	nameEq     bool
	addrEq     bool
	strong     []MatchReason
}

func (p pair) auto() bool { return p.nameEq && p.addrEq }

// matcher holds the comparison of every host with every plugin-made host.
type matcher struct {
	hosts     []*mHost
	ambiguous map[string]bool // strong keys that two objects of one source carry
}

func newMatcher(hosts []*mHost) *matcher {
	m := &matcher{hosts: hosts, ambiguous: map[string]bool{}}
	holders := map[string]map[string]map[int64]bool{} // key → source → hosts
	for _, h := range hosts {
		for _, r := range h.idents {
			if !isStrong(r.Kind) {
				continue
			}
			k := strongKey(r.Ident)
			if holders[k] == nil {
				holders[k] = map[string]map[int64]bool{}
			}
			if holders[k][r.source] == nil {
				holders[k][r.source] = map[int64]bool{}
			}
			holders[k][r.source][h.id] = true
		}
	}
	for k, bySource := range holders {
		for _, hs := range bySource {
			if len(hs) > 1 {
				m.ambiguous[k] = true
			}
		}
	}
	return m
}

// names and addresses a host answers to, compared without case. An address field that only holds
// the host's name (a host made without one) is not an address.
func (h *mHost) names() map[string]bool {
	out := map[string]bool{norm(h.name): true}
	for _, r := range h.idents {
		if r.Kind == KindName || r.Kind == KindHostname {
			out[r.Value] = true
		}
	}
	return out
}

func (h *mHost) addresses() map[string]bool {
	out := map[string]bool{}
	if a := norm(h.address); a != "" && (!h.pluginID.Valid || !h.created) {
		out[a] = true
	}
	for _, r := range h.idents {
		if r.Kind == KindAddress {
			out[r.Value] = true
		}
	}
	return out
}

func (m *matcher) strongOf(h *mHost) map[string]MatchReason {
	out := map[string]MatchReason{}
	for _, r := range h.idents {
		if !isStrong(r.Kind) {
			continue
		}
		if k := strongKey(r.Ident); !m.ambiguous[k] {
			out[k] = MatchReason{Kind: r.Kind, Value: r.Value}
		}
	}
	return out
}

func intersects(a, b map[string]bool) (string, bool) {
	best, ok := "", false
	for k := range a {
		if b[k] && (!ok || k < best) {
			best, ok = k, true
		}
	}
	return best, ok
}

// pairs lists every host that could join another, with every host it could join, minus what an
// administrator dismissed.
func (m *matcher) pairs(dismissed map[dismissKey]bool) []pair {
	var out []pair
	// What a host answers to is worked out once, not once per pair.
	type facts struct {
		names, addrs map[string]bool
		strong       map[string]MatchReason
	}
	known := make(map[int64]facts, len(m.hosts))
	factsOf := func(h *mHost) facts {
		f, ok := known[h.id]
		if !ok {
			f = facts{h.names(), h.addresses(), m.strongOf(h)}
			known[h.id] = f
		}
		return f
	}
	for _, j := range m.hosts {
		if !j.absorbable() {
			continue
		}
		jf := factsOf(j)
		jn, ja, js := jf.names, jf.addrs, jf.strong
		for _, k := range m.hosts {
			if k.id == j.id || !k.keeps() || dismissed[dismissKey{k.id, j.pluginID.Int64, j.object.String}] {
				continue
			}
			p := pair{keep: k, join: j}
			kf := factsOf(k)
			_, p.nameEq = intersects(jn, kf.names)
			_, p.addrEq = intersects(ja, kf.addrs)
			ks := kf.strong
			keys := make([]string, 0, len(js))
			for key := range js {
				if _, in := ks[key]; in {
					keys = append(keys, key)
				}
			}
			slices.Sort(keys)
			for _, key := range keys {
				p.strong = append(p.strong, js[key])
			}
			if !p.nameEq && !p.addrEq && len(p.strong) == 0 {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

// Matches lists the suggestions and the links that can be undone.
func (s *Store) Matches(ctx context.Context) (MatchList, error) {
	out := MatchList{Suggestions: []Suggestion{}, Links: []MatchLink{}}
	err := func() error {
		tx := s.db.Read()
		hosts, err := loadMatchHosts(ctx, tx)
		if err != nil {
			return err
		}
		dismissed, err := loadDismissed(ctx, tx)
		if err != nil {
			return err
		}
		for _, p := range newMatcher(hosts).pairs(dismissed) {
			out.Suggestions = append(out.Suggestions, p.suggestion())
		}
		rows, err := tx.QueryContext(ctx, `SELECT m.id, h.name, p.name, m.plugin_object, m.snapshot, m.auto, m.reasons, m.updated_at
			FROM host_matches m JOIN hosts h ON h.id = m.host_id JOIN plugins p ON p.id = m.plugin_id
			WHERE m.state = 'linked' AND h.plugin_id = m.plugin_id AND h.plugin_object = m.plugin_object
			ORDER BY m.updated_at DESC, m.id DESC`)
		if err != nil {
			return fmt.Errorf("inventory: links: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var l MatchLink
			var snap, reasons, at string
			if err := rows.Scan(&l.ID, &l.Host, &l.Plugin, &l.Object, &snap, &l.Auto, &reasons, &at); err != nil {
				return fmt.Errorf("inventory: links: %w", err)
			}
			var sn matchSnapshot
			_ = json.Unmarshal([]byte(snap), &sn)
			l.Absorbed = sn.Name
			_ = json.Unmarshal([]byte(reasons), &l.Reasons)
			if l.Reasons == nil {
				l.Reasons = []MatchReason{}
			}
			l.At, _ = db.ParseTime(at)
			out.Links = append(out.Links, l)
		}
		return rows.Err()
	}()
	if err != nil {
		return out, err
	}
	slices.SortFunc(out.Suggestions, func(a, b Suggestion) int {
		return strings.Compare(a.Host+"\x00"+a.With, b.Host+"\x00"+b.With)
	})
	return out, nil
}

func (p pair) suggestion() Suggestion {
	s := Suggestion{Host: p.keep.name, With: p.join.name, Plugin: p.join.plugin, Object: p.join.object.String, Reasons: slices.Clone(p.strong)}
	if v, ok := intersects(p.join.names(), p.keep.names()); ok && p.nameEq {
		s.Reasons = append(s.Reasons, MatchReason{Kind: KindName, Value: v})
	}
	if v, ok := intersects(p.join.addresses(), p.keep.addresses()); ok && p.addrEq {
		s.Reasons = append(s.Reasons, MatchReason{Kind: KindAddress, Value: v})
	}
	return s
}

type matchSnapshot struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Ping    bool   `json:"ping"`
}

// Reconcile links, by itself, hosts that agree on name and address. Call it after something that
// reports identifiers; it reports what it linked.
func (s *Store) Reconcile(ctx context.Context) ([]Joined, error) {
	var out []Joined
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.reconcileTx(ctx, tx)
		return err
	})
	return out, err
}

func (s *Store) reconcileTx(ctx context.Context, tx *sql.Tx) ([]Joined, error) {
	var out []Joined
	for {
		hosts, err := loadMatchHosts(ctx, tx)
		if err != nil {
			return out, err
		}
		dismissed, err := loadHeldBack(ctx, tx)
		if err != nil {
			return out, err
		}
		// Per host to join: the hosts it agrees with on name and address. One is a link; several are
		// left as suggestions, since it is not clear which is meant.
		byJoin := map[int64][]pair{}
		for _, p := range newMatcher(hosts).pairs(dismissed) {
			if p.auto() {
				byJoin[p.join.id] = append(byJoin[p.join.id], p)
			}
		}
		var next *pair
		for _, h := range hosts {
			if ps := byJoin[h.id]; len(ps) == 1 {
				next = &ps[0]
				break
			}
		}
		if next == nil {
			return out, nil
		}
		j, err := s.joinTx(ctx, tx, *next, true)
		if err != nil {
			return out, err
		}
		out = append(out, j)
	}
}

// joinTx makes the plugin's object a part of the kept host and drops the host the plugin made for
// it. The kept host keeps its name, address, checks, agent and history.
func (s *Store) joinTx(ctx context.Context, tx *sql.Tx, p pair, auto bool) (Joined, error) {
	j := Joined{Host: p.keep.name, With: p.join.name, Plugin: p.join.plugin, Object: p.join.object.String, Auto: auto,
		Reasons: p.suggestion().Reasons, HasCheck: p.keep.hostCheck}
	snap := matchSnapshot{Name: p.join.name, Address: p.join.address, Ping: p.join.hostCheck}
	rawSnap, _ := json.Marshal(snap)
	rawReasons, _ := json.Marshal(j.Reasons)
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM hosts WHERE id = ?`, p.join.id).Scan(&version); err != nil {
		return j, fmt.Errorf("inventory: %s: %w", p.join.name, err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_identifiers WHERE host_id = ? AND source = ?`, p.keep.id, IdentPlugin); err != nil {
		return j, fmt.Errorf("inventory: identifiers: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE host_identifiers SET host_id = ? WHERE host_id = ? AND source = ?`,
		p.keep.id, p.join.id, IdentPlugin); err != nil {
		return j, fmt.Errorf("inventory: move identifiers: %w", err)
	}
	if err := s.moveDependents(ctx, tx, p.join.name, p.keep.name); err != nil {
		return j, err
	}
	if _, err := s.DeleteHostTx(ctx, tx, p.join.name, version); err != nil {
		return j, fmt.Errorf("inventory: join %s: %w", p.join.name, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_id = ?, plugin_object = ?, plugin_created = 0, plugin_parent = NULL WHERE id = ?`,
		p.join.pluginID.Int64, p.join.object.String, p.keep.id); err != nil {
		return j, fmt.Errorf("inventory: link %s: %w", p.keep.name, err)
	}
	now := db.FormatTime(s.clock.Now())
	if _, err := tx.ExecContext(ctx, `INSERT INTO host_matches (host_id, plugin_id, plugin_object, state, auto, reasons, snapshot, created_at, updated_at)
		VALUES (?, ?, ?, 'linked', ?, ?, ?, ?, ?)
		ON CONFLICT (host_id, plugin_id, plugin_object) DO UPDATE SET state = 'linked', auto = excluded.auto,
			reasons = excluded.reasons, snapshot = excluded.snapshot, updated_at = excluded.updated_at`,
		p.keep.id, p.join.pluginID.Int64, p.join.object.String, auto, string(rawReasons), string(rawSnap), now, now); err != nil {
		return j, fmt.Errorf("inventory: record link: %w", err)
	}
	return j, nil
}

// moveDependents points what depended on the host called from at the host called to, which takes its
// place: the plugin's objects under a joined object keep their dependency instead of losing it until
// the next discovery. A host dependency that would make a loop, or that to already has, is left to
// the removal of from, which drops it. shortcut: a check's dependency is not tested for a loop, only
// a host's; it would take a host that depends on that very check.
func (s *Store) moveDependents(ctx context.Context, tx *sql.Tx, from, to string) error {
	graph, err := hostDeps(ctx, tx)
	if err != nil {
		return err
	}
	now := db.FormatTime(s.clock.Now())
	for _, table := range []string{"hosts", "checks"} {
		found, err := dependentsIn(ctx, tx, table, from)
		if err != nil {
			return err
		}
		for _, d := range found {
			if table == "hosts" && d.name == to {
				continue
			}
			next := slices.DeleteFunc(slices.Clone(d.deps), func(x string) bool { return x == from })
			if !slices.Contains(next, to) {
				next = append(next, to)
			}
			slices.Sort(next)
			if table == "hosts" && checkGraph(graph, d.name, next) != nil {
				graph[d.name] = d.deps
				continue
			}
			raw, _ := json.Marshal(next)
			if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET depends_on = ?, version = version + 1, updated_at = ? WHERE id = ?`,
				string(raw), now, d.id); err != nil {
				return fmt.Errorf("inventory: join dependents: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_parent = ? WHERE plugin_parent = ?`, to, from); err != nil {
		return fmt.Errorf("inventory: join dependents: %w", err)
	}
	return nil
}

func (s *Store) findPair(ctx context.Context, tx *sql.Tx, keep, join string) (pair, error) {
	hosts, err := loadMatchHosts(ctx, tx)
	if err != nil {
		return pair{}, err
	}
	dismissed, err := loadDismissed(ctx, tx)
	if err != nil {
		return pair{}, err
	}
	for _, p := range newMatcher(hosts).pairs(dismissed) {
		if p.keep.name == keep && p.join.name == join {
			return p, nil
		}
	}
	return pair{}, ErrNotFound
}

// ConfirmMatch joins the host made for a plugin's object (with) into host, which an administrator
// has been shown as a suggestion. ErrNotFound when it is not (or no longer) one.
func (s *Store) ConfirmMatch(ctx context.Context, host, with string) (Joined, error) {
	var out Joined
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		p, err := s.findPair(ctx, tx, host, with)
		if err != nil {
			return err
		}
		out, err = s.joinTx(ctx, tx, p, false)
		return err
	})
	return out, err
}

// DismissMatch says the object of with is not host; it is not suggested again.
func (s *Store) DismissMatch(ctx context.Context, host, with string) (Suggestion, error) {
	var out Suggestion
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		p, err := s.findPair(ctx, tx, host, with)
		if err != nil {
			return err
		}
		out = p.suggestion()
		now := db.FormatTime(s.clock.Now())
		raw, _ := json.Marshal(out.Reasons)
		_, err = tx.ExecContext(ctx, `INSERT INTO host_matches (host_id, plugin_id, plugin_object, state, reasons, created_at, updated_at)
			VALUES (?, ?, ?, 'dismissed', ?, ?, ?)
			ON CONFLICT (host_id, plugin_id, plugin_object) DO UPDATE SET state = 'dismissed', updated_at = excluded.updated_at`,
			p.keep.id, p.join.pluginID.Int64, p.join.object.String, string(raw), now, now)
		if err != nil {
			return fmt.Errorf("inventory: dismiss: %w", err)
		}
		return nil
	})
	return out, err
}

// UndoMatch splits a link: the host stops reading the plugin's object, which gets a host of its own
// again, as the plugin makes one. A link Epiak made by itself is dismissed: it would come straight
// back. A link an administrator confirmed is left 'undone': suggested again, so it can be joined
// once more (keeping the other name, #279), but never joined by the matching on its own.
func (s *Store) UndoMatch(ctx context.Context, id int64) (Joined, error) {
	var out Joined
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var hostID, pluginID int64
		var object, snapRaw string
		var auto bool
		err := tx.QueryRowContext(ctx, `SELECT host_id, plugin_id, plugin_object, snapshot, auto FROM host_matches
			WHERE id = ? AND state = 'linked'`, id).Scan(&hostID, &pluginID, &object, &snapRaw, &auto)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("inventory: link %d: %w", id, err)
		}
		var cur *mHost
		hosts, err := loadMatchHosts(ctx, tx)
		if err != nil {
			return err
		}
		for _, h := range hosts {
			if h.id == hostID {
				cur = h
			}
		}
		now := db.FormatTime(s.clock.Now())
		if cur == nil || !cur.pluginID.Valid || cur.pluginID.Int64 != pluginID || cur.object.String != object {
			// The host no longer reads the object (it left the plugin): nothing to split.
			_, _ = tx.ExecContext(ctx, `UPDATE host_matches SET state = 'dismissed', updated_at = ? WHERE id = ?`, now, id)
			return ErrNotFound
		}
		var sn matchSnapshot
		_ = json.Unmarshal([]byte(snapRaw), &sn)
		name := sn.Name
		taken := map[string]bool{}
		for _, h := range hosts {
			taken[h.name] = true
		}
		for n := 2; taken[name] || name == ""; n++ {
			name = fmt.Sprintf("%s-%d", sn.Name, n)
		}
		addr := sn.Address
		if addr == "" {
			addr = name
		}
		h := Host{Name: name, Address: addr, Labels: map[string]string{}, DependsOn: []string{}}
		if err := s.createSourceHostTx(ctx, tx, h, sn.Ping); err != nil {
			return fmt.Errorf("inventory: split %s: %w", name, err)
		}
		var newID int64
		if err := tx.QueryRowContext(ctx, `UPDATE hosts SET plugin_id = ?, plugin_object = NULL, plugin_created = 1 WHERE name = ? RETURNING id`,
			pluginID, name).Scan(&newID); err != nil {
			return fmt.Errorf("inventory: split %s: %w", name, err)
		}
		// The unique index (plugin, object) holds the object on the kept host until it lets go.
		if err := s.releasePlugin(ctx, tx, cur, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_object = ? WHERE id = ?`, object, newID); err != nil {
			return fmt.Errorf("inventory: split %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_identifiers SET host_id = ? WHERE host_id = ? AND source = ?`,
			newID, hostID, IdentPlugin); err != nil {
			return fmt.Errorf("inventory: move identifiers: %w", err)
		}
		state := "undone" // suggested again, never joined by itself (#279)
		if auto {
			state = "dismissed"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_matches SET state = ?, updated_at = ? WHERE id = ?`, state, now, id); err != nil {
			return fmt.Errorf("inventory: undo: %w", err)
		}
		out = Joined{Host: cur.name, With: name, Plugin: cur.plugin, Object: object, Auto: auto}
		return nil
	})
	return out, err
}

// releasePlugin makes a host stop reading its plugin's object, and drops the dependency the plugin
// put on it.
func (s *Store) releasePlugin(ctx context.Context, tx *sql.Tx, h *mHost, now string) error {
	var deps string
	var parent sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT depends_on, plugin_parent FROM hosts WHERE id = ?`, h.id).Scan(&deps, &parent); err != nil {
		return fmt.Errorf("inventory: %s: %w", h.name, err)
	}
	var list []string
	_ = json.Unmarshal([]byte(deps), &list)
	bump := 0
	if parent.Valid && slices.Contains(list, parent.String) {
		list = slices.DeleteFunc(list, func(d string) bool { return d == parent.String })
		bump = 1
	}
	raw, _ := json.Marshal(list)
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_id = NULL, plugin_object = NULL, plugin_created = 0, plugin_parent = NULL,
		depends_on = ?, version = version + ?, updated_at = CASE WHEN ? = 1 THEN ? ELSE updated_at END WHERE id = ?`,
		string(raw), bump, bump, now, h.id); err != nil {
		return fmt.Errorf("inventory: release %s: %w", h.name, err)
	}
	return nil
}
