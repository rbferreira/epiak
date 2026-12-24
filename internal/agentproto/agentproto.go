// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package agentproto holds the wire types shared by epiak-agent and the server
// (contracts/agent-protocol.md of spec 003). It imports only the standard library, so neither
// side pulls the other's dependencies through it.
package agentproto

import "time"

// ServerName is the TLS server name agents use after enrollment. The server answers it with a
// certificate of the agent CA (research R4). .invalid never resolves (RFC 2606).
const ServerName = "agents.epiak.invalid"

// Paths on the server's HTTPS port.
const (
	PathInstallScript = "/install.sh"
	PathDownload      = "/agent/v1/download/" // + "linux-<arch>" or "linux-<arch>.sha256"
	PathEnroll        = "/agent/v1/enroll"
	PathRenew         = "/agent/v1/renew"
	PathStream        = "/agent/v1/stream"
	PathHeartbeat     = "/agent/v1/heartbeat"
	PathWrite         = "/agent/v1/write"
	PathResults       = "/agent/v1/results"
)

// Headers every agent request carries, so the server knows the agent's build before any body.
const (
	HeaderVersion = "Epiak-Agent-Version"
	HeaderArch    = "Epiak-Agent-Arch"
	// HeaderTrial marks the stream of an update's trial (research R14): the server answers the
	// hello and leaves it at that, since the binary is not yet in place. Servers and agents of the
	// release before ignore it and old agents do not send it.
	HeaderTrial = "X-Epiak-Trial"
)

// Timing of the protocol.
const (
	HeartbeatInterval = 15 * time.Second
	LivenessTimeout   = 60 * time.Second // no heartbeat or write: the agent is failing
	MaxBackoff        = 60 * time.Second
	TokenLifetime     = time.Hour
	CertLifetime      = 90 * 24 * time.Hour
	RenewAfter        = 60 * 24 * time.Hour
	TrialTimeout      = 60 * time.Second
)

// Architectures the agent is built for.
var Arches = []string{"amd64", "arm64"}

// Error codes in Error.Code.
const (
	CodeEnrollmentRefused    = "enrollment_refused"     // unknown, used or expired token: one answer for all three
	CodeCertificateRefused   = "certificate_refused"    // no client certificate, or not the host's current one
	CodeAgentBinariesMissing = "agent_binaries_missing" // the server has no binary for that architecture
	CodeVersionRefused       = "version_refused"        // neither the server's version nor the previous minor
	CodeBadRequest           = "bad_request"
	CodeSeriesLimit          = "series_limit"
)

// Error is the body of every refusal on the agent routes.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// EnrollRequest exchanges a token and a certificate request for a certificate.
type EnrollRequest struct {
	Token   string `json:"token"`
	CSR     string `json:"csr"` // PEM
	Version string `json:"version"`
	Arch    string `json:"arch"`
}

// RenewRequest asks, over mutual TLS, for a new certificate before the current one expires.
type RenewRequest struct {
	CSR string `json:"csr"` // PEM
}

// Certificate answers enroll and renew.
type Certificate struct {
	Certificate string    `json:"certificate"` // PEM
	CA          string    `json:"ca"`          // PEM of the agent CA
	Host        string    `json:"host"`
	RenewAfter  time.Time `json:"renew_after"`
}

// Hello is the first line of the stream.
type Hello struct {
	Type          string `json:"type"` // always "hello"
	ServerVersion string `json:"server_version"`
	Accepted      bool   `json:"accepted"`
}

// Request types on the stream after the hello.
const (
	TypeHello     = "hello"
	TypeRunAction = "run_action"
	TypeUpdate    = "update"
	TypeReload    = "reload"
	TypePackage   = "package"
)

// Request is one line of the stream after the hello. Which fields are set depends on Type; an
// agent ignores any field its type does not use, so a run_action names an action and nothing else
// (FR-014).
type Request struct {
	Type string `json:"type"`

	RunID  int64  `json:"run_id,omitempty"` // run_action
	Action string `json:"action,omitempty"` // run_action

	UpdateID int64  `json:"update_id,omitempty"` // update
	Version  string `json:"version,omitempty"`   // update
	SHA256   string `json:"sha256,omitempty"`    // update, hex

	Package *Package `json:"package,omitempty"` // package

	Diagnostic  string `json:"diagnostic,omitempty"`   // diagnose (spec 045), with RunID
	Param       string `json:"param,omitempty"`        // diagnose: a unit name, when the diagnostic takes one
	UninstallID int64  `json:"uninstall_id,omitempty"` // uninstall (spec 059)

	Scan *ScanJob `json:"scan,omitempty"` // scan (spec 070)

	Probe *ProbeJob `json:"probe,omitempty"` // probe (spec 092)
}

