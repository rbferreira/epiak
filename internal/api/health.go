// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentsrv"
	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/hosthealth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/oomwhere"
	"github.com/rbferreira/epiak/internal/packages"
	"github.com/rbferreira/epiak/internal/portwatch"
	"github.com/rbferreira/epiak/internal/server"
)

func (a *API) registerHealth() {
	a.handle("GET", "/hosts/{name}/health", access{perm: auth.PermRead}, a.hostHealth)
}

// healthSeries are the series the list reads, in one selector so the page costs two queries.
const healthSeries = `node_boot_time_seconds|epiak_last_shutdown_clean|node_vmstat_oom_kill|node_timex_sync_status|` +
	`epiak_kernel_taint|epiak_reboot_required|epiak_reboot_required_since_timestamp_seconds|epiak_system_source|` +
	`epiak_updates_pending|epiak_updates_lists_timestamp_seconds|node_memory_SwapTotal_bytes|node_memory_SwapFree_bytes`

// hostHealth answers a host's health checks (spec 087, part 3), built from the same series and
// the same open incidents as everything else, so it cannot disagree with them.
func (a *API) hostHealth(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	name := r.PathValue("name")
	ctx := r.Context()
	h, err := a.Inventory.GetHost(ctx, name)
	if err != nil {
		return err
	}
	now := a.Clock.Now()
	in := hosthealth.Input{Now: now, Series: map[string][]hosthealth.Sample{}}
	ag, err := a.Agents.Get(ctx, name)
	switch {
	case err == nil:
		in.Agent = &hosthealth.AgentFact{Version: ag.Version, Connected: ag.Connected, Behind: ag.Behind}
	case errors.Is(err, agentsrv.ErrNoAgent):
	default:
		return a.agentError(err)
	}
	// The package that collects the signals is the Linux one: the host's, or the one Epiak chooses
	// for a host whose agent is asking (spec 005).
	in.Linux = h.Package != nil && *h.Package == packages.Linux ||
		h.Package == nil && h.PackageChosenBy == inventory.ChosenAuto && in.Agent != nil
	if a.Query != nil {
		quoted := promString(name)
		samples, err := a.Query.Vector(ctx, `{host=`+quoted+`,__name__=~"`+healthSeries+`"}`, now)
		if err != nil {
			return fmt.Errorf("api: health series: %w", err)
		}
		for _, s := range samples {
			n := s.Labels["__name__"]
			in.Series[n] = append(in.Series[n], hosthealth.Sample{Labels: s.Labels, Value: s.Value})
		}
		if len(in.Series["node_vmstat_oom_kill"]) > 0 {
			if oom, err := a.Query.Vector(ctx, `round(increase(node_vmstat_oom_kill{host=`+quoted+`}[24h]))`, now); err == nil && len(oom) > 0 {
				in.OOM24h = &oom[0].Value
			}
		}
	}
	if in.OOM24h != nil && *in.OOM24h > 0 {
		// Where the latest one happened is a courtesy: a read that fails leaves it out of the answer.
		kills, err := (&oomwhere.Finder{DB: a.DB}).Kills(ctx, name, now.Add(-24*time.Hour), time.Time{})
		if err != nil {
			a.Log.WarnContext(ctx, "reading the host's out-of-memory kills failed", "host", name, "err", err)
		} else if len(kills) > 0 {
			in.OOMLast = &kills[len(kills)-1]
		}
	}
	if a.Ports != nil {
		if err := a.portFacts(ctx, name, &in); err != nil {
			return err
		}
	}
	if in.Open, err = a.openOfHost(ctx, name); err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusOK, hosthealth.Build(in))
	return nil
}

// openOfHost maps the linux package's rules, and the agent, to the incident each has open on the
// host, with its severity.
func (a *API) openOfHost(ctx context.Context, host string) (map[string]hosthealth.Open, error) {
	out := map[string]hosthealth.Open{}
	objects := a.Engine.Objects(a.Clock.Now())
	if o, ok := objects["agent:"+host]; ok && o.Incident != nil {
		out["agent"] = hosthealth.Open{ID: *o.Incident}
	}
	ts, err := a.Thresholds.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range ts {
		if t.Package != packages.Linux {
			continue
		}
		prefix := "threshold:" + strconv.FormatInt(t.ID, 10) + "/"
		for key, o := range objects {
			if o.Host == host && o.Incident != nil && strings.HasPrefix(key, prefix) {
				out[t.Name] = hosthealth.Open{ID: *o.Incident}
			}
		}
	}
	return out, a.openSeverities(ctx, out)
}

// openSeverities gives each incident its severity, and drops the ones that are no longer open: the
// engine lists an incident for one pass after it resolved, and its row stays. Only a missing row
// drops an entry; any other error is the caller's.
func (a *API) openSeverities(ctx context.Context, out map[string]hosthealth.Open) error {
	for k, o := range out {
		var sev string
		err := a.DB.Read().QueryRowContext(ctx, `SELECT severity FROM incidents WHERE id = ? AND state != 'resolved'`, o.ID).Scan(&sev)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			delete(out, k) // closed since the engine's last pass
		case err != nil:
			return err
		default:
			o.Severity = sev
			out[k] = o
		}
	}
	return nil
}

// portFacts fills the list's ports and firewall items from what the server keeps (spec 087, part 2).
func (a *API) portFacts(ctx context.Context, host string, in *hosthealth.Input) error {
	view, err := a.Ports.Ports(ctx, host)
	if err != nil {
		return err
	}
	if view.HasReport {
		set, err := a.Settings.Get(ctx)
		if err != nil {
			return err
		}
		f := &hosthealth.PortsFact{Probe: set.PortsProbe}
		seen := map[string]bool{}
		for _, l := range view.Listeners {
			if l.GoneAt != nil && !l.Exposed {
				continue // not listening now; one still alerting (portwatch.GoneQuiet) is counted as it alerts
			}
			k := l.Proto + "/" + strconv.Itoa(l.Port)
			if seen[k+l.Scope] {
				continue
			}
			seen[k+l.Scope] = true
			switch {
			case l.Scope == portwatch.ScopeLoopback:
				f.Loopback++
			case l.Ephemeral:
			default:
				f.Listening++
				if l.Proto == "udp" {
					f.UDP++
				}
				if l.New && !seen["new"+k] {
					seen["new"+k] = true
					f.New++
					if l.Exposed {
						f.Exposed++
					}
				}
			}
		}
		in.Listeners = f
	}
	fw, err := a.Ports.Firewall(ctx, host)
	if err != nil || fw == nil {
		return err
	}
	in.Firewall = &hosthealth.FirewallFact{Active: fw.Active, ProtectedOnce: fw.ProtectedOnce, Files: len(fw.Report.Files),
		ChangedAt: fw.ChangedAt, Reduced: fw.Reduced}
	return nil
}
