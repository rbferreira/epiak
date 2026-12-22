// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/netscan"
)

// Settings are the server-wide choices of discovery.
type Settings struct {
	Pace       string `json:"pace"`
	PortList   string `json:"port_list"`
	ExtraPorts []int  `json:"extra_ports"`
	Version    int64  `json:"version"`
	// OUIEnabled downloads the IEEE vendor registry (off by default); PassiveEnabled listens to the
	// kernel's neighbor notifications (off by default, Linux only).
	OUIEnabled     bool `json:"oui_enabled"`
	PassiveEnabled bool `json:"passive_enabled"`
	// How the last vendor download went. Written by the downloader, not by a settings change.
	OUIUpdatedAt *time.Time `json:"-"`
	OUIEntries   int        `json:"-"`
	OUIError     string     `json:"-"`
	OUIErrorAt   *time.Time `json:"-"`
}

// Range is a registered range.
type Range struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	CIDR            string     `json:"cidr"`
	ScheduleEnabled bool       `json:"schedule_enabled"`
	IntervalS       int64      `json:"interval_s"`
	Version         int64      `json:"version"`
	Addresses       int        `json:"addresses"`
	LastScanAt      *time.Time `json:"last_scan_at"`
	LastScanFound   *int       `json:"last_scan_found"`
	LastScanS       *int64     `json:"last_scan_s"`
	LastScanError   string     `json:"last_scan_error,omitempty" i18n:"external"`
	// Spec 106: how many of its addresses are never scanned now, and how many the last scan left out.
	Excluded        int `json:"excluded"`
	LastScanSkipped int `json:"last_scan_skipped"`
	// Spec 070: who scans the range. ScanFrom is "server" or "agent"; Agent is the host whose agent scans
	// it (empty when its host was removed). A scan skipped because the agent was away is shown with
	// its time and a code ("agent_offline", "agent_too_old", "agent_removed").
	ScanFrom       string     `json:"scan_from"`
	Agent          string     `json:"agent,omitempty"`
	LastSkipAt     *time.Time `json:"last_skip_at"`
	LastSkipReason string     `json:"last_skip_reason,omitempty" i18n:"code"`
	UpdatedAt      time.Time  `json:"-"`
}

// Schedule bounds, in seconds, and the default.
const (
	MinIntervalS     = 600
	MaxIntervalS     = 7 * 24 * 3600
	DefaultIntervalS = 3600
)

// Device states.
const (
	StateNew     = ""
	StateKnown   = "known"
	StateIgnored = "ignored"
)

// ExpireAfter is how long a device unseen stays in the list.
const ExpireAfter = 90 * 24 * time.Hour

// Device is something a scan found.
type Device struct {
	ID         int64      `json:"id"`
	Address    string     `json:"address"`
	RangeID    *int64     `json:"range_id"`
	Range      string     `json:"range,omitempty"`
	Names      []string   `json:"names"`
	MAC        string     `json:"mac,omitempty"`
	Ports      []int      `json:"ports"`
	Pingable   bool       `json:"pingable"`
	FirstSeen  time.Time  `json:"first_seen"`
	LastSeen   time.Time  `json:"last_seen"`
	State      string     `json:"state"`
	Host       string     `json:"host,omitempty"` // the host monitoring it: the one made from it, or one with its address
	Suggestion Suggestion `json:"suggested"`

	// Identification (spec 066). Name, Vendor and Type are what the screen shows: what a person
	// wrote (Edited says which), else the registry and the guesses. Type and OS are hints.
	Name         string     `json:"name,omitempty"`
	Vendor       string     `json:"vendor,omitempty"`
	VendorSource string     `json:"vendor_source,omitempty"` // "edited", "ieee" or empty
	Type         string     `json:"type"`
	OS           string     `json:"os,omitempty"`
	Edited       []string   `json:"edited"` // of vendor, name, type: the ones a person wrote
	New          bool       `json:"new"`    // never seen before and not yet opened or marked
	NewAt        *time.Time `json:"new_at,omitempty"`
	Rule         string     `json:"rule,omitempty"` // the rule that made its host
	IPv6         []string   `json:"ipv6"`

	// ScannedBy is the host whose agent scanned the device last (spec 070); empty for the server.
	ScannedBy string `json:"scanned_by,omitempty"`

	// Spec 077. Exposed names its services worth a look (clear-text remote access, unexpected SMB).
	// Previous are the addresses it had before, folded into this row (one device, one row); SameMAC
	// the other addresses answering with its MAC now.
	Exposed  []string   `json:"exposed"`
	Previous []Previous `json:"previous"`
	SameMAC  []string   `json:"same_mac"`

	cidr string // its range's, for the gateway guess
}

