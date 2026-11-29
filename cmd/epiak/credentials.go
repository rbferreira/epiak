// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"

	"github.com/rbferreira/epiak/internal/coolify"
	"github.com/rbferreira/epiak/internal/notify"
	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// warnStoredCredentials logs one warning for each webhook, Proxmox cluster or Coolify instance
// whose stored URL still carries a user or password from before they were refused on write
// (spec 034). It names the object, never the URL. It returns how many it found.
func warnStoredCredentials(ctx context.Context, log *slog.Logger, channels *notify.Store, clusters *proxmox.Store, cool *coolify.Store) int {
	n := 0
	warn := func(kind, name string) {
		n++
		log.Warn("a stored URL carries credentials: move them to the proper field and save the object again",
			"kind", kind, "name", name)
	}
	if cs, err := channels.List(ctx); err == nil {
		for _, c := range cs {
			if secrets.HasCredentials(c.URL) {
				warn("channel", c.Name)
			}
		}
	}
	if cs, err := clusters.List(ctx); err == nil {
		for _, c := range cs {
			if secrets.HasCredentials(c.URL) {
				warn("proxmox_cluster", c.Name)
			}
		}
	}
	if cs, err := cool.List(ctx); err == nil {
		for _, c := range cs {
			if secrets.HasCredentials(c.URL) {
				warn("coolify_instance", c.Name)
			}
		}
	}
	return n
}
