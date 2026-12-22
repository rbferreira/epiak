// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/checkparams"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/jsonexpect"
	"github.com/rbferreira/epiak/internal/secrets"
)

// Params are a check's parameters; each type uses some of them (data-model.md). They live in
// internal/checkparams, which the agent can import without the inventory (spec 092).
type Params = checkparams.Params

// Bounds of a speed check (spec 075), in seconds, and its default server.
const (
	SpeedMinIntervalS     = 600
	SpeedMaxIntervalS     = 86400
	SpeedDefaultIntervalS = 21600
	SpeedMinTimeoutS      = 20 // two phases of 8 s and the connections
	SpeedDefaultTimeoutS  = 40
	SpeedMaxTimeoutS      = 120
	SpeedDefaultURL       = checkparams.SpeedDefaultURL
)

// DNS record types a check can ask for (research R4).
var RecordTypes = []string{"A", "AAAA", "CNAME", "MX", "NS", "TXT", "PTR", "SRV"}

var statusPattern = regexp.MustCompile(`^[1-5][0-9][0-9](-[1-5][0-9][0-9])?(,[1-5][0-9][0-9](-[1-5][0-9][0-9])?)*$`)

func isIP(a string) bool { return net.ParseIP(a) != nil }

func outOfRange(field string, lo, hi int64) error {
	return &FieldError{Field: field, Code: "out_of_range", Params: map[string]any{"min": lo, "max": hi}}
}

// validateJSONExpectation checks the path, the comparison and the value of an HTTP check's JSON
// expectation (spec 080), and fills the comparison: exists when only a path is given. With no path
// there is no expectation, and the other two must be empty.
func validateJSONExpectation(p *Params) error {
	p.JSONPath = strings.TrimSpace(p.JSONPath)
	if p.JSONPath == "" {
		if p.JSONOp != "" || p.JSONValue != "" {
			return &FieldError{Field: "params.json_path", Code: "invalid_json_path"}
		}
		return nil
	}
	if _, err := jsonexpect.ParsePath(p.JSONPath); err != nil {
		return &FieldError{Field: "params.json_path", Code: "invalid_json_path"}
	}
	if p.JSONOp == "" {
		p.JSONOp = jsonexpect.Exists
	}
	if !slices.Contains(jsonexpect.Ops, p.JSONOp) {
		return &FieldError{Field: "params.json_op", Code: "invalid_choice", Params: map[string]any{"field": "params.json_op", "allowed": strings.Join(jsonexpect.Ops, ", ")}}
	}
	if !jsonexpect.ValidValue(p.JSONOp, p.JSONValue) {
		return &FieldError{Field: "params.json_value", Code: "invalid_json_value", Params: map[string]any{"max": jsonexpect.MaxValueLen}}
	}
	return nil
}

