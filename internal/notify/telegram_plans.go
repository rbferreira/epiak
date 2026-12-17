// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/rbferreira/epiak/internal/actions"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/plans"
)

// Spec 114, FR-006: a plan that still waits for its owner after PlanWait is sent to the Telegram
// account they linked (spec 061) and can be decided there. A link is made only by /start in the
// person's own chat with the bot, and Telegram gives a private chat the id of the account: the
// message goes to that chat, never to a group. A plan of the learning mode has no owner and any
// operator decides it (spec 115): it goes, without a sound since it is made at night, to the own chat
// of each who linked an account. The messages are plain text, as every other one
// Epiak sends to Telegram, so a name is shown as it is and nothing in it is markup.

// PlanWait is how long a plan waits in the conversation before it goes to Telegram.
const PlanWait = 2 * time.Minute

const (
	planPage    = 8               // items a page of the message shows
	planEditGap = 3 * time.Second // the least time between two edits of a running plan's message
	maxText     = 4096            // Telegram's limit, in UTF-16 units
)

// planPrefix begins the callback data of a plan's buttons: "pl:<plan>:<press>[:<item or page>]".
// What is ticked is kept in plan_messages, never in the data, which a client can change.
const planPrefix = "pl:"

// What a button of a plan's message does.
const (
	pressTick    = "t"
	pressPage    = "g"
	pressApprove = "a"
	pressDecline = "d"
)

// planMessage is one message of a plan: where it is, what was unticked on it and whose chat that is.
type planMessage struct {
	channelID int64
	chat      string
	messageID int64
	unticked  []int
	person    plans.Person
}

// SendWaitingPlans sends each plan that has waited PlanWait to the linked Telegram account of its
// owner, or of every operator when it has none. A plan is sent once ever to each; with no link, or no
// Telegram channel, it is not sent.
func (s *Service) SendWaitingPlans(ctx context.Context) error {
	if s.Plans == nil {
		return nil
	}
	ch, ok, err := s.telegramChannel(ctx)
	if err != nil || !ok {
		return err
	}
	now := s.Clock.Now()
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT p.id, l.telegram_id, p.user_id IS NULL FROM plans p
		JOIN users u ON u.id = p.user_id OR (p.user_id IS NULL AND u.role IN ('operator', 'admin'))
		JOIN telegram_links l ON l.user_id = u.id
		WHERE p.state = 'waiting' AND p.created_at <= ? AND p.expires_at > ? AND u.disabled = 0
		AND NOT EXISTS (SELECT 1 FROM plan_messages m WHERE m.plan_id = p.id AND (p.user_id IS NOT NULL OR m.chat_id = CAST(l.telegram_id AS TEXT)))
		ORDER BY p.id, l.telegram_id`,
		db.FormatTime(now.Add(-PlanWait)), db.FormatTime(now))
	if err != nil {
		return err
	}
	type due struct {
		id    int64
		chat  string
		quiet bool
	}
	var list []due
	for rows.Next() {
		var d due
		var tg int64
		if err := rows.Scan(&d.id, &tg, &d.quiet); err != nil {
			_ = rows.Close()
			return err
		}
		d.chat = strconv.FormatInt(tg, 10)
		list = append(list, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, d := range list {
		if err := s.sendPlan(ctx, ch, d.id, d.chat, d.quiet); err != nil {
			s.Log.Warn("notify: sending a plan to Telegram", "plan", d.id, "err", err)
		}
	}
	return nil
}

// sendPlan writes down that the plan is sent before sending it: a failed send is not tried again.
func (s *Service) sendPlan(ctx context.Context, ch Resolved, id int64, chat string, quiet bool) error {
	claimed := false
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO plan_messages (plan_id, channel_id, chat_id, sent_at) VALUES (?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, id, ch.ID, chat, db.FormatTime(s.Clock.Now()))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		claimed = n == 1
		return nil
	})
	if err != nil || !claimed {
		return err
	}
	m, _, err := s.planMessage(ctx, id, chat)
	if err != nil {
		return err
	}
	pl, err := s.Plans.Get(ctx, m.person, id)
	if err != nil {
		return err
	}
	text, rows := s.planView(m.person.Language, pl, nil, 1)
	msgID, err := s.bot(ch.Secret).sendKeyboard(ctx, chat, text, rows, quiet)
	if err != nil {
		return err
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE plan_messages SET message_id = ? WHERE plan_id = ? AND chat_id = ?`, msgID, id, chat)
		return err
	})
}

