// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/plans"
)

// dbTimeout bounds a write that must finish although its caller's context ended.
const dbTimeout = 5 * time.Second

// Retry schedule of research R8: growing delays, then every 15 minutes, for up to one hour.
var (
	backoff = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute}
	giveUp  = time.Hour
	// channelFailing is how long a channel fails before it becomes an Epiak incident.
	channelFailing = 10 * time.Minute
)

// payload is what a delivery stores: the event and the incident as it was, rendered at send
// time in the channel's language.
type payload struct {
	Event    string             `json:"event"`
	Incident *incident.Snapshot `json:"incident,omitempty"`
	Impacted []incident.Impact  `json:"impacted,omitempty"`
	Changes  int                `json:"changes,omitempty"`
	At       time.Time          `json:"at"`
	DownS    int64              `json:"down_s,omitempty"` // started, restarted: how long Epiak was away
	// Texts is a message already written, by language (spec 044: the health report and the
	// check-up). A delivery that has them says exactly that, whatever its event is called.
	Texts map[string]string `json:"texts,omitempty"`
	// Watch is what a watch of a fix says, by language (spec 090): the {watch} variable.
	Watch map[string]string `json:"watch,omitempty"`
	// End is how the incident ended, for the closing sentence (spec 099): who closed it, the result
	// that showed it back, the seconds it passed before closing.
	End *payloadEnd `json:"end,omitempty"`
	// Spec 101: a start that settles says until when it waits; the settling's partial and summary
	// carry what they say.
	SettleUntil *time.Time     `json:"settle_until,omitempty"`
	Settle      *payloadSettle `json:"settle,omitempty"`
	// Spec 116: a machine that restarted cleanly, with the hosts that restarted under it.
	Restart *payloadRestart `json:"restart,omitempty"`
}

type payloadEnd struct {
	By          string `json:"by,omitempty"`
	Back        string `json:"back,omitempty"`
	RecoveryS   int64  `json:"recovery_s,omitempty"`
	RemovedHost string `json:"removed_host,omitempty"`
	// With is the other incidents the same event closed, said in this one message (issue 832).
	With []incident.Peer `json:"with,omitempty"`
}

// watchFor is the watch's words in lang: the language's own, English, or "".
func (p payload) watchFor(lang string) string {
	if t, ok := p.Watch[lang]; ok {
		return t
	}
	return p.Watch["en"]
}

// textFor is the written message in lang: the language's own, English, or any there is.
func (p payload) textFor(lang string) (string, bool) {
	if len(p.Texts) == 0 {
		return "", false
	}
	if t, ok := p.Texts[lang]; ok {
		return t, true
	}
	if t, ok := p.Texts["en"]; ok {
		return t, true
	}
	for _, t := range p.Texts {
		return t, true
	}
	return "", false
}

func (p payload) snapshot() incident.Snapshot {
	if p.Incident == nil {
		return incident.Snapshot{}
	}
	s := *p.Incident
	s.Impacted, s.Changes = p.Impacted, p.Changes
	if p.End != nil {
		s.EndBy, s.EndBack, s.EndRecoveryS, s.EndRemovedHost = p.End.By, p.End.Back, p.End.RecoveryS, p.End.RemovedHost
		s.EndWith = p.End.With
	}
	return s
}

