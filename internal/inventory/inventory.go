// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package inventory stores what Epiak checks: hosts, their checks, and the dependencies between
// them (spec 002, data-model.md). It validates them and refuses dependency cycles; the incident
// engine reads the result as objects with parents.
package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Errors for the API layer.
var (
	ErrNotFound        = errors.New("inventory: not found")
	ErrNameTaken       = errors.New("inventory: name already in use")
	ErrVersionConflict = errors.New("inventory: changed by someone else")
)

// FieldError is a validation failure on one field. Code is a catalog code; Params fill it.
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("inventory: %s: %s", e.Field, e.Code) }

// CycleError is a dependency that would make a cycle. Path is the cycle, first host repeated last.
type CycleError struct{ Path []string }

func (e *CycleError) Error() string {
	return "inventory: dependency cycle: " + strings.Join(e.Path, " → ")
}

// Severities, in decreasing order (ADR-0005).
const (
	Critical = "critical"
	High     = "high"
	Medium   = "medium"
	Info     = "info"
)

// DefaultConfirmS is how long a failure lasts, by default, before it opens an incident (ADR-0005).
const DefaultConfirmS = 60

// ValidSeverity reports whether s is a severity.
func ValidSeverity(s string) bool { return s == Critical || s == High || s == Medium || s == Info }

// Host is something with an address that is monitored.
type Host struct {
	ID        int64             `json:"-"`
	Name      string            `json:"name"`
	Address   string            `json:"address"`
	Labels    map[string]string `json:"labels"`
	DependsOn []string          `json:"depends_on"`
	HostCheck *string           `json:"host_check"` // name of the check that decides the host's state
	Version   int64             `json:"version"`
	// Spec 005: the host's package (nil: none) and who chose it, Epiak ("auto") or an
	// administrator ("admin"). Changed only through SetPackage and AutoPackages.
	Package         *string `json:"package"`
	PackageChosenBy string  `json:"package_chosen_by"`
	// Spec 005: the Proxmox VE cluster that reads the host, when one does. Changed only by
	// SyncProxmox.
	Proxmox *ProxmoxLink `json:"proxmox"`
	// Spec 012: the Coolify instance that reads the host, when one does. Changed only by
	// SyncCoolify.
	Coolify *CoolifyLink `json:"coolify"`
	// Spec 067: the plugin that reads the host, when one does. Changed only by SyncPlugin.
	Plugin *PluginLink `json:"plugin"`
	// Spec 020: a disabled host is kept in the inventory and its history stays, but nothing about it
	// is monitored; StoppedNormal says its guest is expected to be off (it starts on demand), so a
	// reader's stopped state and what fails while it is stopped raise nothing. Neither is ever
	// changed by a reader.
	Disabled      bool `json:"disabled"`
	StoppedNormal bool `json:"stopped_normal"`
	// Spec 021: the machine the host runs on, as the Proxmox VE or Coolify reader found it (the
	// nearest link of the hosting chain); empty when it runs on nothing Epiak knows. Read only.
	RunsOn string `json:"runs_on"`
}

// Who chose a host's package (spec 005, FR-003).
const (
	ChosenAuto  = "auto"
	ChosenAdmin = "admin"
)

// Key is the host's object key (research R2).
func (h Host) Key() string { return "host:" + h.Name }

// Check is an active probe. Params never hold its secret.
type Check struct {
	ID           int64    `json:"id"`
	Host         string   `json:"host,omitempty"` // empty for a standalone check
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Params       Params   `json:"params"`
	HasSecret    bool     `json:"has_secret"`
	IntervalS    int64    `json:"interval_s"`
	TimeoutS     int64    `json:"timeout_s"`
	ConfirmS     int64    `json:"confirm_s"`
	RecoverS     int64    `json:"recover_s"` // how long a recovery must hold before the incident closes; 0 closes at once
	Severity     string   `json:"severity"`
	Flapping     bool     `json:"flapping"`
	MicroOutages bool     `json:"micro_outages"`
	Reminders    bool     `json:"reminders"`
	DependsOn    []string `json:"depends_on"`
	Enabled      bool     `json:"enabled"`
	Version      int64    `json:"version"`
	// Spec 092: where the check runs from, "server" and "agent:<host>" (the server alone unless
	// chosen otherwise), and the rule that combines them, "all" or "any".
	Vantages    []string `json:"vantages"`
	VantageRule string   `json:"vantage_rule"`

	hostID sql.NullInt64
}

// Key is the check's object key. The host check of a host reports as the host itself.
func (c Check) Key() string { return fmt.Sprintf("check:%d", c.ID) }

