// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"slices"
	"strings"
	"testing"

	"github.com/rbferreira/epiak/internal/coolify"
)

const coolifyToken = "1|abcdefghijklmnopqrstuvwxyz"

// withToken gives the instance whose url line is urlLine the token, as a person writes it in the file.
func withToken(raw []byte, urlLine, token string) []byte {
	lines := strings.Split(string(raw), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == urlLine {
			indent := l[:len(l)-len(strings.TrimLeft(l, " "))]
			lines = slices.Insert(lines, i+1, indent+"secret: "+token)
			break
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func applyFile(t *testing.T, s *Service, raw []byte, removeMissing bool) {
	t.Helper()
	d, err := s.Preview(ctx, raw, removeMissing)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply(ctx, raw, removeMissing, d.Hash); err != nil {
		t.Fatal(err)
	}
}

// Coolify instances travel in the file without their token: a placeholder stands for it, and a
// file that moves an instance to another host asks for the token again (spec 012, FR-002).
func TestCoolifyInstancesRoundTrip(t *testing.T) {
	s := withPackages(t)
	if _, err := s.Coolify.Create(ctx, coolify.InstanceConfig{Name: "lab", URL: "http://192.0.2.30:8000", Enabled: true}, coolifyToken); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	for _, want := range []string{"coolify_instances:", "lab:", "url: http://192.0.2.30:8000", "secret: coolify/lab/token"} {
		if !strings.Contains(out, want) {
			t.Errorf("the file has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, coolifyToken) {
		t.Fatal("the token is in the file")
	}

	// Importing the file as it is changes nothing.
	d, err := s.Preview(ctx, raw, false)
	if err != nil || len(d.MissingSecrets) != 0 || len(d.Added) != 0 || len(d.Changed) != 0 {
		t.Fatalf("the same file: %+v %v", d, err)
	}

	// An interval changes and the placeholder keeps the stored token.
	changed := edit(t, s, func(f *File) { f.CoolifyInstances["lab"].IntervalS = 120 })
	applyFile(t, s, changed, false)
	if c, err := s.Coolify.Resolve(ctx, "lab"); err != nil || c.Secret != coolifyToken || c.IntervalS != 120 {
		t.Fatalf("after the change: %+v %v", c, err)
	}

	// Another host needs the token again, and nothing changes.
	moved := edit(t, s, func(f *File) { f.CoolifyInstances["lab"].URL = "http://192.0.2.31:8000" })
	d, err = s.Preview(ctx, moved, false)
	if err != nil || strings.Join(d.MissingSecrets, ",") != "coolify/lab/token" || len(d.Changed) != 0 {
		t.Fatalf("new host: %+v %v", d, err)
	}

	// A new instance needs its token, and with it is created.
	added := edit(t, s, func(f *File) {
		f.CoolifyInstances["prod"] = &FileCoolify{URL: "https://coolify.example.com"}
	})
	d, err = s.Preview(ctx, added, false)
	if err != nil || strings.Join(d.MissingSecrets, ",") != "coolify/prod/token" {
		t.Fatalf("a new instance without a token: %+v %v", d, err)
	}
	applyFile(t, s, withToken(added, "url: https://coolify.example.com", coolifyToken), false)
	if c, err := s.Coolify.Resolve(ctx, "prod"); err != nil || c.Secret != coolifyToken {
		t.Fatalf("prod: %+v %v", c, err)
	}

	// With removal, an instance missing from the file goes.
	f := edit(t, s, func(f *File) { delete(f.CoolifyInstances, "prod") })
	applyFile(t, s, f, true)
	if cs, _ := s.Coolify.List(ctx); len(cs) != 1 || cs[0].Name != "lab" {
		t.Fatalf("after removal: %+v", cs)
	}
}
