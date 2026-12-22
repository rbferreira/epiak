// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/inventory"
)

// TestLocalChecksStayOnTheirHost: the export leaves out the checks defined on hosts (spec 003,
// FR-016), and importing that export neither removes nor changes them.
func TestLocalChecksStayOnTheirHost(t *testing.T) {
	s := newMonitoringService(t)
	if _, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: "web1", Address: "192.0.2.10"}, true); err != nil {
		t.Fatal(err)
	}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, _, err := s.Inventory.SyncLocalChecksTx(ctx, tx, "web1", []inventory.LocalCheck{
			{Name: "mail-queue", Run: "count", File: "/etc/epiak/actions.d/web.yaml", EveryS: 60, TimeoutS: 20}}, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "mail-queue") || strings.Contains(string(raw), "local") {
		t.Errorf("the export carries a local check:\n%s", raw)
	}
	d, err := s.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if !empty(d) {
		t.Errorf("importing the export would change: %+v", d)
	}
	if _, err := s.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Inventory.LocalCheckByName(ctx, "web1", "mail-queue"); err != nil {
		t.Errorf("the local check did not survive the import: %v", err)
	}
}
