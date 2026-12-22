// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package portwatch

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/store"
)

// Series the rules read (linux package, spec 087 part 2). Each is written, with value 1, for as
// long as its condition holds, and once with value 0 when it stops, so the incident closes by
// itself as "recovered" and not as "no data".
const (
	MetricPortExposed     = "epiak_port_exposed"     // {host, proto, port}: a new port reachable from the server
	MetricFirewallReduced = "epiak_firewall_reduced" // {host, reason}
	MetricFirewallChanged = "epiak_firewall_changed" // {host}: changed, not weakened
)

// The reachability policy (spec 087, FR-021). The server connects only to the address of a host
// Epiak already monitors and only to a TCP port that host's agent says it listens on: one connect,
// two seconds at most, at most four at a time, and for a given port
//   - once when it is new,
//   - again when the host's firewall changed (a rule may have opened or closed it),
//   - and once a day.
//
// An accepted port is never tried, not even when the firewall changes. Loopback, UDP and ephemeral
// listeners are never tried, nor one bound to a specific address other than the host's: the
// connect could not speak for it. A listener missing from the host's last report is not tried.
// The setting ports_probe turns all of it off.
const (
	probeTimeout   = 2 * time.Second
	probeParallel  = 4
	probeBatch     = 64 // connects in one pass
	probePerHost   = 8  // and for one host
	probeEvery     = 24 * time.Hour
	probeRetry     = 3 * time.Minute // a connect that failed is tried once more after this, before it says "no"
	watchInterval  = time.Minute
	probeWatchTick = 15 * time.Second
)

// Appender is where the series are written: *store.Store.
type Appender interface {
	Appender(ctx context.Context) store.Appender
}

// Watcher writes the rules' series every minute and connects to the ports that need it.
type Watcher struct {
	Store *Store
	Sink  Appender
	Clock clock.Clock
	Log   *slog.Logger
	// Enabled says whether the server may connect (the setting ports_probe); nil: yes.
	Enabled func(context.Context) bool
	// Dial runs one connect; nil uses the probe package's TCP check.
	Dial func(ctx context.Context, address string, port int) bool
	// HostDown says whether the host itself is failing now (its own check); nil: no. While it is, a
	// failed connect says nothing about the port.
	HostDown func(host string) bool

	wake chan struct{}
	mu   sync.Mutex
	prev map[string][]string // series written with 1 last time: key to its label pairs
}

