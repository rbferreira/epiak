// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/version"
)

// Webhook body (contracts/webhook.md).
type webhookBody struct {
	Version  int              `json:"version"`
	Event    string           `json:"event"`
	SentAt   time.Time        `json:"sent_at"`
	Summary  string           `json:"summary" i18n:"translated"`
	Incident *webhookIncident `json:"incident,omitempty"`
	DownS    *int64           `json:"down_s,omitempty"`                 // started, restarted: seconds Epiak was away
	Text     string           `json:"text,omitempty" i18n:"translated"` // report, checkup: the whole message (spec 044)
	// Spec 101: a start that settles waits until this time before opening alerts; the settling's
	// partial and summary say what they say as lists.
	SettleUntil *time.Time     `json:"settle_until,omitempty"`
	Settling    *webhookSettle `json:"settling,omitempty"`
	// Spec 116: a machine that restarted cleanly, with the hosts that restarted under it.
	Restart *webhookRestart `json:"restart,omitempty"`
}

type webhookObject struct {
	Object string `json:"object"`
	Name   string `json:"name"`
}

type webhookImpact struct {
	Object string    `json:"object"`
	Name   string    `json:"name"`
	Since  time.Time `json:"since"`
}

type webhookIncident struct {
	ID             int64           `json:"id"`
	URL            *string         `json:"url"`
	Severity       string          `json:"severity"`
	State          string          `json:"state"`
	Root           webhookObject   `json:"root"`
	Reason         string          `json:"reason" i18n:"translated"`
	OpenedAt       time.Time       `json:"opened_at"`
	ResolvedAt     *time.Time      `json:"resolved_at"`
	Resolution     *string         `json:"resolution"`
	MergedInto     *int64          `json:"merged_into"`
	AcknowledgedBy *string         `json:"acknowledged_by"`
	AcknowledgedAt *time.Time      `json:"acknowledged_at"`
	Impacted       []webhookImpact `json:"impacted"`
	ProbableCause  *string         `json:"probable_cause"` // spec 010
}

// Sign returns the X-Epiak-Signature value of body (research R10).
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// summaryText is the first line of an event's default text in lang, for the webhook summary.
func (s *Service) summaryText(lang, event string, snap incident.Snapshot, now time.Time, p payload) string {
	vars := s.Renderer.Vars(lang, snap, now)
	s.Renderer.lifecycle(vars, lang, p)
	text := Render(s.Renderer.Catalog.Message(lang, "notify_tpl_"+event, nil), vars)
	first, _, _ := strings.Cut(text, "\n")
	return first
}

