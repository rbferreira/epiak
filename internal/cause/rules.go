// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package cause

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/insights"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/query"
)

// The rules' windows, before the opening (research R5). Fixed in this version.
const (
	shutdownWindow   = 15 * time.Minute
	dependencyWindow = 30 * time.Minute
	nearbyWindow     = 10 * time.Minute
	changeWindow     = 60 * time.Minute
	eventWindow      = 60 * time.Minute
	metricBudget     = 1800 * time.Millisecond
)

// Opening is what the rules read of an incident that opened.
type Opening struct {
	ID       int64
	Root     string
	OpenedAt time.Time
}

// Matrixer runs range queries: query.Engine.
type Matrixer interface {
	Matrix(ctx context.Context, qs string, start, end time.Time, step time.Duration) ([]query.Series, error)
}

// Finder finds an incident's candidates.
type Finder struct {
	DB    *db.DB
	Graph func() []inventory.Node
	// Charts returns the charts of a host's package with the host filled, nil for an unknown host.
	Charts func(ctx context.Context, host string) []packages.Chart
	Query  Matrixer // nil: no metric candidates
	Log    *slog.Logger
}

// machineSeats is how many seats the machine's own restarts and OOM kills hold whatever else was found.
const machineSeats = 2

// Find returns the candidates of o in rank order, at most MaxCandidates: the shutdown its machine
// has not come back from, incidents on what the root depends on, the restarts and OOM kills of its
// own machine, incidents nearby, changes, the machine's other events, then metrics. A restart of the machine is the fact that explains most,
// so the cap never cuts it: a host that restarts takes its guests down with it, and their
// incidents alone would fill every seat.
func (f *Finder) Find(ctx context.Context, o Opening) []Candidate {
	g := newGraph(f.Graph())
	seen := map[int64]bool{o.ID: true}
	shut, err := f.shutdown(ctx, g, o)
	f.warn(err, "shutdown")
	deps, err := f.dependencies(ctx, g, o, seen)
	f.warn(err, "dependencies")
	near, err := f.nearby(ctx, g, o, seen)
	f.warn(err, "nearby")
	changes, err := f.changes(ctx, g, o)
	f.warn(err, "changes")
	events, err := f.events(ctx, g, o)
	f.warn(err, "events")
	var machine, other []Candidate
	for _, e := range events {
		if k := e.Params["event"]; (k == "reboot" || k == "oom_kill") && len(machine) < machineSeats {
			machine = append(machine, e)
		} else {
			other = append(other, e)
		}
	}
	if room := MaxCandidates - len(shut) - len(machine); len(deps) > room {
		deps = deps[:room]
	}
	out := slices.Concat(shut, deps, machine, near, changes, other)
	if len(out) < MaxCandidates && f.Query != nil && f.Charts != nil {
		mctx, cancel := context.WithTimeout(ctx, metricBudget)
		out = append(out, f.metrics(mctx, g, o)...)
		cancel()
	}
	if len(out) > MaxCandidates {
		out = out[:MaxCandidates]
	}
	return out
}

func (f *Finder) warn(err error, part string) {
	if err != nil && f.Log != nil {
		f.Log.Warn("probable cause rules failed", "part", part, "err", err)
	}
}

// graph is the dependency graph, with names.
type graph struct {
	nodes    map[string]inventory.Node
	children map[string][]string
}

func newGraph(nodes []inventory.Node) graph {
	g := graph{nodes: map[string]inventory.Node{}, children: map[string][]string{}}
	for _, n := range nodes {
		g.nodes[n.Key] = n
		for _, p := range n.Parents {
			g.children[p] = append(g.children[p], n.Key)
		}
	}
	return g
}

// ancestors returns every ancestor of key with its distance, nearest first.
func (g graph) ancestors(key string) map[string]int {
	dist := map[string]int{}
	queue := []string{key}
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		for _, p := range g.nodes[k].Parents {
			if _, ok := dist[p]; ok || p == key {
				continue
			}
			dist[p] = dist[k] + 1
			queue = append(queue, p)
		}
	}
	return dist
}

// distances returns the distance from key to every object, taking dependencies both ways.
func (g graph) distances(key string) map[string]int {
	dist := map[string]int{key: 0}
	queue := []string{key}
	for len(queue) > 0 {
		k := queue[0]
		queue = queue[1:]
		next := append(slices.Clone(g.nodes[k].Parents), g.children[k]...)
		for _, n := range next {
			if _, ok := dist[n]; ok {
				continue
			}
			dist[n] = dist[k] + 1
			queue = append(queue, n)
		}
	}
	return dist
}

