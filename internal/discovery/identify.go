// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Limits of what a person writes on a device.
const (
	maxVendorText = 100
	maxNameText   = 255
)

// DeviceEdit is what an administrator wrote on a device. A nil field is left alone; an empty text
// clears the edit, which gives the field back to the registry and the guesses.
type DeviceEdit struct {
	Vendor *string
	Name   *string
	Type   *string
}

// Edit stores what a person wrote on a device and returns the fields it changed. What is written
// here is never touched by a scan, and wins over the registry and the guesses. An edit also counts
// as opening the device: it is no longer highlighted as new.
func (s *Store) Edit(ctx context.Context, id int64, e DeviceEdit) ([]string, error) {
	type col struct {
		field, column string
		value         *string
		max           int
	}
	cols := []col{{"vendor", "vendor_edit", e.Vendor, maxVendorText}, {"name", "name_edit", e.Name, maxNameText}, {"type", "type_edit", e.Type, 0}}
	var changed []string
	for i := range cols {
		c := &cols[i]
		if c.value == nil {
			continue
		}
		v := strings.TrimSpace(*c.value)
		c.value = &v
		switch {
		case c.field == "type" && v != "" && !ValidType(v):
			return nil, &FieldError{Field: "type", Code: "invalid_choice", Params: map[string]any{"field": "type", "allowed": strings.Join(DeviceTypes, ", ")}}
		case c.max > 0 && len([]rune(v)) > c.max:
			return nil, &FieldError{Field: c.field, Code: "discovery_invalid_text", Params: map[string]any{"max": c.max}}
		}
	}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		changed = changed[:0]
		var old [3]string
		if err := tx.QueryRowContext(ctx, `SELECT vendor_edit, name_edit, type_edit FROM discovery_devices WHERE id = ?`, id).Scan(&old[0], &old[1], &old[2]); err != nil {
			return ErrNotFound
		}
		for i, c := range cols {
			if c.value == nil || *c.value == old[i] {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET `+c.column+` = ? WHERE id = ?`, *c.value, id); err != nil {
				return fmt.Errorf("discovery: edit device: %w", err)
			}
			changed = append(changed, c.field)
		}
		_, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET fresh = 0 WHERE id = ?`, id)
		return err
	})
	return changed, err
}

// MarkSeen clears the *new* highlight of a device: someone opened it.
func (s *Store) MarkSeen(ctx context.Context, id int64) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET fresh = 0 WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `UPDATE discovery_devices SET fresh = 0 WHERE `+foldedInto, id, id)
		return err
	})
}

// NewDevices lists the devices that were new since a time, newest first: the second kind of entry
// of the overview's timeline. They stay in the list whether or not someone has opened them.
func (s *Store) NewDevices(ctx context.Context, since time.Time) ([]Device, error) {
	all, err := s.listDevices(ctx, ShowAll, false) // every row that was new, folded or not
	if err != nil {
		return nil, err
	}
	out := []Device{}
	for _, d := range all {
		if d.NewAt != nil && !d.NewAt.Before(since) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Device) int { return b.NewAt.Compare(*a.NewAt) })
	return out, nil
}

// maxIPv6 bounds the IPv6 addresses kept on a device (privacy addresses come and go).
const maxIPv6 = 8

// SeenSince is whether a device at ip was seen by a probe at or after since: a neighbor that a scan
// has just resolved needs no probe of its own.
func (s *Store) SeenSince(ctx context.Context, ip netip.Addr, since time.Time) bool {
	var one int
	err := s.DB.Read().QueryRowContext(ctx, `SELECT 1 FROM discovery_devices WHERE address = ? AND last_seen >= ?`,
		ip.String(), db.FormatTime(since)).Scan(&one)
	return err == nil
}

// AttachIPv6 gives each device the IPv6 addresses of the neighbor table that carry its MAC. An
// address with no device of that MAC is not listed: ranges are IPv4 (ADR-0018), so nothing ties it
// to one.
func (s *Store) AttachIPv6(ctx context.Context, byMAC map[string][]netip.Addr) error {
	if len(byMAC) == 0 {
		return nil
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id, mac, ipv6 FROM discovery_devices WHERE mac <> ''`)
		if err != nil {
			return err
		}
		type change struct {
			id   int64
			list string
		}
		var changes []change
		for rows.Next() {
			var id int64
			var mac, cur string
			if err := rows.Scan(&id, &mac, &cur); err != nil {
				_ = rows.Close()
				return err
			}
			addrs := byMAC[mac]
			if len(addrs) == 0 {
				continue
			}
			list := make([]string, 0, len(addrs))
			for _, a := range addrs {
				list = append(list, a.String())
			}
			slices.Sort(list)
			list = slices.Compact(list)
			if len(list) > maxIPv6 {
				list = list[:maxIPv6]
			}
			b, _ := json.Marshal(list)
			if string(b) != cur {
				changes = append(changes, change{id, string(b)})
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for _, c := range changes {
			if _, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET ipv6 = ? WHERE id = ?`, c.list, c.id); err != nil {
				return err
			}
		}
		return nil
	})
}
