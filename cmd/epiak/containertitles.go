// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/rbferreira/epiak/internal/clock"
	"github.com/rbferreira/epiak/internal/containers"
)

// containerTitles gives messages the name a person knows a container by (spec 099): read from the
// containers at most every titlesFor, so a list of incidents asks the database once.
type containerTitles struct {
	store *containers.Store
	clock clock.Clock
	log   *slog.Logger

	mu   sync.Mutex
	at   time.Time
	byID map[string]string
}

const titlesFor = 30 * time.Second

func (c *containerTitles) title(host, name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := c.clock.Now(); c.byID == nil || now.Sub(c.at) >= titlesFor {
		m, err := c.store.Titles(context.Background())
		if err != nil {
			c.log.Warn("reading container titles failed", "err", err)
			m = c.byID // the last ones, until the next try
		}
		c.byID, c.at = m, now
	}
	return c.byID[host+"/"+name]
}
