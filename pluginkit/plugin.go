// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package pluginkit is the Go kit for Epiak discovery plugins (ADR-0017, interface
// epiak.plugin/v1). A plugin is a WebAssembly module built with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o name.wasm
//
// The kit hides the module's exports and imports behind three Go functions (Describe, Test,
// Discover), an HTTP client that goes through Epiak (the only way out of the sandbox) and logging.
// Register the plugin from an init function; main stays empty:
//
//	func init() {
//		pluginkit.Register(pluginkit.Plugin{Describe: describe, Discover: discover})
//	}
//
//	func main() {}
//
// Everything in this package also builds natively, so a plugin's own tests can call its functions
// with go test, and the HTTP client then talks to the network directly (to an httptest server, say).
package pluginkit

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// ABI is the interface version a Describe must carry.
const ABI = "epiak.plugin/v1"

// Setting types.
const (
	TypeString      = "string"
	TypeSecret      = "secret"
	TypeURL         = "url"
	TypeFingerprint = "fingerprint"
	TypeInt         = "int"
	TypeBool        = "bool"
)

// Object kinds.
const (
	KindNode        = "node"
	KindGuest       = "guest"
	KindContainer   = "container"
	KindApplication = "application"
	KindService     = "service"
	KindDevice      = "device"
)

// Object states.
const (
	StateUp      = "up"
	StateDown    = "down"
	StateStopped = "stopped"
	StateUnknown = "unknown"
)

// Setting is one value the administrator gives the plugin.
type Setting struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

// Description is what a plugin says about itself. Hosts lists the keys of the url settings whose
// host the plugin reaches: Epiak lets it call those hosts, once the administrator approved them.
// Provides and Agent are filled in by the kit when Plugin.Agent is set (spec 109).
type Description struct {
	ABI      string     `json:"abi"` // filled in by the kit
	Name     string     `json:"name"`
	Version  string     `json:"version"`
	Title    string     `json:"title"`
	Settings []Setting  `json:"settings"`
	Hosts    []string   `json:"hosts"`
	Provides string     `json:"provides,omitempty"`
	Agent    *AgentInfo `json:"agent,omitempty"`
}

// Object is something a plugin found. Epiak turns it into a host, a dependency on its Parent and
// the state of the host (ADR-0017).
type Object struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	State       string            `json:"state"`
	Parent      string            `json:"parent,omitempty"`
	Addresses   []string          `json:"addresses,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Identifiers map[string]string `json:"identifiers,omitempty"`
	Metrics     string            `json:"metrics,omitempty"` // Prometheus exposition format
	VLAN        int               `json:"vlan,omitempty"`    // a device's
	Switch      string            `json:"switch,omitempty"`  // a device's
	Port        string            `json:"port,omitempty"`    // a device's
}

// Settings are the values the administrator configured, by key.
type Settings map[string]any

// String returns a string setting, or "".
func (s Settings) String(key string) string {
	switch v := s[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int: // in the module every number is a float64; a native test writes an int
		return strconv.Itoa(v)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

// Int returns an int setting, or 0.
func (s Settings) Int(key string) int {
	switch v := s[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

// Bool returns a bool setting, or false.
func (s Settings) Bool(key string) bool {
	switch v := s[key].(type) {
	case bool:
		return v
	case string:
		b, _ := strconv.ParseBool(v)
		return b
	}
	return false
}

// Error is a failure with a code Epiak can show and translate: a short lower-case word such as
// "unauthorized" or "unreachable", and a message for the administrator.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf returns an *Error.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Plugin is what an author provides. Test is optional: without it, Epiak's Test button runs
// Discover and shows what it returned. Agent, with AgentInfo, makes the plugin an agent (spec
// 109): describe then says provides "agent" and the module exports agent_turn; Discover may be
// left out, and the module answers an empty list of objects.
type Plugin struct {
	Describe  func() Description
	Test      func(Settings) error
	Discover  func(Settings) ([]Object, error)
	Agent     func(AgentIn) AgentOut
	AgentInfo *AgentInfo
}

var registered Plugin

// Register sets the plugin this module is. Call it from an init function.
func Register(p Plugin) { registered = p }

// codeNoTest is how a module without Test answers `test`: Epiak then runs `discover` instead.
const codeNoTest = "test_not_implemented"

type errorBody struct {
	Error *Error `json:"error"`
}

func asError(err error) *Error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: "failed", Message: err.Error()}
}

func guard(out *[]byte) {
	if r := recover(); r != nil {
		*out, _ = json.Marshal(errorBody{Error: &Error{Code: "panic", Message: fmt.Sprint(r)}})
	}
}

// DescribeJSON is the answer of the module's `describe` export.
func DescribeJSON() (out []byte) {
	defer guard(&out)
	if registered.Describe == nil {
		return mustJSON(errorBody{Error: &Error{Code: "no_describe", Message: "pluginkit.Register was not called with a Describe"}})
	}
	d := registered.Describe()
	d.ABI = ABI
	if d.Settings == nil {
		d.Settings = []Setting{}
	}
	if d.Hosts == nil {
		d.Hosts = []string{}
	}
	if registered.Agent != nil {
		d.Provides = ProvidesAgent
		d.Agent = registered.AgentInfo
	}
	return mustJSON(d)
}

// TestJSON is the answer of the module's `test` export, for the settings in in.
func TestJSON(in []byte) (out []byte) {
	defer guard(&out)
	if registered.Test == nil {
		return mustJSON(map[string]any{"ok": false, "error": &Error{Code: codeNoTest, Message: "this plugin has no test"}})
	}
	var s Settings
	if err := json.Unmarshal(in, &s); err != nil {
		return mustJSON(map[string]any{"ok": false, "error": &Error{Code: "bad_input", Message: err.Error()}})
	}
	if err := registered.Test(s); err != nil {
		return mustJSON(map[string]any{"ok": false, "error": asError(err)})
	}
	return mustJSON(map[string]any{"ok": true})
}

// DiscoverJSON is the answer of the module's `discover` export, for the settings in in.
func DiscoverJSON(in []byte) (out []byte) {
	defer guard(&out)
	if registered.Discover == nil {
		if registered.Agent != nil {
			return mustJSON(map[string]any{"objects": []Object{}}) // an agent-only plugin finds nothing
		}
		return mustJSON(errorBody{Error: &Error{Code: "no_discover", Message: "pluginkit.Register was not called with a Discover"}})
	}
	var s Settings
	if err := json.Unmarshal(in, &s); err != nil {
		return mustJSON(errorBody{Error: &Error{Code: "bad_input", Message: err.Error()}})
	}
	objs, err := registered.Discover(s)
	if err != nil {
		return mustJSON(errorBody{Error: asError(err)})
	}
	if objs == nil {
		objs = []Object{}
	}
	for i := range objs {
		if objs[i].State == "" {
			objs[i].State = StateUnknown
		}
	}
	return mustJSON(map[string]any{"objects": objs})
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		msg, _ := json.Marshal(err.Error())
		return []byte(`{"error":{"code":"encode","message":` + string(msg) + `}}`)
	}
	return b
}
