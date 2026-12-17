// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/plans"
)

// Spec 114, FR-006: a plan decided in Telegram.

// checksAPI answers a plan's calls over checks kept by path: a reading, or a write that raises the
// version. fail makes a check's write refused with a message.
type checksAPI struct {
	mu      sync.Mutex
	objects map[string]map[string]any
	fail    map[string]string
	reauth  bool
	writes  []string
}

func (c *checksAPI) Allows(role, method, _ string) bool {
	return role == "admin" || role == "operator" || method == http.MethodGet
}

func (c *checksAPI) Reauth(string, string) bool { return c.reauth }

func (c *checksAPI) Call(_ context.Context, _ plans.Person, _, method, path string, _ url.Values, body any, _ string) (int, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	o, ok := c.objects[path]
	switch {
	case !ok:
		return http.StatusNotFound, []byte(`{"code":"not_found"}`), nil
	case method == http.MethodGet:
		raw, _ := json.Marshal(o)
		return http.StatusOK, raw, nil
	case c.fail[path] != "":
		raw, _ := json.Marshal(map[string]string{"code": "invalid_input", "message": c.fail[path]})
		return http.StatusUnprocessableEntity, raw, nil
	}
	raw, _ := json.Marshal(body)
	var b map[string]any
	_ = json.Unmarshal(raw, &b)
	for k, v := range b {
		o[k] = v
	}
	o["version"] = o["version"].(float64) + 1
	c.writes = append(c.writes, path)
	return http.StatusOK, nil, nil
}

func (c *checksAPI) written() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.writes...)
}

// planMoves is what the API does with a plan's events: it edits the message.
type planMoves struct{ s *Service }

func (m planMoves) Item(id int64, _ plans.Item) { m.s.PlanMoved(ctx, id) }
func (m planMoves) Done(pl plans.Plan)          { m.s.PlanMoved(ctx, pl.ID) }

type planFixture struct {
	s        *Service
	bot      *fakeBot
	clk      *clock.Fake
	api      *checksAPI
	ana, bia int64
	mu       sync.Mutex
	decided  []string
	lastMsg  int64
}

// newPlanFixture is ana (operator, Telegram 777, conversation 1) and bia (operator, Telegram
// 888), checks web1/ping… at an interval of 30, and plans that edit their messages as they go.
func newPlanFixture(t *testing.T, checks int) *planFixture {
	t.Helper()
	s, bot, clk := linkService(t)
	f := &planFixture{s: s, bot: bot, clk: clk, api: &checksAPI{objects: map[string]map[string]any{}, fail: map[string]string{}}}
	f.ana = addUser(t, s, "ana", "operator", "", false)
	f.bia = addUser(t, s, "bia", "operator", "", false)
	link(t, s, f.ana, 777, "ana_tg")
	link(t, s, f.bia, 888, "bia_tg")
	f.exec(t, `INSERT INTO conversations (id, user_id, title, agent, created_at, updated_at) VALUES (1, ?, 't', 'Epibot', 'x', 'x'),
		(2, ?, 't', 'Epibot', 'x', 'x')`, f.ana, f.bia)
	for i := 1; i <= checks; i++ {
		f.api.objects["/checks/"+strconv.Itoa(i)] = map[string]any{"id": float64(i), "name": fmt.Sprintf("web%d/ping", i), "interval_s": 30.0, "version": 1.0}
	}
	f.attach(s)
	return f
}

// attach gives s the plans, as the server does at start.
func (f *planFixture) attach(s *Service) {
	s.Plans = plans.New(s.DB, f.clk, f.api, planMoves{s})
	s.PlanDecided = func(_ context.Context, p plans.Person, _ plans.Plan, approved bool, unticked int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.decided = append(f.decided, fmt.Sprintf("%s %v %d", p.Name, approved, unticked))
	}
	s.init()
}

