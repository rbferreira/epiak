// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package configio

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/rbferreira/epiak/internal/plugin"
)

// FilePlugin is the configuration of an installed plugin (spec 067): its settings, its limits, the
// hosts approved and whether it runs. The module itself stays in the data directory and is not in
// the file; a secret is a placeholder, as everywhere. A plugin must be installed (uploaded, or
// placed in the plugins folder) before a file can configure it.
type FilePlugin struct {
	Settings               map[string]any    `yaml:"settings,omitempty"`
	Secrets                map[string]Secret `yaml:"secrets,omitempty"`
	ApprovedHosts          []string          `yaml:"approved_hosts,omitempty"`
	MemoryMiB              int               `yaml:"memory_mib,omitempty"`
	TimeoutS               int               `yaml:"timeout_s,omitempty"`
	IntervalS              int               `yaml:"interval_s,omitempty"`
	HTTPCapMiB             int               `yaml:"http_cap_mib,omitempty"`
	Active                 *bool             `yaml:"active,omitempty"`
	AcknowledgedUnofficial *bool             `yaml:"acknowledged_unofficial,omitempty"`
}

func pluginPlaceholder(name, key string) string { return "plugins/" + name + "/" + key }

func fromPlugin(c plugin.Config) *FilePlugin {
	fp := &FilePlugin{Settings: map[string]any{}, ApprovedHosts: slices.Clone(c.ApprovedHosts)}
	for k, v := range c.Settings {
		fp.Settings[k] = v
	}
	if len(c.SecretsSet) > 0 {
		fp.Secrets = map[string]Secret{}
		for _, k := range c.SecretsSet {
			fp.Secrets[k] = Secret{Placeholder: pluginPlaceholder(c.Name, k)}
		}
	}
	d := plugin.DefaultLimits()
	if c.Limits.MemoryMiB != d.MemoryMiB {
		fp.MemoryMiB = c.Limits.MemoryMiB
	}
	if c.Limits.TimeoutS != d.TimeoutS {
		fp.TimeoutS = c.Limits.TimeoutS
	}
	if c.Limits.IntervalS != d.IntervalS {
		fp.IntervalS = c.Limits.IntervalS
	}
	if c.Limits.HTTPCapMiB != d.HTTPCapMiB {
		fp.HTTPCapMiB = c.Limits.HTTPCapMiB
	}
	if c.Active {
		fp.Active = boolPtr(true)
	}
	if c.Acknowledged {
		fp.AcknowledgedUnofficial = boolPtr(true)
	}
	return fp
}

func (s *Service) currentPlugins(ctx context.Context, f *File) error {
	if s.Plugins == nil {
		return nil
	}
	cs, err := s.Plugins.List(ctx)
	if err != nil {
		return err
	}
	if len(cs) > 0 {
		f.Plugins = map[string]*FilePlugin{}
	}
	for _, c := range cs {
		f.Plugins[c.Name] = fromPlugin(c)
	}
	return nil
}

// planPlugins changes the configuration of installed plugins. It never installs or removes a
// module: those stay with Settings › Plugins, so a file cannot put code on the server.
func (s *Service) planPlugins(ctx context.Context, in, cur *File, p *plan) error {
	if s.Plugins == nil {
		if len(in.Plugins) > 0 {
			return fmt.Errorf("%w: this server does not take plugins", ErrBadFile)
		}
		return nil
	}
	stored, err := s.Plugins.List(ctx)
	if err != nil {
		return err
	}
	byName := map[string]plugin.Config{}
	for _, c := range stored {
		byName[c.Name] = c
		p.versions["plugin:"+c.Name] = c.Version
	}
	for _, name := range sortedKeys(in.Plugins) {
		fp := in.Plugins[name]
		old, ok := byName[name]
		if !ok {
			return fmt.Errorf("%w: plugin %s is not installed: upload its module, or place it in the plugins folder of the data directory, first", ErrValidation, name)
		}
		c := old
		c.Settings = map[string]any{}
		for k, v := range fp.Settings {
			c.Settings[k] = v
		}
		c.ApprovedHosts = slices.Clone(fp.ApprovedHosts)
		d := plugin.DefaultLimits()
		pick := func(v, def int) int {
			if v == 0 {
				return def
			}
			return v
		}
		c.Limits = plugin.Limits{MemoryMiB: pick(fp.MemoryMiB, d.MemoryMiB), TimeoutS: pick(fp.TimeoutS, d.TimeoutS),
			IntervalS: pick(fp.IntervalS, d.IntervalS), HTTPCapMiB: pick(fp.HTTPCapMiB, d.HTTPCapMiB)}
		c.Active = fp.Active != nil && *fp.Active
		c.Acknowledged = fp.AcknowledgedUnofficial != nil && *fp.AcknowledgedUnofficial
		newSecrets := map[string]string{}
		for _, key := range sortedKeys(fp.Secrets) {
			sec := fp.Secrets[key]
			switch {
			case sec.Value != "":
				newSecrets[key] = sec.Value
			case !slices.Contains(old.SecretsSet, key):
				p.diff.MissingSecrets = append(p.diff.MissingSecrets, pluginPlaceholder(name, key))
			}
		}
		check := c
		check.Describe = old.Describe
		check.SecretsSet = slices.Clone(old.SecretsSet)
		for k := range newSecrets {
			if !slices.Contains(check.SecretsSet, k) {
				check.SecretsSet = append(check.SecretsSet, k)
			}
		}
		if err := check.Validate(newSecrets); err != nil {
			return fmt.Errorf("%w: plugin %s: %w", ErrValidation, name, err)
		}
		if c.Active {
			if code, _ := check.ActivationProblem(); code != "" {
				return fmt.Errorf("%w: plugin %s cannot run: %s", ErrValidation, name, code)
			}
		}
		c.Settings = check.Settings
		c.ApprovedHosts = check.ApprovedHosts
		fields := diffAny(cur.Plugins[name], fromPlugin(withSecretsOf(c, old)), len(newSecrets) > 0)
		if len(fields) == 0 {
			continue
		}
		c.Version = old.Version
		p.diff.Changed = append(p.diff.Changed, Change{Kind: "plugin", Name: name, Fields: fields})
		p.ops = append(p.ops, func(ctx context.Context, tx *sql.Tx, _ map[string]int64) error {
			err := s.Plugins.UpdateTx(ctx, tx, c, newSecrets)
			if errors.Is(err, plugin.ErrNotFound) {
				return fmt.Errorf("%w: plugin %s is not installed", ErrValidation, name)
			}
			return err
		})
	}
	return nil
}

// withSecretsOf gives c the secrets old has, so that a file's placeholders compare equal.
func withSecretsOf(c, old plugin.Config) plugin.Config {
	c.SecretsSet = old.SecretsSet
	return c
}
