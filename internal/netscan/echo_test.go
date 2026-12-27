// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package netscan

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// A canceled ping ends then, not at its deadline: Epiak's stop waits for the pings in flight.
func TestEchoEndsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := Echo(ctx, net.IPv4(192, 0, 2, 1)) // TEST-NET-1 (RFC 5737): nobody answers
	took := time.Since(start)
	var send *SendError
	if errors.Is(err, ErrNotAllowed) || errors.As(err, &send) {
		t.Skipf("this machine cannot send the echo: %v", err)
	}
	if err == nil {
		t.Skip("something on this network answers for 192.0.2.1")
	}
	if took > 5*time.Second {
		t.Errorf("a ping canceled after 100 ms ended after %v", took)
	}
}