func (f *planFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if err := f.s.DB.Write(ctx, func(tx *sql.Tx) error { _, err := tx.ExecContext(ctx, q, args...); return err }); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (f *planFixture) person(id int64) plans.Person {
	name := map[int64]string{f.ana: "ana", f.bia: "bia"}[id]
	return plans.Person{ID: id, Name: name, Role: "operator"}
}

// plan is a plan of ana's to set the interval of checks 1…n to 60.
func (f *planFixture) plan(t *testing.T, n int) plans.Plan {
	t.Helper()
	items := make([]map[string]any, n)
	for i := range items {
		items[i] = map[string]any{"id": i + 1}
	}
	pl, err := f.s.Plans.Build(ctx, f.person(f.ana), 1, plans.Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"interval_s": 60},
		Items: items, Agent: "Epibot", Note: "Every check\nevery minute"})
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// sendDue lets two minutes pass and sends what is due.
func (f *planFixture) sendDue(t *testing.T) {
	t.Helper()
	f.clk.Advance(PlanWait)
	if err := f.s.SendWaitingPlans(ctx); err != nil {
		t.Fatal(err)
	}
}

// press is a button pressed by a Telegram account in a chat, on the plan's message: the one kept
// for the plan, or the last one seen once the plan is gone.
func (f *planFixture) press(t *testing.T, s *Service, from, chat int64, data string) string {
	t.Helper()
	var u tgUpdate
	id, _, _, _ := parsePress(data)
	var msgID int64
	f.mu.Lock()
	if err := f.s.DB.Read().QueryRowContext(ctx, `SELECT message_id FROM plan_messages WHERE plan_id = ?`, id).Scan(&msgID); err == nil {
		f.lastMsg = msgID
	}
	msgID = f.lastMsg
	f.mu.Unlock()
	raw := fmt.Sprintf(`{"update_id":9,"callback_query":{"id":"q","from":{"id":%d,"first_name":"Ana"},
		"message":{"message_id":%d,"chat":{"id":%d}},"data":%q}}`, from, msgID, chat, data)
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	before := len(f.answers())
	s.handlePlanPress(ctx, s.bot(testToken), u)
	if got := f.answers(); len(got) > before {
		return got[len(got)-1]
	}
	return ""
}

func (f *planFixture) answers() []string { _, a := sent(f.bot); return a }

// last is the last message sent or edited: its method, text and keyboard.
func (f *planFixture) last(t *testing.T) (string, string, [][]tgButton) {
	t.Helper()
	f.bot.mu.Lock()
	defer f.bot.mu.Unlock()
	n := len(f.bot.texts) - 1
	var calls []string
	for _, c := range f.bot.calls {
		if !strings.HasPrefix(c, "answerCallbackQuery:") {
			calls = append(calls, c)
		}
	}
	var markup struct {
		Keyboard [][]tgButton `json:"inline_keyboard"`
	}
	_ = json.Unmarshal([]byte(f.bot.markups[n]), &markup)
	return calls[n], f.bot.texts[n], markup.Keyboard
}

// labels are a keyboard's texts, a row a string.
func labels(rows [][]tgButton) []string {
	var out []string
	for _, r := range rows {
		var row []string
		for _, b := range r {
			row = append(row, b.Text)
		}
		out = append(out, strings.Join(row, " | "))
	}
	return out
}

func (f *planFixture) sends() int {
	f.bot.mu.Lock()
	defer f.bot.mu.Unlock()
	n := 0
	for _, c := range f.bot.calls {
		if c == "sendMessage" {
			n++
		}
	}
	return n
}

