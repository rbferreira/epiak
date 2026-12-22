// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
)

// PluginLink is a host's link to the plugin that reads it (spec 067), as CoolifyLink is to the
// Coolify instance.
type PluginLink struct {
	Plugin  string `json:"plugin"`
	ID      string `json:"id"`      // the object's id, stable within the plugin
	Created bool   `json:"created"` // true: the sync made the host; false: it adopted one
}

// PluginMember is an object of a plugin's discovery (ADR-0017): a node, a device, a guest, a
// container, an application or a service.
type PluginMember struct {
	ID      string
	Kind    string // node, device, guest, container, application or service
	Name    string
	Address string // the first address; "" when the object has none
	Parent  string // the id of the object it runs on or depends on; "" for none
	Up      bool   // its state is up: a machine is pinged only then
	Down    bool   // its state is down: failing, whatever pings say
	// Spec 069: every address, and the identifiers the plugin sent, for the matching of one object
	// that several sources know.
	Addresses   []string
	Identifiers map[string]string
}

// IsMachine reports whether m is a node or a device: something with an address of its own that a
// ping can reach, which may adopt a host that already exists.
func (m PluginMember) IsMachine() bool { return m.Kind == "node" || m.Kind == "device" }

// PluginChanges is what a sync changed, for the audit log.
type PluginChanges struct {
	Added    []string // hosts the sync created
	Adopted  []string // existing hosts it linked
	Moved    []string // objects whose parent changed: "name: old → new"
	Readdr   []string // hosts it created whose address changed
	Removed  []string // hosts it created that left the plugin
	Unlinked []string // adopted hosts that left the plugin
	Linked   []Joined // hosts joined by themselves, on equal name and address (spec 069)
	Problems []string // what could not be done, such as a dependency that would make a cycle

	// Not changes: each member's host, the members whose host has no host check, whose state
	// therefore comes from the plugin, and the members whose host says stopped is normal (spec 020).
	Hosts        map[string]string
	ClusterState []string
	StoppedOK    map[string]bool
}

// Empty reports whether nothing changed.
func (c PluginChanges) Empty() bool {
	return len(c.Added)+len(c.Adopted)+len(c.Moved)+len(c.Readdr)+len(c.Removed)+len(c.Unlinked)+len(c.Linked) == 0
}

type plugHost struct {
	id        int64
	name      string
	address   string
	deps      []string
	hostCheck bool
	pluginID  sql.NullInt64
	object    sql.NullString
	created   bool
	parent    sql.NullString
	otherLink bool // a Proxmox VE cluster or a Coolify instance reads it too
}