func (s *Service) sendWebhook(ctx context.Context, ch Resolved, d *Delivery) error {
	now := s.Clock.Now()
	body := webhookBody{Version: 1, Event: d.payload.Event, SentAt: now.UTC()}
	if d.payload.DownS > 0 {
		body.DownS = &d.payload.DownS
	}
	body.SettleUntil = d.payload.SettleUntil
	if ps := d.payload.Settle; ps != nil {
		body.Settling = s.webhookSettle(ch.Language, d.payload.Event, *ps)
	}
	if pr := d.payload.Restart; pr != nil {
		body.Restart = webhookRestartOf(*pr)
	}
	snap := d.payload.snapshot()
	tplEvent := d.payload.Event
	if tplEvent == incident.EventAcknowledged || tplEvent == incident.EventMerged || tplEvent == incident.EventCause {
		tplEvent = incident.EventOpened // they have no message of their own
	}
	body.Summary = s.summaryText(ch.Language, tplEvent, snap, now, d.payload)
	if w := d.payload.watchFor(ch.Language); w != "" {
		body.Summary = w
	}
	if text, ok := d.payload.textFor(ch.Language); ok {
		body.Text = text
		body.Summary = firstLine(text)
	}
	if d.payload.Incident != nil {
		w := &webhookIncident{ID: snap.ID, Severity: snap.Severity, State: snap.State, Reason: s.Renderer.ReasonOf(ch.Language, snap),
			Root: webhookObject{snap.Root, snap.RootName}, OpenedAt: snap.OpenedAt.UTC(), ResolvedAt: snap.ResolvedAt,
			Resolution: snap.Resolution, MergedInto: snap.MergedInto, AcknowledgedBy: snap.AcknowledgedBy,
			AcknowledgedAt: snap.AcknowledgedAt, Impacted: []webhookImpact{}}
		if link := s.Renderer.Link(snap.ID); link != "" {
			w.URL = &link
		}
		for _, imp := range snap.Impacted {
			w.Impacted = append(w.Impacted, webhookImpact{imp.Object, imp.Name, imp.Since.UTC()})
		}
		if r := s.Renderer; r.Cause != nil {
			wait := d.payload.Event == incident.EventOpened || d.payload.Event == incident.EventUnstable
			if text := r.Cause(ctx, ch.Language, snap, wait); text != "" {
				w.ProbableCause = &text
			}
		}
		body.Incident = w
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ch.URL, bytes.NewReader(raw))
	if err != nil {
		return withoutAddress(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	req.Header.Set("X-Epiak-Event", body.Event)
	req.Header.Set("X-Epiak-Delivery", strconv.FormatInt(d.ID, 10))
	req.Header.Set("X-Epiak-Signature", Sign(ch.Secret, raw))
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := s.HTTP.Do(req.WithContext(ctx))
	if err != nil {
		return withoutAddress(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return failure(fmt.Sprintf("webhook answered HTTP %d", resp.StatusCode), "webhook_http", strconv.Itoa(resp.StatusCode))
	}
	return nil
}

// withoutAddress drops the address from a request's error: a webhook's address may be its secret,
// and the error is shown on screen and sent to the other channels when the channel keeps failing
// (#378). The other senders do the same in sendJSON.
func withoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return failure("webhook: request failed: "+ue.Err.Error(), "channel_request", "webhook")
	}
	return err
}

// telegram calls the Bot API with one bot's token.
type telegram struct {
	base   string
	token  string
	client *http.Client
}

type tgButton struct {
	Text         string `json:"text" i18n:"translated"`
	URL          string `json:"url,omitempty"`
	CallbackData string `json:"callback_data,omitempty"`
}

type tgError struct {
	Description string
	RetryAfter  int
	Code        int
}

func (e *tgError) Error() string { return "telegram: " + e.Description }

// callTimeout bounds every call to the Bot API but the long poll. The HTTP client's own timeout is
// the long poll's, 70 s: a send that hangs when the network drops would hold its channel's queue
// that long, and a hung connection does not notice the network coming back (issue #37). A variable
// for tests.
var callTimeout = 15 * time.Second

func (t *telegram) call(ctx context.Context, method string, in, out any) error {
	if method != "getUpdates" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	raw, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.base+"/bot"+t.token+"/"+method, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		// The URL holds the token; never let it reach a log or the API.
		var ue interface{ Unwrap() error }
		if errors.As(err, &ue) {
			return fmt.Errorf("telegram %s: %w", method, ue.Unwrap())
		}
		return failure("telegram "+method+": request failed", "telegram_request", method)
	}
	defer func() { _ = resp.Body.Close() }()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
		ErrorCode   int             `json:"error_code"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&env); err != nil {
		return failure(fmt.Sprintf("telegram %s: HTTP %d", method, resp.StatusCode), "telegram_http", method, strconv.Itoa(resp.StatusCode))
	}
	if !env.OK {
		return &tgError{Description: env.Description, RetryAfter: env.Parameters.RetryAfter, Code: env.ErrorCode}
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (t *telegram) send(ctx context.Context, chat, text string, replyTo int64, buttons []tgButton) (int64, error) {
	return t.sendRows(ctx, chat, text, replyTo, oneRow(buttons))
}

// oneRow is a keyboard of one row, or none.
func oneRow(buttons []tgButton) [][]tgButton {
	if len(buttons) == 0 {
		return nil
	}
	return [][]tgButton{buttons}
}

func (t *telegram) sendRows(ctx context.Context, chat, text string, replyTo int64, rows [][]tgButton) (int64, error) {
	in := map[string]any{"chat_id": chat, "text": text, "link_preview_options": map[string]bool{"is_disabled": true}}
	if replyTo != 0 {
		in["reply_parameters"] = map[string]any{"message_id": replyTo, "allow_sending_without_reply": true}
	}
	if len(rows) > 0 {
		in["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	var msg struct {
		MessageID int64 `json:"message_id"`
	}
	err := t.call(ctx, "sendMessage", in, &msg)
	return msg.MessageID, err
}

// sendKeyboard sends a message of its own with its keyboard, without a sound when quiet.
func (t *telegram) sendKeyboard(ctx context.Context, chat, text string, rows [][]tgButton, quiet bool) (int64, error) {
	in := map[string]any{"chat_id": chat, "text": text, "link_preview_options": map[string]bool{"is_disabled": true}}
	if quiet {
		in["disable_notification"] = true
	}
	if len(rows) > 0 {
		in["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	var msg struct {
		MessageID int64 `json:"message_id"`
	}
	err := t.call(ctx, "sendMessage", in, &msg)
	return msg.MessageID, err
}

func (t *telegram) edit(ctx context.Context, chat string, id int64, text string, buttons []tgButton) error {
	return t.editRows(ctx, chat, id, text, oneRow(buttons))
}

// editRows replaces a message's text and keyboard; no rows removes the keyboard.
func (t *telegram) editRows(ctx context.Context, chat string, id int64, text string, rows [][]tgButton) error {
	if rows == nil {
		rows = [][]tgButton{}
	}
	in := map[string]any{"chat_id": chat, "message_id": id, "text": text, "link_preview_options": map[string]bool{"is_disabled": true},
		"reply_markup": map[string]any{"inline_keyboard": rows}}
	err := t.call(ctx, "editMessageText", in, nil)
	var te *tgError
	if errors.As(err, &te) && (strings.Contains(te.Description, "not modified") || strings.Contains(te.Description, "not found")) {
		return nil // nothing to change, or the chat deleted it: the edit has nothing to do
	}
	return err
}

func (s *Service) bot(token string) *telegram {
	s.init()
	return &telegram{base: strings.TrimSuffix(s.TelegramAPI, "/"), token: token, client: s.HTTP}
}

// paceWait is how long to wait before the next message to ch, to keep Telegram's limits: one
// message per second per chat, one every 3 s in a group (research R8).
func (s *Service) paceWait(ch Resolved) time.Duration {
	gap := time.Second // Telegram's chat, and what Discord, Slack and ntfy take without complaint
	switch ch.Kind {
	case Telegram:
		if strings.HasPrefix(ch.ChatID, "-") {
			gap = 3 * time.Second
		}
	case Discord, Slack, Ntfy:
	default:
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.lastSend[ch.ID]
	if !ok {
		return 0
	}
	return gap - s.Clock.Now().Sub(last)
}

func (s *Service) original(ctx context.Context, incidentID, channelID int64) int64 {
	var id int64
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT message_id FROM incident_messages WHERE incident_id = ? AND channel_id = ?`,
		incidentID, channelID).Scan(&id)
	return id
}

