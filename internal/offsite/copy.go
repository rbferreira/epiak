// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// DefaultTimeout bounds one copy, so a stalled server cannot hold a backup job open for ever.
const DefaultTimeout = time.Hour

// Copier copies finished backups to the saved target, if there is one.
type Copier struct {
	Store   *Store
	Log     *slog.Logger
	Timeout time.Duration // 0: DefaultTimeout
}

// Copy uploads file to the target and records the outcome. When retain is given, the target then
// keeps only the newest keep of its files that retain accepts. A failure is recorded and logged,
// never returned: the local backup is already safe (spec 040, FR-006).
func (c *Copier) Copy(ctx context.Context, file string, retain func(name string) bool, keep int) {
	name := filepath.Base(file)
	timeout := c.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	// The target is opened under the timeout: an SFTP connection ends with the context it was
	// opened with, and its transfers watch nothing else (#674).
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	t, err := c.Store.Open(cctx)
	if errors.Is(err, ErrNone) {
		return
	}
	st := Status{At: c.Store.Clock.Now(), File: name}
	if err == nil {
		defer func() { _ = t.Close() }()
		st.SizeBytes, err = upload(cctx, t, name, file)
		if err == nil && retain != nil && keep > 0 {
			if perr := prune(cctx, t, retain, keep); perr != nil {
				err = fmt.Errorf("copied, but removing the oldest copies failed: %w", perr)
			}
		}
	}
	if err != nil {
		st.Error = clip(err.Error(), 500)
		c.Log.Error("off-site copy failed", "file", name, "err", err)
	} else {
		st.OK = true
		c.Log.Info("off-site copy done", "file", name, "bytes", st.SizeBytes)
	}
	// Recorded even when a stop ended the copy, so the screen does not keep the last success (#684).
	if rerr := c.Store.Record(context.WithoutCancel(ctx), st); rerr != nil {
		c.Log.Error("recording the off-site status", "err", rerr)
	}
}

func upload(ctx context.Context, t Target, name, file string) (int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), t.Put(ctx, name, f, info.Size())
}

// prune deletes the oldest files retain accepts beyond the newest keep. Backup names carry a
// sortable UTC time, so name order is age order.
func prune(ctx context.Context, t Target, retain func(string) bool, keep int) error {
	all, err := t.Names(ctx)
	if err != nil {
		return err
	}
	var names []string
	for _, n := range all {
		if retain(n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	for len(names) > keep {
		if err := t.Delete(ctx, names[0]); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}
