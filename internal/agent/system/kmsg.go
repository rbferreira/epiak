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

// openKmsg opens the kernel log: from its end, for what happens from now on (the log holds the
// whole boot, and an old kill is not news), or from its start, for the faults of the boot.
func openKmsg(path string, start bool) (*kmsgReader, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if !start {
		if _, err := syscall.Seek(fd, 0, 2); err != nil {
			_ = syscall.Close(fd)
			return nil, err
		}
	}
	return &kmsgReader{fd: fd}, nil
}

// close ends a reader that openKmsg opened; a test's own has nothing to close.
func (k *kmsgReader) close() {
	if k.rd == nil {
		_ = syscall.Close(k.fd)
	}
}

// openLog opens the kernel log, or a test's own.
func (s *Signals) openLog(start bool) (*kmsgReader, error) {
	if s.logOpener != nil {
		return s.logOpener(start)
	}
	return openKmsg(s.o.Kmsg, start)
}

// record is one log line: its sequence number and its message, the first line only.
type record struct {
	prio uint64 // facility*8 + level; the kernel's own lines have facility 0
	seq  uint64
	usec uint64 // when the kernel logged it: microseconds since boot
	msg  string
}

// kmsgRound is how many records a round reads at most: a log that takes more in a minute than this
// is busier than any ring buffer holds, so a round reads what arrived since the last one.
const kmsgRound = 10_000

// read hands each record that arrived to each, at most max, and returns how many.
func (k *kmsgReader) read(max int, each func(record)) int {
	got := 0
	buf := make([]byte, 8192)
	// Every read counts, the ones that lost records too: under a flood that overwrites the log
	// faster than it is read, each read is one of those, and the round must still end.
	for reads := 0; got < max && reads < 4*max; reads++ {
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
			got++
			each(r)
		}
	}
	return got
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
	prio, _ := strconv.ParseUint(f[0], 10, 64)
	return record{prio: prio, seq: seq, usec: usec, msg: msg}, true
}

var killed = regexp.MustCompile(`Kill(?:ed)? process (\d+) \(([^)]*)\)`)

// The kernel prints a second line for every kill, before the one that names the victim:
//
//	oom-kill:constraint=CONSTRAINT_MEMCG,nodemask=(null),cpuset=ns,mems_allowed=0,oom_memcg=/lxc/117,task_memcg=/lxc/117/ns/system.slice/x.service,task=x,pid=3270333,uid=100000
//
// It says what ran out: the whole machine (CONSTRAINT_NONE, CPUSET, MEMORY_POLICY) or one memory
// cgroup that reached its own limit (CONSTRAINT_MEMCG, and then oom_memcg is that cgroup).
var (
	oomLine = regexp.MustCompile(`^oom-kill:constraint=([A-Z_]{1,32}),`)
	// The kernel's own tail is ",pid=N,uid=N" after the task's name, which a process chooses: the
	// match is anchored to the end, so a name that says ",pid=1" cannot take the real one's place.
	oomPID = regexp.MustCompile(`,pid=(\d{1,10}),uid=\d{1,10}\s*$`)
	// The cgroup is whatever lies between oom_memcg= and the next field the kernel prints.
	oomMemcg     = regexp.MustCompile(`,oom_memcg=(.{0,256}?),task_memcg=`)
	lxcCgroup    = regexp.MustCompile(`^/?(?:lxc/|lxc\.payload\.)(\d{1,9})(?:/ns)?/?$`)
	engineCgroup = regexp.MustCompile(`(?:^|[/-])(?:docker|libpod|crio|cri-containerd)[-/]([0-9a-f]{12,64})(?:\.scope)?$`)
)

// maxOOMMessage bounds what is parsed of a log line.
const maxOOMMessage = 2048

// hintSpan is how many log records after an "oom-kill:" line its victim's line can come; a hint
// that outlives it belongs to a kill that was not read.
const hintSpan = 16

// oomHint is what an "oom-kill:" line said, kept until the line naming its victim arrives.
type oomHint struct {
	pid    string
	seq    uint64 // the record it came in
	memcg  bool   // the limit that was hit was a cgroup's
	cgroup string // that cgroup, as the kernel wrote it
}