// planMessages reads a plan's messages, each with whose chat it is in, as their account is now. chat
// narrows them to one; "" is all.
func (s *Service) planMessages(ctx context.Context, id int64, chat string) ([]planMessage, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT m.channel_id, m.chat_id, m.message_id, m.unticked, u.id, u.username, u.role, COALESCE(u.language, '')
		FROM plan_messages m JOIN plans p ON p.id = m.plan_id LEFT JOIN telegram_links l ON CAST(l.telegram_id AS TEXT) = m.chat_id
		JOIN users u ON u.id = COALESCE(p.user_id, l.user_id) WHERE m.plan_id = ? AND (? = '' OR m.chat_id = ?) ORDER BY m.chat_id`, id, chat, chat)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []planMessage
	for rows.Next() {
		var m planMessage
		var unticked string
		if err := rows.Scan(&m.channelID, &m.chat, &m.messageID, &unticked, &m.person.ID, &m.person.Name, &m.person.Role, &m.person.Language); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(unticked), &m.unticked); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) planMessage(ctx context.Context, id int64, chat string) (planMessage, bool, error) {
	list, err := s.planMessages(ctx, id, chat)
	if err != nil || len(list) == 0 {
		return planMessage{}, false, err
	}
	return list[0], true, nil
}

// PlanMoved edits a plan's Telegram message to how the plan is now: running (at most once every
// planEditGap), ended, declined, expired, or decided in the interface. Without a message it does
// nothing.
func (s *Service) PlanMoved(ctx context.Context, id int64) { s.redraw(ctx, id, 1, "") }

// PlanProgress is PlanMoved for an item of a run: it never holds the run, which a slow Telegram would
// stretch by its time-out at every item. While an edit is on its way the next ones are left out; the
// end of the run waits for it and says how it ended.
func (s *Service) PlanProgress(ctx context.Context, id int64) {
	if s.Plans == nil || !s.planMu.TryLock() {
		return
	}
	go func() {
		defer s.planMu.Unlock()
		s.drawPlan(ctx, id, 1, "")
	}()
}

// redraw shows a plan's messages, the one of chat at a page. Edits are one at a time, each reading the plan when its
// turn comes, so the message never goes back to an older state.
func (s *Service) redraw(ctx context.Context, id int64, page int, chat string) {
	if s.Plans == nil {
		return
	}
	s.planMu.Lock()
	defer s.planMu.Unlock()
	s.drawPlan(ctx, id, page, chat)
}

// drawPlan is redraw with planMu held: every message of the plan, the one of chat at page (a page is
// turned in one chat) and the others at their first.
func (s *Service) drawPlan(ctx context.Context, id int64, page int, chat string) {
	list, err := s.planMessages(ctx, id, "")
	if err != nil {
		s.Log.Error("notify: reading a plan's message", "plan", id, "err", err)
		return
	}
	if len(list) == 0 {
		return
	}
	pl, seen := plans.Plan{}, map[int64]bool{} // who may still see it: a role may have been lowered since
	for _, m := range list {
		if got, err := s.Plans.Get(ctx, m.person, id); err == nil {
			pl, seen[m.person.ID] = got, true
		}
	}
	if len(seen) == 0 {
		return
	}
	now := s.Clock.Now()
	if pl.State == plans.Running {
		if last, ok := s.planEdits[id]; ok && now.Sub(last) < planEditGap {
			return
		}
		if s.planEdits == nil {
			s.planEdits = map[int64]time.Time{}
		}
		s.planEdits[id] = now
	} else {
		delete(s.planEdits, id)
	}
	for _, m := range list {
		if m.messageID == 0 || !seen[m.person.ID] || (pl.State == plans.Waiting && chat != "" && m.chat != chat) { // a tick in one chat is that person's
			continue
		}
		ch, err := s.Store.Resolve(ctx, m.channelID)
		if err != nil {
			s.Log.Warn("notify: the channel of a plan's message", "plan", id, "err", err)
			continue
		}
		text, rows := s.planView(m.person.Language, pl, m.unticked, page)
		if err := s.bot(ch.Secret).editRows(ctx, m.chat, m.messageID, text, rows); err != nil {
			s.Log.Warn("notify: editing a plan's message", "plan", id, "err", err)
		}
	}
}

// handlePlanPress answers a button of a plan's message. Only the plan's owner, through the account
// they linked and as their account is now (enabled, operator or administrator), changes anything;
// the plan's own rules then decide, as they do for the interface.
func (s *Service) handlePlanPress(ctx context.Context, t *telegram, u tgUpdate) {
	q := u.CallbackQuery
	if q == nil || q.Message == nil {
		return
	}
	answer := func(text string) {
		_ = t.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": text}, nil)
	}
	id, press, arg, ok := parsePress(q.Data)
	if !ok || s.Plans == nil {
		answer("")
		return
	}
	a, err := s.linkedAccount(ctx, q.From.ID)
	if err != nil {
		s.Log.Error("notify: reading the linked account", "err", err)
		answer("")
		return
	}
	msg := func(code string) string { return s.Renderer.Catalog.Message(a.language, code, nil) }
	chat := strconv.FormatInt(q.Message.Chat.ID, 10)
	m, found, err := s.planMessage(ctx, id, chat)
	if err == nil && !found { // sent to another chat: this is a forwarded copy, or made-up data
		var others []planMessage
		if others, err = s.planMessages(ctx, id, ""); len(others) > 0 {
			m, found = others[0], true
		}
	}
	switch {
	case err != nil:
		s.Log.Error("notify: reading a plan's message", "plan", id, "err", err)
		answer("")
		return
	case !found: // pruned with its plan
		answer(msg("notify_plan_toast_gone"))
		if q.Message.Chat.ID == q.From.ID { // their own chat: in a group, made-up data would take an incident's button away
			s.dropButtons(ctx, t, chat, q.Message.MessageID)
		}
		return
	case !a.linked || a.id != m.person.ID || chat != m.chat:
		answer(msg("notify_plan_toast_not_yours"))
		return
	case a.disabled || (a.role != "operator" && a.role != "admin"):
		answer(msg("notify_plan_toast_forbidden"))
		return
	}
	p := plans.Person{ID: a.id, Name: a.username, Role: a.role, Language: a.language}
	pl, err := s.Plans.Get(ctx, p, id)
	switch {
	case errors.Is(err, plans.ErrNotFound):
		answer(msg("notify_plan_toast_gone"))
		s.dropButtons(ctx, t, chat, q.Message.MessageID)
		return
	case err != nil:
		s.Log.Error("notify: reading a plan", "plan", id, "err", err)
		answer("")
		return
	case pl.State == plans.Expired:
		answer(msg("notify_plan_toast_expired"))
		s.PlanMoved(ctx, id)
		return
	case pl.State != plans.Waiting:
		answer(msg("notify_plan_toast_decided"))
		s.PlanMoved(ctx, id)
		return
	}
	switch press {
	case pressTick:
		name, unticked, err := s.tick(ctx, pl, chat, arg)
		if err != nil {
			answer("")
			return
		}
		code := "notify_plan_toast_ticked"
		if unticked {
			code = "notify_plan_toast_unticked"
		}
		answer(s.Renderer.Catalog.Message(a.language, code, map[string]any{"name": cut(oneLine(name), 40)}))
		s.redraw(ctx, id, pageOf(pl, arg), chat)
	case pressPage:
		answer("")
		s.redraw(ctx, id, arg, chat)
	default:
		answer(msg(s.decidePlan(ctx, p, pl, press == pressApprove, m.unticked)))
		s.PlanMoved(ctx, id)
	}
}

// decidePlan decides a plan from Telegram and returns the toast's code. An approval of a plan that
// only the interface may approve is refused here, and again by Decide.
func (s *Service) decidePlan(ctx context.Context, p plans.Person, pl plans.Plan, approve bool, unticked []int) string {
	if approve && !s.Plans.InTelegram(pl) {
		return "notify_plan_toast_only_in_epiak"
	}
	var left []int
	if approve {
		left = unticked
	}
	err := s.Plans.Decide(ctx, p, plans.Telegram, pl.ID, plans.Decision{Approve: approve, Left: left})
	switch {
	case errors.Is(err, plans.ErrDecided):
		return "notify_plan_toast_decided"
	case errors.Is(err, plans.ErrExpired):
		return "notify_plan_toast_expired"
	case errors.Is(err, plans.ErrNotFound):
		return "notify_plan_toast_gone"
	case errors.Is(err, plans.ErrInterfaceOnly):
		return "notify_plan_toast_only_in_epiak"
	case errors.Is(err, plans.ErrForbidden):
		return "notify_plan_toast_forbidden"
	case err != nil:
		s.Log.Error("notify: deciding a plan from Telegram", "plan", pl.ID, "err", err)
		return "notify_plan_toast_failed"
	}
	if s.PlanDecided != nil {
		s.PlanDecided(ctx, p, pl, approve, len(left))
	}
	if approve {
		return "notify_plan_toast_approved"
	}
	return "notify_plan_toast_declined"
}

// tick unticks an item that can be chosen, or ticks it again, and says which it did.
func (s *Service) tick(ctx context.Context, pl plans.Plan, chat string, n int) (string, bool, error) {
	i := slices.IndexFunc(pl.Items, func(it plans.Item) bool { return it.N == n })
	if i < 0 || !choosable(pl.Items[i]) {
		return "", false, errors.New("notify: no such item to tick")
	}
	unticked := false
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT unticked FROM plan_messages WHERE plan_id = ? AND chat_id = ?`, pl.ID, chat).Scan(&raw); err != nil {
			return err
		}
		var left []int
		if err := json.Unmarshal([]byte(raw), &left); err != nil {
			return err
		}
		if k := slices.Index(left, n); k >= 0 {
			left = slices.Delete(left, k, k+1)
		} else {
			left, unticked = append(left, n), true
			slices.Sort(left)
		}
		out, _ := json.Marshal(left)
		_, err := tx.ExecContext(ctx, `UPDATE plan_messages SET unticked = ? WHERE plan_id = ? AND chat_id = ?`, string(out), pl.ID, chat)
		return err
	})
	return pl.Items[i].Name, unticked, err
}

