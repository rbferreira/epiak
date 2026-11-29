// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/i18n"
	"github.com/rbferreira/epiak/locales"
)

func TestValidLabelKey(t *testing.T) {
	for key, want := range map[string]string{
		"projeto":     "",
		"_private":    "",
		"Env2":        "",
		"my-key":      "invalid_label_name", // a dash is not allowed
		"2fast":       "invalid_label_name", // no digit first
		"__name__":    "invalid_label_name", // __ is Prometheus's
		"with space":  "invalid_label_name",
		"":            "invalid_label_name",
		"host":        "reserved_label",
		"maintenance": "reserved_label",
	} {
		if got := ValidLabelKey(key); got != want {
			t.Errorf("%q: got %q, want %q", key, got, want)
		}
	}
}

// The message a person reads states the rule, in both languages: that was the complaint.
func TestLabelMessagesStateTheRule(t *testing.T) {
	cat, err := i18n.Load(locales.FS)
	if err != nil {
		t.Fatal(err)
	}
	for lang, words := range map[string][]string{"en": {"letters, digits and _", "key=value", "__"}, "pt-BR": {"letras, dígitos e _", "chave=valor", "__"}} {
		msg := cat.Message(lang, "invalid_label_name", map[string]any{"name": "my-key"})
		for _, w := range words {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %q does not say %q", lang, msg, w)
			}
		}
		if !strings.Contains(msg, "my-key") {
			t.Errorf("%s: %q does not name the key", lang, msg)
		}
	}
}

func TestHostRefusesABadLabelKeyWithTheRule(t *testing.T) {
	s := newStore(t)
	_, err := s.CreateHost(ctx, Host{Name: "a", Address: "192.0.2.1", Labels: map[string]string{"my-key": "x"}}, false)
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "labels" || fe.Code != "invalid_label_name" || fe.Params["name"] != "my-key" {
		t.Errorf("got %v", err)
	}
}

func TestLabelColorAcceptsHex(t *testing.T) {
	for color, ok := range map[string]bool{"": true, "violet": true, "#1a2B3c": true, "#12345": false, "#12345g": false, "red": false, "1a2b3c": false} {
		err := ValidateLabelColor(LabelColor{Key: "env", Value: "prod", Color: color})
		if (err == nil) != ok {
			t.Errorf("color %q: err %v, want ok=%v", color, err, ok)
		}
	}
}

func TestLabelColorsAndPairs(t *testing.T) {
	s := newStore(t)
	for name, labels := range map[string]map[string]string{
		"a": {"env": "prod", "projeto": "shop"},
		"b": {"env": "prod"},
		"c": {"env": "dev"},
	} {
		if _, err := s.CreateHost(ctx, Host{Name: name, Address: "192.0.2.1", Labels: labels}, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []LabelColor{{"env", "prod", "violet"}, {"env", "gone", "teal"}} {
		if err := s.SetLabelColor(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	// A second colour for the same pair replaces the first.
	if err := s.SetLabelColor(ctx, LabelColor{"env", "prod", "blue"}); err != nil {
		t.Fatal(err)
	}
	pairs, err := s.LabelPairs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range pairs {
		got = append(got, p.Key+"="+p.Value+" "+p.Color+" "+string(rune('0'+p.Count)))
	}
	want := "env=dev  1|env=gone teal 0|env=prod blue 2|projeto=shop  1"
	if strings.Join(got, "|") != want {
		t.Errorf("got  %q\nwant %q", strings.Join(got, "|"), want)
	}
	// An empty colour clears it.
	if err := s.SetLabelColor(ctx, LabelColor{"env", "gone", ""}); err != nil {
		t.Fatal(err)
	}
	if cs, _ := s.LabelColors(ctx); len(cs) != 1 || cs[0].Value != "prod" {
		t.Errorf("colours %+v", cs)
	}
}

func TestLabelColorIsValidated(t *testing.T) {
	s := newStore(t)
	for name, tc := range map[string]struct {
		c     LabelColor
		field string
		code  string
	}{
		"key":      {LabelColor{"my-key", "x", "blue"}, "key", "invalid_label_name"},
		"reserved": {LabelColor{"host", "x", "blue"}, "key", "reserved_label"},
		"empty":    {LabelColor{"env", "", "blue"}, "value", "invalid_label_value"},
		"long":     {LabelColor{"env", strings.Repeat("x", 257), "blue"}, "value", "invalid_label_value"},
		"colour":   {LabelColor{"env", "x", "red"}, "color", "invalid_label_color"},
	} {
		err := s.SetLabelColor(ctx, tc.c)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field || fe.Code != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A host says what it runs on: the node of the Proxmox VE reader, else the Coolify server.
func TestHostRunsOn(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"node", "server", "vm", "app", "both", "free"} {
		mustHost(t, s, n)
	}
	err := s.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET
			proxmox_parent = CASE name WHEN 'vm' THEN 'node' WHEN 'both' THEN 'node' END,
			coolify_parent = CASE name WHEN 'app' THEN 'server' WHEN 'both' THEN 'server' END`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"vm": "node", "app": "server", "both": "node", "free": "", "node": ""}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if w, ok := want[h.Name]; ok && h.RunsOn != w {
			t.Errorf("%s runs on %q, want %q", h.Name, h.RunsOn, w)
		}
	}
	one, err := s.GetHost(ctx, "app")
	if err != nil || one.RunsOn != "server" {
		t.Errorf("get: %+v %v", one, err)
	}
}
