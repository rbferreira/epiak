// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/statuspages"
)

func withStatusPages(t *testing.T) *Service {
	t.Helper()
	s := newMonitoringService(t)
	s.StatusPages = statuspages.New(s.DB, fakeClock())
	return s
}

// TestStatusPagesRoundTrip (spec 055): pages export with their entries and no secret, a re-import
// of the same file changes nothing, an import creates a page without a link, and a page missing
// from the file is revoked only when asked.
func TestStatusPagesRoundTrip(t *testing.T) {
	s := withStatusPages(t)
	p, secret, err := s.StatusPages.Create(ctx, statuspages.Input{Name: "Services", Open: true, Entries: []statuspages.Entry{
		{Kind: "host", Ref: "web1", DisplayName: "Website"}, {Kind: "label", Ref: "env=prod", DisplayName: "Production"}}}, "admin", true)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"status_pages:", "Services:", "open: true", "display_name: Website", "ref: env=prod"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, secret) {
		t.Error("the export holds the link's secret")
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	fresh := withStatusPages(t)
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil || len(d.Added) != 1 || d.Added[0].Kind != "status_page" {
		t.Fatalf("fresh preview: %+v %v", d, err)
	}
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	got, err := fresh.StatusPages.Open(ctx)
	if err != nil || got.Name != "Services" || got.Linked || len(got.Entries) != 2 {
		t.Fatalf("imported: %+v %v", got, err)
	}

	// Changed in the file: one change; missing from the file: revoked only with removeMissing.
	changed := strings.Replace(out, "display_name: Website", "display_name: Site", 1)
	d, err = s.Preview(ctx, []byte(changed), false)
	if err != nil || len(d.Changed) != 1 {
		t.Fatalf("changed: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, []byte(changed), false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if now, _ := s.StatusPages.Get(ctx, p.ID); now.Entries[0].DisplayName != "Site" {
		t.Errorf("after change: %+v", now.Entries)
	}
	if _, err := s.StatusPages.BySecret(ctx, secret); err != nil {
		t.Errorf("an import that changes a page must keep its link: %v", err)
	}
	none := "apiVersion: " + APIVersion + "\nkind: " + Kind + "\n"
	if d, err := s.Preview(ctx, []byte(none), false); err != nil || len(d.Removed) != 0 {
		t.Errorf("without removeMissing: %+v %v", d, err)
	}
	d, err = s.Preview(ctx, []byte(none), true)
	if err != nil || len(d.Removed) != 1 {
		t.Fatalf("removeMissing: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, []byte(none), true, d.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StatusPages.BySecret(ctx, secret); err == nil {
		t.Error("the link of a page removed by an import still works")
	}
}

// TestStatusPageCheckByName: a check entry is exported by its host and name, so imported where the
// ids differ it still shows that check, even one the same file adds (#673). A file written by an
// older version, with the check's id, is read as it always was.
func TestStatusPageCheckByName(t *testing.T) {
	addCheck := func(t *testing.T, s *Service, host, address string) inventory.Check {
		t.Helper()
		if _, err := s.Inventory.CreateHost(ctx, inventory.Host{Name: host, Address: address}, false); err != nil {
			t.Fatal(err)
		}
		c, err := s.Inventory.CreateCheck(ctx, inventory.Check{Host: host, Name: "ping", Type: inventory.TypePing, Enabled: true,
			Params: inventory.Params{Address: address}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	s := withStatusPages(t)
	c := addCheck(t, s, "web1", "192.0.2.10")
	if _, _, err := s.StatusPages.Create(ctx, statuspages.Input{Name: "Services", Entries: []statuspages.Entry{
		{Kind: "check", Ref: strconv.FormatInt(c.ID, 10), DisplayName: "Website"}}}, "admin", true); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "ref: check:web1/ping") {
		t.Errorf("the check entry is not exported by name:\n%s", raw)
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	fresh := withStatusPages(t)
	addCheck(t, fresh, "nas2", "192.0.2.20") // takes the id web1/ping had
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Apply(ctx, raw, false, d.Hash); err != nil {
		t.Fatal(err)
	}
	pages, err := fresh.StatusPages.List(ctx)
	if err != nil || len(pages) != 1 || len(pages[0].Entries) != 1 {
		t.Fatalf("imported: %+v %v", pages, err)
	}
	ref := pages[0].Entries[0].Ref
	id, _ := strconv.ParseInt(ref, 10, 64)
	if got, err := fresh.Inventory.GetCheck(ctx, id); err != nil || got.DisplayName() != "web1/ping" {
		t.Errorf("the entry shows %q %v, want web1/ping", got.DisplayName(), err)
	}

	older := strings.Replace(string(raw), "ref: check:web1/ping", "ref: \""+ref+"\"", 1)
	if d, err := fresh.Preview(ctx, []byte(older), false); err != nil {
		t.Fatalf("a file with the check's id: %v", err)
	} else if _, err := fresh.Apply(ctx, []byte(older), false, d.Hash); err != nil {
		t.Fatal(err)
	}
	if pages, _ := fresh.StatusPages.List(ctx); pages[0].Entries[0].Ref != ref {
		t.Errorf("the id from an older file: %+v", pages[0].Entries)
	}
}

func TestStatusPagesTwoOpenRefused(t *testing.T) {
	s := withStatusPages(t)
	file := "apiVersion: " + APIVersion + "\nkind: " + Kind + `
status_pages:
  A: {open: true, entries: [{kind: host, ref: h, display_name: A}]}
  B: {open: true, entries: [{kind: host, ref: h, display_name: B}]}
`
	if _, err := s.Preview(ctx, []byte(file), false); err == nil {
		t.Error("two open pages accepted")
	}
}

func fakeClock() *clock.Fake { return clock.NewFake(time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)) }
