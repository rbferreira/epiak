// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

type client struct {
	base string // scheme://host[:port]
	auth string
}

func newClient(s pluginkit.Settings) (*client, error) {
	raw := strings.TrimRight(s.String("url"), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, pluginkit.Errorf("bad_url", "the address %q must be https://address or http://address:8000", raw)
	}
	tok := s.String("token")
	if tok == "" {
		return nil, pluginkit.Errorf("no_token", "the API token is required")
	}
	return &client{base: u.String(), auth: "Bearer " + tok}, nil
}

// get returns the body of a GET. A 401 or 403 is a refused token; any other status but 200 is
// http_<status>, as the built-in reader's HTTPError.
func (c *client) get(path string) ([]byte, error) {
	resp, err := pluginkit.Get(c.base+path, map[string]string{
		"Authorization": c.auth, "Accept": "application/json, text/plain"})
	if err != nil {
		return nil, err
	}
	switch {
	case resp.Status == 401 || resp.Status == 403:
		return nil, pluginkit.Errorf("token_refused", "Coolify refused the API token")
	case resp.Status != 200:
		return nil, pluginkit.Errorf(fmt.Sprintf("http_%d", resp.Status), "%s answered HTTP %d", path, resp.Status)
	}
	return resp.Body, nil
}

func (c *client) version() (string, error) {
	b, err := c.get("/api/v1/version")
	if err != nil {
		return "", err
	}
	if len(b) > 4096 {
		b = b[:4096]
	}
	return strings.Trim(strings.TrimSpace(string(b)), `"`), nil
}

// each reads a JSON array one entry at a time, so a decoded entry is dropped before the next. An
// entry that is not a JSON object of the shape asked for is counted by skipped, not an error; an
// answer that is not an array is.
func each[T any](body []byte, path string, fn func(T)) (skipped int, err error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return 0, pluginkit.Errorf("bad_json", "%s: not a list", path)
	}
	for dec.More() {
		var v T
		if err := dec.Decode(&v); err != nil {
			if _, typed := err.(*json.UnmarshalTypeError); !typed {
				// bad syntax, or a body cut short (io.ErrUnexpectedEOF, which would repeat for ever)
				return skipped, pluginkit.Errorf("bad_json", "%s: not a complete list", path)
			}
			skipped++ // a value of another type: the decoder is past it
			continue
		}
		fn(v)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') { // a list cut between two entries ends here
		return skipped, pluginkit.Errorf("bad_json", "%s: not a complete list", path)
	}
	return skipped, nil
}

// check makes the first contact: the instance answers and the token is accepted for reading.
// /version needs only a valid token; the servers need the read ability.
func (c *client) check() (string, error) {
	v, err := c.version()
	if err != nil {
		return "", err
	}
	b, err := c.get("/api/v1/servers")
	if err != nil {
		return v, err
	}
	if _, err := each(b, "/api/v1/servers", func(apiServer) {}); err != nil {
		return v, err
	}
	return v, nil
}

