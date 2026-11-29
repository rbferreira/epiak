// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "strings"

// TypeDiagnose asks the agent for one of its shipped, read-only diagnostics (spec 045). The
// request names it, and for those that take one, gives a unit name; nothing else can reach the
// host. An agent that predates it ignores the request, which is why the server only sends it to
// an agent whose heartbeat lists the diagnostic.
const TypeDiagnose = "diagnose"

// Diagnostic names.
const (
	DiagDisk      = "disk"
	DiagService   = "service"
	DiagProcesses = "processes"
)

// DiagnosePrefix starts the action name of a diagnostic's run on the server: "diagnose:disk",
// and "diagnose:service:nginx.service" when it has a parameter.
const DiagnosePrefix = "diagnose:"

// DiagnosticOutputMax is the most output of a diagnostic that is kept, in bytes.
const DiagnosticOutputMax = 4 << 10

// Diagnostic is one entry of the fixed catalog.
type Diagnostic struct {
	Name string
	Unit bool // takes a unit name
}

// Diagnostics is the catalog: the only things the agent runs for a diagnose request. No log lines:
// their output is kept on the timeline, and Epiak never stores logs (constitution).
var Diagnostics = []Diagnostic{
	{Name: DiagDisk},
	{Name: DiagService, Unit: true},
	{Name: DiagProcesses},
}

// DiagnosticByName returns the catalog entry called name.
func DiagnosticByName(name string) (Diagnostic, bool) {
	for _, d := range Diagnostics {
		if d.Name == name {
			return d, true
		}
	}
	return Diagnostic{}, false
}

// DiagnosticNames lists the catalog's names, for the heartbeat.
func DiagnosticNames() []string {
	out := make([]string, 0, len(Diagnostics))
	for _, d := range Diagnostics {
		out = append(out, d.Name)
	}
	return out
}

// ValidUnit reports whether s is acceptable as a unit name: 1 to 120 letters, digits and
// . _ : @ -, and not starting with "-" so it can never be read as an option.
func ValidUnit(s string) bool {
	if s == "" || len(s) > 120 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("._:@-", r):
		default:
			return false
		}
	}
	return true
}

// ValidDiagnostic reports whether name and param make a request the catalog allows: a known name,
// a valid unit when it takes one, and no parameter when it does not.
func ValidDiagnostic(name, param string) bool {
	d, ok := DiagnosticByName(name)
	if !ok {
		return false
	}
	if d.Unit {
		return ValidUnit(param)
	}
	return param == ""
}
