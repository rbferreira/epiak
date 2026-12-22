// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Recorder takes the results of local checks: the check scheduler.
type Recorder interface {
	Record(ctx context.Context, c inventory.Check, up bool, reason string, took time.Duration, value *float64, at time.Time)
}

// maxReason is how much of a failing command's first output line becomes the incident's reason.
const maxReason = 200

// syncLocal makes the host's local checks those of the files its agent loaded (research R12); a file
// it reported but could not load keeps its checks.
func (s *Service) syncLocal(ctx context.Context, tx *sql.Tx, host string, files []agentproto.File) (bool, error) {
	if s.cfg.Inventory == nil {
		return false, nil
	}
	var want []inventory.LocalCheck
	var unloaded []string
	for _, f := range files {
		if f.State != agentproto.FileLoaded {
			unloaded = append(unloaded, f.Path)
			continue
		}
		for _, c := range f.Checks {
			want = append(want, inventory.LocalCheck{Name: c.Name, Run: c.Run, File: f.Path, EveryS: c.EveryS, TimeoutS: c.TimeoutS})
		}
	}
	changed, skipped, err := s.cfg.Inventory.SyncLocalChecksTx(ctx, tx, host, want, unloaded)
	for _, name := range skipped {
		s.cfg.Log.WarnContext(ctx, "a local check has the name of a check of the server; it is not used",
			"host", host, "check", name)
	}
	return changed, err
}

// recordLocal passes one result on. A result for a check the server does not know yet (its
// file report has not arrived) or has disabled is dropped. The server's clock times it: a host's
// clock may be wrong, and results are sent as they happen.
func (s *Service) recordLocal(ctx context.Context, host string, r agentproto.CheckResult) {
	if s.cfg.Inventory == nil || s.cfg.Checks == nil {
		return
	}
	c, err := s.cfg.Inventory.LocalCheckByName(ctx, host, r.Name)
	if err != nil || !c.Enabled {
		return
	}
	up := r.ExitCode == 0 && !r.TimedOut
	reason := ""
	if !up {
		reason = failureReason(r)
	}
	s.cfg.Checks.Record(ctx, c, up, reason, time.Duration(r.DurationMS)*time.Millisecond, r.Value, s.cfg.Clock.Now())
}

// failureReason is the first line of the output, cut to maxReason characters, or what happened
// when the command printed nothing.
func failureReason(r agentproto.CheckResult) string {
	line, _, _ := strings.Cut(strings.TrimSpace(r.Output), "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) > maxReason {
		line = string([]rune(line)[:maxReason])
	}
	switch {
	case strings.HasPrefix(line, "@"):
		return " " + line // not one of Epiak's own reason codes
	case line != "":
		return line
	case r.TimedOut:
		return "@local_timeout"
	}
	return "@local_exit|" + strconv.Itoa(r.ExitCode)
}