func (c *client) discover() ([]pluginkit.Object, error) {
	servers := map[string]server{}
	b, err := c.get("/api/v1/servers")
	if err != nil {
		return nil, err
	}
	if _, err := each(b, "/api/v1/servers", func(a apiServer) {
		if sv, ok := a.server(); ok {
			servers[sv.uuid] = sv
		}
	}); err != nil {
		return nil, err
	}
	b, err = c.get("/api/v1/resources")
	if err != nil {
		return nil, err
	}
	var resources []resource
	unknown := 0
	skipped, err := each(b, "/api/v1/resources", func(a apiResource) {
		r, embedded, ok := a.resource()
		if !ok {
			unknown++
			return
		}
		resources = append(resources, r)
		if _, known := servers[embedded.uuid]; !known && embedded.uuid != "" {
			servers[embedded.uuid] = embedded // a server the list did not show: still the resource's
		}
	})
	if err != nil {
		return nil, err
	}
	if skipped+unknown > 0 {
		pluginkit.Infof("%d entries of a type this plugin does not read, or without an id, were skipped", skipped+unknown)
	}

	out := make([]pluginkit.Object, 0, len(servers)+len(resources))
	uuids := make([]string, 0, len(servers))
	for u := range servers {
		uuids = append(uuids, u)
	}
	slices.Sort(uuids)
	for _, u := range uuids {
		sv := servers[u]
		o := pluginkit.Object{ID: sv.id(), Kind: pluginkit.KindNode, Name: sv.name, State: pluginkit.StateUp,
			Labels: map[string]string{"kind": "server"}}
		if sv.down() {
			o.State = pluginkit.StateDown
		}
		if a := usableAddress(sv.ip); a != "" {
			o.Addresses = []string{a}
		}
		if sv.coolifyHost {
			o.Labels["coolify_host"] = "true"
		}
		out = append(out, o)
	}
	slices.SortFunc(resources, func(a, b resource) int { return strings.Compare(a.id(), b.id()) })
	for _, r := range resources {
		o := pluginkit.Object{ID: r.id(), Kind: pluginkit.KindApplication, Name: r.name, State: r.state(),
			Labels: map[string]string{"kind": r.kind}}
		if r.kind != kindApplication {
			o.Kind = pluginkit.KindService // a service, and a database: the contract has no other kind for them
		}
		if r.engine != "" {
			o.Labels["engine"] = r.engine
		}
		if r.serverUUID != "" {
			o.Parent = kindServer + "/" + r.serverUUID
		}
		out = append(out, o)
	}
	return out, nil
}

// Kinds of resource, and the id prefix of a server.
const (
	kindApplication = "application"
	kindService     = "service"
	kindDatabase    = "database"
	kindServer      = "server"
)

type server struct {
	uuid          string
	name          string
	ip            string
	coolifyHost   bool
	reachable     *bool // nil when Coolify did not say
	usable        *bool
	forceDisabled bool
	validating    bool
}

func (s server) id() string { return kindServer + "/" + s.uuid }

// down reports whether Coolify marks the server unreachable or unusable. A server an administrator
// disabled in Coolify, or one Coolify is still validating, is set aside, not down.
func (s server) down() bool {
	if s.forceDisabled || s.validating {
		return false
	}
	return (s.reachable != nil && !*s.reachable) || (s.usable != nil && !*s.usable)
}

type resource struct {
	uuid       string
	name       string
	kind       string // application, service or database
	engine     string // a database's: postgresql, redis…
	status     string // as Coolify writes it: running:healthy
	st, health string // state and health of status
	serverUUID string
}

func (r resource) id() string { return r.kind + "/" + r.uuid }

// state is up when the resource runs and Coolify has no complaint about it (running:unknown, no
// health check configured, is healthy). Anything else is down: the built-in reader reports it
// failing once it has seen the resource running, which a plugin cannot remember (the spec's known
// difference 2). An empty status says nothing: unknown.
func (r resource) state() string {
	switch {
	case r.st == "running" && r.health != "unhealthy":
		return pluginkit.StateUp
	case r.status == "":
		return pluginkit.StateUnknown
	}
	return pluginkit.StateDown
}

// parseStatus splits what Coolify reports ("running:healthy", "exited", "degraded:unhealthy
// (excluded)") into state and health, lower-case; an empty status is state "unknown".
func parseStatus(s string) (state, health string) {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	state, health, _ = strings.Cut(s, ":")
	if state == "" {
		state = "unknown"
	}
	return state, health
}

// usableAddress returns ip when a machine elsewhere can be reached at it: not Coolify's own
// "host.docker.internal", "localhost" or a loopback address, which name the machine from the inside.
func usableAddress(ip string) string {
	ip = strings.TrimSpace(ip)
	switch strings.ToLower(ip) {
	case "", "localhost", "host.docker.internal", "0.0.0.0":
		return ""
	}
	if p := net.ParseIP(ip); p != nil && (p.IsLoopback() || p.IsUnspecified()) {
		return ""
	}
	return ip
}

// The decoders below read only the fields the plugin uses. Everything else an answer carries, git
// credentials, database passwords and webhook secrets included, is skipped by the JSON decoder and
// never copied. Types vary between resource types and Coolify versions, and PHP writes an empty
// object as [], so each field takes what it is given.