// parseOOMLine reads an "oom-kill:" line. Like every line, it is text any process can write: it is
// cut, matched with fixed patterns and never trusted beyond the few fields taken from it.
func parseOOMLine(msg string) (oomHint, bool) {
	if len(msg) > maxOOMMessage {
		msg = msg[:maxOOMMessage]
	}
	msg = strings.ReplaceAll(msg, "\n", " ")
	m := oomLine.FindStringSubmatch(msg)
	if m == nil {
		return oomHint{}, false
	}
	h := oomHint{memcg: m[1] == "CONSTRAINT_MEMCG"}
	p := oomPID.FindStringSubmatch(msg)
	if p == nil {
		return oomHint{}, false // cut short, or not the kernel's: with no pid it cannot be paired with a kill
	}
	h.pid = p[1]
	if c := oomMemcg.FindStringSubmatch(msg); c != nil {
		h.cgroup = c[1]
	}
	return h, true
}

// placeOf says what a memory cgroup is, in a few plain words an event can carry: a Proxmox
// container ("lxc", its numeric id), a Docker, Podman or CRI container ("container", the first twelve
// characters of its id), a systemd service ("service", its unit) or, failing those, the last part of
// the path ("other"). The server finds the name a person knows it by.
func placeOf(cgroup string) (kind, ref string) {
	if len(cgroup) > 256 {
		cgroup = cgroup[:256]
	}
	switch {
	case lxcCgroup.MatchString(cgroup):
		return "lxc", lxcCgroup.FindStringSubmatch(cgroup)[1]
	case engineCgroup.MatchString(cgroup):
		return "container", engineCgroup.FindStringSubmatch(cgroup)[1][:12]
	}
	segs := strings.FieldsFunc(cgroup, func(r rune) bool { return r == '/' })
	if len(segs) == 0 {
		return "", ""
	}
	last := segs[len(segs)-1]
	if strings.HasSuffix(last, ".service") {
		return "service", clean(last, 40)
	}
	return "other", clean(last, 40)
}

// oomEvent turns a log message into an event, or reports that it is not an OOM kill. The message is
// text any process can write, so only a few things leave it: the command name, cut and cleaned,
// whether the kernel said the limit was a cgroup's and, when it did, which cgroup. hint is the
// "oom-kill:" line that came just before, or nil.
func oomEvent(boot string, r record) (agentproto.HostEvent, bool) { return oomEventWith(boot, r, nil) }

func oomEventWith(boot string, r record, hint *oomHint) (agentproto.HostEvent, bool) {
	msg := r.msg
	if len(msg) > maxOOMMessage {
		msg = msg[:maxOOMMessage]
	}
	m := killed.FindStringSubmatch(msg)
	if m == nil || !strings.Contains(msg, "out of memory") && !strings.Contains(msg, "Out of memory") {
		return agentproto.HostEvent{}, false
	}
	scope := "host"
	if strings.HasPrefix(msg, "Memory cgroup out of memory") {
		scope = "cgroup" // the line's own word is never overridden
	}
	detail := map[string]string{"process": clean(m[2], 32)}
	if hint != nil && hint.pid == m[1] && hint.memcg {
		scope = "cgroup"
		if kind, ref := placeOf(hint.cgroup); kind != "" {
			detail["place_kind"], detail["place"] = kind, ref
		}
	}
	detail["scope"] = scope
	return agentproto.HostEvent{Key: fmt.Sprintf("oom:%s:%d", boot, r.seq), Kind: agentproto.EventOOM, Detail: detail}, true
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

// readOOM raises an event for each OOM kill and each fault the kernel log shows since the last
// round, and on the first round for each fault of the boot; with no log to read, one event per
// round in which /proc/vmstat's oom_kill grew, without a process name, and none for a fault.
func (s *Signals) readOOM() {
	now := s.o.Now()
	if s.kmsg == nil && !s.kmsgOff && s.o.Kmsg != "-" {
		k, err := s.openLog(false)
		if err != nil {
			s.kmsgOff = true
			s.o.Log.Info("the kernel log cannot be read; OOM kills are noted without the process's name, kernel faults without their detail", "err", err)
		} else {
			s.kmsg = k
			s.scanBoot(now)
		}
	}
	if s.kmsg != nil {
		s.kmsg.read(kmsgRound, func(r record) {
			s.fault(r, now)
			if s.oomHint != nil && r.seq-s.oomHint.seq > hintSpan {
				s.oomHint = nil // its kill was never read
			}
			if h, ok := parseOOMLine(r.msg); ok {
				h.seq = r.seq
				s.oomHint = &h // the kill it describes is named by a line that follows
				return
			}
			if e, ok := oomEventWith(short(s.boot), r, s.oomHint); ok {
				s.oomHint = nil
				e.At = s.recordTime(r, now)
				s.raise(e)
			}
		})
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