// DisplayName is "host/check", or the check name when standalone.
func (c Check) DisplayName() string {
	if c.Host == "" {
		return c.Name
	}
	return c.Host + "/" + c.Name
}

// Check types (internal/checkparams).
const (
	TypePing  = checkparams.TypePing
	TypeTCP   = checkparams.TypeTCP
	TypeDNS   = checkparams.TypeDNS
	TypeHTTP  = checkparams.TypeHTTP
	TypeTLS   = checkparams.TypeTLS
	TypeSpeed = checkparams.TypeSpeed
	TypeLocal = checkparams.TypeLocal
)

// Store reads and writes hosts and checks.
type Store struct {
	db     *db.DB
	clock  clock.Clock
	sealer *secrets.Sealer
}

// New returns a Store.
func New(database *db.DB, clk clock.Clock, sealer *secrets.Sealer) *Store {
	return &Store{db: database, clock: clk, sealer: sealer}
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

// ValidHostName reports whether name is a valid host name (spec 002, FR-001).
func ValidHostName(name string) bool { return namePattern.MatchString(name) }

func validateHost(h *Host) error {
	if !namePattern.MatchString(h.Name) {
		return &FieldError{Field: "name", Code: "invalid_name"}
	}
	if !validAddress(h.Address) {
		return &FieldError{Field: "address", Code: "invalid_address"}
	}
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	for name := range h.Labels {
		if code := ValidLabelKey(name); code != "" {
			return &FieldError{Field: "labels", Code: code, Params: map[string]any{"name": name}}
		}
	}
	deps, err := cleanDeps(h.DependsOn)
	if err != nil {
		return err
	}
	h.DependsOn = deps
	if slices.Contains(deps, h.Name) {
		return &CycleError{Path: []string{h.Name, h.Name}}
	}
	return nil
}

func cleanDeps(deps []string) ([]string, error) {
	out := []string{}
	for _, d := range deps {
		if !validRef(d) {
			code := "unknown_host"
			if strings.Contains(d, ":") {
				code = "unknown_dependency"
			}
			return nil, &FieldError{Field: "depends_on", Code: code, Params: map[string]any{"name": d}}
		}
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)
	return out, nil
}

// validAddress accepts a DNS name or an IP address, without port or scheme.
var hostnamePattern = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)

func validAddress(a string) bool {
	if a == "" || len(a) > 253 {
		return false
	}
	if strings.Contains(a, ":") { // only IPv6 has colons once ports are excluded
		return isIP(a)
	}
	return isIP(a) || hostnamePattern.MatchString(a)
}

// hostDeps reads the dependencies of every host, check and target inside tx, for the cycle
// check: hosts by name, the others by their reference (spec 051).
func hostDeps(ctx context.Context, tx *sql.Tx) (map[string][]string, error) {
	g, err := loadDepGraph(ctx, tx)
	if err != nil {
		return nil, err
	}
	return g.edges, nil
}

// checkGraph verifies that every dependency of name exists and that, with them, the host graph
// has no cycle through name.
func checkGraph(graph map[string][]string, name string, deps []string) error {
	for _, d := range deps {
		if _, ok := graph[d]; !ok {
			return &FieldError{Field: "depends_on", Code: "unknown_host", Params: map[string]any{"name": d}}
		}
	}
	graph[name] = deps
	if path := findCycle(graph, name); path != nil {
		return &CycleError{Path: path}
	}
	return nil
}

// findCycle returns a cycle reachable from start, as a path whose last element repeats one
// before it, or nil.
func findCycle(graph map[string][]string, start string) []string {
	const (
		unseen = iota
		onPath
		done
	)
	state := map[string]int{}
	var path []string
	var visit func(n string) []string
	visit = func(n string) []string {
		state[n] = onPath
		path = append(path, n)
		for _, d := range graph[n] {
			switch state[d] {
			case onPath:
				i := slices.Index(path, d)
				return append(slices.Clone(path[i:]), d)
			case unseen:
				if c := visit(d); c != nil {
					return c
				}
			}
		}
		path = path[:len(path)-1]
		state[n] = done
		return nil
	}
	return visit(start)
}

// CreateHost stores a new host. With ping, it also creates its ping check and makes it the host
// check (spec 002, FR-002).
func (s *Store) CreateHost(ctx context.Context, h Host, ping bool) (Host, error) {
	err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.CreateHostTx(ctx, tx, h, ping) })
	if err != nil {
		return Host{}, err
	}
	return s.GetHost(ctx, h.Name)
}

