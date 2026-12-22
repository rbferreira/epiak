// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/incident"
)

// ---- a fake SMTP server ---------------------------------------------------------------------

type smtpMessage struct {
	from  string
	rcpts []string
	data  string
}

// fakeSMTP is a mail server that keeps what it receives. tlsCfg alone offers STARTTLS; with
// implicit it speaks TLS from the first byte. user and pass, when set, are asked for with AUTH
// PLAIN once the connection is encrypted.
type fakeSMTP struct {
	ln         net.Listener
	tlsCfg     *tls.Config
	implicit   bool
	user, pass string

	mu      sync.Mutex
	msgs    []smtpMessage
	authed  int
	refused bool   // answers every RCPT with 550
	refuse  string // answers the RCPT of an address that contains this with 550
}

func newFakeSMTP(t *testing.T, tlsCfg *tls.Config, implicit bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, tlsCfg: tlsCfg, implicit: implicit}
	if implicit {
		f.ln = tls.NewListener(ln, tlsCfg)
	}
	t.Cleanup(func() { _ = f.ln.Close() })
	go func() {
		for {
			conn, err := f.ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn, implicit)
		}
	}()
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) messages() []smtpMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]smtpMessage(nil), f.msgs...)
}

func address(line string) string {
	_, rest, _ := strings.Cut(line, "<")
	addr, _, _ := strings.Cut(rest, ">")
	return addr
}

func (f *fakeSMTP) serve(conn net.Conn, secure bool) {
	defer func() { _ = conn.Close() }()
	r := textproto.NewReader(bufio.NewReader(conn))
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(conn, format+"\r\n", a...) }
	say("220 fake ESMTP")
	var cur smtpMessage
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			say("250-fake")
			if f.tlsCfg != nil && !secure {
				say("250-STARTTLS")
			}
			if f.user != "" && secure {
				say("250-AUTH PLAIN LOGIN")
			}
			say("250 8BITMIME")
		case upper == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(conn, f.tlsCfg)
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, secure = tc, true
			r = textproto.NewReader(bufio.NewReader(tc))
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(line[len("AUTH PLAIN "):])
			if string(raw) == "\x00"+f.user+"\x00"+f.pass {
				f.mu.Lock()
				f.authed++
				f.mu.Unlock()
				say("235 2.7.0 accepted")
			} else {
				say("535 5.7.8 bad credentials")
			}
		case strings.HasPrefix(upper, "MAIL FROM:"):
			cur = smtpMessage{from: address(line)}
			say("250 ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			if f.refused || (f.refuse != "" && strings.Contains(line, f.refuse)) {
				say("550 5.1.1 no such user")
				continue
			}
			cur.rcpts = append(cur.rcpts, address(line))
			say("250 ok")
		case upper == "DATA":
			say("354 go on")
			data, err := r.ReadDotBytes()
			if err != nil {
				return
			}
			cur.data = string(data)
			f.mu.Lock()
			f.msgs = append(f.msgs, cur)
			f.mu.Unlock()
			say("250 queued")
		case upper == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// testTLS returns a certificate for 127.0.0.1 for the server and the pool that trusts it.
func testTLS(t *testing.T) (server *tls.Config, trust *tls.Config) {
	t.Helper()
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(ts.Close)
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	return &tls.Config{Certificates: ts.TLS.Certificates, MinVersion: tls.VersionTLS12}, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
}

// parsed is a received message, its headers and the decoded parts.
type parsed struct {
	h     mail.Header
	plain string
	html  string
}

func parseMail(t *testing.T, raw string) parsed {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v\n%s", err, raw)
	}
	typ, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/alternative" {
		t.Fatalf("content type %q %v", typ, err)
	}
	out := parsed{h: m.Header}
	mr := multipart.NewReader(m.Body, params["boundary"])
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(quotedprintable.NewReader(part))
		pt, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
		switch pt {
		case "text/plain":
			out.plain = string(body)
		case "text/html":
			out.html = string(body)
		}
	}
	return out
}

