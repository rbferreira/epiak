// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package leaving tells whether the system the agent runs on is shutting down, and how (spec 116).
// The agent asks it when it is told to stop: a stop of the service alone is not a shutdown, and
// says nothing.
package leaving

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-systemd/v22/dbus"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// askFor is the longest Kind takes, whatever the caller's context allows: the shutdown must not
// wait for it.
const askFor = time.Second

// shutdownTargets are the targets a shutdown queues a start job of, in the order the kind is
// chosen when more than one is queued.
var shutdownTargets = []struct{ unit, kind string }{
	{"reboot.target", agentproto.LeaveReboot},
	{"kexec.target", agentproto.LeaveKexec},
	{"poweroff.target", agentproto.LeavePoweroff},
	{"halt.target", agentproto.LeaveHalt},
}

// Kind says whether this system is shutting down, and how: one of the agentproto Leave kinds. The
// answer comes from the service manager (systemd, or OpenRC); with neither, or on any error, it is
// "", false. ctx only lends its values: the call has a second of its own, so it also works after
// the context of the run has been cancelled.
func Kind(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), askFor)
	defer cancel()
	if exists("/run/systemd/system") {
		return systemdKind(ctx)
	}
	if exists("/run/openrc") {
		raw, err := os.ReadFile("/run/openrc/softlevel")
		if err != nil {
			return "", false
		}
		return openrcKind(string(raw))
	}
	return "", false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// systemdKind reads the manager's state and, when it is stopping, the jobs queued. It tries the
// private socket first, which does not need the bus daemon (itself stopping, perhaps), then the
// system bus.
func systemdKind(ctx context.Context) (string, bool) {
	conn, err := dbus.NewSystemdConnectionContext(ctx)
	if err != nil {
		conn, err = dbus.NewWithContext(ctx)
		if err != nil {
			return "", false
		}
	}
	defer conn.Close()
	prop, err := conn.SystemStateContext(ctx)
	if err != nil {
		return "", false
	}
	state, _ := prop.Value.Value().(string)
	if state != "stopping" {
		return "", false
	}
	var units []string
	if jobs, err := conn.ListJobsContext(ctx); err == nil {
		for _, j := range jobs {
			if j.JobType == "start" {
				units = append(units, j.Unit)
			}
		}
	}
	return systemdDecide(state, units)
}

// systemdDecide is the decision over what was read: the manager's state and the units that have a
// start job queued. Not stopping is not leaving; stopping with no job readable is unknown.
func systemdDecide(state string, startJobs []string) (string, bool) {
	if state != "stopping" {
		return "", false
	}
	for _, t := range shutdownTargets {
		for _, u := range startJobs {
			if u == t.unit {
				return t.kind, true
			}
		}
	}
	return agentproto.LeaveUnknown, true
}

// openrcKind is the decision over the text of /run/openrc/softlevel: the runlevel OpenRC is in.
func openrcKind(softlevel string) (string, bool) {
	switch strings.TrimSpace(softlevel) {
	case "shutdown":
		return agentproto.LeaveUnknown, true // it does not say whether the machine halts or powers off
	case "reboot":
		return agentproto.LeaveReboot, true
	}
	return "", false
}