// dropButtons removes the keyboard of a message whose plan is no longer there to read.
func (s *Service) dropButtons(ctx context.Context, t *telegram, chat string, messageID int64) {
	if messageID == 0 {
		return
	}
	_ = t.call(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": chat, "message_id": messageID,
		"reply_markup": map[string]any{"inline_keyboard": [][]tgButton{}}}, nil)
}

// parsePress reads a button's data.
func parsePress(data string) (id int64, press string, arg int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(data, planPrefix), ":")
	if len(parts) < 2 {
		return 0, "", 0, false
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, "", 0, false
	}
	switch press = parts[1]; press {
	case pressTick, pressPage:
		if len(parts) != 3 {
			return 0, "", 0, false
		}
		if arg, err = strconv.Atoi(parts[2]); err != nil {
			return 0, "", 0, false
		}
	case pressApprove, pressDecline:
		if len(parts) != 2 {
			return 0, "", 0, false
		}
	default:
		return 0, "", 0, false
	}
	return id, press, arg, true
}

func pressData(id int64, press string, arg ...int) string {
	out := planPrefix + strconv.FormatInt(id, 10) + ":" + press
	for _, a := range arg {
		out += ":" + strconv.Itoa(a)
	}
	return out
}

// choosable says whether an item gets a button: it was offered and has not ended.
func choosable(it plans.Item) bool { return it.Chosen && it.State == plans.Waiting }

