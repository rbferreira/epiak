// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command coolify is the official Coolify plugin (spec 071, ADR-0017): it reads an instance through
// its API with a read token and returns the servers Coolify deploys to as nodes, and the
// applications, services and standalone databases on them, with the ids, parents and states the
// built-in reader of spec 012 derives.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o coolify.wasm
//
// It only sends GET requests. It is also a worked example of an answer that carries secrets the
// plugin must never keep: /api/v1/resources holds git passwords, database passwords and webhook
// secrets when the token may see them, so the plugin decodes only the fields it uses.
package main

import (
	"github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover})
}

func main() {}

func describe() pluginkit.Description {
	return pluginkit.Description{
		Name:    "coolify",
		Version: "0.1.0",
		Title:   "Coolify",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "Address of Coolify (https://coolify.example.com or http://192.0.2.10:8000)", Required: true},
			{Key: "token", Type: pluginkit.TypeSecret, Label: "API token (permission: read)", Required: true},
			{Key: "fingerprint", Type: pluginkit.TypeFingerprint, Label: "Certificate fingerprint (SHA-256), for a certificate the system does not trust", Required: false},
		},
		// The instance is the only host this plugin reaches.
		Hosts: []string{"url"},
	}
}

// test does what the built-in reader's first contact does: the instance answers and the token is
// accepted for reading.
func test(s pluginkit.Settings) error {
	c, err := newClient(s)
	if err != nil {
		return err
	}
	v, err := c.check()
	if err != nil {
		return err
	}
	pluginkit.Infof("Coolify %s", v)
	return nil
}

func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	c, err := newClient(s)
	if err != nil {
		return nil, err
	}
	return c.discover()
}
