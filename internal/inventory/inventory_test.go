// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

func newStore(t testing.TB) *Store {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return New(d, clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)), sealer)
}

func mustHost(t testing.TB, s *Store, name string, deps ...string) Host {
	t.Helper()
	h, err := s.CreateHost(ctx, Host{Name: name, Address: "192.0.2.1", DependsOn: deps}, true)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return h
}

func TestHostGetsAPingCheck(t *testing.T) {
	s := newStore(t)
	h := mustHost(t, s, "web1")
	if h.HostCheck == nil || *h.HostCheck != "ping" || h.Version != 1 {
		t.Fatalf("host: %+v", h)
	}
	cs, err := s.ListChecks(ctx, "web1")
	if err != nil || len(cs) != 1 {
		t.Fatalf("checks: %+v %v", cs, err)
	}
	c := cs[0]
	if c.Type != TypePing || c.Params.Address != "" || c.Severity != Critical || c.IntervalS != 30 ||
		c.TimeoutS != 10 || c.ConfirmS != 60 || !c.Flapping || !c.Reminders {
		t.Errorf("ping check: %+v", c)
	}
	en, _ := s.Enabled(ctx)
	if len(en) != 1 || !en[0].IsHostCheck || en[0].ReportKey() != "host:web1" || en[0].Params.Address != "192.0.2.1" {
		t.Errorf("enabled: %+v", en)
	}
	// The check follows its host to a new address; one with an address of its own stays put.
	if _, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "other", Type: TypeTCP, Enabled: true,
		Params: Params{Address: "192.0.2.99", Port: 22}}, ""); err != nil {
		t.Fatal(err)
	}
	h.Address = "192.0.2.2"
	if _, err := s.UpdateHost(ctx, h); err != nil {
		t.Fatal(err)
	}
	en, _ = s.Enabled(ctx)
	if len(en) != 2 || en[0].Params.Address != "192.0.2.99" || en[1].Params.Address != "192.0.2.2" {
		t.Errorf("after the host moved: %+v", en)
	}
	if _, err := s.CreateHost(ctx, Host{Name: "bare", Address: "2001:db8::1"}, false); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.GetHost(ctx, "bare"); h.HostCheck != nil {
		t.Errorf("a host created without ping has a host check: %v", *h.HostCheck)
	}
}

func TestValidation(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	for name, tc := range map[string]struct {
		host  Host
		field string
	}{
		"name":     {Host{Name: "Web 1", Address: "192.0.2.1"}, "name"},
		"address":  {Host{Name: "a", Address: "http://192.0.2.1"}, "address"},
		"label":    {Host{Name: "b", Address: "192.0.2.1", Labels: map[string]string{"__x": "1"}}, "labels"},
		"reserved": {Host{Name: "c", Address: "192.0.2.1", Labels: map[string]string{"host": "1"}}, "labels"},
		"unknown":  {Host{Name: "d", Address: "192.0.2.1", DependsOn: []string{"nope"}}, "depends_on"},
	} {
		_, err := s.CreateHost(ctx, tc.host, false)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.CreateHost(ctx, Host{Name: "web1", Address: "192.0.2.2"}, true); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate: %v", err)
	}
	checks := map[string]struct {
		c     Check
		field string
	}{
		"type":       {Check{Host: "web1", Name: "x", Type: "smtp"}, "type"},
		"port":       {Check{Host: "web1", Name: "x", Type: TypeTCP}, "params.port"},
		"url":        {Check{Host: "web1", Name: "x", Type: TypeHTTP, Params: Params{URL: "ftp://example.com"}}, "params.url"},
		"status":     {Check{Host: "web1", Name: "x", Type: TypeHTTP, Params: Params{URL: "https://example.com", ExpectedStatus: "2xx"}}, "params.expected_status"},
		"regex":      {Check{Host: "web1", Name: "x", Type: TypeHTTP, Params: Params{URL: "https://example.com", ContentMatch: "regex", ExpectedContent: "("}}, "params.expected_content"},
		"auth":       {Check{Host: "web1", Name: "x", Type: TypeHTTP, Params: Params{URL: "https://example.com", AuthKind: "bearer"}}, "params.auth_kind"},
		"record":     {Check{Name: "x", Type: TypeDNS, Params: Params{Name: "example.com", RecordType: "SOA"}}, "params.record_type"},
		"days":       {Check{Host: "web1", Name: "x", Type: TypeTLS, Params: Params{NoticeDays: 7, AlertDays: 14}}, "params.notice_days"},
		"interval":   {Check{Host: "web1", Name: "x", Type: TypePing, IntervalS: 5}, "interval_s"},
		"timeout":    {Check{Host: "web1", Name: "x", Type: TypePing, IntervalS: 10, TimeoutS: 11}, "timeout_s"},
		"severity":   {Check{Host: "web1", Name: "x", Type: TypePing, Severity: "low"}, "severity"},
		"no host":    {Check{Host: "nope", Name: "x", Type: TypePing}, "host"},
		"deps":       {Check{Host: "web1", Name: "x", Type: TypePing, DependsOn: []string{"check:99999"}}, "depends_on"},
		"addr":       {Check{Name: "x", Type: TypePing}, "params.address"},
		"standalone": {Check{Name: "x", Type: TypePing, Params: Params{Address: "192.0.2.9"}, DependsOn: []string{"nope"}}, "depends_on"},
	}
	for name, tc := range checks {
		_, err := s.CreateCheck(ctx, tc.c, "")
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("check %s: %v", name, err)
		}
	}
}