// hostOf is the host an object is, or runs on: "" when none.
func (g graph) hostOf(key string) string {
	if name, ok := strings.CutPrefix(key, "host:"); ok {
		name, _, _ = strings.Cut(name, "/")
		return name
	}
	if _, known := g.nodes[key]; !known {
		// An object the graph no longer has (a container pruned, a host's agent removed since its
		// incident closed) still says where it was in its key: "container:<host>/<name>", "agent:<host>".
		return hostInKey(key)
	}
	anc := g.ancestors(key)
	best, bestD := "", 0
	// On a tie, the host the object belongs to is its host, not one it merely depends on (spec 051).
	own := ""
	if h := g.nodes[key].Host; h != "" {
		own = "host:" + h
		// An object that depends on its own host runs there, whatever else is nearer: a container
		// linked to a Coolify resource is one step from the resource's host (spec 081).
		if _, ok := anc[own]; ok {
			return h
		}
	}
	for k, d := range anc {
		if strings.HasPrefix(k, "host:") && (best == "" || d < bestD || d == bestD && best != own && (k == own || k < best)) {
			best, bestD = k, d
		}
	}
	if best == "" {
		return ""
	}
	return g.hostOf(best)
}

// hostInKey is the host an object's key names, "" when the key does not carry one.
func hostInKey(key string) string {
	host, _ := insights.HostNamed(key, "")
	return host
}

type pastIncident struct {
	id       int64
	root     string
	name     string
	reason   string
	openedAt time.Time
}