func (f *planFixture) state(t *testing.T, id int64) plans.Plan {
	t.Helper()
	pl, err := f.s.Plans.Get(ctx, f.person(f.ana), id)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// A plan still waiting after two minutes goes once, and only to its owner's own chat: the Telegram
// id the link keeps is that chat. A plan whose owner has no link goes nowhere.
func TestPlanGoesToItsOwnersChatOnce(t *testing.T) {
	f := newPlanFixture(t, 20)
	pl := f.plan(t, 20)
	sends := f.sends()
	f.clk.Advance(time.Minute)
	if err := f.s.SendWaitingPlans(ctx); err != nil || f.sends() != sends {
		t.Fatalf("sent before two minutes: %v", err)
	}
	f.clk.Advance(time.Minute)
	if err := f.s.SendWaitingPlans(ctx); err != nil || f.sends() != sends+1 {
		t.Fatalf("after two minutes: %d sends, %v", f.sends()-sends, err)
	}
	f.bot.mu.Lock()
	chat := f.bot.chats[len(f.bot.chats)-1]
	f.bot.mu.Unlock()
	if chat != "777" {
		t.Errorf("sent to chat %s, want ana's own, 777", chat)
	}
	_, text, kb := f.last(t)
	want := "📋 Update an existing check's settings, keeping its host unchanged.\n20 items · waiting for your answer\n💬 Epibot: Every check every minute\n\n1. web1/ping · Interval: 30 s → 1 min\n"
	if !strings.HasPrefix(text, want) || !strings.Contains(text, "8. web8/ping · Interval: 30 s → 1 min") || strings.Contains(text, "9. web9") {
		t.Errorf("text:\n%s", text)
	}
	got := labels(kb)
	if len(got) != 11 || got[0] != "☑ web1/ping" || got[8] != "1/3 | ›" || got[9] != "Approve 20 | Decline" || got[10] != "Open in Epiak" {
		t.Errorf("keyboard: %q", got)
	}
	if kb[10][0].URL != "https://epiak.example.com/conversations/1" || kb[0][0].CallbackData != fmt.Sprintf("pl:%d:t:1", pl.ID) {
		t.Errorf("buttons: %+v %+v", kb[10][0], kb[0][0])
	}
	if long := pressData(1<<62, pressTick, plans.MaxItems); len(long) > 64 {
		t.Errorf("callback data of %d bytes: %s", len(long), long)
	}
	f.clk.Advance(time.Minute)
	if err := f.s.SendWaitingPlans(ctx); err != nil || f.sends() != sends+1 {
		t.Errorf("sent again: %v", err)
	}

	// bia has unlinked: her plan stays in the conversation.
	if err := f.s.UnlinkTelegram(ctx, f.bia); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Plans.Build(ctx, f.person(f.bia), 2, plans.Ask{Action: "PATCH /checks/{id}", Args: map[string]any{"id": 1, "interval_s": 90}, Agent: "Epibot"}); err != nil {
		t.Fatal(err)
	}
	f.sendDue(t)
	if f.sends() != sends+1 {
		t.Error("a plan went to an owner without a link")
	}
}

// Anyone but the owner, through the account the owner linked, changes nothing; nor does the owner
// once disabled or demoted, read again at the press.
func TestPlanPressedByAnotherOrAWeakerAccount(t *testing.T) {
	f := newPlanFixture(t, 3)
	pl := f.plan(t, 3)
	f.sendDue(t)
	approve := pressData(pl.ID, pressApprove)
	for _, c := range []struct {
		name     string
		from     int64
		chat     int64
		change   string
		toast    string
		undoWith string
	}{
		{"bia, linked, in ana's chat", 888, 777, "", "Only the person who asked can decide this request.", ""},
		{"bia, in her own chat", 888, 888, "", "Only the person who asked can decide this request.", ""},
		{"an account never linked", 999, 777, "", "Only the person who asked can decide this request.", ""},
		{"ana, disabled", 777, 777, `UPDATE users SET disabled = 1 WHERE username = 'ana'`, "Only an active operator or administrator account decides requests.",
			`UPDATE users SET disabled = 0 WHERE username = 'ana'`},
		{"ana, a viewer now", 777, 777, `UPDATE users SET role = 'viewer' WHERE username = 'ana'`, "Only an active operator or administrator account decides requests.",
			`UPDATE users SET role = 'operator' WHERE username = 'ana'`},
	} {
		if c.change != "" {
			f.exec(t, c.change)
		}
		if got := f.press(t, f.s, c.from, c.chat, approve); got != c.toast {
			t.Errorf("%s: toast %q", c.name, got)
		}
		if f.press(t, f.s, c.from, c.chat, pressData(pl.ID, pressTick, 1)); f.state(t, pl.ID).State != plans.Waiting {
			t.Fatalf("%s decided the plan", c.name)
		}
		if c.undoWith != "" {
			f.exec(t, c.undoWith)
		}
	}
	var unticked string
	_ = f.s.DB.Read().QueryRowContext(ctx, `SELECT unticked FROM plan_messages WHERE plan_id = ?`, pl.ID).Scan(&unticked)
	if unticked != "[]" || len(f.api.written()) != 0 || len(f.decided) != 0 {
		t.Errorf("unticked %s, writes %v, decisions %v", unticked, f.api.written(), f.decided)
	}
}

// Ticks are kept by the server across pages; Approve runs what is ticked, with the two unticked
// left, and the message ends with the counts.
func TestPlanPagesTicksAndApproval(t *testing.T) {
	f := newPlanFixture(t, 20)
	pl := f.plan(t, 20)
	f.sendDue(t)
	if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressTick, 2)); got != "web2/ping is left out." {
		t.Errorf("untick: %q", got)
	}
	if _, _, kb := f.last(t); labels(kb)[1] != "☐ web2/ping" || labels(kb)[9] != "Approve 19 | Decline" {
		t.Errorf("after unticking 2: %q", labels(kb))
	}
	f.press(t, f.s, 777, 777, pressData(pl.ID, pressPage, 2))
	_, text, kb := f.last(t)
	if got := labels(kb); got[0] != "☑ web9/ping" || got[8] != "‹ | 2/3 | ›" || !strings.Contains(text, "\n9. web9/ping · Interval: 30 s → 1 min") || strings.Contains(text, "\n1. web1") {
		t.Errorf("page 2: %q\n%s", got, text)
	}
	f.press(t, f.s, 777, 777, pressData(pl.ID, pressTick, 12))
	if _, _, kb := f.last(t); labels(kb)[3] != "☐ web12/ping" || labels(kb)[9] != "Approve 18 | Decline" {
		t.Errorf("unticking 12 shows its page: %q", labels(kb))
	}
	f.press(t, f.s, 777, 777, pressData(pl.ID, pressPage, 3))
	if _, _, kb := f.last(t); labels(kb)[0] != "☑ web17/ping" || labels(kb)[4] != "‹ | 3/3" {
		t.Errorf("page 3: %q", labels(kb))
	}
	f.press(t, f.s, 777, 777, pressData(pl.ID, pressPage, 1))
	if _, _, kb := f.last(t); labels(kb)[1] != "☐ web2/ping" {
		t.Errorf("back on page 1, the tick was lost: %q", labels(kb))
	}
	if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressApprove)); got != "Approved. Epiak has started." {
		t.Errorf("approve: %q", got)
	}
	f.s.Plans.Wait()
	got := f.state(t, pl.ID)
	if got.State != plans.Done || got.Items[1].State != plans.Left || got.Items[11].State != plans.Left || len(f.api.written()) != 18 || got.DecidedIn != plans.Telegram {
		t.Errorf("plan %s in %s, items 2 and 12 %s %s, %d writes", got.State, got.DecidedIn, got.Items[1].State, got.Items[11].State, len(f.api.written()))
	}
	if len(f.decided) != 1 || f.decided[0] != "ana true 2" {
		t.Errorf("what follows a decision: %v", f.decided)
	}
	_, text, kb = f.last(t)
	if !strings.Contains(text, "\nana approved it in Telegram.\n✅ Finished · 18 done · 2 left out") || len(kb) != 0 {
		t.Errorf("the end:\n%s\n%q", text, labels(kb))
	}
	// The clock stood still: one edit at most showed the run under way.
	f.bot.mu.Lock()
	running := 0
	for _, x := range f.bot.texts {
		if strings.Contains(x, "Running ·") {
			running++
		}
	}
	f.bot.mu.Unlock()
	if running > 1 {
		t.Errorf("%d edits within %v", running, planEditGap)
	}
}

