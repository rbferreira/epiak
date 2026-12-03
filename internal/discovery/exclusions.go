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

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/netscan"
)

// Spec 106: the addresses discovery never scans. An entry is an address, a range of addresses or a
// network; matching is by address, so entries may overlap. The check itself is netscan.Exclusions,
// the one every path that sends a probe goes through; this file keeps the list.

// Bounds of the list.
const (
	MaxExclusions    = 256
	maxExclusionNote = 200
)

// Exclusion is one entry of the list.
type Exclusion struct {
	ID        int64     `json:"id"`
	Entry     string    `json:"entry"` // as kept: no spaces, a network masked
	Kind      string    `json:"kind"`  // address, range or network
	Note      string    `json:"note"`
	Addresses int64     `json:"addresses"` // how many addresses it covers
	Covers    []string  `json:"covers"`    // the registered ranges it covers whole: they will find nothing
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	Version   int64     `json:"version"`

	span netscan.Span
}

// entryError turns what the parser refused into the field error the API words.
func entryError(err error) error {
	switch {
	case errors.Is(err, netscan.ErrEntryOrder):
		return &FieldError{Field: "entry", Code: "discovery_exclusion_order"}
	case errors.Is(err, netscan.ErrEntryIPv6):
		return &FieldError{Field: "entry", Code: "discovery_exclusion_ipv6"}
	}
	return &FieldError{Field: "entry", Code: "discovery_exclusion_invalid"}
}

// validateExclusion checks and normalizes the entry and the note.
func validateExclusion(e *Exclusion) error {
	sp, kind, entry, err := netscan.ParseEntry(e.Entry)
	if err != nil {
		return entryError(err)
	}
	e.span, e.Kind, e.Entry = sp, kind, entry
	e.Note = strings.TrimSpace(e.Note)
	if len([]rune(e.Note)) > maxExclusionNote {
		return &FieldError{Field: "note", Code: "discovery_invalid_text", Params: map[string]any{"max": maxExclusionNote}}
	}
	return nil
}

func exclusionConflict(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: discovery_exclusions.entry") {
		return &FieldError{Field: "entry", Code: "discovery_exclusion_taken"}
	}
	return err
}

const exclusionColumns = `id, entry, kind, first_addr, last_addr, note, version, created_by, created_at`

func scanExclusion(row interface{ Scan(...any) error }) (Exclusion, error) {
	var e Exclusion
	var created string
	if err := row.Scan(&e.ID, &e.Entry, &e.Kind, &e.span.First, &e.span.Last, &e.Note, &e.Version, &e.CreatedBy, &created); err != nil {
		return Exclusion{}, err
	}
	e.CreatedAt, _ = db.ParseTime(created)
	e.Addresses = int64(e.span.Last-e.span.First) + 1
	e.Covers = []string{}
	return e, nil
}

// Exclusions is the list as the scans read it. It is live: whatever a scan asks it about is answered
// from the list as it is at that moment, not as it was when the scan started (an entry added five
// minutes into a long scan holds for the addresses not yet reached).
func (s *Store) Exclusions(ctx context.Context) (netscan.Exclusions, error) {
	ex, _, err := s.ExclusionList(ctx)
	return ex, err
}

