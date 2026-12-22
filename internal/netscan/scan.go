// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"context"
	"net/netip"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/rbferreira/epiak/internal/clock"
)

// Found is one device a scan answered from.
type Found struct {
	Address  netip.Addr
	Names    []string
	MAC      string
	Ports    []int // open ports, sorted
	Pingable bool
}

// Scanner probes addresses over a Network at a pace.
type Scanner struct {
	Net   Network
	Clock clock.Clock
}

// Scan probes every address with one echo and one connect for each port, and returns the devices
// that answered, sorted by address. Every probe takes a slot of the pace, so the rate of the whole
// scan is the pace's whatever the number of workers. progress, if given, is called with the number
// of addresses finished. When ctx ends, the devices found so far come back with its error.
func (s *Scanner) Scan(ctx context.Context, addrs []netip.Addr, ports []int, pace Pace, progress func(done int)) ([]Found, error) {
	found, _, err := s.ScanExcluding(ctx, addrs, Exclusions{}, ports, pace, progress)
	return found, err
}

// ScanExcluding is Scan that never sends anything to an excluded address (spec 106): not the echo,
// not a port, not a name lookup. It is the one function that sends probes, so the check is made
// here, before the work starts and again before the first probe of each address (the names are
// asked after it); skipped is how many
// addresses were left out. progress counts the addresses that are probed.
func (s *Scanner) ScanExcluding(ctx context.Context, addrs []netip.Addr, skip Exclusions, ports []int, pace Pace, progress func(done int)) (found []Found, skipped int, err error) {
	addrs, skipped = skip.Filter(addrs)
	pc := newPacer(s.Clock, pace.Rate)
	// Enough workers to keep the pace when most connections wait out their timeout.
	workers := pace.Rate*int(pace.Wait.Seconds()) + 8
	workers = min(workers, max(len(addrs), 1))
	jobs := make(chan netip.Addr)
	var (
		mu   sync.Mutex
		done atomic.Int64
		wg   sync.WaitGroup
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				if f, ok := s.probe(ctx, pc, ip, ports, pace, skip); ok {
					mu.Lock()
					found = append(found, f)
					mu.Unlock()
				}
				n := int(done.Add(1))
				if progress != nil {
					progress(n)
				}
			}
		}()
	}
feed:
	for _, ip := range addrs {
		select {
		case jobs <- ip:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return found[i].Address.Less(found[j].Address) })
	return found, skipped, ctx.Err()
}

// probe asks one address: the echo, then each port. An address is a device when it answered the
// echo, accepted a connection or refused one. A device is then asked for its names. The list of
// excluded addresses is asked again right before every step that sends or asks anything, after the
// wait for the pace: an entry added while the scan runs holds for what it has not yet reached.
func (s *Scanner) probe(ctx context.Context, pc *pacer, ip netip.Addr, ports []int, pace Pace, skip Exclusions) (Found, bool) {
	f := Found{Address: ip, Ports: []int{}}
	// turn waits for the pace and says whether the step may go: false when the scan ended or the
	// address is excluded by now.
	turn := func() bool { return pc.wait(ctx) == nil && !skip.Contains(ip) }
	if skip.Contains(ip) { // the list was filtered already; this is the check nothing goes around
		return f, false
	}
	alive := false
	if !turn() {
		return f, false
	}
	if s.Net.Ping(ctx, ip, pace.Wait) {
		f.Pingable, alive = true, true
	}
	for _, port := range ports {
		if !turn() {
			return f, false
		}
		switch s.Net.Connect(ctx, ip, port, pace.Wait) {
		case Open:
			f.Ports = append(f.Ports, port)
			alive = true
		case Refused:
			alive = true
		}
	}
	if !alive || skip.Contains(ip) {
		return f, false
	}
	// The reverse lookup asks the resolver, not the device: it takes no slot of the pace.
	f.Names = mergeNames(nil, s.Net.Names(ctx, ip)...)
	// More names, from the device itself (spec 066). Each lookup takes a slot of the pace, like a
	// probe, so it counts against the rate.
	if id, ok := s.Net.(Identifier); ok {
		if turn() {
			f.Names = mergeNames(f.Names, id.MDNS(ctx, ip, pace.Wait)...)
		}
		if turn() {
			f.Names = mergeNames(f.Names, id.NetBIOS(ctx, ip, pace.Wait)...)
		}
	}
	if skip.Contains(ip) {
		return f, false
	}
	f.MAC = s.Net.MAC(ip)
	return f, true
}
