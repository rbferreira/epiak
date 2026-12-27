// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Spec 101: after an outage Epiak says it once. The case of 2026-12-02 replayed with invented
// names: Epiak away 379 s without a clean stop, six machines restarted without a clean shutdown,
// services that fail for seconds or minutes while still starting, a reader that fails once, two
// guests left off because they do not start at boot, and one host that never comes back.

type outage struct {
	t     *testing.T
	s     *Service
	clk   *clock.Fake
	eng   *incident.Engine
	bot   *fakeBot
	start time.Time
}

func hostNode(name string, parents ...string) inventory.Node {
	ps := make([]string, len(parents))
	for i, p := range parents {
		ps[i] = "host:" + p
	}
	return inventory.Node{Key: "host:" + name, Name: name, Parents: ps, Severity: inventory.Critical, ConfirmS: 60,
		Flapping: true, Reminders: true}
}

func checkNode(id int, hostName, check string) inventory.Node {
	return inventory.Node{Key: fmt.Sprintf("check:%d", id), Name: hostName + "/" + check, Host: hostName,
		Parents: []string{"host:" + hostName}, Severity: inventory.High, ConfirmS: 60, Flapping: true, Reminders: true}
}

func uncleanNode(hostName string) inventory.Node {
	return inventory.Node{Key: "threshold:9/" + hostName, Name: "@linux_reboot_unclean|" + hostName, Host: hostName,
		Parents: []string{"host:" + hostName}, Quiet: true, Severity: inventory.Critical, Flapping: true, Reminders: true, Occurrence: true}
}

var machines = []string{"pve1", "pve2", "pve3", "web1", "git1", "nas1"}

func outageNodes() []inventory.Node {
	nodes := []inventory.Node{
		hostNode("pve1"), hostNode("pve2"), hostNode("pve3"), hostNode("nas1"), hostNode("nas2"),
		hostNode("web1", "pve1"), hostNode("git1", "pve2"), hostNode("media1", "pve3"), hostNode("web3", "pve3"),
		hostNode("lab1", "pve1"), hostNode("notes", "pve2"),
		hostNode("media", "media1"), // a Coolify resource on media1
		{Key: "agent:web3", Name: "web3", Host: "web3", Parents: []string{"host:web3"}, Severity: inventory.High, Flapping: true, Reminders: true, ReleaseS: 60},
		{Key: "proxmox:lab", Name: "lab", Severity: inventory.High, Flapping: true, Reminders: true},
		checkNode(1, "web1", "dns"), checkNode(2, "git1", "ssh"), checkNode(3, "nas1", "smb"), checkNode(4, "media1", "http"),
	}
	for _, m := range machines {
		nodes = append(nodes, uncleanNode(m))
	}
	return nodes
}

// powerCut is the outage internal/outage would have recorded of the case (spec 119): three nodes and a
// machine of its own, with the hosts on them.
type powerCut struct{ again map[string]bool } // hosts that restarted once more, after it

func (p powerCut) Covers(host string, _ time.Time) bool { return !p.again[host] }

func (powerCut) Current() *incident.OutageSummary {
	return &incident.OutageSummary{StartedAt: time.Date(2026, 12, 2, 15, 59, 41, 0, time.UTC), HostsBack: 9, Machines: []string{"pve1", "pve2", "pve3", "nas1"}}
}

func newOutage(t *testing.T, stopClean bool, away time.Duration) *outage {
	t.Helper()
	return newOutageWith(t, stopClean, away, nil)
}

