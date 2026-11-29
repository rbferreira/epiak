// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/golang/snappy"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/prompb"

	"github.com/rbferreira/epiak/internal/clock"
)

func encodeWrite(t *testing.T, series ...prompb.TimeSeries) []byte {
	t.Helper()
	raw, err := (&prompb.WriteRequest{Timeseries: series}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return snappy.Encode(nil, raw)
}

func series(name string, ts int64, v float64, pairs ...string) prompb.TimeSeries {
	ls := []prompb.Label{{Name: "__name__", Value: name}}
	for i := 0; i+1 < len(pairs); i += 2 {
		ls = append(ls, prompb.Label{Name: pairs[i], Value: pairs[i+1]})
	}
	return prompb.TimeSeries{Labels: ls, Samples: []prompb.Sample{{Timestamp: ts, Value: v}}}
}

func openAt(t *testing.T, now time.Time) *Store {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(Config{RawDir: dir + "/raw", ArchiveDir: dir + "/rollups", Log: quiet(), Clock: clock.NewFake(now)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestRemoteWriteIdentityFromTheCaller: the labels that say whose data it is come from the
// certificate, not from the payload (spec 003, research R9).
func TestRemoteWriteIdentityFromTheCaller(t *testing.T) {
	now := time.Now()
	s := openAt(t, now)
	ts := now.UnixMilli()
	body := encodeWrite(t,
		series("node_load1", ts, 0.5, "host", "db1", "instance", "db1", "job", "evil"),
		series("node_memory_MemAvailable_bytes", ts, 1e9))
	res, err := s.IngestRemoteWrite(ctx, body, 0, "job", "node", "instance", "web1", "host", "web1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Series != 2 || res.Samples != 2 || res.Dropped != 0 {
		t.Errorf("result %+v", res)
	}
	want := labels.FromStrings("__name__", "node_load1", "host", "web1", "instance", "web1", "job", "node").String()
	got := readAll(t, s, "node_load1", ts-1, ts+1)
	if len(got) != 1 || got[want] == nil {
		t.Errorf("stored %v, want only %s", got, want)
	}
}

func TestRemoteWriteSeriesLimit(t *testing.T) {
	now := time.Now()
	s := openAt(t, now)
	ts := now.UnixMilli()
	body := encodeWrite(t, series("a", ts, 1), series("b", ts, 1), series("c", ts, 1))
	res, err := s.IngestRemoteWrite(ctx, body, 2, "host", "web1")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Limited || res.Series != 2 || res.Samples != 2 || res.Dropped != 1 {
		t.Errorf("result %+v", res)
	}
	if len(readAll(t, s, "c", ts-1, ts+1)) != 0 {
		t.Error("the series over the limit was stored")
	}
}

// TestRemoteWriteRefusesTheFuture: samples more than ten minutes ahead are dropped, the rest of
// the batch is kept (research R16).
func TestRemoteWriteRefusesTheFuture(t *testing.T) {
	now := time.Now()
	s := openAt(t, now)
	body := encodeWrite(t,
		series("ahead", now.Add(11*time.Minute).UnixMilli(), 1),
		series("fine", now.Add(9*time.Minute).UnixMilli(), 1))
	res, err := s.IngestRemoteWrite(ctx, body, 0, "host", "web1")
	if err != nil {
		t.Fatal(err)
	}
	if res.TooNew != 1 || res.Dropped != 1 || res.Samples != 1 {
		t.Errorf("result %+v", res)
	}
}

// TestRemoteWriteReplayIsHarmless: a batch sent again after a lost answer stores nothing twice
// and is not an error.
func TestRemoteWriteReplayIsHarmless(t *testing.T) {
	now := time.Now()
	s := openAt(t, now)
	body := encodeWrite(t, series("m", now.UnixMilli(), 1))
	for range 2 {
		if _, err := s.IngestRemoteWrite(ctx, body, 0, "host", "web1"); err != nil {
			t.Fatal(err)
		}
	}
	for _, vals := range readAll(t, s, "m", now.UnixMilli()-1, now.UnixMilli()+1) {
		if len(vals) != 1 {
			t.Errorf("values %v", vals)
		}
	}
}

func TestRemoteWriteMalformed(t *testing.T) {
	s := openAt(t, time.Now())
	for name, body := range map[string][]byte{
		"not snappy":   []byte("plain"),
		"not protobuf": snappy.Encode(nil, []byte{0xff, 0xff, 0xff}),
		"no name":      encodeWrite(t, prompb.TimeSeries{Labels: []prompb.Label{{Name: "x", Value: "y"}}, Samples: []prompb.Sample{{Timestamp: 1, Value: 1}}}),
	} {
		if _, err := s.IngestRemoteWrite(ctx, body, 0, "host", "web1"); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestRemoteWriteRefusesAHugeDeclaredSize: the snappy header declares the decoded size and the
// decoder allocates it before reading anything, so a few bytes must not cost gigabytes.
func TestRemoteWriteRefusesAHugeDeclaredSize(t *testing.T) {
	s := openAt(t, time.Now())
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := s.IngestRemoteWrite(ctx, []byte{0xff, 0xff, 0xff, 0xff, 0x0f, 0x00}, 0, "host", "h")
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Errorf("allocated %d bytes for a 6-byte body", got)
	}
}