// A plan only the interface may approve has Decline and Open in Epiak alone, and an approval
// pressed anyway is refused; declining works.
func TestPlanApprovedOnlyInEpiak(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(f *planFixture, t *testing.T, id int64)
	}{
		{"risk alone", func(f *planFixture, t *testing.T, id int64) {
			f.exec(t, `UPDATE plans SET risk = 'alone' WHERE id = ?`, id)
		}},
		{"a secret", func(f *planFixture, t *testing.T, id int64) {
			f.exec(t, `UPDATE plans SET secrets = '[{"field":"password","needed":true}]' WHERE id = ?`, id)
		}},
		{"re-authentication", func(f *planFixture, _ *testing.T, _ int64) { f.api.reauth = true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newPlanFixture(t, 3)
			pl := f.plan(t, 3)
			c.set(f, t, pl.ID)
			f.sendDue(t)
			_, text, kb := f.last(t)
			if got := labels(kb); len(got) != 2 || got[0] != "Decline" || got[1] != "Open in Epiak" || !strings.Contains(text, "can be approved only in Epiak") {
				t.Errorf("keyboard %q\n%s", got, text)
			}
			if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressApprove)); got != "Approve this request in Epiak." {
				t.Errorf("approval pressed anyway: %q", got)
			}
			if f.state(t, pl.ID).State != plans.Waiting || len(f.api.written()) != 0 {
				t.Fatal("approved from Telegram")
			}
			if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressDecline)); got != "Declined. Nothing changed." {
				t.Errorf("decline: %q", got)
			}
			if _, text, kb := f.last(t); !strings.Contains(text, "\nana declined it in Telegram. Nothing changed.") || len(kb) != 0 || f.decided[0] != "ana false 0" {
				t.Errorf("declined:\n%s %v", text, f.decided)
			}
		})
	}
}

