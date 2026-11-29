// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"errors"
	"io"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/model/textparse"
)

// ParseText reads a body in the Prometheus text format and calls fn with each sample: its labels as
// sorted name and value pairs, the metric name included as __name__, and its value. Timestamps in
// the body are ignored. It stops at the first line that does not parse and returns that error; the
// samples before it have been given to fn (spec 074, plugin metrics).
func ParseText(body []byte, fn func(pairs []string, v float64)) error {
	p, err := textparse.New(body, "text/plain", labels.NewSymbolTable(), textparse.ParserOptions{})
	if p == nil {
		return err
	}
	var lbls labels.Labels
	for {
		entry, err := p.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry != textparse.EntrySeries {
			continue
		}
		_, _, v := p.Series()
		p.Labels(&lbls)
		pairs := make([]string, 0, 2*lbls.Len())
		lbls.Range(func(l labels.Label) { pairs = append(pairs, l.Name, l.Value) })
		fn(pairs, v)
	}
}
