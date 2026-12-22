// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sshServer is an SFTP server in the process: password "pw", or the public key it was given, and
// a working directory it serves from.
type sshServer struct {
	addr        string
	port        int
	root        string
	fingerprint string
	userKey     string // PEM of the private key it accepts for "epiak"
	// stall makes it stop reading after its first answer: a server whose storage hangs.
	stall bool
	done  chan struct{}
}

// stalling is an SFTP channel that stops being read once it has been written to, until done.
type stalling struct {
	ssh.Channel
	wrote atomic.Bool
	done  chan struct{}
}

func (c *stalling) Read(p []byte) (int, error) {
	if c.wrote.Load() {
		<-c.done
		return 0, io.EOF
	}
	return c.Channel.Read(p)
}

func (c *stalling) Write(p []byte) (int, error) {
	c.wrote.Store(true)
	return c.Channel.Write(p)
}

func newSSHServer(t *testing.T) *sshServer {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	userPub, userPriv, _ := ed25519.GenerateKey(rand.Reader)
	userSSHPub, _ := ssh.NewPublicKey(userPub)
	block, err := ssh.MarshalPrivateKey(userPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == "epiak" && string(pw) == "pw" {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if c.User() == "epiak" && string(k.Marshal()) == string(userSSHPub.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(hostSigner)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	s := &sshServer{addr: "127.0.0.1", port: l.Addr().(*net.TCPAddr).Port, root: t.TempDir(),
		fingerprint: ssh.FingerprintSHA256(hostSigner.PublicKey()), userKey: string(pem.EncodeToMemory(block)), done: make(chan struct{})}
	t.Cleanup(func() { close(s.done) })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go s.handle(conn, cfg)
		}
	}()
	return s
}

func (s *sshServer) handle(conn net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer func() { _ = sc.Close() }()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, requests, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range requests {
				ok := r.Type == "subsystem" && len(r.Payload) > 4 && string(r.Payload[4:]) == "sftp"
				_ = r.Reply(ok, nil)
				if ok {
					var rw io.ReadWriteCloser = ch
					if s.stall {
						rw = &stalling{Channel: ch, done: s.done}
					}
					srv, err := sftp.NewServer(rw, sftp.WithServerWorkingDirectory(s.root))
					if err == nil {
						_ = srv.Serve()
						_ = srv.Close()
					}
					return
				}
			}
		}()
	}
}

func (s *sshServer) config(auth string) SFTP {
	return SFTP{Host: s.addr, Port: s.port, Username: "epiak", Auth: auth, Directory: "backups/prod", HostKeyFingerprint: s.fingerprint}
}

func TestSFTPPutNamesDelete(t *testing.T) {
	s := newSSHServer(t)
	tg, err := openSFTP(bg, s.config(AuthPassword), "pw")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tg.Close() }()
	if names, err := tg.Names(bg); err != nil || len(names) != 0 {
		t.Fatalf("a directory not made yet: %v %v", names, err)
	}
	for _, n := range []string{"epiak-automatic-1.epiak-backup", "epiak-automatic-2.epiak-backup"} {
		if err := tg.Put(bg, n, strings.NewReader("data of "+n), 10); err != nil {
			t.Fatal(err)
		}
	}
	// Putting the same name again replaces the file.
	if err := tg.Put(bg, "epiak-automatic-2.epiak-backup", strings.NewReader("newer"), 5); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(s.root, "backups", "prod", "epiak-automatic-2.epiak-backup"))
	if err != nil || string(got) != "newer" {
		t.Fatalf("file = %q, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.root, "backups", "prod", "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	names, err := tg.Names(bg)
	if err != nil || len(names) != 2 {
		t.Fatalf("Names = %v, %v", names, err)
	}
	if err := tg.Delete(bg, names[0]); err != nil {
		t.Fatal(err)
	}
	if err := tg.Delete(bg, "never-there"); err != nil {
		t.Errorf("deleting a missing file: %v", err)
	}
}

func TestSFTPWithAPrivateKey(t *testing.T) {
	s := newSSHServer(t)
	tg, err := openSFTP(bg, s.config(AuthKey), s.userKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = tg.Close()
	if _, err := openSFTP(bg, s.config(AuthPassword), "wrong"); err == nil {
		t.Error("a wrong password was accepted")
	}
}

// A host key that is not the saved one is refused before anything is sent, and says what it saw.
func TestSFTPRefusesAnotherHostKey(t *testing.T) {
	s := newSSHServer(t)
	cfg := s.config(AuthPassword)
	cfg.HostKeyFingerprint = "SHA256:" + strings.Repeat("A", 43)
	_, err := openSFTP(bg, cfg, "pw")
	var hk *HostKeyError
	if !errors.As(err, &hk) {
		t.Fatalf("err = %v, want a HostKeyError", err)
	}
	if hk.Fingerprint != s.fingerprint || hk.Type != "ssh-ed25519" {
		t.Errorf("saw %s %s, want %s ssh-ed25519", hk.Fingerprint, hk.Type, s.fingerprint)
	}
}

func TestFetchHostKeyReadsItWithoutSigningIn(t *testing.T) {
	s := newSSHServer(t)
	fp, typ, err := FetchHostKey(bg, s.addr, s.port)
	if err != nil || fp != s.fingerprint || typ != "ssh-ed25519" {
		t.Fatalf("got %s %s %v, want %s ssh-ed25519", fp, typ, err, s.fingerprint)
	}
	// Nobody listens: an error, not a made-up key.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if fp, _, err := FetchHostKey(bg, "127.0.0.1", port); err == nil || fp != "" {
		t.Errorf("got %q %v for a closed port", fp, err)
	}
}