// ExclusionList reads the list once, as the check and as the entries written (what carries it to
// an agent), so the two agree. The check is live, as Exclusions says.
func (s *Store) ExclusionList(ctx context.Context) (netscan.Exclusions, []string, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT first_addr, last_addr, entry FROM discovery_exclusions ORDER BY first_addr, entry`)
	if err != nil {
		return netscan.Exclusions{}, nil, fmt.Errorf("discovery: exclusions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var spans []netscan.Span
	entries := []string{}
	for rows.Next() {
		var sp netscan.Span
		var entry string
		if err := rows.Scan(&sp.First, &sp.Last, &entry); err != nil {
			return netscan.Exclusions{}, nil, err
		}
		spans = append(spans, sp)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return netscan.Exclusions{}, nil, err
	}
	merged := netscan.NewExclusions(spans...)
	s.exclMu.Lock()
	if s.excl == nil {
		s.excl = &merged // the first read fills the cache; a change refreshes it
	}
	s.exclMu.Unlock()
	return merged.WithLive(s.currentExclusions), entries, nil
}

// currentExclusions is the list as it is now, kept in memory and replaced on every create, update,
// delete and import, so that asking it costs nothing. Before the first read it loads the list; if
// that fails it says nothing is excluded, and the list the scan began with still holds.
func (s *Store) currentExclusions() netscan.Exclusions {
	s.exclMu.Lock()
	cur := s.excl
	s.exclMu.Unlock()
	if cur != nil {
		return *cur
	}
	if err := s.RefreshExclusions(context.Background()); err != nil {
		return netscan.Exclusions{}
	}
	s.exclMu.Lock()
	defer s.exclMu.Unlock()
	if s.excl == nil {
		return netscan.Exclusions{}
	}
	return *s.excl
}

// RefreshExclusions reads the list again into memory and wakes what waits for a change. It is called
// after every change that has been committed (the Tx variants cannot know when that is: a caller
// that runs them in its own transaction calls it afterwards).
func (s *Store) RefreshExclusions(ctx context.Context) error {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT first_addr, last_addr FROM discovery_exclusions`)
	if err != nil {
		s.exclMu.Lock()
		s.excl = nil // unknown: the next question reads it again
		s.notifyExclusionsLocked()
		s.exclMu.Unlock()
		return fmt.Errorf("discovery: exclusions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var spans []netscan.Span
	for rows.Next() {
		var sp netscan.Span
		if err := rows.Scan(&sp.First, &sp.Last); err != nil {
			return err
		}
		spans = append(spans, sp)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	merged := netscan.NewExclusions(spans...)
	s.exclMu.Lock()
	s.excl = &merged
	s.notifyExclusionsLocked()
	s.exclMu.Unlock()
	return nil
}

func (s *Store) notifyExclusionsLocked() {
	if s.exclChanged != nil {
		close(s.exclChanged)
	}
	s.exclChanged = make(chan struct{})
}

// ExclusionsChanged returns a channel that is closed at the next change of the list: what runs for
// a long time on a list it read (a scan an agent does) uses it to start again with the new one.
func (s *Store) ExclusionsChanged() <-chan struct{} {
	s.exclMu.Lock()
	defer s.exclMu.Unlock()
	if s.exclChanged == nil {
		s.exclChanged = make(chan struct{})
	}
	return s.exclChanged
}

// ListExclusions returns the list by address, each entry with the ranges it covers whole.
func (s *Store) ListExclusions(ctx context.Context) ([]Exclusion, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+exclusionColumns+` FROM discovery_exclusions ORDER BY first_addr, last_addr, entry`)
	if err != nil {
		return nil, fmt.Errorf("discovery: exclusions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Exclusion{}
	for rows.Next() {
		e, err := scanExclusion(rows)
		if err != nil {
			return nil, fmt.Errorf("discovery: exclusions: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ranges, err := s.ListRanges(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Covers = coveredRanges(out[i].span, ranges)
	}
	return out, nil
}

// GetExclusion returns one entry.
func (s *Store) GetExclusion(ctx context.Context, id int64) (Exclusion, error) {
	e, err := scanExclusion(s.DB.Read().QueryRowContext(ctx, `SELECT `+exclusionColumns+` FROM discovery_exclusions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Exclusion{}, ErrNotFound
	}
	if err != nil {
		return Exclusion{}, fmt.Errorf("discovery: exclusion: %w", err)
	}
	ranges, err := s.ListRanges(ctx)
	if err != nil {
		return Exclusion{}, err
	}
	e.Covers = coveredRanges(e.span, ranges)
	return e, nil
}

// coveredRanges names the ranges whose every address the span covers.
func coveredRanges(sp netscan.Span, ranges []Range) []string {
	out := []string{}
	for _, r := range ranges {
		p, err := ParseCIDR(r.CIDR)
		if err != nil {
			continue
		}
		if first, last := netscan.Bounds(p); sp.First <= first && sp.Last >= last {
			out = append(out, r.Name)
		}
	}
	return out
}

// CreateExclusion adds an entry; by is who did. The devices already found inside it leave the list.
func (s *Store) CreateExclusion(ctx context.Context, e Exclusion, by string) (Exclusion, error) {
	var id int64
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.CreateExclusionTx(ctx, tx, e, by)
		return err
	})
	if err != nil {
		return Exclusion{}, err
	}
	_ = s.RefreshExclusions(ctx)
	return s.GetExclusion(ctx, id)
}

// CreateExclusionTx is CreateExclusion inside the caller's transaction.
func (s *Store) CreateExclusionTx(ctx context.Context, tx *sql.Tx, e Exclusion, by string) (int64, error) {
	if err := validateExclusion(&e); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM discovery_exclusions`).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxExclusions {
		return 0, &FieldError{Field: "entry", Code: "discovery_exclusion_limit", Params: map[string]any{"max": MaxExclusions}}
	}
	now := db.FormatTime(s.Clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO discovery_exclusions (entry, kind, first_addr, last_addr, note, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, e.Entry, e.Kind, e.span.First, e.span.Last, e.Note, by, now, now)
	if err != nil {
		return 0, exclusionConflict(fmt.Errorf("discovery: create exclusion: %w", err))
	}
	if err := purgeExcluded(ctx, tx, e.span); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateExclusion changes an entry or its note; e.Version is the one the caller read.
func (s *Store) UpdateExclusion(ctx context.Context, e Exclusion) (Exclusion, error) {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.UpdateExclusionTx(ctx, tx, e) })
	if err != nil {
		return Exclusion{}, err
	}
	_ = s.RefreshExclusions(ctx)
	return s.GetExclusion(ctx, e.ID)
}

// UpdateExclusionTx is UpdateExclusion inside the caller's transaction.
func (s *Store) UpdateExclusionTx(ctx context.Context, tx *sql.Tx, e Exclusion) error {
	if err := validateExclusion(&e); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE discovery_exclusions SET entry = ?, kind = ?, first_addr = ?, last_addr = ?, note = ?,
		version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		e.Entry, e.Kind, e.span.First, e.span.Last, e.Note, db.FormatTime(s.Clock.Now()), e.ID, e.Version)
	if err != nil {
		return exclusionConflict(fmt.Errorf("discovery: update exclusion: %w", err))
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM discovery_exclusions WHERE id = ?`, e.ID).Scan(&one); err != nil {
			return ErrNotFound
		}
		return ErrVersionConflict
	}
	return purgeExcluded(ctx, tx, e.span)
}

// DeleteExclusion removes an entry. What it covered is found again by the next scan, as new.
func (s *Store) DeleteExclusion(ctx context.Context, id, version int64) error {
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.DeleteExclusionTx(ctx, tx, id, version) })
	if err == nil {
		_ = s.RefreshExclusions(ctx)
	}
	return err
}

// DeleteExclusionTx is DeleteExclusion inside the caller's transaction.
func (s *Store) DeleteExclusionTx(ctx context.Context, tx *sql.Tx, id, version int64) error {
	var v int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM discovery_exclusions WHERE id = ?`, id).Scan(&v); err != nil {
		return ErrNotFound
	}
	if v != version {
		return ErrVersionConflict
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM discovery_exclusions WHERE id = ?`, id)
	return err
}

// purgeExcluded removes the found devices whose address is inside the span, whatever their mark:
// every view and every counter reads this table, so they leave at once. A host made from one is not
// touched: the exclusion is about discovery only.
func purgeExcluded(ctx context.Context, tx *sql.Tx, sp netscan.Span) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, address FROM discovery_devices`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var addr string
		if err := rows.Scan(&id, &addr); err != nil {
			_ = rows.Close()
			return err
		}
		if ip, err := netip.ParseAddr(addr); err == nil {
			if n, ok := netscan.Number(ip); ok && n >= sp.First && n <= sp.Last {
				ids = append(ids, id)
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM discovery_devices WHERE id = ?`, id); err != nil {
			return fmt.Errorf("discovery: drop an excluded device: %w", err)
		}
	}
	return nil
}

// RecordScanSkipped stores how many addresses the latest scan of a range left out.
func (s *Store) RecordScanSkipped(ctx context.Context, id int64, skipped int) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE discovery_ranges SET last_scan_skipped = ? WHERE id = ?`, skipped, id)
		return err
	})
}

// exclusionsTx reads the list inside the transaction that is about to write what it guards.
func exclusionsTx(ctx context.Context, tx *sql.Tx) (netscan.Exclusions, error) {
	rows, err := tx.QueryContext(ctx, `SELECT first_addr, last_addr FROM discovery_exclusions`)
	if err != nil {
		return netscan.Exclusions{}, fmt.Errorf("discovery: exclusions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var spans []netscan.Span
	for rows.Next() {
		var sp netscan.Span
		if err := rows.Scan(&sp.First, &sp.Last); err != nil {
			return netscan.Exclusions{}, err
		}
		spans = append(spans, sp)
	}
	return netscan.NewExclusions(spans...), rows.Err()
}
