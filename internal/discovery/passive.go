// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"errors"
	"net/netip"
	"time"
)

// Passive discovery (spec 066, issue #128): while the setting is on, the kernel's neighbor
// notifications are listened to. A neighbor inside a registered range is probed alone and enters the
// Found list; one outside every range is ignored.

const (
	// passiveCooldown keeps one neighbor from being probed again for a while: the kernel announces
	// the same neighbor every time its state changes.
	passiveCooldown = 10 * time.Minute
	// maxPassiveQueue bounds the neighbors waiting for their probe.
	maxPassiveQueue = 256
	// ipv6Refresh is how often IPv6 notifications may re-read the neighbor table.
	ipv6Refresh = time.Minute
	// watchRetry is the pause before a listener that failed is started again.
	watchRetry = 5 * time.Minute
)

type passiveProbe struct {
	ip      netip.Addr
	mac     string
	rangeID int64
}

// Sync brings what the settings ask for into being: the vendor registry (downloaded, loaded or
// unloaded) and the neighbor listener (started or stopped). The loop calls it when a switch changes
// and every half minute.
func (m *Manager) Sync(ctx context.Context) {
	m.mu.Lock()
	m.init()
	m.mu.Unlock()
	if m.OUI != nil && m.ouiRefreshes.CompareAndSwap(false, true) {
		go func() {
			defer m.ouiRefreshes.Store(false)
			m.OUI.Refresh(ctx)
		}()
	}
	m.syncWatcher(ctx)
}

func (m *Manager) syncWatcher(ctx context.Context) {
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		m.Log.Warn("discovery: settings", "error", err)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case set.PassiveEnabled && m.stopWatch == nil && !m.watchFailed && !m.Clock.Now().Before(m.watchRetryAt) && ctx.Err() == nil:
		watch := m.Watch
		if watch == nil {
			watch = WatchNeighbors
		}
		wctx, cancel := context.WithCancel(ctx)
		m.stopWatch = cancel
		go func() {
			err := watch(wctx, func(nb Neighbor) { m.HandleNeighbor(wctx, nb) })
			m.mu.Lock()
			defer m.mu.Unlock()
			if err != nil && wctx.Err() == nil {
				if errors.Is(err, ErrPassiveUnsupported) {
					m.watchFailed = true // it cannot run here: not tried again until the switch is turned off and on
				} else {
					m.watchRetryAt = m.Clock.Now().Add(watchRetry)
				}
				m.stopWatch = nil
				m.Log.Warn("discovery: passive discovery stopped", "error", err)
			}
		}()
	case !set.PassiveEnabled:
		m.watchFailed = false
		if m.stopWatch != nil {
			m.stopWatch()
			m.stopWatch = nil
		}
	}
}

func (m *Manager) stopWatching() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopWatch != nil {
		m.stopWatch()
		m.stopWatch = nil
	}
}

