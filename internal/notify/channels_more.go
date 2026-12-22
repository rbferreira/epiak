// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"net/mail"
	"net/url"
	"regexp"
	"strings"
)

// The channel kinds of spec 037: email (SMTP), ntfy, Discord and Slack.

var (
	hostPattern  = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$|^[0-9A-Fa-f:]{2,45}$`)
	topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// An ntfy access token goes in a header: no space, no control character.
	ntfyTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{1,512}$`)
)

// maxRecipients bounds an email channel's list of recipients.
const maxRecipients = 20

// validHTTPURL says whether raw is an http or https address with a host and no user:password@
// (the rule of the webhook; a credential in the address would end up in logs and exports).
func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

func (c *Channel) clearEmail() {
	c.Host, c.Port, c.Security, c.Username, c.From, c.To = "", 0, "", "", "", nil
}

// DefaultSMTPPort is the usual SMTP port of a security mode.
func DefaultSMTPPort(security string) int {
	switch security {
	case SecurityTLS:
		return 465
	case SecurityNone:
		return 25
	}
	return 587
}

// validateMore checks the kinds of spec 037, normalising what has a default.
func validateMore(c *Channel, secret string, hadSecret bool) error {
	c.ChatID = ""
	if c.ClearSecret && !optionalSecret(c.Kind) {
		return &FieldError{Field: "secret", Code: "channel_secret_required"}
	}
	switch c.Kind {
	case Email:
		c.URL, c.Topic = "", ""
		return validateEmail(c, secret)
	case Ntfy:
		c.clearEmail()
		return validateNtfy(c, secret)
	}
	// Discord and Slack: the webhook address is the secret.
	c.URL, c.Topic = "", ""
	c.clearEmail()
	if secret == "" && !hadSecret {
		return &FieldError{Field: "secret", Code: "channel_secret_required"}
	}
	if secret != "" && !validHTTPURL(secret) {
		return &FieldError{Field: "secret", Code: "invalid_webhook_url"}
	}
	return nil
}

func validateEmail(c *Channel, secret string) error {
	if !hostPattern.MatchString(c.Host) {
		return &FieldError{Field: "host", Code: "invalid_address"}
	}
	if c.Security == "" {
		c.Security = SecurityStartTLS
	}
	switch c.Security {
	case SecurityStartTLS, SecurityTLS, SecurityNone:
	default:
		return &FieldError{Field: "security", Code: "invalid_choice", Params: map[string]any{"field": "security", "allowed": "starttls, tls, none"}}
	}
	if c.Port == 0 {
		c.Port = DefaultSMTPPort(c.Security)
	}
	if c.Port < 1 || c.Port > 65535 {
		return &FieldError{Field: "port", Code: "invalid_port"}
	}
	c.Username = strings.TrimSpace(c.Username)
	if c.Username != "" && c.Security == SecurityNone {
		// A password over a connection nobody protects is a choice this form does not offer.
		return &FieldError{Field: "security", Code: "smtp_auth_needs_tls"}
	}
	if secret != "" && c.Username == "" {
		return &FieldError{Field: "username", Code: "smtp_password_needs_username"}
	}
	from, err := mail.ParseAddress(strings.TrimSpace(c.From))
	if err != nil {
		return &FieldError{Field: "from", Code: "invalid_email", Params: map[string]any{"address": c.From}}
	}
	c.From = from.Address
	if len(c.To) == 0 || len(c.To) > maxRecipients {
		return &FieldError{Field: "to", Code: "email_to_count", Params: map[string]any{"max": maxRecipients}}
	}
	to := make([]string, 0, len(c.To))
	for _, raw := range c.To {
		a, err := mail.ParseAddress(strings.TrimSpace(raw))
		if err != nil {
			return &FieldError{Field: "to", Code: "invalid_email", Params: map[string]any{"address": raw}}
		}
		to = append(to, a.Address)
	}
	c.To = to
	return nil
}

// minPublicTopic is the shortest topic on the public ntfy server, where the name is the only
// protection: anyone who knows it reads the alerts. An older, shorter one keeps working until the
// channel is edited.
const minPublicTopic = 8

// onPublicNtfy says whether a channel's server is the public one: none named, or ntfy.sh itself.
func onPublicNtfy(server string) bool {
	if server == "" {
		return true
	}
	u, err := url.Parse(server)
	return err == nil && strings.EqualFold(u.Hostname(), "ntfy.sh")
}

func validateNtfy(c *Channel, secret string) error {
	c.URL = strings.TrimSuffix(strings.TrimSpace(c.URL), "/")
	if c.URL != "" && !validHTTPURL(c.URL) {
		return &FieldError{Field: "url", Code: "invalid_url"}
	}
	if !topicPattern.MatchString(c.Topic) {
		return &FieldError{Field: "topic", Code: "invalid_topic"}
	}
	if len(c.Topic) < minPublicTopic && onPublicNtfy(c.URL) {
		return &FieldError{Field: "topic", Code: "topic_too_short_public", Params: map[string]any{"min": minPublicTopic}}
	}
	if secret != "" && !ntfyTokenPattern.MatchString(secret) {
		return &FieldError{Field: "secret", Code: "invalid_ntfy_token"}
	}
	return nil
}
