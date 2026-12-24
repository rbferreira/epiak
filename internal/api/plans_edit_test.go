// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/plans"
	"github.com/rbferreira/epiak/internal/thresholds"
)

// TestEveryEditChangesOnlyWhatItSays runs every action that edits something through a plan that
// changes one field, and reads the object before and after: that field changed and nothing else did.
// An agent gives only what the person asked for, and some routes take the whole object: a status page
// was refused for the name nobody mentioned, and a limit's own duration would have gone unsaid. An
// edit that is not below fails the test, so a new one comes with its line.
func TestEveryEditChangesOnlyWhatItSays(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.agent.turn(true, nil)
	me := e.planPersonOfClient(a)
	again := func() {
		e.expect(a.do("POST", "/auth/reauth", map[string]any{"password": newPassword}), 200, "")
	}
	again()
	make1 := func(path string, body map[string]any) any {
		t.Helper()
		r := a.do("POST", path, body)
		if r.status != 201 && r.status != 200 {
			t.Fatalf("POST %s: %d %s", path, r.status, r.raw)
		}
		return r.body["id"]
	}
	enableAI(t, e, a, "agent")
	make1("/hosts", map[string]any{"name": "web1", "address": "192.0.2.10", "labels": map[string]string{"role": "web"}})
	make1("/hosts", map[string]any{"name": "nas1", "address": "192.0.2.11"})
	check := make1("/checks", map[string]any{"host": "web1", "name": "site", "type": "http", "interval_s": 60, "severity": "critical",
		"params": map[string]any{"url": "https://web1.example.com/"}})
	rule := make1("/alert-rules", map[string]any{"name": "load", "expr": "node_load1 > 8", "for_s": 120, "severity": "medium", "labels": map[string]string{"team": "core"}})
	channel := make1("/channels", map[string]any{"name": "hooks", "kind": "webhook", "url": "https://hooks.example.com/a"})
	window := make1("/maintenance", map[string]any{"object": "host:nas1", "kind": "once", "note": "disk",
		"starts_at": e.clock.Now().Format(time.RFC3339), "ends_at": e.clock.Now().Add(time.Hour).Format(time.RFC3339)})
	mem := make1("/me/charts", map[string]any{"title": "memory", "kind": "host", "host": "web1", "chart": "memory", "period": "24h"})
	make1("/me/charts", map[string]any{"title": "cpu", "kind": "host", "host": "web1", "chart": "cpu", "period": "24h"})
	view := make1("/me/views", map[string]any{"name": "prod", "search": "web", "label": "role=web"})
	panel := make1("/panels", map[string]any{"name": "wall", "content": "charts_alerts"})
	make1(fmt.Sprintf("/panels/%v/charts", panel), map[string]any{"charts": []any{map[string]any{"title": "a", "kind": "host", "host": "web1", "chart": "memory", "period": "24h"}}})
	make1(fmt.Sprintf("/panels/%v/charts", panel), map[string]any{"charts": []any{map[string]any{"title": "b", "kind": "host", "host": "web1", "chart": "cpu", "period": "24h"}}})
	page := make1("/status-pages", map[string]any{"name": "Services", "open": true, "entries": []any{
		map[string]any{"kind": "host", "ref": "web1", "display_name": "Website"}, map[string]any{"kind": "check", "ref": fmt.Sprint(check), "display_name": "Site"}}})
	user := make1("/users", map[string]any{"username": "olga", "password": newPassword, "role": "viewer", "language": "pt-BR"})
	entry := make1("/knowledge", map[string]any{"type": "resolution", "title": "nas down", "subjects": []string{"host:nas1"}, "fields": map[string]string{"symptom": "no ping", "fix": "reboot"}})
	note := make1("/agent/notes", map[string]any{"subject": "host:nas1", "kind": "fact", "text": "nas1 holds the backups"})
	lan := make1("/discovery/ranges", map[string]any{"name": "lab", "cidr": "192.0.2.0/30"})
	excluded := make1("/discovery/exclusions", map[string]any{"entry": "192.0.2.7", "note": "printer"})
	found := make1("/discovery/rules", map[string]any{"name": "ssh", "ports": []int{22}, "labels": map[string]string{"via": "ssh"}, "range_id": lan})
	if err := e.api.Thresholds.Define(context.Background(), thresholds.Definition{Package: "linux", Name: "filesystem_used", Severity: "high", Value: 90, ForS: 300, Expr: "node_filesystem_used_percent", Op: ">", Unit: "percent"}); err != nil {
		t.Fatal(err)
	}
	limit := a.do("GET", "/thresholds", nil).list[0].(map[string]any)["id"]
	e.expect(a.do("PUT", fmt.Sprintf("/thresholds/%v/hosts/web1", limit), map[string]any{"value": 91, "for_s": 777, "severity": "critical"}, "If-Match", "0"), 200, "")
	if err := e.api.Services.Save(context.Background(), "nas1", &agentproto.ServiceReport{Version: agentproto.ServiceReportVersion,
		Services: []agentproto.Service{{Unit: "backup.service", State: "failed"}}}); err != nil {
		t.Fatal(err)
	}
	order := func(path string) []any { // the charts there, the other way round
		var ids []any
		r := a.do("GET", path, nil)
		list := r.list
		if list == nil {
			list, _ = r.body["charts"].([]any)
		}
		for _, x := range list {
			ids = append(ids, x.(map[string]any)["id"])
		}
		slices.Reverse(ids)
		return ids
	}

	type edit struct {
		args  map[string]any // the object, by the path's names, and the one field
		field string
		moves []string // what else follows from it
		skip  string
	}
	edits := map[string]edit{
		"PATCH /agent/notes/{id}":          {args: map[string]any{"id": note, "text": "nas1 holds every backup"}, field: "text", moves: []string{"confirmed_at", "person_at"}},
		"PATCH /alert-rules/{id}":          {args: map[string]any{"id": rule, "severity": "high"}, field: "severity"},
		"PATCH /channels/{id}":             {args: map[string]any{"id": channel, "enabled": false}, field: "enabled"},
		"PATCH /checks/{id}":               {args: map[string]any{"id": check, "interval_s": 120.0}, field: "interval_s"},
		"PATCH /discovery/exclusions/{id}": {args: map[string]any{"id": excluded, "note": "the old printer"}, field: "note"},
		"PATCH /discovery/ranges/{id}":     {args: map[string]any{"id": lan, "name": "bench"}, field: "name"},
		"PATCH /discovery/rules/{id}":      {args: map[string]any{"id": found, "name": "sshd"}, field: "name"},
		"PATCH /hosts/{name}":              {args: map[string]any{"name": "web1", "address": "192.0.2.12"}, field: "address"},
		"PATCH /maintenance/{id}":          {args: map[string]any{"id": window, "note": "two disks"}, field: "note"},
		"PATCH /me/charts/{id}":            {args: map[string]any{"id": mem, "title": "RAM"}, field: "title"},
		"PATCH /me/views/{id}":             {args: map[string]any{"id": view, "name": "production"}, field: "name"},
		"PATCH /panels/{id}":               {args: map[string]any{"id": panel, "content": "charts"}, field: "content"},
		"PATCH /settings":                  {args: map[string]any{"query_timeout_s": 31.0}, field: "query_timeout_s"},
		"PATCH /status-pages/{id}":         {args: map[string]any{"id": page, "name": "Our services"}, field: "name"},
		"PATCH /targets/{name}":            {skip: "needs a collector, which this server has not; every field but the secret is a pointer"},
		"PATCH /thresholds/{id}":           {args: map[string]any{"id": limit, "for_s": 333.0}, field: "for_s", moves: []string{"changed", "modified"}},
		"PATCH /users/{id}":                {args: map[string]any{"id": user, "role": "operator"}, field: "role"},
		"PUT /ai/cap":                      {args: map[string]any{"monthly_tokens": 5000.0}, field: "monthly_tokens", moves: []string{"state"}},
		"PUT /ai/features/{feature}":       {args: map[string]any{"feature": "agent", "model": "other-1"}, field: "model"},
		"PUT /ai/host-access":              {args: map[string]any{"enabled": true}, field: "enabled"},
		"PUT /ai/provider":                 {args: map[string]any{"model": "fake-2"}, field: "model"},
		"PUT /knowledge/{id}":              {args: map[string]any{"id": entry, "title": "the NAS is down"}, field: "title"},
		"PUT /label-colors":                {args: map[string]any{"key": "role", "value": "web", "color": "teal"}},
		"PUT /me/charts/order":             {args: map[string]any{"ids": order("/me/charts")}},
		"PUT /panels/{id}/charts/order":    {args: map[string]any{"id": panel, "ids": order(fmt.Sprintf("/panels/%v/charts", panel))}},
		"PUT /routing": {args: map[string]any{"schedules": []any{map[string]any{"name": "weekly", "timezone": "America/Sao_Paulo", "weekday": 1.0, "handover": "09:00", "starts_on": "2026-12-14",
			"members": []any{map[string]any{"user": "olga", "channels": []any{"hooks"}}}}}}, field: "schedules", moves: []string{"on_call"}},
		"PUT /settings/agent-learning":                    {args: map[string]any{"hour": 5.0}, field: "hour"},
		"PUT /settings/discovery":                         {args: map[string]any{"pace": "quiet"}, field: "pace", moves: []string{"wait_s", "rate"}},
		"PUT /settings/two-factor":                        {skip: "needs the administrator's own second factor first; it is one field"},
		"PUT /thresholds/{id}/hosts/{name}":               {args: map[string]any{"id": limit, "name": "web1", "value": 95.0}, field: "value"},
		"PUT /settings/health-report":                     {skip: "its two parts are objects: the next test"},
		"PUT /settings/backup-offsite":                    {skip: "its place is proved by a connection, and its key is typed"},
		"PUT /settings/backup-password":                   {skip: "it is only a password"},
		"PUT /incidents/{id}/watch":                       {skip: "it makes a watch; nothing is read first"},
		"PUT /ai/host-accesses/{id}":                      {skip: "its private key is typed, and it is proved by a connection"},
		"PATCH /coolify/instances/{name}":                 {skip: "made only with a server that answers; every field but the token is a pointer"},
		"PATCH /proxmox/clusters/{name}":                  {skip: "made only with a server that answers; every field but the token is a pointer"},
		"PATCH /plugins/{name}":                           {skip: "needs a plugin installed; every field but the settings is a pointer"},
		"PATCH /discovery/devices/{id}":                   {skip: "needs a scan; every field is a pointer"},
		"PATCH /hosts/{name}/containers/{container}":      {skip: "needs an agent's report; its one field is a pointer"},
		"PUT /hosts/{name}/ports/{proto}/{port}/accepted": {skip: "needs an agent's report; its one field is a pointer"},
		"PUT /hosts/{name}/services/{unit}/watched":       {args: map[string]any{"name": "nas1", "unit": "backup.service", "watched": false}, field: "watched"},
	}
	object := func(act actions.Action, args map[string]any) map[string]any {
		t.Helper()
		rd, ok := act.Reading()
		if !ok {
			return nil
		}
		_, path, _ := strings.Cut(rd.Get, " ")
		for k, v := range args {
			path = strings.ReplaceAll(path, "{"+k+"}", fmt.Sprint(v))
		}
		r := a.do("GET", path, nil)
		e.expect(r, 200, "")
		if rd.By == "" {
			return r.body
		}
		names := act.Args()
		lists := [][]any{r.list}
		for _, v := range r.body {
			if l, ok := v.([]any); ok {
				lists = append(lists, l)
			}
		}
		for _, l := range lists {
			for _, x := range l {
				if m, ok := x.(map[string]any); ok && fmt.Sprint(m[rd.By]) == fmt.Sprint(args[names[len(names)-1]]) {
					return m
				}
			}
		}
		t.Fatalf("%s: no object %v", act.Name, args)
		return nil
	}
	for _, act := range actions.All() {
		if act.Risk == actions.Read || act.Method() != "PATCH" && act.Method() != "PUT" {
			continue
		}
		c, ok := edits[act.Name]
		if !ok {
			t.Errorf("%s edits something and is not in this test", act.Name)
			continue
		}
		if c.skip != "" {
			continue
		}
		t.Run(strings.ReplaceAll(act.Name, "/", "_"), func(t *testing.T) {
			again()
			before := object(act, c.args)
			pl, err := e.api.Plans.Build(context.Background(), me, 0, plans.Ask{Action: act.Name, Args: maps.Clone(c.args), Agent: "Epibot"})
			if err != nil {
				t.Fatal(err)
			}
			if c.field != "" && (len(pl.Items[0].Changes) != 1 || pl.Items[0].Changes[0].Field != c.field) {
				t.Errorf("the card says %+v", pl.Items[0].Changes)
			}
			ctx := withRunOrigin(context.Background(), runOrigin{reauthUntil: e.clock.Now().Add(5 * time.Minute)})
			if act.Risk == actions.Own {
				err = e.api.Plans.Start(ctx, me, pl.ID)
			} else {
				err = e.api.Plans.Decide(ctx, me, plans.Interface, pl.ID, plans.Decision{Approve: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			if done := e.waitPlan(me, pl.ID); done.Items[0].State != plans.Done {
				t.Fatalf("%s %+v", done.Items[0].State, done.Items[0].Detail)
			}
			after := object(act, c.args)
			if c.field == "" {
				return
			}
			if !reflect.DeepEqual(after[c.field], c.args[c.field]) {
				t.Errorf("%s is %v", c.field, after[c.field])
			}
			for k, was := range before {
				if k == c.field || k == "version" || k == "updated_at" || k == "updated_by" || slices.Contains(c.moves, k) {
					continue
				}
				if !reflect.DeepEqual(was, after[k]) {
					t.Errorf("%s was %v and is %v: nobody asked for that", k, was, after[k])
				}
			}
		})
	}
}

// FR-007: a person's own things change without asking, and can be put back for an hour, once.
func TestUndoPutsBackAPersonsOwnThings(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.agent.turn(true, nil)
	me := e.planPersonOfClient(a)
	conv := e.conversationOf(a)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.10"}), 201, "")
	views := func() string {
		var out []string
		for _, v := range a.do("GET", "/me/views", nil).list {
			m := v.(map[string]any)
			out = append(out, fmt.Sprintf("%v|%v|%v", m["name"], m["search"], m["label"]))
		}
		return strings.Join(out, " ")
	}
	run := func(action string, args map[string]any) int64 {
		t.Helper()
		pl := e.build(me, conv, plans.Ask{Action: action, Args: args})
		if err := e.api.Plans.Start(context.Background(), me, pl.ID); err != nil {
			t.Fatal(err)
		}
		if got := e.waitPlan(me, pl.ID); got.Items[0].State != plans.Done {
			t.Fatalf("%s: %s %+v", action, got.Items[0].State, got.Items[0].Detail)
		}
		return pl.ID
	}
	undo := func(id int64) resp { return a.do("POST", fmt.Sprintf("/plans/%d/undo", id), nil) }

	made := run("POST /me/views", map[string]any{"name": "prod", "search": "web", "label": "role=web"})
	if r := a.do("GET", fmt.Sprintf("/plans/%d", made), nil); r.body["undo"] != true {
		t.Errorf("the plan does not offer it: %s", r.raw)
	}
	other := e.as("viewer")
	e.expect(other.do("POST", fmt.Sprintf("/plans/%d/undo", made), nil), 404, "not_found")
	e.expect(undo(made), 204, "")
	if got := views(); got != "" {
		t.Errorf("created and undone: %q", got)
	}
	// The person's Undo is audited, and the change it makes is theirs, not the agent's.
	trail := a.do("GET", "/audit?limit=2", nil).list
	if len(trail) != 2 || trail[0].(map[string]any)["action"] != "plan.undone" || strings.Contains(trail[1].(map[string]any)["actor_name"].(string), "(") {
		t.Errorf("the audit trail of an undo: %v", trail)
	}
	e.expect(undo(made), 409, "plan_not_undoable") // once
	if r := a.do("GET", fmt.Sprintf("/plans/%d", made), nil); r.body["undo"] != nil || r.body["detail"].(map[string]any)["code"] != "undone" {
		t.Errorf("after it was undone: %s", r.raw)
	}

	id := a.do("POST", "/me/views", map[string]any{"name": "prod", "search": "web", "label": "role=web"}).body["id"]
	renamed := run("PATCH /me/views/{id}", map[string]any{"id": id, "name": "production"})
	e.expect(undo(renamed), 204, "")
	if got := views(); got != "prod|web|role=web" {
		t.Errorf("renamed and undone: %q", got)
	}
	gone := run("DELETE /me/views/{id}", map[string]any{"id": id})
	if got := views(); got != "" {
		t.Fatalf("not deleted: %q", got)
	}
	e.expect(undo(gone), 204, "")
	if got := views(); got != "prod|web|role=web" {
		t.Errorf("deleted and undone: %q", got)
	}

	chart := run("POST /me/charts", map[string]any{"title": "memory", "kind": "host", "host": "web1", "chart": "memory", "period": "24h"})
	e.clock.Advance(plans.UndoLife)
	e.expect(undo(chart), 409, "plan_not_undoable") // too late

	taken := run("PATCH /me/views/{id}", map[string]any{"id": a.do("GET", "/me/views", nil).list[0].(map[string]any)["id"], "name": "x"})
	e.expect(a.do("POST", "/me/views", map[string]any{"name": "prod", "search": "y"}), 201, "")
	if r := undo(taken); r.status != 409 || r.body["code"] != "plan_refused" { // its old name is taken now
		t.Errorf("%d %s", r.status, r.raw)
	}
	if r := a.do("GET", fmt.Sprintf("/plans/%d", taken), nil); r.body["undo"] != true {
		t.Errorf("a refused undo may be tried again: %s", r.raw)
	}
}
