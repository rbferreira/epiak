// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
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
