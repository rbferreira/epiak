// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ship

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agent/buffer"
	"github.com/rbferreira/epiak/internal/agent/conn"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// server stands in for Epiak: up or down, recording the batches it took.
type server struct {
	mu       sync.Mutex
	up       bool
	got      []string
	gaps     []agentproto.Gap
	gapSends []int // the gaps of each report that carried some
}

func (s *server) Write(_ context.Context, batch []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.up {
		return fmt.Errorf("%w: down", conn.ErrUnavailable)
	}
	s.got = append(s.got, string(batch))
	return nil
}

func (s *server) Results(_ context.Context, r agentproto.Results) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.up {
		return conn.ErrUnavailable
	}
	s.gaps = append(s.gaps, r.Gaps...)
	if len(r.Gaps) > 0 {
		s.gapSends = append(s.gapSends, len(r.Gaps))
	}
	return nil
}

func (s *server) set(up bool) { s.mu.Lock(); s.up = up; s.mu.Unlock() }

func (s *server) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.got...)
}

// clock is the time the buffer sees.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.now = t; c.mu.Unlock() }
func batch(i int) []byte {
	return []byte("batch-" + strconv.Itoa(i) + "-" + string(make([]byte, 1000)))
}
func name(i int) string { return string(batch(i)) }
func record(at time.Time, i int) buffer.Record {
	return buffer.Record{At: at, Samples: 300, Batch: batch(i)}
}

type rig struct {
	dir   string
	srv   *server
	clk   *clock
	buf   *buffer.Buffer
	ship  *Shipper
	start time.Time
}

func newRig(t *testing.T, opts buffer.Options) *rig {
	t.Helper()
	r := &rig{dir: filepath.Join(t.TempDir(), "buffer"), srv: &server{up: true}, clk: &clock{},
		start: time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)}
	r.clk.set(r.start)
	opts.Now = r.clk.Now
	var err error
	if r.buf, err = buffer.Open(r.dir, opts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.buf.Close() })
	r.ship = New(r.buf, r.srv, slog.New(slog.DiscardHandler))
	r.ship.MaxBackoff = 20 * time.Millisecond
	return r
}

// collect sends minutes collections, one a minute, from minute from.
func (r *rig) collect(from, minutes int) {
	for i := from; i < from+minutes; i++ {
		at := r.start.Add(time.Duration(i) * time.Minute)
		r.clk.set(at)
		r.ship.Send(context.Background(), record(at, i))
	}
}

func (r *rig) run(t *testing.T) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.ship.Run(ctx) }()
	return func() { cancel(); <-done }
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSeventyMinutesReplayedOldestFirst: User Story 2. 70 minutes without the server, then every
// collection arrives, in order, followed by live data (SC-003).
func TestSeventyMinutesReplayedOldestFirst(t *testing.T) {
	r := newRig(t, buffer.Options{})
	stop := r.run(t)
	defer stop()
	r.collect(0, 5) // live
	r.srv.set(false)
	r.collect(5, 70)
	if st, n := r.buf.State(); st != agentproto.BufferBuffering || n == 0 {
		t.Errorf("state while down: %s %d", st, n)
	}
	r.srv.set(true)
	r.ship.Kick()
	waitFor(t, "the replay", func() bool { return len(r.srv.received()) == 75 })
	r.collect(75, 1)
	got := r.srv.received()
	if len(got) != 76 {
		t.Fatalf("received %d batches", len(got))
	}
	for i, b := range got {
		if b != name(i) {
			t.Fatalf("batch %d out of order: %.10q", i, b)
		}
	}
	if st, _ := r.buf.State(); st != agentproto.BufferOK {
		t.Errorf("state after the replay: %s", st)
	}
}

// TestAgeBoundDropsOldestWithAGap: past two hours, whole oldest segments go and the loss is
// reported to the server.
func TestAgeBoundDropsOldestWithAGap(t *testing.T) {
	r := newRig(t, buffer.Options{})
	r.srv.set(false)
	r.collect(0, 180) // three hours
	r.srv.set(true)
	stop := r.run(t)
	defer stop()
	r.ship.Kick()
	waitFor(t, "the gap report", func() bool { r.srv.mu.Lock(); defer r.srv.mu.Unlock(); return len(r.srv.gaps) > 0 })
	waitFor(t, "the replay", func() bool { return r.buf.Empty() })
	got := r.srv.received()
	if len(got) < 120 || len(got) > 130 {
		t.Errorf("replayed %d batches, want two hours and at most one more segment", len(got))
	}
	if got[len(got)-1] != name(179) {
		t.Error("the newest data was not kept")
	}
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	var dropped int64
	for _, g := range r.srv.gaps {
		dropped += g.Samples
	}
	if first := r.srv.gaps[0].From; !first.Equal(r.start) {
		t.Errorf("gap starts at %v, want the first collection %v", first, r.start)
	}
	if want := int64(180-len(got)) * 300; dropped != want {
		t.Errorf("gap samples %d, want %d", dropped, want)
	}
}

