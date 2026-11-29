// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/version"
)

// attemptTimeout is how long one attempt may take (ADR-0016); a call makes at most two. Tests
// shorten it.
var attemptTimeout = 60 * time.Second

// maxAnswer is the most bytes read of a provider's answer.
const maxAnswer = 1 << 20

// Answer is what a model answered, with what it cost.
type Answer struct {
	Text      string
	Model     string
	TokensIn  int
	TokensOut int
	Duration  time.Duration
}

// CallError is a failed call with its reason code (data-model.md, ai_calls.reason).
type CallError struct {
	Reason string // timeout, http_401, http_403, http_404, http_429, http_4xx, http_5xx, network, bad_answer
	Detail string // the provider's own words, when it gave any; never the key
}

func (e *CallError) Error() string {
	if e.Detail == "" {
		return "ai: " + e.Reason
	}
	return "ai: " + e.Reason + ": " + e.Detail
}

// retryable says whether a second attempt may help.
func (e *CallError) retryable() bool {
	return e.Reason == "timeout" || e.Reason == "network" || e.Reason == "http_429" || e.Reason == "http_5xx"
}

// Client sends chat-completion requests (research R1).
type Client struct {
	HTTP  *http.Client // nil: a default client
	Clock clock.Clock
	// Wait is how long before the retry; nil waits two seconds.
	Wait func() <-chan time.Time
}

// Complete POSTs body to base/chat/completions, retrying once when it may help.
func (c *Client) Complete(ctx context.Context, base, key string, body []byte) (Answer, error) {
	start := c.Clock.Now()
	a, err := c.attempt(ctx, base, key, body)
	var ce *CallError
	if errors.As(err, &ce) && ce.retryable() && ctx.Err() == nil {
		wait := c.Wait
		if wait == nil {
			wait = func() <-chan time.Time { return c.Clock.After(2 * time.Second) }
		}
		select {
		case <-ctx.Done():
		case <-wait():
			a, err = c.attempt(ctx, base, key, body)
		}
	}
	a.Duration = c.Clock.Now().Sub(start)
	return a, err
}

type chatAnswer struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c *Client) attempt(ctx context.Context, base, key string, body []byte) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(base, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Answer{}, &CallError{Reason: "network", Detail: "bad address"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Epiak/"+version.Version)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
			return Answer{}, &CallError{Reason: "timeout"}
		}
		return Answer{}, &CallError{Reason: "network", Detail: scrub(err.Error(), key)}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Answer{}, &CallError{Reason: "timeout"}
		}
		return Answer{}, &CallError{Reason: "network", Detail: scrub(err.Error(), key)}
	}
	var out chatAnswer
	jsonErr := json.Unmarshal(raw, &out)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		detail := ""
		if jsonErr == nil && out.Error != nil {
			detail = out.Error.Message
		}
		return Answer{}, &CallError{Reason: statusReason(resp.StatusCode), Detail: scrub(clip(detail, 300), key)}
	}
	if jsonErr != nil || len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
		return Answer{}, &CallError{Reason: "bad_answer"}
	}
	return Answer{Text: strings.TrimSpace(out.Choices[0].Message.Content), Model: out.Model,
		TokensIn: out.Usage.PromptTokens, TokensOut: out.Usage.CompletionTokens}, nil
}

func statusReason(code int) string {
	switch {
	case code == 401, code == 403, code == 404, code == 429:
		return fmt.Sprintf("http_%d", code)
	case code >= 500:
		return "http_5xx"
	}
	return "http_4xx"
}

// scrub removes the key from a text that may echo it.
func scrub(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "***")
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
