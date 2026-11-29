// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package discovery

import (
	"context"
	"net/netip"
)

// PassiveSupported says whether this build can listen to neighbor notifications.
const PassiveSupported = false

// WatchNeighbors does nothing off Linux: there are no neighbor notifications to listen to.
func WatchNeighbors(context.Context, func(Neighbor)) error { return ErrPassiveUnsupported }

// IPv6Neighbors is empty off Linux.
func (RealNetwork) IPv6Neighbors() map[string][]netip.Addr { return nil }
