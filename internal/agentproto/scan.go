// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import "time"

// TypeScan asks the agent to scan a range of its own segment (spec 070, ADR-0018). The request
// carries Request.Scan; the agent answers with progress and a final report in Results.Scan. An agent
// that does not know the type ignores it, which is why the server only sends it to an agent that
// announced FeatureScan.
const TypeScan = "scan"

// TypeScanCancel stops the scan the agent is running: Request.Scan.ID names it. The server sends it when
// the list of addresses never scanned changes while the scan runs, and gives the job again with the new
// list. An agent that announced FeatureScanExclude knows it; one that does not ignores it.
const TypeScanCancel = "scan_cancel"

// FeatureScan is the feature of TypeScan, announced in HeaderFeatures.
const FeatureScan = "scan"

// FeatureScanExclude says the agent reads ScanJob.Exclude and leaves those addresses alone (spec
// 106). The server gives a scan with exclusions only to an agent that announced it.
const FeatureScanExclude = "scan_exclude"

// Limits of a scan the agent holds to, whatever the server asks (spec 070, FR-005). They keep a
// compromised or mistaken server from turning agents into a scanner of its choice.
const (
	ScanMaxRate     = 100              // probes per second, the Fast pace
	ScanMaxWait     = 5 * time.Second  // wait for one probe
	ScanMaxPorts    = 200              // ports in the list
	ScanMinPrefix   = 16               // no range larger than a /16
	ScanMaxExclude  = 256              // entries in the list of addresses never scanned
	ScanMaxDevices  = 2000             // devices in one report
	ScanProgressGap = 5 * time.Second  // the most often progress is reported
	ScanStallAfter  = 90 * time.Second // the server ends a scan that reports nothing for this long
)

// ScanJob is what the agent scans: an IPv4 range, the ports to connect to and the pace, which is the
// server's setting sent along with the job.
type ScanJob struct {
	ID     int64  `json:"id"`
	CIDR   string `json:"cidr"`
	Ports  []int  `json:"ports"`
	Rate   int    `json:"rate"`    // probes per second for the whole scan
	WaitMS int    `json:"wait_ms"` // how long one probe waits
	// Exclude are the entries (an address, first-last, or a network) that are never probed.
	Exclude []string `json:"exclude,omitempty"`
}

// Scan report states, in ScanReport.State.
const (
	ScanRunning = "running" // progress only
	ScanDone    = "done"    // Devices holds what answered
	ScanFailed  = "failed"
	ScanRefused = "refused" // the agent would not scan it: Error says why
)

// ScanReport is the agent's answer to TypeScan. Progress reports carry Done and Total only; the
// final one (done) carries the devices, at most ScanMaxDevices.
type ScanReport struct {
	ID      int64        `json:"id"`
	State   string       `json:"state"`
	Done    int          `json:"done"`  // addresses finished
	Total   int          `json:"total"` // addresses to probe
	Devices []ScanDevice `json:"devices,omitempty"`
	Error   string       `json:"error,omitempty" i18n:"coded"` // "@code|…"
}

// ScanDevice is one address that answered.
type ScanDevice struct {
	Address  string   `json:"address"`
	Names    []string `json:"names,omitempty" i18n:"external"`
	MAC      string   `json:"mac,omitempty"`
	Ports    []int    `json:"ports"`
	Pingable bool     `json:"pingable,omitempty"`
}
