// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"errors"
	"testing"
)

// TestCheckNewAddressNeedsSecret (spec 082, SC-004): moving an HTTP check with stored
// credentials to another endpoint without giving them again is refused, so the probe never
// sends them there; a new path keeps them, and a new secret or no authentication is accepted.
func TestCheckNewAddressNeedsSecret(t *testing.T) {
	s := newStore(t)
	mustHost(t, s, "web1")
	c, err := s.CreateCheck(ctx, Check{Host: "web1", Name: "site", Type: TypeHTTP, Enabled: true,
		Params: Params{URL: "https://web1.example.com/health", AuthKind: "basic", AuthUsername: "ops"}}, "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"https://attacker.example/", "http://web1.example.com/health", "https://web1.example.com:8443/health"} {
		moved := c
		moved.Params.URL = to
		var fe *FieldError
		if _, err := s.UpdateCheck(ctx, moved, ""); !errors.As(err, &fe) || fe.Field != "secret" || fe.Code != "new_address_needs_secret" {
			t.Errorf("%s without the secret: %v", to, err)
		}
	}
	samePlace := c
	samePlace.Params.URL = "https://WEB1.example.com/ready?full=1"
	if c, err = s.UpdateCheck(ctx, samePlace, ""); err != nil || !c.HasSecret {
		t.Fatalf("same endpoint: %+v %v", c, err)
	}
	c.Params.URL = "https://other.example.com/"
	if c, err = s.UpdateCheck(ctx, c, "n3w-secret"); err != nil || !c.HasSecret {
		t.Fatalf("new endpoint with a new secret: %+v %v", c, err)
	}
	en, _ := s.Enabled(ctx)
	for _, r := range en {
		if r.ID == c.ID && r.Secret != "n3w-secret" {
			t.Errorf("secret after the move: %q", r.Secret)
		}
	}
	c.Params.URL, c.Params.AuthKind = "https://third.example.com/", "none"
	if c, err = s.UpdateCheck(ctx, c, ""); err != nil || c.HasSecret {
		t.Errorf("new endpoint without authentication: %+v %v", c, err)
	}
}