// validateCheck fills defaults and checks c. hostAddress is the address of its host, or "".
// secret is the new secret, if any; hadSecret says whether one is stored.
func validateCheck(c *Check, hostAddress, secret string, hadSecret bool) error {
	if !namePattern.MatchString(c.Name) {
		return &FieldError{Field: "name", Code: "invalid_name"}
	}
	// A speed test moves tens of megabytes, so it runs rarely and may take long (spec 075).
	minInterval, maxInterval, defInterval, defTimeout, minTimeout, maxTimeout := int64(10), int64(3600), int64(30), int64(10), int64(1), int64(0)
	if c.Type == TypeSpeed {
		minInterval, maxInterval, defInterval, defTimeout, minTimeout, maxTimeout = SpeedMinIntervalS, SpeedMaxIntervalS,
			SpeedDefaultIntervalS, SpeedDefaultTimeoutS, SpeedMinTimeoutS, SpeedMaxTimeoutS
	}
	if c.IntervalS == 0 {
		c.IntervalS = defInterval
	}
	if c.IntervalS < minInterval || c.IntervalS > maxInterval {
		return outOfRange("interval_s", minInterval, maxInterval)
	}
	if c.TimeoutS == 0 {
		c.TimeoutS = min(defTimeout, c.IntervalS)
	}
	if c.TimeoutS < minTimeout || c.TimeoutS > c.IntervalS || (maxTimeout > 0 && c.TimeoutS > maxTimeout) {
		hi := c.IntervalS
		if maxTimeout > 0 {
			hi = min(hi, maxTimeout)
		}
		return outOfRange("timeout_s", minTimeout, hi)
	}
	if c.ConfirmS < 0 || c.ConfirmS > 3600 {
		return outOfRange("confirm_s", 0, 3600)
	}
	if c.RecoverS < 0 || c.RecoverS > 3600 {
		return outOfRange("recover_s", 0, 3600)
	}
	if c.Severity == "" {
		c.Severity = High
	}
	if !ValidSeverity(c.Severity) {
		return &FieldError{Field: "severity", Code: "invalid_choice", Params: map[string]any{"field": "severity", "allowed": "critical, high, medium, info"}}
	}
	deps, err := cleanDeps(c.DependsOn)
	if err != nil {
		return err
	}
	c.DependsOn = deps
	p := &c.Params
	// An empty address is kept empty: the check follows its host's address when that changes.
	needAddress := func() error {
		a := p.Address
		if a == "" {
			a = hostAddress
		}
		if !validAddress(a) {
			return &FieldError{Field: "params.address", Code: "invalid_address"}
		}
		return nil
	}
	needCA := func() error {
		if p.TLSCAPEM != "" && !x509.NewCertPool().AppendCertsFromPEM([]byte(p.TLSCAPEM)) {
			return &FieldError{Field: "params.tls_ca_pem", Code: "invalid_ca"}
		}
		return nil
	}
	var keep Params
	switch c.Type {
	case TypePing:
		if err := needAddress(); err != nil {
			return err
		}
		keep = Params{Address: p.Address}
	case TypeTCP:
		if err := needAddress(); err != nil {
			return err
		}
		if p.Port < 1 || p.Port > 65535 {
			return outOfRange("params.port", 1, 65535)
		}
		keep = Params{Address: p.Address, Port: p.Port}
	case TypeDNS:
		if p.Name == "" || !hostnamePattern.MatchString(p.Name) && !isIP(p.Name) {
			return &FieldError{Field: "params.name", Code: "invalid_address"}
		}
		if p.RecordType == "" {
			p.RecordType = "A"
		}
		p.RecordType = strings.ToUpper(p.RecordType)
		if !slices.Contains(RecordTypes, p.RecordType) {
			return &FieldError{Field: "params.record_type", Code: "invalid_choice", Params: map[string]any{"field": "params.record_type", "allowed": strings.Join(RecordTypes, ", ")}}
		}
		if p.Server != "" {
			if _, port, err := net.SplitHostPort(p.Server); err != nil || port == "" {
				p.Server = net.JoinHostPort(p.Server, "53")
			}
			host, _, _ := net.SplitHostPort(p.Server)
			if !validAddress(host) {
				return &FieldError{Field: "params.server", Code: "invalid_address"}
			}
		}
		keep = Params{Name: p.Name, RecordType: p.RecordType, Server: p.Server, Expected: p.Expected}
	case TypeHTTP:
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return &FieldError{Field: "params.url", Code: "invalid_url"}
		}
		if p.Method == "" {
			p.Method = http.MethodGet
		}
		p.Method = strings.ToUpper(p.Method)
		switch p.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		default:
			return &FieldError{Field: "params.method", Code: "invalid_choice", Params: map[string]any{"field": "params.method", "allowed": "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS"}}
		}
		for k := range p.Headers {
			if k == "" || strings.ContainsAny(k, " :\r\n") {
				return &FieldError{Field: "params.headers", Code: "invalid_header", Params: map[string]any{"name": k}}
			}
		}
		if p.ExpectedStatus == "" {
			p.ExpectedStatus = "200-299"
		}
		p.ExpectedStatus = strings.ReplaceAll(p.ExpectedStatus, " ", "")
		if !statusPattern.MatchString(p.ExpectedStatus) {
			return &FieldError{Field: "params.expected_status", Code: "invalid_status_list"}
		}
		if p.ContentMatch == "" {
			p.ContentMatch = "contains"
		}
		switch p.ContentMatch {
		case "contains":
		case "regex":
			if _, err := regexp.Compile(p.ExpectedContent); err != nil {
				return &FieldError{Field: "params.expected_content", Code: "invalid_regex"}
			}
		default:
			return &FieldError{Field: "params.content_match", Code: "invalid_choice", Params: map[string]any{"field": "params.content_match", "allowed": "contains, regex"}}
		}
		if err := validateJSONExpectation(p); err != nil {
			return err
		}
		if p.FollowRedirects == nil {
			t := true
			p.FollowRedirects = &t
		}
		if p.AuthKind == "" {
			p.AuthKind = "none"
		}
		switch p.AuthKind {
		case "none":
			p.AuthUsername = ""
		case "basic":
			if p.AuthUsername == "" || (secret == "" && !hadSecret) {
				return &FieldError{Field: "params.auth_kind", Code: "auth_incomplete"}
			}
		case "bearer":
			p.AuthUsername = ""
			if secret == "" && !hadSecret {
				return &FieldError{Field: "params.auth_kind", Code: "auth_incomplete"}
			}
		default:
			return &FieldError{Field: "params.auth_kind", Code: "invalid_choice", Params: map[string]any{"field": "params.auth_kind", "allowed": "none, basic, bearer"}}
		}
		if err := needCA(); err != nil {
			return err
		}
		keep = Params{URL: p.URL, Method: p.Method, Headers: p.Headers, Body: p.Body, ExpectedStatus: p.ExpectedStatus,
			ExpectedContent: p.ExpectedContent, ContentMatch: p.ContentMatch, FollowRedirects: p.FollowRedirects,
			JSONPath: p.JSONPath, JSONOp: p.JSONOp, JSONValue: p.JSONValue, AuthKind: p.AuthKind, AuthUsername: p.AuthUsername, TLSCAPEM: p.TLSCAPEM, TLSSkipVerify: p.TLSSkipVerify}
	case TypeTLS:
		if err := needAddress(); err != nil {
			return err
		}
		if p.Port == 0 {
			p.Port = 443
		}
		if p.Port < 1 || p.Port > 65535 {
			return outOfRange("params.port", 1, 65535)
		}
		if p.NoticeDays == 0 {
			p.NoticeDays = 30
		}
		if p.AlertDays == 0 {
			p.AlertDays = 14
		}
		if p.AlertDays < 1 || p.AlertDays > 365 {
			return outOfRange("params.alert_days", 1, 365)
		}
		if p.NoticeDays < p.AlertDays || p.NoticeDays > 365 {
			return outOfRange("params.notice_days", int64(p.AlertDays), 365)
		}
		if err := needCA(); err != nil {
			return err
		}
		keep = Params{Address: p.Address, Port: p.Port, ServerName: p.ServerName, NoticeDays: p.NoticeDays,
			AlertDays: p.AlertDays, TLSCAPEM: p.TLSCAPEM, TLSSkipVerify: p.TLSSkipVerify}
	case TypeSpeed:
		if p.URL == "" {
			p.URL = SpeedDefaultURL
		}
		u, err := url.Parse(p.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return &FieldError{Field: "params.url", Code: "invalid_url"}
		}
		// Written so that NaN fails: every comparison with it is false.
		if !(p.PlanDownMbps >= 1 && p.PlanDownMbps <= 1e6) {
			return outOfRange("params.plan_down_mbps", 1, 1000000)
		}
		if !(p.PlanUpMbps >= 0 && p.PlanUpMbps <= 1e6) {
			return outOfRange("params.plan_up_mbps", 0, 1000000)
		}
		if p.MinPercent == 0 {
			p.MinPercent = 70
		}
		if p.MinPercent < 1 || p.MinPercent > 100 {
			return outOfRange("params.min_percent", 1, 100)
		}
		keep = Params{URL: p.URL, PlanDownMbps: p.PlanDownMbps, PlanUpMbps: p.PlanUpMbps, MinPercent: p.MinPercent}
	case TypeLocal:
		if c.Host == "" || p.Run == "" {
			return &FieldError{Field: "type", Code: "field_read_only"}
		}
		keep = Params{Run: p.Run, File: p.File}
	default:
		return &FieldError{Field: "type", Code: "invalid_choice", Params: map[string]any{"field": "type", "allowed": "ping, tcp, dns, http, tls, speed"}}
	}
	c.Params = keep
	return normalizeVantages(c)
}