func TestCheckDefaultsAndSecret(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	c, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "site", Type: TypeHTTP, Enabled: true,
		Params: Params{URL: "https://web1.example.com/health", AuthKind: "bearer", Port: 99}}, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Params
	if p.Method != "GET" || p.ExpectedStatus != "200-299" || p.ContentMatch != "contains" || p.FollowRedirects == nil ||
		!*p.FollowRedirects || p.Port != 0 || !c.HasSecret || c.Severity != High {
		t.Errorf("http defaults: %+v", c)
	}
	en, _ := s.Enabled(ctx)
	var found bool
	for _, r := range en {
		if r.ID == c.ID {
			found = r.Secret == "s3cret" && !r.IsHostCheck && r.ReportKey() == c.Key()
		}
	}
	if !found {
		t.Error("the scheduler does not get the opened secret")
	}
	// Switching authentication off drops the secret.
	c.Params.AuthKind = "none"
	c, err = s.UpdateCheck(ctx, c, "")
	if err != nil || c.HasSecret {
		t.Errorf("after auth off: %+v %v", c, err)
	}
	if _, err := s.UpdateCheck(ctx, c, ""); !errors.Is(err, ErrVersionConflict) && err != nil {
		t.Errorf("stale update: %v", err)
	}
	tls, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "cert", Type: TypeTLS}, "")
	if err != nil || tls.Params.Port != 443 || tls.Params.NoticeDays != 30 || tls.Params.AlertDays != 14 || tls.Params.Address != "" { // an empty address follows the host
		t.Errorf("tls defaults: %+v %v", tls, err)
	}
	dns, err := s.CreateCheck(ctx, Check{Name: "resolver", Type: TypeDNS, Params: Params{Name: "example.com", Server: "192.0.2.53"}}, "")
	if err != nil || dns.Params.RecordType != "A" || dns.Params.Server != "192.0.2.53:53" || dns.Host != "" {
		t.Errorf("dns defaults: %+v %v", dns, err)
	}
	if _, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "site", Type: TypePing}, ""); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name on one host: %v", err)
	}
	if _, err := s.CreateCheck(ctx, Check{Name: "site", Type: TypePing, Params: Params{Address: "192.0.2.9"}}, ""); err != nil {
		t.Errorf("same name standalone: %v", err)
	}
}

func TestCyclesAreRefused(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "router")
	mustHost(t, s, "switch", "router")
	mustHost(t, s, "server", "switch")
	r, _ := s.GetHost(ctx, "router")
	r.DependsOn = []string{"server"}
	_, err := s.UpdateHost(ctx, r)
	var ce *CycleError
	if !errors.As(err, &ce) || !slices.Equal(ce.Path, []string{"router", "server", "switch", "router"}) {
		t.Fatalf("cycle: %v", err)
	}
	r.DependsOn = []string{"router"}
	if _, err := s.UpdateHost(ctx, r); !errors.As(err, &ce) {
		t.Errorf("self dependency: %v", err)
	}
}