// Delivery is one notification to one channel, as the API lists it.
type Delivery struct {
	ID         int64  `json:"id"`
	Channel    string `json:"channel"`
	Kind       string `json:"channel_kind"` // telegram, webhook, email, ntfy, discord, slack
	IncidentID *int64 `json:"incident_id"`
	Event      string `json:"event"`
	State      string `json:"state"`
	Attempts   int    `json:"attempts"`
	LastError  string `json:"last_error" i18n:"coded"`
	// LastErrorCode is the code of LastError, set by the API.
	LastErrorCode string     `json:"last_error_code,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	SentAt        *time.Time `json:"sent_at"`

	channelID int64
	payload   payload
	nextAt    time.Time
}

// ChannelStatus is a channel's delivery health, for the API.
type ChannelStatus struct {
	LastSentAt *time.Time `json:"last_sent_at"`
	LastError  string     `json:"last_error" i18n:"coded"`
	// LastErrorCode is the code of LastError, set by the API.
	LastErrorCode string `json:"last_error_code,omitempty"`
	Pending       int    `json:"pending"`
	Held          int    `json:"held"` // held by quiet hours, waiting for the digest (spec 080)
}

// AckFunc acknowledges an incident on behalf of a Telegram user; the engine's Acknowledge with
// the audit entry around it.
type AckFunc func(ctx context.Context, id int64, by string) (incident.Snapshot, error)

// HealthFunc reports a channel failing or recovering, to the engine (research R8).
type HealthFunc func(channel string, failing bool, reason string, at time.Time)

// Service queues and sends notifications.
type Service struct {
	Store       *Store
	DB          *db.DB
	Clock       clock.Clock
	Log         *slog.Logger
	Renderer    *Renderer
	Ack         AckFunc
	Health      HealthFunc
	TelegramAPI string // base URL of the Bot API; https://api.telegram.org by default
	HTTP        *http.Client
	// SMTPTLS is the TLS configuration of email channels (spec 037); nil trusts the system's
	// authorities. A variable for tests.
	SMTPTLS *tls.Config

	mu        sync.Mutex
	wakers    map[int64]chan struct{} // one per channel loop: a shared signal would bounce between loops
	reloadCh  chan struct{}
	statuses  map[int64]*ChannelStatus
	failingAt map[int64]time.Time // first failure of a channel's current failing run
	reported  map[int64]bool      // the channel's failure was reported to the engine
	lastSend  map[int64]time.Time // for Telegram's per-chat pace
	pollers   map[string]context.CancelFunc
	offsets   map[string]int64 // by bot token: the next Telegram update to ask for, kept when a poller restarts
	// Spec 061: the bot's username by hashed token (getMe), and the audit hook of a link.
	botNames map[string]string
	Linked   LinkedFunc
	// Digested is told when a digest of what quiet hours held is queued (spec 080), for the audit
	// log: the channel, how many notices were held, how many incidents the digest covers.
	Digested func(ctx context.Context, channel string, held, incidents int)
	// Spec 114, FR-006: the plans decided in Telegram, and what follows a decision taken there (the
	// audit entry, the live stream, the conversation). Nil Plans: no plan goes to Telegram.
	Plans       *plans.Service
	PlanDecided func(ctx context.Context, p plans.Person, pl plans.Plan, approved bool, unticked int)
	planMu      sync.Mutex          // one edit of a plan's message at a time, so the last one is the newest
	planEdits   map[int64]time.Time // when each running plan's message was last edited
}

func (s *Service) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reloadCh == nil {
		s.wakers, s.reloadCh = map[int64]chan struct{}{}, make(chan struct{}, 1)
		s.statuses, s.failingAt, s.lastSend = map[int64]*ChannelStatus{}, map[int64]time.Time{}, map[int64]time.Time{}
		s.reported = map[int64]bool{}
		s.pollers, s.offsets = map[string]context.CancelFunc{}, map[string]int64{}
	}
	if s.TelegramAPI == "" {
		s.TelegramAPI = "https://api.telegram.org"
	}
	if s.HTTP == nil {
		s.HTTP = &http.Client{Timeout: 70 * time.Second}
	}
}

// Enqueue queues an incident event for every enabled channel, inside the engine's transaction
// (incident.Notifier).
func (s *Service) Enqueue(ctx context.Context, tx *sql.Tx, kind string, snap incident.Snapshot) error {
	p := payload{Event: kind, Incident: &snap, Impacted: snap.Impacted, Changes: snap.Changes, At: s.Clock.Now()}
	if snap.EndBy != "" || snap.EndBack != "" || snap.EndRecoveryS > 0 || snap.EndRemovedHost != "" || len(snap.EndWith) > 0 {
		p.End = &payloadEnd{By: snap.EndBy, Back: snap.EndBack, RecoveryS: snap.EndRecoveryS, RemovedHost: snap.EndRemovedHost, With: snap.EndWith}
	}
	return s.enqueue(ctx, tx, p, snap.ID)
}

// Committed wakes the channel loops once the transaction that queued deliveries has committed
// (incident.Notifier). Waking them earlier would let them look before the rows are visible.
func (s *Service) Committed() {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.wakers {
		select {
		case w <- struct{}{}:
		default:
		}
	}
}

// waker returns the wake-up signal of a channel's loop.
func (s *Service) waker(id int64) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.wakers[id]
	if !ok {
		w = make(chan struct{}, 1)
		s.wakers[id] = w
	}
	return w
}

// EnqueueLifecycle queues Epiak's own started, restarted or stopping message (FR-029); a start
// says how long Epiak was away, when it knows.
func (s *Service) EnqueueLifecycle(ctx context.Context, kind string, away time.Duration) error {
	return s.EnqueueStart(ctx, kind, away, time.Time{})
}

// EnqueueText queues a message that is already written, one text per language, for one channel
// (spec 044). It goes through the same queue as an incident's messages, so it is retried and the
// channel's health is told. It reports whether the channel took it: a channel that is switched off
// or gone does not.
func (s *Service) EnqueueText(ctx context.Context, channelID int64, event string, texts map[string]string) (bool, error) {
	body, err := json.Marshal(payload{Event: event, At: s.Clock.Now(), Texts: texts})
	if err != nil {
		return false, err
	}
	now := db.FormatTime(s.Clock.Now())
	var queued int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
			SELECT id, NULL, ?, ?, 'pending', ?, ? FROM channels WHERE id = ? AND enabled = 1`, event, string(body), now, now, channelID)
		if err != nil {
			return err
		}
		queued, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("notify: enqueue text: %w", err)
	}
	if queued > 0 {
		s.Committed()
	}
	return queued > 0, nil
}