// Hidden stands for what a reader who cannot edit a check does not see of it (spec 082, E5).
const Hidden = "(hidden)"

// ParamsForViewer is p as someone who cannot edit checks may read it: header values and the
// request body hidden, and URLs without a user, query or fragment. People put API keys in headers
// and tokens in query strings; the sealed secret is the place for credentials, but not everyone
// uses it.
func ParamsForViewer(p Params) Params {
	if len(p.Headers) > 0 {
		h := make(map[string]string, len(p.Headers))
		for k := range p.Headers {
			h[k] = Hidden
		}
		p.Headers = h
	}
	if p.Body != "" {
		p.Body = Hidden
	}
	p.URL = secrets.HideQuery(p.URL)
	return p
}

// ValidateCheck fills a check's defaults and validates it as if its secret were stored, for
// comparing what an import would store with what is stored.
func ValidateCheck(c *Check, hostAddress string) error {
	return validateCheck(c, hostAddress, "", true)
}

// followsHostAddress says whether a check with no address of its own runs against its host's
// current one: DNS, HTTP and speed name what they go to in the name or the URL instead.
func followsHostAddress(t string) bool { return t != TypeDNS && t != TypeHTTP && t != TypeSpeed }

// sameTarget says whether two checks would go to the same address, where a stored secret was
// typed for (spec 088). For a URL it is the endpoint (secrets.SameEndpoint, spec 082): the same
// comparison saving uses, so a test and a save never disagree about a stored secret. A different
// type is a different address.
func sameTarget(a, b Check) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case TypeHTTP, TypeSpeed:
		return secrets.SameEndpoint(a.Params.URL, b.Params.URL)
	case TypeDNS:
		return sameHostName(a.Params.Name, b.Params.Name) && a.Params.Server == b.Params.Server
	case TypePing:
		return sameHostName(a.Params.Address, b.Params.Address)
	case TypeTCP, TypeTLS:
		return sameHostName(a.Params.Address, b.Params.Address) && a.Params.Port == b.Params.Port
	}
	return false
}

