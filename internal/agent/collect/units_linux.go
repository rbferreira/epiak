// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"
	godbus "github.com/godbus/dbus/v5"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// Systemd asks systemd over D-Bus, keeping one connection and opening a new one after an error.
type Systemd struct {
	mu   sync.Mutex
	conn *dbus.Conn
	dial chan dialed // the attempt to connect under way, if any
	// was is the units counted as failed at the last listing: one of them that is starting again
	// has not come back yet (issue 831).
	was map[string]bool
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

// FailedUnits lists the services that failed, sorted: the units in state failed that no timer
// starts. A unit a timer starts is scheduled work, listed by FailedTasks.
func (s *Systemd) FailedUnits(ctx context.Context) ([]string, error) {
	units, _, err := s.failed(ctx)
	return units, err
}

// FailedTasks lists the failed units a timer starts, sorted: scheduled work, whose failure is
// recorded and not alarmed (issue 831).
func (s *Systemd) FailedTasks(ctx context.Context) ([]string, error) {
	_, tasks, err := s.failed(ctx)
	return tasks, err
}

// failed lists what counts as failed, apart by who starts it: a person or the boot (units), or a
// timer (tasks).
func (s *Systemd) failed(ctx context.Context) (units, tasks []string, err error) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, nil, ErrNoSystemd // not booted with systemd (a container, another init)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.connection(ctx); err != nil {
		return nil, nil, err
	}
	listed, err := s.conn.ListUnitsFilteredContext(ctx, []string{"failed", "activating"})
	if err != nil {
		s.conn.Close()
		s.conn = nil
		return nil, nil, fmt.Errorf("collect: list failed units: %w", err)
	}
	names := stillFailed(listed, s.was)
	s.was = make(map[string]bool, len(names))
	for _, n := range names {
		s.was[n] = true
		// A unit whose properties cannot be read counts as a service: an alarm too many, not one lost.
		if props, err := s.conn.GetUnitPropertiesContext(ctx, n); err == nil && timerStarts(props) {
			tasks = append(tasks, n)
			continue
		}
		units = append(units, n)
	}
	return units, tasks, nil
}

// Services lists the host's services for the server (spec 118, FR-002): the loaded units of type
// .service (and any failed one), with their state and whether a timer starts them. Which units a
// timer starts is read from the timers, listed once: one call for each timer, never one for each
// service, so a host with hundreds of units costs three calls and a few more.
func (s *Systemd) Services(ctx context.Context) ([]agentproto.Service, error) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, ErrNoSystemd
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.connection(ctx); err != nil {
		return nil, err
	}
	broken := func(err error) error {
		s.conn.Close()
		s.conn = nil
		return fmt.Errorf("collect: list services: %w", err)
	}
	units, err := s.conn.ListUnitsByPatternsContext(ctx, nil, []string{"*.service"})
	if err != nil {
		return nil, broken(err)
	}
	timers, err := s.conn.ListUnitsByPatternsContext(ctx, nil, []string{"*.timer"})
	if err != nil {
		return nil, broken(err)
	}
	scheduled := map[string]bool{}
	for _, t := range timers {
		if t.LoadState != "loaded" {
			continue
		}
		unit := strings.TrimSuffix(t.Name, ".timer") + ".service" // what a timer starts when it names nothing
		p, err := s.conn.GetUnitTypePropertyContext(ctx, t.Name, "Timer", "Unit")
		if err != nil {
			if _, b := classifyUnitError(err); b {
				return nil, broken(err)
			}
		} else if u, ok := p.Value.Value().(string); ok && u != "" {
			unit = u
		}
		scheduled[unit] = true
	}
	out := make([]agentproto.Service, 0, len(units))
	for _, u := range units {
		if u.LoadState != "loaded" && u.ActiveState != "failed" || healthcheckUnit.MatchString(u.Name) {
			continue
		}
		out = append(out, agentproto.Service{Unit: u.Name, State: u.ActiveState, Scheduled: scheduled[u.Name]})
	}
	return out, nil
}

// stillFailed is the names of the units that count as failed, sorted: those in state failed, and
// those that were and are starting again. A new attempt is not a recovery: a service a timer
// retries every hour would otherwise come back and fail again at every run (issue 831).
func stillFailed(listed []dbus.UnitStatus, was map[string]bool) []string {
	names := make([]string, 0, len(listed))
	for _, u := range listed {
		if u.ActiveState == "failed" || u.ActiveState == "activating" && was[u.Name] {
			names = append(names, u.Name)
		}
	}
	sort.Strings(names)
	return names
}

// timerStarts says whether a unit with these properties is started by a timer.
func timerStarts(props map[string]any) bool {
	by, _ := props["TriggeredBy"].([]string)
	for _, t := range by {
		if strings.HasSuffix(t, ".timer") {
			return true
		}
	}
	return false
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
