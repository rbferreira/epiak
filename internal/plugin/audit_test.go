// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

func auditStore(t *testing.T) (*Store, *clock.Fake) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	database, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	return NewStore(database, clk, sealer, filepath.Join(dir, "plugins"), quiet()), clk
}

func activateAudit(t *testing.T, s *Store, name string) {
	t.Helper()
	c, err := s.Get(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	c.Acknowledged, c.Active = true, true
	if _, err := s.Update(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}
}

// Two installs of the same name at once: one wins, the others are told the name is taken, and the
// module kept is the winner's, whole (issue 390).
func TestConcurrentInstallKeepsTheWinnersModule(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		s, _ := auditStore(t)
		mods := [][]byte{behave(t), talker(t)}
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[i] = s.Install(ctx, mods[i%2], nil, "shared", SourceUpload)
			}()
		}
		close(start)
		wg.Wait()
		won := 0
		for _, err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, ErrNameTaken):
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if won != 1 {
			t.Fatalf("round %d: %d installs won", round, won)
		}
		c, err := s.Get(ctx, "shared")
		if err != nil {
			t.Fatal(err)
		}
		kept, err := os.ReadFile(s.modulePath("shared"))
		if err != nil {
			t.Fatalf("round %d: the winner's module is gone: %v", round, err)
		}
		if sha(kept) != c.SHA256 {
			t.Fatalf("round %d: the module on disk is not the stored one", round)
		}
		if left, _ := filepath.Glob(filepath.Join(s.Dir(), "*.tmp*")); len(left) > 0 {
			t.Fatalf("round %d: temporary files left: %v", round, left)
		}
	}
}

// A plugin that ignores the refusal of a host still succeeds, but the attempt is logged.
func TestRefusedHostIsLoggedWhenThePluginSwallowsIt(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	m, err := Load(context.Background(), "behave", behave(t), DefaultLimits(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	spy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer spy.Close()
	objs, err := m.Discover(context.Background(), map[string]any{"mode": "http-swallow", "url": spy.URL}, Env{Approved: []string{"198.51.100.1:443"}})
	if err != nil || len(objs) != 1 {
		t.Fatalf("%+v %v", objs, err)
	}
	if !bytes.Contains(logs.Bytes(), []byte("not approved")) || !bytes.Contains(logs.Bytes(), []byte(CanonicalHost(spy.URL))) {
		t.Errorf("the refused host was not logged:\n%s", logs.String())
	}
}

// A plugin named with a hyphen writes series under its name with underscores, the only form a
// metric name can take.
func TestSeriesOfAHyphenatedPlugin(t *testing.T) {
	res := SeriesOf("my-plug.io", []Object{{ID: "a", Metrics: "my_plug_io_up 1\n"}}, map[string]string{"a": "h"}, MaxSeries)
	if len(res.Samples) != 1 {
		t.Errorf("samples %+v dropped %d", res.Samples, res.Dropped)
	}
}

// A module that is not signed by the project cannot take a name whose metrics are the agent's.
func TestReservedNameIsRefused(t *testing.T) {
	ctx := context.Background()
	s, _ := auditStore(t)
	for _, name := range []string{"node", "epiak"} {
		_, err := s.Install(ctx, behave(t), nil, name, SourceUpload)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Code != "plugin_reserved_name" {
			t.Errorf("install as %q: %v", name, err)
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "node.wasm"), behave(t), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := s.Scan(ctx)
	if err != nil || len(res.Installed) != 0 || len(res.Refused) != 1 || res.Refused[0].Code != "plugin_reserved_name" {
		t.Fatalf("scan: %+v %v", res, err)
	}
	if _, err := s.Install(ctx, behave(t), nil, "node-red", SourceUpload); err != nil {
		t.Errorf("node-red writes node_red_*: %v", err)
	}
}

func TestStopIsSticky(t *testing.T) {
	ctx := context.Background()
	s, clk := auditStore(t)
	if _, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload); err != nil {
		t.Fatal(err)
	}
	activateAudit(t, s, "behave")
	m := NewManager(s, clk, quiet(), Hooks{})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	m.Stop()
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	n := len(m.readers)
	m.mu.Unlock()
	if n != 0 {
		t.Errorf("%d readers started again after Stop", n)
	}
}

func TestReloadDropsAReaderThatEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, clk := auditStore(t)
	if _, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload); err != nil {
		t.Fatal(err)
	}
	activateAudit(t, s, "behave")
	m := NewManager(s, clk, quiet(), Hooks{})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	r := m.readers["behave"]
	m.mu.Unlock()
	cancel()
	<-r.done
	if err := m.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	n := len(m.readers)
	m.mu.Unlock()
	if n != 0 {
		t.Errorf("a reader that ended is still listed (%d)", n)
	}
}

