// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command agentsim simulates Epiak agents for the resource benchmark (spec 003, research R15).
// Each simulated agent enrolls with an install token from the API, then keeps its mutual-TLS
// stream and heartbeats with the agent's own connection code, and sends by remote-write every 60 s
// the series the Linux package keeps on the lab VM (spec 005, research R12), or with -package ""
// the fixed Essential set of package synth. Every value is synthetic; no real environment is
// involved.
//
// With -replay N, the last N agents stay connected but hold their metrics for -replay-after, then
// send a buffer reaching -replay-span back, oldest first, as agents do when their server comes
// back (research R10). That is what the 2 h 10 min out-of-order window of the storage costs.
//
// It prints a JSON line of counters every minute and when it stops.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rbferreira/epiak/bench/internal/synth"
	"github.com/rbferreira/epiak/internal/agent/conn"
	"github.com/rbferreira/epiak/internal/agent/remotewrite"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/version"
)

const interval = 60 * time.Second

// counters of the run, printed as JSON.
type counters struct {
	Enrolled, Writes, WriteFailures, Replayed atomic.Int64
	// SeriesPerHost and CountersPerHost describe what each agent sends, for the disk projection.
	SeriesPerHost, CountersPerHost int64
}

func (c *counters) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]int64{
		"enrolled": c.Enrolled.Load(), "writes": c.Writes.Load(),
		"write_failures": c.WriteFailures.Load(), "replayed_batches": c.Replayed.Load(),
		"series_per_host": c.SeriesPerHost, "counters_per_host": c.CountersPerHost,
	})
}

func main() {
	server := flag.String("server", "https://127.0.0.1:18443", "Epiak's address")
	tokenFile := flag.String("token-file", "", "file with an API token that may ask for install commands")
	hosts := flag.Int("hosts", 500, "number of agents, for the hosts host-000 to host-<N-1>, which must exist")
	stateDir := flag.String("state", "agentsim", "directory for the agents' keys and certificates")
	ready := flag.String("ready", "", "file to create once every agent is enrolled and connected")
	replay := flag.Int("replay", 0, "the last N agents send a buffered backlog after -replay-after")
	replayAfter := flag.Duration("replay-after", 5*time.Minute, "how long the replaying agents hold their metrics")
	replaySpan := flag.Duration("replay-span", 2*time.Hour, "how far back the replayed backlog reaches")
	pkg := flag.String("package", "linux", `the package whose series the agents send; "" for the fixed Essential set`)
	flag.Parse()
	hostSeries := synth.Host
	var stats counters
	stats.SeriesPerHost, stats.CountersPerHost = 217, 69
	if *pkg != "" {
		set, err := packages.Load(query.Parse)
		if err != nil {
			log.Fatal(err)
		}
		p := set.Get(*pkg)
		if p == nil {
			log.Fatalf("no package %q", *pkg)
		}
		shape := synth.NewShape(p.LabSeries())
		hostSeries = shape.Host
		stats.SeriesPerHost, stats.CountersPerHost = int64(shape.Len()), int64(shape.Counters)
	}
	raw, err := os.ReadFile(*tokenFile)
	if err != nil {
		log.Fatal(err)
	}
	token := strings.TrimSpace(string(raw))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	quiet := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))

	// Enroll the agents a few at a time, as an operator installing them would. Each starts as soon
	// as it is enrolled: one left silent while the others enroll would be reported as not
	// reporting, which is right for a real agent and noise here.
	var wg, enrolling sync.WaitGroup
	sem := make(chan struct{}, 8)
	var failed atomic.Value
	for n := range *hosts {
		enrolling.Add(1)
		sem <- struct{}{}
		go func() {
			defer enrolling.Done()
			defer func() { <-sem }()
			c, err := enroll(ctx, *server, token, n, filepath.Join(*stateDir, fmt.Sprint(n)), quiet)
			if err != nil {
				failed.Store(err)
				return
			}
			stats.Enrolled.Add(1)
			wg.Add(2)
			go func() { defer wg.Done(); c.Run(ctx, idle{}) }()
			go func() {
				defer wg.Done()
				a := agent{n: n, hosts: *hosts, client: c, stats: &stats, series: hostSeries}
				if n >= *hosts-*replay {
					a.hold, a.span = *replayAfter, *replaySpan
				}
				a.run(ctx)
			}()
		}()
	}
	enrolling.Wait()
	if err, ok := failed.Load().(error); ok {
		log.Fatalf("enrolling: %v", err)
	}
	log.Printf("enrolled %d agents", *hosts)
	if *ready != "" {
		if err := os.WriteFile(*ready, nil, 0o600); err != nil {
			log.Fatal(err)
		}
	}
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				printStats(&stats)
			}
		}
	}()
	wg.Wait()
	printStats(&stats)
}

