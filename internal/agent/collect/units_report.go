// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agent/report"
	"github.com/rbferreira/epiak/internal/agentproto"
)

// UnitReport reads the host's services once a round and keeps the list pending for the server
// (spec 118, FR-001). It adds no series. A round in which the init system cannot be asked changes
// nothing: the server keeps the last list. A host with neither systemd nor OpenRC never has one.
type UnitReport struct {
	List   ServiceLister
	Latest report.Latest[agentproto.ServiceReport]
}

// Round reads the services and makes the list pending when it changed.
func (u *UnitReport) Round(ctx context.Context) error {
	list, err := u.List.Services(ctx)
	if err != nil {
		return err
	}
	r := serviceReport(list, time.Now())
	fp, _ := json.Marshal(struct {
		S []agentproto.Service
		O int
	}{r.Services, r.Omitted})
	u.Latest.Set(r, string(fp))
	return nil
}

// serviceReport puts the failed services first and the rest by name, and cuts the list at
// MaxServices (FR-003).
func serviceReport(list []agentproto.Service, at time.Time) *agentproto.ServiceReport {
	slices.SortFunc(list, func(a, b agentproto.Service) int {
		if fa, fb := a.State == agentproto.ServiceFailed, b.State == agentproto.ServiceFailed; fa != fb {
			if fa {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Unit, b.Unit)
	})
	r := &agentproto.ServiceReport{Version: agentproto.ServiceReportVersion, At: at, Services: list}
	if n := len(list); n > agentproto.MaxServices {
		r.Services, r.Omitted = list[:agentproto.MaxServices], n-agentproto.MaxServices
	}
	return r
}
