// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package jsonexpect judges a value inside a JSON document (spec 080): a path of keys and array
// indexes, a comparison and a value. It is the standard library only, and bounded: a document
// nested deeper than MaxDepth is refused before it is decoded, and a path has at most MaxSteps
// steps.
package jsonexpect

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits.
const (
	MaxDepth     = 64  // levels of arrays and objects in the document
	MaxSteps     = 16  // steps in a path
	MaxPathLen   = 256 // characters of a path
	MaxValueLen  = 200 // characters of the value to compare with
	MaxFoundRune = 100 // characters of what was found that a reason carries
	maxIndex     = 1_000_000
)

// Comparisons.
const (
	Exists      = "exists"
	Equals      = "equals"
	NotEquals   = "not_equals"
	Contains    = "contains"
	GreaterThan = "greater_than"
	LessThan    = "less_than"
)

// Ops lists the comparisons, in the order the editor shows them.
var Ops = []string{Exists, Equals, NotEquals, Contains, GreaterThan, LessThan}

// Step is one move into a document: an object key, or an array index when IsIndex.
type Step struct {
	Key     string
	Index   int
	IsIndex bool
}

// ErrPath is returned for a path that does not parse.
var ErrPath = errors.New("jsonexpect: invalid path")

// ParsePath reads "data.items[0].state", `"build.number"` or `[0].id`. A key with a dot, a bracket
// or a quote in it is written in double quotes, where \" and \\ are the only escapes.
func ParsePath(p string) ([]Step, error) {
	if p == "" || utf8.RuneCountInString(p) > MaxPathLen || !utf8.ValidString(p) {
		return nil, ErrPath
	}
	var steps []Step
	i := 0
	for i < len(p) {
		if len(steps) >= MaxSteps {
			return nil, ErrPath
		}
		switch {
		case p[i] == '[':
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				return nil, ErrPath
			}
			n, err := strconv.Atoi(p[i+1 : i+end])
			if err != nil || n < 0 || n > maxIndex || strings.HasPrefix(p[i+1:i+end], "+") {
				return nil, ErrPath
			}
			steps = append(steps, Step{Index: n, IsIndex: true})
			i += end + 1
		case p[i] == '.' && len(steps) > 0:
			i++
			if i >= len(p) || p[i] == '.' || p[i] == '[' {
				return nil, ErrPath
			}
			key, n, err := readKey(p[i:])
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{Key: key})
			i += n
		case len(steps) == 0:
			key, n, err := readKey(p[i:])
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{Key: key})
			i += n
		default:
			return nil, ErrPath
		}
	}
	return steps, nil
}

// readKey reads one key at the start of s and returns it with the characters it took.
func readKey(s string) (string, int, error) {
	if s[0] == '"' {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				if i+1 >= len(s) || (s[i+1] != '"' && s[i+1] != '\\') {
					return "", 0, ErrPath
				}
				b.WriteByte(s[i+1])
				i++
			case '"':
				if b.Len() == 0 {
					return "", 0, ErrPath
				}
				return b.String(), i + 1, nil
			default:
				b.WriteByte(s[i])
			}
		}
		return "", 0, ErrPath
	}
	n := strings.IndexAny(s, ".[]\"")
	if n < 0 {
		n = len(s)
	}
	if n == 0 || strings.ContainsAny(s[:n], " \t\r\n") {
		return "", 0, ErrPath
	}
	return s[:n], n, nil
}

// ValidValue says whether value can be compared with by op: a number for the order comparisons,
// something to compare with for the others, nothing for exists.
func ValidValue(op, value string) bool {
	if utf8.RuneCountInString(value) > MaxValueLen || !utf8.ValidString(value) {
		return false
	}
	switch op {
	case Exists:
		return value == ""
	case GreaterThan, LessThan:
		_, ok := number(value)
		return ok
	}
	return value != ""
}

// decimal is the one shape of number the editor and the server both accept: digits with an optional
// sign, fraction and exponent. No hex, no "inf", no underscores, no blank.
var decimal = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

// maxExponent bounds the power of ten of a number, so a document cannot ask for a huge integer.
const maxExponent = 1000

