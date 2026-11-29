// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

// Command jsonapi is the example plugin of the Epiak plugin kit: it reads a small JSON HTTP API
// that lists servers, virtual machines and applications, and returns them as Epiak objects.
//
// Build it with the standard Go toolchain:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o jsonapi.wasm
//
// The API it reads answers GET <url>/api/objects with
//
//	{"items": [{"id": "srv1", "type": "server", "name": "pve1", "status": "running",
//	            "host": "", "address": "192.0.2.10", "mac": "00:00:5e:00:53:01"}]}
//
// where type is server, vm or app, status is running, stopped or failed, and host is the id of the
// server a vm or app runs on.
package main

import (
	"strings"

	"github.com/rbferreira/epiak/pluginkit"
)

func init() {
	pluginkit.Register(pluginkit.Plugin{Describe: describe, Test: test, Discover: discover})
}

func main() {}

func describe() pluginkit.Description {
	return pluginkit.Description{
		Name:    "jsonapi",
		Version: "1.0.0",
		Title:   "JSON API example",
		Settings: []pluginkit.Setting{
			{Key: "url", Type: pluginkit.TypeURL, Label: "API address", Required: true},
			{Key: "token", Type: pluginkit.TypeSecret, Label: "API token", Required: false},
			{Key: "fingerprint", Type: pluginkit.TypeFingerprint, Label: "Certificate fingerprint (SHA-256)", Required: false},
		},
		// The host of the url setting is the only one this plugin reaches.
		Hosts: []string{"url"},
	}
}

// item is one entry of the API's answer.
type item struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Host    string `json:"host"`
	Address string `json:"address"`
	MAC     string `json:"mac"`
}

type answer struct {
	Items []item `json:"items"`
}

func fetch(s pluginkit.Settings) ([]item, error) {
	base := strings.TrimRight(s.String("url"), "/")
	if base == "" {
		return nil, pluginkit.Errorf("no_url", "the API address is not set")
	}
	headers := map[string]string{}
	if tok := s.String("token"); tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	var a answer
	if err := pluginkit.GetJSON(base+"/api/objects", headers, &a); err != nil {
		if e, ok := err.(*pluginkit.Error); ok && (e.Code == "http_401" || e.Code == "http_403") {
			return nil, pluginkit.Errorf("unauthorized", "the API refused the token")
		}
		return nil, err
	}
	return a.Items, nil
}

// test checks that the API answers and that the token is accepted.
func test(s pluginkit.Settings) error {
	items, err := fetch(s)
	if err != nil {
		return err
	}
	pluginkit.Infof("the API lists %d objects", len(items))
	return nil
}

func discover(s pluginkit.Settings) ([]pluginkit.Object, error) {
	items, err := fetch(s)
	if err != nil {
		return nil, err
	}
	out := make([]pluginkit.Object, 0, len(items))
	for _, it := range items {
		o := pluginkit.Object{
			ID:     it.ID,
			Kind:   kind(it.Type),
			Name:   it.Name,
			State:  state(it.Status),
			Parent: it.Host,
			Labels: map[string]string{"type": it.Type},
		}
		if it.Address != "" {
			o.Addresses = []string{it.Address}
		}
		if it.MAC != "" {
			o.Identifiers = map[string]string{"mac": strings.ToLower(it.MAC)}
		}
		out = append(out, o)
	}
	return out, nil
}

func kind(t string) string {
	switch t {
	case "server":
		return pluginkit.KindNode
	case "vm":
		return pluginkit.KindGuest
	}
	return pluginkit.KindApplication
}

func state(status string) string {
	switch status {
	case "running":
		return pluginkit.StateUp
	case "stopped":
		return pluginkit.StateStopped
	case "failed":
		return pluginkit.StateDown
	}
	return pluginkit.StateUnknown
}
