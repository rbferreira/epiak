// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/db"
)

// TestHostPageQueries: the requests behind a host's page ask the database for a bounded number of
// statements, however many hosts and entries there are (spec 073, FR-004, FR-005). The page shares
// one core with everything else on a small machine; a query per host or per entry would show here.
func TestHostPageQueries(t *testing.T) {
	var counter *db.QueryCounter
	openDB = func(ctx context.Context, path string) (*db.DB, error) {
		d, c, err := db.OpenCounting(ctx, path)
		counter = c
		return d, err
	}
	t.Cleanup(func() { openDB = func(ctx context.Context, path string) (*db.DB, error) { return db.Open(ctx, path) } })
	e, admin, _ := liveEnv(t)

	addHost := func(n int) {
		name := fmt.Sprintf("web%d", n)
		e.expect(admin.do("POST", "/hosts", map[string]any{"name": name, "address": fmt.Sprintf("192.0.2.%d", n+1)}), 201, "")
		e.expect(admin.do("POST", "/checks", map[string]any{"host": name, "name": "port", "type": "tcp",
			"params": map[string]any{"address": "192.0.2.1", "port": 22}}), 201, "")
	}
	addEntry := func(n int) {
		e.expect(admin.do("POST", "/knowledge", map[string]any{"type": "note", "title": fmt.Sprintf("Note %d about web1", n),
			"subjects": []string{"host:web1"}}), 201, "")
	}
	page := []string{
		"/hosts/web1",
		"/checks?host=web1",
		"/incidents?object=host:web1&state=all&limit=10",
		"/knowledge/retrieve?object=host:web1",
	}
	measure := func() map[string]int64 {
		out := map[string]int64{}
		for _, p := range page {
			counter.Reset()
			e.expect(admin.do("GET", p, nil), 200, "")
			out[p] = counter.Count()
		}
		return out
	}
	for n := 1; n <= 2; n++ {
		addHost(n)
	}
	for n := 1; n <= 3; n++ {
		addEntry(n)
	}
	small := measure()
	for n := 3; n <= 25; n++ {
		addHost(n)
	}
	for n := 4; n <= 40; n++ {
		addEntry(n)
	}
	large := measure()
	for _, p := range page {
		t.Logf("%-50s %d statements with 2 hosts and 3 entries, %d with 25 and 40", p, small[p], large[p])
		if large[p] > small[p] { // retrieval asks less once ten entries are found early
			t.Errorf("%s: %d statements grew to %d with more hosts and entries", p, small[p], large[p])
		}
	}
	for p, ceiling := range map[string]int64{"/hosts/web1": 5, "/checks?host=web1": 3, "/incidents?object=host:web1&state=all&limit=10": 2,
		"/knowledge/retrieve?object=host:web1": 8} {
		if large[p] > ceiling {
			t.Errorf("%s: %d statements, more than the %d it needs", p, large[p], ceiling)
		}
	}
}
