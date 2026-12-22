// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package healthreport

import "time"

// Content is what one kept page holds. The page and the message are both rendered from it, so
// nothing is written twice. Names in it are as Epiak stores them (the page shows them as data).
type Content struct {
	Kind string    `json:"kind"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	TZ   string    `json:"tz"`
	// BuiltAt is when the page was made: the open incidents are as old as they were then, which for a
	// report of a past period is later than its end.
	BuiltAt time.Time `json:"built_at"`
	// Report is the report's own sections; nil for a check-up on its own.
	Report *Body `json:"report,omitempty"`
	// Checkup is the "about to become a problem" section; nil when the report leaves it out.
	Checkup *Checkup `json:"checkup,omitempty"`
	// Excluded says the report left hosts or labels out, so the page can say so.
	Excluded bool `json:"excluded,omitempty"`
	// Failed says the figures could not be gathered: the page is only a note of it, so a period
	// never goes by without a trace.
	Failed bool `json:"failed,omitempty"`
}

// Body is the health report of a period.
type Body struct {
	Opened       int            `json:"opened"` // incidents opened in the period
	DownS        float64        `json:"down_s"` // time down, summed over the objects
	BySeverity   []SeverityRow  `json:"by_severity"`
	Objects      []ObjectRow    `json:"objects"`            // the ones that failed most, at most 10
	Open         []OpenRow      `json:"open"`               // still open now
	TakenBy      []TakenRow     `json:"taken_by"`           // who took incidents, most first
	NotTaken     int            `json:"not_taken"`          // opened in the period and nobody took
	Intermittent []Intermittent `json:"intermittent"`       // objects that failed again after a fix
	Unstable     int            `json:"unstable,omitempty"` // incidents that ended as unstable (flapping)
	Availability []Availability `json:"availability"`       // the hosts with the lowest, at most 10
	// AvailabilityHosts is how many hosts had an availability to report.
	AvailabilityHosts int `json:"availability_hosts"`
	// AwayS is how long Epiak itself was away in the period (spec 111): not measured, for every
	// host, so the availability is never said over it alone.
	AwayS float64 `json:"away_s,omitempty"`
	// OpenTotal is how many are open now when Open holds fewer: it keeps the most serious ones.
	OpenTotal int `json:"open_total,omitempty"`
}

// awayShown is the time away a report says (spec 111, as the availability screen).
const awayShown = 300

// SeverityRow is incidents opened with one severity.
type SeverityRow struct {
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}

// ObjectRow is one object's figures over the period.
type ObjectRow struct {
	Object    string  `json:"object"`
	Name      string  `json:"name"`
	Incidents int     `json:"incidents"`
	DownS     float64 `json:"down_s"`
	OpenNow   bool    `json:"open_now"`
}

// OpenRow is an incident still open now.
type OpenRow struct {
	ID       int64     `json:"id"`
	Severity string    `json:"severity"`
	Object   string    `json:"object"`
	Name     string    `json:"name"`
	Since    time.Time `json:"since"`
}

// TakenRow is the incidents one person took.
type TakenRow struct {
	By    string `json:"by"`
	Count int    `json:"count"`
}

// Intermittent is an object whose fix did not hold: it failed again within 24 hours of a recovery.
type Intermittent struct {
	Object    string  `json:"object"`
	Name      string  `json:"name"`
	Incidents int     `json:"incidents"`
	Share     float64 `json:"share"` // of its recoveries that did not hold, 0 to 1
}

// Availability is one host's availability over the period, maintenance left out.
type Availability struct {
	Host    string  `json:"host"`
	Percent float64 `json:"percent"`
	DownS   float64 `json:"down_s"`
}

// Checkup is what is about to become a problem. A nil or empty list is a section left out.
type Checkup struct {
	Certificates []Certificate `json:"certificates,omitempty"`
	Disks        []Disk        `json:"disks,omitempty"`
	Backups      []Backup      `json:"backups,omitempty"`
	Disabled     []DisabledRow `json:"disabled,omitempty"`
	Maintenance  []Forgotten   `json:"maintenance,omitempty"`
	Agents       []OldAgent    `json:"agents,omitempty"`
}

// Empty says nothing needs attention.
func (c *Checkup) Empty() bool {
	return c == nil || len(c.Certificates)+len(c.Disks)+len(c.Backups)+len(c.Disabled)+len(c.Maintenance)+len(c.Agents) == 0
}

// Certificate is a TLS check whose certificate expires soon (or already expired).
type Certificate struct {
	Host    string    `json:"host"`
	Check   string    `json:"check"`
	Expires time.Time `json:"expires"`
}

// Disk is a filesystem that is filling up. Percent is how much is used now; FullInDays is how many
// days the last seven predict it holds (0: no forecast, or it does not fill).
type Disk struct {
	Host       string  `json:"host"`
	Mount      string  `json:"mount"`
	Percent    float64 `json:"percent"`
	FullInDays int     `json:"full_in_days,omitempty"`
}

// Backup is a Proxmox guest with no backup for too long.
type Backup struct {
	Host string    `json:"host"`
	ID   string    `json:"id"`
	Last time.Time `json:"last"`
}

// DisabledRow is a check that is switched off.
type DisabledRow struct {
	Host  string `json:"host"`
	Check string `json:"check"`
}

// Forgotten is maintenance with no end that has been on for a long time.
type Forgotten struct {
	Object string    `json:"object"`
	Since  time.Time `json:"since"`
	Note   string    `json:"note,omitempty"`
}

// OldAgent is an agent behind the server's version.
type OldAgent struct {
	Host    string `json:"host"`
	Version string `json:"version"`
}

// openAge is how long an incident has been open on the page: from its opening to when the page was
// built, or to the end of the period for a page that does not say (made before BuiltAt existed).
func (c Content) openAge(since time.Time) time.Duration {
	at := c.To
	if c.BuiltAt.After(at) {
		at = c.BuiltAt
	}
	return at.Sub(since)
}
