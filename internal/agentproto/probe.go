// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "time"

// TypeProbe asks the agent to run one check for the server, from its host (spec 092, ADR-0021).
// The request carries Request.Probe; the agent answers in Results.Probes. An agent runs it only
// when its host's file /etc/epiak/vantage.yaml allows it, and only inside what that file allows.
// An agent that does not know the type ignores it, which is why the server only sends it to an
// agent that announced FeatureProbe.
const TypeProbe = "probe"

// FeatureProbe is the feature of TypeProbe, announced in HeaderFeatures. It says the agent
// understands the request, not that its host allows it: Results.ProbePolicy says that.
const FeatureProbe = "probe"

// Limits of a run the agent holds to, whatever the server asks (ADR-0021).
const (
	ProbeMaxTimeout           = 30 * time.Second // a longer timeout is cut to this
	ProbeMaxConcurrent        = 4                // runs at once; one more is refused
	ProbeDefaultRunsPerMinute = 30
	ProbeMaxRunsPerMinute     = 600
	ProbeMaxRedirects         = 3
	ProbeMaxContent           = 64 << 10 // bytes of a response searched for an expected content
	ProbeMaxTargets           = 64       // entries of a policy's targets, and of its ports
	// ProbeAnswerGrace is how long past a run's timeout the server waits for its answer before it
	// counts the vantage as unknown for that round.
	ProbeAnswerGrace = 5 * time.Second
)

// ProbeJob is one run of one check. It carries the parameters of its kind and nothing else: there
// is no speed test, no local command, and the secret only when the host allows secrets and the
// check's owner chose this agent.
type ProbeJob struct {
	ID        int64       `json:"id"`    // the run, unique on the server
	Check     int64       `json:"check"` // the check's number, for the agent's log
	Kind      string      `json:"kind"`  // ping, tcp, dns, http, tls
	Params    ProbeParams `json:"params"`
	Secret    string      `json:"secret,omitempty"`
	TimeoutMS int64       `json:"timeout_ms"`
}

// ProbeParams are the parameters a run may carry, by kind. The wire names are those of a check's
// parameters on the server (internal/checkparams).
type ProbeParams struct {
	Address string `json:"address,omitempty"` // ping, tcp, tls
	Port    int    `json:"port,omitempty"`    // tcp, tls

	Name       string `json:"name,omitempty"`        // dns
	RecordType string `json:"record_type,omitempty"` // dns
	Server     string `json:"server,omitempty"`      // dns: host:port, or the host's resolver
	Expected   string `json:"expected,omitempty"`    // dns

	URL             string            `json:"url,omitempty"` // http
	Method          string            `json:"method,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	Body            string            `json:"body,omitempty"`
	ExpectedStatus  string            `json:"expected_status,omitempty"`
	ExpectedContent string            `json:"expected_content,omitempty"`
	ContentMatch    string            `json:"content_match,omitempty"`
	// A value inside a JSON answer (spec 080): a content expectation, run only where the host's
	// file allows content. An agent from before these fields ignores them.
	JSONPath        string `json:"json_path,omitempty"`
	JSONOp          string `json:"json_op,omitempty"`
	JSONValue       string `json:"json_value,omitempty"`
	FollowRedirects *bool  `json:"follow_redirects,omitempty"`
	AuthKind        string `json:"auth_kind,omitempty"`
	AuthUsername    string `json:"auth_username,omitempty"`

	ServerName string `json:"server_name,omitempty"` // tls
	NoticeDays int    `json:"notice_days,omitempty"`
	AlertDays  int    `json:"alert_days,omitempty"`

	TLSCAPEM      string `json:"tls_ca_pem,omitempty"` // http, tls
	TLSSkipVerify bool   `json:"tls_skip_verify,omitempty"`
}

// States of a run, in ProbeResult.State. A refused run says nothing about the target: the server
// counts its vantage as unknown.
const (
	ProbeUp      = "up"
	ProbeDown    = "down"
	ProbeRefused = "refused"
)

// ProbeResult is the agent's answer to a ProbeJob: whether the target answered, how fast, and a
// reason code, never what the target said (ADR-0021).
type ProbeResult struct {
	ID         int64      `json:"id"`
	Check      int64      `json:"check"`
	State      string     `json:"state"`
	DurationMS int64      `json:"duration_ms"`
	Reason     string     `json:"reason,omitempty" i18n:"coded"` // "@code|param…", parameters numbers or dates only
	NotAfter   *time.Time `json:"not_after,omitempty"`           // tls: when the certificate expires
	NoticeDue  bool       `json:"notice_due,omitempty"`          // tls: inside the notice period
}

// States of a policy, in ProbePolicy.State.
const (
	PolicyOn      = "on"
	PolicyOff     = "off"     // no file: the agent runs nothing for the server
	PolicyIgnored = "ignored" // a file the agent would not use; Reason says why
)

// ProbePolicy is what the host's file allows, as the agent read it. The agent sends it after it
// connects and when the file changes; the server shows it and never changes it.
type ProbePolicy struct {
	State         string     `json:"state"`
	Reason        string     `json:"reason,omitempty" i18n:"coded"`
	Path          string     `json:"path,omitempty"`
	Targets       []string   `json:"targets,omitempty"` // ranges and exact names, as written
	Ports         []int      `json:"ports,omitempty"`   // empty: any port
	Kinds         []string   `json:"kinds,omitempty"`
	Allow         ProbeAllow `json:"allow"`
	RunsPerMinute int        `json:"runs_per_minute,omitempty"`
}

// ProbeAllow are the switches of the host's file, all off unless written.
type ProbeAllow struct {
	Secrets   bool `json:"secrets,omitempty"`
	Requests  bool `json:"requests,omitempty"`
	Content   bool `json:"content,omitempty"`
	Loopback  bool `json:"loopback,omitempty"`
	LinkLocal bool `json:"link_local,omitempty"`
	Metadata  bool `json:"metadata,omitempty"`
}
