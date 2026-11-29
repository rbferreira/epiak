// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package selfmon

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/query"
)

type answers func(expr string) []query.Sample

func (a answers) Vector(_ context.Context, expr string, _ time.Time) ([]query.Sample, error) {
	if strings.Contains(expr, "$window") {
		return nil, errors.New("the window must be filled in")
	}
	return a(expr), nil
}

func byID(in Inside) map[string]Measure {
	out := map[string]Measure{}
	for _, m := range in.Measures {
		out[m.ID] = m
	}
	return out
}

func TestReportBudgetsPerProfile(t *testing.T) {
	none := answers(func(string) []query.Sample { return nil })
	for _, c := range []struct {
		p                       Profile
		memory, disk, series    float64
		wantProfile             Profile
		wantAssumed, unknownArg bool
	}{
		{p: Standard, memory: 1536 << 20, disk: 30e9, series: 108_000, wantProfile: Standard},
		{p: Small, memory: 384 << 20, disk: 6e9, series: 10_800, wantProfile: Small},
		{p: "huge", memory: 1536 << 20, disk: 30e9, series: 108_000, wantProfile: Standard, wantAssumed: true},
	} {
		in, err := Report(context.Background(), none, c.p, c.wantAssumed, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		m := byID(in)
		if in.Profile != c.wantProfile || in.ProfileAssumed != c.wantAssumed {
			t.Errorf("%s: profile %s assumed %v", c.p, in.Profile, in.ProfileAssumed)
		}
		if *m["memory"].Budget != c.memory || *m["disk"].Budget != c.disk || *m["series"].Budget != c.series || *m["cpu"].Budget != 25 {
			t.Errorf("%s: budgets %v %v %v %v", c.p, *m["memory"].Budget, *m["disk"].Budget, *m["series"].Budget, *m["cpu"].Budget)
		}
		if m["scheduler_lag"].Budget != nil || m["agents"].Budget != nil || *m["query_latency"].Budget != 0.5 {
			t.Errorf("%s: lag %v agents %v", c.p, m["scheduler_lag"].Budget, m["agents"].Budget)
		}
	}
}

func TestReportValuesAndOver(t *testing.T) {
	a := answers(func(expr string) []query.Sample {
		switch {
		case strings.HasPrefix(expr, "process_resident_memory_bytes"):
			return []query.Sample{{Value: 1536 << 20}} // exactly at the limit: not over
		case strings.HasPrefix(expr, "rate(process_cpu_seconds_total"):
			return []query.Sample{{Value: 25.5}}
		case strings.Contains(expr, "epiak_check_scheduler_lag_seconds_bucket"):
			return []query.Sample{{Value: math.NaN()}} // no run in the window
		case strings.Contains(expr, "epiak_query_duration_seconds_bucket"):
			return []query.Sample{{Value: 0.2}}
		case strings.HasPrefix(expr, "epiak_rollup_failing_windows"):
			return []query.Sample{{Value: 1}}
		}
		return nil
	})
	in, err := Report(context.Background(), a, Standard, true, func() int64 { return 1 << 30 }, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m := byID(in)
	if m["memory"].Over || *m["memory"].Value != 1536<<20 {
		t.Errorf("memory %+v", m["memory"])
	}
	if !m["cpu"].Over || m["query_latency"].Over {
		t.Errorf("cpu %+v, query %+v", m["cpu"], m["query_latency"])
	}
	if m["scheduler_lag"].Value != nil || m["series"].Value != nil {
		t.Error("NaN and no data must be null, not zero")
	}
	if *m["disk"].Value != 1<<30 || m["disk"].Basis != BasisADR || m["series"].Basis != BasisDerived {
		t.Errorf("disk %+v", m["disk"])
	}
	// One failing rollup window is over its budget of none (spec 091).
	if r := m["rollup_failing"]; !r.Over || *r.Budget != 0 || *r.Value != 1 {
		t.Errorf("rollup_failing %+v", r)
	}
}

func TestReportQueryError(t *testing.T) {
	var q failing
	if _, err := Report(context.Background(), q, Standard, true, nil, time.Now()); err == nil {
		t.Error("want the query's error")
	}
}

type failing struct{}

func (failing) Vector(context.Context, string, time.Time) ([]query.Sample, error) {
	return nil, errors.New("boom")
}
