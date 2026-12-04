// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package hostaccess keeps the SSH accesses an administrator gives the AI to hosts (spec 104,
// User Story 1): a user, a key sealed like every other secret, the hosts chosen one by one with
// the host key approved for each, and what the AI may do there. The private key leaves the store
// only into the SSH client's memory (ssh.go).
package hostaccess

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Modes: what the AI may do with an access (User Story 1, scenario 2).
const (
	Diagnose   = "diagnose"    // the user has no sudo: a deep diagnosis only
	RepairAsk  = "repair_ask"  // sudo; every repair waits for a person
	RepairAuto = "repair_auto" // sudo; safe repairs run by themselves
)

// Errors.
var (
	ErrNotFound        = errors.New("hostaccess: not found")
	ErrVersionConflict = errors.New("hostaccess: version conflict")
	ErrOff             = errors.New("hostaccess: the feature is off")
	ErrNoAccess        = errors.New("hostaccess: no access for this host")
)

// FieldError is a value refused, with the field and a catalog code.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("hostaccess: %s: %s", e.Field, e.Code) }

func fieldErr(field, code string, params map[string]any) error {
	return &FieldError{Field: field, Code: code, Params: params}
}

// Settings is the feature's switch.
type Settings struct {
	Enabled bool  `json:"enabled"`
	Version int64 `json:"version"`
}

// Host is one host of an access, as the API shows it.
type Host struct {
	Name          string     `json:"name"`
	HostKey       string     `json:"host_key"`      // the approved SHA256 fingerprint; "" until one is
	HostKeyType   string     `json:"host_key_type"` // ssh-ed25519…
	ApprovedBy    string     `json:"approved_by,omitempty"`
	ApprovedAt    *time.Time `json:"approved_at,omitempty"`
	TestedAt      *time.Time `json:"tested_at,omitempty"`
	TestUser      string     `json:"test_user,omitempty"`
	TestSudo      *bool      `json:"test_sudo,omitempty"`
	TestSystem    string     `json:"test_system,omitempty"`
	EffectiveMode string     `json:"effective_mode"` // the access' mode, or diagnose where the user has no sudo
	address       string
	hostID        int64
}

