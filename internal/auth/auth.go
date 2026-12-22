// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package auth handles who may do what: users and roles, passwords, sessions, API tokens and
// login throttling (spec 001, FR-002 to FR-009; research R10).
package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors returned to the API layer, which maps them to codes.
var (
	ErrInvalidCredentials = errors.New("auth: invalid username or password")
	ErrPasswordTooShort   = errors.New("auth: password too short")
	ErrNotFound           = errors.New("auth: not found")
	ErrVersionConflict    = errors.New("auth: changed by someone else")
	ErrLastAdmin          = errors.New("auth: the last enabled administrator cannot be removed")
	ErrNameTaken          = errors.New("auth: name already in use")
	ErrInvalidInput       = errors.New("auth: invalid input")
	ErrUnauthenticated    = errors.New("auth: not authenticated")

	// Spec 089: two-factor sign-in.
	ErrInvalidCode       = errors.New("auth: wrong or used code")
	ErrSignInExpired     = errors.New("auth: the sign-in expired; start again with the password")
	ErrTwoFactorOn       = errors.New("auth: two-factor is already on")
	ErrTwoFactorNotSetUp = errors.New("auth: two-factor was not set up")
	ErrTwoFactorOff      = errors.New("auth: two-factor is off")
	ErrTwoFactorRequired = errors.New("auth: two-factor is required for this account")
	ErrTwoFactorFirst    = errors.New("auth: turn on two-factor for your own account first")
)

// ThrottledError means too many failed logins; try again after RetryAfter.
type ThrottledError struct{ RetryAfter time.Duration }

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("auth: too many failed logins, retry in %s", e.RetryAfter.Round(time.Second))
}

// Role is a user's fixed role (spec assumption: no custom roles in v1).
type Role string

// The three roles.
const (
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
)

// Valid reports whether r is one of the three roles.
func (r Role) Valid() bool { return r == RoleAdmin || r == RoleOperator || r == RoleViewer }

// Permission is what an operation requires.
type Permission int

// Permissions, each implied by the next.
const (
	PermRead    Permission = iota // see anything
	PermOperate                   // acknowledge incidents, manage maintenance (later specs)
	PermAdmin                     // change configuration, users, backups
)

func (r Role) allows(p Permission) bool {
	switch r {
	case RoleAdmin:
		return true
	case RoleOperator:
		return p <= PermOperate
	case RoleViewer:
		return p == PermRead
	}
	return false
}

// Scope limits what an API token can do, never beyond its owner's role.
type Scope string

// Token scopes.
const (
	ScopeRead      Scope = "read"
	ScopeReadWrite Scope = "read-write"
)

// User is an account, without its password hash.
type User struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	Role               Role   `json:"role"`
	Language           string `json:"language,omitempty"`
	UTC                bool   `json:"utc"` // show times in UTC on screen (spec 004)
	MustChangePassword bool   `json:"must_change_password"`
	Disabled           bool   `json:"disabled"`
	TwoFactor          bool   `json:"two_factor"` // signs in with a code after the password (spec 089)
	Version            int64  `json:"version"`
}

// Principal is the authenticated caller of a request.
type Principal struct {
	User      User
	TokenID   int64  // 0 for a session
	TokenName string // the token's name; empty for a session
	Scope     Scope  // ScopeReadWrite for a session
	CSRFToken string // sessions only
	Panel     int64  // a panel access (spec 004): reads what its content shows only; 0 for users and tokens
	// PanelContent is what that panel shows (spec 024): "overview", "charts" or "charts_alerts".
	PanelContent string

	// Spec 089, sessions only.
	SessionID    string    // the session's public id, the only one ever shown
	ReauthUntil  time.Time // the end of the re-authentication window; zero: closed
	SecondFactor string    // how the session's sign-in passed the second step: "totp", "recovery" or ""
	// MustSetUp: the policy requires two-factor of this user, who has not turned it on; the session
	// reaches only the set-up.
	MustSetUp bool

	// Agent is the agent whose plan, approved by this person, runs as them (spec 114): the audit
	// log names both. Empty for everything else.
	Agent string
}

// clockSlack is how far a stored time may be ahead of now before it is read as written before the
// clock stepped back: the small corrections a synchronized clock makes are not a step.
const clockSlack = time.Minute

// Reauthenticated reports whether a session's re-authentication window is open at now. One ending
// further away than the longest window was opened before the clock stepped back (#668).
func (p Principal) Reauthenticated(now time.Time) bool {
	return p.TokenID == 0 && p.Panel == 0 && now.Before(p.ReauthUntil) && p.ReauthUntil.Sub(now) <= ReauthWindow+clockSlack
}

// Allows reports whether the caller may perform an operation needing p. A user who must change
// their password may do nothing until they do; the API checks that separately so it can say why.
func (p Principal) Allows(perm Permission) bool {
	if p.Scope == ScopeRead && perm > PermRead {
		return false
	}
	return p.User.Role.allows(perm)
}

// Service implements authentication on the configuration database.
type Service struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer // seals the TOTP secrets (spec 089)

	sessionIdle     time.Duration
	sessionAbsolute time.Duration
	reauth          time.Duration // the re-authentication window; 0: ReauthWindow
}

