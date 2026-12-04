// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package netconn reads the host's established TCP connections and reports the outbound ones as
// an aggregate by remote address and port (spec 064). It reads /proc/net/tcp and tcp6, which
// needs no privilege, and listens to nothing (ADR-0008).
package netconn

import (
	"bufio"
	"context"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

const (
	stateEstablished = "01"
	stateListen      = "0A"

	// SampleEvery is how often connections are read; ReportEvery how many samples make a window.
	SampleEvery = time.Minute
	reportAfter = 10
	// MaxEntries caps what one report carries.
	MaxEntries = agentproto.MaxConnections
)

// Pair is one remote address and port.
type Pair struct {
	Addr netip.Addr
	Port uint16
}

// Sample reads the outbound connections under proc ("" for /proc): how many are open to each
// pair. A connection is outbound when its local port is not one the host listens on.
func Sample(proc string) map[Pair]int {
	if proc == "" {
		proc = "/proc"
	}
	type conn struct {
		local  uint16
		remote Pair
	}
	listening := map[uint16]bool{}
	var est []conn
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Scan() // header
		for lines := 0; sc.Scan(); {
			// A table past the bound is read to the bound only, as the listeners' is refused: a
			// host with millions of sockets must not cost the agent its memory.
			if lines++; lines > maxTableLines {
				break
			}
			fields := strings.Fields(sc.Text())
			if len(fields) < 4 {
				continue
			}
			local, ok1 := parseAddr(fields[1])
			remote, ok2 := parseAddr(fields[2])
			if !ok1 || !ok2 {
				continue
			}
			switch fields[3] {
			case stateListen:
				listening[local.Port] = true
			case stateEstablished:
				est = append(est, conn{local.Port, remote})
			}
		}
		_ = f.Close()
	}
	out := map[Pair]int{}
	for _, c := range est {
		if listening[c.local] || !routable(c.remote.Addr) {
			continue
		}
		out[c.remote]++
	}
	return out
}

// routable says whether a peer address can be another machine: not loopback, link-local,
// multicast or unspecified.
func routable(a netip.Addr) bool {
	return a.IsValid() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsLinkLocalUnicast() && !a.IsMulticast()
}

// parseAddr reads "0100007F:0016" (IPv4) or the 32-digit IPv6 form of /proc/net/tcp: each 32-bit
// word is in the machine's byte order, little-endian on every platform the agent is built for.
func parseAddr(s string) (Pair, bool) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return Pair{}, false
	}
	p, err := strconv.ParseUint(port, 16, 16)
	if err != nil || (len(host) != 8 && len(host) != 32) {
		return Pair{}, false
	}
	var b [16]byte
	n := len(host) / 2
	for i := 0; i < n; i++ {
		v, err := strconv.ParseUint(host[2*i:2*i+2], 16, 8)
		if err != nil {
			return Pair{}, false
		}
		b[i] = byte(v)
	}
	for w := 0; w < n; w += 4 { // reverse each word
		b[w], b[w+1], b[w+2], b[w+3] = b[w+3], b[w+2], b[w+1], b[w]
	}
	var a netip.Addr
	if n == 4 {
		a = netip.AddrFrom4([4]byte(b[:4]))
	} else {
		a = netip.AddrFrom16(b).Unmap()
	}
	return Pair{a, uint16(p)}, true
}

// Window keeps, per pair, the most connections seen at one sample.
type Window struct {
	max     map[Pair]int
	samples int
}

// Add takes one sample.
func (w *Window) Add(s map[Pair]int) {
	if w.max == nil {
		w.max = map[Pair]int{}
	}
	w.samples++
	for p, n := range s {
		if n > w.max[p] {
			w.max[p] = n
		}
	}
}

// Report is the window as the protocol carries it: biggest first, at most MaxEntries; nil when
// nothing was seen.
func (w *Window) Report() []agentproto.Connection {
	out := make([]agentproto.Connection, 0, len(w.max))
	for p, n := range w.max {
		out = append(out, agentproto.Connection{Remote: p.Addr.String(), Port: int(p.Port), Max: n})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Max != b.Max {
			return a.Max > b.Max
		}
		if a.Remote != b.Remote {
			return a.Remote < b.Remote
		}
		return a.Port < b.Port
	})
	if len(out) > MaxEntries {
		out = out[:MaxEntries]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Reset starts a new window.
func (w *Window) Reset() { *w = Window{} }

// Run samples every `every` (SampleEvery in the agent) and sends a window as soon as there is
// something to report and then every ten samples. A window that could not be sent is kept, and
// sent again at the next sample. It returns when ctx
// ends.
func Run(ctx context.Context, log *slog.Logger, proc string, every time.Duration, send func(context.Context, []agentproto.Connection) error) {
	var w Window
	t := time.NewTicker(every)
	defer t.Stop()
	first := true
	for {
		w.Add(Sample(proc))
		if first || w.samples >= reportAfter {
			rep := w.Report()
			switch {
			case rep == nil:
				w.Reset() // nothing seen: the first window waits for something to report
			case send(ctx, rep) != nil:
				log.Debug("reporting connections failed; kept for the next sample")
				first = true
			default:
				w.Reset()
				first = false
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
