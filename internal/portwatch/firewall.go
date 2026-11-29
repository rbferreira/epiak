// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package portwatch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
)

// cleanFirewall keeps of a report only what a firewall report holds: known services in known
// states, and files named like the ones the agent reads, each with a hash of 16 hexadecimal digits
// and a plausible count. The agent filters this too; the server does not trust that.
func cleanFirewall(r *agentproto.FirewallReport) *agentproto.FirewallReport {
	out := &agentproto.FirewallReport{Version: r.Version, At: r.At, Services: []agentproto.FirewallService{}, Files: []agentproto.FirewallFile{},
		Systemd: r.Systemd}
	names := []string{agentproto.FirewallUFW, agentproto.FirewallNFT, agentproto.FirewallFirewalD, agentproto.FirewallPVE,
		agentproto.FirewallIPTables, agentproto.FirewallIP6Tables}
	states := []string{agentproto.ServiceActive, agentproto.ServiceInactive, agentproto.ServiceFailed}
	seen := map[string]bool{}
	for _, s := range r.Services {
		if slices.Contains(names, s.Name) && slices.Contains(states, s.State) && !seen[s.Name] {
			seen[s.Name] = true
			out.Services = append(out.Services, s)
		}
	}
	paths := map[string]bool{}
	for _, f := range r.Files {
		if len(out.Files) == agentproto.MaxFirewallFiles {
			break
		}
		if !strings.HasPrefix(f.Path, "/etc/") || !validPath(f.Path) || paths[f.Path] || len(f.Hash) != 16 || !isHex(f.Hash) ||
			f.Rules < 0 || f.Rules > 1_000_000 {
			continue
		}
		paths[f.Path] = true
		out.Files = append(out.Files, f)
	}
	for _, d := range r.Truncated {
		if len(out.Truncated) == maxTruncatedDirs {
			break
		}
		if validPath(d) && !slices.Contains(out.Truncated, d) {
			out.Truncated = append(out.Truncated, d)
		}
	}
	return out
}

// maxTruncatedDirs bounds the directories a report says it cut: the agent reads fewer than this.
const maxTruncatedDirs = 16

