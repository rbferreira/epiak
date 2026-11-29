// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A package keeps, for each agent, only the collectors it knows: an agent from before the header
// gets the collectors every deployed agent runs, a newer one what it announces (spec 081, FR-001).
func TestPackageForAnAgent(t *testing.T) {
	linux := Package{ID: "linux", Version: 5, Collectors: []string{"cpu", "systemd_failed", "docker"},
		Keep: []KeepRule{{Name: "epiak_.*"}}}
	for _, tc := range []struct {
		name   string
		header string
		want   []string
	}{
		{"an agent from before the header", "", []string{"cpu", "systemd_failed"}},
		{"an agent that knows docker", "cpu, systemd_failed,docker,docker", []string{"cpu", "systemd_failed", "docker"}},
		{"an agent that announces less", "cpu", []string{"cpu"}},
		{"a blank header is no header", " , ", []string{"cpu", "systemd_failed"}},
	} {
		got := linux.For(ParseCollectors(tc.header))
		if !slices.Equal(got.Collectors, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got.Collectors, tc.want)
		}
		if got.ID != "linux" || got.Version != 5 || len(got.Keep) != 1 {
			t.Errorf("%s: the rest changed: %+v", tc.name, got)
		}
	}
	if !slices.Equal(linux.Collectors, []string{"cpu", "systemd_failed", "docker"}) {
		t.Errorf("For changed the package it was given: %v", linux.Collectors)
	}
	// An empty package stays a package with an empty list, never null on the wire.
	if b, _ := json.Marshal(Package{Collectors: []string{}}.For(nil)); string(b) != `{"id":"","version":0,"collectors":[],"keep":null}` {
		t.Errorf("empty package: %s", b)
	}
}

// A server that does not know the container list reads results that carry it as before: the
// list is dropped, the rest kept (the guarantee old servers give a new agent).
func TestContainerReportOnTheWire(t *testing.T) {
	code, requested := 137, false
	res := Results{Package: &PackageResult{ID: "linux", Version: 5, Applied: true},
		Containers: &ContainerReport{Version: ContainerReportVersion, Engine: EngineDocker, CgroupV2: true,
			Containers: []Container{{Name: "web", ID: "abc", State: "exited", ExitCode: &code, ExitRequested: &requested,
				Labels: map[string]string{"com.docker.compose.project": "shop"}}}}}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Package *PackageResult `json:"package"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.Package == nil || !old.Package.Applied {
		t.Errorf("an older reader: %+v, %v", old, err)
	}
	var back Results
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	c := back.Containers.Containers[0]
	if *c.ExitCode != 137 || *c.ExitRequested || c.Labels["com.docker.compose.project"] != "shop" {
		t.Errorf("round trip: %+v", c)
	}
	// Results without a list say nothing about containers.
	if b, _ := json.Marshal(Results{}); string(b) != `{}` {
		t.Errorf("empty results: %s", b)
	}
}

// A server from before spec 087 reads a report that carries events and ignores them; an agent from
// before it sends none (spec 087, SC-002).
func TestResultsWithEventsAreReadByAnOldServer(t *testing.T) {
	type oldResults struct {
		Gaps []Gap `json:"gaps,omitempty"`
	}
	b, err := json.Marshal(Results{Events: []HostEvent{{Key: "reboot:abcd", Kind: EventReboot, Detail: map[string]string{"shutdown": ShutdownClean}}}})
	if err != nil {
		t.Fatal(err)
	}
	var old oldResults
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatalf("an old server refuses a new report: %v", err)
	}
	var newer Results
	if err := json.Unmarshal([]byte(`{"gaps":[]}`), &newer); err != nil || len(newer.Events) != 0 {
		t.Errorf("a report with no events: %+v %v", newer, err)
	}
}

// The header is the agent's to write: a huge one is read for at most MaxCollectors names, in time
// that does not grow with its length.
func TestParseCollectorsIsBounded(t *testing.T) {
	var b []byte
	for i := range 200000 {
		b = append(b, fmt.Sprintf("c%d,", i)...)
	}
	got := ParseCollectors(string(b))
	if len(got) != MaxCollectors || got[0] != "c0" || got[MaxCollectors-1] != fmt.Sprintf("c%d", MaxCollectors-1) {
		t.Errorf("%d collectors, first %q", len(got), got[0])
	}
	if got := ParseCollectors(strings.Repeat("cpu,", 100000)); !slices.Equal(got, []string{"cpu"}) {
		t.Errorf("a repeated name: %v", got)
	}
}
