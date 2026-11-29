// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package query

import (
	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"
)

// Selector is one vector selector of an expression: the metric it reads and the labels it pins to
// a value with "=".
type Selector struct {
	Name   string
	Equals map[string]string
}

// Selectors lists the vector selectors of an expression, so a test can check what a package's
// charts and thresholds read against what the package keeps (spec 031).
func Selectors(qs string) ([]Selector, error) {
	e, err := parser.NewParser(parser.Options{}).ParseExpr(qs)
	if err != nil {
		return nil, err
	}
	var out []Selector
	parser.Inspect(e, func(n parser.Node, _ []parser.Node) error {
		vs, ok := n.(*parser.VectorSelector)
		if !ok {
			return nil
		}
		s := Selector{Name: vs.Name, Equals: map[string]string{}}
		for _, m := range vs.LabelMatchers {
			switch {
			case m.Name == model.MetricNameLabel:
				s.Name = m.Value
			case m.Type == labels.MatchEqual:
				s.Equals[m.Name] = m.Value
			}
		}
		out = append(out, s)
		return nil
	})
	return out, nil
}