// newOutageWith is newOutage with the engine's notifier wrapped, when wrap is given.
func newOutageWith(t *testing.T, stopClean bool, away time.Duration, wrap func(*Service) incident.Notifier) *outage {
	t.Helper()
	s, clk := newService(t)
	s.Renderer.BaseURL = func() string { return "" } // the summary's lines as the spec writes them
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	t.Cleanup(srv.Close)
	s.TelegramAPI = srv.URL
	token := "123456:" + strings.Repeat("a", 30)
	for _, c := range []Channel{{Name: "en", Kind: Telegram, ChatID: "1", Language: "en", Enabled: true},
		{Name: "pt", Kind: Telegram, ChatID: "2", Language: "pt-BR", Enabled: true}} {
		if _, _, err := s.Store.Create(ctx, c, token); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 2, 16, 6, 0, 0, time.UTC)
	clk.Advance(start.Sub(clk.Now()))
	var n incident.Notifier = s
	if wrap != nil {
		n = wrap(s)
	}
	eng := incident.New(s.DB, clk, slog.New(slog.NewTextHandler(io.Discard, nil)), n, nil)
	s.Renderer.HostOf = eng.HostOf
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Reload(ctx, outageNodes(), incident.DefaultSettings); err != nil {
		t.Fatal(err)
	}
	o := &outage{t: t, s: s, clk: clk, eng: eng, bot: bot, start: start}
	until := time.Time{}
	if incident.Settles(stopClean, away, false) {
		eng.Settle(start.Add(-away), !stopClean)
		until = start.Add(incident.SettleMax)
	}
	kind := "started"
	if !stopClean {
		kind = "restarted"
	}
	if err := s.EnqueueStart(ctx, kind, away, until); err != nil {
		t.Fatal(err)
	}
	return o
}

// run moves time 10 s at a time up to at (from the start), reporting each object as fail says.
func (o *outage) run(to time.Duration, fail func(key string, at time.Duration) (failing bool, reported bool)) {
	for o.clk.Now().Before(o.start.Add(to)) {
		o.clk.Advance(10 * time.Second)
		at := o.clk.Now().Sub(o.start)
		for _, n := range outageNodes() {
			failing, reported := fail(n.Key, at)
			if !reported {
				continue
			}
			reason := "test reason"
			if strings.HasPrefix(n.Key, "threshold:") {
				reason = "@threshold|1||>|0|linux_reboot_unclean"
			}
			o.eng.Report(n.Key, failing, reason, o.clk.Now())
		}
		o.eng.Tick(ctx)
	}
}

// texts drains both channels and returns the messages each received since the last call: what
// was sent, not the edits of a message already there.
func (o *outage) texts() (en, pt []string) {
	o.t.Helper()
	chans, err := o.s.Store.Enabled(ctx)
	if err != nil {
		o.t.Fatal(err)
	}
	for _, ch := range chans {
		o.bot.mu.Lock()
		before := len(o.bot.texts)
		o.bot.mu.Unlock()
		for { // Telegram's pace between messages to one chat moves the clock a little
			next, err := o.s.Drain(ctx, ch)
			if err != nil {
				o.t.Fatal(err)
			}
			if next.IsZero() {
				break
			}
			o.clk.Advance(next.Sub(o.clk.Now()))
		}
		var got []string
		o.bot.mu.Lock()
		for i := before; i < len(o.bot.texts); i++ {
			if o.bot.calls[i] == "sendMessage" {
				got = append(got, o.bot.texts[i])
			}
		}
		o.bot.mu.Unlock()
		if ch.Language == "en" {
			en = append(en, got...)
		} else {
			pt = append(pt, got...)
		}
	}
	return en, pt
}

// theCase is what each object did on 2026-12-02, by how long after Epiak's start.
func theCase(key string, at time.Duration) (failing, reported bool) {
	switch key {
	case "host:nas2":
		return true, true // never comes back
	case "host:web1", "host:git1", "host:media1", "host:web3":
		return at < 90*time.Second, true // still booting
	case "check:1", "check:2", "check:3":
		return at < 80*time.Second, true // refused for 70 s, then they pass
	case "check:4":
		return at < 5*time.Minute+30*time.Second, true // answers 503 for 5 min 30 s
	case "host:media":
		return at < 6*time.Minute, true // the Coolify container is unhealthy for 6 min
	case "agent:web3":
		return at < 7*time.Minute, true
	case "proxmox:lab":
		return at == 10*time.Second, true // fails once
	case "host:lab1", "host:notes":
		return false, true // left off: the reader reads them as off normally (FR-013)
	}
	if strings.HasPrefix(key, "threshold:9/") {
		return at >= time.Minute && at < time.Hour, at >= time.Minute // the agents report the unclean boot
	}
	return false, true
}

