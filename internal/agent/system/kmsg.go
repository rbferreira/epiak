// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// kmsgReader reads the kernel log from /dev/kmsg without blocking. The agent runs as root, so
// opening it asks for nothing new; a refusal (a container, a hardened kernel) is a state, not an
// error, and the OOM events fall back to the counter in /proc/vmstat.
type kmsgReader struct {
	fd int
	rd func(fd int, p []byte) (int, error) // syscall.Read; a test's own
}

func openKmsg(path string) (*kmsgReader, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	// Only what happens from now on: the log holds the whole boot, and an old kill is not news.
	if _, err := syscall.Seek(fd, 0, 2); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return &kmsgReader{fd: fd}, nil
}

// record is one log line: its sequence number and its message, the first line only.
type record struct {
	seq  uint64
	usec uint64 // when the kernel logged it: microseconds since boot
	msg  string
}

// read returns the records that arrived, at most max.
func (k *kmsgReader) read(max int) []record {
	var out []record
	buf := make([]byte, 8192)
	// Every read counts, the ones that lost records too: under a flood that overwrites the log
	// faster than it is read, each read is one of those, and the round must still end.
	for reads := 0; len(out) < max && reads < 4*max; reads++ {
		rd := k.rd
		if rd == nil {
			rd = syscall.Read
		}
		n, err := rd(k.fd, buf)
		if errors.Is(err, syscall.EPIPE) { // records were overwritten before they were read: go on from the next
			continue
		}
		if err != nil || n <= 0 {
			break
		}
		if r, ok := parseRecord(string(buf[:n])); ok {
			out = append(out, r)
		}
	}
	return out
}

// parseRecord reads "priority,sequence,timestamp,flags;message\n key=value...".
func parseRecord(raw string) (record, bool) {
	head, msg, ok := strings.Cut(raw, ";")
	if !ok {
		return record{}, false
	}
	f := strings.Split(head, ",")
	if len(f) < 2 {
		return record{}, false
	}
	seq, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil {
		return record{}, false
	}
	msg, _, _ = strings.Cut(msg, "\n")
	var usec uint64
	if len(f) > 2 {
		usec, _ = strconv.ParseUint(f[2], 10, 64)
	}
	return record{seq: seq, usec: usec, msg: msg}, true
}

var killed = regexp.MustCompile(`Kill(?:ed)? process (\d+) \(([^)]*)\)`)

// oomEvent turns a log message into an event, or reports that it is not an OOM kill. The message is
// text any process can write, so only two things leave it: the command name, cut and cleaned, and
// whether the kernel said the limit was a cgroup's.
func oomEvent(boot string, r record) (agentproto.HostEvent, bool) {
	m := killed.FindStringSubmatch(r.msg)
	if m == nil || !strings.Contains(r.msg, "out of memory") && !strings.Contains(r.msg, "Out of memory") {
		return agentproto.HostEvent{}, false
	}
	scope := "host"
	if strings.HasPrefix(r.msg, "Memory cgroup out of memory") {
		scope = "cgroup"
	}
	return agentproto.HostEvent{Key: fmt.Sprintf("oom:%s:%d", boot, r.seq), Kind: agentproto.EventOOM,
		Detail: map[string]string{"process": clean(m[2], 32), "scope": scope}}, true
}

// clean keeps the characters of a command name that are safe to show and send, and cuts it.
func clean(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("._:+@/-", r):
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
		if b.Len() >= n {
			break
		}
	}
	return b.String()
}

// readOOM raises an event for each OOM kill the kernel log shows since the last round; with no log
// to read, one event per round in which /proc/vmstat's oom_kill grew, without a process name.
func (s *Signals) readOOM() {
	now := s.o.Now()
	if s.kmsg == nil && !s.kmsgOff && s.o.Kmsg != "-" {
		k, err := openKmsg(s.o.Kmsg)
		if err != nil {
			s.kmsgOff = true
			s.o.Log.Info("the kernel log cannot be read; OOM kills are noted without the process's name", "err", err)
		} else {
			s.kmsg = k
		}
	}
	if s.kmsg != nil {
		for _, r := range s.kmsg.read(200) {
			if e, ok := oomEvent(short(s.boot), r); ok {
				e.At = s.recordTime(r, now)
				s.raise(e)
			}
		}
		return
	}
	n, ok := s.vmstatOOM()
	if !ok {
		return
	}
	prev := s.oomSeen
	s.oomSeen = &n
	if prev != nil && n > *prev {
		s.raise(agentproto.HostEvent{Key: fmt.Sprintf("oom:%s:v%d", short(s.boot), n), At: now, Kind: agentproto.EventOOM,
			Detail: map[string]string{"count": strconv.FormatUint(n-*prev, 10)}})
	}
}

// recordTime is when the kernel logged r, on the wall clock: the boot instant plus the record's
// time since boot. A round that comes late, or finds more than it reads, still dates each kill
// where it happened. Without a readable uptime, or for a time that would be in the future, it is
// now.
func (s *Signals) recordTime(r record, now time.Time) time.Time {
	b, err := s.readText("proc/uptime")
	if err != nil || r.usec == 0 {
		return now
	}
	f, _, _ := strings.Cut(b, " ")
	up, err := strconv.ParseFloat(f, 64)
	if err != nil || up < 0 {
		return now
	}
	at := now.Add(-time.Duration(up * float64(time.Second))).Add(time.Duration(r.usec) * time.Microsecond)
	if at.After(now) {
		return now
	}
	return at.Truncate(time.Millisecond)
}

// vmstatOOM reads the kernel's count of OOM kills.
func (s *Signals) vmstatOOM() (uint64, bool) {
	txt, err := s.readTextMax("proc/vmstat", maxVmstat)
	if err != nil {
		return 0, false
	}
	for _, l := range strings.Split(txt, "\n") {
		if v, ok := strings.CutPrefix(l, "oom_kill "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}