// EnqueueCause queues the edit that adds the model's probable cause to an incident's opening
// message (spec 010, research R6). An incident never notified has no message to edit, and one
// already closed is not explained after the fact (spec 101, FR-017): the cause stays on its page.
func (s *Service) EnqueueCause(ctx context.Context, snap incident.Snapshot, notified bool) error {
	if !notified || snap.ResolvedAt != nil {
		return nil
	}
	p := payload{Event: incident.EventCause, Incident: &snap, Impacted: snap.Impacted, Changes: snap.Changes, At: s.Clock.Now()}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.enqueue(ctx, tx, p, snap.ID) })
	if err == nil {
		s.Committed()
	}
	return err
}

// EnqueueWatch queues what a watch of a fix says (spec 090), one text per language, as a reply to
// the incident's opening where the channel threads.
func (s *Service) EnqueueWatch(ctx context.Context, snap incident.Snapshot, texts map[string]string) error {
	p := payload{Event: incident.EventWatch, Incident: &snap, Impacted: snap.Impacted, Changes: snap.Changes, At: s.Clock.Now(), Watch: texts}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error { return s.enqueue(ctx, tx, p, snap.ID) })
	if err == nil {
		s.Committed()
	}
	return err
}

func (s *Service) enqueue(ctx context.Context, tx *sql.Tx, p payload, incidentID int64) error {
	s.init()
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var inc any
	if incidentID != 0 {
		inc = incidentID
	}
	now := db.FormatTime(s.Clock.Now())
	// Which channels an incident reaches is routing (spec 060); with no rules, every enabled one.
	filter, filterArgs, err := s.routeFilter(ctx, tx, p, incidentID)
	if err != nil {
		return err
	}
	if p.Event == incident.EventCause { // an edit of the opening: a channel that cannot edit has nothing to send
		filter += ` AND kind NOT IN ('email', 'ntfy', 'slack')`
	}
	args := append([]any{inc, p.Event, string(body), now, now}, filterArgs...)
	_, err = tx.ExecContext(ctx, `INSERT INTO deliveries (channel_id, incident_id, event, payload, state, next_at, created_at)
		SELECT id, ?, ?, ?, 'pending', ?, ? FROM channels WHERE enabled = 1`+filter, args...)
	if err != nil {
		return fmt.Errorf("notify: enqueue: %w", err)
	}
	return nil
}