func TestTheOutageOf20261202SaysItThreeTimes(t *testing.T) {
	o := newOutage(t, false, 379*time.Second)
	cut := powerCut{again: map[string]bool{}}
	o.eng.SetOutages(cut)
	o.eng.LeftOff("lab1")
	o.eng.LeftOff("notes")
	o.run(10*time.Minute+10*time.Second, theCase)
	en, pt := o.texts()

	wantEN := []string{
		"🟠 Epiak 0.1.0 restarted unexpectedly\nIt was away for about 6 min.\nIt waits up to 10 min for everything to come up before opening alerts.",
		"5 min after Epiak came back, 4 things are still out:\n• The host media is down.\n• The host nas2 is down.\n• The agent of web3 stopped sending data.\n• The http check of media1 is failing.\nEpiak waits another 5 min before opening alerts.",
		"Possible power cut at 15:59. 9 hosts went down and came back, on 4 machines: pve1, pve2, pve3 and nas1. 1 thing did not come back:\n• The host nas2 is down.\nLeft off because they do not start at boot: lab1, notes.",
	}
	wantPT := []string{
		"🟠 Epiak 0.1.0 reiniciou inesperadamente\nFicou fora do ar por cerca de 6 min.\nO Epiak espera até 10 min para tudo subir antes de abrir alertas.",
		"5 min depois da volta do Epiak, 4 coisas ainda estão fora:\n• O host media está fora do ar.\n• O host nas2 está fora do ar.\n• O agente de web3 parou de enviar dados.\n• A checagem http de media1 está falhando.\nO Epiak espera mais 5 min antes de abrir alertas.",
		"Possível queda de energia às 15:59. 9 hosts caíram e voltaram, em 4 máquinas: pve1, pve2, pve3 e nas1. 1 coisa não voltou:\n• O host nas2 está fora do ar.\nFicaram desligados por não iniciarem no boot: lab1, notes.",
	}
	if strings.Join(en, "\n---\n") != strings.Join(wantEN, "\n---\n") {
		t.Errorf("en messages:\n%s\nwant\n%s", strings.Join(en, "\n---\n"), strings.Join(wantEN, "\n---\n"))
	}
	if strings.Join(pt, "\n---\n") != strings.Join(wantPT, "\n---\n") {
		t.Errorf("pt-BR messages:\n%s\nwant\n%s", strings.Join(pt, "\n---\n"), strings.Join(wantPT, "\n---\n"))
	}

	// One incident open, with its true start; none for the restarts, which the outage says (spec 119).
	open := o.eng.Open()
	if len(open) != 1 || open[0].Root != "host:nas2" || !open[0].OpenedAt.Equal(o.start.Add(10*time.Second)) {
		t.Fatalf("open: %+v", open)
	}

	// No probable-cause message: the summary's incidents are not sent one, the records never had an
	// opening to edit, and what closed is not explained after the fact.
	for _, s := range open {
		var notified bool
		if err := o.s.DB.Read().QueryRow(`SELECT notified FROM incidents WHERE id = ?`, s.ID).Scan(&notified); err != nil {
			t.Fatal(err)
		}
		if o.eng.FromSettling(s.ID) {
			continue // cmd/epiak does not queue the cause of these (FR-018)
		}
		if err := o.s.EnqueueCause(ctx, s, notified); err != nil {
			t.Fatal(err)
		}
	}
	o.texts()
	var causes int
	if err := o.s.DB.Read().QueryRow(`SELECT COUNT(*) FROM deliveries WHERE event = 'cause'`).Scan(&causes); err != nil || causes != 0 {
		t.Errorf("cause messages: %d %v", causes, err)
	}
	if !o.eng.FromSettling(rootIncident(t, o, "host:nas2")) {
		t.Error("the summary's incident is not known as opened by the settling")
	}

	// An hour later nothing is said of the restarts; nas2 is reminded of as any incident is.
	o.run(65*time.Minute, theCase)
	en, pt = o.texts()
	for _, m := range append(en, pt...) {
		reminder := strings.Contains(m, "· for") || strings.Contains(m, "· há")
		if !strings.Contains(m, "nas2") || !reminder {
			t.Errorf("after the hour: %q", m)
		}
	}
	if len(en) == 0 {
		t.Error("nas2 had no reminder")
	}
	if open := o.eng.Open(); len(open) != 1 || open[0].Root != "host:nas2" {
		t.Errorf("open after the hour: %+v", open)
	}
	var records int
	if err := o.s.DB.Read().QueryRow(`SELECT COUNT(*) FROM incidents WHERE root LIKE 'threshold:9/%'`).Scan(&records); err != nil || records != 0 {
		t.Errorf("incidents for the restarts: %d %v", records, err)
	}
}