func printStats(c *counters) {
	b, _ := json.Marshal(c)
	fmt.Println(string(b))
}

var (
	tokenRe = regexp.MustCompile(`EPIAK_TOKEN=(\S+)`)
	pinRe   = regexp.MustCompile(`EPIAK_PIN='([^']+)'`)
)

// enroll asks the API for host n's install command and enrolls with its token and pin, as the
// install script does.
func enroll(ctx context.Context, server, token string, n int, dir string, log *slog.Logger) (*conn.Client, error) {
	name := fmt.Sprintf("host-%03d", n)
	req, err := http.NewRequestWithContext(ctx, "POST", server+"/api/v1/hosts/"+name+"/agent/install", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	// The benchmark's server has a self-signed certificate; the pin in the answer is what the
	// enrollment checks, as the install command does.
	api := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
	}}
	resp, err := api.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		Command string `json:"command"`
	}
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(body, &out) != nil {
		return nil, fmt.Errorf("%s: install command: %d %s", name, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	tok, pin := tokenRe.FindStringSubmatch(out.Command), pinRe.FindStringSubmatch(out.Command)
	if tok == nil || pin == nil {
		return nil, fmt.Errorf("%s: no token or pin in %q", name, out.Command)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := conn.Enroll(ctx, server, tok[1], pin[1], dir, version.Version, runtime.GOARCH); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return conn.Open(conn.Config{ServerURL: server, StateDir: dir, Version: version.Version, Arch: runtime.GOARCH, Log: log})
}

// idle ignores what the server asks: a simulated agent has no actions, checks or updates.
type idle struct{}

func (idle) Connected()                 {}
func (idle) Request(agentproto.Request) {}

// agent sends one simulated host's metrics.
type agent struct {
	n, hosts int
	client   *conn.Client
	stats    *counters
	series   func(n int, now float64) []synth.Sample
	// hold and span make a replaying agent: metrics held for hold, then sent from span back.
	hold, span time.Duration
}

func (a *agent) run(ctx context.Context) {
	// Spread the agents over the interval, as real hosts started at different times are.
	next := time.Now().Add(interval * time.Duration(a.n) / time.Duration(a.hosts))
	if a.hold > 0 {
		if !sleep(ctx, a.hold) {
			return
		}
		for at := time.Now().Add(-a.span); at.Before(time.Now()) && ctx.Err() == nil; at = at.Add(interval) {
			if a.send(ctx, at) {
				a.stats.Replayed.Add(1)
			}
		}
		next = time.Now()
	}
	for {
		if !sleep(ctx, time.Until(next)) {
			return
		}
		a.send(ctx, next)
		next = next.Add(interval)
	}
}

// send writes the host's series at t; a batch the server does not take is counted and dropped.
func (a *agent) send(ctx context.Context, t time.Time) bool {
	samples := a.series(a.n, float64(t.Unix()))
	series := make([]remotewrite.Series, len(samples))
	for i, s := range samples {
		labels := []remotewrite.Label{{Name: "__name__", Value: s.Name}}
		for _, l := range s.Labels {
			labels = append(labels, remotewrite.Label{Name: l[0], Value: l[1]})
		}
		slices.SortFunc(labels[1:], func(x, y remotewrite.Label) int { return strings.Compare(x.Name, y.Name) })
		series[i] = remotewrite.Series{Labels: labels, Value: s.Value}
	}
	wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := a.client.Write(wctx, remotewrite.Encode(series, t.UnixMilli())); err != nil {
		if !errors.Is(err, context.Canceled) {
			a.stats.WriteFailures.Add(1)
		}
		return false
	}
	a.stats.Writes.Add(1)
	return true
}

// sleep waits for d, and reports false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
