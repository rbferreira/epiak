// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package notify sends incident notifications (spec 002; ADR-0005): it stores the channels,
// renders messages from templates, keeps a persistent delivery queue, and talks to Telegram and
// webhooks.
package notify

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("notify: not found")
	ErrNameTaken       = errors.New("notify: name already in use")
	ErrVersionConflict = errors.New("notify: changed by someone else")
)

// FieldError is a validation failure on one field. Code is a catalog code; Params fill it.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("notify: %s: %s", e.Field, e.Code) }

// Channel kinds.
const (
	Telegram = "telegram"
	Webhook  = "webhook"
	Email    = "email"
	Ntfy     = "ntfy"
	Discord  = "discord"
	Slack    = "slack"
)

// Mail security modes of an email channel.
const (
	SecurityStartTLS = "starttls"
	SecurityTLS      = "tls"
	SecurityNone     = "none"
)

// DefaultNtfyServer is the ntfy server of a channel that names none.
const DefaultNtfyServer = "https://ntfy.sh"

// Channel is a notification destination. Its secret is write-only: the bot token, the webhook
// secret, an email's password, an ntfy access token, or the webhook address of Discord and Slack
// (which is itself a credential). URL is the webhook's address or the ntfy server's; Host, Port,
// Security (starttls, tls or none), Username, From and To belong to email; Topic to ntfy.
type Channel struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Language  string            `json:"language"`
	ChatID    string            `json:"chat_id,omitempty"`
	URL       string            `json:"url,omitempty"`
	Host      string            `json:"host,omitempty"`
	Port      int               `json:"port,omitempty"`
	Security  string            `json:"security,omitempty"`
	Username  string            `json:"username,omitempty"`
	From      string            `json:"from,omitempty"`
	To        []string          `json:"to,omitempty"`
	Topic     string            `json:"topic,omitempty"`
	HasSecret bool              `json:"has_secret"`
	Templates map[string]string `json:"templates"`
	Enabled   bool              `json:"enabled"`
	Version   int64             `json:"version"`
	// QuietHours holds the incident messages below a severity while its window lasts (spec 080);
	// nil is never quiet.
	QuietHours *Quiet `json:"quiet_hours"`

	// ClearSecret asks Update to remove the stored secret of a kind whose secret is optional
	// (an email's password, an ntfy token). Not part of the channel's JSON.
	ClearSecret bool `json:"-"`
}

// Resolved is a channel with its secret opened, for sending.
type Resolved struct {
	Channel
	Secret string
}

type params struct {
	ChatID   string   `json:"chat_id,omitempty"`
	URL      string   `json:"url,omitempty"`
	Host     string   `json:"host,omitempty"`
	Port     int      `json:"port,omitempty"`
	Security string   `json:"security,omitempty"`
	Username string   `json:"username,omitempty"`
	From     string   `json:"from,omitempty"`
	To       []string `json:"to,omitempty"`
	Topic    string   `json:"topic,omitempty"`
	Quiet    *Quiet   `json:"quiet,omitempty"`
}

func (c *Channel) params() params {
	return params{ChatID: c.ChatID, URL: c.URL, Host: c.Host, Port: c.Port, Security: c.Security, Username: c.Username,
		From: c.From, To: c.To, Topic: c.Topic, Quiet: c.QuietHours}
}

func (c *Channel) setParams(p params) {
	c.ChatID, c.URL, c.Host, c.Port, c.Security, c.Username, c.From, c.To, c.Topic = p.ChatID, p.URL, p.Host, p.Port,
		p.Security, p.Username, p.From, p.To, p.Topic
	c.QuietHours = p.Quiet
}

// optionalSecret says whether a kind may have no secret at all.
func optionalSecret(kind string) bool { return kind == Email || kind == Ntfy }

// Store reads and writes channels.
type Store struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer
}

