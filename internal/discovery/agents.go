// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// Who scans a range (spec 070).
const (
	ScanFromServer = "server"
	ScanFromAgent  = "agent"
)

// Reasons a scan was skipped or an agent is not offered, as shown on the range (codes the UI words).
const (
	SkipAgentOffline = "agent_offline" // no open connection when the scan was due or asked for
	SkipAgentTooOld  = "agent_too_old" // the agent never announced it can scan
	SkipAgentRemoved = "agent_removed" // the host of the range's agent was removed
	// SkipAgentNoExclusions: an address of the range is excluded and the agent, too old to know the
	// list, would probe it (spec 106).
	SkipAgentNoExclusions = "agent_exclusions_unknown"
)

// AgentOption is an agent that could scan a range: its host has an address inside it. Eligible is
// false, with a reason, for one that cannot (too old to know the job).
type AgentOption struct {
	Host     string `json:"host"`
	Address  string `json:"address"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason,omitempty" i18n:"code"`
}

// AgentOptions lists the agents whose host has an address inside prefix, by host name. An agent
// whose host is elsewhere is not listed at all.
func (s *Store) AgentOptions(ctx context.Context, prefix netip.Prefix) ([]AgentOption, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT h.name, h.address, a.can_scan FROM agents a JOIN hosts h ON h.id = a.host_id ORDER BY h.name`)
	if err != nil {
		return nil, fmt.Errorf("discovery: agents: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []AgentOption{}
	for rows.Next() {
		var o AgentOption
		var can bool
		if err := rows.Scan(&o.Host, &o.Address, &can); err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(strings.TrimSpace(o.Address)); err != nil || !prefix.Contains(ip) {
			continue
		}
		if o.Eligible = can; !can {
			o.Reason = SkipAgentTooOld
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// resolveAgent settles who scans r and returns the agent's host id for the row (nil for the server).
// id is the range's own, 0 when it is new. An agent is accepted when its host has an address inside
// the range and its agent announced it can scan; a range left as it was (the same agent, the same
// CIDR) is not asked again, so renaming a range whose agent has changed address is possible.
func resolveAgent(ctx context.Context, tx *sql.Tx, r *Range, id int64) (any, error) {
	switch r.ScanFrom {
	case "", ScanFromServer:
		r.ScanFrom, r.Agent = ScanFromServer, ""
		return nil, nil
	case ScanFromAgent:
	default:
		return nil, &FieldError{Field: "scan_from", Code: "invalid_choice", Params: map[string]any{"field": "scan_from", "allowed": "server, agent"}}
	}
	var oldHost sql.NullInt64
	var oldCIDR, oldFrom string
	if id != 0 {
		_ = tx.QueryRowContext(ctx, `SELECT agent_host_id, cidr, scan_from FROM discovery_ranges WHERE id = ?`, id).Scan(&oldHost, &oldCIDR, &oldFrom)
	}
	if r.Agent == "" {
		if id != 0 && oldFrom == ScanFromAgent && !oldHost.Valid { // its host was removed: still nobody's
			return nil, nil
		}
		return nil, &FieldError{Field: "agent", Code: "discovery_agent_required"}
	}
	var hid int64
	var address string
	var can bool
	err := tx.QueryRowContext(ctx, `SELECT h.id, h.address, a.can_scan FROM hosts h JOIN agents a ON a.host_id = h.id WHERE h.name = ?`, r.Agent).Scan(&hid, &address, &can)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &FieldError{Field: "agent", Code: "discovery_agent_unknown"}
	}
	if err != nil {
		return nil, fmt.Errorf("discovery: agent: %w", err)
	}
	if oldHost.Valid && oldHost.Int64 == hid && oldCIDR == r.CIDR {
		return hid, nil
	}
	prefix, perr := ParseCIDR(r.CIDR)
	ip, aerr := netip.ParseAddr(strings.TrimSpace(address))
	if perr != nil || aerr != nil || !prefix.Contains(ip) {
		return nil, &FieldError{Field: "agent", Code: "discovery_agent_outside"}
	}
	if !can {
		return nil, &FieldError{Field: "agent", Code: "discovery_agent_too_old"}
	}
	return hid, nil
}

// RecordSkip stores that a scan of the range was skipped, when and why. It counts as an attempt for
// the schedule: the next try is one interval later, not at the next tick.
func (s *Store) RecordSkip(ctx context.Context, id int64, at time.Time, reason string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE discovery_ranges SET last_skip_at = ?, last_skip_reason = ? WHERE id = ?`, db.FormatTime(at), reason, id)
		return err
	})
}

// AgentHostID is the id of the host whose agent scans the range, or 0.
func (s *Store) agentHostID(ctx context.Context, id int64) int64 {
	var hid sql.NullInt64
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT agent_host_id FROM discovery_ranges WHERE id = ?`, id).Scan(&hid)
	return hid.Int64
}

// UpsertFromAgent stores what an agent's scan found, as Upsert does, and records which agent scanned
// each device. The devices come as the agent reported them: the MAC is the one from the agent's own
// neighbor table.
func (s *Store) UpsertFromAgent(ctx context.Context, rangeID, hostID int64, within netip.Prefix, devices []agentproto.ScanDevice) (int, error) {
	found := make([]Found, 0, len(devices))
	for _, d := range devices {
		ip, err := netip.ParseAddr(d.Address)
		if err != nil || !within.Contains(ip) {
			continue // the agent is trusted with what it saw, not with an address outside the range it was asked to scan
		}
		ports := d.Ports
		if ports == nil {
			ports = []int{}
		}
		found = append(found, Found{Address: ip, Names: d.Names, MAC: d.MAC, Ports: ports, Pingable: d.Pingable})
	}
	return s.upsert(ctx, rangeID, found, hostID)
}
