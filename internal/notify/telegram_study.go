// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/plans"
)

// maxLearned is how many of the week's notes the summary quotes.
const maxLearned = 5

// StudySummary is what a general study did, for the weekly message (spec 115).
type StudySummary struct {
	Agent     string
	Added     int
	Changed   int      // corrected, joined or archived
	Learned   []string // the texts of new notes already in use, the best seen first
	Proposals int      // cards made, which follow in messages of their own
}

// SendStudySummary tells each linked operator, in their own chat and without a sound since it is
// night, what the week's study did. Nothing is sent when it did nothing.
func (s *Service) SendStudySummary(ctx context.Context, sum StudySummary) error {
	if sum.Added+sum.Changed+sum.Proposals == 0 {
		return nil
	}
	ch, ok, err := s.telegramChannel(ctx)
	if err != nil || !ok {
		return err
	}
	people, err := s.linkedOperators(ctx)
	if err != nil {
		return err
	}
	for chat, p := range people {
		text, rows := s.studyView(p.Language, sum)
		if _, err := s.bot(ch.Secret).sendKeyboard(ctx, chat, text, rows, true); err != nil {
			s.Log.Warn("notify: sending the week's study to Telegram", "user", p.Name, "err", err)
		}
	}
	return nil
}

// linkedOperators are the enabled operators and administrators who linked an account, by their chat.
func (s *Service) linkedOperators(ctx context.Context) (map[string]plans.Person, error) {
	rows, err := s.DB.Read().QueryContext(ctx, `SELECT l.telegram_id, u.id, u.username, u.role, COALESCE(u.language, '') FROM telegram_links l
		JOIN users u ON u.id = l.user_id WHERE u.disabled = 0 AND u.role IN ('operator', 'admin')`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]plans.Person{}
	for rows.Next() {
		var chat int64
		var p plans.Person
		if err := rows.Scan(&chat, &p.ID, &p.Name, &p.Role, &p.Language); err != nil {
			return nil, err
		}
		out[strconv.FormatInt(chat, 10)] = p
	}
	return out, rows.Err()
}

func (s *Service) studyView(lang string, sum StudySummary) (string, [][]tgButton) {
	msg := func(code string, p map[string]any) string { return s.Renderer.Catalog.Message(lang, code, p) }
	count := func(key string, n int) string {
		if n == 1 {
			key += "_one"
		} else {
			key += "_other"
		}
		return msg(key, map[string]any{"count": n})
	}
	var b strings.Builder
	b.WriteString("🌙 " + msg("notify_study_title", map[string]any{"agent": oneLine(sum.Agent)}) + "\n")
	var did []string
	if sum.Added > 0 {
		did = append(did, count("notify_study_added", sum.Added))
	}
	if sum.Changed > 0 {
		did = append(did, count("notify_study_changed", sum.Changed))
	}
	if len(did) > 0 {
		b.WriteString(strings.Join(did, " · ") + "\n")
	}
	if len(sum.Learned) > 0 {
		b.WriteString("\n")
		for _, text := range sum.Learned[:min(len(sum.Learned), maxLearned)] {
			b.WriteString("• " + oneLine(text) + "\n")
		}
	}
	if sum.Proposals > 0 {
		b.WriteString("\n" + count("notify_study_proposals", sum.Proposals) + "\n")
	}
	var rows [][]tgButton
	if base := strings.TrimSuffix(s.baseURL(), "/"); base != "" {
		rows = [][]tgButton{{{Text: msg("notify_plan_open", nil), URL: base + "/conversations/notes"}}}
	}
	return cutUTF16(strings.TrimSuffix(b.String(), "\n"), maxText), rows
}
