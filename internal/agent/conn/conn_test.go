// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package conn

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// leaveClient is a Client that talks to srv without the mutual TLS of a real one.
func leaveClient(srv *httptest.Server) *Client {
	c := &Client{cfg: Config{Version: "0.9.0", Arch: "amd64"}, base: srv.URL}
	c.tr.Store(srv.Client().Transport.(*http.Transport))
	return c
}

func TestLeaveSendsOneHeartbeatWithTheKind(t *testing.T) {
	var got []agentproto.Heartbeat
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		var hb agentproto.Heartbeat
		if err := json.Unmarshal(raw, &hb); err != nil {
			t.Errorf("body: %v", err)
		}
		got = append(got, hb)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	before := time.Now()
	if err := leaveClient(srv).Leave(t.Context(), agentproto.LeaveReboot); err != nil {
		t.Fatal(err)
	}
	if path != agentproto.PathHeartbeat || len(got) != 1 {
		t.Fatalf("sent %d to %q, want one to %q", len(got), path, agentproto.PathHeartbeat)
	}
	hb := got[0]
	if hb.Leaving == nil || hb.Leaving.Kind != agentproto.LeaveReboot || hb.Version != "0.9.0" || hb.Time.Before(before.Add(-time.Second)) {
		t.Errorf("heartbeat = %+v", hb)
	}
}

func TestLeaveReportsARefusalAndAnUnreachableServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	c := leaveClient(srv)
	if err := c.Leave(t.Context(), agentproto.LeavePoweroff); !errors.Is(err, ErrUnavailable) {
		t.Errorf("refused: err = %v, want ErrUnavailable", err)
	}
	srv.Close()
	if err := c.Leave(t.Context(), agentproto.LeavePoweroff); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unreachable: err = %v, want ErrUnavailable", err)
	}
}

// A refused agent is told what to update: itself when it is older than the server, the server
// when it is the newer one (a server rolled back after a bad release).
func TestVersionRefusalSaysWhatToUpdate(t *testing.T) {
	for _, tc := range []struct{ server, agent, want, not string }{
		{"0.9.0", "0.7.0", "update the agent", "update the server"},
		{"0.7.0", "0.9.0", "update the server", "update the agent"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(agentproto.Hello{Type: agentproto.TypeHello, ServerVersion: tc.server})
		}))
		c := leaveClient(srv)
		c.cfg.Version = tc.agent
		err := c.stream(t.Context(), nil)
		srv.Close()
		if !errors.Is(err, errVersionRefused) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), tc.not) {
			t.Errorf("server %s, agent %s: %v", tc.server, tc.agent, err)
		}
	}
}

// The connection to the server carries HTTP/2's health check: a stream over a path that drops
// packets without a reset ends within a minute, not when TCP gives up its retries.
func TestTransportChecksASilentConnection(t *testing.T) {
	dir := t.TempDir()
	key, cert := issue(t, 1)
	if err := saveIdentity(dir, key, cert); err != nil {
		t.Fatal(err)
	}
	c, err := Open(Config{ServerURL: "https://192.0.2.1:8443", StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	h2 := c.tr.Load().HTTP2
	if h2 == nil || h2.SendPingTimeout <= 0 || h2.SendPingTimeout+max(h2.PingTimeout, 15*time.Second) > time.Minute {
		t.Errorf("health check %+v: a dead connection is not closed within a minute", h2)
	}
}
