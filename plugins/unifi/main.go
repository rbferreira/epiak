// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command unifi is the official UniFi plugin (spec 074, ADR-0017): it reads a UniFi OS console
// (Cloud Gateway, Dream Machine, Cloud Key) with an API key and returns its access points, switches
// and gateways as Epiak devices, each depending on its uplink, with their measures (ports, radios,
// WANs, CPU and memory) in the Prometheus exposition format. Clients are returned only when the
// administrator asks for them.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o unifi.wasm
//
// It only sends GET requests.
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
		Name:    "unifi",
		Version: "0.1.0",
		Title:   "UniFi",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "Address of the console (https://192.0.2.1)", Required: true},
			{Key: "api_key", Type: pluginkit.TypeSecret, Label: "API key (a View Only administrator's is enough)", Required: true},
			{Key: "site", Type: pluginkit.TypeString, Label: "Site (default)", Required: false},
			{Key: "fingerprint", Type: pluginkit.TypeFingerprint, Label: "Certificate fingerprint (SHA-256)", Required: false},
			{Key: "clients", Type: pluginkit.TypeBool, Label: "Also report clients as hosts", Required: false},
		},
		// The console is the only host this plugin reaches.
		Hosts: []string{"url"},
	}
}

// test checks that the console answers as UniFi OS, takes the key and knows the site, and says
// when the key's administrator could change the network.
func test(s pluginkit.Settings) error {
	c, err := newClient(s)
	if err != nil {
		return err
	}
	a, err := c.self()
	if err != nil {
		return err
	}
	n, err := c.devices()
	if err != nil {
		return err
	}
	pluginkit.Infof("site %s: %d network devices", c.site, len(n))
	if a.canWrite() {
		pluginkit.Infof("this key can change the network: a View Only administrator's key is enough")
	}
	return nil
}

func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	c, err := newClient(s)
	if err != nil {
		return nil, err
	}
	return c.discover()
}
