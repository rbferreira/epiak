// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "time"

// MaxEvents is how many HostEvents an agent puts in one report, and how many it keeps while the
// server cannot be reached (spec 087).
const MaxEvents = 50

// Kinds of HostEvent.
const (
	EventReboot = "reboot" // the machine started again; detail "shutdown": clean, unclean or unknown
	// EventShutdown is raised by the server when an agent says its machine is shutting down (spec
	// 116); detail "kind": a Leaving kind.
	EventShutdown = "shutdown"
	EventOOM      = "oom_kill"
	// EventKernelFault is a fault the kernel logged; detail "flag" (warning, oops, soft_lockup,
	// machine_check, bad_page) and, when the log said so, "where" (file:line), "func", "msg" (the
	// kernel's own words, cut) and "release" (the kernel's).
	EventKernelFault = "kernel_fault"
	// Part 2. The server raises these itself from the lists an agent reports: a port opened or
	// closed, and what happened to the firewall.
	EventPortOpened       = "port_opened"
	EventPortClosed       = "port_closed"
	EventFirewallDisabled = "firewall_disabled" // its service stopped
	EventFirewallEnabled  = "firewall_enabled"
	EventFirewallWeakened = "firewall_weakened" // rules removed, or a file gone
	EventFirewallChanged  = "firewall_changed"
)

// Values of the "shutdown" detail of a reboot.
const (
	ShutdownClean   = "clean"
	ShutdownUnclean = "unclean"
	ShutdownUnknown = "unknown"
)

// HostEvent is one thing that happened on the machine (spec 087, FR-009). Key identifies it, so an
// event sent twice is stored once. Detail holds short facts, never sentences: the server cuts every
// value at 64 characters, and the screens word the event in the reader's language.
type HostEvent struct {
	Key    string            `json:"key"`
	At     time.Time         `json:"at"`
	Kind   string            `json:"kind"`
	Detail map[string]string `json:"detail,omitempty" i18n:"data"`
}
