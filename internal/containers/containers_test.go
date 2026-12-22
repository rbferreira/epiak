// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package containers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/secrets"
)

var ctx = context.Background()

type env struct {
	store *Store
	clk   *clock.Fake
	inv   *inventory.Store
}

func newEnv(t *testing.T, hosts ...string) *env {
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
	clk := clock.NewFake(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	inv := inventory.New(d, clk, sealer)
	for i, h := range hosts {
		if _, err := inv.CreateHost(ctx, inventory.Host{Name: h, Address: fmt.Sprintf("192.0.2.%d", 10+i)}, false); err != nil {
			t.Fatal(err)
		}
	}
	return &env{store: &Store{DB: d, Clock: clk}, clk: clk, inv: inv}
}

// report stores a list as the agent server does, a second later each time, and applies it.
func (e *env) report(t *testing.T, host string, r agentproto.ContainerReport) bool {
	t.Helper()
	r.Version = agentproto.ContainerReportVersion
	raw, _ := json.Marshal(r)
	e.clk.Advance(time.Second)
	err := e.store.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO agent_containers (host_id, report, received_at) VALUES ((SELECT id FROM hosts WHERE name = ?), ?, ?)
			ON CONFLICT (host_id) DO UPDATE SET report = excluded.report, received_at = excluded.received_at`,
			host, string(raw), db.FormatTime(e.clk.Now()))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := e.store.Sync(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func (e *env) events(t *testing.T, host string) []string {
	t.Helper()
	rows, err := e.store.DB.Read().QueryContext(ctx, `SELECT e.kind, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? ORDER BY e.id`, host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var k, d string
		if err := rows.Scan(&k, &d); err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		_ = json.Unmarshal([]byte(d), &m)
		out = append(out, k+":"+m["container"]+":"+m["count"])
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func running(name, imageID string) agentproto.Container {
	return agentproto.Container{Name: name, ID: "id-" + name, Image: "nginx:1", ImageID: imageID, State: "running",
		StartedAt: ptr(time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC))}
}

// A list becomes rows matched by name: the first is a baseline, a recreation keeps the row, an
// image change, an exit nobody asked for and a vanishing leave timeline entries, and a list that
// left some out does not make them gone (FR-020, FR-026).
func TestSyncKeepsContainersByName(t *testing.T) {
	e := newEnv(t, "web1")
	if !e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", CgroupV2: true, Containers: []agentproto.Container{
		running("web", "sha256:a"), running("db", "sha256:d"), running("cache", "sha256:c"),
		{Name: "job", State: "exited", ExitCode: ptr(0)}}}) {
		t.Error("the first list changed no object")
	}
	if ev := e.events(t, "web1"); len(ev) != 0 {
		t.Errorf("the baseline left entries: %v", ev)
	}
	first, _ := e.store.Get(ctx, "web1", "web")
	// web recreated with a new id and image; db crashed; cache stopped on purpose; job gone.
	web := running("web", "sha256:b")
	web.ID = "id-new"
	db := agentproto.Container{Name: "db", State: "exited", ExitCode: ptr(137), ExitRequested: ptr(false), OOMKilled: true}
	cache := agentproto.Container{Name: "cache", State: "exited", ExitCode: ptr(0), ExitRequested: ptr(true)}
	if !e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{web, db, cache}}) {
		t.Error("a vanishing changed no object")
	}
	got := e.events(t, "web1")
	want := []string{EventImageChanged + ":web:", EventOOMKill + ":db:", EventVanished + ":job:"}
	if !slices.Equal(got, want) {
		t.Errorf("entries %v, want %v", got, want)
	}
	again, _ := e.store.Get(ctx, "web1", "web")
	if !again.FirstSeen.Equal(first.FirstSeen) {
		t.Errorf("the recreation started a new container: %v then %v", first.FirstSeen, again.FirstSeen)
	}
	job, _ := e.store.Get(ctx, "web1", "job")
	if job.State != StateGone || job.GoneAt == nil {
		t.Errorf("job: %+v", job)
	}
	d, _ := e.store.Get(ctx, "web1", "db")
	if !d.Attention() || d.ExitCode == nil || *d.ExitCode != 137 {
		t.Errorf("db: %+v", d)
	}
	c, _ := e.store.Get(ctx, "web1", "cache")
	if c.Attention() {
		t.Errorf("a container stopped on purpose needs someone: %+v", c)
	}
	// The same list again changes nothing; one that left some out keeps the others unknown.
	if e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{web, db, cache}}) {
		t.Error("the same list changed the objects")
	}
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Omitted: 2, Containers: []agentproto.Container{web}})
	if c, _ := e.store.Get(ctx, "web1", "cache"); c.State != StateUnknown || c.GoneAt != nil {
		t.Errorf("left out by the cap: %+v", c)
	}
	// A restart loop between two lists is one entry an hour, counted.
	web.RestartCount = 1
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{web, db, cache}})
	web.RestartCount = 3
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{web, db, cache}})
	if got := e.events(t, "web1"); got[len(got)-1] != EventExited+":web:2" {
		t.Errorf("restarts: %v", got)
	}
	en, err := e.store.Engine(ctx, "web1")
	if err != nil || en.State != EngineOK || en.Kind != "docker" {
		t.Errorf("engine: %+v %v", en, err)
	}
	if en, _ := e.store.Engine(ctx, "nobody"); en.State != EngineNone {
		t.Errorf("no engine: %+v", en)
	}
}

// SyncAll applies the lists stored before part 2, once.
func TestSyncAllAppliesStoredLists(t *testing.T) {
	e := newEnv(t, "web1", "web2")
	raw, _ := json.Marshal(agentproto.ContainerReport{Version: 1, Engine: "docker", Containers: []agentproto.Container{running("web", "x")}})
	for _, h := range []string{"web1", "web2"} {
		_ = e.store.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO agent_containers (host_id, report, received_at) VALUES ((SELECT id FROM hosts WHERE name = ?), ?, ?)`,
				h, string(raw), db.FormatTime(e.clk.Now()))
			return err
		})
	}
	if changed, err := e.store.SyncAll(ctx); err != nil || !changed {
		t.Fatalf("sync all: %v %v", changed, err)
	}
	if changed, _ := e.store.SyncAll(ctx); changed {
		t.Error("a second start applied the lists again")
	}
	cs, _ := e.store.List(ctx, Filter{})
	if len(cs) != 2 || cs[0].Host != "web1" || cs[1].Host != "web2" {
		t.Errorf("list: %+v", cs)
	}
	if cs, _ := e.store.List(ctx, Filter{Q: "WEB2"}); len(cs) != 1 {
		t.Errorf("search: %+v", cs)
	}
}

