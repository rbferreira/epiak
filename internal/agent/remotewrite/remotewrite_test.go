// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package remotewrite

import (
	"math"
	"testing"

	"github.com/golang/snappy"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/prometheus/prompb"
	"google.golang.org/protobuf/proto"
)

// TestEncodeDecodesWithPrometheus: what the agent writes is what the server's decoder, the
// Prometheus library's own, reads.
func TestEncodeDecodesWithPrometheus(t *testing.T) {
	in := []Series{
		{Labels: []Label{{"__name__", "node_load1"}}, Value: 0.25},
		{Labels: []Label{{"__name__", "node_filesystem_avail_bytes"}, {"device", "/dev/sda1"}, {"mountpoint", "/"}}, Value: 1e9},
		{Labels: []Label{{"__name__", "nan"}}, Value: math.NaN()},
	}
	raw, err := snappy.Decode(nil, Encode(in, 1_700_000_000_123))
	if err != nil {
		t.Fatal(err)
	}
	var req prompb.WriteRequest
	if err := req.Unmarshal(raw); err != nil {
		t.Fatal(err)
	}
	if len(req.Timeseries) != 3 {
		t.Fatalf("%d series", len(req.Timeseries))
	}
	ts := req.Timeseries[1]
	if len(ts.Labels) != 3 || ts.Labels[2].Name != "mountpoint" || ts.Labels[2].Value != "/" ||
		len(ts.Samples) != 1 || ts.Samples[0].Value != 1e9 || ts.Samples[0].Timestamp != 1_700_000_000_123 {
		t.Errorf("series %+v", ts)
	}
	if !math.IsNaN(req.Timeseries[2].Samples[0].Value) {
		t.Error("NaN lost")
	}
}

func TestFromFamilies(t *testing.T) {
	mfs := []*dto.MetricFamily{
		{Name: proto.String("node_cpu_seconds_total"), Type: dto.MetricType_COUNTER.Enum(), Metric: []*dto.Metric{{
			Label:   []*dto.LabelPair{{Name: proto.String("mode"), Value: proto.String("idle")}, {Name: proto.String("cpu"), Value: proto.String("0")}},
			Counter: &dto.Counter{Value: proto.Float64(12.5)},
		}}},
		{Name: proto.String("lat"), Type: dto.MetricType_HISTOGRAM.Enum(), Metric: []*dto.Metric{{
			Histogram: &dto.Histogram{SampleCount: proto.Uint64(3), SampleSum: proto.Float64(1.5),
				Bucket: []*dto.Bucket{{UpperBound: proto.Float64(0.5), CumulativeCount: proto.Uint64(2)}}},
		}}},
	}
	got := map[string]float64{}
	for _, s := range FromFamilies(mfs) {
		key := ""
		for _, l := range s.Labels {
			key += l.Name + "=" + l.Value + ","
		}
		got[key] = s.Value
	}
	for key, want := range map[string]float64{
		"__name__=node_cpu_seconds_total,cpu=0,mode=idle,": 12.5,
		"__name__=lat_bucket,le=0.5,":                      2,
		"__name__=lat_bucket,le=+Inf,":                     3,
		"__name__=lat_sum,":                                1.5,
		"__name__=lat_count,":                              3,
	} {
		if v, ok := got[key]; !ok || v != want {
			t.Errorf("%s = %v (present %v), want %v; all %v", key, v, ok, want, got)
		}
	}
}
