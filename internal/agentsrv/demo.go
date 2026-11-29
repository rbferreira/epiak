// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package agentsrv

import (
	"context"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// SaveContainers keeps a container list as the one an agent reported (spec 081, part 1): `epiak
// demo` seeds its containers through it, so the list is cleaned and capped as a real one is.
func (s *Service) SaveContainers(ctx context.Context, host string, r *agentproto.ContainerReport) error {
	return s.saveContainers(ctx, host, r)
}

// Hold records a contact from host's agent just now and keeps it shown as connected, with no
// stream behind it (spec 094): `epiak demo` has no agent process, and an agent-backed host that
// stopped reporting would open a silent-agent incident a minute after the server started. A stream
// that carries nothing is replaced by a real one if an agent ever connects.
func (s *Service) Hold(host string) {
	s.mu.Lock()
	if s.streams[host] == nil {
		s.streams[host] = &stream{host: host, send: make(chan agentproto.Request, 1), done: make(chan struct{}), probe: true}
	}
	s.mu.Unlock()
	s.touch(host, func(*liveness) {})
}
