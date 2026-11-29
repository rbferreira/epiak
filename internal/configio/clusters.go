// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/rbferreira/epiak/internal/proxmox"
	"github.com/rbferreira/epiak/internal/secrets"
)

// FileCluster is a Proxmox VE cluster (spec 005, research R13). Its token's secret is never in
// the file: a placeholder keeps the stored one, and a new cluster needs the value.
type FileCluster struct {
	URL            string `yaml:"url"`
	TokenID        string `yaml:"token_id"`
	Secret         Secret `yaml:"secret,omitempty"`
	TLSFingerprint string `yaml:"tls_fingerprint,omitempty"`
	TLSCAPEM       string `yaml:"tls_ca_pem,omitempty"`
	IntervalS      int64  `yaml:"interval_s,omitempty"`
	Enabled        *bool  `yaml:"enabled,omitempty"`
}

func clusterPlaceholder(name string) string { return "proxmox/" + name + "/token" }

func fromCluster(c proxmox.ClusterConfig) *FileCluster {
	fc := &FileCluster{URL: redactedURL(c.URL), TokenID: c.TokenID, TLSFingerprint: c.TLSFingerprint, TLSCAPEM: c.TLSCAPEM}
	if c.HasSecret {
		fc.Secret = Secret{Placeholder: clusterPlaceholder(c.Name)}
	}
	if c.IntervalS != 60 {
		fc.IntervalS = c.IntervalS
	}
	if !c.Enabled {
		fc.Enabled = boolPtr(false)
	}
	return fc
}

func (s *Service) currentClusters(ctx context.Context, f *File) error {
	if s.Proxmox == nil {
		return nil
	}
	cs, err := s.Proxmox.List(ctx)
	if err != nil {
		return err
	}
	if len(cs) > 0 {
		f.ProxmoxClusters = map[string]*FileCluster{}
	}
	for _, c := range cs {
		f.ProxmoxClusters[c.Name] = fromCluster(c)
	}
	return nil
}

// planClusters adds, changes and, with removeMissing, removes clusters. Nothing is contacted: the
// reader reports a cluster that does not answer, as an incident.
func (s *Service) planClusters(ctx context.Context, in, cur *File, p *plan, removeMissing bool) error {
	if s.Proxmox == nil {
		if len(in.ProxmoxClusters) > 0 {
			return fmt.Errorf("%w: this server does not take Proxmox VE clusters", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Proxmox.List(ctx)
	if err != nil {
		return err
	}
	byName := map[string]proxmox.ClusterConfig{}
	for _, c := range stored {
		byName[c.Name] = c
		p.versions["proxmox:"+c.Name] = c.Version
	}
	for _, name := range sortedKeys(in.ProxmoxClusters) {
		fc := in.ProxmoxClusters[name]
		old, exists := byName[name]
		c := proxmox.ClusterConfig{Name: name, URL: fc.URL, TokenID: fc.TokenID, TLSFingerprint: fc.TLSFingerprint,
			TLSCAPEM: fc.TLSCAPEM, IntervalS: fc.IntervalS, Enabled: fc.Enabled == nil || *fc.Enabled}
		secret := fc.Secret.Value
		if err := proxmox.Validate(&c, secret, exists && old.HasSecret); err != nil {
			var fe *proxmox.FieldError
			if errors.As(err, &fe) && fe.Code == "secret_required" {
				p.diff.MissingSecrets = append(p.diff.MissingSecrets, clusterPlaceholder(name))
				continue
			}
			return fmt.Errorf("%w: proxmox cluster %s: %w", ErrValidation, name, err)
		}
		if !exists {
			p.diff.Added = append(p.diff.Added, Change{Kind: "proxmox_cluster", Name: name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Proxmox.CreateTx(ctx, tx, c, secret)
			})
			continue
		}
		if secret == "" && !proxmox.SameEndpoint(old.URL, c.URL) {
			p.diff.MissingSecrets = append(p.diff.MissingSecrets, clusterPlaceholder(name))
			continue
		}
		c.HasSecret = old.HasSecret // the file's placeholder stands for it
		fields := diffAny(cur.ProxmoxClusters[name], fromCluster(c), secret != "")
		if len(fields) == 0 {
			continue
		}
		c.Version = old.Version
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "proxmox_cluster", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			return s.Proxmox.UpdateTx(ctx, tx, c, secret)
		})
	}
	if removeMissing {
		for _, c := range stored {
			if _, ok := in.ProxmoxClusters[c.Name]; ok {
				continue
			}
			c := c
			p.diff.Removed = append(p.diff.Removed, Change{Kind: "proxmox_cluster", Name: c.Name})
			p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
				return s.Proxmox.DeleteTx(ctx, tx, c.Name, c.Version)
			})
		}
	}
	return nil
}

// redactedURL is a stored URL without the credentials one saved before they were refused on write:
// an exported file never carries them (spec 034).
func redactedURL(raw string) string {
	u, _ := secrets.RedactURL(raw)
	return u
}
