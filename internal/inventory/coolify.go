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

	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/db"
)

// CoolifyLink is a host's link to the Coolify instance that reads it (spec 012).
type CoolifyLink struct {
	Instance string `json:"instance"`
	ID       string `json:"id"`      // server/<uuid>, application/<uuid>, service/<uuid>, database/<uuid>
	Created  bool   `json:"created"` // true: the reader made the host; false: it adopted one
}

// CoolifyMember is a server or a resource as an instance's reader sees it.
type CoolifyMember struct {
	ID      string
	Name    string // as Coolify names it
	Address string // a server's usable address; "" for a resource or when it has none
	Server  string // a resource's server, as a member id ("server/<uuid>"); "" for a server or when unknown
	Alive   bool   // a server not down, a resource seen running: only then is it pinged, or counted as having run
}

// IsServer reports whether m is a server.
func (m CoolifyMember) IsServer() bool { return strings.HasPrefix(m.ID, coolify.KindServer+"/") }

// CoolifyMembers turns an instance's read into the servers and resources the inventory follows.
func CoolifyMembers(s *coolify.Snapshot) []CoolifyMember {
	out := make([]CoolifyMember, 0, len(s.Servers)+len(s.Resources))
	for _, sv := range s.Servers {
		out = append(out, CoolifyMember{ID: sv.ID(), Name: sv.Name, Address: usableAddress(sv.IP), Alive: !sv.Down()})
	}
	for _, r := range s.Resources {
		m := CoolifyMember{ID: r.ID(), Name: r.Name, Alive: r.Alive()}
		if r.ServerUUID != "" {
			m.Server = coolify.KindServer + "/" + r.ServerUUID
		}
		out = append(out, m)
	}
	return out
}

// usableAddress returns ip when a machine elsewhere can be reached at it: not Coolify's own
// "host.docker.internal", "localhost" or a loopback address, which name the machine from the inside.
func usableAddress(ip string) string {
	ip = strings.TrimSpace(ip)
	switch strings.ToLower(ip) {
	case "", "localhost", "host.docker.internal", "0.0.0.0":
		return ""
	}
	if p := net.ParseIP(ip); p != nil && (p.IsLoopback() || p.IsUnspecified()) {
		return ""
	}
	return ip
}

// CoolifyChanges is what a sync changed, for the audit log.
type CoolifyChanges struct {
	Added    []string // hosts the reader created
	Adopted  []string // existing hosts it linked
	Moved    []string // resources whose server changed: "name: old → new"
	Readdr   []string // hosts it created whose address changed
	Removed  []string // hosts it created that left the instance
	Unlinked []string // adopted hosts that left the instance
	Problems []string // what could not be done, such as a dependency that would make a cycle

	// Not changes: each member's host, the members whose host has no host check, whose state
	// therefore comes from Coolify, and the members the reader has seen alive.
	Hosts        map[string]string
	ClusterState []string
	Ran          map[string]bool
	StoppedOK    map[string]bool // members whose host says stopped is normal (spec 020)
}

// Empty reports whether nothing changed.
func (c CoolifyChanges) Empty() bool {
	return len(c.Added)+len(c.Adopted)+len(c.Moved)+len(c.Readdr)+len(c.Removed)+len(c.Unlinked) == 0
}

type coolHost struct {
	id         int64
	name       string
	address    string
	deps       []string
	hostCheck  bool
	instanceID sql.NullInt64
	coolID     sql.NullString
	created    bool
	parent     sql.NullString
	ran        bool
	stoppedOK  bool // spec 020: stopped is normal for it
	otherLink  bool // a Proxmox VE cluster or a plugin reads it too
}

// SyncCoolify brings the hosts in step with one read of an instance: a server becomes a host, or
// adopts the host that already has its name or address; a resource becomes a host that depends on
// its server's host, never adopting one; a host the reader created leaves with its server or
// resource, an adopted one only loses the link. Call it only with a read that succeeded: while the
// API does not answer, nothing changes.
func (s *Store) SyncCoolify(ctx context.Context, instance string, members []CoolifyMember) (CoolifyChanges, error) {
	return s.SyncCoolifyHolding(ctx, instance, members, nil)
}

