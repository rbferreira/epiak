// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package remotewrite

import (
	"context"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/store"
)

// fakeWriter plays the store: the body is a list of series hashes, one sample each.
type fakeWriter struct{ got store.WriteOptions }

func (f *fakeWriter) IngestRemoteWriteWith(_ context.Context, body []byte, o store.WriteOptions) (store.WriteResult, error) {
	f.got = o
	var res store.WriteResult
	for _, h := range body {
		if o.Admit(uint64(h)) {
			res.Samples++
			res.Series++
		} else {
			res.Limited = true
			res.Dropped++
			res.Capped++
		}
	}
	return res, nil
}

func TestCapPerSourceAndExpiry(t *testing.T) {
	clk := clock.NewFake(time.Unix(1_800_000_000, 0))
	w := &fakeWriter{}
	r := &Receiver{Writer: w, Clock: clk}
	ctx := context.Background()

	res, _ := r.Ingest(ctx, 1, "prom-a", []byte{1, 2, 3, 4, 5}, 3)
	if res.Samples != 3 || res.Capped != 2 {
		t.Fatalf("first request: %+v", res)
	}
	if w.got.Identity[0] != SourceLabel || w.got.Identity[1] != "prom-a" {
		t.Errorf("identity %v", w.got.Identity)
	}
	// Series already active keep being stored at the cap; a new one is refused.
	res, _ = r.Ingest(ctx, 1, "prom-a", []byte{1, 2, 3, 9}, 3)
	if res.Samples != 3 || res.Capped != 1 {
		t.Fatalf("at the cap: %+v", res)
	}
	// Another source has its own cap.
	res, _ = r.Ingest(ctx, 2, "prom-b", []byte{1, 2, 3, 4}, 3)
	if res.Samples != 3 || res.Capped != 1 {
		t.Fatalf("second source: %+v", res)
	}
	// After the window with no data, room is freed.
	clk.Advance(ActiveWindow + time.Minute)
	res, _ = r.Ingest(ctx, 1, "prom-a", []byte{7, 8, 9}, 3)
	if res.Samples != 3 || res.Capped != 0 {
		t.Fatalf("after expiry: %+v", res)
	}

	st := r.Stats()
	if len(st) != 2 || st[0].Source != "prom-a" {
		t.Fatalf("stats: %+v", st)
	}
	if st[0].ActiveSeries != 3 || st[0].SamplesStored != 9 || st[0].SamplesRefused != 3 {
		t.Errorf("prom-a: %+v", st[0])
	}
}

func TestRateOverTheLastMinute(t *testing.T) {
	clk := clock.NewFake(time.Unix(1_800_000_000, 0))
	r := &Receiver{Writer: &fakeWriter{}, Clock: clk}
	body := make([]byte, 60)
	for i := range body {
		body[i] = byte(i)
	}
	_, _ = r.Ingest(context.Background(), 1, "p", body, 0)
	if got := r.Stats()[0].SamplesPerS; got != 1 {
		t.Errorf("rate = %v, want 1 (60 samples in a minute)", got)
	}
	clk.Advance(2 * time.Minute)
	if got := r.Stats()[0].SamplesPerS; got != 0 {
		t.Errorf("rate after two quiet minutes = %v, want 0", got)
	}
}