func TestDeleteHostRemovesDependencies(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "router")
	mustHost(t, s, "switch", "router")
	ext, err := s.CreateCheck(ctx, Check{Name: "site", Type: TypePing, Params: Params{Address: "192.0.2.80"}, DependsOn: []string{"router"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	r, _ := s.GetHost(ctx, "router")
	removed, err := s.DeleteHost(ctx, "router", r.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed.Hosts, []string{"switch"}) || !slices.Equal(removed.Checks, []int64{ext.ID}) {
		t.Errorf("removed: %+v", removed)
	}
	sw, _ := s.GetHost(ctx, "switch")
	c, _ := s.GetCheck(ctx, ext.ID)
	if len(sw.DependsOn) != 0 || len(c.DependsOn) != 0 {
		t.Errorf("dependencies left: %v %v", sw.DependsOn, c.DependsOn)
	}
	if cs, _ := s.ListChecks(ctx, ""); len(cs) != 2 { // switch's ping and the standalone check
		t.Errorf("checks after delete: %d", len(cs))
	}
}

func TestNodes(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "router")
	mustHost(t, s, "web1", "router")
	web, _ := s.CreateCheck(ctx, Check{Host: "web1", Name: "cert", Type: TypeTLS, Enabled: true, Flapping: true}, "")
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Node{}
	for _, n := range nodes {
		got[n.Key] = n
	}
	if len(got) != 4 {
		t.Fatalf("nodes: %v", nodes)
	}
	if n := got["host:web1"]; !slices.Equal(n.Parents, []string{"host:router"}) || n.Severity != Critical {
		t.Errorf("host node: %+v", n)
	}
	if n := got[web.Key()]; !slices.Equal(n.Parents, []string{"host:web1"}) || n.Name != "web1/cert" || n.Severity != High {
		t.Errorf("check node: %+v", n)
	}
	if n := got[NoticeKey(web.Key())]; n.Severity != Info {
		t.Errorf("notice node: %+v", n)
	}
}

// TestNoCycleEverStored adds random edges; whatever is accepted, the stored graph has no cycle.
func TestNoCycleEverStored(t *testing.T) {
	// One store for the whole check: a fresh database per run cost every migration a hundred
	// times. Each run names its own hosts, so the runs cannot see each other's edges.
	s := newStore(t)
	run := 0
	rapid.Check(t, func(rt *rapid.T) {
		run++
		name := func(i int) string { return fmt.Sprintf("r%dh%d", run, i) }
		n := rapid.IntRange(2, 7).Draw(rt, "hosts")
		for i := range n {
			mustHost(t, s, name(i))
		}
		for range rapid.IntRange(1, 20).Draw(rt, "edges") {
			from := name(rapid.IntRange(0, n-1).Draw(rt, "from"))
			to := name(rapid.IntRange(0, n-1).Draw(rt, "to"))
			h, _ := s.GetHost(ctx, from)
			h.DependsOn = append(h.DependsOn, to)
			_, _ = s.UpdateHost(ctx, h)
		}
		hosts, _ := s.ListHosts(ctx)
		graph := map[string][]string{}
		prefix := fmt.Sprintf("r%dh", run)
		for _, h := range hosts {
			if strings.HasPrefix(h.Name, prefix) {
				graph[h.Name] = h.DependsOn
			}
		}
		for name := range graph {
			if c := findCycle(graph, name); c != nil {
				rt.Fatalf("stored cycle %v", c)
			}
		}
	})
}

func TestMaintenanceWindows(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "pve1")
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	m := NewWindows(s, func() *time.Location { return ny })
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	w, err := m.Create(ctx, Window{Object: "host:pve1", Kind: MaintWeekly, Weekdays: []string{"sun"}, LocalStart: "02:00",
		DurationS: 7200, CreatedBy: "alexander"})
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for when, want := range map[string]bool{
		"2026-10-18T06:30:00Z": true,  // Sunday 02:30 EDT
		"2026-10-18T08:30:00Z": false, // 04:30 EDT, after the window
		"2026-10-19T06:30:00Z": false, // Monday
		"2026-11-01T07:30:00Z": true,  // the day clocks fall back: 02:30 EST
		"2026-11-01T06:30:00Z": false, // 01:30 EST, the repeated hour, before 02:00
		"2026-03-08T07:30:00Z": true,  // spring forward: 02:00 does not exist, the window starts at 03:00 EDT
	} {
		if got := m.Active("host:pve1", at(when)); got != want {
			t.Errorf("%s: active %v, want %v", when, got, want)
		}
	}
	if next := w.NextStart(at("2026-10-18T09:00:00Z"), ny); next == nil || !next.Equal(at("2026-10-25T06:00:00Z")) {
		t.Errorf("next start: %v", next)
	}
	// A switch is on from now until switched off.
	sw, err := m.Create(ctx, Window{Object: "host:pve1", Kind: MaintSwitch, CreatedBy: "alexander"})
	if err != nil || !m.Active("host:pve1", s.clock.Now()) {
		t.Fatalf("switch: %+v %v", sw, err)
	}
	off := s.clock.Now()
	sw.EndsAt = &off
	if _, err := m.Update(ctx, sw); err != nil {
		t.Fatal(err)
	}
	if m.Active("host:pve1", s.clock.Now().Add(time.Second)) {
		t.Error("a switch still active after it was switched off")
	}
	if _, err := m.Create(ctx, Window{Object: "host:nope", Kind: MaintSwitch}); err == nil {
		t.Error("a window on an unknown object")
	}
	if _, err := m.Create(ctx, Window{Object: "host:pve1", Kind: MaintOnce, StartsAt: &off, EndsAt: &off}); err == nil {
		t.Error("a window that ends when it starts")
	}
	h, _ := s.GetHost(ctx, "pve1")
	if _, err := s.DeleteHost(ctx, "pve1", h.Version); err != nil {
		t.Fatal(err)
	}
	if ws, _ := m.List(ctx); len(ws) != 0 {
		t.Errorf("windows outlive their host: %v", ws)
	}
}

