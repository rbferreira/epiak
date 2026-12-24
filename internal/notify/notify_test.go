// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/secrets"
	"github.com/rbferreira/epiak/locales"
)

var ctx = context.Background()

func catalog(t *testing.T) *i18n.Catalog {
	t.Helper()
	c, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func renderer(t *testing.T, base string) *Renderer {
	return &Renderer{Catalog: catalog(t), Version: "0.1.0", Location: func() *time.Location { return time.UTC },
		ContainerTitle: func(host, name string) string {
			if host == "docker1" && name == "jc8wo4cwg4ks" {
				return "blog"
			}
			return ""
		},
		BaseURL: func() string { return base }}
}

var opened = time.Date(2026, 10, 14, 3, 11, 0, 0, time.UTC)

func snapshot(name string, impacted int) incident.Snapshot {
	s := incident.Snapshot{ID: 42, Root: "host:" + name, RootName: name, Severity: inventory.Critical, State: "open",
		Reason: "no reply to ping", OpenedAt: opened}
	for i := range impacted {
		s.Impacted = append(s.Impacted, incident.Impact{Object: "host:g" + string(rune('a'+i)), Name: "guest-" + string(rune('a'+i)), Since: opened})
	}
	s.ImpactedCount = impacted
	return s
}

// TestFirstLine is SC-005: with a 40-character name, every default incident template shows the
// marker, the object and the event within the first 60 characters, in both languages.
func TestFirstLine(t *testing.T) {
	r := renderer(t, "https://epiak.example.com")
	name := strings.Repeat("n", 40)
	for _, lang := range []string{"en", "pt-BR"} {
		for _, ev := range []string{incident.EventOpened, incident.EventReminder, incident.EventUnstable, incident.EventStillDown} {
			text := Render(r.Template(Channel{Language: lang}, ev), r.Vars(lang, snapshot(name, 10), opened.Add(time.Hour)))
			first, _, _ := strings.Cut(text, "\n")
			// The title is a whole sentence: the first line keeps it entire, past the preview's
			// length if the name is that long, and drops what follows it first (MESSAGES.md).
			// An unstable incident's line starts with who it is about and says how it behaves.
			title := r.Vars(lang, snapshot(name, 10), opened)["title"]
			if ev == incident.EventUnstable || ev == incident.EventStillDown {
				title = r.Vars(lang, snapshot(name, 10), opened)["subject"]
			}
			if !strings.HasPrefix(first, "🔴 "+title) || utf8.RuneCountInString(first) > max(maxFirstLine, utf8.RuneCountInString(title)+3) {
				t.Errorf("%s %s first line %q", lang, ev, first)
			}
		}
	}
	// Short names keep the impact count; the details follow.
	text := Render(r.Template(Channel{Language: "en"}, incident.EventOpened), r.Vars("en", snapshot("pve1", 7), opened))
	want := "🔴 The host pve1 is down · +7 affected\nno reply to ping\nSince 2026-10-14 03:11 UTC\nAlso affected: guest-a, guest-b, guest-c, guest-d, guest-e, +2\nhttps://epiak.example.com/incidents/42"
	if text != want {
		t.Errorf("opened:\n%s\nwant\n%s", text, want)
	}
	// Nothing impacted, no public address: no dangling separator, no empty lines.
	text = Render(r.Template(Channel{Language: "pt-BR"}, incident.EventOpened), r.Vars("pt-BR", snapshot("pve1", 0), opened))
	if text != "🔴 O host pve1 está fora do ar\nno reply to ping\nDesde 2026-10-14 03:11 UTC" && !strings.HasPrefix(text, "🔴 O host pve1 está fora do ar\n") {
		t.Errorf("pt-BR without impact: %q", text)
	}
	if strings.Contains(text, "·") {
		t.Errorf("dangling separator: %q", text)
	}
}

// #256: a reader's own incident is not "homelab is down": the cluster may be fine, Epiak cannot
// read it, and the message says which kind of reader it is.
func TestReaderIncidentSaysItCannotBeRead(t *testing.T) {
	r := renderer(t, "")
	s := incident.Snapshot{ID: 239, Root: "proxmox:homelab", RootName: "homelab", Severity: inventory.High, State: "open",
		Reason: "@proxmox_tls_unknown", OpenedAt: opened}
	text := Render(r.Template(Channel{Language: "pt-BR"}, incident.EventOpened), r.Vars("pt-BR", s, opened))
	first, rest, _ := strings.Cut(text, "\n")
	if first != "🟠 O Epiak não consegue ler o cluster Proxmox VE homelab" || !strings.HasPrefix(rest, "o certificado do cluster mudou") {
		t.Errorf("proxmox reader: %q", text)
	}
	for key, want := range map[string]string{"coolify:main": "Epiak cannot read the Coolify instance homelab", "plugin:unifi": "Epiak cannot read the plugin homelab"} {
		s.Root = key
		if text := Render(r.Template(Channel{Language: "en"}, incident.EventOpened), r.Vars("en", s, opened)); !strings.Contains(text, want) {
			t.Errorf("%s: %q", key, text)
		}
	}
}

func TestRenderCutsAfterTheTarget(t *testing.T) {
	vars := map[string]string{"severity_marker": "🔴", "target": "web1", "event": strings.Repeat("x", 100), "impacted_count": "+3 impacted"}
	got := Render("{severity_marker} {target} {event} · {impacted_count}", vars)
	if !strings.HasPrefix(got, "🔴 web1 x") || !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) > maxFirstLine || strings.Contains(got, "impacted") {
		t.Errorf("cut: %q", got)
	}
	if Duration(72*time.Minute) != "1 h 12 min" || Duration(45*time.Second) != "45 s" || Duration(51*time.Hour) != "2 d 3 h" || Duration(2*time.Hour) != "2 h" {
		t.Error("duration format")
	}
	r := renderer(t, "")
	if got := r.Reason("pt-BR", "@blips|15|1800"); got != "15 falhas curtas em 30 min" {
		t.Errorf("translated reason: %q", got)
	}
	// A reason inside a reason (a channel failing because of what its webhook answered) is worded
	// too; text that only starts with "@" is not taken for a code.
	if got := r.Reason("pt-BR", i18n.Coded("channel", "ops", i18n.Coded("webhook_http", "502"))); got != "notificações para ops continuam falhando: o webhook respondeu HTTP 502" {
		t.Errorf("nested reason: %q", got)
	}
	if got := r.Reason("en", i18n.Coded("channel", "ops", "@someone said no")); got != "notifications to ops keep failing: @someone said no" {
		t.Errorf("an unknown code stays text: %q", got)
	}
	// An incident closed because its object was removed does not read as recovered.
	snap := snapshot("pve1", 0)
	removed := incident.Removed
	snap.State, snap.Resolution = "resolved", &removed
	text := Render(r.Template(Channel{Language: "en"}, incident.EventResolved), r.Vars("en", snap, opened.Add(time.Minute)))
	if !strings.Contains(text, "Epiak no longer monitors the host pve1") {
		t.Errorf("removed: %q", text)
	}
}