// Engine objects: the engine under its host, each container under the engine, a linked one under
// its Coolify resource and quiet; a wrong or missing label is no link (FR-021, FR-024).
func TestNodesAndTheCoolifyLink(t *testing.T) {
	e := newEnv(t, "srv", "app1")
	_ = e.store.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_id = 'application/abc123' WHERE name = 'app1'`)
		return err
	})
	coolified := running("abc123", "x")
	coolified.Labels = map[string]string{"coolify.managed": "true", "coolify.type": "application", "coolify.applicationUuid": "abc123"}
	wrong := running("other", "x")
	wrong.Labels = map[string]string{"coolify.managed": "true", "coolify.applicationUuid": "nope; DROP"}
	e.report(t, "srv", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{coolified, wrong, running("plain", "x")}})
	nodes, err := e.store.Nodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]inventory.Node{}
	for _, n := range nodes {
		by[n.Key] = n
	}
	if n := by["docker:srv"]; !slices.Equal(n.Parents, []string{"host:srv"}) || n.ConfirmS != ConfirmS || n.Host != "srv" {
		t.Errorf("engine: %+v", n)
	}
	if n := by["container:srv/abc123"]; !slices.Equal(n.Parents, []string{"docker:srv", "host:app1"}) || !n.Quiet {
		t.Errorf("linked: %+v", n)
	}
	for _, k := range []string{"container:srv/other", "container:srv/plain"} {
		if n := by[k]; !slices.Equal(n.Parents, []string{"docker:srv"}) || n.Quiet {
			t.Errorf("%s: %+v", k, n)
		}
	}
	cs, _ := e.store.List(ctx, Filter{Host: "srv"})
	for _, c := range cs {
		if (c.Name == "abc123") != (c.Coolify == "app1") {
			t.Errorf("%s linked to %q", c.Name, c.Coolify)
		}
	}
}

// Search matches Coolify resource names, Compose services, engine names, and raw container names
// (spec 098, FR-003).
func TestListSearchMatchesDisplayAndRawNames(t *testing.T) {
	e := newEnv(t, "docker1", "blog", "n8n")
	_ = e.store.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_id = 'application/jc8wo4cwg4ks' WHERE name = 'blog'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_id = 'service/svc123' WHERE name = 'n8n'`)
		return err
	})
	app := running("jc8wo4cwg4ks", "x")
	app.EngineName = "jc8wo4cwg4ks-20261129T101530"
	app.Labels = map[string]string{"coolify.managed": "true", "coolify.type": "application", "coolify.applicationUuid": "jc8wo4cwg4ks"}
	svcDB := running("postgres-svc123", "x")
	svcDB.Image = "postgres:16-alpine"
	svcDB.Labels = map[string]string{
		"coolify.managed":            "true",
		"coolify.type":               "service",
		"coolify.serviceUuid":        "svc123",
		"com.docker.compose.project": "svc123",
		"com.docker.compose.service": "db",
	}
	plain := running("traefik", "x")
	plain.Image = "traefik:v3.2"
	e.report(t, "docker1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{app, svcDB, plain}})

	cases := []struct {
		name string
		q    string
		want []string
	}{
		{name: "coolify application name", q: "blog", want: []string{"jc8wo4cwg4ks"}},
		{name: "raw uuid name", q: "jc8wo4", want: []string{"jc8wo4cwg4ks"}},
		{name: "engine name with stamp", q: "20261129T101530", want: []string{"jc8wo4cwg4ks"}},
		{name: "coolify service and compose component", q: "n8n db", want: []string{"postgres-svc123"}},
		{name: "compose service alone", q: "DB", want: []string{"postgres-svc123"}},
		{name: "plain container", q: "traefik", want: []string{"traefik"}},
		{name: "no match", q: "blog traefik", want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.store.List(ctx, Filter{Q: tc.q})
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, c := range got {
				names = append(names, c.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Errorf("List(Q=%q) = %v, want %v", tc.q, names, tc.want)
			}
		})
	}
}

