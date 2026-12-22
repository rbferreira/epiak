// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
	"github.com/rbferreira/epiak/internal/incident"
)

func TestRestartSentences(t *testing.T) {
	r := renderer(t, "")
	base := time.Date(2026, 12, 21, 10, 21, 0, 0, time.UTC)
	hosts := func(kind string, left, back time.Time, others ...string) []payloadRestartedHost {
		out := []payloadRestartedHost{{Name: "pve1", Kind: kind, Left: left, Back: back}}
		for _, o := range others {
			out = append(out, payloadRestartedHost{Name: o, Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left, Back: back})
		}
		return out
	}
	for _, tc := range []struct {
		name, lang string
		hosts      []payloadRestartedHost
		want       string
	}{
		{"one host, en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute)),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min)."},
		{"one host, pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute)),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min)."},
		{"one host poweroff keeps the same sentence, en", "en", hosts(agentproto.LeavePoweroff, base, base.Add(4*time.Minute)),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min)."},
		{"within the minute, en", "en", hosts(agentproto.LeaveReboot, base.Add(5*time.Second), base.Add(25*time.Second)),
			"🔄 pve1 restarted at 10:21 and was back in 20 s."},
		{"within the minute, pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base.Add(5*time.Second), base.Add(25*time.Second)),
			"🔄 O host pve1 reiniciou às 10:21 e voltou em 20 s."},
		{"two hosts (singular in pt-BR), en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1"),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1."},
		{"two hosts (singular in pt-BR), pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1"),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciou web1."},
		{"three hosts, en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1"),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1 and db1."},
		{"three hosts, pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1"),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1 e db1."},
		{"four hosts, en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1"),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1, db1 and cache1."},
		{"four hosts, pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1"),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1, db1 e cache1."},
		{"eight hosts, en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1", "app1", "app2", "app3", "app4"),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1, db1, cache1, app1, app2 and 2 more."},
		{"eight hosts, pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1", "app1", "app2", "app3", "app4"),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1, db1, cache1, app1, app2 e mais 2."},
		{"nine hosts (three more), en", "en", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1", "app1", "app2", "app3", "app4", "app5"),
			"🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1, db1, cache1, app1, app2 and 3 more."},
		{"nine hosts (three more), pt-BR", "pt-BR", hosts(agentproto.LeaveReboot, base, base.Add(4*time.Minute), "web1", "db1", "cache1", "app1", "app2", "app3", "app4", "app5"),
			"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1, db1, cache1, app1, app2 e mais 3."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := r.Vars(tc.lang, incident.Snapshot{}, base)
			pr := payloadRestart{Hosts: tc.hosts}
			r.lifecycle(vars, tc.lang, payload{Event: incident.EventHostRestarted, Restart: &pr})
			got := Render(r.Template(Channel{Language: tc.lang}, incident.EventHostRestarted), vars)
			if got != tc.want {
				t.Errorf("\n got  %q\n want %q", got, tc.want)
			}
		})
	}

	// Times are shown in the installation's time zone.
	sp := zone(t, "America/Sao_Paulo")
	r.Location = func() *time.Location { return sp }
	utcLeft := time.Date(2026, 12, 21, 13, 21, 0, 0, time.UTC)
	vars := r.Vars("pt-BR", incident.Snapshot{}, utcLeft)
	pr := payloadRestart{Hosts: hosts(agentproto.LeaveReboot, utcLeft, utcLeft.Add(4*time.Minute))}
	r.lifecycle(vars, "pt-BR", payload{Event: incident.EventHostRestarted, Restart: &pr})
	if got, want := Render(r.Template(Channel{Language: "pt-BR"}, incident.EventHostRestarted), vars),
		"🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min)."; got != want {
		t.Errorf("zone pt-BR: got %q, want %q", got, want)
	}

	// Template validation and preview sample work in both languages.
	for _, lang := range []string{"en", "pt-BR"} {
		tmpl := r.Template(Channel{Language: lang}, incident.EventHostRestarted)
		if err := ValidateTemplate(incident.EventHostRestarted, tmpl); err != nil {
			t.Errorf("%s default template invalid: %v", lang, err)
		}
		sv := r.Vars(lang, incident.Snapshot{}, base)
		r.RestartSample(lang, incident.EventHostRestarted, sv)
		if got := Render(tmpl, sv); !strings.Contains(got, "pve1") || !strings.Contains(got, "web1") || !strings.Contains(got, "db1") {
			t.Errorf("%s sample: %q", lang, got)
		}
	}
}