// Previous is an address a device had before, and when it was last seen there.
type Previous struct {
	Address  string    `json:"address"`
	LastSeen time.Time `json:"last_seen"`
}

// Store reads and writes discovery's tables.
type Store struct {
	DB    *db.DB
	Clock clock.Clock

	oui atomic.Pointer[OUI]

	exclMu      sync.Mutex
	excl        *netscan.Exclusions // the list as it is now (see currentExclusions)
	exclChanged chan struct{}
}

// SetOUI loads the vendor registry the devices are read with; nil unloads it (the setting is off).
func (s *Store) SetOUI(o *OUI) { s.oui.Store(o) }

// OUITable is the registry loaded now, or nil.
func (s *Store) OUITable() *OUI { return s.oui.Load() }

// ValidateSettings checks s.
func ValidateSettings(s *Settings) error {
	if _, ok := PaceByName(s.Pace); !ok {
		return &FieldError{Field: "pace", Code: "invalid_choice", Params: map[string]any{"field": "pace", "allowed": "quiet, normal, fast"}}
	}
	if s.PortList != ListShort && s.PortList != ListLong {
		return &FieldError{Field: "port_list", Code: "invalid_choice", Params: map[string]any{"field": "port_list", "allowed": "short, long"}}
	}
	if len(s.ExtraPorts) > MaxExtraPorts {
		return &FieldError{Field: "extra_ports", Code: "discovery_too_many_ports", Params: map[string]any{"max": MaxExtraPorts}}
	}
	seen := map[int]bool{}
	out := []int{}
	for _, p := range s.ExtraPorts {
		if p < 1 || p > 65535 {
			return &FieldError{Field: "extra_ports", Code: "out_of_range", Params: map[string]any{"min": 1, "max": 65535}}
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Ints(out)
	s.ExtraPorts = out
	return nil
}

// recordOUI stores how the last vendor download went: a success (the entries, no error) or the error
// and when it happened. It does not change the settings' version.
func (s *Store) recordOUI(ctx context.Context, at time.Time, entries int, errText string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if errText == "" {
			_, err := tx.ExecContext(ctx, `UPDATE discovery_settings SET oui_updated_at = ?, oui_entries = ?, oui_error = '', oui_error_at = '' WHERE id = 1`,
				db.FormatTime(at), entries)
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE discovery_settings SET oui_error = ?, oui_error_at = ? WHERE id = 1`, errText, db.FormatTime(at))
		return err
	})
}

// GetSettings returns the settings.
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	var out Settings
	var extra, updated, errAt string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT pace, port_list, extra_ports, version, oui_enabled, passive_enabled,
		oui_updated_at, oui_entries, oui_error, oui_error_at FROM discovery_settings WHERE id = 1`).
		Scan(&out.Pace, &out.PortList, &extra, &out.Version, &out.OUIEnabled, &out.PassiveEnabled, &updated, &out.OUIEntries, &out.OUIError, &errAt)
	if err != nil {
		return Settings{}, fmt.Errorf("discovery: settings: %w", err)
	}
	out.ExtraPorts = []int{}
	_ = json.Unmarshal([]byte(extra), &out.ExtraPorts)
	if t, err := db.ParseTime(updated); err == nil {
		out.OUIUpdatedAt = &t
	}
	if t, err := db.ParseTime(errAt); err == nil {
		out.OUIErrorAt = &t
	}
	return out, nil
}

// PutSettings replaces the settings; version is the one the caller read.
func (s *Store) PutSettings(ctx context.Context, in Settings, version int64, by string) (Settings, error) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.PutSettingsTx(ctx, tx, in, version, by) })
	if err != nil {
		return Settings{}, err
	}
	return s.GetSettings(ctx)
}

