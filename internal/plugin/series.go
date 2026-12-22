// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"sort"
	"strings"

	"github.com/rbferreira/epiak/internal/collect"
	"github.com/rbferreira/epiak/internal/store"
)

// MaxSeries is how many series one read of a plugin may write (spec 074, User Story 4).
const MaxSeries = 20000

// Limits of one series' labels, so a plugin cannot make the store carry what it likes (a series over
// them is dropped and counted). host, plugin and id count.
const (
	maxSeriesLabels = 24
	maxLabelText    = 256
)

// Sink is where a plugin's series go: the store, as for the built-in readers.
type Sink interface {
	Appender(ctx context.Context) store.Appender
}

// Sample is one value of a plugin's metrics, with the labels Epiak writes it under as sorted name
// and value pairs, __name__ included.
type Sample struct {
	Labels []string
	Value  float64
}

// Key identifies the sample's series.
func (s Sample) Key() string { return strings.Join(s.Labels, "\xff") }

// SeriesResult is what turning a discovery's metrics into samples kept and left out.
type SeriesResult struct {
	Samples []Sample
	Dropped int // over MaxSeries, a name without the plugin's prefix, too many or too long labels, or an object with no host
}

// SeriesOf turns the metrics of a discovery's objects into samples: names must start with the
// plugin's name and "_", so no plugin writes another source's series; host (the object's host),
// plugin and id are set on each, replacing the plugin's own; at most max are kept. An object whose
// metrics stop parsing keeps the samples read before the error. hostOf maps an object's id to its
// host.
func SeriesOf(plugin string, objs []Object, hostOf map[string]string, max int) SeriesResult {
	var res SeriesResult
	// A metric name has only letters, digits and "_": a plugin named with "-" or "." writes under
	// its name with "_" in their place.
	prefix := strings.NewReplacer("-", "_", ".", "_").Replace(plugin) + "_"
	seen := map[string]bool{}
	for _, o := range objs {
		if o.Metrics == "" {
			continue
		}
		host := hostOf[o.ID]
		_ = collect.ParseText([]byte(o.Metrics), func(pairs []string, v float64) {
			set := map[string]string{}
			for i := 0; i+1 < len(pairs); i += 2 {
				set[pairs[i]] = pairs[i+1]
			}
			if host == "" || !strings.HasPrefix(set["__name__"], prefix) {
				res.Dropped++
				return
			}
			set["host"], set["plugin"], set["id"] = host, plugin, o.ID
			if len(set) > maxSeriesLabels || oversized(set) {
				res.Dropped++
				return
			}
			s := Sample{Labels: sortedPairs(set), Value: v}
			key := s.Key()
			switch {
			case seen[key]: // a repeated series; the first is kept, as Prometheus does
			case len(res.Samples) >= max:
				res.Dropped++
			default:
				seen[key] = true
				res.Samples = append(res.Samples, s)
			}
		})
	}
	return res
}

func oversized(set map[string]string) bool {
	for n, v := range set {
		if len(n) > maxLabelText || len(v) > maxLabelText {
			return true
		}
	}
	return false
}

func sortedPairs(set map[string]string) []string {
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, 2*len(names))
	for _, n := range names {
		out = append(out, n, set[n])
	}
	return out
}
