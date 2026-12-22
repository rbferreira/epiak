// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/db"
)

// objects resolves a root key to its host, the host's labels, and whether the object still
// exists (research R7). It reads the inventory tables as they are now.
type objects struct {
	hosts      map[string]map[string]string // host name → labels
	checks     map[string]string            // check id → host name ("" when standalone)
	targets    map[string]string            // target name → host name
	thresholds map[string]bool              // threshold id
}

func loadObjects(ctx context.Context, d *db.DB) (*objects, error) {
	o := &objects{hosts: map[string]map[string]string{}, checks: map[string]string{}, targets: map[string]string{},
		thresholds: map[string]bool{}}
	rows, err := d.Read().QueryContext(ctx, `SELECT name, labels FROM hosts`)
	if err != nil {
		return nil, fmt.Errorf("insights: hosts: %w", err)
	}
	for rows.Next() {
		var name, labels string
		if err := rows.Scan(&name, &labels); err != nil {
			_ = rows.Close()
			return nil, err
		}
		m := map[string]string{}
		_ = json.Unmarshal([]byte(labels), &m)
		o.hosts[name] = m
	}
	_ = rows.Close()
	for _, q := range []struct {
		sql string
		to  map[string]string
	}{
		{`SELECT CAST(c.id AS TEXT), IFNULL(h.name, '') FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`, o.checks},
		{`SELECT t.name, IFNULL(h.name, '') FROM targets t LEFT JOIN hosts h ON h.id = t.host_id`, o.targets},
		{`SELECT CAST(id AS TEXT), '' FROM thresholds UNION ALL SELECT 'r' || id, '' FROM alert_rules`, nil},
	} {
		rows, err := d.Read().QueryContext(ctx, q.sql)
		if err != nil {
			return nil, fmt.Errorf("insights: inventory: %w", err)
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if q.to == nil {
				o.thresholds[k] = true
			} else {
				q.to[k] = v
			}
		}
		_ = rows.Close()
	}
	return o, nil
}

// resolve returns the host of a root key (empty when it has none) and whether the object exists.
// name is the incident's display name: a threshold series names its host as its second part
// (thresholds.displayName), the only place a past series' host is kept.
func (o *objects) resolve(key, name string) (host string, exists bool) {
	kind, id, _ := strings.Cut(key, ":")
	base, _, _ := strings.Cut(id, "/") // a notice or micro-outages object follows its check
	switch kind {
	case "host", "agent":
		_, ok := o.hosts[base]
		return base, ok
	case "check":
		h, ok := o.checks[base]
		return h, ok
	case "target":
		h, ok := o.targets[id]
		return h, ok
	case "threshold":
		parts := strings.Split(name, " · ")
		if len(parts) > 1 {
			if _, ok := o.hosts[parts[1]]; ok {
				host = parts[1]
			}
		}
		if host == "" {
			host = o.named(key, name)
		}
		_, err := strconv.ParseInt(strings.TrimPrefix(base, "r"), 10, 64)
		return host, err == nil && o.thresholds[base]
	}
	return o.named(key, name), true // Epiak's own objects, and kinds this package does not know, are never "removed"
}

// named is the host an object names itself (HostNamed), a coded name's only when that host exists.
func (o *objects) named(key, name string) string {
	h, coded := HostNamed(key, name)
	if _, ok := o.hosts[h]; coded && !ok {
		return ""
	}
	return h
}

// labels returns the labels of a root key's host; nil when it has none.
func (o *objects) labels(key, name string) map[string]string {
	h, _ := o.resolve(key, name)
	if h == "" {
		return nil
	}
	return o.hosts[h]
}
