// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package buffer

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func rec(at time.Time, s string) Record {
	return Record{At: at, Samples: 1, Batch: []byte(s)}
}

// tornFile writes half of what it is given, then fails: a full disk.
type tornFile struct{ f *os.File }

func (t tornFile) Write(p []byte) (int, error) {
	n, _ := t.f.Write(p[:len(p)/2])
	return n, errors.New("no space left on device")
}
func (t tornFile) Close() error { return t.f.Close() }

func drain(t *testing.T, b *Buffer) []string {
	t.Helper()
	var got []string
	for {
		r, ok, err := b.Peek()
		if err != nil {
			t.Fatalf("peek: %v", err)
		}
		if !ok {
			return got
		}
		got = append(got, string(r.Batch))
		b.Pop()
	}
}

// A failed write that left torn bytes must not poison what is appended later.
func TestFailedWriteLeavesNoTornBytes(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := b.Append(rec(now, "one")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(b.segs[0].path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = b.appendTo.Close()
	b.appendTo = tornFile{f}
	if err := b.Append(rec(now.Add(time.Second), "two")); err == nil {
		t.Fatal("the torn write should fail")
	}
	if err := b.Append(rec(now.Add(2*time.Second), "three")); err != nil {
		t.Fatal(err)
	}
	got := drain(t, b)
	if strings.Join(got, ",") != "one,three" {
		t.Errorf("replayed %v, want one and three", got)
	}
}

// The read position names its segment, and is saved before the segment is removed.
func TestReadPositionCarriesTheSegment(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = b.Append(rec(now, "a"))
	_ = b.Append(rec(now.Add(segmentSpan+time.Second), "b")) // a second segment
	if len(b.segs) != 2 {
		t.Fatalf("segments: %d", len(b.segs))
	}
	_, _, _ = b.Peek()
	b.Pop() // "a" sent: its segment goes
	raw, _ := os.ReadFile(filepath.Join(dir, "read"))
	if strings.TrimSpace(string(raw)) != "2 0" {
		t.Errorf("read file %q, want %q", raw, "2 0")
	}
}

// A position saved for a segment that is gone is not applied to the next one, and a bare number
// from an older agent still is.
func TestReadPositionIdentityAndOldFormat(t *testing.T) {
	build := func(read string) *Buffer {
		dir := t.TempDir()
		b, err := Open(dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		_ = b.Append(rec(now, "a"))
		_ = b.Append(rec(now.Add(segmentSpan+time.Second), "b"))
		_ = b.Append(rec(now.Add(segmentSpan+2*time.Second), "c"))
		_ = b.Close()
		_ = os.Remove(b.segs[0].path)
		if err := os.WriteFile(filepath.Join(dir, "read"), []byte(read), 0o600); err != nil {
			t.Fatal(err)
		}
		b, err = Open(dir, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	size := int64(headerSize + 1)
	if got := drain(t, build("1 "+itoa(size))); strings.Join(got, ",") != "b,c" {
		t.Errorf("stale position applied: %v", got)
	}
	if got := drain(t, build(itoa(size))); strings.Join(got, ",") != "c" {
		t.Errorf("old format not applied: %v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Gaps survive a restart and go only when the server took them.
func TestGapsArePersistedUntilReported(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir, Options{MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = b.Append(rec(now, "a"))
	_ = b.Append(rec(now.Add(segmentSpan+time.Second), "b")) // the first segment passes the bound and goes
	g := b.Gaps()
	if len(g) != 1 {
		t.Fatalf("gaps: %v", g)
	}
	_ = b.Close()
	b, err = Open(dir, Options{MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Gaps(); len(got) != 1 || got[0].Samples != 1 {
		t.Fatalf("after a restart: %v", got)
	}
	b.GapsReported(g)
	_ = b.Close()
	b, err = Open(dir, Options{MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Gaps(); len(got) != 0 {
		t.Errorf("a reported gap came back: %v", got)
	}
}

// A segment that cannot be opened for writing (the file system remounted read-only after an I/O
// error) does not stop the agent's start: the buffer opens holding and taking nothing, says it is
// unavailable, and leaves the files as they are.
func TestOpenWithAnUnwritableSegment(t *testing.T) {
	dir := t.TempDir()
	// A directory where a segment should be cannot be opened for writing, by root too.
	if err := os.Mkdir(filepath.Join(dir, "0000000000000001.seg"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir, Options{})
	if b == nil {
		t.Fatalf("no buffer: %v", err)
	}
	if err == nil {
		t.Error("the failure was not said")
	}
	if err := b.Append(rec(time.Now(), "a")); err == nil {
		t.Error("an append was taken")
	}
	b.ClearFailed() // live data went through: the buffer is still unavailable
	if state, _ := b.State(); state != agentproto.BufferUnavailable {
		t.Errorf("state %q, want %q", state, agentproto.BufferUnavailable)
	}
	if !b.Empty() {
		t.Error("the buffer holds something")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("files changed: %v", entries)
	}
}
