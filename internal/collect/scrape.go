// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"
	"github.com/prometheus/prometheus/model/value"

	"github.com/rbferreira/epiak/internal/keep"
	"github.com/rbferreira/epiak/internal/store"
)

// staleNaN marks a series that disappeared, so queries stop drawing it at once instead of
// carrying its last value for five minutes (the Prometheus staleness model).
var staleNaN = math.Float64frombits(value.StaleNaN)

// Metadata describes a metric family, from the exporter's TYPE, HELP and UNIT lines.
type Metadata struct {
	Type string `json:"type"`
	Help string `json:"help"`
	Unit string `json:"unit"`
}

// filter decides which series are kept: by metric name, the target's own choice (spec 001
// clarification); and series by series for the families of node_exporter and windows_exporter, the
// host's package (spec 005, research R5; spec 022).
type filter struct {
	byName   bool // the target filters by name
	keep     bool // true: keep only matches; false: drop matches
	patterns []string
	pkg      *keep.Set // the host's package; nil keeps every series of those exporters
}

func newFilter(mode string, patterns []string, pkg *keep.Set) *filter {
	f := &filter{pkg: pkg}
	switch mode {
	case "keep":
		f.byName, f.keep, f.patterns = true, true, patterns
	case "drop":
		f.byName, f.keep, f.patterns = true, false, patterns
	}
	if !f.byName && pkg == nil {
		return nil
	}
	return f
}

// packageFamily reports whether a metric belongs to an exporter the packages' keep rules name:
// node_exporter's (the Linux package) and windows_exporter's (the Windows package, including its
// windows_exporter_* series). The rules name only these, so the exporter's other families (Go
// runtime, promhttp) and any other exporter answer to the target's filter alone.
func packageFamily(name string) bool {
	return strings.HasPrefix(name, "node_") || strings.HasPrefix(name, "windows_")
}

// allowsSeries reports whether a series is stored: the target's filter by name, then, for the
// families of packageFamily, the host's package.
func (f *filter) allowsSeries(lbls labels.Labels) bool {
	name := lbls.Get(model.MetricNameLabel)
	if !f.allows(name) {
		return false
	}
	if f != nil && f.pkg != nil && packageFamily(name) {
		return f.pkg.Keep(name, lbls.Get)
	}
	return true
}

// allows reports whether a series with this metric name is stored. Patterns use * as a wildcard
// for any run of characters; metric names never contain path separators, so path.Match fits.
func (f *filter) allows(name string) bool {
	if f == nil || !f.byName {
		return true
	}
	for _, p := range f.patterns {
		if ok, _ := path.Match(p, name); ok {
			return f.keep
		}
	}
	return !f.keep
}

// scrapeResult is what one collection produced, for the status and the synthetic series.
type scrapeResult struct {
	offered, kept int
	limitHit      bool
	metadata      map[string]Metadata
}

// ingest parses an exposition body and appends the kept series at timestamp ts.
// targetLabels (job, instance and the target's extra labels) are set on every series; an
// exporter label with the same name is kept as exported_<name>, as Prometheus does.
// Native histograms are not stored in v1 and are skipped.
func ingest(app store.Appender, body []byte, contentType string, ts int64, targetLabels labels.Labels,
	f *filter, limit int, seen map[string]labels.Labels) (scrapeResult, error) {
	res := scrapeResult{metadata: map[string]Metadata{}}
	p, err := textparse.New(body, contentType, labels.NewSymbolTable(), textparse.ParserOptions{})
	if p == nil {
		return res, fmt.Errorf("unsupported content type %q: %w", contentType, err)
	}
	var lbls labels.Labels
	for {
		entry, err := p.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return res, fmt.Errorf("parse: %w", err)
		}
		switch entry {
		case textparse.EntryType:
			name, typ := p.Type()
			m := res.metadata[string(name)]
			m.Type = string(typ)
			res.metadata[string(name)] = m
		case textparse.EntryHelp:
			name, help := p.Help()
			m := res.metadata[string(name)]
			m.Help = string(help)
			res.metadata[string(name)] = m
		case textparse.EntryUnit:
			name, unit := p.Unit()
			m := res.metadata[string(name)]
			m.Unit = string(unit)
			res.metadata[string(name)] = m
		case textparse.EntrySeries:
			res.offered++
			// The exporter's own timestamp is ignored: every sample of a collection gets the
			// collection time, which keeps series aligned and avoids out-of-order rejects.
			_, _, v := p.Series()
			p.Labels(&lbls)
			if !f.allowsSeries(lbls) {
				continue
			}
			if limit > 0 && res.kept >= limit {
				res.limitHit = true
				continue
			}
			final := withTargetLabels(lbls, targetLabels)
			key := final.String()
			if _, dup := seen[key]; dup {
				continue // a repeated series in one body; keep the first, as Prometheus does
			}
			seen[key] = final
			if _, err := app.Append(0, final, ts, v); err == nil {
				res.kept++ // a sample the storage refuses, out of its window, is not kept
			}
		}
	}
	return res, nil
}

func withTargetLabels(series, target labels.Labels) labels.Labels {
	b := labels.NewBuilder(series)
	target.Range(func(l labels.Label) {
		if existing := series.Get(l.Name); existing != "" {
			b.Set("exported_"+l.Name, existing)
		}
		b.Set(l.Name, l.Value)
	})
	return b.Labels()
}

// markStale appends a stale marker for every series in prev that is not in cur.
func markStale(app store.Appender, prev, cur map[string]labels.Labels, ts int64) {
	for key, l := range prev {
		if _, ok := cur[key]; !ok {
			_, _ = app.Append(0, l, ts, staleNaN)
		}
	}
}

// syntheticSeries are the series Prometheus adds for every target; dashboards rely on "up".
func appendSynthetic(app store.Appender, target labels.Labels, ts int64, up bool, dur time.Duration, res scrapeResult) {
	upValue := 0.0
	if up {
		upValue = 1
	}
	for name, v := range map[string]float64{
		"up":                                    upValue,
		"scrape_duration_seconds":               dur.Seconds(),
		"scrape_samples_scraped":                float64(res.offered),
		"scrape_samples_post_metric_relabeling": float64(res.kept),
	} {
		b := labels.NewBuilder(target)
		b.Set(model.MetricNameLabel, name)
		_, _ = app.Append(0, b.Labels(), ts, v)
	}
}

// acceptHeader asks for OpenMetrics first, then the classic text format.
const acceptHeader = "application/openmetrics-text;version=1.0.0;q=0.75,text/plain;version=0.0.4;q=0.5,*/*;q=0.1"

// trimContentType keeps a content type usable by textparse when an exporter sends none.
func trimContentType(ct string) string {
	if strings.TrimSpace(ct) == "" {
		return "text/plain"
	}
	return ct
}
