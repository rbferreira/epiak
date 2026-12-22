// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/server"
)

// Spec 061: a user links their own Telegram account from the profile (Link Telegram).

func (a *API) registerTelegram() {
	a.handle("GET", "/me/telegram", access{perm: auth.PermRead}, a.telegramLink)
	a.handle("POST", "/me/telegram/link", access{perm: auth.PermRead, sessionOnly: true, reauth: reauthAlways}, a.telegramLinkStart)
	a.handle("DELETE", "/me/telegram", access{perm: auth.PermRead, sessionOnly: true}, a.telegramUnlink)
}

// telegramLinkView is the user's link state for the profile.
type telegramLinkView struct {
	Linked       bool       `json:"linked"`
	TelegramName string     `json:"telegram_name,omitempty"`
	LinkedAt     *time.Time `json:"linked_at,omitempty"`
	Channel      bool       `json:"channel"` // an enabled Telegram channel exists, so a link can be made
}

func (a *API) telegramLink(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	ctx := r.Context()
	link, err := a.Notify.TelegramLinkOf(ctx, p.User.ID)
	if err != nil {
		return err
	}
	channel, err := a.Notify.HasTelegramChannel(ctx)
	if err != nil {
		return err
	}
	out := telegramLinkView{Channel: channel}
	if link != nil {
		out.Linked, out.TelegramName, out.LinkedAt = true, link.TelegramName, &link.LinkedAt
	}
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) telegramLinkStart(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	ctx := r.Context()
	bot, err := a.Notify.BotName(ctx)
	if errors.Is(err, notify.ErrNoTelegramChannel) {
		return server.Errorf(http.StatusConflict, "telegram_no_channel", nil)
	}
	if err != nil {
		a.Log.WarnContext(ctx, "telegram: reading the bot's name", "err", err)
		return server.Errorf(http.StatusBadGateway, "telegram_unavailable", nil)
	}
	token, expires, err := a.Notify.IssueLinkToken(ctx, p.User.ID)
	if err != nil {
		return err
	}
	server.WriteJSON(w, http.StatusCreated, map[string]any{"url": notify.LinkURL(bot, token), "expires_at": expires})
	return nil
}

func (a *API) telegramUnlink(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	if err := writable(p); err != nil {
		return err
	}
	if err := a.Notify.UnlinkTelegram(r.Context(), p.User.ID); err != nil {
		return err
	}
	a.record(r.Context(), r, p, "telegram.unlink", "user "+p.User.Username, nil)
	w.WriteHeader(http.StatusNoContent)
	return nil
}
