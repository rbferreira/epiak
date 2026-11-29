// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package remotewrite encodes gathered metrics as a Prometheus remote-write 1.0 request
// (spec 003, research R2). The message has four small types, so it is written by hand with
// protowire instead of pulling the Prometheus library and its protobuf runtime into the agent.
//
//	WriteRequest { repeated TimeSeries timeseries = 1; }
//	TimeSeries   { repeated Label labels = 1; repeated Sample samples = 2; }
//	Label        { string name = 1; string value = 2; }
//	Sample       { double value = 1; int64 timestamp = 2; }
package remotewrite

import (
	"math"
	"sort"
	"strconv"

	"github.com/golang/snappy"
	dto "github.com/prometheus/client_model/go"
	"google.golang.org/protobuf/encoding/protowire"
)

// Label is one label pair.
type Label struct{ Name, Value string }

// Series is one sample of one series.
type Series struct {
	Labels []Label // sorted by name, __name__ first
	Value  float64
}

// FromFamilies flattens gathered families into series, as a scrape of the same metrics would
// produce them: summaries and histograms become their _sum, _count, quantile and _bucket series.
func FromFamilies(mfs []*dto.MetricFamily) []Series {
	var out []Series
	for _, mf := range mfs {
		name := mf.GetName()
		for _, m := range mf.GetMetric() {
			base := make([]Label, 0, len(m.GetLabel())+1)
			for _, l := range m.GetLabel() {
				base = append(base, Label{l.GetName(), l.GetValue()})
			}
			add := func(suffix string, v float64, extra ...Label) {
				ls := make([]Label, 0, len(base)+len(extra)+1)
				ls = append(ls, Label{"__name__", name + suffix})
				ls = append(ls, base...)
				ls = append(ls, extra...)
				sort.Slice(ls, func(i, j int) bool { return ls[i].Name < ls[j].Name })
				out = append(out, Series{Labels: ls, Value: v})
			}
			switch mf.GetType() {
			case dto.MetricType_COUNTER:
				add("", m.GetCounter().GetValue())
			case dto.MetricType_GAUGE:
				add("", m.GetGauge().GetValue())
			case dto.MetricType_SUMMARY:
				s := m.GetSummary()
				for _, q := range s.GetQuantile() {
					add("", q.GetValue(), Label{"quantile", formatFloat(q.GetQuantile())})
				}
				add("_sum", s.GetSampleSum())
				add("_count", float64(s.GetSampleCount()))
			case dto.MetricType_HISTOGRAM, dto.MetricType_GAUGE_HISTOGRAM:
				h := m.GetHistogram()
				infSeen := false
				for _, b := range h.GetBucket() {
					if math.IsInf(b.GetUpperBound(), 1) {
						infSeen = true
					}
					add("_bucket", float64(b.GetCumulativeCount()), Label{"le", formatFloat(b.GetUpperBound())})
				}
				if !infSeen {
					add("_bucket", float64(h.GetSampleCount()), Label{"le", "+Inf"})
				}
				add("_sum", h.GetSampleSum())
				add("_count", float64(h.GetSampleCount()))
			default:
				add("", m.GetUntyped().GetValue())
			}
		}
	}
	return out
}

func formatFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// Encode returns the snappy-compressed request for series, every sample at ts (milliseconds).
func Encode(series []Series, ts int64) []byte {
	var req []byte
	for _, s := range series {
		var tsMsg []byte
		for _, l := range s.Labels {
			var lb []byte
			lb = protowire.AppendTag(lb, 1, protowire.BytesType)
			lb = protowire.AppendString(lb, l.Name)
			lb = protowire.AppendTag(lb, 2, protowire.BytesType)
			lb = protowire.AppendString(lb, l.Value)
			tsMsg = protowire.AppendTag(tsMsg, 1, protowire.BytesType)
			tsMsg = protowire.AppendBytes(tsMsg, lb)
		}
		var sb []byte
		sb = protowire.AppendTag(sb, 1, protowire.Fixed64Type)
		sb = protowire.AppendFixed64(sb, math.Float64bits(s.Value))
		sb = protowire.AppendTag(sb, 2, protowire.VarintType)
		sb = protowire.AppendVarint(sb, uint64(ts))
		tsMsg = protowire.AppendTag(tsMsg, 2, protowire.BytesType)
		tsMsg = protowire.AppendBytes(tsMsg, sb)
		req = protowire.AppendTag(req, 1, protowire.BytesType)
		req = protowire.AppendBytes(req, tsMsg)
	}
	return snappy.Encode(nil, req)
}