// next returns the oldest pending delivery of a channel. One whose payload cannot be read can never
// be sent: it is marked failed, so it does not hold the ones behind it.
func (s *Service) next(ctx context.Context, channelID int64) (*Delivery, error) {
	for {
		var d Delivery
		var body, next, created string
		var inc sql.NullInt64
		err := s.DB.Read().QueryRowContext(ctx, `SELECT id, incident_id, event, payload, attempts, next_at, created_at
			FROM deliveries WHERE channel_id = ? AND state = 'pending' ORDER BY id LIMIT 1`, channelID).Scan(
			&d.ID, &inc, &d.Event, &body, &d.Attempts, &next, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("notify: next delivery: %w", err)
		}
		if inc.Valid {
			d.IncidentID = &inc.Int64
		}
		d.channelID = channelID
		if err := json.Unmarshal([]byte(body), &d.payload); err != nil {
			s.Log.Error("notify: a delivery cannot be read and is given up", "delivery", d.ID, "err", err)
			if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'failed', last_error = 'unreadable payload' WHERE id = ?`, d.ID)
				return err
			}); err != nil {
				return nil, fmt.Errorf("notify: delivery %d: %w", d.ID, err)
			}
			continue
		}
		d.nextAt, _ = db.ParseTime(next)
		d.CreatedAt, _ = db.ParseTime(created)
		return &d, nil
	}
}

// permanent is a send error that trying again cannot change: the other side refused the message
// itself. The delivery is given up at once, so the ones behind it are not held for an hour.
type permanent struct{ error }

func (p *permanent) Unwrap() error { return p.error }

// refusesTheMessage says whether an HTTP status means the message itself was refused (bad request,
// too large, unprocessable); an authentication or address problem may be mended, so it is retried.
func refusesTheMessage(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity
}

// retryLater is a send error that says when to try again (Telegram's retry_after).
type retryLater struct {
	err   error
	after time.Duration
}

func (r *retryLater) Error() string { return r.err.Error() }
func (r *retryLater) Unwrap() error { return r.err }

// sendFailure is a send error Epiak words itself: Error is the English text for logs; the code and
// parameters are what the channel's status and the delivery keep ("@code|param|…", see
// i18n.Coded), translated where they are read.
type sendFailure struct {
	text   string
	code   string
	params []string
}

func (f *sendFailure) Error() string { return f.text }

func failure(text, code string, params ...string) error {
	return &sendFailure{text: text, code: code, params: params}
}

// FailureReason is reasonOf for the API: the coded reason of a failed send, or its text.
func FailureReason(err error) string { return reasonOf(err) }

// reasonOf is what is kept and shown for a failed send: the coded reason when Epiak worded it, else
// the error's own text (an answer of the other side, a network error).
func reasonOf(err error) string {
	var f *sendFailure
	if errors.As(err, &f) {
		return i18n.Coded(f.code, f.params...)
	}
	return err.Error()
}

// Drain sends every due delivery of ch, in order, and returns when the next one is due (zero
// when nothing is pending). A delivery that fails blocks the ones after it, so a reply never
// arrives before its original.
func (s *Service) Drain(ctx context.Context, ch Resolved) (time.Time, error) {
	return s.drain(ctx, ctx, ch)
}

// drain is Drain with two contexts: ctx bounds the work itself, and stop only says that no further
// delivery may start. Stopping a channel's loop (its configuration changed) must let the send on
// the wire finish and be recorded, or the replacement sends it again.
func (s *Service) drain(ctx, stop context.Context, ch Resolved) (time.Time, error) {
	s.init()
	if err := s.releaseDigest(ctx, ch); err != nil {
		return time.Time{}, err
	}
	next, err := s.drainQueue(ctx, stop, ch)
	if err != nil {
		return next, err
	}
	// Something is held: wake when the window ends, to send the digest.
	if until := s.heldUntil(ctx, ch); !until.IsZero() && (next.IsZero() || until.Before(next)) {
		next = until
	}
	return next, nil
}

func (s *Service) drainQueue(ctx, stop context.Context, ch Resolved) (time.Time, error) {
	for {
		if stop.Err() != nil {
			return time.Time{}, nil
		}
		d, err := s.next(ctx, ch.ID)
		if err != nil || d == nil {
			return time.Time{}, err
		}
		now := s.Clock.Now()
		if d.nextAt.After(now) {
			return d.nextAt, nil
		}
		if s.holds(ch, d) {
			if err := s.hold(ctx, d); err != nil {
				return time.Time{}, err
			}
			continue
		}
		if wait := s.paceWait(ch); wait > 0 {
			return now.Add(wait), nil
		}
		sendErr := s.send(ctx, ch, d)
		if sendErr != nil && ctx.Err() != nil {
			return time.Time{}, ctx.Err() // shutting down mid-send: the attempt stays as it was
		}
		var part *someRefused // it left; the recipients the server refused stay in the delivery
		note := ""
		if errors.As(sendErr, &part) {
			note, sendErr = reasonOf(part), nil
		}
		now = s.Clock.Now()
		s.mu.Lock()
		s.lastSend[ch.ID] = now
		s.mu.Unlock()
		if err := s.record(ctx, ch, d, sendErr, note, now); err != nil {
			return time.Time{}, err
		}
		if sendErr != nil {
			if d2, _ := s.next(ctx, ch.ID); d2 != nil && d2.ID == d.ID {
				return d2.nextAt, nil
			}
		}
	}
}

// record stores the outcome of one attempt and keeps the channel's health.
func (s *Service) record(ctx context.Context, ch Resolved, d *Delivery, sendErr error, note string, now time.Time) error {
	s.mu.Lock()
	st := s.statuses[ch.ID]
	if st == nil {
		st = &ChannelStatus{}
		s.statuses[ch.ID] = st
	}
	var report func()
	if sendErr == nil {
		at := now
		st.LastSentAt, st.LastError = &at, ""
		delete(s.failingAt, ch.ID)
		if s.reported[ch.ID] {
			delete(s.reported, ch.ID)
			report = func() { s.health(ch.Name, false, "", now) }
		}
	} else {
		st.LastError = reasonOf(sendErr)
		first, failing := s.failingAt[ch.ID]
		if !failing {
			s.failingAt[ch.ID] = now
		} else if now.Sub(first) >= channelFailing && !s.reported[ch.ID] {
			s.reported[ch.ID] = true
			msg := reasonOf(sendErr)
			report = func() { s.health(ch.Name, true, msg, now) }
		}
	}
	s.mu.Unlock()
	if report != nil {
		report()
	}

	// The send already happened: its outcome is stored even if the service is shutting down.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if sendErr == nil {
			_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = 'sent', attempts = attempts + 1, last_error = ?,
				sent_at = ? WHERE id = ?`, note, db.FormatTime(now), d.ID)
			return err
		}
		attempts := d.Attempts + 1
		wait := backoff[min(attempts-1, len(backoff)-1)]
		var rl *retryLater
		if errors.As(sendErr, &rl) {
			wait = max(wait, rl.after)
		}
		state, next := "pending", now.Add(wait)
		var pm *permanent
		if next.Sub(d.CreatedAt) > giveUp || errors.As(sendErr, &pm) {
			state = "failed"
		}
		_, err := tx.ExecContext(ctx, `UPDATE deliveries SET state = ?, attempts = ?, next_at = ?, last_error = ? WHERE id = ?`,
			state, attempts, db.FormatTime(next), reasonOf(sendErr), d.ID)
		return err
	})
}