// pageOf is the page that shows item n.
func pageOf(pl plans.Plan, n int) int {
	i := 0
	for _, it := range pl.Items {
		if !choosable(it) {
			continue
		}
		if it.N == n {
			return i/planPage + 1
		}
		i++
	}
	return 1
}

// planView is a plan's message in lang: its text and its keyboard, which only a waiting plan has.
func (s *Service) planView(lang string, pl plans.Plan, unticked []int, page int) (string, [][]tgButton) {
	msg := func(code string, p map[string]any) string { return s.Renderer.Catalog.Message(lang, code, p) }
	count := func(key string, n int) string {
		if n == 1 {
			return msg(key+"_one", map[string]any{"count": n})
		}
		return msg(key+"_other", map[string]any{"count": n})
	}
	var b strings.Builder
	line := func(text string) { b.WriteString(text + "\n") }
	heading := actions.Sentence(pl.Action, lang)
	if heading == "" {
		heading = msg("notify_plan_something", nil)
	}
	line("📋 " + oneLine(heading))
	items := count("notify_plan_items", len(pl.Items))
	if pl.State == plans.Waiting {
		items += " · " + msg("notify_plan_waiting", nil)
	}
	line(items)
	if pl.UserID() == 0 && pl.State == plans.Waiting {
		line(msg("notify_plan_learning", map[string]any{"agent": oneLine(pl.Agent)}))
	}
	if note := oneLine(pl.Note); note != "" {
		line(msg("notify_plan_note", map[string]any{"agent": oneLine(pl.Agent), "note": cut(note, 300)}))
	}
	where := msg("notify_plan_where_"+pl.DecidedIn, nil)
	var rows [][]tgButton
	switch pl.State {
	case plans.Waiting:
		rows = s.waitingView(&b, msg, lang, pl, unticked, page)
	case plans.Expired:
		line(msg("notify_plan_expired", nil))
	case plans.Declined:
		line(msg("notify_plan_declined", map[string]any{"who": pl.DecidedBy, "where": where}))
	default:
		line(msg("notify_plan_approved", map[string]any{"who": pl.DecidedBy, "where": where}))
		endView(&b, msg, count, pl)
	}
	return cutUTF16(strings.TrimSuffix(b.String(), "\n"), maxText), rows
}

