// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/rbferreira/epiak/internal/incident"
)

// A channel whose secret cannot be opened is skipped; the healthy ones keep delivering.
func TestRunSkipsAChannelItCannotRead(t *testing.T) {
	s, _ := newService(t)
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r.URL.Path }))
	defer srv.Close()
	for _, name := range []string{"a", "bad"} {
		if _, _, err := s.Store.Create(ctx, Channel{Name: name, Kind: Webhook, URL: srv.URL + "/" + name, Enabled: true}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE channels SET secret = x'0102' WHERE name = 'bad'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(5 * time.Second); len(s.wakersSnapshot()) < 1; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no channel loop started: the healthy channel was stopped because another one cannot be read")
		}
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	s.Committed()
	select {
	case p := <-got:
		if p != "/a" {
			t.Errorf("delivered to %q", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the healthy channel stopped delivering because another one cannot be read")
	}
}

// A delivery the other side refuses for what it says does not hold the ones behind it, and one whose
// payload cannot be read is given up.
func TestAnUnsendableDeliveryDoesNotBlockTheQueue(t *testing.T) {
	s, _ := newService(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	ch, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
			VALUES (?, 42, 'opened', 'not json', 'pending', 'x', 'x')`, ch.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventResolved, snapshot("pve1", 0))
	chans, _ := s.Store.Enabled(ctx)
	if next, err := s.Drain(ctx, chans[0]); err != nil || !next.IsZero() {
		t.Fatalf("drain: %v %v", next, err)
	}
	ds, _ := s.Deliveries(ctx, "", 10)
	states := []string{}
	for _, d := range ds {
		states = append(states, d.Event+":"+d.State)
	}
	if strings.Join(states, " ") != "resolved:sent opened:failed opened:failed" {
		t.Errorf("deliveries: %v", states)
	}
}

// Telegram refuses a text of more than 4096 UTF-16 units: an incident's text is cut to it.
func TestTelegramTextIsCut(t *testing.T) {
	s, _ := newService(t)
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		got = in.Text
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	if _, err := s.bot("123456:abc").send(ctx, "-1001", strings.Repeat("😀", 3000), 0, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(utf16.Encode([]rune(got))); n == 0 || n > maxText {
		t.Errorf("sent %d UTF-16 units", n)
	}
}

// A channel that is switched off or renamed while its "keeps failing" report is open withdraws it.
func TestSwitchingOffAFailingChannelWithdrawsItsReport(t *testing.T) {
	for _, change := range []string{"disable", "rename"} {
		t.Run(change, func(t *testing.T) {
			s, _ := newService(t)
			ch, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: "https://hooks.example.com/x", Enabled: true}, "")
			if err != nil {
				t.Fatal(err)
			}
			recovered := make(chan string, 2)
			s.Health = func(name string, failing bool, _ string, _ time.Time) {
				if !failing {
					recovered <- name
				}
			}
			runCtx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { s.Run(runCtx); close(done) }()
			defer func() { cancel(); <-done }()
			for deadline := time.Now().Add(5 * time.Second); len(s.wakersSnapshot()) < 1; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no channel loop started")
				}
			}
			s.mu.Lock()
			s.reported[ch.ID] = true // it has been failing for long enough to be reported
			s.mu.Unlock()
			if change == "disable" {
				ch.Enabled = false
			} else {
				ch.Name = "hook2"
			}
			if _, _, err := s.Store.Update(ctx, ch, "", false); err != nil {
				t.Fatal(err)
			}
			s.Wake()
			select {
			case name := <-recovered:
				if name != "hook" {
					t.Errorf("withdrawn for %q", name)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the failure report stayed open")
			}
		})
	}
}

// "went down and up N times" counts round trips, not state changes, and a certificate with one day
// left does not expire in "1 days".
func TestSentencesCountCyclesAndSayOneDay(t *testing.T) {
	r := renderer(t, "")
	for changes, want := range map[int]string{1: "went down and up once ", 2: "went down and up once ", 5: "went down and up 3 times ", 6: "went down and up 3 times "} {
		snap := snapshot("sensor1", 0)
		snap.Changes = changes
		if got := r.Vars("en", snap, opened.Add(time.Hour))["summary"]; !strings.Contains(got, want) {
			t.Errorf("%d changes: %q", changes, got)
		}
	}
	snap := snapshot("sensor1", 0)
	snap.Changes = 6
	if got := r.Vars("pt-BR", snap, opened.Add(time.Hour))["summary"]; !strings.Contains(got, "caiu e voltou 3 vezes") {
		t.Errorf("pt-BR: %q", got)
	}
	for _, c := range []struct{ lang, reason, want string }{
		{"en", "@tls_expires|1|2027-02-01", "the certificate expires in 1 day, on 2027-02-01"},
		{"en", "@tls_expires|12|2027-02-01", "the certificate expires in 12 days, on 2027-02-01"},
		{"en", "@tls_expires|0|2027-02-01", "the certificate expires in less than a day, on 2027-02-01"},
		{"pt-BR", "@tls_expires|1|2027-02-01", "o certificado vence em 1 dia, no dia 2027-02-01"},
	} {
		if got := r.Reason(c.lang, c.reason); got != c.want {
			t.Errorf("%s: %q, want %q", c.reason, got, c.want)
		}
	}
}

// A Telegram poller that is restarted (its channel was edited) goes on from the last update it saw,
// so a button press or a /start is not handled twice.
func TestRestartedPollerKeepsItsOffset(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	var offsets []int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Offset int64 }
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		offsets = append(offsets, in.Offset)
		first := len(offsets) == 1
		mu.Unlock()
		if first {
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"message":{"chat":{"id":1,"type":"private"}}}]}`))
			return
		}
		<-r.Context().Done() // a long poll with nothing new
	}))
	defer srv.Close()
	s.TelegramAPI = srv.URL
	ch, _, err := s.Store.Create(ctx, Channel{Name: "ops", Kind: Telegram, ChatID: "4242", Language: "en", Enabled: true}, "123456:"+strings.Repeat("a", 30))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { s.Run(runCtx); close(done) }()
	defer func() { cancel(); <-done }()
	waitFor := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			mu.Lock()
			got := len(offsets)
			mu.Unlock()
			if got >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d calls of getUpdates, want %d", got, n)
			}
		}
	}
	waitFor(2) // the first batch, then the poll that waits
	ch.Language = "pt-BR"
	if _, _, err := s.Store.Update(ctx, ch, "", false); err != nil {
		t.Fatal(err)
	}
	s.Wake()
	waitFor(3)
	mu.Lock()
	defer mu.Unlock()
	if offsets[2] != 11 {
		t.Errorf("the restarted poller asked from update %d, want 11 (offsets %v)", offsets[2], offsets)
	}
}

