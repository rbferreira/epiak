// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package pluginkit

import (
	"encoding/json"
	"fmt"
)

// Request is an HTTP request a plugin asks Epiak to make. Epiak refuses a URL whose host the
// administrator did not approve, follows redirects only to approved hosts, and cuts an answer
// larger than the plugin's cap.
type Request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"` // base64 in the JSON
}

// Response is what Epiak answers. Body holds the whole answer, whatever the status.
type Response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"` // names lower-case; repeated headers joined by ", "
	Body    []byte            `json:"body,omitempty"`
	Error   *Error            `json:"error,omitempty"` // set when no request was made or no answer came
}

// Do sends r. The error is an *Error when Epiak refused or could not complete the request.
func Do(r Request) (Response, error) {
	if r.Method == "" {
		r.Method = "GET"
	}
	return do(r)
}

// Get sends a GET.
func Get(url string, headers map[string]string) (Response, error) {
	return Do(Request{Method: "GET", URL: url, Headers: headers})
}

// GetJSON sends a GET and decodes a 2xx JSON answer into out. Any other status is an *Error whose
// code is "http_<status>".
func GetJSON(url string, headers map[string]string, out any) error {
	h := map[string]string{"Accept": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	resp, err := Get(url, h)
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status > 299 {
		return Errorf(fmt.Sprintf("http_%d", resp.Status), "%s answered HTTP %d", url, resp.Status)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return Errorf("bad_json", "%s: %v", url, err)
	}
	return nil
}

// Levels of Log.
const (
	LevelDebug = 0
	LevelInfo  = 1
	LevelWarn  = 2
	LevelError = 3
)

// Logf writes a line to Epiak's log, counted against the 64 KiB a call may write.
func Logf(level int, format string, args ...any) { logLine(level, fmt.Sprintf(format, args...)) }

// Infof, Warnf and Debugf are the helpers of Logf; an error line is Logf(LevelError, ...), since Errorf
// is the constructor of an *Error.
func Infof(format string, args ...any)  { Logf(LevelInfo, format, args...) }
func Warnf(format string, args ...any)  { Logf(LevelWarn, format, args...) }
func Debugf(format string, args ...any) { Logf(LevelDebug, format, args...) }
