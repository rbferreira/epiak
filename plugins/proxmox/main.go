// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command proxmox is the official Proxmox VE plugin (spec 071, ADR-0017): it reads a cluster through
// its API with a read-only token and returns its nodes, virtual machines and containers as Epiak
// objects, with the ids, parents, addresses and states the built-in reader of spec 005 derives.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o proxmox.wasm
//
// It only sends GET requests. It is also a worked example of a source with a slow part (the
// configuration and the addresses of each guest, one request each) and of a certificate pinned by
// fingerprint, which Epiak does for every plugin that has a fingerprint setting.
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
		Name:    "proxmox",
		Version: "0.1.0",
		Title:   "Proxmox VE",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "Address of the cluster (https://192.0.2.10:8006)", Required: true},
			{Key: "token_id", Type: pluginkit.TypeString, Label: "API token ID (user@realm!name)", Required: true},
			{Key: "secret", Type: pluginkit.TypeSecret, Label: "API token secret", Required: true},
			{Key: "fingerprint", Type: pluginkit.TypeFingerprint, Label: "Certificate fingerprint (SHA-256)", Required: false},
		},
		// The cluster is the only host this plugin reaches.
		Hosts: []string{"url"},
	}
}

// test does what the built-in reader's first contact does: the cluster answers, the token is
// accepted, and it can only read.
func test(s pluginkit.Settings) error {
	c, err := newClient(s)
	if err != nil {
		return err
	}
	v, err := c.check()
	if err != nil {
		return err
	}
	pluginkit.Infof("Proxmox VE %s, a token that can only read", v)
	return nil
}

func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	c, err := newClient(s)
	if err != nil {
		return nil, err
	}
	return c.discover()
}
