// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package conn

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/agentproto"
)

// leaveClient is a Client that talks to srv without the mutual TLS of a real one.
func leaveClient(srv *httptest.Server) *Client {
	return &Client{cfg: Config{Version: "0.9.0", Arch: "amd64"}, base: srv.URL, http: srv.Client()}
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
