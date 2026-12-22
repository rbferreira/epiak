// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package db is Epiak's configuration and history database: one SQLite file (ADR-0007).
// It is the only package that imports the SQLite driver.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// readers is the size of the read pool. Writes always go through a single connection, which is
// how SQLite works and avoids "database is locked" errors (research R8).
const readers = 4

// DB holds one write connection and a pool of read connections to the same file.
type DB struct {
	write *sql.DB
	read  *sql.DB
	path  string
}

// BeforeMigrate is called when an existing database is about to change schema (FR-027). copy
// writes a consistent copy of the database, as it is before the change, to a path.
type BeforeMigrate func(ctx context.Context, fromVersion int, copy func(path string) error) error

// Open opens or creates the database at path and applies pending migrations. before, if given,
// runs first when an existing database needs migrations.
func Open(ctx context.Context, path string, before ...BeforeMigrate) (*DB, error) {
	return open(ctx, path, "sqlite", before)
}

// open is Open with the driver name of the read pool, so a test can count its statements.
func open(ctx context.Context, path, readDriver string, before []BeforeMigrate) (*DB, error) {
	write, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	write.SetMaxOpenConns(1)
	if err := write.PingContext(ctx); err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	var hook BeforeMigrate
	if len(before) > 0 {
		hook = before[0]
	}
	if err := migrate(ctx, write, hook); err != nil {
		_ = write.Close()
		return nil, err
	}
	read, err := sql.Open(readDriver, dsn(path, true))
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("db: open %s for reading: %w", path, err)
	}
	read.SetMaxOpenConns(readers)
	return &DB{write: write, read: read, path: path}, nil
}

// dsn builds the connection string. WAL lets readers proceed during a write; synchronous=FULL
// makes a committed transaction survive a power loss (ADR-0007).
func dsn(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(ON)")
	if readOnly {
		q.Add("_pragma", "query_only(ON)")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(FULL)")
	}
	return "file:" + addressPath.Replace(path) + "?" + q.Encode()
}

// addressPath writes a path as a part of the address SQLite reads: in it "?" would begin the
// options, "#" would end the address and "%" would begin an escape, so a data directory with one
// of them in its name would have its database opened somewhere else.
var addressPath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// Read returns the read pool. Statements on it cannot change the database.
func (d *DB) Read() *sql.DB { return d.read }

// Write runs fn in a transaction on the write connection, committing when fn returns nil.
func (d *DB) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := d.write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}

// Begin starts a transaction on the write connection, for callers that only know while working
// whether they need one (the incident engine). The caller must commit or roll it back.
func (d *DB) Begin(ctx context.Context) (*sql.Tx, error) {
	tx, err := d.write.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("db: begin: %w", err)
	}
	return tx, nil
}