// Spec 119, acceptance 2: one node that crashed with Epiak and its guest is no power cut. Its record
// and the guest's open at the end, without a message of their own, and the summary names them.
func TestOneMachineIsNoPowerCut(t *testing.T) {
	o := newOutage(t, false, 379*time.Second)
	o.run(6*time.Minute, func(key string, at time.Duration) (bool, bool) {
		return (key == "threshold:9/pve1" || key == "threshold:9/web1") && at >= time.Minute, true
	})
	_, pt := o.texts()
	want := "Depois da parada das 15:59: 2 hosts reiniciaram sem desligar direito (pve1, web1). Tudo voltou."
	if len(pt) != 2 || pt[1] != want {
		t.Errorf("messages: %q", pt)
	}
	open := o.eng.Open()
	if len(open) != 2 || !open[0].Occurrence || !open[0].OpenedAt.Equal(o.start.Add(time.Minute)) {
		t.Errorf("open: %+v", open)
	}
}

// Spec 119, FR-007 and FR-008: a machine of the outage that returns after the settling opens
// nothing; one that restarts once more after it opens its incident, and says so.
func TestARestartAfterTheOutage(t *testing.T) {
	o := newOutage(t, false, 379*time.Second)
	cut := powerCut{again: map[string]bool{}}
	o.eng.SetOutages(cut)
	late := func(key string, at time.Duration) (bool, bool) {
		return key == "threshold:9/nas1" && at >= 29*time.Minute, true
	}
	o.run(35*time.Minute, late)
	if en, _ := o.texts(); len(en) != 2 || len(o.eng.Open()) != 0 {
		t.Fatalf("a late return: %q, open %+v", en, o.eng.Open())
	}
	cut.again["nas1"] = true
	o.run(36*time.Minute, late)
	en, _ := o.texts()
	if len(en) != 1 || !strings.HasPrefix(en[0], "🔴 The host nas1 restarted without a clean shutdown") || len(o.eng.Open()) != 1 {
		t.Errorf("a second restart: %q, open %+v", en, o.eng.Open())
	}
}

func rootIncident(t *testing.T, o *outage, root string) int64 {
	t.Helper()
	var id int64
	err := o.s.DB.Read().QueryRow(`SELECT id FROM incidents WHERE root = ? ORDER BY id DESC LIMIT 1`, root).Scan(&id)
	if err != nil && err != sql.ErrNoRows {
		t.Fatal(err)
	}
	return id
}

// Acceptance 2: a clean restart of 10 s does not settle, and a check that fails 60 s after the start
// opens as today.
func TestACleanShortRestartDoesNotSettle(t *testing.T) {
	o := newOutage(t, true, 10*time.Second)
	o.run(3*time.Minute, func(key string, at time.Duration) (bool, bool) {
		return key == "check:4" && at >= time.Minute, true
	})
	en, _ := o.texts()
	if len(en) != 2 || en[0] != "🟢 Epiak 0.1.0 started\nIt was stopped for 10 s." || !strings.HasPrefix(en[1], "🟠 The http check of media1 is failing") {
		t.Errorf("messages: %q", en)
	}
}

// Acceptances 3 and 6: a clean stop of 3 minutes settles; nothing held at 5 minutes makes two
// messages, the second saying everything came back, and a check that starts failing at minute 7
// opens after its own confirmation time.
func TestNothingHeldAtFiveMinutesEndsTheSettling(t *testing.T) {
	o := newOutage(t, true, 3*time.Minute)
	o.run(9*time.Minute, func(key string, at time.Duration) (bool, bool) {
		switch key {
		case "host:web1":
			return at < 2*time.Minute, true
		case "check:4":
			return at >= 7*time.Minute, true
		}
		return false, true
	})
	en, pt := o.texts()
	want := []string{
		"🟢 Epiak 0.1.0 started\nIt was stopped for 3 min.\nIt waits up to 10 min for everything to come up before opening alerts.",
		"After the stop at 16:03, everything came back.",
	}
	if len(en) != 3 || en[0] != want[0] || en[1] != want[1] || !strings.HasPrefix(en[2], "🟠 The http check of media1 is failing") {
		t.Errorf("messages: %q", en)
	}
	if len(pt) < 2 || pt[1] != "Depois da parada das 16:03, tudo voltou." {
		t.Errorf("pt-BR: %q", pt)
	}
	if open := o.eng.Open(); len(open) != 1 || !open[0].OpenedAt.Equal(o.start.Add(8*time.Minute)) {
		t.Errorf("open: %+v", open)
	}
}

