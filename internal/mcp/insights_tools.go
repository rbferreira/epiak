// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"
)

// The Insights tools (spec 016). Each calls GET /insights, the route the Insights screen reads,
// and hands back one part of the report, so a model asks for the part that answers its question
// instead of the whole document. Nothing is computed here but a cut, an order and a limit.

const (
	insightsDefaultLimit = 10
	insightsMaxLimit     = 50
)

var insightsPeriodArgs = []Arg{
	{Name: "from", Type: "string", Description: "RFC 3339 start; default 30 days before to"},
	{Name: "to", Type: "string", Description: "RFC 3339 end; default now"},
	{Name: "label", Type: "string", Description: "key=value to narrow every figure to hosts with that label"},
}

// insightsQuery is the period and the label filter of a call: the last 30 days when not given.
func insightsQuery(c *caller, a map[string]any, keys ...string) (url.Values, error) {
	q := values(a, append([]string{"from", "to", "label"}, keys...)...)
	if q.Get("to") == "" {
		q.Set("to", c.s.now().UTC().Format(time.RFC3339))
	}
	if q.Get("from") == "" {
		to, err := time.Parse(time.RFC3339, q.Get("to"))
		if err != nil {
			return nil, errors.New("to must be RFC 3339")
		}
		q.Set("from", to.AddDate(0, 0, -30).Format(time.RFC3339))
	}
	return q, nil
}

// insightsLimit reads limit: 10 when absent, otherwise 1 to 50.
func insightsLimit(a map[string]any) (int, error) {
	if _, given := a["limit"]; !given {
		return insightsDefaultLimit, nil
	}
	n, ok := integer(a, "limit")
	if !ok || n < 1 || n > insightsMaxLimit {
		return 0, fmt.Errorf("limit must be a whole number from 1 to %d", insightsMaxLimit)
	}
	return int(n), nil
}

// insightsPart fetches the report and returns its range plus the parts pick makes of it.
func insightsPart(ctx context.Context, c *caller, q url.Values, pick func(rep map[string]json.RawMessage) (map[string]any, error)) ([]byte, error) {
	raw, err := c.get(ctx, "/insights", q)
	if err != nil {
		return nil, err
	}
	var rep map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, err
	}
	out := map[string]any{"range": rep["range"]}
	more, err := pick(rep)
	if err != nil {
		return nil, err
	}
	for k, v := range more {
		out[k] = v
	}
	return json.Marshal(out)
}

func insightsTool(name, description string, extra []Arg, run func(ctx context.Context, c *caller, a map[string]any) ([]byte, error)) Tool {
	return Tool{Name: name, Method: "GET", Path: "/insights", Description: description,
		Args: append(slices.Clone(insightsPeriodArgs), extra...), Run: run}
}

const insightsRange = " The answer's range says the period, the one it is compared with (previous_from; null means no comparison) and whether a filter is on. " +
	"Every figure has a value and the value of the period before it. Durations are in seconds."

// sortKeys are the columns by_object can be ordered by, and the field each reads.
var sortKeys = map[string]string{"incidents": "incidents", "down": "down_s", "recover": "recover_mean_s", "between": "between_mean_s", "fix": "fix_did_not_hold"}

// section runs a tool whose answer is the range and what pick takes from the report.
func section(pick func(rep map[string]json.RawMessage) (map[string]any, error)) func(context.Context, *caller, map[string]any) ([]byte, error) {
	return func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
		q, err := insightsQuery(c, a)
		if err != nil {
			return nil, err
		}
		return insightsPart(ctx, c, q, pick)
	}
}

