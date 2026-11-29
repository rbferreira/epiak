// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"encoding/json"
	"testing"
)

// A server from before part 2 reads results that carry the lists as before: they are dropped, the
// rest kept. A newer server reads results of an agent that has none.
func TestPortReportsOnTheWire(t *testing.T) {
	off := false
	res := Results{
		Package:   &PackageResult{ID: "linux", Version: 7, Applied: true},
		Listeners: &ListenerReport{Version: PortReportVersion, Listeners: []Listener{{Proto: ProtoTCP, Addr: "0.0.0.0", Port: 80, Process: "nginx"}}},
		Firewall: &FirewallReport{Version: PortReportVersion,
			Services: []FirewallService{{Name: FirewallUFW, State: ServiceActive, Enabled: &off}},
			Files:    []FirewallFile{{Path: "/etc/ufw/user.rules", Hash: "0123456789abcdef", Rules: 3}}},
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Package *PackageResult `json:"package"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.Package == nil || !old.Package.Applied {
		t.Fatalf("a reader that does not know the lists: %+v, %v", old, err)
	}
	var back Results
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Listeners == nil || back.Listeners.Listeners[0].Process != "nginx" || back.Firewall.Services[0].Enabled == nil || *back.Firewall.Services[0].Enabled {
		t.Errorf("round trip: %+v", back)
	}
	var none Results
	if err := json.Unmarshal([]byte(`{"package":{"id":"linux"}}`), &none); err != nil || none.Listeners != nil || none.Firewall != nil {
		t.Errorf("results with no lists: %+v, %v", none, err)
	}
	if b, _ := json.Marshal(Results{}); string(b) != `{}` {
		t.Errorf("empty results are %s", b)
	}

	// The review round's fields: left out when empty, so an agent that has nothing to say sends what
	// it sent before; an older reader of the report keeps the rest.
	if b, _ := json.Marshal(FirewallReport{Version: PortReportVersion}); string(b) != `{"v":1,"at":"0001-01-01T00:00:00Z","services":null,"files":null}` {
		t.Errorf("a report with nothing cut: %s", b)
	}
	b, _ := json.Marshal(FirewallReport{Version: PortReportVersion, Systemd: true, Truncated: []string{"/etc/pve/firewall"},
		Files: []FirewallFile{{Path: "/etc/pve/firewall/cluster.fw", Hash: "0123456789abcdef", Rules: 1}}})
	var older struct {
		Files []FirewallFile `json:"files"`
	}
	if err := json.Unmarshal(b, &older); err != nil || len(older.Files) != 1 {
		t.Errorf("an older reader: %+v, %v", older, err)
	}
}