// sameHostName compares two host names or addresses by their letters, ignoring case, which DNS
// ignores. A trailing dot is a different spelling and is not equal: it names the same host, but
// not an address anybody typed a secret for.
func sameHostName(a, b string) bool { return a != "" && strings.EqualFold(a, b) }

// TestCheck prepares a check for one run and stores nothing (spec 088): the same validation
// creation uses, and its host's address where it has none of its own. For the check named by c.ID
// the host is the stored one, and its stored secret is opened only while the address is unchanged
// and the request did not send a secret of its own: secretProvided says the field was present, so
// an empty one is a removal, not "unchanged", and must not test with the stored secret. Otherwise
// the secret must be typed again, which validateCheck refuses as creation does.
func (s *Store) TestCheck(ctx context.Context, c Check, secret string, secretProvided bool) (Resolved, error) {
	if c.Type == TypeLocal {
		return Resolved{}, &FieldError{Field: "type", Code: "field_read_only"}
	}
	if c.Type == TypeSpeed {
		// A speed test moves tens of megabytes in two phases that need more than a test's 15
		// seconds: it could only ever answer "down", which would be a lie.
		return Resolved{}, &FieldError{Field: "type", Code: "invalid_choice", Params: map[string]any{"field": "type", "allowed": "ping, tcp, dns, http, tls"}}
	}
	q := s.db.Read()
	var sealed []byte
	hadSecret := false
	if c.ID != 0 {
		stored, storedSealed, err := s.getCheck(ctx, q, c.ID)
		if err != nil {
			return Resolved{}, err
		}
		c.Host, sealed = stored.Host, storedSealed
		hadSecret = !secretProvided && sealed != nil && sameTarget(stored, c)
	}
	_, addr, err := hostOf(ctx, q, c.Host)
	if err != nil {
		return Resolved{}, err
	}
	if err := validateCheck(&c, addr, secret, hadSecret); err != nil {
		return Resolved{}, err
	}
	if c.Params.Address == "" && followsHostAddress(c.Type) {
		c.Params.Address = addr
	}
	if hadSecret {
		plain, err := s.sealer.Open(sealed, secretAD(c.ID))
		if err != nil {
			return Resolved{}, fmt.Errorf("inventory: check %d secret: %w", c.ID, err)
		}
		secret = string(plain)
	}
	return Resolved{Check: c, Secret: secret}, nil
}