// Access is an access as the API shows it: the public key, never the private one.
type Access struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	User      string    `json:"user"`
	Port      int       `json:"port"`
	Mode      string    `json:"mode"`
	PublicKey string    `json:"public_key"` // the authorized_keys line
	Hosts     []Host    `json:"hosts"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
}

// Input is an access to create or change. PrivateKey, when set on create, is used instead of a new
// key; on change it replaces the key (and so the public key to paste).
type Input struct {
	Name       string   `json:"name"`
	User       string   `json:"user"`
	Port       int      `json:"port"`
	Mode       string   `json:"mode"`
	Hosts      []string `json:"hosts"`
	PrivateKey *string  `json:"private_key,omitempty"`
}

// Store keeps the accesses.
type Store struct {
	DB     *db.DB
	Clock  clock.Clock
	Sealer *secrets.Sealer
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

const (
	maxName = 100
	maxKey  = 16 << 10
)

func keyAD(id int64) []byte { return []byte("hostaccess/" + strconv.FormatInt(id, 10)) }

// clean validates in.
func (in *Input) clean() error {
	in.Name, in.User, in.Mode = strings.TrimSpace(in.Name), strings.TrimSpace(in.User), strings.TrimSpace(in.Mode)
	switch {
	case in.Name == "":
		return fieldErr("name", "host_access_name_required", nil)
	case utf8.RuneCountInString(in.Name) > maxName:
		return fieldErr("name", "host_access_too_long", map[string]any{"max": maxName})
	case in.User == "root":
		return fieldErr("user", "host_access_no_root", nil)
	case !userRe.MatchString(in.User):
		return fieldErr("user", "host_access_bad_user", nil)
	case in.Mode != Diagnose && in.Mode != RepairAsk && in.Mode != RepairAuto:
		return fieldErr("mode", "invalid_choice", map[string]any{"allowed": "diagnose, repair_ask, repair_auto"})
	case len(in.Hosts) == 0:
		return fieldErr("hosts", "host_access_no_hosts", nil)
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Port < 1 || in.Port > 65535 {
		return fieldErr("port", "out_of_range", map[string]any{"min": 1, "max": 65535})
	}
	seen := map[string]bool{}
	hosts := in.Hosts[:0]
	for _, h := range in.Hosts {
		h = strings.TrimSpace(h)
		if h != "" && !seen[h] {
			seen[h] = true
			hosts = append(hosts, h)
		}
	}
	in.Hosts = hosts
	if len(hosts) == 0 {
		return fieldErr("hosts", "host_access_no_hosts", nil)
	}
	if in.PrivateKey != nil {
		k := strings.TrimSpace(*in.PrivateKey)
		if len(k) > maxKey {
			return fieldErr("private_key", "host_access_too_long", map[string]any{"max": maxKey})
		}
		if _, err := ssh.ParsePrivateKey([]byte(k)); err != nil {
			var pp *ssh.PassphraseMissingError
			if errors.As(err, &pp) {
				return fieldErr("private_key", "host_access_key_passphrase", nil)
			}
			return fieldErr("private_key", "host_access_bad_key", nil)
		}
		in.PrivateKey = &k
	}
	return nil
}

// NeedsSudo says whether a mode needs the user to have sudo.
func NeedsSudo(mode string) bool { return mode == RepairAsk || mode == RepairAuto }

// newKey makes an Ed25519 key pair: the private key in OpenSSH form, and the authorized_keys line.
func newKey() (private []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, "epiak")
	if err != nil {
		return nil, "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", err
	}
	return pem.EncodeToMemory(block), authorizedLine(sp), nil
}

func authorizedLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " epiak"
}

// publicOf is the authorized_keys line of a pasted private key.
func publicOf(private string) (string, error) {
	s, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		return "", err
	}
	return authorizedLine(s.PublicKey()), nil
}

// Feature is the name of the switch in ai_features (spec 104, FR-001): an administrator turns it
// on through the AI settings, which need a provider.
const Feature = "host_investigation"

// Settings returns the switch.
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	err := s.DB.Read().QueryRowContext(ctx, `SELECT enabled, version FROM ai_features WHERE feature = ?`, Feature).
		Scan(&st.Enabled, &st.Version)
	return st, err
}

// enable is the tests' way to switch the feature on without a provider.
func (s *Store) enable(ctx context.Context) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE ai_features SET enabled = 1 WHERE feature = ?`, Feature)
		return err
	})
}

// List returns every access, by name.
func (s *Store) List(ctx context.Context) ([]Access, error) {
	return s.accesses(ctx, s.DB.Read(), "")
}

// Get returns one access.
func (s *Store) Get(ctx context.Context, id int64) (Access, error) {
	return s.get(ctx, s.DB.Read(), id)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) get(ctx context.Context, q querier, id int64) (Access, error) {
	list, err := s.accesses(ctx, q, "WHERE id = ?", id)
	if err != nil {
		return Access{}, err
	}
	if len(list) == 0 {
		return Access{}, ErrNotFound
	}
	return list[0], nil
}

