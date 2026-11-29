// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command my-epiak-plugin is the template of an Epiak discovery plugin. Copy this directory, rename
// the module in go.mod, and change the three things marked TODO. Read AGENTS.md first.
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o my-plugin.wasm .
package main

import (
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

func init() {
	// Test is optional: delete it and Epiak's Test button runs Discover instead.
	pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover})
}

// main stays empty: the module is a reactor, and Epiak calls the exports the kit registered.
func main() {}

// TODO 1: say what the plugin is and what it needs.
func describe() pluginkit.Description {
	return pluginkit.Description{
		Name:    "my-plugin", // lower-case letters, digits, '.', '_' or '-'
		Version: "0.1.0",
		Title:   "My plugin",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "Address", Required: true},
			{Key: "token", Type: pluginkit.TypeSecret, Label: "API token", Required: false},
		},
		// The url settings whose host the plugin reaches. Epiak lets it call these and no others.
		Hosts: []string{"url"},
	}
}

// TODO 2: check that the settings work (reach the source, accept the credentials). Return an
// *pluginkit.Error with a short code, such as "unauthorized", for a failure a person can fix.
func test(s pluginkit.Settings) error {
	_, err := list(s)
	return err
}

// TODO 3: read the source and return what is there, as objects.
func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	things, err := list(s)
	if err != nil {
		return nil, err
	}
	out := make([]pluginkit.Object, 0, len(things))
	for _, th := range things {
		state := pluginkit.StateDown
		if th.Up {
			state = pluginkit.StateUp
		}
		out = append(out, pluginkit.Object{ID: th.ID, Kind: pluginkit.KindNode, Name: th.Name, State: state})
	}
	return out, nil
}

type thing struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Up   bool   `json:"up"`
}

// list reads GET <url>/things, a JSON array, through Epiak (the only way out of the sandbox).
func list(s pluginkit.Settings) ([]thing, error) {
	headers := map[string]string{}
	if tok := s.String("token"); tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	var things []thing
	if err := pluginkit.GetJSON(strings.TrimRight(s.String("url"), "/")+"/things", headers, &things); err != nil {
		return nil, err
	}
	return things, nil
}