// CopyTo writes a consistent copy of the database to path while it is in use (VACUUM INTO),
// for backups (ADR-0007). path must not exist. It runs on a connection of its own: VACUUM INTO only
// reads the database, so under WAL the writes go on meanwhile, instead of waiting behind the copy
// on the only write connection (#681).
func (d *DB) CopyTo(ctx context.Context, path string) error {
	conn, err := sql.Open("sqlite", dsn(d.path, false))
	if err != nil {
		return fmt.Errorf("db: copy: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return vacuumInto(ctx, conn, path)
}

func vacuumInto(ctx context.Context, conn *sql.DB, path string) error {
	if _, err := conn.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("db: copy to %s: %w", path, err)
	}
	return nil
}

// HistoryTables hold history rather than configuration (ADR-0007), parents before children.
var HistoryTables = []string{
	"audit_log", "incidents", "incident_impacts", "incident_events",
	"action_runs", "agent_gaps", "agent_updates",
	"incident_causes", "cause_ratings", "ai_calls", // spec 010
	"incident_watches",                                          // spec 090
	"investigations", "investigation_steps", "repair_proposals", // spec 104
	"absences", // spec 111
	// Spec 115: the notebook cites this history and is learned from it, so it goes where the history
	// goes; it is not transient, since it belongs to no person and outlives a restore.
	"agent_nights", "agent_notes", "agent_note_sources",
}

// transientTables hold what belongs to one installation as it is now: the notification state of
// its channels, and the conversations with the agent and the plans they made, which are private to
// the people of this installation (spec 109, spec 114). A backup without history leaves them out,
// and a restore without history never carries them over: the people of the restored configuration
// may not be the same. Children before parents.
var transientTables = []string{"deliveries", "incident_messages", "plan_messages", "plan_items", "plans", "conversation_entries", "conversations"}

// historyKept narrows what CopyHistory carries of a history table: a repair proposed in a
// conversation goes with its conversation, which is not carried.
var historyKept = map[string]struct{ column, where string }{"repair_proposals": {"conversation_id", "conversation_id IS NULL"}}

// ClearHistory empties the history tables of the database file at path, for a backup taken
// without history.
func ClearHistory(ctx context.Context, path string) error {
	conn, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer func() { _ = conn.Close() }()
	for _, t := range append(slices.Clone(transientTables), HistoryTables...) {
		if _, err := conn.ExecContext(ctx, `DELETE FROM `+t); err != nil {
			return fmt.Errorf("db: clear %s: %w", t, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("db: vacuum: %w", err)
	}
	return nil
}

// CopyHistory replaces the history tables of the database at dst with those of src, so a restore
// without history keeps the history the installation already had. A table missing on either side
// (an older schema) is skipped; the restored copy's notification state is dropped, since it
// belongs to the channels of the other installation.
//
// dst still has the backup's schema, which may be older than src's: the migrations run after the
// copy, on configuration and history together, as they expect. So a table is copied by the columns
// both sides have, by name (an older schema lacks the columns added since, and their values are
// lost; a later migration gives them their default), and all of it in one transaction (#363).
func CopyHistory(ctx context.Context, dst, src string) error {
	return copyInto(ctx, dst, src, copyHistory)
}

// machineTables describe this machine rather than its configuration or its history: the backups it
// made, whose files are on its disk. A backup's own copy holds its job as running (#672).
var machineTables = []string{"backup_jobs"}

// KeepMachine replaces the machine tables of the database at dst with those of src, so a restore,
// with or without history, keeps the list of this installation's own backups.
func KeepMachine(ctx context.Context, dst, src string) error {
	return copyInto(ctx, dst, src, func(ctx context.Context, tx *sql.Tx) error { return copyTables(ctx, tx, machineTables) })
}

// copyInto runs fn in one transaction on the database at dst, with the one at src attached as old.
func copyInto(ctx context.Context, dst, src string, fn func(context.Context, *sql.Tx) error) error {
	pool, err := sql.Open("sqlite", dsn(dst, false))
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer func() { _ = pool.Close() }()
	conn, err := pool.Conn(ctx) // ATTACH belongs to one connection
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS old`, src); err != nil {
		return fmt.Errorf("db: attach: %w", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	if err := fn(ctx, tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `DETACH DATABASE old`); err != nil {
		return fmt.Errorf("db: detach: %w", err)
	}
	return nil
}

func copyHistory(ctx context.Context, tx *sql.Tx) error {
	for _, t := range transientTables {
		ok, err := hasTable(ctx, tx, "main", t)
		if err != nil {
			return fmt.Errorf("db: history %s: %w", t, err)
		}
		if ok {
			if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+t); err != nil {
				return fmt.Errorf("db: history %s: %w", t, err)
			}
		}
	}
	if err := copyTables(ctx, tx, HistoryTables); err != nil {
		return err
	}
	return keepIDMarks(ctx, tx)
}

// copyTables replaces each of tables in main with old's, by the columns both have.
func copyTables(ctx context.Context, tx *sql.Tx, tables []string) error {
	for _, t := range tables {
		inMain, err := hasTable(ctx, tx, "main", t)
		if err != nil {
			return fmt.Errorf("db: copy %s: %w", t, err)
		}
		inOld, err := hasTable(ctx, tx, "old", t)
		if err != nil {
			return fmt.Errorf("db: copy %s: %w", t, err)
		}
		if !inMain || !inOld {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+t); err != nil {
			return fmt.Errorf("db: copy %s: %w", t, err)
		}
		cols, err := sharedColumns(ctx, tx, t)
		if err != nil {
			return fmt.Errorf("db: copy %s: %w", t, err)
		}
		where := ""
		if kept, ok := historyKept[t]; ok {
			// An installation whose schema predates the column has nothing the filter would leave out.
			theirs, err := columnNames(ctx, tx, t, "old")
			if err != nil {
				return fmt.Errorf("db: copy %s: %w", t, err)
			}
			if slices.Contains(theirs, kept.column) {
				where = ` WHERE ` + kept.where
			}
		}
		list := strings.Join(cols, ", ")
		// OR IGNORE: an older schema's key can be narrower (cause_ratings before 0049); one row is
		// kept, and the migration that widened the key maps it (#675).
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO main.`+t+` (`+list+`) SELECT `+list+` FROM old.`+t+where); err != nil {
			return fmt.Errorf("db: copy %s: %w", t, err)
		}
	}
	return nil
}

// sharedColumns lists the columns of table both main and old have, in main's order, quoted.
func sharedColumns(ctx context.Context, q queryer, table string) ([]string, error) {
	mine, err := columnNames(ctx, q, table, "main")
	if err != nil {
		return nil, err
	}
	theirs, err := columnNames(ctx, q, table, "old")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range mine {
		if slices.Contains(theirs, n) {
			out = append(out, `"`+strings.ReplaceAll(n, `"`, `""`)+`"`)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no column in common")
	}
	return out, nil
}

// columnNames lists the columns of table in schema (main or an attached name), in order.
func columnNames(ctx context.Context, q queryer, table, schema string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// hasTable is has with its error: a copy that cannot tell whether a table is there stops, rather
// than skipping it (#363).
func hasTable(ctx context.Context, q queryer, schema, table string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+schema+`.sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil {
		return false, err
	}
	return n == 1, nil
}

// queryer is what reads a database: a pool, a connection or a transaction.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// execer runs statements: a pool, a connection or a transaction.
type execer interface {
	queryer
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// keepIDMarks keeps the highest check and alert rule ids ever given when configuration goes back
// to an older backup and history stays (spec 002, FR-037; spec 062, FR-007): that history names
// objects the backup never knew. A backup from before schemas 40 and 41 has no mark; their
// migrations find it in the history just copied.
func keepIDMarks(ctx context.Context, conn execer) error {
	if !has(ctx, conn, "main", "sqlite_sequence") || !has(ctx, conn, "old", "sqlite_sequence") {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `UPDATE main.sqlite_sequence AS m
		SET seq = MAX(m.seq, IFNULL((SELECT o.seq FROM old.sqlite_sequence AS o WHERE o.name = m.name), 0))
		WHERE m.name IN ('checks', 'alert_rules')`); err != nil {
		return fmt.Errorf("db: id marks: %w", err)
	}
	return nil
}

// has reports whether schema (main or an attached name) has the table.
func has(ctx context.Context, conn queryer, schema, table string) bool {
	var n int
	err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+schema+`.sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n)
	return err == nil && n == 1
}

// SchemaVersion is the newest schema this binary knows; backups record it (FR-025).
func SchemaVersion() int {
	ms, _ := migrations()
	return len(ms)
}

// Close closes both pools.
func (d *DB) Close() error {
	return errors.Join(d.read.Close(), d.write.Close())
}

// timeLayout stores times in UTC with a fixed width, so SQL can compare and sort them as text.
// time.RFC3339Nano would drop trailing zeros and break that ordering.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// FormatTime is the stored form of t.
func FormatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

// ParseTime reads a stored time. It also accepts any RFC 3339 time, such as SQLite defaults.
func ParseTime(v string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("db: stored time %q: %w", v, err)
	}
	return t, nil
}

// OpenFile opens a database file read-only, with no migrations, to inspect a copy (backups).
func OpenFile(path string) (*sql.DB, error) {
	conn, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	return conn, nil
}
