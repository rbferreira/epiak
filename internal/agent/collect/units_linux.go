// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"
)

// Systemd asks systemd over D-Bus, keeping one connection and opening a new one after an error.
type Systemd struct {
	mu   sync.Mutex
	conn *dbus.Conn
	dial chan dialed // the attempt to connect under way, if any
}

// dialed is how an attempt to connect ended.
type dialed struct {
	conn *dbus.Conn
	err  error
}

// errBusSilent is a connection to the system bus that does not complete: the bus does not answer.
var errBusSilent = errors.New("collect: connect to systemd: the system bus does not answer")

// connection is the connection, opened when there is none. Opening waits for the bus with no
// deadline of its own (authentication, Hello), so a call waits for it until ctx ends, and the
// attempt goes on in the background: until it ends, the calls that follow fail at once instead of
// queueing behind it, and no second attempt starts. Called with s.mu held.
func (s *Systemd) connection(ctx context.Context) (*dbus.Conn, error) {
	if s.conn != nil {
		return s.conn, nil
	}
	var d dialed
	if s.dial == nil {
		s.dial = make(chan dialed, 1)
		go func(ch chan<- dialed) {
			// The connection lives as long as its context: it gets one of its own, not the call's.
			conn, err := dbus.NewSystemConnectionContext(context.Background())
			ch <- dialed{conn, err}
		}(s.dial)
		select {
		case d = <-s.dial:
		case <-ctx.Done():
			return nil, errBusSilent
		}
	} else {
		select {
		case d = <-s.dial: // the earlier attempt has ended
		default:
			return nil, errBusSilent // it still waits for the bus: no second one, and no wait behind it
		}
	}
	s.dial = nil
	if d.err != nil {
		return nil, fmt.Errorf("collect: connect to systemd: %w", d.err)
	}
	s.conn = d.conn
	return d.conn, nil
}

// FailedUnits lists the names of the units in state failed, sorted.
func (s *Systemd) FailedUnits(ctx context.Context) ([]string, error) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, ErrNoSystemd // not booted with systemd (a container, another init)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.connection(ctx); err != nil {
		return nil, err
	}
	units, err := s.conn.ListUnitsFilteredContext(ctx, []string{"failed"})
	if err != nil {
		s.conn.Close()
		s.conn = nil
		return nil, fmt.Errorf("collect: list failed units: %w", err)
	}
	names := make([]string, 0, len(units))
	for _, u := range units {
		names = append(names, u.Name)
	}
	sort.Strings(names)
	return names, nil
}

// classifyUnitError tells what a failed property read of a unit says. systemd answers a unit it
// has not loaded (Docker from a snap has no docker.service at all) with an error of the bus, not
// a state: the unit is not found, and the connection is fine and shared with FailedUnits. Only an
// error that is not an answer of the bus (a closed socket, a deadline) means the connection is
// broken.
func classifyUnitError(err error) (notFound, broken bool) {
	var name string
	var val godbus.Error
	var ptr *godbus.Error
	switch {
	case errors.As(err, &val):
		name = val.Name
	case errors.As(err, &ptr) && ptr != nil:
		name = ptr.Name
	default:
		return false, true
	}
	switch name {
	case "org.freedesktop.systemd1.NoSuchUnit", "org.freedesktop.DBus.Error.UnknownObject":
		return true, false
	}
	return false, false
}

// UnitState is a unit's LoadState and ActiveState ("loaded", "active"); a unit systemd does not
// have is "not-found". The Docker collector asks it before connecting to a socket systemd would
// otherwise start Docker for (spec 081).
func (s *Systemd) UnitState(ctx context.Context, unit string) (load, active string, err error) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return "", "", ErrNoSystemd
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.connection(ctx); err != nil {
		return "", "", err
	}
	props, err := s.conn.GetUnitPropertiesContext(ctx, unit)
	if err != nil {
		notFound, broken := classifyUnitError(err)
		if broken {
			s.conn.Close()
			s.conn = nil
		}
		if notFound {
			return "not-found", "", nil
		}
		return "", "", fmt.Errorf("collect: state of %s: %w", unit, err)
	}
	load, _ = props["LoadState"].(string)
	active, _ = props["ActiveState"].(string)
	return load, active, nil
}