// Two presses at the same moment decide once.
func TestPlanTwoPressesAtOnce(t *testing.T) {
	f := newPlanFixture(t, 3)
	pl := f.plan(t, 3)
	f.sendDue(t)
	toasts := make([]string, 2)
	var wg sync.WaitGroup
	for i := range toasts {
		wg.Go(func() { toasts[i] = f.press(t, f.s, 777, 777, pressData(pl.ID, pressApprove)) })
	}
	wg.Wait()
	f.s.Plans.Wait()
	answers := strings.Join(f.answers(), "|")
	if strings.Count(answers, "Approved. Epiak has started.") != 1 || strings.Count(answers, "This request was already decided.") != 1 {
		t.Errorf("toasts: %s", answers)
	}
	if len(f.decided) != 1 || len(f.api.written()) != 3 {
		t.Errorf("decisions %v, writes %v", f.decided, f.api.written())
	}
}

// Decided in the interface while the message is open: the message says so and follows the run,
// with the failure in Epiak's words; a press there is told and loses its buttons.
func TestPlanDecidedInEpiakWhileOpen(t *testing.T) {
	f := newPlanFixture(t, 3)
	f.api.fail["/checks/3"] = "The interval is too short."
	pl := f.plan(t, 3)
	f.sendDue(t)
	if err := f.s.Plans.Decide(ctx, f.person(f.ana), plans.Interface, pl.ID, plans.Decision{Approve: true}); err != nil {
		t.Fatal(err)
	}
	f.s.PlanMoved(ctx, pl.ID) // what the API does after a decision
	f.s.Plans.Wait()
	_, text, kb := f.last(t)
	if !strings.Contains(text, "\nana approved it in Epiak.\n✅ Finished · 2 done · 1 failed\n\nNot done:\n3. web3/ping · Epiak refused it: The interval is too short.") || len(kb) != 0 {
		t.Errorf("decided in Epiak:\n%s", text)
	}
	if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressApprove)); got != "This request was already decided." {
		t.Errorf("a press after: %q", got)
	}
	if method, _, kb := f.last(t); method != "editMessageText" || len(kb) != 0 || len(f.decided) != 0 {
		t.Errorf("after the press: %s %q %v", method, labels(kb), f.decided)
	}
}

// A name is shown as it is, on one line and cut: no parse mode reads markup in it, and the message
// stays within Telegram's limits however long the names and the note.
func TestPlanNamesWithMarkupAndLength(t *testing.T) {
	f := newPlanFixture(t, 8)
	pl := f.plan(t, 8)
	f.exec(t, `UPDATE plan_items SET name = ? WHERE plan_id = ? AND n = 1`, "<b>web*1_</b> [x](http://e)\nsecond line", pl.ID)
	f.exec(t, `UPDATE plan_items SET name = ? WHERE plan_id = ? AND n > 1`, strings.Repeat("🧪 nome-muito-longo ", 400), pl.ID)
	f.exec(t, `UPDATE plans SET note = ? WHERE id = ?`, strings.Repeat("&lt;note> ", 2000), pl.ID)
	f.sendDue(t)
	f.bot.mu.Lock()
	body := f.bot.bodies[len(f.bot.bodies)-1]
	f.bot.mu.Unlock()
	if _, ok := body["parse_mode"]; ok {
		t.Errorf("parse mode %v", body["parse_mode"])
	}
	_, text, kb := f.last(t)
	if !strings.Contains(text, "\n1. <b>web*1_</b> [x](http://e) second line · Interval: 30 s → 1 min\n") {
		t.Errorf("the name as it is:\n%s", text)
	}
	if n := len(utf16.Encode([]rune(text))); n > maxText {
		t.Errorf("%d UTF-16 units", n)
	}
	for _, l := range strings.Split(text, "\n") {
		if utf8.RuneCountInString(l) > 320 {
			t.Errorf("a line of %d characters", utf8.RuneCountInString(l))
		}
	}
	if kb[0][0].Text != "☑ <b>web*1_</b> [x](http://e) second line" || utf8.RuneCountInString(kb[1][0].Text) > 42 {
		t.Errorf("buttons %q", labels(kb))
	}
}