// Wake asks for a pass now; it never blocks. Give it to Store.Wake.
func (w *Watcher) Wake() {
	if w.wake == nil {
		return
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// NewWatcher returns a Watcher and connects the store's Wake to it.
func NewWatcher(s *Store, sink Appender, clk clock.Clock, log *slog.Logger, enabled func(context.Context) bool) *Watcher {
	w := &Watcher{Store: s, Sink: sink, Clock: clk, Log: log, Enabled: enabled, wake: make(chan struct{}, 1), prev: map[string][]string{}}
	s.Wake = w.Wake
	return w
}

// Run does a pass every few seconds for connects that are due and, every minute or when woken,
// writes the series.
func (w *Watcher) Run(ctx context.Context) {
	t := w.Clock.NewTicker(probeWatchTick)
	defer t.Stop()
	last := time.Time{}
	woke := true
	for {
		w.probeDue(ctx)
		if now := w.Clock.Now(); woke || now.Sub(last) >= watchInterval {
			last = now
			if err := w.Sync(ctx); err != nil && ctx.Err() == nil {
				w.Log.Warn("writing the port and firewall series failed", "err", err)
			}
		}
		woke = false
		select {
		case <-ctx.Done():
			return
		case <-t.C():
		case <-w.wake:
			woke = true
		}
	}
}

// Sync writes the series of this minute. A condition that held at the last pass and does not now
// gets a 0, once.
func (w *Watcher) Sync(ctx context.Context) error {
	if err := w.Store.ExpireGone(ctx); err != nil {
		return err
	}
	now := w.Clock.Now()
	cur := map[string][]string{}
	add := func(name string, pairs ...string) {
		all := append([]string{"__name__", name}, pairs...)
		cur[fmt.Sprint(all)] = all
	}
	rows, err := w.Store.DB.Read().QueryContext(ctx, `SELECT h.name, l.proto, l.port FROM host_listeners l JOIN hosts h ON h.id = l.host_id
		LEFT JOIN host_accepted_ports a ON a.host_id = l.host_id AND a.proto = l.proto AND a.port = l.port
		WHERE l.reachable = 'yes' AND l.proto = 'tcp' AND l.baseline = 0 AND l.ephemeral = 0 AND l.scope != 'loopback'
		AND a.host_id IS NULL AND l.first_seen > ? AND (l.gone_at IS NULL OR l.gone_at > ?) AND h.disabled = 0
		GROUP BY h.name, l.proto, l.port`, db.FormatTime(now.Add(-NewFor)), db.FormatTime(now.Add(-GoneQuiet)))
	if err != nil {
		return err
	}
	for rows.Next() {
		var host, proto string
		var port int
		if err := rows.Scan(&host, &proto, &port); err != nil {
			_ = rows.Close()
			return err
		}
		add(MetricPortExposed, "host", host, "proto", proto, "port", fmt.Sprint(port))
	}
	if err := rows.Close(); err != nil {
		return err
	}
	fw, err := w.Store.DB.Read().QueryContext(ctx, `SELECT h.name FROM host_firewall f JOIN hosts h ON h.id = f.host_id WHERE h.disabled = 0`)
	if err != nil {
		return err
	}
	var hosts []string
	for fw.Next() {
		var h string
		if err := fw.Scan(&h); err != nil {
			_ = fw.Close()
			return err
		}
		hosts = append(hosts, h)
	}
	if err := fw.Close(); err != nil {
		return err
	}
	for _, h := range hosts {
		v, err := w.Store.Firewall(ctx, h)
		if err != nil {
			return err
		}
		if v == nil {
			continue
		}
		for _, reason := range v.Reduced {
			add(MetricFirewallReduced, "host", h, "reason", reason)
		}
		if v.PlainChangedAt != nil && now.Sub(*v.PlainChangedAt) < ChangedFor {
			add(MetricFirewallChanged, "host", h)
		}
	}
	app := w.Sink.Appender(ctx)
	ts := now.UnixMilli()
	keys := make([]string, 0, len(cur))
	for k := range cur {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := app.Append(0, store.Labels(cur[k]...), ts, 1); err != nil {
			_ = app.Rollback()
			return err
		}
	}
	w.mu.Lock()
	for k, pairs := range w.prev {
		if _, still := cur[k]; !still {
			if _, err := app.Append(0, store.Labels(pairs...), ts, 0); err != nil {
				w.mu.Unlock()
				_ = app.Rollback()
				return err
			}
		}
	}
	w.prev = cur
	w.mu.Unlock()
	return app.Commit()
}

// due is a port to try: a host's address and a port.
type due struct {
	host, address string
	port          int
}

// probeDue connects to the ports whose turn it is, then records what it saw. A connect that fails
// is not an answer yet: the port waits probeRetry (recheck = 2) and is tried once more, and while
// the host itself is failing it keeps its old verdict and waits again. A pass takes at most
// probePerHost ports of one host before the probeBatch limit, so one host whose ports keep changing
// cannot hold the others back; ports never tried come first, then the ones tried longest ago.
func (w *Watcher) probeDue(ctx context.Context) {
	if w.Enabled != nil && !w.Enabled(ctx) {
		return
	}
	now := w.Clock.Now()
	rows, err := w.Store.DB.Read().QueryContext(ctx, `WITH c AS (
		SELECT h.id AS hid, h.name AS name, h.address AS address, l.port AS port,
			MAX(l.reachable = 'untested') AS never, MIN(COALESCE(l.reachable_at, '')) AS stalest
		FROM host_listeners l JOIN hosts h ON h.id = l.host_id
		LEFT JOIN host_accepted_ports a ON a.host_id = l.host_id AND a.proto = l.proto AND a.port = l.port
		WHERE l.proto = 'tcp' AND l.scope != 'loopback' AND l.ephemeral = 0 AND l.reachable != 'unknown' AND l.gone_at IS NULL
		AND h.disabled = 0 AND h.address != '' AND a.host_id IS NULL
		AND (l.recheck = 1 OR (l.recheck = 2 AND l.reachable_at < ?) OR (l.recheck != 2 AND (l.reachable = 'untested' OR l.reachable_at < ?)))
		GROUP BY h.id, l.port),
	r AS (SELECT name, address, port, never, stalest, ROW_NUMBER() OVER (PARTITION BY hid ORDER BY never DESC, stalest, port) AS n FROM c)
	SELECT name, address, port FROM r WHERE n <= ? ORDER BY never DESC, n, stalest, name, port LIMIT ?`,
		db.FormatTime(now.Add(-probeRetry)), db.FormatTime(now.Add(-probeEvery)), probePerHost, probeBatch)
	if err != nil {
		w.Log.Warn("looking for ports to check failed", "err", err)
		return
	}
	var todo []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.host, &d.address, &d.port); err != nil {
			_ = rows.Close()
			return
		}
		todo = append(todo, d)
	}
	if rows.Close() != nil || len(todo) == 0 {
		return
	}
	type result struct {
		d  due
		up bool
	}
	out := make([]result, len(todo))
	sem := make(chan struct{}, probeParallel)
	var wg sync.WaitGroup
	for i, d := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			c, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			out[i] = result{d, w.dial(c, d.address, d.port)}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	seenAt := db.FormatTime(w.Clock.Now())
	err = w.Store.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range out {
			reach := No
			if r.up {
				reach = Yes
			}
			// The answer is that of the address connected to: it is written to the listeners it
			// speaks for (a wildcard bind, or that address), and only those.
			rows, err := tx.QueryContext(ctx, `SELECT l.id, l.scope, l.addr, l.recheck FROM host_listeners l JOIN hosts h ON h.id = l.host_id
				WHERE h.name = ? AND h.address = ? AND l.proto = 'tcp' AND l.port = ? AND l.reachable != 'unknown'`, r.d.host, r.d.address, r.d.port)
			if err != nil {
				return err
			}
			var ids, others []int64
			retried := map[int64]bool{} // the listeners whose first connect already failed
			for rows.Next() {
				var id int64
				var sc, addr string
				var recheck int
				if err := rows.Scan(&id, &sc, &addr, &recheck); err != nil {
					_ = rows.Close()
					return err
				}
				if speaksFor(r.d.address, sc, addr) {
					ids = append(ids, id)
					retried[id] = recheck == 2
				} else {
					others = append(others, id)
				}
			}
			if err := rows.Close(); err != nil {
				return err
			}
			for _, id := range ids {
				if !r.up && (!retried[id] || w.HostDown != nil && w.HostDown(r.d.host)) {
					if _, err := tx.ExecContext(ctx, `UPDATE host_listeners SET reachable_at = ?, recheck = 2 WHERE id = ?`, seenAt, id); err != nil {
						return err
					}
					continue
				}
				if _, err := tx.ExecContext(ctx, `UPDATE host_listeners SET reachable = ?, reachable_at = ?, recheck = 0 WHERE id = ?`, reach, seenAt, id); err != nil {
					return err
				}
			}
			for _, id := range others { // the host's address changed since they were classified
				if _, err := tx.ExecContext(ctx, `UPDATE host_listeners SET reachable = 'unknown', reachable_at = NULL, recheck = 0 WHERE id = ?`, id); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		w.Log.Warn("recording what the ports answered failed", "err", err)
		return
	}
	w.Wake()
}

func (w *Watcher) dial(ctx context.Context, address string, port int) bool {
	if w.Dial != nil {
		return w.Dial(ctx, address, port)
	}
	p, err := probe.New(inventory.TypeTCP, inventory.Params{Address: address, Port: port}, "", w.Clock.Now)
	if err != nil {
		return false
	}
	return p.Run(ctx).Up
}
