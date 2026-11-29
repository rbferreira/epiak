// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import "maps"

// wakersSnapshot copies the channel loops' wake-up signals, for tests.
func (s *Service) wakersSnapshot() map[int64]chan struct{} {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.wakers)
}