// accesses reads the accesses where says, by name, with their hosts: two queries however many
// there are (#383).
func (s *Store) accesses(ctx context.Context, q querier, where string, args ...any) ([]Access, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, username, port, mode, public_key, version, created_at, created_by,
		updated_at, updated_by FROM host_accesses `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	out := []Access{}
	at := map[int64]int{}
	for rows.Next() {
		var a Access
		var created, updated string
		if err := rows.Scan(&a.ID, &a.Name, &a.User, &a.Port, &a.Mode, &a.PublicKey, &a.Version, &created, &a.CreatedBy,
			&updated, &a.UpdatedBy); err != nil {
			_ = rows.Close()
			return nil, err
		}
		a.CreatedAt, _ = db.ParseTime(created)
		a.UpdatedAt, _ = db.ParseTime(updated)
		a.Hosts = []Host{}
		at[a.ID] = len(out)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	hostWhere := ""
	if where != "" {
		hostWhere = "WHERE x.access_id IN (SELECT id FROM host_accesses " + where + ")"
	}
	rows, err = q.QueryContext(ctx, `SELECT x.access_id, h.id, h.name, h.address, IFNULL(x.host_key, ''), IFNULL(x.host_key_type, ''),
		IFNULL(x.approved_by, ''), x.approved_at, x.tested_at, IFNULL(x.test_user, ''), x.test_sudo, IFNULL(x.test_system, '')
		FROM host_access_hosts x JOIN hosts h ON h.id = x.host_id `+hostWhere+` ORDER BY h.name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h Host
		var access int64
		var approved, tested sql.NullString
		var sudo sql.NullBool
		if err := rows.Scan(&access, &h.hostID, &h.Name, &h.address, &h.HostKey, &h.HostKeyType, &h.ApprovedBy, &approved, &tested,
			&h.TestUser, &sudo, &h.TestSystem); err != nil {
			return nil, err
		}
		i, ok := at[access]
		if !ok {
			continue // an access added between the two reads
		}
		h.ApprovedAt, h.TestedAt = timeOf(approved), timeOf(tested)
		if sudo.Valid {
			v := sudo.Bool
			h.TestSudo = &v
		}
		h.EffectiveMode = effective(out[i].Mode, h.TestSudo)
		out[i].Hosts = append(out[i].Hosts, h)
	}
	return out, rows.Err()
}

// effective is the mode the AI gets on a host: the access' own, or only diagnose where the user
// cannot use sudo, or where nobody tested yet whether it can.
func effective(mode string, sudo *bool) string {
	if NeedsSudo(mode) && (sudo == nil || !*sudo) {
		return Diagnose
	}
	return mode
}

func timeOf(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t, err := db.ParseTime(v.String)
	if err != nil {
		return nil
	}
	return &t
}

