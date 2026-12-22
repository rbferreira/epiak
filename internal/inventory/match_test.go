// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"slices"
	"testing"
)

func mkHost(t *testing.T, s *Store, name, addr string) {
	t.Helper()
	if _, err := s.CreateHost(ctx, Host{Name: name, Address: addr}, false); err != nil {
		t.Fatal(err)
	}
}

func agentIs(t *testing.T, s *Store, host string, id AgentIdentity) []Joined {
	t.Helper()
	j, err := s.SetAgentIdentity(ctx, host, id)
	if err != nil {
		t.Fatalf("identity of %s: %v", host, err)
	}
	return j
}

func matches(t *testing.T, s *Store) MatchList {
	t.Helper()
	m, err := s.Matches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func hasReason(s Suggestion, kind string) bool {
	return slices.ContainsFunc(s.Reasons, func(r MatchReason) bool { return r.Kind == kind })
}

// Equal name and address link by themselves (ADR-0017), and the sync reports it for the audit log.
func TestEqualNameAndAddressLinkByThemselves(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "web", "192.0.2.60")
	guest := PluginMember{ID: "g1", Kind: "guest", Name: "Web", Up: true, Addresses: []string{"192.0.2.60"}, Address: "192.0.2.60"}
	ch := syncPlug(t, s, guest)
	if len(ch.Linked) != 1 || ch.Linked[0].Host != "web" || ch.Linked[0].With != "web-guest" || !ch.Linked[0].Auto {
		t.Fatalf("linked %+v", ch.Linked)
	}
	if ch.Hosts["g1"] != "web" {
		t.Fatalf("the object is reported under the host that kept going: %v", ch.Hosts)
	}
	w := host(t, s, "web")
	if w.Plugin == nil || w.Plugin.ID != "g1" || w.Plugin.Created {
		t.Fatalf("web: %+v", w)
	}
	if _, err := s.GetHost(ctx, "web-guest"); err == nil {
		t.Fatal("the host the plugin made stayed")
	}
	if m := matches(t, s); len(m.Suggestions) != 0 || len(m.Links) != 1 || !m.Links[0].Auto || m.Links[0].Absorbed != "web-guest" {
		t.Fatalf("%+v", m)
	}
	// Another discovery changes nothing.
	if ch = syncPlug(t, s, guest); !ch.Empty() {
		t.Fatalf("a second discovery changed %+v", ch)
	}
}

// An agent that reports its hostname later completes what the plugin started.
func TestAgentHostnameCompletesNameAndAddress(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "web-agent", "192.0.2.70")
	guest := PluginMember{ID: "g1", Kind: "guest", Name: "web", Up: true, Addresses: []string{"192.0.2.70"}}
	if ch := syncPlug(t, s, guest); len(ch.Linked) != 0 {
		t.Fatalf("the address alone linked: %+v", ch.Linked)
	}
	if m := matches(t, s); len(m.Suggestions) != 1 || !hasReason(m.Suggestions[0], KindAddress) || hasReason(m.Suggestions[0], KindName) {
		t.Fatalf("%+v", m)
	}
	j := agentIs(t, s, "web-agent", AgentIdentity{Hostname: "WEB", MachineID: "m-1"})
	if len(j) != 1 || j[0].Host != "web-agent" || j[0].With != "web" {
		t.Fatalf("joined %+v", j)
	}
	if h := host(t, s, "web-agent"); h.Plugin == nil || h.Plugin.ID != "g1" {
		t.Fatalf("%+v", h)
	}
}

