// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package sla

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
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
