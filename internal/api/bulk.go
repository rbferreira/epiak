// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/server"
)

// BulkMax is the most objects one bulk request may name (spec 017, FR-001).
const BulkMax = 200

// Skip reasons of a bulk item; the screen translates them.
const (
	skipNotFound      = "not_found"
	skipBadKey        = "bad_key"
	skipBuiltinTarget = "builtin_target"
	skipLocalCheck    = "local_check"
	skipWithHost      = "with_host"
	skipUnchanged     = "unchanged"
)

type bulkRequest struct {
	Action  string   `json:"action"`
	Objects []string `json:"objects"`
	DryRun  bool     `json:"dry_run"`
}

// bulkIncident is an open incident an action closes.
type bulkIncident struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// bulkTakes is everything an action takes with one object, for the confirmation.
type bulkTakes struct {
	Checks     []string       `json:"checks,omitempty"`     // checks a removal takes (a disabled host keeps its checks as they are)
	Dependents []string       `json:"dependents,omitempty"` // hosts and checks that lose the dependency
	Incidents  []bulkIncident `json:"incidents,omitempty"`  // open incidents that close
	Agent      bool           `json:"agent,omitempty"`      // its agent's enrolment goes
	Windows    int            `json:"windows,omitempty"`    // maintenance windows that go
	Knowledge  int            `json:"knowledge,omitempty"`  // knowledge entries that name it (kept)
}

type bulkItem struct {
	Object string    `json:"object"`
	Kind   string    `json:"kind"` // host, check, target
	Name   string    `json:"name"`
	Status string    `json:"status"` // apply, skip
	Reason string    `json:"reason,omitempty" i18n:"code"`
	Takes  bulkTakes `json:"takes"`
}

type bulkResult struct {
	Action  string     `json:"action"`
	DryRun  bool       `json:"dry_run"`
	Applied bool       `json:"applied"`
	Items   []bulkItem `json:"items"`
	Apply   int        `json:"apply"`
	Skip    int        `json:"skip"`
}

// bulkObj is what a key resolved to, read inside the transaction.
type bulkObj struct {
	item    *bulkItem
	id      int64 // host or check id
	name    string
	host    string // check: its host's name
	typ     string // check: its type
	enabled bool
	hostChk bool   // check: it decides its host's state
	owner   string // host: the reader that makes it again if it goes (inventory.Host.Owner)
	hostOff bool   // host: disabled (spec 020)
	checks  []bulkCheck
}

type bulkCheck struct {
	id      int64
	name    string
	typ     string
	enabled bool
	hostChk bool
}

// bulkPost is an audit entry to write once the transaction has committed (the audit log has its
// own connection, which the transaction holds).
type bulkPost struct {
	action, object string
	detail         map[string]any
}

func (a *API) bulk(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in bulkRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	switch in.Action {
	case "disable", "enable", "remove":
	default:
		return server.Errorf(http.StatusBadRequest, "bulk_bad_action", nil)
	}
	if len(in.Objects) == 0 {
		return server.Errorf(http.StatusBadRequest, "bulk_empty", nil)
	}
	if len(in.Objects) > BulkMax {
		return server.Errorf(http.StatusBadRequest, "bulk_too_many", map[string]any{"max": BulkMax})
	}
	if !in.DryRun && in.Action == "disable" {
		for _, key := range in.Objects { // before the change, so no apply closes the incidents without it
			if name, ok := strings.CutPrefix(key, "host:"); ok {
				a.Engine.DisabledBy(name, p.User.Username)
			}
		}
	}
	// The engine takes its own lock and then waits for the write connection, so it is asked before
	// the transaction takes that connection, never inside it.
	open := map[string][]incident.Snapshot{}
	if in.Action == "disable" {
		for _, key := range in.Objects {
			if name, ok := strings.CutPrefix(key, "host:"); ok {
				open[name] = a.Engine.OpenOfHost(name)
			}
		}
	}
	var named []string // who removes them is told to the engine before the change, as the single removals do
	if !in.DryRun && in.Action == "remove" {
		for _, key := range in.Objects {
			if strings.HasPrefix(key, "host:") || strings.HasPrefix(key, "check:") {
				named = append(named, key)
			}
		}
		a.Engine.RemovedBy(named, p.User.Username)
	}
	var res bulkResult
	var posts []bulkPost
	err := a.DB.Write(r.Context(), func(tx *sql.Tx) error {
		var err error
		res, posts, err = a.bulkRun(r.Context(), tx, in, !in.DryRun, open)
		return err
	})
	if err != nil {
		a.Engine.RemovedBy(named, "")
		return err
	}
	for _, i := range res.Items {
		if slices.Contains(named, i.Object) && i.Status != "apply" {
			a.Engine.RemovedBy([]string{i.Object}, "") // skipped: it was not removed by this request
		}
	}
	if !in.DryRun {
		for _, e := range posts {
			a.record(r.Context(), r, p, e.action, e.object, e.detail)
		}
		if in.Action == "remove" {
			if err := a.Windows.Load(r.Context()); err != nil {
				a.Log.ErrorContext(r.Context(), "reloading maintenance windows failed", "err", err)
			}
		}
		if res.Apply > 0 {
			if a.Targets != nil && slices.ContainsFunc(res.Items, func(i bulkItem) bool { return i.Kind == "target" && i.Status == "apply" }) {
				a.reloadCollection(r.Context())
			}
			a.changed(r.Context())
		}
	}
	server.WriteJSON(w, http.StatusOK, res)
	return nil
}

