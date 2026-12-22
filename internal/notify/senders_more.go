// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/version"
)

// The senders of spec 037: email, ntfy, Discord and Slack. Each writes the same templates as
// Telegram does; what differs is how a channel keeps an incident together. Email threads its
// messages with Message-ID, In-Reply-To and References; Discord edits the opening message as
// Telegram does; ntfy and Slack get one plain message per event.

// httpTimeout bounds one request to ntfy, Discord or Slack.
const httpTimeout = 10 * time.Second

// smtpTimeout bounds one whole mail transaction.
const smtpTimeout = 30 * time.Second

// composer builds the texts of one delivery for the channels that write messages.
type composer struct {
	s    *Service
	ch   Resolved
	d    *Delivery
	snap incident.Snapshot
	vars map[string]string
	now  time.Time
	ctx  context.Context
}

func (s *Service) compose(ctx context.Context, ch Resolved, d *Delivery) *composer {
	s.init()
	now := s.Clock.Now()
	snap := d.payload.snapshot()
	r := s.Renderer
	vars := r.Vars(ch.Language, snap, now)
	r.addKnowledge(ctx, ch.Language, snap, vars)
	r.addCause(ctx, ch.Language, snap, vars, d.payload.Event == incident.EventOpened || d.payload.Event == incident.EventUnstable)
	r.lifecycle(vars, ch.Language, d.payload)
	if w := d.payload.watchFor(ch.Language); w != "" {
		vars["watch"] = w
	}
	// A closing message never reads as a lone "✅": without a sentence of how it ended, it says
	// that the incident closed (spec 099).
	if d.payload.Event == incident.EventResolved && vars["closing"] == "" && d.payload.Incident != nil {
		vars["closing"] = r.Catalog.Message(ch.Language, "notify_closing_fallback", map[string]any{"title": vars["title"]})
	}
	return &composer{s: s, ch: ch, d: d, snap: snap, vars: vars, now: now, ctx: ctx}
}

func (c *composer) hasIncident() bool { return c.d.payload.Incident != nil }

// text is the channel's template of event, filled.
func (c *composer) text(event string) string {
	return Render(c.s.Renderer.Template(c.ch.Channel, event), c.vars)
}

// open is the opening message as the incident stands now, as if it were still open.
func (c *composer) open() string {
	r := c.s.Renderer
	o := c.snap
	o.ResolvedAt = nil
	ov := r.Vars(c.ch.Language, o, c.now)
	r.addKnowledge(c.ctx, c.ch.Language, o, ov)
	r.addCause(c.ctx, c.ch.Language, o, ov, false)
	return Render(r.Template(c.ch.Channel, incident.EventOpened), ov)
}

// message is what a channel that cannot edit says for the delivery. ok is false for an event with
// nothing to say there: the model's cause is an edit of the opening, and a plain channel never
// had it to edit.
func (c *composer) message() (text string, ok bool, err error) {
	ev := c.d.payload.Event
	if written, ok := c.d.payload.textFor(c.ch.Language); ok {
		return written, true, nil
	}
	if !c.hasIncident() {
		return c.text(ev), true, nil
	}
	switch ev {
	case incident.EventOpened, incident.EventUnstable, incident.EventReminder, incident.EventStillDown, incident.EventResolved, incident.EventWatch:
		return c.text(ev), true, nil
	case incident.EventAcknowledged:
		return firstLine(c.open()) + "\n" + c.text(ackLineEvent(c.snap.Severity)), true, nil
	case incident.EventMerged:
		return c.text("merged_header") + "\n" + firstLine(c.open()), true, nil
	case incident.EventCause:
		return "", false, nil
	}
	return "", false, fmt.Errorf("unknown event %s", ev)
}

func (c *composer) link() string { return c.s.Renderer.Link(c.snap.ID) }

func firstLine(s string) string {
	first, _, _ := strings.Cut(s, "\n")
	return first
}

