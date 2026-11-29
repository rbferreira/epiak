// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

type fixture struct {
	dir   string
	db    *db.DB
	store *Store
	clk   *clock.Fake
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(bg, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC))
	return &fixture{dir: dir, db: d, clk: clk, store: &Store{DB: d, Clock: clk, Sealer: sealer}}
}

func s3Input(f *fakeS3, secret *string) Input {
	return Input{Kind: KindS3, Secret: secret, S3: &S3{Endpoint: f.URL, Region: "eu-test-1", Bucket: testBucket, Prefix: "/epiak/",
		AccessKeyID: testKeyID, PathStyle: true}}
}

func ptr(s string) *string { return &s }

func TestPutNeverReturnsTheSecretAndSealsIt(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	v, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != KindS3 || !v.SecretSet || v.Version != 1 || v.S3.Prefix != "epiak" {
		t.Fatalf("view = %+v", v)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), testSecret) {
		t.Errorf("the view carries the secret: %s", raw)
	}
	// On disk it is sealed: not in the database file, not in the clear.
	for _, name := range []string{"epiak.db", "epiak.db-wal"} {
		b, err := os.ReadFile(filepath.Join(fx.dir, name))
		if err == nil && bytes.Contains(b, []byte(testSecret)) {
			t.Errorf("%s holds the secret in the clear", name)
		}
	}
}

func TestPutRules(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	if _, err := fx.store.Put(bg, s3Input(f, nil), 0, "a"); !isField(err, "secret", "offsite_required") {
		t.Errorf("a new target without its secret: %v", err)
	}
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); !errors.Is(err, ErrVersionConflict) {
		t.Errorf("a stale version: %v", err)
	}
	// Keeping the secret works for the same account at the same address, and changes the version.
	in := s3Input(f, nil)
	in.S3.Bucket = "another-bucket"
	v, err := fx.store.Put(bg, in, 1, "a")
	if err != nil || v.Version != 2 || !v.SecretSet {
		t.Fatalf("same destination, new bucket: %+v %v", v, err)
	}
	// A new address or account needs the secret again: it goes only where it was given for.
	in = s3Input(f, nil)
	in.S3.Endpoint = "https://s3.example.com"
	if _, err := fx.store.Put(bg, in, 2, "a"); !isField(err, "secret", "offsite_new_address_needs_secret") {
		t.Errorf("new address: %v", err)
	}
	in = s3Input(f, nil)
	in.S3.AccessKeyID = "AKIAOTHERKEY"
	if _, err := fx.store.Put(bg, in, 2, "a"); !isField(err, "secret", "offsite_new_address_needs_secret") {
		t.Errorf("new account: %v", err)
	}
	// Validation.
	bad := s3Input(f, ptr("x"))
	bad.S3.Endpoint = "ftp://s3.example.com"
	if _, err := fx.store.Put(bg, bad, 2, "a"); !isField(err, "endpoint", "offsite_endpoint_invalid") {
		t.Errorf("endpoint: %v", err)
	}
	bad = s3Input(f, ptr("x"))
	bad.S3.Bucket = "a/b"
	if _, err := fx.store.Put(bg, bad, 2, "a"); !isField(err, "bucket", "offsite_bucket_invalid") {
		t.Errorf("bucket: %v", err)
	}
	if _, err := fx.store.Put(bg, Input{Kind: "ftp"}, 2, "a"); !isField(err, "kind", "invalid_choice") {
		t.Errorf("kind: %v", err)
	}
	// None removes it.
	v, err = fx.store.Put(bg, Input{Kind: KindNone}, 2, "a")
	if err != nil || v.Kind != KindNone {
		t.Fatalf("remove: %+v %v", v, err)
	}
	if _, err := fx.store.Open(bg); !errors.Is(err, ErrNone) {
		t.Errorf("Open after removal: %v", err)
	}
}