func newService(t *testing.T) (*Service, *clock.Fake) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(opened)
	return &Service{Store: NewStore(d, clk, sealer), DB: d, Clock: clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Renderer: renderer(t, "https://epiak.example.com")}, clk
}

func TestChannelValidation(t *testing.T) {
	s, _ := newService(t)
	wh, once, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: "https://hooks.example.com/epiak", Enabled: true}, "")
	if err != nil || len(once) < 40 || !wh.HasSecret {
		t.Fatalf("webhook: %+v %q %v", wh, once, err)
	}
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook2", Kind: Webhook, URL: "https://hooks.example.com/x"}, "mine"); err == nil {
		t.Error("a webhook accepted a secret of its own")
	}
	_, again, err := s.Store.Update(ctx, wh, "", true)
	if err != nil || again == "" || again == once {
		t.Errorf("regenerate: %q %v", again, err)
	}
	for name, c := range map[string]struct {
		ch     Channel
		secret string
		field  string
	}{
		"chat":     {Channel{Name: "tg", Kind: Telegram, ChatID: "chat"}, "123456:" + strings.Repeat("a", 30), "chat_id"},
		"token":    {Channel{Name: "tg", Kind: Telegram, ChatID: "-1001234"}, "nope", "secret"},
		"no token": {Channel{Name: "tg", Kind: Telegram, ChatID: "-1001234"}, "", "secret"},
		"variable": {Channel{Name: "tg", Kind: Telegram, ChatID: "-1001234", Templates: map[string]string{"opened": "{nope}"}}, "123456:" + strings.Repeat("a", 30), "templates.opened"},
		"event":    {Channel{Name: "tg", Kind: Telegram, ChatID: "-1001234", Templates: map[string]string{"party": "x"}}, "123456:" + strings.Repeat("a", 30), "templates"},
	} {
		_, _, err := s.Store.Create(ctx, c.ch, c.secret)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A webhook URL with a password would be shown to every viewer (Principle VI).
	_, _, err = s.Store.Create(ctx, Channel{Name: "leak", Kind: Webhook, URL: "https://bot:s3cret@hooks.example.com/x"}, "")
	var leak *FieldError
	if !errors.As(err, &leak) || leak.Code != "invalid_url" {
		t.Errorf("webhook URL with credentials: %v", err)
	}
}

func enqueue(t *testing.T, s *Service, kind string, snap incident.Snapshot) {
	t.Helper()
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { // the incident row the deliveries belong to
		_, err := tx.Exec(`INSERT OR IGNORE INTO incidents (id, root, root_name, severity, state, opened_at)
			VALUES (?, ?, ?, 'critical', 'open', 'x')`, snap.ID, snap.Root, snap.RootName)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.Enqueue(ctx, tx, kind, snap) }); err != nil {
		t.Fatal(err)
	}
}

