// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package hostaccess

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// Bounds of a command (User Story 2, scenario 5).
const (
	DialTimeout    = 10 * time.Second
	CommandTimeout = 60 * time.Second
	MaxOutput      = 8 << 10 // bytes kept of each command's output
)

// HostKeyError is a host key that is not the approved one (or none was approved yet). Epiak never
// trusts a key a person did not approve, and never retries by itself.
type HostKeyError struct {
	Fingerprint string // SHA256:… of what the host presented
	Type        string
	Changed     bool // a key was approved and this is another one
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("the host key changed: %s (%s) is not the approved one", e.Fingerprint, e.Type)
	}
	return fmt.Sprintf("the host key %s (%s) is not approved yet", e.Fingerprint, e.Type)
}

// pinned accepts only the host key whose fingerprint is want.
func pinned(want string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		got := ssh.FingerprintSHA256(key)
		if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return &HostKeyError{Fingerprint: got, Type: key.Type(), Changed: want != ""}
		}
		return nil
	}
}

// Conn is one SSH connection of a session (FR-004: one per session).
type Conn struct {
	client *ssh.Client
	stop   func() bool
}

// Dial connects to t with its key only: no password, no agent, no forwarding. The host key must be
// the approved one.
func Dial(ctx context.Context, t Target) (*Conn, error) {
	return dial(ctx, t.Address, t.Port, t.User, t.signer, pinned(t.Fingerprint))
}

func dial(ctx context.Context, address string, port int, user string, signer ssh.Signer, check ssh.HostKeyCallback) (*Conn, error) {
	addr := net.JoinHostPort(address, strconv.Itoa(port))
	d := net.Dialer{Timeout: DialTimeout}
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = nc.Close() })
	_ = nc.SetDeadline(time.Now().Add(2 * DialTimeout))
	var auth []ssh.AuthMethod
	if signer != nil {
		auth = []ssh.AuthMethod{ssh.PublicKeys(signer)}
	}
	cc := &ssh.ClientConfig{User: user, Auth: auth, HostKeyCallback: check, Timeout: DialTimeout}
	sc, chans, reqs, err := ssh.NewClientConn(nc, addr, cc)
	if err != nil {
		stop()
		_ = nc.Close()
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	return &Conn{client: ssh.NewClient(sc, chans, reqs), stop: stop}, nil
}

// Close ends the connection.
func (c *Conn) Close() error {
	c.stop()
	return c.client.Close()
}

// Output is what a command printed and how it ended.
type Output struct {
	Text     string        // standard output, then standard error, cut to MaxOutput bytes
	Cut      int           // bytes left out
	Exit     int           // -1 when it did not end by itself
	TimedOut bool          // it ran past CommandTimeout
	Duration time.Duration // how long it took
}

// remote is the one line the login shell parses: fixed text, nothing from the model. It clears the
// environment, sets a system PATH, bounds the time, and runs /bin/sh on the command it reads from
// standard input, so the command is parsed by the POSIX shell the classification was written for
// whatever the user's login shell is.
const remote = `env -i HOME="$HOME" PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin LANG=C.UTF-8 ` +
	`LC_ALL=C.UTF-8 PAGER=cat SYSTEMD_PAGER=cat SYSTEMD_COLORS=0 TERM=dumb timeout -k 5 60 /bin/sh -c 'eval "$(cat)"'`

// Run runs one command over the connection: a new SSH session, no PTY, the command written on
// standard input and the input then closed.
func (c *Conn) Run(ctx context.Context, command string) (Output, error) {
	start := time.Now()
	s, err := c.client.NewSession()
	if err != nil {
		return Output{}, err
	}
	defer func() { _ = s.Close() }()
	var out capped
	s.Stdout, s.Stderr = &out, &out
	s.Stdin = strings.NewReader(command)
	if err := s.Start(remote); err != nil {
		return Output{}, err
	}
	done := make(chan error, 1)
	go func() { done <- s.Wait() }()
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout+5*time.Second)
	defer cancel()
	o := Output{Exit: -1}
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		_ = s.Close()
		o.TimedOut = true
		err = nil
	}
	o.Duration = time.Since(start)
	o.Text, o.Cut = out.result()
	var exit *ssh.ExitError
	var missing *ssh.ExitMissingError
	switch {
	case o.TimedOut:
	case err == nil:
		o.Exit = 0
	case errors.As(err, &exit):
		o.Exit = exit.ExitStatus()
		if o.Exit == 124 || o.Exit == 137 {
			o.TimedOut = o.Duration >= CommandTimeout-time.Second
		}
	case errors.As(err, &missing):
	default:
		return o, err
	}
	return o, nil
}

