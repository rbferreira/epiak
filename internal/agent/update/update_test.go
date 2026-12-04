// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bytesDL serves a fixed binary.
type bytesDL []byte

func (b bytesDL) Download(_ context.Context, w io.Writer) error {
	_, err := w.Write(b)
	return err
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// setup installs a "current agent" and returns the updater.
func setup(t *testing.T) *Updater {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "epiak-agent")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Binary: bin, Timeout: 2 * time.Second}
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func TestTrialSucceedsAndSwaps(t *testing.T) {
	u := setup(t)
	next := []byte("#!/bin/sh\necho connected >&3\n")
	var states []string
	if err := u.Apply(context.Background(), bytesDL(next), sum(next), func(s string) { states = append(states, s) }); err != nil {
		t.Fatal(err)
	}
	if content(t, u.Binary) != string(next) || content(t, u.Binary+".prev") != "#!/bin/sh\necho old\n" {
		t.Error("files not swapped, or the previous binary not kept")
	}
	if _, err := os.Stat(u.Binary + ".new"); err == nil {
		t.Error(".new left behind")
	}
	if len(states) != 2 || states[0] != "downloading" || states[1] != "trial" {
		t.Errorf("progress %v", states)
	}
}

// TestBrokenBinariesChangeNothing: a binary that exits at once, or never connects, fails the
// update and leaves the running agent in place (FR-018, SC-006).
func TestBrokenBinariesChangeNothing(t *testing.T) {
	for name, script := range map[string]string{
		"exits at once":     "#!/bin/sh\nexit 1\n",
		"never connects":    "#!/bin/sh\nsleep 30\n",
		"says otherwise":    "#!/bin/sh\necho refused >&3\n",
		"not an executable": "garbage",
	} {
		t.Run(name, func(t *testing.T) {
			u := setup(t)
			u.Timeout = 500 * time.Millisecond
			next := []byte(script)
			start := time.Now()
			err := u.Apply(context.Background(), bytesDL(next), sum(next), func(string) {})
			if !errors.Is(err, ErrTrial) {
				t.Fatalf("err %v", err)
			}
			if time.Since(start) > 3*time.Second {
				t.Errorf("took %v", time.Since(start))
			}
			if content(t, u.Binary) != "#!/bin/sh\necho old\n" {
				t.Error("the running agent was replaced")
			}
			for _, leftover := range []string{".new", ".prev"} {
				if _, err := os.Stat(u.Binary + leftover); err == nil {
					t.Errorf("%s left behind", leftover)
				}
			}
		})
	}
}

func TestChecksumRefusedBeforeAnyTrial(t *testing.T) {
	u := setup(t)
	marker := filepath.Join(t.TempDir(), "ran")
	next := []byte("#!/bin/sh\ntouch " + marker + "\necho connected >&3\n")
	err := u.Apply(context.Background(), bytesDL(next), sum([]byte("something else")), func(string) {})
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a binary with the wrong checksum was run")
	}
	if _, err := os.Stat(u.Binary + ".new"); err == nil {
		t.Error(".new left behind")
	}
}

// TestReasonIsCodedForTheServer: what the agent reports about a failed update is a code with
// parameters the server words in the reader's language; any other error goes as its text.
func TestReasonIsCodedForTheServer(t *testing.T) {
	u := setup(t)
	err := u.Apply(context.Background(), bytesDL([]byte("x")), sum([]byte("y")), func(string) {})
	if got := Reason(err); got != "@update_checksum" {
		t.Errorf("checksum: %q", got)
	}
	if got := Reason(errors.New("plain")); got != "plain" {
		t.Errorf("plain: %q", got)
	}
	if got := Reason(fail("update_download", errors.New("downloading: a|b"), "a|b")); got != "@update_download|a/b" {
		t.Errorf("a parameter with a bar: %q", got)
	}
}

// A previous binary left by an earlier update is replaced, and the one that ran stays as .prev.
func TestPreviousBinaryIsReplacedByTheOneThatRan(t *testing.T) {
	u := setup(t)
	next := []byte("#!/bin/sh\necho connected >&3\n")
	if err := os.WriteFile(u.Binary+".prev", []byte("older"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), bytesDL(next), sum(next), func(string) {}); err != nil {
		t.Fatal(err)
	}
	if got := content(t, u.Binary+".prev"); got != "#!/bin/sh\necho old\n" {
		t.Errorf(".prev holds %q", got)
	}
	if got := content(t, u.Binary); got != string(next) {
		t.Errorf("binary holds %q", got)
	}
}

// When the running binary cannot be kept, the update stops before anything moves, and the .prev
// already there stays as it was.
func TestAFailedKeepLeavesThePreviousBinary(t *testing.T) {
	u := setup(t)
	next := []byte("#!/bin/sh\necho connected >&3\n")
	if err := os.WriteFile(u.Binary+".prev", []byte("older"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A folder that is not empty where the copy is made: neither a link nor a copy can go there.
	if err := os.MkdirAll(filepath.Join(u.Binary+".prev.tmp", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	err := u.Apply(context.Background(), bytesDL(next), sum(next), func(string) {})
	if Reason(err) == "" || !strings.HasPrefix(Reason(err), "@update_keep") {
		t.Fatalf("err %v (%q)", err, Reason(err))
	}
	if got := content(t, u.Binary+".prev"); got != "older" {
		t.Errorf(".prev holds %q", got)
	}
	if got := content(t, u.Binary); got != "#!/bin/sh\necho old\n" {
		t.Errorf("binary holds %q", got)
	}
}
