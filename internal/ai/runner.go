// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// The queue's shape (research R4, FR-010).
const (
	workers  = 2
	maxQueue = 50
)

// Call is one model call to make.
type Call struct {
	Feature    string
	Trigger    string // "auto", or the username who asked
	IncidentID int64
	EntryID    int64
	// User builds the user message when the call starts, from the feature's settings then.
	User func(ctx context.Context, f Feature) (string, error)
	// Provider, when set, is used instead of the saved one (the Test of an unsaved form); a nil
	// Key in it uses the saved key.
	Provider *ProviderInput
	// System and Schema, when set, replace the feature's instructions and structured-output schema:
	// an agent plugin asks the model in its own words (spec 109). Epiak adds its sentence about
	// fenced text to System; a plugin's schema never makes the provider's refusal of structured
	// output stick for the other features.
	System string
	Schema json.RawMessage
	// Check, when set, says why an answer cannot be read; the call then asks once more, with the
	// answer and the reason (spec 090, FR-007). The answer given to Done is the last one.
	Check func(text string) error
	// Done receives an automatic call's answer; Failed its failure. Either may be nil.
	Done   func(ctx context.Context, a Answer)
	Failed func(ctx context.Context, err error)
}

// Result is a call's end, for calls a person waits for.
type Result struct {
	Answer Answer
	Model  string
	Err    error
}

type job struct {
	ctx    context.Context // the caller's of Do, nil for an automatic call: a call nobody waits for is not made
	call   Call
	person bool
	capped bool // a person's job made for an agent's plan: the monthly cap stops it
	result chan Result
}

type forAgentKey struct{}

// ForAgent marks a context as an agent's plan making the call: the monthly cap applies to it, card
// or no card, though a person's own call goes past the cap (spec 015, spec 109).
func ForAgent(ctx context.Context) context.Context {
	return context.WithValue(ctx, forAgentKey{}, true)
}

// Runner runs every model call: at most two at a time, people first, a bounded queue, one record
// per call.
type Runner struct {
	Store    *Store
	Client   *Client
	DB       *db.DB
	Clock    clock.Clock
	Log      *slog.Logger
	Language func(ctx context.Context) string // the installation's language
	Audit    *audit.Log                       // nil: the cap's notices are not recorded

	once     sync.Once
	mu       sync.Mutex
	queue    []*job
	wake     chan struct{}
	inFlight int
	maxSeen  int
	plain    map[string]bool // address and model of providers that refused structured output
}

func plainKey(base, model string) string { return base + " " + model }

// Structured says whether calls to base with model ask for structured output: yes, until that
// provider refused it once (FR-006). The preview asks it too, so it shows what would be sent.
func (r *Runner) Structured(base, model string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.plain[plainKey(base, model)]
}

func (r *Runner) refusedStructured(base, model string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plain == nil {
		r.plain = map[string]bool{}
	}
	r.plain[plainKey(base, model)] = true
}

// refusesSchema says whether an error is a provider refusing the request's shape: a 4xx that is not
// about the key, the address or the rate.
func refusesSchema(err error) bool {
	var ce *CallError
	return errors.As(err, &ce) && ce.Reason == "http_4xx"
}

func (r *Runner) init() {
	r.once.Do(func() { r.wake = make(chan struct{}, workers) })
}

// Run starts the workers until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	r.init()
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.work(ctx)
		}()
	}
	wg.Wait()
}

func (r *Runner) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Submit queues an automatic call; when the queue is full, its oldest automatic call is skipped.
func (r *Runner) Submit(c Call) {
	r.init()
	if c.Trigger == "" {
		c.Trigger = "auto"
	}
	r.mu.Lock()
	var dropped *job
	if len(r.queue) >= maxQueue {
		for i, j := range r.queue {
			if !j.person {
				dropped = j
				r.queue = append(r.queue[:i], r.queue[i+1:]...)
				break
			}
		}
	}
	if len(r.queue) < maxQueue {
		r.queue = append(r.queue, &job{call: c})
	} else {
		dropped = &job{call: c} // a queue full of people's calls: this one waits for nothing
	}
	r.mu.Unlock()
	if dropped != nil {
		r.skip(context.Background(), dropped, "queue_full")
	}
	r.signal()
}