// Spec 099: messages name a Coolify container as the screens do, never by its uuid.
func TestTitles(t *testing.T) {
	e := newEnv(t, "docker1", "blog")
	_ = e.store.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET coolify_id = 'application/jc8wo4cwg4ks' WHERE name = 'blog'`)
		return err
	})
	app := running("jc8wo4cwg4ks", "x")
	app.Labels = map[string]string{"coolify.managed": "true", "coolify.type": "application", "coolify.applicationUuid": "jc8wo4cwg4ks"}
	e.report(t, "docker1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{app, running("traefik", "x")}})
	got, err := e.store.Titles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["docker1/jc8wo4cwg4ks"] != "blog" {
		t.Errorf("Titles = %v", got)
	}
	for _, c := range []struct {
		c    Container
		want string
	}{
		{Container{Name: "traefik"}, "traefik"},
		{Container{Name: "jc8", Coolify: "blog"}, "blog"},
		{Container{Name: "pg-svc", Coolify: "n8n", CoolifyComponent: "db"}, "n8n (db)"},
	} {
		if got := c.c.Title(); got != c.want {
			t.Errorf("Title(%+v) = %q, want %q", c.c, got, c.want)
		}
	}
}

// CoolifyComponent is computed over the whole host per Coolify resource identity, regardless of
// search filtering, and distinguishes scaled replicas sharing a Compose service (spec 098).
func TestCoolifyComponentOverWholeHostAndReplicas(t *testing.T) {
	e := newEnv(t, "docker1", "blog", "n8n", "scaled", "rawstack")
	_ = e.store.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`UPDATE hosts SET coolify_id = 'application/app1' WHERE name = 'blog'`,
			`UPDATE hosts SET coolify_id = 'service/svc1' WHERE name = 'n8n'`,
			`UPDATE hosts SET coolify_id = 'service/svc2' WHERE name = 'scaled'`,
			`UPDATE hosts SET coolify_id = 'application/app2' WHERE name = 'rawstack'`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	mk := func(name, kind, uuid, svc string) agentproto.Container {
		c := running(name, "x")
		c.Labels = map[string]string{
			"coolify.managed":          "true",
			"coolify.type":             kind,
			"coolify." + kind + "Uuid": uuid,
		}
		if svc != "" {
			c.Labels["com.docker.compose.service"] = svc
		}
		return c
	}
	e.report(t, "docker1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{
		mk("app1-uuid", "application", "app1", "web"),
		mk("n8n-web", "service", "svc1", "web"),
		mk("n8n-db", "service", "svc1", "postgres"),
		mk("scaled-web-1", "service", "svc2", "web"),
		mk("scaled-web-2", "service", "svc2", "web"),
		mk("scaled-redis", "service", "svc2", "redis"),
		mk("raw-a", "application", "app2", ""),
		mk("raw-b", "application", "app2", ""),
		running("plain", "x"),
	}})

	cases := []struct {
		name string
		q    string
		want map[string]string
	}{
		{
			name: "full host list assigns components per resource identity and distinguishes replicas",
			q:    "",
			want: map[string]string{
				"app1-uuid":    "",
				"n8n-web":      "web",
				"n8n-db":       "postgres",
				"scaled-web-1": "web (scaled-web-1)",
				"scaled-web-2": "web (scaled-web-2)",
				"scaled-redis": "redis",
				"raw-a":        "raw-a",
				"raw-b":        "raw-b",
				"plain":        "",
			},
		},
		{
			name: "filtered single-row query still keeps whole-host component",
			q:    "n8n-db",
			want: map[string]string{
				"n8n-db": "postgres",
			},
		},
		{
			name: "filtered single replica still keeps disambiguated component",
			q:    "scaled-web-2",
			want: map[string]string{
				"scaled-web-2": "web (scaled-web-2)",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.store.List(ctx, Filter{Host: "docker1", Q: tc.q})
			if err != nil {
				t.Fatal(err)
			}
			gotMap := map[string]string{}
			for _, c := range got {
				gotMap[c.Name] = c.CoolifyComponent
			}
			if len(gotMap) != len(tc.want) {
				t.Fatalf("List(Q=%q) got %v, want %v", tc.q, gotMap, tc.want)
			}
			for k, wantComp := range tc.want {
				if gotMap[k] != wantComp {
					t.Errorf("container %q: CoolifyComponent = %q, want %q", k, gotMap[k], wantComp)
				}
			}
		})
	}
	// Get() for a single container also returns the whole-host component.
	one, err := e.store.Get(ctx, "docker1", "n8n-web")
	if err != nil {
		t.Fatal(err)
	}
	if one.CoolifyComponent != "web" {
		t.Errorf("Get(n8n-web).CoolifyComponent = %q, want web", one.CoolifyComponent)
	}
}

type fakeQuery struct{ up map[string]float64 }

func (f fakeQuery) Vector(_ context.Context, _ string, _ time.Time) ([]query.Sample, error) {
	var out []query.Sample
	for h, v := range f.up {
		out = append(out, query.Sample{Labels: map[string]string{"host": h}, Value: v})
	}
	return out, nil
}

// The monitor reports the engine from epiak_docker_up and the containers only while it is up:
// an expected container that vanished fails, the rest pass, and nothing is said of a down engine's
// containers.
func TestMonitorReports(t *testing.T) {
	e := newEnv(t, "web1")
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("web", "x"), running("db", "x")}})
	if _, err := e.store.SetExpected(ctx, "web1", "db", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.SetExpected(ctx, "web1", "nope", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown container: %v", err)
	}
	if err := e.store.Forget(ctx, "web1", "db"); !errors.Is(err, ErrPresent) {
		t.Errorf("forgetting a listed one: %v", err)
	}
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("web", "x")}})
	got := map[string]string{}
	q := fakeQuery{up: map[string]float64{"web1": 1}}
	m := &Monitor{Store: e.store, Query: q, Clock: e.clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Report: func(key string, failing bool, reason string, _ time.Time) {
			got[key] = fmt.Sprintf("%v %s", failing, reason)
		}}
	m.Once(ctx)
	want := map[string]string{"docker:web1": "false ", "container:web1/web": "false ",
		"container:web1/db": "true " + ReasonVanished}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("reports %v, want %v", got, want)
	}
	clear(got)
	q.up["web1"] = 0
	m.Once(ctx)
	if fmt.Sprint(got) != fmt.Sprint(map[string]string{"docker:web1": "true " + ReasonUnreachable}) {
		t.Errorf("down engine: %v", got)
	}
	if en, _ := e.store.Engine(ctx, "web1"); en.State != EngineUnreachable {
		t.Errorf("engine: %+v", en)
	}
	e.clk.Advance(10 * time.Minute)
	if en, _ := e.store.Engine(ctx, "web1"); en.State != EngineUnknown {
		t.Errorf("silent engine: %+v", en)
	}
	if err := e.store.Forget(ctx, "web1", "db"); err != nil {
		t.Errorf("forgetting a gone one: %v", err)
	}
}

// Gone rows go after 30 days unless their object has an open incident; a host whose engine is
// not seen for 30 days loses its rows and its stored list.
func TestPrune(t *testing.T) {
	e := newEnv(t, "web1", "web2")
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("a", "x"), running("b", "x"), running("c", "x")}})
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("c", "x")}})
	e.report(t, "web2", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("z", "x")}})
	e.clk.Advance(Keep + time.Hour)
	// web1's engine still answers.
	if err := e.store.seen(ctx, map[string]bool{"web1": true}, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	n, err := e.store.Prune(ctx, func(k string) bool { return k == "container:web1/b" })
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	cs, _ := e.store.List(ctx, Filter{})
	var names []string
	for _, c := range cs {
		names = append(names, c.Host+"/"+c.Name)
	}
	if !slices.Equal(names, []string{"web1/c", "web1/b"}) {
		t.Errorf("left: %v", names)
	}
	if en, _ := e.store.Engine(ctx, "web2"); en.State != EngineNone {
		t.Errorf("web2's engine stayed: %+v", en)
	}
	var lists int
	_ = e.store.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_containers`).Scan(&lists)
	if lists != 1 {
		t.Errorf("%d stored lists, want web1's", lists)
	}
}

// A text cut to its bound stays valid UTF-8 (review of spec 081, finding 7).
func TestCutKeepsWholeCharacters(t *testing.T) {
	s := strings.Repeat("a", maxText-1) + "é" // the two bytes of é straddle the bound
	if got := cut(s); !utf8.ValidString(got) || len(got) != maxText-1 {
		t.Errorf("cut: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
	if got := cut("short"); got != "short" {
		t.Errorf("a short text changed: %q", got)
	}
}

// A container that is listed as exited with no word on how it exited (the host rebooted, or the
// agent was away) is not an exit nobody asked for: no entry.
func TestAnExitOfUnknownCauseLeavesNoEntry(t *testing.T) {
	e := newEnv(t, "web1")
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{running("web", "sha256:a")}})
	e.report(t, "web1", agentproto.ContainerReport{Engine: "docker", Containers: []agentproto.Container{
		{Name: "web", State: "exited", ExitCode: ptr(137)}}})
	if got := e.events(t, "web1"); len(got) != 0 {
		t.Errorf("entries %v, want none", got)
	}
}
