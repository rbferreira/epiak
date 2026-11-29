// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Package version holds build information set at link time.
package version

// Set with -ldflags "-X github.com/rbferreira/epiak/internal/version.Version=...".
var (
	Version  = "dev"
	Revision = "unknown"
)