// Create adds an access; it makes a key pair unless in carries a private key.
func (s *Store) Create(ctx context.Context, in Input, by string) (Access, error) {
	if err := in.clean(); err != nil {
		return Access{}, err
	}
	private, public, err := s.keyOf(in)
	if err != nil {
		return Access{}, err
	}
	var id int64
	err = s.DB.Write(ctx, func(tx *sql.Tx) error {
		now := db.FormatTime(s.Clock.Now())
		res, err := tx.ExecContext(ctx, `INSERT INTO host_accesses (name, username, port, mode, key_sealed, public_key, version,
			created_at, created_by, updated_at, updated_by) VALUES (?, ?, ?, ?, x'', ?, 1, ?, ?, ?, ?)`,
			in.Name, in.User, in.Port, in.Mode, public, now, by, now, by)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fieldErr("name", "name_taken", nil)
			}
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		sealed, err := s.Sealer.Seal(private, keyAD(id))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE host_accesses SET key_sealed = ? WHERE id = ?`, sealed, id); err != nil {
			return err
		}
		return s.setHosts(ctx, tx, id, in)
	})
	if err != nil {
		return Access{}, err
	}
	return s.Get(ctx, id)
}

func (s *Store) keyOf(in Input) ([]byte, string, error) {
	if in.PrivateKey != nil && *in.PrivateKey != "" {
		pub, err := publicOf(*in.PrivateKey)
		if err != nil {
			return nil, "", fieldErr("private_key", "host_access_bad_key", nil)
		}
		return []byte(*in.PrivateKey + "\n"), pub, nil
	}
	return newKey()
}

// setHosts makes the access' hosts exactly in.Hosts, keeping the approved key and the Test of a
// host that stays, and refuses a mode with sudo on a host where the Test found none.
func (s *Store) setHosts(ctx context.Context, tx *sql.Tx, id int64, in Input) error {
	want := map[int64]string{}
	for _, name := range in.Hosts {
		var hid int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE name = ?`, name).Scan(&hid)
		if errors.Is(err, sql.ErrNoRows) {
			return fieldErr("hosts", "host_access_unknown_host", map[string]any{"host": name})
		}
		if err != nil {
			return err
		}
		var other int64
		err = tx.QueryRowContext(ctx, `SELECT access_id FROM host_access_hosts WHERE host_id = ? AND access_id != ?`, hid, id).Scan(&other)
		if err == nil {
			return fieldErr("hosts", "host_access_host_taken", map[string]any{"host": name})
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		want[hid] = name
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM host_access_hosts WHERE access_id = ? AND host_id NOT IN (`+
		placeholders(len(want))+`)`, append([]any{id}, keys(want)...)...); err != nil {
		return err
	}
	for hid, name := range want {
		if _, err := tx.ExecContext(ctx, `INSERT INTO host_access_hosts (access_id, host_id) VALUES (?, ?)
			ON CONFLICT DO NOTHING`, id, hid); err != nil {
			return err
		}
		if NeedsSudo(in.Mode) {
			var sudo sql.NullBool
			if err := tx.QueryRowContext(ctx, `SELECT test_sudo FROM host_access_hosts WHERE access_id = ? AND host_id = ?`, id, hid).
				Scan(&sudo); err != nil {
				return err
			}
			if sudo.Valid && !sudo.Bool {
				return fieldErr("mode", "host_access_no_sudo", map[string]any{"host": name})
			}
		}
	}
	return nil
}

func placeholders(n int) string {
	if n == 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

func keys(m map[int64]string) []any {
	out := make([]any, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Update changes an access (its current version). A new private key replaces the old one, and with
// it the public key to paste; the approved host keys stay (they are the hosts', not Epiak's).
func (s *Store) Update(ctx context.Context, id int64, in Input, version int64, by string) (Access, error) {
	if err := in.clean(); err != nil {
		return Access{}, err
	}
	var sealed []byte
	var public string
	if in.PrivateKey != nil && *in.PrivateKey != "" {
		private, pub, err := s.keyOf(in)
		if err != nil {
			return Access{}, err
		}
		if sealed, err = s.Sealer.Seal(private, keyAD(id)); err != nil {
			return Access{}, err
		}
		public = pub
	}
	err := s.DB.Write(ctx, func(tx *sql.Tx) error {
		var cur int64
		var user string
		var port int
		err := tx.QueryRowContext(ctx, `SELECT version, username, port FROM host_accesses WHERE id = ?`, id).Scan(&cur, &user, &port)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur != version {
			return ErrVersionConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE host_accesses SET name = ?, username = ?, port = ?, mode = ?, version = version + 1,
			updated_at = ?, updated_by = ? WHERE id = ?`, in.Name, in.User, in.Port, in.Mode, db.FormatTime(s.Clock.Now()), by, id)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fieldErr("name", "name_taken", nil)
			}
			return err
		}
		if sealed != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE host_accesses SET key_sealed = ?, public_key = ? WHERE id = ?`, sealed, public, id); err != nil {
				return err
			}
		}
		if user != in.User || port != in.Port || sealed != nil {
			// What a Test found was about another user, port or key: it must be found again.
			if _, err := tx.ExecContext(ctx, `UPDATE host_access_hosts SET tested_at = NULL, test_user = NULL, test_sudo = NULL,
				test_system = NULL WHERE access_id = ?`, id); err != nil {
				return err
			}
		}
		return s.setHosts(ctx, tx, id, in)
	})
	if err != nil {
		return Access{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes an access (its current version), its key with it.
func (s *Store) Delete(ctx context.Context, id int64, version int64) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM host_accesses WHERE id = ? AND version = ?`, id, version)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var one int
			if tx.QueryRowContext(ctx, `SELECT 1 FROM host_accesses WHERE id = ?`, id).Scan(&one) == nil {
				return ErrVersionConflict
			}
			return ErrNotFound
		}
		return nil
	})
}

// host returns one host of an access.
func (s *Store) host(ctx context.Context, id int64, name string) (Access, Host, error) {
	a, err := s.Get(ctx, id)
	if err != nil {
		return Access{}, Host{}, err
	}
	for _, h := range a.Hosts {
		if h.Name == name {
			return a, h, nil
		}
	}
	return Access{}, Host{}, ErrNotFound
}

