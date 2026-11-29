// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/store"
)

// fixed answers an instant query by a word of its expression.
type fixed map[string]float64

func (f fixed) Vector(_ context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	for word, v := range f {
		if strings.Contains(expr, word) {
			return []query.Sample{{Value: v}}, nil
		}
	}
	return nil, nil
}

func measures(t *testing.T, r resp) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, m := range r.body["measures"].([]any) {
		m := m.(map[string]any)
		out[m["id"].(string)] = m
	}
	return out
}

// TestInside covers spec 018: the standard profile's budgets from Go, over budget computed on the
// server, a measure with no data or no budget, and who may read it.
func TestInside(t *testing.T) {
	e, admin, _ := liveEnv(t)

	// Nothing stored yet: every value is null, never zero; the budgets are there.
	r := admin.do("GET", "/status/inside", nil)
	e.expect(r, 200, "")
	if r.body["profile"] != "standard" || r.body["profile_assumed"] != false {
		t.Fatalf("profile = %v assumed %v", r.body["profile"], r.body["profile_assumed"])
	}
	m := measures(t, r)
	if len(m) != 8 {
		t.Fatalf("%d measures: %v", len(m), m)
	}
	for id, x := range m {
		if x["value"] != nil || x["over"] != false || x["query"] == "" {
			t.Errorf("%s: %v", id, x)
		}
	}
	if m["memory"]["budget"] != float64(1536<<20) || m["memory"]["basis"] != "adr-0011" || m["series"]["basis"] != "derived" {
		t.Errorf("memory %v, series %v", m["memory"], m["series"])
	}
	if m["scheduler_lag"]["budget"] != nil || m["agents"]["budget"] != nil {
		t.Errorf("lag and agents have no budget in ADR-0011: %v %v", m["scheduler_lag"], m["agents"])
	}

	// Values, one over its budget; the storage size comes from the storage, not a series.
	e.api.Query = fixed{"process_resident_memory_bytes": 2 << 30, "prometheus_tsdb_head_series": 5000, "epiak_agents_connected": 3}
	e.api.Health.Storage = func() store.Overview { return store.Overview{DiskBytes: 1e9} }
	m = measures(t, admin.do("GET", "/status/inside", nil))
	if m["memory"]["over"] != true || m["series"]["over"] != false || m["series"]["value"] != float64(5000) {
		t.Errorf("memory %v, series %v", m["memory"], m["series"])
	}
	if m["disk"]["value"] != float64(1e9) || m["disk"]["over"] != false || m["agents"]["value"] != float64(3) {
		t.Errorf("disk %v, agents %v", m["disk"], m["agents"])
	}
	e.api.Health.Storage = func() store.Overview { return store.Overview{DiskBytes: 31e9} }
	if m = measures(t, admin.do("GET", "/status/inside", nil)); m["disk"]["over"] != true {
		t.Errorf("disk past 30 GB: %v", m["disk"])
	}

	// Every role reads it, as the status; a panel does not.
	e.expect(admin.do("POST", "/users", map[string]any{"username": "ana", "password": newPassword, "role": "viewer"}), 201, "")
	viewer := e.client()
	e.expect(viewer.login("ana", newPassword), 200, "")
	e.expect(viewer.do("GET", "/status/inside", nil), 200, "")
	p := admin.do("POST", "/panels", map[string]any{"name": "office TV"})
	e.expect(p, 201, "")
	link, _ := p.body["link"].(string)
	tv := e.client()
	e.expect(tv.do("POST", "/panels/claim", map[string]string{"code": link[strings.Index(link, "#")+1:]}), 204, "")
	e.expect(tv.do("GET", "/status/inside", nil), 403, "panel_read_only")
}

// TestInsideFollowsProfileSetting covers spec 038: the budgets compared are those of the profile in
// the settings, standard by default, and a bad profile is refused.
func TestInsideFollowsProfileSetting(t *testing.T) {
	e, admin, _ := liveEnv(t)
	patch := func(profile string) resp {
		t.Helper()
		return admin.do("PATCH", "/settings", map[string]any{"self_profile": profile}, "If-Match", versionOf(admin.do("GET", "/settings", nil)))
	}
	e.api.Query = fixed{"process_resident_memory_bytes": 1 << 30}
	m := measures(t, admin.do("GET", "/status/inside", nil))
	if m["memory"]["budget"] != float64(1536<<20) || m["memory"]["over"] != false {
		t.Fatalf("default: %v", m["memory"])
	}
	e.expect(patch("small"), 200, "")
	r := admin.do("GET", "/status/inside", nil)
	if r.body["profile"] != "small" {
		t.Fatalf("profile = %v", r.body["profile"])
	}
	m = measures(t, r)
	if m["memory"]["budget"] != float64(384<<20) || m["memory"]["over"] != true || m["series"]["budget"] != float64(10_800) {
		t.Errorf("small: memory %v, series %v", m["memory"], m["series"])
	}
	e.expect(patch("huge"), 400, "")
	e.expect(patch("standard"), 200, "")
	if m = measures(t, admin.do("GET", "/status/inside", nil)); m["memory"]["budget"] != float64(1536<<20) {
		t.Errorf("back to standard: %v", m["memory"])
	}
}
