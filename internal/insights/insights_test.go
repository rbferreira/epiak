// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"context"
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

// at parses a UTC instant of the fixed history, "MM-DD HH:MM" in 2026.
func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-"+s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

type inc struct {
	root, name, severity, state, reason string
	notified, maintenance               bool
	opened                              string
	acked, resolved                     string // empty: none
	resolution                          string
	changes, impacts                    int
}

// history is the fixed history of quickstart.md section 1. The comments name each incident as the
// expected values below do.
func history(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	now := db.FormatTime(at("10-24 12:00"))
	err = d.Write(ctx, func(tx *sql.Tx) error {
		for _, h := range [][]string{{"web", `{"role":"web","site":"sp"}`}, {"db", `{"role":"db","site":"rj"}`}} {
			if _, err := tx.Exec(`INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES (?, '192.0.2.1', ?, ?, ?)`,
				h[0], h[1], now, now); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO checks (id, host_id, name, type, severity, created_at, updated_at)
			VALUES (1, (SELECT id FROM hosts WHERE name = 'web'), 'http', 'http', 'high', ?, ?)`, now, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO channels (id, name, kind, language, secret, created_at, updated_at)
			VALUES (1, 'tg', 'telegram', 'en', x'00', ?, ?)`, now, now); err != nil {
			return err
		}
		for _, i := range []inc{
			{root: "host:web", name: "web", severity: "critical", state: "resolved", notified: true, // P1: only the oldest
				opened: "08-20 10:00", resolved: "08-20 10:10", resolution: "recovered"},
			{root: "host:web", name: "web", severity: "critical", state: "resolved", notified: true, // P2
				opened: "09-01 10:00", acked: "09-01 10:05", resolved: "09-01 10:20", resolution: "recovered"},
			{root: "host:web", name: "web", severity: "critical", state: "resolved", notified: true, // K: across the start
				opened: "09-24 06:00", acked: "09-24 07:00", resolved: "09-24 13:00", resolution: "recovered"},
			{root: "host:web", name: "web", severity: "critical", state: "resolved", notified: true, impacts: 2, // A
				opened: "10-01 08:00", acked: "10-01 08:10", resolved: "10-01 08:40", resolution: "recovered"},
			{root: "host:web", name: "web", severity: "critical", state: "resolved", notified: true, // B: A's fix did not hold
				opened: "10-01 11:00", resolved: "10-01 11:30", resolution: "recovered"},
			{root: "host:db", name: "db", severity: "high", state: "resolved", notified: true, changes: 6, // C: unstable
				opened: "10-05 03:00", acked: "10-05 03:30", resolved: "10-05 05:00", resolution: "recovered"},
			{root: "check:1/blips", name: "web/http", severity: "medium", state: "resolved", notified: true, // D
				reason: "@blips|15|1800", opened: "10-06 12:00", resolved: "10-06 13:00", resolution: "recovered"},
			{root: "host:db", name: "db", severity: "high", state: "resolved", // E: inside maintenance
				opened: "10-10 00:00", resolved: "10-10 01:00", resolution: "recovered"},
			{root: "host:db", name: "db", severity: "high", state: "resolved", notified: true, // F: merged, never counted
				opened: "10-12 00:00", resolved: "10-12 00:05", resolution: "merged"},
			{root: "host:web", name: "web", severity: "high", state: "resolved", notified: true, // G: object removed
				opened: "10-15 00:00", acked: "10-15 00:30", resolved: "10-15 02:00", resolution: "removed"},
			{root: "target:gone", name: "gone", severity: "high", state: "resolved", notified: true, // H: no data, removed target
				opened: "10-16 00:00", resolved: "10-16 01:00", resolution: "no_data"},
			{root: "host:db", name: "db", severity: "critical", state: "open", notified: true, // I: open now
				opened: "10-20 06:00"},
			{root: "host:db", name: "db", severity: "info", state: "resolved", // J: Info, never notified
				opened: "10-21 00:00", resolved: "10-21 00:30", resolution: "recovered"},
		} {
			res, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, reason, maintenance, notified,
				acknowledged_at, opened_at, resolved_at, resolution, changes) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				i.root, i.name, i.severity, i.state, i.reason, i.maintenance, i.notified, timeOrNil(i.acked),
				db.FormatTime(at(i.opened)), timeOrNil(i.resolved), nilIfEmpty(i.resolution), i.changes)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			for n := range i.impacts {
				if _, err := tx.Exec(`INSERT INTO incident_impacts (incident_id, object, name, since) VALUES (?, ?, 'x', ?)`,
					id, "check:"+string(rune('a'+n)), db.FormatTime(at(i.opened))); err != nil {
					return err
				}
			}
		}
		// Deliveries: three about A, a test, a failed one, one about P2 in the previous period.
		for _, dl := range []struct {
			incident        int
			event, state, s string
		}{{4, "opened", "sent", "10-01 08:01"}, {4, "reminder", "sent", "10-01 08:31"}, {4, "resolved", "sent", "10-01 08:41"},
			{4, "test", "sent", "10-01 09:00"}, {4, "reminder", "failed", ""}, {2, "opened", "sent", "09-01 10:01"}} {
			if _, err := tx.Exec(`INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at, sent_at)
				VALUES (1, ?, ?, '{}', ?, ?, ?, ?)`, dl.incident, dl.event, dl.state, now, now, timeOrNil(dl.s)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func timeOrNil(s string) any {
	if s == "" {
		return nil
	}
	return db.FormatTime(at(s))
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func params() Params {
	return Params{From: at("09-24 12:00"), To: at("10-24 12:00"), Now: at("10-24 12:00"), Loc: time.UTC}
}

func eq(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, deref(got), want)
	}
}

func isNil(t *testing.T, name string, got *float64) {
	t.Helper()
	if got != nil {
		t.Errorf("%s = %v, want null", name, *got)
	}
}

func deref(p *float64) any {
	if p == nil {
		return "null"
	}
	return *p
}

func TestComputeHandCount(t *testing.T) {
	rep, err := Compute(ctx, history(t), params())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Range.PreviousFrom == nil || !rep.Range.PreviousFrom.Equal(at("08-25 12:00")) || rep.Range.Granularity != "day" {
		t.Fatalf("range = %+v", rep.Range)
	}
	o, r := rep.Overview, rep.Reliability

	// Opened now: A B C D E G H I J (F is merged) = 9; before: P2 K = 2.
	eq(t, "opened", o.Opened.Value, 9)
	eq(t, "opened.previous", o.Opened.Previous, 2)
	// Resolved now: K A B C D E G H J = 9; before: P2 = 1.
	eq(t, "resolved", o.Resolved.Value, 9)
	eq(t, "resolved.previous", o.Resolved.Previous, 1)
	if o.OpenNow != 1 {
		t.Errorf("open now = %d, want 1 (I)", o.OpenNow)
	}
	// Severity: critical A B I, high C E G H, medium D, info J.
	want := map[string]int{"critical": 3, "high": 4, "medium": 1, "info": 1}
	for _, s := range o.BySeverity {
		if s.Count != want[s.Severity] {
			t.Errorf("severity %s = %d, want %d", s.Severity, s.Count, want[s.Severity])
		}
	}
	// Hours (UTC): A 8, B 11, C 3, D 12, E G H J 0, I 6.
	if o.ByHour[0] != 4 || o.ByHour[3] != 1 || o.ByHour[6] != 1 || o.ByHour[8] != 1 || o.ByHour[11] != 1 || o.ByHour[12] != 1 {
		t.Errorf("by hour = %v", o.ByHour)
	}
	// Weekdays, Monday first: Oct 1 2026 is a Thursday. C Mon; D I Tue; J Wed; A B G Thu; H Fri; E Sat.
	if o.ByWeekday != [7]int{1, 2, 1, 3, 1, 1, 0} {
		t.Errorf("by weekday = %v", o.ByWeekday)
	}
	if len(o.Series) != 31 || o.Series[7].Bucket != "2026-10-01" || o.Series[7].Opened != 2 || o.Series[7].Resolved != 2 {
		t.Errorf("series: %d buckets, Oct 1 = %+v", len(o.Series), o.Series[7])
	}
	// The heatmap: its margins are the two charts above, and A (Thursday 08h) is in its cell.
	for d := range 7 {
		sum := 0
		for h := range 24 {
			sum += o.ByWeekdayHour[d][h]
		}
		if sum != o.ByWeekday[d] {
			t.Errorf("heatmap weekday %d sums to %d, want %d", d, sum, o.ByWeekday[d])
		}
	}
	for h := range 24 {
		sum := 0
		for d := range 7 {
			sum += o.ByWeekdayHour[d][h]
		}
		if sum != o.ByHour[h] {
			t.Errorf("heatmap hour %d sums to %d, want %d", h, sum, o.ByHour[h])
		}
	}
	if o.ByWeekdayHour[3][8] < 1 {
		t.Errorf("heatmap Thursday 08h = %d", o.ByWeekdayHour[3][8])
	}
	// The period before, bucket by bucket, 30 days earlier: P2 (Sep 1) behind Oct 1, K (Sep 24 06h)
	// behind Oct 24.
	for i, pt := range o.Series {
		want := 0
		if i == 7 || i == 30 {
			want = 1
		}
		if pt.PreviousOpened == nil || *pt.PreviousOpened != want {
			t.Errorf("previous opened in %s = %v, want %d", pt.Bucket, pt.PreviousOpened, want)
		}
	}
	if o.TopObjects[0].Object != "host:db" || o.TopObjects[0].Count != 4 || o.TopObjects[1].Count != 3 {
		t.Errorf("top objects = %+v", o.TopObjects)
	}
	// Labels: db's 4 incidents carry role=db site=rj; web's 3 and the micro-outage of its check carry role=web site=sp.
	if len(o.TopLabels) != 4 || o.TopLabels[0] != (LabelCount{"role=db", 4}) || o.TopLabels[1] != (LabelCount{"role=web", 4}) {
		t.Errorf("top labels = %+v", o.TopLabels)
	}

	// Noise: A had 2 impacts; C folded 6 changes; D folded 15 short failures; E silenced by
	// maintenance (J is Info, not silenced); 3 messages about A (the test and the failed one do not count).
	n := o.Noise
	eq(t, "impacts", n.ImpactsJoined.Value, 2)
	eq(t, "unstable changes", n.UnstableChanges.Value, 6)
	eq(t, "unstable incidents", n.UnstableIncidents.Value, 1)
	eq(t, "short failures", n.ShortFailures.Value, 15)
	eq(t, "micro-outage incidents", n.MicroOutageIncidents.Value, 1)
	eq(t, "maintenance silenced", n.MaintenanceSilenced.Value, 1)
	eq(t, "messages", n.MessagesSent.Value, 3)
	eq(t, "messages.previous", n.MessagesSent.Previous, 1)

	// Recovery: K 25200, A 2400, B 1800, C 7200, D 3600, E 3600, J 1800 (G removed and H no data
	// are left out). Sorted 1800 1800 2400 3600 3600 7200 25200: mean 45600/7, median rank 4,
	// p90 rank ceil(6.3) = 7.
	eq(t, "recover mean", r.Recover.MeanS, 45600.0/7)
	eq(t, "recover median", r.Recover.MedianS, 3600)
	eq(t, "recover p90", r.Recover.P90S, 25200)
	eq(t, "recover previous", r.Recover.PreviousMeanS, 1200) // P2
	// Take: A 600, C 1800, G 1800. Before: P2 300, K 3600.
	eq(t, "take mean", r.Take.MeanS, 1400)
	eq(t, "take median", r.Take.MedianS, 1800)
	eq(t, "take previous", r.Take.PreviousMeanS, 1950)
	// Taken: 3 of the 7 notified (A B C D G H I); before 2 of 2.
	eq(t, "taken share", r.TakenShare.Value, 3.0/7)
	eq(t, "taken share previous", r.TakenShare.Previous, 1)
	// Fix did not hold: of K A B C D E J, only A (B opened 2h20 after it).
	eq(t, "fix did not hold", r.FixDidNotHold.Value, 1.0/7)
	eq(t, "fix did not hold previous", r.FixDidNotHold.Previous, 0)
	// Between failures: web A→B 10800, B→G 1170000; db C→E 421200, E→I 885600, I→J 64800.
	eq(t, "between mean", r.BetweenFailures.MeanS, 2552400.0/5)
	eq(t, "between previous", r.BetweenFailures.PreviousMeanS, 1972800) // P2→K
	eq(t, "per day", r.PerDay.Value, 9.0/30)
	// Critical: A B I notified, A taken.
	if c := r.TakeBySeverity[0]; c.Severity != "critical" || c.Take.Count != 1 {
		t.Errorf("critical take = %+v", c)
	} else {
		eq(t, "critical taken share", c.TakenShare.Value, 1.0/3)
	}

	rows := map[string]ObjectRow{}
	for _, o := range rep.ByObject {
		rows[o.Object] = o
	}
	dbRow := rows["host:db"]
	// db: C 7200 + E 3600 + I up to now 367200 + J 1800 = 379800 down; recoveries C E J.
	if dbRow.Incidents != 4 || dbRow.DownS != 379800 || !dbRow.OpenNow || dbRow.Removed {
		t.Errorf("db row = %+v", dbRow)
	}
	eq(t, "db recover", dbRow.RecoverMeanS, 4200)
	eq(t, "db between", dbRow.BetweenMeanS, 457200)
	eq(t, "db fix", dbRow.FixDidNotHold, 0)
	web := rows["host:web"]
	// web: K's last hour in the period 3600 + A 2400 + B 1800 + G 7200 = 15000.
	if web.Incidents != 3 || web.DownS != 15000 || web.OpenNow {
		t.Errorf("web row = %+v", web)
	}
	eq(t, "web recover", web.RecoverMeanS, 9800)
	eq(t, "web fix", web.FixDidNotHold, 1.0/3)
	if !rows["target:gone"].Removed || rows["check:1/blips"].Removed {
		t.Errorf("removed: gone %v, blips %v", rows["target:gone"].Removed, rows["check:1/blips"].Removed)
	}
	if rep.ByLabel != nil || len(rep.LabelKeys) != 2 {
		t.Errorf("label keys = %v, by label = %v", rep.LabelKeys, rep.ByLabel)
	}
}

func TestComputeByLabel(t *testing.T) {
	p := params()
	p.LabelKey = "site"
	rep, err := Compute(ctx, history(t), p)
	if err != nil {
		t.Fatal(err)
	}
	bl := rep.ByLabel
	// 8 of the 9 incidents carry site (the removed target does not).
	eq(t, "carrying share", bl.CarryingShare, 8.0/9)
	if len(bl.Rows) != 3 || bl.Rows[2].Value != nil || bl.Rows[2].Incidents != 1 {
		t.Fatalf("rows = %+v", bl.Rows)
	}
	for _, r := range bl.Rows[:2] {
		switch *r.Value {
		case "rj":
			if r.Incidents != 4 || r.OpenNow != 1 {
				t.Errorf("rj = %+v", r)
			}
		case "sp":
			if r.Incidents != 4 || r.OpenNow != 0 {
				t.Errorf("sp = %+v", r)
			}
		}
	}
	if len(bl.Series) != 31 || bl.Series[7].Counts["sp"] != 2 {
		t.Errorf("series Oct 1 = %+v", bl.Series[7])
	}
}

func TestComputeFilter(t *testing.T) {
	p := params()
	p.Label = "role=db"
	rep, err := Compute(ctx, history(t), p)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Range.Filtered {
		t.Error("filtered not set")
	}
	// Only db: C E I J opened; no message was about db.
	eq(t, "opened", rep.Overview.Opened.Value, 4)
	eq(t, "messages", rep.Overview.Noise.MessagesSent.Value, 0)
	eq(t, "impacts", rep.Overview.Noise.ImpactsJoined.Value, 0)
	if len(rep.ByObject) != 1 || rep.ByObject[0].Object != "host:db" {
		t.Errorf("by object = %+v", rep.ByObject)
	}
	p = params()
	p.Search = "HTTP"
	rep, _ = Compute(ctx, history(t), p)
	eq(t, "opened matching http", rep.Overview.Opened.Value, 1) // D, "web/http"
}

func TestComputeNoComparison(t *testing.T) {
	p := params()
	p.From, p.To = at("08-01 00:00"), at("09-01 00:00") // its previous period starts before P1
	rep, err := Compute(ctx, history(t), p)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Range.PreviousFrom != nil {
		t.Errorf("previous from = %v", rep.Range.PreviousFrom)
	}
	isNil(t, "opened.previous", rep.Overview.Opened.Previous)
	isNil(t, "recover previous", rep.Reliability.Recover.PreviousMeanS)
	if pt := rep.Overview.Series[0]; pt.PreviousOpened != nil {
		t.Errorf("previous opened with no comparison = %d", *pt.PreviousOpened)
	}
	// And with nothing at all: empty, zeros, nulls.
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	rep, err = Compute(ctx, d, params())
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "opened", rep.Overview.Opened.Value, 0)
	isNil(t, "recover mean", rep.Reliability.Recover.MeanS)
	isNil(t, "fix", rep.Reliability.FixDidNotHold.Value)
}

func TestComputeRetentionClamps(t *testing.T) {
	p := params()
	p.Retention = 10 * 24 * time.Hour
	rep, err := Compute(ctx, history(t), p)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Range.ClampedFrom == nil || !rep.Range.From.Equal(at("10-14 12:00")) || rep.Range.PreviousFrom != nil {
		t.Errorf("range = %+v", rep.Range)
	}
}

// TestProbableCauseHitRate is spec 010's FR-021: each incident of the period with a cause counts
// once, under the source rated or shown; merged incidents, incidents without a cause and those
// outside the period or the filter do not count.
func TestProbableCauseHitRate(t *testing.T) {
	d := history(t)
	id := func(opened string) int64 {
		var n int64
		if err := d.Read().QueryRow(`SELECT id FROM incidents WHERE opened_at = ?`, db.FormatTime(at(opened))).Scan(&n); err != nil {
			t.Fatal(opened, err)
		}
		return n
	}
	cause := func(opened, candidates string, model bool, verdict, source string) {
		err := d.Write(ctx, func(tx *sql.Tx) error {
			var text any
			if model {
				text = "the model's cause"
			}
			n := id(opened)
			if _, err := tx.Exec(`INSERT INTO incident_causes (incident_id, found_at, candidates, model_text, model) VALUES (?, ?, ?, ?, ?)`,
				n, db.FormatTime(at(opened)), candidates, text, text); err != nil {
				return err
			}
			if verdict == "" {
				return nil
			}
			of := "model"
			if source == "rules" {
				of = "rules"
			}
			_, err := tx.Exec(`INSERT INTO cause_ratings (incident_id, of, verdict, source, rated_by, rated_at) VALUES (?, ?, ?, ?, 'alex', ?)`,
				n, of, verdict, source, db.FormatTime(at(opened)))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	one := `[{"kind":"change"}]`
	cause("10-01 08:00", one, false, "up", "rules")   // A: rules, right
	cause("10-01 11:00", one, true, "down", "fake-1") // B: the model, wrong
	cause("10-05 03:00", one, false, "", "")          // C: rules, not rated
	cause("10-10 00:00", one, true, "", "")           // E: the model, not rated
	cause("10-12 00:00", one, false, "up", "rules")   // F: merged, never counted
	cause("09-01 10:00", one, false, "up", "rules")   // P2: before the period
	cause("10-06 12:00", `[]`, false, "", "")         // D: no candidate, no model: no cause
	rep, err := Compute(ctx, d, params())
	if err != nil {
		t.Fatal(err)
	}
	// Spec 090: each author over the incidents where it said something; B and E had candidates too,
	// and nobody rated the rules there.
	if got, want := rep.ProbableCause, (CauseRates{Rules: HitRate{Rated: 1, Right: 1, Unrated: 3}, Model: HitRate{Rated: 1, Unrated: 1}}); got != want {
		t.Errorf("rates %+v, want %+v", got, want)
	}
	p := params()
	p.Label = "role=db"
	rep, _ = Compute(ctx, d, p)
	if got, want := rep.ProbableCause, (CauseRates{Rules: HitRate{Unrated: 2}, Model: HitRate{Unrated: 1}}); got != want {
		t.Errorf("filtered rates %+v, want %+v", got, want)
	}
}

// An incident that opened before the period and was resolved after it is down time all through it.
func TestIncidentAcrossThePeriodCountsAsDown(t *testing.T) {
	d := history(t)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, notified, opened_at, resolved_at, resolution)
			VALUES ('host:web', 'web', 'high', 'resolved', 1, ?, ?, 'recovered')`, db.FormatTime(at("09-20 00:00")), db.FormatTime(at("10-22 00:00")))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Compute(ctx, d, Params{From: at("10-02 00:00"), To: at("10-03 00:00"), Now: at("10-24 12:00"), Loc: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ByObject) != 1 || rep.ByObject[0].Object != "host:web" || rep.ByObject[0].DownS != 86400 {
		t.Errorf("by object = %+v", rep.ByObject)
	}
}

// The label filter reaches the objects that belong to a host without being it: its containers, by
// the host in their key, and its limits on a series that is gone, by the host in their coded name.
func TestLabelFilterReachesContainersAndCodedNames(t *testing.T) {
	d := history(t)
	err := d.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range [][2]string{{"container:db/cache", "db/cache"}, {"threshold:9", "@linux_port_exposed|db|tcp|22"}, {"container:ghost/x", "ghost/x"}} {
			if _, err := tx.Exec(`INSERT INTO incidents (root, root_name, severity, state, notified, opened_at, resolved_at, resolution)
				VALUES (?, ?, 'high', 'resolved', 1, ?, ?, 'recovered')`, r[0], r[1], db.FormatTime(at("10-22 00:00")), db.FormatTime(at("10-22 01:00"))); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p := params()
	p.Label = "role=db"
	rep, err := Compute(ctx, d, p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, o := range rep.ByObject {
		got[o.Object] = true
	}
	if !got["container:db/cache"] || !got["threshold:9"] || got["container:ghost/x"] {
		t.Errorf("objects of role=db: %v", got)
	}
}

// A recovery that ended less than 24 h before the end of the period, or before now, is not counted
// for "did the fix hold": it has had no time to fail again (#515).
func TestFixHeldCountsOnlySettledRecoveries(t *testing.T) {
	to := at("10-24 12:00")
	res := func(opened string, resolved time.Time) row {
		return row{root: "host:web", opened: at(opened), resolved: &resolved, resolution: "recovered", state: "resolved"}
	}
	old, young := res("10-20 08:00", at("10-20 09:00")), res("10-24 10:00", to.Add(-time.Hour))
	refire := row{root: "host:web", opened: at("10-20 12:00"), state: "open"}
	same := []row{old, refire, young}
	byRoot := map[string][]row{"host:web": same}
	p := period{at("09-24 12:00"), to}
	got := count(same, byRoot, nil, p, to)
	if got.fixResolved != 1 || got.fixFailed != 1 {
		t.Errorf("period end: resolved %d failed %d, want 1 and 1", got.fixResolved, got.fixFailed)
	}
	// Seen a day later, the period's end still bounds it; seen earlier than its end, now does.
	if got = count(same, byRoot, nil, p, to.Add(24*time.Hour)); got.fixResolved != 1 {
		t.Errorf("a day later: resolved %d, want 1", got.fixResolved)
	}
	if got = count(same, byRoot, nil, p, at("10-21 12:00")); got.fixResolved != 1 {
		t.Errorf("now before the end: resolved %d, want 1", got.fixResolved)
	}
	if got = count(same, byRoot, nil, p, at("10-20 20:00")); got.fixResolved != 0 {
		t.Errorf("now too early: resolved %d, want 0", got.fixResolved)
	}
}