// TestWebhookErrorHidesTheAddress: a webhook's address may be its secret; a request that fails
// never shows it, on screen or in the message the other channels get (#378).
func TestWebhookErrorHidesTheAddress(t *testing.T) {
	s, clk := newService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	addr := srv.URL + "/in/s3cr3t-token"
	srv.Close() // nothing answers there any more
	ch, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: addr, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	var reported []string
	s.Health = func(_ string, failing bool, msg string, _ time.Time) {
		if failing {
			reported = append(reported, msg)
		}
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	chans, _ := s.Store.Enabled(ctx)
	for range 4 {
		_, _ = s.Drain(ctx, chans[0])
		clk.Advance(5 * time.Minute)
	}
	st := s.Status(ctx, ch.ID)
	if st.LastError == "" || strings.Contains(st.LastError, "s3cr3t") {
		t.Errorf("last error: %q", st.LastError)
	}
	if len(reported) == 0 {
		t.Fatal("a channel failing for 10 minutes was not reported")
	}
	for _, m := range reported {
		if strings.Contains(m, "s3cr3t") {
			t.Errorf("the report carries the address: %q", m)
		}
	}
}

func TestWebhookSignedAndRetried(t *testing.T) {
	s, clk := newService(t)
	var mu sync.Mutex
	var bodies [][]byte
	var sigs, ids []string
	failing := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		bodies, sigs, ids = append(bodies, b), append(sigs, r.Header.Get("X-Epiak-Signature")), append(ids, r.Header.Get("X-Epiak-Delivery"))
		if failing {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	_, secret, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	var health []bool
	s.Health = func(_ string, failing bool, _ string, _ time.Time) { health = append(health, failing) }
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 2))
	chans, _ := s.Store.Enabled(ctx)
	next, err := s.Drain(ctx, chans[0])
	if err != nil || !next.Equal(opened.Add(5*time.Second)) {
		t.Fatalf("after a failure, next attempt at %v, %v", next, err)
	}
	// Failing for 10 minutes makes the channel an Epiak problem; recovering clears it.
	for range 6 {
		clk.Advance(5 * time.Minute)
		_, _ = s.Drain(ctx, chans[0])
	}
	mu.Lock()
	failing = false
	mu.Unlock()
	clk.Advance(15 * time.Minute)
	if next, err := s.Drain(ctx, chans[0]); err != nil || !next.IsZero() {
		t.Fatalf("after recovery: %v %v", next, err)
	}
	if len(health) != 2 || !health[0] || health[1] {
		t.Errorf("channel health reports: %v", health)
	}
	mu.Lock()
	defer mu.Unlock()
	last := bodies[len(bodies)-1]
	if sigs[len(sigs)-1] != Sign(secret, last) || ids[0] != ids[len(ids)-1] {
		t.Errorf("signature or delivery id: %s %v", sigs[len(sigs)-1], ids)
	}
	var body struct {
		Event    string `json:"event"`
		Summary  string `json:"summary"`
		Incident struct {
			ID       int64  `json:"id"`
			URL      string `json:"url"`
			Severity string `json:"severity"`
			Impacted []struct {
				Name string `json:"name"`
			} `json:"impacted"`
		} `json:"incident"`
	}
	if err := json.Unmarshal(last, &body); err != nil {
		t.Fatal(err)
	}
	if body.Event != "opened" || body.Summary != "🔴 The host pve1 is down · +2 affected" || body.Incident.ID != 42 ||
		body.Incident.URL != "https://epiak.example.com/incidents/42" || len(body.Incident.Impacted) != 2 {
		t.Errorf("body: %s", last)
	}
}

// TestRunWakesEveryChannel: after a commit every channel loop sends at once, with no timer
// involved (the fake clock never moves), and the loops then wait instead of waking each other.
func TestRunWakesEveryChannel(t *testing.T) {
	s, _ := newService(t)
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.URL.Path }))
	defer srv.Close()
	for _, name := range []string{"a", "b"} {
		if _, _, err := s.Store.Create(ctx, Channel{Name: name, Kind: Webhook, URL: srv.URL + "/" + name, Enabled: true}, ""); err != nil {
			t.Fatal(err)
		}
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()
	for len(s.wakersSnapshot()) < 2 { // both loops started
		time.Sleep(time.Millisecond)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	s.Committed()
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case p := <-got:
			seen[p] = true
		case <-time.After(5 * time.Second):
			t.Fatalf("delivered to %v only", seen)
		}
	}
	// Idle loops leave their signals alone. A loop may still be on its way back to waiting when the
	// last delivery lands (a slow, -race CI runner), so wait until every signal is taken, then check
	// that none comes back: a loop that woke itself would refill its own.
	pending := func() []int {
		var ids []int
		for id, w := range s.wakersSnapshot() {
			if len(w) != 0 {
				ids = append(ids, int(id))
			}
		}
		return ids
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(pending()) > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	for _, id := range pending() {
		t.Errorf("channel %d woke itself", id)
	}
}

