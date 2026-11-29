// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command badobjects is a test fixture: a plugin whose discover answer breaks the contract in
// several ways at once.
package main

import "github.com/rbferreira/epiak/pluginkit"

func init() {
	pluginkit.Register(pluginkit.Plugin{
		Describe: func() pluginkit.Description {
			return pluginkit.Description{Name: "badobjects", Version: "1", Title: "Bad objects"}
		},
		Discover: func(pluginkit.Settings) ([]pluginkit.Object, error) {
			return []pluginkit.Object{
				{ID: "a", Kind: "vm", Name: "a", State: pluginkit.StateUp},
				{ID: "b", Kind: pluginkit.KindGuest, Name: "b", State: "running", Parent: "nowhere"},
				{ID: "b", Kind: pluginkit.KindNode, Name: "", State: pluginkit.StateUp},
			}, nil
		},
	})
}

func main() {}
