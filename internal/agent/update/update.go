// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package update replaces the agent's binary with a trial that cannot leave the host without an
// agent (spec 003, FR-018, research R14): the running agent, known to work, downloads the new
// binary next to itself, checks its checksum, starts it in trial mode and waits for it to say it
// connected. Only then does it swap the files and exit for systemd to start the new one. On any
// failure the new file is deleted and the running agent carries on.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Connected is what a binary in trial mode writes on its pipe once the server accepted it.
const Connected = "connected"

// TrialFD is the file descriptor of the pipe in the trial child: the first of cmd.ExtraFiles.
const TrialFD = 3

// Downloader fetches the agent binary of this host's architecture into w.
type Downloader interface {
	Download(ctx context.Context, w io.Writer) error
}

// Updater swaps binaries. Binary is the running agent's path, /usr/local/bin/epiak-agent on a
// host; TrialArgs are the arguments the trial child gets after "trial".
type Updater struct {
	Binary    string
	TrialArgs []string
	Timeout   time.Duration // how long the trial may take to connect; 60 s by default
}

// Errors of Apply, reported to the server as the update's failure.
var (
	ErrChecksum = errors.New("the downloaded agent does not match the checksum the server gave")
	ErrTrial    = errors.New("the new agent did not connect")
)

// Failure is an error of Apply that the server words in the reader's language: Code and Params
// are what Reason sends, Err is the English text for the agent's own log.
type Failure struct {
	Code   string
	Params []string
	Err    error
}

func (f *Failure) Error() string { return f.Err.Error() }
func (f *Failure) Unwrap() error { return f.Err }

// Reason is what the agent reports to the server for err: "@code|param|…" when Apply gave it a
// code, which the server translates, otherwise the error's text.
func Reason(err error) string {
	var f *Failure
	if !errors.As(err, &f) {
		return err.Error()
	}
	parts := []string{"@" + f.Code}
	for _, p := range f.Params {
		parts = append(parts, strings.ReplaceAll(p, "|", "/"))
	}
	return strings.Join(parts, "|")
}

func fail(code string, err error, params ...string) error {
	return &Failure{Code: code, Params: params, Err: err}
}

// Apply downloads, verifies and tries the new binary, then swaps it in. On success the caller
// exits so systemd starts the new binary; on failure nothing changed on the host.
func (u *Updater) Apply(ctx context.Context, dl Downloader, sha string, progress func(state string)) error {
	next := u.Binary + ".new"
	_ = os.Remove(next)
	progress("downloading")
	if err := download(ctx, dl, next, sha); err != nil {
		_ = os.Remove(next)
		return err
	}
	progress("trial")
	if err := u.trial(ctx, next); err != nil {
		_ = os.Remove(next)
		return err
	}
	// The current binary is kept as .prev, for a person to go back by hand if they want, without
	// moving it; then one rename puts the new binary in its place: at no moment is there no binary
	// at the path the service starts.
	if err := keepCopy(u.Binary, u.Binary+".prev"); err != nil {
		_ = os.Remove(next)
		return fail("update_keep", fmt.Errorf("keeping the current agent: %w", err), err.Error())
	}
	if err := os.Rename(next, u.Binary); err != nil {
		_ = os.Remove(next)
		return fail("update_install", fmt.Errorf("installing the new agent: %w", err), err.Error())
	}
	return nil
}

// keepCopy makes prev a copy of bin: a hard link where the file system allows one, else a copy of
// its bytes. The .prev already there is replaced only once the new one is complete, so a failure
// leaves it as it was.
func keepCopy(bin, prev string) error {
	tmp := prev + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(bin, tmp); err != nil {
		if err := copyFile(bin, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, prev); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// download writes the binary to path and checks it against sha (hex SHA-256).
func download(ctx context.Context, dl Downloader, path, sha string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fail("update_download", fmt.Errorf("downloading the new agent: %w", err), err.Error())
	}
	h := sha256.New()
	err = dl.Download(ctx, io.MultiWriter(f, h))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fail("update_download", fmt.Errorf("downloading the new agent: %w", err), err.Error())
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sha) {
		return fail("update_checksum", ErrChecksum)
	}
	return nil
}

// trial starts the new binary in trial mode and waits for it to report a connection.
func (u *Updater) trial(ctx context.Context, path string) error {
	timeout := u.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, path, append([]string{"trial"}, u.TrialArgs...)...)
	cmd.ExtraFiles = []*os.File{w}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr // into the journal, beside the running agent's lines
	if err := cmd.Start(); err != nil {
		_ = w.Close()
		return fail("update_trial_start", fmt.Errorf("%w: it could not start: %w", ErrTrial, err), err.Error())
	}
	_ = w.Close() // the child holds its end; ours must close so a dead child reads as EOF
	said := make(chan bool, 1)
	go func() {
		line, _ := bufio.NewReader(r).ReadString('\n')
		said <- strings.TrimSpace(line) == Connected
	}()
	var ok bool
	select {
	case ok = <-said:
	case <-tctx.Done():
	}
	if ok {
		// It connected: let it finish on its own, briefly, then make sure it is gone.
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		return nil
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if tctx.Err() != nil && ctx.Err() == nil {
		return fail("update_trial_timeout", fmt.Errorf("%w within %s", ErrTrial, timeout), timeout.String())
	}
	return fail("update_trial_exit", fmt.Errorf("%w: it exited first", ErrTrial))
}

// Report is the trial child's side: tell the parent the server accepted this binary.
func Report() error {
	f := os.NewFile(TrialFD, "trial")
	if f == nil {
		return errors.New("not started as a trial")
	}
	defer func() { _ = f.Close() }()
	_, err := fmt.Fprintln(f, Connected)
	return err
}