// A first line that is too long drops {impacted_count} even when the template puts it before the
// target, and nothing of the line is repeated.
func TestRenderLongFirstLineWithTheCountFirst(t *testing.T) {
	vars := map[string]string{"severity_marker": "🔴", "target": "web1", "event": strings.Repeat("x", 70), "impacted_count": "+3 impacted"}
	got := Render("{impacted_count} {severity_marker} {target} {event}", vars)
	if strings.Count(got, "web1") != 1 || strings.Contains(got, "impacted") || !strings.HasPrefix(got, "🔴 web1 x") || !strings.HasSuffix(got, "…") {
		t.Errorf("first line: %q", got)
	}
}

// The model's cause is an edit of the opening: a channel that cannot edit gets no delivery for it,
// so its list does not show a "sent" that sent nothing.
func TestCauseIsNotQueuedForChannelsThatCannotEdit(t *testing.T) {
	s, _ := newService(t)
	srv := newFakeSMTP(t, nil, false)
	for _, c := range []Channel{
		{Name: "mail", Kind: Email, Host: "127.0.0.1", Port: srv.port(), Security: SecurityNone, From: "epiak@example.com", To: []string{"ops@example.com"}, Enabled: true},
		{Name: "hook", Kind: Webhook, URL: "https://hooks.example.com/x", Enabled: true},
	} {
		if _, _, err := s.Store.Create(ctx, c, ""); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(t, s, incident.EventCause, snapshot("pve1", 0))
	if got := reached(t, s, 42); len(got) != 1 || got[0] != "hook" {
		t.Errorf("a cause was queued for %v", got)
	}
}

// A name with an underscore between letters reaches Slack as it is; the characters that could be
// emphasis still get their word joiner.
func TestSlackEscapeLeavesInnerUnderscores(t *testing.T) {
	for in, want := range map[string]string{
		"db_primary_1":  "db_primary_1",
		"blog_*[prod]":  "blog_\u2060*\u2060[prod]",
		"_italic_ word": "_\u2060italic_\u2060 word",
		"a & b":         "a &amp; b",
	} {
		if got := slackEscape(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