// bulkRun builds the plan inside tx and, when apply is set, carries it out in the same
// transaction. The plan is the same either way: only the writing is left out of a preview, so the
// list the person confirms is what the change does (spec 017, FR-004).
func (a *API) bulkRun(ctx context.Context, tx *sql.Tx, in bulkRequest, apply bool, open map[string][]incident.Snapshot) (bulkResult, []bulkPost, error) {
	res := bulkResult{Action: in.Action, DryRun: !apply, Applied: apply, Items: []bulkItem{}}
	var objs []*bulkObj
	seen := map[string]bool{}
	for _, key := range in.Objects {
		if seen[key] {
			continue
		}
		seen[key] = true
		o, err := a.bulkResolve(ctx, tx, key)
		if err != nil {
			return res, nil, err
		}
		objs = append(objs, o)
	}
	// Phase 1: what can be done to each.
	hostsDone := map[string]bool{}
	for _, o := range objs {
		if o.item.Status == "skip" {
			continue
		}
		if o.item.Kind == "host" {
			a.bulkDecide(in.Action, o)
			if o.item.Status == "apply" {
				hostsDone[o.name] = true
			}
		}
	}
	for _, o := range objs {
		if o.item.Status == "skip" || o.item.Kind == "host" {
			continue
		}
		if o.item.Kind == "check" && o.host != "" && hostsDone[o.host] && in.Action != "enable" {
			// The host's action covers it, except enabling: enabling a host does not switch on
			// the checks that were off on their own.
			o.item.Status, o.item.Reason = "skip", skipWithHost
			continue
		}
		a.bulkDecide(in.Action, o)
	}
	// Phase 2: what each takes with it, read before anything is written.
	gone := map[string]bool{} // keys of what a removal takes, so dependents on them are not listed
	if in.Action == "remove" {
		for _, o := range objs {
			if o.item.Status != "apply" {
				continue
			}
			gone[o.item.Object] = true
			for _, c := range o.checks {
				gone[fmt.Sprintf("check:%d", c.id)] = true
			}
		}
	}
	for _, o := range objs {
		if o.item.Status == "apply" {
			if err := a.bulkTakes(ctx, tx, in.Action, o, gone, open); err != nil {
				return res, nil, err
			}
		}
		res.Items = append(res.Items, *o.item)
		if o.item.Status == "apply" {
			res.Apply++
		} else {
			res.Skip++
		}
	}
	if !apply {
		return res, nil, nil
	}
	var posts []bulkPost
	done := 0
	for _, o := range objs {
		if o.item.Status != "apply" {
			continue
		}
		more, err := a.bulkApply(ctx, tx, in.Action, o)
		if err != nil {
			return res, nil, fmt.Errorf("%s: %w", o.item.Object, err)
		}
		posts = append(posts, more...)
		done++
		if a.bulkStep != nil {
			if err := a.bulkStep(done); err != nil {
				return res, nil, err
			}
		}
	}
	return res, posts, nil
}

