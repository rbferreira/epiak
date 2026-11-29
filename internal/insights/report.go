// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import "time"

// Report is the answer of GET /insights (spec 008, data-model.md). It carries aggregates only.
type Report struct {
	Range       Range       `json:"range"`
	Overview    Overview    `json:"overview"`
	Reliability Reliability `json:"reliability"`
	ByObject    []ObjectRow `json:"by_object"`
	LabelKeys   []string    `json:"label_keys"`
	ByLabel     *ByLabel    `json:"by_label,omitempty"` // only when the request names a label key
	// ProbableCause is how often the probable cause was right, by who wrote it (spec 010, FR-021).
	ProbableCause CauseRates `json:"probable_cause"`
	// PromQL is how often the PromQL suggestions were right (spec 072, FR-014).
	PromQL HitRate `json:"promql"`
}

// Range is the period the report covers and the one it compares with.
type Range struct {
	From         time.Time  `json:"from"`
	To           time.Time  `json:"to"`
	PreviousFrom *time.Time `json:"previous_from"` // nil: no comparison (research R6)
	ClampedFrom  *time.Time `json:"clamped_from"`  // the requested start, when the retention moved it
	Granularity  string     `json:"granularity"`   // hour or day
	TZ           string     `json:"tz"`            // local (Epiak's zone), utc, or an IANA zone name
	Filtered     bool       `json:"filtered"`
}

// Figure is a number and its value over the previous period; nil previous means no comparison.
type Figure struct {
	Value    *float64 `json:"value"`
	Previous *float64 `json:"previous"`
}

// Duration describes a set of durations, in seconds. Nil statistics mean no sample.
type Duration struct {
	MeanS         *float64 `json:"mean_s"`
	MedianS       *float64 `json:"median_s"`
	P90S          *float64 `json:"p90_s"`
	Count         int      `json:"count"`
	PreviousMeanS *float64 `json:"previous_mean_s"`
}

// Overview is the first tab: counts, when incidents happen, what produces them, the noise avoided.
type Overview struct {
	Opened    Figure        `json:"opened"`
	Resolved  Figure        `json:"resolved"`
	OpenNow   int           `json:"open_now"`
	Series    []SeriesPoint `json:"series"`
	ByHour    [24]int       `json:"by_hour"`
	ByWeekday [7]int        `json:"by_weekday"` // 0 is Monday
	// ByWeekdayHour is the heatmap: openings by weekday (0 is Monday) and hour, in the reader's zone.
	ByWeekdayHour [7][24]int      `json:"by_weekday_hour"`
	BySeverity    []SeverityCount `json:"by_severity"`
	TopObjects    []ObjectCount   `json:"top_objects"`
	TopLabels     []LabelCount    `json:"top_labels"`
	Noise         Noise           `json:"noise"`
}

// SeriesPoint is one bucket of incidents opened and resolved.
type SeriesPoint struct {
	Bucket   string `json:"bucket"`
	Opened   int    `json:"opened"`
	Resolved int    `json:"resolved"`
	// PreviousOpened is the openings in the bucket at the same offset of the period before; nil
	// when there is no comparison.
	PreviousOpened *int `json:"previous_opened"`
}

// SeverityCount is the number of incidents opened with one severity.
type SeverityCount struct {
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}

// ObjectCount is the number of incidents opened on one object.
type ObjectCount struct {
	Object string `json:"object"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

// LabelCount is the number of incidents opened on objects carrying one label value.
type LabelCount struct {
	Label string `json:"label"` // key=value
	Count int    `json:"count"`
}

// Noise counts what Epiak's grouping kept from becoming a message (research R3).
type Noise struct {
	ImpactsJoined        Figure `json:"impacts_joined"`
	UnstableChanges      Figure `json:"unstable_changes"`
	UnstableIncidents    Figure `json:"unstable_incidents"`
	ShortFailures        Figure `json:"short_failures"`
	MicroOutageIncidents Figure `json:"micro_outage_incidents"`
	MaintenanceSilenced  Figure `json:"maintenance_silenced"`
	MessagesSent         Figure `json:"messages_sent"`
}

// Reliability is the second tab: how fast incidents are taken and recovered.
type Reliability struct {
	Recover         Duration       `json:"recover"`
	Take            Duration       `json:"take"`
	TakeBySeverity  []SeverityTake `json:"take_by_severity"`
	BetweenFailures Duration       `json:"between_failures"`
	FixDidNotHold   FixStat        `json:"fix_did_not_hold"`
	TakenShare      TakenStat      `json:"taken_share"`
	PerDay          Figure         `json:"per_day"`
	Trend           []TrendPoint   `json:"trend"`
}

// SeverityTake is the time to take and the share taken of one severity.
type SeverityTake struct {
	Severity   string   `json:"severity"`
	Take       Duration `json:"take"`
	TakenShare Figure   `json:"taken_share"`
}

// FixStat is the share of resolutions whose object failed again within 24 hours.
type FixStat struct {
	Figure
	Failed   int `json:"failed"`
	Resolved int `json:"resolved"`
}

// TakenStat is the share of notified incidents someone took.
type TakenStat struct {
	Figure
	Taken    int `json:"taken"`
	Notified int `json:"notified"`
}

// TrendPoint is the mean time to recover and to take in one bucket; nil when nothing was measured.
type TrendPoint struct {
	Bucket       string   `json:"bucket"`
	RecoverMeanS *float64 `json:"recover_mean_s"`
	TakeMeanS    *float64 `json:"take_mean_s"`
}

// ObjectRow is the figures of one root object over the period.
type ObjectRow struct {
	Object        string    `json:"object"`
	Name          string    `json:"name"`
	Incidents     int       `json:"incidents"`
	DownS         float64   `json:"down_s"`
	RecoverMeanS  *float64  `json:"recover_mean_s"`
	BetweenMeanS  *float64  `json:"between_mean_s"`
	FixDidNotHold *float64  `json:"fix_did_not_hold"`
	LastOpenedAt  time.Time `json:"last_opened_at"`
	OpenNow       bool      `json:"open_now"`
	Removed       bool      `json:"removed"`
}

// ByLabel breaks the period down by the values of one label key.
type ByLabel struct {
	Key           string             `json:"key"`
	CarryingShare *float64           `json:"carrying_share"`
	Rows          []LabelRow         `json:"rows"`
	Series        []LabelSeriesPoint `json:"series"`
}

// LabelRow is the figures of the objects carrying one value; a nil value is the objects without
// the key. OpenNow counts those objects with an incident open now.
type LabelRow struct {
	Value         *string  `json:"value"`
	Incidents     int      `json:"incidents"`
	DownS         float64  `json:"down_s"`
	RecoverMeanS  *float64 `json:"recover_mean_s"`
	BetweenMeanS  *float64 `json:"between_mean_s"`
	FixDidNotHold *float64 `json:"fix_did_not_hold"`
	OpenNow       int      `json:"open_now"`
}

// LabelSeriesPoint is one bucket of incidents opened, per value of the top values.
type LabelSeriesPoint struct {
	Bucket string         `json:"bucket"`
	Counts map[string]int `json:"counts"`
}
