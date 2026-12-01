// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// TestRawBlocksAreReadAsTheHeadsData writes two days as blocks before the store opens, then the
// last hour through the head: every sample reads back in order, the blocks are what the store
// opened, and no series reference leaks out of a block.
func TestRawBlocksAreReadAsTheHeadsData(t *testing.T) {
	dir := t.TempDir()
	day0 := time.Now().UTC().Truncate(24 * time.Hour).Add(-48 * time.Hour)
	l := labels.FromStrings("__name__", "node_load1", "host", "web1")
	cases := []struct {
		name    string
		from    time.Time
		minutes int
	}{
		{"first day", day0, 24 * 60},
		{"second day", day0.Add(24 * time.Hour), 24 * 60},
		{"nothing", day0.Add(48 * time.Hour), 0},
	}
	value := 0.0
	for _, c := range cases {
		b, err := NewRawBlock(dir, quiet(), 24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		a := b.Appender(ctx)
		for i := range c.minutes {
			ref, err := a.Append(0, l, c.from.Add(time.Duration(i)*time.Minute).UnixMilli(), value)
			if err != nil || ref != 0 {
				t.Fatalf("%s: append gave ref %d, %v", c.name, ref, err)
			}
			value++
		}
		if err := a.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := b.Flush(ctx); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	s, err := Open(Config{RawDir: dir, ArchiveDir: dir + "-rollups", Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n := len(s.raw.Blocks()); n != 2 {
		t.Errorf("%d blocks, want one a day", n)
	}
	a := s.Appender(ctx)
	head := day0.Add(48 * time.Hour)
	for i := range 60 {
		if _, err := a.Append(0, l, head.Add(time.Duration(i)*time.Minute).UnixMilli(), value); err != nil {
			t.Fatalf("the head refused a sample after the blocks: %v", err)
		}
		value++
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, s, "node_load1", day0.UnixMilli(), head.Add(time.Hour).UnixMilli())[l.String()]
	if len(got) != 2*24*60+60 {
		t.Fatalf("read %d samples", len(got))
	}
	for i, v := range got {
		if v != float64(i) {
			t.Fatalf("sample %d is %v", i, v)
		}
	}
}
