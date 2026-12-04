// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostaccess

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/secrets"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "epiak.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	sealer, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Store{DB: d, Clock: clock.Real(), Sealer: sealer}
}

func addHost(t *testing.T, s *Store, name, address string) {
	t.Helper()
	now := db.FormatTime(time.Now())
	err := s.DB.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `INSERT INTO hosts (name, address, created_at, updated_at) VALUES (?, ?, ?, ?)`,
			name, address, now, now)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStore(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addHost(t, s, "web1", "192.0.2.10")
	addHost(t, s, "web2", "192.0.2.11")

	for _, c := range []struct {
		in   Input
		code string
	}{
		{Input{Name: "a", User: "root", Mode: Diagnose, Hosts: []string{"web1"}}, "host_access_no_root"},
		{Input{Name: "a", User: "Bad User", Mode: Diagnose, Hosts: []string{"web1"}}, "host_access_bad_user"},
		{Input{Name: "a", User: "epiak", Mode: "all", Hosts: []string{"web1"}}, "invalid_choice"},
		{Input{Name: "a", User: "epiak", Mode: Diagnose}, "host_access_no_hosts"},
		{Input{Name: "a", User: "epiak", Mode: Diagnose, Hosts: []string{"nope"}}, "host_access_unknown_host"},
		{Input{Name: "a", User: "epiak", Mode: Diagnose, Port: 70000, Hosts: []string{"web1"}}, "out_of_range"},
		{Input{Name: "a", User: "epiak", Mode: Diagnose, Hosts: []string{"web1"}, PrivateKey: ptr("not a key")}, "host_access_bad_key"},
	} {
		_, err := s.Create(ctx, c.in, "admin")
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Code != c.code {
			t.Errorf("Create(%+v) = %v, want %s", c.in, err, c.code)
		}
	}

	a, err := s.Create(ctx, Input{Name: "web", User: "epiak", Mode: Diagnose, Hosts: []string{"web1", "web1"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if a.Port != 22 || len(a.Hosts) != 1 || !strings.HasPrefix(a.PublicKey, "ssh-ed25519 ") || !strings.HasSuffix(a.PublicKey, " epiak") {
		t.Fatalf("created %+v", a)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "key_sealed") {
		t.Fatalf("the private key shows: %s", raw)
	}
	// The sealed key opens only with its own access' associated data.
	var sealed []byte
	if err := s.DB.Read().QueryRowContext(ctx, `SELECT key_sealed FROM host_accesses WHERE id = ?`, a.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "PRIVATE") {
		t.Fatal("the key is stored in the clear")
	}
	if _, err := s.Sealer.Open(sealed, keyAD(a.ID+1)); err == nil {
		t.Fatal("the key opens with another access' data")
	}
	signer, err := s.signer(ctx, a.ID)
	if err != nil || authorizedLine(signer.PublicKey()) != a.PublicKey {
		t.Fatalf("signer: %v", err)
	}

	// One access per host.
	_, err = s.Create(ctx, Input{Name: "other", User: "epiak", Mode: Diagnose, Hosts: []string{"web1"}}, "admin")
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Code != "host_access_host_taken" {
		t.Fatalf("a second access to web1: %v", err)
	}

	// The feature is off: no target.
	if _, err := s.For(ctx, "web1"); !errors.Is(err, ErrOff) {
		t.Fatalf("For with the feature off: %v", err)
	}
	if err := s.enable(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.For(ctx, "web1"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("For before approval: %v", err)
	}
	if _, err := s.For(ctx, "web2"); !errors.Is(err, ErrNoAccess) {
		t.Fatalf("For a host without access: %v", err)
	}

	// A Test that found no sudo makes a mode with sudo refused there, and the effective mode diagnose.
	if err := s.Approve(ctx, a.ID, "web1", "SHA256:abc", "ssh-ed25519", "admin"); err != nil {
		t.Fatal(err)
	}
	a, _ = s.Get(ctx, a.ID)
	if err := s.saveTest(ctx, a.ID, a.Hosts[0].hostID, Found{User: "epiak", Sudo: false, System: "Linux"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, a.ID, Input{Name: "web", User: "epiak", Mode: RepairAsk, Hosts: []string{"web1"}}, a.Version, "admin")
	if !errors.As(err, &fe) || fe.Code != "host_access_no_sudo" || fe.Params["host"] != "web1" {
		t.Fatalf("repair without sudo: %v", err)
	}
	tg, err := s.For(ctx, "web1")
	if err != nil || tg.Mode != Diagnose || tg.Fingerprint != "SHA256:abc" {
		t.Fatalf("For: %+v %v", tg, err)
	}
	// A version conflict, then a removal.
	if _, err := s.Update(ctx, a.ID, Input{Name: "web", User: "epiak", Mode: Diagnose, Hosts: []string{"web1"}}, a.Version+5, "admin"); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale version: %v", err)
	}
	if err := s.Delete(ctx, a.ID, a.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestPastedKey(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addHost(t, s, "web1", "192.0.2.10")
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "mine")
	pasted := string(pem.EncodeToMemory(block))
	a, err := s.Create(ctx, Input{Name: "web", User: "epiak", Mode: Diagnose, Hosts: []string{"web1"}, PrivateKey: &pasted}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := ssh.NewPublicKey(priv.Public())
	if a.PublicKey != authorizedLine(sp) {
		t.Fatalf("public key %q", a.PublicKey)
	}
	block, _ = ssh.MarshalPrivateKeyWithPassphrase(priv, "mine", []byte("secret"))
	withPass := string(pem.EncodeToMemory(block))
	_, err = s.Create(ctx, Input{Name: "web2", User: "epiak", Mode: Diagnose, Hosts: []string{"web1"}, PrivateKey: &withPass}, "admin")
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Code != "host_access_key_passphrase" {
		t.Fatalf("a key with a passphrase: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

// fakeHost is an SSH server that answers each command with a function, and records what it got.
type fakeHost struct {
	addr     string
	hostKey  ssh.Signer
	mu       sync.Mutex
	execs    []string // the exec request of each session
	commands []string // what came on standard input
	answer   func(cmd string) (string, uint32)
}

func startFakeHost(t *testing.T, allowed ssh.PublicKey, answer func(string) (string, uint32)) *fakeHost {
	t.Helper()
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(hk)
	f := &fakeHost{hostKey: signer, answer: answer}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if allowed != nil && string(k.Marshal()) == string(allowed.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("no")
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f.addr = ln.Addr().String()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(nc, cfg)
		}
	}()
	return f
}

func (f *fakeHost) serve(nc net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "session" {
			_ = nch.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, in, err := nch.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = ch.Close() }()
			for req := range in {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				n := binary.BigEndian.Uint32(req.Payload[:4])
				exec := string(req.Payload[4 : 4+n])
				_ = req.Reply(true, nil)
				cmd, _ := io.ReadAll(ch)
				f.mu.Lock()
				f.execs = append(f.execs, exec)
				f.commands = append(f.commands, string(cmd))
				f.mu.Unlock()
				out, code := f.answer(string(cmd))
				_, _ = ch.Write([]byte(out))
				_, _ = ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, code))
				return
			}
		}()
	}
}

// TestShiftedProbeAnswer: an answer whose second line is not the user's number is refused, never
// read as "not root" (#383).
func TestShiftedProbeAnswer(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addHost(t, s, "web1", "127.0.0.1")
	a, err := s.Create(ctx, Input{Name: "web", User: "epiak", Mode: RepairAsk, Hosts: []string{"web1"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := s.signer(ctx, a.ID)
	f := startFakeHost(t, signer.PublicKey(), func(string) (string, uint32) {
		return "id: cannot find name for group ID 0\nroot\n0\nno\nLinux 6.8.0 x86_64\n", 0
	})
	_, port, _ := net.SplitHostPort(f.addr)
	p, _ := strconv.Atoi(port)
	if _, err := s.Update(ctx, a.ID, Input{Name: "web", User: "epiak", Port: p, Mode: RepairAsk, Hosts: []string{"web1"}}, a.Version, "admin"); err != nil {
		t.Fatal(err)
	}
	res, err := s.Test(ctx, a.ID, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, a.ID, "web1", res.Fingerprint, res.KeyType, "admin"); err != nil {
		t.Fatal(err)
	}
	if res, err := s.Test(ctx, a.ID, "web1"); err == nil || res.Found != nil {
		t.Fatalf("a shifted answer was read: %+v %v", res, err)
	}
}

func TestTestAndRun(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	addHost(t, s, "web1", "127.0.0.1")
	a, err := s.Create(ctx, Input{Name: "web", User: "epiak", Mode: RepairAsk, Hosts: []string{"web1"}}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := s.signer(ctx, a.ID)
	f := startFakeHost(t, signer.PublicKey(), func(cmd string) (string, uint32) {
		switch cmd {
		case probe:
			return "epiak\n1001\nno\nLinux 6.8.0 x86_64\nUbuntu 24.04 LTS\n", 0
		case "big":
			return strings.Repeat("x", MaxOutput+100), 0
		}
		return "ran: " + cmd, 3
	})
	host, port, _ := net.SplitHostPort(f.addr)
	p, _ := strconv.Atoi(port)
	_ = host
	if _, err := s.Update(ctx, a.ID, Input{Name: "web", User: "epiak", Port: p, Mode: RepairAsk, Hosts: []string{"web1"}}, a.Version, "admin"); err != nil {
		t.Fatal(err)
	}

	// No approved key: the Test returns the host's fingerprint and signs in to nothing.
	res, err := s.Test(ctx, a.ID, "web1")
	want := ssh.FingerprintSHA256(f.hostKey.PublicKey())
	if err != nil || !res.NeedsApproval || res.Fingerprint != want || res.Found != nil {
		t.Fatalf("first test: %+v %v", res, err)
	}
	if len(f.commands) != 0 {
		t.Fatal("a command ran before the host key was approved")
	}
	if err := s.Approve(ctx, a.ID, "web1", res.Fingerprint, res.KeyType, "admin"); err != nil {
		t.Fatal(err)
	}
	res, err = s.Test(ctx, a.ID, "web1")
	if err != nil || res.Found == nil || res.Found.User != "epiak" || res.Found.Sudo || res.Mode != Diagnose || !res.ModeReduced ||
		res.Found.System != "Ubuntu 24.04 LTS · Linux 6.8.0 x86_64" {
		t.Fatalf("second test: %+v %v", res, err)
	}
	if f.execs[0] != remote {
		t.Fatalf("the login shell got %q", f.execs[0])
	}

	// A session runs commands on one connection; the command goes on standard input, never in the
	// line the login shell parses.
	_ = s.enable(ctx)
	tg, err := s.For(ctx, "web1")
	if err != nil || tg.Mode != Diagnose {
		t.Fatalf("For: %+v %v", tg, err)
	}
	c, err := Dial(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	o, err := c.Run(ctx, "cat /etc/hostname; echo 'x'")
	if err != nil || o.Text != "ran: cat /etc/hostname; echo 'x'" || o.Exit != 3 || o.Cut != 0 {
		t.Fatalf("run: %+v %v", o, err)
	}
	o, err = c.Run(ctx, "big")
	if err != nil || len(o.Text) != MaxOutput || o.Cut != 100 || o.Exit != 0 {
		t.Fatalf("big: len %d cut %d %v", len(o.Text), o.Cut, err)
	}
	_ = c.Close()
	for _, e := range f.execs {
		if e != remote {
			t.Fatalf("exec %q", e)
		}
	}

	// A changed host key refuses the connection and says so; nothing runs.
	f.hostKey = nil
	other := startFakeHost(t, signer.PublicKey(), f.answer)
	_, port, _ = net.SplitHostPort(other.addr)
	p, _ = strconv.Atoi(port)
	cur, _ := s.Get(ctx, a.ID)
	if _, err := s.Update(ctx, a.ID, Input{Name: "web", User: "epiak", Port: p, Mode: Diagnose, Hosts: []string{"web1"}}, cur.Version, "admin"); err != nil {
		t.Fatal(err)
	}
	res, err = s.Test(ctx, a.ID, "web1")
	var hk *HostKeyError
	if !errors.As(err, &hk) || !hk.Changed || !res.Changed {
		t.Fatalf("changed key: %+v %v", res, err)
	}
	if cur, _ = s.Get(ctx, a.ID); cur.Hosts[0].TestedAt != nil {
		t.Fatal("a Test of another port is kept")
	}
	_ = s.saveTest(ctx, a.ID, cur.Hosts[0].hostID, Found{User: "epiak"})
	tg, _ = s.For(ctx, "web1")
	if _, err := Dial(ctx, tg); !errors.As(err, &hk) {
		t.Fatalf("dial with a changed key: %v", err)
	}
	if len(other.commands) != 0 {
		t.Fatal("a command ran on a host whose key changed")
	}
}