// SyncCoolifyHolding is SyncCoolify, except that the linked members in hold, which the read lacks,
// stay as they are: the caller waits for more reads before it lets one go.
func (s *Store) SyncCoolifyHolding(ctx context.Context, instance string, members []CoolifyMember, hold map[string]bool) (CoolifyChanges, error) {
	var ch CoolifyChanges
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		id, err := s.coolifyInstanceID(ctx, tx, instance)
		if err != nil {
			return err
		}
		ch, err = s.syncCoolifyTx(ctx, tx, id, members, hold)
		return err
	})
	return ch, err
}

// SyncCoolifyTx is SyncCoolify inside the caller's transaction, as removing an instance with the
// hosts it created is one change (#388).
func (s *Store) SyncCoolifyTx(ctx context.Context, tx *sql.Tx, instance string, members []CoolifyMember) (CoolifyChanges, error) {
	id, err := s.coolifyInstanceID(ctx, tx, instance)
	if err != nil {
		return CoolifyChanges{}, err
	}
	return s.syncCoolifyTx(ctx, tx, id, members, nil)
}

func (s *Store) coolifyInstanceID(ctx context.Context, tx *sql.Tx, instance string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM coolify_instances WHERE name = ?`, instance).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("inventory: coolify instance %s: %w", instance, err)
	}
	return id, nil
}

// PreviewCoolify says what SyncCoolify would do with a read of the named instance, stored or not,
// and changes nothing: the same work in a transaction that is rolled back.
func (s *Store) PreviewCoolify(ctx context.Context, instance string, members []CoolifyMember) (CoolifyChanges, error) {
	var ch CoolifyChanges
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM coolify_instances WHERE name = ?`, instance).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `INSERT INTO coolify_instances (name, url, secret, created_at, updated_at)
				VALUES (?, '', x'', '', '') RETURNING id`, instance).Scan(&id)
		}
		if err != nil {
			return fmt.Errorf("inventory: coolify instance %s: %w", instance, err)
		}
		if ch, err = s.syncCoolifyTx(ctx, tx, id, members, nil); err != nil {
			return err
		}
		return errPreview
	})
	if errors.Is(err, errPreview) {
		err = nil
	}
	return ch, err
}