// waitingView writes the items of a waiting plan and returns its keyboard.
func (s *Service) waitingView(b *strings.Builder, msg func(string, map[string]any) string, lang string, pl plans.Plan, unticked []int, page int) [][]tgButton {
	var offered, apart []plans.Item
	for _, it := range pl.Items {
		if choosable(it) {
			offered = append(offered, it)
		} else {
			apart = append(apart, it)
		}
	}
	approvable := s.Plans.InTelegram(pl)
	pages := max(1, (len(offered)+planPage-1)/planPage)
	page = min(max(page, 1), pages)
	if !approvable {
		page = 1
	}
	shown := offered[(page-1)*planPage : min(page*planPage, len(offered))]
	b.WriteString("\n")
	for _, it := range shown {
		b.WriteString(itemLine(it, changesLine(msg, lang, it.Changes)) + "\n")
	}
	if rest := len(offered) - len(shown); !approvable && rest > 0 {
		b.WriteString(msg("notify_plan_more", map[string]any{"count": rest}) + "\n")
	}
	if len(apart) > 0 {
		b.WriteString("\n" + msg("notify_plan_unchoosable", nil) + "\n")
		for _, it := range apart[:min(len(apart), planPage)] {
			b.WriteString(itemLine(it, itemWhy(msg, it)) + "\n")
		}
		if len(apart) > planPage {
			b.WriteString(msg("notify_plan_more", map[string]any{"count": len(apart) - planPage}) + "\n")
		}
	}
	var rows [][]tgButton
	if approvable {
		for _, it := range shown {
			mark := "☑ "
			if slices.Contains(unticked, it.N) {
				mark = "☐ "
			}
			rows = append(rows, []tgButton{{Text: mark + cut(oneLine(it.Name), 40), CallbackData: pressData(pl.ID, pressTick, it.N)}})
		}
		if pages > 1 {
			var nav []tgButton
			if page > 1 {
				nav = append(nav, tgButton{Text: "‹", CallbackData: pressData(pl.ID, pressPage, page-1)})
			}
			nav = append(nav, tgButton{Text: strconv.Itoa(page) + "/" + strconv.Itoa(pages), CallbackData: pressData(pl.ID, pressPage, page)})
			if page < pages {
				nav = append(nav, tgButton{Text: "›", CallbackData: pressData(pl.ID, pressPage, page+1)})
			}
			rows = append(rows, nav)
		}
	} else {
		b.WriteString("\n" + msg("notify_plan_only_in_epiak", nil) + "\n")
	}
	chosen := 0
	for _, it := range offered {
		if !slices.Contains(unticked, it.N) {
			chosen++
		}
	}
	decide := []tgButton{{Text: msg("notify_plan_decline", nil), CallbackData: pressData(pl.ID, pressDecline)}}
	if approvable && chosen > 0 {
		decide = append([]tgButton{{Text: msg("notify_plan_approve", map[string]any{"count": chosen}), CallbackData: pressData(pl.ID, pressApprove)}}, decide...)
	}
	rows = append(rows, decide)
	if base := strings.TrimSuffix(s.baseURL(), "/"); base != "" {
		link := base
		if pl.ConversationID != 0 {
			link += "/conversations/" + strconv.FormatInt(pl.ConversationID, 10)
		} else {
			link += "/conversations/proposals"
		}
		rows = append(rows, []tgButton{{Text: msg("notify_plan_open", nil), URL: link}})
	}
	return rows
}

