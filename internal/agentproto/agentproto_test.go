// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentproto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func roundTrip[T any](t *testing.T, in T) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip of %T:\n in  %+v\n out %+v\n json %s", in, in, out, raw)
	}
}

func TestRoundTrip(t *testing.T) {
	at := time.Date(2026, 10, 15, 3, 0, 0, 123_000_000, time.UTC)
	v, code := 17.0, 0
	roundTrip(t, EnrollRequest{Token: "t", CSR: "-----BEGIN CERTIFICATE REQUEST-----", Version: "0.3.0", Arch: "arm64"})
	roundTrip(t, Certificate{Certificate: "c", CA: "ca", Host: "web1", RenewAfter: at})
	roundTrip(t, Hello{Type: TypeHello, ServerVersion: "0.3.0", Accepted: false})
	roundTrip(t, Request{Type: TypeRunAction, RunID: 41, Action: "restart-nginx"})
	roundTrip(t, Request{Type: TypeUpdate, UpdateID: 7, Version: "0.3.1", SHA256: "ab"})
	roundTrip(t, Heartbeat{Version: "0.3.0", Time: at, Buffer: BufferOK})
	roundTrip(t, Results{
		Checks:  []CheckResult{{Name: "mail-queue", At: at, DurationMS: 12, Output: "17", Value: &v}},
		Actions: []ActionResult{{RunID: 41, State: ActionDone, ExitCode: &code, Output: "ok"}},
		Files: []File{
			{Path: "/etc/epiak/actions.d/web.yaml", State: FileLoaded,
				Checks:  []LocalCheck{{Name: "mail-queue", Run: "x", EveryS: 60, TimeoutS: 20}},
				Actions: []LocalAction{{Name: "restart-nginx", TimeoutS: 30}}},
			{Path: "/etc/epiak/actions.d/x.yaml", State: FileIgnored, Reason: "writable by group"},
		},
		Gaps:   []Gap{{From: at, To: at.Add(time.Hour), Samples: 12000}},
		Update: &UpdateResult{UpdateID: 7, State: UpdateFailed, Error: "did not connect"},
	})
}

// TestHelloKeepsAcceptedFalse: a refusal must say so, not drop the field.
func TestHelloKeepsAcceptedFalse(t *testing.T) {
	raw, _ := json.Marshal(Hello{Type: TypeHello, ServerVersion: "0.3.0"})
	if !strings.Contains(string(raw), `"accepted":false`) {
		t.Errorf("hello = %s", raw)
	}
}

// TestFilesAbsentVersusEmpty: absent means unchanged, an empty list means everything was removed.
func TestFilesAbsentVersusEmpty(t *testing.T) {
	raw, _ := json.Marshal(Results{})
	if string(raw) != `{}` {
		t.Errorf("empty results = %s", raw)
	}
	raw, _ = json.Marshal(Results{Files: []File{}})
	if string(raw) != `{"files":[]}` {
		t.Errorf("no files = %s", raw)
	}
	var r Results
	if err := json.Unmarshal([]byte(`{"files":[]}`), &r); err != nil || r.Files == nil {
		t.Errorf("decoded empty list as absent: %v %v", r.Files, err)
	}
	r = Results{}
	if err := json.Unmarshal([]byte(`{}`), &r); err != nil || r.Files != nil {
		t.Errorf("decoded absent as a list: %v %v", r.Files, err)
	}
}

// TestRunActionIgnoresExtraFields: a request with fields its type does not use decodes to the name
// and run id only; nothing else of it can reach the runner (FR-014).
func TestRunActionIgnoresExtraFields(t *testing.T) {
	var r Request
	err := json.Unmarshal([]byte(`{"type":"run_action","run_id":3,"action":"hello","run":"rm -rf /","args":["x"]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	if r != (Request{Type: TypeRunAction, RunID: 3, Action: "hello"}) {
		t.Errorf("decoded %+v", r)
	}
}

func TestCompatible(t *testing.T) {
	for _, tc := range []struct {
		server, agent string
		want          bool
	}{
		{"0.3.0", "0.3.0", true},
		{"0.3.2", "0.3.0", true},
		{"v0.3.0", "0.2.9", true},
		{"0.3.0", "0.1.0", false},
		{"0.3.0", "0.4.0", false}, // newer agent than server
		{"1.0.0", "0.9.0", false}, // another major
		{"1.2.0", "1.1.5-3-gabcdef", true},
		{"v0.7.6.1", "v0.7.6", true},
		{"v0.7.6.1", "v0.5.0", false}, // a fix's number is a release number too
		{"dev", "0.3.0", true},
		{"0.3.0", "abc1234", true},
		{"0.3.0", "0.3", true}, // not a release number: a development build
	} {
		if got := Compatible(tc.server, tc.agent); got != tc.want {
			t.Errorf("Compatible(%q, %q) = %v, want %v", tc.server, tc.agent, got, tc.want)
		}
	}
	if Release("dev") || !Release("v0.3.0") {
		t.Error("Release")
	}
	if !Older("0.3.0", "0.3.1") || !Older("0.2.9", "0.3.0") || Older("0.3.1", "0.3.1") || Older("0.4.0", "0.3.0") ||
		Older("dev", "0.3.0") || Older("0.3.0", "dev") || !Older("0.3.0-2-gabc", "0.3.1") {
		t.Error("Older")
	}
	// The fourth number of a fix: after its release, before the next patch.
	if !Release("v0.7.6.1") || Release("0.7.6.1.2") || !Older("v0.7.6", "v0.7.6.1") || !Older("v0.7.6.1", "v0.7.7") ||
		Older("v0.7.6.1", "v0.7.6") || Older("v0.7.6.1", "v0.7.6.1") || !Older("v0.7.6.2", "v0.7.6.10") {
		t.Error("a release with a fourth number")
	}
}

// A package request and its result travel as the contract shows, and an older agent's heartbeat,
// without services, still reads.
func TestPackageOnTheWire(t *testing.T) {
	r := Request{Type: TypePackage, Package: &Package{ID: "linux", Version: 1, Collectors: []string{"cpu"},
		Keep: []KeepRule{{Name: "node_cpu_seconds_total", Match: map[string]string{"mode": "idle"}}}}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"package","package":{"id":"linux","version":1,"collectors":["cpu"],"keep":[{"name":"node_cpu_seconds_total","match":{"mode":"idle"}}]}}`
	if string(b) != want {
		t.Errorf("request:\n got %s\nwant %s", b, want)
	}
	var hb Heartbeat
	if err := json.Unmarshal([]byte(`{"version":"0.4.0","time":"2026-10-17T20:00:00Z","buffer":"ok","buffered_bytes":0}`), &hb); err != nil || hb.Services != nil {
		t.Errorf("old heartbeat: %+v, err %v", hb, err)
	}
	res, _ := json.Marshal(Results{Package: &PackageResult{ID: "linux", Version: 1, Applied: true}})
	if string(res) != `{"package":{"id":"linux","version":1,"applied":true}}` {
		t.Errorf("result: %s", res)
	}
}
