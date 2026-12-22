// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package sla

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/absence"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/query"
)

type fixed []query.Sample

func (f fixed) Vector(context.Context, string, time.Time) ([]query.Sample, error) { return f, nil }

// TestAbsencesInAReport (spec 111): the time Epiak was away is not measured, counted only from
// when the check existed; on Epiak's own host an absence that was not a clean stop is down.
func TestAbsencesInAReport(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(72 * time.Hour)
	at := func(h float64) time.Time { return from.Add(time.Duration(h * float64(time.Hour))) }
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (1, 'web1', '192.0.2.10', 'x', 'x');
			INSERT INTO checks (host_id, name, type, severity, interval_s, timeout_s, created_at, updated_at)
				VALUES (1, 'ping', 'ping', 'critical', 60, 5, ?, 'x')`, db.FormatTime(at(24)))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []absence.Absence{
		{Start: at(2), End: at(3), How: absence.Unclean},                       // before the check existed
		{Start: at(30), End: at(30).Add(90 * time.Second), How: absence.Clean}, // a restart: under OwnDownMin
		{Start: at(40), End: at(42), How: absence.Unclean},
		{Start: at(71.5), End: at(73), How: absence.Found}, // runs past the period
	} {
		if err := absence.Record(ctx, d, a); err != nil {
			t.Fatal(err)
		}
	}
	q := fixed{{Labels: map[string]string{"state": "up", "maintenance": "false"}, Value: 100_000}}
	hour := 3600.0

	r, err := Compute(ctx, q, d, Subject{Host: "web1", Check: "ping", Key: "host:web1"}, from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.AwayS != 2.5*hour+90 || r.DownS != 0 || r.Percent == nil || *r.Percent != 100 || r.EpiakHost {
		t.Errorf("another host: away %v down %v percent %v own %v", r.AwayS, r.DownS, r.Percent, r.EpiakHost)
	}
	if len(r.Absences) != 3 || !r.Absences[0].Start.Equal(at(71.5)) || !r.Absences[2].Start.Equal(at(30)) || r.Absences[1].Down {
		t.Errorf("another host's absences: %+v", r.Absences)
	}

	r, err = Compute(ctx, q, d, Subject{Host: "web1", Check: "ping", Key: "host:web1", Own: true}, from, to, false)
	if err != nil {
		t.Fatal(err)
	}
	want := 100_000 / (100_000 + 2.5*hour) * 100
	if r.AwayS != 90 || r.DownS != 2.5*hour || r.Percent == nil || math.Abs(*r.Percent-want) > 1e-9 || !r.EpiakHost {
		t.Errorf("Epiak's own host: away %v down %v percent %v", r.AwayS, r.DownS, r.Percent)
	}
	if len(r.Absences) != 3 || !r.Absences[0].Down || !r.Absences[1].Down || r.Absences[2].Down {
		t.Errorf("Epiak's own host's absences: %+v", r.Absences)
	}

	r, err = Compute(ctx, q, d, Subject{Host: "web1", Check: "removed", Key: "host:web1"}, from, to, false)
	if err != nil || r.AwayS != 3.5*hour+90 {
		t.Errorf("a check whose creation is not known counts the whole period: away %v %v", r.AwayS, err)
	}
}

// byHost answers the query of one check (check="c",host="h") with that check's samples, and the one of
// many (host=~, check=~) with all of them, labelled.
type byHost map[[2]string][]query.Sample

func (b byHost) Vector(_ context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	var out []query.Sample
	for k, ss := range b {
		if !strings.Contains(expr, "host=~") && !strings.Contains(expr, `check="`+k[1]+`",host="`+k[0]+`"`) {
			continue
		}
		for _, s := range ss {
			l := map[string]string{"host": k[0], "check": k[1]}
			for a, v := range s.Labels {
				l[a] = v
			}
			out = append(out, query.Sample{Labels: l, Value: s.Value})
		}
	}
	return out, nil
}

// ComputeMany must give what Compute gives, host by host (#509).
func TestComputeManyIsComputeForEachHost(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(72 * time.Hour)
	at := func(h float64) time.Time { return from.Add(time.Duration(h * float64(time.Hour))) }
	err = d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hosts (id, name, address, created_at, updated_at) VALUES (1, 'web1', '192.0.2.10', 'x', 'x'), (2, 'web.2', '192.0.2.11', 'x', 'x'), (3, 'nas1', '192.0.2.12', 'x', 'x');
			INSERT INTO checks (host_id, name, type, severity, interval_s, timeout_s, created_at, updated_at)
				VALUES (1, 'ping', 'ping', 'critical', 60, 5, ?, 'x'), (2, 'ping', 'ping', 'critical', 60, 5, ?, 'x'), (3, 'tcp', 'tcp', 'critical', 60, 5, ?, 'x')`,
			db.FormatTime(at(24)), db.FormatTime(at(0)), db.FormatTime(at(0)))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []absence.Absence{
		{Start: at(2), End: at(3), How: absence.Unclean},
		{Start: at(30), End: at(30).Add(90 * time.Second), How: absence.Clean},
		{Start: at(40), End: at(42), How: absence.Unclean},
		{Start: at(41), End: at(44), How: absence.Found}, // overlaps the one before
		{Start: at(71.5), End: at(73), How: absence.Found},
	} {
		if err := absence.Record(ctx, d, a); err != nil {
			t.Fatal(err)
		}
	}
	st := func(state, maint string, v float64) query.Sample {
		return query.Sample{Labels: map[string]string{"state": state, "maintenance": maint}, Value: v}
	}
	q := byHost{
		{"web1", "ping"}:  {st("up", "false", 100_000), st("down", "false", 900), st("up", "true", 600)},
		{"web.2", "ping"}: {st("up", "false", 200_000), st("down", "true", 120)},
		{"nas1", "tcp"}:   {st("down", "false", 5000)},
	}
	subjects := []Subject{
		{Host: "web1", Check: "ping", Key: "host:web1"},
		{Host: "web.2", Check: "ping", Key: "host:web.2", Own: true},
		{Host: "nas1", Check: "tcp", Key: "host:nas1"},
		{Host: "gone", Check: "ping", Key: "host:gone"}, // no series, no check
	}
	as, err := absence.List(ctx, d, from, to, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	many, err := ComputeMany(ctx, q, d, subjects, as, from, to)
	if err != nil || len(many) != len(subjects) {
		t.Fatalf("many: %v %d", err, len(many))
	}
	for i, s := range subjects {
		one, err := Compute(ctx, q, d, s, from, to, false)
		if err != nil {
			t.Fatal(err)
		}
		m := many[i]
		if (one.Percent == nil) != (m.Percent == nil) || (one.Percent != nil && *one.Percent != *m.Percent) ||
			one.UpS != m.UpS || one.DownS != m.DownS || one.MaintenanceS != m.MaintenanceS || one.NoDataS != m.NoDataS ||
			one.AwayS != m.AwayS || one.EpiakHost != m.EpiakHost {
			t.Errorf("%s: one %+v many %+v", s.Host, one, m)
		}
	}
}
