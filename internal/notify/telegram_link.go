// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/db"
)

// Telegram accounts linked to Epiak users (spec 061). A user asks for a one-time link from their
// profile; Start pressed on the bot with that token links the Telegram account that pressed it.

// LinkTTL is how long a link token lasts.
const LinkTTL = 15 * time.Minute

// Errors of the link, for the API and the bot's replies.
var (
	ErrNoTelegramChannel = errors.New("notify: no enabled Telegram channel")
	ErrLinkExpired       = errors.New("notify: link expired or already used")
	ErrLinkTaken         = errors.New("notify: telegram account linked to another user")
)

// LinkedFunc is told when an account is linked, so the audit log can name the Epiak user.
type LinkedFunc func(ctx context.Context, userID int64, username, telegram string)

// TelegramLink is a user's linked Telegram account.
type TelegramLink struct {
	UserID       int64
	TelegramID   int64
	TelegramName string
	LinkedAt     time.Time
}

// tgUser is the Telegram account that sent /start.
type tgUser struct {
	ID   int64
	Name string
}

// linkedUser is the Epiak account a token was issued to.
type linkedUser struct {
	ID       int64
	Username string
	Language string
}

// hashToken is what is stored of a link token: the token itself is shown once.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueLinkToken makes a one-time token for the user, replacing their previous one, and returns it
// with its expiry. The caller shows the token once.
func (s *Service) IssueLinkToken(ctx context.Context, userID int64) (string, time.Time, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.Clock.Now()
	expires := now.Add(LinkTTL)
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM telegram_link_tokens WHERE user_id = ? OR expires_at <= ?`,
			userID, db.FormatTime(now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO telegram_link_tokens (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
			hashToken(token), userID, db.FormatTime(expires))
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// consumeLinkToken links tg to the user the token was issued to. The token is spent by a link that
// goes through; a refused one is rolled back with its transaction, so it still works while it lasts.
func (s *Service) consumeLinkToken(ctx context.Context, token string, tg tgUser) (linkedUser, error) {
	var lu linkedUser
	now := s.Clock.Now()
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var uid int64
		var expires string
		err := tx.QueryRowContext(ctx, `SELECT user_id, expires_at FROM telegram_link_tokens WHERE token_hash = ?`,
			hashToken(token)).Scan(&uid, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLinkExpired
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM telegram_link_tokens WHERE token_hash = ?`, hashToken(token)); err != nil {
			return err
		}
		at, err := db.ParseTime(expires)
		if err != nil {
			return err
		}
		if !now.Before(at) {
			return ErrLinkExpired
		}
		var other int64
		err = tx.QueryRowContext(ctx, `SELECT user_id FROM telegram_links WHERE telegram_id = ?`, tg.ID).Scan(&other)
		if err == nil && other != uid {
			return ErrLinkTaken
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var disabled bool
		err = tx.QueryRowContext(ctx, `SELECT id, username, COALESCE(language, ''), disabled FROM users WHERE id = ?`, uid).
			Scan(&lu.ID, &lu.Username, &lu.Language, &disabled)
		if err != nil {
			return err
		}
		if disabled {
			return ErrLinkExpired
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO telegram_links (user_id, telegram_id, telegram_name, linked_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET telegram_id = excluded.telegram_id, telegram_name = excluded.telegram_name,
			linked_at = excluded.linked_at`, uid, tg.ID, tg.Name, db.FormatTime(now))
		return err
	})
	return lu, err
}

// TelegramLinkOf returns the user's linked account, or nil when there is none.
func (s *Service) TelegramLinkOf(ctx context.Context, userID int64) (*TelegramLink, error) {
	var l TelegramLink
	var linked string
	err := s.DB.Read().QueryRowContext(ctx, `SELECT user_id, telegram_id, telegram_name, linked_at FROM telegram_links WHERE user_id = ?`,
		userID).Scan(&l.UserID, &l.TelegramID, &l.TelegramName, &linked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if l.LinkedAt, err = db.ParseTime(linked); err != nil {
		return nil, err
	}
	return &l, nil
}

// UnlinkTelegram removes the user's link and any token they hold. Unlinking a user who has none is
// not an error.
func (s *Service) UnlinkTelegram(ctx context.Context, userID int64) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM telegram_links WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM telegram_link_tokens WHERE user_id = ?`, userID)
		return err
	})
}

// telegramChannel returns the enabled Telegram channel with the lowest id: the bot the link names.
func (s *Service) telegramChannel(ctx context.Context) (Resolved, bool, error) {
	chans, err := s.Store.Enabled(ctx)
	if err != nil && chans == nil { // channels that cannot be read are skipped
		return Resolved{}, false, err
	}
	var out Resolved
	found := false
	for _, ch := range chans {
		if ch.Kind == Telegram && (!found || ch.ID < out.ID) {
			out, found = ch, true
		}
	}
	return out, found, nil
}

