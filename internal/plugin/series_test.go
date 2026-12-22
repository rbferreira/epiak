// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/value"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/store"
)

func TestSeriesOf(t *testing.T) {
	objs := []Object{
		{ID: "switch/a", Metrics: "# TYPE unifi_port_up gauge\n" +
			`unifi_port_up{port="1",name="Port 1"} 1` + "\n" +
			`unifi_port_up{port="2",name="Port 2",host="spoofed",id="x",plugin="other"} 0` + "\n" +
			"node_load1 3\n" + // another source's name: dropped
			"up 1\n" +
			`unifi_port_up{port="1",name="Port 1"} 5` + "\n"}, // repeated: the first is kept
		{ID: "ap/b", Metrics: "unifi_device_up 1\nunifi_device_clients 4\nthis is not a sample\nunifi_device_cpu_percent 9\n"},
		{ID: "ap/lost", Metrics: "unifi_device_up 1\n"}, // no host: dropped
		{ID: "gateway/c"}, // no metrics
	}
	hosts := map[string]string{"switch/a": "sw-1", "ap/b": "ap-1", "gateway/c": "gw"}
	res := SeriesOf("unifi", objs, hosts, MaxSeries)
	got := map[string]float64{}
	for _, s := range res.Samples {
		got[strings.Join(s.Labels, " ")] = s.Value
	}
	want := map[string]float64{
		"__name__ unifi_port_up host sw-1 id switch/a name Port 1 plugin unifi port 1": 1,
		"__name__ unifi_port_up host sw-1 id switch/a name Port 2 plugin unifi port 2": 0, // its host, id and plugin replaced
		"__name__ unifi_device_up host ap-1 id ap/b plugin unifi":                      1,
		"__name__ unifi_device_clients host ap-1 id ap/b plugin unifi":                 4, // read before the bad line
	}
	if len(got) != len(want) {
		t.Fatalf("samples:\n%v", got)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%q: %v %v", k, g, ok)
		}
	}
	if res.Dropped != 3 { // node_load1, up, the object with no host
		t.Errorf("dropped %d", res.Dropped)
	}

	capped := SeriesOf("unifi", objs, hosts, 2)
	if len(capped.Samples) != 2 || capped.Dropped != 5 {
		t.Errorf("cap of 2: %d kept, %d dropped", len(capped.Samples), capped.Dropped)
	}
}

// A plugin cannot hand the store series with as many labels, or as long, as it likes.
func TestSeriesOfLimitsLabels(t *testing.T) {
	many := make([]string, 0, 30)
	for i := range 30 {
		many = append(many, "l"+strconv.Itoa(i)+`="v"`)
	}
	objs := []Object{{ID: "a", Metrics: "unifi_ok 1\n" +
		"unifi_many{" + strings.Join(many, ",") + "} 1\n" +
		`unifi_long{name="` + strings.Repeat("x", maxLabelText+1) + `"} 1` + "\n" +
		`unifi_edge{name="` + strings.Repeat("x", maxLabelText) + `"} 1` + "\n"}}
	res := SeriesOf("unifi", objs, map[string]string{"a": "h"}, MaxSeries)
	if len(res.Samples) != 2 || res.Dropped != 2 {
		t.Fatalf("%d kept, %d dropped; want unifi_ok and unifi_edge kept", len(res.Samples), res.Dropped)
	}
}

type fakeApp struct {
	sink *fakeSink
	rows []string
}

func (a *fakeApp) Append(_ uint64, l labels.Labels, _ int64, v float64) (uint64, error) {
	val := "stale"
	if !value.IsStaleNaN(v) {
		val = strconv.FormatFloat(v, 'g', -1, 64)
	}
	a.rows = append(a.rows, l.Get("id")+" "+l.Get("__name__")+" "+val)
	return 0, nil
}
func (a *fakeApp) Commit() error   { a.sink.commits = append(a.sink.commits, a.rows); return nil }
func (a *fakeApp) Rollback() error { return nil }

type fakeSink struct{ commits [][]string }

func (s *fakeSink) Appender(context.Context) store.Appender { return &fakeApp{sink: s} }

// TestSeriesWrittenAndEnded: a read writes its samples; one that no longer has an object's series
// ends them with a stale marker; a stopped plugin ends all.
func TestSeriesWrittenAndEnded(t *testing.T) {
	sink := &fakeSink{}
	m := &Manager{clock: clock.Real(), log: slog.New(slog.NewTextHandler(io.Discard, nil)), hooks: Hooks{Sink: sink}}
	r := &reader{cfg: Resolved{Config: Config{Name: "unifi"}}, m: m}
	ctx := context.Background()
	a := Sample{Labels: []string{"__name__", "unifi_device_up", "host", "a", "id", "ap/a", "plugin", "unifi"}, Value: 1}
	b := Sample{Labels: []string{"__name__", "unifi_device_up", "host", "b", "id", "ap/b", "plugin", "unifi"}, Value: 1}
	r.writeSeries(ctx, time.Unix(100, 0), []Sample{a, b})
	r.writeSeries(ctx, time.Unix(160, 0), []Sample{a}) // b left the plugin
	r.writeSeries(ctx, time.Unix(220, 0), nil)         // the read failed
	r.writeSeries(ctx, time.Unix(280, 0), nil)         // nothing to end: no commit
	want := [][]string{
		{"ap/a unifi_device_up 1", "ap/b unifi_device_up 1"},
		{"ap/a unifi_device_up 1", "ap/b unifi_device_up stale"},
		{"ap/a unifi_device_up stale"},
	}
	if len(sink.commits) != len(want) {
		t.Fatalf("commits: %v", sink.commits)
	}
	for i := range want {
		if strings.Join(sink.commits[i], "|") != strings.Join(want[i], "|") {
			t.Errorf("commit %d: %v, want %v", i, sink.commits[i], want[i])
		}
	}
}
