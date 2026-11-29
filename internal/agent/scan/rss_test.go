// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package scan

import (
	"bufio"
	"context"
	"net/netip"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/netscan"
)

// filtered is a network where every probe waits out its timeout, as a firewall that drops does: the
// worst case for memory, since every worker of the scan is parked at once.
type filtered struct{}

func (filtered) Ping(ctx context.Context, _ netip.Addr, wait time.Duration) bool {
	select {
	case <-time.After(wait):
	case <-ctx.Done():
	}
	return false
}

func (f filtered) Connect(ctx context.Context, ip netip.Addr, _ int, wait time.Duration) netscan.Reply {
	f.Ping(ctx, ip, wait)
	return netscan.NoReply
}
func (filtered) Names(context.Context, netip.Addr) []string { return nil }
func (filtered) MAC(netip.Addr) string                      { return "" }

// rssKB reads VmRSS (and the peak, VmHWM) of this process, in kB.
func rssKB(t *testing.T) (now, peak int64) {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		t.Skip("no /proc:", err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseInt(strings.Fields(v + " 0")[0], 10, 64)
		switch k {
		case "VmRSS":
			now = n
		case "VmHWM":
			peak = n
		}
	}
	return now, peak
}

// TestMeasureRSSOfAScan measures the memory of a /24 scan at the Normal pace, the short list, against
// a network that answers nothing in time (spec 070, ADR-0013's budget for the agent: 25 MB). It runs
// in real time, about two minutes, so it only runs when asked: EPIAK_MEASURE_SCAN=1.
func TestMeasureRSSOfAScan(t *testing.T) {
	if os.Getenv("EPIAK_MEASURE_SCAN") == "" {
		t.Skip("set EPIAK_MEASURE_SCAN=1 to measure (takes about two minutes)")
	}
	runtime.GC()
	debug.FreeOSMemory() // a baseline of what the process holds, not of garbage it has not returned
	base, _ := rssKB(t)
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	liveBase := ms.HeapAlloc + ms.StackInuse
	var livePeak uint64
	out := &sink{}
	r := newRunner(clock.Real(), filtered{}, out)
	j := job("192.0.2.0/24", netscan.Normal.Rate)
	j.Ports = []int{21, 22, 23, 25, 53, 80, 139, 443, 445, 554, 631, 1883, 3306, 3389, 5432, 5900, 6443, 8006, 8080, 8123, 8443, 9090, 9100, 9182, 9443} // the short list
	done := make(chan struct{})
	var mu sync.Mutex
	var peak int64
	go func() {
		defer close(done)
		r.Run(context.Background(), j)
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-tick.C:
			now, _ := rssKB(t)
			runtime.ReadMemStats(&ms)
			mu.Lock()
			peak = max(peak, now)
			livePeak = max(livePeak, ms.HeapAlloc+ms.StackInuse)
			mu.Unlock()
		}
	}
	_, hwm := rssKB(t)
	if out.last().State != agentproto.ScanDone {
		t.Fatalf("report %+v", out.last())
	}
	t.Logf("RSS before the scan %d kB, highest sampled during it %d kB, process peak %d kB: the scan adds %d kB of RSS; its live heap and stacks peak at %d kB over the %d kB before", base, peak, hwm, peak-base, (livePeak-liveBase)/1024, liveBase/1024)
}