// PutSettingsTx is PutSettings inside the caller's transaction.
func (s *Store) PutSettingsTx(ctx context.Context, tx *sql.Tx, in Settings, version int64, by string) error {
	if err := ValidateSettings(&in); err != nil {
		return err
	}
	extra, _ := json.Marshal(in.ExtraPorts)
	res, err := tx.ExecContext(ctx, `UPDATE discovery_settings SET pace = ?, port_list = ?, extra_ports = ?, oui_enabled = ?, passive_enabled = ?,
		version = version + 1, updated_at = ?, updated_by = ? WHERE id = 1 AND version = ?`,
		in.Pace, in.PortList, string(extra), in.OUIEnabled, in.PassiveEnabled, db.FormatTime(s.Clock.Now()), by, version)
	if err != nil {
		return fmt.Errorf("discovery: settings: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

const rangeColumns = `id, name, cidr, schedule_enabled, interval_s, version, updated_at, last_scan_at, last_scan_found, last_scan_s, last_scan_error,
	scan_from, COALESCE((SELECT name FROM hosts WHERE id = agent_host_id), ''), last_skip_at, last_skip_reason, last_scan_skipped`

func scanRange(row interface{ Scan(...any) error }) (Range, error) {
	var r Range
	var updated string
	var last, lastErr sql.NullString
	var found, secs sql.NullInt64
	var skipAt string
	if err := row.Scan(&r.ID, &r.Name, &r.CIDR, &r.ScheduleEnabled, &r.IntervalS, &r.Version, &updated, &last, &found, &secs, &lastErr,
		&r.ScanFrom, &r.Agent, &skipAt, &r.LastSkipReason, &r.LastScanSkipped); err != nil {
		return Range{}, err
	}
	r.UpdatedAt, _ = db.ParseTime(updated)
	if last.Valid {
		if t, err := db.ParseTime(last.String); err == nil {
			r.LastScanAt = &t
		}
	}
	if found.Valid {
		n := int(found.Int64)
		r.LastScanFound = &n
	}
	if secs.Valid {
		r.LastScanS = &secs.Int64
	}
	r.LastScanError = lastErr.String
	if t, err := db.ParseTime(skipAt); err == nil {
		r.LastSkipAt = &t
	}
	if p, err := ParseCIDR(r.CIDR); err == nil {
		r.Addresses = Count(p)
	}
	return r, nil
}

// ListRanges returns the ranges by name.
func (s *Store) ListRanges(ctx context.Context) ([]Range, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+rangeColumns+` FROM discovery_ranges ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("discovery: ranges: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Range{}
	for rows.Next() {
		r, err := scanRange(rows)
		if err != nil {
			return nil, fmt.Errorf("discovery: ranges: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	ex, err := s.Exclusions(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Excluded = excludedIn(out[i], ex)
	}
	return out, nil
}

// excludedIn is how many of the range's addresses are excluded.
func excludedIn(r Range, ex netscan.Exclusions) int {
	if p, err := ParseCIDR(r.CIDR); err == nil {
		return ex.CountIn(p)
	}
	return 0
}

// GetRange returns one range.
func (s *Store) GetRange(ctx context.Context, id int64) (Range, error) {
	r, err := scanRange(s.DB.Read().QueryRowContext(ctx, `SELECT `+rangeColumns+` FROM discovery_ranges WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Range{}, ErrNotFound
	}
	if err != nil {
		return Range{}, fmt.Errorf("discovery: range: %w", err)
	}
	ex, err := s.Exclusions(ctx)
	if err != nil {
		return Range{}, err
	}
	r.Excluded = excludedIn(r, ex)
	return r, nil
}

// validateRange checks and normalizes r: the name, the CIDR (masked) and the interval.
func validateRange(r *Range) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len([]rune(r.Name)) > 100 {
		return &FieldError{Field: "name", Code: "discovery_invalid_name", Params: map[string]any{"max": 100}}
	}
	p, err := ParseCIDR(r.CIDR)
	if err != nil {
		return err
	}
	r.CIDR = p.String()
	if r.IntervalS == 0 {
		r.IntervalS = DefaultIntervalS
	}
	if r.IntervalS < MinIntervalS || r.IntervalS > MaxIntervalS {
		return &FieldError{Field: "interval_s", Code: "out_of_range", Params: map[string]any{"min": MinIntervalS, "max": MaxIntervalS}}
	}
	return nil
}

func rangeConflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: discovery_ranges.cidr") {
		return &FieldError{Field: "cidr", Code: "discovery_cidr_taken"}
	}
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: discovery_ranges.name") {
		return ErrNameTaken
	}
	return err
}

