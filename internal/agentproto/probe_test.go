// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProbeRoundTrip(t *testing.T) {
	at := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	no := false
	roundTrip(t, Request{Type: TypeProbe, Probe: &ProbeJob{ID: 9, Check: 3, Kind: "http", TimeoutMS: 10_000,
		Params: ProbeParams{URL: "https://shop.example.com/", Method: "GET", ExpectedStatus: "200-299", FollowRedirects: &no}}})
	roundTrip(t, Results{
		Probes: []ProbeResult{{ID: 9, Check: 3, State: ProbeUp, DurationMS: 41, NotAfter: &at, NoticeDue: true},
			{ID: 10, Check: 4, State: ProbeRefused, Reason: "@probe_out_of_scope"}},
		ProbePolicy: &ProbePolicy{State: PolicyOn, Path: "/etc/epiak/vantage.yaml", Targets: []string{"192.0.2.0/24", "db.example.test"},
			Ports: []int{443}, Kinds: []string{"tcp", "http"}, Allow: ProbeAllow{Secrets: true}, RunsPerMinute: 30},
	})
}

// TestOldReadersIgnoreProbes: a server or an agent from before spec 092 decodes these messages
// into its own types without error, and without seeing anything of the new fields.
func TestOldReadersIgnoreProbes(t *testing.T) {
	type oldResults struct {
		Checks []CheckResult `json:"checks,omitempty"`
	}
	type oldRequest struct {
		Type string `json:"type"`
	}
	raw, _ := json.Marshal(Results{Probes: []ProbeResult{{ID: 1, State: ProbeDown}}, ProbePolicy: &ProbePolicy{State: PolicyOff}})
	var r oldResults
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&r); err != nil || len(r.Checks) != 0 {
		t.Errorf("an old server read %s as %+v, %v", raw, r, err)
	}
	raw, _ = json.Marshal(Request{Type: TypeProbe, Probe: &ProbeJob{ID: 1, Kind: "tcp"}})
	var q oldRequest
	if err := json.Unmarshal(raw, &q); err != nil || q.Type != TypeProbe {
		t.Errorf("an old agent read %s as %+v, %v", raw, q, err)
	}
}

// TestNewReadersOfOldMessages: what an old agent sends carries no probes and no policy, which the
// server reads as "unchanged".
func TestNewReadersOfOldMessages(t *testing.T) {
	var r Results
	if err := json.Unmarshal([]byte(`{"checks":[{"name":"x","exit_code":0}]}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.Probes != nil || r.ProbePolicy != nil || len(r.Checks) != 1 {
		t.Errorf("read %+v", r)
	}
	// A job carries no field for a speed test or a local command: the wire has nowhere to put them.
	var j ProbeJob
	if err := json.Unmarshal([]byte(`{"id":1,"kind":"tcp","params":{"address":"192.0.2.1","port":22,"run":"rm -rf /","plan_down_mbps":900}}`), &j); err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(j.Params); strings.Contains(string(raw), "rm") || strings.Contains(string(raw), "plan") {
		t.Errorf("params kept %s", raw)
	}
}
