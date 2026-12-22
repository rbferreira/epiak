// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command pages is a test fixture: a plugin that reads 40 pages of 2 MiB, as one that pages through
// a big API does. Its memory must not grow with the pages it has already read.
package main

import "github.com/rbferreira/epiak/pluginkit"

func init() {
	pluginkit.Register(pluginkit.Plugin{
		Describe: func() pluginkit.Description {
			return pluginkit.Description{Name: "pages", Version: "1", Title: "Pages",
				Settings: []pluginkit.Setting{{Key: "url", Type: "url", Label: "URL", Required: true}},
				Hosts:    []string{"url"}}
		},
		Discover: func(s pluginkit.Settings) ([]pluginkit.Object, error) {
			for i := 0; i < 40; i++ {
				resp, err := pluginkit.Get(s.String("url"), nil)
				if err != nil {
					return nil, err
				}
				if len(resp.Body) != 2<<20 {
					return nil, pluginkit.Errorf("short_page", "page %d has %d bytes", i, len(resp.Body))
				}
			}
			return []pluginkit.Object{{ID: "a", Kind: pluginkit.KindNode, Name: "a", State: pluginkit.StateUp}}, nil
		},
	})
}

func main() {}