// CreateRange registers a range. It scans nothing.
func (s *Store) CreateRange(ctx context.Context, r Range) (Range, error) {
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.CreateRangeTx(ctx, tx, r)
		return err
	})
	if err != nil {
		return Range{}, err
	}
	return s.GetRange(ctx, id)
}

// CreateRangeTx is CreateRange inside the caller's transaction.
func (s *Store) CreateRangeTx(ctx context.Context, tx *sql.Tx, r Range) (int64, error) {
	if err := validateRange(&r); err != nil {
		return 0, err
	}
	agentID, err := resolveAgent(ctx, tx, &r, 0)
	if err != nil {
		return 0, err
	}
	now := db.FormatTime(s.Clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO discovery_ranges (name, cidr, schedule_enabled, interval_s, created_at, updated_at, scan_from, agent_host_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, r.Name, r.CIDR, r.ScheduleEnabled, r.IntervalS, now, now, r.ScanFrom, agentID)
	if err != nil {
		return 0, rangeConflict(fmt.Errorf("discovery: create range: %w", err))
	}
	return res.LastInsertId()
}

// UpdateRange changes a range; r.Version is the one the caller read.
func (s *Store) UpdateRange(ctx context.Context, r Range) (Range, error) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.UpdateRangeTx(ctx, tx, r) })
	if err != nil {
		return Range{}, err
	}
	return s.GetRange(ctx, r.ID)
}

// UpdateRangeTx is UpdateRange inside the caller's transaction.
func (s *Store) UpdateRangeTx(ctx context.Context, tx *sql.Tx, r Range) error {
	if err := validateRange(&r); err != nil {
		return err
	}
	agentID, err := resolveAgent(ctx, tx, &r, r.ID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE discovery_ranges SET name = ?, cidr = ?, schedule_enabled = ?, interval_s = ?,
		scan_from = ?, agent_host_id = ?, version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		r.Name, r.CIDR, r.ScheduleEnabled, r.IntervalS, r.ScanFrom, agentID, db.FormatTime(s.Clock.Now()), r.ID, r.Version)
	if err != nil {
		return rangeConflict(fmt.Errorf("discovery: update range: %w", err))
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM discovery_ranges WHERE id = ?`, r.ID).Scan(&one); err != nil {
			return ErrNotFound
		}
		return ErrVersionConflict
	}
	return nil
}

// DeleteRange removes a range and the devices it found, except those marked known or made into hosts.
func (s *Store) DeleteRange(ctx context.Context, id, version int64) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error { return s.DeleteRangeTx(ctx, tx, id, version) })
}

// DeleteRangeTx is DeleteRange inside the caller's transaction.
func (s *Store) DeleteRangeTx(ctx context.Context, tx *sql.Tx, id, version int64) error {
	var v int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM discovery_ranges WHERE id = ?`, id).Scan(&v); err != nil {
		return ErrNotFound
	}
	if v != version {
		return ErrVersionConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM discovery_devices WHERE range_id = ? AND state = '' AND host_id IS NULL`, id); err != nil {
		return fmt.Errorf("discovery: delete devices: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM discovery_ranges WHERE id = ?`, id); err != nil {
		return fmt.Errorf("discovery: delete range: %w", err)
	}
	return nil
}

