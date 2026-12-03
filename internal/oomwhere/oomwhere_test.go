// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package oomwhere

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func setup(t *testing.T) *Finder {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	const ts = "2026-01-01T00:00:00Z"
	err = d.Write(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO proxmox_clusters (id, name, url, token_id, secret, created_at, updated_at) VALUES (1, 'a', 'https://192.0.2.1', 't', x'00', '` + ts + `', '` + ts + `')`,
			`INSERT INTO proxmox_clusters (id, name, url, token_id, secret, created_at, updated_at) VALUES (2, 'b', 'https://192.0.2.2', 't', x'00', '` + ts + `', '` + ts + `')`,
			`INSERT INTO hosts (name, address, created_at, updated_at, proxmox_cluster_id, proxmox_id) VALUES ('node1', '192.0.2.1', '` + ts + `', '` + ts + `', 1, 'node/node1')`,
			`INSERT INTO hosts (name, address, created_at, updated_at, proxmox_cluster_id, proxmox_id) VALUES ('notes', '192.0.2.5', '` + ts + `', '` + ts + `', 1, 'lxc/117')`,
			`INSERT INTO hosts (name, address, created_at, updated_at, proxmox_cluster_id, proxmox_id) VALUES ('other117', '192.0.2.6', '` + ts + `', '` + ts + `', 2, 'lxc/117')`,
			`INSERT INTO hosts (name, address, created_at, updated_at) VALUES ('plain', '192.0.2.7', '` + ts + `', '` + ts + `')`,
			`INSERT INTO hosts (name, address, created_at, updated_at, proxmox_cluster_id, proxmox_id) VALUES ('only9', '192.0.2.8', '` + ts + `', '` + ts + `', 2, 'lxc/9')`,
			`INSERT INTO containers (host_id, name, container_id, state, first_seen, last_seen)
				SELECT id, 'jc8wo4cwg4ks', '3f2a1b9c0d4e` + "aa" + `', 'running', '` + ts + `', '` + ts + `' FROM hosts WHERE name = 'node1'`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Finder{DB: d}
}

func addKill(t *testing.T, f *Finder, host, key string, at time.Time, detail string) {
	t.Helper()
	err := f.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, 'oom_kill', ?, ?, ? FROM hosts WHERE name = ?`, db.FormatTime(at), key, detail, db.FormatTime(at), host)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestKillsNameTheGuestAndTheContainer(t *testing.T) {
	f := setup(t)
	addKill(t, f, "node1", "a", t0, `{"scope":"cgroup","process":"notes-server","place_kind":"lxc","place":"117"}`)
	addKill(t, f, "node1", "b", t0.Add(time.Minute), `{"scope":"cgroup","process":"node","place_kind":"container","place":"3f2a1b9c0d4e"}`)
	addKill(t, f, "node1", "c", t0.Add(2*time.Minute), `{"scope":"host","process":"java"}`)
	addKill(t, f, "node1", "d", t0.Add(3*time.Minute), `{"count":"2"}`) // the counter's fallback: no scope, no information
	addKill(t, f, "node1", "e", t0.Add(4*time.Minute), `{"scope":"cgroup","process":"x","place_kind":"lxc","place":"500"}`)
	addKill(t, f, "node1", "old", t0.Add(-time.Hour), `{"scope":"host","process":"old"}`)
	got, err := f.Kills(ctx, "node1", t0.Add(-time.Minute), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("%d kills: %+v", len(got), got)
	}
	if got[0].Name != "notes" || got[0].Kind != KindLXC || got[0].Process != "notes-server" {
		t.Errorf("the guest is the host of its cluster, not the other cluster's 117: %+v", got[0])
	}
	if got[1].Name != "jc8wo4cwg4ks" {
		t.Errorf("the container by the start of its id: %+v", got[1])
	}
	if got[2].Scope != ScopeHost || got[2].Kind != "" || got[2].Name != "" {
		t.Errorf("a kill of the machine has no place: %+v", got[2])
	}
	if got[3].Name != "" || got[3].Ref != "500" {
		t.Errorf("an unknown guest keeps its id: %+v", got[3])
	}
	// The end of the window is honoured.
	if got, _ := f.Kills(ctx, "node1", t0.Add(-time.Minute), t0.Add(30*time.Second)); len(got) != 1 {
		t.Errorf("window: %+v", got)
	}
}

func TestAGuestIdWithoutAClusterIsUsedOnlyWhenItIsTheOnly(t *testing.T) {
	f := setup(t)
	addKill(t, f, "plain", "a", t0, `{"scope":"cgroup","process":"p","place_kind":"lxc","place":"117"}`) // two clusters have a 117
	addKill(t, f, "plain", "b", t0, `{"scope":"cgroup","process":"p","place_kind":"lxc","place":"9"}`)   // only one has a 9
	got, err := f.Kills(ctx, "plain", t0.Add(-time.Minute), time.Time{})
	if err != nil || len(got) != 2 {
		t.Fatal(err, got)
	}
	if got[0].Name != "" || got[1].Name != "only9" {
		t.Errorf("%+v", got)
	}
}

func TestSummarize(t *testing.T) {
	cg := func(ref, name, proc string) Kill {
		return Kill{Scope: ScopeCgroup, Kind: KindLXC, Ref: ref, Name: name, Process: proc, At: t0}
	}
	if _, ok := Summarize(nil); ok {
		t.Error("nothing to say")
	}
	s, _ := Summarize([]Kill{cg("1", "one", "a"), cg("2", "two", "b"), cg("2", "two", "b")})
	if s.Scope != ScopeCgroup || s.Name != "two" || s.Process != "b" || s.Kills != 2 || s.Programs != 1 {
		t.Errorf("the place hit most often: %+v", s)
	}
	s, _ = Summarize([]Kill{cg("2", "two", "a"), cg("2", "two", "b")})
	if s.Process != "" || s.Programs != 2 {
		t.Errorf("several programs: %+v", s)
	}
	s, _ = Summarize([]Kill{cg("2", "two", "a"), {Scope: ScopeHost, Process: "java"}})
	if s.Scope != ScopeHost || s.Process != "java" || s.Kills != 1 {
		t.Errorf("the machine outweighs a group: %+v", s)
	}
}

// A guest of another cluster is not the guest of this node (review of #329).
func TestAGuestOfAnotherClusterIsNotNamed(t *testing.T) {
	f := setup(t)
	addKill(t, f, "node1", "a", t0, `{"scope":"cgroup","process":"p","place_kind":"lxc","place":"9"}`) // node1 is in cluster 1, lxc/9 only in 2
	got, err := f.Kills(ctx, "node1", t0.Add(-time.Minute), time.Time{})
	if err != nil || len(got) != 1 || got[0].Name != "" || got[0].Ref != "9" {
		t.Errorf("%v %+v", err, got)
	}
}

// Two containers that share the start of their ids are not told apart: no name.
func TestAmbiguousContainerPrefixHasNoName(t *testing.T) {
	f := setup(t)
	err := f.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO containers (host_id, name, container_id, state, first_seen, last_seen)
			SELECT id, 'twin', '3f2a1b9c0d4eff', 'running', 'x', 'x' FROM hosts WHERE name = 'node1'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	addKill(t, f, "node1", "a", t0, `{"scope":"cgroup","process":"p","place_kind":"container","place":"3f2a1b9c0d4e"}`)
	got, _ := f.Kills(ctx, "node1", t0.Add(-time.Minute), time.Time{})
	if len(got) != 1 || got[0].Name != "" {
		t.Errorf("%+v", got)
	}
}

// In a storm the newest kills are the ones read, oldest first.
func TestAStormKeepsTheNewestKills(t *testing.T) {
	f := setup(t)
	err := f.DB.Write(ctx, func(tx *sql.Tx) error {
		for i := 0; i < 250; i++ {
			at := t0.Add(time.Duration(i) * time.Second)
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
				SELECT id, ?, 'oom_kill', ?, ?, ? FROM hosts WHERE name = 'node1'`, db.FormatTime(at), fmt.Sprint("k", i),
				fmt.Sprintf(`{"scope":"host","process":"p%d"}`, i), db.FormatTime(at)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.Kills(ctx, "node1", t0, time.Time{})
	if err != nil || len(got) != 200 {
		t.Fatal(err, len(got))
	}
	if got[0].Process != "p50" || got[199].Process != "p249" {
		t.Errorf("%s … %s", got[0].Process, got[199].Process)
	}
}
