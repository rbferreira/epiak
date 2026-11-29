// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"io"
	"log/slog"
	"strings"
)

// redacted replaces the value of any log attribute whose key looks like a secret.
const redacted = "[REDACTED]"

// secretKeys are substrings of attribute keys whose values never reach the log (Principle VI).
var secretKeys = []string{"password", "secret", "token", "authorization", "cookie", "key"}

// NewLogger returns a JSON logger that redacts secret-looking attributes, at any nesting level.
func NewLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if isSecretKey(a.Key) {
				return slog.String(a.Key, redacted)
			}
			return a
		},
	}))
}

func isSecretKey(key string) bool {
	k := strings.ToLower(key)
	for _, s := range secretKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}
