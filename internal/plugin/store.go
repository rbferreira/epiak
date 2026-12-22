// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/pluginsign"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("plugin: not found")
	ErrNameTaken       = errors.New("plugin: name already in use")
	ErrVersionConflict = errors.New("plugin: changed by someone else")
	// ErrModuleKept: a plugin was deleted but its module file was not removed.
	ErrModuleKept = errors.New("plugin: the plugin is deleted but its file was not removed")
)

// FieldError is a validation failure on one field. Code is a catalog code; Params fill it.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("plugin: %s: %s", e.Field, e.Code) }

// Sources of an installed module.
const (
	SourceUpload = "upload"
	SourceFolder = "folder"
)

// Config is an installed plugin as stored, never with its secrets.
type Config struct {
	Name          string         `json:"name"`
	ModuleVersion string         `json:"version"`
	Title         string         `json:"title"`
	SHA256        string         `json:"module_sha256"`
	Official      bool           `json:"official"`
	Source        string         `json:"source"`
	Describe      Describe       `json:"-"`
	Settings      map[string]any `json:"-"` // the non-secret values
	SecretsSet    []string       `json:"-"` // keys of the secrets that have a value
	ApprovedHosts []string       `json:"approved_hosts"`
	Acknowledged  bool           `json:"acknowledged_unofficial"`
	Limits        Limits         `json:"limits"`
	Active        bool           `json:"active"`
	Version       int64          `json:"version_etag"`
}

// Resolved is a plugin with its secrets and its module, for running it.
type Resolved struct {
	Config
	Secrets map[string]string
	Module  []byte

	Unrunnable error // an active plugin whose module is gone or changed on disk: it does not run
}

// AllSettings is what the plugin is called with: the plain values and the secrets.
func (r Resolved) AllSettings() map[string]any {
	out := make(map[string]any, len(r.Settings)+len(r.Secrets))
	for k, v := range r.Settings {
		out[k] = v
	}
	for k, v := range r.Secrets {
		out[k] = v
	}
	return out
}

// Hosts returns the hosts the plugin will reach, as host:port: the hosts of the url settings that
// describe names, with the values configured.
func (c Config) Hosts() []string {
	var out []string
	for _, key := range c.Describe.Hosts {
		s, _ := c.Settings[key].(string)
		if h := CanonicalHost(s); h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return out
}

// UnapprovedHosts returns the hosts the plugin will reach that the administrator did not approve.
func (c Config) UnapprovedHosts() []string {
	var out []string
	for _, h := range c.Hosts() {
		if !slices.Contains(c.ApprovedHosts, h) {
			out = append(out, h)
		}
	}
	return out
}

// Env is what a call may reach: the approved hosts, pinned by the fingerprints of the settings.
func (c Config) Env() Env {
	var fps []string
	for _, def := range c.Describe.Settings {
		if def.Type != TypeFingerprint {
			continue
		}
		if s, _ := c.Settings[def.Key].(string); s != "" {
			fps = append(fps, s)
		}
	}
	return Env{Approved: c.ApprovedHosts, Fingerprints: fps}
}

// Credentials are the labels of the secret settings: what the plugin needs besides addresses.
func (c Config) Credentials() []string {
	var out []string
	for _, def := range c.Describe.Settings {
		if def.Type == TypeSecret {
			out = append(out, labelOf(def))
		}
	}
	return out
}

func labelOf(d SettingDef) string {
	if d.Label != "" {
		return d.Label
	}
	return d.Key
}

// MissingRequired returns the keys of the required settings that have no value.
func (c Config) MissingRequired() []string {
	var out []string
	for _, def := range c.Describe.Settings {
		if !def.Required {
			continue
		}
		switch def.Type {
		case TypeSecret:
			if !slices.Contains(c.SecretsSet, def.Key) {
				out = append(out, def.Key)
			}
		case TypeBool:
		default:
			if v, ok := c.Settings[def.Key]; !ok || v == "" || v == nil {
				out = append(out, def.Key)
			}
		}
	}
	return out
}

// Refused is a file of the plugins folder that was not installed, and why.
type Refused struct {
	File   string `json:"file"`
	Code   string `json:"code"`
	Reason string `json:"reason" i18n:"external"`
}

// Store reads and writes plugins and keeps the plugins folder in step.
type Store struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer
	dir    string // <data-dir>/plugins
	log    *slog.Logger

	// installMu lets one install or delete at a time check a name and write or remove its files, so
	// neither writes, or removes, a module another one just took. Install and Delete also hold
	// scanMu (always installMu first), so a scan never sees the folder and the table half changed.
	installMu sync.Mutex

	scanMu  sync.Mutex
	seen    map[string]stamp // folder files already inspected
	refused []Refused
}

