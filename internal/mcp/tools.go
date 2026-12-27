// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/promapi"
)

// Arg is one input of a tool.
type Arg struct {
	Name        string
	Type        string // string, integer, number, boolean, object, array
	Description string
	Required    bool
	Enum        []string
}

// Tool is one MCP tool: the public API route it calls (contracts/mcp.md).
type Tool struct {
	Name        string
	Description string
	Args        []Arg
	Writes      bool
	// Method and Path name the API route, for the route and screen tests ("POST /incidents/{id}/ack").
	Method, Path string
	Run          func(ctx context.Context, c *caller, args map[string]any) ([]byte, error)
}

// Schema is the tool's JSON input schema.
func (t Tool) Schema() map[string]any {
	props := map[string]any{}
	req := []string{}
	for _, a := range t.Args {
		p := map[string]any{"type": a.Type, "description": a.Description}
		if len(a.Enum) > 0 {
			p["enum"] = a.Enum
		}
		props[a.Name] = p
		if a.Required {
			req = append(req, a.Name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

// Find returns a tool by name.
func Find(name string) (Tool, bool) {
	for _, t := range Tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// caller makes the API calls of one tools/call, with the client's token.
type caller struct {
	s    *Server
	auth string
}

// apiError is an API answer that is not a success, as the tool result says it.
type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (c *caller) call(ctx context.Context, method, path string, q url.Values, body any, ifMatch string) ([]byte, error) {
	target := "/api/v1" + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	status, out := c.s.do(ctx, c.auth, method, target, raw, ifMatch)
	if status >= 200 && status < 300 {
		if len(out) == 0 {
			out = []byte(`{"ok":true}`)
		}
		return out, nil
	}
	var e apiError
	if json.Unmarshal(out, &e) == nil && e.Code != "" {
		return nil, fmt.Errorf("%s (%s)", e.Message, e.Code)
	}
	return nil, fmt.Errorf("the API answered HTTP %d", status)
}

func (c *caller) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	return c.call(ctx, http.MethodGet, path, q, nil, "")
}

// prometheus asks the Prometheus API, which is mounted apart from the REST API and says its errors
// in Prometheus' own form.
func (c *caller) prometheus(ctx context.Context, path string, q url.Values) ([]byte, error) {
	status, out := c.s.do(ctx, c.auth, http.MethodGet, promapi.Prefix+"/api/v1"+path+"?"+q.Encode(), nil, "")
	if status == http.StatusOK {
		return out, nil
	}
	var e struct {
		Type string `json:"errorType"`
		Text string `json:"error"`
	}
	if json.Unmarshal(out, &e) == nil && e.Text != "" {
		return nil, fmt.Errorf("%s (%s)", e.Text, e.Type)
	}
	return nil, fmt.Errorf("the API answered HTTP %d", status)
}

// Argument readers. A JSON number arrives as float64.
func str(args map[string]any, k string) string {
	switch v := args[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func integer(args map[string]any, k string) (int64, bool) {
	switch v := args[k].(type) {
	case float64:
		if v == math.Trunc(v) {
			return int64(v), true
		}
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	}
	return 0, false
}

func need(args map[string]any, k string) (int64, error) {
	n, ok := integer(args, k)
	if !ok || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive whole number", k)
	}
	return n, nil
}

func values(args map[string]any, keys ...string) url.Values {
	q := url.Values{}
	for _, k := range keys {
		if v := str(args, k); v != "" {
			q.Set(k, v)
		}
	}
	return q
}

// Tools are every tool, read tools first (contracts/mcp.md).
var Tools = []Tool{
	{Name: "get_status", Method: "GET", Path: "/overview",
		Description: "What is down, unstable, in maintenance or restarting right now: every monitored object with its state (restarting is a machine whose agent said it is shutting down: nothing alerts for it or for what depends on it for a few minutes), and the open incidents.",
		Run: func(ctx context.Context, c *caller, _ map[string]any) ([]byte, error) {
			return c.get(ctx, "/overview", nil)
		}},
	{Name: "get_health_score", Method: "GET", Path: "/health-score",
		Description: "The health score, 0 to 100, of the network and of every host, with where each lost point came from: down now, availability over 24 h (up to 50 points, all of them at 95% or less), latency, the median of the last hour against the median of its own 7 days (up to 20, from 1.5 times its usual to 4 times) and its own temperature, a 5 minute average (up to 20, from 85 to 95 °C), and each incident open on the host, by severity: critical 30, high 20, medium 10 (a loss of kind incident with its id and title; info incidents, things only noted such as a new image, the host's own outage and objects in maintenance cost nothing). A host that answers never goes below 1. A host in maintenance, disabled or with no state yet has no score. The network's score is the mean of the hosts' scores weighted by severity, rounded down, with the three hosts that cost it most. Each host's open lists the ids of the incidents that lower its score. partial names what could not be read and was not counted.",
		Run: func(ctx context.Context, c *caller, _ map[string]any) ([]byte, error) {
			return c.get(ctx, "/health-score", nil)
		}},
	{Name: "list_incidents", Method: "GET", Path: "/incidents",
		Description: "Incidents, newest first. state is open (what is wrong now; the default), resolved or all: whatever is about the past, such as whether something ever failed, how often or for how long, needs all. object narrows to one object; a host's key, such as host:web-01, brings the incidents of everything on it too: its checks, containers and limits. since and until narrow to what was going on between two times, and then state is all by default: with a few minutes on each side of an incident and no object, they say what else failed with it.",
		Args: []Arg{{Name: "state", Type: "string", Enum: []string{"open", "resolved", "all"}, Description: "which incidents"},
			{Name: "object", Type: "string", Description: "an object key, such as host:web-01 or check:12"},
			{Name: "since", Type: "string", Description: "RFC 3339: still going on at this time, or opened after it"},
			{Name: "until", Type: "string", Description: "RFC 3339: opened before this time"},
			{Name: "limit", Type: "integer", Description: "at most this many, up to 200"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			q := values(a, "state", "object", "since", "until", "limit")
			if host, ok := strings.CutPrefix(q.Get("object"), "host:"); ok && host != "" {
				q.Del("object")
				q.Set("host", host)
			}
			if q.Get("state") == "" && (q.Has("since") || q.Has("until")) {
				q.Set("state", "all")
			}
			return c.get(ctx, "/incidents", q)
		}},
	{Name: "list_outages", Method: "GET", Path: "/outages",
		Description: "Possible power cuts, newest first: machines apart from each other that lost power together while Epiak was away. Each says when Epiak was last alive before it (started_at) and when it came back (ended_at), and the hosts that went down, with the machine each runs on, when it came back (back_at) and its state: back, out (it should be back and is not) or off (expected off). The restarts of an outage have no incidents of their own, so when many hosts went down or restarted together, or someone asks about the power, look here as well as in list_incidents.",
		Args: []Arg{{Name: "since", Type: "string", Description: "RFC 3339: began at this time or after it"},
			{Name: "until", Type: "string", Description: "RFC 3339: began before this time"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			return c.get(ctx, "/outages", values(a, "since", "until"))
		}},
	{Name: "get_incident", Method: "GET", Path: "/incidents/{id}",
		Description: "One incident: its timeline, what it impacted, who took it, the messages sent, its probable cause by the rules and, when a model wrote one, the model's answer with each claim's facts (probable_cause.model_answer), and whether a fix is being watched and held (watch). Read-only.",
		Args:        []Arg{{Name: "id", Type: "integer", Required: true, Description: "the incident's number"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id, err := need(a, "id")
			if err != nil {
				return nil, err
			}
			return c.get(ctx, fmt.Sprintf("/incidents/%d", id), nil)
		}},
	{Name: "get_incident_context", Method: "GET", Path: "/context/incidents/{id}",
		Description: "Everything Epiak knows about an incident in one document (epiak.context/v1): the object and its dependencies, the timeline, past incidents, the probable cause and what the team wrote. Markdown by default; json for the structured form.",
		Args: []Arg{{Name: "id", Type: "integer", Required: true, Description: "the incident's number"},
			{Name: "format", Type: "string", Enum: []string{"markdown", "json"}, Description: "markdown (default) or json"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id, err := need(a, "id")
			if err != nil {
				return nil, err
			}
			q := url.Values{"format": {"markdown"}}
			if str(a, "format") == "json" {
				q.Set("format", "json")
			}
			return c.get(ctx, fmt.Sprintf("/context/incidents/%d", id), q)
		}},
	{Name: "list_hosts", Method: "GET", Path: "/hosts",
		Description: "Every host with its address, labels, package and state.",
		Run: func(ctx context.Context, c *caller, _ map[string]any) ([]byte, error) {
			return c.get(ctx, "/hosts", nil)
		}},
	listContainersTool(),
	{Name: "get_host", Method: "GET", Path: "/hosts/{name}",
		Description: "One host: its state, labels, dependencies, agent and the charts of its package (with their PromQL).",
		Args:        []Arg{{Name: "name", Type: "string", Required: true, Description: "the host's name"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			name := str(a, "name")
			if name == "" {
				return nil, errors.New("name is required")
			}
			return c.get(ctx, "/hosts/"+url.PathEscape(name), nil)
		}},
	{Name: "list_checks", Method: "GET", Path: "/checks",
		Description: "Checks (ping, TCP, DNS, HTTP, TLS, internet speed) with their state; host narrows to one host's.",
		Args:        []Arg{{Name: "host", Type: "string", Description: "a host's name"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			return c.get(ctx, "/checks", values(a, "host"))
		}},
	{Name: "list_maintenance", Method: "GET", Path: "/maintenance",
		Description: "Maintenance windows, one-time and recurring, each with its number (id), its object, its kind, when it starts and ends and whether it is active now (active_now); object narrows to one object's, such as host:nas.",
		Args:        []Arg{{Name: "object", Type: "string", Description: "an object key, such as host:nas or check:12"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			raw, err := c.get(ctx, "/maintenance", nil)
			object := str(a, "object")
			if err != nil || object == "" {
				return raw, err
			}
			var ws []map[string]any
			if err := json.Unmarshal(raw, &ws); err != nil {
				return nil, err
			}
			out := []map[string]any{}
			for _, w := range ws {
				if w["object"] == object {
					out = append(out, w)
				}
			}
			return json.Marshal(out)
		}},
	{Name: "query_metrics", Method: "GET", Path: "/query",
		Description: "Run PromQL over Epiak's metrics, as the Prometheus API does. With start, end and step it is a range query; otherwise an instant one at time (default now). Times are RFC 3339 or Unix seconds; step is seconds or a duration such as 1m. Series carry a host label.",
		Args: []Arg{{Name: "query", Type: "string", Required: true, Description: "PromQL"},
			{Name: "time", Type: "string", Description: "instant query time"},
			{Name: "start", Type: "string", Description: "range start"}, {Name: "end", Type: "string", Description: "range end"},
			{Name: "step", Type: "string", Description: "range step"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			if str(a, "query") == "" {
				return nil, errors.New("query is required")
			}
			if str(a, "start") != "" || str(a, "end") != "" || str(a, "step") != "" {
				return c.prometheus(ctx, "/query_range", values(a, "query", "start", "end", "step"))
			}
			return c.prometheus(ctx, "/query", values(a, "query", "time"))
		}},
	{Name: "get_insights", Method: "GET", Path: "/insights",
		Description: "How incidents behaved over a period: counts by day, severity, hour and object, time to take and to recover, fixes that did not hold, the noise Epiak avoided and how often the probable cause was right. Default: the last 30 days. The whole report is large: prefer insights_overview, insights_reliability, insights_by_object, insights_by_label or insights_noise when one part answers the question.",
		Args: []Arg{{Name: "from", Type: "string", Description: "RFC 3339 start"}, {Name: "to", Type: "string", Description: "RFC 3339 end"},
			{Name: "label", Type: "string", Description: "key=value to narrow to hosts with that label"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			q, err := insightsQuery(c, a)
			if err != nil {
				return nil, err
			}
			return c.get(ctx, "/insights", q)
		}},
	{Name: "search_guide", Method: "GET", Path: "/guide/search",
		Description: "Search Epiak's own guide: how Epiak works, where something is in its screens, how to set something up. It reads the documentation, not the installation: use it for a question about Epiak itself. q is words, in either language; lang is en or pt-BR (the reader's by default). Returns at most 5 sections, best first, each with its page, heading and a start of its text; then read_guide for one whole.",
		Args: []Arg{{Name: "q", Type: "string", Required: true, Description: "words to look for in the guide"},
			{Name: "lang", Type: "string", Enum: []string{"en", "pt-BR"}, Description: "the language of the guide; the reader's by default"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			return c.get(ctx, "/guide/search", values(a, "q", "lang"))
		}},
	{Name: "read_guide", Method: "GET", Path: "/guide/sections/{id}",
		Description: "One section of Epiak's own guide, whole, by the id search_guide gave (for example en/epibot.md#a-conversation). It reads the documentation, not the installation.",
		Args:        []Arg{{Name: "id", Type: "string", Required: true, Description: "the section's id, as search_guide gave it"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id := str(a, "id")
			if id == "" {
				return nil, errors.New("id must be a section's id, as search_guide gave it")
			}
			return c.get(ctx, "/guide/sections/"+url.PathEscape(id), nil)
		}},
	{Name: "search_knowledge", Method: "GET", Path: "/knowledge",
		Description: "Search what the team knows: resolutions, runbooks (how something is done here, step by step), known issues, postmortems and notes. q is words; an entry with all of them comes first, and when none has all, those with any of them, best first. Entries are in the language their author wrote, often English: put the words in q in that language too. subject narrows to an object key.",
		Args: []Arg{{Name: "q", Type: "string", Description: "words to look for, such as ordem ligar energia start order power"},
			{Name: "type", Type: "string", Enum: []string{"resolution", "runbook", "known_issue", "postmortem", "note"}, Description: "one type"},
			{Name: "subject", Type: "string", Description: "an object key, such as host:nas"},
			{Name: "limit", Type: "integer", Description: "at most this many, up to 50"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			q := values(a, "q", "type", "subject")
			n, ok := integer(a, "limit")
			if !ok || n <= 0 || n > 50 {
				n = 20
			}
			q.Set("limit", strconv.FormatInt(n, 10))
			raw, err := c.get(ctx, "/knowledge", q)
			if err != nil || q.Get("q") == "" {
				return raw, err
			}
			var page struct {
				Total int `json:"total"`
			}
			if err := json.Unmarshal(raw, &page); err != nil || page.Total > 0 {
				return raw, err
			}
			q.Set("words", "any")
			return c.get(ctx, "/knowledge", q)
		}},
	{Name: "get_knowledge_entry", Method: "GET", Path: "/knowledge/{id}",
		Description: "One knowledge entry, whole.",
		Args:        []Arg{{Name: "id", Type: "integer", Required: true, Description: "the entry's number"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id, err := need(a, "id")
			if err != nil {
				return nil, err
			}
			return c.get(ctx, fmt.Sprintf("/knowledge/%d", id), nil)
		}},
	{Name: "create_knowledge_draft", Method: "POST", Path: "/knowledge", Writes: true,
		Description: "Write a knowledge entry as a draft for a person to review in To review. Fields depend on the type: resolution (symptom, cause, fix), runbook (when, steps, url), known_issue (symptom, workaround, until), postmortem (summary, impact, cause, fix, follow_ups), note. Subjects are object keys, such as host:nas.",
		Args: []Arg{{Name: "type", Type: "string", Required: true, Enum: []string{"resolution", "runbook", "known_issue", "postmortem", "note"}, Description: "the entry's type"},
			{Name: "title", Type: "string", Required: true, Description: "a short title"},
			{Name: "body", Type: "string", Description: "free text"},
			{Name: "fields", Type: "object", Description: "the type's fields, as strings"},
			{Name: "subjects", Type: "array", Required: true, Description: "object keys the entry is about"},
			{Name: "incidents", Type: "array", Description: "incident numbers it is about"},
			{Name: "model", Type: "string", Description: "the model writing it, recorded with the draft"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			body := map[string]any{"status": "draft"}
			for _, k := range []string{"type", "title", "body", "fields", "subjects", "incidents", "model"} {
				if v, ok := a[k]; ok {
					body[k] = v
				}
			}
			return c.call(ctx, http.MethodPost, "/knowledge", nil, body, "")
		}},
	{Name: "acknowledge_incident", Method: "POST", Path: "/incidents/{id}/ack", Writes: true,
		Description: "Take an open incident (\"I'm on it\"), in the name of this token's owner. Stops its reminders.",
		Args:        []Arg{{Name: "id", Type: "integer", Required: true, Description: "the incident's number"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id, err := need(a, "id")
			if err != nil {
				return nil, err
			}
			return c.call(ctx, http.MethodPost, fmt.Sprintf("/incidents/%d/ack", id), nil, nil, "")
		}},
	{Name: "start_maintenance", Method: "POST", Path: "/maintenance", Writes: true,
		Description: "Put an object in maintenance from now for some minutes: its failures open no incident and send no message meanwhile.",
		Args: []Arg{{Name: "object", Type: "string", Required: true, Description: "an object key, such as host:nas"},
			{Name: "minutes", Type: "integer", Required: true, Description: "1 to 10080"},
			{Name: "reason", Type: "string", Description: "a note kept with the window"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			obj := str(a, "object")
			m, ok := integer(a, "minutes")
			if obj == "" || !ok || m < 1 || m > 10080 {
				return nil, errors.New("object and minutes (1 to 10080) are required")
			}
			now := c.s.now().UTC()
			body := map[string]any{"object": obj, "kind": "once", "starts_at": now.Format(time.RFC3339),
				"ends_at": now.Add(time.Duration(m) * time.Minute).Format(time.RFC3339)}
			if r := str(a, "reason"); r != "" {
				body["note"] = r
			}
			return c.call(ctx, http.MethodPost, "/maintenance", nil, body, "")
		}},
	{Name: "end_maintenance", Method: "PATCH", Path: "/maintenance/{id}", Writes: true,
		Description: "End a running maintenance now: a one-time window or a switch. It stays on record, ended, as when a screen ends it, so the time it covered still counts as maintenance. A recurring window (weekly, monthly, cron) is changed in Epiak's screens, not here.",
		Args:        []Arg{{Name: "id", Type: "integer", Required: true, Description: "the window's number, from list_maintenance or the window's creation"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			id, err := need(a, "id")
			if err != nil {
				return nil, err
			}
			raw, err := c.get(ctx, "/maintenance", nil)
			if err != nil {
				return nil, err
			}
			var ws []struct {
				ID        int64  `json:"id"`
				Kind      string `json:"kind"`
				Version   int64  `json:"version"`
				ActiveNow bool   `json:"active_now"`
			}
			if err := json.Unmarshal(raw, &ws); err != nil {
				return nil, err
			}
			for _, w := range ws {
				if w.ID != id {
					continue
				}
				if w.Kind != "once" && w.Kind != "switch" {
					return nil, errors.New("this is a recurring window; change it in Epiak's screens (maintenance_recurring)")
				}
				if !w.ActiveNow { // ending one that is over would stretch its record to now
					return nil, errors.New("this window is not running now, so there is nothing to end (maintenance_not_running)")
				}
				// As the screens end it (spec 032): it keeps its start, so the time it covered stays on record.
				return c.call(ctx, http.MethodPatch, fmt.Sprintf("/maintenance/%d", id), nil, map[string]any{"active": false}, strconv.FormatInt(w.Version, 10))
			}
			return nil, errors.New("there is no maintenance window with that number (not_found)")
		}},
	{Name: "set_on_demand", Method: "PATCH", Path: "/hosts/{name}", Writes: true,
		Description: "Mark a host On demand, or take the mark away. A host On demand is off most of the time on purpose: when it stops answering it opens no incident, and an incident open about it closes. Administrators only.",
		Args: []Arg{{Name: "host", Type: "string", Required: true, Description: "the host's name"},
			{Name: "on", Type: "boolean", Required: true, Description: "true marks it On demand; false takes the mark away"}},
		Run: func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
			name := str(a, "host")
			on, ok := a["on"].(bool)
			if name == "" || !ok {
				return nil, errors.New("host and on (true or false) are required")
			}
			path := "/hosts/" + url.PathEscape(name)
			raw, err := c.get(ctx, path, nil)
			if err != nil {
				return nil, err
			}
			var h struct {
				Version int64 `json:"version"`
			}
			if err := json.Unmarshal(raw, &h); err != nil {
				return nil, err
			}
			return c.call(ctx, http.MethodPatch, path, nil, map[string]any{"stopped_normal": on}, strconv.FormatInt(h.Version, 10))
		}},
}