func (s *Service) remember(ctx context.Context, incidentID, channelID, messageID int64) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO incident_messages (incident_id, channel_id, message_id) VALUES (?, ?, ?)
			ON CONFLICT (incident_id, channel_id) DO UPDATE SET message_id = excluded.message_id`, incidentID, channelID, messageID)
		return err
	})
}

func (s *Service) sendTelegram(ctx context.Context, ch Resolved, d *Delivery) error {
	t := s.bot(ch.Secret)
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
	text := func(event string) string { return Render(r.Template(ch.Channel, event), vars) }
	open := func() string {
		o := snap
		o.ResolvedAt = nil
		ov := r.Vars(ch.Language, o, now)
		r.addKnowledge(ctx, ch.Language, o, ov)
		r.addCause(ctx, ch.Language, o, ov, false)
		return Render(r.Template(ch.Channel, incident.EventOpened), ov)
	}
	buttons := func(withAck bool) []tgButton {
		var b []tgButton
		if link := r.Link(snap.ID); link != "" {
			b = append(b, tgButton{Text: r.Catalog.Message(ch.Language, "notify_button_open", nil), URL: link})
		}
		if withAck {
			b = append(b, tgButton{Text: r.Catalog.Message(ch.Language, ackButtonKey(snap.Severity), nil), CallbackData: "ack:" + strconv.FormatInt(snap.ID, 10)})
		}
		return b
	}
	acked := snap.AcknowledgedBy != nil
	wrap := func(err error) error {
		var te *tgError
		if errors.As(err, &te) && te.RetryAfter > 0 {
			return &retryLater{err: err, after: time.Duration(te.RetryAfter) * time.Second}
		}
		return err
	}
	if written, ok := d.payload.textFor(ch.Language); ok { // a report or a check-up, already written
		_, err := t.send(ctx, ch.ChatID, truncate(written, 4000), 0, nil)
		return wrap(err)
	}
	if d.payload.Incident == nil { // lifecycle or test
		_, err := t.send(ctx, ch.ChatID, text(d.payload.Event), 0, nil)
		return wrap(err)
	}
	orig := s.original(ctx, snap.ID, ch.ID)
	switch d.payload.Event {
	case incident.EventOpened, incident.EventUnstable:
		if orig != 0 && d.payload.Event == incident.EventUnstable {
			_, err := t.send(ctx, ch.ChatID, text(incident.EventUnstable), orig, nil)
			return wrap(err)
		}
		id, err := t.send(ctx, ch.ChatID, text(d.payload.Event), 0, buttons(!acked))
		if err != nil {
			return wrap(err)
		}
		// The message is out: failing to note its id must not make the opening go out again. Later
		// edits and replies to it will find no original, which is the lesser harm.
		if err := s.remember(ctx, snap.ID, ch.ID, id); err != nil {
			s.Log.Error("notify: remembering a sent message", "channel", ch.Name, "incident", snap.ID, "err", err)
		}
		return nil
	case incident.EventReminder, incident.EventStillDown, incident.EventWatch:
		_, err := t.send(ctx, ch.ChatID, text(d.payload.Event), orig, nil)
		return wrap(err)
	case incident.EventResolved:
		if orig != 0 {
			if err := t.edit(ctx, ch.ChatID, orig, text("resolved_header")+"\n\n"+open(), buttons(false)); err != nil {
				return wrap(err)
			}
		}
		_, err := t.send(ctx, ch.ChatID, text(incident.EventResolved), orig, nil)
		return wrap(err)
	case incident.EventAcknowledged:
		if orig == 0 {
			return nil
		}
		return wrap(t.edit(ctx, ch.ChatID, orig, open()+"\n"+text(ackLineEvent(snap.Severity)), buttons(false)))
	case incident.EventMerged:
		if orig == 0 {
			return nil
		}
		return wrap(t.edit(ctx, ch.ChatID, orig, text("merged_header")+"\n\n"+open(), nil))
	case incident.EventCause: // the opening, as it stands now, with the model's cause
		switch {
		case orig == 0 || snap.MergedInto != nil:
			return nil
		case snap.ResolvedAt != nil:
			return wrap(t.edit(ctx, ch.ChatID, orig, text("resolved_header")+"\n\n"+open(), buttons(false)))
		case acked:
			return wrap(t.edit(ctx, ch.ChatID, orig, open()+"\n"+text(ackLineEvent(snap.Severity)), buttons(false)))
		}
		return wrap(t.edit(ctx, ch.ChatID, orig, open(), buttons(true)))
	}
	return fmt.Errorf("unknown event %s", d.payload.Event)
}