func isField(err error, field, code string) bool {
	var fe *FieldError
	return errors.As(err, &fe) && fe.Field == field && fe.Code == code
}

func TestSFTPInputIsValidated(t *testing.T) {
	good := SFTP{Host: "backup.example.com", Port: 0, Username: "epiak", Auth: AuthPassword, Directory: "/srv/epiak",
		HostKeyFingerprint: "SHA256:" + strings.Repeat("a", 43)}
	for name, tc := range map[string]struct {
		mut   func(*SFTP)
		field string
		code  string
	}{
		"no host":           {func(s *SFTP) { s.Host = "" }, "host", "offsite_required"},
		"host with path":    {func(s *SFTP) { s.Host = "backup.example.com/x" }, "host", "offsite_host_invalid"},
		"host with ssh":     {func(s *SFTP) { s.Host = "sftp://backup.example.com" }, "host", "offsite_host_invalid"},
		"port too big":      {func(s *SFTP) { s.Port = 70000 }, "port", "out_of_range"},
		"no user":           {func(s *SFTP) { s.Username = "" }, "username", "offsite_required"},
		"no auth":           {func(s *SFTP) { s.Auth = "" }, "auth", "invalid_choice"},
		"no directory":      {func(s *SFTP) { s.Directory = "" }, "directory", "offsite_required"},
		"no fingerprint":    {func(s *SFTP) { s.HostKeyFingerprint = "" }, "host_key_fingerprint", "offsite_required"},
		"not a fingerprint": {func(s *SFTP) { s.HostKeyFingerprint = "ab:cd:ef" }, "host_key_fingerprint", "offsite_fingerprint_invalid"},
	} {
		s := good
		tc.mut(&s)
		in := Input{Kind: KindSFTP, SFTP: &s}
		if _, err := in.Config(); !isField(err, tc.field, tc.code) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := Input{Kind: KindSFTP, SFTP: &good}
	cfg, err := in.Config()
	if err != nil || cfg.SFTP.Port != 22 {
		t.Errorf("a good one: %+v %v", cfg, err)
	}
	// A key must be one Epiak can sign in with.
	if _, err := cleanSecret(cfg, "x"); err != nil { // password auth: any text
		t.Errorf("password: %v", err)
	}
	cfg.SFTP.Auth = AuthKey
	if _, err := cleanSecret(cfg, "not a key"); !isField(err, "secret", "offsite_key_invalid") {
		t.Errorf("key: %v", err)
	}
}

func TestSameDestination(t *testing.T) {
	a := Config{Kind: KindSFTP, SFTP: &SFTP{Host: "Backup.example.com", Port: 22, Username: "u", Auth: AuthPassword}}
	for name, tc := range map[string]struct {
		b    Config
		want bool
	}{
		"same, host in another case": {Config{Kind: KindSFTP, SFTP: &SFTP{Host: "backup.example.com", Port: 22, Username: "u", Auth: AuthPassword, Directory: "/else"}}, true},
		"other port":                 {Config{Kind: KindSFTP, SFTP: &SFTP{Host: "backup.example.com", Port: 2222, Username: "u", Auth: AuthPassword}}, false},
		"other user":                 {Config{Kind: KindSFTP, SFTP: &SFTP{Host: "backup.example.com", Port: 22, Username: "v", Auth: AuthPassword}}, false},
		"other way to sign in":       {Config{Kind: KindSFTP, SFTP: &SFTP{Host: "backup.example.com", Port: 22, Username: "u", Auth: AuthKey}}, false},
		"other kind":                 {Config{Kind: KindS3, S3: &S3{}}, false},
	} {
		if got := SameDestination(a, tc.b); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestRecordAndResetOnNewSettings(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	if err := fx.store.Record(bg, Status{At: fx.clk.Now(), OK: false, Error: "x"}); err != nil {
		t.Fatalf("recording with no target must do nothing: %v", err)
	}
	if st, _ := fx.store.LastStatus(bg); st != nil {
		t.Fatalf("status with no target: %+v", st)
	}
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	at := fx.clk.Now()
	if err := fx.store.Record(bg, Status{At: at, OK: false, File: "a.epiak-backup", SizeBytes: 12, Error: "the service answered HTTP 403"}); err != nil {
		t.Fatal(err)
	}
	st, err := fx.store.LastStatus(bg)
	if err != nil || st == nil || st.OK || st.File != "a.epiak-backup" || st.SizeBytes != 12 || !st.At.Equal(at) || st.Error == "" {
		t.Fatalf("status = %+v %v", st, err)
	}
	// Saving the setting again starts with a clean status: that failure was another setting's.
	if _, err := fx.store.Put(bg, s3Input(f, nil), 1, "a"); err != nil {
		t.Fatal(err)
	}
	if st, _ := fx.store.LastStatus(bg); st != nil {
		t.Errorf("status kept after a new setting: %+v", st)
	}
}

func TestTestWithS3(t *testing.T) {
	fx := newFixture(t)
	f := newFakeS3(t)
	res, err := fx.store.Test(bg, s3Input(f, ptr(testSecret)))
	if err != nil || !res.OK {
		t.Fatalf("test: %+v %v", res, err)
	}
	if len(f.names()) != 0 {
		t.Errorf("the test file was left: %v", f.names())
	}
	if f.puts != 1 {
		t.Errorf("puts = %d", f.puts)
	}
	// Without a secret and nothing saved: asked for.
	if _, err := fx.store.Test(bg, s3Input(f, nil)); !isField(err, "secret", "offsite_required") {
		t.Errorf("no secret: %v", err)
	}
	// With the saved secret, for the saved destination.
	if _, err := fx.store.Put(bg, s3Input(f, ptr(testSecret)), 0, "a"); err != nil {
		t.Fatal(err)
	}
	if res, err := fx.store.Test(bg, s3Input(f, nil)); err != nil || !res.OK {
		t.Errorf("saved secret: %+v %v", res, err)
	}
	// A refusal is the service's own words.
	f.failPuts = true
	if _, err := fx.store.Test(bg, s3Input(f, nil)); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Errorf("refusal: %v", err)
	}
	// An unsaved form pointing elsewhere does not get the saved secret.
	other := s3Input(f, nil)
	other.S3.AccessKeyID = "AKIAOTHER"
	if _, err := fx.store.Test(bg, other); !isField(err, "secret", "offsite_required") {
		t.Errorf("other account: %v", err)
	}
}

func TestTestWithSFTPShowsTheHostKeyFirst(t *testing.T) {
	fx := newFixture(t)
	s := newSSHServer(t)
	in := Input{Kind: KindSFTP, Secret: ptr("pw"), SFTP: &SFTP{Host: s.addr, Port: s.port, Username: "epiak", Auth: AuthPassword, Directory: "backups"}}
	res, err := fx.store.Test(bg, in)
	if err != nil || res.OK || res.HostKey != s.fingerprint || res.HostKeyType != "ssh-ed25519" {
		t.Fatalf("first test: %+v %v", res, err)
	}
	if entries, _ := os.ReadDir(s.root); len(entries) != 0 {
		t.Errorf("nothing may be sent before the key is confirmed: %v", entries)
	}
	in.SFTP.HostKeyFingerprint = res.HostKey
	res, err = fx.store.Test(bg, in)
	if err != nil || !res.OK {
		t.Fatalf("confirmed: %+v %v", res, err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.root, "backups", "*")); len(left) != 0 {
		t.Errorf("test file left: %v", left)
	}
	in.SFTP.HostKeyFingerprint = "SHA256:" + strings.Repeat("A", 43)
	var hk *HostKeyError
	if _, err := fx.store.Test(bg, in); !errors.As(err, &hk) {
		t.Errorf("another key: %v", err)
	}
}