// Package is what the agent runs and keeps for its host's monitoring package (spec 005,
// research R4). An empty package (no collectors, no rules) sends only the heartbeat, the checks
// and the failed units.
type Package struct {
	ID         string     `json:"id"`
	Version    int        `json:"version"`
	Collectors []string   `json:"collectors"`
	Keep       []KeepRule `json:"keep"`
}

// KeepRule is one rule of a package's keep list, as internal/keep reads it: the wire type stays
// standard library only.
type KeepRule struct {
	Name  string            `json:"name"`
	Match map[string]string `json:"match,omitempty"`
	Drop  map[string]string `json:"drop,omitempty"`
}

// PackageResult says whether the agent applied a package; on an error it keeps the one it had.
type PackageResult struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Applied bool   `json:"applied"`
	Error   string `json:"error,omitempty" i18n:"external"`
}

// Buffer states in Heartbeat.Buffer.
const (
	BufferOK          = "ok"
	BufferBuffering   = "buffering"
	BufferUnavailable = "unavailable"
)

// Heartbeat is sent every HeartbeatInterval.
type Heartbeat struct {
	Version       string    `json:"version"`
	Time          time.Time `json:"time"` // the agent's clock, for the skew (research R16)
	Buffer        string    `json:"buffer"`
	BufferedBytes int64     `json:"buffered_bytes"`
	// Services lists the known services found running (spec 005, research R6), from a short fixed
	// list; sent after a start and once an hour, absent otherwise.
	Services []string `json:"services,omitempty"`
	// Diagnostics lists the diagnostics the agent can run (spec 045), sent with Services. An
	// agent from before it never sends it.
	Diagnostics []string `json:"diagnostics,omitempty"`
	// Identity is the machine's identifiers (spec 069), sent with Services.
	Identity *Identity `json:"identity,omitempty"`
	// Leaving is set on the last heartbeat of an agent stopped because its system is shutting down
	// (spec 116, FR-010). An older agent never sends it; an older server ignores it.
	Leaving *Leaving `json:"leaving,omitempty"`
}

// Leaving says the machine is shutting down, and how.
type Leaving struct {
	Kind string `json:"kind"` // LeaveReboot, LeavePoweroff, LeaveHalt, LeaveKexec or LeaveUnknown
}

// Kinds of Leaving. A kind the server does not know reads as LeaveUnknown.
const (
	LeaveReboot   = "reboot"
	LeavePoweroff = "poweroff"
	LeaveHalt     = "halt"
	LeaveKexec    = "kexec"
	LeaveUnknown  = "unknown"
)

// LeaveKind is kind when it is one of the known kinds, LeaveUnknown otherwise.
func LeaveKind(kind string) string {
	switch kind {
	case LeaveReboot, LeavePoweroff, LeaveHalt, LeaveKexec:
		return kind
	}
	return LeaveUnknown
}

// LeaveReturns says whether a machine leaving this way is expected back by itself.
func LeaveReturns(kind string) bool { return kind == LeaveReboot || kind == LeaveKexec }

