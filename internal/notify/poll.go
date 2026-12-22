// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/incident"
	"github.com/rbferreira/epiak/internal/inventory"
)

// Telegram "I'm on it" presses arrive by long polling, so nothing on the Internet has to reach
// Epiak (research R9). One poller runs per bot token.

type tgUpdate struct {
	UpdateID      int64 `json:"update_id"`
	CallbackQuery *struct {
		ID   string `json:"id"`
		From struct {
			ID        int64  `json:"id"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"from"`
		Message *struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID       int64  `json:"id"`
				Username string `json:"username"`
			} `json:"chat"`
		} `json:"message"`
		Data string `json:"data"`
	} `json:"callback_query"`
	// Spec 061: a private /start with a link token (handleLinkMessage).
	Message *struct {
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		From *struct {
			ID        int64  `json:"id"`
			FirstName string `json:"first_name"`
			LastName  string `json:"last_name"`
			Username  string `json:"username"`
		} `json:"from"`
		Text string `json:"text" i18n:"external"` // read to find the link token; never stored or shown
	} `json:"message"`
}

// syncPollers runs one poller per bot token of the enabled Telegram channels.
func (s *Service) syncPollers(ctx context.Context, chans []Resolved) {
	byToken := map[string][]Resolved{}
	for _, ch := range chans {
		if ch.Kind == Telegram {
			byToken[ch.Secret] = append(byToken[ch.Secret], ch)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, cancel := range s.pollers {
		if _, ok := byToken[tokenOf(key)]; !ok || key != pollerKey(byToken[tokenOf(key)]) {
			cancel()
			delete(s.pollers, key)
		}
	}
	for token, list := range byToken {
		key := pollerKey(list)
		if _, ok := s.pollers[key]; ok {
			continue
		}
		pctx, cancel := context.WithCancel(ctx)
		s.pollers[key] = cancel
		go s.poll(pctx, token, list)
	}
}

// pollerKey identifies a poller by its token and the chats it accepts, so a change restarts it.
func pollerKey(list []Resolved) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(list[0].Secret)
	for _, ch := range list {
		b.WriteString("\x00" + ch.ChatID + "\x00" + ch.Language)
	}
	return b.String()
}

func tokenOf(key string) string { t, _, _ := strings.Cut(key, "\x00"); return t }

func (s *Service) stopPollers() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, cancel := range s.pollers {
		cancel()
		delete(s.pollers, key)
	}
}

func (s *Service) poll(ctx context.Context, token string, chans []Resolved) {
	t := s.bot(token)
	s.mu.Lock()
	offset := s.offsets[token] // a restarted poller goes on where the last one was, not from the start
	s.mu.Unlock()
	for ctx.Err() == nil {
		var updates []tgUpdate
		err := t.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 50,
			"allowed_updates": []string{"callback_query", "message"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var te *tgError
			if errors.As(err, &te) && te.Code == 409 {
				err = errors.New("telegram: another program uses this bot (getUpdates conflict); use a bot only for Epiak")
			}
			s.Log.Warn("notify: telegram updates", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-s.Clock.After(30 * time.Second):
			}
			continue
		}
		for _, u := range updates {
			offset = max(offset, u.UpdateID+1)
			s.mu.Lock()
			s.offsets[token] = offset
			s.mu.Unlock()
			switch {
			case u.Message != nil:
				s.handleLinkMessage(ctx, t, u)
			case u.CallbackQuery != nil && strings.HasPrefix(u.CallbackQuery.Data, planPrefix):
				s.handlePlanPress(ctx, t, u)
			default:
				s.handlePress(ctx, t, chans, u)
			}
		}
	}
}