// MinReauthWindow is the shortest re-authentication window a start-up option may set.
const MinReauthWindow = 10 * time.Second

// SetReauthWindow shortens the re-authentication window (EPIAK_REAUTH_WINDOW, for browser tests
// and stricter installations). It can only shorten it: a longer one is ReauthWindow.
func (s *Service) SetReauthWindow(d time.Duration) {
	s.reauth = min(max(d, MinReauthWindow), ReauthWindow)
}

func (s *Service) reauthWindow() time.Duration {
	if s.reauth == 0 {
		return ReauthWindow
	}
	return s.reauth
}

// Session limits (spec assumption).
const (
	DefaultSessionIdle     = 12 * time.Hour
	DefaultSessionAbsolute = 7 * 24 * time.Hour
)

// New returns a Service.
func New(database *db.DB, clk clock.Clock, sealer *secrets.Sealer) *Service {
	return &Service{db: database, clock: clk, sealer: sealer, sessionIdle: DefaultSessionIdle, sessionAbsolute: DefaultSessionAbsolute}
}

// DefaultAdminName is the first account's name. Without an unattended password it starts with a
// random one-time password, which can only be used to set a new one (Principle VI).
const DefaultAdminName = "admin"

// FirstStart is what Bootstrap did at this start.
type FirstStart struct {
	Created bool // the first administrator was created now
	// Username is the account the one-time password belongs to.
	Username string
	// OneTimePassword is set while the first administrator still has to choose a password: a new
	// random password replaced the previous one, and must be shown to the person once. It is
	// stored only as a hash.
	OneTimePassword string
}

// Bootstrap creates the first administrator when there are no users. With unattendedPassword it
// uses that password and forces no change. Otherwise the administrator gets a random one-time
// password and must change it at the first login; while that has not happened, every start
// replaces the one-time password, so a lost log never locks the owner out and a password once
// seen in an old log no longer works.
func (s *Service) Bootstrap(ctx context.Context, unattendedPassword string) (FirstStart, error) {
	var n int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return FirstStart{}, fmt.Errorf("auth: count users: %w", err)
	}
	if n > 0 {
		return s.renewOneTimePassword(ctx)
	}
	pw, mustChange := unattendedPassword, false
	if unattendedPassword != "" {
		if err := ValidatePassword(unattendedPassword); err != nil {
			return FirstStart{}, err
		}
	} else {
		pw, mustChange = rand.Text(), true
	}
	hash, err := hashPassword(pw)
	if err != nil {
		return FirstStart{}, err
	}
	now := s.now()
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, role, must_change_password, created_at, updated_at)
			VALUES (?, ?, 'admin', ?, ?, ?)`, DefaultAdminName, hash, mustChange, now, now)
		return err
	})
	if err != nil {
		return FirstStart{}, fmt.Errorf("auth: create the first administrator: %w", err)
	}
	fs := FirstStart{Created: true, Username: DefaultAdminName}
	if mustChange {
		fs.OneTimePassword = pw
	}
	return fs, nil
}

// renewOneTimePassword gives a new one-time password to the administrator who still has to
// change theirs. Only the first administrator is ever created with must_change_password, so this
// finds at most one account; an installation set up already finds none and changes nothing.
func (s *Service) renewOneTimePassword(ctx context.Context) (FirstStart, error) {
	var id int64
	var name string
	err := s.db.Read().QueryRowContext(ctx, `SELECT id, username FROM users WHERE must_change_password = 1 AND role = 'admin'
		ORDER BY id LIMIT 1`).Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return FirstStart{}, nil
	}
	if err != nil {
		return FirstStart{}, fmt.Errorf("auth: first administrator: %w", err)
	}
	pw := rand.Text()
	hash, err := hashPassword(pw)
	if err != nil {
		return FirstStart{}, err
	}
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ? AND must_change_password = 1`, hash, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
		return err
	})
	if err != nil {
		return FirstStart{}, fmt.Errorf("auth: renew the one-time password: %w", err)
	}
	return FirstStart{OneTimePassword: pw, Username: name}, nil
}

// now is the current time in the stored format.
func (s *Service) now() string { return formatTime(s.clock.Now()) }

func formatTime(t time.Time) string { return db.FormatTime(t) }

func parseTime(v string) (time.Time, error) { return db.ParseTime(v) }

// userColumns lists the user columns that scanUser reads, qualified with alias (such as "u.")
// for joins.
func userColumns(alias string) string {
	return fmt.Sprintf("%[1]sid, %[1]susername, %[1]srole, COALESCE(%[1]slanguage, ''), %[1]sutc, %[1]smust_change_password, %[1]sdisabled, %[1]stotp_enabled, %[1]sversion", alias)
}

// userFields are the destinations of userColumns, in order.
func userFields(u *User) []any {
	return []any{&u.ID, &u.Username, &u.Role, &u.Language, &u.UTC, &u.MustChangePassword, &u.Disabled, &u.TwoFactor, &u.Version}
}

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(userFields(&u)...)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}