func (s *Service) health(channel string, failing bool, reason string, at time.Time) {
	if s.Health != nil {
		s.Health(channel, failing, reason, at)
	}
}

// send delivers one notification to one channel.
func (s *Service) send(ctx context.Context, ch Resolved, d *Delivery) error {
	switch ch.Kind {
	case Webhook:
		return s.sendWebhook(ctx, ch, d)
	case Telegram:
		return s.sendTelegram(ctx, ch, d)
	case Email:
		return s.sendEmail(ctx, ch, d)
	case Ntfy:
		return s.sendNtfy(ctx, ch, d)
	case Discord:
		return s.sendDiscord(ctx, ch, d)
	case Slack:
		return s.sendSlack(ctx, ch, d)
	}
	return fmt.Errorf("unknown channel kind %s", ch.Kind)
}

// Run sends deliveries and polls Telegram for button presses until ctx ends. Channel changes
// take effect at the next wake-up; call Wake after changing them.
func (s *Service) Run(ctx context.Context) {
	s.init()
	type running struct {
		cancel context.CancelFunc
		done   chan struct{} // closed when the loop has returned
		key    string
		name   string
	}
	// stopLoop ends a loop and waits for it, so the one that replaces it never works on the same
	// delivery at the same time. It does not wait past ctx.
	stopLoop := func(r running) {
		r.cancel()
		select {
		case <-r.done:
		case <-ctx.Done():
		}
	}
	loops := map[int64]running{}
	defer func() {
		for _, r := range loops {
			r.cancel()
		}
		s.stopPollers()
	}()
	for {
		chans, err := s.Store.Enabled(ctx)
		if err != nil {
			s.Log.Error("notify: channels", "err", err)
			if chans == nil { // the read itself failed: what runs keeps running, and the read is tried again
				select {
				case <-ctx.Done():
					return
				case <-s.reload():
				case <-s.Clock.After(channelsRetry):
				}
				continue
			}
		}
		seen := map[int64]bool{}
		for _, ch := range chans {
			seen[ch.ID] = true
			key, _ := json.Marshal(ch)
			if r, ok := loops[ch.ID]; ok && r.key == string(key) {
				continue
			} else if ok {
				stopLoop(r)
				if r.name != ch.Name {
					s.channelGone(ch.ID, r.name) // renamed: the failure belongs to the name it had
				}
			}
			lctx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			loops[ch.ID] = running{cancel, done, string(key), ch.Name}
			go func() {
				defer close(done)
				s.channelLoop(ctx, lctx, ch)
			}()
		}
		for id, r := range loops {
			if !seen[id] {
				stopLoop(r)
				delete(loops, id)
				s.mu.Lock()
				delete(s.wakers, id)
				s.mu.Unlock()
				s.channelGone(id, r.name)
			}
		}
		s.syncPollers(ctx, chans)
		select {
		case <-ctx.Done():
			return
		case <-s.reload():
		}
	}
}