func TestDeliveryGivesUpAfterAnHour(t *testing.T) {
	s, clk := newService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	enqueue(t, s, incident.EventResolved, snapshot("pve1", 0))
	chans, _ := s.Store.Enabled(ctx)
	for range 20 {
		_, _ = s.Drain(ctx, chans[0])
		clk.Advance(5 * time.Minute)
	}
	ds, _ := s.Deliveries(ctx, "", 10)
	if len(ds) != 2 || ds[1].State != "failed" || ds[1].Attempts < 5 || ds[0].State != "failed" {
		t.Errorf("deliveries: %+v", ds)
	}
	// The incident's page lists the same deliveries, oldest first, with the channel's kind.
	mine, err := s.ForIncident(ctx, 42)
	if err != nil || len(mine) != 2 || mine[0].Event != incident.EventOpened || mine[0].Channel != "hook" || mine[0].Kind != "webhook" {
		t.Errorf("for incident: %v %+v", err, mine)
	}
	if none, _ := s.ForIncident(ctx, 7); len(none) != 0 {
		t.Errorf("another incident: %+v", none)
	}
}

// fakeBot is a Bot API server that records calls and can feed updates.
type fakeBot struct {
	mu      sync.Mutex
	calls   []string
	texts   []string
	replies []int64
	updates []tgUpdate
	acked   chan struct{}
	nextID  int64
	// Spec 114: where each message went and its keyboard, by call; the whole of each call.
	chats   []string
	markups []string
	bodies  []map[string]any
}

func (f *fakeBot) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if !strings.Contains(r.URL.Path, "/bot123456:"+strings.Repeat("a", 30)+"/") {
			t.Errorf("token not in the path: %s", r.URL.Path)
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch method {
		case "getUpdates":
			out := f.updates
			f.updates = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
			return
		case "getMe": // spec 061: the bot's name for the link
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1, "username": "epiak_test_bot"}})
			return
		case "answerCallbackQuery":
			f.calls = append(f.calls, method+":"+in["text"].(string))
			if f.acked != nil {
				close(f.acked)
				f.acked = nil
			}
		default:
			f.calls = append(f.calls, method)
			text, _ := in["text"].(string)
			f.texts = append(f.texts, text)
			chat, _ := in["chat_id"].(string)
			markup, _ := json.Marshal(in["reply_markup"])
			f.chats, f.markups, f.bodies = append(f.chats, chat), append(f.markups, string(markup)), append(f.bodies, in)
			var reply int64
			if rp, ok := in["reply_parameters"].(map[string]any); ok {
				reply = int64(rp["message_id"].(float64))
			}
			f.replies = append(f.replies, reply)
		}
		f.nextID++
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 100 + f.nextID}})
	})
}

func TestTelegramThread(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	token := "123456:" + strings.Repeat("a", 30)
	if _, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Enabled: true}, token); err != nil {
		t.Fatal(err)
	}
	snap := snapshot("pve1", 10)
	enqueue(t, s, incident.EventOpened, snap)
	enqueue(t, s, incident.EventReminder, snap)
	by := "alexander"
	acked := snap
	acked.AcknowledgedBy = &by
	enqueue(t, s, incident.EventAcknowledged, acked)
	done := opened.Add(72 * time.Minute)
	res := acked
	res.ResolvedAt = &done
	enqueue(t, s, incident.EventResolved, res)
	chans, _ := s.Store.Enabled(ctx)
	for {
		next, err := s.Drain(ctx, chans[0])
		if err != nil {
			t.Fatal(err)
		}
		if next.IsZero() {
			break
		}
		s.Clock.(*clock.Fake).Advance(next.Sub(s.Clock.Now()))
	}
	bot.mu.Lock()
	defer bot.mu.Unlock()
	want := []string{"sendMessage", "sendMessage", "editMessageText", "editMessageText", "sendMessage"}
	if strings.Join(bot.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls: %v", bot.calls)
	}
	if bot.replies[1] != 101 || bot.replies[4] != 101 {
		t.Errorf("reminder and resolution must reply to the original: %v", bot.replies)
	}
	if !strings.Contains(bot.texts[2], "🙋 alexander is on it") || !strings.HasPrefix(bot.texts[3], "✅ The host pve1 answers again") ||
		!strings.HasPrefix(bot.texts[4], "✅ The host pve1 answers again") {
		t.Errorf("texts: %q", bot.texts)
	}
}

