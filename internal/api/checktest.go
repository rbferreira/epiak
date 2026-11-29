// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/probe"
	"github.com/rbferreira/epiak/internal/server"
)

// maxTestTimeout bounds one test: somebody is waiting in front of the form (spec 088).
const maxTestTimeout = 15 * time.Second

// checkTestInput is what creating a check takes, and the id of the check being edited, whose
// stored secret is used only while the address is the stored one.
type checkTestInput struct {
	checkInput
	ID *int64 `json:"id"`
}

// checkTestReason is a failure as Epiak carries every one: the code, and what only a system can
// say (an address, a status, what was found) beside it.
type checkTestReason struct {
	Code   string   `json:"code"`
	Params []string `json:"params"`
}

type checkTestView struct {
	State     string           `json:"state"`
	LatencyMs float64          `json:"latency_ms"`
	Reason    *checkTestReason `json:"reason" i18n:"data"` // the code and its parameters; the words are in detail
	Detail    map[string]any   `json:"detail" i18n:"data"` // reason_text (worded here) and json_found (the answer's own value)
}

// Limits on tests, because one is a request the server makes to an address somebody typed, with
// the answer's timing and status coming back at once (spec 088).
const (
	checkTestsPerMinute = 12 // per user, whatever the number of sessions and tokens it holds
	checkTestsAtOnce    = 4  // all users together
)

// testRate counts the tests each user started in the last minute.
type testRate struct {
	mu   sync.Mutex
	hits map[int64][]time.Time
}

// allow counts a test of user at now; when the user is over the limit it says how long to wait.
func (r *testRate) allow(user int64, now time.Time) (bool, time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.hits == nil {
		r.hits = map[int64][]time.Time{}
	}
	recent := slices.DeleteFunc(r.hits[user], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(recent) >= checkTestsPerMinute {
		r.hits[user] = recent
		return false, recent[0].Add(time.Minute).Sub(now)
	}
	r.hits[user] = append(recent, now)
	if len(r.hits) > 1000 { // the users that stopped testing
		for u, ts := range r.hits {
			if u != user && now.Sub(ts[len(ts)-1]) >= time.Minute {
				delete(r.hits, u)
			}
		}
	}
	return true, 0
}

// testTimeout is how long one test may run: the check's own timeout, never over maxTestTimeout,
// and never zero or negative whatever the check says.
func testTimeout(own time.Duration) time.Duration {
	if own <= 0 || own > maxTestTimeout {
		return maxTestTimeout
	}
	return own
}

// testCheck runs a check once with the values in the form and stores no check, no incident and no
// series (spec 088). One audit entry says who tested which address: the run reads what somebody
// pointed it at, so it leaves a trace — never the secret, never the answer's body.
//
// One test in flight per user, whatever its sessions and tokens, and a few at once in all. The
// handler waits for the probe, and the probe stops with the request or at its deadline, so a
// client that leaves does not free its slot before the run is over.
func (a *API) testCheck(w http.ResponseWriter, r *http.Request, p auth.Principal) error {
	var in checkTestInput
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || in.Type == nil {
		return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
	}
	owner := "user:" + strconv.FormatInt(p.User.ID, 10)
	if !a.tests.take(owner, 1) {
		return server.Errorf(http.StatusTooManyRequests, "check_test_busy", nil)
	}
	defer a.tests.release(owner)
	if !a.tests.take("all", checkTestsAtOnce) {
		return server.Errorf(http.StatusTooManyRequests, "check_test_busy", nil)
	}
	defer a.tests.release("all")
	c := inventory.Check{ConfirmS: inventory.DefaultConfirmS, Flapping: true, MicroOutages: true, Reminders: true, Enabled: true}
	if in.ID != nil {
		c.ID = *in.ID
	}
	if in.Host != nil {
		c.Host = *in.Host
	}
	secret, _ := in.apply(&c)
	// A secret sent as "" is a removal, not "unchanged": the stored one must not be used.
	run, err := a.Inventory.TestCheck(r.Context(), c, secret, in.Secret != nil)
	if err != nil {
		return err
	}
	pr, err := probe.New(run.Type, run.Params, run.Secret, a.Clock.Now)
	if err != nil {
		return fmt.Errorf("api: test check: %w", err)
	}
	// Only a test that goes out counts against the minute: one refused above sent nothing.
	if ok, wait := a.testRate.allow(p.User.ID, a.Clock.Now()); !ok {
		return server.Errorf(http.StatusTooManyRequests, "check_test_rate", map[string]any{"seconds": int(wait.Seconds() + 0.999)})
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout(run.Timeout()))
	defer cancel()
	out := a.checkTestView(r, pr.Run(ctx))
	object := ""
	if run.ID != 0 {
		object = run.Key()
	}
	// The run happened even if the client left while waiting: the entry is still written.
	a.record(context.WithoutCancel(r.Context()), r, p, "check.test", object,
		map[string]any{"name": run.DisplayName(), "type": run.Type, "target": checkTestTarget(run.Check), "ok": out.State == "up"})
	server.WriteJSON(w, http.StatusOK, out)
	return nil
}

// checkTestTarget is the address one test went to, as the audit log records it: no credentials, no
// query string, no fragment (a token often travels in one), and never the secret.
func checkTestTarget(c inventory.Check) string {
	switch c.Type {
	case inventory.TypeHTTP, inventory.TypeSpeed:
		u, err := url.Parse(c.Params.URL)
		if err != nil {
			return ""
		}
		return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
	case inventory.TypeDNS:
		return c.Params.Name
	case inventory.TypeTCP, inventory.TypeTLS:
		return net.JoinHostPort(c.Params.Address, strconv.Itoa(c.Params.Port))
	}
	return c.Params.Address
}

// checkTestView words one run: the reason as a code with its parameters, and the words the reader
// reads beside it, as the check page shows its last error.
func (a *API) checkTestView(r *http.Request, res probe.Result) checkTestView {
	out := checkTestView{State: "down", LatencyMs: float64(res.Latency.Microseconds()) / 1000, Detail: map[string]any{}}
	if res.Up {
		out.State = "up"
	}
	if res.Reason != "" {
		code := codeOf(res.Reason)
		// The coded text turned every "|" in a parameter into "/"; the prober's own parameters
		// are exact, and they are what the answer carries when it has them.
		params := []string{}
		if rest, ok := strings.CutPrefix(res.Reason, "@"+code+"|"); ok {
			params = strings.Split(rest, "|")
		}
		if res.Args != nil {
			params = res.Args
		}
		out.Reason = &checkTestReason{Code: code, Params: params}
		out.Detail["reason_text"] = a.reasonText(r, res.Reason)
	}
	// An empty string is still a value found: presence travels on its own, not in the text.
	if res.JSONFoundSet {
		out.Detail["json_found"] = res.JSONFound
	}
	return out
}