// RecordScan stores how the latest scan of a range ended.
func (s *Store) RecordScan(ctx context.Context, id int64, at time.Time, found int, took time.Duration, scanErr string) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE discovery_ranges SET last_scan_at = ?, last_scan_found = ?, last_scan_s = ?, last_scan_error = ? WHERE id = ?`,
			db.FormatTime(at), found, int64(took.Seconds()), scanErr, id)
		return err
	})
}

// Upsert stores what a scan found: new devices are added, known addresses are refreshed. A MAC the
// scan could not read does not erase the one already known, and what a person edited is never
// written. A device is new (spec 066) when its address and its MAC were never seen before: it is
// recorded once, with its time, and stays highlighted until someone opens or marks it. It returns
// how many devices are new.
func (s *Store) Upsert(ctx context.Context, rangeID int64, found []Found) (int, error) {
	return s.upsert(ctx, rangeID, found, 0)
}

// upsert is Upsert recording which agent scanned: hostID is the agent's host, 0 for the server.
func (s *Store) upsert(ctx context.Context, rangeID int64, found []Found, hostID int64) (int, error) {
	var by any
	if hostID != 0 {
		by = hostID
	}
	created := 0
	now := db.FormatTime(s.Clock.Now())
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		// An excluded address is never recorded, whatever sent it: a scan that was running when the entry
		// was added, an agent that does not know the list. The list is read in this transaction, so that
		// the check and the insert are serial with the creation of an entry and its purge of the devices.
		ex, err := exclusionsTx(ctx, tx)
		if err != nil {
			return err
		}
		created = 0 // a transaction that is tried again starts over
		for _, f := range found {
			if ex.Contains(f.Address) {
				continue
			}
			names, _ := json.Marshal(nonNil(f.Names))
			ports, _ := json.Marshal(append([]int{}, f.Ports...))
			addr := f.Address.String()
			var id int64
			var oldMAC string
			err := tx.QueryRowContext(ctx, `SELECT id, mac FROM discovery_devices WHERE address = ?`, addr).Scan(&id, &oldMAC)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				fresh := f.MAC == "" || !macSeen(ctx, tx, f.MAC, 0)
				newAt := ""
				if fresh {
					newAt = now
					created++
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO discovery_devices (address, range_id, names, mac, ports, pingable, first_seen, last_seen, new_at, fresh, scanned_by_host_id)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, addr, rangeID, string(names), f.MAC, string(ports), f.Pingable, now, now, newAt, fresh, by); err != nil {
					return fmt.Errorf("discovery: insert device: %w", err)
				}
			case err != nil:
				return fmt.Errorf("discovery: device: %w", err)
			default:
				// A MAC never seen on another device, at an address already known: someone else
				// took the address, and that is a new device too.
				if f.MAC != "" && oldMAC != f.MAC && !macSeen(ctx, tx, f.MAC, id) {
					if _, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET new_at = ?, fresh = 1 WHERE id = ?`, now, id); err != nil {
						return fmt.Errorf("discovery: update device: %w", err)
					}
					created++
				}
				if _, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET range_id = ?, names = ?, mac = CASE WHEN ? = '' THEN mac ELSE ? END,
					ports = ?, pingable = ?, last_seen = ?, scanned_by_host_id = ? WHERE id = ?`, rangeID, string(names), f.MAC, f.MAC, string(ports), f.Pingable, now, by, id); err != nil {
					return fmt.Errorf("discovery: update device: %w", err)
				}
			}
		}
		return nil
	})
	return created, err
}

// macSeen says whether a device other than except has this MAC.
func macSeen(ctx context.Context, tx *sql.Tx, mac string, except int64) bool {
	var one int
	return tx.QueryRowContext(ctx, `SELECT 1 FROM discovery_devices WHERE mac = ? AND id <> ? LIMIT 1`, mac, except).Scan(&one) == nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Expire removes the devices not seen for 90 days, except those marked known or ignored and those
// made into hosts. It returns how many it removed.
func (s *Store) Expire(ctx context.Context) (int64, error) {
	cutoff := db.FormatTime(s.Clock.Now().Add(-ExpireAfter))
	var n int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM discovery_devices WHERE last_seen < ? AND state = '' AND host_id IS NULL`, cutoff)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return n, err
}

const deviceSelect = `SELECT d.id, d.address, d.range_id, COALESCE(r.name, ''), d.names, d.mac, d.ports, d.pingable, d.first_seen, d.last_seen, d.state,
	COALESCE(h.name, (SELECT name FROM hosts WHERE address = d.address ORDER BY id LIMIT 1), ''),
	d.vendor_edit, d.name_edit, d.type_edit, d.new_at, d.fresh, d.rule, d.ipv6,
	COALESCE((SELECT name FROM hosts WHERE id = d.scanned_by_host_id), ''), COALESCE(r.cidr, '')
	FROM discovery_devices d LEFT JOIN discovery_ranges r ON r.id = d.range_id LEFT JOIN hosts h ON h.id = d.host_id`

