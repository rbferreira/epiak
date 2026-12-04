// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netconn

import (
	"context"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

// 192.0.2.10 is 0A0002C0 in /proc's byte order; 198.51.100.5 is 056433C6; 203.0.113.7 is 077100CB.
const tcp = header +
	"   0: 0A0002C0:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1\n" + // listens on 22
	"   1: 0A0002C0:C350 056433C6:1538 01 00000000:00000000 00:00000000 00000000     0        0 2 1\n" + // out: 198.51.100.5:5432
	"   2: 0A0002C0:C351 056433C6:1538 01 00000000:00000000 00:00000000 00000000     0        0 3 1\n" + // out: same pair
	"   3: 0A0002C0:0016 077100CB:D000 01 00000000:00000000 00:00000000 00000000     0        0 4 1\n" + // in: ssh from 203.0.113.7
	"   4: 0100007F:C352 0100007F:1F90 01 00000000:00000000 00:00000000 00000000     0        0 5 1\n" + // loopback
	"   5: 0A0002C0:C353 056433C6:1538 06 00000000:00000000 00:00000000 00000000     0        0 6 1\n" // TIME_WAIT

// ::ffff:198.51.100.5 as 4 little-endian words, and 2001:db8::1.
const tcp6 = header +
	"   0: 0000000000000000FFFF00000A0002C0:C400 0000000000000000FFFF0000056433C6:0050 01 00000000:00000000 00:00000000 00000000     0        0 7 1\n" +
	"   1: 000000000000000000000000_bad:0000 x 01\n" +
	"   2: B80D0120000000000000000001000000:C401 B80D0120000000000000000002000000:01BB 01 00000000:00000000 00:00000000 00000000     0        0 8 1\n"

func procWith(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"tcp": tcp, "tcp6": tcp6} {
		if err := os.WriteFile(filepath.Join(dir, "net", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSampleKeepsOutboundOnly(t *testing.T) {
	got := Sample(procWith(t))
	db := Pair{netip.MustParseAddr("198.51.100.5"), 5432}
	web := Pair{netip.MustParseAddr("198.51.100.5"), 80}
	v6 := Pair{netip.MustParseAddr("2001:db8::2"), 443}
	want := map[Pair]int{db: 2, web: 1, v6: 1}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for p, n := range want {
		if got[p] != n {
			t.Errorf("%v: got %d, want %d (all: %v)", p, got[p], n, got)
		}
	}
}

func TestSampleWithoutProc(t *testing.T) {
	if got := Sample(t.TempDir()); len(got) != 0 {
		t.Errorf("no /proc/net: %v", got)
	}
}

func TestWindowKeepsMaxAndCaps(t *testing.T) {
	var w Window
	a, b := Pair{netip.MustParseAddr("192.0.2.1"), 1}, Pair{netip.MustParseAddr("192.0.2.2"), 2}
	w.Add(map[Pair]int{a: 3, b: 1})
	w.Add(map[Pair]int{a: 1, b: 5})
	rep := w.Report()
	if len(rep) != 2 || rep[0].Remote != "192.0.2.2" || rep[0].Max != 5 || rep[1].Max != 3 {
		t.Fatalf("report: %+v", rep)
	}
	w.Reset()
	if w.Report() != nil {
		t.Error("an empty window reports nothing")
	}
	for i := 0; i < MaxEntries+50; i++ {
		w.Add(map[Pair]int{{netip.AddrFrom4([4]byte{10, 0, byte(i / 256), byte(i)}), 80}: 1})
	}
	if n := len(w.Report()); n != MaxEntries {
		t.Errorf("cap: %d", n)
	}
}

func TestRunSendsFirstWindowAndKeepsAfterFailure(t *testing.T) {
	proc := procWith(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := make(chan []agentproto.Connection, 4)
	n := 0
	go Run(ctx, slog.New(slog.DiscardHandler), proc, time.Millisecond, func(_ context.Context, c []agentproto.Connection) error {
		n++
		calls <- c
		if n == 1 {
			return context.DeadlineExceeded // the first send fails
		}
		return nil
	})
	first := <-calls
	second := <-calls
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("first %v second %v", first, second)
	}
}

// A table longer than the bound is read to the bound, not whole.
func TestSampleReadsALongTableToTheBound(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	line := "   1: 0A0002C0:C350 056433C6:1538 01 00000000:00000000 00:00000000 00000000     0        0 2 1\n"
	body := header + strings.Repeat(line, maxTableLines+500)
	if err := os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Sample(dir)
	total := 0
	for _, n := range got {
		total += n
	}
	if total != maxTableLines {
		t.Errorf("counted %d connections, want %d", total, maxTableLines)
	}
}