type stamp struct {
	size int64
	mod  time.Time
}

// NewStore returns a Store whose modules live in dir.
func NewStore(database *db.DB, clk clock.Clock, sealer *secrets.Sealer, dir string, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{db: database, clock: clk, sealer: sealer, dir: dir, log: log, seen: map[string]stamp{}}
}

// Dir is the folder the modules are kept in.
func (s *Store) Dir() string { return s.dir }

func ad(name string) []byte { return []byte("plugins/" + name) }

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (s *Store) modulePath(name string) string { return filepath.Join(s.dir, name+".wasm") }

// readSignature returns the signature kept next to a module, or nil.
func (s *Store) readSignature(name string) []byte {
	b, err := os.ReadFile(s.modulePath(name) + pluginsign.SignatureSuffix)
	if err != nil {
		return nil
	}
	return b
}

func writeFile(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Install inspects wasm and stores it under name ("" for the name it describes), inactive. sig is
// the detached signature, or nil. The error is a *RefusedError for a module that cannot be
// installed.
func (s *Store) Install(ctx context.Context, wasm, sig []byte, name, source string) (Config, error) {
	d, err := Inspect(ctx, wasm, s.log)
	if err != nil {
		return Config{}, err
	}
	if name == "" {
		name = d.Name
	}
	if !ValidName(name) {
		return Config{}, &FieldError{Field: "name", Code: "invalid_name"}
	}
	if reservedName(name) && !pluginsign.Verify(wasm, sig) {
		return Config{}, &FieldError{Field: "name", Code: "plugin_reserved_name"}
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	var exists int
	if err := s.db.Read().QueryRowContext(ctx, `SELECT COUNT(*) FROM plugins WHERE name = ?`, name).Scan(&exists); err != nil {
		return Config{}, fmt.Errorf("plugin: %w", err)
	}
	if exists > 0 {
		return Config{}, ErrNameTaken
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Config{}, fmt.Errorf("plugin: %w", err)
	}
	if err := writeFile(s.modulePath(name), wasm); err != nil {
		return Config{}, fmt.Errorf("plugin: %w", err)
	}
	sigPath := s.modulePath(name) + pluginsign.SignatureSuffix
	if len(sig) > 0 {
		if err := writeFile(sigPath, sig); err != nil {
			return Config{}, fmt.Errorf("plugin: %w", err)
		}
	} else {
		_ = os.Remove(sigPath)
	}
	if st, err := os.Stat(s.modulePath(name)); err == nil {
		s.seen[name+".wasm"] = stamp{st.Size(), st.ModTime()}
	}
	raw, _ := json.Marshal(d)
	now := db.FormatTime(s.clock.Now())
	err = s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, title, sha256, official, source,
			describe, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			name, d.Version, d.Title, sha(wasm), pluginsign.Verify(wasm, sig), source, string(raw), now, now)
		return err
	})
	if err != nil {
		// A name taken meanwhile (a scan found the file first) leaves the files alone: they are
		// the owner's now, not ours to remove.
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Config{}, ErrNameTaken
		}
		_ = os.Remove(s.modulePath(name))
		_ = os.Remove(sigPath)
		return Config{}, fmt.Errorf("plugin: install: %w", err)
	}
	return s.Get(ctx, name)
}