func subjectOf(t *testing.T, p parsed) string {
	t.Helper()
	s, err := new(mime.WordDecoder).DecodeHeader(p.h.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func drainAll(t *testing.T, s *Service) {
	t.Helper()
	chans, _ := s.Store.Enabled(ctx)
	for _, ch := range chans {
		for {
			next, err := s.Drain(ctx, ch)
			if err != nil {
				t.Fatal(err)
			}
			if next.IsZero() {
				break
			}
			s.Clock.(*clock.Fake).Advance(next.Sub(s.Clock.Now()))
		}
	}
}

// ---- email ----------------------------------------------------------------------------------

func TestEmailThreadsAnIncident(t *testing.T) {
	for name, mode := range map[string]string{"none": SecurityNone, "starttls": SecurityStartTLS, "tls": SecurityTLS} {
		t.Run(name, func(t *testing.T) {
			s, _ := newService(t)
			var srv *fakeSMTP
			ch := Channel{Name: "mail", Kind: Email, Host: "127.0.0.1", Security: mode, From: "epiak@example.com",
				To: []string{"ops@example.com", "oncall@example.com"}, Enabled: true}
			password := ""
			if mode == SecurityNone {
				srv = newFakeSMTP(t, nil, false)
			} else {
				serverCfg, trust := testTLS(t)
				s.SMTPTLS = trust
				srv = newFakeSMTP(t, serverCfg, mode == SecurityTLS)
				srv.user, srv.pass = "epiak", "pw-for-the-test"
				ch.Username, password = "epiak", "pw-for-the-test"
			}
			ch.Port = srv.port()
			if _, _, err := s.Store.Create(ctx, ch, password); err != nil {
				t.Fatal(err)
			}
			snap := snapshot("pve1", 3)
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
			// The model's cause is an edit of the opening: a mail has nothing to edit, so nothing goes out.
			enqueue(t, s, incident.EventCause, res)
			drainAll(t, s)

			msgs := srv.messages()
			if len(msgs) != 4 {
				t.Fatalf("%d messages, want 4 (opened, reminder, acknowledged, resolved)", len(msgs))
			}
			if mode != SecurityNone && srv.authed != 4 {
				t.Errorf("authenticated %d times", srv.authed)
			}
			if msgs[0].from != "epiak@example.com" || strings.Join(msgs[0].rcpts, ",") != "ops@example.com,oncall@example.com" {
				t.Errorf("envelope: %+v", msgs[0])
			}
			root := "<epiak-incident-42@example.com>"
			ids := map[string]bool{}
			for i, m := range msgs {
				p := parseMail(t, m.data)
				id := p.h.Get("Message-Id")
				if ids[id] {
					t.Errorf("message %d repeats Message-ID %s", i, id)
				}
				ids[id] = true
				if subjectOf(t, p) != "[Epiak] Incident #42 · The host pve1 is down" {
					t.Errorf("message %d subject %q", i, subjectOf(t, p))
				}
				if i == 0 {
					if id != root || p.h.Get("In-Reply-To") != "" || p.h.Get("References") != "" {
						t.Errorf("the opening is the root of the thread: %s / %q / %q", id, p.h.Get("In-Reply-To"), p.h.Get("References"))
					}
				} else if p.h.Get("In-Reply-To") != root || p.h.Get("References") != root {
					t.Errorf("message %d does not answer the opening: %q %q", i, p.h.Get("In-Reply-To"), p.h.Get("References"))
				}
				if !strings.Contains(p.html, "<strong>") || !strings.Contains(p.html, `href="https://epiak.example.com/incidents/42"`) && i == 0 {
					t.Errorf("message %d html: %s", i, p.html)
				}
				if p.h.Get("Auto-Submitted") != "auto-generated" || p.h.Get("From") != `"Epiak" <epiak@example.com>` {
					t.Errorf("headers: %v", p.h)
				}
			}
			first := parseMail(t, msgs[0].data)
			if !strings.HasPrefix(first.plain, "🔴 The host pve1 is down · +3 affected\n") || !strings.Contains(first.plain, "https://epiak.example.com/incidents/42") {
				t.Errorf("plain body: %q", first.plain)
			}
			if got := parseMail(t, msgs[2].data).plain; !strings.Contains(got, "alexander is on it") {
				t.Errorf("acknowledged: %q", got)
			}
			if got := parseMail(t, msgs[3].data).plain; !strings.HasPrefix(got, "✅ The host pve1 answers again") {
				t.Errorf("resolved: %q", got)
			}
		})
	}
}

func TestEmailTestMessageAndFailures(t *testing.T) {
	s, _ := newService(t)
	srv := newFakeSMTP(t, nil, false)
	c, _, err := s.Store.Create(ctx, Channel{Name: "mail", Kind: Email, Host: "127.0.0.1", Port: srv.port(), Security: SecurityNone,
		From: "epiak@example.com", To: []string{"ops@example.com"}, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	msgs := srv.messages()
	if len(msgs) != 1 {
		t.Fatalf("%d test messages", len(msgs))
	}
	p := parseMail(t, msgs[0].data)
	if !strings.Contains(subjectOf(t, p), "Test message from Epiak") || p.h.Get("In-Reply-To") != "" || !strings.HasSuffix(p.h.Get("Message-Id"), "@example.com>") {
		t.Errorf("test mail: %q %v", subjectOf(t, p), p.h)
	}
	// A recipient the server refuses is a failed send, worded, and retried.
	srv.refused = true
	err = s.Test(ctx, c.ID)
	if err == nil || !strings.Contains(FailureReason(err), "@smtp_error|") || !strings.Contains(FailureReason(err), "550") {
		t.Errorf("refusal: %v / %q", err, FailureReason(err))
	}
	// A server nobody listens on.
	srv2 := newFakeSMTP(t, nil, false)
	port := srv2.port()
	_ = srv2.ln.Close()
	c2, _, _ := s.Store.Create(ctx, Channel{Name: "gone", Kind: Email, Host: "127.0.0.1", Port: port, Security: SecurityNone,
		From: "epiak@example.com", To: []string{"ops@example.com"}, Enabled: true}, "")
	if err := s.Test(ctx, c2.ID); err == nil {
		t.Error("a send to nowhere succeeded")
	}
}

// One refused recipient does not keep the mail from the others; the refusal stays in the delivery.
func TestEmailOneRefusedRecipient(t *testing.T) {
	s, _ := newService(t)
	srv := newFakeSMTP(t, nil, false)
	srv.refuse = "gone@example.com"
	if _, _, err := s.Store.Create(ctx, Channel{Name: "mail", Kind: Email, Host: "127.0.0.1", Port: srv.port(), Security: SecurityNone,
		From: "epiak@example.com", To: []string{"ops@example.com", "gone@example.com", "oncall@example.com"}, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	drainAll(t, s)
	msgs := srv.messages()
	if len(msgs) != 1 || strings.Join(msgs[0].rcpts, ",") != "ops@example.com,oncall@example.com" {
		t.Fatalf("messages: %+v", msgs)
	}
	ds, _ := s.Deliveries(ctx, "", 10)
	if len(ds) != 1 || ds[0].State != "sent" || !strings.Contains(ds[0].LastError, "gone@example.com") || !strings.Contains(ds[0].LastError, "550") {
		t.Errorf("deliveries: %+v", ds)
	}
}

func TestEmailStartTLSIsRequired(t *testing.T) {
	s, _ := newService(t)
	srv := newFakeSMTP(t, nil, false) // offers no STARTTLS
	c, _, err := s.Store.Create(ctx, Channel{Name: "mail", Kind: Email, Host: "127.0.0.1", Port: srv.port(), Security: SecurityStartTLS,
		From: "epiak@example.com", To: []string{"ops@example.com"}, Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Test(ctx, c.ID); err == nil || FailureReason(err) != "@smtp_no_starttls" || len(srv.messages()) != 0 {
		t.Errorf("a server without STARTTLS must not get the mail in the clear: %v", err)
	}
}

// ---- ntfy -----------------------------------------------------------------------------------

func TestNtfyPayload(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	var bodies []map[string]any
	var auths, paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		bodies, auths, paths = append(bodies, in), append(auths, r.Header.Get("Authorization")), append(paths, r.Method+" "+r.URL.Path)
	}))
	defer srv.Close()
	// The server's trailing slash is not part of it.
	c, _, err := s.Store.Create(ctx, Channel{Name: "phone", Kind: Ntfy, URL: srv.URL + "/", Topic: "epiak-alerts", Enabled: true}, "tk_exampletoken")
	if err != nil || c.URL != srv.URL || !c.HasSecret {
		t.Fatalf("channel: %+v %v", c, err)
	}
	snap := snapshot("pve1", 2)
	enqueue(t, s, incident.EventOpened, snap)
	by := "alexander"
	acked := snap
	acked.AcknowledgedBy = &by
	enqueue(t, s, incident.EventAcknowledged, acked)
	drainAll(t, s)
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || paths[0] != "POST /" || auths[0] != "Bearer tk_exampletoken" {
		t.Fatalf("requests: %v %v %v", paths, auths, bodies)
	}
	o := bodies[0]
	if o["topic"] != "epiak-alerts" || o["title"] != "🔴 The host pve1 is down · +2 affected" || o["priority"] != float64(5) ||
		o["click"] != "https://epiak.example.com/incidents/42" || !strings.Contains(o["message"].(string), "Since 2026-10-14 03:11") {
		t.Errorf("opened: %v", o)
	}
	if bodies[1]["priority"] != float64(2) || !strings.Contains(bodies[1]["message"].(string), "alexander is on it") {
		t.Errorf("acknowledged: %v", bodies[1])
	}
	// The token is in no read of the channel.
	raw, _ := json.Marshal(c)
	if strings.Contains(string(raw), "tk_exampletoken") {
		t.Errorf("the token is in the channel's JSON: %s", raw)
	}
}

func TestNtfyWithoutToken(t *testing.T) {
	s, _ := newService(t)
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { auth = r.Header.Get("Authorization") }))
	defer srv.Close()
	c, _, err := s.Store.Create(ctx, Channel{Name: "phone", Kind: Ntfy, URL: srv.URL, Topic: "epiak-alerts", Enabled: true}, "")
	if err != nil || c.HasSecret {
		t.Fatalf("an ntfy channel needs no token: %+v %v", c, err)
	}
	if err := s.Test(ctx, c.ID); err != nil || auth != "" {
		t.Errorf("test: %v, Authorization %q", err, auth)
	}
}

func TestNtfyPriorityFollowsSeverity(t *testing.T) {
	for _, c := range []struct {
		event, severity string
		want            int
	}{
		{incident.EventOpened, "critical", 5}, {incident.EventOpened, "high", 4}, {incident.EventOpened, "medium", 3},
		{incident.EventOpened, "info", 2}, {incident.EventReminder, "critical", 5}, {incident.EventResolved, "critical", 3},
		{incident.EventAcknowledged, "critical", 2}, {"started", "", 3}, {"restarted", "", 4}, {"test", "", 3},
	} {
		if got := ntfyPriority(c.event, c.severity); got != c.want {
			t.Errorf("%s/%s: priority %d, want %d", c.event, c.severity, got, c.want)
		}
	}
}

// ---- Slack ----------------------------------------------------------------------------------

func TestSlackPayload(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	var bodies []map[string]any
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		bodies, paths = append(bodies, in), append(paths, r.URL.Path)
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	hook := srv.URL + "/services/T000/B000/XXXXXXXX"
	c, _, err := s.Store.Create(ctx, Channel{Name: "team", Kind: Slack, Enabled: true}, hook)
	if err != nil || !c.HasSecret || c.URL != "" {
		t.Fatalf("channel: %+v %v", c, err)
	}
	snap := snapshot("a<b>&c", 0)
	enqueue(t, s, incident.EventOpened, snap)
	enqueue(t, s, incident.EventResolved, snap)
	drainAll(t, s)
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 || paths[0] != "/services/T000/B000/XXXXXXXX" {
		t.Fatalf("requests: %v %v", paths, bodies)
	}
	raw, _ := json.Marshal(bodies[0])
	section := bodies[0]["blocks"].([]any)[0].(map[string]any)["text"].(map[string]any)["text"].(string)
	if !strings.HasPrefix(section, "🔴 The host a&lt;b&gt;&amp;c is down") { // Slack reads these three characters as markup
		t.Errorf("section text: %q", section)
	}
	for _, want := range []string{`"type":"mrkdwn"`, `"type":"button"`, "https://epiak.example.com/incidents/42", "Open in Epiak"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("opened lacks %s: %s", want, raw)
		}
	}
	if !strings.HasPrefix(bodies[0]["text"].(string), "🔴 The host a<b>&c is down") {
		t.Errorf("fallback text: %v", bodies[0]["text"])
	}
	// The webhook address is a credential: a failed send must not repeat it.
	srv.Close()
	err = s.Test(ctx, c.ID)
	if err == nil || strings.Contains(err.Error(), "XXXXXXXX") || strings.Contains(FailureReason(err), "XXXXXXXX") {
		t.Errorf("failure %v / %q", err, FailureReason(err))
	}
}

func TestSlackRateLimitSaysWhenToRetry(t *testing.T) {
	s, _ := newService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c, _, _ := s.Store.Create(ctx, Channel{Name: "team", Kind: Slack, Enabled: true}, srv.URL+"/hook")
	err := s.Test(ctx, c.ID)
	var rl *retryLater
	if !errors.As(err, &rl) || rl.after != 30*time.Second || FailureReason(err) != "@channel_http|slack|429" {
		t.Errorf("429: %v %q", err, FailureReason(err))
	}
}

// ---- Discord --------------------------------------------------------------------------------

func TestDiscordEditsTheOpening(t *testing.T) {
	s, _ := newService(t)
	var mu sync.Mutex
	var calls []string
	var bodies []map[string]any
	next := 1234567890123456789
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		defer mu.Unlock()
		calls, bodies = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery), append(bodies, in)
		if r.Method == http.MethodPost {
			next++
			_, _ = io.WriteString(w, `{"id":"`+strconv.Itoa(next)+`"}`)
		}
	}))
	defer srv.Close()
	c, _, err := s.Store.Create(ctx, Channel{Name: "guild", Kind: Discord, Enabled: true}, srv.URL+"/api/webhooks/1/tok")
	if err != nil || !c.HasSecret {
		t.Fatalf("channel: %+v %v", c, err)
	}
	snap := snapshot("pve1", 1)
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
	drainAll(t, s)
	mu.Lock()
	defer mu.Unlock()
	orig := "/api/webhooks/1/tok/messages/1234567890123456790"
	want := []string{
		"POST /api/webhooks/1/tok?wait=true", "POST /api/webhooks/1/tok?wait=true", "PATCH " + orig + "?",
		"PATCH " + orig + "?", "POST /api/webhooks/1/tok?wait=true",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	embed := func(i int) map[string]any { return bodies[i]["embeds"].([]any)[0].(map[string]any) }
	if embed(0)["color"] != float64(0xE5484D) || embed(0)["title"] != "🔴 The host pve1 is down · +1 affected" || embed(0)["url"] != "https://epiak.example.com/incidents/42" {
		t.Errorf("opening embed: %v", embed(0))
	}
	if mentions := bodies[0]["allowed_mentions"].(map[string]any)["parse"].([]any); len(mentions) != 0 {
		t.Errorf("a name could ping: %v", mentions)
	}
	if !strings.Contains(embed(2)["description"].(string), "alexander is on it") || embed(2)["color"] != float64(0xE5484D) {
		t.Errorf("acknowledged edit: %v", embed(2))
	}
	if embed(3)["color"] != float64(discordGray) || !strings.HasPrefix(embed(3)["title"].(string), "✅ The host pve1 answers again") {
		t.Errorf("resolved edit: %v", embed(3))
	}
	if !strings.HasPrefix(embed(4)["title"].(string), "✅ The host pve1 answers again") {
		t.Errorf("resolved message: %v", embed(4))
	}
	if _, has := bodies[2]["username"]; has {
		t.Error("an edit must not rename the message")
	}
}

