// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"errors"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

func TestActionResult(t *testing.T) {
	cases := []struct {
		name   string
		in     Result
		state  string
		output string
		code   *int
	}{
		{"done", Result{ExitCode: 3, Output: "out"}, agentproto.ActionDone, "out", ptr(3)},
		{"timed out", Result{ExitCode: -1, Output: "out", TimedOut: true}, agentproto.ActionTimedOut, "out", nil},
		{"could not start", Result{ExitCode: -1, Err: errors.New("no such file")}, agentproto.ActionDone, "no such file", ptr(-1)},
	}
	for _, c := range cases {
		got := c.in.ActionResult(7)
		if got.RunID != 7 || got.State != c.state || got.Output != c.output {
			t.Errorf("%s: %+v", c.name, got)
		}
		if (got.ExitCode == nil) != (c.code == nil) || (c.code != nil && *got.ExitCode != *c.code) {
			t.Errorf("%s: exit code %v", c.name, got.ExitCode)
		}
	}
}

func ptr(n int) *int { return &n }
