// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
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