func validPath(p string) bool {
	return strings.HasPrefix(p, "/etc") && len(p) <= 128 && !strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f })
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// SaveFirewall takes a host's firewall report and says what changed: the first report of a host is
// a silent baseline; later, a firewall service that stopped is firewall_disabled and one that came
// back firewall_enabled, a configuration file that is gone or has fewer rules is firewall_weakened,
// and any other change is firewall_changed. A change makes the host's ports worth checking again,
// since a rule may have opened or closed one (not the accepted ones: those are never tried).
//
// A weakening keeps the files of the report before it; when a later report has every one of them
// back with at least as many rules, the protection is no longer reduced, whatever the day's window
// says (a configuration directory that went for a moment and came back, a rule removed and put
// back).
func (s *Store) SaveFirewall(ctx context.Context, host string, r *agentproto.FirewallReport) error {
	if r == nil || r.Version != agentproto.PortReportVersion {
		return nil
	}
	now := s.Clock.Now()
	nowS := db.FormatTime(now)
	var evs []agentproto.HostEvent
	var changed bool
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		evs, changed = nil, false // the closure runs once, but must not carry anything over if it ever ran again
		cur := cleanFirewall(r)
		id, err := hostID(ctx, tx, host)
		if err != nil {
			return err
		}
		var raw, reason, from string
		var weakAt sql.NullString
		var once bool
		err = tx.QueryRowContext(ctx, `SELECT report, protected_once, weakened_at, weakened_reason, weakened_from FROM host_firewall WHERE host_id = ?`,
			id).Scan(&raw, &once, &weakAt, &reason, &from)
		var prev *agentproto.FirewallReport
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			var p agentproto.FirewallReport
			if json.Unmarshal([]byte(raw), &p) == nil {
				prev = &p
			}
		}
		if prev != nil {
			keepRemoved(prev, cur)
		}
		active, known := Protecting(cur)
		once = once || known && active
		body, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		if prev == nil { // the baseline: nothing to compare with, nothing to say
			_, err := tx.ExecContext(ctx, `INSERT INTO host_firewall (host_id, report, received_at, protected_once) VALUES (?, ?, ?, ?)`,
				id, string(body), nowS, once)
			return err
		}
		ev := diffFirewall(prev, cur, now)
		evs = ev.events
		changed = ev.changed
		weakening := false
		if weakAt.Valid && reason != "" {
			if t, err := db.ParseTime(weakAt.String); err == nil && now.Sub(t) < ReducedFor {
				weakening = true
			}
		}
		switch {
		case ev.weakenedReason != "":
			if !weakening || from == "" { // what it had before it lost anything
				b, err := json.Marshal(prev.Files)
				if err != nil {
					return err
				}
				from = string(b)
			}
			weakAt, reason = sql.NullString{String: nowS, Valid: true}, ev.weakenedReason
		case weakening && recovered(from, cur):
			weakAt, reason, from = sql.NullString{}, "", ""
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_firewall SET report = ?, received_at = ?, protected_once = ?,
			changed_at = CASE WHEN ? THEN ? ELSE changed_at END,
			plain_changed_at = CASE WHEN ? THEN ? ELSE plain_changed_at END,
			weakened_at = ?, weakened_reason = ?, weakened_from = ? WHERE host_id = ?`,
			string(body), nowS, once, changed, nowS, ev.plain, nowS, weakAt, reason, from, id); err != nil {
			return err
		}
		if changed {
			if _, err := tx.ExecContext(ctx, `UPDATE host_listeners SET recheck = 1 WHERE host_id = ? AND proto = 'tcp' AND scope != 'loopback'
				AND ephemeral = 0 AND reachable != 'unknown' AND NOT EXISTS (SELECT 1 FROM host_accepted_ports a
				WHERE a.host_id = host_listeners.host_id AND a.proto = host_listeners.proto AND a.port = host_listeners.port)`, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.record(ctx, host, evs); err != nil {
		return err
	}
	if changed {
		s.wake()
	}
	return nil
}

// keepRemoved keeps in cur, as stopped, a firewall service of prev that systemd no longer has (its
// package was removed), while no other service protects the host: removing the firewall is
// stopping it, not "no firewall known". An agent that does not say systemd answered for every
// service (Systemd) leaves a missing service unknown.
func keepRemoved(prev, cur *agentproto.FirewallReport) {
	if !cur.Systemd {
		return
	}
	if active, _ := Protecting(cur); active {
		return
	}
	for _, p := range prev.Services {
		if !slices.ContainsFunc(cur.Services, func(c agentproto.FirewallService) bool { return c.Name == p.Name }) {
			cur.Services = append(cur.Services, agentproto.FirewallService{Name: p.Name, State: agentproto.ServiceInactive})
		}
	}
}

// recovered says whether cur has every file of from (the files before a weakening, JSON) back with
// at least as many rules. A file missing from a directory the agent did not list in full, or a
// guest's Proxmox file that went with its guest, does not hold it back.
func recovered(from string, cur *agentproto.FirewallReport) bool {
	var before []agentproto.FirewallFile
	if json.Unmarshal([]byte(from), &before) != nil {
		return false
	}
	after := map[string]agentproto.FirewallFile{}
	for _, f := range cur.Files {
		after[f.Path] = f
	}
	for _, f := range before {
		g, ok := after[f.Path]
		switch {
		case !ok && (cutDir(cur, f.Path) || guestFile(f.Path)):
		case !ok, g.Rules < f.Rules:
			return false
		}
	}
	return true
}

// cutDir says whether a report did not list every file of path's directory.
func cutDir(r *agentproto.FirewallReport, p string) bool {
	return slices.Contains(r.Truncated, path.Dir(p))
}

// guestFile is a Proxmox guest's firewall file: it goes when the guest is removed, which takes
// nothing from the host's protection.
func guestFile(p string) bool {
	return strings.HasPrefix(p, pveFirewallDir+"/") && p != pveFirewallDir+"/cluster.fw"
}

const pveFirewallDir = "/etc/pve/firewall"

type fwDiff struct {
	events         []agentproto.HostEvent
	changed        bool   // anything differs
	plain          bool   // and nothing said more than "changed"
	weakenedReason string // rules_removed or file_gone, when the change lost protection
}

// diffFirewall compares two reports. It never looks at what a file says, only at hashes and counts.
// A file of a directory either report did not list in full is never "gone" nor "fewer rules": the
// cut, not the host, may have moved it out of the list.
func diffFirewall(prev, cur *agentproto.FirewallReport, now time.Time) fwDiff {
	var d fwDiff
	add := func(kind, about string, detail map[string]string) {
		d.events = append(d.events, agentproto.HostEvent{Key: eventKey(kind, about, now), At: now, Kind: kind, Detail: detail})
	}
	was, wasKnown := Protecting(prev)
	is, isKnown := Protecting(cur)
	switch {
	case wasKnown && isKnown && was && !is:
		add(agentproto.EventFirewallDisabled, "", nil)
	case wasKnown && isKnown && !was && is:
		add(agentproto.EventFirewallEnabled, "", nil)
	}
	before := map[string]agentproto.FirewallFile{}
	for _, f := range prev.Files {
		before[f.Path] = f
	}
	after := map[string]agentproto.FirewallFile{}
	for _, f := range cur.Files {
		after[f.Path] = f
	}
	var differ []string
	for _, f := range prev.Files {
		g, ok := after[f.Path]
		cut := cutDir(prev, f.Path) || cutDir(cur, f.Path)
		switch {
		case !ok && (cut || guestFile(f.Path)):
			differ = append(differ, f.Path)
		case !ok:
			d.weakenedReason = ReasonFileGone
			add(agentproto.EventFirewallWeakened, f.Path, map[string]string{"reason": ReasonFileGone, "file": f.Path})
		case g.Rules < f.Rules && !cut:
			if d.weakenedReason == "" {
				d.weakenedReason = ReasonRulesRemoved
			}
			add(agentproto.EventFirewallWeakened, f.Path, map[string]string{"reason": ReasonRulesRemoved, "file": f.Path,
				"from": fmt.Sprint(f.Rules), "to": fmt.Sprint(g.Rules)})
		case g.Hash != f.Hash || g.Rules != f.Rules:
			differ = append(differ, f.Path)
		}
	}
	for _, f := range cur.Files {
		if _, ok := before[f.Path]; !ok {
			differ = append(differ, f.Path)
		}
	}
	// A service that stopped or started is already said; a file that only changed (a rule added, a
	// service switched) is said when nothing more specific was.
	if len(d.events) == 0 && len(differ) > 0 {
		add(agentproto.EventFirewallChanged, "", map[string]string{"files": fmt.Sprint(len(differ))})
		d.plain = true
	}
	d.changed = len(d.events) > 0 || len(differ) > 0 || serviceStates(prev) != serviceStates(cur)
	return d
}

// eventKey is an event's key: its kind, what it is about (a file, by a short hash of its path,
// since a key holds only a few characters) and its second.
func eventKey(kind, about string, at time.Time) string {
	if about == "" {
		return fmt.Sprintf("%s:%d", kind, at.Unix())
	}
	sum := sha256.Sum256([]byte(about))
	return fmt.Sprintf("%s:%s:%d", kind, hex.EncodeToString(sum[:4]), at.Unix())
}

func serviceStates(r *agentproto.FirewallReport) string {
	var b strings.Builder
	for _, s := range r.Services {
		on := "-"
		if s.Enabled != nil && *s.Enabled {
			on = "+"
		}
		b.WriteString(s.Name + "=" + s.State + on + ";")
	}
	return b.String()
}