// A failure that has begun and is not confirmed at five minutes: nothing says "everything came
// back"; the partial is sent once it is held, and the summary names it.
func TestAFailureBegunAtFiveMinutesIsWaitedFor(t *testing.T) {
	o := newOutage(t, true, 3*time.Minute)
	o.run(11*time.Minute, func(key string, at time.Duration) (bool, bool) {
		return key == "check:4" && at >= 4*time.Minute+30*time.Second, true
	})
	en, _ := o.texts()
	if len(en) != 3 || !strings.HasPrefix(en[1], "5 min after Epiak came back, 1 thing is still out:\n• The http check of media1 is failing.") ||
		!strings.HasPrefix(en[2], "After the stop at 16:03, 1 thing did not come back:\n• The http check of media1 is failing.") {
		t.Errorf("messages: %q", en)
	}
	for _, m := range en {
		if strings.Contains(m, "everything came back") {
			t.Errorf("said everything came back: %q", m)
		}
	}
}

// A host that begins to fail seconds before the ten minutes, above a check held since minute 3:
// the end waits for the host to be confirmed, then one summary names the host, and the check is
// part of its incident. No message says everything came back, and none opens on its own.
func TestTheEndWaitsForAFailureNotConfirmedYet(t *testing.T) {
	o := newOutage(t, true, 3*time.Minute)
	o.run(13*time.Minute, func(key string, at time.Duration) (bool, bool) {
		switch key {
		case "check:1":
			return at >= 2*time.Minute, true
		case "host:web1":
			return at >= 9*time.Minute+30*time.Second, true
		}
		return false, true
	})
	en, _ := o.texts()
	if len(en) != 3 || !strings.HasPrefix(en[1], "5 min after Epiak came back, 1 thing is still out:") ||
		!strings.HasPrefix(en[2], "After the stop at 16:03, 1 thing did not come back:\n• The host web1 is down.") {
		t.Errorf("messages: %q", en)
	}
	open := o.eng.Open()
	if len(open) != 1 || open[0].Root != "host:web1" || len(open[0].Impacted) != 1 {
		t.Errorf("open: %+v", open)
	}
}

// Acceptance 4: an incident open before the stop that passes while settling closes and says so.
func TestAnIncidentFromBeforeTheStopClosesWhileSettling(t *testing.T) {
	o := newOutage(t, true, 0)
	o.run(2*time.Minute, func(key string, at time.Duration) (bool, bool) { return key == "host:nas2", true })
	o.texts()
	// A power cut: the next start settles, and nas2 comes back at minute 3.
	eng := incident.New(o.s.DB, o.clk, slog.New(slog.NewTextHandler(io.Discard, nil)), o.s, nil)
	if err := eng.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := eng.Reload(ctx, outageNodes(), incident.DefaultSettings); err != nil {
		t.Fatal(err)
	}
	o.eng = eng
	o.clk.Advance(5 * time.Minute)
	o.start = o.clk.Now()
	eng.Settle(o.start.Add(-5*time.Minute), false)
	o.run(4*time.Minute, func(key string, at time.Duration) (bool, bool) {
		return key == "host:nas2" && at < 3*time.Minute, true
	})
	en, _ := o.texts()
	if len(en) != 1 || !strings.HasPrefix(en[0], "✅ The host nas2 answers again") {
		t.Errorf("messages: %q", en)
	}
}