// capped keeps the first MaxOutput bytes written and counts the rest.
type capped struct {
	mu  sync.Mutex
	buf bytes.Buffer
	cut int
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := MaxOutput - c.buf.Len()
	if room >= len(p) {
		c.buf.Write(p)
		return len(p), nil
	}
	if room > 0 {
		c.buf.Write(p[:room])
	}
	c.cut += len(p) - max(room, 0)
	return len(p), nil
}

func (c *capped) result() (string, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.ToValidUTF8(c.buf.String(), "�"), c.cut
}

// Found is what a Test found on a host.
type Found struct {
	User   string `json:"user"`
	Sudo   bool   `json:"sudo"`
	System string `json:"system"`
}

// TestResult is a Test's answer: the host key to approve when none is, or what was found.
type TestResult struct {
	Host          string `json:"host"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	KeyType       string `json:"key_type,omitempty"`
	NeedsApproval bool   `json:"needs_approval"`
	Changed       bool   `json:"changed"`
	Found         *Found `json:"found,omitempty"`
	// Mode is what the AI may do on the host after this Test; ModeReduced says the access asks for
	// sudo and the user has none.
	Mode        string `json:"mode,omitempty"`
	ModeReduced bool   `json:"mode_reduced,omitempty"`
}

// probe is the Test's fixed command (Epiak's own text, not a model's): who the user is, whether
// sudo works without a password, and the system. Its errors are dropped: the answer is read line by
// line, and a warning on standard error would move the lines (#383).
const probe = `exec 2>/dev/null; id -un; id -u; if sudo -n true >/dev/null 2>&1; then echo yes; else echo no; fi; uname -srm; ` +
	`sed -n 's/^PRETTY_NAME=//p' /etc/os-release | tr -d '"'`

// uidLine is the second line of the probe's answer, the user's number: anything else is not read as
// "not root".
var uidLine = regexp.MustCompile(`^[0-9]+$`)

// ErrRootUser is a Test that found the user to be root: root cannot be held to "only diagnose".
var ErrRootUser = errors.New("hostaccess: the user is root")

// Test connects to a host of an access. With no approved host key it reads the host's key and
// returns it for a person to approve, signing in to nothing. With one it signs in, runs the probe
// and records what it found. A changed host key refuses the connection and says so.
func (s *Store) Test(ctx context.Context, id int64, host string) (TestResult, error) {
	a, h, err := s.host(ctx, id, host)
	if err != nil {
		return TestResult{}, err
	}
	res := TestResult{Host: host}
	if h.HostKey == "" {
		var seen ssh.PublicKey
		errStop := errors.New("host key read")
		_, err := dial(ctx, h.address, a.Port, a.User, nil, func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen = key
			return errStop
		})
		if seen == nil {
			if err == nil {
				err = errors.New("the host did not present a host key")
			}
			return TestResult{}, err
		}
		res.Fingerprint, res.KeyType, res.NeedsApproval = ssh.FingerprintSHA256(seen), seen.Type(), true
		return res, nil
	}
	signer, err := s.signer(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	c, err := dial(ctx, h.address, a.Port, a.User, signer, pinned(h.HostKey))
	var hk *HostKeyError
	if errors.As(err, &hk) {
		res.Fingerprint, res.KeyType, res.Changed = hk.Fingerprint, hk.Type, true
		return res, err
	}
	if err != nil {
		return TestResult{}, err
	}
	defer func() { _ = c.Close() }()
	o, err := c.Run(ctx, probe)
	if err != nil {
		return TestResult{}, err
	}
	lines := strings.Split(strings.TrimSpace(o.Text), "\n")
	if len(lines) < 4 || !uidLine.MatchString(strings.TrimSpace(lines[1])) {
		return TestResult{}, fmt.Errorf("the host answered the test with %q", clip(o.Text, 200))
	}
	if strings.TrimSpace(lines[1]) == "0" {
		return TestResult{}, ErrRootUser
	}
	f := Found{User: strings.TrimSpace(lines[0]), Sudo: strings.TrimSpace(lines[2]) == "yes", System: strings.TrimSpace(lines[3])}
	if len(lines) > 4 && strings.TrimSpace(lines[4]) != "" {
		f.System = strings.TrimSpace(lines[4]) + " · " + f.System
	}
	f.User, f.System = clip(f.User, 64), clip(f.System, 200)
	if err := s.saveTest(ctx, id, h.hostID, f); err != nil {
		return TestResult{}, err
	}
	res.Found, res.Fingerprint, res.KeyType = &f, h.HostKey, h.HostKeyType
	res.Mode = effective(a.Mode, &f.Sudo)
	res.ModeReduced = res.Mode != a.Mode
	return res, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

var _ io.Writer = (*capped)(nil)
