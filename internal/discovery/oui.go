// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package discovery

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
)

// OUI is the IEEE registry of vendors by the first three bytes of a MAC address (ADR-0018). Epiak
// never ships it: it is downloaded by an administrator's choice (OUIUpdater). A nil *OUI knows
// nothing, and every method is safe on it.
type OUI struct {
	names map[[3]byte]string
}

// ParseOUI reads the IEEE's oui.csv: Registry, Assignment (six hex digits), Organization Name,
// Organization Address. It fails when the header is not that of the registry or nothing is in it, so
// an error page never replaces a good file.
func ParseOUI(r io.Reader) (*OUI, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	head, err := cr.Read()
	if err != nil || len(head) < 3 || !strings.EqualFold(strings.TrimSpace(head[1]), "Assignment") {
		return nil, errors.New("not the IEEE OUI registry")
	}
	o := &OUI{names: map[[3]byte]string{}}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading the registry: %w", err)
		}
		if len(rec) < 3 || len(rec[1]) != 6 {
			continue
		}
		var key [3]byte
		ok := true
		for i := range key {
			var v byte
			for _, c := range rec[1][i*2 : i*2+2] {
				switch {
				case c >= '0' && c <= '9':
					v = v<<4 | byte(c-'0')
				case c >= 'A' && c <= 'F':
					v = v<<4 | byte(c-'A'+10)
				case c >= 'a' && c <= 'f':
					v = v<<4 | byte(c-'a'+10)
				default:
					ok = false
				}
			}
			key[i] = v
		}
		if name := strings.TrimSpace(rec[2]); ok && name != "" {
			o.names[key] = name
		}
	}
	if len(o.names) == 0 {
		return nil, errors.New("the IEEE OUI registry is empty")
	}
	return o, nil
}

// Len is how many vendors the table holds.
func (o *OUI) Len() int {
	if o == nil {
		return 0
	}
	return len(o.names)
}

// Lookup returns the vendor registered for a MAC address, or "": unknown, not a MAC, or a
// locally administered (randomized) address, which no vendor owns.
func (o *OUI) Lookup(mac string) string {
	if o == nil {
		return ""
	}
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) < 3 || hw[0]&0x02 != 0 {
		return ""
	}
	return o.names[[3]byte{hw[0], hw[1], hw[2]}]
}

// The registry's address, how long a download serves and how long a failure waits before the next
// attempt.
const (
	OUIURL      = "https://standards-oui.ieee.org/oui/oui.csv"
	ouiMaxAge   = 30 * 24 * time.Hour
	ouiRetry    = 6 * time.Hour
	ouiMaxBytes = 32 << 20
	// OUIFile is the name of the downloaded table in the data directory.
	OUIFile = "oui.csv"
)

// OUIUpdater keeps the registry up to date while the setting is on: it downloads oui.csv into the
// data directory when it is absent or a month old, and loads it into the Store. While the setting
// is off it makes no request at all, and the table is unloaded. A failure is logged and recorded in
// the settings status; the table already loaded keeps serving.
type OUIUpdater struct {
	Store  *Store
	Client *http.Client
	URL    string // OUIURL by default; tests give a fake
	Dir    string // the data directory
	Clock  clock.Clock
	Log    *slog.Logger
}

func (u *OUIUpdater) url() string {
	if u.URL != "" {
		return u.URL
	}
	return OUIURL
}

// Refresh does what the setting asks, once. It is cheap when there is nothing to do.
func (u *OUIUpdater) Refresh(ctx context.Context) {
	log := u.Log
	if log == nil {
		log = slog.Default()
	}
	set, err := u.Store.GetSettings(ctx)
	if err != nil {
		log.Warn("discovery: vendor registry settings", "error", err)
		return
	}
	if !set.OUIEnabled {
		u.Store.SetOUI(nil)
		return
	}
	path := filepath.Join(u.Dir, OUIFile)
	now := u.Clock.Now()
	if u.Store.OUITable() == nil {
		if f, err := os.Open(path); err == nil {
			t, perr := ParseOUI(f)
			_ = f.Close()
			if perr == nil {
				u.Store.SetOUI(t)
			}
		}
	}
	age := ouiMaxAge + 1
	if set.OUIUpdatedAt != nil {
		age = now.Sub(*set.OUIUpdatedAt)
	} else if st, err := os.Stat(path); err == nil && u.Store.OUITable() != nil {
		age = now.Sub(st.ModTime())
	}
	if u.Store.OUITable() != nil && age <= ouiMaxAge {
		return
	}
	if set.OUIErrorAt != nil && now.Sub(*set.OUIErrorAt) < ouiRetry {
		return
	}
	table, err := u.download(ctx, path)
	if err != nil {
		log.Warn("discovery: vendor registry download failed", "error", err)
		if rerr := u.Store.recordOUI(context.WithoutCancel(ctx), now, 0, err.Error()); rerr != nil {
			log.Warn("discovery: vendor registry status", "error", rerr)
		}
		return
	}
	u.Store.SetOUI(table)
	log.Info("discovery: vendor registry downloaded", "entries", table.Len())
	if err := u.Store.recordOUI(context.WithoutCancel(ctx), now, table.Len(), ""); err != nil {
		log.Warn("discovery: vendor registry status", "error", err)
	}
}

// download fetches the registry, checks it parses, and replaces the file only then.
func (u *OUIUpdater) download(ctx context.Context, path string) (*OUI, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.url(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Epiak-discovery")
	client := u.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the IEEE answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, ouiMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > ouiMaxBytes {
		return nil, errors.New("the registry is larger than expected")
	}
	table, err := ParseOUI(strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o640); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return table, nil
}