// Approve pins a host key of an access' host: the fingerprint a Test showed, approved by a person.
func (s *Store) Approve(ctx context.Context, id int64, host, fingerprint, keyType, by string) error {
	_, h, err := s.host(ctx, id, host)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(fingerprint, "SHA256:") || len(fingerprint) > 100 {
		return fieldErr("fingerprint", "host_access_bad_fingerprint", nil)
	}
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE host_access_hosts SET host_key = ?, host_key_type = ?, approved_by = ?, approved_at = ?,
			tested_at = NULL, test_user = NULL, test_sudo = NULL, test_system = NULL WHERE access_id = ? AND host_id = ?`,
			fingerprint, keyType, by, db.FormatTime(s.Clock.Now()), id, h.hostID)
		return changedOne(res, err)
	})
}

// saveTest records what a Test found on a host.
func (s *Store) saveTest(ctx context.Context, id, hostID int64, f Found) error {
	return s.DB.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE host_access_hosts SET tested_at = ?, test_user = ?, test_sudo = ?, test_system = ?
			WHERE access_id = ? AND host_id = ?`, db.FormatTime(s.Clock.Now()), f.User, f.Sudo, f.System, id, hostID)
		return changedOne(res, err)
	})
}

// changedOne is ErrNotFound when an update found no row: the host left the access meanwhile (#383).
func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Target is what a session needs to reach a host: never shown, never logged.
type Target struct {
	AccessID    int64
	Host        string
	Address     string
	Port        int
	User        string
	Mode        string // the effective mode on this host
	Fingerprint string // the approved host key
	signer      ssh.Signer
}

// ErrNotReady means the host's access has no approved host key or no Test yet.
var ErrNotReady = errors.New("hostaccess: the host key is not approved or the access was never tested")

// For returns what a session needs to reach host: the feature on, an access, an approved host
// key, a Test that passed. The mode is the effective one, so a user without sudo only diagnoses.
func (s *Store) For(ctx context.Context, host string) (Target, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Target{}, err
	}
	if !st.Enabled {
		return Target{}, ErrOff
	}
	// One read transaction: the user, port, host key and private key are read as one snapshot, so an
	// edit in between never mixes an old user with a new key (#383).
	tx, err := s.DB.Read().BeginTx(ctx, nil)
	if err != nil {
		return Target{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT x.access_id FROM host_access_hosts x JOIN hosts h ON h.id = x.host_id
		WHERE h.name = ?`, host).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Target{}, ErrNoAccess
	}
	if err != nil {
		return Target{}, err
	}
	a, err := s.get(ctx, tx, id)
	if err != nil {
		return Target{}, err
	}
	i := slices.IndexFunc(a.Hosts, func(h Host) bool { return h.Name == host })
	if i < 0 {
		return Target{}, ErrNotFound
	}
	h := a.Hosts[i]
	if h.HostKey == "" || h.TestedAt == nil {
		return Target{}, ErrNotReady
	}
	var sealed []byte
	if err := tx.QueryRowContext(ctx, `SELECT key_sealed FROM host_accesses WHERE id = ?`, id).Scan(&sealed); err != nil {
		return Target{}, err
	}
	signer, err := s.openKey(id, sealed)
	if err != nil {
		return Target{}, err
	}
	return Target{AccessID: id, Host: host, Address: h.address, Port: a.Port, User: a.User, Mode: h.EffectiveMode,
		Fingerprint: h.HostKey, signer: signer}, nil
}

// Has says whether a host has an access the feature may use, for the incident page's button.
func (s *Store) Has(ctx context.Context, host string) (string, bool) {
	t, err := s.For(ctx, host)
	if err != nil {
		return "", false
	}
	return t.Mode, true
}

// signer opens the sealed key of an access.
func (s *Store) signer(ctx context.Context, id int64) (ssh.Signer, error) {
	var sealed []byte
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT key_sealed FROM host_accesses WHERE id = ?`, id).Scan(&sealed); err != nil {
		return nil, err
	}
	return s.openKey(id, sealed)
}

// openKey parses the sealed key of access id.
func (s *Store) openKey(id int64, sealed []byte) (ssh.Signer, error) {
	plain, err := s.Sealer.Open(sealed, keyAD(id))
	if err != nil {
		return nil, fmt.Errorf("hostaccess: open key: %w", err)
	}
	defer clear(plain) // the parsed signer is the only copy kept
	return ssh.ParsePrivateKey(plain)
}