// TestActiveWithoutWindowsSkipsTheZone: an object with no windows is not in maintenance, and asking
// does not read the time zone (improvement 1).
func TestActiveWithoutWindowsSkipsTheZone(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "pve1")
	reads := 0
	m := NewWindows(s, func() *time.Location { reads++; return time.UTC })
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if m.Active("host:pve1", s.clock.Now()) {
		t.Error("an object with no windows is in maintenance")
	}
	if reads != 0 {
		t.Errorf("the time zone was read %d times for an object with no windows", reads)
	}
}

// TestCronWindowsKeepTheirParsedForm: a cron window is parsed once, when the windows load, and the
// cache keeps the result (improvement 2).
func TestCronWindowsKeepTheirParsedForm(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "pve1")
	m := NewWindows(s, func() *time.Location { return time.UTC })
	if _, err := m.Create(ctx, Window{Object: "host:pve1", Kind: MaintCron, Cron: "0 2 * * 0", DurationS: 3600, CreatedBy: "alexander"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if ws := m.cache["host:pve1"]; len(ws) != 1 || ws[0].spec == nil {
		t.Fatalf("a cron window is not parsed once on load: %+v", ws)
	}
}

func TestMonthlyAndCronWindows(t *testing.T) {
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, sp)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	day31 := Window{Kind: MaintMonthly, MonthDay: 31, LocalStart: "23:00", DurationS: 7200}
	secondTue := Window{Kind: MaintMonthly, MonthWeek: 2, MonthWday: "tue", LocalStart: "02:00", DurationS: 3600}
	lastFri := Window{Kind: MaintMonthly, MonthWeek: 5, MonthWday: "fri", LocalStart: "22:00", DurationS: 4 * 3600}
	sunday := Window{Kind: MaintCron, Cron: "0 2 * * 0", DurationS: 3600}
	quarter := Window{Kind: MaintCron, Cron: "*/15 9-17 * * 1-5", DurationS: 300}
	for _, c := range []struct {
		name string
		w    Window
		when string
		want bool
	}{
		{"day 31 in February is the 28th", day31, "2027-02-28 23:30", true},
		{"day 31 in September is the 30th, and runs past midnight", day31, "2026-10-01 00:30", true},
		{"day 31 in October", day31, "2026-10-31 23:59", true},
		{"day 31 the next morning", day31, "2026-11-01 00:30", true},
		{"second Tuesday", secondTue, "2026-10-13 02:30", true},
		{"first Tuesday", secondTue, "2026-10-06 02:30", false},
		{"last Friday", lastFri, "2026-10-30 23:00", true},
		{"a Friday before", lastFri, "2026-10-23 23:00", false},
		{"last Friday past midnight", lastFri, "2026-10-31 01:30", true},
		{"cron Sunday", sunday, "2026-10-18 02:10", true},
		{"cron Monday", sunday, "2026-10-19 02:10", false},
		{"cron every 15 min", quarter, "2026-10-14 09:47", true},
		{"cron between", quarter, "2026-10-14 09:52", false},
		{"cron weekend", quarter, "2026-10-17 09:47", false},
	} {
		if got := c.w.Active(at(c.when), sp); got != c.want {
			t.Errorf("%s (%s): active %v, want %v", c.name, c.when, got, c.want)
		}
	}
	if n := secondTue.NextStart(at("2026-10-14 00:00"), sp); n == nil || !n.Equal(at("2026-11-10 02:00")) {
		t.Errorf("next second Tuesday: %v", n)
	}
	if n := quarter.NextStart(at("2026-10-16 17:50"), sp); n == nil || !n.Equal(at("2026-10-19 09:00")) {
		t.Errorf("next cron start: %v", n)
	}
	for _, bad := range []string{"* * * *", "60 * * * *", "*/0 * * * *", "1-0 * * * *", "a * * * *"} {
		w := Window{Object: "host:x", Kind: MaintCron, Cron: bad, DurationS: 60}
		if err := validateWindow(&w, time.Now()); err == nil {
			t.Errorf("cron %q accepted", bad)
		}
	}
	both := Window{Object: "host:x", Kind: MaintMonthly, MonthDay: 1, MonthWeek: 1, MonthWday: "mon", LocalStart: "01:00", DurationS: 60}
	if err := validateWindow(&both, time.Now()); err == nil {
		t.Error("a monthly window with both a day and a week")
	}
}

