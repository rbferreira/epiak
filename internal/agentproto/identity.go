// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

// Identity is what an agent says its machine is (spec 069, ADR-0017): the server compares it with
// what plugins and people say about hosts, to find one machine known from several places. Sent in
// the heartbeat with the services; absent from agents of before it, which keep working unchanged.
type Identity struct {
	MachineID string   `json:"machine_id,omitempty"` // /etc/machine-id
	Hostname  string   `json:"hostname,omitempty"`
	MACs      []string `json:"macs,omitempty"` // hardware addresses of the physical and virtual NICs, lower case
}

// Limits the server applies to an Identity; the agent stays inside them.
const (
	MaxIdentityMACs = 32
)