// A restart between the message and the press: the ticks are in the database, and the press is
// answered by the new process.
func TestPlanRestartBetweenMessageAndPress(t *testing.T) {
	f := newPlanFixture(t, 3)
	pl := f.plan(t, 3)
	f.sendDue(t)
	f.press(t, f.s, 777, 777, pressData(pl.ID, pressTick, 1))
	again := &Service{Store: f.s.Store, DB: f.s.DB, Clock: f.clk, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Renderer: f.s.Renderer, TelegramAPI: f.s.TelegramAPI}
	f.attach(again)
	t.Cleanup(again.Plans.Wait)
	if got := f.press(t, again, 777, 777, pressData(pl.ID, pressApprove)); got != "Approved. Epiak has started." {
		t.Fatalf("after the restart: %q", got)
	}
	again.Plans.Wait()
	if got := f.state(t, pl.ID); got.Items[0].State != plans.Left || got.State != plans.Done || len(f.api.written()) != 2 {
		t.Errorf("plan %s, first item %s, writes %v", got.State, got.Items[0].State, f.api.written())
	}
}

// A press on an old message says what became of the plan and takes the buttons away.
func TestPlanPressOnAnOldMessage(t *testing.T) {
	f := newPlanFixture(t, 3)
	pl := f.plan(t, 3)
	f.sendDue(t)
	f.clk.Advance(plans.ConversationLife)
	if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressTick, 1)); got != "This request expired. Nothing changed." {
		t.Errorf("expired: %q", got)
	}
	if _, text, kb := f.last(t); !strings.Contains(text, "\nNobody answered in time and the request expired. Nothing changed.") || len(kb) != 0 {
		t.Errorf("expired:\n%s", text)
	}
	f.exec(t, `DELETE FROM plans WHERE id = ?`, pl.ID)
	if got := f.press(t, f.s, 777, 777, pressData(pl.ID, pressDecline)); got != "This request no longer exists in Epiak." {
		t.Errorf("gone: %q", got)
	}
	if method, _, kb := f.last(t); method != "editMessageReplyMarkup" || len(kb) != 0 {
		t.Errorf("gone: %s %q", method, labels(kb))
	}
}

// In a group anyone can send made-up data with a button of any message of the bot: it never takes
// that message's buttons away.
func TestPlanPressInAGroupTouchesNothing(t *testing.T) {
	f := newPlanFixture(t, 1)
	f.plan(t, 1)
	f.sendDue(t)
	method, text, _ := f.last(t)
	if got := f.press(t, f.s, 999, -100, "pl:0:d"); got != "This request no longer exists in Epiak." {
		t.Errorf("answered %q", got)
	}
	if m, tx, _ := f.last(t); m != method || tx != text {
		t.Errorf("the group's message was edited: %s", m)
	}
}

