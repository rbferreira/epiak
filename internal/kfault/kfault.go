// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package kfault says what a kernel fault incident is about, from the faults an agent read in the
// kernel log (specs 120 and 121): which fault raised it, and whether the kernel logged it again after a restart.
// The flag the incident watches only says that a fault happened; a fault that happens at every
// boot comes back with each restart, and the incident must say so instead of promising that a
// restart clears it.
package kfault

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Found is what the host's events say about a kernel fault incident.
type Found struct {
	// OK is true when the fault that raised the incident was read in the log; the fields below are
	// its facts, as the agent sent them, any of them "".
	OK      bool
	Where   string // file:line
	Func    string
	Msg     string // the kernel's own words, cut
	Release string // the kernel's
	// Again is when the machine last restarted and logged a fault of the same flag afterwards while
	// the incident was open; nil when it has not.
	Again *time.Time
}

const (
	// past is how far before the incident its fault can be: the flag stays from the boot on, and an
	// agent installed on a machine that has been up for long reads the log of that whole boot.
	past = 30 * 24 * time.Hour
	// after is how long after it opened the fault that raised it can be dated: the two clocks are
	// the agent's reading of the log and the server's evaluation.
	after = 5 * time.Minute
	// slack is how much earlier than the restart it follows a fault can be dated: the restart is
	// dated by the uptime, cut to the second, and the fault by the log's own clock.
	slack = 2 * time.Second
)

// Finder reads kernel faults from the host events.
type Finder struct {
	DB *db.DB
}

type event struct {
	at     time.Time // of a restart, slack earlier than it was dated: its faults sort after it
	reboot bool
	d      map[string]string
}

// load reads the restarts of host and its faults of flag dated from from on, oldest first; until
// zero leaves the end open, and so does a zero from the start.
func (f *Finder) load(ctx context.Context, host, flag string, from, until time.Time) ([]event, error) {
	q := `SELECT e.at, e.kind, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? AND e.kind IN ('kernel_fault', 'reboot')`
	args := []any{host}
	if !from.IsZero() {
		q += ` AND e.at >= ?`
		args = append(args, db.FormatTime(from))
	}
	if !until.IsZero() {
		q += ` AND e.at <= ?`
		args = append(args, db.FormatTime(until))
	}
	rows, err := f.DB.Read().QueryContext(ctx, q+` ORDER BY e.at, e.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("kfault: events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var evs []event
	for rows.Next() {
		var at, kind, detail string
		if err := rows.Scan(&at, &kind, &detail); err != nil {
			return nil, err
		}
		e := event{reboot: kind == "reboot"}
		if e.at, err = db.ParseTime(at); err != nil {
			return nil, err
		}
		if e.reboot {
			e.at = e.at.Add(-slack)
		} else if json.Unmarshal([]byte(detail), &e.d) != nil || e.d["flag"] != flag {
			continue
		}
		evs = append(evs, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].at.Before(evs[j].at) })
	return evs, nil
}

// Find reads what happened around the incident of flag on host that opened at opened. until is
// when it closed; zero while it is open.
func (f *Finder) Find(ctx context.Context, host, flag string, opened, until time.Time) (Found, error) {
	evs, err := f.load(ctx, host, flag, opened.Add(-past), until)
	if err != nil {
		return Found{}, err
	}
	var out Found
	// The fault that raised the incident is the last one before it of the boot it opened in: one
	// with a restart between it and the opening belongs to a boot whose flags are gone.
	for _, e := range evs {
		if e.at.After(opened.Add(after)) {
			break
		}
		switch {
		case e.reboot && e.at.Before(opened):
			out = Found{}
		case !e.reboot:
			out = Found{OK: true, Where: e.d["where"], Func: e.d["func"], Msg: e.d["msg"], Release: e.d["release"]}
		}
	}
	// A restart after the opening followed by the same flag's fault: it came back.
	var restart *time.Time
	for _, e := range evs {
		if !e.at.After(opened) {
			continue
		}
		if e.reboot {
			at := e.at.Add(slack)
			restart = &at
		} else if restart != nil {
			out.Again = restart
		}
	}
	return out, nil
}
