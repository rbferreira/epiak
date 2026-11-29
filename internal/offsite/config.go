// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package offsite copies finished backups to a place that is not the Epiak machine: an
// S3-compatible bucket or an SFTP server (ADR-0007, spec 040). The copy is made after the local
// backup is written and never replaces it: a failure here is a status, not a failed backup.
package offsite

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Kinds of off-site target.
const (
	KindNone = "none"
	KindS3   = "s3"
	KindSFTP = "sftp"
)

// Authentication of an SFTP target.
const (
	AuthPassword = "password"
	AuthKey      = "key"
)

// MaxSinglePut is the largest file one S3 PUT carries (5 GiB, the service limit). Larger backups
// are not uploaded; the status says so.
const MaxSinglePut int64 = 5 << 30

// Limits of the fields.
const (
	maxText   = 500
	maxSecret = 16 * 1024 // a private key is the longest
)

// S3 is an S3-compatible target, without its secret.
type S3 struct {
	Endpoint    string `json:"endpoint"` // https://s3.example.com, no path
	Region      string `json:"region"`
	Bucket      string `json:"bucket"`
	Prefix      string `json:"prefix"` // key prefix, "" for the bucket's root
	AccessKeyID string `json:"access_key_id"`
	PathStyle   bool   `json:"path_style"` // https://endpoint/bucket/key instead of https://bucket.endpoint/key
}

// SFTP is an SFTP target, without its secret.
type SFTP struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	Auth               string `json:"auth"`      // password or key
	Directory          string `json:"directory"` // remote directory, made if missing
	HostKeyFingerprint string `json:"host_key_fingerprint"`
}

// Config is the target without its secret: what is stored in clear and shown back.
type Config struct {
	Kind string `json:"kind"`
	S3   *S3    `json:"s3,omitempty"`
	SFTP *SFTP  `json:"sftp,omitempty"`
}

// Input is a target to save or test. A nil Secret keeps the sealed one (S3: the secret access key;
// SFTP: the password or the private key, as Auth says); it never comes back in a response.
type Input struct {
	Kind   string  `json:"kind"`
	S3     *S3     `json:"s3,omitempty"`
	SFTP   *SFTP   `json:"sftp,omitempty"`
	Secret *string `json:"secret,omitempty"`
}

// FieldError is a value refused, with the field and a catalog code (locales/).
type FieldError struct {
	Field  string
	Code   string
	Params map[string]any
}

func (e *FieldError) Error() string { return fmt.Sprintf("offsite: %s: %s", e.Field, e.Code) }

func fieldErr(field, code string, params map[string]any) error {
	return &FieldError{Field: field, Code: code, Params: params}
}

// Config returns the part of in that is stored in clear, cleaned and validated. The kind "none"
// has nothing else.
func (in *Input) Config() (Config, error) {
	switch strings.TrimSpace(in.Kind) {
	case KindNone:
		return Config{Kind: KindNone}, nil
	case KindS3:
		if in.S3 == nil {
			return Config{}, fieldErr("s3", "offsite_required", nil)
		}
		s, err := cleanS3(*in.S3)
		return Config{Kind: KindS3, S3: &s}, err
	case KindSFTP:
		if in.SFTP == nil {
			return Config{}, fieldErr("sftp", "offsite_required", nil)
		}
		s, err := cleanSFTP(*in.SFTP)
		return Config{Kind: KindSFTP, SFTP: &s}, err
	}
	return Config{}, fieldErr("kind", "invalid_choice", map[string]any{"allowed": "none, s3, sftp"})
}

func text(field, v string, required bool) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" && required {
		return "", fieldErr(field, "offsite_required", nil)
	}
	if utf8.RuneCountInString(v) > maxText {
		return "", fieldErr(field, "offsite_too_long", map[string]any{"max": maxText})
	}
	return v, nil
}