// One machine-id is a suggestion and no link until it is confirmed; undo splits the host back.
func TestMachineIDSuggestsConfirmAndUndo(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "db", "192.0.2.80")
	agentIs(t, s, "db", AgentIdentity{MachineID: "ABC123", Hostname: "db"})
	vm := PluginMember{ID: "q/104", Kind: "guest", Name: "vm-104", Up: true, Parent: "n1",
		Identifiers: map[string]string{"machine-id": "abc123"}}
	node := PluginMember{ID: "n1", Kind: "node", Name: "pve", Address: "192.0.2.5", Up: true}
	ch := syncPlug(t, s, node, vm)
	if len(ch.Linked) != 0 {
		t.Fatalf("linked by itself: %+v", ch.Linked)
	}
	m := matches(t, s)
	if len(m.Suggestions) != 1 || m.Suggestions[0].Host != "db" || m.Suggestions[0].With != "vm-104" || !hasReason(m.Suggestions[0], KindMachineID) {
		t.Fatalf("%+v", m)
	}
	if h := host(t, s, "db"); h.Plugin != nil {
		t.Fatalf("db linked before it was confirmed: %+v", h)
	}
	if _, err := s.ConfirmMatch(ctx, "db", "vm-104"); err != nil {
		t.Fatal(err)
	}
	h := host(t, s, "db")
	if h.Plugin == nil || h.Plugin.ID != "q/104" || h.Plugin.Created || h.Address != "192.0.2.80" {
		t.Fatalf("db: %+v", h)
	}
	if _, err := s.GetHost(ctx, "vm-104"); err == nil {
		t.Fatal("the plugin's host stayed")
	}
	// The next discovery follows the object to its new host and puts it under its node.
	ch = syncPlug(t, s, node, vm)
	if h = host(t, s, "db"); !slices.Equal(h.DependsOn, []string{"pve"}) || ch.Hosts["q/104"] != "db" {
		t.Fatalf("db: %+v %v", h, ch.Hosts)
	}
	m = matches(t, s)
	if len(m.Suggestions) != 0 || len(m.Links) != 1 || m.Links[0].Auto || m.Links[0].Absorbed != "vm-104" {
		t.Fatalf("%+v", m)
	}
	// Undo: the object has its own host again, db is back to what it was, and the pair an
	// administrator confirmed is suggested again (#279).
	j, err := s.UndoMatch(ctx, m.Links[0].ID)
	if err != nil || j.Host != "db" || j.With != "vm-104" {
		t.Fatalf("undo: %+v %v", j, err)
	}
	if h = host(t, s, "db"); h.Plugin != nil || len(h.DependsOn) != 0 {
		t.Fatalf("db after undo: %+v", h)
	}
	if v := host(t, s, "vm-104"); v.Plugin == nil || v.Plugin.ID != "q/104" || !v.Plugin.Created || v.HostCheck != nil {
		t.Fatalf("vm-104 after undo: %+v", v)
	}
	if m = matches(t, s); len(m.Suggestions) != 1 || m.Suggestions[0].Host != "db" || m.Suggestions[0].With != "vm-104" || len(m.Links) != 0 {
		t.Fatalf("an undone confirmed link is not suggested again: %+v", m)
	}
	if ch = syncPlug(t, s, node, vm); len(ch.Added)+len(ch.Linked) != 0 {
		t.Fatalf("the sync did not follow the split host: %+v", ch)
	}
	if v := host(t, s, "vm-104"); !slices.Equal(v.DependsOn, []string{"pve"}) {
		t.Fatalf("vm-104: %+v", v)
	}
	if _, err := s.UndoMatch(ctx, 9999); err == nil {
		t.Fatal("undid a link that does not exist")
	}
	// It can be joined once more.
	if _, err := s.ConfirmMatch(ctx, "db", "vm-104"); err != nil {
		t.Fatalf("join again: %v", err)
	}
	if h = host(t, s, "db"); h.Plugin == nil || h.Plugin.ID != "q/104" {
		t.Fatalf("db after joining again: %+v", h)
	}
}

func TestDismissedMatchDoesNotComeBack(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "db", "192.0.2.80")
	vm := PluginMember{ID: "g", Kind: "guest", Name: "db", Up: true} // the name alone
	syncPlug(t, s, vm)
	m := matches(t, s)
	if len(m.Suggestions) != 1 || !hasReason(m.Suggestions[0], KindName) {
		t.Fatalf("%+v", m)
	}
	if _, err := s.DismissMatch(ctx, "db", m.Suggestions[0].With); err != nil {
		t.Fatal(err)
	}
	syncPlug(t, s, vm)
	if m = matches(t, s); len(m.Suggestions) != 0 {
		t.Fatalf("a dismissed suggestion came back: %+v", m)
	}
	if _, err := s.ConfirmMatch(ctx, "db", "db-guest"); err == nil {
		t.Fatal("a dismissed pair was confirmed")
	}
}

// A MAC address two objects of one source carry (a cloned VM) is not evidence of anything.
func TestSharedMACGivesNoSuggestion(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "agent-box", "192.0.2.90")
	agentIs(t, s, "agent-box", AgentIdentity{MACs: []string{"BC:24:11:00:00:01", "00:00:00:00:00:00"}})
	vm1 := PluginMember{ID: "q/1", Kind: "guest", Name: "clone-a", Identifiers: map[string]string{"mac": "bc:24:11:00:00:01"}}
	vm2 := PluginMember{ID: "q/2", Kind: "guest", Name: "clone-b", Identifiers: map[string]string{"mac": "BC-24-11-00-00-01"}}
	syncPlug(t, s, vm1, vm2)
	if m := matches(t, s); len(m.Suggestions) != 0 {
		t.Fatalf("a MAC shared by two VMs gave %+v", m.Suggestions)
	}
	// Unshared, the same MAC is a strong match.
	syncPlug(t, s, vm1)
	m := matches(t, s)
	if len(m.Suggestions) != 1 || m.Suggestions[0].With != "clone-a" || !hasReason(m.Suggestions[0], KindMAC) {
		t.Fatalf("%+v", m)
	}
}

