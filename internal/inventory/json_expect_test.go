// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"errors"
	"strings"
	"testing"
)

// Spec 080: the JSON expectation of an HTTP check is validated and defaulted when saved.
func TestHTTPJSONExpectationValidation(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	http := func(p Params) Check {
		p.URL = "https://example.com/health"
		return Check{Host: "web1", Name: "j", Type: TypeHTTP, Params: p}
	}
	for name, tc := range map[string]struct {
		p     Params
		field string
	}{
		"op without a path":    {Params{JSONOp: "equals", JSONValue: "x"}, "params.json_path"},
		"value without a path": {Params{JSONValue: "x"}, "params.json_path"},
		"bad path":             {Params{JSONPath: "a..b"}, "params.json_path"},
		"unterminated quote":   {Params{JSONPath: `"a`}, "params.json_path"},
		"unknown op":           {Params{JSONPath: "a", JSONOp: "like", JSONValue: "x"}, "params.json_op"},
		"equals needs a value": {Params{JSONPath: "a", JSONOp: "equals"}, "params.json_value"},
		"exists takes none":    {Params{JSONPath: "a", JSONOp: "exists", JSONValue: "x"}, "params.json_value"},
		"greater needs number": {Params{JSONPath: "a", JSONOp: "greater_than", JSONValue: "many"}, "params.json_value"},
		"value too long":       {Params{JSONPath: "a", JSONOp: "equals", JSONValue: strings.Repeat("x", 201)}, "params.json_value"},
	} {
		_, err := s.CreateCheck(ctx, http(tc.p), "")
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: %v, want %s", name, err, tc.field)
		}
	}
	// A path alone means exists; the three fields are kept, and are dropped from other types.
	c, err := s.CreateCheck(ctx, http(Params{JSONPath: " data.items[0].state "}), "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Params.JSONPath != "data.items[0].state" || c.Params.JSONOp != "exists" || c.Params.JSONValue != "" {
		t.Errorf("defaults: %+v", c.Params)
	}
	got, err := s.GetCheck(ctx, c.ID)
	if err != nil || got.Params.JSONPath != "data.items[0].state" || got.Params.JSONOp != "exists" {
		t.Errorf("stored: %+v %v", got.Params, err)
	}
	second := http(Params{JSONPath: "queue.depth", JSONOp: "less_than", JSONValue: "100"})
	second.Name = "j2"
	c2, err := s.CreateCheck(ctx, second, "")
	if err != nil || c2.Params.JSONValue != "100" || c2.Params.JSONOp != "less_than" {
		t.Errorf("value: %+v %v", c2.Params, err)
	}
	tcp, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "t", Type: TypeTCP, Params: Params{Port: 22, JSONPath: "a"}}, "")
	if err != nil || tcp.Params.JSONPath != "" {
		t.Errorf("a tcp check keeps no JSON expectation: %+v %v", tcp.Params, err)
	}
}