// incidentsBetween returns incidents, never merged, opened in [from, to] or still open and opened
// before to when open is true.
func (f *Finder) incidentsBetween(ctx context.Context, from, to time.Time, open bool) ([]pastIncident, error) {
	q := `SELECT id, root, root_name, reason, opened_at FROM incidents WHERE merged_into IS NULL AND opened_at <= ?
		AND (opened_at >= ?`
	if open {
		q += ` OR state != 'resolved'`
	}
	q += `) ORDER BY opened_at DESC, id DESC LIMIT 500`
	rows, err := f.DB.Read().QueryContext(ctx, q, db.FormatTime(to), db.FormatTime(from))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []pastIncident
	for rows.Next() {
		var p pastIncident
		var opened string
		if err := rows.Scan(&p.id, &p.root, &p.name, &p.reason, &opened); err != nil {
			return nil, err
		}
		if p.openedAt, err = db.ParseTime(opened); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func incidentCandidate(kind string, p pastIncident, o Opening) Candidate {
	return Candidate{Kind: kind, At: p.openedAt, Ref: "incident:" + strconv.FormatInt(p.id, 10), Params: map[string]string{
		"name": p.name, "id": strconv.FormatInt(p.id, 10), "reason": p.reason,
		"minutes": strconv.Itoa(minutesBefore(p.openedAt, o.OpenedAt)),
	}}
}

func minutesBefore(at, opening time.Time) int {
	m := int(opening.Sub(at).Round(time.Minute) / time.Minute)
	return max(m, 0)
}

// dependencies are incidents on the root's ancestors, open or opened within the window, nearest
// ancestor first.
func (f *Finder) dependencies(ctx context.Context, g graph, o Opening, seen map[int64]bool) ([]Candidate, error) {
	anc := g.ancestors(o.Root)
	if len(anc) == 0 {
		return nil, nil
	}
	past, err := f.incidentsBetween(ctx, o.OpenedAt.Add(-dependencyWindow), o.OpenedAt, true)
	if err != nil {
		return nil, err
	}
	var hits []pastIncident
	for _, p := range past {
		if _, ok := anc[p.root]; ok && !seen[p.id] {
			hits = append(hits, p)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if anc[hits[i].root] != anc[hits[j].root] {
			return anc[hits[i].root] < anc[hits[j].root]
		}
		return hits[i].openedAt.After(hits[j].openedAt)
	})
	var out []Candidate
	for _, p := range hits {
		seen[p.id] = true
		out = append(out, incidentCandidate(Dependency, p, o))
	}
	return out, nil
}

// related says whether the rules can state a relation between two objects (spec 096, #314): they
// are on the same host; one depends on the other, directly or through a chain; or they depend on a
// common object (a hypervisor, a network path) and one of the two is a host's own object, whose
// failure is what a shared parent explains. Two failures inside two machines that both answer are
// not related by what is under them, and an object with no path to the other is not related at all.
func (g graph) related(a, b string) bool {
	if h := g.hostOf(a); h != "" && h == g.hostOf(b) {
		return true
	}
	ancA, ancB := g.ancestors(a), g.ancestors(b)
	if _, ok := ancA[b]; ok {
		return true
	}
	if _, ok := ancB[a]; ok {
		return true
	}
	if !isHostKey(a) && !isHostKey(b) {
		return false
	}
	for k := range ancA {
		if _, ok := ancB[k]; ok {
			return true
		}
	}
	return false
}

// isHostKey says that key is a host's own object, "host:<name>".
func isHostKey(key string) bool {
	name, ok := strings.CutPrefix(key, "host:")
	return ok && name != "" && !strings.Contains(name, "/")
}

// nearby are other incidents opened shortly before on a related object (see related), nearest in
// the graph first, then latest.
func (f *Finder) nearby(ctx context.Context, g graph, o Opening, seen map[int64]bool) ([]Candidate, error) {
	past, err := f.incidentsBetween(ctx, o.OpenedAt.Add(-nearbyWindow), o.OpenedAt, false)
	if err != nil {
		return nil, err
	}
	dist := g.distances(o.Root)
	far := len(g.nodes) + 1
	d := func(p pastIncident) int {
		if v, ok := dist[p.root]; ok {
			return v
		}
		return far
	}
	var hits []pastIncident
	for _, p := range past {
		if !seen[p.id] && p.root != o.Root && p.openedAt.Before(o.OpenedAt) && g.related(o.Root, p.root) {
			hits = append(hits, p)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if d(hits[i]) != d(hits[j]) {
			return d(hits[i]) < d(hits[j])
		}
		return hits[i].openedAt.After(hits[j].openedAt)
	})
	var out []Candidate
	for _, p := range hits {
		seen[p.id] = true
		out = append(out, incidentCandidate(Nearby, p, o))
	}
	return out, nil
}

// Audit actions that change what is monitored, scoped to an object or server-wide. Logins, reads,
// exports, tests, tokens, users and knowledge never count.
var (
	objectActions = []string{"host.create", "host.update", "check.create", "check.update", "threshold.override",
		"threshold.override_removed", "action.run", "agent.update", "maintenance.delete"}
	globalActions = []string{"settings.update", "threshold.update", "config.import", "proxmox.create", "proxmox.update",
		"proxmox.delete", "target.create", "target.update", "target.delete", "tls.install", "agent.update_all"}
)

// changes are audit entries within the window on the root, its ancestors, the objects beside it on
// its host, or the whole server; latest first.
func (f *Finder) changes(ctx context.Context, g graph, o Opening) ([]Candidate, error) {
	scope := map[string]bool{o.Root: true}
	for k := range g.ancestors(o.Root) {
		scope[k] = true
	}
	if h := g.hostOf(o.Root); h != "" {
		scope["host:"+h] = true
		for _, c := range g.children["host:"+h] {
			scope[c] = true
		}
	}
	actions := append(slices.Clone(objectActions), globalActions...)
	rows, err := f.DB.Read().QueryContext(ctx, `SELECT id, at, actor_name, action, IFNULL(object, '') FROM audit_log
		WHERE at >= ? AND at <= ? AND action IN (`+strings.TrimSuffix(strings.Repeat("?,", len(actions)), ",")+`)
		ORDER BY at DESC, id DESC LIMIT 200`, append([]any{db.FormatTime(o.OpenedAt.Add(-changeWindow)), db.FormatTime(o.OpenedAt)}, toAny(actions)...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Candidate
	for rows.Next() {
		var (
			id                   int64
			at, who, act, object string
		)
		if err := rows.Scan(&id, &at, &who, &act, &object); err != nil {
			return nil, err
		}
		if slices.Contains(objectActions, act) && !scope[object] && !scope[hostKey(object)] {
			continue
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return nil, err
		}
		name := object
		if n, ok := g.nodes[object]; ok && n.Name != "" {
			name = n.Name
		} else if h, ok := strings.CutPrefix(object, "host:"); ok {
			name = h
		}
		out = append(out, Candidate{Kind: Change, At: t, Ref: "audit:" + strconv.FormatInt(id, 10), Params: map[string]string{
			"who": who, "action": act, "object": name, "minutes": strconv.Itoa(minutesBefore(t, o.OpenedAt)),
		}})
	}
	return out, rows.Err()
}

// shutdown finds a shutdown event reported by the host's own agent shortly before the incident
// opened (spec 116, FR-016). Unlike the rules that correlate nearby failures or changes, this is
// the host's own word, so it ranks first.
func (f *Finder) shutdown(ctx context.Context, g graph, o Opening) ([]Candidate, error) {
	host := g.hostOf(o.Root)
	if host == "" {
		if n, ok := g.nodes[o.Root]; ok {
			host = n.Host
		}
	}
	if host == "" {
		return nil, nil
	}
	rows, err := f.DB.Read().QueryContext(ctx, `SELECT e.id, e.at, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? AND e.kind = ? AND e.at >= ? AND e.at <= ?
		  AND NOT EXISTS (SELECT 1 FROM host_events r WHERE r.host_id = e.host_id AND r.kind = ? AND r.at > e.at AND r.at <= ?)
		ORDER BY e.at DESC, e.id DESC LIMIT 1`,
		host, agentproto.EventShutdown, db.FormatTime(o.OpenedAt.Add(-shutdownWindow)), db.FormatTime(o.OpenedAt),
		agentproto.EventReboot, db.FormatTime(o.OpenedAt)) // a machine that started again since is back: its shutdown is not why
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Candidate
	for rows.Next() {
		var id int64
		var at, detail string
		if err := rows.Scan(&id, &at, &detail); err != nil {
			return nil, err
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return nil, err
		}
		var d map[string]string
		_ = json.Unmarshal([]byte(detail), &d)
		p := map[string]string{
			"host":    host,
			"event":   agentproto.EventShutdown,
			"kind":    agentproto.LeaveKind(d["kind"]),
			"minutes": strconv.Itoa(minutesBefore(t, o.OpenedAt)),
		}
		out = append(out, Candidate{Kind: Event, At: t, Ref: "host_event:" + host + "/" + strconv.FormatInt(id, 10), Params: p})
	}
	return out, rows.Err()
}

// hostEvents are the reboots, OOM kills, kernel faults, ports opened or closed and firewall changes of the machine
// the root runs on in the hour before the incident opened, latest first (spec 087), and what its
// containers did (spec 081, FR-026): for an incident of a container, only that container's. Only the
// fixed facts of an event go into a candidate; its words are the reader's.
func (f *Finder) events(ctx context.Context, g graph, o Opening) ([]Candidate, error) {
	host := g.hostOf(o.Root)
	if host == "" {
		return nil, nil
	}
	own := g.containerOf(o.Root)
	// Another container's events are left out before the limit, not after it: on a busy host they
	// would fill the ten rows and hide this container's own.
	rows, err := f.DB.Read().QueryContext(ctx, `SELECT e.id, e.at, e.kind, e.detail FROM host_events e JOIN hosts h ON h.id = e.host_id
		WHERE h.name = ? AND e.kind IN ('reboot', 'oom_kill', 'kernel_fault', 'container_image_changed', 'container_exited', 'container_oom_kill',
			'container_vanished', 'port_opened', 'port_closed', 'firewall_disabled', 'firewall_enabled', 'firewall_weakened',
			'firewall_changed') AND e.at >= ? AND e.at <= ?
			AND (? = '' OR IFNULL(json_extract(e.detail, '$.container'), '') IN ('', ?))
		ORDER BY e.at DESC, e.id DESC LIMIT 10`,
		host, db.FormatTime(o.OpenedAt.Add(-eventWindow)), db.FormatTime(o.OpenedAt), own, own)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Candidate
	for rows.Next() {
		var id int64
		var at, kind, detail string
		if err := rows.Scan(&id, &at, &kind, &detail); err != nil {
			return nil, err
		}
		t, err := db.ParseTime(at)
		if err != nil {
			return nil, err
		}
		var d map[string]string
		_ = json.Unmarshal([]byte(detail), &d)
		if own != "" && d["container"] != "" && d["container"] != own {
			continue // another container's doing is not this one's cause
		}
		p := map[string]string{"host": host, "event": kind, "shutdown": d["shutdown"], "process": d["process"],
			"minutes": strconv.Itoa(minutesBefore(t, o.OpenedAt))}
		if c := d["container"]; c != "" {
			p["container"] = c
		}
		if kind == "kernel_fault" { // what the kernel's log said of it (spec 120)
			p["flag"], p["where"], p["func"], p["msg"], p["release"] = d["flag"], d["where"], d["func"], d["msg"], d["release"]
		}
		if d["port"] != "" { // a port opened or closed (spec 087, part 2)
			p["proto"], p["port"] = d["proto"], d["port"]
		}
		out = append(out, Candidate{Kind: Event, At: t, Ref: "host_event:" + host + "/" + strconv.FormatInt(id, 10), Params: p})
	}
	return out, rows.Err()
}

// containerOf is the container an object is, or measures (a container rule's series is held by
// its container object): its name, "" when none.
func (g graph) containerOf(key string) string {
	for _, k := range append([]string{key}, g.nodes[key].Parents...) {
		if rest, ok := strings.CutPrefix(k, "container:"); ok {
			_, name, _ := strings.Cut(rest, "/")
			return name
		}
	}
	return ""
}

func hostKey(object string) string {
	if h, ok := strings.CutPrefix(object, "host:"); ok {
		h, _, _ = strings.Cut(h, "/")
		return "host:" + h
	}
	return ""
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// HostOf is the host an object is, or runs on, in the dependency graph: "" when none.
func HostOf(nodes []inventory.Node, key string) string { return newGraph(nodes).hostOf(key) }