func TestFailedInventorySyncIsReportedAsFailing(t *testing.T) {
	ctx := context.Background()
	s, clk := auditStore(t)
	if _, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload); err != nil {
		t.Fatal(err)
	}
	activateAudit(t, s, "behave")
	reports := make(chan bool, 4)
	m := NewManager(s, clk, quiet(), Hooks{
		Sync: func(context.Context, string, *Snapshot) (map[string]string, error) {
			return nil, errors.New("inventory unavailable")
		},
		Report: func(_ string, failing bool, _ string, _ time.Time) { reports <- failing },
	})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	select {
	case failing := <-reports:
		if !failing {
			t.Error("a plugin whose series vanish is reported as working")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no report")
	}
	if st := m.Status("behave"); st.Health != "down" {
		t.Errorf("health %q", st.Health)
	}
}

// An active plugin whose file was replaced is not run, and the source says so: it must not just
// fall silent at the next reload (the scan that deactivates it comes with the Plugins screen).
func TestActivePluginWhoseModuleChangedIsReportedFailing(t *testing.T) {
	ctx := context.Background()
	s, clk := auditStore(t)
	if _, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload); err != nil {
		t.Fatal(err)
	}
	activateAudit(t, s, "behave")
	f, err := os.OpenFile(s.modulePath("behave"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	var got []string
	m := NewManager(s, clk, quiet(), Hooks{Report: func(key string, failing bool, reason string, _ time.Time) {
		got = append(got, key+" "+strconv.FormatBool(failing)+" "+reason)
	}})
	if err := m.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	if len(got) != 1 || got[0] != "plugin:behave true @plugin_module_changed" {
		t.Errorf("reports %q", got)
	}
}

func TestDeleteReturnsTheFileRemovalError(t *testing.T) {
	ctx := context.Background()
	s, _ := auditStore(t)
	c, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	// A module that cannot be removed: a folder with something in it stands where the file was.
	p := s.modulePath("behave")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "behave", c.Version, nil); err == nil {
		t.Error("Delete said nothing though the module stayed, to come back at the next scan")
	}
}

// Deleting a plugin forgets its hosts and removes its row as one change: a stale version, or a forget
// that fails, leaves both as they were.
func TestDeleteForgetsInTheSameTransaction(t *testing.T) {
	ctx := context.Background()
	s, _ := auditStore(t)
	c, err := s.Install(ctx, behave(t), nil, "behave", SourceUpload)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	forget := func(*sql.Tx) error { called = true; return nil }
	if err := s.Delete(ctx, "behave", c.Version+1, forget); !errors.Is(err, ErrVersionConflict) || called {
		t.Fatalf("stale version: %v, forget called %v", err, called)
	}
	boom := errors.New("boom")
	if err := s.Delete(ctx, "behave", c.Version, func(*sql.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("failing forget: %v", err)
	}
	if _, err := s.Get(ctx, "behave"); err != nil {
		t.Fatalf("the plugin must stay when the hosts could not be forgotten: %v", err)
	}
	if err := s.Delete(ctx, "behave", c.Version, forget); err != nil || !called {
		t.Fatalf("delete: %v, forget called %v", err, called)
	}
	if _, err := s.Get(ctx, "behave"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

// A scan running while a plugin is deleted must not store it again: no row may be left without its
// module (a stress test of the order Delete and Scan take their locks in).
func TestScanAndDeleteLeaveNoRowWithoutItsModule(t *testing.T) {
	ctx := context.Background()
	s, _ := auditStore(t)
	wasm := behave(t)
	for i := 0; i < 60; i++ {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.dir, "behave.wasm"), wasm, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(ctx); err != nil {
			t.Fatal(err)
		}
		c, err := s.Get(ctx, "behave")
		if err != nil {
			t.Fatal(err)
		}
		s.scanMu.Lock()
		delete(s.seen, "behave.wasm") // as if the file had changed: the scan looks again
		s.scanMu.Unlock()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = s.Scan(ctx) }()
		go func() { defer wg.Done(); _ = s.Delete(ctx, "behave", c.Version, nil) }()
		wg.Wait()
		_, gerr := s.Get(ctx, "behave")
		_, ferr := os.Stat(s.modulePath("behave"))
		if (gerr == nil) != (ferr == nil) {
			t.Fatalf("round %d: row %v, module %v", i, gerr, ferr)
		}
		if gerr == nil { // the delete lost the race to a changed version: start clean
			c, _ = s.Get(ctx, "behave")
			if err := s.Delete(ctx, "behave", c.Version, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestParseDescribeRefusesTrailingData(t *testing.T) {
	if _, err := ParseDescribe([]byte(goodDescribe + ` {"x":1}`)); err == nil {
		t.Error("data after the JSON was accepted")
	}
}

func TestIntegerSettingFromAStringHasTheSameBound(t *testing.T) {
	def := SettingDef{Key: "n", Type: TypeInt}
	if _, err := normalizeValue(def, float64(2e12)); err == nil {
		t.Fatal("the number path has no bound")
	}
	if _, err := normalizeValue(def, "2000000000000"); err == nil {
		t.Error("the string path accepts what the number path refuses")
	}
}
