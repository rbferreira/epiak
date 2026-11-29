// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"testing"

	"github.com/rbferreira/epiak/internal/hosthealth"
)

// A host name goes into the query as a PromQL string: a backslash and a quote are escaped, so the
// literal ends where the name does.
func TestPromString(t *testing.T) {
	for _, tc := range [][2]string{
		{`web1`, `"web1"`},
		{`a\`, `"a\\"`},
		{`a"b`, `"a\"b"`},
		{`a\"b`, `"a\\\"b"`},
		{"a\nb", `"a\nb"`},
	} {
		in, want := tc[0], tc[1]
		if got := promString(in); got != want {
			t.Errorf("promString(%q) = %s, want %s", in, got, want)
		}
	}
}

// The health list links only incidents that are open: the engine still lists one for a pass after
// it resolved, and its row stays.
func TestOpenSeveritiesSkipsResolved(t *testing.T) {
	e, _, _ := bulkFixture(t)
	sqlExec(e, `INSERT INTO incidents (id, root, root_name, severity, state, opened_at, resolved_at, resolution) VALUES
		(21, 'host:web1', 'web1', 'high', 'resolved', 'x', 'y', 'recovered'),
		(22, 'host:web1', 'web1', 'medium', 'open', 'x', NULL, NULL),
		(23, 'host:web1', 'web1', 'low', 'unstable', 'x', NULL, NULL)`)
	open := map[string]hosthealth.Open{"resolved": {ID: 21}, "open": {ID: 22}, "unstable": {ID: 23}, "gone": {ID: 99}}
	if err := e.api.openSeverities(e.t.Context(), open); err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 || open["open"].Severity != "medium" || open["unstable"].Severity != "low" {
		t.Errorf("kept %+v", open)
	}

	// A query that cannot be answered is an error, not a list with the links quietly removed.
	ctx, cancel := context.WithCancel(e.t.Context())
	cancel()
	if err := e.api.openSeverities(ctx, map[string]hosthealth.Open{"open": {ID: 22}}); err == nil {
		t.Error("a failing query was taken for closed incidents")
	}
}