func shortID(id string) string {
	id = id[strings.LastIndexByte(id, '/')+1:]
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

func (s *Store) syncCoolifyTx(ctx context.Context, tx *sql.Tx, instanceID int64, members []CoolifyMember, hold map[string]bool) (CoolifyChanges, error) {
	ch := CoolifyChanges{}
	hosts, err := loadCoolHosts(ctx, tx)
	if err != nil {
		return ch, err
	}
	byName := map[string]*coolHost{}
	linked := map[string]*coolHost{} // by member id
	for _, h := range hosts {
		byName[h.name] = h
		if h.instanceID.Valid && h.instanceID.Int64 == instanceID && h.coolID.Valid {
			linked[h.coolID.String] = h
		}
	}
	// Servers first, so a resource finds its server's host.
	ordered := slices.Clone(members)
	slices.SortStableFunc(ordered, func(a, b CoolifyMember) int {
		if a.IsServer() != b.IsServer() {
			if a.IsServer() {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	count := map[string]int{}
	for _, m := range ordered {
		count[ProxmoxHostName(m.Name, m.ID)]++
	}
	hostOf := map[string]*coolHost{} // member id → its host
	now := db.FormatTime(s.clock.Now())
	for _, m := range ordered {
		h := linked[m.ID]
		if h == nil {
			base := ProxmoxHostName(m.Name, m.ID)
			name := base
			if count[base] > 1 && !m.IsServer() {
				name = base + "-" + shortID(m.ID)
			}
			if m.IsServer() {
				h = adoptableServer(hosts, byName[name], m.Address)
			}
			if h != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_instance_id = ?, coolify_id = ?, coolify_created = 0
					WHERE id = ?`, instanceID, m.ID, h.id); err != nil {
					return ch, fmt.Errorf("inventory: adopt %s: %w", h.name, err)
				}
				h.instanceID, h.coolID = sql.NullInt64{Int64: instanceID, Valid: true}, sql.NullString{String: m.ID, Valid: true}
				ch.Adopted = append(ch.Adopted, h.name)
			} else {
				// The name belongs to a host this instance does not read: another name, never that host.
				kind := m.ID[:strings.IndexByte(m.ID, '/')]
				for _, cand := range []string{name, name + "-" + kind, name + "-" + kind + "-" + shortID(m.ID)} {
					if byName[cand] == nil {
						name = cand
						break
					}
				}
				if h, err = s.createCoolHost(ctx, tx, instanceID, name, m); err != nil {
					return ch, err
				}
				hosts = append(hosts, h)
				byName[h.name] = h
				ch.Added = append(ch.Added, h.name)
			}
			linked[m.ID] = h
		} else if h.created && m.IsServer() && m.Address != "" && (m.Address != h.address || (!h.hostCheck && m.Alive)) {
			if err := s.readdressCool(ctx, tx, h, m, now); err != nil {
				return ch, err
			}
			ch.Readdr = append(ch.Readdr, h.name)
		}
		if m.Alive && !h.ran {
			if _, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_ran = 1 WHERE id = ?`, h.id); err != nil {
				return ch, fmt.Errorf("inventory: %s ran: %w", h.name, err)
			}
			h.ran = true
		}
		hostOf[m.ID] = h
	}
	// Each resource depends on its server's host.
	graph, err := hostDeps(ctx, tx)
	if err != nil {
		return ch, err
	}
	for _, m := range ordered {
		if m.IsServer() {
			continue
		}
		h, srv := hostOf[m.ID], hostOf[m.Server]
		if srv == nil || (h.parent.Valid && h.parent.String == srv.name && slices.Contains(h.deps, srv.name)) {
			continue
		}
		deps := slices.Clone(h.deps)
		old := ""
		if h.parent.Valid && h.parent.String != srv.name {
			old = h.parent.String
			deps = slices.DeleteFunc(deps, func(d string) bool { return d == old })
		}
		if !slices.Contains(deps, srv.name) {
			deps = append(deps, srv.name)
		}
		slices.Sort(deps)
		if err := checkGraph(graph, h.name, deps); err != nil {
			graph[h.name] = h.deps
			ch.Problems = append(ch.Problems, fmt.Sprintf("%s: %v", h.name, err))
			continue
		}
		raw, _ := json.Marshal(deps)
		bump := 0
		if !slices.Equal(deps, h.deps) {
			bump = 1 // a person editing the host must see its dependencies changed
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET depends_on = ?, coolify_parent = ?,
			version = version + ?, updated_at = CASE WHEN ? = 1 THEN ? ELSE updated_at END WHERE id = ?`,
			string(raw), srv.name, bump, bump, now, h.id); err != nil {
			return ch, fmt.Errorf("inventory: %s depends on its server: %w", h.name, err)
		}
		if old != "" {
			ch.Moved = append(ch.Moved, fmt.Sprintf("%s: %s → %s", h.name, old, srv.name))
		}
		h.deps, h.parent = deps, sql.NullString{String: srv.name, Valid: true}
	}
	// What left the instance.
	present := map[string]bool{}
	for _, m := range members {
		present[m.ID] = true
	}
	for id, h := range linked {
		if present[id] || hold[id] {
			continue
		}
		if h.created && !h.otherLink {
			var version int64
			if err := tx.QueryRowContext(ctx, `SELECT version FROM hosts WHERE id = ?`, h.id).Scan(&version); err != nil {
				return ch, fmt.Errorf("inventory: %s: %w", h.name, err)
			}
			if _, err := s.DeleteHostTx(ctx, tx, h.name, version); err != nil {
				return ch, fmt.Errorf("inventory: remove %s: %w", h.name, err)
			}
			ch.Removed = append(ch.Removed, h.name)
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_instance_id = NULL, coolify_id = NULL,
			coolify_created = 0, coolify_parent = NULL, coolify_ran = 0 WHERE id = ?`, h.id); err != nil {
			return ch, fmt.Errorf("inventory: unlink %s: %w", h.name, err)
		}
		ch.Unlinked = append(ch.Unlinked, h.name)
	}
	ch.Hosts, ch.Ran, ch.StoppedOK = map[string]string{}, map[string]bool{}, map[string]bool{}
	for id, h := range hostOf {
		ch.Hosts[id] = h.name
		ch.Ran[id] = h.ran
		ch.StoppedOK[id] = h.stoppedOK
		if !h.hostCheck {
			ch.ClusterState = append(ch.ClusterState, id)
		}
	}
	slices.Sort(ch.ClusterState)
	for _, l := range [][]string{ch.Added, ch.Adopted, ch.Removed, ch.Unlinked} {
		slices.Sort(l)
	}
	return ch, nil
}

// adoptableServer returns the host to adopt for a server: the one with its name, else the one with
// its address, when no instance reads it already.
func adoptableServer(hosts []*coolHost, sameName *coolHost, address string) *coolHost {
	free := func(h *coolHost) bool { return h != nil && !h.coolID.Valid }
	if free(sameName) {
		return sameName
	}
	if address == "" {
		return nil
	}
	for _, h := range hosts {
		if free(h) && h.address == address {
			return h
		}
	}
	return nil
}

// createCoolHost creates the host of a member. A server that is alive with an address gets a ping
// check, which decides its state; otherwise its state comes from Coolify, and without an address
// its address field holds its name.
func (s *Store) createCoolHost(ctx context.Context, tx *sql.Tx, instanceID int64, name string, m CoolifyMember) (*coolHost, error) {
	addr := m.Address
	if addr == "" {
		addr = name
	}
	ping := m.Address != "" && m.Alive
	h := Host{Name: name, Address: addr, Labels: map[string]string{}, DependsOn: []string{}}
	if err := s.createSourceHostTx(ctx, tx, h, ping); err != nil {
		return nil, fmt.Errorf("inventory: create %s for %s: %w", name, m.ID, err)
	}
	res := &coolHost{name: name, address: addr, deps: []string{}, hostCheck: ping, created: true,
		instanceID: sql.NullInt64{Int64: instanceID, Valid: true}, coolID: sql.NullString{String: m.ID, Valid: true}}
	if err := tx.QueryRowContext(ctx, `UPDATE hosts SET coolify_instance_id = ?, coolify_id = ?, coolify_created = 1
		WHERE name = ? RETURNING id`, instanceID, m.ID, name).Scan(&res.id); err != nil {
		return nil, fmt.Errorf("inventory: link %s: %w", name, err)
	}
	return res, nil
}

// readdressCool gives a host the reader created for a server its new address, and a ping check when
// it had none and the server is alive.
func (s *Store) readdressCool(ctx context.Context, tx *sql.Tx, h *coolHost, m CoolifyMember, now string) error {
	if m.Address != h.address {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET address = ?, version = version + 1, updated_at = ? WHERE id = ?`,
			m.Address, now, h.id); err != nil {
			return fmt.Errorf("inventory: address of %s: %w", h.name, err)
		}
		h.address = m.Address
	}
	if h.hostCheck || !m.Alive {
		return nil
	}
	c := DefaultPing(h.name)
	id, err := s.insertCheck(ctx, tx, &c, sql.NullInt64{Int64: h.id, Valid: true}, m.Address, "")
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET host_check_id = ? WHERE id = ?`, id, h.id); err != nil {
		return fmt.Errorf("inventory: ping of %s: %w", h.name, err)
	}
	h.hostCheck = true
	return nil
}

func loadCoolHosts(ctx context.Context, tx *sql.Tx) ([]*coolHost, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, address, depends_on, host_check_id IS NOT NULL,
		coolify_instance_id, coolify_id, coolify_created, coolify_parent, coolify_ran, proxmox_cluster_id IS NOT NULL OR plugin_id IS NOT NULL, stopped_normal
		FROM hosts ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*coolHost
	for rows.Next() {
		h := &coolHost{}
		var deps string
		if err := rows.Scan(&h.id, &h.name, &h.address, &deps, &h.hostCheck, &h.instanceID, &h.coolID, &h.created,
			&h.parent, &h.ran, &h.otherLink, &h.stoppedOK); err != nil {
			return nil, fmt.Errorf("inventory: hosts: %w", err)
		}
		if err := json.Unmarshal([]byte(deps), &h.deps); err != nil {
			return nil, fmt.Errorf("inventory: host %s depends_on: %w", h.name, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// CoolifyHosts maps each linked host's member id to its name, by instance: what the reader labels
// series with.
func (s *Store) CoolifyHosts(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT c.name, h.coolify_id, h.name FROM hosts h
		JOIN coolify_instances c ON c.id = h.coolify_instance_id WHERE h.coolify_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("inventory: coolify hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]string{}
	for rows.Next() {
		var instance, id, name string
		if err := rows.Scan(&instance, &id, &name); err != nil {
			return nil, err
		}
		if out[instance] == nil {
			out[instance] = map[string]string{}
		}
		out[instance][id] = name
	}
	return out, rows.Err()
}
