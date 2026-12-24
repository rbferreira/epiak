// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "time"

// ServiceReportVersion is the version of ServiceReport this build writes (spec 118). A server reads
// the versions it knows and ignores a later one; a server from before spec 118 ignores
// Results.Services, as JSON decoding drops unknown fields.
const ServiceReportVersion = 1

// MaxServices is how many services an agent puts in one report, the failed ones first; the rest are
// counted in ServiceReport.Omitted. A server refuses a report that lists more.
const MaxServices = 512

// ServiceReport is the complete list of a host's services as the agent last read them (spec 118,
// FR-001): sent when it changes and after every connection. A round in which the init system could
// not be asked sends nothing, so the server keeps the last list. It adds no series.
type ServiceReport struct {
	Version  int       `json:"v"`
	At       time.Time `json:"at"`
	Services []Service `json:"services"`
	Omitted  int       `json:"omitted,omitempty"` // services past MaxServices, not listed
}

// Service is one service of the host: its unit's name as the series of unit_failed and task_failed
// label it ("backup.service" under systemd, "nginx" under OpenRC), its state as the init system says
// it, and whether a timer starts it. Nothing else of the unit leaves the host.
type Service struct {
	Unit      string `json:"unit"`
	State     string `json:"state"`
	Scheduled bool   `json:"scheduled,omitempty"`
}
