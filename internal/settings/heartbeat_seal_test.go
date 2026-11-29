// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

// TestHeartbeatURLIsSealed (spec 082, E4): the heartbeat address is never stored in clear nor in
// the settings' JSON, which says only that one is set and where; an address an older version
// saved in clear is sealed at the next start and keeps working.
func TestHeartbeatURLIsSealed(t *testing.T) {
	st := newStore(t)
	const addr = "https://hc.example.test/ping/0b5e-secret"
	s, _ := st.Get(ctx)
	s.HeartbeatEnabled, s.HeartbeatURL = true, addr
	got, err := st.Update(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if got.HeartbeatURL != addr || !got.HasHeartbeatURL || got.HeartbeatHost != "https://hc.example.test" {
		t.Fatalf("after update: %q %v %q", got.HeartbeatURL, got.HasHeartbeatURL, got.HeartbeatHost)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "0b5e-secret") || !strings.Contains(string(raw), `"has_heartbeat_url":true`) {
		t.Fatalf("JSON: %s", raw)
	}
	var plain string
	var sealed []byte
	if err := st.db.Read().QueryRowContext(ctx, `SELECT heartbeat_url, heartbeat_url_sealed FROM settings`).Scan(&plain, &sealed); err != nil ||
		plain != "" || len(sealed) == 0 || strings.Contains(string(sealed), "0b5e-secret") {
		t.Fatalf("stored: %q %x %v", plain, sealed, err)
	}

	// What an older version left: the address in clear, nothing sealed.
	err = st.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE settings SET heartbeat_url = 'https://hc.example.test/ping/old-secret', heartbeat_url_sealed = NULL`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := st.Get(ctx); s.HeartbeatURL != "https://hc.example.test/ping/old-secret" {
		t.Fatalf("clear address before sealing: %q", s.HeartbeatURL)
	}
	if err := st.SealHeartbeatURL(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.db.Read().QueryRowContext(ctx, `SELECT heartbeat_url, heartbeat_url_sealed FROM settings`).Scan(&plain, &sealed); err != nil ||
		plain != "" || len(sealed) == 0 {
		t.Fatalf("after sealing: %q %x %v", plain, sealed, err)
	}
	if s, _ := st.Get(ctx); s.HeartbeatURL != "https://hc.example.test/ping/old-secret" {
		t.Fatalf("sealed address: %q", s.HeartbeatURL)
	}
}