// PluginHosts maps each linked host's object id to its name, by plugin.
func (s *Store) PluginHosts(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT p.name, h.plugin_object, h.name FROM hosts h
		JOIN plugins p ON p.id = h.plugin_id WHERE h.plugin_object IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("inventory: plugin hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]string{}
	for rows.Next() {
		var plugin, id, name string
		if err := rows.Scan(&plugin, &id, &name); err != nil {
			return nil, err
		}
		if out[plugin] == nil {
			out[plugin] = map[string]string{}
		}
		out[plugin][id] = name
	}
	return out, rows.Err()
}

// SyncPlugin brings the hosts in step with one discovery of a plugin, as SyncCoolify does for an
// instance: a node or device becomes a host, or adopts the host that has its name or address; any
// other object becomes a host that depends on its parent's host, never adopting one; a host the
// sync created leaves with its object, an adopted one only loses the link. A machine adopts only
// the host that has its name and its address; a host that agrees on less is suggested (spec 069),
// not adopted. Call it only with a
// discovery that succeeded: while the plugin fails, nothing changes.
func (s *Store) SyncPlugin(ctx context.Context, plugin string, members []PluginMember) (PluginChanges, error) {
	var ch PluginChanges
	err := s.db.Write(ctx, func(tx *sql.Tx) (err error) {
		ch, err = s.SyncPluginTx(ctx, tx, plugin, members)
		return err
	})
	return ch, err
}

// SyncPluginTx is SyncPlugin inside a transaction of the caller's: deleting a plugin forgets its
// hosts (members nil) and removes its row as one change.
func (s *Store) SyncPluginTx(ctx context.Context, tx *sql.Tx, plugin string, members []PluginMember) (PluginChanges, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM plugins WHERE name = ?`, plugin).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginChanges{}, ErrNotFound
	}
	if err != nil {
		return PluginChanges{}, fmt.Errorf("inventory: plugin %s: %w", plugin, err)
	}
	return s.syncPluginTx(ctx, tx, id, members)
}

func (s *Store) syncPluginTx(ctx context.Context, tx *sql.Tx, pluginID int64, members []PluginMember) (PluginChanges, error) {
	ch := PluginChanges{}
	hosts, err := loadPlugHosts(ctx, tx)
	if err != nil {
		return ch, err
	}
	byName := map[string]*plugHost{}
	linked := map[string]*plugHost{} // by object id
	for _, h := range hosts {
		byName[h.name] = h
		if h.pluginID.Valid && h.pluginID.Int64 == pluginID && h.object.Valid {
			linked[h.object.String] = h
		}
	}
	// Machines first, so an object finds its parent's host.
	ordered := slices.Clone(members)
	slices.SortStableFunc(ordered, func(a, b PluginMember) int {
		if a.IsMachine() != b.IsMachine() {
			if a.IsMachine() {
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
	hostOf := map[string]*plugHost{} // object id → its host
	now := db.FormatTime(s.clock.Now())
	for _, m := range ordered {
		h := linked[m.ID]
		if h == nil {
			base := ProxmoxHostName(m.Name, m.ID)
			name := base
			if count[base] > 1 && !m.IsMachine() {
				name = base + "-" + shortID(m.ID)
			}
			if m.IsMachine() {
				h = adoptablePlugHost(byName[name], m.Address)
			}
			if h != nil {
				if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_id = ?, plugin_object = ?, plugin_created = 0 WHERE id = ?`,
					pluginID, m.ID, h.id); err != nil {
					return ch, fmt.Errorf("inventory: adopt %s: %w", h.name, err)
				}
				h.pluginID, h.object = sql.NullInt64{Int64: pluginID, Valid: true}, sql.NullString{String: m.ID, Valid: true}
				ch.Adopted = append(ch.Adopted, h.name)
			} else {
				// The name belongs to a host this plugin does not read: another name, never that host.
				for _, cand := range []string{name, name + "-" + m.Kind, name + "-" + m.Kind + "-" + shortID(m.ID)} {
					if byName[cand] == nil {
						name = cand
						break
					}
				}
				if h, err = s.createPlugHost(ctx, tx, pluginID, name, m); err != nil {
					return ch, err
				}
				hosts = append(hosts, h)
				byName[h.name] = h
				ch.Added = append(ch.Added, h.name)
			}
			linked[m.ID] = h
		} else if h.created && m.IsMachine() && m.Address != "" && (m.Address != h.address || (!h.hostCheck && m.Up)) {
			if err := s.readdressPlug(ctx, tx, h, m, now); err != nil {
				return ch, err
			}
			ch.Readdr = append(ch.Readdr, h.name)
		}
		hostOf[m.ID] = h
	}
	// What each object says it is, for the matching (spec 069).
	for _, m := range ordered {
		if h := hostOf[m.ID]; h != nil {
			addrs := m.Addresses
			if len(addrs) == 0 && m.Address != "" {
				addrs = []string{m.Address}
			}
			if _, err := setIdentsTx(ctx, tx, h.id, IdentPlugin, PluginIdents(m.Name, addrs, m.Identifiers)); err != nil {
				return ch, err
			}
		}
	}
	// Each object depends on its parent's host.
	graph, err := hostDeps(ctx, tx)
	if err != nil {
		return ch, err
	}
	for _, m := range ordered {
		h, parent := hostOf[m.ID], hostOf[m.Parent]
		if m.Parent == "" || parent == nil || parent == h || (h.parent.Valid && h.parent.String == parent.name && slices.Contains(h.deps, parent.name)) {
			continue
		}
		deps := slices.Clone(h.deps)
		old := ""
		if h.parent.Valid && h.parent.String != parent.name {
			old = h.parent.String
			deps = slices.DeleteFunc(deps, func(d string) bool { return d == old })
		}
		if !slices.Contains(deps, parent.name) {
			deps = append(deps, parent.name)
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
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET depends_on = ?, plugin_parent = ?,
			version = version + ?, updated_at = CASE WHEN ? = 1 THEN ? ELSE updated_at END WHERE id = ?`,
			string(raw), parent.name, bump, bump, now, h.id); err != nil {
			return ch, fmt.Errorf("inventory: %s depends on its parent: %w", h.name, err)
		}
		if old != "" {
			ch.Moved = append(ch.Moved, fmt.Sprintf("%s: %s → %s", h.name, old, parent.name))
		}
		h.deps, h.parent = deps, sql.NullString{String: parent.name, Valid: true}
	}
	// What left the plugin.
	present := map[string]bool{}
	for _, m := range members {
		present[m.ID] = true
	}
	for id, h := range linked {
		if present[id] {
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
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET plugin_id = NULL, plugin_object = NULL,
			plugin_created = 0, plugin_parent = NULL WHERE id = ?`, h.id); err != nil {
			return ch, fmt.Errorf("inventory: unlink %s: %w", h.name, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_identifiers WHERE host_id = ? AND source = ?`, h.id, IdentPlugin); err != nil {
			return ch, fmt.Errorf("inventory: unlink %s: %w", h.name, err)
		}
		ch.Unlinked = append(ch.Unlinked, h.name)
	}
	ch.Hosts = map[string]string{}
	for id, h := range hostOf {
		ch.Hosts[id] = h.name
		if !h.hostCheck {
			ch.ClusterState = append(ch.ClusterState, id)
		}
	}
	// Hosts that now agree on name and address are one (spec 069); the objects of this plugin that
	// joined another host are reported under it.
	if ch.Linked, err = s.reconcileTx(ctx, tx); err != nil {
		return ch, err
	}
	for _, j := range ch.Linked {
		if ch.Hosts[j.Object] != j.With {
			continue
		}
		ch.Hosts[j.Object] = j.Host
		ch.ClusterState = slices.DeleteFunc(ch.ClusterState, func(o string) bool { return o == j.Object })
		if !j.HasCheck {
			ch.ClusterState = append(ch.ClusterState, j.Object)
		}
	}
	slices.Sort(ch.ClusterState)
	if ch.StoppedOK, err = pluginStoppedOK(ctx, tx, ch.Hosts); err != nil {
		return ch, err
	}
	for _, l := range [][]string{ch.Added, ch.Adopted, ch.Removed, ch.Unlinked} {
		slices.Sort(l)
	}
	return ch, nil
}

// adoptablePlugHost returns the host to adopt for a machine: the one with its name and its address,
// when no plugin reads it already. A host that has only one of the two is suggested, not adopted.
func adoptablePlugHost(sameName *plugHost, address string) *plugHost {
	if sameName == nil || sameName.object.Valid || address == "" || norm(sameName.address) != norm(address) {
		return nil
	}
	return sameName
}

// createPlugHost creates the host of a member. A machine that is up with an address gets a ping
// check, which decides its state; otherwise its state comes from the plugin, and without an
// address its address field holds its name.
func (s *Store) createPlugHost(ctx context.Context, tx *sql.Tx, pluginID int64, name string, m PluginMember) (*plugHost, error) {
	addr := m.Address
	if addr == "" || !m.IsMachine() {
		addr = name
	}
	ping := m.IsMachine() && m.Address != "" && m.Up
	h := Host{Name: name, Address: addr, Labels: map[string]string{}, DependsOn: []string{}}
	if err := s.createSourceHostTx(ctx, tx, h, ping); err != nil {
		return nil, fmt.Errorf("inventory: create %s for %s: %w", name, m.ID, err)
	}
	res := &plugHost{name: name, address: addr, deps: []string{}, hostCheck: ping, created: true,
		pluginID: sql.NullInt64{Int64: pluginID, Valid: true}, object: sql.NullString{String: m.ID, Valid: true}}
	if err := tx.QueryRowContext(ctx, `UPDATE hosts SET plugin_id = ?, plugin_object = ?, plugin_created = 1
		WHERE name = ? RETURNING id`, pluginID, m.ID, name).Scan(&res.id); err != nil {
		return nil, fmt.Errorf("inventory: link %s: %w", name, err)
	}
	return res, nil
}

// readdressPlug gives a host the sync created for a machine its new address, and a ping check when
// it had none and the machine is up.
func (s *Store) readdressPlug(ctx context.Context, tx *sql.Tx, h *plugHost, m PluginMember, now string) error {
	if m.Address != h.address {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET address = ?, version = version + 1, updated_at = ? WHERE id = ?`,
			m.Address, now, h.id); err != nil {
			return fmt.Errorf("inventory: address of %s: %w", h.name, err)
		}
		h.address = m.Address
	}
	if h.hostCheck || !m.Up {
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

// pluginStoppedOK lists the members whose host is on demand (spec 020), after the joins: a member
// reported under another host takes that host's switch.
func pluginStoppedOK(ctx context.Context, tx *sql.Tx, hosts map[string]string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM hosts WHERE stopped_normal = 1`)
	if err != nil {
		return nil, fmt.Errorf("inventory: on-demand hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	onDemand := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("inventory: on-demand hosts: %w", err)
		}
		onDemand[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id, name := range hosts {
		if onDemand[name] {
			out[id] = true
		}
	}
	return out, nil
}

func loadPlugHosts(ctx context.Context, tx *sql.Tx) ([]*plugHost, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, address, depends_on, host_check_id IS NOT NULL,
		plugin_id, plugin_object, plugin_created, plugin_parent,
		proxmox_cluster_id IS NOT NULL OR coolify_instance_id IS NOT NULL
		FROM hosts ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*plugHost
	for rows.Next() {
		h := &plugHost{}
		var deps string
		if err := rows.Scan(&h.id, &h.name, &h.address, &deps, &h.hostCheck, &h.pluginID, &h.object, &h.created,
			&h.parent, &h.otherLink); err != nil {
			return nil, fmt.Errorf("inventory: hosts: %w", err)
		}
		if err := json.Unmarshal([]byte(deps), &h.deps); err != nil {
			return nil, fmt.Errorf("inventory: host %s depends_on: %w", h.name, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