func TestEnqueueRestartEmptyQueuesNothing(t *testing.T) {
	s, _ := newService(t)
	hook(t, s, "a", true)
	hook(t, s, "b", true)
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		return s.EnqueueRestart(ctx, tx, incident.RestartReport{})
	}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.Read().QueryRow(`SELECT COUNT(*) FROM deliveries`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("empty report queued %d deliveries, want 0", n)
	}
}

func TestEnqueueRestartOneDeliveryPerEnabledChannel(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	token := "123456:" + strings.Repeat("a", 30)
	for _, c := range []Channel{
		{Name: "en", Kind: Telegram, ChatID: "1", Language: "en", Enabled: true},
		{Name: "pt", Kind: Telegram, ChatID: "2", Language: "pt-BR", Enabled: true},
		{Name: "off", Kind: Telegram, ChatID: "3", Language: "en", Enabled: false},
	} {
		if _, _, err := s.Store.Create(ctx, c, token); err != nil {
			t.Fatal(err)
		}
	}
	left := time.Date(2026, 12, 21, 10, 21, 0, 0, time.UTC)
	back := left.Add(4 * time.Minute)
	rep := incident.RestartReport{Hosts: []incident.RestartedHost{
		{Name: "pve1", Kind: agentproto.LeaveReboot, Left: left, Back: back},
		{Name: "web1", Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left, Back: back},
		{Name: "db1", Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left, Back: back},
	}}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.EnqueueRestart(ctx, tx, rep) }); err != nil {
		t.Fatal(err)
	}
	var total, withIncident int
	if err := s.DB.Read().QueryRow(`SELECT COUNT(*), COUNT(incident_id) FROM deliveries WHERE event = ?`, incident.EventHostRestarted).Scan(&total, &withIncident); err != nil {
		t.Fatal(err)
	}
	if total != 2 || withIncident != 0 {
		t.Fatalf("queued %d deliveries (%d with incident_id), want 2 with NULL incident_id", total, withIncident)
	}
	chans, err := s.Store.Enabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range chans {
		if _, err := s.Drain(ctx, ch); err != nil {
			t.Fatal(err)
		}
	}
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if len(bot.calls) != 2 || bot.calls[0] != "sendMessage" || bot.calls[1] != "sendMessage" {
		t.Fatalf("calls: %v", bot.calls)
	}
	for i := range bot.calls {
		if bot.replies[i] != 0 || bot.markups[i] != "null" {
			t.Errorf("message %d had reply %d or markup %s, want plain message", i, bot.replies[i], bot.markups[i])
		}
	}
	wantEN := "🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1 and db1."
	wantPT := "🔄 O host pve1 reiniciou: ficou fora das 10:21 às 10:25 (4 min). Com ele, reiniciaram web1 e db1."
	if bot.texts[0] != wantEN || bot.texts[1] != wantPT {
		t.Errorf("texts:\n got  %q\n want %q", bot.texts, []string{wantEN, wantPT})
	}
}