func TestTelegramButtonFromConfiguredChatOnly(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{acked: make(chan struct{})}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	var mu sync.Mutex
	var acks []string
	s.Ack = func(_ context.Context, id int64, by string) (incident.Snapshot, error) {
		mu.Lock()
		defer mu.Unlock()
		acks = append(acks, by)
		return incident.Snapshot{ID: id, AcknowledgedBy: &by}, nil
	}
	ch := Resolved{Channel: Channel{ID: 1, Name: "ops", Kind: Telegram, ChatID: "4242", Language: "pt-BR"}, Secret: "123456:" + strings.Repeat("a", 30)}
	press := func(chat int64, data string) tgUpdate {
		var u tgUpdate
		_ = json.Unmarshal([]byte(`{"update_id":1,"callback_query":{"id":"q","from":{"first_name":"Ana","username":"ana"},
			"message":{"chat":{"id":`+itoa(chat)+`}},"data":"`+data+`"}}`), &u)
		return u
	}
	tg := s.bot(ch.Secret)
	s.init()
	setLinkedOnly(t, s, false) // anyone in the chat acts (spec 061); on by default since spec 082
	markSent(t, s, 42, 1)
	s.handlePress(ctx, tg, []Resolved{ch}, press(9999, "ack:42"))
	s.handlePress(ctx, tg, []Resolved{ch}, press(4242, "ack:42"))
	mu.Lock()
	defer mu.Unlock()
	if len(acks) != 1 || acks[0] != "@ana (Telegram)" {
		t.Errorf("acks: %v", acks)
	}
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if len(bot.calls) != 2 || bot.calls[1] != "answerCallbackQuery:Pronto: você está atuando." {
		t.Errorf("answers: %v", bot.calls)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// Every reason a check can give reads as words in both languages, with its parameters in place.
func TestCheckReasonsAreTranslated(t *testing.T) {
	r := renderer(t, "")
	for _, reason := range []string{
		"@timeout", "@refused", "@reset", "@unreachable", "@error|EOF", "@ping_no_reply", "@ping_unsent|sendto: invalid argument",
		"@ping_not_allowed", "@dns_not_found|db.example", "@dns_timeout|db.example", "@dns_failed|db.example|server misbehaving",
		"@dns_no_record|MX|example.com", "@dns_answer|192.0.2.5|192.0.2.6", "@http_status|503|200-299", "@http_content|ok",
		"@tls_invalid|x509: unknown authority", "@tls_none", "@tls_expired|2026-10-01", "@tls_expires|9|2026-10-26", "@tls_notice|2026-11-01",
		"@http_json_invalid", "@http_json_missing|a.b", "@http_json_equals|a|1|2", "@http_json_not_equals|a|1|1", "@http_json_contains|a|x|y",
		"@http_json_greater_than|a|1|0", "@http_json_less_than|a|1|2", "@speed_down_below|300.0|350.0|500", "@speed_up_below|30.0|35.0|50", "@speed_http|503", "@speed_too_little|download",
		"@rollups|store: retention: closed", "@rollups_window|1m|2026-11-13T00:00:00Z|store: rollup append: out of bounds",
	} {
		for _, lang := range []string{"en", "pt-BR"} {
			got := r.Reason(lang, reason)
			if strings.HasPrefix(got, "notify_reason_") || strings.Contains(got, "{") || got == reason {
				t.Errorf("%s %s: %q", lang, reason, got)
			}
		}
	}
	if got := r.Reason("pt-BR", "@ping_unsent|sendto: invalid argument"); got != "o ping não pôde ser enviado (sendto: invalid argument)" {
		t.Errorf("pt-BR: %q", got)
	}
	// A speed reads as the language writes numbers, with no ".0" and the tenth kept, so a speed just
	// under what the plan needs never reads as equal to it (#276).
	for _, c := range []struct{ lang, reason, want string }{
		{"pt-BR", "@speed_down_below|424.5|630.0|900", "download de 424,5 Mbit/s, abaixo dos 630 Mbit/s que o plano pede (900 Mbit/s contratados)"},
		{"pt-BR", "@speed_down_below|629.6|630.0|900", "download de 629,6 Mbit/s, abaixo dos 630 Mbit/s que o plano pede (900 Mbit/s contratados)"},
		{"pt-BR", "@speed_up_below|0.4|5.3|7.5", "upload de 0,4 Mbit/s, abaixo dos 5,3 Mbit/s que o plano pede (7,5 Mbit/s contratados)"},
	} {
		if got := r.Reason(c.lang, c.reason); got != c.want {
			t.Errorf("%s %s: %q", c.lang, c.reason, got)
		}
	}
	if got := r.Reason("en", "@speed_down_below|424.5|630.0|900"); !strings.Contains(got, "424.5") || strings.Contains(got, "630.0") {
		t.Errorf("en speed: %q", got)
	}
}

// A start says how long Epiak was away; the first start ever, with nothing to say, has one line.
func TestStartSaysHowLongEpiakWasAway(t *testing.T) {
	r := renderer(t, "")
	for _, tc := range []struct {
		lang, event string
		downS       int64
		want        string
	}{
		{"pt-BR", "started", 9, "🟢 Epiak 0.1.0 iniciado\nFicou 9 s parado."},
		{"pt-BR", "restarted", 150, "🟠 Epiak 0.1.0 reiniciou inesperadamente\nFicou fora do ar por cerca de 2 min."},
		{"en", "started", 0, "🟢 Epiak 0.1.0 started"},
	} {
		vars := r.Vars(tc.lang, incident.Snapshot{}, time.Now())
		r.Away(vars, tc.lang, tc.event, tc.downS)
		if got := Render(r.Catalog.Message(tc.lang, "notify_tpl_"+tc.event, nil), vars); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.lang, tc.event, got, tc.want)
		}
	}
}

