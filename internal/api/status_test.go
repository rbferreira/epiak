// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"
	"time"
)

// #247: the status names the machine's zone, which counts while the time zone setting is empty.
func TestStatusNamesTheMachineZone(t *testing.T) {
	e := newEnv(t, newPassword)
	a := adminClient(e)
	r := a.do("GET", "/status", nil)
	e.expect(r, 200, "")
	z, ok := r.body["machine_zone"].(map[string]any)
	name, off := time.Now().In(time.Local).Zone()
	if !ok || z["name"] != name || z["offset_s"] != float64(off) {
		t.Fatalf("machine_zone: %v, want %s %d", r.body["machine_zone"], name, off)
	}
}