func splitFirst(s string) (head, rest string) {
	head, rest, _ = strings.Cut(s, "\n")
	return head, strings.TrimLeft(rest, "\n")
}

// truncate cuts s to n characters, with an ellipsis.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// ---- HTTP -----------------------------------------------------------------------------------

// httpFailure words a refusal by ntfy, Discord or Slack; a 429 says when to try again.
func httpFailure(kind string, resp *http.Response) error {
	f := failure(fmt.Sprintf("%s answered HTTP %d", kind, resp.StatusCode), "channel_http", kind, strconv.Itoa(resp.StatusCode))
	if resp.StatusCode == http.StatusTooManyRequests {
		if secs, err := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64); err == nil && secs > 0 && secs < 3600 {
			return &retryLater{err: f, after: time.Duration(secs * float64(time.Second))}
		}
	}
	if refusesTheMessage(resp.StatusCode) {
		return &permanent{f}
	}
	return f
}

// sendJSON sends one JSON request. The address of Discord and Slack is a credential, so a network
// error is reduced to what went wrong and never carries it. out, when not nil, receives the answer.
func (s *Service) sendJSON(ctx context.Context, kind, method, target string, headers map[string]string, in, out any) error {
	s.init()
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, httpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(raw))
	if err != nil {
		return failure(kind+": the address cannot be used", "channel_request", kind)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.HTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return failure(kind+": request failed: "+err.Error(), "channel_request", kind)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return httpFailure(kind, resp)
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

// ---- ntfy -----------------------------------------------------------------------------------

func ntfyPriority(event, severity string) int {
	switch event {
	case incident.EventAcknowledged, incident.EventMerged:
		return 2
	case incident.EventResolved:
		return 3
	case "restarted":
		return 4
	}
	switch severity {
	case inventory.Critical:
		return 5
	case inventory.High:
		return 4
	case inventory.Info:
		return 2
	}
	return 3
}

func (s *Service) sendNtfy(ctx context.Context, ch Resolved, d *Delivery) error {
	c := s.compose(ctx, ch, d)
	text, ok, err := c.message()
	if err != nil || !ok {
		return err
	}
	head, body := splitFirst(text)
	msg := map[string]any{"topic": ch.Topic, "message": text, "priority": ntfyPriority(d.payload.Event, c.snap.Severity)}
	if body != "" { // the first line is the title; the rest, the message
		msg["title"], msg["message"] = head, body
	}
	if link := c.link(); link != "" {
		msg["click"] = link
	}
	headers := map[string]string{}
	if ch.Secret != "" {
		headers["Authorization"] = "Bearer " + ch.Secret
	}
	server := ch.URL
	if server == "" {
		server = DefaultNtfyServer
	}
	return s.sendJSON(ctx, "ntfy", http.MethodPost, strings.TrimSuffix(server, "/")+"/", headers, msg, nil)
}

// ---- Slack ----------------------------------------------------------------------------------

// slackEscape escapes the three characters Slack reads as markup, and keeps a name's own emphasis
// characters (a Coolify resource may be called "blog_*[prod]") from turning into bold or italic: a
// word joiner after each one breaks Slack's pattern and shows nothing. One between two letters or
// digits ("db_primary_1") is not emphasis in Slack and is left alone. Links are left as they are.
func slackEscape(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	return outsideLinks(s, func(w string) string {
		rs := []rune(w)
		var b strings.Builder
		for i, r := range rs {
			b.WriteRune(r)
			if !strings.ContainsRune("*_~`", r) {
				continue
			}
			inside := i > 0 && i+1 < len(rs) && isWordRune(rs[i-1]) && isWordRune(rs[i+1])
			if !inside {
				b.WriteRune('\u2060')
			}
		}
		return b.String()
	})
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// discordEscape keeps names and reasons from being read as Discord markdown (bold, a masked link,
// a spoiler, a heading): each markdown character outside a link gets a backslash, which Discord hides.
func discordEscape(s string) string {
	md := strings.NewReplacer("\\", "\\\\", "*", "\\*", "_", "\\_", "~", "\\~", "`", "\\`", "|", "\\|", "[", "\\[", "]", "\\]",
		"(", "\\(", ")", "\\)", "#", "\\#", ">", "\\>")
	return outsideLinks(s, md.Replace)
}

// outsideLinks applies fn to every word of s that is not a web address, keeping spaces and lines.
func outsideLinks(s string, fn func(string) string) string {
	words := strings.SplitAfter(s, " ")
	for i, w := range words {
		lines := strings.SplitAfter(w, "\n")
		for j, l := range lines {
			if !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "https://") {
				lines[j] = fn(l)
			}
		}
		words[i] = strings.Join(lines, "")
	}
	return strings.Join(words, "")
}

func (s *Service) sendSlack(ctx context.Context, ch Resolved, d *Delivery) error {
	c := s.compose(ctx, ch, d)
	text, ok, err := c.message()
	if err != nil || !ok {
		return err
	}
	blocks := []map[string]any{{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": truncate(slackEscape(text), 3000)}}}
	if link := c.link(); link != "" && c.hasIncident() {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": []map[string]any{{
			"type": "button", "url": link,
			"text": map[string]any{"type": "plain_text", "text": s.Renderer.Catalog.Message(ch.Language, "notify_button_open", nil)},
		}}})
	}
	// text is what a notification shows; the blocks are what the channel shows.
	return s.sendJSON(ctx, "slack", http.MethodPost, ch.Secret, nil, map[string]any{"text": text, "blocks": blocks}, nil)
}

