// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/auth"
	"github.com/rbferreira/epiak/internal/checks"
	"github.com/rbferreira/epiak/internal/inventory"
	"github.com/rbferreira/epiak/internal/query"
	"github.com/rbferreira/epiak/internal/server"
)

// The heartbeat strip of a check (spec 083): its last results, oldest first, from the samples the
// scheduler wrote, so a list shows how a check has been behaving without a request per row.
const (
	defaultBeats  = 30
	maxBeats      = 60
	maxBeatChecks = 3000 // checks answered by one call
	beatChunk     = 300  // checks read by one pair of queries: the matcher of a query stays small
	// maxBeatWindow bounds how far back the raw samples are read, whatever the interval: a check that
	// runs daily shows what ran in a fortnight, not the last sixty days.
	maxBeatWindow = 14 * 24 * time.Hour
)

// rawSampler is the part of the query engine that returns written samples as they are.
type rawSampler interface {
	Samples(ctx context.Context, selector string, ts time.Time) ([]query.Series, error)
}

// beats are one check's last results, in parallel arrays to keep a list's answer small: when each
// ran (Unix seconds), what it was (one letter each: u up, d down, m up or down inside a
// maintenance window) and how long it took (milliseconds). Host names the host when the check is
// its host check, the one that decides its state, so a list of hosts finds its strip.
type beats struct {
	Host  string  `json:"host,omitempty"`
	At    []int64 `json:"at"`
	State string  `json:"state"`
	Ms    []int64 `json:"ms"`
}

func (a *API) registerHeartbeats() {
	a.handle("GET", "/checks/heartbeats", access{perm: auth.PermRead}, a.heartbeats)
}

// heartbeats answers the last results of every enabled check, or of those in ?ids= (at most
// maxBeatChecks, read three hundred at a time), as an object keyed by the check's id. ?limit= says how many (30 by default, 60 at
// most). A check that has not run yet is absent.
func (a *API) heartbeats(w http.ResponseWriter, r *http.Request, _ auth.Principal) error {
	q := r.URL.Query()
	limit := defaultBeats
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxBeats {
			return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
		}
		limit = n
	}
	var want map[int64]bool
	if v := q.Get("ids"); v != "" {
		want = map[int64]bool{}
		for _, f := range strings.Split(v, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64)
			if err != nil || len(want) >= maxBeatChecks {
				return server.Errorf(http.StatusBadRequest, "invalid_input", nil)
			}
			want[id] = true
		}
	}
	out := map[string]beats{}
	sampler, ok := a.Query.(rawSampler)
	if !ok {
		server.WriteJSONGzip(w, r, http.StatusOK, out)
		return nil
	}
	all, err := a.Inventory.ListChecks(r.Context(), "")
	if err != nil {
		return err
	}
	hosts, err := a.Inventory.ListHosts(r.Context())
	if err != nil {
		return err
	}
	hostCheck := map[string]string{}
	for _, h := range hosts {
		if h.HostCheck != nil {
			hostCheck[h.Name] = *h.HostCheck
		}
	}
	byID := map[int64]inventory.Check{}
	byInterval := map[int64][]inventory.Check{}
	n := 0
	for _, c := range all {
		if !c.Enabled || want != nil && !want[c.ID] || n >= maxBeatChecks {
			continue
		}
		byInterval[c.IntervalS] = append(byInterval[c.IntervalS], c)
		byID[c.ID] = c
		n++
	}
	now := a.Clock.Now()
	for interval, group := range byInterval {
		for chunk := range slices.Chunk(group, beatChunk) {
			got, err := groupBeats(r.Context(), sampler, chunk, interval, limit, now)
			if err != nil {
				return err
			}
			for id, b := range got {
				if c := byID[id]; c.Host != "" && hostCheck[c.Host] == c.Name {
					b.Host = c.Host
				}
				out[strconv.FormatInt(id, 10)] = b
			}
		}
	}
	server.WriteJSONGzip(w, r, http.StatusOK, out)
	return nil
}

// beatKey is how a check's series name it: its host (none for a standalone check) and its name.
func beatKey(host, name string) string { return host + "\x00" + name }

// groupBeats reads the results of checks that run at the same interval with two queries, one for
// what each run was and one for how long it took, over the window the last limit runs fit in.
func groupBeats(ctx context.Context, s rawSampler, group []inventory.Check, interval int64, limit int, now time.Time) (map[int64]beats, error) {
	if interval < 1 {
		interval = 60
	}
	window := min(time.Duration(int64(limit+2)*interval)*time.Second, maxBeatWindow)
	// The selector names the hosts as well as the checks: every host has a "ping", and without the
	// host the samples of all of them would be read to answer for one.
	var names, hostNames []string
	ids := map[string]int64{}
	for _, c := range group {
		names = append(names, regexp.QuoteMeta(c.Name))
		hostNames = append(hostNames, regexp.QuoteMeta(c.Host)) // "" for a standalone check: no host label
		ids[beatKey(c.Host, c.Name)] = c.ID
	}
	slices.Sort(names)
	slices.Sort(hostNames)
	names, hostNames = slices.Compact(names), slices.Compact(hostNames)
	sel := `{check=~` + strconv.Quote(strings.Join(names, "|")) + `,host=~` + strconv.Quote(strings.Join(hostNames, "|")) + `}[` +
		strconv.FormatInt(int64(window/time.Second), 10) + `s]`
	runs, err := s.Samples(ctx, checks.MetricSeconds+sel, now)
	if err != nil {
		return nil, err
	}
	took, err := s.Samples(ctx, checks.MetricLatency+sel, now)
	if err != nil {
		return nil, err
	}
	// state of each run, by check and moment: a run writes the one series that says what it was.
	type run struct {
		at    int64
		state byte
	}
	perCheck := map[int64][]run{}
	for _, ser := range runs {
		id, ok := ids[beatKey(ser.Labels["host"], ser.Labels["check"])]
		if !ok {
			continue
		}
		state := byte('u')
		switch {
		case ser.Labels["maintenance"] == "true":
			state = 'm'
		case ser.Labels["state"] == "down":
			state = 'd'
		}
		for _, t := range ser.Times {
			perCheck[id] = append(perCheck[id], run{at: t, state: state})
		}
	}
	latency := map[int64]map[int64]float64{}
	for _, ser := range took {
		id, ok := ids[beatKey(ser.Labels["host"], ser.Labels["check"])]
		if !ok {
			continue
		}
		if latency[id] == nil {
			latency[id] = map[int64]float64{}
		}
		for i, t := range ser.Times {
			latency[id][t] = ser.Values[i]
		}
	}
	out := map[int64]beats{}
	for id, rs := range perCheck {
		sort.Slice(rs, func(i, j int) bool { return rs[i].at < rs[j].at })
		rs = slices.CompactFunc(rs, func(a, b run) bool { return a.at == b.at })
		if len(rs) > limit {
			rs = rs[len(rs)-limit:]
		}
		b := beats{At: make([]int64, len(rs)), Ms: make([]int64, len(rs))}
		var st strings.Builder
		for i, r := range rs {
			b.At[i] = r.at / 1000
			b.Ms[i] = int64(latency[id][r.at]*1000 + 0.5)
			st.WriteByte(r.state)
		}
		b.State = st.String()
		out[id] = b
	}
	return out, nil
}