// CreateHostTx is CreateHost inside the caller's transaction. A name that was another host's
// before it was renamed is refused: its history is that host's (spec 036).
func (s *Store) CreateHostTx(ctx context.Context, tx *sql.Tx, h Host, ping bool) error {
	return s.createHostTx(ctx, tx, h, ping, false)
}

// createSourceHostTx creates a host a reader found, which takes the name its source gives it: if
// the name was another host's before a rename, that old name is released.
func (s *Store) createSourceHostTx(ctx context.Context, tx *sql.Tx, h Host, ping bool) error {
	return s.createHostTx(ctx, tx, h, ping, true)
}

func (s *Store) createHostTx(ctx context.Context, tx *sql.Tx, h Host, ping, release bool) error {
	if err := validateHost(&h); err != nil {
		return err
	}
	var taken int // a valid name has no ":": only a host can hold it, never a check or a target
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM hosts WHERE name = ?`, h.Name).Scan(&taken); err != nil {
		return fmt.Errorf("inventory: host name: %w", err)
	}
	if taken > 0 {
		return ErrNameTaken
	}
	var aliased int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM host_aliases WHERE alias = ?`, h.Name).Scan(&aliased); err != nil {
		return fmt.Errorf("inventory: aliases: %w", err)
	}
	if aliased > 0 {
		if !release {
			return ErrNameTaken
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM host_aliases WHERE alias = ?`, h.Name); err != nil {
			return fmt.Errorf("inventory: release alias: %w", err)
		}
	}
	// A new host that depends on nothing closes no cycle: no graph to read. Every host a reader
	// creates is one, hundreds in a cluster's first read (#498).
	if len(h.DependsOn) > 0 {
		graph, err := loadDepGraph(ctx, tx)
		if err != nil {
			return err
		}
		if h.DependsOn, err = graph.resolve(h.Name, "", h.DependsOn); err != nil {
			return err
		}
	}
	labels, _ := json.Marshal(h.Labels)
	deps, _ := json.Marshal(h.DependsOn)
	now := db.FormatTime(s.clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO hosts (name, address, labels, depends_on, disabled, stopped_normal, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, h.Name, h.Address, string(labels), string(deps), h.Disabled, h.StoppedNormal, now, now)
	if err != nil {
		return fmt.Errorf("inventory: create host: %w", err)
	}
	if !ping {
		return nil
	}
	hostID, _ := res.LastInsertId()
	c := DefaultPing(h.Name)
	id, err := s.insertCheck(ctx, tx, &c, sql.NullInt64{Int64: hostID, Valid: true}, h.Address, "")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE hosts SET host_check_id = ? WHERE id = ?`, id, hostID)
	return err
}

// DefaultPing is the ping check a new host gets, through the API or a configuration file
// (FR-002). It has no address of its own, so it follows the host's.
func DefaultPing(host string) Check {
	return Check{Host: host, Name: "ping", Type: TypePing, Severity: Critical, ConfirmS: DefaultConfirmS,
		Enabled: true, Flapping: true, MicroOutages: true, Reminders: true}
}

// UpdateHost replaces a host whose version is still h.Version. The name cannot change.
func (s *Store) UpdateHost(ctx context.Context, h Host) (Host, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateHostTx(ctx, tx, h) }); err != nil {
		return Host{}, err
	}
	return s.GetHost(ctx, h.Name)
}

// UpdateHostTx is UpdateHost inside the caller's transaction.
func (s *Store) UpdateHostTx(ctx context.Context, tx *sql.Tx, h Host) error {
	cur, err := s.getHost(ctx, tx, h.Name)
	if err != nil {
		return err
	}
	if err := validateHost(&h); err != nil {
		return err
	}
	graph, err := loadDepGraph(ctx, tx)
	if err != nil {
		return err
	}
	if h.DependsOn, err = graph.resolve(h.Name, "", h.DependsOn); err != nil {
		return err
	}
	var hostCheck any
	if h.HostCheck != nil {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM checks WHERE host_id = ? AND name = ?`, cur.ID, *h.HostCheck).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return &FieldError{Field: "host_check", Code: "unknown_check", Params: map[string]any{"name": *h.HostCheck}}
		}
		if err != nil {
			return fmt.Errorf("inventory: host check: %w", err)
		}
		hostCheck = id
	}
	labels, _ := json.Marshal(h.Labels)
	deps, _ := json.Marshal(h.DependsOn)
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET address = ?, labels = ?, depends_on = ?, host_check_id = ?,
		disabled = ?, stopped_normal = ?, version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		h.Address, string(labels), string(deps), hostCheck, h.Disabled, h.StoppedNormal, db.FormatTime(s.clock.Now()), cur.ID, h.Version)
	if err != nil {
		return fmt.Errorf("inventory: update host: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return nil
}

// SetPackage records an administrator's choice of package for a host whose version is still
// version (nil: no package), or gives the choice back to Epiak with auto; it returns the host.
func (s *Store) SetPackage(ctx context.Context, name string, pkg *string, auto bool, version int64) (Host, error) {
	by := ChosenAdmin
	if auto {
		by, pkg = ChosenAuto, nil // the next automatic pass fills it
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE hosts SET package = ?, package_chosen_by = ?, version = version + 1, updated_at = ?
			WHERE name = ? AND version = ?`, pkg, by, db.FormatTime(s.clock.Now()), name, version)
		if err != nil {
			return fmt.Errorf("inventory: set package: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := s.getHost(ctx, tx, name); err != nil {
				return err
			}
			return ErrVersionConflict
		}
		return nil
	})
	if err != nil {
		return Host{}, err
	}
	return s.GetHost(ctx, name)
}

