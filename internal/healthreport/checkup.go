// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/db"
)

// The fixed thresholds of the check-up (spec 044, Assumptions).
const (
	certDays      = 30
	diskPercent   = 90
	diskForecastD = 30
	diskForecastM = 60 // the forecast is only asked of filesystems at least this full
	backupDays    = 8
	forgottenDays = 7
	maxItems      = 50
)

// real filesystems only, as the Linux package's own threshold (a network filesystem is watched
// where it is served).
const realFS = `fstype!~"nfs.*|cifs|smb3?|9p|ceph|glusterfs"`

// Checkup builds the "about to become a problem" picture of now. Each item is built only from
// data Epiak already has; a source that is missing or fails leaves its item out.
func (b *Builder) Checkup(ctx context.Context, f filter, now time.Time) *Checkup {
	c := &Checkup{}
	b.certificates(ctx, c, f, now)
	b.disks(ctx, c, f, now)
	b.backups(ctx, c, f, now)
	b.disabled(ctx, c, f)
	b.maintenance(ctx, c, f, now)
	b.agents(ctx, c, f)
	return c
}

func (b *Builder) certificates(ctx context.Context, c *Checkup, f filter, now time.Time) {
	if b.Query == nil {
		return
	}
	expr := fmt.Sprintf(`min by (host, check) (%s) - time() < %d`, checks.MetricTLSExpiry, certDays*86400)
	ss, err := b.Query.Vector(ctx, expr, now)
	if err != nil {
		b.logf("certificates", err)
		return
	}
	for _, s := range ss {
		if f.hostOut(s.Labels["host"]) {
			continue
		}
		c.Certificates = append(c.Certificates, Certificate{Host: s.Labels["host"], Check: s.Labels["check"],
			Expires: now.Add(time.Duration(s.Value * float64(time.Second))).Truncate(time.Second)})
	}
	sort.Slice(c.Certificates, func(i, j int) bool { return c.Certificates[i].Expires.Before(c.Certificates[j].Expires) })
	c.Certificates = capList(c.Certificates)
}

func (b *Builder) disks(ctx context.Context, c *Checkup, f filter, now time.Time) {
	if b.Query == nil {
		return
	}
	size := `node_filesystem_size_bytes{` + realFS + `}`
	avail := `node_filesystem_avail_bytes{` + realFS + `}`
	used := fmt.Sprintf(`100 * (1 - %s / %s)`, avail, size)
	type key struct{ host, mount string }
	found := map[key]*Disk{}
	add := func(host, mount string) *Disk {
		k := key{host, mount}
		if found[k] == nil {
			found[k] = &Disk{Host: host, Mount: mount}
		}
		return found[k]
	}
	// Full now.
	ss, err := b.Query.Vector(ctx, fmt.Sprintf(`%s > %d`, used, diskPercent), now)
	if err != nil {
		b.logf("disks", err)
		return
	}
	for _, s := range ss {
		if f.hostOut(s.Labels["host"]) {
			continue
		}
		add(s.Labels["host"], s.Labels["mountpoint"]).Percent = round1(s.Value)
	}
	// Filling up: the last seven days say it will be full within the horizon. A failure here keeps
	// what the first query found.
	forecast := fmt.Sprintf(`((%s / -deriv(%s[7d]) / 86400) < %d and deriv(%s[7d]) < 0) and (%s > %d)`,
		avail, avail, diskForecastD, avail, used, diskForecastM)
	if ss, err := b.Query.Vector(ctx, forecast, now); err != nil {
		b.logf("disks forecast", err)
	} else {
		for _, s := range ss {
			if f.hostOut(s.Labels["host"]) {
				continue
			}
			d := add(s.Labels["host"], s.Labels["mountpoint"])
			d.FullInDays = max(int(math.Ceil(s.Value)), 1)
		}
	}
	// Fill the used percent of those only forecast.
	if len(found) > 0 {
		if ss, err := b.Query.Vector(ctx, used, now); err == nil {
			for _, s := range ss {
				if d := found[key{s.Labels["host"], s.Labels["mountpoint"]}]; d != nil && d.Percent == 0 {
					d.Percent = round1(s.Value)
				}
			}
		}
	}
	for _, d := range found {
		c.Disks = append(c.Disks, *d)
	}
	sort.Slice(c.Disks, func(i, j int) bool {
		if c.Disks[i].Percent != c.Disks[j].Percent {
			return c.Disks[i].Percent > c.Disks[j].Percent
		}
		return c.Disks[i].Host+c.Disks[i].Mount < c.Disks[j].Host+c.Disks[j].Mount
	})
	c.Disks = capList(c.Disks)
}