const columns = `name, module_version, title, sha256, official, source, describe, settings, secrets,
	approved_hosts, acknowledged, memory_mib, timeout_s, interval_s, http_cap_mib, active, version`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) scan(ctx context.Context, row interface{ Scan(...any) error }) (Config, []byte, error) {
	var c Config
	var desc, settings, approved string
	var sealed []byte
	if err := row.Scan(&c.Name, &c.ModuleVersion, &c.Title, &c.SHA256, &c.Official, &c.Source, &desc, &settings, &sealed,
		&approved, &c.Acknowledged, &c.Limits.MemoryMiB, &c.Limits.TimeoutS, &c.Limits.IntervalS, &c.Limits.HTTPCapMiB,
		&c.Active, &c.Version); err != nil {
		return c, nil, err
	}
	if err := json.Unmarshal([]byte(desc), &c.Describe); err != nil {
		return c, nil, fmt.Errorf("plugin %s: describe: %w", c.Name, err)
	}
	if err := json.Unmarshal([]byte(settings), &c.Settings); err != nil || c.Settings == nil {
		c.Settings = map[string]any{}
	}
	for k := range c.Settings { // a replaced module may no longer know a setting
		if def, ok := c.Describe.Setting(k); !ok || def.Type == TypeSecret {
			delete(c.Settings, k)
		} else if f, isNum := c.Settings[k].(float64); isNum && f == math.Trunc(f) {
			c.Settings[k] = int64(f) // JSON reads every number as a float; settings keep integers as integers
		}
	}
	if err := json.Unmarshal([]byte(approved), &c.ApprovedHosts); err != nil || c.ApprovedHosts == nil {
		c.ApprovedHosts = []string{}
	}
	if len(sealed) > 0 {
		plain, err := s.sealer.Open(sealed, ad(c.Name))
		if err != nil {
			return c, nil, fmt.Errorf("plugin %s secrets: %w", c.Name, err)
		}
		var m map[string]string
		if err := json.Unmarshal(plain, &m); err != nil {
			return c, nil, fmt.Errorf("plugin %s secrets: %w", c.Name, err)
		}
		// As with the plain settings above: a replaced module gets only the secrets its own
		// description declares, never one an earlier module was given (#390).
		for k := range m {
			if def, ok := c.Describe.Setting(k); !ok || def.Type != TypeSecret {
				delete(m, k)
			}
		}
		for k := range m {
			c.SecretsSet = append(c.SecretsSet, k)
		}
		slices.Sort(c.SecretsSet)
		kept, err := json.Marshal(m)
		if err != nil {
			return c, nil, fmt.Errorf("plugin %s secrets: %w", c.Name, err)
		}
		clear(plain)
		return c, kept, nil
	}
	return c, nil, nil
}

