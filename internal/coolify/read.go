// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package coolify

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Kinds of resource, and the id prefix of a server.
const (
	KindApplication = "application"
	KindService     = "service"
	KindDatabase    = "database"
	KindServer      = "server"
)

// Server is a machine Coolify deploys to.
type Server struct {
	UUID          string
	Name          string
	IP            string
	CoolifyHost   bool  // the machine Coolify itself runs on
	Reachable     *bool // nil when Coolify did not say
	Usable        *bool
	ForceDisabled bool
	Validating    bool
}

// ID is the server's member id: server/<uuid>.
func (s Server) ID() string { return KindServer + "/" + s.UUID }

// Down reports whether Coolify marks the server unreachable or unusable. A server an
// administrator disabled in Coolify, or one Coolify is still validating, is set aside, not down.
func (s Server) Down() bool {
	if s.ForceDisabled || s.Validating {
		return false
	}
	return (s.Reachable != nil && !*s.Reachable) || (s.Usable != nil && !*s.Usable)
}

// Resource is an application, a service or a standalone database.
type Resource struct {
	UUID       string
	Name       string
	Kind       string // application, service or database
	Engine     string // a database's: postgresql, redis…; "" otherwise
	Status     string // as Coolify writes it: running:healthy
	State      string // running, exited, degraded, restarting, starting…
	Health     string // healthy, unhealthy, unknown or ""
	ServerUUID string // "" when the answer does not say
	LastOnline time.Time
}

// ID is the resource's member id: <kind>/<uuid>.
func (r Resource) ID() string { return r.Kind + "/" + r.UUID }

// Up reports whether the resource runs and Coolify has no complaint about it. running:unknown, no
// health check configured, is healthy.
func (r Resource) Up() bool { return r.State == "running" && r.Health != "unhealthy" }

// Alive reports whether the resource's containers have been seen running: the state of a resource
// that ran, stopped or not. A resource never alive stays quiet when it is not up.
func (r Resource) Alive() bool {
	return r.State == "running" || r.State == "degraded" || r.State == "restarting"
}

// ParseStatus splits what Coolify reports ("running:healthy", "exited", "degraded:unhealthy (excluded)")
// into state and health, lower-case; an empty status is state "unknown".
func ParseStatus(s string) (state, health string) {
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

// Snapshot is one read of an instance.
type Snapshot struct {
	At        time.Time
	Version   string
	Servers   []Server
	Resources []Resource
	Skipped   int // entries of a type the reader does not know, or without an id
}

// Read reads the instance once: its version, its servers and its resources.
func (c *Client) Read(ctx context.Context, at time.Time) (*Snapshot, error) {
	s := &Snapshot{At: at}
	v, err := c.text(ctx, "/api/v1/version")
	if err != nil {
		return nil, err
	}
	s.Version = v

	servers := map[string]Server{}
	if err := c.list(ctx, "/api/v1/servers", func(raw json.RawMessage) {
		if sv, ok := decodeServer(raw); ok {
			servers[sv.UUID] = sv
		} else {
			s.Skipped++
		}
	}); err != nil {
		return nil, err
	}
	if err := c.list(ctx, "/api/v1/resources", func(raw json.RawMessage) {
		r, embedded, ok := decodeResource(raw)
		if !ok {
			s.Skipped++
			return
		}
		s.Resources = append(s.Resources, r)
		if _, known := servers[embedded.UUID]; !known && embedded.UUID != "" {
			servers[embedded.UUID] = embedded // a server the list did not show: still the resource's
		}
	}); err != nil {
		return nil, err
	}
	for _, sv := range servers {
		s.Servers = append(s.Servers, sv)
	}
	slices.SortFunc(s.Servers, func(a, b Server) int { return strings.Compare(a.ID(), b.ID()) })
	slices.SortFunc(s.Resources, func(a, b Resource) int { return strings.Compare(a.ID(), b.ID()) })
	return s, nil
}

// The decoders below read only the fields the reader uses. Everything else an answer carries, git
// credentials, database passwords and webhook secrets included, is skipped by the JSON decoder and
// never copied (spec 012, FR-008). Types vary between resource types and Coolify versions, and PHP
// writes an empty object as [], so each field takes what it is given.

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

// decodeServer reads a server object; ok is false for anything that is not one with an id.
func decodeServer(raw json.RawMessage) (Server, bool) {
	var a apiServer
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &a) != nil || a.UUID == "" {
		return Server{}, false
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
	s := Server{UUID: string(a.UUID), Name: string(a.Name), IP: string(a.IP), CoolifyHost: a.IsCoolifyHost.val,
		Reachable: pick(a.IsReachable, st.IsReachable), Usable: pick(a.IsUsable, st.IsUsable),
		Validating: a.IsValidating.val}
	s.ForceDisabled = a.ForceDisabled.val || st.ForceDisabled.val
	if s.Name == "" {
		s.Name = s.UUID
	}
	return s, true
}

type apiResource struct {
	Type         flexString      `json:"type"`
	UUID         flexString      `json:"uuid"`
	Name         flexString      `json:"name"`
	Status       flexString      `json:"status"`
	LastOnlineAt flexString      `json:"last_online_at"`
	Server       json.RawMessage `json:"server"`
	Destination  json.RawMessage `json:"destination"`
}

// decodeResource reads a resource and the server object it carries (under server, or under
// destination.server); ok is false for a type the reader does not know or an entry without an id.
func decodeResource(raw json.RawMessage) (Resource, Server, bool) {
	var a apiResource
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &a) != nil || a.UUID == "" {
		return Resource{}, Server{}, false
	}
	r := Resource{UUID: string(a.UUID), Name: string(a.Name), Status: string(a.Status)}
	typ := strings.ToLower(string(a.Type))
	switch {
	case typ == "application":
		r.Kind = KindApplication
	case typ == "service":
		r.Kind = KindService
	case strings.HasPrefix(typ, "standalone-") && len(typ) > len("standalone-"):
		r.Kind, r.Engine = KindDatabase, strings.TrimPrefix(typ, "standalone-")
	default:
		return Resource{}, Server{}, false
	}
	if r.Name == "" {
		r.Name = r.UUID
	}
	r.State, r.Health = ParseStatus(r.Status)
	if t, err := time.Parse("2006-01-02 15:04:05", string(a.LastOnlineAt)); err == nil {
		r.LastOnline = t.UTC()
	}
	var srv Server
	for _, o := range [][]byte{a.Server, destinationServer(a.Destination)} {
		if s, ok := decodeServer(o); ok {
			srv = s
			break
		}
	}
	r.ServerUUID = srv.UUID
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
