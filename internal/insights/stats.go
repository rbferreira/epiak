// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package insights

import (
	"math"
	"slices"
)

// percentile is the nearest-rank percentile of sorted samples: a value that really occurred
// (research R5).
func percentile(sorted []float64, p float64) float64 {
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

// duration describes samples in seconds; the statistics stay nil without a sample.
func duration(samples []float64) Duration {
	d := Duration{Count: len(samples)}
	if len(samples) == 0 {
		return d
	}
	sorted := slices.Sorted(slices.Values(samples))
	d.MeanS, d.MedianS, d.P90S = num(mean(sorted)), num(percentile(sorted, 0.5)), num(percentile(sorted, 0.9))
	return d
}

func mean(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

// meanOrNil is the mean of samples, nil without one.
func meanOrNil(v []float64) *float64 {
	if len(v) == 0 {
		return nil
	}
	return num(mean(v))
}

// ratio is part/whole, nil when whole is zero.
func ratio(part, whole int) *float64 {
	if whole == 0 {
		return nil
	}
	return num(float64(part) / float64(whole))
}

func num(v float64) *float64 { return &v }