// endView writes how a plan that was approved runs or ended: progress, or the counts, why it
// stopped and the first items that were not done, with Epiak's own reason.
func endView(b *strings.Builder, msg func(string, map[string]any) string, count func(string, int) string, pl plans.Plan) {
	total, finished := 0, 0
	counts := map[string]int{}
	var notDone []plans.Item
	for _, it := range pl.Items {
		counts[it.State]++
		if it.Chosen {
			total++
			if it.State != plans.Waiting && it.State != plans.Running {
				finished++
			}
		}
		if it.State == plans.Failed || it.State == plans.Skipped || it.State == plans.Unknown {
			notDone = append(notDone, it)
		}
	}
	if pl.State == plans.Running {
		b.WriteString(msg("notify_plan_running", map[string]any{"done": finished, "total": total}) + "\n")
		return
	}
	head := map[string]string{plans.Done: "✅ ", plans.Stopped: "⏹ ", plans.Interrupted: "⚠️ "}[pl.State] + msg("notify_plan_state_"+pl.State, nil)
	for _, st := range []string{plans.Done, plans.Failed, plans.Skipped, plans.Left, plans.Unknown} {
		if counts[st] > 0 {
			head += " · " + count("notify_plan_count_"+st, counts[st])
		}
	}
	b.WriteString(head + "\n")
	if pl.Detail != nil {
		code := "notify_plan_end_" + pl.Detail.Code
		if !hasCode(msg, code) {
			code = "notify_plan_end"
		}
		b.WriteString(msg(code, map[string]any{"person": pl.Detail.Params["person"]}) + "\n")
	}
	if len(notDone) > 0 {
		b.WriteString("\n" + msg("notify_plan_not_done", nil) + "\n")
		for _, it := range notDone[:min(len(notDone), 3)] {
			b.WriteString(itemLine(it, itemWhy(msg, it)) + "\n")
		}
		if len(notDone) > 3 {
			b.WriteString(msg("notify_plan_more", map[string]any{"count": len(notDone) - 3}) + "\n")
		}
	}
}

// hasCode says whether the catalog words code: Message gives an unknown code back as it is.
func hasCode(msg func(string, map[string]any) string, code string) bool {
	return msg(code, nil) != code
}

