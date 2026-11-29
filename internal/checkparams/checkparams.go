// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package checkparams holds what a probe needs to know about a check: its kind and its parameters
// (spec 002, data-model.md). It imports only the standard library, so the agent can run the
// server's probe code (spec 092, ADR-0021) without carrying the inventory and its database.
// internal/inventory keeps these names as aliases.
package checkparams

// Check kinds.
const (
	TypePing = "ping"
	TypeTCP  = "tcp"
	TypeDNS  = "dns"
	TypeHTTP = "http"
	TypeTLS  = "tls"
	// TypeSpeed measures internet throughput against a Cloudflare-compatible endpoint and fails
	// below a share of the contracted plan (spec 075).
	TypeSpeed = "speed"
	// TypeLocal is a check defined in a file on its host and run by the host's agent (spec 003).
	// Only the agent's report creates, changes or removes one; the server sets the rest.
	TypeLocal = "local"
)

// SpeedDefaultURL is the server a speed check measures against when it names none (spec 075).
const SpeedDefaultURL = "https://speed.cloudflare.com"

// Params are a check's parameters; each type uses some of them (data-model.md). Empty fields
// are left out of the JSON.
type Params struct {
	Address string `json:"address,omitempty" yaml:"address,omitempty"` // ping, tcp, tls; empty follows the host's address
	Port    int    `json:"port,omitempty" yaml:"port,omitempty"`       // tcp, tls

	Name       string `json:"name,omitempty" yaml:"name,omitempty"`               // dns: the name to resolve
	RecordType string `json:"record_type,omitempty" yaml:"record_type,omitempty"` // dns
	Server     string `json:"server,omitempty" yaml:"server,omitempty"`           // dns: host:port, or the system resolver
	Expected   string `json:"expected,omitempty" yaml:"expected,omitempty"`       // dns: one of the answers must equal it

	URL             string            `json:"url,omitempty" yaml:"url,omitempty"` // http
	Method          string            `json:"method,omitempty" yaml:"method,omitempty"`
	Headers         map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Body            string            `json:"body,omitempty" yaml:"body,omitempty"`
	ExpectedStatus  string            `json:"expected_status,omitempty" yaml:"expected_status,omitempty"` // "200-299", "200,301"
	ExpectedContent string            `json:"expected_content,omitempty" yaml:"expected_content,omitempty"`
	ContentMatch    string            `json:"content_match,omitempty" yaml:"content_match,omitempty"` // contains or regex

	// Spec 080: a value inside a JSON answer: a path ("data.items[0].state"), a comparison and the
	// value to compare with. All of the expectations of the check must hold.
	JSONPath  string `json:"json_path,omitempty" yaml:"json_path,omitempty"`
	JSONOp    string `json:"json_op,omitempty" yaml:"json_op,omitempty"` // exists (default), equals, not_equals, contains, greater_than, less_than
	JSONValue string `json:"json_value,omitempty" yaml:"json_value,omitempty"`

	FollowRedirects *bool  `json:"follow_redirects,omitempty" yaml:"follow_redirects,omitempty"`
	AuthKind        string `json:"auth_kind,omitempty" yaml:"auth_kind,omitempty"` // none, basic, bearer
	AuthUsername    string `json:"auth_username,omitempty" yaml:"auth_username,omitempty"`

	ServerName string `json:"server_name,omitempty" yaml:"server_name,omitempty"` // tls
	NoticeDays int    `json:"notice_days,omitempty" yaml:"notice_days,omitempty"` // tls
	AlertDays  int    `json:"alert_days,omitempty" yaml:"alert_days,omitempty"`   // tls

	TLSCAPEM      string `json:"tls_ca_pem,omitempty" yaml:"tls_ca_pem,omitempty"` // http, tls
	TLSSkipVerify bool   `json:"tls_skip_verify,omitempty" yaml:"tls_skip_verify,omitempty"`

	// speed: the contracted plan in Mbit/s (upload 0 = measured, not judged) and the share of it
	// below which the check fails. The server's base address is URL.
	PlanDownMbps float64 `json:"plan_down_mbps,omitempty" yaml:"plan_down_mbps,omitempty"`
	PlanUpMbps   float64 `json:"plan_up_mbps,omitempty" yaml:"plan_up_mbps,omitempty"`
	MinPercent   int     `json:"min_percent,omitempty" yaml:"min_percent,omitempty"`

	Run  string `json:"run,omitempty" yaml:"-"`  // local: the command, as written on the host
	File string `json:"file,omitempty" yaml:"-"` // local: the file that defines it
}
