// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang/snappy"
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/prompb"
	"github.com/prometheus/prometheus/storage"
)

// ErrMalformed means a remote-write body could not be decoded.
var ErrMalformed = errors.New("store: malformed remote-write request")

// MaxFuture is how far ahead of the server's clock a sample may be (spec 003, research R16): a
// host whose clock runs ahead would otherwise store data at a wrong time.
const MaxFuture = 10 * time.Minute

// MaxDecodedWrite caps the size a remote-write body may declare once decompressed: the decoder
// allocates that size up front, so an untrusted header must not be able to ask for gigabytes.
const MaxDecodedWrite = 64 << 20

// WriteResult says what became of a remote-write request.
type WriteResult struct {
	Series  int  // series kept
	Samples int  // samples stored
	Dropped int  // samples refused: past the series limit, too old for the storage, too new
	TooNew  int  // of Dropped, more than MaxFuture ahead
	Limited bool // some series were over the limit
	Capped  int  // of Dropped, samples of series refused by the limit
	// Histograms counts native-histogram samples ignored: only float samples are stored.
	Histograms int
}

// WriteOptions says how a remote-write request is admitted and labelled.
type WriteOptions struct {
	// Identity is pairs of label names and values that replace whatever the sender put there.
	Identity []string
	// Admit is asked once per request for each distinct series, by label hash, and says whether it
	// may be stored; nil admits everything.
	Admit func(hash uint64) bool
	// MoveAside are label names the sender may have set that must not be read as Epiak's own: each
	// is kept as "exported_<name>" instead.
	MoveAside []string
}

// IngestRemoteWrite stores a snappy-compressed Prometheus remote-write 1.0 request (spec 003,
// research R9). identity is pairs of label names and values (job, instance, host) that replace
// whatever the sender put in those labels, so an agent cannot write another host's series. At
// most limit series of the request are kept (0: no limit).
func (s *Store) IngestRemoteWrite(ctx context.Context, compressed []byte, limit int, identity ...string) (WriteResult, error) {
	opts := WriteOptions{Identity: identity}
	if limit > 0 {
		admitted := 0
		opts.Admit = func(uint64) bool {
			if admitted >= limit {
				return false
			}
			admitted++
			return true
		}
	}
	return s.IngestRemoteWriteWith(ctx, compressed, opts)
}

// IngestRemoteWriteWith is IngestRemoteWrite with the admission of series and the labels given by
// opts (spec 058: a Prometheus that is not an Epiak agent).
func (s *Store) IngestRemoteWriteWith(ctx context.Context, compressed []byte, opts WriteOptions) (WriteResult, error) {
	identity := opts.Identity
	var res WriteResult
	// The snappy header declares the decoded size and the decoder allocates it up front: check it
	// before decoding, or a few bytes can ask for 4 GiB.
	if n, err := snappy.DecodedLen(compressed); err != nil || n > MaxDecodedWrite {
		return res, fmt.Errorf("%w: declared size over the limit or unreadable", ErrMalformed)
	}
	raw, err := snappy.Decode(nil, compressed)
	if err != nil {
		return res, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	var req prompb.WriteRequest
	if err := req.Unmarshal(raw); err != nil {
		return res, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	newest := s.clock.Now().Add(MaxFuture).UnixMilli()
	app := s.raw.Appender(ctx)
	var b labels.Builder
	// Series counted against the limit, by label hash: building each series' string was a quarter
	// of the ingestion's CPU. A hash collision can only let one series more through the limit.
	seen := map[uint64]bool{}
	for _, ts := range req.Timeseries {
		b.Reset(labels.EmptyLabels())
		for _, l := range ts.Labels {
			b.Set(l.Name, l.Value)
		}
		for _, name := range opts.MoveAside {
			if v := b.Get(name); v != "" {
				b.Set("exported_"+name, v)
				b.Del(name)
			}
		}
		for i := 0; i+1 < len(identity); i += 2 {
			b.Set(identity[i], identity[i+1])
		}
		lset := b.Labels()
		if lset.Get(model.MetricNameLabel) == "" || !lset.IsValid(model.UTF8Validation) {
			_ = app.Rollback()
			return WriteResult{}, fmt.Errorf("%w: a series without a valid name or labels", ErrMalformed)
		}
		key := lset.Hash()
		if !seen[key] {
			if opts.Admit != nil && !opts.Admit(key) {
				res.Limited = true
				res.Dropped += len(ts.Samples)
				res.Capped += len(ts.Samples)
				continue
			}
			seen[key] = true
		}
		res.Histograms += len(ts.Histograms)
		var ref storage.SeriesRef
		for _, smp := range ts.Samples {
			if smp.Timestamp > newest {
				res.Dropped++
				res.TooNew++
				continue
			}
			r, err := app.Append(ref, lset, smp.Timestamp, smp.Value)
			switch {
			case err == nil:
				ref = r
				res.Samples++
			case errors.Is(err, storage.ErrDuplicateSampleForTimestamp), isTooOld(err):
				// The same batch sent twice with the same values is accepted silently by the
				// storage; another value at a stored time, or a time it no longer accepts, is not.
				res.Dropped++
			default:
				_ = app.Rollback()
				return WriteResult{}, fmt.Errorf("store: remote write: %w", err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		return WriteResult{}, fmt.Errorf("store: remote write: %w", err)
	}
	res.Series = len(seen)
	return res, nil
}

// isTooOld reports a sample the storage refuses for its time: before the head, or outside the
// out-of-order window.
func isTooOld(err error) bool {
	return errors.Is(err, storage.ErrOutOfBounds) || errors.Is(err, storage.ErrOutOfOrderSample) ||
		errors.Is(err, storage.ErrTooOldSample)
}
