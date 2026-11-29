// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package offsite

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const dialTimeout = 15 * time.Second

// HostKeyError means the server's host key is not the one that was saved (or none was saved
// yet). Epiak never trusts a key it was not shown and told to keep.
type HostKeyError struct {
	Fingerprint string // SHA256:… of what the server presented
	Type        string // ssh-ed25519, ssh-rsa…
}

func (e *HostKeyError) Error() string {
	return fmt.Sprintf("the server's host key %s (%s) is not the saved one", e.Fingerprint, e.Type)
}

// fingerprintCheck accepts only the host key whose SHA-256 fingerprint is want.
func fingerprintCheck(want string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		got := ssh.FingerprintSHA256(key)
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return &HostKeyError{Fingerprint: got, Type: key.Type()}
		}
		return nil
	}
}

// authMethods turns the secret into the way to sign in.
func authMethods(cfg SFTP, secret string) ([]ssh.AuthMethod, error) {
	if cfg.Auth == AuthKey {
		signer, err := ssh.ParsePrivateKey([]byte(secret))
		if err != nil {
			return nil, fmt.Errorf("the private key could not be read: %w", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	return []ssh.AuthMethod{ssh.Password(secret)}, nil
}

// dial opens an SSH connection that ends when ctx does. The returned stop must be called to
// release the watcher on ctx.
func dial(ctx context.Context, cfg SFTP, auth []ssh.AuthMethod, check ssh.HostKeyCallback) (*ssh.Client, func() bool, error) {
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", cfg.hostPort())
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(dialTimeout * 2)) // the handshake, not the transfer
	cc := &ssh.ClientConfig{User: cfg.Username, Auth: auth, HostKeyCallback: check, Timeout: dialTimeout}
	sc, chans, reqs, err := ssh.NewClientConn(conn, cfg.hostPort(), cc)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sc, chans, reqs), stop, nil
}

// FetchHostKey connects without signing in and returns the server's host key fingerprint and
// type, for the administrator to confirm and save.
func FetchHostKey(ctx context.Context, host string, port int) (fingerprint, keyType string, err error) {
	var seen ssh.PublicKey
	errStop := errors.New("host key read")
	cfg := SFTP{Host: host, Port: port, Username: "epiak"}
	_, _, err = dial(ctx, cfg, nil, func(_ string, _ net.Addr, key ssh.PublicKey) error {
		seen = key
		return errStop
	})
	if seen == nil {
		if err == nil {
			err = errors.New("the server did not present a host key")
		}
		return "", "", err
	}
	return ssh.FingerprintSHA256(seen), seen.Type(), nil
}

type sftpTarget struct {
	ssh    *ssh.Client
	client *sftp.Client
	dir    string
	stop   func() bool
}

// openSFTP connects, checking the host key against the saved fingerprint, and signs in.
func openSFTP(ctx context.Context, cfg SFTP, secret string) (*sftpTarget, error) {
	auth, err := authMethods(cfg, secret)
	if err != nil {
		return nil, err
	}
	c, stop, err := dial(ctx, cfg, auth, fingerprintCheck(cfg.HostKeyFingerprint))
	if err != nil {
		return nil, err
	}
	cl, err := sftp.NewClient(c)
	if err != nil {
		stop()
		_ = c.Close()
		return nil, fmt.Errorf("the server does not offer SFTP: %w", err)
	}
	return &sftpTarget{ssh: c, client: cl, dir: path.Clean(strings.ReplaceAll(cfg.Directory, `\`, "/")), stop: stop}, nil
}

// Put writes name through a temporary file and a rename, so a half-sent file never has the name
// of a backup.
func (t *sftpTarget) Put(_ context.Context, name string, src io.ReadSeeker, _ int64) error {
	if err := t.client.MkdirAll(t.dir); err != nil {
		return fmt.Errorf("the remote directory could not be made: %w", err)
	}
	final := path.Join(t.dir, name)
	tmp := final + ".tmp"
	dst, err := t.client.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = t.client.Remove(tmp)
		return err
	}
	if err := t.client.PosixRename(tmp, final); err != nil {
		// The server lacks the extension, or the name is taken: the classic rename needs it free.
		_ = t.client.Remove(final)
		if err := t.client.Rename(tmp, final); err != nil {
			_ = t.client.Remove(tmp)
			return err
		}
	}
	return nil
}

// Names lists the files of the directory; a directory not made yet holds none.
func (t *sftpTarget) Names(_ context.Context) ([]string, error) {
	infos, err := t.client.ReadDir(t.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, i := range infos {
		if !i.IsDir() && !strings.HasSuffix(i.Name(), ".tmp") {
			names = append(names, i.Name())
		}
	}
	return names, nil
}

// Delete removes a file; one already gone is not an error.
func (t *sftpTarget) Delete(_ context.Context, name string) error {
	err := t.client.Remove(path.Join(t.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (t *sftpTarget) Close() error {
	t.stop()
	return errors.Join(t.client.Close(), t.ssh.Close())
}

// parseKey reports whether secret is a private key Epiak can sign in with (one with no passphrase).
func parseKey(secret string) error {
	_, err := ssh.ParsePrivateKey([]byte(secret))
	return err
}
