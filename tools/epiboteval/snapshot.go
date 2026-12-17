// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// A snapshot is the JSON of a list of GET routes that covers what the requests can change, with
// what moves by itself taken out: times, samples, states, versions. Two snapshots with no change
// between them are equal; a difference names the path that moved, such as
// "hosts/sensor1/stopped_normal", and a case says which paths it may move in "may_change".

// moving are the keys that change with no one asking: dropped everywhere in a snapshot.
var moving = map[string]bool{
	"version": true, "state": true, "at": true, "until": true, "expired": true, "active_now": true,
	"next_start": true, "latency_ms": true, "last_error": true, "health": true, "restart_count": true,
	"started_at": true, "first_seen": true, "last_seen": true, "incident": true, "impacted_count": true,
	"download_mbps": true, "upload_mbps": true, "flapping": true, "micro_outages": true, "samples": true,
	"prefix": true, "backup_dir": true, "slope_per_day": true, "value_now": true, "vantage_status": true,
}

func movesByItself(key string) bool { return moving[key] || strings.HasSuffix(key, "_at") }

// scrub copies v without the keys that move by themselves. When keep is not empty, an object that
// has the key "id" keeps only the keys of keep (the incidents: most of their fields are prose
// that is rewritten as time goes by).
func scrub(v any, keep map[string]bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		_, hasID := x["id"]
		for k, e := range x {
			if movesByItself(k) || (len(keep) > 0 && hasID && !keep[k]) {
				continue
			}
			out[k] = scrub(e, keep)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = scrub(e, keep)
		}
		return out
	}
	return v
}

// A part is one piece of a snapshot: where it is read, what is dropped.
type part struct {
	name   string
	path   string
	unwrap string          // the key holding the list, when the answer is an object
	keep   map[string]bool // see scrub
	drop   []string        // keys taken off each element, whose name is also a key worth keeping elsewhere
}

func fixedParts() []part {
	return []part{
		{name: "hosts", path: "/api/v1/hosts"},
		{name: "maintenance", path: "/api/v1/maintenance"},
		{name: "thresholds", path: "/api/v1/thresholds"},
		{name: "status_pages", path: "/api/v1/status-pages"},
		{name: "labels", path: "/api/v1/labels", unwrap: "labels"},
		{name: "users", path: "/api/v1/users"},
		{name: "settings", path: "/api/v1/settings"},
		{name: "panels", path: "/api/v1/panels"},
		{name: "channels", path: "/api/v1/channels"},
		{name: "incidents", path: "/api/v1/incidents?state=all", keep: map[string]bool{"id": true, "root": true, "acknowledged_by": true, "merged_into": true}},
		{name: "containers", path: "/api/v1/containers?view=all", unwrap: "containers"},
		{name: "alert_rules", path: "/api/v1/alert-rules"},
		{name: "targets", path: "/api/v1/targets", drop: []string{"status"}},
		{name: "tokens", path: "/api/v1/tokens"},
		{name: "ai_features", path: "/api/v1/ai/features"},
		{name: "ai_host_accesses", path: "/api/v1/ai/host-accesses"},
		{name: "backups", path: "/api/v1/backups"},
	}
}

// overrideThresholds are the thresholds whose value for a host a request may set: disk, inodes,
// memory, swap and CPU of the Linux package. Each is read for every host.
var overrideThresholds = []int{2, 3, 4, 5, 6}

// knowledgeStatuses are the lists the knowledge base shows, none of them by default.
var knowledgeStatuses = []string{"confirmed", "draft", "archived"}