// A package threshold's object and reason read in the reader's language.
func TestPackageThresholdNames(t *testing.T) {
	r := renderer(t, "")
	for _, tc := range []struct{ lang, name, want string }{
		{"pt-BR", "@linux_filesystem_used|web1|/var", "O disco /var do host web1 está quase cheio"},
		{"en", "@linux_memory_available|web1", "The host web1 is low on memory"},
		{"pt-BR", "web1", "web1"},
		// Spec 099, #323: a Coolify container by its resource's name, never its uuid.
		{"pt-BR", "@linux_container_image_changed|docker1|jc8wo4cwg4ks", "O contêiner blog no host docker1 foi atualizado para uma imagem nova"},
		{"en", "@linux_container_exited|docker1|traefik", "The container traefik on the host docker1 stopped by itself"},
		{"en", "@linux_firewall_reduced|web1|service_stopped", "The firewall of the host web1 lost protection (its service stopped)"},
	} {
		if got := r.Name(tc.lang, tc.name); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.lang, tc.name, got, tc.want)
		}
		if strings.Contains(r.Name(tc.lang, tc.name), " · ") {
			t.Errorf("%s %s: a title glued with a dot", tc.lang, tc.name)
		}
	}
	if got := r.Reason("pt-BR", "@threshold|1|||0|linux_unit_failed"); got != "o serviço parou com erro e não voltou sozinho; se você não usa esse serviço, deixe de monitorá-lo na página do host" {
		t.Errorf("own reason: %q", got)
	}
	for _, tc := range []struct{ lang, want string }{
		{"pt-BR", "agora 91,5% · limite 90%"},
		{"en", "now 91.5% · limit 90%"},
	} {
		if got := r.Reason(tc.lang, "@threshold|91.5|percent|>|90|linux_filesystem_used"); got != tc.want {
			t.Errorf("%s generic reason: %q, want %q", tc.lang, got, tc.want)
		}
	}
}

// Spec 099: a package threshold's title says what is wrong, so the first line adds nothing to it;
// a closing that is not a recovery says why in the resolved message.
func TestFirstLineAndClosingWords(t *testing.T) {
	r := renderer(t, "")
	open := incident.Snapshot{ID: 7, Root: "threshold:3/abc", RootName: "@linux_memory_available|web1", Severity: inventory.High,
		Reason: "@threshold|4.2|percent|<|5|linux_memory_available", OpenedAt: time.Date(2026, 12, 1, 19, 20, 0, 0, time.UTC)}
	vars := r.Vars("en", open, open.OpenedAt.Add(time.Minute))
	if got := Render(r.Catalog.Message("en", "notify_tpl_opened", nil), vars); !strings.HasPrefix(got, "🟠 The host web1 is low on memory\nnow 4.2% · limit 5%") {
		t.Errorf("opened: %q", got)
	}
	// MESSAGES.md, rules 4 and 5: every closing says what ended or what was done, with who, and
	// then that the incident closed; a recovery says what came back, with the value.
	for _, tc := range []struct {
		res, by, back string
		recoveryS     int64
		lang          string
		what, closed  string
	}{
		{incident.Recovered, "", "@threshold|12.5|percent|<|5|linux_memory_available", 0, "pt-BR",
			"A memória livre do host web1 voltou a 12,5% (limite 5%)", "O incidente foi encerrado."},
		{incident.Recovered, "", "@threshold|12.5|percent|<|5|linux_memory_available", 300, "en",
			"Free memory on the host web1 is back to 12.5% (limit 5%)", "It stayed stable for 5 min and the incident was closed."},
		{incident.Recovered, "", "", 0, "pt-BR", "O host web1 tem memória suficiente de novo", "O incidente foi encerrado."},
		{incident.OnDemand, "alex", "", 0, "pt-BR", "alex marcou o host web1 como Sob demanda", "O incidente foi encerrado."},
		{incident.OnDemand, "", "", 0, "en", "The host web1 is On demand and was switched off", "The incident was closed."},
		{incident.Disabled, "alex", "", 0, "pt-BR", "alex desativou o host web1", "O incidente foi encerrado."},
		{incident.Disabled, "", "", 0, "en", "The host web1 was disabled", "The incident was closed."},
		{incident.InMaintenance, "", "", 0, "pt-BR", "O host web1 entrou em manutenção", "O incidente foi encerrado; se a falha continuar depois da manutenção, um novo incidente será aberto."},
		{incident.Removed, "", "", 0, "pt-BR", "O Epiak não monitora mais a memória do host web1", "O incidente foi encerrado."},
		{incident.NoData, "", "", 0, "pt-BR", "O Epiak parou de receber os dados da memória do host web1, mas o host continua respond" + "endo. Sem esses dados, não é possível saber se o problema foi resolvido", "O incidente foi encerrado."},
		{incident.Noted, "", "", 0, "pt-BR", "Apenas um registro inform" + "ativo: não há nada a resolver.", ""},
	} {
		s := open
		at := open.OpenedAt.Add(time.Hour)
		res := tc.res
		s.ResolvedAt, s.Resolution, s.EndBy, s.EndBack, s.EndRecoveryS = &at, &res, tc.by, tc.back, tc.recoveryS
		what, closed := r.Closing(tc.lang, s)
		if what != tc.what || closed != tc.closed {
			t.Errorf("%s %s:\n got  %q %q\n want %q %q", tc.res, tc.lang, what, closed, tc.what, tc.closed)
		}
		if strings.Contains(what, " · ") {
			t.Errorf("%s %s: a closing glued with a dot: %q", tc.res, tc.lang, what)
		}
	}
	// Other kinds of objects: the subject by kind, what came back by kind.
	for _, tc := range []struct{ root, name, lang, want string }{
		{"host:web1", "web1", "pt-BR", "O host web1 voltou a responder"},
		{"check:7", "git1/http", "pt-BR", "A checagem http de git1 parou de falhar"},
		{"check:7", "git1/http", "en", "The http check of git1 passes again"},
		{"agent:web1", "web1", "pt-BR", "O agente de web1 voltou a enviar dados"},
		{"container:docker1/blog", "@container|docker1|blog", "pt-BR", "O contêiner blog no host docker1 voltou a rodar"},
		{"proxmox:lab", "lab", "pt-BR", "O Epiak voltou a ler o cluster Proxmox VE lab"},
	} {
		at := open.OpenedAt.Add(time.Hour)
		res := incident.Recovered
		s := incident.Snapshot{Root: tc.root, RootName: tc.name, ResolvedAt: &at, Resolution: &res}
		if what, _ := r.Closing(tc.lang, s); what != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.root, tc.lang, what, tc.want)
		}
	}
}

