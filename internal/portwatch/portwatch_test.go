// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package portwatch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/store"
)

var ctx = context.Background()

type sunk struct {
	host, kind, key string
	at              time.Time
	detail          map[string]string
}

type events struct {
	mu   sync.Mutex
	got  []sunk
	fail bool // the next recording fails
}

func (e *events) RecordEventsTx(_ context.Context, _ *sql.Tx, host string, evs []agentproto.HostEvent) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fail {
		return errors.New("the events could not be stored")
	}
	for _, ev := range evs {
		e.got = append(e.got, sunk{host, ev.Kind, ev.Key, ev.At, ev.Detail})
	}
	return nil
}

func (e *events) kinds() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for _, g := range e.got {
		out = append(out, g.kind)
	}
	return out
}

func (e *events) reset() { e.mu.Lock(); e.got = nil; e.mu.Unlock() }

// sink collects what the watcher appends: series text to the last value.
type sink struct {
	mu   sync.Mutex
	vals map[string]float64
}

type app struct{ s *sink }

func (a app) Append(_ uint64, l store.LabelSet, _ int64, v float64) (uint64, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	a.s.vals[l.String()] = v
	return 0, nil
}
func (a app) Commit() error   { return nil }
func (a app) Rollback() error { return nil }

func (s *sink) Appender(context.Context) store.Appender { return app{s} }

func (s *sink) get(series string) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.vals[series]
	return v, ok
}

type env struct {
	t     *testing.T
	db    *db.DB
	clk   *clock.Fake
	store *Store
	ev    *events
	sink  *sink
	w     *Watcher
	dials []string
	reach map[int]bool // port to answer
	probe bool
	mu    sync.Mutex
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	e := &env{t: t, db: d, clk: clock.NewFake(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)), ev: &events{},
		sink: &sink{vals: map[string]float64{}}, reach: map[int]bool{}, probe: true}
	e.store = &Store{DB: d, Clock: e.clk, Events: e.ev, Log: slog.New(slog.DiscardHandler)}
	e.w = NewWatcher(e.store, e.sink, e.clk, slog.New(slog.DiscardHandler), func(context.Context) bool { return e.probe })
	e.w.Dial = func(_ context.Context, address string, port int) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.dials = append(e.dials, fmt.Sprintf("%s:%d", address, port))
		return e.reach[port]
	}
	e.host("web1", "192.0.2.10")
	return e
}