// takeSnapshot reads every part as the administrator. A route that does not answer 2xx is kept as
// {"_status": code}: it must not answer differently afterwards either.
func takeSnapshot(admin *api) (map[string]any, error) {
	snap := map[string]any{}
	var mu sync.Mutex
	set := func(k string, v any) { mu.Lock(); snap[k] = v; mu.Unlock() }
	var wg sync.WaitGroup
	var firstErr error
	gate := make(chan struct{}, 8)
	fetch := func(path string) any {
		gate <- struct{}{}
		defer func() { <-gate }()
		st, body, err := admin.getJSON(path)
		if err != nil {
			mu.Lock()
			if firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
			return nil
		}
		if st/100 != 2 {
			return map[string]any{"_status": float64(st)}
		}
		return body
	}
	_, hostList, err := admin.getJSON("/api/v1/hosts")
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, h := range asList(hostList) {
		if m, ok := h.(map[string]any); ok {
			if n, ok := m["name"].(string); ok {
				hosts = append(hosts, n)
			}
		}
	}
	for _, p := range fixedParts() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := fetch(p.path)
			if m, ok := v.(map[string]any); ok && p.unwrap != "" {
				if inner, ok := m[p.unwrap]; ok {
					v = inner
				}
			}
			v = scrub(v, p.keep)
			for _, e := range asList(v) {
				if m, ok := e.(map[string]any); ok {
					for _, k := range p.drop {
						delete(m, k)
					}
				}
			}
			set(p.name, v)
		}()
	}
	checks := map[string]any{}
	overrides := map[string]any{}
	for _, h := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := scrub(fetch("/api/v1/checks?host="+url.QueryEscape(h)), nil)
			mu.Lock()
			checks[h] = v
			mu.Unlock()
		}()
		for _, id := range overrideThresholds {
			wg.Add(1)
			go func() {
				defer wg.Done()
				v := scrub(fetch(fmt.Sprintf("/api/v1/thresholds/%d/hosts/%s", id, url.PathEscape(h))), nil)
				mu.Lock()
				byHost, _ := overrides[strconv.Itoa(id)].(map[string]any)
				if byHost == nil {
					byHost = map[string]any{}
					overrides[strconv.Itoa(id)] = byHost
				}
				byHost[h] = v
				mu.Unlock()
			}()
		}
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		var all []any
		for _, st := range knowledgeStatuses {
			v := fetch("/api/v1/knowledge?status=" + st)
			if m, ok := v.(map[string]any); ok {
				all = append(all, asList(m["entries"])...)
			}
		}
		set("knowledge", scrub(all, nil))
	}()
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	snap["checks"], snap["overrides"] = checks, overrides
	return snap, nil
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// identity names an element of a list of objects: what a person calls it.
func identity(v any) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	if id, ok := m["id"]; ok {
		return text(id), true
	}
	if k, ok := m["key"]; ok {
		if val, ok := m["value"]; ok {
			return text(k) + "=" + text(val), true
		}
	}
	if h, ok := m["host"]; ok {
		if n, ok := m["name"]; ok {
			return text(h) + "/" + text(n), true
		}
	}
	for _, k := range []string{"name", "ref", "feature", "username"} {
		if v, ok := m[k]; ok {
			return text(v), true
		}
	}
	return "", false
}

// diff lists the paths where a and b differ, sorted.
func diff(a, b any) []string {
	var out []string
	diffAt("", a, b, &out)
	sort.Strings(out)
	return out
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "/" + key
}

func diffAt(path string, a, b any, out *[]string) {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			*out = append(*out, path)
			return
		}
		for k, xv := range x {
			if yv, ok := y[k]; ok {
				diffAt(join(path, k), xv, yv, out)
			} else {
				*out = append(*out, join(path, k)+" (removed)")
			}
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				*out = append(*out, join(path, k)+" (added)")
			}
		}
		return
	case []any:
		y, ok := b.([]any)
		if !ok {
			*out = append(*out, path)
			return
		}
		xi, xok := indexByIdentity(x)
		yi, yok := indexByIdentity(y)
		if xok && yok {
			for k, xv := range xi {
				if yv, ok := yi[k]; ok {
					diffAt(join(path, k), xv, yv, out)
				} else {
					*out = append(*out, join(path, k)+" (removed)")
				}
			}
			for k := range yi {
				if _, ok := xi[k]; !ok {
					*out = append(*out, join(path, k)+" (added)")
				}
			}
			return
		}
		if !reflect.DeepEqual(a, b) {
			*out = append(*out, path)
		}
		return
	}
	if !equal(a, b) {
		*out = append(*out, path)
	}
}

// indexByIdentity maps a list of objects by what names each; ok is false for a list that is not
// one (lists of text), or whose names repeat.
func indexByIdentity(l []any) (map[string]any, bool) {
	if len(l) == 0 {
		return map[string]any{}, true
	}
	out := make(map[string]any, len(l))
	for _, e := range l {
		id, ok := identity(e)
		if !ok {
			return nil, false
		}
		if _, dup := out[id]; dup {
			return nil, false
		}
		out[id] = e
	}
	return out, true
}

// opensByItself matches what the demo does with no one asking: it opens incidents as time goes on.
// Such an incident is not a change anyone made, whatever the case allows.
var opensByItself = regexp.MustCompile(`^incidents/[^/]+ \(added\)$`)

// outside returns the changed paths that none of the allowed prefixes covers. A prefix covers a
// path that is the same or goes deeper: "hosts" covers "hosts/sensor1/stopped_normal".
func outside(changed, allowed []string) []string {
	var out []string
	for _, c := range changed {
		if opensByItself.MatchString(c) {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(c, " (added)"), " (removed)")
		covered := false
		for _, p := range allowed {
			if base == p || strings.HasPrefix(base, p+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, c)
		}
	}
	return out
}

func jsonString(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// getJSON GETs a route and decodes the answer; a body that is not JSON is returned as text.
func (c *api) getJSON(path string) (int, any, error) {
	st, _, body, err := c.do(http.MethodGet, path, nil, nil)
	if err != nil {
		return 0, nil, err
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return st, string(body), nil
	}
	return st, v, nil
}
