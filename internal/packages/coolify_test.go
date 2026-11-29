// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package packages

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rbferreira/epiak/internal/query"
)

// The Coolify package's charts follow the kind of member, a server or a resource (spec 012), and
// a chart kind of the other source is refused.
func TestCoolifyCharts(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get("coolify")
	if p == nil || p.Source != SourceCoolify || len(p.Thresholds) != 1 || p.Thresholds[0].Name != "server_unreachable" {
		t.Fatalf("coolify package: %+v", p)
	}
	ids := func(cs []Chart) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(set.CoolifyCharts("node-b", "server/abc")); !slices.Equal(got, []string{"coolify_server"}) {
		t.Errorf("server charts %v", got)
	}
	got := set.CoolifyCharts("shop", "application/abc")
	if !slices.Equal(ids(got), []string{"coolify_resource"}) || !strings.Contains(got[0].Series[0].Expr, `host="shop"`) {
		t.Errorf("resource charts %+v", got)
	}

	good := "id: x\nversion: 1\nsource: coolify\ncharts: [{id: c, for: server, unit: none, series: [{expr: 'up{host=\"$host\"}'}]}]\nthresholds: []\n"
	if _, err := load(fstest.MapFS{"defs/x.yaml": {Data: []byte(good)}}, "defs", query.Parse); err != nil {
		t.Fatalf("a coolify package: %v", err)
	}
	for name, body := range map[string]string{
		"node chart in coolify":     strings.Replace(good, "for: server", "for: node", 1),
		"server chart in proxmox":   strings.Replace(good, "source: coolify", "source: proxmox", 1),
		"coolify with collectors":   strings.Replace(good, "thresholds: []", "thresholds: []\ncollectors: [cpu]", 1),
		"for on a host package too": strings.Replace(good, "source: coolify", "source: host", 1),
	} {
		if _, err := load(fstest.MapFS{"defs/x.yaml": {Data: []byte(body)}}, "defs", query.Parse); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}
