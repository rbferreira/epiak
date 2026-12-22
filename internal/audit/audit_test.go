// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package audit

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
)

var ctx = context.Background()

func newLog(t *testing.T) (*Log, *clock.Fake) {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	clk := clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC))
	return New(d, clk), clk
}

func TestRecordAndList(t *testing.T) {
	l, clk := newLog(t)
	entries := []Entry{
		{ActorKind: ActorUser, ActorID: 1, ActorName: "admin", Action: "login", Source: "192.0.2.1"},
		{ActorKind: ActorUser, ActorID: 1, ActorName: "admin", Action: "target.update", Object: "target node-a",
			Detail: map[string]any{"fields": []any{"interval_s"}}},
		{ActorKind: ActorToken, ActorID: 7, ActorName: "ci", Action: "target.create", Object: "target node-b"},
		{ActorKind: ActorSystem, ActorName: "epiak", Action: "backup.automatic"},
	}
	for _, e := range entries {
		if err := l.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
		// Sub-second steps: ordering must hold even when the textual times differ only there.
		clk.Advance(100 * time.Millisecond)
	}

	all, err := l.List(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[0].Action != "backup.automatic" || all[3].Action != "login" {
		t.Fatalf("newest first: %+v", all)
	}
	if all[2].Detail["fields"].([]any)[0] != "interval_s" || all[2].Object != "target node-a" {
		t.Errorf("detail and object: %+v", all[2])
	}
	if all[0].ActorID != 0 || all[0].Detail != nil {
		t.Errorf("system entry: %+v", all[0])
	}

	for name, tc := range map[string]struct {
		f    Filter
		want int
	}{
		"actor":  {Filter{Actor: "admin"}, 2},
		"action": {Filter{Action: "target.create"}, 1},
		"since":  {Filter{Since: time.Date(2026, 10, 14, 12, 0, 0, 200_000_000, time.UTC)}, 2},
		"limit":  {Filter{Limit: 3}, 3},
	} {
		got, err := l.List(ctx, tc.f)
		if err != nil || len(got) != tc.want {
			t.Errorf("%s: %d entries, err %v; want %d", name, len(got), err, tc.want)
		}
	}
}

func TestPrune(t *testing.T) {
	l, clk := newLog(t)
	for _, action := range []string{"old", "older"} {
		if err := l.Record(ctx, Entry{ActorKind: ActorSystem, ActorName: "epiak", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	clk.Advance(40 * 24 * time.Hour)
	if err := l.Record(ctx, Entry{ActorKind: ActorSystem, ActorName: "epiak", Action: "recent"}); err != nil {
		t.Fatal(err)
	}
	n, err := l.Prune(ctx, 30*24*time.Hour)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, err %v; want 2", n, err)
	}
	left, _ := l.List(ctx, Filter{})
	if len(left) != 1 || left[0].Action != "recent" {
		t.Errorf("left: %+v", left)
	}
}

func TestRunPrunerDaily(t *testing.T) {
	l, clk := newLog(t)
	if err := l.Record(ctx, Entry{ActorKind: ActorSystem, ActorName: "epiak", Action: "old"}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	errs := make(chan error, 2)
	done := make(chan struct{})
	retention := func(context.Context) (time.Duration, error) { return time.Hour, nil }
	go func() {
		l.RunPruner(runCtx, retention, func(err error) { errs <- err })
		close(done)
	}()
	for clk.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	clk.Advance(24 * time.Hour)
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, err := l.List(ctx, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daily run did not prune")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	select {
	case err := <-errs:
		t.Errorf("pruner reported %v", err)
	default:
	}

	failing := func(context.Context) (time.Duration, error) { return 0, errors.New("settings unavailable") }
	runCtx, cancel = context.WithCancel(ctx)
	defer cancel()
	go l.RunPruner(runCtx, failing, func(err error) { errs <- err })
	for clk.Waiters() == 0 {
		time.Sleep(time.Millisecond)
	}
	clk.Advance(24 * time.Hour)
	select {
	case err := <-errs:
		if err == nil {
			t.Error("nil error reported")
		}
	case <-time.After(5 * time.Second):
		t.Error("a failing run was not reported")
	}
}

// TestRunPrunerPrunesAtStart (#666): the first pruning runs at start, not a day later, so a server
// restarted more often than daily prunes too.
func TestRunPrunerPrunesAtStart(t *testing.T) {
	l, clk := newLog(t)
	if err := l.Record(ctx, Entry{ActorKind: ActorSystem, ActorName: "epiak", Action: "old"}); err != nil {
		t.Fatal(err)
	}
	clk.Advance(2 * time.Hour)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		l.RunPruner(runCtx, func(context.Context) (time.Duration, error) { return time.Hour, nil }, func(error) {})
		close(done)
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, err := l.List(ctx, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("an entry older than the retention is still there after the start")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Spec 079: the screen's views split the log, and the search reads actor, action, object and detail.
func TestViewsSearchAndCount(t *testing.T) {
	l, clk := newLog(t)
	for _, e := range []Entry{
		{ActorKind: ActorUser, ActorName: "admin", Action: "login"},
		{ActorKind: ActorUser, ActorName: "admin", Action: "login.failed"},
		{ActorKind: ActorUser, ActorName: "admin", Action: "host.update", Object: "host:web1", Detail: map[string]any{"fields": []any{"address"}}},
		{ActorKind: ActorToken, ActorName: "admin (token 3)", Action: "check.create", Object: "check:9", Detail: map[string]any{"name": "web1/http"}},
		{ActorKind: ActorSystem, ActorName: "@ana (Telegram)", Action: "incident.acknowledge", Object: "incident:4"},
		{ActorKind: ActorSystem, ActorName: "discovery", Action: "discovery.scan", Detail: map[string]any{"cidr": "10.0.0.0/24"}},
		{ActorKind: ActorSystem, ActorName: "proxmox:lab", Action: "host.create", Object: "host:db_1"},
	} {
		if err := l.Record(ctx, e); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Second)
	}
	for name, tc := range map[string]struct {
		f    Filter
		want []string
	}{
		"people":             {Filter{View: "people"}, []string{"incident.acknowledge", "check.create", "host.update"}},
		"epiak":              {Filter{View: "epiak"}, []string{"host.create", "discovery.scan"}},
		"sign_ins":           {Filter{View: "sign_ins"}, []string{"login.failed", "login"}},
		"search object":      {Filter{Search: "WEB1"}, []string{"check.create", "host.update"}},
		"search detail":      {Filter{Search: "10.0.0"}, []string{"discovery.scan"}},
		"search underscore":  {Filter{Search: "db_"}, []string{"host.create"}},
		"underscore literal": {Filter{Search: "b_1x"}, nil},
		"search actions":     {Filter{Search: "manutenção", SearchActions: []string{"login"}}, []string{"login"}},
		"view and search":    {Filter{View: "people", Search: "admin"}, []string{"check.create", "host.update"}},
	} {
		got, err := l.List(ctx, tc.f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var actions []string
		for _, e := range got {
			actions = append(actions, e.Action)
		}
		if fmt.Sprint(actions) != fmt.Sprint(tc.want) {
			t.Errorf("%s: %v, want %v", name, actions, tc.want)
		}
	}
	if _, err := l.List(ctx, Filter{View: "nobody"}); !errors.Is(err, ErrView) {
		t.Errorf("unknown view: %v", err)
	}
	c, err := l.Count(ctx, Filter{View: "sign_ins"})
	if err != nil || c != (Counts{People: 3, Epiak: 2, SignIns: 2, Failed: 1, All: 7}) {
		t.Errorf("counts: %+v, %v", c, err)
	}
	c, err = l.Count(ctx, Filter{Search: "web1"})
	if err != nil || c != (Counts{People: 2, All: 2}) {
		t.Errorf("counts with a search: %+v, %v", c, err)
	}
}
