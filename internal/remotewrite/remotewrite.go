// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package remotewrite receives the data of a Prometheus that is not an Epiak agent (spec 058): it
// keeps, per source, which series are active against a cap, and the counters Settings shows. It
// does not touch the time-series storage (ADR-0004): the request is stored by internal/store.
package remotewrite

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/store"
)

// SourceLabel is the label every incoming series carries, with the source's name.
const SourceLabel = "remote_source"

// ActiveWindow is how long a series that sent nothing still counts against the cap.
const ActiveWindow = 10 * time.Minute

// MoveAside are the labels of Epiak's own identity that a sender may have set: they are kept as
// exported_<name>, so an incoming series is never read as an Epiak host's.
var MoveAside = []string{"host", "node"}

const (
	pruneEvery  = 30 * time.Second
	rateBucketS = 5
	rateBuckets = 12 // 12 x 5 s: the last minute
	rateWindowS = rateBucketS * rateBuckets
)

// Writer is the part of the store the receiver uses.
type Writer interface {
	IngestRemoteWriteWith(ctx context.Context, compressed []byte, opts store.WriteOptions) (store.WriteResult, error)
}

// Receiver admits series per source and counts what arrives.
type Receiver struct {
	Writer Writer
	Clock  clock.Clock

	mu      sync.Mutex
	sources map[int64]*source
}

type bucket struct {
	slot int64
	n    int64
}

type source struct {
	name      string
	seen      map[uint64]time.Time // series hash -> last time it was sent
	lastPrune time.Time
	stored    int64
	capped    int64
	dropped   int64
	histogram int64
	last      time.Time
	rate      [rateBuckets]bucket
}

// Stats is what Settings shows for one source.
type Stats struct {
	Source          string    `json:"source"`
	ActiveSeries    int       `json:"active_series"`
	SamplesPerS     float64   `json:"samples_per_s"`
	SamplesStored   int64     `json:"samples_stored"`
	SamplesRefused  int64     `json:"samples_refused"`
	SamplesDropped  int64     `json:"samples_dropped"`
	HistogramsSkips int64     `json:"histograms_ignored"`
	LastWriteAt     time.Time `json:"last_write_at"`
}

func (r *Receiver) src(id int64, name string) *source {
	if r.sources == nil {
		r.sources = map[int64]*source{}
	}
	s := r.sources[id]
	if s == nil {
		s = &source{seen: map[uint64]time.Time{}}
		r.sources[id] = s
	}
	s.name = name
	return s
}

// prune forgets the series that sent nothing for the window, at most every pruneEvery.
func (s *source) prune(now time.Time) {
	if now.Sub(s.lastPrune) < pruneEvery {
		return
	}
	s.lastPrune = now
	for h, t := range s.seen {
		if now.Sub(t) > ActiveWindow {
			delete(s.seen, h)
		}
	}
}

// Ingest stores one compressed request for the source id (a token), named name, with at most
// capSeries active series (0 or less: no cap).
func (r *Receiver) Ingest(ctx context.Context, id int64, name string, body []byte, capSeries int) (store.WriteResult, error) {
	now := r.Clock.Now()
	r.mu.Lock()
	r.src(id, name).prune(now)
	r.mu.Unlock()
	admit := func(h uint64) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		s := r.src(id, name)
		if _, ok := s.seen[h]; !ok && capSeries > 0 && len(s.seen) >= capSeries {
			return false
		}
		s.seen[h] = now
		return true
	}
	res, err := r.Writer.IngestRemoteWriteWith(ctx, body, store.WriteOptions{
		Identity: []string{SourceLabel, name}, Admit: admit, MoveAside: MoveAside,
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.src(id, name)
	s.last = now
	s.stored += int64(res.Samples)
	s.capped += int64(res.Capped)
	s.dropped += int64(res.Dropped - res.Capped)
	s.histogram += int64(res.Histograms)
	if res.Samples > 0 {
		slot := now.Unix() / rateBucketS
		b := &s.rate[slot%rateBuckets]
		if b.slot != slot {
			*b = bucket{slot: slot}
		}
		b.n += int64(res.Samples)
	}
	return res, err
}

// Stats returns the counters of every source that has written since start, by name.
func (r *Receiver) Stats() []Stats {
	now := r.Clock.Now()
	slot := now.Unix() / rateBucketS
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Stats, 0, len(r.sources))
	for _, s := range r.sources {
		s.prune(now)
		active := 0
		for _, t := range s.seen {
			if now.Sub(t) <= ActiveWindow {
				active++
			}
		}
		var n int64
		for _, b := range s.rate {
			if b.slot > slot-rateBuckets && b.slot <= slot {
				n += b.n
			}
		}
		out = append(out, Stats{
			Source: s.name, ActiveSeries: active, SamplesPerS: float64(n) / rateWindowS,
			SamplesStored: s.stored, SamplesRefused: s.capped, SamplesDropped: s.dropped,
			HistogramsSkips: s.histogram, LastWriteAt: s.last.UTC(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	return out
}