// flexString reads a string, a number or null; anything else is "".
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch {
	case len(b) > 0 && b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return nil //nolint:nilerr // a field of a type we do not read is empty, not an error
		}
		*f = flexString(s)
	case len(b) > 0 && (b[0] == '-' || (b[0] >= '0' && b[0] <= '9')):
		*f = flexString(b)
	default:
		*f = ""
	}
	return nil
}

// flexBool reads true, false, 1, 0, "1", "true", "0", "false"; anything else is unset.
type flexBool struct {
	set bool
	val bool
}

func (f *flexBool) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	var s string
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return nil //nolint:nilerr // see flexString
		}
	} else {
		s = string(b)
	}
	switch strings.ToLower(s) {
	case "true", "1":
		f.set, f.val = true, true
	case "false", "0":
		f.set, f.val = true, false
	default:
		f.set, f.val = false, false
	}
	return nil
}

func (f flexBool) ptr() *bool {
	if !f.set {
		return nil
	}
	v := f.val
	return &v
}

type apiSettings struct {
	IsReachable   flexBool `json:"is_reachable"`
	IsUsable      flexBool `json:"is_usable"`
	ForceDisabled flexBool `json:"force_disabled"`
}

type apiServer struct {
	UUID          flexString      `json:"uuid"`
	Name          flexString      `json:"name"`
	IP            flexString      `json:"ip"`
	IsCoolifyHost flexBool        `json:"is_coolify_host"`
	IsReachable   flexBool        `json:"is_reachable"`
	IsUsable      flexBool        `json:"is_usable"`
	ForceDisabled flexBool        `json:"force_disabled"`
	IsValidating  flexBool        `json:"is_validating"`
	Settings      json.RawMessage `json:"settings"`
}

// server reads a server object; ok is false for anything with no id.
func (a apiServer) server() (server, bool) {
	if a.UUID == "" {
		return server{}, false
	}
	var st apiSettings
	if len(a.Settings) > 0 && a.Settings[0] == '{' {
		_ = json.Unmarshal(a.Settings, &st) // lenient: a malformed settings object leaves it unset
	}
	pick := func(top, nested flexBool) *bool {
		if top.set {
			return top.ptr()
		}
		return nested.ptr()
	}
	s := server{uuid: string(a.UUID), name: string(a.Name), ip: string(a.IP), coolifyHost: a.IsCoolifyHost.val,
		reachable: pick(a.IsReachable, st.IsReachable), usable: pick(a.IsUsable, st.IsUsable),
		validating: a.IsValidating.val}
	s.forceDisabled = a.ForceDisabled.val || st.ForceDisabled.val
	if s.name == "" {
		s.name = s.uuid
	}
	return s, true
}

type apiResource struct {
	Type        flexString      `json:"type"`
	UUID        flexString      `json:"uuid"`
	Name        flexString      `json:"name"`
	Status      flexString      `json:"status"`
	Server      json.RawMessage `json:"server"`
	Destination json.RawMessage `json:"destination"`
}

// resource reads a resource and the server object it carries (under server, or under
// destination.server); ok is false for a type the plugin does not know or an entry without an id.
func (a apiResource) resource() (resource, server, bool) {
	if a.UUID == "" {
		return resource{}, server{}, false
	}
	r := resource{uuid: string(a.UUID), name: string(a.Name), status: string(a.Status)}
	typ := strings.ToLower(string(a.Type))
	switch {
	case typ == "application":
		r.kind = kindApplication
	case typ == "service":
		r.kind = kindService
	case strings.HasPrefix(typ, "standalone-") && len(typ) > len("standalone-"):
		r.kind, r.engine = kindDatabase, strings.TrimPrefix(typ, "standalone-")
	default:
		return resource{}, server{}, false
	}
	if r.name == "" {
		r.name = r.uuid
	}
	r.st, r.health = parseStatus(r.status)
	var srv server
	for _, o := range [][]byte{a.Server, destinationServer(a.Destination)} {
		var as apiServer
		if len(o) == 0 || o[0] != '{' || json.Unmarshal(o, &as) != nil {
			continue
		}
		if s, ok := as.server(); ok {
			srv = s
			break
		}
	}
	r.serverUUID = srv.uuid
	return r, srv, true
}

func destinationServer(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	var d struct {
		Server json.RawMessage `json:"server"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return nil
	}
	return d.Server
}