// A line says what changes by the name a person reads, a duration as one, labels one by one, and a
// text too long for a line by its name alone.
func TestChangesOfAnItemInALine(t *testing.T) {
	msg := func(code string, _ map[string]any) string { return strings.TrimPrefix(code, "notify_plan_") }
	for want, changes := range map[string][]plans.Change{
		"Intervalo: 30 s → 5 min":      {{Field: "interval_s", Before: 30.0, After: 300.0}},
		"Rótulos +tier=core −env=prod": {{Field: "labels", Before: map[string]any{"env": "prod", "role": "web"}, After: map[string]any{"role": "web", "tier": "core"}}},
		"Correção, Título: a → b":      {{Field: "fields.fix", Before: "x", After: strings.Repeat("restarted it ", 20)}, {Field: "title", Before: "a", After: "b"}},
		"Ativo: yes → no":              {{Field: "enabled", Before: true, After: false}},
	} {
		if got := changesLine(msg, "pt-BR", changes); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// A plan of the learning mode has no owner (spec 115): each linked operator gets it in their own chat,
// without a sound, ticks their own copy, and the first to decide decides for both.
func TestAPlanOfNobodyGoesToEveryOperator(t *testing.T) {
	f := newPlanFixture(t, 0)
	viewer := addUser(t, f.s, "vic", "viewer", "", false)
	link(t, f.s, viewer, 999, "vic_tg")
	pl, err := f.s.Plans.ProposeArchive(ctx, "Epibot", []plans.Stale{{ID: 1, Version: 1, Title: "old1 disk"}, {ID: 2, Version: 1, Title: "old2 disk"}})
	if err != nil {
		t.Fatal(err)
	}
	f.sendDue(t)
	f.sendDue(t) // once each
	msgs, err := f.s.planMessages(ctx, pl.ID, "")
	if err != nil || len(msgs) != 2 || msgs[0].chat != "777" || msgs[1].chat != "888" || msgs[0].person.ID != f.ana {
		t.Fatalf("messages: %+v %v", msgs, err)
	}
	_, text, _ := f.last(t)
	if !strings.Contains(text, "weekly study") || !strings.Contains(text, "old2 disk") {
		t.Errorf("text: %s", text)
	}
	if got := f.press(t, f.s, 999, 999, pressData(pl.ID, pressApprove)); !strings.Contains(got, "Only") {
		t.Errorf("a viewer's press: %q", got)
	}
	f.press(t, f.s, f.chatOf(f.bia), 888, pressData(pl.ID, pressTick, 2))
	if msgs, _ = f.s.planMessages(ctx, pl.ID, ""); len(msgs[0].unticked) != 0 || len(msgs[1].unticked) != 1 {
		t.Errorf("a tick is of one chat: %+v", msgs)
	}
	f.press(t, f.s, 888, 888, pressData(pl.ID, pressApprove))
	f.s.Plans.Wait()
	got, err := f.s.Plans.Get(ctx, f.person(f.ana), pl.ID)
	if err != nil || got.DecidedBy != "bia" || got.Items[1].State != plans.Left {
		t.Errorf("decided: %+v %v", got, err)
	}
	if a := f.press(t, f.s, 777, 777, pressData(pl.ID, pressDecline)); !strings.Contains(a, "already") {
		t.Errorf("the second to decide: %q", a)
	}
}

func (f *planFixture) chatOf(id int64) int64 { return map[int64]int64{f.ana: 777, f.bia: 888}[id] }

// The week's study in a message: what it wrote, some of it, and that cards follow; nothing when it
// did nothing.
func TestStudySummary(t *testing.T) {
	f := newPlanFixture(t, 0)
	linked, _ := sent(f.bot)
	if err := f.s.SendStudySummary(ctx, StudySummary{Agent: "Epibot"}); err != nil {
		t.Fatal(err)
	}
	if msgs, _ := sent(f.bot); len(msgs) != len(linked) {
		t.Fatalf("sent for nothing: %v", msgs)
	}
	err := f.s.SendStudySummary(ctx, StudySummary{Agent: "Epibot", Added: 7, Changed: 1, Proposals: 2,
		Learned: []string{"one", "two", "three", "four", "five", "six"}})
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ := sent(f.bot)
	msgs = msgs[len(linked):]
	if len(msgs) != 2 {
		t.Fatalf("%d messages", len(msgs))
	}
	for _, want := range []string{"Epibot studied", "7 new notes · 1 note updated", "• five", "2 proposals"} {
		if !strings.Contains(msgs[0], want) {
			t.Errorf("no %q in %s", want, msgs[0])
		}
	}
	if strings.Contains(msgs[0], "six") {
		t.Error("more notes than it quotes")
	}
}