func TestDiscordEditOfADeletedMessageIsNotAFailure(t *testing.T) {
	s, _ := newService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"id":"42"}`)
	}))
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "guild", Kind: Discord, Enabled: true}, srv.URL+"/api/webhooks/1/tok"); err != nil {
		t.Fatal(err)
	}
	snap := snapshot("pve1", 0)
	enqueue(t, s, incident.EventOpened, snap)
	by := "alexander"
	snap.AcknowledgedBy = &by
	enqueue(t, s, incident.EventAcknowledged, snap)
	drainAll(t, s)
	ds, _ := s.Deliveries(ctx, "sent", 10)
	if len(ds) != 2 {
		t.Errorf("deliveries sent: %d", len(ds))
	}
}

// ---- validation, storage and reads ----------------------------------------------------------

func TestMoreChannelValidation(t *testing.T) {
	s, _ := newService(t)
	email := func(mod func(*Channel)) Channel {
		c := Channel{Name: "mail", Kind: Email, Host: "smtp.example.com", From: "epiak@example.com", To: []string{"ops@example.com"}}
		mod(&c)
		return c
	}
	for name, c := range map[string]struct {
		ch     Channel
		secret string
		field  string
		code   string
	}{
		"host":              {email(func(c *Channel) { c.Host = "smtp.example.com/x" }), "", "host", "invalid_address"},
		"no host":           {email(func(c *Channel) { c.Host = "" }), "", "host", "invalid_address"},
		"port":              {email(func(c *Channel) { c.Port = 70000 }), "", "port", "invalid_port"},
		"security":          {email(func(c *Channel) { c.Security = "ssl" }), "", "security", "invalid_choice"},
		"from":              {email(func(c *Channel) { c.From = "not an address" }), "", "from", "invalid_email"},
		"no recipient":      {email(func(c *Channel) { c.To = nil }), "", "to", "email_to_count"},
		"bad recipient":     {email(func(c *Channel) { c.To = []string{"ok@example.com", "nope"} }), "", "to", "invalid_email"},
		"too many":          {email(func(c *Channel) { c.To = make([]string, 21) }), "", "to", "email_to_count"},
		"auth in the clear": {email(func(c *Channel) { c.Security, c.Username = SecurityNone, "epiak" }), "pw", "security", "smtp_auth_needs_tls"},
		"password alone":    {email(func(c *Channel) {}), "pw", "username", "smtp_password_needs_username"},
		"topic":             {Channel{Name: "n", Kind: Ntfy, Topic: "no spaces"}, "", "topic", "invalid_topic"},
		"short topic":       {Channel{Name: "n", Kind: Ntfy, Topic: "alerts"}, "", "topic", "topic_too_short_public"},
		"short on ntfy.sh":  {Channel{Name: "n", Kind: Ntfy, Topic: "alerts", URL: "https://ntfy.sh/"}, "", "topic", "topic_too_short_public"},
		"ntfy url":          {Channel{Name: "n", Kind: Ntfy, Topic: "ok", URL: "ftp://x.example.com"}, "", "url", "invalid_url"},
		"ntfy url user":     {Channel{Name: "n", Kind: Ntfy, Topic: "ok", URL: "https://u:p@ntfy.example.com"}, "", "url", "invalid_url"},
		"ntfy token":        {Channel{Name: "n", Kind: Ntfy, Topic: "epiak-alerts"}, "bad token\r\nX: y", "secret", "invalid_ntfy_token"},
		"discord none":      {Channel{Name: "d", Kind: Discord}, "", "secret", "channel_secret_required"},
		"discord url":       {Channel{Name: "d", Kind: Discord}, "not a url", "secret", "invalid_webhook_url"},
		"discord user":      {Channel{Name: "d", Kind: Discord}, "https://bot:pw@discord.example.com/api/webhooks/1/x", "secret", "invalid_webhook_url"},
		"slack none":        {Channel{Name: "s", Kind: Slack}, "", "secret", "channel_secret_required"},
		"slack scheme":      {Channel{Name: "s", Kind: Slack}, "ftp://hooks.example.com/x", "secret", "invalid_webhook_url"},
	} {
		_, _, err := s.Store.Create(ctx, c.ch, c.secret)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != c.field || fe.Code != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Defaults are filled in and shown.
	c, _, err := s.Store.Create(ctx, email(func(c *Channel) { c.To = []string{" Ops <ops@example.com> "} }), "")
	if err != nil || c.Port != 587 || c.Security != SecurityStartTLS || c.To[0] != "ops@example.com" || c.HasSecret {
		t.Errorf("defaults: %+v %v", c, err)
	}
	c, _, err = s.Store.Create(ctx, email(func(c *Channel) { c.Name = "mail2"; c.Security = SecurityTLS }), "")
	if err != nil || c.Port != 465 {
		t.Errorf("implicit TLS port: %+v %v", c, err)
	}
	// Templates are allowed on the channels that write messages, and a link in them is checked.
	if _, _, err := s.Store.Create(ctx, Channel{Name: "n", Kind: Ntfy, Topic: "epiak-alerts", Templates: map[string]string{"opened": "{nope}"}}, ""); err == nil {
		t.Error("an unknown variable was accepted")
	}
	if _, _, err := s.Store.Create(ctx, Channel{Name: "n2", Kind: Ntfy, Topic: "epiak-alerts", Templates: map[string]string{"opened": "{target} is down"}}, ""); err != nil {
		t.Errorf("a template on ntfy: %v", err)
	}
}

func TestOptionalSecretsAreSetKeptAndRemoved(t *testing.T) {
	s, _ := newService(t)
	c, _, err := s.Store.Create(ctx, Channel{Name: "mail", Kind: Email, Host: "smtp.example.com", Username: "epiak", From: "epiak@example.com",
		To: []string{"ops@example.com"}}, "first-password")
	if err != nil || !c.HasSecret {
		t.Fatalf("create: %+v %v", c, err)
	}
	r, _ := s.Store.Resolve(ctx, c.ID)
	if r.Secret != "first-password" {
		t.Fatalf("resolved: %q", r.Secret)
	}
	// An update with no secret keeps it; one with a new secret replaces it; one that clears removes it.
	// (A new host or port needs the secret again: TestChannelNewAddressNeedsSecret.)
	c.Username = "epiak2"
	c, _, err = s.Store.Update(ctx, c, "", false)
	if r, _ = s.Store.Resolve(ctx, c.ID); err != nil || !c.HasSecret || r.Secret != "first-password" || c.Username != "epiak2" {
		t.Errorf("kept: %+v %q %v", c, r.Secret, err)
	}
	c, _, err = s.Store.Update(ctx, c, "second-password", false)
	if r, _ = s.Store.Resolve(ctx, c.ID); err != nil || r.Secret != "second-password" {
		t.Errorf("replaced: %q %v", r.Secret, err)
	}
	c.ClearSecret = true
	c, _, err = s.Store.Update(ctx, c, "", false)
	if r, _ = s.Store.Resolve(ctx, c.ID); err != nil || c.HasSecret || r.Secret != "" {
		t.Errorf("removed: %+v %q %v", c, r.Secret, err)
	}
	// A required secret cannot be cleared.
	d, _, _ := s.Store.Create(ctx, Channel{Name: "guild", Kind: Discord}, "https://discord.example.com/api/webhooks/1/x")
	d.ClearSecret = true
	if _, _, err := s.Store.Update(ctx, d, "", false); err == nil {
		t.Error("the webhook address of a Discord channel was removed")
	}
}

// TestSecretsStayOutOfReads: no channel's JSON, the only shape the API reads, carries its secret.
func TestSecretsStayOutOfReads(t *testing.T) {
	s, _ := newService(t)
	secrets := map[string]string{
		"mail":  "smtp-password-sentinel",
		"phone": "ntfy-token-sentinel",
		"guild": "https://discord.example.com/api/webhooks/1/discord-sentinel",
		"team":  "https://hooks.example.com/services/slack-sentinel",
	}
	for _, c := range []Channel{
		{Name: "mail", Kind: Email, Host: "smtp.example.com", Username: "epiak", From: "epiak@example.com", To: []string{"ops@example.com"}},
		{Name: "phone", Kind: Ntfy, Topic: "epiak-alerts"}, {Name: "guild", Kind: Discord}, {Name: "team", Kind: Slack},
	} {
		if _, _, err := s.Store.Create(ctx, c, secrets[c.Name]); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.Store.List(ctx)
	if err != nil || len(all) != 4 {
		t.Fatalf("list: %d %v", len(all), err)
	}
	raw, _ := json.Marshal(all)
	for _, secret := range secrets {
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), strings.TrimPrefix(secret, "https://")) {
			t.Errorf("%q is in the channels' JSON: %s", secret, raw)
		}
	}
	for _, c := range all {
		if !c.HasSecret {
			t.Errorf("%s: has_secret false", c.Name)
		}
	}
}