func (s *Store) get(ctx context.Context, q querier, name string) (Config, []byte, error) {
	c, plain, err := s.scan(ctx, q.QueryRowContext(ctx, `SELECT `+columns+` FROM plugins WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil, ErrNotFound
	}
	return c, plain, err
}

// Get returns one plugin.
func (s *Store) Get(ctx context.Context, name string) (Config, error) {
	c, _, err := s.get(ctx, s.db.Read(), name)
	return c, err
}

// Resolve returns a plugin with its secrets and its module, checked against the stored hash.
func (s *Store) Resolve(ctx context.Context, name string) (Resolved, error) {
	c, plain, err := s.get(ctx, s.db.Read(), name)
	if err != nil {
		return Resolved{}, err
	}
	return s.resolve(c, plain)
}

func (s *Store) resolve(c Config, plain []byte) (Resolved, error) {
	r := Resolved{Config: c, Secrets: map[string]string{}}
	if len(plain) > 0 {
		_ = json.Unmarshal(plain, &r.Secrets)
	}
	b, err := os.ReadFile(s.modulePath(c.Name))
	if err != nil {
		return r, fmt.Errorf("plugin %s: its module is missing from %s: %w", c.Name, s.dir, err)
	}
	if sha(b) != c.SHA256 {
		return r, fmt.Errorf("plugin %s: its module changed on disk since it was installed; rescan the folder", c.Name)
	}
	r.Module = b
	return r, nil
}

// List returns every plugin, ordered by name.
func (s *Store) List(ctx context.Context) ([]Config, error) {
	rs, err := s.list(ctx, false)
	out := make([]Config, len(rs))
	for i, r := range rs {
		out[i] = r.Config
	}
	return out, err
}

// Active returns the active plugins with their secrets and modules, for the manager. A plugin
// whose module cannot be read, or is not the one that was installed, is logged and comes back
// with Unrunnable set, for the manager to say so.
func (s *Store) Active(ctx context.Context) ([]Resolved, error) { return s.list(ctx, true) }

func (s *Store) list(ctx context.Context, activeOnly bool) ([]Resolved, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+columns+` FROM plugins WHERE ? = 0 OR active = 1 ORDER BY name`, activeOnly)
	if err != nil {
		return nil, fmt.Errorf("plugin: list: %w", err)
	}
	type item struct {
		c     Config
		plain []byte
	}
	var items []item
	for rows.Next() {
		c, plain, err := s.scan(ctx, rows)
		if err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("plugin: list: %w", err)
		}
		items = append(items, item{c, plain})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	var out []Resolved
	for _, it := range items {
		if !activeOnly {
			out = append(out, Resolved{Config: it.c})
			continue
		}
		r, err := s.resolve(it.c, it.plain)
		if err != nil {
			s.log.Error("plugin: not run", "plugin", it.c.Name, "err", err)
			out = append(out, Resolved{Config: it.c, Unrunnable: err})
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// Validate checks c against its description and fills defaults. newSecrets are the secret values
// being set; the keys already stored are in c.SecretsSet.
func (c *Config) Validate(newSecrets map[string]string) error {
	if field, ok := c.Limits.Check(); !ok {
		return &FieldError{Field: field, Code: "out_of_range", Params: limitBounds(field)}
	}
	clean := map[string]any{}
	for key, v := range c.Settings {
		def, ok := c.Describe.Setting(key)
		if !ok || def.Type == TypeSecret {
			return &FieldError{Field: "settings." + key, Code: "plugin_unknown_setting"}
		}
		nv, err := normalizeValue(def, v)
		if err != nil {
			return &FieldError{Field: "settings." + key, Code: err.Error()}
		}
		if nv != nil {
			clean[key] = nv
		}
	}
	c.Settings = clean
	for key, v := range newSecrets {
		def, ok := c.Describe.Setting(key)
		if !ok || def.Type != TypeSecret {
			return &FieldError{Field: "secrets." + key, Code: "plugin_unknown_setting"}
		}
		if len(v) > 4096 || strings.IndexFunc(v, func(r rune) bool { return r < ' ' && r != '\t' }) >= 0 {
			return &FieldError{Field: "secrets." + key, Code: "plugin_invalid_value"}
		}
	}
	hosts := make([]string, 0, len(c.ApprovedHosts))
	for _, h := range c.ApprovedHosts {
		n := NormalizeApproved(h)
		if n == "" {
			return &FieldError{Field: "approved_hosts", Code: "plugin_invalid_host", Params: map[string]any{"host": h}}
		}
		if !slices.Contains(hosts, n) {
			hosts = append(hosts, n)
		}
	}
	slices.Sort(hosts)
	c.ApprovedHosts = hosts
	return nil
}

func limitBounds(field string) map[string]any {
	switch field {
	case "memory_mib":
		return map[string]any{"min": MinMemoryMiB, "max": MaxMemoryMiB}
	case "timeout_s":
		return map[string]any{"min": MinTimeoutS, "max": MaxTimeoutS}
	case "interval_s":
		return map[string]any{"min": MinIntervalS, "max": MaxIntervalS}
	}
	return map[string]any{"min": MinHTTPCapMiB, "max": MaxHTTPCapMiB}
}

// normalizeValue checks one setting value against its type and returns it in its stored form (nil
// for "no value"); the error text is a catalog code.
func normalizeValue(def SettingDef, v any) (any, error) {
	switch def.Type {
	case TypeString:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("plugin_invalid_value")
		}
		if s = strings.TrimSpace(s); s == "" {
			return nil, nil
		} else if len(s) > 4096 {
			return nil, errors.New("plugin_invalid_value")
		}
		return s, nil
	case TypeURL:
		s, _ := v.(string)
		s = strings.TrimRight(strings.TrimSpace(s), "/")
		if s == "" {
			return nil, nil
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" {
			return nil, errors.New("plugin_invalid_url")
		}
		return s, nil
	case TypeFingerprint:
		s, _ := v.(string)
		if strings.TrimSpace(s) == "" {
			return nil, nil
		}
		fp := NormalizeFingerprint(s)
		if fp == "" {
			return nil, errors.New("invalid_fingerprint")
		}
		return fp, nil
	case TypeInt:
		switch n := v.(type) {
		case float64:
			if n != math.Trunc(n) || math.Abs(n) > 1e12 {
				return nil, errors.New("plugin_invalid_value")
			}
			return int64(n), nil
		case int64:
			return n, nil
		case int:
			return int64(n), nil
		case string:
			if strings.TrimSpace(n) == "" {
				return nil, nil
			}
			i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
			if err != nil || i > 1e12 || i < -1e12 {
				return nil, errors.New("plugin_invalid_value")
			}
			return i, nil
		case nil:
			return nil, nil
		}
		return nil, errors.New("plugin_invalid_value")
	case TypeBool:
		switch b := v.(type) {
		case bool:
			return b, nil
		case nil:
			return nil, nil
		}
		return nil, errors.New("plugin_invalid_value")
	}
	return nil, errors.New("plugin_invalid_value")
}

// Update replaces a plugin's configuration whose version is still c.Version. newSecrets are the
// secret values to set; the others keep theirs.
func (s *Store) Update(ctx context.Context, c Config, newSecrets map[string]string) (Config, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateTx(ctx, tx, c, newSecrets) }); err != nil {
		return Config{}, err
	}
	return s.Get(ctx, c.Name)
}

// UpdateTx is Update inside the caller's transaction. c.Describe is taken from the stored plugin.
func (s *Store) UpdateTx(ctx context.Context, tx *sql.Tx, c Config, newSecrets map[string]string) error {
	old, plain, err := s.get(ctx, tx, c.Name)
	if err != nil {
		return err
	}
	c.Describe, c.SecretsSet = old.Describe, old.SecretsSet
	if err := c.Validate(newSecrets); err != nil {
		return err
	}
	// At most one agent plugin is on at a time (spec 109): turning a second one on is refused here,
	// where the active flag is written, so the two cannot race.
	if c.Active && c.Describe.Provides == ProvidesAgent {
		on, err := otherActiveAgent(ctx, tx, c.Name)
		if err != nil {
			return err
		}
		if on != "" {
			return &FieldError{Field: "active", Code: "agent_already_on", Params: map[string]any{"name": on}}
		}
	}
	var sealed []byte
	if len(newSecrets) > 0 || len(plain) > 0 {
		merged := map[string]string{}
		if len(plain) > 0 {
			_ = json.Unmarshal(plain, &merged)
		}
		for k, v := range newSecrets {
			if v != "" {
				merged[k] = v
			}
		}
		raw, _ := json.Marshal(merged)
		if sealed, err = s.sealer.Seal(raw, ad(c.Name)); err != nil {
			return err
		}
	}
	settings, _ := json.Marshal(c.Settings)
	approved, _ := json.Marshal(c.ApprovedHosts)
	res, err := tx.ExecContext(ctx, `UPDATE plugins SET settings = ?, secrets = ?, approved_hosts = ?, acknowledged = ?,
		memory_mib = ?, timeout_s = ?, interval_s = ?, http_cap_mib = ?, active = ?, version = version + 1, updated_at = ?
		WHERE name = ? AND version = ?`, string(settings), sealed, string(approved), c.Acknowledged,
		c.Limits.MemoryMiB, c.Limits.TimeoutS, c.Limits.IntervalS, c.Limits.HTTPCapMiB, c.Active,
		db.FormatTime(s.clock.Now()), c.Name, c.Version)
	if err != nil {
		return fmt.Errorf("plugin: update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

// otherActiveAgent names an active agent plugin other than name, or "" when none is on: at most
// one agent plugin may be active (spec 109).
func otherActiveAgent(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT name, describe FROM plugins WHERE active = 1 AND name != ? ORDER BY name`, name)
	if err != nil {
		return "", fmt.Errorf("plugin: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var n, desc string
		if err := rows.Scan(&n, &desc); err != nil {
			return "", fmt.Errorf("plugin: %w", err)
		}
		var d Describe
		if err := json.Unmarshal([]byte(desc), &d); err != nil {
			return "", fmt.Errorf("plugin %s: describe: %w", n, err)
		}
		if d.Provides == ProvidesAgent {
			return n, nil
		}
	}
	return "", rows.Err()
}

// Delete removes a plugin whose version is still version, and its module. forget, when given, runs
// in the same transaction, after the version is checked and before the row goes (the hosts the
// plugin read are the inventory's to forget): a stale version or a failure changes nothing.
func (s *Store) Delete(ctx context.Context, name string, version int64, forget func(*sql.Tx) error) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		c, _, err := s.get(ctx, tx, name)
		if err != nil {
			return err
		}
		if c.Version != version {
			return ErrVersionConflict
		}
		if forget != nil {
			if err := forget(tx); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM plugins WHERE name = ? AND version = ?`, name, version)
		if err != nil {
			return fmt.Errorf("plugin: delete: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrVersionConflict
		}
		return nil
	})
	if err != nil {
		return err
	}
	// A module that cannot be removed would be found again at the next scan, after a restart: say so.
	rmErr := errors.Join(removeFile(s.modulePath(name)), removeFile(s.modulePath(name)+pluginsign.SignatureSuffix))
	delete(s.seen, name+".wasm")
	if rmErr != nil {
		return fmt.Errorf("%w: %w", ErrModuleKept, rmErr)
	}
	return nil
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Refused returns the files of the folder the last scan refused.
func (s *Store) Refused() []Refused {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	return slices.Clone(s.refused)
}

// ScanResult is what a pass over the folder did.
type ScanResult struct {
	Installed []string // modules found and stored, inactive
	Changed   []string // stored modules found replaced: re-inspected and deactivated
	Refused   []Refused
}

// Scan reads <data-dir>/plugins/*.wasm: a module with no stored plugin is inspected and stored
// inactive; one that changed on disk is inspected again and deactivated, its hosts to approve
// again; the official mark is recomputed from the signature file each time. Files already
// inspected and unchanged are not read again.
func (s *Store) Scan(ctx context.Context) (ScanResult, error) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	var res ScanResult
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		s.refused = nil
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("plugin: %w", err)
	}
	for _, e := range entries {
		file := e.Name()
		if e.IsDir() || !strings.HasSuffix(file, ".wasm") {
			continue
		}
		name := strings.TrimSuffix(file, ".wasm")
		info, err := e.Info()
		if err != nil {
			continue
		}
		st := stamp{info.Size(), info.ModTime()}
		if prev, ok := s.seen[file]; ok && prev == st {
			if r := s.findRefused(file); r != nil {
				res.Refused = append(res.Refused, *r)
			}
			continue
		}
		if !ValidName(name) {
			res.Refused = append(res.Refused, Refused{File: file, Code: "invalid_name",
				Reason: "a plugin file is named like its plugin: lower-case letters, digits, '.', '_' or '-'"})
			s.seen[file] = st
			continue
		}
		wasm, err := os.ReadFile(filepath.Join(s.dir, file))
		if err != nil {
			continue
		}
		s.seen[file] = st
		sig := s.readSignature(name)
		if reservedName(name) && !pluginsign.Verify(wasm, sig) {
			res.Refused = append(res.Refused, Refused{File: file, Code: "plugin_reserved_name",
				Reason: "this name is kept for the metrics of Epiak's own agent; only a module signed by the project may take it"})
			continue
		}
		cfg, gerr := s.Get(ctx, name)
		switch {
		case errors.Is(gerr, ErrNotFound):
			d, err := Inspect(ctx, wasm, s.log)
			if err != nil {
				res.Refused = append(res.Refused, refusedOf(file, err))
				continue
			}
			if err := s.insertFound(ctx, name, wasm, sig, d); err != nil {
				return res, err
			}
			res.Installed = append(res.Installed, name)
		case gerr != nil:
			return res, gerr
		default:
			official := pluginsign.Verify(wasm, sig)
			if sha(wasm) == cfg.SHA256 {
				if official != cfg.Official {
					if err := s.setOfficial(ctx, name, official); err != nil {
						return res, err
					}
				}
				continue
			}
			d, err := Inspect(ctx, wasm, s.log)
			if err != nil {
				res.Refused = append(res.Refused, refusedOf(file, err))
				continue
			}
			if err := s.replaceFound(ctx, cfg, wasm, d, official); err != nil {
				return res, err
			}
			res.Changed = append(res.Changed, name)
		}
	}
	s.refused = slices.Clone(res.Refused)
	return res, nil
}

func (s *Store) findRefused(file string) *Refused {
	for i := range s.refused {
		if s.refused[i].File == file {
			return &s.refused[i]
		}
	}
	return nil
}

func refusedOf(file string, err error) Refused {
	var re *RefusedError
	if errors.As(err, &re) {
		return Refused{File: file, Code: re.Code, Reason: re.Reason}
	}
	return Refused{File: file, Code: CodeNotAPlugin, Reason: err.Error()}
}

func (s *Store) insertFound(ctx context.Context, name string, wasm, sig []byte, d *Describe) error {
	raw, _ := json.Marshal(d)
	now := db.FormatTime(s.clock.Now())
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO plugins (name, module_version, title, sha256, official, source,
			describe, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 'folder', ?, ?, ?)`,
			name, d.Version, d.Title, sha(wasm), pluginsign.Verify(wasm, sig), string(raw), now, now)
		return err
	})
}