// NewStore returns a Store.
func NewStore(database *db.DB, clk clock.Clock, sealer *secrets.Sealer) *Store {
	return &Store{db: database, clock: clk, sealer: sealer}
}

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	chatPattern   = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
	tokenPattern  = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,}$`)
	variableRegex = regexp.MustCompile(`\{([a-z_]+)\}`)
)

// validate checks c and the new secret. hadSecret says whether one is stored.
func validate(c *Channel, secret string, hadSecret bool) error {
	if !namePattern.MatchString(c.Name) {
		return &FieldError{Field: "name", Code: "invalid_name"}
	}
	if c.Language == "" {
		c.Language = "en"
	}
	if c.Language != "en" && c.Language != "pt-BR" {
		return &FieldError{Field: "language", Code: "invalid_choice", Params: map[string]any{"field": "language", "allowed": "en, pt-BR"}}
	}
	switch c.Kind {
	case Telegram:
		c.URL = ""
		c.clearEmail()
		c.Topic = ""
		if !chatPattern.MatchString(c.ChatID) {
			return &FieldError{Field: "chat_id", Code: "invalid_chat_id"}
		}
		if secret == "" && !hadSecret {
			return &FieldError{Field: "secret", Code: "bot_token_required"}
		}
		if secret != "" && !tokenPattern.MatchString(secret) {
			return &FieldError{Field: "secret", Code: "invalid_bot_token"}
		}
	case Webhook:
		c.ChatID = ""
		c.clearEmail()
		c.Topic = ""
		if !validHTTPURL(c.URL) {
			return &FieldError{Field: "url", Code: "invalid_url"}
		}
		if secret != "" {
			return &FieldError{Field: "secret", Code: "webhook_secret_generated"}
		}
	case Email, Ntfy, Discord, Slack:
		if err := validateMore(c, secret, hadSecret); err != nil {
			return err
		}
	default:
		return &FieldError{Field: "kind", Code: "invalid_choice", Params: map[string]any{"field": "kind", "allowed": "telegram, webhook, email, ntfy, discord, slack"}}
	}
	if c.QuietHours != nil {
		if err := c.QuietHours.normalize(); err != nil {
			return err
		}
	}
	if c.Templates == nil {
		c.Templates = map[string]string{}
	}
	if c.Kind == Webhook && len(c.Templates) > 0 {
		return &FieldError{Field: "templates", Code: "webhook_no_templates"}
	}
	for event, text := range c.Templates {
		if err := ValidateTemplate(event, text); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTemplate checks that event exists and text uses only known variables.
func ValidateTemplate(event, text string) error {
	if !isEvent(event) {
		return &FieldError{Field: "templates", Code: "unknown_template_event", Params: map[string]any{"name": event}}
	}
	if strings.TrimSpace(text) == "" || len(text) > 2000 {
		return &FieldError{Field: "templates." + event, Code: "invalid_template"}
	}
	for _, m := range variableRegex.FindAllStringSubmatch(text, -1) {
		if !isVariable(m[1]) {
			return &FieldError{Field: "templates." + event, Code: "unknown_template_variable", Params: map[string]any{"name": m[1]}}
		}
	}
	return nil
}

func secretAD(id int64) []byte { return []byte("channels/" + strconv.FormatInt(id, 10)) }

// generateSecret makes a webhook secret: 32 random bytes, base64url (research R10).
func generateSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Create stores a new channel. For a webhook it returns the generated secret, to be shown once.
func (s *Store) Create(ctx context.Context, c Channel, secret string) (Channel, string, error) {
	var id int64
	var once string
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, once, err = s.CreateTx(ctx, tx, c, secret)
		return err
	})
	if err != nil {
		return Channel{}, "", err
	}
	got, err := s.Get(ctx, id)
	return got, once, err
}

// CreateTx is Create inside the caller's transaction; it returns the id and a generated secret.
func (s *Store) CreateTx(ctx context.Context, tx *sql.Tx, c Channel, secret string) (int64, string, error) {
	if err := validate(&c, secret, false); err != nil {
		return 0, "", err
	}
	var once string
	if c.Kind == Webhook {
		var err error
		if once, err = generateSecret(); err != nil {
			return 0, "", err
		}
		secret = once
	}
	p, _ := json.Marshal(c.params())
	t, _ := json.Marshal(c.Templates)
	now := db.FormatTime(s.clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO channels (name, kind, language, params, secret, templates, enabled,
		created_at, updated_at) VALUES (?, ?, ?, ?, x'', ?, ?, ?, ?)`, c.Name, c.Kind, c.Language, string(p), string(t),
		c.Enabled, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return 0, "", ErrNameTaken
	}
	if err != nil {
		return 0, "", fmt.Errorf("notify: create channel: %w", err)
	}
	id, _ := res.LastInsertId()
	if secret == "" { // an optional secret left out: the column stays empty, and has_secret false
		return id, once, nil
	}
	sealed, err := s.sealer.Seal([]byte(secret), secretAD(id))
	if err != nil {
		return 0, "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE channels SET secret = ? WHERE id = ?`, sealed, id); err != nil {
		return 0, "", fmt.Errorf("notify: create channel: %w", err)
	}
	return id, once, nil
}

