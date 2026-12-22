// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/notify"
)

// TestMoreChannelsRoundTrip (spec 037): email, ntfy, Discord and Slack channels export every field
// but their secrets, which become placeholders; an import into a fresh installation asks for them,
// and a re-import of a changed file keeps the secret of a channel that exists.
func TestMoreChannelsRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	secrets := map[string]string{
		"mail":  "smtp-password-sentinel",
		"phone": "ntfy-token-sentinel",
		"guild": "https://discord.example.com/api/webhooks/1/discord-sentinel",
		"team":  "https://hooks.example.com/services/slack-sentinel",
	}
	for _, c := range []notify.Channel{
		{Name: "mail", Kind: notify.Email, Host: "smtp.example.com", Port: 465, Security: notify.SecurityTLS, Username: "epiak",
			From: "epiak@example.com", To: []string{"ops@example.com", "oncall@example.com"}, Language: "pt-BR", Enabled: true},
		{Name: "phone", Kind: notify.Ntfy, URL: "https://ntfy.example.com", Topic: "epiak-alerts", Enabled: true},
		{Name: "guild", Kind: notify.Discord, Enabled: true},
		{Name: "team", Kind: notify.Slack, Enabled: false},
	} {
		if _, _, err := s.Channels.Create(ctx, c, secrets[c.Name]); err != nil {
			t.Fatal(err)
		}
	}
	// An ntfy channel with no token has no placeholder to ask for.
	if _, _, err := s.Channels.Create(ctx, notify.Channel{Name: "open", Kind: notify.Ntfy, Topic: "public-alerts", Enabled: true}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"kind: email", "host: smtp.example.com", "port: 465", "security: tls", "username: epiak", "from: epiak@example.com",
		"- ops@example.com", "- oncall@example.com", "kind: ntfy", "url: https://ntfy.example.com", "topic: epiak-alerts", "kind: discord", "kind: slack",
		"secret: channels/mail/token", "secret: channels/phone/token", "secret: channels/guild/token", "secret: channels/team/token"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "channels/open/token") {
		t.Errorf("a channel with no secret has a placeholder:\n%s", out)
	}
	for _, secret := range secrets {
		if strings.Contains(out, secret) || strings.Contains(out, strings.TrimPrefix(secret, "https://")) {
			t.Errorf("the export holds a secret: %q", secret)
		}
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}

	// A fresh installation asks for the four secrets, and not for the fifth channel's.
	fresh := newMonitoringService(t)
	d, err := fresh.Preview(ctx, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"channels/guild/token", "channels/mail/token", "channels/phone/token", "channels/team/token"}
	if got := slices.Clone(d.MissingSecrets); !slices.Equal(got, want) {
		t.Fatalf("missing secrets: %v, want %v", got, want)
	}
	filled := out
	for name, secret := range secrets {
		filled = regexp.MustCompile(`secret:\n\s+secret: channels/`+name+`/token`).ReplaceAllString(filled, "secret: "+secret)
	}
	d, err = fresh.Preview(ctx, []byte(filled), false)
	if err != nil || len(d.MissingSecrets) != 0 {
		t.Fatalf("with secrets: %+v %v", d, err)
	}
	if _, err := fresh.Apply(ctx, []byte(filled), false, d.Hash); err != nil {
		t.Fatal(err)
	}
	for name, secret := range secrets {
		c, err := fresh.Channels.GetByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		r, err := fresh.Channels.Resolve(ctx, c.ID)
		if err != nil || r.Secret != secret || !c.HasSecret {
			t.Errorf("%s: secret %q, %v", name, r.Secret, err)
		}
	}
	mail, _ := fresh.Channels.GetByName(ctx, "mail")
	if mail.Host != "smtp.example.com" || mail.Port != 465 || mail.Security != notify.SecurityTLS || mail.Username != "epiak" ||
		mail.From != "epiak@example.com" || strings.Join(mail.To, ",") != "ops@example.com,oncall@example.com" || mail.Language != "pt-BR" {
		t.Errorf("email after import: %+v", mail)
	}
	if team, _ := fresh.Channels.GetByName(ctx, "team"); team.Enabled {
		t.Errorf("the disabled channel came back enabled")
	}
	again, _ := fresh.Export(ctx)
	if d, err := fresh.Preview(ctx, again, true); err != nil || !empty(d) {
		t.Errorf("after import, a second round trip: %+v %v", d, err)
	}

	// Changing a file's recipients, with no secret in it, changes them and keeps the password.
	changed := strings.Replace(out, "- ops@example.com", "- sre@example.com", 1)
	d, err = s.Preview(ctx, []byte(changed), true)
	if err != nil || len(d.Changed) != 1 || d.Changed[0].Name != "mail" || !slices.Contains(d.Changed[0].Fields, "to") {
		t.Fatalf("preview of a changed recipient: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, []byte(changed), true, d.Hash); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Channels.GetByName(ctx, "mail")
	r, _ := s.Channels.Resolve(ctx, c.ID)
	if c.To[0] != "sre@example.com" || r.Secret != secrets["mail"] {
		t.Errorf("after the change: %v, secret %q", c.To, r.Secret)
	}
}

// Spec 080: a channel's quiet hours are in the file, and a file exported and imported again is no
// change; a changed block is a change of that channel.
func TestQuietHoursRoundTrip(t *testing.T) {
	s := newMonitoringService(t)
	if _, _, err := s.Channels.Create(ctx, notify.Channel{Name: "night", Kind: notify.Webhook, URL: "https://hooks.example.com/x", Enabled: true,
		QuietHours: &notify.Quiet{From: "23:00", To: "07:00", Days: []int{5, 6}, AlwaysFrom: "high"}}, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"quiet_hours:", "23:00", "07:00", "always_from: high"} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
	if d, err := s.Preview(ctx, raw, true); err != nil || !empty(d) {
		t.Fatalf("round trip: %+v %v", d, err)
	}
	changed := strings.Replace(out, "always_from: high", "always_from: critical", 1)
	d, err := s.Preview(ctx, []byte(changed), true)
	if err != nil || len(d.Changed) != 1 || !slices.Contains(d.Changed[0].Fields, "quiet_hours") {
		t.Fatalf("a changed line: %+v %v", d, err)
	}
	if _, err := s.Apply(ctx, []byte(changed), true, d.Hash); err != nil {
		t.Fatal(err)
	}
	c, err := s.Channels.GetByName(ctx, "night")
	if err != nil || c.QuietHours == nil || c.QuietHours.AlwaysFrom != "critical" {
		t.Errorf("applied: %+v %v", c.QuietHours, err)
	}
}
