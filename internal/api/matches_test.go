// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/plugin/plugintest"
)

// One object from several sources (spec 069): a suggestion waits for an administrator, who confirms
// or dismisses it; a link can be undone; every write is audited and nothing is for anyone else.
func TestHostMatches(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	ctx := context.Background()
	e.expect(a.upload("/plugins", plugintest.Fixture(t, "behave")), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "db", "address": "192.0.2.80"}), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "cache", "address": "192.0.2.81"}), 201, "")
	inv := e.api.Inventory
	if _, err := inv.SetAgentIdentity(ctx, "db", inventory.AgentIdentity{MachineID: "abc123", Hostname: "db"}); err != nil {
		t.Fatal(err)
	}
	members := []inventory.PluginMember{
		{ID: "q/104", Kind: "guest", Name: "vm-104", Identifiers: map[string]string{"machine-id": "abc123"}},
		{ID: "q/105", Kind: "guest", Name: "cache", Up: true},
	}
	if _, err := inv.SyncPlugin(ctx, "behave", members); err != nil {
		t.Fatal(err)
	}

	r := a.do("GET", "/host-matches", nil)
	e.expect(r, 200, "")
	sug := r.body["suggestions"].([]any)
	if len(sug) != 2 || len(r.body["links"].([]any)) != 0 {
		t.Fatalf("%v", r.body)
	}
	cache := sug[0].(map[string]any)
	if cache["host"] != "cache" || cache["with"] != "cache-guest" || cache["plugin"] != "behave" || cache["object"] != "q/105" {
		t.Fatalf("suggestion: %v", cache)
	}

	// Only an administrator, and the body must name both hosts.
	if r := e.client().do("GET", "/host-matches", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "db"}), 400, "invalid_input")
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "db", "with": "cache-guest"}), 404, "not_found")

	e.expect(a.do("POST", "/host-matches/dismiss", map[string]any{"host": "cache", "with": "cache-guest"}), 204, "")
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "db", "with": "vm-104"}), 204, "")
	r = a.do("GET", "/host-matches", nil)
	links := r.body["links"].([]any)
	if len(r.body["suggestions"].([]any)) != 0 || len(links) != 1 {
		t.Fatalf("%v", r.body)
	}
	l := links[0].(map[string]any)
	if l["host"] != "db" || l["absorbed"] != "vm-104" || l["auto"] != false {
		t.Fatalf("link: %v", l)
	}
	if h := a.do("GET", "/hosts/db", nil); h.body["plugin"] == nil {
		t.Fatalf("db does not read the object: %v", h.body)
	}
	e.expect(a.do("GET", "/hosts/vm-104", nil), 404, "")

	id := int(l["id"].(float64))
	url := "/host-matches/links/" + fmt.Sprint(id)
	e.expect(a.do("DELETE", url, nil), 204, "")
	e.expect(a.do("DELETE", url, nil), 404, "not_found")
	e.expect(a.do("GET", "/hosts/vm-104", nil), 200, "")
	// The dismissed pair stays away; the confirmed link that was undone is suggested again, and
	// can be joined once more keeping the plugin's name (#279, #237).
	r = a.do("GET", "/host-matches", nil)
	sugg := r.body["suggestions"].([]any)
	if len(sugg) != 1 || sugg[0].(map[string]any)["host"] != "db" || sugg[0].(map[string]any)["with"] != "vm-104" || len(r.body["links"].([]any)) != 0 {
		t.Fatalf("after the undo: %v", r.body)
	}
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "db", "with": "vm-104", "name": "vm-104"}), 204, "")
	if h := a.do("GET", "/hosts/vm-104", nil); h.status != 200 || h.body["plugin"] == nil || h.body["address"] != "192.0.2.80" {
		t.Fatalf("the joined host does not keep the plugin's name: %v", h.body)
	}
	for _, action := range []string{"host.match.link", "host.match.dismiss", "host.match.undo"} {
		if au := a.do("GET", "/audit?action="+action, nil); !strings.Contains(au.raw, `"host:`) {
			t.Errorf("%s was not audited: %s", action, au.raw)
		}
	}
}

// Joining may keep the plugin's name instead of the host's (#237): the host is renamed after the
// join, so it reads the object under the plugin's name and the old name is gone.
func TestHostMatchKeepsThePluginName(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	ctx := context.Background()
	e.expect(a.upload("/plugins", plugintest.Fixture(t, "behave")), 201, "")
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "gateway", "address": "192.0.2.1"}), 201, "")
	inv := e.api.Inventory
	if _, err := inv.SetAgentIdentity(ctx, "gateway", inventory.AgentIdentity{MachineID: "def456", Hostname: "gateway"}); err != nil {
		t.Fatal(err)
	}
	members := []inventory.PluginMember{{ID: "gateway/00:00:5e:00:53:01", Kind: "device", Name: "ucg", Identifiers: map[string]string{"machine-id": "def456"}}}
	if _, err := inv.SyncPlugin(ctx, "behave", members); err != nil {
		t.Fatal(err)
	}
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "gateway", "with": "ucg", "name": "other"}), 400, "invalid_input")
	e.expect(a.do("POST", "/host-matches/confirm", map[string]any{"host": "gateway", "with": "ucg", "name": "ucg"}), 204, "")
	e.expect(a.do("GET", "/hosts/gateway", nil), 404, "")
	h := a.do("GET", "/hosts/ucg", nil)
	e.expect(h, 200, "")
	if h.body["plugin"] == nil || h.body["address"] != "192.0.2.1" {
		t.Fatalf("the kept host under the plugin's name: %v", h.body)
	}
	if au := a.do("GET", "/audit?action=host.renamed", nil); !strings.Contains(au.raw, `"host:ucg"`) {
		t.Errorf("the rename was not audited: %s", au.raw)
	}
}