// BotName returns the username of the bot the link names. It asks Telegram once per token and
// keeps the answer; the token itself is only a key, hashed.
func (s *Service) BotName(ctx context.Context) (string, error) {
	ch, ok, err := s.telegramChannel(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNoTelegramChannel
	}
	key := hashToken(ch.Secret)
	s.mu.Lock()
	name, ok := s.botNames[key]
	s.mu.Unlock()
	if ok {
		return name, nil
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := s.bot(ch.Secret).call(ctx, "getMe", map[string]any{}, &me); err != nil {
		return "", err
	}
	if me.Username == "" {
		return "", failure("telegram getMe: no username", "telegram_http", "getMe")
	}
	s.mu.Lock()
	if s.botNames == nil {
		s.botNames = map[string]string{}
	}
	s.botNames[key] = me.Username
	s.mu.Unlock()
	return me.Username, nil
}

// HasTelegramChannel says whether an enabled Telegram channel exists, so the profile can offer a link.
func (s *Service) HasTelegramChannel(ctx context.Context) (bool, error) {
	_, ok, err := s.telegramChannel(ctx)
	return ok, err
}

// LinkURL is the deep link to the bot that carries a token.
func LinkURL(bot, token string) string { return "https://t.me/" + bot + "?start=" + token }

// acct is the Epiak account a Telegram id is linked to, for the acknowledgement's check.
type acct struct {
	linked   bool
	id       int64
	username string
	role     string
	language string
	disabled bool
}

// linkedAccount returns the account linked to a Telegram id, as it is in the database now.
func (s *Service) linkedAccount(ctx context.Context, telegramID int64) (acct, error) {
	var a acct
	err := s.DB.Read().QueryRowContext(ctx, `SELECT u.id, u.username, u.role, COALESCE(u.language, ''), u.disabled FROM telegram_links l
		JOIN users u ON u.id = l.user_id WHERE l.telegram_id = ?`, telegramID).Scan(&a.id, &a.username, &a.role, &a.language, &a.disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return acct{}, nil
	}
	if err != nil {
		return acct{}, err
	}
	a.linked = true
	return a, nil
}

// linkedOnly reads the setting that limits "I'm on it" to linked operators and administrators.
func (s *Service) linkedOnly(ctx context.Context) (bool, error) {
	var on bool
	err := s.DB.Read().QueryRowContext(ctx, `SELECT telegram_ack_linked_only FROM settings WHERE id = 1`).Scan(&on)
	return on, err
}

// handleLinkMessage answers a private /start on the bot: with a token it links the account, without
// one it says how. Messages in groups and any other text are ignored.
func (s *Service) handleLinkMessage(ctx context.Context, t *telegram, u tgUpdate) {
	m := u.Message
	if m == nil || m.From == nil || m.Chat.Type != "private" {
		return
	}
	cmd, arg, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
	if cmd != "/start" && !strings.HasPrefix(cmd, "/start@") {
		return
	}
	chat := strconv.FormatInt(m.Chat.ID, 10)
	reply := func(lang, code string, params map[string]any) {
		_, _ = t.send(ctx, chat, s.Renderer.Catalog.Message(lang, code, params), 0, nil)
	}
	token := strings.TrimSpace(arg)
	if token == "" {
		reply("en", "notify_link_help", nil)
		return
	}
	who := tgUser{ID: m.From.ID, Name: displayName(m.From.FirstName, m.From.LastName, m.From.Username)}
	lu, err := s.consumeLinkToken(ctx, token, who)
	switch {
	case errors.Is(err, ErrLinkExpired):
		reply("en", "notify_link_expired", nil)
	case errors.Is(err, ErrLinkTaken):
		reply("en", "notify_link_taken", nil)
	case err != nil:
		s.Log.Error("notify: linking a Telegram account", "err", err)
		reply("en", "notify_link_expired", nil)
	default:
		reply(lu.Language, "notify_link_done", map[string]any{"name": lu.Username})
		if s.Linked != nil {
			s.Linked(ctx, lu.ID, lu.Username, who.Name)
		}
		s.Log.Info("notify: Telegram account linked", slog.Int64("user", lu.ID))
	}
}

// displayName is how a Telegram account is named: its @username, else its name.
func displayName(first, last, username string) string {
	if username != "" {
		return "@" + username
	}
	return strings.TrimSpace(first + " " + last)
}
