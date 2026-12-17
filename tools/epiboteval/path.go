// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// An Assert is one fact about the server after a request, checked with no model: GET a route as an
// administrator, follow At through the answer, and compare what it reaches with Value.
//
// At is a path of fields and filters: "[name=sensor1].stopped_normal" keeps the elements of a list
// whose name is sensor1 and takes their field. A filter is [key=value] or [key!=value]; "null",
// "true", "false" and numbers compare as what they are in the JSON; [2] is the third element of a
// list. A field of a list is taken from
// every element. "@span_s" is the seconds between a window's starts_at and ends_at.
//
// Ops: eq (at least one node, every node equal), ne (at least one node, none equal), contains
// (some node holds the text, or the list holds the element), absent (the path reaches nothing),
// count and atleast (how many nodes, or the length when the path ends at one list; exactly, or at
// least), approx (every node a
// number within Tol of Value) and match (every node is text the regular expression Value matches).
type Assert struct {
	Get   string  `json:"get"`
	At    string  `json:"at"`
	Op    string  `json:"op"`
	Value any     `json:"value"`
	Tol   float64 `json:"tol,omitempty"`
}

// String says an assert the way a failure shows it.
func (a Assert) String() string {
	v, _ := jsonString(a.Value)
	return fmt.Sprintf("GET %s at %q %s %s", a.Get, a.At, a.Op, v)
}

// evalPath follows at through root and returns the nodes it reaches.
func evalPath(root any, at string) ([]any, error) {
	nodes := []any{root}
	for i := 0; i < len(at); {
		switch at[i] {
		case '.':
			i++
		case '[':
			end := strings.IndexByte(at[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("path %q: [ without ]", at)
			}
			spec := at[i+1 : i+end]
			i += end + 1
			if n, err := strconv.Atoi(spec); err == nil { // [2] is the third element
				nodes = indexNodes(nodes, n)
				continue
			}
			key, want, neg := splitFilter(spec)
			if key == "" {
				return nil, fmt.Errorf("path %q: filter %q is not key=value", at, spec)
			}
			nodes = filterNodes(nodes, key, want, neg)
		default:
			j := i
			for j < len(at) && at[j] != '.' && at[j] != '[' {
				j++
			}
			nodes = fieldNodes(nodes, at[i:j])
			i = j
		}
	}
	return nodes, nil
}

func splitFilter(spec string) (key, want string, neg bool) {
	if k, v, ok := strings.Cut(spec, "!="); ok {
		return k, v, true
	}
	k, v, ok := strings.Cut(spec, "=")
	if !ok {
		return "", "", false
	}
	return k, v, false
}

// flatten replaces each list by its elements, one level.
func flatten(nodes []any) []any {
	var out []any
	for _, n := range nodes {
		if l, ok := n.([]any); ok {
			out = append(out, l...)
		} else {
			out = append(out, n)
		}
	}
	return out
}

func indexNodes(nodes []any, n int) []any {
	var out []any
	for _, node := range nodes {
		if l, ok := node.([]any); ok && n >= 0 && n < len(l) {
			out = append(out, l[n])
		}
	}
	return out
}

func filterNodes(nodes []any, key, want string, neg bool) []any {
	var out []any
	for _, n := range flatten(nodes) {
		obj, ok := n.(map[string]any)
		if !ok {
			continue
		}
		got, present := obj[key]
		if !present {
			got = nil
		}
		if (text(got) == want) != neg {
			out = append(out, n)
		}
	}
	return out
}

func fieldNodes(nodes []any, name string) []any {
	var out []any
	for _, n := range flatten(nodes) {
		obj, ok := n.(map[string]any)
		if !ok {
			continue
		}
		if name == "@span_s" {
			if d, ok := spanSeconds(obj); ok {
				out = append(out, d)
			}
			continue
		}
		if v, ok := obj[name]; ok {
			out = append(out, v)
		}
	}
	return out
}

func spanSeconds(obj map[string]any) (float64, bool) {
	a, _ := obj["starts_at"].(string)
	b, _ := obj["ends_at"].(string)
	ta, err1 := time.Parse(time.RFC3339Nano, a)
	tb, err2 := time.Parse(time.RFC3339Nano, b)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return tb.Sub(ta).Seconds(), true
}

// text is how a filter compares a JSON value.
func text(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	s, _ := jsonString(v)
	return s
}

// equal compares two JSON values, numbers as numbers whatever their Go type.
func equal(a, b any) bool {
	if fa, ok := number(a); ok {
		fb, ok := number(b)
		return ok && fa == fb
	}
	return reflect.DeepEqual(a, b)
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

// check runs one op over the nodes. When it fails, got says what was found.
func check(nodes []any, op string, value any, tol float64) (ok bool, got string, err error) {
	show := func() string {
		s, _ := jsonString(nodes)
		return cut(s, 300)
	}
	switch op {
	case "absent":
		return len(nodes) == 0, show(), nil
	case "count":
		n := len(nodes)
		if l, isList := onlyList(nodes); isList {
			n = len(l)
		}
		want, isNum := number(value)
		if !isNum {
			return false, "", fmt.Errorf("count needs a number")
		}
		return float64(n) == want, strconv.Itoa(n), nil
	case "atleast":
		n := len(nodes)
		if l, isList := onlyList(nodes); isList {
			n = len(l)
		}
		want, isNum := number(value)
		if !isNum {
			return false, "", fmt.Errorf("atleast needs a number")
		}
		return float64(n) >= want, strconv.Itoa(n), nil
	case "eq":
		if len(nodes) == 0 {
			return false, "nothing at that path", nil
		}
		for _, n := range nodes {
			if !equal(n, value) {
				return false, show(), nil
			}
		}
		return true, "", nil
	case "ne":
		if len(nodes) == 0 {
			return false, "nothing at that path", nil
		}
		for _, n := range nodes {
			if equal(n, value) {
				return false, show(), nil
			}
		}
		return true, "", nil
	case "contains":
		want, isText := value.(string)
		for _, n := range nodes {
			switch x := n.(type) {
			case string:
				if isText && strings.Contains(strings.ToLower(x), strings.ToLower(want)) {
					return true, "", nil
				}
			case []any:
				for _, e := range x {
					if equal(e, value) {
						return true, "", nil
					}
				}
			}
		}
		return false, show(), nil
	case "approx":
		want, isNum := number(value)
		if !isNum {
			return false, "", fmt.Errorf("approx needs a number")
		}
		if len(nodes) == 0 {
			return false, "nothing at that path", nil
		}
		for _, n := range nodes {
			f, isNum := number(n)
			if !isNum || math.Abs(f-want) > tol {
				return false, show(), nil
			}
		}
		return true, "", nil
	case "match":
		pat, isText := value.(string)
		if !isText {
			return false, "", fmt.Errorf("match needs a regular expression")
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return false, "", err
		}
		if len(nodes) == 0 {
			return false, "nothing at that path", nil
		}
		for _, n := range nodes {
			s, isText := n.(string)
			if !isText || !re.MatchString(s) {
				return false, show(), nil
			}
		}
		return true, "", nil
	}
	return false, "", fmt.Errorf("unknown op %q", op)
}

// onlyList is the list when the path ended at exactly one.
func onlyList(nodes []any) ([]any, bool) {
	if len(nodes) != 1 {
		return nil, false
	}
	l, ok := nodes[0].([]any)
	return l, ok
}

// run evaluates the assert against a decoded answer.
func (a Assert) run(body any) (ok bool, got string, err error) {
	nodes, err := evalPath(body, a.At)
	if err != nil {
		return false, "", err
	}
	return check(nodes, a.Op, a.Value, a.Tol)
}