func TestEnqueueRestartRouting(t *testing.T) {
	s, _ := newService(t)
	hook(t, s, "ops", true)
	hook(t, s, "dev", true)
	hook(t, s, "off", false)
	labelled(t, s, "pve1", `{"env":"prod"}`)
	labelled(t, s, "pve2", `{"env":"dev"}`)
	if _, err := s.Store.SetRouting(ctx, Routing{Rules: []Rule{
		{Severities: []string{"critical"}, Labels: map[string]string{"env": "prod"}, Channels: []string{"ops"}},
		{Labels: map[string]string{"env": "dev"}, Channels: []string{"dev"}},
	}}); err != nil {
		t.Fatal(err)
	}
	left := time.Date(2026, 12, 21, 10, 21, 0, 0, time.UTC)
	back := left.Add(4 * time.Minute)
	sendAndList := func(host string) []string {
		t.Helper()
		if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`DELETE FROM deliveries`); err != nil {
				return err
			}
			return s.EnqueueRestart(ctx, tx, incident.RestartReport{Hosts: []incident.RestartedHost{
				{Name: host, Kind: agentproto.LeaveReboot, Left: left, Back: back},
				{Name: "web1", Kind: agentproto.LeavePoweroff, Under: host, Left: left, Back: back},
			}})
		}); err != nil {
			t.Fatal(err)
		}
		rows, err := s.DB.Read().Query(`SELECT c.name FROM deliveries d JOIN channels c ON c.id = d.channel_id ORDER BY c.name`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return out
	}
	if got := sendAndList("pve1"); !slices.Equal(got, []string{"ops"}) {
		t.Errorf("pve1 routed to %v, want [ops]", got)
	}
	if got := sendAndList("pve2"); !slices.Equal(got, []string{"dev"}) {
		t.Errorf("pve2 routed to %v, want [dev]", got)
	}
	if got := sendAndList("pve3"); !slices.Equal(got, []string{"dev", "ops"}) {
		t.Errorf("unmatched host fell back to %v, want [dev ops]", got)
	}
	var routes int
	if err := s.DB.Read().QueryRow(`SELECT COUNT(*) FROM incident_routes`).Scan(&routes); err != nil || routes != 0 {
		t.Errorf("incident_routes has %d rows (%v), want 0 for incident-less restart messages", routes, err)
	}
}

func TestRestartWebhookBody(t *testing.T) {
	s, _ := newService(t)
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- body
	}))
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Language: "en", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	sp := zone(t, "America/Sao_Paulo")
	left := time.Date(2026, 12, 21, 7, 21, 0, 0, sp) // 10:21:00Z
	back := left.Add(4 * time.Minute)                // 10:25:00Z
	rep := incident.RestartReport{Hosts: []incident.RestartedHost{
		{Name: "pve1", Kind: agentproto.LeaveReboot, Left: left, Back: back},
		{Name: "web1", Kind: agentproto.LeavePoweroff, Under: "pve1", Left: left.Add(-30 * time.Second), Back: back.Add(30 * time.Second)},
	}}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.EnqueueRestart(ctx, tx, rep) }); err != nil {
		t.Fatal(err)
	}
	chans, err := s.Store.Enabled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	body := <-got
	if body["event"] != incident.EventHostRestarted || body["incident"] != nil {
		t.Fatalf("body: %v", body)
	}
	if body["summary"] != "🔄 pve1 restarted: away from 10:21 to 10:25 (4 min). With it: web1." {
		t.Errorf("summary: %q", body["summary"])
	}
	rs, _ := body["restart"].(map[string]any)
	hs, _ := rs["hosts"].([]any)
	if len(hs) != 2 {
		t.Fatalf("restart hosts: %v", body["restart"])
	}
	h0 := hs[0].(map[string]any)
	h1 := hs[1].(map[string]any)
	if h0["name"] != "pve1" || h0["kind"] != agentproto.LeaveReboot || h0["under"] != nil ||
		h0["left_at"] != "2026-12-21T10:21:00Z" || h0["back_at"] != "2026-12-21T10:25:00Z" {
		t.Errorf("first host: %v", h0)
	}
	if h1["name"] != "web1" || h1["kind"] != agentproto.LeavePoweroff || h1["under"] != "pve1" ||
		h1["left_at"] != "2026-12-21T10:20:30Z" || h1["back_at"] != "2026-12-21T10:25:30Z" {
		t.Errorf("second host: %v", h1)
	}
}
