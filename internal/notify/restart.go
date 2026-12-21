// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/incident"
)

// Spec 116, part 3: one message says a restart (FR-018, FR-019). The first host is the one the
// others restarted under; the message goes to the channels an incident of that host would reach,
// with no buttons, no incident link and no reply threading.

var _ incident.RestartNotifier = (*Service)(nil)

// maxRestartOthers is how many dependent hosts a restart message names before "and N more".
const maxRestartOthers = 5

// payloadRestart is a restart report stored on a delivery, all times in UTC.
type payloadRestart struct {
	Hosts []payloadRestartedHost `json:"hosts"`
}

type payloadRestartedHost struct {
	Name  string    `json:"name"`
	Kind  string    `json:"kind"`
	Under string    `json:"under,omitempty"`
	Left  time.Time `json:"left"`
	Back  time.Time `json:"back"`
}

// EnqueueRestart queues one host_restarted delivery per channel that an incident of the first host
// would reach (incident.RestartNotifier). An empty report queues nothing.
func (s *Service) EnqueueRestart(ctx context.Context, tx *sql.Tx, r incident.RestartReport) error {
	if len(r.Hosts) == 0 {
		return nil
	}
	hosts := make([]payloadRestartedHost, len(r.Hosts))
	for i, h := range r.Hosts {
		hosts[i] = payloadRestartedHost{
			Name:  h.Name,
			Kind:  h.Kind,
			Under: h.Under,
			Left:  h.Left.UTC(),
			Back:  h.Back.UTC(),
		}
	}
	return s.enqueue(ctx, tx, payload{Event: incident.EventHostRestarted, At: s.Clock.Now(), Restart: &payloadRestart{Hosts: hosts}}, 0)
}

// restartVars fills {restart_text} in lang from catalog entries only (FR-018).
func (r *Renderer) restartVars(vars map[string]string, lang string, pr payloadRestart) {
	if len(pr.Hosts) == 0 {
		return
	}
	msg := func(code string, p map[string]any) string { return r.Catalog.Message(lang, code, p) }
	first := pr.Hosts[0]
	loc := r.loc()
	left, back := first.Left.In(loc), first.Back.In(loc)
	dur := Duration(first.Back.Sub(first.Left))
	var head string
	if left.Format("2006-01-02 15:04") == back.Format("2006-01-02 15:04") {
		head = msg("notify_restart_short", map[string]any{"host": first.Name, "at": left.Format("15:04"), "duration": dur})
	} else {
		head = msg("notify_restart_range", map[string]any{"host": first.Name, "from": left.Format("15:04"), "to": back.Format("15:04"), "duration": dur})
	}
	if len(pr.Hosts) == 1 {
		vars["restart_text"] = head
		return
	}
	others := make([]string, len(pr.Hosts)-1)
	for i, h := range pr.Hosts[1:] {
		others[i] = h.Name
	}
	var list string
	switch {
	case len(others) == 1:
		list = others[0]
	case len(others) <= maxRestartOthers:
		list = msg("notify_restart_list_last", map[string]any{
			"a": strings.Join(others[:len(others)-1], ", "),
			"b": others[len(others)-1],
		})
	default:
		list = msg("notify_restart_list_more", map[string]any{
			"hosts": strings.Join(others[:maxRestartOthers], ", "),
			"n":     len(others) - maxRestartOthers,
		})
	}
	withCode := "notify_restart_with_other"
	if len(others) == 1 {
		withCode = "notify_restart_with_one"
	}
	vars["restart_text"] = head + " " + msg(withCode, map[string]any{"hosts": list})
}

// RestartSample is what a host restart message's variables look like, for the template preview.
func (r *Renderer) RestartSample(lang, event string, vars map[string]string) {
	left := time.Date(2026, 12, 21, 10, 21, 0, 0, r.loc())
	back := left.Add(4 * time.Minute)
	pr := payloadRestart{Hosts: []payloadRestartedHost{
		{Name: "pve1", Kind: agentproto.LeaveReboot, Left: left.UTC(), Back: back.UTC()},
		{Name: "web1", Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left.Add(-30 * time.Second).UTC(), Back: back.Add(30 * time.Second).UTC()},
		{Name: "db1", Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left.Add(-20 * time.Second).UTC(), Back: back.Add(40 * time.Second).UTC()},
	}}
	r.lifecycle(vars, lang, payload{Event: event, Restart: &pr})
}

// webhookRestart is a host_restarted message's structured payload.
type webhookRestart struct {
	Hosts []webhookRestartedHost `json:"hosts"`
}

type webhookRestartedHost struct {
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	Under  string    `json:"under,omitempty"`
	LeftAt time.Time `json:"left_at"`
	BackAt time.Time `json:"back_at"`
}

func webhookRestartOf(pr payloadRestart) *webhookRestart {
	hosts := make([]webhookRestartedHost, len(pr.Hosts))
	for i, h := range pr.Hosts {
		hosts[i] = webhookRestartedHost{
			Name:   h.Name,
			Kind:   h.Kind,
			Under:  h.Under,
			LeftAt: h.Left.UTC(),
			BackAt: h.Back.UTC(),
		}
	}
	return &webhookRestart{Hosts: hosts}
}