// usesSecret says whether the check's parameters call for a secret.
func (c Check) usesSecret() bool {
	return c.Type == TypeHTTP && (c.Params.AuthKind == "basic" || c.Params.AuthKind == "bearer")
}

// secretAD binds a sealed check secret to its row.
func secretAD(id int64) []byte { return []byte("checks/" + strconv.FormatInt(id, 10)) }

// hostOf returns the id and address of the named host, or a null id for "".
func hostOf(ctx context.Context, q querier, name string) (sql.NullInt64, string, error) {
	if name == "" {
		return sql.NullInt64{}, "", nil
	}
	var id int64
	var addr string
	err := q.QueryRowContext(ctx, `SELECT id, address FROM hosts WHERE name = ?`, name).Scan(&id, &addr)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.NullInt64{}, "", &FieldError{Field: "host", Code: "unknown_host", Params: map[string]any{"name": name}}
	}
	if err != nil {
		return sql.NullInt64{}, "", fmt.Errorf("inventory: host %s: %w", name, err)
	}
	return sql.NullInt64{Int64: id, Valid: true}, addr, nil
}

// CreateCheck stores a new check. secret is the HTTP password or token, or "".
func (s *Store) CreateCheck(ctx context.Context, c Check, secret string) (Check, error) {
	var id int64
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.CreateCheckTx(ctx, tx, c, secret)
		return err
	})
	if err != nil {
		return Check{}, err
	}
	return s.GetCheck(ctx, id)
}

// CreateCheckTx is CreateCheck inside the caller's transaction; it returns the new id. A local
// check cannot be created this way: only its host's agent defines it (FR-016).
func (s *Store) CreateCheckTx(ctx context.Context, tx *sql.Tx, c Check, secret string) (int64, error) {
	if c.Type == TypeLocal {
		return 0, &FieldError{Field: "type", Code: "field_read_only"}
	}
	hostID, addr, err := hostOf(ctx, tx, c.Host)
	if err != nil {
		return 0, err
	}
	if len(c.DependsOn) > 0 {
		graph, err := loadDepGraph(ctx, tx)
		if err != nil {
			return 0, err
		}
		if c.DependsOn, err = graph.resolve("", c.Host, c.DependsOn); err != nil {
			return 0, err
		}
	}
	return s.insertCheck(ctx, tx, &c, hostID, addr, secret)
}