// TestSyncLocalChecks: the agent's report creates, changes and removes a host's local checks; the
// server-side settings survive a change on the host; nothing else may change them (spec 003,
// research R12, FR-016).
func TestSyncLocalChecks(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	sync := func(want ...LocalCheck) (bool, []string) {
		t.Helper()
		var changed bool
		var skipped []string
		err := s.db.Write(ctx, func(tx *sql.Tx) error {
			var err error
			changed, skipped, err = s.SyncLocalChecksTx(ctx, tx, "web1", want, nil)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return changed, skipped
	}
	mail := LocalCheck{Name: "mail-queue", Run: "count", File: "/etc/epiak/actions.d/web.yaml", EveryS: 60, TimeoutS: 20}
	disk := LocalCheck{Name: "disk-ok", Run: "test -w /var", File: "/etc/epiak/actions.d/web.yaml", EveryS: 15, TimeoutS: 15}
	if changed, _ := sync(mail, disk); !changed {
		t.Fatal("first report: nothing created")
	}
	if changed, _ := sync(mail, disk); changed {
		t.Error("the same report changed something")
	}
	c, err := s.LocalCheckByName(ctx, "web1", "mail-queue")
	if err != nil || c.Type != TypeLocal || c.Params.Run != "count" || c.IntervalS != 60 || c.TimeoutS != 20 ||
		c.Severity != High || !c.Enabled {
		t.Fatalf("created %+v %v", c, err)
	}

	// The server sets its own settings...
	c.Severity, c.ConfirmS = Critical, 120
	c, err = s.UpdateCheck(ctx, c, "")
	if err != nil {
		t.Fatalf("server-side settings: %v", err)
	}
	// ...but not what the file decides.
	for field, mutate := range map[string]func(*Check){
		"params":     func(x *Check) { x.Params.Run = "rm -rf /" },
		"interval_s": func(x *Check) { x.IntervalS = 30 },
		"name":       func(x *Check) { x.Name = "other" },
		"type":       func(x *Check) { x.Type = TypeTCP },
	} {
		x := c
		mutate(&x)
		var fe *FieldError
		if _, err := s.UpdateCheck(ctx, x, ""); !errors.As(err, &fe) || fe.Field != field || fe.Code != "field_read_only" {
			t.Errorf("changing %s: %v", field, err)
		}
	}
	var fe *FieldError
	if err := s.DeleteCheck(ctx, c.ID, c.Version); !errors.As(err, &fe) || fe.Code != "local_check_on_host" {
		t.Errorf("delete: %v", err)
	}
	if _, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "x", Type: TypeLocal, Params: Params{Run: "true"}}, ""); !errors.As(err, &fe) || fe.Code != "field_read_only" {
		t.Errorf("create: %v", err)
	}

	// A change on the host keeps the server's settings.
	mail.Run, mail.EveryS = "count --all", 120
	if changed, _ := sync(mail, disk); !changed {
		t.Fatal("changed command not applied")
	}
	c, _ = s.LocalCheckByName(ctx, "web1", "mail-queue")
	if c.Params.Run != "count --all" || c.IntervalS != 120 || c.Severity != Critical || c.ConfirmS != 120 {
		t.Errorf("after the host's change %+v", c)
	}

	// The name of a check of the server is not taken over.
	if _, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "web", Type: TypeTCP, Params: Params{Port: 80}, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, skipped := sync(mail, disk, LocalCheck{Name: "web", Run: "true", EveryS: 60, TimeoutS: 60}); len(skipped) != 1 || skipped[0] != "web" {
		t.Errorf("skipped %v", skipped)
	}

	// Removed from the host: removed here.
	if changed, _ := sync(disk); !changed {
		t.Fatal("removal not applied")
	}
	if _, err := s.LocalCheckByName(ctx, "web1", "mail-queue"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed check: %v", err)
	}
	cs, _ := s.ListChecks(ctx, "web1")
	names := []string{}
	for _, c := range cs {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "disk-ok,ping,web" {
		t.Errorf("checks of web1: %v", names)
	}
}

// Epiak chooses a host's package until an administrator does, and never over them (spec 005,
// FR-003); "auto" gives the choice back.
func TestPackageChoice(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"web1", "router"} {
		if _, err := s.CreateHost(ctx, Host{Name: n, Address: "192.0.2.1"}, false); err != nil {
			t.Fatal(err)
		}
	}
	linux := "linux"
	h, _ := s.GetHost(ctx, "web1")
	if h.Package != nil || h.PackageChosenBy != ChosenAuto {
		t.Fatalf("new host: %v %q", h.Package, h.PackageChosenBy)
	}
	changed, err := s.AutoPackages(ctx, map[string]*string{"web1": &linux, "router": nil})
	if err != nil || len(changed) != 1 || changed[0] != "web1" {
		t.Fatalf("auto: %v, err %v", changed, err)
	}
	if changed, _ := s.AutoPackages(ctx, map[string]*string{"web1": &linux}); len(changed) != 0 {
		t.Errorf("the same choice again changed %v", changed)
	}
	h, _ = s.GetHost(ctx, "web1")
	if h.Package == nil || *h.Package != "linux" || h.Version != 1 {
		t.Errorf("after auto: %v, version %d", h.Package, h.Version)
	}
	// An administrator's choice, with the version they saw.
	if _, err := s.SetPackage(ctx, "web1", nil, false, 99); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("stale version: %v", err)
	}
	h, err = s.SetPackage(ctx, "web1", nil, false, h.Version)
	if err != nil || h.Package != nil || h.PackageChosenBy != ChosenAdmin {
		t.Fatalf("admin: %+v, err %v", h, err)
	}
	if changed, _ := s.AutoPackages(ctx, map[string]*string{"web1": &linux}); len(changed) != 0 {
		t.Errorf("auto replaced an administrator's choice: %v", changed)
	}
	// Back to Epiak: the next pass chooses again.
	h, _ = s.SetPackage(ctx, "web1", nil, true, h.Version)
	if h.PackageChosenBy != ChosenAuto {
		t.Errorf("auto again: %q", h.PackageChosenBy)
	}
	if changed, _ := s.AutoPackages(ctx, map[string]*string{"web1": &linux}); len(changed) != 1 {
		t.Errorf("after giving the choice back: %v", changed)
	}
	if _, err := s.SetPackage(ctx, "nobody", nil, false, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown host: %v", err)
	}
}

