// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package sim simulates a Coolify instance's API for tests and benchmarks (spec 012): the three
// requests Epiak's reader makes, answered with invented data in the shapes of a real Coolify 4.7
// (servers; applications, services and standalone databases under /api/v1/resources, each with the
// configuration fields a read-only token still sees, some of them secrets that must never be
// read). It accepts GET only: any other method is refused with 405 and recorded, and a test fails
// on one. Every value is synthetic; no real environment is involved.
package sim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
)

// Token is the API token the simulator accepts.
const Token = "1|simulated-read-token"

// PlantedSecret is in fields the reader must never keep (a git password, a database password, a
// webhook secret): a test looks for it in everything the reader wrote.
const PlantedSecret = "planted-secret-0123456789"

// Scenario names.
const (
	Healthy           = "healthy"            // everything running
	AppExits          = "app-exits"          // shop-web exited, unhealthy
	ServerUnreachable = "server-unreachable" // node-b unreachable, its resources exited
	APIDown           = "api-down"           // every request answers 503
	Unauthorized      = "unauthorized"       // every request answers 401
)

// Scenarios lists the scenario names.
var Scenarios = []string{Healthy, AppExits, ServerUnreachable, APIDown, Unauthorized}

type server struct {
	uuid, name, ip string
	coolifyHost    bool
	reachable      any // true, false, 1 or nil: Coolify's types vary
}

type resource struct {
	typ, uuid, name, status, server string
}

// Sim is a Coolify instance. It is an http.Handler.
type Sim struct {
	mu        sync.Mutex
	servers   []server
	resources []resource
	mode      string
	requests  []string
	nonGET    []string
}

// New returns a simulator in the healthy scenario.
func New() *Sim {
	s := &Sim{}
	_ = s.Scenario(Healthy)
	return s
}

// Scenario sets the simulator to a scenario, from the healthy baseline: it resets everything a
// previous scenario changed.
func (s *Sim) Scenario(name string) error {
	if !slices.Contains(Scenarios, name) {
		return fmt.Errorf("sim: unknown scenario %q", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers = []server{
		{uuid: "srv-local", name: "local", ip: "host.docker.internal", coolifyHost: true, reachable: true},
		{uuid: "srv-b", name: "node-b", ip: "192.0.2.12", reachable: true},
		{uuid: "srv-c", name: "node-c", ip: "192.0.2.13", reachable: float64(1)}, // a 1 where others have true
	}
	s.resources = []resource{
		{"application", "app-shop-web", "shop-web", "running:healthy", "srv-b"},
		{"application", "app-shop-api", "shop-api", "running:unknown", "srv-b"},
		{"application", "app-shop-worker", "shop-worker", "running:healthy", "srv-c"},
		{"application", "app-old-demo", "old-demo", "exited", "srv-c"}, // never ran while read
		{"service", "svc-grafana", "grafana", "running:healthy", "srv-local"},
		{"service", "svc-mail", "mail", "running:unknown", "srv-local"},
		{"standalone-postgresql", "db-pg-main", "pg-main", "running:healthy", "srv-b"},
		{"standalone-redis", "db-cache", "cache", "running:healthy", "srv-c"},
		{"kubernetes-cluster", "k8s-future", "future-thing", "running:healthy", "srv-b"}, // a type nobody reads
	}
	s.mode = name
	switch name {
	case AppExits:
		s.setStatus("shop-web", "exited:unhealthy")
	case ServerUnreachable:
		s.servers[1].reachable = false
		for _, n := range []string{"shop-web", "shop-api", "pg-main"} {
			s.setStatus(n, "exited:unhealthy")
		}
	}
	return nil
}

func (s *Sim) setStatus(name, status string) {
	for i := range s.resources {
		if s.resources[i].name == name {
			s.resources[i].status = status
		}
	}
}

// SetStatus sets a resource's status, as Coolify writes it ("running:healthy").
func (s *Sim) SetStatus(name, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setStatus(name, status)
}

// SetReachable sets whether Coolify can reach a server.
func (s *Sim) SetReachable(name string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.servers {
		if s.servers[i].name == name {
			s.servers[i].reachable = ok
		}
	}
}

// Requests returns every request received, "METHOD /path", in order.
func (s *Sim) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// NonGET returns the requests received with a method other than GET.
func (s *Sim) NonGET() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.nonGET)
}

func (s *Sim) serverJSON(sv server) map[string]any {
	return map[string]any{
		"id": 1, "uuid": sv.uuid, "name": sv.name, "ip": sv.ip, "port": 22, "user": "root",
		"is_coolify_host": sv.coolifyHost, "unreachable_count": 0, "private_key_id": 1,
		"validation_logs": "planted " + PlantedSecret,
		"settings": map[string]any{"is_reachable": sv.reachable, "is_usable": true, "force_disabled": false,
			"docker_version": "27.0"},
	}
}

func (s *Sim) resourceJSON(r resource) map[string]any {
	var sv server
	for _, c := range s.servers {
		if c.uuid == r.server {
			sv = c
		}
	}
	out := map[string]any{
		"id": 7, "uuid": r.uuid, "name": r.name, "type": r.typ, "status": r.status,
		"last_online_at": "2026-11-09 12:23:03", "created_at": "2026-01-01 00:00:00",
		"description": "synthetic", "config_hash": "abc",
	}
	switch {
	case r.typ == "application":
		out["destination"] = map[string]any{"id": 1, "uuid": "dst", "network": "coolify", "server": s.serverJSON(sv)}
		out["git_https_password"] = PlantedSecret
		out["manual_webhook_secret_github"] = PlantedSecret
		out["docker_compose_raw"] = "environment:\n  TOKEN: " + PlantedSecret
		out["fqdn"] = "https://" + r.name + ".example.test"
	case r.typ == "service":
		out["server"] = s.serverJSON(sv)
		out["server_status"] = true
		out["docker_compose_raw"] = "environment:\n  TOKEN: " + PlantedSecret
		out["applications"] = []any{}
	case len(r.typ) > 11 && r.typ[:11] == "standalone-":
		out["destination"] = map[string]any{"id": 1, "uuid": "dst", "server": s.serverJSON(sv)}
		out["postgres_password"] = PlantedSecret
		out["internal_db_url"] = "postgres://u:" + PlantedSecret + "@db:5432/x"
	default:
		out["destination"] = []any{} // PHP writes an empty object as []
	}
	return out
}

// ServeHTTP answers the API.
func (s *Sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	if r.Method != http.MethodGet {
		s.nonGET = append(s.nonGET, r.Method+" "+r.URL.Path)
		http.Error(w, `{"message":"read-only"}`, http.StatusMethodNotAllowed)
		return
	}
	switch {
	case s.mode == APIDown:
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	case s.mode == Unauthorized || r.Header.Get("Authorization") != "Bearer "+Token:
		http.Error(w, `{"message":"Unauthenticated."}`, http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/v1/version", "/api/health":
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte("4.7.5"))
	case "/api/v1/servers":
		out := make([]map[string]any, 0, len(s.servers))
		for _, sv := range s.servers {
			out = append(out, s.serverJSON(sv))
		}
		writeJSON(w, out)
	case "/api/v1/resources":
		out := make([]map[string]any, 0, len(s.resources))
		for _, rs := range s.resources {
			out = append(out, s.resourceJSON(rs))
		}
		writeJSON(w, out)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Control returns a handler that takes scenario changes on a plain address: POST /scenario?name=…
func (s *Sim) Control() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scenario" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := s.Scenario(r.URL.Query().Get("name")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintln(w, "ok")
	})
}
