// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"errors"
	"testing"
)

// TestChannelNewAddressNeedsSecret (spec 082, SC-004): an e-mail password and an ntfy token are
// not sent to a new server unless given again; other changes, and removing them, still work.
func TestChannelNewAddressNeedsSecret(t *testing.T) {
	s, _ := newService(t)
	mail, _, err := s.Store.Create(ctx, Channel{Name: "mail", Kind: Email, Host: "smtp.example.com", Port: 587, Security: SecurityStartTLS,
		Username: "ops", From: "epiak@example.com", To: []string{"ops@example.com"}, Enabled: true}, "mail-password")
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := s.Store.Create(ctx, Channel{Name: "phone", Kind: Ntfy, URL: "https://ntfy.example.com", Topic: "alerts", Enabled: true}, "tk_exampletoken")
	if err != nil {
		t.Fatal(err)
	}
	refused := func(what string, c Channel) {
		t.Helper()
		var fe *FieldError
		if _, _, err := s.Store.Update(ctx, c, "", false); !errors.As(err, &fe) || fe.Field != "secret" || fe.Code != "new_address_needs_secret" {
			t.Errorf("%s: %v", what, err)
		}
	}
	m := mail
	m.Host = "smtp.attacker.example"
	refused("e-mail host", m)
	m = mail
	m.Port = 2525
	refused("e-mail port", m)
	n := phone
	n.URL = "https://ntfy.attacker.example"
	refused("ntfy server", n)

	m = mail
	m.To = []string{"oncall@example.com"}
	if mail, _, err = s.Store.Update(ctx, m, "", false); err != nil || !mail.HasSecret {
		t.Fatalf("same server: %+v %v", mail, err)
	}
	m = mail
	m.Host, m.ClearSecret = "smtp2.example.com", true
	if mail, _, err = s.Store.Update(ctx, m, "", false); err != nil || mail.HasSecret {
		t.Errorf("new server, password removed: %+v %v", mail, err)
	}
	n = phone
	n.URL = "https://ntfy2.example.com"
	if phone, _, err = s.Store.Update(ctx, n, "tk_newtoken", false); err != nil || !phone.HasSecret {
		t.Errorf("new server with a new token: %+v %v", phone, err)
	}
}
