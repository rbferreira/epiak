// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no time zone database: %v", err)
	}
	return loc
}

// The window maths of spec 080: crossing midnight, weekdays, the day a window starts, the zone, and
// the two daylight-saving days.
func TestQuietWindows(t *testing.T) {
	ny := zone(t, "America/New_York")
	sp := zone(t, "America/Sao_Paulo")
	night := Quiet{From: "23:00", To: "07:00"}
	day := Quiet{From: "09:00", To: "17:00", Days: []int{1}}     // Mondays, same day
	weekend := Quiet{From: "22:00", To: "06:00", Days: []int{6}} // starts on Saturday night, ends Sunday
	at := func(loc *time.Location, y int, m time.Month, d, h, mi int) time.Time {
		return time.Date(y, m, d, h, mi, 0, 0, loc)
	}
	for _, c := range []struct {
		name string
		q    Quiet
		loc  *time.Location
		t    time.Time
		want bool
	}{
		{"before the start", night, time.UTC, at(time.UTC, 2026, 10, 14, 22, 59), false},
		{"at the start", night, time.UTC, at(time.UTC, 2026, 10, 14, 23, 0), true},
		{"after midnight", night, time.UTC, at(time.UTC, 2026, 10, 15, 3, 0), true},
		{"the last minute", night, time.UTC, at(time.UTC, 2026, 10, 15, 6, 59), true},
		{"at the end", night, time.UTC, at(time.UTC, 2026, 10, 15, 7, 0), false},
		{"midday", night, time.UTC, at(time.UTC, 2026, 10, 15, 12, 0), false},
		{"same-day window, inside", day, time.UTC, at(time.UTC, 2026, 10, 12, 10, 0), true},     // a Monday
		{"same-day window, wrong day", day, time.UTC, at(time.UTC, 2026, 10, 13, 10, 0), false}, // a Tuesday
		{"weekend night, Saturday", weekend, time.UTC, at(time.UTC, 2026, 10, 17, 23, 0), true},
		{"weekend night, Sunday morning belongs to Saturday's window", weekend, time.UTC, at(time.UTC, 2026, 10, 18, 5, 0), true},
		{"weekend night, Sunday night is not", weekend, time.UTC, at(time.UTC, 2026, 10, 18, 23, 0), false},
		{"weekend night, Friday night is not", weekend, time.UTC, at(time.UTC, 2026, 10, 16, 23, 0), false},
		{"Monday morning after a Sunday night with only Saturday chosen", weekend, time.UTC, at(time.UTC, 2026, 10, 19, 5, 0), false},
		// The zone decides, not the machine: 02:00 UTC is 23:00 the evening before in Sao Paulo (UTC-3).
		{"zone: 02:00 UTC is evening in Sao Paulo", night, sp, time.Date(2026, 10, 14, 2, 0, 0, 0, time.UTC), true},
		{"zone: 12:00 UTC is 09:00 in Sao Paulo", night, sp, time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC), false},
		// The night the clocks go back (2026-11-01 02:00 EDT -> 01:00 EST) is an hour longer.
		{"fall back: 06:30 EST is still quiet", night, ny, time.Date(2026, 11, 1, 11, 30, 0, 0, time.UTC), true},
		{"fall back: 07:00 EST has ended", night, ny, time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), false},
		{"fall back: the repeated hour is quiet", night, ny, time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), true},
		// The night the clocks go forward (2026-03-08 02:00 EST -> 03:00 EDT) is an hour shorter.
		{"spring forward: 06:59 EDT is quiet", night, ny, time.Date(2026, 3, 8, 10, 59, 0, 0, time.UTC), true},
		{"spring forward: 07:00 EDT has ended", night, ny, time.Date(2026, 3, 8, 11, 0, 0, 0, time.UTC), false},
		{"spring forward: 23:00 EST the evening before starts it", night, ny, time.Date(2026, 3, 8, 4, 0, 0, 0, time.UTC), true},
	} {
		if got := c.q.Active(c.t, c.loc); got != c.want {
			t.Errorf("%s: Active = %v, want %v", c.name, got, c.want)
		}
	}
	// The window reports its own end, which is where the digest is due.
	_, end, ok := night.Window(time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), ny)
	if !ok || !end.Equal(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("end of the fall-back night = %v %v, want 12:00 UTC", end, ok)
	}
}

