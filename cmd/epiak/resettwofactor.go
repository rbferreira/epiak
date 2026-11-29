// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/backup"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// resetTwoFactorMain is `epiak reset-two-factor <username>` (spec 089, US6): run on the server, by
// someone who can read and write the data directory, it removes that user's two-factor secret and
// recovery codes and ends their sessions, so the last administrator who lost their phone can sign
// in with the password again. It can run while the server runs.
func resetTwoFactorMain(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("epiak reset-two-factor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", envOr(getenv, "EPIAK_DATA_DIR", "/var/lib/epiak"), "data directory (EPIAK_DATA_DIR)")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "usage: epiak reset-two-factor [--data-dir DIR] <username>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	msg, err := resetTwoFactor(context.Background(), *dataDir, fs.Arg(0), clock.Real())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "epiak reset-two-factor:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, msg)
	return 0
}

func resetTwoFactor(ctx context.Context, dataDir, username string, clk clock.Clock) (string, error) {
	path := filepath.Join(dataDir, "epiak.db")
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("no Epiak database at %s (pass --data-dir, and run it as the user Epiak runs as): %w", path, err)
	}
	sealer, err := secrets.LoadOrCreate(filepath.Join(dataDir, "secret.key"))
	if err != nil {
		return "", err
	}
	database, err := db.Open(ctx, path, backup.PreMigrationHook(dataDir, sealer, func() time.Time { return clk.Now() }))
	if err != nil {
		return "", err
	}
	defer func() { _ = database.Close() }()
	authn := auth.New(database, clk, sealer)
	u, err := authn.UserByName(ctx, username)
	if errors.Is(err, auth.ErrNotFound) {
		return "", fmt.Errorf("no user %q", username)
	}
	if err != nil {
		return "", err
	}
	had, err := authn.ResetTwoFactor(ctx, u.ID)
	if err != nil {
		return "", err
	}
	// The reset is done: what follows can only add to the message, never turn it into a failure
	// that would have the operator run it again (review of spec 089, finding 9).
	msg := fmt.Sprintf("%s: two-factor sign-in removed and every session ended; they sign in with their password", u.Username)
	if !had {
		msg = fmt.Sprintf("%s had no two-factor sign-in; every session ended", u.Username)
	}
	if policy, err := authn.TwoFactorPolicy(ctx); err == nil && policy.Requires(u.Role) {
		msg += ", then set two-factor up again (the installation requires it)"
	}
	msg += "."
	if err := audit.New(database, clk).Record(ctx, audit.Entry{ActorKind: audit.ActorSystem, ActorName: "command line",
		Action: "two_factor.reset", Object: "user " + u.Username, Detail: map[string]any{"had_two_factor": had}}); err != nil {
		msg += fmt.Sprintf(" The audit log entry could not be written (%v): note the reset elsewhere.", err)
	}
	return msg, nil
}