func (s *Store) scanDevice(row interface{ Scan(...any) error }) (Device, error) {
	var d Device
	var rid sql.NullInt64
	var names, ports, first, last, vendorEdit, nameEdit, typeEdit, newAt, v6 string
	if err := row.Scan(&d.ID, &d.Address, &rid, &d.Range, &names, &d.MAC, &ports, &d.Pingable, &first, &last, &d.State, &d.Host,
		&vendorEdit, &nameEdit, &typeEdit, &newAt, &d.New, &d.Rule, &v6, &d.ScannedBy, &d.cidr); err != nil {
		return Device{}, err
	}
	if rid.Valid {
		d.RangeID = &rid.Int64
	}
	d.Names, d.Ports, d.IPv6 = []string{}, []int{}, []string{}
	_ = json.Unmarshal([]byte(names), &d.Names)
	_ = json.Unmarshal([]byte(ports), &d.Ports)
	_ = json.Unmarshal([]byte(v6), &d.IPv6)
	d.FirstSeen, _ = db.ParseTime(first)
	d.LastSeen, _ = db.ParseTime(last)
	if t, err := db.ParseTime(newAt); err == nil {
		d.NewAt = &t
	}
	d.Previous, d.SameMAC = []Previous{}, []string{}
	d.New = d.New && d.Host == "" // a monitored device is not news (spec 077)

	d.Edited = []string{}
	d.Name = orElse(nameEdit, firstOf(d.Names))
	if nameEdit != "" {
		d.Edited = append(d.Edited, "name")
	}
	switch {
	case vendorEdit != "":
		d.Vendor, d.VendorSource = vendorEdit, "edited"
		d.Edited = append(d.Edited, "vendor")
	default:
		if v := s.OUITable().Lookup(d.MAC); v != "" {
			d.Vendor, d.VendorSource = v, "ieee"
		}
	}
	// The guess reads a person's words first: the name they wrote and the host's name (spec 077).
	guessNames := []string{}
	for _, n := range []string{nameEdit, d.Host} {
		if n != "" {
			guessNames = append(guessNames, n)
		}
	}
	guessed, osName := GuessType(d.Ports, d.Vendor, append(guessNames, d.Names...))
	if (guessed == TypeServer || guessed == TypeUnknown) && GatewayLike(d.Address, d.cidr, d.Ports) {
		guessed, osName = TypeRouter, OSEmbedded
	}
	d.Type, d.OS = guessed, osName
	if typeEdit != "" {
		d.Type = typeEdit
		d.OS = guessOS(d.Ports, strings.ToLower(d.Vendor), typeEdit)
		d.Edited = append(d.Edited, "type")
	}
	d.Suggestion = Suggest(d.Ports, d.Type, d.OS)
	d.Exposed = Exposed(d.Ports, d.Type)
	return d, nil
}

