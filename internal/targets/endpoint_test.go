// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package targets

import (
	"errors"
	"testing"
)

// TestTargetNewAddressNeedsSecret (spec 082, SC-004): a target's stored secret is not sent to a
// new endpoint unless it is given again.
func TestTargetNewAddressNeedsSecret(t *testing.T) {
	s, _ := newStore(t)
	in := valid()
	in.Auth = Auth{Kind: "bearer"}
	tg, err := s.Create(ctx, in, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	moved := tg
	moved.URL = "https://attacker.example/metrics"
	var fe *FieldError
	if _, err := s.Update(ctx, moved, ""); !errors.As(err, &fe) || fe.Field != "auth.secret" || fe.Code != "new_address_needs_secret" {
		t.Fatalf("new endpoint without the secret: %v", err)
	}
	samePlace := tg
	samePlace.URL = "http://192.0.2.10:9100/other?x=1"
	if tg, err = s.Update(ctx, samePlace, ""); err != nil || !tg.Auth.HasSecret {
		t.Fatalf("same endpoint: %+v %v", tg, err)
	}
	moved = tg
	moved.URL = "https://exporter.example.com/metrics"
	if tg, err = s.Update(ctx, moved, "n3w"); err != nil || !tg.Auth.HasSecret {
		t.Fatalf("new endpoint with a new secret: %+v %v", tg, err)
	}
	moved = tg
	moved.URL, moved.Auth = "https://third.example.com/metrics", Auth{Kind: "none"}
	if _, err := s.Update(ctx, moved, ""); err != nil {
		t.Errorf("new endpoint without authentication: %v", err)
	}
}
