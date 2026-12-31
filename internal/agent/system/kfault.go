// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package system

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// The flag in /proc/sys/kernel/tainted says that the kernel had a fault; which fault, and where, is
// only in its log (spec 120). The agent reads the headers the kernel prints for the faults whose flags
// it emits and raises one event for each, with the few facts a person needs to look it up.
//
// A fault of the early boot is logged before the agent starts, so the log is read once from its
// beginning when the agent starts, and from there on as it grows. The highest record examined is
// kept with the boot's id: an agent that restarts in the same boot does not raise the same fault
// again, and still finds the ones logged while it was down.
var (
	// "WARNING: CPU: 0 PID: 1 at kernel/x.c:12 fn+0x1/0x2" and, since 6.19,
	// "WARNING: kernel/x.c:12 at fn+0x1/0x2, CPU#0: swapper/0/0".
	warnLine   = regexp.MustCompile(`^WARNING: (?:CPU: \d{1,6} PID: \d{1,10} at )?([\w./+-]{1,128}:\d{1,7}) (?:at )?([\w.]{1,96})\+0x`)
	bugAtLine  = regexp.MustCompile(`^kernel BUG at ([\w./+-]{1,128}:\d{1,7})!`)
	oopsLine   = regexp.MustCompile(`^(?:BUG: (?:kernel NULL pointer dereference|unable to handle)|Oops: )`)
	lockupLine = regexp.MustCompile(`^watchdog: BUG: soft lockup - (CPU#\d{1,6} stuck for \d{1,9}s)`)
	badPage    = regexp.MustCompile(`^BUG: Bad page (?:state|map|cache)`)
)

const (
	cutHere = "------------[ cut here ]------------"
	mceHead = "mce: [Hardware Error]: "
	// faultSpan is how many records the headers of one fault can be apart: an oops prints "BUG:"
	// and then "Oops:", a machine check several lines. Within it, a flag is one event.
	faultSpan = 16
	// maxFaults is how many events one flag raises while the agent runs: a driver that warns in a
	// loop must not push the reboots and the OOM kills out of what the agent keeps to send.
	maxFaults = 5
	// maxFaultText is what is kept of the kernel's own sentence; the server keeps as much.
	maxFaultText = 64
	// scanRounds bounds the first reading of the log: 400 rounds of 500 records are more than the
	// largest buffer a distribution ships holds.
	scanRounds = 400
)

// faults is what the reading of the log keeps between records.
type faults struct {
	prev    record            // the record before the one being read
	last    map[string]uint64 // the record of the last event of each flag
	count   map[string]int
	release string // the kernel's release, read once
}

// faultOf reads a record as the header of a fault: the flag it sets and what the kernel said. prev
// is the record before it. A line a process wrote into the log has a facility of its own, which it
// cannot choose to be the kernel's, and is never a fault; what is kept of the kernel's sentence is
// cut and reduced to plain characters all the same.
func faultOf(r, prev record) (map[string]string, bool) {
	if r.prio >= 8 {
		return nil, false
	}
	msg := r.msg
	if len(msg) > maxOOMMessage {
		msg = msg[:maxOOMMessage]
	}
	switch {
	case strings.HasPrefix(msg, "WARNING: "):
		m := warnLine.FindStringSubmatch(msg)
		if m == nil {
			return nil, false
		}
		d := map[string]string{"flag": "warning", "where": m[1], "func": m[2]}
		// WARN(condition, "words") prints its words on the line before.
		if prev.seq+1 == r.seq && prev.prio < 8 && prev.msg != cutHere {
			if t := plain(prev.msg, maxFaultText); t != "" {
				d["msg"] = t
			}
		}
		return d, true
	case strings.HasPrefix(msg, "kernel BUG at "):
		if m := bugAtLine.FindStringSubmatch(msg); m != nil {
			return map[string]string{"flag": "oops", "where": m[1]}, true
		}
	case badPage.MatchString(msg):
		return map[string]string{"flag": "bad_page", "msg": plain(msg, maxFaultText)}, true
	case lockupLine.MatchString(msg):
		return map[string]string{"flag": "soft_lockup", "msg": lockupLine.FindStringSubmatch(msg)[1]}, true
	case oopsLine.MatchString(msg):
		return map[string]string{"flag": "oops", "msg": plain(msg, maxFaultText)}, true
	case strings.HasPrefix(msg, mceHead):
		rest := msg[len(mceHead):]
		if strings.HasPrefix(rest, "Machine check events logged") {
			return nil, false // corrected errors: the kernel sets no flag for them
		}
		return map[string]string{"flag": "machine_check", "msg": plain(rest, maxFaultText)}, true
	}
	return nil, false
}

// plain keeps the letters, digits, spaces and a little punctuation of a sentence, and cuts it.
func plain(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" ._:+@/-^>=,#()!%", r):
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
		if b.Len() >= n {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// fault raises an event when r is the header of a fault not examined before. Called with s.mu held.
func (s *Signals) fault(r record, now time.Time) {
	prev := s.faults.prev
	s.faults.prev = r
	if r.seq <= s.state.FaultSeq {
		return
	}
	s.state.FaultSeq = r.seq
	d, ok := faultOf(r, prev)
	if !ok {
		return
	}
	flag := d["flag"]
	if s.faults.last == nil {
		s.faults.last, s.faults.count = map[string]uint64{}, map[string]int{}
	}
	last, seen := s.faults.last[flag]
	s.faults.last[flag] = r.seq
	if seen && r.seq-last <= faultSpan {
		return
	}
	if s.faults.count[flag]++; s.faults.count[flag] > maxFaults {
		return
	}
	if s.faults.release == "" {
		rel, _ := s.readText("proc/sys/kernel/osrelease")
		s.faults.release = clean(rel, maxFaultText)
	}
	if s.faults.release != "" {
		d["release"] = s.faults.release
	}
	s.raise(agentproto.HostEvent{Key: fmt.Sprintf("kfault:%s:%d", short(s.boot), r.seq), At: s.recordTime(r, now),
		Kind: agentproto.EventKernelFault, Detail: d})
}

// scanBoot reads the log of this boot from its beginning, once, for the faults logged before the
// agent started. A log that cannot be opened twice is no error: the faults from now on are read.
func (s *Signals) scanBoot(now time.Time) {
	k, err := s.openLog(true)
	if err != nil {
		return
	}
	defer k.close()
	before := s.state.FaultSeq
	for range scanRounds {
		if k.read(500, func(r record) { s.fault(r, now) }) < 500 {
			break
		}
	}
	s.faults.prev = record{} // the next record read is not the one after the scan's last
	if s.state.FaultSeq != before {
		s.dirty = true
	}
}
