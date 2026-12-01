// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/demo"
	"github.com/rbferreira/epiak/internal/server"
)

// demoConfig is what `epiak demo` takes from the command line (spec 041).
type demoConfig struct {
	dataDir string // "": a temporary directory, removed on exit
	listen  string
	months  int
}

const (
	demoListen = "127.0.0.1:8080"
	demoMonths = 3
	// demoMaxMonths keeps the history inside what a laptop writes in a minute or two.
	demoMaxMonths = 12
	// A month is thirty days: the history is a length of time, not a calendar span.
	demoMonth = 30 * 24 * time.Hour
	// seedGCPercent is the garbage collector's setting while the history is generated (spec 097).
	seedGCPercent = 400
)

func parseDemo(args []string, stderr io.Writer) (demoConfig, error) {
	var c demoConfig
	fs := flag.NewFlagSet("epiak demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&c.dataDir, "data-dir", "", "data directory, empty or not yet created (default: a temporary one, removed on exit)")
	fs.StringVar(&c.listen, "listen", demoListen, "listen address; the demo serves plain HTTP, keep it on a loopback address")
	fs.IntVar(&c.months, "months", demoMonths, "months of history to generate (1 to 12)")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if c.months < 1 || c.months > demoMaxMonths {
		return c, fmt.Errorf("--months must be between 1 and %d", demoMaxMonths)
	}
	return c, nil
}

// demoMain is `epiak demo`: it generates a homelab with months of history in a fresh data
// directory, then runs the ordinary server on it with the fake targets answered from the
// generated scenario, never from the network. It returns the exit code.
func demoMain(args []string, stdout, stderr io.Writer) int {
	dc, err := parseDemo(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintln(stderr, "epiak demo:", err)
		return 2
	}
	if dc.dataDir == "" {
		if dc.dataDir, err = os.MkdirTemp("", "epiak-demo-"); err != nil {
			_, _ = fmt.Fprintln(stderr, "epiak demo:", err)
			return 1
		}
		defer func() { _ = os.RemoveAll(dc.dataDir) }()
	}
	password, err := demoPassword()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "epiak demo:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	_, _ = fmt.Fprintf(stdout, "Generating %d month(s) of history for a made-up homelab...\n", dc.months)
	began := time.Now()
	// Spec 097: generating the history makes a great deal of short-lived garbage; collected a
	// quarter as often, it takes about a third less time, for a few hundred megabytes more while it
	// runs. The server that follows runs with the usual setting; a GOGC the user set is left alone.
	gc := -1
	if os.Getenv("GOGC") == "" {
		gc = debug.SetGCPercent(seedGCPercent)
	}
	d, err := demo.Seed(ctx, demo.Options{DataDir: dc.dataDir, Now: time.Now(), Span: time.Duration(dc.months) * demoMonth,
		Log: server.NewLogger(stderr, slog.LevelWarn)})
	if gc >= 0 {
		debug.SetGCPercent(gc)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "epiak demo:", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Done in %s: %d hosts, %d checks, %d incidents, %d samples, %.1f MB.\n",
		time.Since(began).Round(time.Second), d.Stats.Hosts, d.Stats.Checks, d.Stats.Incidents, d.Stats.Samples, float64(d.Stats.Bytes)/1e6)
	_, _ = fmt.Fprintf(stdout, "\n  Open     http://%s\n  Log in   admin / %s\n\nThe password is shown once. Press Ctrl+C to stop.\n\n", browseAddress(dc.listen), password)

	// Two-factor off: the demo is signed in to with the password it prints (spec 089).
	cfg := config{dataDir: dc.dataDir, listen: dc.listen, adminPassword: password, insecureHTTP: true, demo: d, twoFactor: auth.PolicyOff}
	log := server.NewLogger(stderr, slog.LevelWarn)
	if err := run(ctx, cfg, log, clock.Real()); err != nil && !errors.Is(err, errRestart) {
		log.Error("epiak demo stopped", "err", err)
		return 1
	}
	return 0
}

// browseAddress turns a listen address into one a browser can open: ":8080", "0.0.0.0:8080" and
// "[::]:8080" listen on every interface, and are opened on this machine's loopback.
func browseAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	return net.JoinHostPort(thisMachine(host), port)
}

// demoPassword makes the administrator's password: long enough for the rules, readable aloud,
// without characters that look alike.
func demoPassword() (string, error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating the password: %w", err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:8]) + "-" + string(b[8:12]) + "-" + string(b[12:]), nil
}