// Acceptance 5: a failure held while settling that still fails at the end opens with its real
// start, and its reminder later is an ordinary reminder.
func TestAHeldFailureOpensWithItsStartAndIsReminded(t *testing.T) {
	o := newOutage(t, false, time.Minute)
	o.run(41*time.Minute, func(key string, at time.Duration) (bool, bool) {
		return key == "host:nas2" && at >= 2*time.Minute, true
	})
	en, _ := o.texts()
	if len(en) != 4 || !strings.HasPrefix(en[1], "5 min after Epiak came back, 1 thing is still out:\n• The host nas2 is down.") ||
		!strings.HasPrefix(en[2], "After the stop at 16:05, 1 thing did not come back:\n• The host nas2 is down.") ||
		!strings.HasPrefix(en[3], "🔴 The host nas2 is down · for") {
		t.Errorf("messages: %q", en)
	}
	if open := o.eng.Open(); len(open) != 1 || !open[0].OpenedAt.Equal(o.start.Add(2*time.Minute)) {
		t.Errorf("open: %+v", open)
	}
}

// Acceptance 8 and FR-016: a cause that arrives after its incident closed sends nothing, and the
// closing of an informative record sends nothing, on any day.
func TestNothingIsSentForWhatAlreadyClosed(t *testing.T) {
	o := newOutage(t, true, 0)
	o.run(110*time.Second, func(key string, at time.Duration) (bool, bool) {
		if key == "threshold:9/web1" {
			return at < 2*time.Minute, true
		}
		return key == "check:4" && at < 2*time.Minute, true
	})
	en, _ := o.texts()
	if len(en) != 3 || !strings.HasPrefix(en[1], "🔴 The host web1 restarted without a clean shutdown") ||
		!strings.HasPrefix(en[2], "🟠 The http check of media1 is failing") {
		t.Fatalf("messages: %q", en)
	}
	o.run(4*time.Minute, func(string, time.Duration) (bool, bool) { return false, true })
	en, _ = o.texts()
	if len(en) != 1 || !strings.HasPrefix(en[0], "✅ The http check of media1") {
		t.Errorf("closings: %q (the record's closing is silent)", en)
	}
	var id int64
	if err := o.s.DB.Read().QueryRow(`SELECT id FROM incidents WHERE root = 'check:4'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	closed := o.clk.Now()
	snap := incident.Snapshot{ID: id, Root: "check:4", RootName: "media1/http", Severity: inventory.High, OpenedAt: o.start, ResolvedAt: &closed}
	if err := o.s.EnqueueCause(ctx, snap, true); err != nil {
		t.Fatal(err)
	}
	if en, pt := o.texts(); len(en)+len(pt) != 0 {
		t.Errorf("a cause after the closing: %q %q", en, pt)
	}
}

// FR-011: a webhook gets the settling's facts as lists, and its summary is the message's first line.
func TestSettledWebhookCarriesTheFacts(t *testing.T) {
	s, _ := newService(t)
	got := make(chan map[string]any, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- body
	}))
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Language: "en", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 2, 16, 6, 0, 0, time.UTC)
	r := incident.SettleReport{Start: start, StoppedAt: start.Add(-379 * time.Second), Unclean: true,
		Out:      []incident.Snapshot{{ID: 812, Root: "host:nas2", RootName: "nas2", Severity: inventory.Critical, OpenedAt: start.Add(10 * time.Second)}},
		Occurred: []incident.Snapshot{{ID: 800, Root: "threshold:9/web1", RootName: "@linux_reboot_unclean|web1"}},
		LeftOff:  []string{"lab1"}}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.EnqueueSettle(ctx, tx, incident.EventSettled, r) }); err != nil {
		t.Fatal(err)
	}
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	body := <-got
	st, _ := body["settling"].(map[string]any)
	nb, _ := st["not_back"].([]any)
	if body["event"] != "settled" || body["incident"] != nil || st["unclean_stop"] != true || fmt.Sprint(st["unclean_hosts"]) != "[web1]" ||
		fmt.Sprint(st["left_off"]) != "[lab1]" || len(nb) != 1 {
		t.Fatalf("body: %v", body)
	}
	line := nb[0].(map[string]any)
	if line["object"] != "host:nas2" || line["title"] != "The host nas2 is down" || line["incident_id"] != float64(812) ||
		line["url"] != "https://epiak.example.com/incidents/812" {
		t.Errorf("not back: %v", line)
	}
	if body["summary"] != "After the stop at 15:59: 1 machine restarted without a clean shutdown (web1). 1 thing did not come back:" || st["outage"] != nil {
		t.Errorf("summary: %q", body["summary"])
	}
}

// FR-008 to FR-010: the summary's sentences. Restarts outside an outage are named without a guess
// about their cause (spec 119); more than ten things end with "and N more".
func TestSettledSentences(t *testing.T) {
	r := renderer(t, "")
	stopped := time.Date(2026, 12, 2, 15, 59, 0, 0, time.UTC)
	out := func(n int) []incident.Snapshot {
		var s []incident.Snapshot
		for i := range n {
			s = append(s, incident.Snapshot{ID: int64(i + 1), Root: fmt.Sprintf("host:h%02d", i), RootName: fmt.Sprintf("h%02d", i), Severity: inventory.Critical})
		}
		return s
	}
	for _, tc := range []struct {
		name, lang string
		ps         payloadSettle
		want       string
	}{
		{"one machine, clean stop", "en", payloadSettle{StoppedAt: stopped, UncleanHosts: []string{"web1"}},
			"After the stop at 15:59: 1 machine restarted without a clean shutdown (web1). Everything came back."},
		{"one machine, unclean stop", "pt-BR", payloadSettle{StoppedAt: stopped, UncleanStop: true, UncleanHosts: []string{"web1"}},
			"Depois da parada das 15:59: 1 host reiniciou sem desligar direito (web1). Tudo voltou."},
		{"an outage, everything back", "en", payloadSettle{StoppedAt: stopped, Outage: &incident.OutageSummary{StartedAt: stopped, HostsBack: 3, Machines: []string{"web1", "nas1"}}},
			"Possible power cut at 15:59. 3 hosts went down and came back, on 2 machines: web1 and nas1. Everything came back."},
		{"no machine, two not back", "pt-BR", payloadSettle{StoppedAt: stopped, UncleanStop: true, Out: out(2), LeftOff: []string{"lab1"}},
			"Depois da parada das 15:59, 2 coisas não voltaram:\n• O host h00 está fora do ar.\n• O host h01 está fora do ar.\nTodo o resto voltou. Ficou desligado por não iniciar no boot: lab1."},
		{"twelve not back", "en", payloadSettle{StoppedAt: stopped, Out: out(12)},
			"After the stop at 15:59, 12 things did not come back:\n• The host h00 is down.\n• The host h01 is down.\n• The host h02 is down.\n• The host h03 is down.\n• The host h04 is down.\n• The host h05 is down.\n• The host h06 is down.\n• The host h07 is down.\n• The host h08 is down.\n• The host h09 is down.\n• and 2 more\nEverything else is back."},
	} {
		vars := r.Vars(tc.lang, incident.Snapshot{}, stopped)
		ps := tc.ps
		r.lifecycle(vars, tc.lang, payload{Event: incident.EventSettled, Settle: &ps})
		if got := Render(r.Template(Channel{Language: tc.lang}, incident.EventSettled), vars); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", tc.name, got, tc.want)
		}
	}
}

// failSettledOnce fails the first write of the settling's end, as a full disk would.
type failSettledOnce struct {
	*Service
	failed bool
}

func (f *failSettledOnce) EnqueueSettle(ctx context.Context, tx *sql.Tx, kind string, r incident.SettleReport) error {
	if kind == incident.EventSettled && !f.failed {
		f.failed = true
		return errors.New("the disk is full")
	}
	return f.Service.EnqueueSettle(ctx, tx, kind, r)
}

// TestTheSettlingSurvivesAFailedWrite: the write that ends the settling fails once; the next tick
// ends it again, with its one summary, instead of an alert for each failure it held (#386).
func TestTheSettlingSurvivesAFailedWrite(t *testing.T) {
	var f *failSettledOnce
	o := newOutageWith(t, false, 379*time.Second, func(s *Service) incident.Notifier {
		f = &failSettledOnce{Service: s}
		return f
	})
	o.eng.LeftOff("lab1")
	o.eng.LeftOff("notes")
	o.run(10*time.Minute+30*time.Second, theCase)
	if !f.failed {
		t.Fatal("the end of the settling was never written")
	}
	en, _ := o.texts()
	if len(en) != 3 || !strings.HasPrefix(en[2], "After the stop at 15:59") {
		t.Errorf("messages after a failed end: %d\n%s", len(en), strings.Join(en, "\n---\n"))
	}
	if open := o.eng.Open(); len(open) != 7 {
		t.Errorf("open after a failed end: %d, want 7", len(open))
	}
}