// The policy for a window that touches a daylight-saving change (spec 080): one stretch, from the
// first moment the clock reads From to the last moment it reads To; a time the clock skipped means
// the moment it jumped.
func TestQuietWindowsAtDaylightSavingEdges(t *testing.T) {
	ny := zone(t, "America/New_York")
	utc := func(h, m int) time.Time { return time.Date(2026, 11, 1, h, m, 0, 0, time.UTC) }
	inRepeat := Quiet{From: "01:00", To: "01:30"} // 01:00-02:00 is lived twice on 2026-11-01
	for _, c := range []struct {
		name string
		t    time.Time
		want bool
	}{
		{"before the first 01:00", utc(4, 59), false},
		{"the first 01:00 EDT starts it", utc(5, 0), true},
		{"the first 01:40 EDT, between the two readings, is inside: one stretch", utc(5, 40), true},
		{"the second 01:10 EST is inside", utc(6, 10), true},
		{"the second 01:30 EST ends it", utc(6, 30), false},
	} {
		if got := inRepeat.Active(c.t, ny); got != c.want {
			t.Errorf("repeated hour, %s: %v, want %v", c.name, got, c.want)
		}
	}
	spring := func(h, m int) time.Time { return time.Date(2026, 3, 8, h, m, 0, 0, time.UTC) } // 02:00 EST -> 03:00 EDT at 07:00Z
	from := Quiet{From: "02:30", To: "04:00"}                                                 // the start is skipped by the clock
	to := Quiet{From: "01:00", To: "02:30"}                                                   // the end is skipped by the clock
	for _, c := range []struct {
		name string
		q    Quiet
		t    time.Time
		want bool
	}{
		{"a start in the gap: nothing before the jump", from, spring(6, 59), false},
		{"a start in the gap: begins at the jump", from, spring(7, 0), true},
		{"a start in the gap: runs to 04:00 EDT", from, spring(7, 59), true},
		{"a start in the gap: ends at 04:00 EDT", from, spring(8, 0), false},
		{"an end in the gap: begins at 01:00 EST", to, spring(6, 0), true},
		{"an end in the gap: still on just before the jump", to, spring(6, 59), true},
		{"an end in the gap: over at the jump", to, spring(7, 0), false},
	} {
		if got := c.q.Active(c.t, ny); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// The end the channel wakes at is the same instant.
	if _, end, ok := to.Window(spring(6, 30), ny); !ok || !end.Equal(spring(7, 0)) {
		t.Errorf("end = %v %v, want the jump at 07:00Z", end, ok)
	}
	// A zone with no daylight saving is untouched, and so is a window that is nowhere near a change.
	if !(Quiet{From: "01:00", To: "01:30"}).Active(time.Date(2026, 11, 1, 1, 10, 0, 0, time.UTC), time.UTC) {
		t.Error("UTC: 01:10 should be inside 01:00-01:30")
	}
}

func TestQuietValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		q    Quiet
		code string
	}{
		{"fine", Quiet{From: "23:00", To: "07:00", Days: []int{5, 6, 5}, AlwaysFrom: "high"}, ""},
		{"defaults", Quiet{From: "00:00", To: "06:30"}, ""},
		{"bad start", Quiet{From: "25:00", To: "07:00"}, "invalid_quiet_time"},
		{"no end", Quiet{From: "22:00"}, "invalid_quiet_time"},
		{"empty window", Quiet{From: "07:00", To: "07:00"}, "invalid_quiet_time"},
		{"bad day", Quiet{From: "22:00", To: "07:00", Days: []int{7}}, "invalid_quiet_days"},
		{"bad line", Quiet{From: "22:00", To: "07:00", AlwaysFrom: "info"}, "invalid_choice"},
		{"a line that holds nothing", Quiet{From: "22:00", To: "07:00", AlwaysFrom: "medium"}, "invalid_choice"},
	} {
		q := c.q
		err := q.normalize()
		var fe *FieldError
		switch {
		case c.code == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.code != "" && (err == nil || !asFieldError(err, &fe) || fe.Code != c.code):
			t.Errorf("%s: %v, want %s", c.name, err, c.code)
		}
	}
	q := Quiet{From: "22:00", To: "07:00", Days: []int{3, 1, 3}}
	_ = q.normalize()
	if len(q.Days) != 2 || q.Days[0] != 1 || q.AlwaysFrom != inventory.Critical {
		t.Errorf("normalized: %+v", q)
	}
	all := Quiet{From: "22:00", To: "07:00", Days: []int{0, 1, 2, 3, 4, 5, 6}}
	_ = all.normalize()
	if len(all.Days) != 0 {
		t.Errorf("seven days is every day: %+v", all)
	}
}