// Update replaces a channel whose version is still c.Version; its kind cannot change. An empty
// secret keeps the stored one. regenerate replaces a webhook's secret, returned once.
func (s *Store) Update(ctx context.Context, c Channel, secret string, regenerate bool) (Channel, string, error) {
	var once string
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		once, err = s.UpdateTx(ctx, tx, c, secret, regenerate)
		return err
	})
	if err != nil {
		return Channel{}, "", err
	}
	got, err := s.Get(ctx, c.ID)
	return got, once, err
}

// UpdateTx is Update inside the caller's transaction.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, c Channel, secret string, regenerate bool) (string, error) {
	cur, sealed, err := s.get(ctx, tx, c.ID)
	if err != nil {
		return "", err
	}
	c.Kind = cur.Kind
	if err := validate(&c, secret, true); err != nil {
		return "", err
	}
	var once string
	switch {
	case regenerate && c.Kind == Webhook:
		if once, err = generateSecret(); err != nil {
			return "", err
		}
		secret = once
	case regenerate:
		return "", &FieldError{Field: "regenerate_secret", Code: "webhook_only"}
	}
	removing := c.ClearSecret && optionalSecret(c.Kind)
	if secret == "" && len(sealed) > 0 && !removing && !sameEndpoint(cur, c) {
		return "", &FieldError{Field: "secret", Code: "new_address_needs_secret"}
	}
	if secret != "" {
		if sealed, err = s.sealer.Seal([]byte(secret), secretAD(c.ID)); err != nil {
			return "", err
		}
	}
	p, _ := json.Marshal(c.params())
	t, _ := json.Marshal(c.Templates)
	// The secret is written apart, so that "no secret" is the empty column and never a NULL.
	res, err := tx.ExecContext(ctx, `UPDATE channels SET name = ?, language = ?, params = ?, templates = ?,
		enabled = ?, version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		c.Name, c.Language, string(p), string(t), c.Enabled, db.FormatTime(s.clock.Now()), c.ID, c.Version)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return "", ErrNameTaken
	}
	if err != nil {
		return "", fmt.Errorf("notify: update channel: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrVersionConflict
	}
	switch {
	case secret != "":
		_, err = tx.ExecContext(ctx, `UPDATE channels SET secret = ? WHERE id = ?`, sealed, c.ID)
	case c.ClearSecret && optionalSecret(c.Kind):
		_, err = tx.ExecContext(ctx, `UPDATE channels SET secret = x'' WHERE id = ?`, c.ID)
	}
	if err != nil {
		return "", fmt.Errorf("notify: update channel: %w", err)
	}
	return once, nil
}

// sameEndpoint says whether next still sends the stored secret where cur did (spec 082, E3): an
// e-mail password to the same host and port, an ntfy token to the same server. A Telegram bot
// token only ever goes to Telegram, a webhook's secret only signs and is never sent, and the secret
// of Discord and Slack is the address itself.
func sameEndpoint(cur, next Channel) bool {
	switch next.Kind {
	case Email:
		return strings.EqualFold(cur.Host, next.Host) && cur.Port == next.Port
	case Ntfy:
		return secrets.SameEndpoint(cur.URL, next.URL)
	}
	return true
}

// Delete removes a channel whose version is still version, with its pending deliveries.
func (s *Store) Delete(ctx context.Context, id, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, _, err := s.get(ctx, tx, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ? AND version = ?`, id, version)
		if err != nil {
			return fmt.Errorf("notify: delete channel: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
}

const channelColumns = `id, name, kind, language, params, secret, templates, enabled, version`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Get returns one channel.
func (s *Store) Get(ctx context.Context, id int64) (Channel, error) {
	c, _, err := s.get(ctx, s.db.Read(), id)
	return c, err
}

// GetByName returns one channel by name.
func (s *Store) GetByName(ctx context.Context, name string) (Channel, error) {
	c, _, err := scanChannel(s.db.Read().QueryRowContext(ctx, `SELECT `+channelColumns+` FROM channels WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	return c, err
}

func (s *Store) get(ctx context.Context, q querier, id int64) (Channel, []byte, error) {
	c, sealed, err := scanChannel(q.QueryRowContext(ctx, `SELECT `+channelColumns+` FROM channels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, nil, ErrNotFound
	}
	return c, sealed, err
}

func scanChannel(row interface{ Scan(...any) error }) (Channel, []byte, error) {
	var c Channel
	var p, t string
	var sealed []byte
	if err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Language, &p, &sealed, &t, &c.Enabled, &c.Version); err != nil {
		return c, nil, err
	}
	var pp params
	if err := json.Unmarshal([]byte(p), &pp); err != nil {
		return c, nil, fmt.Errorf("notify: channel %s params: %w", c.Name, err)
	}
	c.setParams(pp)
	if err := json.Unmarshal([]byte(t), &c.Templates); err != nil {
		return c, nil, fmt.Errorf("notify: channel %s templates: %w", c.Name, err)
	}
	c.HasSecret = len(sealed) > 0
	return c, sealed, nil
}

// List returns every channel, ordered by name.
func (s *Store) List(ctx context.Context) ([]Channel, error) {
	rs, err := s.list(ctx, false)
	out := make([]Channel, len(rs))
	for i, r := range rs {
		out[i] = r.Channel
	}
	return out, err
}

// Enabled returns the enabled channels with their secrets, for sending. A channel that cannot be
// read (a secret that does not open, damaged parameters) is left out and named in the error, which
// then comes with the others: a non-nil list with an error means some were skipped; a nil list
// with an error means the read itself failed.
func (s *Store) Enabled(ctx context.Context) ([]Resolved, error) { return s.list(ctx, true) }

// Resolve returns one channel with its secret, for a test message.
func (s *Store) Resolve(ctx context.Context, id int64) (Resolved, error) {
	c, sealed, err := s.get(ctx, s.db.Read(), id)
	if err != nil {
		return Resolved{}, err
	}
	plain, err := s.open(c, sealed)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Channel: c, Secret: plain}, nil
}

// open decrypts a channel's secret; a channel without one has the empty secret.
func (s *Store) open(c Channel, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	plain, err := s.sealer.Open(sealed, secretAD(c.ID))
	if err != nil {
		return "", fmt.Errorf("notify: channel %s secret: %w", c.Name, err)
	}
	return string(plain), nil
}

func (s *Store) list(ctx context.Context, enabledOnly bool) ([]Resolved, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+channelColumns+` FROM channels WHERE ? = 0 OR enabled = 1 ORDER BY name`, enabledOnly)
	if err != nil {
		return nil, fmt.Errorf("notify: list channels: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Resolved{}
	var skipped []error
	for rows.Next() {
		c, sealed, err := scanChannel(rows)
		if err != nil {
			if enabledOnly && c.ID != 0 { // the row was read, its content is bad: the other channels go on
				skipped = append(skipped, err)
				continue
			}
			return nil, err
		}
		r := Resolved{Channel: c}
		if enabledOnly {
			plain, err := s.open(c, sealed)
			if err != nil {
				skipped = append(skipped, err)
				continue
			}
			r.Secret = plain
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, errors.Join(skipped...)
}
