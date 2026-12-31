// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package kfault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Accept is a person's word that a fault the kernel of a host logs is known and harmless (spec
// 115): a warning a kernel release prints at every boot keeps its flag set until a kernel without
// it is installed, and nobody knows when that will be. While the kernel logs that fault and no
// other of its flag, on that release, the host's flag is not watched. Another fault of the flag,
// or the same on another release, is news: it is evaluated again.
type Accept struct {
	Host    string    `json:"host"`
	Flag    string    `json:"flag"`
	Fault   string    `json:"fault"` // file:line, or the kernel's words when it gave no place
	Release string    `json:"release"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

// State is what can be said of accepting the fault of a flag on a host.
type State struct {
	// Fault and Release are what the kernel logged of the flag since the machine last restarted,
	// when it is one fault and the agent read its release; "" otherwise.
	Fault   string `json:"fault"`
	Release string `json:"release"`
	// Several is true when the kernel logged different faults of the flag since the last restart:
	// accepting one would hide the others.
	Several bool `json:"several"`
	// Accepted is the acceptance in force, nil when there is none or the kernel has since logged
	// something else.
	Accepted *Accept `json:"accepted"`
}

// Errors of Accept.
var (
	// ErrUnread means the agent read no fault of the flag in the log of this boot, or not the
	// kernel's release: there is nothing to tell this fault from the next.
	ErrUnread = errors.New("kfault: the fault was not read in the kernel log")
	// ErrSeveral means the kernel logged different faults of the flag in this boot.
	ErrSeveral = errors.New("kfault: several faults of the flag in this boot")
	// ErrNoHost means the host does not exist.
	ErrNoHost = errors.New("kfault: no such host")
)

// one is a fault as an acceptance tells it from another.
type one struct{ fault, release string }

func identity(d map[string]string) one {
	f := d["where"]
	if f == "" {
		f = d["msg"]
	}
	return one{f, d["release"]}
}

// current are the different faults of flag the kernel of host logged since its last restart.
func (f *Finder) current(ctx context.Context, host, flag string) ([]one, error) {
	evs, err := f.load(ctx, host, flag, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	var out []one
	for _, e := range evs {
		if e.reboot {
			out = nil
			continue
		}
		id := identity(e.d)
		seen := false
		for _, o := range out {
			seen = seen || o == id
		}
		if !seen {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *Finder) accept(ctx context.Context, host, flag string) (*Accept, error) {
	a := Accept{Host: host, Flag: flag}
	var at string
	err := f.DB.Read().QueryRowContext(ctx, `SELECT a.fault, a.release, a.accepted_by, a.accepted_at FROM kernel_fault_accepts a
		JOIN hosts h ON h.id = a.host_id WHERE h.name = ? AND a.flag = ?`, host, flag).Scan(&a.Fault, &a.Release, &a.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("kfault: acceptance: %w", err)
	}
	if a.At, err = db.ParseTime(at); err != nil {
		return nil, err
	}
	return &a, nil
}

// holds says whether a still covers what the kernel logged: nothing since the last restart
// contradicts it. Nothing read yet (the machine just restarted, and the flag arrives before the
// fault's event) contradicts nothing.
func (a Accept) holds(cur []one) bool {
	for _, o := range cur {
		if o.fault != a.Fault || o.release != a.Release {
			return false
		}
	}
	return true
}

// State reads what can be said of accepting the fault of flag on host.
func (f *Finder) State(ctx context.Context, host, flag string) (State, error) {
	cur, err := f.current(ctx, host, flag)
	if err != nil {
		return State{}, err
	}
	var st State
	switch {
	case len(cur) > 1:
		st.Several = true
	case len(cur) == 1 && cur[0].fault != "" && cur[0].release != "":
		st.Fault, st.Release = cur[0].fault, cur[0].release
	}
	a, err := f.accept(ctx, host, flag)
	if err != nil {
		return State{}, err
	}
	if a != nil && a.holds(cur) {
		st.Accepted = a
	}
	return st, nil
}

// Accept records that by accepts the one fault of flag the kernel of host logged since its last
// restart, on the release it runs. It replaces an earlier acceptance of the flag.
func (f *Finder) Accept(ctx context.Context, host, flag, by string, now time.Time) (Accept, error) {
	st, err := f.State(ctx, host, flag)
	switch {
	case err != nil:
		return Accept{}, err
	case st.Several:
		return Accept{}, ErrSeveral
	case st.Fault == "":
		return Accept{}, ErrUnread
	}
	a := Accept{Host: host, Flag: flag, Fault: st.Fault, Release: st.Release, By: by, At: now.UTC().Truncate(time.Second)}
	err = f.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO kernel_fault_accepts (host_id, flag, fault, release, accepted_by, accepted_at)
			SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = ?
			ON CONFLICT (host_id, flag) DO UPDATE SET fault = excluded.fault, release = excluded.release,
				accepted_by = excluded.accepted_by, accepted_at = excluded.accepted_at`,
			flag, a.Fault, a.Release, by, db.FormatTime(a.At), host)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNoHost
		}
		return nil
	})
	return a, err
}

// Remove ends the acceptance of flag on host, and says whether there was one.
func (f *Finder) Remove(ctx context.Context, host, flag string) (bool, error) {
	var n int64
	err := f.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM kernel_fault_accepts WHERE flag = ?
			AND host_id IN (SELECT id FROM hosts WHERE name = ?)`, flag, host)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		return nil
	})
	return n > 0, err
}

// Quiet returns who accepted the fault of a flag on a host, for every acceptance that still
// holds: the evaluator's question, asked once a round. With no acceptance stored it costs one
// query.
func (f *Finder) Quiet(ctx context.Context) (func(host, flag string) (by string, ok bool), error) {
	rows, err := f.DB.Read().QueryContext(ctx, `SELECT h.name, a.flag, a.fault, a.release, a.accepted_by FROM kernel_fault_accepts a
		JOIN hosts h ON h.id = a.host_id`)
	if err != nil {
		return nil, fmt.Errorf("kfault: acceptances: %w", err)
	}
	var all []Accept
	for rows.Next() {
		var a Accept
		if err := rows.Scan(&a.Host, &a.Flag, &a.Fault, &a.Release, &a.By); err != nil {
			_ = rows.Close()
			return nil, err
		}
		all = append(all, a)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	held := map[[2]string]string{}
	for _, a := range all {
		cur, err := f.current(ctx, a.Host, a.Flag)
		if err != nil {
			return nil, err
		}
		if a.holds(cur) {
			held[[2]string{a.Host, a.Flag}] = a.By
		}
	}
	return func(host, flag string) (string, bool) {
		by, ok := held[[2]string{host, flag}]
		return by, ok
	}, nil
}