func TestVMIDMatchesOnlyInsideOneCluster(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "a", "192.0.2.91")
	mkHost(t, s, "b", "192.0.2.92")
	// Hosts with no plugin cannot carry a plugin's identifier, so give them the agent's source.
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		for host, scope := range map[string]string{"a": "prod", "b": "test"} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_identifiers (host_id, source, kind, value, scope)
				SELECT id, 'agent', 'proxmox.vmid', '104', ? FROM hosts WHERE name = ?`, scope, host); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	vm := PluginMember{ID: "q/104", Kind: "guest", Name: "vm", Identifiers: map[string]string{"proxmox.vmid": "104", "proxmox.cluster": "prod"}}
	syncPlug(t, s, vm)
	m := matches(t, s)
	if len(m.Suggestions) != 1 || m.Suggestions[0].Host != "a" {
		t.Fatalf("only the host in the same cluster matches: %+v", m)
	}
}

// An undone link Epiak made by itself stays dismissed: on equal name and address it would come
// straight back. A link an administrator undid is suggested again but never joined by the
// matching on its own, even when name and address agree (#279).
func TestUndoneLinksAreNotJoinedByThemselves(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "web", "192.0.2.60")
	guest := PluginMember{ID: "g1", Kind: "guest", Name: "Web", Up: true, Addresses: []string{"192.0.2.60"}, Address: "192.0.2.60"}
	syncPlug(t, s, guest)
	m := matches(t, s)
	if len(m.Links) != 1 || !m.Links[0].Auto {
		t.Fatalf("%+v", m)
	}
	if _, err := s.UndoMatch(ctx, m.Links[0].ID); err != nil {
		t.Fatal(err)
	}
	if m = matches(t, s); len(m.Suggestions) != 0 || len(m.Links) != 0 {
		t.Fatalf("an undone automatic link came back: %+v", m)
	}
	if ch := syncPlug(t, s, guest); len(ch.Linked) != 0 {
		t.Fatalf("an undone automatic link joined again: %+v", ch.Linked)
	}

	// The same pair, as an administrator's undo leaves it.
	if err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE host_matches SET state = 'undone'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if ch := syncPlug(t, s, guest); len(ch.Linked) != 0 {
		t.Fatalf("a link the administrator undid joined by itself: %+v", ch.Linked)
	}
	m = matches(t, s)
	if len(m.Suggestions) != 1 || m.Suggestions[0].Host != "web" || len(m.Links) != 0 {
		t.Fatalf("the undone pair is not suggested: %+v", m)
	}
	if _, err := s.ConfirmMatch(ctx, "web", m.Suggestions[0].With); err != nil {
		t.Fatalf("join again: %v", err)
	}
	if w := host(t, s, "web"); w.Plugin == nil || w.Plugin.ID != "g1" {
		t.Fatalf("web: %+v", w)
	}
}

// When a plugin's object is joined into a host, what depended on the host made for it depends on
// the kept host: it does not go without its dependency until the next discovery.
func TestJoinMovesTheChildrenToTheKeptHost(t *testing.T) {
	s := newStore(t)
	addPlugin(t, s, "lab")
	mkHost(t, s, "web", "192.0.2.60")
	guest := PluginMember{ID: "g1", Kind: "guest", Name: "Web", Up: true, Addresses: []string{"192.0.2.60"}, Address: "192.0.2.60"}
	app := PluginMember{ID: "a1", Kind: "application", Name: "shop", Parent: "g1"}
	if ch := syncPlug(t, s, guest, app); len(ch.Linked) != 1 {
		t.Fatalf("the guest was not joined: %+v", ch)
	}
	if h := host(t, s, "shop"); !slices.Equal(h.DependsOn, []string{"web"}) {
		t.Fatalf("shop depends on %v, want the kept host", h.DependsOn)
	}
	// The next discovery has nothing to move.
	if ch := syncPlug(t, s, guest, app); len(ch.Moved) != 0 || !ch.Empty() {
		t.Fatalf("a second discovery changed %+v", ch)
	}
}
