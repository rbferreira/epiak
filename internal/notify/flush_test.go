// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rbferreira/epiak/internal/db"
	"github.com/rbferreira/epiak/internal/incident"
)

// Flush does not wait for a delivery that is backing off beyond its deadline, and leaves when its
// context ends.
func TestFlushIgnoresBackedOffDeliveriesAndHonoursTheContext(t *testing.T) {
	s, _ := newService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if _, _, err := s.Store.Create(ctx, Channel{Name: "hook", Kind: Webhook, URL: srv.URL, Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, incident.EventOpened, snapshot("pve1", 0))
	returns := func(c context.Context) bool {
		done := make(chan struct{})
		go func() { s.Flush(c, 10*time.Second); close(done) }()
		select {
		case <-done:
			return true
		case <-time.After(2 * time.Second):
			return false
		}
	}
	setNext := func(at time.Time) {
		if err := s.DB.Write(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE deliveries SET next_at = ?`, db.FormatTime(at))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	setNext(s.Clock.Now().Add(time.Hour)) // backing off past the 10 s deadline
	if !returns(ctx) {
		t.Error("Flush waited for a delivery that cannot be sent before its deadline")
	}
	setNext(s.Clock.Now()) // due
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if !returns(gone) {
		t.Error("Flush ignored its cancelled context")
	}
}
