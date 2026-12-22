// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
)

func hook(t *testing.T, s *Service, name string, enabled bool) {
	t.Helper()
	if _, _, err := s.Store.Create(ctx, Channel{Name: name, Kind: Webhook, URL: "https://hooks.example.com/" + name, Enabled: enabled}, ""); err != nil {
		t.Fatal(err)
	}
}

// reached lists the channels that have a delivery of the incident, sorted.
func reached(t *testing.T, s *Service, incidentID int64) []string {
	t.Helper()
	rows, err := s.DB.Read().Query(`SELECT DISTINCT c.name FROM deliveries d JOIN channels c ON c.id = d.channel_id
		WHERE d.incident_id = ? ORDER BY c.name`, incidentID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func labelled(t *testing.T, s *Service, host, labels string) {
	t.Helper()
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO hosts (name, address, labels, created_at, updated_at) VALUES (?, '192.0.2.1', ?, 'x', 'x')`, host, labels)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func incidentOf(id int64, host, severity string) incident.Snapshot {
	sn := snapshot(host, 0)
	sn.ID, sn.Severity = id, severity
	return sn
}

func TestRotation(t *testing.T) {
	sao := "America/Sao_Paulo"
	mon := Schedule{Name: "ops", Timezone: sao, Weekday: 1, Handover: "09:00", StartsOn: "2026-11-02", Members: make([]Member, 3)}
	at := func(sc Schedule, y int, m time.Month, d, h, min int) Shift {
		t.Helper()
		loc, _ := time.LoadLocation(sc.Timezone)
		sh, ok := sc.At(time.Date(y, m, d, h, min, 0, 0, loc))
		if !ok {
			t.Fatal("no shift")
		}
		return sh
	}
	for name, c := range map[string]struct {
		y      int
		m      time.Month
		d, h   int
		min    int
		member int
	}{
		"the first week":            {2026, 11, 2, 9, 0, 0},
		"just before the hand-over": {2026, 11, 9, 8, 59, 0},
		"at the hand-over":          {2026, 11, 9, 9, 0, 1},
		"a Sunday, still that week": {2026, 11, 15, 12, 0, 1},
		"the next Monday morning":   {2026, 11, 16, 8, 59, 1},
		"after the last member":     {2026, 11, 23, 9, 0, 0},
		"before the start":          {2026, 10, 28, 12, 0, 2},
	} {
		if got := at(mon, c.y, c.m, c.d, c.h, c.min).Member; got != c.member {
			t.Errorf("%s: member %d, want %d", name, got, c.member)
		}
	}
	// A rotation that starts on a Wednesday begins at the Monday hand-over after it.
	wed := mon
	wed.StartsOn = "2026-11-04"
	if got := at(wed, 2026, 11, 9, 9, 0).Member; got != 0 {
		t.Errorf("start on a Wednesday: first hand-over member %d", got)
	}
	// The hand-over keeps its wall-clock time across a daylight-saving change: Lisbon leaves
	// summer time on 2026-10-25, so that week is an hour longer.
	lis := Schedule{Name: "pt", Timezone: "Europe/Lisbon", Weekday: 1, Handover: "09:00", StartsOn: "2026-10-19", Members: make([]Member, 2)}
	sh := at(lis, 2026, 10, 20, 12, 0)
	if sh.End.Sub(sh.Start) != 7*24*time.Hour+time.Hour || sh.End.In(sh.End.Location()).Hour() != 9 {
		t.Errorf("DST week: %v to %v", sh.Start, sh.End)
	}
	next, _ := lis.Next(sh.Start.Add(time.Hour))
	if next.Member != 1 || !next.Start.Equal(sh.End) {
		t.Errorf("next shift: %+v", next)
	}
	for _, bad := range []Schedule{{}, {Timezone: "Mars/Olympus", Handover: "09:00", StartsOn: "2026-11-02", Members: make([]Member, 1)}} {
		if _, ok := bad.At(time.Now()); ok {
			t.Errorf("a rotation that cannot be worked out gave a shift: %+v", bad)
		}
	}
}

func TestRoutingDefaultReachesEveryChannel(t *testing.T) {
	s, _ := newService(t)
	hook(t, s, "a", true)
	hook(t, s, "b", true)
	hook(t, s, "off", false)
	enqueue(t, s, incident.EventOpened, incidentOf(1, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("no rules: %v", got)
	}
	// A channel created later still hears the rest of an incident that had no rules: today's behaviour.
	hook(t, s, "late", true)
	enqueue(t, s, incident.EventResolved, incidentOf(1, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"a", "b", "late"}) {
		t.Errorf("after a channel was added: %v", got)
	}
	// Epiak's own messages have no incident and go to everyone.
	if err := s.EnqueueLifecycle(ctx, "started", 0); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = s.DB.Read().QueryRow(`SELECT COUNT(*) FROM deliveries WHERE incident_id IS NULL`).Scan(&n)
	if n != 3 {
		t.Errorf("lifecycle deliveries: %d, want 3", n)
	}
}

func TestRoutingRules(t *testing.T) {
	s, _ := newService(t)
	for _, n := range []string{"telegram", "ntfy", "email", "other"} {
		hook(t, s, n, true)
	}
	labelled(t, s, "prod1", `{"env":"prod"}`)
	labelled(t, s, "dev1", `{"env":"dev"}`)
	_, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{
		{Severities: []string{"critical"}, Labels: map[string]string{"env": "prod"}, Channels: []string{"telegram", "ntfy"}},
		{Severities: []string{"medium"}, Channels: []string{"email"}},
		{Labels: map[string]string{"env": ""}, Severities: []string{"high"}, Channels: []string{"other"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		host, sev string
		want      []string
	}{
		{"prod1", "critical", []string{"ntfy", "telegram"}},
		{"dev1", "critical", []string{"email", "ntfy", "other", "telegram"}}, // no rule matches: every channel
		{"prod1", "medium", []string{"email"}},
		{"dev1", "high", []string{"other"}}, // the label exists, any value
	} {
		id := int64(i + 1)
		enqueue(t, s, incident.EventOpened, incidentOf(id, c.host, c.sev))
		got := reached(t, s, id)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %s: %v, want %v", c.host, c.sev, got, c.want)
		}
	}
	// A matching rule whose channels are all disabled falls back to every channel.
	c := mustGet(t, s, "email")
	c.Enabled = false
	if _, _, err := s.Store.Update(ctx, c, "", false); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, incidentOf(10, "prod1", "medium"))
	if got := reached(t, s, 10); !slices.Equal(got, []string{"ntfy", "other", "telegram"}) {
		t.Errorf("rule with nothing enabled: %v", got)
	}
}

func mustGet(t *testing.T, s *Service, name string) Channel {
	t.Helper()
	c, err := s.Store.GetByName(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRoutingKeepsAnIncidentsRecipients(t *testing.T) {
	s, _ := newService(t)
	hook(t, s, "a", true)
	hook(t, s, "b", true)
	if _, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{{Channels: []string{"a"}}}}); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, incidentOf(1, "pve1", "critical"))
	// The rules change; the reminder and the recovery of the open incident still go to a.
	if _, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{{Channels: []string{"b"}}}}); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventReminder, incidentOf(1, "pve1", "critical"))
	enqueue(t, s, incident.EventResolved, incidentOf(1, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"a"}) {
		t.Errorf("open incident changed recipients: %v", got)
	}
	enqueue(t, s, incident.EventOpened, incidentOf(2, "pve1", "critical"))
	if got := reached(t, s, 2); !slices.Equal(got, []string{"b"}) {
		t.Errorf("a new incident: %v", got)
	}
}

func TestRoutingToWhoeverIsOnCall(t *testing.T) {
	s, clk := newService(t) // 2026-10-14 03:11 UTC, a Wednesday
	for _, n := range []string{"ana-tg", "bruno-mail", "all"} {
		hook(t, s, n, true)
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO users (username, password_hash, role, created_at, updated_at) VALUES ('ana', 'x', 'admin', 'x', 'x')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Store.SetRouting(ctx, Routing{
		Schedules: []Schedule{{Name: "night", Timezone: "UTC", Weekday: 1, Handover: "09:00", Members: []Member{
			{User: "ana", Channels: []string{"ana-tg"}}, {Channels: []string{"bruno-mail"}}}}},
		Rules: []Rule{{Severities: []string{"critical"}, OnCall: []string{"night"}, Channels: []string{"all"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Schedules[0].StartsOn != "2026-10-12" { // the Monday hand-over before now: Ana is on call now
		t.Errorf("default start: %q", r.Schedules[0].StartsOn)
	}
	on, err := s.Store.OnCall(ctx)
	if err != nil || len(on) != 1 || on[0].Now.Member.User != "ana" || on[0].Next.Member.Label() != "bruno-mail" ||
		!on[0].Next.Start.Equal(time.Date(2026, 10, 19, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("who is on call: %+v %v", on, err)
	}
	enqueue(t, s, incident.EventOpened, incidentOf(1, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"all", "ana-tg"}) {
		t.Errorf("on call Ana: %v", got)
	}
	// The hand-over comes in the middle of the incident: its reminder still goes to Ana.
	clk.Advance(7 * 24 * time.Hour)
	enqueue(t, s, incident.EventReminder, incidentOf(1, "pve1", "critical"))
	enqueue(t, s, incident.EventOpened, incidentOf(2, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"all", "ana-tg"}) {
		t.Errorf("reminder after the hand-over: %v", got)
	}
	if got := reached(t, s, 2); !slices.Equal(got, []string{"all", "bruno-mail"}) {
		t.Errorf("on call Bruno: %v", got)
	}
}

func TestRoutingValidation(t *testing.T) {
	s, _ := newService(t)
	hook(t, s, "a", true)
	ok := Schedule{Name: "s", Timezone: "UTC", Weekday: 1, Handover: "09:00", Members: []Member{{Channels: []string{"a"}}}}
	with := func(f func(*Schedule)) Schedule { c := ok; c.Members = slices.Clone(ok.Members); f(&c); return c }
	for name, c := range map[string]struct {
		in   Routing
		code string
	}{
		"severity":      {Routing{Rules: []Rule{{Severities: []string{"urgent"}, Channels: []string{"a"}}}}, "invalid_severity"},
		"no target":     {Routing{Rules: []Rule{{Severities: []string{"high"}}}}, "rule_no_target"},
		"channel":       {Routing{Rules: []Rule{{Channels: []string{"nope"}}}}, "unknown_channel"},
		"schedule":      {Routing{Rules: []Rule{{OnCall: []string{"nope"}}}}, "unknown_schedule"},
		"label":         {Routing{Rules: []Rule{{Labels: map[string]string{"a=b": "c"}, Channels: []string{"a"}}}}, "invalid_label_name"},
		"zone":          {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Timezone = "Mars/Olympus" })}}, "invalid_timezone"},
		"weekday":       {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Weekday = 7 })}}, "invalid_weekday"},
		"handover":      {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Handover = "9am" })}}, "invalid_handover"},
		"date":          {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.StartsOn = "2026-13-40" })}}, "invalid_date"},
		"no members":    {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Members = nil })}}, "schedule_no_members"},
		"no channels":   {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Members = []Member{{User: ""}} })}}, "member_no_channels"},
		"unknown user":  {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Members = []Member{{User: "ghost", Channels: []string{"a"}}} })}}, "unknown_user"},
		"duplicate":     {Routing{Schedules: []Schedule{ok, ok}}, "name_taken"},
		"member's chan": {Routing{Schedules: []Schedule{with(func(x *Schedule) { x.Members = []Member{{Channels: []string{"nope"}}} })}}, "unknown_channel"},
	} {
		_, err := s.Store.SetRouting(ctx, c.in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Code != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
	// Nothing was stored by the refusals; the whole routing can be emptied again.
	if r, err := s.Store.Routing(ctx); err != nil || len(r.Rules)+len(r.Schedules) != 0 {
		t.Errorf("after refusals: %+v %v", r, err)
	}
	// A deleted channel drops out of a rule; the rule's incident falls back to every channel.
	hook(t, s, "b", true)
	if _, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{{Channels: []string{"a"}}}}); err != nil {
		t.Fatal(err)
	}
	a := mustGet(t, s, "a")
	if err := s.Store.Delete(ctx, a.ID, a.Version); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, incidentOf(1, "pve1", "critical"))
	if got := reached(t, s, 1); !slices.Equal(got, []string{"b"}) {
		t.Errorf("rule whose channel was deleted: %v", got)
	}
}

// A rule on a host's labels reaches everything that belongs to the host: its micro-outages, its
// containers, its Docker engine and the limits of a package on it.
func TestRoutingLabelsReachWhatBelongsToTheHost(t *testing.T) {
	s, _ := newService(t)
	for _, n := range []string{"pager", "mail"} {
		hook(t, s, n, true)
	}
	labelled(t, s, "prod1", `{"env":"prod"}`)
	if _, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{
		{Labels: map[string]string{"env": "prod"}, Channels: []string{"pager"}},
		{Channels: []string{"mail"}},
	}}); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct{ root, name string }{
		{"host:prod1/blips", "prod1"},
		{"container:prod1/blog", "blog"},
		{"docker:prod1", "prod1"},
		{"threshold:7/0123456789abcdef", "@linux_filesystem_used|prod1|/var"},
		{"container:other1/blog", "blog"}, // a host with no labels: the catch-all
	} {
		sn := incidentOf(int64(i+1), "prod1", "critical")
		sn.Root, sn.RootName = c.root, c.name
		enqueue(t, s, incident.EventOpened, sn)
		want := []string{"pager"}
		if c.root == "container:other1/blog" {
			want = []string{"mail"}
		}
		if got := reached(t, s, sn.ID); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", c.root, got, want)
		}
	}
}
