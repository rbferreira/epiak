// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rbferreira/epiak/internal/coolify"
)

// FileCoolify is a Coolify instance (spec 012). Its token is never in the file: a placeholder
// keeps the stored one, and a new instance needs the value.
type FileCoolify struct {
	URL            string `yaml:"url"`
	Secret         Secret `yaml:"secret,omitempty"`
	TLSFingerprint string `yaml:"tls_fingerprint,omitempty"`
	TLSCAPEM       string `yaml:"tls_ca_pem,omitempty"`
	IntervalS      int64  `yaml:"interval_s,omitempty"`
	Enabled        *bool  `yaml:"enabled,omitempty"`
}

func coolifyPlaceholder(name string) string { return "coolify/" + name + "/token" }

func fromCoolify(c coolify.InstanceConfig) *FileCoolify {
	fc := &FileCoolify{URL: redactedURL(c.URL), TLSFingerprint: c.TLSFingerprint, TLSCAPEM: c.TLSCAPEM}
	if c.HasSecret {
		fc.Secret = Secret{Placeholder: coolifyPlaceholder(c.Name)}
	}
	if c.IntervalS != 60 {
		fc.IntervalS = c.IntervalS
	}
	if !c.Enabled {
		fc.Enabled = boolPtr(false)
	}
	return fc
}

func (s *Service) currentCoolify(ctx context.Context, f *File) error {
	if s.Coolify == nil {
		return nil
	}
	cs, err := s.Coolify.List(ctx)
	if err != nil {
		return err
	}
	if len(cs) > 0 {
		f.CoolifyInstances = map[string]*FileCoolify{}
	}
	for _, c := range cs {
		f.CoolifyInstances[c.Name] = fromCoolify(c)
	}
	return nil
}

// planCoolify adds, changes and, with removeMissing, removes Coolify instances. Nothing is
// contacted: the reader reports an instance that does not answer, as an incident.
func (s *Service) planCoolify(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.Coolify == nil {
		if len(in.CoolifyInstances) > 0 {
			return fmt.Errorf("%w: this server does not take Coolify instances", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Coolify.List(ctx)
	if err != nil {
		return err
	}
	byName := map[string]coolify.InstanceConfig{}
	for _, c := range stored {
		byName[c.Name] = c
		p.versions["coolify:"+c.Name] = c.Version
	}
	for _, name := range sortedKeys(in.CoolifyInstances) {
		fc := in.CoolifyInstances[name]
		old, exists := byName[name]
		c := coolify.InstanceConfig{Name: name, URL: fc.URL, TLSFingerprint: fc.TLSFingerprint,
			TLSCAPEM: fc.TLSCAPEM, IntervalS: fc.IntervalS, Enabled: fc.Enabled == nil || *fc.Enabled}
		secret := fc.Secret.Value
		if err := coolify.Validate(&c, secret, exists && old.HasSecret); err != nil {
			var fe *coolify.FieldError
			if errors.As(err, &fe) && fe.Code == "secret_required" {
				p.diff.MissingSecrets = append(p.diff.MissingSecrets, coolifyPlaceholder(name))
				continue
			}
			return fmt.Errorf("%w: coolify instance %s: %w", ErrValidation, name, err)
		}
		if exists && secret == "" && !coolify.SameEndpoint(old.URL, c.URL) {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, coolifyPlaceholder(name))
			continue
		}
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "coolify_instance", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Coolify.CreateTx(ctx, tx, c, secret)
			})
			continue
		}
		c.HasSecret = old.HasSecret // the file's placeholder stands for it
		fields := diffAny(cur.CoolifyInstances[name], fromCoolify(c), secret != "")
		if len(fields) == 0 {
			continue
		}
		c.Version = old.Version
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "coolify_instance", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.Coolify.UpdateTx(ctx, tx, c, secret)
		})
	}
	if removeMissing {
		for _, c := range stored {
			if _, ok := in.CoolifyInstances[c.Name]; ok {
				continue
			}
			c := c
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "coolify_instance", Name: c.Name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Coolify.DeleteTx(ctx, tx, c.Name, c.Version)
			})
		}
	}
	return nil
}