func asFieldError(err error, out **FieldError) bool {
	return errors.As(err, out)
}

func TestQuietHolds(t *testing.T) {
	q := Quiet{From: "23:00", To: "07:00"}
	for sev, want := range map[string]bool{"critical": false, "high": true, "medium": true, "info": true} {
		if q.Holds(sev) != want {
			t.Errorf("critical line, %s: Holds = %v", sev, !want)
		}
	}
	q.AlwaysFrom = "high"
	if q.Holds("high") || q.Holds("critical") || !q.Holds("medium") {
		t.Error("high line")
	}
}

type recorder struct {
	mu     sync.Mutex
	events []string
	texts  []string
}

func (r *recorder) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		var body struct {
			Event string `json:"event"`
			Text  string `json:"text"`
		}
		_ = json.Unmarshal(b, &body)
		r.mu.Lock()
		r.events, r.texts = append(r.events, body.Event), append(r.texts, body.Text)
		r.mu.Unlock()
	})
}

func (r *recorder) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func sevSnapshot(id int64, name, severity string) incident.Snapshot {
	s := snapshot(name, 0)
	s.ID, s.Root, s.Severity = id, "host:"+name, severity
	return s
}

func states(t *testing.T, s *Service) map[string]int {
	t.Helper()
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT state, COUNT(*) FROM deliveries GROUP BY state`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			t.Fatal(err)
		}
		out[st] = n
	}
	return out
}

// During the window a high incident is held and a critical one goes through; at the end of the
// window one digest says what is still open and what opened and closed meanwhile.
func TestQuietHoursHoldTheLowerAndSendOneDigest(t *testing.T) {
	s, clk := newService(t) // 2026-10-14 03:11 UTC: inside 23:00-07:00
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	var audited []string
	s.Digested = func(_ context.Context, channel string, held, incidents int) {
		audited = append(audited, channel+":"+itoa(int64(held))+":"+itoa(int64(incidents)))
	}
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))       // stays open
	enqueue(t, s, incident.EventReminder, sevSnapshot(1, "web1", inventory.High))     // folded
	enqueue(t, s, incident.EventOpened, sevSnapshot(2, "cache1", inventory.Medium))   // opens and
	enqueue(t, s, incident.EventResolved, sevSnapshot(2, "cache1", inventory.Medium)) // closes while quiet
	enqueue(t, s, incident.EventOpened, sevSnapshot(3, "db1", inventory.Critical))    // passes
	enqueue(t, s, incident.EventCause, sevSnapshot(1, "web1", inventory.High))        // dropped from the digest
	chans, _ := s.Store.Enabled(ctx)

	next, err := s.Drain(ctx, chans[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.seen(); len(got) != 1 || got[0] != "opened" {
		t.Fatalf("sent during the window: %v, want only the critical opening", got)
	}
	if want := time.Date(2026, 10, 14, 7, 0, 0, 0, time.UTC); !next.Equal(want) {
		t.Errorf("the channel wakes at %v, want the end of the window %v", next, want)
	}
	if st := states(t, s); st["held"] != 5 || st["sent"] != 1 || st["pending"] != 0 {
		t.Fatalf("states: %v", st)
	}
	if st := s.Status(ctx, chans[0].ID); st.Held != 5 {
		t.Errorf("status held = %d", st.Held)
	}

	// Still inside the window an hour later: nothing leaves.
	clk.Advance(time.Hour)
	if _, err := s.Drain(ctx, chans[0]); err != nil || len(rec.seen()) != 1 {
		t.Fatalf("a drain inside the window sent %v (%v)", rec.seen(), err)
	}

	// The window ends: one digest, and what it carried is marked.
	clk.Advance(time.Date(2026, 10, 14, 7, 0, 0, 0, time.UTC).Sub(clk.Now()))
	next, err = s.Drain(ctx, chans[0])
	if err != nil || !next.IsZero() {
		t.Fatalf("after the window: %v %v", next, err)
	}
	if got := rec.seen(); len(got) != 2 || got[1] != "digest" {
		t.Fatalf("sent: %v, want the critical opening and one digest", got)
	}
	text := rec.texts[1]
	for _, want := range []string{"Still open: 1", "Resolved meanwhile: 1", "web1", "cache1", "https://epiak.example.com/incidents/1"} {
		if !strings.Contains(text, want) {
			t.Errorf("the digest lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "db1") {
		t.Errorf("the digest repeats what was sent at once:\n%s", text)
	}
	// The opened-and-resolved incident is one line, as resolved, never as open.
	resolvedAt := strings.Index(text, "Resolved while quiet")
	if resolvedAt < 0 || strings.Count(text, "cache1") != 1 || !strings.Contains(text[resolvedAt:], "cache1") {
		t.Errorf("cache1 should be mentioned once, as resolved:\n%s", text)
	}
	if st := states(t, s); st["digested"] != 5 || st["sent"] != 2 || st["held"] != 0 {
		t.Errorf("states after: %v", st)
	}
	if len(audited) != 1 || audited[0] != "hook:5:2" {
		t.Errorf("audit hook: %v", audited)
	}
	// Nothing more leaves on the next drain.
	if _, err := s.Drain(ctx, chans[0]); err != nil || len(rec.seen()) != 2 {
		t.Errorf("a second digest left: %v", rec.seen())
	}
}

// Outside the window nothing is held, and a channel with no quiet hours never holds.
func TestQuietHoursOutsideTheWindowAndWithout(t *testing.T) {
	s, clk := newService(t)
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Store.Create(ctx, Channel{Name: "plain", Kind: Webhook, URL: srv.URL, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))
	chans, _ := s.Store.Enabled(ctx)
	for _, ch := range chans {
		if ch.Name == "hook" {
			clk.Advance(5 * time.Hour) // 08:11 UTC: the window is over
		}
		if _, err := s.Drain(ctx, ch); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.seen(); len(got) != 2 {
		t.Errorf("sent %v, want both channels to send", got)
	}
	if st := states(t, s); st["held"] != 0 || st["sent"] != 2 {
		t.Errorf("states: %v", st)
	}
}

// Epiak's own messages are never held, and a channel that stops being quiet while it holds
// releases the digest.
func TestQuietHoursOwnMessagesAndRemoval(t *testing.T) {
	s, _ := newService(t)
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	created, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueLifecycle(ctx, "started", 0); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	if got := rec.seen(); len(got) != 1 || got[0] != "started" {
		t.Fatalf("sent %v, want only Epiak's own message", got)
	}
	created.QuietHours = nil
	if _, _, err := s.Store.Update(ctx, created, "", false); err != nil {
		t.Fatal(err)
	}
	chans, _ = s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	if got := rec.seen(); len(got) != 2 || got[1] != "digest" {
		t.Errorf("after removing the quiet hours: %v", got)
	}
}

func TestQuietHoursAreStoredWithTheChannel(t *testing.T) {
	s, _ := newService(t)
	c, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: "https://hooks.example.com/x", Enabled: true,
		QuietHours: &Quiet{From: "22:00", To: "06:00", Days: []int{5, 6}, AlwaysFrom: "high"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Store.Get(ctx, c.ID)
	if err != nil || got.QuietHours == nil || got.QuietHours.To != "06:00" || got.QuietHours.AlwaysFrom != "high" || len(got.QuietHours.Days) != 2 {
		t.Fatalf("stored: %+v %v", got.QuietHours, err)
	}
	_, _, err = s.Store.Create(ctx, Channel{Name: "bad", Kind: Webhook, URL: "https://hooks.example.com/y", Enabled: true,
		QuietHours: &Quiet{From: "22:00", To: "22:00"}}, "")
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Code != "invalid_quiet_time" {
		t.Errorf("an empty window: %v", err)
	}
}

// Removing the quiet hours mid-window is felt by the running channel loop, not only by a drain
// called by hand: the update restarts the loop and the digest leaves at once, not at the old end.
func TestRemovingQuietHoursReleasesTheDigestThroughTheRunningLoop(t *testing.T) {
	s, _ := newService(t) // 03:11 UTC, inside 23:00-07:00
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	created, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()
	for len(s.wakersSnapshot()) < 1 {
		time.Sleep(time.Millisecond)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))
	s.Committed()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s (sent %v, states %v)", what, rec.seen(), states(t, s))
			}
		}
	}
	waitFor("the notice to be held", func() bool { return states(t, s)["held"] == 1 })
	if got := rec.seen(); len(got) != 0 {
		t.Fatalf("sent during the window: %v", got)
	}
	created.QuietHours = nil
	if _, _, err := s.Store.Update(ctx, created, "", false); err != nil {
		t.Fatal(err)
	}
	s.Wake() // what the monitoring apply does after a channel is changed through the API
	waitFor("the digest", func() bool { return len(rec.seen()) == 1 })
	if got := rec.seen(); got[0] != "digest" {
		t.Errorf("sent %v, want one digest", got)
	}
}

// A digest with nothing to say is not sent, and is not audited as sent either.
func TestAnEmptyDigestIsNotAudited(t *testing.T) {
	s, clk := newService(t)
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	var audited int
	s.Digested = func(context.Context, string, int, int) { audited++ }
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, ""); err != nil {
		t.Fatal(err)
	}
	// Only the model's edit of an opening is held: a digest has nothing to say about it.
	enqueue(t, s, incident.EventCause, sevSnapshot(1, "web1", inventory.High))
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	if st := states(t, s); st["held"] != 1 {
		t.Fatalf("states: %v", st)
	}
	clk.Advance(5 * time.Hour) // the window is over
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	if got := rec.seen(); len(got) != 0 {
		t.Errorf("sent %v, want nothing", got)
	}
	if st := states(t, s); st["digested"] != 1 || st["held"] != 0 {
		t.Errorf("states after: %v", st)
	}
	if audited != 0 {
		t.Errorf("%d digest audit entries for a digest that was never sent", audited)
	}
}

// The digest says what is open now: an incident that closed while the channel was not told is listed
// as resolved, not as "still open".
func TestDigestReadsTheIncidentsStateNow(t *testing.T) {
	s, clk := newService(t) // 03:11 UTC, inside 23:00-07:00
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))
	enqueue(t, s, incident.EventOpened, sevSnapshot(2, "cache1", inventory.High))
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	// Incident 1 closes with no resolved delivery for this channel.
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE incidents SET state = 'resolved', resolved_at = ? WHERE id = 1`, db.FormatTime(clk.Now().Add(time.Hour)))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(5 * time.Hour)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	text := rec.texts[len(rec.texts)-1]
	if !strings.Contains(text, "Still open: 1") || !strings.Contains(text, "Resolved meanwhile: 1") || strings.Count(text, "web1") != 1 ||
		strings.Index(text, "web1") < strings.Index(text, "Resolved while quiet") {
		t.Errorf("the digest:\n%s", text)
	}
}

// A closing that is committed after the window ends but before the channel wakes leaves before the
// digest; the digest, built from the incident's state, does not say it is still open.
func TestDigestAfterAClosingThatLeftFirst(t *testing.T) {
	s, clk := newService(t) // 03:11 UTC, inside 23:00-07:00
	rec := &recorder{}
	srv := httptest.NewServer(rec.handler())
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true,
		QuietHours: &Quiet{From: "23:00", To: "07:00"}}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, sevSnapshot(1, "web1", inventory.High))
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	clk.Advance(5 * time.Hour) // the window is over, the loop has not woken yet
	enqueue(t, s, incident.EventResolved, sevSnapshot(1, "web1", inventory.High))
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE incidents SET state = 'resolved', resolved_at = ? WHERE id = 1`, db.FormatTime(clk.Now()))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	if got := rec.seen(); len(got) != 2 || got[0] != "resolved" || got[1] != "digest" {
		t.Fatalf("sent %v", got)
	}
	if text := rec.texts[1]; strings.Contains(text, "Still open (") {
		t.Errorf("the digest after the closing says it is still open:\n%s", text)
	}
}
