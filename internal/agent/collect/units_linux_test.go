// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	godbus "github.com/godbus/dbus/v5"
)

// TestSystemdAnswersRepeatedly asks the machine's systemd twice, some time apart: the connection
// must outlive the first call (it once closed with the first call's deadline).
func TestSystemdAnswersRepeatedly(t *testing.T) {
	if _, err := os.Stat("/run/dbus/system_bus_socket"); err != nil {
		t.Skip("no system D-Bus")
	}
	var s Systemd
	for i := range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := s.FailedUnits(ctx)
		cancel()
		if errors.Is(err, ErrNoSystemd) {
			t.Skip("not booted with systemd")
		}
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A unit systemd has not loaded is "not found" and leaves the connection alone, which FailedUnits
// shares; only an error that is not the bus's answer breaks it.
func TestClassifyUnitError(t *testing.T) {
	for _, tc := range []struct {
		name           string
		err            error
		notFound, dead bool
	}{
		{"no such unit", godbus.Error{Name: "org.freedesktop.systemd1.NoSuchUnit"}, true, false},
		{"unknown object, wrapped", fmt.Errorf("get: %w", godbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}), true, false},
		{"unknown object, pointer", &godbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}, true, false},
		{"access denied", godbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}, false, false},
		{"a deadline", context.DeadlineExceeded, false, true},
		{"a closed connection", errors.New("use of closed network connection"), false, true},
	} {
		nf, dead := classifyUnitError(tc.err)
		if nf != tc.notFound || dead != tc.dead {
			t.Errorf("%s: notFound %v broken %v, want %v %v", tc.name, nf, dead, tc.notFound, tc.dead)
		}
	}
}

// A system bus that takes the connection and never answers holds a call no longer than its
// deadline, and the calls after it fail at once instead of queueing behind it: such a hang once
// stopped every metric, and the shutdown with them.
func TestSystemdGivesUpOnASilentBus(t *testing.T) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("not booted with systemd")
	}
	sock := filepath.Join(t.TempDir(), "bus")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		var held []net.Conn // taken, never answered
		for {
			c, err := l.Accept()
			if err != nil {
				for _, c := range held {
					_ = c.Close()
				}
				return
			}
			held = append(held, c)
		}
	}()
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+sock)
	var s Systemd
	call := func(f func() error) error {
		done := make(chan error, 1)
		go func() { done <- f() }()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("a call waited for ever on a silent bus")
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := call(func() error { _, err := s.FailedUnits(ctx); return err }); !errors.Is(err, errBusSilent) {
		t.Fatalf("first call: %v", err)
	}
	start := time.Now()
	err = call(func() error { _, _, err := s.UnitState(context.Background(), "docker.service"); return err })
	if !errors.Is(err, errBusSilent) || time.Since(start) > time.Second {
		t.Errorf("the next call: %v after %v", err, time.Since(start))
	}
}