// channelGone ends what Epiak says about a channel that no longer runs under that name (switched
// off, deleted or renamed): a "keeps failing" report is withdrawn, and a later run starts fresh.
func (s *Service) channelGone(id int64, name string) {
	s.mu.Lock()
	was := s.reported[id]
	delete(s.reported, id)
	delete(s.failingAt, id)
	if st := s.statuses[id]; st != nil {
		st.LastError = ""
	}
	s.mu.Unlock()
	if was {
		s.health(name, false, "", s.Clock.Now())
	}
}

// channelsRetry is how long Run waits before it reads the channels again after a read that failed.
const channelsRetry = 30 * time.Second

func (s *Service) reload() <-chan struct{} {
	s.init()
	return s.reloadCh
}

// Wake makes Run re-read the channels, after a change through the API.
func (s *Service) Wake() {
	s.init()
	select {
	case s.reloadCh <- struct{}{}:
	default:
	}
}

// channelLoop drains ch until stop ends; ctx is the service's own, which interrupts a send.
func (s *Service) channelLoop(ctx, stop context.Context, ch Resolved) {
	wake := s.waker(ch.ID)
	for {
		next, err := s.drain(ctx, stop, ch)
		if err != nil && ctx.Err() == nil {
			s.Log.Error("notify: delivering", "channel", ch.Name, "err", err)
		}
		wait := 30 * time.Second
		if !next.IsZero() {
			wait = max(next.Sub(s.Clock.Now()), 0)
		}
		select {
		case <-stop.Done():
			return
		case <-s.Clock.After(wait):
		case <-wake:
		}
	}
}