func cleanS3(s S3) (S3, error) {
	var err error
	if s.Endpoint, err = text("endpoint", s.Endpoint, true); err != nil {
		return s, err
	}
	u, perr := url.Parse(s.Endpoint)
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return s, fieldErr("endpoint", "offsite_endpoint_invalid", nil)
	}
	s.Endpoint = u.Scheme + "://" + u.Host
	if s.Region, err = text("region", s.Region, false); err != nil {
		return s, err
	}
	if s.Region == "" {
		s.Region = "us-east-1" // the value S3-compatible servers that ignore regions accept
	}
	if s.Bucket, err = text("bucket", s.Bucket, true); err != nil {
		return s, err
	}
	if strings.ContainsAny(s.Bucket, "/ \t") {
		return s, fieldErr("bucket", "offsite_bucket_invalid", nil)
	}
	if s.Prefix, err = text("prefix", s.Prefix, false); err != nil {
		return s, err
	}
	s.Prefix = strings.Trim(s.Prefix, "/")
	if s.AccessKeyID, err = text("access_key_id", s.AccessKeyID, true); err != nil {
		return s, err
	}
	return s, nil
}

func cleanSFTP(s SFTP) (SFTP, error) {
	var err error
	if s.Host, err = text("host", s.Host, true); err != nil {
		return s, err
	}
	if strings.ContainsAny(s.Host, "/ \t@") || strings.Contains(s.Host, "://") {
		return s, fieldErr("host", "offsite_host_invalid", nil)
	}
	s.Host = strings.TrimSuffix(strings.TrimPrefix(s.Host, "["), "]") // a bracketed IPv6 address
	if s.Port == 0 {
		s.Port = 22
	}
	if s.Port < 1 || s.Port > 65535 {
		return s, fieldErr("port", "out_of_range", map[string]any{"min": 1, "max": 65535})
	}
	if s.Username, err = text("username", s.Username, true); err != nil {
		return s, err
	}
	if s.Auth != AuthPassword && s.Auth != AuthKey {
		return s, fieldErr("auth", "invalid_choice", map[string]any{"allowed": "password, key"})
	}
	if s.Directory, err = text("directory", s.Directory, true); err != nil {
		return s, err
	}
	if s.HostKeyFingerprint, err = text("host_key_fingerprint", s.HostKeyFingerprint, true); err != nil {
		return s, err
	}
	if !strings.HasPrefix(s.HostKeyFingerprint, "SHA256:") || len(s.HostKeyFingerprint) < 20 || strings.ContainsAny(s.HostKeyFingerprint, " \t\n") {
		return s, fieldErr("host_key_fingerprint", "offsite_fingerprint_invalid", nil)
	}
	return s, nil
}

// cleanSecret checks a secret given with a target.
func cleanSecret(cfg Config, secret string) (string, error) {
	if cfg.Kind == KindSFTP && cfg.SFTP.Auth == AuthKey {
		secret = strings.TrimSpace(secret) + "\n"
	}
	if secret == "" || secret == "\n" {
		return "", fieldErr("secret", "offsite_required", nil)
	}
	if utf8.RuneCountInString(secret) > maxSecret {
		return "", fieldErr("secret", "offsite_too_long", map[string]any{"max": maxSecret})
	}
	if cfg.Kind == KindSFTP && cfg.SFTP.Auth == AuthKey && parseKey(secret) != nil {
		return "", fieldErr("secret", "offsite_key_invalid", nil)
	}
	return secret, nil
}

// SameDestination reports whether a and b send to the same place as the same account, so a stored
// secret may be used with b. A new address, account or way of signing in needs the secret again:
// a secret goes only where it was given for.
func SameDestination(a, b Config) bool {
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case KindS3:
		return a.S3 != nil && b.S3 != nil && sameHost(a.S3.Endpoint, b.S3.Endpoint) && a.S3.AccessKeyID == b.S3.AccessKeyID
	case KindSFTP:
		return a.SFTP != nil && b.SFTP != nil && strings.EqualFold(a.SFTP.Host, b.SFTP.Host) && a.SFTP.Port == b.SFTP.Port &&
			a.SFTP.Username == b.SFTP.Username && a.SFTP.Auth == b.SFTP.Auth
	}
	return false
}

func sameHost(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

// hostPort is the dial address of an SFTP target.
func (s SFTP) hostPort() string { return net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) }

// Target is a place a backup file can be copied to.
type Target interface {
	// Put writes size bytes of src under name. The file appears under its final name only when
	// complete.
	Put(ctx context.Context, name string, src io.ReadSeeker, size int64) error
	// Names lists the files this target holds under the configured place.
	Names(ctx context.Context) ([]string, error)
	// Delete removes a file by name.
	Delete(ctx context.Context, name string) error
	// Close releases the connection.
	Close() error
}
