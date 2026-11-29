// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentdist

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// ReleaseBase is where the project's releases keep their files: <base>/<tag>/<file name>.
var ReleaseBase = "https://github.com/rbferreira/epiak/releases/download"

// Fetch downloads, for each architecture the directory lacks, the agent of version from the
// project's release, and keeps it only if it matches the checksum this server carries (research
// R6). A development build has no checksums and fetches nothing. One fetch runs at a time; a call
// while one runs returns at once.
func (d *Dist) Fetch(ctx context.Context, version string) error {
	if d.Development() {
		return nil
	}
	if !d.fetching.CompareAndSwap(false, true) {
		return nil
	}
	defer d.fetching.Store(false)
	tag := version
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return fmt.Errorf("agentdist: %w", err)
	}
	var errs []error
	for _, arch := range agentproto.Arches {
		if _, err := d.Checksum(arch); err == nil {
			continue
		}
		name := FileName(arch)
		if err := d.fetchOne(ctx, ReleaseBase+"/"+tag+"/"+name, name); err != nil {
			errs = append(errs, err)
			d.Log.Warn("could not fetch the agent from the release; place it by hand to serve it",
				"file", filepath.Join(d.Dir, name), "err", err)
			continue
		}
		d.Log.Info("fetched the agent from the release", "file", filepath.Join(d.Dir, name))
	}
	return errors.Join(errs...)
}

var fetchClient = &http.Client{Timeout: 10 * time.Minute}

func (d *Dist) fetchOne(ctx context.Context, url, name string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := fetchClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(d.Dir, "."+name+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 200<<20))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != d.want[name] {
		return fmt.Errorf("%s does not match this version's checksum; not kept", url)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(d.Dir, name))
}