// Flush waits until no delivery that is due before the deadline is pending, or timeout passes, or
// ctx ends, for a clean stop (FR-029). A delivery backing off beyond the deadline cannot be sent in
// time, so it does not keep the stop waiting.
func (s *Service) Flush(ctx context.Context, timeout time.Duration) {
	deadline := s.Clock.Now().Add(timeout)
	for s.Clock.Now().Before(deadline) {
		var n int
		_ = s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries d JOIN channels c ON c.id = d.channel_id
			WHERE d.state = 'pending' AND c.enabled = 1 AND d.next_at <= ?`, db.FormatTime(deadline)).Scan(&n)
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Clock.After(100 * time.Millisecond):
		}
	}
}

// Status returns a channel's delivery health.
func (s *Service) Status(ctx context.Context, id int64) ChannelStatus {
	s.init()
	s.mu.Lock()
	var st ChannelStatus
	if cur := s.statuses[id]; cur != nil {
		st = *cur
	}
	s.mu.Unlock()
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE channel_id = ? AND state = 'pending'`, id).Scan(&st.Pending)
	_ = s.DB.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM deliveries WHERE channel_id = ? AND state = 'held'`, id).Scan(&st.Held)
	return st
}

// Deliveries lists recent deliveries, newest first; state "" lists all.
func (s *Service) Deliveries(ctx context.Context, state string, limit int) ([]Delivery, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+deliveryColumns+` FROM deliveries d JOIN channels c ON c.id = d.channel_id
		WHERE ? = '' OR d.state = ? ORDER BY d.id DESC LIMIT ?`, state, state, limit)
	if err != nil {
		return nil, fmt.Errorf("notify: deliveries: %w", err)
	}
	return scanDeliveries(rows)
}

// ForIncident lists the deliveries of one incident, oldest first, so its page can say which
// channel each notice went to and whether it arrived.
func (s *Service) ForIncident(ctx context.Context, incidentID int64) ([]Delivery, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT `+deliveryColumns+` FROM deliveries d JOIN channels c ON c.id = d.channel_id
		WHERE d.incident_id = ? ORDER BY d.id`, incidentID)
	if err != nil {
		return nil, fmt.Errorf("notify: deliveries of incident %d: %w", incidentID, err)
	}
	return scanDeliveries(rows)
}

const deliveryColumns = `d.id, c.name, c.kind, d.incident_id, d.event, d.state, d.attempts, d.last_error, d.created_at, d.sent_at`

func scanDeliveries(rows *sql.Rows) ([]Delivery, error) {
	defer func() { _ = rows.Close() }()
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		var inc sql.NullInt64
		var created string
		var sent sql.NullString
		if err := rows.Scan(&d.ID, &d.Channel, &d.Kind, &inc, &d.Event, &d.State, &d.Attempts, &d.LastError, &created, &sent); err != nil {
			return nil, err
		}
		if inc.Valid {
			d.IncidentID = &inc.Int64
		}
		d.CreatedAt, _ = db.ParseTime(created)
		if sent.Valid {
			t, _ := db.ParseTime(sent.String)
			d.SentAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Test sends a test message to a channel now and returns the outcome (contract
// /channels/{id}/test). It bypasses the queue, so it works even when the channel is backed up.
func (s *Service) Test(ctx context.Context, id int64) error {
	s.init()
	ch, err := s.Store.Resolve(ctx, id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return s.send(ctx, ch, &Delivery{Event: "test", payload: payload{Event: "test", At: s.Clock.Now()}})
}