// TestDeleteHostClearsAgentHistory: spec 034. A host created again under the same name starts
// without the agent history of the one removed.
func TestDeleteHostClearsAgentHistory(t *testing.T) {
	s := newStore(t)
	h := mustHost(t, s, "web1")
	mustHost(t, s, "web2")
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		for _, name := range []string{"web1", "web2"} {
			if _, err := tx.Exec(`INSERT INTO agent_gaps (host, from_at, to_at, samples, reported_at) VALUES (?, 'x', 'x', 1, 'x')`, name); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO action_runs (host, action, requested_by, requested_at, state) VALUES (?, 'a', 'ops', 'x', 'done')`, name); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO agent_updates (host, from_version, to_version, state) VALUES (?, '1', '2', 'done')`, name); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteHost(ctx, "web1", h.Version); err != nil {
		t.Fatal(err)
	}
	mustHost(t, s, "web1")
	for _, table := range []string{"agent_gaps", "action_runs", "agent_updates"} {
		var mine, theirs int
		_ = s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE host = 'web1'`).Scan(&mine)
		_ = s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE host = 'web2'`).Scan(&theirs)
		if mine != 0 || theirs != 1 {
			t.Errorf("%s: recreated host has %d rows, another host %d (want 0 and 1)", table, mine, theirs)
		}
	}
}

