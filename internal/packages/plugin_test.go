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

// A plugin package's charts follow the prefix of the object's id (spec 074): the switch gets the
// charts for every device and its own, not the access point's or the gateway's.
func TestPluginCharts(t *testing.T) {
	set, err := Load(query.Parse)
	if err != nil {
		t.Fatal(err)
	}
	p := set.Get("unifi")
	if p == nil || p.Source != SourcePlugin || p.Plugin != "unifi" || len(p.Thresholds) != 5 {
		t.Fatalf("unifi package: %+v", p)
	}
	ids := func(cs []Chart) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	common := []string{"unifi_load", "unifi_clients", "unifi_uplink"}
	sw := ids(set.PluginCharts("sw-us8", "unifi", "switch/00:00:5e:00:53:02"))
	for _, want := range append(common, "unifi_temperature", "unifi_switch_port_in", "unifi_switch_poe") {
		if !slices.Contains(sw, want) {
			t.Errorf("switch charts %v: no %s", sw, want)
		}
	}
	if slices.Contains(sw, "unifi_radio_clients") || slices.Contains(sw, "unifi_wan_latency") {
		t.Errorf("switch charts %v: another kind's", sw)
	}
	ap := set.PluginCharts("ap-lobby", "unifi", "ap/00:00:5e:00:53:03")
	if got := ids(ap); !slices.Contains(got, "unifi_radio_clients") || slices.Contains(got, "unifi_switch_port_in") {
		t.Errorf("access point charts %v", got)
	}
	if !strings.Contains(ap[0].Series[0].Expr, `host="ap-lobby"`) {
		t.Errorf("host not filled: %s", ap[0].Series[0].Expr)
	}
	if got := ids(set.PluginCharts("x", "unifi", "noprefix")); !slices.Equal(got, common) {
		t.Errorf("an id with no kind: %v", got)
	}
	if got := set.PluginCharts("x", "other", "switch/a"); len(got) != 0 {
		t.Errorf("another plugin's host got charts: %v", ids(got))
	}
}

func TestPluginPackageNamesItsPlugin(t *testing.T) {
	for name, body := range map[string]string{
		"no plugin":      "id: p\nversion: 1\nsource: plugin\ncharts: []\nthresholds: []\n",
		"plugin on host": "id: p\nversion: 1\nsource: host\nplugin: unifi\ncharts: []\nthresholds: []\n",
		"bad plugin":     "id: p\nversion: 1\nsource: plugin\nplugin: Uni-Fi\ncharts: []\nthresholds: []\n",
	} {
		if _, err := load(fstest.MapFS{"defs/p.yaml": {Data: []byte(body)}}, "defs", query.Parse); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
