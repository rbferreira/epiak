// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentloop

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/rbferreira/epiak/internal/ai"
	"github.com/rbferreira/epiak/internal/investigate"
)

type triggerKey struct{}

// WithTrigger names who the call is for, as the record of the model's calls shows it: a person's
// name in a conversation, study.Trigger for a night.
func WithTrigger(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, triggerKey{}, name)
}

func triggerOf(ctx context.Context) string {
	s, _ := ctx.Value(triggerKey{}).(string)
	return s
}

func investigateRefusal(rule string) string { return investigate.RefusalForModel(rule) }

// AIModels asks the administrator's model through ai.Runner: the call is recorded and counts for
// the monthly cap. The cap applies to the agent as it does to the automatic features: past it the
// model is not asked, though a person is waiting.
type AIModels struct {
	Runner *ai.Runner
	Store  *ai.Store
}

// Ask is Models.Ask.
func (m *AIModels) Ask(ctx context.Context, feature, system, user string, schema json.RawMessage, incidentID int64) (string, int, int, error) {
	if m.Store.CapReachedNow(ctx) {
		return "", 0, 0, ErrCapReached
	}
	trigger := triggerOf(ctx)
	if trigger == "" {
		trigger = "auto"
	}
	res := m.Runner.Do(ctx, ai.Call{Feature: feature, Trigger: trigger, IncidentID: incidentID, System: system, Schema: schema,
		User: func(context.Context, ai.Feature) (string, error) { return user, nil }})
	if res.Err != nil {
		if errors.Is(res.Err, ai.ErrFeatureOff) {
			return "", 0, 0, ErrFeatureOff
		}
		return "", res.Answer.TokensIn, res.Answer.TokensOut, res.Err
	}
	return res.Answer.Text, res.Answer.TokensIn, res.Answer.TokensOut, nil
}