// SetPackageTx sets a host's package inside the caller's transaction, as SetPackage does but
// without a version: an import, whose whole difference was already checked (research R13).
func (s *Store) SetPackageTx(ctx context.Context, tx *sql.Tx, name string, pkg *string, auto bool) error {
	by := ChosenAdmin
	if auto {
		by, pkg = ChosenAuto, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET package = ?, package_chosen_by = ?, version = version + 1, updated_at = ?
		WHERE name = ?`, pkg, by, db.FormatTime(s.clock.Now()), name)
	if err != nil {
		return fmt.Errorf("inventory: set package: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AutoPackages sets the package Epiak chose for each host in want (nil: none), leaving the hosts
// whose package an administrator chose; it returns the hosts whose package changed. A host not in
// want keeps its package. It does not change the host's version: no person changed the host.
func (s *Store) AutoPackages(ctx context.Context, want map[string]*string) ([]string, error) {
	var changed []string
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		changed = changed[:0]
		rows, err := tx.QueryContext(ctx, `SELECT name, package FROM hosts WHERE package_chosen_by = 'auto'`)
		if err != nil {
			return fmt.Errorf("inventory: auto packages: %w", err)
		}
		type row struct {
			name string
			pkg  sql.NullString
		}
		var cur []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.name, &r.pkg); err != nil {
				_ = rows.Close()
				return err
			}
			cur = append(cur, r)
		}
		_ = rows.Close()
		for _, r := range cur {
			w, ok := want[r.name]
			if !ok || (w == nil && !r.pkg.Valid) || (w != nil && r.pkg.Valid && *w == r.pkg.String) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE hosts SET package = ? WHERE name = ? AND package_chosen_by = 'auto'`, w, r.name); err != nil {
				return fmt.Errorf("inventory: auto package of %s: %w", r.name, err)
			}
			changed = append(changed, r.name)
		}
		return nil
	})
	return changed, err
}

// Removed lists the objects that depended on a removed host and lost that dependency, for the
// audit log (spec 002 edge case).
type Removed struct {
	Hosts  []string // hosts whose depends_on lost the removed host
	Checks []int64  // standalone checks whose depends_on lost it
}

// DeleteHost removes a host whose version is still version, with its checks, and removes it from
// every depends_on.
func (s *Store) DeleteHost(ctx context.Context, name string, version int64) (Removed, error) {
	var out Removed
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.DeleteHostTx(ctx, tx, name, version)
		return err
	})
	return out, err
}