func insightsTools() []Tool {
	return []Tool{
		insightsTool("insights_overview",
			"Incidents over a period: opened and resolved (with the previous period), the ones open now, per day or hour (series), by hour of day, by weekday and by severity, the most frequent objects and labels."+
				" An incident merged into another counts once, inside it. Incidents ended because their object was removed or stopped sending data count as opened, but not in recovery, between-failure or fix figures."+insightsRange,
			nil, section(func(rep map[string]json.RawMessage) (map[string]any, error) {
				var ov map[string]json.RawMessage
				if err := json.Unmarshal(rep["overview"], &ov); err != nil {
					return nil, err
				}
				delete(ov, "noise") // its own tool
				delete(ov, "by_weekday_hour")
				return map[string]any{"overview": ov}, nil
			})),
		insightsTool("insights_reliability",
			"How fast incidents are taken and recovered. recover: time to recover, from the opening to the recovery, for incidents that recovered in the period (MTTR). "+
				"take: time to take, from the opening to \"I'm on it\", for notified incidents opened in the period (MTTA), also by severity. "+
				"between_failures: from one opening to the next on the same object, inside the period (MTBF). "+
				"fix_did_not_hold: the share of recoveries whose object opened a new incident within 24 hours (the re-open rate). "+
				"taken_share: notified incidents that someone took. per_day: incidents opened divided by the days of the period. "+
				"probable_cause: how often the probable cause was right, as rated by whoever handled the incident. "+
				"Each duration has mean, median and p90: one long outage pulls the mean up; the median is the typical case and p90 the bad days, 9 in 10 were within it."+insightsRange,
			nil, section(func(rep map[string]json.RawMessage) (map[string]any, error) {
				return map[string]any{"reliability": rep["reliability"], "probable_cause": rep["probable_cause"]}, nil
			})),
		insightsTool("insights_by_object",
			"The objects (hosts, checks, package thresholds) that had incidents over the period, one row each: incidents opened, down_s (time down inside the period), "+
				"recover_mean_s (mean time to recover), between_mean_s (mean time between failures), fix_did_not_hold (share of recoveries that failed again within 24 hours), last_opened_at, open_now. "+
				"Answers \"which host woke me most this month\": order by incidents (default). Incidents count under the object that failed first, not the ones it impacted. "+
				"At most limit rows (default 10, up to 50); total says how many objects there were."+insightsRange,
			[]Arg{{Name: "sort", Type: "string", Enum: []string{"incidents", "down", "recover", "between", "fix"}, Description: "the column to order by, largest first (default incidents)"},
				{Name: "search", Type: "string", Description: "part of an object's name, any case; narrows every figure"},
				{Name: "limit", Type: "integer", Description: "at most this many rows, 1 to 50 (default 10)"}},
			func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
				n, err := insightsLimit(a)
				if err != nil {
					return nil, err
				}
				sortBy := str(a, "sort")
				if sortBy == "" {
					sortBy = "incidents"
				}
				field, ok := sortKeys[sortBy]
				if !ok {
					return nil, errors.New("sort must be incidents, down, recover, between or fix")
				}
				q, err := insightsQuery(c, a, "search")
				if err != nil {
					return nil, err
				}
				return insightsPart(ctx, c, q, func(rep map[string]json.RawMessage) (map[string]any, error) {
					var rows []map[string]any
					if err := json.Unmarshal(rep["by_object"], &rows); err != nil {
						return nil, err
					}
					total := len(rows)
					if rows == nil {
						rows = []map[string]any{}
					}
					slices.SortStableFunc(rows, func(x, y map[string]any) int { return cmp.Compare(number(y[field]), number(x[field])) })
					return map[string]any{"total": total, "by_object": rows[:min(n, total)]}, nil
				})
			}),
		insightsTool("insights_by_label",
			"The period broken down by the values of one label key (site, role, ...): for each value the incidents, down_s, recover_mean_s, between_mean_s, fix_did_not_hold and the objects with an incident open now (open_now). "+
				"Incidents count under the labels their host has now. Objects without a host, or without this key, are in the row whose value is null. "+
				"carrying_share is the share of objects that carry the key. label_keys lists the keys that exist. At most limit rows (default 10, up to 50), most incidents first."+insightsRange,
			[]Arg{{Name: "label_key", Type: "string", Required: true, Description: "the label key to break down by, such as site"},
				{Name: "limit", Type: "integer", Description: "at most this many rows, 1 to 50 (default 10)"}},
			func(ctx context.Context, c *caller, a map[string]any) ([]byte, error) {
				n, err := insightsLimit(a)
				if err != nil {
					return nil, err
				}
				if str(a, "label_key") == "" {
					return nil, errors.New("label_key is required")
				}
				q, err := insightsQuery(c, a, "label_key")
				if err != nil {
					return nil, err
				}
				return insightsPart(ctx, c, q, func(rep map[string]json.RawMessage) (map[string]any, error) {
					var bl struct {
						Key           string            `json:"key"`
						CarryingShare json.RawMessage   `json:"carrying_share"`
						Rows          []json.RawMessage `json:"rows"`
					}
					if err := json.Unmarshal(rep["by_label"], &bl); err != nil {
						return nil, err
					}
					if bl.Rows == nil {
						bl.Rows = []json.RawMessage{}
					}
					return map[string]any{"label_keys": rep["label_keys"], "by_label": map[string]any{
						"key": bl.Key, "carrying_share": bl.CarryingShare, "total": len(bl.Rows), "rows": bl.Rows[:min(n, len(bl.Rows))]}}, nil
				})
			}),
		insightsTool("insights_noise",
			"What Epiak kept from becoming a message over the period, each with the previous period's value: impacts_joined (objects that joined an incident as impacted instead of alerting on their own), "+
				"unstable_changes (state changes folded into unstable incidents) and unstable_incidents, short_failures (short failures, at least, folded into micro_outage_incidents), "+
				"maintenance_silenced (incidents recorded during maintenance without a notification) and messages_sent (messages actually sent to the channels)."+insightsRange,
			nil, section(func(rep map[string]json.RawMessage) (map[string]any, error) {
				var ov struct {
					Noise json.RawMessage `json:"noise"`
				}
				if err := json.Unmarshal(rep["overview"], &ov); err != nil {
					return nil, err
				}
				return map[string]any{"noise": ov.Noise}, nil
			})),
	}
}

// number reads a JSON number; a missing one (null: nothing measured) sorts last.
func number(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return -1
}

func init() {
	i := slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "get_insights" })
	Tools = slices.Insert(Tools, i+1, insightsTools()...)
}
