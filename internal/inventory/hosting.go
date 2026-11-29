// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"fmt"
)

// maxHosting bounds the walk up the chain of what runs on what, so a malformed chain cannot loop.
const maxHosting = 16

// HostedOn returns the machines a host runs on, nearest first: its node, then the node's own host
// when that is itself a guest, and so on up to the physical machine (spec 013, FR-005). It is empty
// for a host that runs on nothing Epiak knows. The link is the one the Proxmox VE reader keeps in
// hosts.proxmox_parent, and the Coolify reader's in hosts.coolify_parent (spec 012).
func (s *Store) HostedOn(ctx context.Context, name string) ([]string, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT name, COALESCE(proxmox_parent, coolify_parent, plugin_parent) FROM hosts
		WHERE proxmox_parent IS NOT NULL OR coolify_parent IS NOT NULL OR plugin_parent IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("inventory: hosted on: %w", err)
	}
	defer func() { _ = rows.Close() }()
	parents := map[string]string{}
	for rows.Next() {
		var child string
		var parent sql.NullString
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, fmt.Errorf("inventory: hosted on: %w", err)
		}
		parents[child] = parent.String
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("inventory: hosted on: %w", err)
	}
	return hostingChain(parents, name), nil
}

// hostingChain follows parents from name, nearest first, stopping at a host with no parent, at one
// already seen (a cycle) or at maxHosting.
func hostingChain(parents map[string]string, name string) []string {
	var out []string
	seen := map[string]bool{name: true}
	for cur := name; len(out) < maxHosting; {
		p, ok := parents[cur]
		if !ok || p == "" || seen[p] {
			break
		}
		out = append(out, p)
		seen[p] = true
		cur = p
	}
	return out
}