// bulkResolve reads one key.
func (a *API) bulkResolve(ctx context.Context, tx *sql.Tx, key string) (*bulkObj, error) {
	o := &bulkObj{item: &bulkItem{Object: key, Status: "apply"}}
	skip := func(reason string) (*bulkObj, error) {
		o.item.Status, o.item.Reason = "skip", reason
		return o, nil
	}
	kind, rest, _ := strings.Cut(key, ":")
	switch kind {
	case "host":
		o.item.Kind, o.item.Name, o.name = "host", rest, rest
		var off bool
		err := tx.QueryRowContext(ctx, `SELECT id, CASE WHEN proxmox_cluster_id IS NOT NULL THEN 'proxmox' WHEN coolify_instance_id IS NOT NULL THEN 'coolify'
			WHEN plugin_id IS NOT NULL THEN 'plugin' ELSE '' END, disabled FROM hosts WHERE name = ?`, rest).Scan(&o.id, &o.owner, &off)
		if errors.Is(err, sql.ErrNoRows) {
			return skip(skipNotFound)
		}
		if err != nil {
			return nil, err
		}
		o.hostOff = off
		rows, err := tx.QueryContext(ctx, `SELECT c.id, c.name, c.type, c.enabled, h.host_check_id = c.id
			FROM checks c JOIN hosts h ON h.id = c.host_id WHERE c.host_id = ? ORDER BY c.name`, o.id)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c bulkCheck
			var hc sql.NullBool
			if err := rows.Scan(&c.id, &c.name, &c.typ, &c.enabled, &hc); err != nil {
				return nil, err
			}
			c.hostChk = hc.Bool
			o.checks = append(o.checks, c)
		}
		return o, rows.Err()
	case "check":
		id, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			o.item.Kind, o.item.Name = "check", key
			return skip(skipBadKey)
		}
		o.item.Kind, o.id = "check", id
		var hc sql.NullBool
		err = tx.QueryRowContext(ctx, `SELECT c.name, IFNULL(h.name, ''), c.type, c.enabled, h.host_check_id = c.id
			FROM checks c LEFT JOIN hosts h ON h.id = c.host_id WHERE c.id = ?`, id).Scan(&o.name, &o.host, &o.typ, &o.enabled, &hc)
		if errors.Is(err, sql.ErrNoRows) {
			o.item.Name = key
			return skip(skipNotFound)
		}
		if err != nil {
			return nil, err
		}
		o.hostChk = hc.Bool
		o.item.Name = o.name
		if o.host != "" {
			o.item.Name = o.host + "/" + o.name
		}
		return o, nil
	case "target":
		o.item.Kind, o.item.Name, o.name = "target", rest, rest
		if rest == collect.BuiltinName {
			return skip(skipBuiltinTarget)
		}
		err := tx.QueryRowContext(ctx, `SELECT enabled FROM targets WHERE name = ?`, rest).Scan(&o.enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return skip(skipNotFound)
		}
		return o, err
	}
	o.item.Kind, o.item.Name = "object", key
	return skip(skipBadKey)
}

// bulkDecide marks what an action cannot do to an object, with the reason.
func (a *API) bulkDecide(action string, o *bulkObj) {
	skip := func(reason string) { o.item.Status, o.item.Reason = "skip", reason }
	want := action == "enable"
	switch {
	case o.item.Kind == "host" && action == "remove":
		if o.owner != "" {
			skip(o.owner + "_owned") // proxmox_owned, coolify_owned, plugin_owned
		}
	case o.item.Kind == "host":
		// Disabling a host is the host's own flag (spec 020), the same as its page sets.
		if o.hostOff == !want {
			skip(skipUnchanged)
		}
	case o.item.Kind == "check" && action == "remove":
		if o.typ == inventory.TypeLocal {
			skip(skipLocalCheck)
		}
	case action != "remove" && o.enabled == want:
		skip(skipUnchanged)
	}
}