func (s *Store) insertCheck(ctx context.Context, tx *sql.Tx, c *Check, hostID sql.NullInt64, addr, secret string) (int64, error) {
	if err := validateCheck(c, addr, secret, false); err != nil {
		return 0, err
	}
	if err := checkNewVantages(ctx, tx, *c, nil); err != nil {
		return 0, err
	}
	params, _ := json.Marshal(c.Params)
	deps, _ := json.Marshal(c.DependsOn)
	now := db.FormatTime(s.clock.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO checks (host_id, name, type, params, interval_s, timeout_s, confirm_s, recover_s,
		severity, flapping, micro_outages, reminders, depends_on, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hostID, c.Name, c.Type, string(params), c.IntervalS, c.TimeoutS, c.ConfirmS, c.RecoverS, c.Severity, c.Flapping,
		c.MicroOutages, c.Reminders, string(deps), c.Enabled, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return 0, ErrNameTaken
	}
	if err != nil {
		return 0, fmt.Errorf("inventory: create check: %w", err)
	}
	id, _ := res.LastInsertId()
	if err := writeVantages(ctx, tx, id, *c); err != nil {
		return 0, err
	}
	if c.usesSecret() && secret != "" {
		sealed, err := s.sealer.Seal([]byte(secret), secretAD(id))
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE checks SET secret = ? WHERE id = ?`, sealed, id); err != nil {
			return 0, fmt.Errorf("inventory: create check: %w", err)
		}
	}
	return id, nil
}

// UpdateCheck replaces a check whose version is still c.Version. Its host cannot change. An
// empty secret keeps the stored one, unless authentication is switched off.
func (s *Store) UpdateCheck(ctx context.Context, c Check, secret string) (Check, error) {
	if err := s.db.Write(ctx, func(tx *sql.Tx) error { return s.UpdateCheckTx(ctx, tx, c, secret) }); err != nil {
		return Check{}, err
	}
	return s.GetCheck(ctx, c.ID)
}

// UpdateCheckTx is UpdateCheck inside the caller's transaction.
func (s *Store) UpdateCheckTx(ctx context.Context, tx *sql.Tx, c Check, secret string) error {
	cur, sealed, err := s.getCheck(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	c.Host = cur.Host
	if err := localReadOnly(cur, c); err != nil {
		return err
	}
	_, addr, err := hostOf(ctx, tx, c.Host)
	if err != nil {
		return err
	}
	if err := validateCheck(&c, addr, secret, cur.HasSecret); err != nil {
		return err
	}
	if err := checkNewVantages(ctx, tx, c, cur.Vantages); err != nil {
		return err
	}
	if len(c.DependsOn) > 0 {
		// The host's state is what its host check reports, and it follows the host's dependencies:
		// a dependency set here would be accepted and then ignored. One already stored may stay.
		var isHostCheck bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hosts WHERE host_check_id = ?)`, c.ID).Scan(&isHostCheck); err != nil {
			return fmt.Errorf("inventory: host check: %w", err)
		}
		if isHostCheck && !slices.Equal(slices.Sorted(slices.Values(c.DependsOn)), slices.Sorted(slices.Values(cur.DependsOn))) {
			return &FieldError{Field: "depends_on", Code: "depends_on_host_check"}
		}
		graph, err := loadDepGraph(ctx, tx)
		if err != nil {
			return err
		}
		if c.DependsOn, err = graph.resolve(CheckDepRef(c.ID), c.Host, c.DependsOn); err != nil {
			return err
		}
	}
	// The stored credentials go only to the endpoint they were given for (spec 082, E3).
	if c.usesSecret() && secret == "" && len(sealed) > 0 && !sameTarget(cur, c) {
		return &FieldError{Field: "secret", Code: "new_address_needs_secret"}
	}
	switch {
	case !c.usesSecret():
		sealed = nil
	case secret != "":
		if sealed, err = s.sealer.Seal([]byte(secret), secretAD(c.ID)); err != nil {
			return err
		}
	}
	params, _ := json.Marshal(c.Params)
	deps, _ := json.Marshal(c.DependsOn)
	res, err := tx.ExecContext(ctx, `UPDATE checks SET name = ?, type = ?, params = ?, secret = ?, interval_s = ?,
		timeout_s = ?, confirm_s = ?, recover_s = ?, severity = ?, flapping = ?, micro_outages = ?, reminders = ?, depends_on = ?,
		enabled = ?, version = version + 1, updated_at = ? WHERE id = ? AND version = ?`,
		c.Name, c.Type, string(params), sealed, c.IntervalS, c.TimeoutS, c.ConfirmS, c.RecoverS, c.Severity, c.Flapping,
		c.MicroOutages, c.Reminders, string(deps), c.Enabled, db.FormatTime(s.clock.Now()), c.ID, c.Version)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrNameTaken
	}
	if err != nil {
		return fmt.Errorf("inventory: update check: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	return writeVantages(ctx, tx, c.ID, c)
}

// DeleteCheck removes a check whose version is still version. A host whose host check it was is
// left without one.
func (s *Store) DeleteCheck(ctx context.Context, id, version int64) error {
	return s.db.Write(ctx, func(tx *sql.Tx) error { return s.DeleteCheckTx(ctx, tx, id, version) })
}

// DeleteCheckTx is DeleteCheck inside the caller's transaction. A local check is removed on its
// host, not here.
func (s *Store) DeleteCheckTx(ctx context.Context, tx *sql.Tx, id, version int64) error {
	cur, _, err := s.getCheck(ctx, tx, id)
	if err != nil {
		return err
	}
	if cur.Type == TypeLocal {
		return &FieldError{Field: "type", Code: "local_check_on_host"}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM checks WHERE id = ? AND version = ?`, id, version)
	if err != nil {
		return fmt.Errorf("inventory: delete check: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrVersionConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM maintenance WHERE object = ?`, fmt.Sprintf("check:%d", id)); err != nil {
		return fmt.Errorf("inventory: delete check windows: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE hosts SET host_check_id = NULL WHERE host_check_id = ?`, id); err != nil {
		return err
	}
	// What depended on the check no longer does (spec 051).
	_, err = s.dropRef(ctx, tx, db.FormatTime(s.clock.Now()), CheckDepRef(id))
	return err
}

const checkColumns = `c.id, c.host_id, IFNULL(h.name, ''), c.name, c.type, c.params, c.secret, c.interval_s,
	c.timeout_s, c.confirm_s, c.recover_s, c.severity, c.flapping, c.micro_outages, c.reminders, c.depends_on, c.enabled, c.version,
	c.vantage_server, c.vantage_rule,
	(SELECT json_group_array(vh.name) FROM check_vantages cv JOIN hosts vh ON vh.id = cv.host_id WHERE cv.check_id = c.id)`

const checkFrom = ` FROM checks c LEFT JOIN hosts h ON h.id = c.host_id`

// GetCheck returns one check.
func (s *Store) GetCheck(ctx context.Context, id int64) (Check, error) {
	c, _, err := s.getCheck(ctx, s.db.Read(), id)
	return c, err
}

func (s *Store) getCheck(ctx context.Context, q querier, id int64) (Check, []byte, error) {
	c, sealed, err := scanCheck(q.QueryRowContext(ctx, `SELECT `+checkColumns+checkFrom+` WHERE c.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, nil, ErrNotFound
	}
	return c, sealed, err
}

func scanCheck(row interface{ Scan(...any) error }) (Check, []byte, error) {
	var c Check
	var params, deps, agents string
	var sealed []byte
	var server bool
	err := row.Scan(&c.ID, &c.hostID, &c.Host, &c.Name, &c.Type, &params, &sealed, &c.IntervalS, &c.TimeoutS,
		&c.ConfirmS, &c.RecoverS, &c.Severity, &c.Flapping, &c.MicroOutages, &c.Reminders, &deps, &c.Enabled, &c.Version,
		&server, &c.VantageRule, &agents)
	if err != nil {
		return c, nil, err
	}
	c.Vantages = vantagesOf(server, agents)
	if err := json.Unmarshal([]byte(params), &c.Params); err != nil {
		return c, nil, fmt.Errorf("inventory: check %d params: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(deps), &c.DependsOn); err != nil {
		return c, nil, fmt.Errorf("inventory: check %d depends_on: %w", c.ID, err)
	}
	c.HasSecret = sealed != nil
	return c, sealed, nil
}

// ListChecks returns the checks of host, or every check when host is "", ordered by host and
// name.
func (s *Store) ListChecks(ctx context.Context, host string) ([]Check, error) {
	rows, err := s.listChecks(ctx, host, false)
	out := make([]Check, len(rows))
	for i, r := range rows {
		out[i] = r.Check
	}
	return out, err
}

// Resolved is a check ready to run, with its secret opened.
type Resolved struct {
	Check
	Secret      string
	IsHostCheck bool
}

// Enabled returns the enabled checks ready to run, for the scheduler: with their secrets, and with
// their host's current address where they have none of their own. The checks of a disabled host
// are left out (spec 020).
func (s *Store) Enabled(ctx context.Context) ([]Resolved, error) { return s.listChecks(ctx, "", true) }

func (s *Store) listChecks(ctx context.Context, host string, enabledOnly bool) ([]Resolved, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT `+checkColumns+`, (h.host_check_id = c.id), IFNULL(h.address, '')`+checkFrom+`
		WHERE (? = '' OR h.name = ?) AND (? = 0 OR (c.enabled = 1 AND IFNULL(h.disabled, 0) = 0)) ORDER BY IFNULL(h.name, ''), c.name`,
		host, host, enabledOnly)
	if err != nil {
		return nil, fmt.Errorf("inventory: list checks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Resolved{}
	for rows.Next() {
		var r Resolved
		var isHost sql.NullBool
		var hostAddress string
		var sealed []byte
		var err error
		r.Check, sealed, err = scanCheck(scanAlso{rows, []any{&isHost, &hostAddress}})
		if err != nil {
			return nil, err
		}
		r.IsHostCheck = isHost.Bool
		if enabledOnly && r.Params.Address == "" && followsHostAddress(r.Type) {
			r.Params.Address = hostAddress // ready to run: the host's current address
		}
		if enabledOnly && sealed != nil {
			plain, err := s.sealer.Open(sealed, secretAD(r.ID))
			if err != nil {
				return nil, fmt.Errorf("inventory: check %d secret: %w", r.ID, err)
			}
			r.Secret = string(plain)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// scanAlso scans the check columns plus extra trailing columns.
type scanAlso struct {
	rows  *sql.Rows
	extra []any
}

func (s scanAlso) Scan(dest ...any) error { return s.rows.Scan(append(dest, s.extra...)...) }

// Interval, Timeout and Confirm as durations, for the scheduler and the engine.
func (c Check) Interval() time.Duration { return time.Duration(c.IntervalS) * time.Second }

// Timeout is the time one run may take.
func (c Check) Timeout() time.Duration { return time.Duration(c.TimeoutS) * time.Second }

// Confirm is how long a failure lasts before it opens an incident.
func (c Check) Confirm() time.Duration { return time.Duration(c.ConfirmS) * time.Second }

// CheckRef names a check and its host, without its parameters.
type CheckRef struct {
	ID   int64
	Host string // "" for a standalone check
	Name string
}

// Key is the check's object key, as Check.Key.
func (c CheckRef) Key() string { return fmt.Sprintf("check:%d", c.ID) }

// CheckRefs lists every check by id, host and name only: the overview needs no more, and reading
// whole checks was nine tenths of its time at 2,500 checks (spec 004).
func (s *Store) CheckRefs(ctx context.Context) ([]CheckRef, error) {
	rows, err := s.db.Read().QueryContext(ctx, `SELECT c.id, IFNULL(h.name, ''), c.name FROM checks c
		LEFT JOIN hosts h ON h.id = c.host_id`)
	if err != nil {
		return nil, fmt.Errorf("inventory: check refs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []CheckRef
	for rows.Next() {
		var r CheckRef
		if err := rows.Scan(&r.ID, &r.Host, &r.Name); err != nil {
			return nil, fmt.Errorf("inventory: check refs: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
