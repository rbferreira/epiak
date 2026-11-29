// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !wasip1

package pluginkit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// Outside a module (go test on a developer's machine) the HTTP client talks to the network
// directly, with no approval: a plugin's own tests point it at an httptest server.
var nativeClient = &http.Client{Timeout: 30 * time.Second}

func do(r Request) (Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, bytes.NewReader(r.Body))
	if err != nil {
		return Response{}, Errorf("bad_request", "%v", err)
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	resp, err := nativeClient.Do(req)
	if err != nil {
		return Response{}, Errorf("unreachable", "%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Response{}, Errorf("unreachable", "%v", err)
	}
	out := Response{Status: resp.StatusCode, Body: body, Headers: map[string]string{}}
	for k := range resp.Header {
		out.Headers[strings.ToLower(k)] = strings.Join(resp.Header.Values(k), ", ")
	}
	return out, nil
}

func logLine(level int, msg string) {
	_, _ = fmt.Fprintf(os.Stderr, "pluginkit[%d] %s\n", level, msg)
}
