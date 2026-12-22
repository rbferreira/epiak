// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/audit"
)

// refusedEntries counts the audited refused enrollments.
func (e *env) refusedEntries() int {
	e.t.Helper()
	entries, err := e.audit.List(ctx, audit.Filter{Action: "agent.enroll_refused", Limit: 1000})
	if err != nil {
		e.t.Fatal(err)
	}
	return len(entries)
}

// TestRefusalsAuditedOncePerMinute: a source guessing tokens gets one audit entry a minute, and the
// refusals themselves are unchanged (spec 033, #95).
func TestRefusalsAuditedOncePerMinute(t *testing.T) {
	e := newEnv(t)
	for range 2 {
		if _, code, body := e.enroll("no-such-token"); code != http.StatusUnauthorized || body == "" {
			t.Fatalf("refusal: %d %s", code, body)
		}
	}
	if n := e.refusedEntries(); n != 1 {
		t.Fatalf("two refusals in one minute from one source: %d entries, want 1", n)
	}
	e.clock.Advance(refusalEvery - time.Second)
	e.enroll("no-such-token")
	if n := e.refusedEntries(); n != 1 {
		t.Fatalf("a refusal 59 s later: %d entries, want 1", n)
	}
	e.clock.Advance(time.Second)
	if _, code, _ := e.enroll("no-such-token"); code != http.StatusUnauthorized {
		t.Fatalf("refusal after a minute: %d", code)
	}
	if n := e.refusedEntries(); n != 2 {
		t.Fatalf("a refusal a minute later: %d entries, want 2", n)
	}
}

// TestRefusalsAuditedPerSource: each source address has its own minute.
func TestRefusalsAuditedPerSource(t *testing.T) {
	clk := time.Unix(1767225600, 0)
	var r refusals
	r.last = map[string]time.Time{}
	if !r.allow("192.0.2.1", clk) || !r.allow("192.0.2.2", clk) {
		t.Fatal("two sources, first refusal each: both must be audited")
	}
	if r.allow("192.0.2.1", clk.Add(10*time.Second)) {
		t.Fatal("second refusal of one source in the same minute audited")
	}
	if !r.allow("192.0.2.1", clk.Add(refusalEvery)) {
		t.Fatal("refusal a minute later not audited")
	}
}

// TestRefusalsMapStaysBounded: entries older than a minute are dropped when the map is touched, so
// a flood from many addresses does not grow it past one minute's sources.
func TestRefusalsMapStaysBounded(t *testing.T) {
	start := time.Unix(1767225600, 0)
	r := refusals{last: map[string]time.Time{}}
	for i := range 1000 {
		r.allow(fmt.Sprintf("192.0.2.%d", i), start)
	}
	if len(r.last) != 1000 {
		t.Fatalf("entries in the last minute: %d, want 1000", len(r.last))
	}
	r.allow("198.51.100.9", start.Add(refusalEvery))
	if len(r.last) != 1 {
		t.Fatalf("entries after a minute: %d, want only the new source", len(r.last))
	}
}

func TestSourceOfDropsThePort(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7:51234":  "192.0.2.7",
		"[2001:db8::1]:80": "2001:db8::1",
		"192.0.2.7":        "192.0.2.7",
	} {
		if got := sourceOf(in); got != want {
			t.Errorf("sourceOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRefusedEnrollmentDoesNotWaitForTheWriteConnection: a token that is unknown is refused on a
// read, while another write holds the server's one write connection, so a flood of guesses does
// not queue the incident engine's writes behind it (#704).
func TestRefusedEnrollmentDoesNotWaitForTheWriteConnection(t *testing.T) {
	e := newEnv(t)
	e.enroll("no-such-token") // audited; the next refusal of this minute is not
	tx, err := e.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	codes := make(chan int, 1)
	go func() { _, code, _ := e.enroll("no-such-token"); codes <- code }()
	select {
	case code := <-codes:
		if code != http.StatusUnauthorized {
			t.Errorf("refusal: %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a refused enrollment waited for the write connection")
	}
}