// orElse returns a when it is set, else b.
func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func firstOf(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// Listing filters of ListDevices.
const (
	ShowListed  = ""        // new and known devices, not the ignored ones
	ShowIgnored = "ignored" // only the ignored ones
	ShowAll     = "all"
)

// ListDevices returns the devices by address, one row per device (Fold), filtered by show.
func (s *Store) ListDevices(ctx context.Context, show string) ([]Device, error) {
	return s.listDevices(ctx, show, true)
}

// listDevices is ListDevices, folded or row by row (the timeline's entries are rows).
func (s *Store) listDevices(ctx context.Context, show string, fold bool) ([]Device, error) {
	rows, err := s.DB.Read().QueryContext(ctx, deviceSelect)
	if err != nil {
		return nil, fmt.Errorf("discovery: devices: %w", err)
	}
	defer func() { _ = rows.Close() }()
	all := []Device{}
	for rows.Next() {
		d, err := s.scanDevice(rows)
		if err != nil {
			return nil, fmt.Errorf("discovery: devices: %w", err)
		}
		all = append(all, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if fold {
		all = Fold(all)
	}
	out := []Device{}
	for _, d := range all {
		if show == ShowAll || (show == ShowIgnored) == (d.State == StateIgnored) {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Device) int { return compareAddress(a.Address, b.Address) })
	return out, nil
}

// Fold makes one row of one device (spec 077). Rows with the same MAC follow each other in time when
// the device changed address: a row last seen before another was first seen is folded into the first
// such row, its address kept under Previous, unless a host was made from it (the host stays on that
// address). Rows whose times overlap are addresses of one machine at once, and each names the others
// in SameMAC. A row without a MAC stands alone. The rows kept are the newer ones, with their state;
// SetState and MarkSeen carry a decision to the rows folded into it.
func Fold(devs []Device) []Device {
	byMAC := map[string][]int{}
	for i, d := range devs {
		if d.MAC != "" {
			byMAC[d.MAC] = append(byMAC[d.MAC], i)
		}
	}
	gone := map[int]bool{}
	for _, idx := range byMAC {
		if len(idx) < 2 {
			continue
		}
		slices.SortFunc(idx, func(a, b int) int {
			if c := devs[a].FirstSeen.Compare(devs[b].FirstSeen); c != 0 {
				return c
			}
			return int(devs[a].ID - devs[b].ID)
		})
		// Oldest first: a row that ended goes into the first row that appeared after it, carrying what
		// it had folded itself, so a device that moved twice is one row with two old addresses.
		for k, i := range idx {
			if devs[i].Host != "" {
				continue
			}
			for _, j := range idx[k+1:] {
				if !gone[j] && devs[i].LastSeen.Before(devs[j].FirstSeen) {
					devs[j].Previous = append(append(devs[j].Previous, devs[i].Previous...), Previous{Address: devs[i].Address, LastSeen: devs[i].LastSeen})
					gone[i] = true
					break
				}
			}
		}
		for _, i := range idx {
			if gone[i] {
				continue
			}
			for _, j := range idx {
				if i != j && !gone[j] && !devs[i].FirstSeen.After(devs[j].LastSeen) && !devs[j].FirstSeen.After(devs[i].LastSeen) {
					devs[i].SameMAC = append(devs[i].SameMAC, devs[j].Address)
				}
			}
			slices.SortFunc(devs[i].SameMAC, compareAddress)
		}
	}
	out := make([]Device, 0, len(devs)-len(gone))
	for i, d := range devs {
		if !gone[i] {
			out = append(out, d)
		}
	}
	return out
}

// GetDevice returns one device.
func (s *Store) GetDevice(ctx context.Context, id int64) (Device, error) {
	d, err := s.scanDevice(s.DB.Read().QueryRowContext(ctx, deviceSelect+` WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, fmt.Errorf("discovery: device: %w", err)
	}
	return d, nil
}

// CheckState refuses a state a device cannot be marked with.
func CheckState(state string) error {
	if state != StateNew && state != StateKnown && state != StateIgnored {
		return &FieldError{Field: "state", Code: "invalid_choice", Params: map[string]any{"field": "state", "allowed": "new, known, ignored"}}
	}
	return nil
}

// SetState marks a device known, ignored, or new again.
func (s *Store) SetState(ctx context.Context, id int64, state string) error {
	if err := CheckState(state); err != nil {
		return err
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE discovery_devices SET state = ?, fresh = 0 WHERE id = ?`, state, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `UPDATE discovery_devices SET state = ?, fresh = 0 WHERE `+foldedInto, state, id, id)
		return err
	})
}

// foldedInto selects the rows Fold puts into the row whose id is bound twice: same MAC, no host, and
// gone before that row was first seen. A decision on a device is a decision on its old rows too.
const foldedInto = `id IN (SELECT o.id FROM discovery_devices o JOIN discovery_devices n ON n.id = ?
	WHERE o.mac = n.mac AND o.mac <> '' AND o.id <> ? AND o.host_id IS NULL AND o.last_seen < n.first_seen)`

// compareAddress orders dotted addresses numerically.
func compareAddress(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, y := atoi(pa[i]), atoi(pb[i])
		if x != y {
			return x - y
		}
	}
	return strings.Compare(a, b)
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