// Do runs a call a person asked for, ahead of the automatic ones, and waits for it.
func (r *Runner) Do(ctx context.Context, c Call) Result {
	r.init()
	j := &job{ctx: ctx, call: c, person: true, capped: ctx.Value(forAgentKey{}) != nil, result: make(chan Result, 1)}
	r.mu.Lock()
	at := 0
	for at < len(r.queue) && r.queue[at].person {
		at++
	}
	r.queue = append(r.queue[:at], append([]*job{j}, r.queue[at:]...)...)
	r.mu.Unlock()
	r.signal()
	select {
	case res := <-j.result:
		return res
	case <-ctx.Done():
		return Result{Err: ctx.Err()}
	}
}

// Drop skips every queued call, when the provider is removed.
func (r *Runner) Drop(reason string) {
	r.mu.Lock()
	q := r.queue
	r.queue = nil
	r.mu.Unlock()
	for _, j := range q {
		r.skip(context.Background(), j, reason)
	}
}

// MaxInFlight is the most calls that ran at once, for tests and the benchmark.
func (r *Runner) MaxInFlight() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.maxSeen
}

// Queued is how many calls wait.
func (r *Runner) Queued() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queue)
}

func (r *Runner) next() *job {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queue) == 0 {
		return nil
	}
	j := r.queue[0]
	r.queue = r.queue[1:]
	r.inFlight++
	r.maxSeen = max(r.maxSeen, r.inFlight)
	return j
}