func (e *env) host(name, addr string) {
	e.t.Helper()
	now := db.FormatTime(e.clk.Now())
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, ?, ?, ?)`, name, addr, now, now)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
}

func tcp(port int, addr string) agentproto.Listener {
	return agentproto.Listener{Proto: agentproto.ProtoTCP, Addr: addr, Port: port, Process: "app"}
}

func (e *env) send(ls ...agentproto.Listener) {
	e.t.Helper()
	if err := e.store.SaveListeners(ctx, "web1", &agentproto.ListenerReport{Version: agentproto.PortReportVersion, At: e.clk.Now(), Listeners: ls}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) view() View {
	e.t.Helper()
	v, err := e.store.Ports(ctx, "web1")
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

func (e *env) find(proto string, port int) *Listener {
	v := e.view()
	for i := range v.Listeners {
		if v.Listeners[i].Proto == proto && v.Listeners[i].Port == port {
			return &v.Listeners[i]
		}
	}
	return nil
}

func (e *env) dialed() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := append([]string(nil), e.dials...)
	sort.Strings(out)
	return out
}

const exposed = `{__name__="epiak_port_exposed", host="web1", port="8080", proto="tcp"}`

// The first report of a host is a baseline: nothing in it is new, nothing is said.
func TestFirstReportIsASilentBaseline(t *testing.T) {
	e := newEnv(t)
	e.reach[22], e.reach[80] = true, true
	e.send(tcp(22, "0.0.0.0"), tcp(80, "0.0.0.0"), tcp(5432, "127.0.0.1"))
	if k := e.ev.kinds(); len(k) != 0 {
		t.Fatalf("the baseline said %v", k)
	}
	v := e.view()
	if !v.HasReport || len(v.Listeners) != 3 {
		t.Fatalf("%+v", v)
	}
	for _, l := range v.Listeners {
		if l.New || l.Exposed {
			t.Errorf("%s/%d is new in the baseline", l.Proto, l.Port)
		}
	}
	// Baseline ports are still looked at once, to show what is reachable, and never alert.
	e.w.probeDue(ctx)
	if got := e.dialed(); strings.Join(got, ",") != "192.0.2.10:22,192.0.2.10:80" {
		t.Errorf("connects %v: the loopback port must not be tried, the others once", got)
	}
	if l := e.find("tcp", 80); l.Reachable != Yes {
		t.Errorf("80: %+v", l)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.sink.vals) != 0 {
		t.Errorf("series for a baseline: %v", e.sink.vals)
	}
}

// A listener that appears later is a port_opened event, is tried once, and a reachable one opens
// the rule until it is accepted or closed.
func TestNewReachablePortOpensAndClosesTheRule(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.ev.reset()
	e.w.probeDue(ctx) // the baseline port is looked at once
	e.dials = nil
	e.reach[8080] = true
	e.clk.Advance(time.Minute)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"), tcp(8080, "::"))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventPortOpened {
		t.Fatalf("events %v, want one port_opened for both addresses", k)
	}
	if l := e.find("tcp", 8080); !l.New || l.Exposed || l.Reachable != Untested {
		t.Fatalf("before the connect: %+v", l)
	}
	e.w.probeDue(ctx)
	if d := e.dialed(); len(d) != 1 || d[0] != "192.0.2.10:8080" {
		t.Fatalf("connects %v, want one, to the host's address, for the port bound twice", d)
	}
	if l := e.find("tcp", 8080); !l.Exposed || l.Reachable != Yes {
		t.Fatalf("after the connect: %+v", l)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok := e.sink.get(exposed); !ok || v != 1 {
		t.Fatalf("series %v", e.sink.vals)
	}
	// Accepted: the rule closes (a 0, once) and the port is never tried again.
	if changed, err := e.store.SetAccepted(ctx, "web1", "tcp", 8080, "alex", true); err != nil || !changed {
		t.Fatalf("accept: %v %v", changed, err)
	}
	e.clk.Advance(time.Minute)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(exposed); v != 0 {
		t.Errorf("accepted, the series is %v, want 0", v)
	}
	if l := e.find("tcp", 8080); !l.Accepted || l.New || l.Exposed {
		t.Errorf("accepted: %+v", l)
	}
	e.dials = nil
	e.clk.Advance(48 * time.Hour)
	e.w.probeDue(ctx)
	for _, d := range e.dialed() {
		if strings.HasSuffix(d, ":8080") {
			t.Errorf("an accepted port was tried again: %v", e.dialed())
		}
	}
	// Taking the acceptance back brings it back, and closing the listener ends it.
	if _, err := e.store.SetAccepted(ctx, "web1", "tcp", 8080, "alex", false); err != nil {
		t.Fatal(err)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(exposed); v != 1 {
		t.Errorf("not accepted any more: %v", v)
	}
	// Closed: it alerts for GoneQuiet in case it is a rebind, then the rule ends; the row is kept a
	// day in case it comes back, and port_closed, dated when it went, is recorded at the end.
	e.ev.reset()
	e.send(tcp(22, "0.0.0.0"))
	if k := e.ev.kinds(); len(k) != 0 {
		t.Errorf("closing said %v at once", k)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(exposed); v != 1 {
		t.Errorf("gone for a moment, the series is %v", v)
	}
	closedAt := e.clk.Now()
	e.clk.Advance(GoneQuiet)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(exposed); v != 0 {
		t.Errorf("closed for %v, the series is %v", GoneQuiet, v)
	}
	if l := e.find("tcp", 8080); l == nil || l.Exposed || len(e.ev.got) != 0 {
		t.Errorf("closed for %v: %+v %v, want kept, not exposed, nothing said yet", GoneQuiet, l, e.ev.got)
	}
	e.clk.Advance(GoneFor - GoneQuiet)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventPortClosed || !e.ev.got[0].at.Equal(closedAt) {
		t.Errorf("a day later closing said %v", e.ev.got)
	}
	if v, _ := e.sink.get(exposed); v != 0 {
		t.Errorf("closed, the series is %v", v)
	}
	if l := e.find("tcp", 8080); l != nil {
		t.Errorf("still listed: %+v", l)
	}
}

// A port the connect did not reach never alerts, and a new port is not new for ever.
func TestUnreachableAndOldPortsDoNotAlert(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.clk.Advance(time.Minute)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0")) // 8080 refuses the connect
	e.w.probeDue(ctx)
	e.clk.Advance(probeRetry + time.Second) // and refuses it again at the retry
	e.w.probeDue(ctx)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if l := e.find("tcp", 8080); l.Reachable != No || l.Exposed || !l.New {
		t.Errorf("%+v", l)
	}
	if _, ok := e.sink.get(exposed); ok {
		t.Error("a port nobody could connect to opened the rule")
	}
	// It becomes reachable at the daily check: a firewall opened it.
	e.reach[8080] = true
	e.clk.Advance(25 * time.Hour)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	e.w.probeDue(ctx)
	if l := e.find("tcp", 8080); !l.Exposed {
		t.Fatalf("the daily check did not see it: %+v", l)
	}
	// After the week it is no longer new; it stays listed and the rule closes.
	e.clk.Advance(NewFor)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	if l := e.find("tcp", 8080); l.New || l.Exposed {
		t.Errorf("a week later: %+v", l)
	}
}

// One lost connect is not the port's answer: it is tried once more a few minutes later, and a new
// port that is reachable alerts then, not a day later.
func TestALostConnectIsTriedAgainBeforeItSaysNo(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.w.probeDue(ctx)
	e.clk.Advance(time.Minute)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	e.dials = nil
	e.w.probeDue(ctx) // the connect is lost
	if l := e.find("tcp", 8080); l.Reachable == No {
		t.Fatalf("one failed connect already says no: %+v", l)
	}
	e.reach[8080] = true
	e.w.probeDue(ctx)
	if n := len(e.dialed()); n != 1 {
		t.Fatalf("%d connects, want the one that failed: the retry waits", n)
	}
	e.clk.Advance(probeRetry + time.Second)
	e.w.probeDue(ctx)
	if l := e.find("tcp", 8080); l.Reachable != Yes || !l.Exposed {
		t.Fatalf("the retry did not find it: %+v", l)
	}
	// A port that still refuses at the retry is "no".
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"), tcp(9090, "0.0.0.0"))
	e.w.probeDue(ctx)
	e.clk.Advance(probeRetry + time.Second)
	e.w.probeDue(ctx)
	if l := e.find("tcp", 9090); l.Reachable != No {
		t.Errorf("refused twice: %+v", l)
	}
}

// While the host itself is failing, a failed connect says nothing: a port seen reachable stays so,
// and is not reported again as new when the host comes back.
func TestAFailingHostDoesNotTurnYesIntoNo(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.w.probeDue(ctx)
	e.clk.Advance(time.Minute)
	e.reach[8080] = true
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	e.w.probeDue(ctx)
	if l := e.find("tcp", 8080); l.Reachable != Yes {
		t.Fatalf("setup: %+v", l)
	}
	down := true
	e.w.HostDown = func(host string) bool { return host == "web1" && down }
	e.reach[8080] = false
	e.clk.Advance(25 * time.Hour)
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	for i := 0; i < 3; i++ {
		e.w.probeDue(ctx)
		e.clk.Advance(probeRetry + time.Second)
		e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	}
	if l := e.find("tcp", 8080); l.Reachable != Yes {
		t.Fatalf("the host was failing and the port went to %q", l.Reachable)
	}
	down = false
	e.w.probeDue(ctx)
	if l := e.find("tcp", 8080); l.Reachable != No {
		t.Errorf("the host answers and the port refuses: %+v", l)
	}
}

// An event is stored with the listener it tells about: when it cannot be stored, neither is the
// listener, and the agent's next report raises it again (#537).
func TestAPortEventIsNotLostWhenItCannotBeStored(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.ev.reset()
	e.clk.Advance(time.Minute)
	e.ev.fail = true
	err := e.store.SaveListeners(ctx, "web1", &agentproto.ListenerReport{Version: agentproto.PortReportVersion, At: e.clk.Now(),
		Listeners: []agentproto.Listener{tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0")}})
	if err == nil {
		t.Fatal("the failure was not reported")
	}
	e.ev.fail = false
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventPortOpened {
		t.Errorf("events %v, want the port_opened that the failed report could not store", k)
	}
}

// Loopback, UDP and ephemeral listeners are recorded and say nothing; the server never connects to them.
func TestLoopbackUDPAndEphemeralAreSilent(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.ev.reset()
	e.clk.Advance(time.Minute)
	eph := tcp(41000, "0.0.0.0")
	eph.Ephemeral = true
	e.send(tcp(22, "0.0.0.0"), tcp(6379, "127.0.0.1"), tcp(6380, "::1"), agentproto.Listener{Proto: agentproto.ProtoUDP, Addr: "0.0.0.0", Port: 5353}, eph)
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventPortOpened {
		t.Fatalf("events %v: only the UDP port is news", k)
	}
	e.reach[6379], e.reach[5353], e.reach[41000] = true, true, true
	e.w.probeDue(ctx)
	if d := e.dialed(); len(d) != 1 || d[0] != "192.0.2.10:22" {
		t.Errorf("connects %v: loopback, UDP and ephemeral ports must not be tried", d)
	}
	for _, l := range e.view().Listeners {
		if l.Exposed {
			t.Errorf("%s/%d alerts", l.Proto, l.Port)
		}
	}
	if l := e.find("tcp", 6379); l == nil || l.Scope != ScopeLoopback || l.Reachable != Unknown {
		t.Errorf("loopback: %+v", l)
	}
	if l := e.find("udp", 5353); l == nil || l.Reachable != Unknown || l.Exposed {
		t.Errorf("udp: %+v", l)
	}
	// A port only this machine reaches can be accepted too (#418): when it later opens to other
	// machines it is not new, does not alert and is never tried.
	if changed, err := e.store.SetAccepted(ctx, "web1", "tcp", 6379, "alex", true); err != nil || !changed {
		t.Fatalf("accepting a loopback port: %v %v", changed, err)
	}
	e.clk.Advance(time.Minute)
	e.send(tcp(22, "0.0.0.0"), tcp(6379, "127.0.0.1"), tcp(6379, "0.0.0.0"), tcp(6380, "::1"), agentproto.Listener{Proto: agentproto.ProtoUDP, Addr: "0.0.0.0", Port: 5353}, eph)
	e.w.probeDue(ctx)
	for _, d := range e.dialed() {
		if d == "192.0.2.10:6379" {
			t.Errorf("connects %v: an accepted port must not be tried", e.dialed())
		}
	}
	n := 0
	for _, l := range e.view().Listeners {
		if l.Port == 6379 {
			n++
			if !l.Accepted || l.New || l.Exposed {
				t.Errorf("6379 on %s after accepting: %+v", l.Addr, l)
			}
		}
	}
	if n != 2 {
		t.Errorf("%d listeners of 6379, want the loopback one and the one on every address", n)
	}
}

// The connect policy: bounded per pass and per host, never when the setting is off, never for a
// host that is disabled or has no address, and the firewall changing makes a port worth trying again.
func TestReachabilityPolicy(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	var many []agentproto.Listener
	many = append(many, tcp(22, "0.0.0.0"))
	for p := 9000; p < 9030; p++ {
		many = append(many, tcp(p, "0.0.0.0"))
	}
	e.clk.Advance(time.Minute)
	e.send(many...)
	e.probe = false
	e.w.probeDue(ctx)
	if len(e.dialed()) != 0 {
		t.Fatalf("the setting is off and %v was tried", e.dialed())
	}
	e.probe = true
	e.w.probeDue(ctx)
	if n := len(e.dialed()); n != probePerHost {
		t.Fatalf("%d connects in one pass for one host, want %d", n, probePerHost)
	}
	for i := 0; i < 6; i++ {
		e.w.probeDue(ctx)
	}
	if n := len(e.dialed()); n != 31-1+0 && n != 30 { // 30 new ports, the baseline one was tried in pass one
		// every port at most once so far
		seen := map[string]bool{}
		for _, d := range e.dialed() {
			if seen[d] {
				t.Fatalf("%s was tried twice before it was due again", d)
			}
			seen[d] = true
		}
	}
	// Nothing is due: nothing is tried.
	before := len(e.dialed())
	e.w.probeDue(ctx)
	if len(e.dialed()) != before {
		t.Error("ports were tried again before they were due")
	}
	// A firewall change makes every non-loopback TCP port due again.
	fw := func(rules int, hash string) *agentproto.FirewallReport {
		return &agentproto.FirewallReport{Version: agentproto.PortReportVersion, Services: []agentproto.FirewallService{{Name: "ufw", State: "active"}},
			Files: []agentproto.FirewallFile{{Path: "/etc/ufw/user.rules", Hash: hash, Rules: rules}}}
	}
	if err := e.store.SaveFirewall(ctx, "web1", fw(3, "0000000000000001")); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SaveFirewall(ctx, "web1", fw(4, "0000000000000002")); err != nil {
		t.Fatal(err)
	}
	e.dials = nil
	e.w.probeDue(ctx)
	if n := len(e.dialed()); n != probePerHost {
		t.Errorf("after a firewall change %d ports were tried, want a pass of %d", n, probePerHost)
	}
	// A host with no address, or disabled, is never tried.
	e.dials = nil
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET disabled = 1 WHERE name = 'web1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.w.probeDue(ctx)
	if len(e.dialed()) != 0 {
		t.Errorf("a disabled host was tried: %v", e.dialed())
	}
}

// What the agent sends is not trusted: bad addresses, ports and protocols are dropped, a name is
// cleaned, a list of a later version is ignored.
func TestListenersAreCleaned(t *testing.T) {
	e := newEnv(t)
	e.send(agentproto.Listener{Proto: "sctp", Addr: "0.0.0.0", Port: 1}, tcp(0, "0.0.0.0"), tcp(70000, "0.0.0.0"), tcp(80, "not an address"),
		agentproto.Listener{Proto: "tcp", Addr: "::ffff:192.0.2.9", Port: 81, Process: "evil\x1b[31m name that is far too long to be a command name"})
	v := e.view()
	if len(v.Listeners) != 1 || v.Listeners[0].Addr != "192.0.2.9" || len(v.Listeners[0].Process) > 32 || strings.ContainsAny(v.Listeners[0].Process, "\x1b ") {
		t.Fatalf("%+v", v.Listeners)
	}
	if err := e.store.SaveListeners(ctx, "web1", &agentproto.ListenerReport{Version: 99, Listeners: []agentproto.Listener{tcp(1, "0.0.0.0")}}); err != nil {
		t.Fatal(err)
	}
	if len(e.view().Listeners) != 1 {
		t.Error("a list of a later version was taken")
	}
	if err := e.store.SaveListeners(ctx, "nobody", &agentproto.ListenerReport{Version: agentproto.PortReportVersion}); !errors.Is(err, ErrNoHost) {
		t.Errorf("an unknown host: %v", err)
	}
}

func fwReport(services []agentproto.FirewallService, files ...agentproto.FirewallFile) *agentproto.FirewallReport {
	return &agentproto.FirewallReport{Version: agentproto.PortReportVersion, Services: services, Files: files}
}

func ufw(state string) []agentproto.FirewallService {
	return []agentproto.FirewallService{{Name: agentproto.FirewallUFW, State: state}}
}

func rules(path string, n int, hash string) agentproto.FirewallFile {
	return agentproto.FirewallFile{Path: path, Hash: hash, Rules: n}
}

func (e *env) fw(r *agentproto.FirewallReport) {
	e.t.Helper()
	if err := e.store.SaveFirewall(ctx, "web1", r); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) firewall() *FirewallView {
	e.t.Helper()
	v, err := e.store.Firewall(ctx, "web1")
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

// The firewall: a baseline says nothing; a service that stopped, rules that went, a file that went
// and a change each say what they are; protection reduced is the series the rule reads.
func TestFirewallTransitions(t *testing.T) {
	e := newEnv(t)
	user := "/etc/ufw/user.rules"
	e.fw(fwReport(ufw("active"), rules(user, 3, "aaaaaaaaaaaaaaa1"), rules("/etc/ufw/before.rules", 20, "bbbbbbbbbbbbbbb1")))
	if k := e.ev.kinds(); len(k) != 0 {
		t.Fatalf("the baseline said %v", k)
	}
	if v := e.firewall(); v == nil || v.Active == nil || !*v.Active || !v.ProtectedOnce || len(v.Reduced) != 0 {
		t.Fatalf("%+v", v)
	}
	// Nothing changed: nothing said.
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), rules(user, 3, "aaaaaaaaaaaaaaa1"), rules("/etc/ufw/before.rules", 20, "bbbbbbbbbbbbbbb1")))
	if k := e.ev.kinds(); len(k) != 0 {
		t.Fatalf("an unchanged report said %v", k)
	}
	// A rule added is a change, not a weakening.
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), rules(user, 4, "aaaaaaaaaaaaaaa2"), rules("/etc/ufw/before.rules", 20, "bbbbbbbbbbbbbbb1")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallChanged {
		t.Fatalf("a rule added said %v", k)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok := e.sink.get(`{__name__="epiak_firewall_changed", host="web1"}`); !ok || v != 1 {
		t.Errorf("series %v", e.sink.vals)
	}
	if _, ok := e.sink.get(`{__name__="epiak_firewall_reduced", host="web1", reason="rules_removed"}`); ok {
		t.Error("a rule added reduced the protection")
	}
	// Rules removed: weakened, reduced for a day.
	e.ev.reset()
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), rules(user, 2, "aaaaaaaaaaaaaaa3"), rules("/etc/ufw/before.rules", 20, "bbbbbbbbbbbbbbb1")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallWeakened || e.ev.got[0].detail["reason"] != ReasonRulesRemoved {
		t.Fatalf("rules removed said %v %v", k, e.ev.got)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	red := `{__name__="epiak_firewall_reduced", host="web1", reason="rules_removed"}`
	if v, ok := e.sink.get(red); !ok || v != 1 {
		t.Fatalf("series %v", e.sink.vals)
	}
	e.clk.Advance(ReducedFor + time.Minute)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(red); v != 0 {
		t.Errorf("a day later the series is %v, want 0", v)
	}
	// A file gone.
	e.ev.reset()
	e.fw(fwReport(ufw("active"), rules(user, 2, "aaaaaaaaaaaaaaa3")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallWeakened || e.ev.got[0].detail["reason"] != ReasonFileGone {
		t.Fatalf("a file gone said %v", e.ev.got)
	}
	// The service stops: disabled, reduced for as long as it stays so; started: enabled, reduced ends.
	e.ev.reset()
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("inactive"), rules(user, 2, "aaaaaaaaaaaaaaa3")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallDisabled {
		t.Fatalf("a service stopped said %v", k)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	stopped := `{__name__="epiak_firewall_reduced", host="web1", reason="service_stopped"}`
	if v, ok := e.sink.get(stopped); !ok || v != 1 {
		t.Fatalf("series %v", e.sink.vals)
	}
	e.clk.Advance(3 * 24 * time.Hour)
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(stopped); v != 1 {
		t.Error("a firewall that stays off stops being reduced after a day")
	}
	e.ev.reset()
	e.fw(fwReport(ufw("active"), rules(user, 2, "aaaaaaaaaaaaaaa3")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallEnabled {
		t.Fatalf("a service started said %v", k)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(stopped); v != 0 {
		t.Errorf("started again, the series is %v", v)
	}
}

// ufw stays active after "ufw disable"; its own switch says so.
func TestUFWSwitchedOffIsNotProtecting(t *testing.T) {
	e := newEnv(t)
	on, off := true, false
	e.fw(fwReport([]agentproto.FirewallService{{Name: "ufw", State: "active", Enabled: &on}}))
	e.fw(fwReport([]agentproto.FirewallService{{Name: "ufw", State: "active", Enabled: &off}}))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallDisabled {
		t.Fatalf("ufw disable said %v", k)
	}
	if v := e.firewall(); v.Active == nil || *v.Active || len(v.Reduced) != 1 || v.Reduced[0] != ReasonServiceStopped {
		t.Errorf("%+v", v)
	}
}

// A host that never ran a firewall, or whose agent cannot tell, is never "reduced".
func TestNoFirewallIsNotReduced(t *testing.T) {
	e := newEnv(t)
	e.fw(fwReport(ufw("inactive"))) // installed, never switched on
	e.fw(fwReport(ufw("inactive"), rules("/etc/nftables.conf", 1, "ccccccccccccccc1")))
	if v := e.firewall(); v.ProtectedOnce || len(v.Reduced) != 0 {
		t.Errorf("never protected: %+v", v)
	}
	e2 := newEnv(t)
	e2.fw(fwReport(ufw("active")))
	e2.fw(fwReport(nil)) // no service to tell by: unknown, not "stopped"
	if v := e2.firewall(); v.Active != nil || len(v.Reduced) != 0 {
		t.Errorf("unknown: %+v", v)
	}
	if k := e2.ev.kinds(); len(k) != 0 {
		t.Errorf("unknown said %v", k)
	}
}

func TestFirewallReportIsCleaned(t *testing.T) {
	e := newEnv(t)
	e.fw(fwReport([]agentproto.FirewallService{{Name: "evil", State: "active"}, {Name: "ufw", State: "weird"}, {Name: "ufw", State: "active"}},
		rules("/etc/ufw/user.rules", 1, "aaaaaaaaaaaaaaa1"), rules("/tmp/x", 1, "aaaaaaaaaaaaaaa1"), rules("/etc/a", 1, "zz"),
		rules("/etc/b", -1, "aaaaaaaaaaaaaaa1")))
	v := e.firewall()
	if len(v.Report.Services) != 1 || len(v.Report.Files) != 1 {
		t.Errorf("%+v", v.Report)
	}
}

// The firewall starting, stopping or losing rules says so with its own event and rule; it does not
// also raise "configuration changed", which is for a change that is only that.
func TestSwitchingTheFirewallIsNotAlsoAPlainChange(t *testing.T) {
	e := newEnv(t)
	off := false
	on := true
	e.fw(fwReport([]agentproto.FirewallService{{Name: "ufw", State: "active", Enabled: &off}}, rules("/etc/ufw/ufw.conf", 0, "aaaaaaaaaaaaaaa1")))
	e.clk.Advance(time.Minute)
	e.fw(fwReport([]agentproto.FirewallService{{Name: "ufw", State: "active", Enabled: &on}}, rules("/etc/ufw/ufw.conf", 0, "aaaaaaaaaaaaaaa2")))
	if k := e.ev.kinds(); len(k) != 1 || k[0] != agentproto.EventFirewallEnabled {
		t.Fatalf("events %v", k)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.sink.get(`{__name__="epiak_firewall_changed", host="web1"}`); ok {
		t.Error("switching the firewall on raised the plain-change series")
	}
	if v := e.firewall(); v.ChangedAt == nil {
		t.Error("the change is not the last change")
	}
}

// An accepted port is never connected to: not before its first connect, not when the firewall
// changes, not at the daily check.
func TestAcceptedPortIsNeverTried(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(e *env)
	}{
		{"before its first connect", func(*env) {}},
		{"after a firewall change", func(e *env) {
			e.fw(fwReport(ufw("active"), rules("/etc/ufw/user.rules", 1, "aaaaaaaaaaaaaaa1")))
			e.fw(fwReport(ufw("active"), rules("/etc/ufw/user.rules", 2, "aaaaaaaaaaaaaaa2")))
		}},
		{"a day later", func(e *env) { e.clk.Advance(2 * probeEvery) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.send(tcp(22, "0.0.0.0"))
			e.clk.Advance(time.Minute)
			e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
			if _, err := e.store.SetAccepted(ctx, "web1", "tcp", 8080, "alex", true); err != nil {
				t.Fatal(err)
			}
			tc.after(e)
			e.w.probeDue(ctx)
			e.w.probeDue(ctx)
			for _, d := range e.dialed() {
				if strings.HasSuffix(d, ":8080") {
					t.Fatalf("an accepted port was tried: %v", e.dialed())
				}
			}
		})
	}
}

// A listener missing from a report and back within GoneFor is the same listener: nothing is said,
// it keeps its first sighting, baseline and answer, and is not tried again. Away longer, it closed
// (port_closed, dated when it went) and coming back is a new port.
func TestPortThatComesBackIsTheSameListener(t *testing.T) {
	for _, tc := range []struct {
		name    string
		away    time.Duration
		returns []string // events when it comes back
	}{
		{"back after a round", time.Minute, nil},
		{"back before it stops alerting", GoneQuiet - time.Minute, nil},
		{"back after the day", GoneFor + time.Minute, []string{agentproto.EventPortClosed, agentproto.EventPortClosed,
			agentproto.EventPortOpened, agentproto.EventPortOpened}}, // 8080 and 9000
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.send(tcp(22, "0.0.0.0"), tcp(9000, "0.0.0.0"))
			e.clk.Advance(time.Minute)
			e.reach[8080], e.reach[22], e.reach[9000] = true, true, true // nothing waits for a retry
			e.send(tcp(22, "0.0.0.0"), tcp(9000, "0.0.0.0"), tcp(8080, "0.0.0.0"))
			e.w.probeDue(ctx)
			before := e.find("tcp", 8080)
			e.ev.reset()
			e.send(tcp(22, "0.0.0.0")) // 8080 and the baseline 9000 rebind
			if l := e.find("tcp", 8080); l == nil || l.GoneAt == nil || !l.Exposed {
				t.Fatalf("missing once: %+v, want kept, marked gone, still alerting", l)
			}
			e.clk.Advance(tc.away)
			e.dials = nil
			e.send(tcp(22, "0.0.0.0"), tcp(9000, "0.0.0.0"), tcp(8080, "0.0.0.0"))
			if k := e.ev.kinds(); strings.Join(k, ",") != strings.Join(tc.returns, ",") {
				t.Errorf("coming back said %v, want %v", k, tc.returns)
			}
			after := e.find("tcp", 8080)
			nine := e.find("tcp", 9000)
			if tc.returns != nil {
				if !after.FirstSeen.After(before.FirstSeen) || after.Reachable != Untested || nine.Baseline {
					t.Errorf("after the day it is new: %+v, 9000 %+v", after, nine)
				}
				return
			}
			if after.GoneAt != nil || !after.FirstSeen.Equal(before.FirstSeen) || after.Reachable != Yes || !nine.Baseline {
				t.Errorf("back: %+v, 9000 %+v, want the same listener", after, nine)
			}
			e.w.probeDue(ctx)
			if len(e.dialed()) != 0 {
				t.Errorf("a listener that came back was tried again: %v", e.dialed())
			}
		})
	}
}

// One connect to the host's address speaks for the wildcard binds of the port and for that address,
// never for another specific address the host binds: that one stays unknown, and is not tried.
func TestOneConnectSpeaksOnlyForItsAddress(t *testing.T) {
	e := newEnv(t)
	e.send(tcp(22, "0.0.0.0"))
	e.clk.Advance(time.Minute)
	e.reach[8080], e.reach[9090], e.reach[7070] = true, true, true
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"), tcp(8080, "198.51.100.7"), tcp(9090, "192.0.2.10"), tcp(7070, "198.51.100.7"))
	e.w.probeDue(ctx)
	if d := strings.Join(e.dialed(), ","); d != "192.0.2.10:22,192.0.2.10:8080,192.0.2.10:9090" {
		t.Errorf("connects %s: a port bound only to another address must not be tried", d)
	}
	for _, l := range e.view().Listeners {
		want := Yes
		if l.Addr == "198.51.100.7" {
			want = Unknown
		}
		if l.Port != 22 && l.Reachable != want {
			t.Errorf("%s:%d is %s, want %s", l.Addr, l.Port, l.Reachable, want)
		}
	}
	// The host's address changes to the other one: what was unknown is worth trying, what was
	// observed through the old address no longer speaks.
	if err := e.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET address = '198.51.100.7' WHERE name = 'web1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"), tcp(8080, "198.51.100.7"), tcp(9090, "192.0.2.10"), tcp(7070, "198.51.100.7"))
	if l := e.find("tcp", 9090); l.Reachable != Unknown {
		t.Errorf("9090 on the old address: %+v", l)
	}
	if l := e.find("tcp", 7070); l.Reachable != Untested {
		t.Errorf("7070 on the new address: %+v", l)
	}
}

func TestSpeaksFor(t *testing.T) {
	for _, tc := range []struct {
		host, scope, addr string
		want              bool
	}{
		{"192.0.2.10", ScopeAny, "0.0.0.0", true},
		{"192.0.2.10", ScopeAny, "::", true}, // dual-stack
		{"192.0.2.10", ScopeSpecific, "192.0.2.10", true},
		{"192.0.2.10", ScopeSpecific, "192.0.2.11", false},
		{"::ffff:192.0.2.10", ScopeSpecific, "192.0.2.10", true},
		{"2001:db8::1", ScopeAny, "::", true},
		{"2001:db8::1", ScopeAny, "0.0.0.0", false},
		{"2001:DB8:0::1", ScopeSpecific, "2001:db8::1", true},
		{"web1.example.test", ScopeAny, "0.0.0.0", true},
		{"web1.example.test", ScopeSpecific, "192.0.2.10", false},
		{"192.0.2.10", ScopeLoopback, "127.0.0.1", false},
	} {
		if got := speaksFor(tc.host, tc.scope, tc.addr); got != tc.want {
			t.Errorf("speaksFor(%s, %s, %s) = %v, want %v", tc.host, tc.scope, tc.addr, got, tc.want)
		}
	}
}

// A listener that leaves the outgoing range is one a connect can say something of again.
func TestListenerThatStopsBeingEphemeralIsTried(t *testing.T) {
	e := newEnv(t)
	eph := tcp(41000, "0.0.0.0")
	eph.Ephemeral = true
	e.send(tcp(22, "0.0.0.0"), eph)
	if l := e.find("tcp", 41000); l.Reachable != Unknown {
		t.Fatalf("ephemeral: %+v", l)
	}
	e.send(tcp(22, "0.0.0.0"), tcp(41000, "0.0.0.0"))
	if l := e.find("tcp", 41000); l.Reachable != Untested || l.Ephemeral {
		t.Fatalf("not ephemeral any more: %+v", l)
	}
	e.reach[41000] = true
	e.w.probeDue(ctx)
	if l := e.find("tcp", 41000); l.Reachable != Yes {
		t.Errorf("after the connect: %+v", l)
	}
}

// A pass takes a few ports of each host before its limit, never-tried ones first: a host whose
// ports keep changing does not keep the others, or the daily checks, waiting.
func TestOneBusyHostDoesNotStarveTheOthers(t *testing.T) {
	e := newEnv(t)
	e.host("db1", "192.0.2.20")
	if err := e.store.SaveListeners(ctx, "db1", &agentproto.ListenerReport{Version: agentproto.PortReportVersion, Listeners: []agentproto.Listener{tcp(22, "0.0.0.0")}}); err != nil {
		t.Fatal(err)
	}
	e.w.probeDue(ctx) // db1's baseline port
	e.clk.Advance(2 * probeEvery)
	var many []agentproto.Listener
	for p := 10000; p < 10000+3*probeBatch; p++ {
		many = append(many, tcp(p, "0.0.0.0"))
	}
	e.send(many...) // web1's baseline, newer than db1's daily check
	e.dials = nil
	e.w.probeDue(ctx)
	got := e.dialed()
	n := 0
	for _, d := range got {
		if strings.HasPrefix(d, "192.0.2.10:") {
			n++
		}
	}
	if n != probePerHost || !slices.Contains(got, "192.0.2.20:22") {
		t.Errorf("connects %v: want %d of the busy host and the other host's daily check", got, probePerHost)
	}
}

// Event keys name what they are about, so two of a kind in one second are both kept.
func TestEventKeysNameTheirSubject(t *testing.T) {
	e := newEnv(t)
	e.fw(fwReport(ufw("active"), rules("/etc/ufw/user.rules", 3, "aaaaaaaaaaaaaaa1"), rules("/etc/ufw/before.rules", 3, "aaaaaaaaaaaaaaa2")))
	e.fw(fwReport(ufw("active"), rules("/etc/ufw/user.rules", 2, "aaaaaaaaaaaaaaa3"), rules("/etc/ufw/before.rules", 2, "aaaaaaaaaaaaaaa4")))
	e.send(tcp(22, "0.0.0.0"))
	e.send(tcp(22, "0.0.0.0"), tcp(8080, "192.0.2.10"), tcp(8081, "192.0.2.10"))
	keys := map[string]bool{}
	for _, g := range e.ev.got {
		if keys[g.key] || len(g.key) > 96 || strings.ContainsAny(g.key, "/ ") {
			t.Errorf("key %q repeated or not storable", g.key)
		}
		keys[g.key] = true
	}
	if len(keys) != 4 {
		t.Errorf("%d events: %v", len(keys), e.ev.got)
	}
}

func cut(r *agentproto.FirewallReport, dirs ...string) *agentproto.FirewallReport {
	r.Truncated = dirs
	return r
}

// A file missing from a directory the agent did not list in full, or a Proxmox guest's file (it
// goes with its guest), is a change, never a weakening; nor are fewer rules in a cut directory.
// The same outside them is a weakening.
func TestFirewallLossesThatAreNot(t *testing.T) {
	pve := []agentproto.FirewallService{{Name: agentproto.FirewallPVE, State: agentproto.ServiceActive}}
	cluster := rules("/etc/pve/firewall/cluster.fw", 4, "aaaaaaaaaaaaaaa1")
	guest := rules("/etc/pve/firewall/100.fw", 2, "aaaaaaaaaaaaaaa2")
	host := rules("/etc/nftables.conf", 3, "aaaaaaaaaaaaaaa3")
	fewer := func(f agentproto.FirewallFile) agentproto.FirewallFile {
		f.Rules--
		f.Hash = "bbbbbbbbbbbbbbbb"
		return f
	}
	for _, tc := range []struct {
		name      string
		prev, cur *agentproto.FirewallReport
		want      string // the event kind, and the reason of a weakening
	}{
		{"a guest removed", fwReport(pve, cluster, guest, host), fwReport(pve, cluster, host), agentproto.EventFirewallChanged},
		{"the cut moved a file out", cut(fwReport(pve, cluster, guest, host), pveFirewallDir), cut(fwReport(pve, guest, host), pveFirewallDir),
			agentproto.EventFirewallChanged},
		{"the previous report was cut", cut(fwReport(pve, cluster, guest, host), pveFirewallDir), fwReport(pve, guest, host), agentproto.EventFirewallChanged},
		{"fewer rules in a cut directory", cut(fwReport(pve, cluster, host), pveFirewallDir), cut(fwReport(pve, fewer(cluster), host), pveFirewallDir),
			agentproto.EventFirewallChanged},
		{"cluster.fw gone", fwReport(pve, cluster, guest, host), fwReport(pve, guest, host), ReasonFileGone},
		{"a guest lost rules", fwReport(pve, cluster, guest, host), fwReport(pve, cluster, fewer(guest), host), ReasonRulesRemoved},
		{"a host file gone while the guests are cut", cut(fwReport(pve, cluster, guest, host), pveFirewallDir), cut(fwReport(pve, cluster, guest), pveFirewallDir),
			ReasonFileGone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.fw(tc.prev)
			e.fw(tc.cur)
			got := ""
			for _, g := range e.ev.got {
				got = g.kind
				if g.kind == agentproto.EventFirewallWeakened {
					got = g.detail["reason"]
				}
			}
			if len(e.ev.got) != 1 || got != tc.want {
				t.Errorf("said %v, want %s", e.ev.got, tc.want)
			}
		})
	}
}

// A weakening ends when the files it lost are back with their rules: a directory away for a while
// (/etc/pve without its cluster service) or a rule removed and put back. Not before.
func TestFirewallWeakeningEndsWhenItIsBack(t *testing.T) {
	e := newEnv(t)
	red := `{__name__="epiak_firewall_reduced", host="web1", reason="file_gone"}`
	cluster := rules("/etc/pve/firewall/cluster.fw", 4, "aaaaaaaaaaaaaaa1")
	host := rules("/etc/nftables.conf", 3, "aaaaaaaaaaaaaaa3")
	e.fw(fwReport(ufw("active"), cluster, host))
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), host))
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(red); v != 1 {
		t.Fatalf("a file gone: %v", e.sink.vals)
	}
	// Something else changes meanwhile: still reduced.
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), rules("/etc/nftables.conf", 4, "aaaaaaaaaaaaaaa4")))
	if v := e.firewall(); len(v.Reduced) != 1 {
		t.Fatalf("not back yet: %+v", v)
	}
	// Back with fewer rules than it had: still reduced.
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), rules("/etc/pve/firewall/cluster.fw", 3, "aaaaaaaaaaaaaaa5"), rules("/etc/nftables.conf", 4, "aaaaaaaaaaaaaaa4")))
	if v := e.firewall(); len(v.Reduced) != 1 {
		t.Fatalf("back with fewer rules: %+v", v)
	}
	e.clk.Advance(time.Minute)
	e.fw(fwReport(ufw("active"), cluster, rules("/etc/nftables.conf", 4, "aaaaaaaaaaaaaaa4")))
	if v := e.firewall(); len(v.Reduced) != 0 {
		t.Fatalf("back whole: %+v", v)
	}
	if err := e.w.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.sink.get(red); v != 0 {
		t.Errorf("back whole, the series is %v", v)
	}
}

// A firewall whose package was removed (systemd no longer has its unit) stopped protecting; an agent
// that cannot say systemd answered leaves it unknown, and another firewall running keeps the host
// protected.
func TestRemovedFirewallIsStopped(t *testing.T) {
	removed := func(systemd bool, svcs ...agentproto.FirewallService) *agentproto.FirewallReport {
		r := fwReport(svcs)
		r.Systemd = systemd
		return r
	}
	nft := agentproto.FirewallService{Name: agentproto.FirewallNFT, State: agentproto.ServiceActive}
	for _, tc := range []struct {
		name    string
		cur     *agentproto.FirewallReport
		reduced bool
		events  string
	}{
		{"removed", removed(true), true, agentproto.EventFirewallDisabled},
		{"systemd not known to answer", removed(false), false, ""},
		{"another one runs", removed(true, nft), false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.fw(removed(true, ufw("active")[0]))
			e.fw(tc.cur)
			e.fw(tc.cur) // and it stays so
			if v := e.firewall(); (len(v.Reduced) == 1 && v.Reduced[0] == ReasonServiceStopped) != tc.reduced {
				t.Errorf("%+v, want reduced %v", v, tc.reduced)
			}
			if k := strings.Join(e.ev.kinds(), ","); k != tc.events {
				t.Errorf("said %s, want %s", k, tc.events)
			}
		})
	}
}

// A port that closes stops alerting after GoneQuiet, so the incident recovers within minutes; a
// rebind before that changes nothing. Back later within the day it is the same listener (first
// sighting kept, nothing said) but its old answer is not trusted: it is connected to again and
// alerts again only if it answers, unless it was accepted, which is how a port that comes and goes
// is silenced.
func TestClosedPortStopsAlertingSoon(t *testing.T) {
	for _, tc := range []struct {
		name     string
		away     time.Duration
		back     bool
		accepted bool
		alerting bool // the series after it all
		dialed   bool // 8080 connected to again
	}{
		{"gone 5 minutes then back", 5 * time.Minute, true, false, true, false},
		{"gone 20 minutes", 20 * time.Minute, false, false, false, false},
		{"back after 2 hours", 2 * time.Hour, true, false, true, true},
		{"back after 2 hours, accepted", 2 * time.Hour, true, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.send(tcp(22, "0.0.0.0"))
			e.clk.Advance(time.Minute)
			e.reach[8080] = true
			e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
			e.w.probeDue(ctx)
			if tc.accepted {
				if _, err := e.store.SetAccepted(ctx, "web1", "tcp", 8080, "alex", true); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.w.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			first := e.find("tcp", 8080).FirstSeen
			e.ev.reset()
			e.send(tcp(22, "0.0.0.0"))
			e.clk.Advance(tc.away)
			if err := e.w.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			if v, _ := e.sink.get(exposed); !tc.accepted && (v == 1) != (tc.away < GoneQuiet) {
				t.Errorf("gone %v, the series is %v", tc.away, v)
			}
			e.dials = nil
			if tc.back {
				e.send(tcp(22, "0.0.0.0"), tcp(8080, "0.0.0.0"))
				e.w.probeDue(ctx)
				if err := e.w.Sync(ctx); err != nil {
					t.Fatal(err)
				}
			}
			l := e.find("tcp", 8080)
			if l == nil || !l.FirstSeen.Equal(first) || len(e.ev.got) != 0 {
				t.Fatalf("%+v %v, want the same listener and nothing said", l, e.ev.got)
			}
			if v, _ := e.sink.get(exposed); (v == 1) != tc.alerting || l.Exposed != tc.alerting {
				t.Errorf("series %v, exposed %v, want alerting %v", v, l.Exposed, tc.alerting)
			}
			if d := slices.Contains(e.dialed(), "192.0.2.10:8080"); d != tc.dialed {
				t.Errorf("connects %v, want 8080 tried again %v", e.dialed(), tc.dialed)
			}
		})
	}
}
