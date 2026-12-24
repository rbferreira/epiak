// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rbferreira/epiak/internal/agentproto"
)

type fakeServices struct {
	list []agentproto.Service
	err  error
}

func (f *fakeServices) Services(context.Context) ([]agentproto.Service, error) {
	return append([]agentproto.Service(nil), f.list...), f.err
}

// Spec 118, FR-001 and FR-003: the failed services first, then by name, at most MaxServices, sent
// when the list changes; a round that cannot ask keeps the list.
func TestUnitReport(t *testing.T) {
	f := &fakeServices{list: []agentproto.Service{
		{Unit: "sshd.service", State: "active"},
		{Unit: "backup.service", State: "inactive", Scheduled: true},
		{Unit: "nginx.service", State: "failed"},
	}}
	u := &UnitReport{List: f}
	ctx := context.Background()
	if err := u.Round(ctx); err != nil {
		t.Fatal(err)
	}
	r := u.Latest.Pending()
	if r == nil || r.Version != agentproto.ServiceReportVersion || len(r.Services) != 3 ||
		r.Services[0].Unit != "nginx.service" || r.Services[1].Unit != "backup.service" || !r.Services[1].Scheduled {
		t.Fatalf("report %+v", r)
	}
	u.Latest.MarkSent(r)
	if err := u.Round(ctx); err != nil || u.Latest.Pending() != nil {
		t.Errorf("an unchanged list is pending again: %v", err)
	}
	f.err = errors.New("the bus does not answer")
	if err := u.Round(ctx); err == nil || u.Latest.Pending() != nil {
		t.Errorf("a failed round changed the list: %v", err)
	}

	f.err, f.list = nil, nil
	for i := range agentproto.MaxServices + 3 {
		f.list = append(f.list, agentproto.Service{Unit: fmt.Sprintf("u%04d.service", i), State: "active"})
	}
	f.list = append(f.list, agentproto.Service{Unit: "zz.service", State: "failed"})
	if err := u.Round(ctx); err != nil {
		t.Fatal(err)
	}
	r = u.Latest.Pending()
	if len(r.Services) != agentproto.MaxServices || r.Omitted != 4 || r.Services[0].Unit != "zz.service" {
		t.Errorf("cut: %d listed, %d omitted, first %s", len(r.Services), r.Omitted, r.Services[0].Unit)
	}
}

// FR-004: OpenRC's started and failed services, a crashed one as failed, none scheduled; a host
// with neither init system has no list.
func TestOpenRCServices(t *testing.T) {
	root := t.TempDir()
	touch := func(rel string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	i := InitUnits{Systemd: noSystemd{}, OpenRC: OpenRC{Root: root}}
	if _, err := i.Services(context.Background()); !errors.Is(err, ErrNoSystemd) {
		t.Fatalf("no init system: %v", err)
	}
	touch("run/openrc/softlevel")
	touch("run/openrc/started/sshd")
	touch("run/openrc/started/crond")
	touch("run/openrc/failed/nginx")
	touch("run/openrc/started/-bad")
	list, err := i.Services(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range list {
		if s.Scheduled {
			t.Errorf("%s scheduled under OpenRC", s.Unit)
		}
		got[s.Unit] = s.State
	}
	if len(got) != 3 || got["nginx"] != "failed" || got["sshd"] != "active" || got["crond"] != "active" {
		t.Errorf("services %v", got)
	}
}