// ---- Discord --------------------------------------------------------------------------------

// Embed colors by severity (the markers' colors); closed and neutral messages are gray.
var discordColors = map[string]int{
	inventory.Critical: 0xE5484D, inventory.High: 0xF76B15, inventory.Medium: 0xF5D90A, inventory.Info: 0x3E63DD,
}

const discordGray = 0x6B7280

func discordPayload(text string, color int, link string) map[string]any {
	head, body := splitFirst(text)
	embed := map[string]any{"title": truncate(discordEscape(head), 256), "color": color}
	if body != "" {
		embed["description"] = truncate(discordEscape(body), 4000)
	}
	if link != "" {
		embed["url"] = link
	}
	// No mention in a name or a reason may ping anyone.
	return map[string]any{"username": "Epiak", "allowed_mentions": map[string]any{"parse": []string{}}, "embeds": []any{embed}}
}

// discordHook returns the webhook address with query set.
func discordHook(hook string, query url.Values, suffix string) (string, error) {
	u, err := url.Parse(hook)
	if err != nil {
		return "", failure("discord: the webhook address cannot be used", "channel_request", "discord")
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + suffix
	q := u.Query()
	for k, v := range query {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (s *Service) discordPost(ctx context.Context, hook string, payload map[string]any) (int64, error) {
	target, err := discordHook(hook, url.Values{"wait": {"true"}}, "")
	if err != nil {
		return 0, err
	}
	var msg struct {
		ID string `json:"id"`
	}
	if err := s.sendJSON(ctx, "discord", http.MethodPost, target, nil, payload, &msg); err != nil {
		return 0, err
	}
	id, _ := strconv.ParseInt(msg.ID, 10, 64) // a snowflake fits; without one, later edits find no original
	return id, nil
}

func (s *Service) discordEdit(ctx context.Context, hook string, id int64, payload map[string]any) error {
	target, err := discordHook(hook, nil, "/messages/"+strconv.FormatInt(id, 10))
	if err != nil {
		return err
	}
	delete(payload, "username") // an edit keeps the name of the message
	err = s.sendJSON(ctx, "discord", http.MethodPatch, target, nil, payload, nil)
	var f *sendFailure
	if errors.As(err, &f) && f.code == "channel_http" && len(f.params) == 2 && f.params[1] == "404" {
		return nil // the channel deleted it: the edit has nothing to do
	}
	return err
}

func (s *Service) sendDiscord(ctx context.Context, ch Resolved, d *Delivery) error {
	c := s.compose(ctx, ch, d)
	hook := ch.Secret
	color := func() int {
		if col, ok := discordColors[c.snap.Severity]; ok && c.snap.ResolvedAt == nil && c.snap.MergedInto == nil {
			return col
		}
		return discordGray
	}
	post := func(text string, col int) error {
		_, err := s.discordPost(ctx, hook, discordPayload(text, col, c.link()))
		return err
	}
	if written, ok := d.payload.textFor(ch.Language); ok { // a report or a check-up, already written
		return post(written, discordGray)
	}
	if !c.hasIncident() { // lifecycle or test
		return post(c.text(d.payload.Event), discordGray)
	}
	snap := c.snap
	orig := s.original(ctx, snap.ID, ch.ID)
	edit := func(text string, col int) error {
		return s.discordEdit(ctx, hook, orig, discordPayload(text, col, c.link()))
	}
	// Whether the open message, as it stands, is still an open one: the color follows.
	openColor := func() int {
		if col, ok := discordColors[snap.Severity]; ok {
			return col
		}
		return discordGray
	}
	acked := snap.AcknowledgedBy != nil
	switch d.payload.Event {
	case incident.EventOpened, incident.EventUnstable:
		if orig != 0 && d.payload.Event == incident.EventUnstable {
			return post(c.text(incident.EventUnstable), color())
		}
		id, err := s.discordPost(ctx, hook, discordPayload(c.text(d.payload.Event), color(), c.link()))
		if err != nil {
			return err
		}
		if err := s.remember(ctx, snap.ID, ch.ID, id); err != nil {
			s.Log.Error("notify: remembering a sent message", "channel", ch.Name, "incident", snap.ID, "err", err)
		}
		return nil
	case incident.EventReminder, incident.EventStillDown, incident.EventWatch:
		return post(c.text(d.payload.Event), color())
	case incident.EventResolved:
		if orig != 0 {
			if err := edit(c.text("resolved_header")+"\n\n"+c.open(), discordGray); err != nil {
				return err
			}
		}
		return post(c.text(incident.EventResolved), discordGray)
	case incident.EventAcknowledged:
		if orig == 0 {
			return nil
		}
		return edit(c.open()+"\n"+c.text(ackLineEvent(snap.Severity)), openColor())
	case incident.EventMerged:
		if orig == 0 {
			return nil
		}
		return edit(c.text("merged_header")+"\n\n"+c.open(), discordGray)
	case incident.EventCause: // the opening, as it stands now, with the model's cause
		switch {
		case orig == 0 || snap.MergedInto != nil:
			return nil
		case snap.ResolvedAt != nil:
			return edit(c.text("resolved_header")+"\n\n"+c.open(), discordGray)
		case acked:
			return edit(c.open()+"\n"+c.text(ackLineEvent(snap.Severity)), openColor())
		}
		return edit(c.open(), openColor())
	}
	return fmt.Errorf("unknown event %s", d.payload.Event)
}

// ---- Email ----------------------------------------------------------------------------------

var urlPattern = regexp.MustCompile(`https?://[^\s<>"]+`)

// htmlBody is the HTML part of a message: the text, escaped, with its first line in bold and its
// addresses as links.
func htmlBody(text string) string {
	var b strings.Builder
	b.WriteString(`<div style="font-family:-apple-system,'Segoe UI',Roboto,sans-serif;font-size:14px;line-height:1.5">`)
	for i, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			b.WriteString("<br>")
			continue
		}
		esc := urlPattern.ReplaceAllStringFunc(html.EscapeString(line), func(u string) string {
			return `<a href="` + u + `">` + u + `</a>`
		})
		if i == 0 {
			esc = "<strong>" + esc + "</strong>"
		}
		b.WriteString("<div>" + esc + "</div>")
	}
	b.WriteString("</div>")
	return b.String()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// oneLine keeps a header value on one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}

// incidentRootID is the Message-ID of the first message about an incident to a channel; the others
// answer it, so a mail client shows the incident as one conversation.
func incidentRootID(incidentID int64, domain string) string {
	return "<epiak-incident-" + strconv.FormatInt(incidentID, 10) + "@" + domain + ">"
}

func writeQP(part io.Writer, text string) error {
	w := quotedprintable.NewWriter(part)
	if _, err := w.Write([]byte(text)); err != nil {
		return err
	}
	return w.Close()
}

// buildMail writes the message: plain text and HTML alternatives. root says that this is the first
// message about its incident to the channel; later ones reply to it.
func (s *Service) buildMail(c *composer, text string, root bool) ([]byte, error) {
	ch := c.ch
	from := mail.Address{Name: "Epiak", Address: ch.From}
	to := make([]string, len(ch.To))
	for i, a := range ch.To {
		to[i] = (&mail.Address{Address: a}).String()
	}
	_, domain, _ := strings.Cut(ch.From, "@")
	subject := oneLine("[Epiak] " + truncate(firstLine(text), 100))
	var msgID, rootID string
	if c.hasIncident() {
		subject = oneLine(s.Renderer.Catalog.Message(ch.Language, "notify_email_subject", map[string]any{"id": c.snap.ID, "target": c.vars["target"], "title": c.vars["title"]}))
		rootID = incidentRootID(c.snap.ID, domain)
		msgID = "<epiak-incident-" + strconv.FormatInt(c.snap.ID, 10) + "-" + randomHex(6) + "@" + domain + ">"
		if root {
			msgID = rootID
		}
	} else {
		msgID = "<epiak-" + randomHex(8) + "@" + domain + ">"
	}
	boundary := "epiak-" + randomHex(12)
	var buf bytes.Buffer
	hdr := func(k, v string) { buf.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from.String())
	hdr("To", strings.Join(to, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", c.now.Format(time.RFC1123Z))
	hdr("Message-ID", msgID)
	if c.hasIncident() && !root {
		hdr("In-Reply-To", rootID)
		hdr("References", rootID)
	}
	hdr("MIME-Version", "1.0")
	hdr("Auto-Submitted", "auto-generated")
	hdr("X-Epiak-Event", c.d.payload.Event)
	hdr("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	buf.WriteString("\r\n")
	for _, p := range []struct{ typ, body string }{{"text/plain", text + "\n"}, {"text/html", htmlBody(text)}} {
		buf.WriteString("--" + boundary + "\r\n")
		buf.WriteString("Content-Type: " + p.typ + "; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeQP(&buf, p.body); err != nil {
			return nil, err
		}
		buf.WriteString("\r\n")
	}
	buf.WriteString("--" + boundary + "--\r\n")
	return buf.Bytes(), nil
}

func (s *Service) sendEmail(ctx context.Context, ch Resolved, d *Delivery) error {
	c := s.compose(ctx, ch, d)
	text, ok, err := c.message()
	if err != nil || !ok {
		return err
	}
	// The first message of an incident to this channel is the root of its thread: the table that
	// keeps Telegram's message ids says that one went out.
	root := false
	if c.hasIncident() {
		root = s.original(ctx, c.snap.ID, ch.ID) == 0
	}
	raw, err := s.buildMail(c, text, root)
	if err != nil {
		return err
	}
	sendErr := s.smtpSend(ctx, ch, raw)
	var part *someRefused
	if sendErr != nil && !errors.As(sendErr, &part) {
		return sendErr
	}
	if root {
		if err := s.remember(ctx, c.snap.ID, ch.ID, 1); err != nil {
			s.Log.Error("notify: remembering a sent message", "channel", ch.Name, "incident", c.snap.ID, "err", err)
		}
	}
	return sendErr
}

// loginAuth is SMTP AUTH LOGIN, which some servers offer instead of PLAIN. Like PlainAuth, it
// refuses a connection that is not encrypted.
type loginAuth struct{ user, pass string }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(string(from))) {
	case "username:":
		return []byte(a.user), nil
	case "password:":
		return []byte(a.pass), nil
	}
	return nil, errors.New("unexpected server challenge")
}

func (s *Service) smtpTLS(host string) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.SMTPTLS != nil {
		cfg = s.SMTPTLS.Clone()
	}
	cfg.ServerName = host
	return cfg
}

// smtpFailure words an error of the mail server or of the connection to it.
func smtpFailure(err error) error {
	return failure("smtp: "+err.Error(), "smtp_error", err.Error())
}

// smtpSend delivers one message through the channel's server.
func (s *Service) smtpSend(ctx context.Context, ch Resolved, raw []byte) error {
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ch.Host, strconv.Itoa(ch.Port)))
	if err != nil {
		return smtpFailure(err)
	}
	// Whatever happens, the connection ends with the call or with its context.
	dialed := conn // the AfterFunc runs on another goroutine: it must not read conn, which the TLS handshake replaces
	stop := context.AfterFunc(ctx, func() { _ = dialed.Close() })
	defer stop()
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	tlsCfg := s.smtpTLS(ch.Host)
	if ch.Security == SecurityTLS {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return smtpFailure(err)
		}
		conn = tc
	}
	cl, err := smtp.NewClient(conn, ch.Host)
	if err != nil {
		return smtpFailure(err)
	}
	if ch.Security == SecurityStartTLS {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return failure("smtp: the server does not offer STARTTLS", "smtp_no_starttls")
		}
		if err := cl.StartTLS(tlsCfg); err != nil {
			return smtpFailure(err)
		}
	}
	if ch.Username != "" && ch.Secret != "" {
		ok, mechs := cl.Extension("AUTH")
		if !ok {
			return failure("smtp: the server does not offer authentication", "smtp_no_auth")
		}
		auth := smtp.PlainAuth("", ch.Username, ch.Secret, ch.Host)
		if !strings.Contains(strings.ToUpper(mechs), "PLAIN") && strings.Contains(strings.ToUpper(mechs), "LOGIN") {
			auth = loginAuth{ch.Username, ch.Secret}
		}
		if err := cl.Auth(auth); err != nil {
			return smtpFailure(err)
		}
	}
	if err := cl.Mail(ch.From); err != nil {
		return smtpFailure(err)
	}
	// A refused address does not keep the mail from the others: the server's answer is kept, and only
	// when nobody is accepted does the send fail.
	var refused []string
	for _, rcpt := range ch.To {
		if err := cl.Rcpt(rcpt); err != nil {
			var refusal *textproto.Error
			if !errors.As(err, &refusal) {
				return smtpFailure(err)
			}
			refused = append(refused, rcpt+": "+err.Error())
		}
	}
	if len(refused) == len(ch.To) {
		return smtpFailure(errors.New(strings.Join(refused, "; ")))
	}
	// From DATA on, a 5xx is the server refusing this message (too large, rejected as spam).
	dataFailure := func(err error) error {
		f := smtpFailure(err)
		var refusal *textproto.Error
		if errors.As(err, &refusal) && refusal.Code >= 500 {
			return &permanent{f}
		}
		return f
	}
	w, err := cl.Data()
	if err != nil {
		return dataFailure(err)
	}
	if _, err := w.Write(raw); err != nil {
		return dataFailure(err)
	}
	if err := w.Close(); err != nil {
		return dataFailure(err)
	}
	_ = cl.Quit()
	if len(refused) > 0 {
		return &someRefused{smtpFailure(errors.New(strings.Join(refused, "; ")))}
	}
	return nil
}

// someRefused is what smtpSend returns when the mail left but the server refused some recipients:
// the delivery is sent, and the refusals stay in its last error.
type someRefused struct{ error }

func (r *someRefused) Unwrap() error { return r.error }
