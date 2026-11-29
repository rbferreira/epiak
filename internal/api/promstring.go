// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "strings"

// promString is s as a PromQL string literal: the backslash, the quote and the newline escaped.
func promString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}