// bulkTakes fills what the action takes with the object.
func (a *API) bulkTakes(ctx context.Context, tx *sql.Tx, action string, o *bulkObj, gone map[string]bool, open map[string][]incident.Snapshot) error {
	t := &o.item.Takes
	var roots []string // keys whose open incident closes
	var wkeys []string // keys of maintenance windows and knowledge subjects
	switch o.item.Kind {
	case "host":
		if action == "disable" {
			// Every open incident of the host and of what belongs to it closes, thresholds and
			// its agent's silence included: the engine knows them all.
			for _, inc := range open[o.name] {
				t.Incidents = append(t.Incidents, bulkIncident{ID: inc.ID, Name: inc.RootName})
			}
		}
		for _, c := range o.checks {
			if action == "remove" {
				t.Checks = append(t.Checks, c.name)
				if !c.hostChk {
					roots = append(roots, fmt.Sprintf("check:%d", c.id))
				}
			}
		}
		if action == "remove" {
			roots = append(roots, o.item.Object)
			wkeys = append(wkeys, o.item.Object)
			for _, c := range o.checks {
				wkeys = append(wkeys, fmt.Sprintf("check:%d", c.id))
			}
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE host_id = ?`, o.id).Scan(&n); err != nil {
				return err
			}
			t.Agent = n > 0
			refs := []string{o.name}
			for _, c := range o.checks {
				refs = append(refs, inventory.CheckDepRef(c.id))
			}
			deps, err := a.bulkDependents(ctx, tx, refs, gone)
			if err != nil {
				return err
			}
			t.Dependents = deps
		}
	case "check":
		key := o.item.Object
		if !o.hostChk {
			if action != "enable" {
				roots = append(roots, key)
			}
		}
		if action == "remove" {
			wkeys = append(wkeys, key)
			deps, err := a.bulkDependents(ctx, tx, []string{inventory.CheckDepRef(o.id)}, gone)
			if err != nil {
				return err
			}
			t.Dependents = deps
		}
	case "target":
		if action != "enable" {
			roots = append(roots, "target:"+o.name)
		}
		if action == "remove" {
			wkeys = append(wkeys, "target:"+o.name)
		}
	}
	for _, k := range roots {
		rows, err := tx.QueryContext(ctx, `SELECT id, root_name FROM incidents WHERE state != 'resolved' AND root = ? ORDER BY id`, k)
		if err != nil {
			return err
		}
		for rows.Next() {
			var i bulkIncident
			if err := rows.Scan(&i.ID, &i.Name); err != nil {
				_ = rows.Close()
				return err
			}
			t.Incidents = append(t.Incidents, i)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	if action == "remove" {
		for _, k := range wkeys {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM maintenance WHERE object = ?`, k).Scan(&n); err != nil {
				return err
			}
			t.Windows += n
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT entry_id) FROM knowledge_subjects WHERE subject = ?`, k).Scan(&n); err != nil {
				return err
			}
			t.Knowledge += n
		}
	}
	return nil
}

// bulkDependents names the hosts and checks that depend on any of refs (a host's name, the
// references to its checks, a check's reference) and are not themselves going. Removing a host
// or a check drops those references from what lists them, as the stores do.
func (a *API) bulkDependents(ctx context.Context, tx *sql.Tx, refs []string, gone map[string]bool) ([]string, error) {
	var out []string
	for _, name := range refs {
		more, err := a.bulkDependentsOn(ctx, tx, name, gone)
		if err != nil {
			return nil, err
		}
		for _, n := range more {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// bulkDependentsOn is bulkDependents for one reference.
func (a *API) bulkDependentsOn(ctx context.Context, tx *sql.Tx, name string, gone map[string]bool) ([]string, error) {
	var out []string
	for _, table := range []string{"hosts", "checks"} {
		q := `SELECT id, name, depends_on, '' FROM hosts WHERE depends_on LIKE ? ORDER BY name`
		if table == "checks" {
			q = `SELECT c.id, c.name, c.depends_on, IFNULL(h.name, '') FROM checks c LEFT JOIN hosts h ON h.id = c.host_id
				WHERE c.depends_on LIKE ? ORDER BY c.id`
		}
		rows, err := tx.QueryContext(ctx, q, `%"`+name+`"%`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var n, raw, host string
			if err := rows.Scan(&id, &n, &raw, &host); err != nil {
				_ = rows.Close()
				return nil, err
			}
			var deps []string
			_ = json.Unmarshal([]byte(raw), &deps)
			if !slices.Contains(deps, name) {
				continue
			}
			if table == "hosts" {
				if !gone["host:"+n] {
					out = append(out, n)
				}
			} else if !gone[fmt.Sprintf("check:%d", id)] {
				if host != "" {
					n = host + "/" + n
				}
				out = append(out, n)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// version reads the current version of a row inside the transaction, so an earlier step of the
// same request (a removal bumps its dependents) cannot make a later one stale.
func bulkVersion(ctx context.Context, tx *sql.Tx, query string, args ...any) (int64, error) {
	var v int64
	err := tx.QueryRowContext(ctx, query, args...).Scan(&v)
	return v, err
}

// bulkApply carries out the action on one object and returns the audit entries it owes.
func (a *API) bulkApply(ctx context.Context, tx *sql.Tx, action string, o *bulkObj) ([]bulkPost, error) {
	want := action == "enable"
	bulk := map[string]any{"bulk": true}
	switch o.item.Kind {
	case "host":
		if action == "remove" {
			v, err := bulkVersion(ctx, tx, `SELECT version FROM hosts WHERE id = ?`, o.id)
			if err != nil {
				return nil, err
			}
			removed, err := a.Inventory.DeleteHostTx(ctx, tx, o.name, v)
			if err != nil {
				return nil, err
			}
			posts := []bulkPost{{"host.delete", o.item.Object, bulk}}
			for _, h := range removed.Hosts {
				posts = append(posts, bulkPost{"host.update", "host:" + h, map[string]any{"fields": []string{"depends_on"}, "removed": o.name, "bulk": true}})
			}
			for _, id := range removed.Checks {
				posts = append(posts, bulkPost{"check.update", fmt.Sprintf("check:%d", id), map[string]any{"fields": []string{"depends_on"}, "removed": o.name, "bulk": true}})
			}
			return posts, nil
		}
		if err := a.Inventory.SetDisabledTx(ctx, tx, o.name, !want); err != nil {
			return nil, err
		}
		return []bulkPost{{"host.update", o.item.Object, map[string]any{"fields": []string{"disabled"}, "disabled": !want, "bulk": true}}}, nil
	case "check":
		if action == "remove" {
			v, err := bulkVersion(ctx, tx, `SELECT version FROM checks WHERE id = ?`, o.id)
			if err != nil {
				return nil, err
			}
			if err := a.Inventory.DeleteCheckTx(ctx, tx, o.id, v); err != nil {
				return nil, err
			}
			return []bulkPost{{"check.delete", o.item.Object, bulk}}, nil
		}
		if err := a.bulkSetEnabled(ctx, tx, o.id, want); err != nil {
			return nil, err
		}
		return []bulkPost{{"check.update", o.item.Object, map[string]any{"fields": []string{"enabled"}, "bulk": true}}}, nil
	}
	// A target.
	if a.Targets == nil {
		return nil, errors.New("targets are not available")
	}
	v, err := bulkVersion(ctx, tx, `SELECT version FROM targets WHERE name = ?`, o.name)
	if err != nil {
		return nil, err
	}
	if action == "remove" {
		if err := a.Targets.DeleteTx(ctx, tx, o.name, v); err != nil {
			return nil, err
		}
		return []bulkPost{{"target.delete", "target " + o.name, bulk}}, nil
	}
	t, err := a.Targets.Get(ctx, o.name)
	if err != nil {
		return nil, err
	}
	t.Enabled, t.Version = want, v
	if err := a.Targets.UpdateTx(ctx, tx, t, ""); err != nil {
		return nil, err
	}
	return []bulkPost{{"target.update", "target " + o.name, map[string]any{"fields": []string{"enabled"}, "bulk": true}}}, nil
}

// bulkSetEnabled switches one check on or off through the same store call the single action uses.
func (a *API) bulkSetEnabled(ctx context.Context, tx *sql.Tx, id int64, enabled bool) error {
	c, err := a.Inventory.GetCheck(ctx, id)
	if err != nil {
		return err
	}
	if c.Version, err = bulkVersion(ctx, tx, `SELECT version FROM checks WHERE id = ?`, id); err != nil {
		return err
	}
	c.Enabled = enabled
	return a.Inventory.UpdateCheckTx(ctx, tx, c, "")
}