func (r *Runner) work(ctx context.Context) {
	for {
		for j := r.next(); j != nil; j = r.next() {
			r.run(ctx, j)
			r.mu.Lock()
			r.inFlight--
			r.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
	}
}

func (r *Runner) run(ctx context.Context, j *job) {
	c := j.call
	if j.ctx != nil { // whoever waited has gone (a step's bound, a closed dialog): nothing is asked, or what is asked is cut short
		if err := j.ctx.Err(); err != nil {
			j.result <- Result{Err: err}
			return
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(j.ctx, cancel)()
	}
	if (!j.person || j.capped) && r.Store.CapReachedNow(ctx) {
		// Past the monthly cap the automatic features and an agent's plan stop; what a person asks for
		// goes on (spec 015).
		r.skip(ctx, j, ReasonCapReached)
		if c.Failed != nil {
			c.Failed(ctx, &CallError{Reason: ReasonCapReached})
		}
		return
	}
	res := r.call(ctx, c, j.person && !j.capped)
	r.announceCap(ctx)
	switch {
	case j.result != nil:
		j.result <- res
	case res.Err != nil && c.Failed != nil:
		c.Failed(ctx, res.Err)
	case res.Err == nil && c.Done != nil:
		c.Done(ctx, res.Answer)
	}
}

// call makes one call and records it. A feature switched off meanwhile, or a provider removed,
// ends an automatic call without a record: nothing was asked of any model.
func (r *Runner) call(ctx context.Context, c Call, person bool) Result {
	p, key, err := r.provider(ctx, c)
	if err != nil {
		return Result{Err: err}
	}
	f := Feature{Feature: c.Feature, Enabled: true}
	if c.Feature != Test {
		if f, err = r.Store.Feature(ctx, c.Feature); err != nil {
			return Result{Err: err}
		}
		if !f.Enabled {
			return Result{Err: ErrFeatureOff}
		}
	}
	model := ModelFor(p, f)
	user := TestUser
	if c.User != nil {
		if user, err = c.User(ctx, f); err != nil {
			return Result{Err: err}
		}
	}
	lang := "en"
	if r.Language != nil {
		lang = r.Language(ctx)
	}
	schema := Schema(c.Feature)
	if len(c.Schema) > 0 {
		var custom map[string]any
		if json.Unmarshal(c.Schema, &custom) == nil {
			schema = custom
		}
	}
	structured := schema != nil && r.Structured(p.BaseURL, model)
	body := BodyWith(c.Feature, model, lang, c.System, user, schema, structured)
	// Another request of the same call stays within the monthly cap, as the first did: an
	// automatic call that reached it sends no fallback and no second try (review of spec 090,
	// finding 3). What a person asks for goes on, as it does past the cap.
	another := func() bool { return person || !r.Store.CapReachedNow(ctx) }
	a, err := r.Client.Complete(ctx, p.BaseURL, key, body)
	r.record(ctx, c, model, a, err)
	if err != nil && structured && refusesSchema(err) && another() {
		// A server that may not take response_format: the same request without it. Only when that
		// one is answered was response_format the cause, and it is left out from now on (FR-006);
		// a 400 for anything else (too long, a filter) fails again and changes nothing (review of
		// spec 090, finding 2).
		plain := BodyWith(c.Feature, model, lang, c.System, user, schema, false)
		b, err2 := r.Client.Complete(ctx, p.BaseURL, key, plain)
		r.record(ctx, c, model, b, err2)
		if err2 == nil {
			if len(c.Schema) == 0 {
				r.refusedStructured(p.BaseURL, model)
			}
			body, a, err = plain, b, nil
		}
	}
	if err == nil && c.Check != nil {
		if problem := c.Check(a.Text); problem != nil && another() {
			// Once more, in the same conversation; both calls are recorded and count (FR-007).
			again, err2 := r.Client.Complete(ctx, p.BaseURL, key, RetryBody(body, a.Text, problem.Error()))
			r.record(ctx, c, model, again, err2)
			if err2 == nil {
				again.TokensIn += a.TokensIn
				again.TokensOut += a.TokensOut
				again.Duration += a.Duration
				a = again
			}
		}
	}
	return Result{Answer: a, Model: model, Err: err}
}

// announceCap records, once a month for each level, that use reached 80% or all of the cap. Epiak's
// own notices are incidents of an object that is up or down; a cap that stays reached for the rest
// of the month is neither, so it is the audit log and Settings › AI (spec 015, research).
func (r *Runner) announceCap(ctx context.Context) {
	level, st, err := r.Store.CapCrossed(context.WithoutCancel(ctx))
	if err != nil {
		if r.Log != nil {
			r.Log.Error("checking the AI cap failed", "err", err)
		}
		return
	}
	if level == 0 {
		return
	}
	action := "ai.cap.warning"
	if level >= 100 {
		action = "ai.cap.reached"
	}
	if r.Log != nil {
		r.Log.Warn("AI token cap", "level", level, "used", st.Used, "cap", st.MonthlyTokens, "month", st.Month)
	}
	if r.Audit != nil {
		_ = r.Audit.Record(context.WithoutCancel(ctx), audit.Entry{ActorKind: audit.ActorSystem, ActorName: "epiak", Action: action,
			Object: "ai:cap", Detail: map[string]any{"month": st.Month, "used": st.Used, "cap": st.MonthlyTokens, "percent": st.Percent}})
	}
}

func (r *Runner) provider(ctx context.Context, c Call) (Provider, string, error) {
	if in := c.Provider; in != nil {
		p := Provider{Kind: in.Kind, BaseURL: in.BaseURL, Model: in.Model}
		if in.Key != nil {
			return p, *in.Key, nil
		}
		saved, err := r.Store.Get(ctx)
		if errors.Is(err, ErrNoProvider) {
			return p, "", nil
		}
		if err != nil || !saved.KeySet {
			return p, "", err
		}
		if !secrets.SameEndpoint(saved.BaseURL, in.BaseURL) { // as when saving: the key goes only where it was given for
			return p, "", fieldErr("key", "new_address_needs_key", nil)
		}
		key, err := r.Store.Key(ctx)
		return p, key, err
	}
	p, err := r.Store.Get(ctx)
	if err != nil {
		return Provider{}, "", err
	}
	key, err := r.Store.Key(ctx)
	return p, key, err
}

func (r *Runner) skip(ctx context.Context, j *job, reason string) {
	r.write(ctx, j.call, "", 0, 0, 0, "skipped", reason)
	if j.result != nil {
		j.result <- Result{Err: &CallError{Reason: reason}}
	}
}

func (r *Runner) record(ctx context.Context, c Call, model string, a Answer, err error) {
	outcome, reason := "done", ""
	if err != nil {
		outcome, reason = "failed", "network"
		var ce *CallError
		if errors.As(err, &ce) {
			reason = ce.Reason
		}
		if r.Log != nil {
			r.Log.Warn("AI call failed", "feature", c.Feature, "model", model, "err", err)
		}
	}
	r.write(ctx, c, model, a.TokensIn, a.TokensOut, a.Duration, outcome, reason)
}

func (r *Runner) write(ctx context.Context, c Call, model string, in, out int, d time.Duration, outcome, reason string) {
	nullable := func(v int64) any {
		if v == 0 {
			return nil
		}
		return v
	}
	trigger := c.Trigger
	if trigger == "" {
		trigger = "auto"
	}
	ctx = context.WithoutCancel(ctx) // a call cut short by a shutdown is still recorded
	err := r.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ai_calls (at, feature, model, trigger, incident_id, entry_id, tokens_in, tokens_out,
			duration_ms, outcome, reason) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, db.FormatTime(r.Clock.Now()), c.Feature, model, trigger,
			nullable(c.IncidentID), nullable(c.EntryID), in, out, d.Milliseconds(), outcome, reason)
		return err
	})
	if err != nil && r.Log != nil {
		r.Log.Error("recording an AI call failed", "err", err)
	}
}
