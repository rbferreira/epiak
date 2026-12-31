// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/kfault"
)

// testKernelFaults is the server's kernelFaults with the evaluator played by hand: once accepted,
// the series of key is forgotten as the evaluator would on its next round.
type testKernelFaults struct {
	finder *kfault.Finder
	clock  clock.Clock
	eng    *incident.Engine
	key    string
}

func (k *testKernelFaults) State(ctx context.Context, host, flag string) (kfault.State, error) {
	return k.finder.State(ctx, host, flag)
}

func (k *testKernelFaults) Accept(ctx context.Context, host, flag, by string) (kfault.Accept, error) {
	a, err := k.finder.Accept(ctx, host, flag, by, k.clock.Now())
	if err == nil && k.key != "" {
		k.eng.ForgetBy(ctx, k.key, incident.Accepted, by)
	}
	return a, err
}

func (k *testKernelFaults) Remove(ctx context.Context, host, flag string) (bool, error) {
	return k.finder.Remove(ctx, host, flag)
}

// Spec 121: an administrator accepts the fault of a kernel fault incident for the kernel it
// happens on; the incident closes naming who, and the acceptance can be taken back.
func TestKernelFaultIsAcceptedForItsKernel(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	e.expect(a.do("POST", "/hosts", map[string]any{"name": "pve2", "address": "192.0.2.2"}), 201, "")
	e.expect(a.do("POST", "/users", map[string]any{"username": "op", "password": newPassword, "role": "operator"}), 201, "")
	eng := e.api.Engine.(*incident.Engine)
	now := e.clock.Now()
	event := func(key, kind, detail string, at time.Time) {
		sqlExec(e, `INSERT INTO host_events (host_id, at, kind, dedupe, detail, recorded_at)
			SELECT id, ?, ?, ?, ?, ? FROM hosts WHERE name = 'pve2'`, db.FormatTime(at), kind, key, detail, db.FormatTime(now))
	}
	open := func(key, name string) int64 {
		t.Helper()
		eng.Ensure(inventory.Node{Key: key, Name: name, Parents: []string{"host:pve2"}, Host: "pve2", Severity: inventory.Medium, Quiet: true})
		eng.Report("host:pve2", false, "", e.clock.Now())
		eng.Report(key, true, "@threshold|1.00||>|0|linux_kernel_fault", e.clock.Now())
		for _, i := range a.do("GET", "/incidents?state=open", nil).list {
			if m := i.(map[string]any); m["root"] == key {
				return int64(m["id"].(float64))
			}
		}
		t.Fatalf("no incident opened on %s", key)
		return 0
	}
	// An oops nobody read in the log, and another incident altogether: neither can be accepted.
	oops := open("threshold:27/oops", "@linux_kernel_fault|pve2|oops")
	e.expect(a.do("POST", fmt.Sprintf("/incidents/%d/kernel-fault/accept", oops), nil), 409, "kernel_fault_unread")
	other := open("threshold:9/disk", "@linux_disk_usage|pve2|/")
	e.expect(a.do("POST", fmt.Sprintf("/incidents/%d/kernel-fault/accept", other), nil), 409, "kernel_fault_not_one")
	if r := a.do("GET", fmt.Sprintf("/incidents/%d", other), nil); r.body["kernel_fault"] != nil {
		t.Errorf("another incident has a kernel fault: %v", r.body["kernel_fault"])
	}

	event("r1", "reboot", `{"shutdown":"clean"}`, now.Add(-time.Minute))
	event("k1", "kernel_fault", `{"flag":"warning","where":"arch/x86/mm/pat/set_memory.c:721","func":"__change_page_attr_set_clr","msg":"CPA detected W^X violation","release":"7.0.14-32-pve"}`, now.Add(-55*time.Second))
	key := "threshold:27/warning"
	id := open(key, "@linux_kernel_fault|pve2|warning")
	path := fmt.Sprintf("/incidents/%d", id)
	r := a.do("GET", path, nil)
	kf, _ := r.body["kernel_fault"].(map[string]any)
	if kf == nil || kf["host"] != "pve2" || kf["flag"] != "warning" || kf["fault"] != "arch/x86/mm/pat/set_memory.c:721" ||
		kf["release"] != "7.0.14-32-pve" || kf["accepted"] != nil || kf["several"] != false {
		t.Fatalf("kernel fault of the incident: %v", r.body["kernel_fault"])
	}
	if reason, _ := r.body["reason"].(string); !strings.Contains(reason, "CPA detected W^X violation (arch/x86/mm/pat/set_memory.c:721") {
		t.Errorf("reason: %q", reason)
	}

	op := e.client()
	e.expect(op.login("op", newPassword), 200, "")
	e.expect(op.do("POST", path+"/kernel-fault/accept", nil), 403, "forbidden")
	e.api.KernelFaults.(*testKernelFaults).key = key
	r = a.do("POST", path+"/kernel-fault/accept", nil)
	e.expect(r, 200, "")
	if acc, _ := r.body["accepted"].(map[string]any); acc == nil || acc["by"] != "admin" || acc["release"] != "7.0.14-32-pve" {
		t.Fatalf("accepted: %v", r.body)
	}
	r = a.do("GET", path, nil)
	if r.body["state"] != "resolved" || r.body["resolution"] != "accepted" {
		t.Fatalf("the incident did not close as accepted: %v %v", r.body["state"], r.body["resolution"])
	}
	if c, _ := r.body["closing"].(string); !strings.HasPrefix(c, "admin accepted this fault as known") {
		t.Errorf("closing: %q", c)
	}
	if kf, _ := r.body["kernel_fault"].(map[string]any); kf == nil || kf["accepted"] == nil {
		t.Errorf("the closed incident does not show the acceptance: %v", r.body["kernel_fault"])
	}
	if r := a.do("GET", "/audit?action=kernel_fault.accept", nil); len(r.list) != 1 {
		t.Errorf("audit: %v", r.list)
	}
	e.expect(a.do("POST", path+"/kernel-fault/accept", nil), 409, "incident_not_open")

	// Taken back from the closed incident's page; twice changes nothing.
	e.expect(op.do("DELETE", path+"/kernel-fault/accept", nil), 403, "forbidden")
	e.expect(a.do("DELETE", path+"/kernel-fault/accept", nil), 204, "")
	e.expect(a.do("DELETE", path+"/kernel-fault/accept", nil), 204, "")
	if kf, _ := a.do("GET", path, nil).body["kernel_fault"].(map[string]any); kf == nil || kf["accepted"] != nil {
		t.Errorf("still accepted: %v", kf)
	}
	if r := a.do("GET", "/audit?action=kernel_fault.accept_removed", nil); len(r.list) != 1 {
		t.Errorf("audit of the removal: %v", r.list)
	}
}