func (s *Store) setOfficial(ctx context.Context, name string, official bool) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE plugins SET official = ?, version = version + 1, updated_at = ? WHERE name = ?`,
			official, db.FormatTime(s.clock.Now()), name)
		return err
	})
}

// replaceFound stores a replaced module: the new description, deactivated, with the unofficial
// notice to be acknowledged again, and only the approvals that still apply.
func (s *Store) replaceFound(ctx context.Context, old Config, wasm []byte, d *Describe, official bool) error {
	raw, _ := json.Marshal(d)
	next := old
	next.Describe = *d
	kept := []string{}
	for _, h := range old.ApprovedHosts {
		if slices.Contains(next.Hosts(), h) {
			kept = append(kept, h)
		}
	}
	approved, _ := json.Marshal(kept)
	return s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE plugins SET module_version = ?, title = ?, sha256 = ?, official = ?, describe = ?,
			approved_hosts = ?, acknowledged = 0, active = 0, version = version + 1, updated_at = ? WHERE name = ?`,
			d.Version, d.Title, sha(wasm), official, string(raw), string(approved), db.FormatTime(s.clock.Now()), old.Name)
		return err
	})
}

// CreateTx is not offered: configuration of a plugin that is not installed is refused by the
// importer. UpdateTx and Get are what configio needs.

// ActivationProblem says why c may not run: a catalog code and its parameters, or "" when it may.
// The notice of an unofficial plugin must be acknowledged, every required setting given and every
// host it will reach approved (ADR-0017).
func (c Config) ActivationProblem() (string, map[string]any) {
	if !c.Official && !c.Acknowledged {
		return "plugin_unofficial_unacknowledged", nil
	}
	if missing := c.MissingRequired(); len(missing) > 0 {
		return "plugin_settings_missing", map[string]any{"fields": missing}
	}
	if hosts := c.UnapprovedHosts(); len(hosts) > 0 {
		return "plugin_hosts_not_approved", map[string]any{"hosts": hosts}
	}
	return "", nil
}