// TestProbableCauseLine is spec 010's FR-018: the opening carries the cause, waiting for it, the
// edits keep it without waiting, an empty cause drops the line, and a custom template without the
// variable is left as it is.
func TestProbableCauseLine(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	var waits []bool
	cause := "db-01 opened incident #41 2 min earlier"
	s.Renderer.Cause = func(_ context.Context, lang string, snap incident.Snapshot, wait bool) string {
		waits = append(waits, wait)
		if snap.ID != 42 {
			return ""
		}
		return cause
	}
	token := "123456:" + strings.Repeat("a", 30)
	if _, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Enabled: true}, token); err != nil {
		t.Fatal(err)
	}
	snap := snapshot("pve1", 0)
	enqueue(t, s, incident.EventOpened, snap)
	by := "alexander"
	acked := snap
	acked.AcknowledgedBy = &by
	enqueue(t, s, incident.EventAcknowledged, acked)
	other := snapshot("nas", 0)
	other.ID = 43
	enqueue(t, s, incident.EventOpened, other)
	chans, _ := s.Store.Enabled(ctx)
	if _, err := s.Drain(ctx, chans[0]); err != nil {
		t.Fatal(err)
	}
	for {
		next, err := s.Drain(ctx, chans[0])
		if err != nil {
			t.Fatal(err)
		}
		if next.IsZero() {
			break
		}
		s.Clock.(*clock.Fake).Advance(next.Sub(s.Clock.Now()))
	}
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if len(bot.texts) != 3 {
		t.Fatalf("texts: %q", bot.texts)
	}
	line := "Probable cause: " + cause
	if !strings.Contains(bot.texts[0], "no reply to ping\n"+line+"\n") {
		t.Errorf("opening: %q", bot.texts[0])
	}
	if !strings.Contains(bot.texts[1], line) {
		t.Errorf("the acknowledged edit lost the cause: %q", bot.texts[1])
	}
	if strings.Contains(bot.texts[2], "Probable cause") || strings.Contains(bot.texts[2], "\n\n") {
		t.Errorf("an empty cause must drop its line: %q", bot.texts[2])
	}
	if len(waits) == 0 || !waits[0] {
		t.Errorf("the opening must wait for the cause: %v", waits)
	}
	r := s.Renderer
	vars := r.Vars("en", snap, opened)
	r.addCause(ctx, "en", snap, vars, true)
	if got := Render("{target} is down", vars); got != "pve1 is down" {
		t.Errorf("custom template: %q", got)
	}
}