// itemLine is one item in a line: its number, its name and what follows it, cut.
func itemLine(it plans.Item, what string) string {
	out := strconv.Itoa(it.N) + ". " + cut(oneLine(it.Name), 48)
	if what != "" {
		out += " · " + what
	}
	return cut(out, 150)
}

// changesLine is what changes of an item: each field by its name with what it is and will be, or its
// name alone when either is a text too long for a line.
func changesLine(msg func(string, map[string]any) string, lang string, changes []plans.Change) string {
	parts := make([]string, 0, len(changes))
	for _, c := range changes {
		label := actions.Label(c.Field, lang)
		if diff, ok := mapDiff(c.Before, c.After); ok {
			parts = append(parts, label+" "+diff)
			continue
		}
		before, ok1 := shownValue(msg, c.Field, c.Before)
		after, ok2 := shownValue(msg, c.Field, c.After)
		if !ok1 || !ok2 {
			parts = append(parts, label)
			continue
		}
		parts = append(parts, label+": "+before+" → "+after)
	}
	return cut(strings.Join(parts, ", "), 90)
}

// shownValue is a value in a line; false when it does not fit one.
func shownValue(msg func(string, map[string]any) string, field string, v any) (string, bool) {
	switch v := v.(type) {
	case nil:
		return "—", true
	case string:
		return oneLine(v), len([]rune(v)) <= 32 && !strings.Contains(v, "\n")
	case bool:
		if v {
			return msg("notify_plan_yes", nil), true
		}
		return msg("notify_plan_no", nil), true
	case float64:
		if strings.HasSuffix(field, "_s") && v >= 0 {
			return Duration(time.Duration(v) * time.Second), true
		}
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	raw, _ := json.Marshal(v)
	return string(raw), len(raw) <= 32
}

// mapDiff is what changes between two sets of text values (labels): "+tier=core −env=prod". False
// when they are something else.
func mapDiff(before, after any) (string, bool) {
	b, ok1 := before.(map[string]any)
	a, ok2 := after.(map[string]any)
	if !ok2 || !ok1 && before != nil {
		return "", false
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if v, ok := a[k].(string); !ok {
			return "", false
		} else if b[k] != a[k] {
			parts = append(parts, "+"+k+"="+v)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(b)) {
		if v, ok := b[k].(string); !ok {
			return "", false
		} else if _, kept := a[k]; !kept {
			parts = append(parts, "−"+k+"="+v)
		}
	}
	return strings.Join(parts, " "), true
}

// itemWhy is why an item cannot be chosen or was not done, in Epiak's words; a route's refusal
// carries the route's own message, already in the person's language.
func itemWhy(msg func(string, map[string]any) string, it plans.Item) string {
	if it.State == plans.Unknown {
		return msg("notify_plan_why_unknown", nil)
	}
	if it.Detail == nil {
		return msg("notify_plan_why_failed", nil)
	}
	switch it.Detail.Code {
	case "gone", "changed", "missing_field":
		return msg("notify_plan_why_"+it.Detail.Code, nil)
	case "refused":
		if m := oneLine(it.Detail.Params["message"]); m != "" {
			return msg("notify_plan_why_refused_says", map[string]any{"message": cut(m, 80)})
		}
		return msg("notify_plan_why_refused", nil)
	}
	return msg("notify_plan_why_failed", nil)
}

func (s *Service) baseURL() string {
	if s.Renderer == nil || s.Renderer.BaseURL == nil {
		return ""
	}
	return s.Renderer.BaseURL()
}

// cut keeps at most n characters, the last one an ellipsis when it cut.
func cut(v string, n int) string {
	r := []rune(v)
	if len(r) <= n {
		return v
	}
	return string(r[:n-1]) + "…"
}

// cutUTF16 keeps a text within n UTF-16 units, as Telegram counts.
func cutUTF16(v string, n int) string {
	if len(utf16.Encode([]rune(v))) <= n {
		return v
	}
	used := 0
	for i, r := range v {
		w := max(utf16.RuneLen(r), 1)
		if used+w > n-1 {
			return v[:i] + "…"
		}
		used += w
	}
	return v
}
