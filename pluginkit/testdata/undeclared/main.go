// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command undeclared is a test fixture: a plugin that reaches a host it did not declare, and
// swallows the refusal.
package main

import "github.com/rbferreira/epiak/pluginkit"

func init() {
	pluginkit.Register(pluginkit.Plugin{
		Describe: func() pluginkit.Description {
			return pluginkit.Description{Name: "undeclared", Version: "1", Title: "Undeclared host",
				Settings: []pluginkit.Setting{{Key: "other", Type: pluginkit.TypeString, Label: "Other"}}}
		},
		Discover: func(s pluginkit.Settings) ([]pluginkit.Object, error) {
			_, err := pluginkit.Get(s.String("other"), nil)
			if err != nil {
				return nil, err
			}
			return nil, nil
		},
	})
}

func main() {}