// handlePress acknowledges an incident from an "I'm on it" press in a configured chat; a press
// from any other chat changes nothing (clarification of 2026-10-14).
func (s *Service) handlePress(ctx context.Context, t *telegram, chans []Resolved, u tgUpdate) {
	q := u.CallbackQuery
	if q == nil || q.Message == nil {
		return
	}
	var ch *Resolved
	chatID, chatName := strconv.FormatInt(q.Message.Chat.ID, 10), ""
	if q.Message.Chat.Username != "" {
		chatName = "@" + q.Message.Chat.Username
	}
	for i := range chans {
		c := chans[i]
		if c.ChatID == chatID || (chatName != "" && strings.EqualFold(c.ChatID, chatName)) {
			ch = &c
			break
		}
	}
	answer := func(text string) {
		_ = t.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": q.ID, "text": text}, nil)
	}
	if ch == nil {
		answer("")
		return
	}
	idText, ok := strings.CutPrefix(q.Data, "ack:")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil || s.Ack == nil {
		answer("")
		return
	}
	msg := func(code string, p map[string]any) string { return s.Renderer.Catalog.Message(ch.Language, code, p) }
	// The number comes from the button, which a modified client can change: only an incident whose
	// message went to this chat is acknowledged from it (spec 082, E6).
	if sent, err := s.sentTo(ctx, id, chatID, chatName); err != nil {
		s.Log.Error("notify: reading where an incident was sent", "incident", id, "err", err)
		answer("")
		return
	} else if !sent {
		answer(msg("notify_ack_not_here", nil))
		return
	}
	who := strings.TrimSpace(q.From.FirstName + " " + q.From.LastName)
	if q.From.Username != "" {
		who = "@" + q.From.Username
	}
	by := who + " (Telegram)"
	// Spec 061: with the setting on (the default of a new installation, spec 082), only a linked
	// operator or administrator acts, under their Epiak name. Off, the press is taken from anyone.
	if on, err := s.linkedOnly(ctx); err != nil {
		s.Log.Error("notify: reading the Telegram acknowledgement setting", "err", err)
		answer("")
		return
	} else if on {
		a, err := s.linkedAccount(ctx, q.From.ID)
		switch {
		case err != nil:
			s.Log.Error("notify: reading the linked account", "err", err)
			answer("")
			return
		case !a.linked:
			answer(msg("notify_ack_not_linked", nil))
			return
		case a.disabled || (a.role != "operator" && a.role != "admin"):
			answer(msg("notify_ack_forbidden", nil))
			return
		}
		by = a.username
	}
	// When a press arrives and how long it took: the press itself carries no time, so a slow ack is
	// told apart from a slow delivery by Telegram only here.
	start := s.Clock.Now()
	defer func() {
		s.Log.Info("notify: press from Telegram", "incident", id, "by", by, "ms", s.Clock.Now().Sub(start).Milliseconds())
	}()
	snap, err := s.Ack(ctx, id, by)
	switch {
	case errors.Is(err, incident.ErrNotOpen):
		answer(msg("notify_ack_not_open", nil))
	case err != nil:
		s.Log.Error("notify: acknowledging from Telegram", "incident", id, "err", err)
		answer("")
	case snap.AcknowledgedBy != nil && *snap.AcknowledgedBy != by:
		answer(msg("notify_ack_already", map[string]any{"name": *snap.AcknowledgedBy}))
	case snap.Severity == inventory.Info:
		answer(msg("notify_ack_done_seen", nil))
	default:
		answer(msg("notify_ack_done", nil))
	}
}

// sentTo reports whether the incident's message was sent to this chat (its id, or its @name when it
// has one) by any Telegram channel, enabled or not: a channel disabled since it sent the message
// still sent it here (review finding 11).
func (s *Service) sentTo(ctx context.Context, incidentID int64, chatID, chatName string) (bool, error) {
	if chatName == "" {
		chatName = chatID
	}
	var one int
	err := s.DB.Read().QueryRowContext(ctx, `SELECT 1 FROM incident_messages m JOIN channels c ON c.id = m.channel_id
		WHERE m.incident_id = ? AND c.kind = 'telegram'
		AND (json_extract(c.params, '$.chat_id') = ? OR lower(json_extract(c.params, '$.chat_id')) = lower(?)) LIMIT 1`,
		incidentID, chatID, chatName).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