// Results carries everything the agent reports besides metrics. Every part is optional.
type Results struct {
	Checks  []CheckResult  `json:"checks,omitempty"`
	Actions []ActionResult `json:"actions,omitempty"`
	// Files is the complete list each time it is sent. Absent (nil) means "unchanged"; an empty
	// list means the host defines nothing, and the server removes what it had.
	Files   []File         `json:"files,omitzero"`
	Gaps    []Gap          `json:"gaps,omitempty"`
	Update  *UpdateResult  `json:"update,omitempty"`
	Package *PackageResult `json:"package,omitempty"`
	// Uninstall answers TypeUninstall (spec 059).
	Uninstall *UninstallResult `json:"uninstall,omitempty"`
	// Connections is the host's outbound TCP traffic of the last window (spec 064), a capped
	// aggregate; absent from agents that do not report it.
	Connections []Connection `json:"connections,omitempty"`
	// Scan answers TypeScan (spec 070): progress, then the devices found.
	Scan *ScanReport `json:"scan,omitempty"`
	// Containers is the host's container list (spec 081), complete each time it is sent; absent
	// means unchanged.
	Containers *ContainerReport `json:"containers,omitempty"`
	// Events are one-off happenings on the machine (spec 087): a reboot, an OOM kill. An agent
	// sends each until the server has taken it; a server from before this field ignores it.
	Events []HostEvent `json:"events,omitempty"`
	// Listeners is the host's complete list of listening sockets and Firewall what it says of its
	// firewall (spec 087, part 2), each sent when it changes and after a connection; absent means
	// unchanged. A server from before them ignores both.
	Listeners *ListenerReport `json:"listeners,omitempty"`
	Firewall  *FirewallReport `json:"firewall,omitempty"`
	// Services is the host's complete list of services (spec 118), sent when it changes and after a
	// connection; absent means unchanged. A server from before it ignores it.
	Services *ServiceReport `json:"services,omitempty"`
	// Probes answer TypeProbe (spec 092): the runs of server checks the agent made from its host,
	// beside Checks, the host's own. A server from before this field ignores it.
	Probes []ProbeResult `json:"probes,omitempty"`
	// ProbePolicy is what the host's /etc/epiak/vantage.yaml allows, sent after a connection and
	// when the file changes; absent means unchanged.
	ProbePolicy *ProbePolicy `json:"probe_policy,omitempty"`
}

// MaxConnections is how many entries an agent puts in one report of Results.Connections.
const MaxConnections = 200

// Connection is the outbound traffic from this host to one remote address and port: the most
// connections seen at once in the window.
type Connection struct {
	Remote string `json:"remote"` // an IP address
	Port   int    `json:"port"`
	Max    int    `json:"max"`
}

// CheckResult is one run of a local check.
type CheckResult struct {
	Name       string    `json:"name"`
	At         time.Time `json:"at"`
	ExitCode   int       `json:"exit_code"` // -1 when it timed out or could not start
	TimedOut   bool      `json:"timed_out,omitempty"`
	DurationMS int64     `json:"duration_ms"`
	Output     string    `json:"output" i18n:"external"` // first 4 KiB of combined output
	Value      *float64  `json:"value,omitempty"`        // the output, when it is one number
}

// Action run states, in ActionResult.State and on the server's runs.
const (
	ActionRunning  = "running"
	ActionDone     = "done"
	ActionTimedOut = "timed_out"
	ActionRefused  = "refused"
)

// ActionResult reports a run requested on the stream.
type ActionResult struct {
	RunID    int64  `json:"run_id"`
	State    string `json:"state"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty" i18n:"external"`
}

// File states.
const (
	FileLoaded  = "loaded"
	FileIgnored = "ignored"
)

// File is one file of /etc/epiak/actions.d/ as the agent read it.
type File struct {
	Path    string        `json:"path"`
	State   string        `json:"state"`
	Reason  string        `json:"reason,omitempty" i18n:"coded"` // why it was ignored
	Checks  []LocalCheck  `json:"checks,omitempty"`
	Actions []LocalAction `json:"actions,omitempty"`
}

// LocalCheck is a check a file defines.
type LocalCheck struct {
	Name     string `json:"name"`
	Run      string `json:"run"`
	EveryS   int64  `json:"every_s"`
	TimeoutS int64  `json:"timeout_s"`
}

// LocalAction is an action a file defines. Its command stays on the host.
type LocalAction struct {
	Name     string `json:"name"`
	TimeoutS int64  `json:"timeout_s"`
}

// Gap is buffered data the agent had to drop.
type Gap struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Samples int64     `json:"samples"`
}

// Update states in UpdateResult.State.
const (
	UpdateDownloading = "downloading"
	UpdateTrial       = "trial"
	UpdateDone        = "done"
	UpdateFailed      = "failed"
)

// UpdateResult reports the progress of an update request.
type UpdateResult struct {
	UpdateID int64  `json:"update_id"`
	State    string `json:"state"`
	Error    string `json:"error,omitempty" i18n:"coded"` // "@code|param|…" from this version on; plain text from older agents
}