// DeleteHostTx is DeleteHost inside the caller's transaction.
func (s *Store) DeleteHostTx(ctx context.Context, tx *sql.Tx, name string, version int64) (Removed, error) {
	var out Removed
	h, err := s.getHost(ctx, tx, name)
	if err != nil {
		return out, err
	}
	// Maintenance windows of the host and its checks go with them.
	if _, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE object = ? OR object IN
		(SELECT 'check:' || id FROM checks WHERE host_id = ?)`, h.Key(), h.ID); err != nil {
		return out, fmt.Errorf("inventory: delete host windows: %w", err)
	}
	checkIDs, err := s.CheckIDsTx(ctx, tx, h.ID)
	if err != nil {
		return out, err
	}
	checkRefs := make([]string, len(checkIDs))
	for i, id := range checkIDs {
		checkRefs[i] = CheckDepRef(id)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM hosts WHERE name = ? AND version = ?`, name, version)
	if err != nil {
		return out, fmt.Errorf("inventory: delete host: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return out, ErrVersionConflict
	}
	// The agent's history rows name the host, so a host created later under the same name would
	// inherit them (spec 034).
	for _, table := range []string{"action_runs", "agent_gaps", "agent_updates"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE host = ?`, name); err != nil {
			return out, fmt.Errorf("inventory: delete host %s: %w", table, err)
		}
	}
	// The host's name and the references to its checks, which went with it: one scan of each table
	// for all of them (#498).
	return s.dropRef(ctx, tx, db.FormatTime(s.clock.Now()), append([]string{name}, checkRefs...)...)
}

const hostColumns = `id, name, address, labels, depends_on,
	(SELECT name FROM checks c WHERE c.id = hosts.host_check_id), version, package, package_chosen_by,
	(SELECT name FROM proxmox_clusters p WHERE p.id = hosts.proxmox_cluster_id), proxmox_id, proxmox_created,
	(SELECT name FROM coolify_instances c WHERE c.id = hosts.coolify_instance_id), coolify_id, coolify_created,
	disabled, stopped_normal,
	COALESCE(proxmox_parent, coolify_parent, plugin_parent, ''),
	(SELECT name FROM plugins p WHERE p.id = hosts.plugin_id), plugin_object, plugin_created`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// GetHost returns one host.
func (s *Store) GetHost(ctx context.Context, name string) (Host, error) {
	return s.getHost(ctx, s.db.Read(), name)
}

func (s *Store) getHost(ctx context.Context, q querier, name string) (Host, error) {
	h, err := scanHost(q.QueryRowContext(ctx, `SELECT `+hostColumns+` FROM hosts WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return Host{}, ErrNotFound
	}
	return h, err
}

func scanHost(row interface{ Scan(...any) error }) (Host, error) {
	var h Host
	var labels, deps string
	var hostCheck sql.NullString
	var pkg, cluster, pveID sql.NullString
	var created bool
	var coolInstance, coolID sql.NullString
	var coolCreated bool
	var plugName, plugObject sql.NullString
	var plugCreated bool
	if err := row.Scan(&h.ID, &h.Name, &h.Address, &labels, &deps, &hostCheck, &h.Version, &pkg, &h.PackageChosenBy,
		&cluster, &pveID, &created, &coolInstance, &coolID, &coolCreated, &h.Disabled, &h.StoppedNormal, &h.RunsOn,
		&plugName, &plugObject, &plugCreated); err != nil {
		return h, err
	}
	if plugName.Valid && plugObject.Valid {
		h.Plugin = &PluginLink{Plugin: plugName.String, ID: plugObject.String, Created: plugCreated}
	}
	if coolInstance.Valid && coolID.Valid {
		h.Coolify = &CoolifyLink{Instance: coolInstance.String, ID: coolID.String, Created: coolCreated}
	}
	if cluster.Valid && pveID.Valid {
		h.Proxmox = &ProxmoxLink{Cluster: cluster.String, ID: pveID.String, Created: created}
	}
	if pkg.Valid {
		h.Package = &pkg.String
	}
	if hostCheck.Valid {
		h.HostCheck = &hostCheck.String
	}
	if err := json.Unmarshal([]byte(labels), &h.Labels); err != nil {
		return h, fmt.Errorf("inventory: host %s labels: %w", h.Name, err)
	}
	if err := json.Unmarshal([]byte(deps), &h.DependsOn); err != nil {
		return h, fmt.Errorf("inventory: host %s depends_on: %w", h.Name, err)
	}
	return h, nil
}

// ListHosts returns every host, ordered by name.
func (s *Store) ListHosts(ctx context.Context) ([]Host, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+hostColumns+` FROM hosts ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("inventory: list hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Host{}
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SetDisabledTx disables or enables a host inside the caller's transaction, as the host page does
// but without a version: a bulk change reads everything it names in the same transaction (spec 017).
func (s *Store) SetDisabledTx(ctx context.Context, tx *sql.Tx, name string, disabled bool) error {
	res, err := tx.ExecContext(ctx, `UPDATE hosts SET disabled = ?, version = version + 1, updated_at = ? WHERE name = ?`,
		disabled, db.FormatTime(s.clock.Now()), name)
	if err != nil {
		return fmt.Errorf("inventory: set disabled: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DisabledHosts returns the names of the disabled hosts.
func (s *Store) DisabledHosts(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT name FROM hosts WHERE disabled = 1`)
	if err != nil {
		return nil, fmt.Errorf("inventory: disabled hosts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}