// Spec 051: any object depends on any other.
func TestDependenciesOnAnyObject(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "app1")
	mustHost(t, s, "db1")
	db, err := s.CreateCheck(ctx, Check{Host: "db1", Name: "sql", Type: TypeTCP, Params: Params{Port: 5432}, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	app, err := s.CreateCheck(ctx, Check{Host: "app1", Name: "web", Type: TypeTCP, Params: Params{Port: 443}, Enabled: true,
		DependsOn: []string{db.Key(), db.Key()}}, "")
	if err != nil {
		t.Fatalf("a check of a host depends on another host's check: %v", err)
	}
	if len(app.DependsOn) != 1 {
		t.Fatalf("deps %v", app.DependsOn)
	}
	nodes, err := s.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range nodes {
		if n.Key == app.Key() {
			got = n.Parents
		}
	}
	if want := []string{"host:app1", db.Key()}; !slices.Equal(got, want) {
		t.Errorf("parents %v, want %v", got, want)
	}

	// A cycle through a check is refused, with names.
	db.DependsOn = []string{app.Key()}
	_, err = s.UpdateCheck(ctx, db, "")
	var ce *CycleError
	if !errors.As(err, &ce) {
		t.Fatalf("want a cycle, got %v", err)
	}
	if !slices.Contains(ce.Path, "app1/web") || !slices.Contains(ce.Path, "db1/sql") {
		t.Errorf("path %v", ce.Path)
	}
	// A host cannot depend on its own non-host check: the check depends on the host.
	h1, _ := s.GetHost(ctx, "app1")
	h1.DependsOn = []string{app.Key()}
	if _, err := s.UpdateHost(ctx, h1); !errors.As(err, &ce) {
		t.Errorf("host on its own check: %v", err)
	}
	// A host depends on a check of another host.
	mustHost(t, s, "cache1")
	h2, _ := s.GetHost(ctx, "cache1")
	h2.DependsOn = []string{app.Key()}
	if _, err := s.UpdateHost(ctx, h2); err != nil {
		t.Errorf("host on a check: %v", err)
	}
	// Depending on a host's host check is depending on the host.
	mustHost(t, s, "edge1")
	hc, _ := s.ListChecks(ctx, "edge1")
	h4 := mustHost(t, s, "edge2")
	h4.DependsOn = []string{hc[0].Key()}
	if h4, err = s.UpdateHost(ctx, h4); err != nil || !slices.Equal(h4.DependsOn, []string{"edge1"}) {
		t.Errorf("host check normalised: %v %v", h4.DependsOn, err)
	}
	// Unknown references.
	h4.DependsOn = []string{"check:424242"}
	var fe *FieldError
	if _, err := s.UpdateHost(ctx, h4); !errors.As(err, &fe) || fe.Code != "unknown_dependency" {
		t.Errorf("unknown: %v", err)
	}
	// Removing the check removes the references to it.
	cur, _ := s.GetCheck(ctx, app.ID)
	if err := s.DeleteCheck(ctx, cur.ID, cur.Version); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.GetHost(ctx, "cache1"); len(h.DependsOn) != 0 {
		t.Errorf("reference kept: %v", h.DependsOn)
	}
	// Removing a host removes the references to its checks.
	c2, _ := s.CreateCheck(ctx, Check{Name: "ext", Type: TypePing, Params: Params{Address: "192.0.2.9"}, DependsOn: []string{db.Key()}}, "")
	cand, err := s.DependencyCandidates(ctx, "SQL", "", 10)
	if err != nil || len(cand) != 1 || cand[0].Ref != db.Key() || cand[0].Label != "db1/sql" {
		t.Errorf("candidates %v %v", cand, err)
	}
	cand, _ = s.DependencyCandidates(ctx, "", db.Key(), 50)
	for _, c := range cand {
		if c.Ref == c2.Key() || c.Ref == db.Key() {
			t.Errorf("candidate that would cycle: %v", c)
		}
	}
	dh, _ := s.GetHost(ctx, "db1")
	if _, err := s.DeleteHost(ctx, "db1", dh.Version); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCheck(ctx, c2.ID); len(c.DependsOn) != 0 {
		t.Errorf("reference to a removed check kept: %v", c.DependsOn)
	}
}

// A local check the agent no longer reports leaves no dependency on it behind, as a deleted check
// does not.
func TestRemovedLocalCheckIsDroppedFromDependents(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	sync := func(want ...LocalCheck) {
		t.Helper()
		if err := s.db.Write(ctx, func(tx *sql.Tx) error {
			_, _, err := s.SyncLocalChecksTx(ctx, tx, "web1", want, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	sync(LocalCheck{Name: "queue", Run: "count", File: "/etc/epiak/actions.d/web.yaml", EveryS: 60, TimeoutS: 20})
	local, err := s.LocalCheckByName(ctx, "web1", "queue")
	if err != nil {
		t.Fatal(err)
	}
	dep, err := s.CreateCheck(ctx, Check{Name: "ext", Type: TypePing, Params: Params{Address: "192.0.2.50"}, Severity: High,
		ConfirmS: 60, IntervalS: 30, TimeoutS: 10, Enabled: true, DependsOn: []string{CheckDepRef(local.ID)}}, "")
	if err != nil {
		t.Fatal(err)
	}
	sync()
	if got, err := s.GetCheck(ctx, dep.ID); err != nil || len(got.DependsOn) != 0 {
		t.Fatalf("the dependent still lists the removed check: %+v %v", got.DependsOn, err)
	}
}

// A dependency set on a host's own check would be ignored: it is refused, and one already stored
// stays (#491).
func TestHostCheckRefusesDependencies(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "gw")
	mustHost(t, s, "app1")
	cs, err := s.ListChecks(ctx, "app1")
	if err != nil || len(cs) != 1 {
		t.Fatalf("checks: %+v %v", cs, err)
	}
	c := cs[0]
	c.DependsOn = []string{"gw"}
	_, err = s.UpdateCheck(ctx, c, "")
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "depends_on" || fe.Code != "depends_on_host_check" {
		t.Fatalf("host check with a dependency: %v", err)
	}
	// Data written before the rule: stored by hand, it loads and a save that leaves it alone passes.
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE checks SET depends_on = '["gw"]' WHERE id = ?`, c.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if c, err = s.GetCheck(ctx, c.ID); err != nil || len(c.DependsOn) != 1 {
		t.Fatalf("stored: %+v %v", c, err)
	}
	c.IntervalS = 90
	if _, err := s.UpdateCheck(ctx, c, ""); err != nil {
		t.Errorf("unchanged dependency: %v", err)
	}
}

// One-time windows that ended are removed with the history retention; the others stay (#661).
func TestPruneEndedWindows(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "pve1")
	m := NewWindows(s, func() *time.Location { return time.UTC })
	now := s.clock.Now()
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	for _, w := range []Window{
		{Object: "host:pve1", Kind: MaintOnce, StartsAt: at(-90 * 24 * time.Hour), EndsAt: at(-89 * 24 * time.Hour)}, // long over
		{Object: "host:pve1", Kind: MaintOnce, StartsAt: at(-2 * time.Hour), EndsAt: at(-time.Hour)},                 // over, recent
		{Object: "host:pve1", Kind: MaintOnce, StartsAt: at(time.Hour), EndsAt: at(2 * time.Hour)},                   // to come
		{Object: "host:pve1", Kind: MaintWeekly, Weekdays: []string{"sun"}, LocalStart: "02:00", DurationS: 3600},
	} {
		if _, err := m.Create(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := m.PruneEnded(ctx, now.Add(-30*24*time.Hour)); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	if ws, _ := m.List(ctx); len(ws) != 3 {
		t.Errorf("%d windows left, want 3", len(ws))
	}
}