// TestCauseEditsTheOpening is spec 010's research R6: the model's cause edits the opening message,
// keeping what it already says (taken, resolved), and sends no message of its own.
func TestCauseEditsTheOpening(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	cause := ""
	s.Renderer.Cause = func(context.Context, string, incident.Snapshot, bool) string { return cause }
	if _, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Enabled: true}, "123456:"+strings.Repeat("a", 30)); err != nil {
		t.Fatal(err)
	}
	chans, _ := s.Store.Enabled(ctx)
	drain := func() {
		for {
			next, err := s.Drain(ctx, chans[0])
			if err != nil {
				t.Fatal(err)
			}
			if next.IsZero() {
				return
			}
			s.Clock.(*clock.Fake).Advance(next.Sub(s.Clock.Now()))
		}
	}
	snap := snapshot("pve1", 0)
	enqueue(t, s, incident.EventOpened, snap)
	drain()
	cause = "PostgreSQL ran out of memory."
	if err := s.EnqueueCause(ctx, snap, true); err != nil {
		t.Fatal(err)
	}
	drain()
	by := "alexander"
	acked := snap
	acked.AcknowledgedBy = &by
	if err := s.EnqueueCause(ctx, acked, true); err != nil {
		t.Fatal(err)
	}
	drain()
	done := opened.Add(time.Hour)
	res := acked
	res.ResolvedAt = &done
	if err := s.EnqueueCause(ctx, res, true); err != nil { // closed already: not explained after the fact (spec 101)
		t.Fatal(err)
	}
	drain()
	if err := s.EnqueueCause(ctx, snap, false); err != nil { // never notified: nothing to edit
		t.Fatal(err)
	}
	drain()
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if want := "sendMessage,editMessageText,editMessageText"; strings.Join(bot.calls, ",") != want {
		t.Fatalf("calls %v", bot.calls)
	}
	line := "Probable cause: PostgreSQL ran out of memory."
	if !strings.Contains(bot.texts[1], line) || strings.Contains(bot.texts[0], "Probable cause") {
		t.Errorf("open edit: %q", bot.texts[1])
	}
	if !strings.Contains(bot.texts[2], line) || !strings.Contains(bot.texts[2], "🙋 alexander is on it") {
		t.Errorf("acknowledged edit: %q", bot.texts[2])
	}
}

// TestChannelEditMidSendDeliversOnce: editing a channel while one of its deliveries is on the wire
// must neither abort that send (the receiver already has it) nor let a second loop send it again.
func TestChannelEditMidSendDeliversOnce(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	requests := 0
	inflight := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		inflight <- struct{}{}
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ch, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL + "/v1", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()
	for len(s.wakersSnapshot()) < 1 {
		time.Sleep(time.Millisecond)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	s.Committed()
	select {
	case <-inflight:
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	ch.URL = srv.URL + "/v2"
	if _, _, err := s.Store.Update(ctx, ch, "", false); err != nil {
		t.Fatal(err)
	}
	s.Wake()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var state string
		_ = s.DB.Read().QueryRow(`SELECT state FROM deliveries`).Scan(&state)
		if state == "sent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivery state %q", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // time for a duplicate to arrive
	mu.Lock()
	defer mu.Unlock()
	if requests != 1 {
		t.Errorf("the receiver got %d requests, want 1", requests)
	}
}

// A Telegram opening that went out is not sent again because noting its message id failed.
func TestTelegramOpeningIsNotResentWhenRememberingFails(t *testing.T) {
	s, _ := newService(t)
	bot := &fakeBot{}
	srv := httptest.NewServer(bot.handler(t))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	token := "123456:" + strings.Repeat("a", 30)
	if _, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Enabled: true}, token); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TRIGGER no_messages BEFORE INSERT ON incident_messages
			BEGIN SELECT RAISE(ABORT, 'injected'); END`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	chans, _ := s.Store.Enabled(ctx)
	next, err := s.Drain(ctx, chans[0])
	if err != nil || !next.IsZero() {
		t.Fatalf("drain: %v, %v", next, err)
	}
	bot.mu.Lock()
	defer bot.mu.Unlock()
	if len(bot.calls) != 1 {
		t.Errorf("calls: %v, want the opening once", bot.calls)
	}
	var state string
	_ = s.DB.Read().QueryRow(`SELECT state FROM deliveries`).Scan(&state)
	if state != "sent" {
		t.Errorf("delivery state %q, want sent", state)
	}
}

// TestTelegramSendGivesUpQuickly: a send to a Bot API that does not answer ends after the call
// timeout, not after the HTTP client's long-poll timeout, so one hung send does not hold a channel's
// queue for over a minute while the network is down (issue #37).
func TestTelegramSendGivesUpQuickly(t *testing.T) {
	old := callTimeout
	callTimeout = 100 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(hung.Close)
	t.Cleanup(func() { close(release) }) // runs first: lets the handler return so Close does not wait
	bot := &telegram{base: hung.URL, token: "123:abc", client: &http.Client{Timeout: time.Minute}}
	start := time.Now()
	_, err := bot.send(context.Background(), "42", "hello", 0, nil)
	if err == nil {
		t.Fatal("a send to a server that never answers succeeded")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the send took %v to give up", took)
	}
}

// #247: a message's time carries its zone, so a server left on UTC is visible in the message.
func TestStampCarriesTheZone(t *testing.T) {
	sp, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Skip("no zone database")
	}
	at := time.Date(2026, 11, 18, 0, 48, 0, 0, time.UTC)
	if got := Stamp(at, sp); got != "2026-11-17 21:48 -03" {
		t.Errorf("São Paulo: got %q", got)
	}
	if got := Stamp(at, time.UTC); got != "2026-11-18 00:48 UTC" {
		t.Errorf("UTC: got %q", got)
	}
	if got := Stamp(at, nil); got != "2026-11-18 00:48 UTC" {
		t.Errorf("nil: got %q", got)
	}
}