func (b *Builder) backups(ctx context.Context, c *Checkup, f filter, now time.Time) {
	if b.Query == nil {
		return
	}
	expr := fmt.Sprintf(`time() - pve_guest_last_backup_timestamp_seconds > %d`, backupDays*86400)
	ss, err := b.Query.Vector(ctx, expr, now)
	if err != nil {
		b.logf("backups", err)
		return
	}
	for _, s := range ss {
		if f.hostOut(s.Labels["host"]) {
			continue
		}
		c.Backups = append(c.Backups, Backup{Host: s.Labels["host"], ID: s.Labels["id"],
			Last: now.Add(-time.Duration(s.Value * float64(time.Second))).Truncate(time.Second)})
	}
	sort.Slice(c.Backups, func(i, j int) bool { return c.Backups[i].Last.Before(c.Backups[j].Last) })
	c.Backups = capList(c.Backups)
}

func (b *Builder) disabled(ctx context.Context, c *Checkup, f filter) {
	rows, err := b.DB.Read().QueryContext(ctx, `SELECT IFNULL(h.name, ''), c.name FROM checks c
		LEFT JOIN hosts h ON h.id = c.host_id WHERE c.enabled = 0 ORDER BY h.name, c.name`)
	if err != nil {
		b.logf("disabled checks", err)
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d DisabledRow
		if err := rows.Scan(&d.Host, &d.Check); err == nil && !f.hostOut(d.Host) {
			c.Disabled = append(c.Disabled, d)
		}
	}
	c.Disabled = capList(c.Disabled)
}

func (b *Builder) maintenance(ctx context.Context, c *Checkup, f filter, now time.Time) {
	res, err := b.load(ctx)
	if err != nil {
		b.logf("maintenance", err)
		return
	}
	rows, err := b.DB.Read().QueryContext(ctx, `SELECT object, starts_at, note FROM maintenance
		WHERE kind IN ('switch', 'once') AND starts_at IS NOT NULL AND starts_at <= ? AND (ends_at IS NULL OR ends_at > ?)
		ORDER BY starts_at`, db.FormatTime(now.Add(-forgottenDays*24*time.Hour)), db.FormatTime(now))
	if err != nil {
		b.logf("maintenance", err)
		return
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var o, since, note string
		if err := rows.Scan(&o, &since, &note); err != nil {
			continue
		}
		if f.hostOut(res.host(o, "")) {
			continue
		}
		t, err := db.ParseTime(since)
		if err != nil {
			continue
		}
		c.Maintenance = append(c.Maintenance, Forgotten{Object: o, Since: t, Note: note})
	}
	c.Maintenance = capList(c.Maintenance)
}

func (b *Builder) agents(ctx context.Context, c *Checkup, f filter) {
	if b.Agents == nil {
		return
	}
	as, err := b.Agents(ctx)
	if err != nil {
		b.logf("agents", err)
		return
	}
	for _, a := range as {
		if !f.hostOut(a.Host) {
			c.Agents = append(c.Agents, a)
		}
	}
	sortHosts(c.Agents, func(a OldAgent) string { return a.Host })
	c.Agents = capList(c.Agents)
}

func capList[T any](xs []T) []T {
	if len(xs) > maxItems {
		return xs[:maxItems]
	}
	return xs
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