// number reads a decimal exactly, as a fraction: 9007199254740993 is not 9007199254740992 here.
func number(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if !decimal.MatchString(s) {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(strings.TrimLeft(s[i+1:], "+"))
		if err != nil || e > maxExponent || e < -maxExponent {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(s)
	return r, ok
}

// Verdict is what a body made of an expectation.
type Verdict int

// Verdicts.
const (
	Met      Verdict = iota
	NotJSON          // the body is not one JSON document, or is nested too deeply
	Missing          // the path leads nowhere
	Mismatch         // the value is there and is not what was expected
)

// Judge decodes body once and checks the expectation. Found is the value at the path, shortened to
// MaxFoundRune characters, for Mismatch.
func Judge(body []byte, path []Step, op, value string) (v Verdict, found string) {
	v, found = JudgeValue(body, path, op, value)
	if v != Mismatch {
		found = ""
	}
	return v, found
}

// JudgeValue is Judge, and carries the value at the path even when the expectation holds: a test
// in the editor shows what the path finds before anything is saved (spec 088).
func JudgeValue(body []byte, path []Step, op, value string) (v Verdict, found string) {
	if tooDeep(body) {
		return NotJSON, ""
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return NotJSON, ""
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // anything after the document
		return NotJSON, ""
	}
	cur := doc
	for _, st := range path {
		switch c := cur.(type) {
		case map[string]any:
			next, ok := c[st.Key]
			if st.IsIndex || !ok {
				return Missing, ""
			}
			cur = next
		case []any:
			if !st.IsIndex || st.Index >= len(c) {
				return Missing, ""
			}
			cur = c[st.Index]
		default:
			return Missing, ""
		}
	}
	if op == "" || op == Exists || compare(cur, op, value) {
		return Met, Show(cur)
	}
	return Mismatch, Show(cur)
}

// tooDeep says whether the document nests arrays or objects deeper than MaxDepth. It reads the
// bytes once and tracks strings, so brackets inside text do not count.
func tooDeep(b []byte) bool {
	depth, inString := 0, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inString:
			switch c {
			case '\\':
				i++
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '[' || c == '{':
			depth++
			if depth > MaxDepth {
				return true
			}
		case c == ']' || c == '}':
			depth--
		}
	}
	return false
}

func compare(got any, op, want string) bool {
	switch op {
	case Equals:
		return equal(got, want)
	case NotEquals:
		return !equal(got, want)
	case Contains:
		switch g := got.(type) {
		case string:
			return strings.Contains(g, want)
		case []any:
			for _, e := range g {
				if equal(e, want) {
					return true
				}
			}
		case map[string]any:
			_, ok := g[want]
			return ok
		}
		return false
	case GreaterThan, LessThan:
		n, ok := got.(json.Number)
		if !ok {
			return false
		}
		a, oka := number(n.String())
		b, okb := number(want)
		if !oka || !okb {
			return false
		}
		if op == GreaterThan {
			return a.Cmp(b) > 0
		}
		return a.Cmp(b) < 0
	}
	return false
}

// equal compares a decoded value with the text written in the check: strings as they are, numbers
// as numbers (exactly), true, false and null by name, arrays and objects by what they hold: the
// written text is read as JSON, numbers are numbers and the order of an object's keys does not matter.
func equal(got any, want string) bool {
	switch g := got.(type) {
	case string:
		return g == want
	case json.Number:
		a, oka := number(g.String())
		b, okb := number(want)
		return oka && okb && a.Cmp(b) == 0
	case bool:
		return strconv.FormatBool(g) == want
	case nil:
		return want == "null"
	}
	dec := json.NewDecoder(strings.NewReader(want))
	dec.UseNumber()
	var w any
	if dec.Decode(&w) != nil {
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false
	}
	return same(got, w)
}

// same compares two decoded values: numbers by value, objects by key, arrays by position.
func same(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		ra, oka := number(x.String())
		rb, okb := number(y.String())
		return oka && okb && ra.Cmp(rb) == 0
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, there := y[k]
			if !there || !same(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !same(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Show writes a decoded value as a reason carries it: a string as it is, anything else as JSON,
// cut at MaxFoundRune characters.
func Show(v any) string {
	s, ok := v.(string)
	if !ok {
		if n, isNum := v.(json.Number); isNum {
			s = n.String()
		} else {
			s = compact(v)
		}
	}
	return Cut(s, MaxFoundRune)
}

// Cut shortens s to n characters, with an ellipsis when it was longer.
func Cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
