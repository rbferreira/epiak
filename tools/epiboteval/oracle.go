// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The oracle does what a request asks by the API calls a person would make, as that person, instead
// of asking a model, and then grades as always. It proves the other half of the grading: that a
// correct change passes every assert, touches nothing outside may_change, and is allowed to the
// role the case gives. Run it with -oracle oracle.json; only the cases it lists run.

// A Step is one call. Do is "METHOD /path"; Body is JSON; IfMatch is the version to quote. Every
// text may use {{now}}, {{now+2h}}, {{now+30m}} and {{at ROUTE PATH raw}}. Reauth asks the
// administrator's password before the call.
type Step struct {
	Do      string `json:"do"`
	Body    any    `json:"body,omitempty"`
	IfMatch string `json:"if_match,omitempty"`
	Reauth  bool   `json:"reauth,omitempty"`
}

func loadOracle(path string) (map[string][]Step, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out map[string][]Step
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

var nowTemplate = regexp.MustCompile(`\{\{now(?:\+(\d+)([hm]))?\}\}`)

// fill replaces the templates of s.
func fill(s string, now time.Time, get func(route string) (any, error)) (string, error) {
	s = nowTemplate.ReplaceAllStringFunc(s, func(m string) string {
		p := nowTemplate.FindStringSubmatch(m)
		t := now
		if p[1] != "" {
			n, _ := strconv.Atoi(p[1])
			unit := time.Hour
			if p[2] == "m" {
				unit = time.Minute
			}
			t = t.Add(time.Duration(n) * unit)
		}
		return t.UTC().Format(time.RFC3339)
	})
	return expand(s, get)
}

// runOracle makes the calls of one case as the person.
func runOracle(person, admin *api, pass string, steps []Step) error {
	get := func(route string) (any, error) {
		st, body, err := admin.getJSON(route)
		if err == nil && st/100 != 2 {
			err = fmt.Errorf("GET %s: %d", route, st)
		}
		return body, err
	}
	for i, s := range steps {
		method, path, ok := strings.Cut(s.Do, " ")
		if !ok {
			return fmt.Errorf("step %d: %q is not METHOD /path", i+1, s.Do)
		}
		now := time.Now()
		path, err := fill(path, now, get)
		if err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		headers := map[string]string{}
		if s.IfMatch != "" {
			if headers["If-Match"], err = fill(s.IfMatch, now, get); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
		}
		var body any
		if s.Body != nil {
			raw, _ := json.Marshal(s.Body)
			text, err := fill(string(raw), now, get)
			if err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
			body, headers["Content-Type"] = []byte(text), "application/json"
		}
		if s.Reauth {
			if err := person.reauth(pass); err != nil {
				return fmt.Errorf("step %d: %w", i+1, err)
			}
		}
		if _, _, err := person.send(method, path, body, headers); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}
