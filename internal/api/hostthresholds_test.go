// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/rbferreira/epiak/internal/thresholds"
)

// One request says what a host uses for every threshold, the same as one request per threshold.
func TestHostThresholds(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	for _, name := range []string{"filesystem_used", "memory_used"} {
		if err := e.api.Thresholds.Define(context.Background(), thresholds.Definition{Package: "linux", Name: name, Expr: "up", Op: ">",
			Unit: thresholds.Percent, Value: 90, ForS: 300, Severity: "medium"}); err != nil {
			t.Fatal(err)
		}
	}
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "web1", "address": "192.0.2.1"}), 201, "")
	e.expect(a.do("GET", "/hosts/nope/thresholds", nil), 404, "")
	e.expect(a.do("PUT", "/thresholds/1/hosts/web1", map[string]any{"value": 77.0}, "If-Match", "0"), 200, "")

	all := a.do("GET", "/hosts/web1/thresholds", nil)
	e.expect(all, 200, "")
	if len(all.list) != 2 {
		t.Fatalf("thresholds of web1: %v", all.list)
	}
	own := 0
	for _, x := range all.list {
		v := x.(map[string]any)
		id := int64(v["threshold_id"].(float64))
		one := a.do("GET", fmt.Sprintf("/thresholds/%d/hosts/web1", id), nil)
		e.expect(one, 200, "")
		for _, k := range []string{"threshold_id", "host", "own", "value", "for_s", "severity", "enabled", "version"} {
			if v[k] != one.body[k] {
				t.Errorf("threshold %d, %s: list says %v, the single answer %v", id, k, v[k], one.body[k])
			}
		}
		if v["own"] == true {
			own++
		}
	}
	if own != 1 {
		t.Errorf("%d thresholds are web1's own, want 1", own)
	}
}
