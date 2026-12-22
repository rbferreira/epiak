// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/proxmox"
)

// ProxmoxLink is a host's link to the Proxmox VE cluster that reads it (spec 005, research R10).
type ProxmoxLink struct {
	Cluster string `json:"cluster"`
	ID      string `json:"id"`      // node/pve2, qemu/104, lxc/129
	Created bool   `json:"created"` // true: the reader made the host; false: it adopted one
}

// ProxmoxMember is a node or a guest as a cluster's reader sees it.
type ProxmoxMember struct {
	ID      string // node/pve2, qemu/104
	Name    string // as Proxmox names it
	Address string // the address it is reached at; "" when unknown
	Node    string // a guest's node, as a member id ("node/pve2"); "" for a node
	Running bool   // a guest running, a node online: only then is it pinged
}

// ProxmoxMembers turns a cluster's read into the nodes and guests the inventory follows.
func ProxmoxMembers(s *proxmox.Snapshot) []ProxmoxMember {
	out := make([]ProxmoxMember, 0, len(s.Nodes)+len(s.Guests))
	for _, n := range s.Nodes {
		out = append(out, ProxmoxMember{ID: n.ID, Name: n.Node, Address: s.Cluster.NodeIPs[n.Node], Running: n.Status == "online"})
	}
	for _, g := range s.Guests {
		m := ProxmoxMember{ID: g.ID, Name: g.Name, Node: "node/" + g.Node, Running: g.Status == "running"}
		if s.Slow != nil {
			m.Address = s.Slow.Addresses[g.ID]
		}
		out = append(out, m)
	}
	return out
}

// IsNode reports whether m is a node.
func (m ProxmoxMember) IsNode() bool { return strings.HasPrefix(m.ID, "node/") }

// ProxmoxChanges is what a sync changed, for the audit log.
type ProxmoxChanges struct {
	Added    []string // hosts the reader created
	Adopted  []string // existing hosts it linked
	Moved    []string // guests whose node changed: "name: old → new"
	Readdr   []string // hosts it created whose address changed
	Removed  []string // hosts it created that left the cluster
	Unlinked []string // adopted hosts that left the cluster
	Problems []string // what could not be done, such as a dependency that would make a cycle

	// Not changes: each member's host, the members whose host has no host check, whose state
	// therefore comes from the cluster (R10), and the guests the reader has seen running (T041).
	Hosts        map[string]string
	ClusterState []string
	Ran          map[string]bool
	StoppedOK    map[string]bool // members whose host says stopped is normal (spec 020)
}

// Empty reports whether nothing changed.
func (c ProxmoxChanges) Empty() bool {
	return len(c.Added)+len(c.Adopted)+len(c.Moved)+len(c.Readdr)+len(c.Removed)+len(c.Unlinked) == 0
}

var invalidNameChars = regexp.MustCompile(`[^a-z0-9._-]+`)

// ProxmoxHostName makes a valid host name of a Proxmox name ("Win11 Pro" → "win11-pro").
func ProxmoxHostName(name, id string) string {
	n := strings.Trim(invalidNameChars.ReplaceAllString(strings.ToLower(name), "-"), "-._")
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-._")
	}
	if n == "" {
		n = strings.ReplaceAll(id, "/", "-")
	}
	return n
}

type pveHost struct {
	id        int64
	name      string
	address   string
	deps      []string
	hostCheck bool
	clusterID sql.NullInt64
	pveID     sql.NullString
	created   bool
	parent    sql.NullString
	ran       bool // the reader has seen its guest running
	stoppedOK bool // spec 020: stopped is normal for it
	otherLink bool // a Coolify instance or a plugin reads it too
}

// SyncProxmox brings the hosts in step with one read of a cluster (R10): a node or guest becomes a
// host, or adopts the host that already has its name or address; a guest depends on its node, and
// that dependency follows a migration while the ones an administrator added stay; a host the reader
// created leaves with its guest, an adopted one only loses the link. Call it only with a read that
// succeeded: while the API does not answer, nothing changes.
func (s *Store) SyncProxmox(ctx context.Context, cluster string, members []ProxmoxMember) (ProxmoxChanges, error) {
	return s.SyncProxmoxHolding(ctx, cluster, members, nil)
}