// inRange is whether ip is an address a scan of the prefix would probe.
func inRange(p netip.Prefix, ip netip.Addr) bool {
	if !p.Contains(ip) {
		return false
	}
	if p.Bits() < 31 && (ip == p.Masked().Addr() || ip == lastAddr(p)) {
		return false
	}
	return true
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// HandleNeighbor is what one neighbor notification does. It is true when the neighbor was queued
// for a probe. An IPv6 neighbor is attached to the device with the same MAC, if there is one. An
// IPv4 neighbor in no registered range, or already probed lately, is ignored.
func (m *Manager) HandleNeighbor(ctx context.Context, nb Neighbor) bool {
	now := m.Clock.Now()
	if nb.IP.Is4() { // before any query: the kernel announces a neighbor at every change of its state
		m.mu.Lock()
		last, ok := m.lastPassive[nb.IP]
		m.mu.Unlock()
		if ok && now.Sub(last) < passiveCooldown {
			return false
		}
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil || !set.PassiveEnabled {
		return false
	}
	if nb.IP.Is6() {
		m.refreshIPv6(ctx)
		return false
	}
	if !nb.IP.Is4() {
		return false
	}
	ranges, err := m.Store.ListRanges(ctx)
	if err != nil {
		return false
	}
	var owner int64
	for _, r := range ranges {
		if p, err := ParseCIDR(r.CIDR); err == nil && r.ScanFrom != ScanFromAgent && inRange(p, nb.IP) { // an agent's range is its own
			owner = r.ID
			break
		}
	}
	if owner == 0 {
		return false // outside every registered range: not ours to look at
	}
	skip, err := m.Store.Exclusions(ctx)
	if err != nil || skip.Contains(nb.IP) {
		return false // never probed, never recorded (spec 106)
	}
	// Every address a scan touches makes the kernel announce a neighbor: one a probe saw lately
	// needs no probe of its own.
	if m.Store.SeenSince(ctx, nb.IP, now.Add(-passiveCooldown)) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	if last, ok := m.lastPassive[nb.IP]; ok && now.Sub(last) < passiveCooldown {
		return false
	}
	if len(m.passive) >= maxPassiveQueue {
		return false
	}
	for _, q := range m.passive {
		if q.ip == nb.IP {
			return false
		}
	}
	for ip, at := range m.lastPassive { // what the cooldown is over with is forgotten
		if now.Sub(at) >= passiveCooldown {
			delete(m.lastPassive, ip)
		}
	}
	m.lastPassive[nb.IP] = now
	m.passive = append(m.passive, passiveProbe{ip: nb.IP, mac: nb.MAC, rangeID: owner})
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return true
}

// refreshIPv6 attaches the whole IPv6 neighbor table to the devices, at most once per
// ipv6Refresh: a single notification carries one address of a device that may have several, and
// IPv6 neighbors change state often.
func (m *Manager) refreshIPv6(ctx context.Context) {
	id, ok := m.Scanner.Net.(Identifier)
	if !ok {
		return
	}
	now := m.Clock.Now()
	m.mu.Lock()
	if !m.lastIPv6.IsZero() && now.Sub(m.lastIPv6) < ipv6Refresh {
		m.mu.Unlock()
		return
	}
	m.lastIPv6 = now
	m.mu.Unlock()
	if err := m.Store.AttachIPv6(ctx, id.IPv6Neighbors()); err != nil {
		m.Log.Warn("discovery: passive ipv6", "error", err)
	}
}

// RunPassive probes the first queued neighbor, alone and at the pace of the settings, and stores
// what answered. A neighbor that answers no probe is still a device: the kernel resolved its MAC.
// It is false when the queue is empty. The loop runs it between scans, never beside one.
func (m *Manager) RunPassive(ctx context.Context) bool {
	m.mu.Lock()
	m.init()
	if len(m.passive) == 0 {
		m.mu.Unlock()
		return false
	}
	q := m.passive[0]
	m.passive = m.passive[1:]
	m.mu.Unlock()

	set, err := m.Store.GetSettings(ctx)
	if err != nil || !set.PassiveEnabled {
		return true
	}
	pace, _ := PaceByName(set.Pace)
	ports := PortList(set.PortList, set.ExtraPorts)
	skip, err := m.Store.Exclusions(ctx)
	if err != nil || skip.Contains(q.ip) { // added to the list while it waited
		return true
	}
	found, _, _ := m.Scanner.ScanExcluding(ctx, []netip.Addr{q.ip}, skip, ports, pace, nil)
	f := Found{Address: q.ip, Ports: []int{}}
	if len(found) > 0 {
		f = found[0]
	}
	if f.MAC == "" {
		f.MAC = q.mac
	}
	wctx := context.WithoutCancel(ctx)
	if created, err := m.Store.Upsert(wctx, q.rangeID, []Found{f}); err != nil {
		m.Log.Warn("discovery: passive store", "error", err)
	} else {
		m.Log.Info("discovery: neighbor probed", "address", q.ip.String(), "new", created)
	}
	m.afterProbes(wctx)
	return true
}

// afterProbes does what follows scanning: IPv6 neighbors are attached to their devices, and the
// rules run over what is listed.
func (m *Manager) afterProbes(ctx context.Context) {
	if id, ok := m.Scanner.Net.(Identifier); ok {
		if err := m.Store.AttachIPv6(ctx, id.IPv6Neighbors()); err != nil {
			m.Log.Warn("discovery: ipv6 neighbors", "error", err)
		}
	}
	m.applyRules(ctx)
}

// applyRules makes the hosts the rules ask for, audits them and tells the monitoring.
func (m *Manager) applyRules(ctx context.Context) {
	if m.Inventory == nil {
		return
	}
	applied, err := m.Store.ApplyRules(ctx, m.Inventory, m.PackageOK)
	if err != nil {
		m.Log.Warn("discovery: rules", "error", err)
	}
	if len(applied) == 0 {
		return
	}
	var hosts, packaged []string
	for _, a := range applied {
		hosts = append(hosts, a.Host)
		if a.Package != "" {
			packaged = append(packaged, a.Host)
		}
		m.Log.Info("discovery: a rule made a host", "rule", a.Rule, "host", a.Host, "address", a.Address)
		if m.Audit != nil {
			m.Audit(ctx, "host.create", "host:"+a.Host, map[string]any{"from": "discovery rule", "rule": a.Rule})
			m.Audit(ctx, "discovery.rule_apply", "discovery_rule:"+a.Rule, map[string]any{"host": a.Host, "address": a.Address, "package": a.Package})
		}
	}
	if m.HostsMade != nil {
		m.HostsMade(ctx, hosts, packaged)
	}
}