// TestSizeBoundDropsOldest: past the size bound, the oldest go first.
func TestSizeBoundDropsOldest(t *testing.T) {
	r := newRig(t, buffer.Options{MaxBytes: 30_000})
	r.srv.set(false)
	r.collect(0, 60)
	_, n := r.buf.State()
	if n > 30_000+12_000 {
		t.Errorf("buffer holds %d bytes, bound 30000 plus the segment being written", n)
	}
	r.srv.set(true)
	stop := r.run(t)
	defer stop()
	r.ship.Kick()
	waitFor(t, "the replay", func() bool { return r.buf.Empty() })
	got := r.srv.received()
	if len(got) == 0 || got[len(got)-1] != name(59) || got[0] == name(0) {
		t.Errorf("kept %d batches, from %.10q", len(got), got[0])
	}
}

// TestDiskFullKeepsLiveDataFlowing: a buffer that cannot be written reports unavailable, and live
// data still reaches the server (edge case of the spec).
func TestDiskFullKeepsLiveDataFlowing(t *testing.T) {
	r := newRig(t, buffer.Options{})
	dir := r.dir
	r.srv.set(false)
	r.collect(0, 1) // creates a segment while down
	// The disk is gone: the directory is replaced by a file.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.collect(1, 11) // segment span passed: a new file is needed and cannot be made
	if st, _ := r.buf.State(); st != agentproto.BufferUnavailable {
		t.Errorf("state with no disk: %s", st)
	}
	r.srv.set(true)
	r.collect(12, 2)
	got := r.srv.received()
	if len(got) < 2 || got[len(got)-1] != name(13) {
		t.Errorf("live data did not flow: %d batches", len(got))
	}
}

// TestBufferSurvivesARestart: what was buffered is still there after the agent restarts, and a
// record cut short by a crash is dropped, not misread.
func TestBufferSurvivesARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "buffer")
	b, err := buffer.Open(dir, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 {
		if err := b.Append(record(now.Add(time.Duration(i)*time.Second), i)); err != nil {
			t.Fatal(err)
		}
	}
	rec, _, _ := b.Peek()
	if string(rec.Batch) != name(0) {
		t.Fatal("peek")
	}
	b.Pop()
	_ = b.Close()
	segs, _ := filepath.Glob(filepath.Join(dir, "*.seg"))
	f, _ := os.OpenFile(segs[len(segs)-1], os.O_WRONLY|os.O_APPEND, 0)
	_, _ = f.Write([]byte{0, 0, 1}) // a torn record
	_ = f.Close()
	b, err = buffer.Open(dir, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	var left []string
	for {
		rec, ok, err := b.Peek()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		left = append(left, string(rec.Batch))
		b.Pop()
	}
	if len(left) != 2 || left[0] != name(1) || left[1] != name(2) {
		t.Errorf("after restart: %d records", len(left))
	}
}

// TestBufferAvailableAgainAfterLiveDataFlows: a write that failed once does not keep the buffer
// unavailable for ever when it is empty and the server takes the live data.
func TestBufferAvailableAgainAfterLiveDataFlows(t *testing.T) {
	r := newRig(t, buffer.Options{})
	if err := os.RemoveAll(r.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.srv.set(false)
	r.collect(0, 1)
	if st, _ := r.buf.State(); st != agentproto.BufferUnavailable {
		t.Fatalf("state with no disk: %s", st)
	}
	r.srv.set(true)
	r.collect(1, 1)
	if st, _ := r.buf.State(); st != agentproto.BufferOK {
		t.Errorf("state after live data flowed: %s", st)
	}
}

// A long outage drops hundreds of segments. A server keeps at most 100 gaps of one report and
// answers it as taken, so they go 100 at a time and none is forgotten unsent.
func TestManyGapsAllReachTheServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "buffer")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)
	var gaps []agentproto.Gap
	for i := range 300 {
		from := at.Add(time.Duration(i) * 10 * time.Minute)
		gaps = append(gaps, agentproto.Gap{From: from, To: from.Add(9 * time.Minute), Samples: 3000})
	}
	raw, _ := json.Marshal(gaps)
	if err := os.WriteFile(filepath.Join(dir, "gaps"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	buf, err := buffer.Open(dir, buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := &server{up: true}
	New(buf, srv, slog.New(slog.DiscardHandler)).reportGaps(context.Background())
	if len(srv.gaps) != 300 || !srv.gaps[299].From.Equal(gaps[299].From) {
		t.Errorf("the server got %d gaps, want 300", len(srv.gaps))
	}
	for _, n := range srv.gapSends {
		if n > 100 {
			t.Errorf("one report carried %d gaps, more than the 100 a server keeps", n)
		}
	}
	if left := buf.Gaps(); len(left) != 0 {
		t.Errorf("%d gaps still pending", len(left))
	}
}