// SyncProxmoxHolding is SyncProxmox, except that the linked members in hold, which the read lacks,
// stay as they are: the caller waits for more reads before it lets one go.
func (s *Store) SyncProxmoxHolding(ctx context.Context, cluster string, members []ProxmoxMember, hold map[string]bool) (ProxmoxChanges, error) {
	var ch ProxmoxChanges
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var clusterID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM proxmox_clusters WHERE name = ?`, cluster).Scan(&clusterID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("inventory: proxmox cluster %s: %w", cluster, err)
		}
		ch, err = s.syncProxmoxTx(ctx, tx, clusterID, members, hold)
		return err
	})
	return ch, err
}

// SyncProxmoxTx is SyncProxmox inside the caller's transaction, as removing a cluster with the
// hosts it created is one change (#388).
func (s *Store) SyncProxmoxTx(ctx context.Context, tx *sql.Tx, cluster string, members []ProxmoxMember) (ProxmoxChanges, error) {
	var clusterID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM proxmox_clusters WHERE name = ?`, cluster).Scan(&clusterID)
	if errors.Is(err, sql.ErrNoRows) {
		return ProxmoxChanges{}, ErrNotFound
	}
	if err != nil {
		return ProxmoxChanges{}, fmt.Errorf("inventory: proxmox cluster %s: %w", cluster, err)
	}
	return s.syncProxmoxTx(ctx, tx, clusterID, members, nil)
}

// ProxmoxLeftOff records that the guest behind the named host stopped with its node and stays off
// because it does not start at boot (spec 101, FR-013): from now on it reads as a guest never seen
// running, until it runs again. Kept in the inventory so that a restart of Epiak does not hear it
// as "stopped after running".
func (s *Store) ProxmoxLeftOff(ctx context.Context, host string) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET proxmox_ran = 0 WHERE name = ? AND proxmox_ran = 1`, host); err != nil {
			return fmt.Errorf("inventory: %s left off: %w", host, err)
		}
		return nil
	})
}

var errPreview = errors.New("inventory: preview, rolled back")

// PreviewProxmox says what SyncProxmox would do with a read of the named cluster, stored or not,
// and changes nothing: the same work in a transaction that is rolled back.
func (s *Store) PreviewProxmox(ctx context.Context, cluster string, members []ProxmoxMember) (ProxmoxChanges, error) {
	var ch ProxmoxChanges
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var clusterID int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM proxmox_clusters WHERE name = ?`, cluster).Scan(&clusterID)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `INSERT INTO proxmox_clusters (name, url, token_id, secret, created_at, updated_at)
				VALUES (?, '', '', x'', '', '') RETURNING id`, cluster).Scan(&clusterID)
		}
		if err != nil {
			return fmt.Errorf("inventory: proxmox cluster %s: %w", cluster, err)
		}
		if ch, err = s.syncProxmoxTx(ctx, tx, clusterID, members, nil); err != nil {
			return err
		}
		return errPreview
	})
	if errors.Is(err, errPreview) {
		err = nil
	}
	return ch, err
}

func (s *Store) syncProxmoxTx(ctx context.Context, tx *sql.Tx, clusterID int64, members []ProxmoxMember, hold map[string]bool) (ProxmoxChanges, error) {
	ch := ProxmoxChanges{}
	err := func() error {
		hosts, err := loadPveHosts(ctx, tx)
		if err != nil {
			return err
		}
		byName := map[string]*pveHost{}
		linked := map[string]*pveHost{} // by member id
		for _, h := range hosts {
			byName[h.name] = h
			if h.clusterID.Valid && h.clusterID.Int64 == clusterID && h.pveID.Valid {
				linked[h.pveID.String] = h
			}
		}
		// Nodes first, so a guest finds its node's host. Two guests with one name are name-104 and
		// name-105, both: neither keeps the bare name over the other.
		ordered := slices.Clone(members)
		slices.SortStableFunc(ordered, func(a, b ProxmoxMember) int {
			if a.IsNode() != b.IsNode() {
				if a.IsNode() {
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
		hostOf := map[string]*pveHost{} // member id → its host
		now := db.FormatTime(s.clock.Now())
		for _, m := range ordered {
			h := linked[m.ID]
			if h == nil {
				name := ProxmoxHostName(m.Name, m.ID)
				if count[name] > 1 && !m.IsNode() {
					name += "-" + m.ID[strings.LastIndexByte(m.ID, '/')+1:]
				}
				h = adoptable(hosts, byName[name], m.Address)
				if h != nil {
					if _, err := tx.ExecContext(ctx, `UPDATE hosts SET proxmox_cluster_id = ?, proxmox_id = ?, proxmox_created = 0
						WHERE id = ?`, clusterID, m.ID, h.id); err != nil {
						return fmt.Errorf("inventory: adopt %s: %w", h.name, err)
					}
					h.clusterID, h.pveID = sql.NullInt64{Int64: clusterID, Valid: true}, sql.NullString{String: m.ID, Valid: true}
					ch.Adopted = append(ch.Adopted, h.name)
				} else {
					if byName[name] != nil { // the name belongs to a host this cluster does not read
						name = name + "-" + strings.ReplaceAll(m.ID, "/", "-")
					}
					if h, err = s.createPveHost(ctx, tx, clusterID, name, m); err != nil {
						return err
					}
					hosts = append(hosts, h)
					byName[h.name] = h
					ch.Added = append(ch.Added, h.name)
				}
				linked[m.ID] = h
			} else if h.created && m.Address != "" && (m.Address != h.address || (!h.hostCheck && m.Running)) {
				if err := s.readdress(ctx, tx, h, m, now); err != nil {
					return err
				}
				ch.Readdr = append(ch.Readdr, h.name)
			}
			if m.Running && !h.ran {
				if _, err := tx.ExecContext(ctx, `UPDATE hosts SET proxmox_ran = 1 WHERE id = ?`, h.id); err != nil {
					return fmt.Errorf("inventory: %s ran: %w", h.name, err)
				}
				h.ran = true
			}
			hostOf[m.ID] = h
		}
		// Each guest depends on its node's host.
		graph, err := hostDeps(ctx, tx)
		if err != nil {
			return err
		}
		for _, m := range ordered {
			if m.IsNode() {
				continue
			}
			h, node := hostOf[m.ID], hostOf[m.Node]
			if node == nil || (h.parent.Valid && h.parent.String == node.name && slices.Contains(h.deps, node.name)) {
				continue
			}
			deps := slices.Clone(h.deps)
			old := ""
			if h.parent.Valid && h.parent.String != node.name {
				old = h.parent.String
				deps = slices.DeleteFunc(deps, func(d string) bool { return d == old })
			}
			if !slices.Contains(deps, node.name) {
				deps = append(deps, node.name)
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
			if _, err := tx.ExecContext(ctx, `UPDATE hosts SET depends_on = ?, proxmox_parent = ?,
				version = version + ?, updated_at = CASE WHEN ? = 1 THEN ? ELSE updated_at END WHERE id = ?`,
				string(raw), node.name, bump, bump, now, h.id); err != nil {
				return fmt.Errorf("inventory: %s depends on its node: %w", h.name, err)
			}
			if old != "" {
				ch.Moved = append(ch.Moved, fmt.Sprintf("%s: %s → %s", h.name, old, node.name))
			}
			h.deps, h.parent = deps, sql.NullString{String: node.name, Valid: true}
		}
		// What left the cluster.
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
					return fmt.Errorf("inventory: %s: %w", h.name, err)
				}
				if _, err := s.DeleteHostTx(ctx, tx, h.name, version); err != nil {
					return fmt.Errorf("inventory: remove %s: %w", h.name, err)
				}
				ch.Removed = append(ch.Removed, h.name)
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE hosts SET proxmox_cluster_id = NULL, proxmox_id = NULL,
				proxmox_created = 0, proxmox_parent = NULL, proxmox_ran = 0 WHERE id = ?`, h.id); err != nil {
				return fmt.Errorf("inventory: unlink %s: %w", h.name, err)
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
		return nil
	}()
	return ch, err
}

// adoptable returns the host to adopt: the one with the member's name, else the one with its
// address, when no cluster reads it already.
func adoptable(hosts []*pveHost, sameName *pveHost, address string) *pveHost {
	free := func(h *pveHost) bool { return h != nil && !h.pveID.Valid }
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

// createPveHost creates the host of a member. Running with an address, it gets a ping check, which
// decides its state; otherwise its state comes from the cluster (a guest stopped on purpose is not
// down), and without an address its address field holds its name.
func (s *Store) createPveHost(ctx context.Context, tx *sql.Tx, clusterID int64, name string, m ProxmoxMember) (*pveHost, error) {
	addr := m.Address
	if addr == "" {
		addr = name
	}
	ping := m.Address != "" && m.Running
	h := Host{Name: name, Address: addr, Labels: map[string]string{}, DependsOn: []string{}}
	if err := s.createSourceHostTx(ctx, tx, h, ping); err != nil {
		return nil, fmt.Errorf("inventory: create %s for %s: %w", name, m.ID, err)
	}
	res := &pveHost{name: name, address: addr, deps: []string{}, hostCheck: ping, created: true,
		clusterID: sql.NullInt64{Int64: clusterID, Valid: true}, pveID: sql.NullString{String: m.ID, Valid: true}}
	if err := tx.QueryRowContext(ctx, `UPDATE hosts SET proxmox_cluster_id = ?, proxmox_id = ?, proxmox_created = 1
		WHERE name = ? RETURNING id`, clusterID, m.ID, name).Scan(&res.id); err != nil {
		return nil, fmt.Errorf("inventory: link %s: %w", name, err)
	}
	return res, nil
}

// readdress gives a host the reader created its guest's new address, and a ping check when it had
// none and the guest runs.
func (s *Store) readdress(ctx context.Context, tx *sql.Tx, h *pveHost, m ProxmoxMember, now string) error {
	addr := m.Address
	if addr != h.address {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET address = ?, version = version + 1, updated_at = ? WHERE id = ?`,
			addr, now, h.id); err != nil {
			return fmt.Errorf("inventory: address of %s: %w", h.name, err)
		}
		h.address = addr
	}
	if h.hostCheck || !m.Running {
		return nil
	}
	c := DefaultPing(h.name)
	id, err := s.insertCheck(ctx, tx, &c, sql.NullInt64{Int64: h.id, Valid: true}, addr, "")
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET host_check_id = ? WHERE id = ?`, id, h.id); err != nil {
		return fmt.Errorf("inventory: ping of %s: %w", h.name, err)
	}
	h.hostCheck = true
	return nil
}

func loadPveHosts(ctx context.Context, tx *sql.Tx) ([]*pveHost, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, name, address, depends_on, host_check_id IS NOT NULL,
		proxmox_cluster_id, proxmox_id, proxmox_created, proxmox_parent, proxmox_ran, stopped_normal,
		coolify_instance_id IS NOT NULL OR plugin_id IS NOT NULL FROM hosts ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*pveHost
	for rows.Next() {
		h := &pveHost{}
		var deps string
		if err := rows.Scan(&h.id, &h.name, &h.address, &deps, &h.hostCheck, &h.clusterID, &h.pveID, &h.created, &h.parent, &h.ran, &h.stoppedOK, &h.otherLink); err != nil {
			return nil, fmt.Errorf("inventory: hosts: %w", err)
		}
		if err := json.Unmarshal([]byte(deps), &h.deps); err != nil {
			return nil, fmt.Errorf("inventory: host %s depends_on: %w", h.name, err)
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ProxmoxHosts maps each linked host's member id to its name, by cluster: what the reader labels
// series with.
func (s *Store) ProxmoxHosts(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT p.name, h.proxmox_id, h.name FROM hosts h
		JOIN proxmox_clusters p ON p.id = h.proxmox_cluster_id WHERE h.proxmox_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("inventory: proxmox hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]string{}
	for rows.Next() {
		var cluster, id, name string
		if err := rows.Scan(&cluster, &id, &name); err != nil {
			return nil, err
		}
		if out[cluster] == nil {
			out[cluster] = map[string]string{}
		}
		out[cluster][id] = name
	}
	return out, rows.Err()
}
